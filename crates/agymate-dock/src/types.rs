//! Core data structures, constants, exit codes, and validators for `agymate-dock`.

use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::BTreeMap;
use std::path::{Component, Path, PathBuf};
use std::sync::LazyLock;

/// Hard concurrency ceiling enforced by macOS `/Applications/Gemini.app`.
pub const GEMINI_APP_MAX_RUNNING_TASKS: usize = 15;
pub const ENV_DOCK_MAX_RUNNING: &str = "AGYMATE_DOCK_MAX_RUNNING";

/// Standard exit codes compatible with GeminiDock / AgyMate Dock conventions.
pub const EXIT_OK: i32 = 0;
pub const EXIT_BAD_ARGS: i32 = 2;
pub const EXIT_NO_ACCESSIBILITY: i32 = 10;
pub const EXIT_APP_UNAVAILABLE: i32 = 11;
pub const EXIT_TASK_MODE_FAILED: i32 = 12;
pub const EXIT_MOUNT_OR_POOL_FAILED: i32 = 13;
pub const EXIT_SEND_FAILED: i32 = 14;
pub const EXIT_HELPER_ERROR: i32 = 15;
pub const EXIT_CONTINUE_EXHAUSTED: i32 = 16;
pub const EXIT_NEEDS_ATTENTION: i32 = 17;
pub const EXIT_CONV_UNHEALTHY: i32 = 18;
pub const EXIT_CONV_LOST: i32 = 19;
pub const EXIT_OFFLOAD_DISABLED: i32 = 20;
pub const EXIT_SLOTS_FULL: i32 = 21;
pub const EXIT_TIMEOUT: i32 = 124;
pub const EXIT_INTERRUPTED: i32 = 130;

/// Offload mode constants.
pub const OFFLOAD_MODE_AUTO: &str = "auto";
pub const OFFLOAD_MODE_ON: &str = "on";
pub const OFFLOAD_MODE_OFF: &str = "off";

/// Slot overflow policy constants.
pub const OVERFLOW_POLICY_FALLBACK: &str = "fallback";
pub const OVERFLOW_POLICY_QUEUE: &str = "queue";

/// Backend identifiers.
pub const BACKEND_AUTO: &str = "auto";
pub const BACKEND_DESKTOP: &str = "gemini-app";
pub const BACKEND_WINDOWS_UIA: &str = "windows-uia";
pub const BACKEND_GEMINI_CLI: &str = "gemini-cli";
pub const BACKEND_CLAUDE: &str = "claude";
pub const BACKEND_CODEX: &str = "codex";
pub const BACKEND_API: &str = "api";

/// Pool & scheduling defaults.
pub const DEFAULT_TIMEOUT_MIN: f64 = 15.0;
pub const DEFAULT_POLL_SEC: f64 = 0.5;
pub const RESERVE_SECONDS: f64 = 15.0 * 60.0;
pub const MAX_RESERVED_PER_MOUNT: usize = 8;
pub const MAX_IDLE_CONVS_PER_MOUNT: usize = 3;
pub const MIN_IDLE_CONVS_PER_MOUNT: usize = 1;
pub const MAX_CONV_TITLE_CHARS: usize = 28;
pub const DEFAULT_BATCH_MAX_CONCURRENT: usize = 4;
pub const LOCK_QUEUE_POLL_MS: u64 = 50;
pub const LOCK_TICKET_GRACE_SEC: f64 = 0.5;
pub const FAILURE_STREAK_THRESHOLD: usize = 3;
pub const MAX_QUALITY_FOLLOWUPS: usize = 2;
pub const EXTEND_ACTIVE_WINDOW_SEC: f64 = 600.0;
pub const EXTEND_STEP_SEC: f64 = 1800.0;
pub const MAX_TIMEOUT_MULTIPLIER: f64 = 3.0;
pub const MAX_STEER_MESSAGE_CHARS: usize = 4000;

static VALID_SAFE_ID_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$").unwrap());

/// Returns the active global running-task ceiling clamped to `[1, 15]`.
pub fn global_max_running_tasks() -> usize {
    match std::env::var(ENV_DOCK_MAX_RUNNING)
        .ok()
        .and_then(|v| v.trim().parse::<usize>().ok())
    {
        Some(v) => v.clamp(1, GEMINI_APP_MAX_RUNNING_TASKS),
        None => GEMINI_APP_MAX_RUNNING_TASKS,
    }
}

/// Clamps concurrency to `[1, 15]`, applying `default_val` when `n == 0`.
pub fn clamp_max_concurrent(n: usize, default_val: usize) -> usize {
    let base = if n == 0 { default_val.max(1) } else { n };
    base.clamp(1, GEMINI_APP_MAX_RUNNING_TASKS)
}

pub fn normalize_offload_mode(raw: &str) -> &'static str {
    match raw.trim().to_ascii_lowercase().as_str() {
        "on" => OFFLOAD_MODE_ON,
        "off" => OFFLOAD_MODE_OFF,
        _ => OFFLOAD_MODE_AUTO,
    }
}

pub fn normalize_overflow_policy(raw: &str) -> &'static str {
    match raw.trim().to_ascii_lowercase().as_str() {
        "queue" => OVERFLOW_POLICY_QUEUE,
        _ => OVERFLOW_POLICY_FALLBACK,
    }
}

pub fn normalize_backend(raw: &str) -> String {
    match raw.trim().to_ascii_lowercase().as_str() {
        "" | "auto" => BACKEND_AUTO.to_string(),
        "desktop" | "gemini" | "gemini-app" | "gemini_app" | "app" | "ax" => {
            BACKEND_DESKTOP.to_string()
        }
        "win" | "windows" | "windows-uia" | "windows_uia" | "uia" => {
            BACKEND_WINDOWS_UIA.to_string()
        }
        "cli" | "gemini-cli" | "gemini_cli" => BACKEND_GEMINI_CLI.to_string(),
        "claude" | "claude-code" | "claude_code" => BACKEND_CLAUDE.to_string(),
        "codex" | "codex-cli" | "codex_cli" => BACKEND_CODEX.to_string(),
        "api" | "rest" | "gemini-api" | "gemini_api" => BACKEND_API.to_string(),
        other => other.to_string(),
    }
}

pub fn is_desktop_backend(backend: &str) -> bool {
    let norm = normalize_backend(backend);
    norm == BACKEND_AUTO || norm == BACKEND_DESKTOP || norm == BACKEND_WINDOWS_UIA
}

pub fn is_non_desktop_backend(backend: &str) -> bool {
    !is_desktop_backend(backend)
}

pub fn is_valid_sidebar_conv_id(cid: &str) -> bool {
    let s = cid.trim();
    if !s.starts_with("sidebar.conversation.") {
        return false;
    }
    let suffix = &s["sidebar.conversation.".len()..];
    !suffix.is_empty() && !suffix.chars().any(char::is_whitespace)
}

pub fn validate_safe_id(kind: &str, id: &str) -> anyhow::Result<()> {
    let s = id.trim();
    if s.is_empty() || s.contains('\0') || !VALID_SAFE_ID_RE.is_match(s) {
        anyhow::bail!("invalid {kind} id: {id:?}");
    }
    if s == "." || s == ".." || s.contains("..") || s.contains('/') || s.contains('\\') {
        anyhow::bail!("unsafe path characters in {kind} id: {id:?}");
    }
    Ok(())
}

pub fn validate_guardian_mode(mode: &str) -> anyhow::Result<()> {
    match mode.trim() {
        "strict" | "balanced" | "auto" | "off" | "all" | "managed" | "pause" => Ok(()),
        other => anyhow::bail!("invalid guardian mode {other:?}"),
    }
}

pub fn validate_guardian_scope(scope: &str) -> anyhow::Result<()> {
    match scope.trim() {
        "all" | "managed" | "pause" => Ok(()),
        other => anyhow::bail!("invalid guardian scope {other:?} (expected: all|managed|pause)"),
    }
}

pub fn validate_steer_message(msg: &str) -> anyhow::Result<()> {
    if msg.trim().is_empty() {
        anyhow::bail!("steer message must not be empty");
    }
    if msg.contains('\0') {
        anyhow::bail!("steer message must not contain NUL bytes");
    }
    if msg.chars().count() > MAX_STEER_MESSAGE_CHARS {
        anyhow::bail!(
            "steer message exceeds maximum length of {MAX_STEER_MESSAGE_CHARS} characters"
        );
    }
    Ok(())
}

pub fn is_terminal_task_status(status: &str) -> bool {
    matches!(
        status.trim().to_ascii_lowercase().as_str(),
        "done" | "failed" | "timeout" | "cancelled" | "canceled" | "exited" | "overflow" | "fallback"
    )
}

/// Checks if a PID is alive on Unix/Windows.
pub fn pid_alive(pid: i32) -> bool {
    if pid <= 0 {
        return false;
    }
    #[cfg(unix)]
    {
        // SAFETY: kill(pid, 0) only probes process existence without sending a signal.
        let rc = unsafe { libc::kill(pid as libc::pid_t, 0) };
        if rc == 0 {
            return true;
        }
        let err = std::io::Error::last_os_error();
        matches!(err.raw_os_error(), Some(libc::EPERM))
    }
    #[cfg(not(unix))]
    {
        let _ = pid;
        false
    }
}

/// Canonicalizes a path cleanly (expanding `~`, falling back to lexical normalization if non-existent).
pub fn canonical_path(raw: &str) -> PathBuf {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return PathBuf::new();
    }
    let expanded = agymate_core::paths::expand_tilde(trimmed);
    let abs = if expanded.is_absolute() {
        expanded
    } else if let Ok(cwd) = std::env::current_dir() {
        cwd.join(expanded)
    } else {
        expanded
    };
    std::fs::canonicalize(&abs).unwrap_or_else(|_| lexical_normalize(&abs))
}

pub fn lexical_normalize(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for comp in path.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            other => out.push(other.as_os_str()),
        }
    }
    out
}

/// Resolves `parts` under `base` and guarantees the resulting path stays strictly contained within `base`.
pub fn resolve_contained_path(base: &Path, parts: &[&str]) -> anyhow::Result<PathBuf> {
    let canon_base = std::fs::canonicalize(base).unwrap_or_else(|_| lexical_normalize(base));
    let mut target = canon_base.clone();
    for part in parts {
        if part.contains('\0') {
            anyhow::bail!("path component contains NUL byte");
        }
        target.push(part);
    }
    let normalized = lexical_normalize(&target);
    if !normalized.starts_with(&canon_base) {
        anyhow::bail!(
            "path escapes base directory: {} not inside {}",
            normalized.display(),
            canon_base.display()
        );
    }
    if normalized.exists() {
        let resolved = std::fs::canonicalize(&normalized)?;
        if !resolved.starts_with(&canon_base) {
            anyhow::bail!(
                "resolved symlink path escapes base directory: {}",
                resolved.display()
            );
        }
        return Ok(resolved);
    }
    Ok(normalized)
}

pub fn truncate_chars(s: &str, max_chars: usize) -> String {
    let trimmed = s.trim();
    if trimmed.chars().count() <= max_chars {
        trimmed.to_string()
    } else {
        trimmed.chars().take(max_chars).collect()
    }
}

pub fn round2(v: f64) -> f64 {
    (v * 100.0).round() / 100.0
}

pub fn now_unix_f64() -> f64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

pub fn now_local_iso() -> String {
    chrono::Local::now().format("%Y-%m-%dT%H:%M:%S").to_string()
}

pub fn is_task_limit_reached_error(resp: &HelperResponse, err_text: &str) -> bool {
    if resp.task_limit_reached {
        return true;
    }
    let candidates = [
        resp.error.as_str(),
        resp.message.as_str(),
        resp.limit_hint.as_str(),
        err_text,
    ];
    for raw in candidates {
        let s = raw.trim();
        if s.is_empty() {
            continue;
        }
        if s.contains("当前正在运行的任务过多")
            || s.contains("上限：15")
            || s.contains("上限:15")
            || s.contains("上限: 15")
            || s.contains("请等待部分任务完成后再启动新任务")
        {
            return true;
        }
        let low = s.to_ascii_lowercase();
        if low.contains("too many running tasks")
            || low.contains("limit: 15")
            || low.contains("limit:15")
            || low.contains("maximum number of running tasks")
            || low.contains("task_limit_reached")
        {
            return true;
        }
    }
    false
}

/// Live offload mode & slot capacity snapshot returned by `grun mode --json`.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DockModeStatus {
    pub offload_mode: String,
    pub slot_overflow_policy: String,
    pub app_running: bool,
    pub effective_target: String, // "gemini_app" | "native"
    pub reason: String,
    pub slots_running: usize,
    pub slots_max: usize,
    pub slots_available: usize,
}

/// Decision emitted by `evaluate_offload_gate` and `evaluate_slot_gate`.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct GateDecision {
    pub allowed: bool,
    pub exit_code: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub message: String,
    pub slots_running: usize,
    pub slots_max: usize,
    pub slots_available: usize,
}

impl GateDecision {
    pub fn allow(slots_running: usize, slots_max: usize) -> Self {
        let slots_available = slots_max.saturating_sub(slots_running);
        Self {
            allowed: true,
            exit_code: EXIT_OK,
            fallback_action: String::new(),
            fallback_reason: String::new(),
            message: String::new(),
            slots_running,
            slots_max,
            slots_available,
        }
    }

    pub fn into_blocked_error(self) -> Option<DispatchBlockedError> {
        if self.allowed {
            None
        } else {
            Some(DispatchBlockedError {
                exit_code: self.exit_code,
                fallback_action: self.fallback_action,
                fallback_reason: self.fallback_reason,
                slots_running: self.slots_running,
                slots_max: self.slots_max,
                slots_available: self.slots_available,
                overflow_items: Vec::new(),
                message: self.message,
            })
        }
    }
}

/// Structured error when offload gate or 15-slot cap blocks desktop dispatch.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DispatchBlockedError {
    pub exit_code: i32,
    pub fallback_action: String,
    pub fallback_reason: String,
    pub slots_running: usize,
    pub slots_max: usize,
    pub slots_available: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub overflow_items: Vec<String>,
    pub message: String,
}

impl std::fmt::Display for DispatchBlockedError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}", self.message)
    }
}

impl std::error::Error for DispatchBlockedError {}

/// Options for running a single dock task.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RunOptions {
    pub dir: String,
    #[serde(default)]
    pub brief_path: String,
    #[serde(default)]
    pub brief_text: String,
    #[serde(default)]
    pub conv_id: String,
    #[serde(default)]
    pub conv_title: String,
    #[serde(default)]
    pub line: String,
    #[serde(default)]
    pub app_tag: String,
    #[serde(default)]
    pub batch_id: String,
    #[serde(default)]
    pub profile: String,
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub backend: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub requested_tier: String,
    #[serde(default)]
    pub tool: String,
    #[serde(default)]
    pub notebook: String,
    #[serde(default)]
    pub gem: String,
    #[serde(default)]
    pub attachments: Vec<String>,
    #[serde(default)]
    pub timeout_min: f64,
    #[serde(default)]
    pub poll_sec: f64,
    #[serde(default)]
    pub quality_gate: bool,
    #[serde(default)]
    pub force_offload: bool,
    #[serde(default)]
    pub on_full: String,
    #[serde(default)]
    pub managed_by_hub: bool,
    #[serde(default)]
    pub ephemeral: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ChatOptions {
    pub dir: String,
    pub prompt: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub tool: String,
    #[serde(default)]
    pub attachments: Vec<String>,
    #[serde(default)]
    pub timeout_min: f64,
    #[serde(default)]
    pub ephemeral: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MediaOptions {
    pub kind: String,
    pub prompt: String,
    #[serde(default)]
    pub out_dir: String,
    #[serde(default)]
    pub dir: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub tool: String,
    #[serde(default)]
    pub timeout_min: f64,
    #[serde(default)]
    pub ephemeral: bool,
}

/// Artifacts produced by a task under `<project>/.gemini-task/<task_id>/`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TaskArtifacts {
    pub task_dir: String,
    pub brief_path: String,
    pub result_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub steer_path: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub downloaded_files: Vec<String>,
}

/// Final outcome of a dock run / chat / media execution.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RunResult {
    pub exit_code: i32,
    #[serde(default)]
    pub task_id: String,
    #[serde(default)]
    pub conv_id: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub app_state: String,
    #[serde(default)]
    pub mount_dir: String,
    #[serde(default)]
    pub result_path: String,
    #[serde(default)]
    pub result_text: String,
    #[serde(default)]
    pub elapsed_sec: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state_file: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub downloaded_files: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub artifacts: Option<TaskArtifacts>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_reason: String,
}

/// Persisted per-task state at `<stateDir>/tasks/<task_id>-<pid>.json` (wire-compatible snake_case).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct TaskRecord {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub line: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_tag: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
    pub task_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub batch_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub profile: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub notebook: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub gem: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub attachments: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub requested_tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub resolved_tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub actual_model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_from: String,
    pub pid: i32,
    pub status: String,
    #[serde(default)]
    pub app_state: String,
    #[serde(default)]
    pub continue_count: usize,
    #[serde(default)]
    pub steered: usize,
    #[serde(default)]
    pub extended: usize,
    #[serde(default)]
    pub quality_followups: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub quality_issues: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_checked_at: String,
    #[serde(default)]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub project_dir: String,
    #[serde(default)]
    pub mount_dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief_src: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief_copy: String,
    #[serde(default)]
    pub result_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub prompt: String,
    #[serde(default)]
    pub timeout_min: f64,
    #[serde(default)]
    pub started_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
    #[serde(default)]
    pub started_ts: f64,
    #[serde(default)]
    pub queued_at: f64,
    #[serde(default)]
    pub dispatched_at: f64,
    #[serde(default)]
    pub deadline_ts: f64,
    #[serde(default)]
    pub queue_seconds: f64,
    #[serde(default)]
    pub dispatch_seconds: f64,
    #[serde(default)]
    pub generate_seconds: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub elapsed_sec: Option<f64>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub folder_mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dispatch_mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub exit_code: Option<i32>,
    #[serde(default)]
    pub managed_by_hub: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub steer_file: String,
    #[serde(skip)]
    pub state_file: String,
}

/// Conversation pool lease entry stored in `conv_pool.json`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct PoolEntry {
    pub mount_dir: String,
    pub status: String, // "idle" | "busy"
    #[serde(default)]
    pub busy_pid: i32,
    #[serde(default)]
    pub task_id: String,
    #[serde(default)]
    pub turns: usize,
    #[serde(default)]
    pub last_used_ts: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_done: Option<bool>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_outcome: String,
    #[serde(default)]
    pub reserved_until: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_tag: String,
}

/// `conv_pool.json` root document.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct PoolState {
    #[serde(default)]
    pub conversations: BTreeMap<String, PoolEntry>,
}

/// Enriched view of a pool slot for API/UI/MCP.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PoolSlotView {
    pub conv_id: String,
    pub mount_dir: String,
    pub status: String,
    pub raw_status: String,
    pub busy_pid: i32,
    pub task_id: String,
    pub turns: usize,
    pub last_used_ts: f64,
    pub reserved_until: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_outcome: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PoolSummary {
    pub total: usize,
    pub idle: usize,
    pub busy: usize,
    pub reserved: usize,
    pub unhealthy: usize,
    pub slots: Vec<PoolSlotView>,
}

/// One JSONL record in `conv_ledger.jsonl` (strictly `sidebar.conversation.*`).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct LedgerEntry {
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub task_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub status: String,
    #[serde(default = "default_true_opt", skip_serializing_if = "Option::is_none")]
    pub owned_by_geminidock: Option<bool>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
}

fn default_true_opt() -> Option<bool> {
    Some(true)
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ManagedConvRecord {
    pub conv_id: String,
    pub task_id: String,
    pub dir: String,
    pub mode: String,
    pub status: String,
    pub model: String,
    pub owned: bool,
    pub deleted: bool,
    pub last_active_ts: i64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BatchConvStatus {
    #[serde(default)]
    pub conv_found: bool,
    #[serde(default)]
    pub in_progress: bool,
    #[serde(default)]
    pub needs_attention: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sidebar_desc: String,
    #[serde(default)]
    pub rate_limited: bool,
}

/// JSON output emitted by macOS `gemini-ax-helper` or Windows UIA helper.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct HelperResponse {
    #[serde(default)]
    pub ok: bool,
    #[serde(default)]
    pub code: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub message: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default)]
    pub timeout: bool,
    #[serde(default)]
    pub lock_busy: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub folder_mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mount_dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub target_dir: String,
    #[serde(default)]
    pub foreground_sec: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub prev_app: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub window_title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub trusted: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub gemini_running: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub gemini_installed: Option<bool>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub connected_folders: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub active_user_alias: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dispatch_mode: String,
    #[serde(default)]
    pub pool_all_busy: bool,
    #[serde(default)]
    pub conv_found: bool,
    #[serde(default)]
    pub in_progress: bool,
    #[serde(default)]
    pub needs_attention: bool,
    #[serde(default)]
    pub sidebar_busy: bool,
    #[serde(default)]
    pub has_stop_button: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sidebar_desc: String,
    #[serde(default)]
    pub continued: bool,
    #[serde(default)]
    pub stopped: bool,
    #[serde(default)]
    pub renamed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_tier: String,
    #[serde(default)]
    pub model_readable: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reply_text: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub downloaded_files: Vec<String>,
    #[serde(default)]
    pub approved_count: usize,
    #[serde(default)]
    pub blocked_count: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub approvals: Vec<Value>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub available_models: Vec<String>,
    #[serde(default)]
    pub rate_limited: bool,
    #[serde(default)]
    pub task_limit_reached: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub limit_hint: String,
    #[serde(default)]
    pub dry_run: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub matched: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub missing: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub deleted: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub skipped_busy: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub failed: Vec<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub conversations: BTreeMap<String, BatchConvStatus>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub extra: BTreeMap<String, Value>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PlatformInfo {
    pub os: String,
    pub arch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub macos_version: String,
    pub supported: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub unsupported_msg: String,
    pub app_path: String,
    pub app_installed: bool,
    pub app_running: bool,
    #[serde(default)]
    pub app_uptime_sec: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub swiftc_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub helper_path: String,
    pub helper_built: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DockHealthView {
    pub paused: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pause_reason: String,
    pub recent_failures: usize,
    pub restart_count: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DockSnapshot {
    pub state_dir: String,
    pub checked_at: i64,
    pub platform: PlatformInfo,
    pub mode_status: DockModeStatus,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub active_user_alias: String,
    pub pool: PoolSummary,
    pub health: DockHealthView,
    pub queued_tasks: Vec<TaskRecord>,
    pub running_tasks: Vec<TaskRecord>,
    pub recent_tasks: Vec<TaskRecord>,
}

impl Default for DockModeStatus {
    fn default() -> Self {
        Self {
            offload_mode: OFFLOAD_MODE_AUTO.to_string(),
            slot_overflow_policy: OVERFLOW_POLICY_FALLBACK.to_string(),
            app_running: false,
            effective_target: "native".to_string(),
            reason: "app_not_running".to_string(),
            slots_running: 0,
            slots_max: GEMINI_APP_MAX_RUNNING_TASKS,
            slots_available: GEMINI_APP_MAX_RUNNING_TASKS,
        }
    }
}

/// Batch spec types.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BatchTaskSpec {
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief_text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub topic: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub report_path: String,
    #[serde(default)]
    pub timeout: f64,
    #[serde(default)]
    pub poll: f64,
    #[serde(default)]
    pub quality_gate: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub backend: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub profile: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub notebook: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub gem: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub attachments: Vec<String>,
    #[serde(default)]
    pub worktree: bool,
    #[serde(default, rename = "tier", skip_serializing_if = "String::is_empty")]
    pub requested_tier: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BatchSpec {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub batch_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub out_dir: String,
    #[serde(default)]
    pub max_concurrent: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub on_full: String,
    pub tasks: Vec<BatchTaskSpec>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BatchTaskRecord {
    pub task_id: String,
    #[serde(default)]
    pub pid: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo_root: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub worktree_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub branch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub topic: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub report_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub result_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state_file: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BatchManifest {
    pub batch_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub out_dir: String,
    pub created_at: String,
    #[serde(default)]
    pub max_concurrent: usize,
    pub tasks: Vec<BatchTaskRecord>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_reason: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub overflow_tasks: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub overflow_notice: String,
    #[serde(default)]
    pub slots_running: usize,
    #[serde(default)]
    pub slots_max: usize,
    #[serde(default)]
    pub slots_available: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BatchTaskStatus {
    pub task_id: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub result_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default)]
    pub elapsed_sec: f64,
    #[serde(default)]
    pub pid: i32,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BatchStatus {
    pub batch_id: String,
    pub status: String, // running | done | partial | failed
    pub total: usize,
    pub done: usize,
    pub active: usize,
    pub failed: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    pub tasks: Vec<BatchTaskStatus>,
}

/// Swarm DAG types.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SwarmTask {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub brief_text: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub depends_on: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub owned_paths: Vec<String>,
    #[serde(default)]
    pub worktree: bool,
    #[serde(default)]
    pub chat_mode: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub backend: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub profile: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tier: String,
    #[serde(default)]
    pub timeout: f64,
    #[serde(default)]
    pub quality_gate: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub notebook: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub gem: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub attachments: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub review: Option<Value>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SwarmPlan {
    pub goal: String,
    pub project_root: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub base_branch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub backend: String,
    #[serde(default)]
    pub max_concurrent: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub on_full: String,
    pub tasks: Vec<SwarmTask>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SwarmNodeState {
    pub id: String,
    pub status: String, // pending | running | done | failed | needs_human | overflow
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub task_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub branch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub worktree_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub result_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub started_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
    #[serde(default)]
    pub elapsed_sec: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SwarmState {
    pub run_id: String,
    pub goal: String,
    pub project_root: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub started_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_reason: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub overflow_nodes: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub overflow_notice: String,
    #[serde(default)]
    pub slots_running: usize,
    #[serde(default)]
    pub slots_max: usize,
    #[serde(default)]
    pub slots_available: usize,
    pub plan: SwarmPlan,
    pub nodes: BTreeMap<String, SwarmNodeState>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SwarmBoardEvent {
    pub seq: usize,
    pub ts: String,
    pub author: String,
    pub kind: String,
    pub message: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub task_id: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SwarmMergeResult {
    pub run_id: String,
    pub dry_run: bool,
    pub merged_nodes: Vec<String>,
    pub skipped_nodes: Vec<String>,
    pub verified: bool,
    pub rolled_back: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

/// Guardian & Fleet telemetry types.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GuardianPolicyState {
    pub path: String,
    pub exists: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub raw_mode: String,
    pub effective_mode: String,
    pub helper_mode: String, // "all" | "managed" | "pause"
    pub allow_auto_approve: bool,
    pub fail_closed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub policy: Option<Value>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetApprovalEvent {
    pub timestamp: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub iso_timestamp: String,
    pub decision: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub category: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GuardianSnapshot {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mode: String,
    pub policy_exists: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub policy_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub policy: Option<Value>,
    #[serde(default)]
    pub fail_closed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub policy_error: String,
    pub launch_agent_installed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub launch_agent_path: String,
    pub running: bool,
    #[serde(default)]
    pub pid: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state: String,
    #[serde(default)]
    pub trusted: bool,
    #[serde(default)]
    pub ax_observer_active: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_sweep_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
    pub approved_count: usize,
    pub blocked_count: usize,
    pub total_count: usize,
    pub recent_approvals: Vec<FleetApprovalEvent>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetWindowStats {
    pub total_runs: usize,
    pub done_count: usize,
    pub failed_count: usize,
    pub success_rate: f64,
    pub avg_latency_sec: f64,
    pub fallback_count: usize,
    pub model_distribution: BTreeMap<String, usize>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub profile_distribution: BTreeMap<String, usize>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetTask {
    pub task_id: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub requested_tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub resolved_tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub actual_model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fallback_from: String,
    pub elapsed_sec: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub profile: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub conv_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub batch_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default)]
    pub exit_code: i32,
    #[serde(default)]
    pub pid: i32,
    #[serde(default)]
    pub timestamp: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub iso_timestamp: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetBatch {
    pub batch_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    pub total: usize,
    pub done: usize,
    pub active: usize,
    pub failed: usize,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetSwarm {
    pub run_id: String,
    pub status: String,
    pub total_nodes: usize,
    pub done_nodes: usize,
    pub active_nodes: usize,
    pub failed_nodes: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetToolchain {
    pub installed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub bin_dir: String,
    pub commands: BTreeMap<String, String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalSkillItem {
    pub name: String,
    pub path: String,
    pub source: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FleetSnapshot {
    pub ok: bool,
    pub available: bool,
    pub state_dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub native_state_dir: String,
    pub generated_at: i64,
    pub active_count: usize,
    pub active_tasks: Vec<FleetTask>,
    pub window24h: FleetWindowStats,
    pub window7d: FleetWindowStats,
    pub total_runs24h: usize,
    pub total_runs7d: usize,
    pub success_rate: f64,
    pub avg_latency_sec: f64,
    pub fallback_count: usize,
    pub model_distribution: BTreeMap<String, usize>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub profile_distribution: BTreeMap<String, usize>,
    pub recent_tasks: Vec<FleetTask>,
    pub active_batches: Vec<FleetBatch>,
    pub recent_batches: Vec<FleetBatch>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub active_swarms: Vec<FleetSwarm>,
    #[serde(default)]
    pub ledger_conv_count: usize,
    #[serde(default)]
    pub malformed_lines: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub skills: Vec<LocalSkillItem>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub toolchain: Option<FleetToolchain>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub guardian: Option<GuardianSnapshot>,
}

/// GC options and result.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GCOptions {
    pub max_age_hours: u64,
    pub keep: usize,
    pub sidebar: bool,
    pub dry_run: bool,
}

impl Default for GCOptions {
    fn default() -> Self {
        Self {
            max_age_hours: 72,
            keep: 50,
            sidebar: false,
            dry_run: false,
        }
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GCResult {
    pub dry_run: bool,
    pub state_dir: String,
    pub removed_tasks: usize,
    pub removed_batches: usize,
    pub removed_logs: usize,
    pub kept_tasks: usize,
    pub kept_batches: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub removed_files: Vec<String>,
    #[serde(default)]
    pub sidebar_enabled: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sidebar_candidates: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sidebar_deleted: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sidebar_missing: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sidebar_skipped_busy: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sidebar_failed: Vec<String>,
    #[serde(default)]
    pub sidebar_protected: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sidebar_error: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DeleteConversationsResult {
    pub dry_run: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub requested: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub matched: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub missing: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub deleted: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub skipped_busy: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub failed: Vec<String>,
}

/// Performance report & metrics types.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LatencyStats {
    pub count: usize,
    pub p50: f64,
    pub p90: f64,
    pub avg: f64,
    pub max: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReasonCount {
    pub reason: String,
    pub count: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PerfRecommendation {
    pub priority: String,
    pub area: String,
    pub title: String,
    pub evidence: String,
    pub action: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PerfReport {
    pub generated_at: String,
    pub window_hours: u64,
    pub state_dir: String,
    pub total_tasks: usize,
    pub done_tasks: usize,
    pub failed_tasks: usize,
    pub success_rate: f64,
    pub elapsed_sec: LatencyStats,
    pub dispatch_sec: LatencyStats,
    pub lock_wait_sec: LatencyStats,
    pub lock_hold_sec: LatencyStats,
    pub helper_calls: usize,
    pub helper_error_rate: f64,
    pub mcp_total_calls: usize,
    pub mcp_error_rate: f64,
    pub top_errors: Vec<ReasonCount>,
    pub recommendations: Vec<PerfRecommendation>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct LockHoldEntry {
    pub ts: f64,
    pub pid: u32,
    pub action: String,
    pub priority: u8,
    pub wait_sec: f64,
    pub hold_sec: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct HelperMetric {
    pub ts: f64,
    pub subcmd: String,
    pub duration_sec: f64,
    pub ok: bool,
    pub timeout: bool,
    pub code: i32,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AppHealthState {
    #[serde(default)]
    pub last_restart_ts: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_restart_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_restart_reason: String,
    #[serde(default)]
    pub last_restart_ok: bool,
    #[serde(default)]
    pub restart_count: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct FailureStreakLedger {
    #[serde(default)]
    pub recent: Vec<Vec<String>>,
    #[serde(default)]
    pub paused: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct PauseReceipt {
    pub reason: String,
    pub at: String,
}
