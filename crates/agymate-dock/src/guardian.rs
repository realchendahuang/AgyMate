//! Fail-closed approval Guardian policy loader, status snapshot, LaunchAgent installer,
//! `approve_all`, and event-driven daemon loop.

use crate::engine::DockEngine;
use crate::helper::{BUILTIN_WINDOWS_UIA_HELPER, ensure_helper_binary, run_helper_json};
use crate::types::{
    EXIT_OK, FleetApprovalEvent, GuardianPolicyState, GuardianSnapshot, HelperResponse, pid_alive,
    validate_guardian_mode, validate_guardian_scope,
};
use agymate_core::paths::{config_dir, dock_state_dir, expand_tilde, host_home_dir, write_bytes_atomic};
use anyhow::{Result, bail};
use serde::Deserialize;
use serde_json::{Value, json};
use std::fs;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub const GUARDIAN_LAUNCH_AGENT_LABEL: &str = "com.agymate.dock.guardian";

/// Canonical AgyMate guardian policy path (`~/.config/agymate/approve-policy.json`).
pub fn guardian_policy_path() -> PathBuf {
    config_dir().join("approve-policy.json")
}

/// Maps an approved policy mode to `(helper_mode, allow_auto_approve)`.
pub fn map_guardian_mode_to_helper(mode: &str) -> (&'static str, bool) {
    match mode.trim() {
        "off" | "pause" | "strict" => ("pause", false),
        "all" | "auto" => ("all", true),
        "managed" | "balanced" => ("managed", true),
        _ => ("pause", false),
    }
}

/// Fail-closed policy loader: rejects symlinks, non-regular files, Unix group/world-writable
/// permissions (`mode & 0o022 != 0`), invalid JSON, or missing/unknown `mode`, degrading to
/// `pause` with `fail_closed = true` and `allow_auto_approve = false`.
pub fn resolve_effective_guardian_policy(override_path: Option<&Path>) -> GuardianPolicyState {
    let candidates: Vec<PathBuf> = if let Some(p) = override_path {
        vec![expand_tilde(&p.to_string_lossy())]
    } else {
        let primary = guardian_policy_path();
        let legacy = host_home_dir()
            .join(".config")
            .join("geminidock")
            .join("approve-policy.json");
        if primary == legacy {
            vec![primary]
        } else {
            vec![primary, legacy]
        }
    };

    for path in &candidates {
        let lmeta = match fs::symlink_metadata(path) {
            Ok(m) => m,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => continue,
            Err(e) => {
                return fail_closed_state(
                    path,
                    format!("无法检查审批策略文件权限（{e}），已按安全优先降级为 pause"),
                    None,
                    String::new(),
                );
            }
        };

        if lmeta.file_type().is_symlink() {
            return fail_closed_state(
                path,
                "拒绝读取符号链接审批策略文件，已按安全优先降级为 pause；请执行 agymate dock guardian policy init 重建".into(),
                None,
                String::new(),
            );
        }
        if !lmeta.file_type().is_file() {
            return fail_closed_state(
                path,
                "审批策略路径不是普通文件，已按安全优先降级为 pause".into(),
                None,
                String::new(),
            );
        }

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let perm = lmeta.permissions().mode() & 0o777;
            if perm & 0o022 != 0 {
                return fail_closed_state(
                    path,
                    format!(
                        "审批策略文件权限过于宽松（{:04o}，存在篡改风险），已按安全优先降级为 pause；请执行 chmod 600 {}",
                        perm,
                        path.display()
                    ),
                    None,
                    String::new(),
                );
            }
        }

        let raw = match fs::read_to_string(path) {
            Ok(s) => s,
            Err(e) => {
                return fail_closed_state(
                    path,
                    format!("读取审批策略文件失败（{e}），已按安全优先降级为 pause"),
                    None,
                    String::new(),
                );
            }
        };

        let policy: Value = match serde_json::from_str(&raw) {
            Ok(v @ Value::Object(_)) => v,
            _ => {
                return fail_closed_state(
                    path,
                    "审批策略文件 JSON 损坏，已按安全优先降级为 pause；请执行 agymate dock guardian policy init 修复".into(),
                    None,
                    String::new(),
                );
            }
        };

        let raw_mode = policy
            .get("mode")
            .and_then(Value::as_str)
            .map(str::trim)
            .unwrap_or("")
            .to_string();
        if raw_mode.is_empty() {
            return fail_closed_state(
                path,
                "审批策略文件缺少有效 mode 字段，已按安全优先降级为 pause".into(),
                Some(policy),
                String::new(),
            );
        }
        if validate_guardian_mode(&raw_mode).is_err() {
            let reason = format!("审批策略包含未知模式 {raw_mode:?}，已按安全优先降级为 pause");
            return fail_closed_state(path, reason, Some(policy), raw_mode);
        }

        let (helper_mode, allow) = map_guardian_mode_to_helper(&raw_mode);
        return GuardianPolicyState {
            path: path.to_string_lossy().into_owned(),
            exists: true,
            raw_mode: raw_mode.clone(),
            effective_mode: raw_mode,
            helper_mode: helper_mode.to_string(),
            allow_auto_approve: allow,
            fail_closed: false,
            reason: String::new(),
            policy: Some(policy),
        };
    }

    // No policy file yet: default managed baseline.
    GuardianPolicyState {
        path: candidates[0].to_string_lossy().into_owned(),
        exists: false,
        raw_mode: String::new(),
        effective_mode: "managed".to_string(),
        helper_mode: "managed".to_string(),
        allow_auto_approve: true,
        fail_closed: false,
        reason: String::new(),
        policy: None,
    }
}

fn fail_closed_state(
    path: &Path,
    reason: String,
    policy: Option<Value>,
    raw_mode: String,
) -> GuardianPolicyState {
    GuardianPolicyState {
        path: path.to_string_lossy().into_owned(),
        exists: true,
        raw_mode,
        effective_mode: "pause".to_string(),
        helper_mode: "pause".to_string(),
        allow_auto_approve: false,
        fail_closed: true,
        reason,
        policy,
    }
}

/// Initializes a clean default `approve-policy.json` (0600 permissions).
pub fn init_guardian_policy(mode: &str, override_path: Option<&Path>) -> Result<PathBuf> {
    let mode = if mode.trim().is_empty() {
        "managed"
    } else {
        mode.trim()
    };
    validate_guardian_mode(mode)?;
    let path = override_path
        .map(Path::to_path_buf)
        .unwrap_or_else(guardian_policy_path);
    let mut policy = json!({
        "mode": mode,
        "sweep_interval_sec": 2.0,
        "debounce_ms": 50,
        "allow_tools": [],
        "deny_patterns": []
    });
    if matches!(mode, "off" | "pause" | "strict") {
        policy["tool_run"] = json!("ask_human");
        policy["permission_card"] = json!("ask_human");
        policy["remote_network"] = json!("ask_human");
    }
    let mut bytes = serde_json::to_vec_pretty(&policy)?;
    bytes.push(b'\n');
    write_bytes_atomic(&path, &bytes, 0o600)?;
    Ok(path)
}

/// Updates the mode inside `approve-policy.json`, clearing lingering `auto_session` overrides
/// when moving to restrictive or managed modes.
pub fn set_guardian_mode(mode: &str, override_path: Option<&Path>) -> Result<PathBuf> {
    let mode = mode.trim();
    validate_guardian_mode(mode)?;
    let path = override_path
        .map(Path::to_path_buf)
        .unwrap_or_else(guardian_policy_path);
    let mut policy = fs::read_to_string(&path)
        .ok()
        .and_then(|raw| serde_json::from_str::<Value>(&raw).ok())
        .filter(|v| v.is_object())
        .unwrap_or_else(|| {
            json!({
                "mode": mode,
                "sweep_interval_sec": 2.0,
                "debounce_ms": 50,
                "allow_tools": [],
                "deny_patterns": []
            })
        });

    if let Some(obj) = policy.as_object_mut() {
        obj.insert("mode".into(), json!(mode));
        match mode {
            "off" | "pause" | "strict" => {
                obj.insert("tool_run".into(), json!("ask_human"));
                obj.insert("permission_card".into(), json!("ask_human"));
                obj.insert("remote_network".into(), json!("ask_human"));
            }
            "managed" | "balanced" => {
                for key in ["tool_run", "permission_card", "remote_network"] {
                    if obj.get(key).and_then(Value::as_str) == Some("auto_session") {
                        obj.remove(key);
                    }
                }
            }
            _ => {}
        }
    }

    let mut bytes = serde_json::to_vec_pretty(&policy)?;
    bytes.push(b'\n');
    write_bytes_atomic(&path, &bytes, 0o600)?;
    Ok(path)
}

/// Shows the effective guardian policy evaluation.
pub fn show_guardian_policy(override_path: Option<&Path>) -> GuardianPolicyState {
    resolve_effective_guardian_policy(override_path)
}

#[derive(Debug, Deserialize)]
struct RawGuardianRuntime {
    #[serde(default)]
    pid: i32,
    #[serde(default)]
    state: String,
    #[serde(default)]
    mode: String,
    #[serde(default)]
    trusted: bool,
    #[serde(default)]
    ax_observer_active: bool,
    #[serde(default)]
    last_sweep_at: String,
    #[serde(default)]
    updated_at: String,
}

/// Collects guardian policy, LaunchAgent, runtime heartbeat (`guardian.json`), and 24h `approvals.jsonl`.
pub fn guardian_status_snapshot(
    state_dir_override: Option<&Path>,
    policy_override: Option<&Path>,
) -> GuardianSnapshot {
    let pol = resolve_effective_guardian_policy(policy_override);
    let home = host_home_dir();
    let launch_agent_path = home
        .join("Library")
        .join("LaunchAgents")
        .join(format!("{GUARDIAN_LAUNCH_AGENT_LABEL}.plist"));
    let launch_agent_installed = launch_agent_path.is_file();

    let mut running = false;
    #[cfg(target_os = "macos")]
    {
        let uid = unsafe { libc::getuid() };
        if let Ok(out) = Command::new("launchctl")
            .args(["print", &format!("gui/{uid}/{GUARDIAN_LAUNCH_AGENT_LABEL}")])
            .output()
        {
            running = out.status.success();
        }
    }

    let mut snap = GuardianSnapshot {
        mode: pol.effective_mode.clone(),
        policy_exists: pol.exists,
        policy_path: pol.path.clone(),
        policy: pol.policy.clone(),
        fail_closed: pol.fail_closed,
        policy_error: pol.reason.clone(),
        launch_agent_installed,
        launch_agent_path: launch_agent_path.to_string_lossy().into_owned(),
        running,
        recent_approvals: Vec::new(),
        ..Default::default()
    };

    let primary_state = state_dir_override
        .map(Path::to_path_buf)
        .unwrap_or_else(dock_state_dir);
    let status_candidates = [
        primary_state.join("guardian.json"),
        home.join(".local/state/geminidock/guardian.json"),
    ];
    for p in &status_candidates {
        let Ok(raw) = fs::read_to_string(p) else {
            continue;
        };
        let Ok(rt) = serde_json::from_str::<RawGuardianRuntime>(&raw) else {
            continue;
        };
        snap.pid = rt.pid;
        snap.state = rt.state.trim().to_string();
        snap.trusted = rt.trusted;
        snap.ax_observer_active = rt.ax_observer_active;
        snap.last_sweep_at = rt.last_sweep_at.trim().to_string();
        snap.updated_at = rt.updated_at.trim().to_string();
        if rt.pid > 0 && pid_alive(rt.pid) {
            snap.running = true;
        }
        if !pol.fail_closed
            && snap.mode.is_empty()
            && validate_guardian_mode(rt.mode.trim()).is_ok()
        {
            snap.mode = rt.mode.trim().to_string();
        }
        break;
    }

    let cutoff = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64 - 86_400)
        .unwrap_or(0);
    let ledger_candidates = [
        primary_state.join("approvals.jsonl"),
        config_dir().join("approvals.jsonl"),
        home.join(".config/geminidock/approvals.jsonl"),
    ];
    for p in &ledger_candidates {
        let Ok(f) = fs::File::open(p) else { continue };
        let mut approved = 0usize;
        let mut blocked = 0usize;
        let mut total = 0usize;
        let mut recent = Vec::new();
        for line in BufReader::new(f).lines().map_while(Result::ok) {
            let Ok(row) = serde_json::from_str::<Value>(line.trim()) else {
                continue;
            };
            let ts = extract_approval_ts(&row);
            if ts > 0 && ts < cutoff {
                continue;
            }
            let decision = row
                .get("decision")
                .and_then(Value::as_str)
                .unwrap_or("")
                .trim()
                .to_ascii_lowercase();
            if decision.is_empty() {
                continue;
            }
            total += 1;
            match decision.as_str() {
                "approved" => approved += 1,
                "blocked" => blocked += 1,
                _ => {}
            }
            recent.push(FleetApprovalEvent {
                timestamp: ts,
                iso_timestamp: str_field(&row, &["iso_ts", "isoTimestamp", "ts"]),
                decision,
                category: str_field(&row, &["card_kind", "category"]),
                tool: str_field(&row, &["tool", "tool_name", "subject"]),
                title: str_field(&row, &["card_title", "title"]),
                reason: str_field(&row, &["reason"]),
                conv_id: str_field(&row, &["conv_id", "convId"]),
            });
        }
        if recent.len() > 20 {
            recent = recent[recent.len() - 20..].to_vec();
        }
        snap.approved_count = approved;
        snap.blocked_count = blocked;
        snap.total_count = total;
        snap.recent_approvals = recent;
        break;
    }

    snap
}

/// Runs one approval sweep via the native helper, respecting fail-closed policy enforcement.
pub async fn approve_all(
    engine: &DockEngine,
    scope: &str,
    policy_override: Option<&Path>,
    dry_run: bool,
) -> Result<HelperResponse> {
    let pol = resolve_effective_guardian_policy(policy_override);
    if pol.fail_closed || (pol.exists && !pol.allow_auto_approve) {
        return Ok(HelperResponse {
            ok: true,
            code: EXIT_OK,
            dry_run: true,
            message: if pol.reason.is_empty() {
                format!("guardian policy mode={} disallows auto-approve", pol.effective_mode)
            } else {
                pol.reason
            },
            ..Default::default()
        });
    }

    let eff_scope = if scope.trim().is_empty() {
        pol.helper_mode.as_str()
    } else {
        scope.trim()
    };
    validate_guardian_scope(eff_scope)?;

    let mut args = vec![
        "approve-all".to_string(),
        "--mode".to_string(),
        eff_scope.to_string(),
        "--policy".to_string(),
        pol.path.clone(),
        "--state-dir".to_string(),
        engine.state_dir().to_string_lossy().into_owned(),
    ];
    if dry_run || eff_scope == "pause" {
        args.push("--dry-run".to_string());
    }

    let (code, resp) = run_helper_json(engine.helper_override(), &args, Duration::from_secs(30)).await;
    if code != EXIT_OK && !resp.ok {
        bail!(
            "guardian approve-all failed (exit {code}): {}",
            if resp.error.is_empty() {
                &resp.message
            } else {
                &resp.error
            }
        );
    }
    Ok(resp)
}

/// Runs the long-lived guardian sweep loop until `cancel` triggers.
pub async fn run_guardian_loop(
    engine: &DockEngine,
    interval: Duration,
    scope: &str,
    policy_override: Option<&Path>,
    mut shutdown: tokio::sync::watch::Receiver<bool>,
) -> Result<()> {
    if !scope.trim().is_empty() {
        validate_guardian_scope(scope)?;
    }
    engine.ensure_state_dirs()?;
    let helper = ensure_helper_binary(engine.helper_override())?;
    let sweep_sec = interval.as_secs_f64().max(0.5);

    loop {
        if *shutdown.borrow() {
            return Ok(());
        }
        let pol = resolve_effective_guardian_policy(policy_override);
        let eff_mode = if pol.fail_closed || (pol.exists && !pol.allow_auto_approve) {
            "pause".to_string()
        } else if !scope.trim().is_empty() {
            scope.trim().to_string()
        } else {
            pol.helper_mode.clone()
        };

        if helper == Path::new(BUILTIN_WINDOWS_UIA_HELPER) {
            let _ = approve_all(engine, &eff_mode, policy_override, eff_mode == "pause").await;
        } else {
            let args = vec![
                "guardian".to_string(),
                "--policy".to_string(),
                pol.path.clone(),
                "--state-dir".to_string(),
                engine.state_dir().to_string_lossy().into_owned(),
                "--sweep-sec".to_string(),
                format!("{sweep_sec:.2}"),
                "--mode".to_string(),
                eff_mode,
            ];
            let mut child = tokio::process::Command::new(&helper).args(&args).spawn()?;
            tokio::select! {
                _ = shutdown.changed() => {
                    let _ = child.kill().await;
                    let _ = child.wait().await;
                    return Ok(());
                }
                _ = child.wait() => {}
            }
        }

        tokio::select! {
            _ = shutdown.changed() => return Ok(()),
            _ = tokio::time::sleep(Duration::from_secs_f64(sweep_sec.max(2.0))) => {}
        }
    }
}

/// Generates the macOS LaunchAgent plist XML for `com.agymate.dock.guardian`.
pub fn render_launch_agent_plist(
    cli_bin: &str,
    interval: &str,
    scope: &str,
    policy_path: &Path,
    log_dir: &Path,
) -> String {
    let esc = |s: &str| {
        s.replace('&', "&amp;")
            .replace('<', "&lt;")
            .replace('>', "&gt;")
    };
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>{label}</string>
<key>ProgramArguments</key><array><string>{bin}</string><string>dock</string><string>guardian</string><string>loop</string><string>--interval</string><string>{interval}</string><string>--scope</string><string>{scope}</string><string>--policy</string><string>{policy}</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>StandardOutPath</key><string>{stdout}</string>
<key>StandardErrorPath</key><string>{stderr}</string>
</dict></plist>
"#,
        label = esc(GUARDIAN_LAUNCH_AGENT_LABEL),
        bin = esc(cli_bin),
        interval = esc(interval),
        scope = esc(scope),
        policy = esc(&policy_path.to_string_lossy()),
        stdout = esc(&log_dir.join("guardian.stdout.log").to_string_lossy()),
        stderr = esc(&log_dir.join("guardian.stderr.log").to_string_lossy()),
    )
}

/// Installs and bootstraps the macOS LaunchAgent `com.agymate.dock.guardian`.
pub fn install_launch_agent(interval: &str, scope: &str) -> Result<PathBuf> {
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (interval, scope);
        bail!(
            "Guardian LaunchAgent 仅支持 macOS（当前平台：{}）",
            std::env::consts::OS
        );
    }

    #[cfg(target_os = "macos")]
    {
        let interval = if interval.trim().is_empty() {
            "2s"
        } else {
            interval.trim()
        };
        let scope = if scope.trim().is_empty() {
            "managed"
        } else {
            scope.trim()
        };
        validate_guardian_scope(scope)?;

        let home = host_home_dir();
        let log_dir = home.join(".local/state/agymate/guardian");
        fs::create_dir_all(&log_dir)?;
        let agents_dir = home.join("Library/LaunchAgents");
        fs::create_dir_all(&agents_dir)?;

        let cli_bin = agymate_core::binary::resolve_cli_binary(None)
            .to_string_lossy()
            .into_owned();
        let plist_path = agents_dir.join(format!("{GUARDIAN_LAUNCH_AGENT_LABEL}.plist"));
        let plist = render_launch_agent_plist(
            &cli_bin,
            interval,
            scope,
            &guardian_policy_path(),
            &log_dir,
        );
        write_bytes_atomic(&plist_path, plist.as_bytes(), 0o644)?;

        let uid = unsafe { libc::getuid() };
        let domain = format!("gui/{uid}");
        let _ = Command::new("launchctl")
            .args(["bootout", &format!("{domain}/{GUARDIAN_LAUNCH_AGENT_LABEL}")])
            .output();
        let out = Command::new("launchctl")
            .args(["bootstrap", &domain, &plist_path.to_string_lossy()])
            .output()?;
        if !out.status.success() {
            bail!(
                "launchctl bootstrap failed: {}",
                String::from_utf8_lossy(&out.stderr).trim()
            );
        }
        Ok(plist_path)
    }
}

/// Unloads and removes the macOS LaunchAgent `com.agymate.dock.guardian`.
pub fn uninstall_launch_agent() -> Result<()> {
    #[cfg(not(target_os = "macos"))]
    {
        bail!(
            "Guardian LaunchAgent 仅支持 macOS（当前平台：{}）",
            std::env::consts::OS
        );
    }

    #[cfg(target_os = "macos")]
    {
        let home = host_home_dir();
        let plist_path = home
            .join("Library/LaunchAgents")
            .join(format!("{GUARDIAN_LAUNCH_AGENT_LABEL}.plist"));
        let uid = unsafe { libc::getuid() };
        let _ = Command::new("launchctl")
            .args(["bootout", &format!("gui/{uid}/{GUARDIAN_LAUNCH_AGENT_LABEL}")])
            .output();
        if plist_path.exists() {
            fs::remove_file(&plist_path)?;
        }
        Ok(())
    }
}

fn extract_approval_ts(row: &Value) -> i64 {
    for key in ["timestamp", "ts_unix", "ts"] {
        let Some(v) = row.get(key) else { continue };
        if let Some(n) = v.as_i64() {
            return n;
        }
        if let Some(f) = v.as_f64() {
            return f as i64;
        }
        if let Some(s) = v.as_str()
            && let Ok(dt) = chrono::DateTime::parse_from_rfc3339(s) {
                return dt.timestamp();
            }
    }
    0
}

fn str_field(row: &Value, keys: &[&str]) -> String {
    for k in keys {
        if let Some(s) = row.get(*k).and_then(Value::as_str)
            && !s.trim().is_empty() {
                return s.trim().to_string();
            }
    }
    String::new()
}
