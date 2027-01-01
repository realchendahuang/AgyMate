//! Antigravity lifecycle hooks installation, stdin ingestion, and in-memory live session tracking.

use agymate_core::binary::{is_desktop_app_executable, resolve_cli_binary};
use agymate_core::config::Config;
use agymate_core::paths::{host_home_dir, read_hub_token, write_bytes_atomic};
use agymate_rpc::TrajectorySummary;
use anyhow::{Context, Result};
use chrono::Utc;
use reqwest::Client;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value, json};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::Duration;

const HOOK_INGEST_TIMEOUT: Duration = Duration::from_millis(100);

/// Hook event payload received on stdin from Antigravity or posted to `/api/hooks/ingest`.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct EventPayload {
    #[serde(default, alias = "hookEventName", alias = "hook_event_name", alias = "event_name")]
    pub event: String,
    #[serde(
        default,
        alias = "conversationId",
        alias = "conversation_id",
        alias = "cascade_id",
        alias = "sessionId",
        alias = "session_id"
    )]
    pub cascade_id: String,
    #[serde(default, alias = "instance_id")]
    pub instance_id: String,
    #[serde(default, alias = "cwd", alias = "workspace_path")]
    pub workspace: String,
    #[serde(default)]
    pub workspace_paths: Vec<String>,
    #[serde(default, alias = "toolName", alias = "tool_name")]
    pub tool: String,
    #[serde(default)]
    pub tool_call: Option<ToolCallPayload>,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub error: String,
    #[serde(default)]
    pub fully_idle: bool,
    #[serde(default)]
    pub timestamp: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ToolCallPayload {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
}

/// Live session state maintained by [`SessionTracker`].
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct LiveSession {
    pub cascade_id: String,
    pub instance_id: String,
    pub workspace: String,
    /// `"running" | "waiting_approval" | "idle" | "error"`
    pub status: String,
    pub started_at: String,
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_event: String,
}

fn has_profile_layout(dir: &Path) -> bool {
    dir.join("profile.json").is_file() || dir.join("data").is_dir() || dir.join("home").is_dir()
}

/// Collects all `hooks.json` target paths for `host_home` and every profile inside `profiles_dir`.
pub fn collect_hook_targets(host_home: &Path, profiles_dir: &Path) -> Vec<PathBuf> {
    let mut seen = HashSet::new();
    let mut targets = Vec::new();

    let mut push_home = |home: PathBuf| {
        let p = home.join(".gemini").join("config").join("hooks.json");
        if seen.insert(p.clone()) {
            targets.push(p);
        }
    };

    if !host_home.as_os_str().is_empty() {
        push_home(host_home.to_path_buf());
    }

    if let Ok(entries) = fs::read_dir(profiles_dir) {
        let mut names: Vec<PathBuf> = entries
            .flatten()
            .map(|e| e.path())
            .filter(|p| p.is_dir() && has_profile_layout(p))
            .collect();
        names.sort();
        for pdir in names {
            push_home(pdir.join("home"));
        }
    }

    targets
}

fn shell_quote(s: &str) -> String {
    if cfg!(windows) {
        if s.is_empty() {
            return "\"\"".to_string();
        }
        if !s.chars().any(|c| " \t\"&|^<>()".contains(c)) {
            return s.to_string();
        }
        format!("\"{}\"", s.replace('"', "\\\""))
    } else if s.is_empty() {
        "''".to_string()
    } else if s
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || "/._-:@".contains(c))
    {
        s.to_string()
    } else {
        format!("'{}'", s.replace('\'', "'\"'\"'"))
    }
}

/// Builds the `"agymate"` hook spec for `SessionStart`, `PreInvocation`, `PostToolUse`, and `Stop`
/// (timeout 5s). Explicitly omits `PreToolUse` so interactive permission dialogs are never touched.
pub fn build_hook_spec(cli_bin: &str) -> Value {
    let quoted = shell_quote(cli_bin);
    let cmd_for = |ev: &str| format!("{quoted} hook --event {ev}");
    json!({
        "SessionStart": [
            { "type": "command", "command": cmd_for("SessionStart"), "timeout": 5 }
        ],
        "PreInvocation": [
            { "type": "command", "command": cmd_for("PreInvocation"), "timeout": 5 }
        ],
        "PostToolUse": [
            {
                "matcher": "",
                "hooks": [
                    { "type": "command", "command": cmd_for("PostToolUse"), "timeout": 5 }
                ]
            }
        ],
        "Stop": [
            { "type": "command", "command": cmd_for("Stop"), "timeout": 5 }
        ]
    })
}

/// Merges the `"agymate"` key into `<home>/.gemini/config/hooks.json` for host and all profiles.
pub fn install_hooks(profiles_dir: &Path) -> Result<Vec<PathBuf>> {
    let cli_bin = resolve_cli_binary(None).to_string_lossy().into_owned();
    install_hooks_in(&host_home_dir(), profiles_dir, &cli_bin)
}

/// Merges the `"agymate"` key into `<home>/.gemini/config/hooks.json` for an explicit `host_home`,
/// `profiles_dir`, and `cli_bin`.
pub fn install_hooks_in(
    host_home: &Path,
    profiles_dir: &Path,
    cli_bin: &str,
) -> Result<Vec<PathBuf>> {
    let spec = build_hook_spec(cli_bin);
    let targets = collect_hook_targets(host_home, profiles_dir);
    let mut updated = Vec::new();
    for path in targets {
        merge_hooks_file(&path, &spec)?;
        updated.push(path);
    }
    Ok(updated)
}

fn merge_hooks_file(path: &Path, spec: &Value) -> Result<()> {
    let mut doc: Map<String, Value> = if path.exists() {
        let raw = fs::read_to_string(path)
            .with_context(|| format!("read existing hooks file {}", path.display()))?;
        if raw.trim().is_empty() {
            Map::new()
        } else {
            serde_json::from_str(&raw)
                .with_context(|| format!("invalid existing JSON in {}", path.display()))?
        }
    } else {
        Map::new()
    };

    doc.insert("agymate".to_string(), spec.clone());
    let mut out = serde_json::to_vec_pretty(&Value::Object(doc))?;
    out.push(b'\n');
    write_bytes_atomic(path, &out, 0o600)
}

/// Removes only the `"agymate"` key from `<home>/.gemini/config/hooks.json` for host and all profiles,
/// preserving every other user-configured hook entry intact.
pub fn uninstall_hooks(profiles_dir: &Path) -> Result<Vec<PathBuf>> {
    uninstall_hooks_in(&host_home_dir(), profiles_dir)
}

/// Removes only the `"agymate"` key in an explicit `host_home` and `profiles_dir`.
pub fn uninstall_hooks_in(host_home: &Path, profiles_dir: &Path) -> Result<Vec<PathBuf>> {
    let targets = collect_hook_targets(host_home, profiles_dir);
    let mut modified = Vec::new();
    for path in targets {
        if !path.exists() {
            continue;
        }
        let raw = fs::read_to_string(&path)
            .with_context(|| format!("read hooks file {}", path.display()))?;
        if raw.trim().is_empty() {
            continue;
        }
        let mut doc: Map<String, Value> = serde_json::from_str(&raw)
            .with_context(|| format!("parse hooks file {}", path.display()))?;
        if doc.remove("agymate").is_none() {
            continue;
        }
        let mut out = serde_json::to_vec_pretty(&Value::Object(doc))?;
        out.push(b'\n');
        write_bytes_atomic(&path, &out, 0o600)?;
        modified.push(path);
    }
    Ok(modified)
}

fn spec_uses_desktop_app(v: &Value) -> bool {
    match v {
        Value::String(s) => is_desktop_app_executable(Path::new(s)),
        Value::Array(arr) => arr.iter().any(spec_uses_desktop_app),
        Value::Object(map) => map.values().any(spec_uses_desktop_app),
        _ => false,
    }
}

/// Checks how many target `hooks.json` files currently have a valid `"agymate"` hook entry.
pub fn check_hooks_installed(profiles_dir: &Path) -> (usize, usize, Vec<PathBuf>) {
    check_hooks_installed_in(&host_home_dir(), profiles_dir)
}

pub fn check_hooks_installed_in(
    host_home: &Path,
    profiles_dir: &Path,
) -> (usize, usize, Vec<PathBuf>) {
    let targets = collect_hook_targets(host_home, profiles_dir);
    let total = targets.len();
    let mut installed = 0;
    let mut missing = Vec::new();
    for path in targets {
        let ok = fs::read_to_string(&path)
            .ok()
            .and_then(|raw| serde_json::from_str::<Value>(&raw).ok())
            .and_then(|doc| doc.get("agymate").cloned())
            .is_some_and(|spec| !spec_uses_desktop_app(&spec));
        if ok {
            installed += 1;
        } else {
            missing.push(path);
        }
    }
    (installed, total, missing)
}

/// Infers an instance ID from the current `HOME` environment variable if running inside
/// `<profiles_dir>/<name>/home`, falling back to workspace bindings or `"main"`.
pub fn infer_instance_id(cfg: &Config, workspace: &str) -> String {
    if let Ok(home) = std::env::var("HOME") {
        let norm = home.replace('\\', "/");
        if let Some(idx) = norm.find("/.antigravity-profiles/") {
            let rest = &norm[idx + "/.antigravity-profiles/".len()..];
            if let Some(name) = rest.split('/').next()
                && !name.is_empty()
            {
                return name.to_string();
            }
        }
    }
    if !workspace.trim().is_empty()
        && let Some(bound) = cfg.resolve_workspace_binding(workspace)
    {
        return bound;
    }
    "main".to_string()
}

/// Reads hook JSON from stdin, enriches `event` / `instance_id`, POSTs to
/// `http://<listen_addr>/api/hooks/ingest` with a 100ms timeout, and always prints `{}`.
pub async fn ingest_from_stdin(cfg: &Config, event_flag: Option<&str>) -> Result<()> {
    let mut buf = String::new();
    let _ = std::io::stdin().read_to_string(&mut buf);

    let mut payload: EventPayload = if buf.trim().is_empty() {
        EventPayload::default()
    } else {
        serde_json::from_str(&buf).unwrap_or_default()
    };

    if payload.event.trim().is_empty()
        && let Some(ev) = event_flag
    {
        payload.event = ev.trim().to_string();
    }
    if payload.workspace.trim().is_empty()
        && let Some(first) = payload.workspace_paths.first()
    {
        payload.workspace = first.clone();
    }
    if payload.tool.trim().is_empty()
        && let Some(ref tc) = payload.tool_call
    {
        payload.tool = tc.name.clone();
    }
    if payload.instance_id.trim().is_empty() {
        payload.instance_id = infer_instance_id(cfg, &payload.workspace);
    }
    if payload.timestamp.trim().is_empty() {
        payload.timestamp = Utc::now().to_rfc3339();
    }

    let url = format!("http://{}/api/hooks/ingest", cfg.listen_addr);
    if let Ok(client) = Client::builder()
        .no_proxy()
        .timeout(HOOK_INGEST_TIMEOUT)
        .build()
    {
        let mut req = client.post(&url).json(&payload);
        if let Some(tok) = read_hub_token() {
            req = req.header("X-AgyMate-Token", tok);
        }
        let _ = req.send().await;
    }

    // Antigravity hooks contract: always emit valid JSON `{}` to stdout so agent execution is never blocked.
    println!("{{}}");
    Ok(())
}

#[derive(Debug, Clone)]
struct TrackedEntry {
    session: LiveSession,
    last_step_count: usize,
    updated_unix: i64,
}

/// In-memory live session tracker combining hook events and RPC trajectory reconciliation.
#[derive(Clone, Default)]
pub struct SessionTracker {
    sessions: Arc<Mutex<HashMap<String, TrackedEntry>>>,
}

impl SessionTracker {
    pub fn new() -> Self {
        Self::default()
    }

    /// Ingests a hook [`EventPayload`] and returns the updated [`LiveSession`].
    pub fn ingest(&self, payload: EventPayload) -> LiveSession {
        let now = Utc::now();
        let now_rfc = if payload.timestamp.trim().is_empty() {
            now.to_rfc3339()
        } else {
            payload.timestamp.clone()
        };
        let now_unix = now.timestamp();

        let cascade_id = if payload.cascade_id.trim().is_empty() {
            format!("hook-{}", now_unix)
        } else {
            payload.cascade_id.trim().to_string()
        };
        let instance_id = if payload.instance_id.trim().is_empty() {
            "main".to_string()
        } else {
            payload.instance_id.trim().to_string()
        };
        let workspace = if !payload.workspace.trim().is_empty() {
            payload.workspace.trim().to_string()
        } else {
            payload
                .workspace_paths
                .first()
                .cloned()
                .unwrap_or_default()
        };
        let tool = if !payload.tool.trim().is_empty() {
            payload.tool.trim().to_string()
        } else {
            payload
                .tool_call
                .as_ref()
                .map(|t| t.name.clone())
                .unwrap_or_default()
        };

        let event = payload.event.trim().to_string();
        let derived_status = derive_status_from_event(&event, &payload.status, &payload.error, payload.fully_idle);

        let mut guard = self.sessions.lock().expect("session tracker lock");
        let entry = guard
            .entry(cascade_id.clone())
            .or_insert_with(|| TrackedEntry {
                session: LiveSession {
                    cascade_id: cascade_id.clone(),
                    instance_id: instance_id.clone(),
                    workspace: workspace.clone(),
                    status: derived_status.clone(),
                    started_at: now_rfc.clone(),
                    updated_at: now_rfc.clone(),
                    last_tool: String::new(),
                    last_event: String::new(),
                },
                last_step_count: 0,
                updated_unix: now_unix,
            });

        entry.session.instance_id = instance_id;
        if !workspace.is_empty() {
            entry.session.workspace = workspace;
        }
        entry.session.status = derived_status;
        entry.session.updated_at = now_rfc;
        if !tool.is_empty() {
            entry.session.last_tool = tool;
        }
        if !event.is_empty() {
            entry.session.last_event = event;
        }
        entry.updated_unix = now_unix;

        entry.session.clone()
    }

    /// Returns all currently tracked live sessions ordered by priority (`waiting_approval`,
    /// `running`, `error`, `idle`) and recency.
    pub fn list_live(&self) -> Vec<LiveSession> {
        let guard = self.sessions.lock().expect("session tracker lock");
        let mut items: Vec<&TrackedEntry> = guard.values().collect();
        items.sort_by(|a, b| {
            status_rank(&a.session.status)
                .cmp(&status_rank(&b.session.status))
                .then_with(|| b.updated_unix.cmp(&a.updated_unix))
        });
        items.into_iter().map(|e| e.session.clone()).collect()
    }

    /// Reconciles live RPC trajectories for `instance_id` with tracked sessions, invoking
    /// `waiting_checker(cascade_id)` for active trajectories to detect pending tool approvals.
    pub fn reconcile_rpc<F>(
        &self,
        instance_id: &str,
        trajectories: &[TrajectorySummary],
        waiting_checker: F,
    ) where
        F: Fn(&str) -> bool,
    {
        let now = Utc::now();
        let now_rfc = now.to_rfc3339();
        let now_unix = now.timestamp();

        let mut seen = HashSet::new();
        let mut to_check_waiting = Vec::new();

        {
            let mut guard = self.sessions.lock().expect("session tracker lock");
            for tr in trajectories {
                seen.insert(tr.cascade_id.clone());
                let is_waiting_rpc = tr.status == "CASCADE_RUN_STATUS_WAITING";
                let is_active = tr.running || is_waiting_rpc;

                if !is_active {
                    if let Some(entry) = guard.get_mut(&tr.cascade_id)
                        && matches!(entry.session.status.as_str(), "running" | "waiting_approval")
                    {
                        entry.session.status = "idle".to_string();
                        entry.session.updated_at = now_rfc.clone();
                        entry.updated_unix = now_unix;
                    }
                    continue;
                }

                let entry = guard
                    .entry(tr.cascade_id.clone())
                    .or_insert_with(|| TrackedEntry {
                        session: LiveSession {
                            cascade_id: tr.cascade_id.clone(),
                            instance_id: instance_id.to_string(),
                            workspace: tr.workspace_uri.clone(),
                            status: "running".to_string(),
                            started_at: now_rfc.clone(),
                            updated_at: now_rfc.clone(),
                            last_tool: String::new(),
                            last_event: "rpc_reconcile".to_string(),
                        },
                        last_step_count: tr.step_count,
                        updated_unix: now_unix,
                    });

                entry.session.instance_id = instance_id.to_string();
                if !tr.workspace_uri.is_empty() {
                    entry.session.workspace = tr.workspace_uri.clone();
                }
                if tr.step_count > 0 && tr.step_count != entry.last_step_count {
                    entry.last_step_count = tr.step_count;
                    entry.session.updated_at = now_rfc.clone();
                    entry.updated_unix = now_unix;
                }
                if is_waiting_rpc {
                    entry.session.status = "waiting_approval".to_string();
                } else {
                    to_check_waiting.push(tr.cascade_id.clone());
                }
            }

            // Demote orphaned running/waiting sessions silent for > 10m; prune idle/error > 2h.
            let mut to_remove = Vec::new();
            for (cid, entry) in guard.iter_mut() {
                if entry.session.instance_id == instance_id
                    && !seen.contains(cid)
                    && matches!(entry.session.status.as_str(), "running" | "waiting_approval")
                    && now_unix - entry.updated_unix > 600
                {
                    entry.session.status = "idle".to_string();
                    entry.session.updated_at = now_rfc.clone();
                    entry.updated_unix = now_unix;
                }
                if matches!(entry.session.status.as_str(), "idle" | "error")
                    && now_unix - entry.updated_unix > 7200
                {
                    to_remove.push(cid.clone());
                }
            }
            for cid in to_remove {
                guard.remove(&cid);
            }
        }

        // Run potentially I/O-bound SQLite waiting checks outside the tracker mutex.
        if !to_check_waiting.is_empty() {
            let waiting_ids: HashSet<String> = to_check_waiting
                .into_iter()
                .filter(|cid| waiting_checker(cid))
                .collect();
            let mut guard = self.sessions.lock().expect("session tracker lock");
            for (cid, entry) in guard.iter_mut() {
                if entry.session.instance_id != instance_id {
                    continue;
                }
                if waiting_ids.contains(cid) {
                    entry.session.status = "waiting_approval".to_string();
                    entry.session.updated_at = now_rfc.clone();
                    entry.updated_unix = now_unix;
                } else if entry.session.status == "waiting_approval" && seen.contains(cid) {
                    entry.session.status = "running".to_string();
                }
            }
        }
    }
}

fn derive_status_from_event(event: &str, explicit_status: &str, error: &str, fully_idle: bool) -> String {
    if !error.trim().is_empty() {
        return "error".to_string();
    }
    match explicit_status.trim().to_ascii_lowercase().as_str() {
        "running" | "waiting_approval" | "idle" | "error" => {
            return explicit_status.trim().to_ascii_lowercase();
        }
        _ => {}
    }
    match event {
        "Stop" => "idle".to_string(),
        "SessionStart" | "PreInvocation" | "PostToolUse" => {
            if fully_idle {
                "idle".to_string()
            } else {
                "running".to_string()
            }
        }
        _ => {
            if fully_idle {
                "idle".to_string()
            } else {
                "running".to_string()
            }
        }
    }
}

fn status_rank(status: &str) -> u8 {
    match status {
        "waiting_approval" => 0,
        "running" => 1,
        "error" => 2,
        _ => 3,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn install_and_uninstall_hooks_preserves_other_keys_and_omits_pre_tool_use() {
        let tmp = tempfile::tempdir().unwrap();
        let host_home = tmp.path().join("host");
        let profiles_dir = tmp.path().join("profiles");
        let prof_home = profiles_dir.join("work").join("home");
        fs::create_dir_all(host_home.join(".gemini").join("config")).unwrap();
        fs::create_dir_all(prof_home.join(".gemini").join("config")).unwrap();
        fs::write(profiles_dir.join("work").join("profile.json"), "{}").unwrap();

        // Pre-seed third-party hook key in host hooks.json
        let host_hooks = host_home.join(".gemini").join("config").join("hooks.json");
        fs::write(
            &host_hooks,
            r#"{"otherTool": {"SessionStart": [{"type":"command","command":"echo hi"}]}}"#,
        )
        .unwrap();

        let updated = install_hooks_in(&host_home, &profiles_dir, "/usr/local/bin/agymate").unwrap();
        assert_eq!(updated.len(), 2);

        for path in &updated {
            let raw = fs::read_to_string(path).unwrap();
            let doc: Value = serde_json::from_str(&raw).unwrap();
            let agy = doc.get("agymate").expect("agymate hook key present");
            assert!(agy.get("SessionStart").is_some());
            assert!(agy.get("PreInvocation").is_some());
            assert!(agy.get("PostToolUse").is_some());
            assert!(agy.get("Stop").is_some());
            assert!(
                agy.get("PreToolUse").is_none(),
                "PreToolUse must be explicitly omitted"
            );
            assert_eq!(agy["SessionStart"][0]["timeout"], 5);
        }

        // Verify third-party key survived install
        let host_doc: Value = serde_json::from_str(&fs::read_to_string(&host_hooks).unwrap()).unwrap();
        assert!(host_doc.get("otherTool").is_some());

        let (inst_cnt, total, missing) = check_hooks_installed_in(&host_home, &profiles_dir);
        assert_eq!(inst_cnt, 2);
        assert_eq!(total, 2);
        assert!(missing.is_empty());

        // Uninstall removes only "agymate" and keeps "otherTool"
        let removed = uninstall_hooks_in(&host_home, &profiles_dir).unwrap();
        assert_eq!(removed.len(), 2);

        let host_after: Value = serde_json::from_str(&fs::read_to_string(&host_hooks).unwrap()).unwrap();
        assert!(host_after.get("agymate").is_none());
        assert!(host_after.get("otherTool").is_some());
    }

    #[test]
    fn session_tracker_ingest_and_reconcile() {
        let tracker = SessionTracker::new();
        let s1 = tracker.ingest(EventPayload {
            event: "PreInvocation".into(),
            cascade_id: "c-1".into(),
            instance_id: "main".into(),
            workspace: "/Users/test/repo".into(),
            ..Default::default()
        });
        assert_eq!(s1.status, "running");

        let s2 = tracker.ingest(EventPayload {
            event: "PostToolUse".into(),
            cascade_id: "c-1".into(),
            instance_id: "main".into(),
            tool: "run_command".into(),
            ..Default::default()
        });
        assert_eq!(s2.last_tool, "run_command");

        let trajectories = vec![
            TrajectorySummary {
                cascade_id: "c-1".into(),
                title: "Build".into(),
                status: "CASCADE_RUN_STATUS_RUNNING".into(),
                running: true,
                step_count: 5,
                last_modified_time: String::new(),
                workspace_uri: "/Users/test/repo".into(),
            },
            TrajectorySummary {
                cascade_id: "c-2".into(),
                title: "Deploy".into(),
                status: "CASCADE_RUN_STATUS_RUNNING".into(),
                running: true,
                step_count: 2,
                last_modified_time: String::new(),
                workspace_uri: "/Users/test/app".into(),
            },
        ];

        tracker.reconcile_rpc("main", &trajectories, |cid| cid == "c-2");
        let live = tracker.list_live();
        assert_eq!(live.len(), 2);
        // waiting_approval sorts before running
        assert_eq!(live[0].cascade_id, "c-2");
        assert_eq!(live[0].status, "waiting_approval");
        assert_eq!(live[1].cascade_id, "c-1");
        assert_eq!(live[1].status, "running");
    }
}
