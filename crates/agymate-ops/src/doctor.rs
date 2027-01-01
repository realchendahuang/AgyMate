//! Full-stack read-only environment diagnostics (`run_checks`) and safe autofixes (`run_fix`).

use crate::hooks::{check_hooks_installed, install_hooks};
use crate::setup::{extract_antigravity_plugin, plugin_dir_in};
use crate::sidecar::{check_sidecar_in, install_sidecar_for_profiles};
use crate::updater;
use agymate_cdp::TargetStatus;
use agymate_core::binary::resolve_cli_binary;
use agymate_core::config::Config;
use agymate_core::paths::{
    dock_state_dir, ensure_hub_token, host_home_dir, hub_token_path, read_hub_token,
};
use agymate_instances::{
    Instance, KIND_PROFILE, SYMLINK_POLICY_FULL, current_app_version, heal_home_symlinks,
};
use chrono::Utc;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::fs;
use std::path::Path;

/// Severity level for an individual doctor check.
#[derive(Debug, Clone, Copy, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum CheckStatus {
    #[default]
    Ok,
    Warn,
    Error,
}

/// One diagnostic check result.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CheckItem {
    pub id: String,
    pub name: String,
    pub status: CheckStatus,
    pub summary: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    pub fixable: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub remediation: String,
}

/// Aggregate check status counts.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct DoctorCounts {
    pub ok: usize,
    pub warn: usize,
    pub error: usize,
}

/// Complete doctor diagnostic report.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct DoctorReport {
    pub checked_at: String,
    pub counts: DoctorCounts,
    pub checks: Vec<CheckItem>,
}

/// Result of running safe automated fixes via [`run_fix`].
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct FixReport {
    pub fixed: Vec<String>,
    pub skipped: Vec<String>,
    pub errors: Vec<String>,
}

/// Runs the full AgyMate diagnostic suite across app version, profiles, symlinks, OAuth,
/// hooks/sidecar/plugin, agent config, updater, hub token, and dock/CDP state.
pub fn run_checks(
    cfg: &Config,
    instances: &[Instance],
    cdp_targets: &[TargetStatus],
) -> DoctorReport {
    let checks = vec![
        check_app_version(cfg),
        check_profile_symlinks(instances),
        check_profile_dev_sync(instances),
        check_profile_app_version(instances),
        check_profile_oauth(instances),
        check_companion_hooks_sidecar(cfg),
        check_agent_config(),
        check_agy_updater(cfg),
        check_hub_token(),
        check_dock_state(cfg, cdp_targets),
    ];

    let mut counts = DoctorCounts::default();
    for item in &checks {
        match item.status {
            CheckStatus::Ok => counts.ok += 1,
            CheckStatus::Warn => counts.warn += 1,
            CheckStatus::Error => counts.error += 1,
        }
    }

    DoctorReport {
        checked_at: Utc::now().to_rfc3339(),
        counts,
        checks,
    }
}

fn check_app_version(cfg: &Config) -> CheckItem {
    let ver = current_app_version(cfg);
    let app_path = Path::new(&cfg.paths.main_app_path);
    if !ver.is_empty() {
        CheckItem {
            id: "app_version".into(),
            name: "Antigravity Client Version".into(),
            status: CheckStatus::Ok,
            summary: format!("Installed Antigravity {ver}"),
            detail: cfg.paths.main_app_path.clone(),
            fixable: false,
            remediation: String::new(),
        }
    } else if app_path.exists() {
        CheckItem {
            id: "app_version".into(),
            name: "Antigravity Client Version".into(),
            status: CheckStatus::Warn,
            summary: "Antigravity app found but bundle version could not be read".into(),
            detail: cfg.paths.main_app_path.clone(),
            fixable: false,
            remediation: "Verify Antigravity.app/Contents/Info.plist".into(),
        }
    } else {
        CheckItem {
            id: "app_version".into(),
            name: "Antigravity Client Version".into(),
            status: CheckStatus::Warn,
            summary: "Antigravity client not found at configured path".into(),
            detail: cfg.paths.main_app_path.clone(),
            fixable: false,
            remediation: "Install Antigravity or update paths.mainAppPath in config.json".into(),
        }
    }
}

fn check_profile_symlinks(instances: &[Instance]) -> CheckItem {
    let profiles: Vec<&Instance> = instances.iter().filter(|i| i.kind == KIND_PROFILE).collect();
    let mut broken = Vec::new();
    let mut keychain_leaks = Vec::new();

    for p in &profiles {
        if p.broken_symlinks > 0 {
            broken.push(format!("{} ({})", p.id, p.broken_symlinks));
        }
        if p.host_keychain_linked {
            keychain_leaks.push(p.id.clone());
        }
    }

    if !keychain_leaks.is_empty() {
        CheckItem {
            id: "profile_symlinks".into(),
            name: "Profile Symlinks & Keychain Isolation".into(),
            status: CheckStatus::Error,
            summary: format!(
                "Host Keychain symlink leak detected in: {}",
                keychain_leaks.join(", ")
            ),
            detail: if broken.is_empty() {
                String::new()
            } else {
                format!("Broken symlinks: {}", broken.join(", "))
            },
            fixable: true,
            remediation: "Run `agymate doctor --fix` to remove host keychain symlinks".into(),
        }
    } else if !broken.is_empty() {
        CheckItem {
            id: "profile_symlinks".into(),
            name: "Profile Symlinks & Keychain Isolation".into(),
            status: CheckStatus::Warn,
            summary: format!("Broken symlinks found in: {}", broken.join(", ")),
            detail: String::new(),
            fixable: true,
            remediation: "Run `agymate doctor --fix` to repair broken profile symlinks".into(),
        }
    } else {
        CheckItem {
            id: "profile_symlinks".into(),
            name: "Profile Symlinks & Keychain Isolation".into(),
            status: CheckStatus::Ok,
            summary: format!("{} isolated profile(s) clean", profiles.len()),
            detail: String::new(),
            fixable: false,
            remediation: String::new(),
        }
    }
}

fn check_profile_dev_sync(instances: &[Instance]) -> CheckItem {
    let mut drifted = Vec::new();
    for p in instances.iter().filter(|i| i.kind == KIND_PROFILE) {
        if p.env_drift_count > 0 || p.shell_bridge_missing {
            drifted.push(format!(
                "{} (drift={}, shell_bridge_missing={})",
                p.id, p.env_drift_count, p.shell_bridge_missing
            ));
        }
    }
    if drifted.is_empty() {
        CheckItem {
            id: "profile_dev_sync".into(),
            name: "Profile Dev Environment Sync".into(),
            status: CheckStatus::Ok,
            summary: "All profile dev links and shell bridges are aligned".into(),
            detail: String::new(),
            fixable: false,
            remediation: String::new(),
        }
    } else {
        CheckItem {
            id: "profile_dev_sync".into(),
            name: "Profile Dev Environment Sync".into(),
            status: CheckStatus::Warn,
            summary: format!("{} profile(s) have dev environment drift", drifted.len()),
            detail: drifted.join("; "),
            fixable: true,
            remediation: "Run `agymate profile heal <name>` or `agymate doctor --fix`".into(),
        }
    }
}

fn check_profile_app_version(instances: &[Instance]) -> CheckItem {
    let mut stale = Vec::new();
    for p in instances.iter().filter(|i| i.kind == KIND_PROFILE) {
        if p.version_stale || p.runtime_stale {
            stale.push(format!(
                "{} (last={}, app={})",
                p.id, p.last_app_version, p.app_version
            ));
        }
    }
    if stale.is_empty() {
        CheckItem {
            id: "profile_app_version".into(),
            name: "Profile App Version Convergence".into(),
            status: CheckStatus::Ok,
            summary: "All isolated profiles match installed app version".into(),
            detail: String::new(),
            fixable: false,
            remediation: String::new(),
        }
    } else {
        CheckItem {
            id: "profile_app_version".into(),
            name: "Profile App Version Convergence".into(),
            status: CheckStatus::Warn,
            summary: format!("{} profile(s) need version convergence", stale.len()),
            detail: stale.join("; "),
            fixable: false,
            remediation: "Run `agymate profile sync` to converge stopped profiles".into(),
        }
    }
}

fn check_profile_oauth(instances: &[Instance]) -> CheckItem {
    let mut issues = Vec::new();
    for inst in instances {
        if !inst.account_mismatch.is_empty() {
            issues.push(format!("{}: account mismatch ({})", inst.id, inst.account_mismatch));
        } else if matches!(inst.auth_state.as_str(), "expired" | "missing" | "no_refresh_token") {
            issues.push(format!("{}: {}", inst.id, inst.auth_state));
        }
    }
    if issues.is_empty() {
        CheckItem {
            id: "profile_oauth".into(),
            name: "Profile OAuth Session Health".into(),
            status: CheckStatus::Ok,
            summary: format!("Checked {} instance(s); OAuth healthy", instances.len()),
            detail: String::new(),
            fixable: false,
            remediation: String::new(),
        }
    } else {
        CheckItem {
            id: "profile_oauth".into(),
            name: "Profile OAuth Session Health".into(),
            status: CheckStatus::Warn,
            summary: format!("{} instance(s) have OAuth warnings", issues.len()),
            detail: issues.join("; "),
            fixable: false,
            remediation: "Re-authenticate the affected Antigravity profile".into(),
        }
    }
}

fn check_companion_hooks_sidecar(cfg: &Config) -> CheckItem {
    let profiles_dir = Path::new(&cfg.paths.profiles_dir);
    let (hooks_ok, hooks_total, hooks_missing) = check_hooks_installed(profiles_dir);
    let (sidecar_ok, sidecar_detail) = check_sidecar_in(&host_home_dir(), None);

    if hooks_ok == hooks_total && sidecar_ok {
        CheckItem {
            id: "companion_hooks_sidecar".into(),
            name: "Hooks & Sidecar Registration".into(),
            status: CheckStatus::Ok,
            summary: format!("Hooks ({hooks_ok}/{hooks_total}) and Sidecar registered"),
            detail: sidecar_detail,
            fixable: false,
            remediation: String::new(),
        }
    } else {
        let mut parts = Vec::new();
        if hooks_ok < hooks_total {
            parts.push(format!(
                "hooks missing in {} target(s)",
                hooks_missing.len()
            ));
        }
        if !sidecar_ok {
            parts.push(format!("sidecar: {sidecar_detail}"));
        }
        CheckItem {
            id: "companion_hooks_sidecar".into(),
            name: "Hooks & Sidecar Registration".into(),
            status: CheckStatus::Warn,
            summary: parts.join("; "),
            detail: hooks_missing
                .iter()
                .map(|p| p.display().to_string())
                .collect::<Vec<_>>()
                .join(", "),
            fixable: true,
            remediation: "Run `agymate doctor --fix` or `agymate setup`".into(),
        }
    }
}

fn check_agent_config() -> CheckItem {
    let home = host_home_dir();
    let pdir = plugin_dir_in(&home);
    let plugin_json = pdir.join("plugin.json");
    let mcp_json = pdir.join("mcp_config.json");

    if !plugin_json.is_file() || !mcp_json.is_file() {
        return CheckItem {
            id: "agent_config".into(),
            name: "Antigravity Plugin & MCP Config".into(),
            status: CheckStatus::Warn,
            summary: "Embedded Antigravity plugin not installed".into(),
            detail: pdir.to_string_lossy().into_owned(),
            fixable: true,
            remediation: "Run `agymate doctor --fix` to extract the embedded plugin".into(),
        };
    }

    let valid_mcp = fs::read_to_string(&mcp_json)
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .and_then(|v| v.get("mcpServers").and_then(Value::as_object).cloned())
        .is_some_and(|m| !m.is_empty());

    let cli_bin = resolve_cli_binary(None);
    if valid_mcp {
        CheckItem {
            id: "agent_config".into(),
            name: "Antigravity Plugin & MCP Config".into(),
            status: CheckStatus::Ok,
            summary: "Antigravity plugin and MCP server manifest valid".into(),
            detail: format!("plugin={}, cli={}", pdir.display(), cli_bin.display()),
            fixable: false,
            remediation: String::new(),
        }
    } else {
        CheckItem {
            id: "agent_config".into(),
            name: "Antigravity Plugin & MCP Config".into(),
            status: CheckStatus::Warn,
            summary: "mcp_config.json is invalid or missing mcpServers".into(),
            detail: mcp_json.to_string_lossy().into_owned(),
            fixable: true,
            remediation: "Run `agymate doctor --fix` to re-extract plugin files".into(),
        }
    }
}

fn check_agy_updater(cfg: &Config) -> CheckItem {
    let st = updater::diagnose(cfg);
    let (status, fixable) = match st.state.as_str() {
        "up_to_date" | "unsupported" => (CheckStatus::Ok, false),
        "pending_ready" => (CheckStatus::Warn, false),
        "blocked_permissions" | "corrupted_pending" => (CheckStatus::Error, false),
        _ => (CheckStatus::Warn, false),
    };
    CheckItem {
        id: "agy_updater".into(),
        name: "Antigravity Client Updater".into(),
        status,
        summary: format!("[{}] {}", st.state, st.message),
        detail: st.details.join("; "),
        fixable,
        remediation: if st.owner_mismatch {
            "Run `agymate update-agy --fix-permissions`".into()
        } else if st.state == "pending_ready" {
            "Run `agymate update-agy --apply`".into()
        } else {
            String::new()
        },
    }
}

fn check_hub_token() -> CheckItem {
    let tok_path = hub_token_path();
    match read_hub_token() {
        Some(_) => CheckItem {
            id: "hub_token".into(),
            name: "Local Hub Auth Token".into(),
            status: CheckStatus::Ok,
            summary: "Hub auth token present and valid".into(),
            detail: tok_path.to_string_lossy().into_owned(),
            fixable: false,
            remediation: String::new(),
        },
        None => CheckItem {
            id: "hub_token".into(),
            name: "Local Hub Auth Token".into(),
            status: CheckStatus::Warn,
            summary: "Hub auth token missing or shorter than 32 chars".into(),
            detail: tok_path.to_string_lossy().into_owned(),
            fixable: true,
            remediation: "Run `agymate doctor --fix` to generate hub.token".into(),
        },
    }
}

fn check_dock_state(cfg: &Config, cdp_targets: &[TargetStatus]) -> CheckItem {
    let state_dir = if cfg.dock.state_dir.trim().is_empty() {
        dock_state_dir()
    } else {
        Path::new(&cfg.dock.state_dir).to_path_buf()
    };
    let injected = cdp_targets.iter().filter(|t| t.injected).count();
    CheckItem {
        id: "dock_state".into(),
        name: "Dock Offload & CDP State".into(),
        status: CheckStatus::Ok,
        summary: format!(
            "offloadMode={}, maxRunning={}, cdpTargets={} (injected={})",
            cfg.dock.offload_mode,
            cfg.dock.max_running,
            cdp_targets.len(),
            injected
        ),
        detail: format!("dockStateDir={}", state_dir.display()),
        fixable: false,
        remediation: String::new(),
    }
}

/// Applies safe, idempotent autofixes (hub token, hooks, sidecar, embedded plugin extraction,
/// broken profile symlinks, and host keychain symlink removal).
pub fn run_fix(cfg: &Config, instances: &[Instance]) -> FixReport {
    let mut report = FixReport::default();

    // 1. Ensure hub token exists.
    if read_hub_token().is_none() {
        match ensure_hub_token() {
            Ok(_) => report.fixed.push("hub_token: generated hub.token".into()),
            Err(e) => report.errors.push(format!("hub_token: {e}")),
        }
    } else {
        report.skipped.push("hub_token: already present".into());
    }

    // 2. Ensure hooks installed across host + profiles.
    match install_hooks(Path::new(&cfg.paths.profiles_dir)) {
        Ok(paths) => report
            .fixed
            .push(format!("hooks: updated {} file(s)", paths.len())),
        Err(e) => report.errors.push(format!("hooks: {e}")),
    }

    // 3. Ensure sidecar manifest installed across host + profiles.
    match install_sidecar_for_profiles(cfg, None) {
        Ok(paths) => report
            .fixed
            .push(format!("sidecar: updated {} manifest(s)", paths.len())),
        Err(e) => report.errors.push(format!("sidecar: {e}")),
    }

    // 4. Extract embedded Antigravity plugin into host home and isolated profiles.
    let host_home = host_home_dir();
    match extract_antigravity_plugin(&plugin_dir_in(&host_home)) {
        Ok(files) => report.fixed.push(format!(
            "plugin: extracted {} file(s) to host plugin dir",
            files.len()
        )),
        Err(e) => report.errors.push(format!("plugin(host): {e}")),
    }
    for inst in instances.iter().filter(|i| i.kind == KIND_PROFILE) {
        if inst.profile_dir.trim().is_empty() {
            continue;
        }
        let prof_home = Path::new(&inst.profile_dir).join("home");
        if prof_home.is_dir() {
            match extract_antigravity_plugin(&plugin_dir_in(&prof_home)) {
                Ok(_) => report
                    .fixed
                    .push(format!("plugin({}): extracted", inst.id)),
                Err(e) => report.errors.push(format!("plugin({}): {e}", inst.id)),
            }
        }
    }

    // 5. Heal broken symlinks and remove forbidden host Keychain symlinks inside profiles.
    for inst in instances.iter().filter(|i| i.kind == KIND_PROFILE) {
        if inst.broken_symlinks == 0 && !inst.host_keychain_linked {
            continue;
        }
        let prof_home = Path::new(&inst.profile_dir).join("home");
        if !prof_home.is_dir() {
            continue;
        }
        let policy = if inst.symlink_policy.trim().is_empty() {
            SYMLINK_POLICY_FULL
        } else {
            inst.symlink_policy.as_str()
        };
        let res = heal_home_symlinks(&host_home, &prof_home, policy);
        report.fixed.push(format!(
            "symlinks({}): repaired={}, removed={}",
            inst.id,
            res.repaired.len(),
            res.removed.len()
        ));
    }

    report
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn run_checks_returns_complete_diagnostic_report() {
        let tmp = tempfile::tempdir().unwrap();
        let mut cfg = Config::default();
        cfg.paths.profiles_dir = tmp.path().join("profiles").to_string_lossy().into_owned();
        cfg.paths.main_app_path = tmp.path().join("Missing.app").to_string_lossy().into_owned();

        let inst = Instance {
            id: "work".into(),
            kind: KIND_PROFILE.into(),
            name: "work".into(),
            broken_symlinks: 1,
            host_keychain_linked: true,
            auth_state: "expired".into(),
            version_stale: true,
            ..Default::default()
        };

        let report = run_checks(&cfg, &[inst], &[]);
        assert_eq!(report.checks.len(), 10);
        assert_eq!(
            report.counts.ok + report.counts.warn + report.counts.error,
            report.checks.len()
        );
        let sym_check = report
            .checks
            .iter()
            .find(|c| c.id == "profile_symlinks")
            .unwrap();
        assert_eq!(sym_check.status, CheckStatus::Error);
        assert!(sym_check.fixable);
    }
}
