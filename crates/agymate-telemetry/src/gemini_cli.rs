//! Read-only scanner for Gemini CLI sessions (`~/.gemini/tmp/**/chats/session-*.json`)
//! with double-count cache fix and `(mtime, size)` incremental caching.

use crate::types::{ANTIGRAVITY_SOURCE, CallRecord, GEMINI_CLI_SOURCE};
use chrono::DateTime;
use serde::Deserialize;
use serde_json::Value;
use std::collections::{HashMap, HashSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::time::UNIX_EPOCH;

const MAX_GEMINI_CLI_SESSION_BYTES: u64 = 16 << 20;

#[derive(Debug, Clone)]
pub(crate) struct CachedGeminiRecord {
    pub dedup_key: String,
    pub rec: CallRecord,
}

#[derive(Debug, Clone)]
pub(crate) struct CachedGeminiFile {
    pub mtime_nano: i128,
    pub size: u64,
    pub records: Vec<CachedGeminiRecord>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct GeminiCLISession {
    #[serde(default)]
    session_id: String,
    #[serde(default)]
    start_time: Option<Value>,
    #[serde(default)]
    last_updated: Option<Value>,
    #[serde(default)]
    messages: Vec<GeminiCLIMessage>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct GeminiCLIMessage {
    #[serde(default)]
    id: String,
    #[serde(default)]
    timestamp: Option<Value>,
    #[serde(default, rename = "type")]
    msg_type: String,
    #[serde(default)]
    model: String,
    #[serde(default)]
    tokens: Option<GeminiCLITokens>,
}

#[derive(Debug, Deserialize)]
struct GeminiCLITokens {
    #[serde(default)]
    input: i64,
    #[serde(default)]
    output: i64,
    #[serde(default)]
    cached: i64,
    #[serde(default)]
    thoughts: i64,
    #[serde(default)]
    tool: i64,
    #[serde(default)]
    total: i64,
}

/// Canonicalizes telemetry source filters. Empty, `"all"`, and unrecognized values return `""`.
pub fn normalize_source(raw: &str) -> &'static str {
    match raw.trim().to_ascii_lowercase().as_str() {
        ANTIGRAVITY_SOURCE => ANTIGRAVITY_SOURCE,
        GEMINI_CLI_SOURCE => GEMINI_CLI_SOURCE,
        _ => "",
    }
}

pub(crate) fn record_source(src: &str) -> &str {
    if src.is_empty() {
        ANTIGRAVITY_SOURCE
    } else {
        src
    }
}

pub(crate) fn matches_source(rec_source: &str, norm_filter: &str) -> bool {
    if norm_filter.is_empty() {
        return true;
    }
    record_source(rec_source) == norm_filter
}

fn is_skipped_dir(name: &str) -> bool {
    matches!(
        name,
        "node_modules"
            | ".git"
            | ".cache"
            | "dist"
            | "build"
            | "__pycache__"
            | "vendor"
            | ".venv"
            | "venv"
    )
}

#[derive(Debug)]
struct FileTarget {
    path: PathBuf,
    mtime_nano: i128,
    size: u64,
}

fn walk_gemini_tmp(cur: &Path, depth: usize, out: &mut Vec<FileTarget>) {
    let Ok(entries) = fs::read_dir(cur) else {
        return;
    };
    let in_chats = cur.file_name().and_then(|n| n.to_str()) == Some("chats");
    for ent in entries.flatten() {
        let path = ent.path();
        let Ok(ft) = ent.file_type() else {
            continue;
        };
        if ft.is_symlink() {
            continue;
        }
        let name_os = ent.file_name();
        let Some(name) = name_os.to_str() else {
            continue;
        };
        if ft.is_dir() {
            if is_skipped_dir(name) || in_chats || depth >= 3 {
                continue;
            }
            walk_gemini_tmp(&path, depth + 1, out);
            continue;
        }
        if !in_chats || !name.starts_with("session-") || !name.ends_with(".json") {
            continue;
        }
        let Ok(meta) = ent.metadata() else {
            continue;
        };
        let sz = meta.len();
        if sz == 0 || sz > MAX_GEMINI_CLI_SESSION_BYTES {
            continue;
        }
        let mtime_nano = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos() as i128)
            .unwrap_or(0);
        out.push(FileTarget {
            path,
            mtime_nano,
            size: sz,
        });
    }
}

/// Scans `<tmp_dir>/**/chats/session-*.json` in read-only mode, caching by `(mtime_nano, size)`.
pub(crate) fn collect_gemini_cli_records(
    tmp_dir: &Path,
    cache: &mut HashMap<PathBuf, CachedGeminiFile>,
    cached_records: &mut Vec<CallRecord>,
) -> (Vec<CallRecord>, bool) {
    if tmp_dir.as_os_str().is_empty() || !tmp_dir.is_dir() {
        if cache.is_empty() && cached_records.is_empty() {
            return (Vec::new(), false);
        }
        cache.clear();
        cached_records.clear();
        return (Vec::new(), true);
    }

    let mut targets = Vec::new();
    walk_gemini_tmp(tmp_dir, 0, &mut targets);

    let seen_paths: HashSet<PathBuf> = targets.iter().map(|t| t.path.clone()).collect();
    let mut changed = false;
    let before = cache.len();
    cache.retain(|k, _| seen_paths.contains(k));
    if cache.len() != before {
        changed = true;
    }

    if targets.is_empty() {
        if !cached_records.is_empty() {
            cached_records.clear();
            changed = true;
        }
        return (Vec::new(), changed);
    }

    targets.sort_by(|a, b| a.path.cmp(&b.path));

    let mut total = 0usize;
    for tgt in &targets {
        let up_to_date = cache
            .get(&tgt.path)
            .is_some_and(|c| c.mtime_nano == tgt.mtime_nano && c.size == tgt.size);
        if !up_to_date {
            let parsed = parse_gemini_cli_session_file(&tgt.path, tgt.mtime_nano);
            cache.insert(
                tgt.path.clone(),
                CachedGeminiFile {
                    mtime_nano: tgt.mtime_nano,
                    size: tgt.size,
                    records: parsed,
                },
            );
            changed = true;
        }
        if let Some(c) = cache.get(&tgt.path) {
            total += c.records.len();
        }
    }

    if total == 0 {
        if !cached_records.is_empty() {
            cached_records.clear();
            changed = true;
        }
        return (Vec::new(), changed);
    }
    if !changed && !cached_records.is_empty() {
        return (cached_records.clone(), false);
    }

    let mut out = Vec::with_capacity(total);
    let mut seen_keys = HashSet::with_capacity(total);
    for tgt in &targets {
        if let Some(entry) = cache.get(&tgt.path) {
            for item in &entry.records {
                if seen_keys.insert(item.dedup_key.clone()) {
                    out.push(item.rec.clone());
                }
            }
        }
    }
    *cached_records = out.clone();
    (out, changed)
}

pub(crate) fn parse_gemini_cli_session_file(path: &Path, mtime_nano: i128) -> Vec<CachedGeminiRecord> {
    let Ok(f) = fs::File::open(path) else {
        return Vec::new();
    };
    let mut buf = Vec::new();
    if f.take(MAX_GEMINI_CLI_SESSION_BYTES + 1)
        .read_to_end(&mut buf)
        .is_err()
    {
        return Vec::new();
    }
    if buf.is_empty() || buf.len() as u64 > MAX_GEMINI_CLI_SESSION_BYTES {
        return Vec::new();
    }
    let Ok(sess) = serde_json::from_slice::<GeminiCLISession>(&buf) else {
        return Vec::new();
    };
    if sess.messages.is_empty() {
        return Vec::new();
    }

    let session_id = {
        let s = sess.session_id.trim();
        if s.is_empty() {
            path.file_stem()
                .and_then(|n| n.to_str())
                .unwrap_or("session")
                .to_string()
        } else {
            s.to_string()
        }
    };

    let mut fallback_ts = sess
        .last_updated
        .as_ref()
        .map(parse_gemini_timestamp)
        .unwrap_or(0);
    if fallback_ts <= 0 {
        fallback_ts = sess
            .start_time
            .as_ref()
            .map(parse_gemini_timestamp)
            .unwrap_or(0);
    }
    if fallback_ts <= 0 && mtime_nano > 0 {
        fallback_ts = (mtime_nano / 1_000_000_000) as i64;
    }

    let mut out = Vec::with_capacity(sess.messages.len());
    for (i, msg) in sess.messages.into_iter().enumerate() {
        if !msg.msg_type.trim().eq_ignore_ascii_case("gemini") {
            continue;
        }
        let Some(toks) = msg.tokens else {
            continue;
        };
        let mut inp = toks.input.max(0);
        let out_tok = toks.output.max(0);
        let cached = toks.cached.max(0);
        let thoughts = toks.thoughts.max(0);
        let tool = toks.tool.max(0);
        let total = toks.total.max(0);

        // Double-count cache fix: some Gemini CLI versions report `input` including `cached`
        // while computing `total = input + output + thoughts + tool`.
        if cached > 0 && inp >= cached && total > 0 && total == inp + out_tok + thoughts + tool {
            inp -= cached;
        }
        if inp == 0 && cached == 0 && out_tok == 0 && thoughts == 0 && tool == 0 {
            continue;
        }

        let mut ts = msg
            .timestamp
            .as_ref()
            .map(parse_gemini_timestamp)
            .unwrap_or(0);
        if ts <= 0 {
            ts = fallback_ts;
        }

        let model = msg.model.trim().to_string();
        let model_name = if model.is_empty() {
            "Gemini CLI".to_string()
        } else {
            model.clone()
        };

        let msg_id = msg.id.trim();
        let dedup_key = if msg_id.is_empty() {
            format!("{session_id}:idx:{i}:{ts}")
        } else {
            format!("{session_id}:{msg_id}")
        };

        out.push(CachedGeminiRecord {
            dedup_key,
            rec: CallRecord {
                source: GEMINI_CLI_SOURCE.to_string(),
                gen_index: i as i32,
                timestamp: ts,
                instance_id: GEMINI_CLI_SOURCE.to_string(),
                cascade_id: session_id.clone(),
                model_enum: 0,
                model_id: model,
                model_name,
                input: inp,
                cache_read: cached,
                output: out_tok + thoughts + tool,
                thinking: thoughts,
                response_out: out_tok + tool,
                ttft_ms: 0,
                stream_ms: 0,
            },
        });
    }
    out
}

fn parse_gemini_timestamp(v: &Value) -> i64 {
    match v {
        Value::String(s) => {
            let trimmed = s.trim();
            if trimmed.is_empty() {
                return 0;
            }
            if let Ok(dt) = DateTime::parse_from_rfc3339(trimmed) {
                return dt.timestamp();
            }
            if let Ok(n) = trimmed.parse::<i64>() {
                return normalize_epoch_sec(n);
            }
            0
        }
        Value::Number(num) => {
            if let Some(n) = num.as_i64() {
                normalize_epoch_sec(n)
            } else if let Some(f) = num.as_f64() {
                if f > 0.0 {
                    normalize_epoch_sec(f as i64)
                } else {
                    0
                }
            } else {
                0
            }
        }
        _ => 0,
    }
}

fn normalize_epoch_sec(n: i64) -> i64 {
    if n <= 0 {
        return 0;
    }
    if n > 100_000_000_000_000_000 {
        n / 1_000_000_000
    } else if n > 100_000_000_000_000 {
        n / 1_000_000
    } else if n > 100_000_000_000 {
        n / 1_000
    } else {
        n
    }
}
