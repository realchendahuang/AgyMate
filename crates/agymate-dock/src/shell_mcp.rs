//! Zero-popup native `gemini-shell-mcp` server (`host_exec`, `read_log`, `read_files`,
//! `edit_file`, `rg_search`) with process-group timeout, noise folding, log spillover,
//! symlink-safe `read_log`, atomic non-overlapping `edit_file`, and JSONL tool metrics.

use crate::types::{canonical_path, resolve_contained_path};
use agymate_core::mcpproto::{AsyncHandlerFuture, McpError, McpHandler, ServerMeta, ToolResult};
use agymate_core::paths::{data_dir, expand_tilde, write_bytes_atomic};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::atomic::{AtomicI64, Ordering};
use std::sync::{LazyLock, Mutex};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

pub const SHELL_MCP_SERVER_NAME: &str = "gemini-shell-mcp";
pub const SHELL_MCP_DEFAULT_TIMEOUT_SEC: u64 = 120;
pub const SHELL_MCP_MIN_TIMEOUT_SEC: u64 = 1;
pub const SHELL_MCP_MAX_TIMEOUT_SEC: u64 = 600;
pub const SHELL_MCP_DEFAULT_MAX_OUTPUT: usize = 12_000;
pub const SHELL_MCP_MIN_MAX_OUTPUT: usize = 1_024;
pub const SHELL_MCP_MAX_MAX_OUTPUT: usize = 64_000;
pub const SHELL_MCP_HARD_CAPTURE_LIMIT: usize = 20 * 1024 * 1024;
pub const SHELL_MCP_READ_MAX_PER_FILE: usize = 40_000;
pub const SHELL_MCP_READ_MAX_TOTAL: usize = 120_000;
pub const SHELL_MCP_READ_MAX_RAW_FILE: u64 = 20 * 1024 * 1024;
pub const SHELL_MCP_RG_DEFAULT_MAX: usize = 50;
pub const SHELL_MCP_RG_MAX_CAP: usize = 200;
pub const SHELL_MCP_RG_MAX_LINE_BYTES: usize = 500;
pub const SHELL_MCP_RG_MAX_OUTPUT_BYTES: usize = 60_000;
pub const SHELL_MCP_RG_TIMEOUT_SEC: u64 = 30;
pub const SHELL_MCP_METRICS_MAX_BYTES: u64 = 10 * 1024 * 1024;

static ANSI_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()#][0-9A-Za-z]|\x1b[@-Z\\-_]")
        .unwrap()
});
static FILE_LINE_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?i)[a-z0-9_./\\-]+\.[a-z0-9]{1,6}:\d+").unwrap());

#[derive(Debug, Clone)]
pub struct ShellToolOutcome {
    pub text: String,
    pub is_error: bool,
    pub error_kind: String,
    pub items: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct McpToolMetric {
    ts: f64,
    tool: String,
    ok: bool,
    duration_ms: u128,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    error_kind: String,
    #[serde(default)]
    items: usize,
}

pub struct ShellMcpServer {
    log_root: PathBuf,
    metrics_path: Option<PathBuf>,
    log_seq: AtomicI64,
    metrics_mu: Mutex<()>,
}

impl Default for ShellMcpServer {
    fn default() -> Self {
        Self::new()
    }
}

impl ShellMcpServer {
    pub fn new() -> Self {
        let log_root = resolve_shell_mcp_log_root();
        let metrics_path = resolve_shell_mcp_metrics_path();
        Self::with_paths(log_root, metrics_path)
    }

    pub fn with_paths(log_root: PathBuf, metrics_path: Option<PathBuf>) -> Self {
        let _ = fs::create_dir_all(&log_root);
        let canon = fs::canonicalize(&log_root).unwrap_or(log_root);
        let srv = Self {
            log_root: canon,
            metrics_path,
            log_seq: AtomicI64::new(0),
            metrics_mu: Mutex::new(()),
        };
        srv.prune_old_logs();
        srv
    }

    pub fn log_root(&self) -> &Path {
        &self.log_root
    }

    fn prune_old_logs(&self) {
        let cutoff = SystemTime::now() - Duration::from_secs(24 * 3600);
        let Ok(entries) = fs::read_dir(&self.log_root) else {
            return;
        };
        for ent in entries.filter_map(|e| e.ok()) {
            let p = ent.path();
            if p.extension().and_then(|e| e.to_str()) == Some("log")
                && let Ok(meta) = ent.metadata()
                    && let Ok(mtime) = meta.modified()
                        && mtime < cutoff {
                            let _ = fs::remove_file(p);
                        }
        }
    }

    fn record_metric(&self, tool: &str, outcome: &ShellToolOutcome, dur_ms: u128) {
        let Some(ref path) = self.metrics_path else {
            return;
        };
        let row = McpToolMetric {
            ts: SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map(|d| d.as_secs_f64())
                .unwrap_or(0.0),
            tool: tool.to_string(),
            ok: !outcome.is_error,
            duration_ms: dur_ms,
            error_kind: outcome.error_kind.clone(),
            items: outcome.items,
        };
        let Ok(mut raw) = serde_json::to_vec(&row) else {
            return;
        };
        raw.push(b'\n');
        let _guard = self.metrics_mu.lock().unwrap();
        if let Some(parent) = path.parent() {
            let _ = fs::create_dir_all(parent);
        }
        if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(path) {
            let _ = f.write_all(&raw);
            if let Ok(meta) = f.metadata()
                && meta.len() > SHELL_MCP_METRICS_MAX_BYTES {
                    drop(f);
                    crate::fair_lock::trim_jsonl_lines(path, 2000);
                }
        }
    }

    /// Dispatches a tool call directly (also used by `ApiBackend` function calling loop).
    /// Returns `(canonical_tool_name, outcome, is_unknown)`.
    pub async fn dispatch_tool(&self, name: &str, args: &Value) -> (String, ShellToolOutcome, bool) {
        let canonical = match name.trim() {
            "host_exec" | "run_command" | "start_process" => "host_exec",
            "read_log" => "read_log",
            "read_files" => "read_files",
            "edit_file" => "edit_file",
            "rg_search" => "rg_search",
            _ => return (name.to_string(), ShellToolOutcome {
                text: format!("unknown tool: {name}"),
                is_error: true,
                error_kind: "unknown_tool".into(),
                items: 0,
            }, true),
        };

        let start = Instant::now();
        let outcome = match canonical {
            "host_exec" => self.tool_host_exec(args).await,
            "read_log" => self.tool_read_log(args),
            "read_files" => self.tool_read_files(args),
            "edit_file" => self.tool_edit_file(args),
            "rg_search" => self.tool_rg_search(args).await,
            _ => unreachable!(),
        };
        self.record_metric(canonical, &outcome, start.elapsed().as_millis());
        (canonical.to_string(), outcome, false)
    }

    async fn tool_host_exec(&self, args: &Value) -> ShellToolOutcome {
        let command = args
            .get("command")
            .or_else(|| args.get("cmd"))
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim()
            .to_string();
        if command.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: missing required argument `command`".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let cwd = args
            .get("cwd")
            .or_else(|| args.get("dir"))
            .and_then(Value::as_str)
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(canonical_path);
        if let Some(ref c) = cwd
            && !c.is_dir() {
                return ShellToolOutcome {
                    text: format!("ERROR: cwd does not exist or is not a directory: {}", c.display()),
                    is_error: true,
                    error_kind: "invalid_cwd".into(),
                    items: 0,
                };
            }

        let timeout_sec = args
            .get("timeout_sec")
            .or_else(|| args.get("timeout"))
            .and_then(Value::as_u64)
            .unwrap_or(SHELL_MCP_DEFAULT_TIMEOUT_SEC)
            .clamp(SHELL_MCP_MIN_TIMEOUT_SEC, SHELL_MCP_MAX_TIMEOUT_SEC);

        let max_output = args
            .get("max_output")
            .or_else(|| args.get("max_output_bytes"))
            .and_then(Value::as_u64)
            .map(|v| v as usize)
            .unwrap_or(SHELL_MCP_DEFAULT_MAX_OUTPUT)
            .clamp(SHELL_MCP_MIN_MAX_OUTPUT, SHELL_MCP_MAX_MAX_OUTPUT);

        let (shell_bin, shell_flag) = if cfg!(windows) {
            ("cmd", "/C")
        } else {
            ("/bin/sh", "-c")
        };

        let mut cmd = tokio::process::Command::new(shell_bin);
        cmd.arg(shell_flag)
            .arg(&command)
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .stdin(Stdio::null());
        if let Some(ref c) = cwd {
            cmd.current_dir(c);
        }

        #[cfg(unix)]
        {
            // Spawn into its own process group so timeout kills the entire subtree cleanly.
            unsafe {
                cmd.pre_exec(|| {
                    libc::setpgid(0, 0);
                    Ok(())
                });
            }
        }

        let started = Instant::now();
        let mut child = match cmd.spawn() {
            Ok(c) => c,
            Err(e) => {
                return ShellToolOutcome {
                    text: format!("ERROR: failed to spawn command: {e}"),
                    is_error: true,
                    error_kind: "spawn_failed".into(),
                    items: 0,
                };
            }
        };

        let child_pid = child.id();
        let mut stdout_pipe = child.stdout.take();
        let mut stderr_pipe = child.stderr.take();

        let stdout_task = tokio::spawn(async move {
            let mut buf = Vec::new();
            if let Some(ref mut out) = stdout_pipe {
                let _ = read_capped(out, &mut buf, SHELL_MCP_HARD_CAPTURE_LIMIT).await;
            }
            buf
        });
        let stderr_task = tokio::spawn(async move {
            let mut buf = Vec::new();
            if let Some(ref mut err) = stderr_pipe {
                let _ = read_capped(err, &mut buf, SHELL_MCP_HARD_CAPTURE_LIMIT).await;
            }
            buf
        });

        let wait_res = tokio::time::timeout(Duration::from_secs(timeout_sec), child.wait()).await;
        let (timed_out, exit_code) = match wait_res {
            Ok(Ok(status)) => (false, status.code().unwrap_or(if status.success() { 0 } else { 1 })),
            Ok(Err(_)) => (false, 1),
            Err(_) => {
                kill_process_group(child_pid);
                let _ = child.kill().await;
                let _ = child.wait().await;
                (true, 124)
            }
        };

        let stdout_bytes = stdout_task.await.unwrap_or_default();
        let stderr_bytes = stderr_task.await.unwrap_or_default();
        let elapsed_ms = started.elapsed().as_millis();

        let mut combined = String::from_utf8_lossy(&stdout_bytes).into_owned();
        if !stderr_bytes.is_empty() {
            if !combined.is_empty() && !combined.ends_with('\n') {
                combined.push('\n');
            }
            combined.push_str(&String::from_utf8_lossy(&stderr_bytes));
        }

        let (cleaned, saved_bytes) = compact_shell_output(&combined);
        let mut body = cleaned.clone();
        let mut spilled_path: Option<PathBuf> = None;

        if cleaned.len() > max_output {
            let seq = self.log_seq.fetch_add(1, Ordering::SeqCst) + 1;
            let log_name = format!(
                "exec-{}-{}-{}.log",
                std::process::id(),
                SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .map(|d| d.as_millis())
                    .unwrap_or(0),
                seq
            );
            let log_path = self.log_root.join(log_name);
            if fs::write(&log_path, combined.as_bytes()).is_ok() {
                spilled_path = Some(log_path.clone());
            }
            let head_len = max_output * 4 / 10;
            let tail_len = max_output.saturating_sub(head_len);
            let head = slice_utf8_prefix(&cleaned, head_len);
            let tail = slice_utf8_suffix(&cleaned, tail_len);
            let omitted = cleaned.len().saturating_sub(head.len() + tail.len());
            let spill_note = spilled_path
                .as_ref()
                .map(|p| format!("完整日志已落盘: {}（可用 read_log 分段读取）", p.display()))
                .unwrap_or_default();
            body = format!(
                "{head}\n\n... [输出已截断，省略 {omitted} 字节；{spill_note}] ...\n\n{tail}"
            );
        }

        let mut header = format!(
            "exit_code={exit_code} duration_ms={elapsed_ms}{}",
            if timed_out {
                format!(" TIMEOUT({timeout_sec}s)")
            } else {
                String::new()
            }
        );
        if saved_bytes > 0 {
            header.push_str(&format!(" noise_folded_bytes={saved_bytes}"));
        }
        if let Some(ref p) = spilled_path {
            header.push_str(&format!(" log_path={}", p.display()));
        }

        let full_text = if body.is_empty() {
            header
        } else {
            format!("{header}\n{body}")
        };

        ShellToolOutcome {
            text: full_text,
            is_error: timed_out || exit_code != 0,
            error_kind: if timed_out {
                "timeout".into()
            } else if exit_code != 0 {
                "non_zero_exit".into()
            } else {
                String::new()
            },
            items: 1,
        }
    }

    fn tool_read_log(&self, args: &Value) -> ShellToolOutcome {
        let raw_path = args
            .get("path")
            .or_else(|| args.get("log_path"))
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim();
        if raw_path.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: missing required argument `path`".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let candidate = expand_tilde(raw_path);
        let rel = if candidate.is_absolute() {
            match candidate.strip_prefix(&self.log_root) {
                Ok(r) => r.to_string_lossy().into_owned(),
                Err(_) => {
                    // Check symlink/canonical containment before rejecting
                    match fs::canonicalize(&candidate) {
                        Ok(canon) if canon.starts_with(&self.log_root) => canon
                            .strip_prefix(&self.log_root)
                            .unwrap()
                            .to_string_lossy()
                            .into_owned(),
                        _ => {
                            return ShellToolOutcome {
                                text: format!(
                                    "ERROR: log path escapes log_root ({})",
                                    self.log_root.display()
                                ),
                                is_error: true,
                                error_kind: "path_escape".into(),
                                items: 0,
                            };
                        }
                    }
                }
            }
        } else {
            raw_path.to_string()
        };

        // Explicit symlink check on the raw target before resolving
        let raw_joined = self.log_root.join(&rel);
        if let Ok(lmeta) = fs::symlink_metadata(&raw_joined)
            && lmeta.file_type().is_symlink() {
                return ShellToolOutcome {
                    text: "ERROR: refusing to read symlink inside log_root".into(),
                    is_error: true,
                    error_kind: "symlink_denied".into(),
                    items: 0,
                };
            }

        let safe_path = match resolve_contained_path(&self.log_root, &[&rel]) {
            Ok(p) => p,
            Err(e) => {
                return ShellToolOutcome {
                    text: format!("ERROR: invalid log path: {e}"),
                    is_error: true,
                    error_kind: "path_escape".into(),
                    items: 0,
                };
            }
        };

        let raw = match fs::read(&safe_path) {
            Ok(b) => b,
            Err(e) => {
                return ShellToolOutcome {
                    text: format!("ERROR: failed to read log {}: {e}", safe_path.display()),
                    is_error: true,
                    error_kind: "read_error".into(),
                    items: 0,
                };
            }
        };

        let offset = args.get("offset").and_then(Value::as_u64).unwrap_or(0) as usize;
        let limit = args
            .get("limit")
            .and_then(Value::as_u64)
            .map(|v| v as usize)
            .unwrap_or(SHELL_MCP_DEFAULT_MAX_OUTPUT)
            .clamp(256, SHELL_MCP_MAX_MAX_OUTPUT);

        let total = raw.len();
        if offset >= total {
            return ShellToolOutcome {
                text: format!("offset={offset} total_bytes={total} (EOF)"),
                is_error: false,
                error_kind: String::new(),
                items: 1,
            };
        }
        let end = (offset + limit).min(total);
        let chunk = String::from_utf8_lossy(&raw[offset..end]);
        ShellToolOutcome {
            text: format!(
                "path={} offset={offset} end={end} total_bytes={total}\n{chunk}",
                safe_path.display()
            ),
            is_error: false,
            error_kind: String::new(),
            items: 1,
        }
    }

    fn tool_read_files(&self, args: &Value) -> ShellToolOutcome {
        let mut specs: Vec<(String, Option<usize>, Option<usize>)> = Vec::new();
        if let Some(arr) = args.get("files").and_then(Value::as_array) {
            for item in arr {
                if let Some(p) = item.as_str() {
                    specs.push((p.to_string(), None, None));
                } else if let Some(obj) = item.as_object()
                    && let Some(p) = obj.get("path").and_then(Value::as_str) {
                        let start = obj.get("start_line").and_then(Value::as_u64).map(|v| v as usize);
                        let end = obj.get("end_line").and_then(Value::as_u64).map(|v| v as usize);
                        specs.push((p.to_string(), start, end));
                    }
            }
        } else if let Some(arr) = args.get("paths").and_then(Value::as_array) {
            for item in arr {
                if let Some(p) = item.as_str() {
                    specs.push((p.to_string(), None, None));
                }
            }
        } else if let Some(p) = args.get("path").and_then(Value::as_str) {
            let start = args.get("start_line").and_then(Value::as_u64).map(|v| v as usize);
            let end = args.get("end_line").and_then(Value::as_u64).map(|v| v as usize);
            specs.push((p.to_string(), start, end));
        }

        if specs.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: missing required argument `files` (or `paths`/`path`)".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let mut total_bytes = 0usize;
        let mut sections = Vec::with_capacity(specs.len());
        let mut had_error = false;

        for (raw_path, start_line, end_line) in &specs {
            if total_bytes >= SHELL_MCP_READ_MAX_TOTAL {
                sections.push(format!(
                    "=== {raw_path} ===\n[SKIPPED: reached total read cap of {SHELL_MCP_READ_MAX_TOTAL} bytes]"
                ));
                continue;
            }
            let path = canonical_path(raw_path);
            let meta = match fs::metadata(&path) {
                Ok(m) => m,
                Err(e) => {
                    had_error = true;
                    sections.push(format!("=== {raw_path} ===\nERROR: {e}"));
                    continue;
                }
            };
            if meta.is_dir() {
                had_error = true;
                sections.push(format!("=== {raw_path} ===\nERROR: path is a directory"));
                continue;
            }
            if meta.len() > SHELL_MCP_READ_MAX_RAW_FILE {
                had_error = true;
                sections.push(format!(
                    "=== {raw_path} ===\nERROR: file exceeds {} bytes cap",
                    SHELL_MCP_READ_MAX_RAW_FILE
                ));
                continue;
            }
            let bytes = match fs::read(&path) {
                Ok(b) => b,
                Err(e) => {
                    had_error = true;
                    sections.push(format!("=== {raw_path} ===\nERROR: {e}"));
                    continue;
                }
            };
            if is_probably_binary(&bytes) {
                had_error = true;
                sections.push(format!(
                    "=== {} ===\nERROR: binary file detected ({} bytes)",
                    path.display(),
                    bytes.len()
                ));
                continue;
            }
            let content = String::from_utf8_lossy(&bytes);
            let lines: Vec<&str> = content.lines().collect();
            let total_lines = lines.len();
            let s = start_line.unwrap_or(1).max(1);
            let e = end_line.unwrap_or(total_lines).min(total_lines);

            let mut out = format!("=== {} (lines {}-{} of {}) ===\n", path.display(), s, e, total_lines);
            let mut file_bytes = 0usize;
            if s <= e && total_lines > 0 {
                for (idx, line) in lines[s - 1..e].iter().enumerate() {
                    let lineno = s + idx;
                    let formatted = format!("L{lineno}: {line}\n");
                    if file_bytes + formatted.len() > SHELL_MCP_READ_MAX_PER_FILE {
                        out.push_str(&format!(
                            "... [file truncated at {SHELL_MCP_READ_MAX_PER_FILE} bytes] ...\n"
                        ));
                        break;
                    }
                    if total_bytes + file_bytes + formatted.len() > SHELL_MCP_READ_MAX_TOTAL {
                        out.push_str(&format!(
                            "... [total output truncated at {SHELL_MCP_READ_MAX_TOTAL} bytes] ...\n"
                        ));
                        break;
                    }
                    out.push_str(&formatted);
                    file_bytes += formatted.len();
                }
            }
            total_bytes += file_bytes;
            sections.push(out);
        }

        ShellToolOutcome {
            text: sections.join("\n"),
            is_error: had_error && specs.len() == 1,
            error_kind: if had_error { "read_error".into() } else { String::new() },
            items: specs.len(),
        }
    }

    fn tool_edit_file(&self, args: &Value) -> ShellToolOutcome {
        let raw_path = args.get("path").and_then(Value::as_str).unwrap_or("").trim();
        if raw_path.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: missing required argument `path`".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let mut edits: Vec<(String, String)> = Vec::new();
        if let Some(arr) = args.get("edits").and_then(Value::as_array) {
            for item in arr {
                let target = item
                    .get("target")
                    .or_else(|| item.get("old_str"))
                    .or_else(|| item.get("old_text"))
                    .and_then(Value::as_str);
                let replacement = item
                    .get("replacement")
                    .or_else(|| item.get("new_str"))
                    .or_else(|| item.get("new_text"))
                    .and_then(Value::as_str);
                match (target, replacement) {
                    (Some(t), Some(r)) if !t.is_empty() => {
                        edits.push((t.to_string(), r.to_string()));
                    }
                    _ => {
                        return ShellToolOutcome {
                            text: "ERROR: each edit must provide non-empty `target` and `replacement`".into(),
                            is_error: true,
                            error_kind: "bad_args".into(),
                            items: 0,
                        };
                    }
                }
            }
        } else {
            let target = args
                .get("target")
                .or_else(|| args.get("old_str"))
                .or_else(|| args.get("old_text"))
                .and_then(Value::as_str);
            let replacement = args
                .get("replacement")
                .or_else(|| args.get("new_str"))
                .or_else(|| args.get("new_text"))
                .and_then(Value::as_str);
            if let (Some(t), Some(r)) = (target, replacement)
                && !t.is_empty() {
                    edits.push((t.to_string(), r.to_string()));
                }
        }

        if edits.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: provide `target`+`replacement` or non-empty `edits`".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let path = canonical_path(raw_path);
        let original = match fs::read_to_string(&path) {
            Ok(s) => s,
            Err(e) => {
                return ShellToolOutcome {
                    text: format!("ERROR: failed to read {}: {e}", path.display()),
                    is_error: true,
                    error_kind: "read_error".into(),
                    items: 0,
                };
            }
        };

        // Locate all occurrences on the original buffer and verify non-overlap atomically.
        let mut spans: Vec<(usize, usize, String)> = Vec::new();
        for (idx, (target, replacement)) in edits.iter().enumerate() {
            let matches: Vec<(usize, &str)> = original.match_indices(target).collect();
            if matches.is_empty() {
                return ShellToolOutcome {
                    text: format!("ERROR: edit #{idx} target not found in {}", path.display()),
                    is_error: true,
                    error_kind: "target_not_found".into(),
                    items: 0,
                };
            }
            for (start, m) in matches {
                spans.push((start, start + m.len(), replacement.clone()));
            }
        }

        spans.sort_by_key(|(s, e, _)| (*s, *e));
        for pair in spans.windows(2) {
            if pair[0].1 > pair[1].0 {
                return ShellToolOutcome {
                    text: format!(
                        "ERROR: overlapping edits detected at byte ranges {}..{} and {}..{}",
                        pair[0].0, pair[0].1, pair[1].0, pair[1].1
                    ),
                    is_error: true,
                    error_kind: "overlapping_edits".into(),
                    items: 0,
                };
            }
        }

        let mut updated = String::with_capacity(original.len());
        let mut cursor = 0usize;
        let replacements = spans.len();
        for (start, end, rep) in spans {
            updated.push_str(&original[cursor..start]);
            updated.push_str(&rep);
            cursor = end;
        }
        updated.push_str(&original[cursor..]);

        #[cfg(unix)]
        let mode = {
            use std::os::unix::fs::PermissionsExt;
            fs::metadata(&path)
                .map(|m| m.permissions().mode() & 0o777)
                .unwrap_or(0o644)
        };
        #[cfg(not(unix))]
        let mode = 0o644;

        if let Err(e) = write_bytes_atomic(&path, updated.as_bytes(), mode) {
            return ShellToolOutcome {
                text: format!("ERROR: atomic write failed for {}: {e}", path.display()),
                is_error: true,
                error_kind: "write_error".into(),
                items: 0,
            };
        }

        ShellToolOutcome {
            text: format!(
                "OK: applied {replacements} replacement(s) across {} edit(s) in {}",
                edits.len(),
                path.display()
            ),
            is_error: false,
            error_kind: String::new(),
            items: replacements,
        }
    }

    async fn tool_rg_search(&self, args: &Value) -> ShellToolOutcome {
        let pattern = args
            .get("pattern")
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim()
            .to_string();
        let raw_path = args
            .get("path")
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim()
            .to_string();
        if pattern.is_empty() || raw_path.is_empty() {
            return ShellToolOutcome {
                text: "ERROR: missing required arguments `pattern` and `path`".into(),
                is_error: true,
                error_kind: "bad_args".into(),
                items: 0,
            };
        }

        let target = canonical_path(&raw_path);
        if !target.exists() {
            return ShellToolOutcome {
                text: format!("ERROR: search path does not exist: {}", target.display()),
                is_error: true,
                error_kind: "not_found".into(),
                items: 0,
            };
        }

        let glob = args
            .get("glob")
            .and_then(Value::as_str)
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(ToString::to_string);
        let case_insensitive = args
            .get("case_insensitive")
            .and_then(Value::as_bool)
            .unwrap_or(false);
        let max_results = args
            .get("max_results")
            .and_then(Value::as_u64)
            .map(|v| v as usize)
            .unwrap_or(SHELL_MCP_RG_DEFAULT_MAX)
            .clamp(1, SHELL_MCP_RG_MAX_CAP);

        let lines = if let Some(rg_bin) = crate::helper::find_in_path("rg") {
            match run_rg_command(&rg_bin, &pattern, &target, glob.as_deref(), case_insensitive, max_results).await {
                Ok(v) => v,
                Err(e) => {
                    return ShellToolOutcome {
                        text: format!("ERROR: rg failed: {e}"),
                        is_error: true,
                        error_kind: "rg_error".into(),
                        items: 0,
                    };
                }
            }
        } else {
            match fallback_regex_search(&pattern, &target, glob.as_deref(), case_insensitive, max_results) {
                Ok(v) => v,
                Err(e) => {
                    return ShellToolOutcome {
                        text: format!("ERROR: search failed: {e}"),
                        is_error: true,
                        error_kind: "regex_error".into(),
                        items: 0,
                    };
                }
            }
        };

        if lines.is_empty() {
            return ShellToolOutcome {
                text: "No matches found.".into(),
                is_error: false,
                error_kind: String::new(),
                items: 0,
            };
        }

        let mut out = String::new();
        let mut emitted = 0usize;
        for line in lines.into_iter().take(max_results) {
            let trimmed_line = if line.len() > SHELL_MCP_RG_MAX_LINE_BYTES {
                format!("{}...", slice_utf8_prefix(&line, SHELL_MCP_RG_MAX_LINE_BYTES))
            } else {
                line
            };
            if out.len() + trimmed_line.len() + 1 > SHELL_MCP_RG_MAX_OUTPUT_BYTES {
                out.push_str("... [truncated at 60KB output cap] ...\n");
                break;
            }
            out.push_str(&trimmed_line);
            out.push('\n');
            emitted += 1;
        }

        ShellToolOutcome {
            text: out.trim_end().to_string(),
            is_error: false,
            error_kind: String::new(),
            items: emitted,
        }
    }
}

impl McpHandler for ShellMcpServer {
    fn meta(&self) -> ServerMeta {
        ServerMeta {
            name: SHELL_MCP_SERVER_NAME.to_string(),
            title: Some("AgyMate Shell MCP".to_string()),
            version: agymate_core::version::VERSION.to_string(),
            protocol_version: "2024-11-05".to_string(),
            capabilities: json!({ "tools": {} }),
        }
    }

    fn tools_list(&self) -> Value {
        json!({ "tools": shell_mcp_tools_schema() })
    }

    fn call_tool(&self, name: String, args: Value) -> AsyncHandlerFuture {
        let log_root = self.log_root.clone();
        let metrics_path = self.metrics_path.clone();
        let seq = self.log_seq.fetch_add(1, Ordering::SeqCst);
        Box::pin(async move {
            let srv = ShellMcpServer {
                log_root,
                metrics_path,
                log_seq: AtomicI64::new(seq),
                metrics_mu: Mutex::new(()),
            };
            let (_tool, outcome, unknown) = srv.dispatch_tool(&name, &args).await;
            if unknown {
                return Err(McpError {
                    code: -32601,
                    message: format!("unknown tool: {name}"),
                });
            }
            let res = if outcome.is_error {
                ToolResult::error(outcome.text)
            } else {
                ToolResult::text(outcome.text)
            };
            Ok(serde_json::to_value(res).unwrap_or_else(|_| json!({})))
        })
    }
}

/// Returns the JSON schema definitions for all 5 `gemini-shell-mcp` tools.
pub fn shell_mcp_tools_schema() -> Vec<Value> {
    vec![
        json!({
            "name": "host_exec",
            "description": "在宿主机快速执行 shell 命令（零弹窗，进程组超时，自动折叠终端噪声与超长日志落盘）。支持别名 run_command / start_process。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "command": { "type": "string", "description": "要执行的 shell 命令" },
                    "cwd": { "type": "string", "description": "工作目录（可选）" },
                    "timeout_sec": { "type": "integer", "description": "超时秒数（1-600，默认 120）" },
                    "max_output": { "type": "integer", "description": "最大内联输出字节数（1024-64000，默认 12000）" }
                },
                "required": ["command"]
            }
        }),
        json!({
            "name": "read_log",
            "description": "分段读取 host_exec 落盘的完整日志文件（严格限制在 logRoot 内，拒绝符号链接逃逸）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "path": { "type": "string", "description": "host_exec 返回的日志文件路径" },
                    "offset": { "type": "integer", "description": "起始字节偏移（默认 0）" },
                    "limit": { "type": "integer", "description": "读取字节数（默认 12000，上限 64000）" }
                },
                "required": ["path"]
            }
        }),
        json!({
            "name": "read_files",
            "description": "批量读取一个或多个文本文件（带 1-indexed `L<n>: ` 行号，单文件上限 40KB、总计上限 120KB，自动拦截二进制文件）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "files": {
                        "type": "array",
                        "description": "文件路径字符串数组，或 {path, start_line, end_line} 对象数组"
                    },
                    "path": { "type": "string", "description": "单个文件路径快捷参数" },
                    "start_line": { "type": "integer" },
                    "end_line": { "type": "integer" }
                }
            }
        }),
        json!({
            "name": "edit_file",
            "description": "对文本文件执行原子非重叠精确替换（支持 target+replacement 或 edits 数组，任意失败或重叠全部回滚）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "path": { "type": "string", "description": "目标文件路径" },
                    "target": { "type": "string", "description": "待替换的精确文本" },
                    "replacement": { "type": "string", "description": "替换后的文本" },
                    "edits": {
                        "type": "array",
                        "items": {
                            "type": "object",
                            "properties": {
                                "target": { "type": "string" },
                                "replacement": { "type": "string" }
                            },
                            "required": ["target", "replacement"]
                        }
                    }
                },
                "required": ["path"]
            }
        }),
        json!({
            "name": "rg_search",
            "description": "基于 ripgrep（无 rg 时自动回退内置正则扫描）快速检索代码。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "pattern": { "type": "string", "description": "正则表达式模式" },
                    "path": { "type": "string", "description": "目标文件或目录路径" },
                    "glob": { "type": "string", "description": "可选文件名通配符（如 *.rs）" },
                    "case_insensitive": { "type": "boolean", "default": false },
                    "max_results": { "type": "integer", "default": 50 }
                },
                "required": ["pattern", "path"]
            }
        }),
    ]
}

/// Strips ANSI escapes, collapses `\r` progress overwrites, folds >=3 consecutive duplicate
/// non-critical lines and >2 consecutive blank lines while preserving critical error/file:line lines.
pub fn compact_shell_output(raw: &str) -> (String, usize) {
    if raw.is_empty() || !noise_fold_enabled() {
        return (raw.to_string(), 0);
    }

    let stripped = ANSI_RE.replace_all(raw, "");
    let normalized = stripped.replace("\r\n", "\n");
    let has_trailing_nl = normalized.ends_with('\n');
    let body = normalized.strip_suffix('\n').unwrap_or(&normalized);

    let collapsed: Vec<String> = body.split('\n').map(collapse_carriage_returns).collect();
    let mut out: Vec<String> = Vec::with_capacity(collapsed.len());
    let mut i = 0usize;

    while i < collapsed.len() {
        let line = &collapsed[i];
        if line.trim().is_empty() {
            let mut j = i + 1;
            while j < collapsed.len() && collapsed[j].trim().is_empty() {
                j += 1;
            }
            if j - i > 2 {
                out.push(String::new());
            } else {
                for l in &collapsed[i..j] {
                    out.push(l.clone());
                }
            }
            i = j;
            continue;
        }

        if is_critical_shell_line(line) {
            out.push(line.clone());
            i += 1;
            continue;
        }

        let mut j = i + 1;
        while j < collapsed.len() && collapsed[j] == *line {
            j += 1;
        }
        let run_len = j - i;
        if run_len >= 3 {
            out.push(line.clone());
            out.push(format!("... [重复 {} 次已折叠] ...", run_len - 1));
        } else {
            for l in &collapsed[i..j] {
                out.push(l.clone());
            }
        }
        i = j;
    }

    let mut cleaned = out.join("\n");
    if has_trailing_nl {
        cleaned.push('\n');
    }
    let saved = raw.len().saturating_sub(cleaned.len());
    (cleaned, saved)
}

fn noise_fold_enabled() -> bool {
    !matches!(
        std::env::var("GEMINI_SHELL_MCP_NOISE_FOLD")
            .unwrap_or_default()
            .trim()
            .to_ascii_lowercase()
            .as_str(),
        "0" | "false" | "off" | "no"
    )
}

fn is_critical_shell_line(line: &str) -> bool {
    if line.is_empty() {
        return false;
    }
    if line.contains("FAIL") || line.contains("ERROR") {
        return true;
    }
    let low = line.to_ascii_lowercase();
    if low.contains("panic:") || low.contains("fatal:") || low.contains("exit status") {
        return true;
    }
    FILE_LINE_RE.is_match(line)
}

fn collapse_carriage_returns(line: &str) -> String {
    if !line.contains('\r') {
        return line.to_string();
    }
    line.rsplit('\r')
        .find(|part| !part.is_empty())
        .unwrap_or("")
        .to_string()
}

fn is_probably_binary(bytes: &[u8]) -> bool {
    let sample = &bytes[..bytes.len().min(8192)];
    if sample.contains(&0) {
        return true;
    }
    std::str::from_utf8(sample).is_err() && sample.iter().filter(|&&b| b < 0x09).count() > 8
}

async fn read_capped<R: tokio::io::AsyncRead + Unpin>(
    reader: &mut R,
    out: &mut Vec<u8>,
    cap: usize,
) -> std::io::Result<()> {
    use tokio::io::AsyncReadExt;
    let mut chunk = [0u8; 8192];
    loop {
        let n = reader.read(&mut chunk).await?;
        if n == 0 {
            break;
        }
        let remain = cap.saturating_sub(out.len());
        if remain > 0 {
            out.extend_from_slice(&chunk[..n.min(remain)]);
        }
    }
    Ok(())
}

pub(crate) fn kill_process_group(pid: Option<u32>) {
    let Some(pid) = pid else { return };
    #[cfg(unix)]
    unsafe {
        let pgid = pid as libc::pid_t;
        let _ = libc::kill(-pgid, libc::SIGTERM);
        std::thread::sleep(Duration::from_millis(80));
        let _ = libc::kill(-pgid, libc::SIGKILL);
    }
    #[cfg(not(unix))]
    let _ = pid;
}

fn slice_utf8_prefix(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = max_bytes;
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    &s[..end]
}

fn slice_utf8_suffix(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut start = s.len() - max_bytes;
    while start < s.len() && !s.is_char_boundary(start) {
        start += 1;
    }
    &s[start..]
}

async fn run_rg_command(
    rg_bin: &Path,
    pattern: &str,
    target: &Path,
    glob: Option<&str>,
    case_insensitive: bool,
    max_results: usize,
) -> anyhow::Result<Vec<String>> {
    let mut cmd = tokio::process::Command::new(rg_bin);
    cmd.args(["--no-heading", "--line-number", "--color", "never"]);
    if case_insensitive {
        cmd.arg("-i");
    }
    if let Some(g) = glob {
        cmd.args(["--glob", g]);
    }
    cmd.arg("--").arg(pattern).arg(target);
    cmd.stdout(Stdio::piped()).stderr(Stdio::piped());

    let out = tokio::time::timeout(Duration::from_secs(SHELL_MCP_RG_TIMEOUT_SEC), cmd.output())
        .await
        .map_err(|_| anyhow::anyhow!("rg search timed out"))??;

    // rg returns exit code 1 when no matches found
    if !out.status.success() && out.status.code() != Some(1) {
        anyhow::bail!("{}", String::from_utf8_lossy(&out.stderr).trim());
    }
    let stdout = String::from_utf8_lossy(&out.stdout);
    Ok(stdout
        .lines()
        .filter(|l| !l.is_empty())
        .take(max_results)
        .map(ToString::to_string)
        .collect())
}

fn fallback_regex_search(
    pattern: &str,
    target: &Path,
    glob: Option<&str>,
    case_insensitive: bool,
    max_results: usize,
) -> anyhow::Result<Vec<String>> {
    let regex_pat = if case_insensitive {
        format!("(?i){pattern}")
    } else {
        pattern.to_string()
    };
    let re = Regex::new(&regex_pat)?;
    let glob_re = glob.map(glob_to_regex).transpose()?;
    let mut results = Vec::new();
    walk_search(target, &re, glob_re.as_ref(), max_results, &mut results);
    Ok(results)
}

fn glob_to_regex(glob: &str) -> anyhow::Result<Regex> {
    let mut pat = String::from("^");
    for ch in glob.chars() {
        match ch {
            '*' => pat.push_str(".*"),
            '?' => pat.push('.'),
            '.' | '+' | '(' | ')' | '|' | '^' | '$' | '{' | '}' | '[' | ']' | '\\' => {
                pat.push('\\');
                pat.push(ch);
            }
            c => pat.push(c),
        }
    }
    pat.push('$');
    Ok(Regex::new(&pat)?)
}

fn walk_search(
    path: &Path,
    re: &Regex,
    glob_re: Option<&Regex>,
    max_results: usize,
    out: &mut Vec<String>,
) {
    if out.len() >= max_results {
        return;
    }
    if path.is_file() {
        if let Some(gre) = glob_re {
            let fname = path.file_name().and_then(|s| s.to_str()).unwrap_or("");
            if !gre.is_match(fname) {
                return;
            }
        }
        let Ok(bytes) = fs::read(path) else { return };
        if is_probably_binary(&bytes) {
            return;
        }
        let text = String::from_utf8_lossy(&bytes);
        for (idx, line) in text.lines().enumerate() {
            if re.is_match(line) {
                out.push(format!("{}:{}:{}", path.display(), idx + 1, line));
                if out.len() >= max_results {
                    return;
                }
            }
        }
        return;
    }
    if let Ok(entries) = fs::read_dir(path) {
        for ent in entries.filter_map(|e| e.ok()) {
            let name = ent.file_name().to_string_lossy().into_owned();
            if name == ".git" || name == "target" || name == "node_modules" {
                continue;
            }
            walk_search(&ent.path(), re, glob_re, max_results, out);
            if out.len() >= max_results {
                return;
            }
        }
    }
}

fn resolve_shell_mcp_log_root() -> PathBuf {
    if let Ok(raw) = std::env::var("GEMINI_SHELL_MCP_LOG_DIR") {
        let t = raw.trim();
        if !t.is_empty() {
            return expand_tilde(t);
        }
    }
    std::env::temp_dir().join("gemini-shell-mcp-logs")
}

fn resolve_shell_mcp_metrics_path() -> Option<PathBuf> {
    if let Ok(raw) = std::env::var("GEMINI_SHELL_MCP_METRICS_PATH") {
        let t = raw.trim();
        if matches!(
            t.to_ascii_lowercase().as_str(),
            "off" | "0" | "false" | "none"
        ) {
            return None;
        }
        if !t.is_empty() {
            return Some(expand_tilde(t));
        }
    }
    Some(data_dir().join("dock").join("state").join("mcp_tool_metrics.jsonl"))
}
