//! Append-only conversation ownership ledger (`conv_ledger.jsonl`, strictly `sidebar.conversation.*`).

use crate::types::{
    LedgerEntry, ManagedConvRecord, TaskRecord, is_valid_sidebar_conv_id,
};
use anyhow::Result;
use serde::Deserialize;
use std::collections::{BTreeMap, HashSet};
use std::fs::{self, OpenOptions};
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::sync::{LazyLock, Mutex};

static LEDGER_WRITE_MU: LazyLock<Mutex<()>> = LazyLock::new(|| Mutex::new(()));

pub fn ledger_path(state_dir: &Path) -> PathBuf {
    state_dir.join("conv_ledger.jsonl")
}

/// Appends one `LedgerEntry` to `<stateDir>/conv_ledger.jsonl`.
/// Rejects non-`sidebar.conversation.*` IDs silently (returns `Ok(false)`).
pub fn append_conv_ledger(state_dir: &Path, entry: &LedgerEntry) -> Result<bool> {
    if !is_valid_sidebar_conv_id(&entry.conv_id) {
        return Ok(false);
    }
    fs::create_dir_all(state_dir)?;
    let path = ledger_path(state_dir);
    let mut normalized = entry.clone();
    normalized.conv_id = normalized.conv_id.trim().to_string();
    if normalized.owned_by_geminidock.is_none() {
        normalized.owned_by_geminidock = Some(true);
    }
    let mut line = serde_json::to_vec(&normalized)?;
    line.push(b'\n');

    let _guard = LEDGER_WRITE_MU.lock().unwrap();
    let mut f = OpenOptions::new().create(true).append(true).open(&path)?;
    f.write_all(&line)?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(&path, fs::Permissions::from_mode(0o600));
    }
    Ok(true)
}

#[derive(Debug, Deserialize)]
struct RawLedgerLine {
    #[serde(default)]
    conv_id: String,
    #[serde(default, rename = "convId")]
    conv_id_camel: String,
    #[serde(default)]
    task_id: String,
    #[serde(default, rename = "taskId")]
    task_id_camel: String,
    #[serde(default)]
    dir: String,
    #[serde(default)]
    mode: String,
    #[serde(default)]
    model: String,
    #[serde(default)]
    actual_model: String,
    #[serde(default)]
    model_tier: String,
    #[serde(default)]
    status: String,
    #[serde(default)]
    owned_by_geminidock: Option<bool>,
    #[serde(default, rename = "ownedByGeminiDock")]
    owned_by_geminidock_camel: Option<bool>,
    #[serde(default)]
    created_at: String,
    #[serde(default, rename = "createdAt")]
    created_at_camel: String,
    #[serde(default)]
    finished_at: String,
    #[serde(default, rename = "finishedAt")]
    finished_at_camel: String,
}

fn first_non_empty<'a>(vals: &[&'a str]) -> &'a str {
    vals.iter()
        .copied()
        .find(|s| !s.trim().is_empty())
        .map(str::trim)
        .unwrap_or("")
}

/// Reads all valid `sidebar.conversation.*` ledger entries chronologically.
pub fn load_ledger_entries(state_dir: &Path) -> Vec<LedgerEntry> {
    let path = ledger_path(state_dir);
    let Ok(f) = fs::File::open(path) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for line in BufReader::new(f).lines().map_while(Result::ok) {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let Ok(raw) = serde_json::from_str::<RawLedgerLine>(trimmed) else {
            continue;
        };
        let cid = first_non_empty(&[&raw.conv_id, &raw.conv_id_camel]);
        if !is_valid_sidebar_conv_id(cid) {
            continue;
        }
        out.push(LedgerEntry {
            conv_id: cid.to_string(),
            task_id: first_non_empty(&[&raw.task_id, &raw.task_id_camel]).to_string(),
            dir: raw.dir.trim().to_string(),
            mode: raw.mode.trim().to_string(),
            model: first_non_empty(&[&raw.model, &raw.actual_model, &raw.model_tier]).to_string(),
            status: raw.status.trim().to_string(),
            owned_by_geminidock: raw.owned_by_geminidock.or(raw.owned_by_geminidock_camel),
            created_at: first_non_empty(&[&raw.created_at, &raw.created_at_camel]).to_string(),
            finished_at: first_non_empty(&[&raw.finished_at, &raw.finished_at_camel]).to_string(),
        });
    }
    out
}

/// Counts distinct managed sidebar conversations recorded in `conv_ledger.jsonl`.
pub fn read_ledger_conv_count(state_dir: &Path) -> usize {
    let entries = load_ledger_entries(state_dir);
    let mut set = HashSet::new();
    for e in entries {
        if e.owned_by_geminidock.unwrap_or(true) && !e.status.eq_ignore_ascii_case("deleted") {
            set.insert(e.conv_id);
        }
    }
    set.len()
}

/// Merges `conv_ledger.jsonl` and `tasks/*.json` into the strict managed conversation whitelist.
pub fn load_managed_convs(state_dir: &Path) -> BTreeMap<String, ManagedConvRecord> {
    let mut out: BTreeMap<String, ManagedConvRecord> = BTreeMap::new();

    for e in load_ledger_entries(state_dir) {
        let rec = out
            .entry(e.conv_id.clone())
            .or_insert_with(|| ManagedConvRecord {
                conv_id: e.conv_id.clone(),
                owned: true,
                ..Default::default()
            });
        if !e.task_id.is_empty() {
            rec.task_id = e.task_id;
        }
        if !e.dir.is_empty() {
            rec.dir = e.dir;
        }
        if !e.mode.is_empty() {
            rec.mode = e.mode;
        }
        if !e.model.is_empty() {
            rec.model = e.model;
        }
        if let Some(owned) = e.owned_by_geminidock {
            rec.owned = owned;
        }
        if !e.status.is_empty() {
            rec.deleted = e.status.eq_ignore_ascii_case("deleted");
            rec.status = e.status;
        }
        for ts_str in [&e.created_at, &e.finished_at] {
            if let Some(ts) = parse_ledger_timestamp(ts_str)
                && ts > rec.last_active_ts {
                    rec.last_active_ts = ts;
                }
        }
    }

    // Supplement from tasks/*.json
    let tasks_dir = state_dir.join("tasks");
    if let Ok(entries) = fs::read_dir(&tasks_dir) {
        for ent in entries.filter_map(|e| e.ok()) {
            let name = ent.file_name().to_string_lossy().into_owned();
            if !name.ends_with(".json") {
                continue;
            }
            let Ok(raw) = fs::read_to_string(ent.path()) else {
                continue;
            };
            let Ok(st) = serde_json::from_str::<TaskRecord>(&raw) else {
                continue;
            };
            let cid = st.conv_id.trim();
            if !is_valid_sidebar_conv_id(cid) {
                continue;
            }
            let mut task_ts = st.started_ts as i64;
            for ts_str in [&st.started_at, &st.app_checked_at, &st.finished_at] {
                if let Some(ts) = parse_ledger_timestamp(ts_str) {
                    task_ts = task_ts.max(ts);
                }
            }
            let model = first_non_empty(&[&st.actual_model, &st.model, &st.model_tier]).to_string();
            let mode = first_non_empty(&[&st.mode, "task"]).to_string();

            let rec = out
                .entry(cid.to_string())
                .or_insert_with(|| ManagedConvRecord {
                    conv_id: cid.to_string(),
                    task_id: st.task_id.clone(),
                    dir: st.dir.clone(),
                    mode: mode.clone(),
                    status: st.status.clone(),
                    model: model.clone(),
                    owned: true,
                    deleted: false,
                    last_active_ts: task_ts,
                });
            if rec.task_id.is_empty() {
                rec.task_id = st.task_id;
            }
            if rec.dir.is_empty() {
                rec.dir = st.dir;
            }
            if rec.mode.is_empty() {
                rec.mode = mode;
            }
            if rec.model.is_empty() {
                rec.model = model;
            }
            if !rec.deleted && rec.status.is_empty() {
                rec.status = st.status;
            }
            if task_ts > rec.last_active_ts {
                rec.last_active_ts = task_ts;
            }
        }
    }

    out
}

pub(crate) fn parse_ledger_timestamp(raw: &str) -> Option<i64> {
    let s = raw.trim();
    if s.is_empty() {
        return None;
    }
    if let Ok(dt) = chrono::DateTime::parse_from_rfc3339(s) {
        return Some(dt.timestamp());
    }
    for fmt in ["%Y-%m-%dT%H:%M:%S", "%Y-%m-%d %H:%M:%S"] {
        if let Ok(naive) = chrono::NaiveDateTime::parse_from_str(s, fmt) {
            return Some(naive.and_utc().timestamp());
        }
    }
    None
}
