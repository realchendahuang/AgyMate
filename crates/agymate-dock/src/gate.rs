//! Lock-free offload gate & 15-slot concurrency cap plus Gemini.app process checks.

use crate::types::{
    DockModeStatus, EXIT_OFFLOAD_DISABLED, EXIT_SLOTS_FULL, GEMINI_APP_MAX_RUNNING_TASKS,
    GateDecision, OFFLOAD_MODE_AUTO, OFFLOAD_MODE_OFF, OFFLOAD_MODE_ON, OVERFLOW_POLICY_FALLBACK,
    global_max_running_tasks, normalize_offload_mode, normalize_overflow_policy,
};
use agymate_core::config::DockConfig;
use anyhow::Result;
use std::process::Command;

/// Effective maximum concurrent running tasks clamped to `[1, 15]`.
pub fn effective_max_running(cfg: &DockConfig) -> usize {
    let env_cap = global_max_running_tasks();
    let cfg_cap = if cfg.max_running == 0 {
        GEMINI_APP_MAX_RUNNING_TASKS
    } else {
        cfg.max_running.clamp(1, GEMINI_APP_MAX_RUNNING_TASKS)
    };
    env_cap.min(cfg_cap).clamp(1, GEMINI_APP_MAX_RUNNING_TASKS)
}

/// Resolves the effective offload mode from `DockConfig` (`auto` | `on` | `off`).
pub fn effective_offload_mode(cfg: &DockConfig) -> &'static str {
    let raw = cfg.offload_mode.trim();
    if raw.is_empty() {
        if cfg.enabled {
            OFFLOAD_MODE_AUTO
        } else {
            OFFLOAD_MODE_OFF
        }
    } else {
        normalize_offload_mode(raw)
    }
}

/// Resolves the effective slot overflow policy (`fallback` | `queue`), applying any per-call override.
pub fn effective_overflow_policy(cfg: &DockConfig, on_full_override: Option<&str>) -> &'static str {
    if let Some(ov) = on_full_override
        && !ov.trim().is_empty() {
            return normalize_overflow_policy(ov);
        }
    if !cfg.slot_overflow_policy.trim().is_empty() {
        return normalize_overflow_policy(&cfg.slot_overflow_policy);
    }
    OVERFLOW_POLICY_FALLBACK
}

/// Lock-free offload gate: decides whether a desktop dispatch should proceed or immediately
/// fall back to native execution with exit code 20 (`[FALLBACK_TO_NATIVE]`).
pub fn evaluate_offload_gate(
    cfg: &DockConfig,
    app_running: bool,
    force_offload: bool,
) -> GateDecision {
    let slots_max = effective_max_running(cfg);
    if force_offload {
        return GateDecision::allow(0, slots_max);
    }
    match effective_offload_mode(cfg) {
        OFFLOAD_MODE_OFF => GateDecision {
            allowed: false,
            exit_code: EXIT_OFFLOAD_DISABLED,
            fallback_action: "native".to_string(),
            fallback_reason: "offload_disabled".to_string(),
            message: "[FALLBACK_TO_NATIVE] Gemini.app 下放开关已关闭（off）。请勿再尝试调用 grun/gswarm，立即使用 Antigravity 原生模式（直接执行 / invoke_subagent / 原生 /swarm）完成本任务。".to_string(),
            slots_running: 0,
            slots_max,
            slots_available: slots_max,
        },
        OFFLOAD_MODE_AUTO if !app_running => GateDecision {
            allowed: false,
            exit_code: EXIT_OFFLOAD_DISABLED,
            fallback_action: "native".to_string(),
            fallback_reason: "app_not_running".to_string(),
            message: "[FALLBACK_TO_NATIVE] 当前为自动跟随模式（auto），未检测到运行中的 Gemini.app（已跳过拉起）。请立即使用 Antigravity 原生模式（直接执行 / invoke_subagent / 原生 /swarm）完成本任务。".to_string(),
            slots_running: 0,
            slots_max,
            slots_available: slots_max,
        },
        _ => GateDecision::allow(0, slots_max),
    }
}

/// Lock-free 15-slot capacity gate: enforces the configured ceiling (`1..=15`) and either
/// emits exit 21 (`[FALLBACK_TO_NATIVE_SWARM]`) under `fallback` or permits queueing under `queue`.
pub fn evaluate_slot_gate(
    cfg: &DockConfig,
    running_count: usize,
    on_full: Option<&str>,
) -> GateDecision {
    let slots_max = effective_max_running(cfg);
    let slots_available = slots_max.saturating_sub(running_count);
    let policy = effective_overflow_policy(cfg, on_full);
    if policy != OVERFLOW_POLICY_FALLBACK || slots_available > 0 {
        return GateDecision::allow(running_count, slots_max);
    }
    GateDecision {
        allowed: false,
        exit_code: EXIT_SLOTS_FULL,
        fallback_action: "native_swarm".to_string(),
        fallback_reason: "slots_full".to_string(),
        message: format!(
            "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（{running_count}/{slots_max}）。请勿排队等待，立即使用原生 /swarm 或 invoke_subagent 承接本任务。"
        ),
        slots_running: running_count,
        slots_max,
        slots_available: 0,
    }
}

/// Computes the combined `DockModeStatus` snapshot for `grun mode --json` and Hub API.
pub fn compute_dock_mode_status(
    cfg: &DockConfig,
    app_running: bool,
    running_count: usize,
) -> DockModeStatus {
    let mode = effective_offload_mode(cfg);
    let policy = effective_overflow_policy(cfg, None);
    let slots_max = effective_max_running(cfg);
    let slots_available = slots_max.saturating_sub(running_count);
    let (effective_target, reason) = match mode {
        OFFLOAD_MODE_OFF => ("native", "offload_disabled"),
        OFFLOAD_MODE_AUTO if !app_running => ("native", "app_not_running"),
        OFFLOAD_MODE_AUTO => ("gemini_app", "auto_app_running"),
        OFFLOAD_MODE_ON if app_running => ("gemini_app", "forced_on_app_running"),
        OFFLOAD_MODE_ON => ("gemini_app", "forced_on_will_launch"),
        _ => ("native", "unknown"),
    };
    DockModeStatus {
        offload_mode: mode.to_string(),
        slot_overflow_policy: policy.to_string(),
        app_running,
        effective_target: effective_target.to_string(),
        reason: reason.to_string(),
        slots_running: running_count,
        slots_max,
        slots_available,
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct GeminiProcessInfo {
    pub pid: i32,
    pub uptime_sec: f64,
}

/// Parses `ps -eo pid=,etime=,comm=` output strictly matching the main macOS Gemini.app executable
/// (`/Applications/Gemini.app/Contents/MacOS/Gemini`), ignoring helper extensions.
pub fn parse_darwin_gemini_ps_output(ps_out: &str) -> Vec<GeminiProcessInfo> {
    let mut procs = Vec::new();
    for line in ps_out.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let mut parts = trimmed.split_whitespace();
        let Some(pid_s) = parts.next() else { continue };
        let Some(etime_s) = parts.next() else { continue };
        let comm: Vec<&str> = parts.collect();
        if comm.is_empty() {
            continue;
        }
        let comm_joined = comm.join(" ");
        if comm_joined == "/Applications/Gemini.app/Contents/MacOS/Gemini"
            && let Ok(pid) = pid_s.parse::<i32>() {
                procs.push(GeminiProcessInfo {
                    pid,
                    uptime_sec: parse_ps_etime_sec(etime_s),
                });
            }
    }
    procs
}

/// Parses `ps` elapsed time (`[[dd-]hh:]mm:ss`) into seconds.
pub fn parse_ps_etime_sec(raw: &str) -> f64 {
    let s = raw.trim();
    if s.is_empty() {
        return 0.0;
    }
    let (days, rest) = if let Some((d, r)) = s.split_once('-') {
        (d.parse::<f64>().unwrap_or(0.0), r)
    } else {
        (0.0, s)
    };
    let nums: Vec<f64> = rest
        .split(':')
        .filter_map(|p| p.trim().parse::<f64>().ok())
        .collect();
    match nums.as_slice() {
        [m, sec] => days * 86400.0 + m * 60.0 + sec,
        [h, m, sec] => days * 86400.0 + h * 3600.0 + m * 60.0 + sec,
        [sec] => days * 86400.0 + sec,
        _ => 0.0,
    }
}

/// Lists running main Gemini.app processes on the current platform.
pub fn get_gemini_app_pids() -> Vec<GeminiProcessInfo> {
    #[cfg(target_os = "macos")]
    {
        let out = Command::new("ps")
            .args(["-eo", "pid=,etime=,comm="])
            .output();
        if let Ok(o) = out
            && o.status.success() {
                return parse_darwin_gemini_ps_output(&String::from_utf8_lossy(&o.stdout));
            }
        Vec::new()
    }
    #[cfg(target_os = "windows")]
    {
        let out = Command::new("tasklist")
            .args(["/FI", "IMAGENAME eq Gemini.exe", "/FO", "CSV", "/NH"])
            .output();
        let mut procs = Vec::new();
        if let Ok(o) = out {
            for line in String::from_utf8_lossy(&o.stdout).lines() {
                let cols: Vec<&str> = line.split(',').map(|c| c.trim_matches('"')).collect();
                if cols.len() >= 2 && cols[0].eq_ignore_ascii_case("Gemini.exe") {
                    if let Ok(pid) = cols[1].parse::<i32>() {
                        procs.push(GeminiProcessInfo {
                            pid,
                            uptime_sec: 0.0,
                        });
                    }
                }
            }
        }
        procs
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        Vec::new()
    }
}

/// Reports whether the native Gemini desktop application main process is running.
pub fn is_gemini_app_running() -> bool {
    !get_gemini_app_pids().is_empty()
}

/// Gracefully quits Gemini.app if running without launching it when already stopped.
pub fn quit_gemini_app() -> Result<()> {
    if !is_gemini_app_running() {
        return Ok(());
    }
    #[cfg(target_os = "macos")]
    {
        let status = Command::new("osascript")
            .args(["-e", r#"tell application id "com.google.GeminiMacOS" to quit"#])
            .status();
        if matches!(status, Ok(s) if s.success()) {
            return Ok(());
        }
        let fallback = Command::new("osascript")
            .args(["-e", r#"tell application "Gemini" to quit"#])
            .status()?;
        if !fallback.success() {
            anyhow::bail!("failed to quit Gemini.app via osascript");
        }
        Ok(())
    }
    #[cfg(target_os = "windows")]
    {
        let status = Command::new("taskkill")
            .args(["/IM", "Gemini.exe"])
            .status()?;
        if !status.success() {
            anyhow::bail!("failed to quit Gemini.exe via taskkill");
        }
        Ok(())
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        Ok(())
    }
}
