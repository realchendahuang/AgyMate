//! Self-contained setup, embedded Antigravity plugin extraction, and clean uninstall pipeline.

use crate::hooks::{install_hooks, uninstall_hooks};
use crate::service::{install_service, service_status, uninstall_service};
use crate::sidecar::{install_sidecar_for_profiles, uninstall_sidecar_for_profiles};
use agymate_core::binary::resolve_cli_binary;
use agymate_core::config::Config;
use agymate_core::paths::{
    config_dir, config_path, data_dir, ensure_hub_token, host_home_dir, is_isolated_sandbox_home,
};
use agymate_instances::{KIND_PROFILE, discover_all};
use anyhow::{Context, Result};
use rust_embed::RustEmbed;
use serde::{Deserialize, Serialize};
use serde_json::json;
use std::fs;
use std::path::{Path, PathBuf};

/// Embedded `antigravity-plugin/` directory bundled inside the single AgyMate binary.
#[derive(RustEmbed)]
#[folder = "../../antigravity-plugin"]
pub struct AntigravityPluginAssets;

/// Options controlling [`run_setup`].
/// By default, redundant Antigravity plugin & legacy Web Sidecar are disabled to avoid
/// duplicating `~/.agents/skills/` and bloating agent context (native `AgyMate.app` +
/// CDP HUD + CLI + Hooks are used instead). Pass `skip_plugin: false` / `skip_sidecar: false`
/// to explicitly opt in.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SetupOpts {
    #[serde(default)]
    pub cli_bin: Option<String>,
    #[serde(default)]
    pub skip_service: bool,
    #[serde(default)]
    pub skip_hooks: bool,
    #[serde(default = "default_true_opt")]
    pub skip_sidecar: bool,
    #[serde(default = "default_true_opt")]
    pub skip_plugin: bool,
    #[serde(default)]
    pub skip_runtime: bool,
    #[serde(default)]
    pub dry_run: bool,
}

fn default_true_opt() -> bool {
    true
}

impl Default for SetupOpts {
    fn default() -> Self {
        Self {
            cli_bin: None,
            skip_service: false,
            skip_hooks: false,
            skip_sidecar: true,
            skip_plugin: true,
            skip_runtime: false,
            dry_run: false,
        }
    }
}

/// Removes legacy/redundant `~/.gemini/config/plugins/agymate` and `sidecars/agymate`
/// across host home and all isolated profiles to prevent Skill duplication/conflicts.
pub fn remove_legacy_plugin_and_sidecar(cfg: &Config) -> (usize, usize) {
    let mut removed_plugins = 0usize;
    let mut homes = vec![host_home_dir()];
    for inst in discover_all(cfg) {
        if inst.kind == KIND_PROFILE && !inst.profile_dir.trim().is_empty() {
            let prof_home = Path::new(&inst.profile_dir).join("home");
            if prof_home.is_dir() {
                homes.push(prof_home);
            }
        }
    }
    for h in &homes {
        let pdir = plugin_dir_in(h);
        if pdir.exists() && fs::remove_dir_all(&pdir).is_ok() {
            removed_plugins += 1;
        }
    }
    let removed_sidecars = uninstall_sidecar_for_profiles(cfg)
        .map(|v| v.len())
        .unwrap_or(0);
    (removed_plugins, removed_sidecars)
}

/// One step outcome inside [`SetupReport`].
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SetupStep {
    pub id: String,
    pub name: String,
    /// `"ok" | "skipped" | "error"`
    pub status: String,
    pub detail: String,
}

/// Aggregate result of the 6-step [`run_setup`] pipeline.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SetupReport {
    pub ok: bool,
    pub steps: Vec<SetupStep>,
}

/// Options controlling [`run_uninstall`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct UninstallOpts {
    #[serde(default)]
    pub dry_run: bool,
    #[serde(default)]
    pub purge: bool,
    #[serde(default)]
    pub no_service: bool,
    #[serde(default)]
    pub keep_app: bool,
}

/// Aggregate result of [`run_uninstall`].
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct UninstallReport {
    pub ok: bool,
    pub dry_run: bool,
    pub removed: Vec<String>,
    pub skipped: Vec<String>,
    pub errors: Vec<String>,
}

/// Returns `<home_dir>/.gemini/config/plugins/agymate`.
pub fn plugin_dir_in(home_dir: &Path) -> PathBuf {
    home_dir
        .join(".gemini")
        .join("config")
        .join("plugins")
        .join("agymate")
}

/// Atomically extracts the embedded `antigravity-plugin` assets into `target_dir`,
/// setting `0755` permissions on `.sh` scripts on Unix and adapting `mcp_config.json` on Windows.
pub fn extract_antigravity_plugin(target_dir: &Path) -> Result<Vec<PathBuf>> {
    let parent = target_dir
        .parent()
        .ok_or_else(|| anyhow::anyhow!("target_dir has no parent: {}", target_dir.display()))?;
    fs::create_dir_all(parent)
        .with_context(|| format!("create plugin parent dir {}", parent.display()))?;

    let staging = tempfile::Builder::new()
        .prefix(".agymate-plugin-")
        .tempdir_in(parent)
        .context("create plugin staging tempdir")?;

    let mut rel_paths = Vec::new();
    for asset_path in AntigravityPluginAssets::iter() {
        let rel = asset_path.as_ref();
        let Some(embedded) = AntigravityPluginAssets::get(rel) else {
            continue;
        };
        let out_path = staging.path().join(rel);
        if let Some(p) = out_path.parent() {
            fs::create_dir_all(p)?;
        }

        let data: Vec<u8> = if cfg!(windows) && rel == "mcp_config.json" {
            let cli_bin = resolve_cli_binary(None).to_string_lossy().into_owned();
            let doc = json!({
                "mcpServers": {
                    "hub": {
                        "command": cli_bin,
                        "args": ["mcp"]
                    }
                }
            });
            let mut b = serde_json::to_vec_pretty(&doc)?;
            b.push(b'\n');
            b
        } else {
            embedded.data.into_owned()
        };

        fs::write(&out_path, &data)
            .with_context(|| format!("write plugin asset {}", out_path.display()))?;

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = if rel.ends_with(".sh") { 0o755 } else { 0o644 };
            fs::set_permissions(&out_path, fs::Permissions::from_mode(mode))?;
        }

        rel_paths.push(rel.to_string());
    }

    let staging_path = staging.keep();
    let backup = if target_dir.exists() {
        let b = parent.join(format!(
            ".agymate-plugin-bak-{}",
            chrono::Utc::now().timestamp_nanos_opt().unwrap_or(0)
        ));
        fs::rename(target_dir, &b).with_context(|| {
            format!(
                "backup existing plugin {} -> {}",
                target_dir.display(),
                b.display()
            )
        })?;
        Some(b)
    } else {
        None
    };

    if let Err(err) = fs::rename(&staging_path, target_dir) {
        if let Some(ref b) = backup {
            let _ = fs::rename(b, target_dir);
        }
        let _ = fs::remove_dir_all(&staging_path);
        return Err(err).with_context(|| format!("install plugin to {}", target_dir.display()));
    }

    if let Some(b) = backup {
        let _ = fs::remove_dir_all(b);
    }

    Ok(rel_paths.into_iter().map(|r| target_dir.join(r)).collect())
}

/// Runs the 6-step idempotent setup pipeline:
/// `config_migrate` -> `service` -> `hooks` -> `sidecar` -> `plugin` -> `runtime`.
pub fn run_setup(cfg: &Config, opts: &SetupOpts) -> SetupReport {
    let mut steps = Vec::with_capacity(6);

    // Step 1: config_migrate
    steps.push(if opts.dry_run {
        SetupStep {
            id: "config_migrate".into(),
            name: "Config & Hub Token".into(),
            status: "skipped".into(),
            detail: format!("dry-run: would ensure {}", config_path().display()),
        }
    } else {
        let mut norm = cfg.clone();
        norm.normalize();
        match norm.save().and_then(|()| ensure_hub_token()) {
            Ok(_) => SetupStep {
                id: "config_migrate".into(),
                name: "Config & Hub Token".into(),
                status: "ok".into(),
                detail: format!("saved {} and verified hub.token", config_path().display()),
            },
            Err(e) => SetupStep {
                id: "config_migrate".into(),
                name: "Config & Hub Token".into(),
                status: "error".into(),
                detail: e.to_string(),
            },
        }
    });

    // Step 2: service
    steps.push(if opts.skip_service || opts.dry_run {
        SetupStep {
            id: "service".into(),
            name: "Background Hub Service".into(),
            status: "skipped".into(),
            detail: if opts.dry_run {
                "dry-run: skipped service registration".into()
            } else {
                "skipped by option".into()
            },
        }
    } else if is_isolated_sandbox_home() {
        SetupStep {
            id: "service".into(),
            name: "Background Hub Service".into(),
            status: "skipped".into(),
            detail: "skipped inside isolated sandbox HOME".into(),
        }
    } else {
        match install_service(opts.cli_bin.as_deref()) {
            Ok(st) => SetupStep {
                id: "service".into(),
                name: "Background Hub Service".into(),
                status: "ok".into(),
                detail: format!("{} ({})", st.label, st.details),
            },
            Err(e) => SetupStep {
                id: "service".into(),
                name: "Background Hub Service".into(),
                status: "error".into(),
                detail: e.to_string(),
            },
        }
    });

    // Step 3: hooks
    steps.push(if opts.skip_hooks || opts.dry_run {
        SetupStep {
            id: "hooks".into(),
            name: "Antigravity Lifecycle Hooks".into(),
            status: "skipped".into(),
            detail: if opts.dry_run {
                "dry-run: would install hooks".into()
            } else {
                "skipped by option".into()
            },
        }
    } else {
        match install_hooks(Path::new(&cfg.paths.profiles_dir)) {
            Ok(updated) => SetupStep {
                id: "hooks".into(),
                name: "Antigravity Lifecycle Hooks".into(),
                status: "ok".into(),
                detail: format!("installed into {} hooks.json file(s)", updated.len()),
            },
            Err(e) => SetupStep {
                id: "hooks".into(),
                name: "Antigravity Lifecycle Hooks".into(),
                status: "error".into(),
                detail: e.to_string(),
            },
        }
    });

    // Step 4: sidecar (disabled by default; cleans stale sidecar manifests to avoid redundancy)
    steps.push(if opts.dry_run {
        SetupStep {
            id: "sidecar".into(),
            name: "Antigravity Sidecar".into(),
            status: "skipped".into(),
            detail: if opts.skip_sidecar {
                "dry-run: sidecar disabled by default (native AgyMate.app + CDP HUD active)".into()
            } else {
                "dry-run: would write sidecar.json".into()
            },
        }
    } else if opts.skip_sidecar {
        let cleaned = uninstall_sidecar_for_profiles(cfg)
            .map(|v| v.len())
            .unwrap_or(0);
        SetupStep {
            id: "sidecar".into(),
            name: "Antigravity Sidecar".into(),
            status: "ok".into(),
            detail: if cleaned > 0 {
                format!("cleaned {cleaned} legacy sidecar manifest(s) (disabled by default)")
            } else {
                "not installed (disabled by default; using native AgyMate.app + CDP HUD)".into()
            },
        }
    } else {
        match install_sidecar_for_profiles(cfg, opts.cli_bin.as_deref()) {
            Ok(paths) => SetupStep {
                id: "sidecar".into(),
                name: "Antigravity Sidecar".into(),
                status: "ok".into(),
                detail: format!("registered {} sidecar manifest(s)", paths.len()),
            },
            Err(e) => SetupStep {
                id: "sidecar".into(),
                name: "Antigravity Sidecar".into(),
                status: "error".into(),
                detail: e.to_string(),
            },
        }
    });

    // Step 5: plugin (disabled by default; cleans legacy conflicting plugin dir)
    steps.push(if opts.dry_run {
        SetupStep {
            id: "plugin".into(),
            name: "Antigravity Plugin".into(),
            status: "skipped".into(),
            detail: if opts.skip_plugin {
                "dry-run: plugin disabled by default to avoid skill conflicts".into()
            } else {
                "dry-run: would extract antigravity-plugin".into()
            },
        }
    } else if opts.skip_plugin {
        let (cleaned_plugins, _) = remove_legacy_plugin_and_sidecar(cfg);
        SetupStep {
            id: "plugin".into(),
            name: "Antigravity Plugin".into(),
            status: "ok".into(),
            detail: if cleaned_plugins > 0 {
                format!("removed {cleaned_plugins} legacy conflicting plugin dir(s)")
            } else {
                "not installed (disabled by default to avoid skill conflicts)".into()
            },
        }
    } else {
        let mut count = 0usize;
        let mut errs = Vec::new();
        let host_plugin = plugin_dir_in(&host_home_dir());
        match extract_antigravity_plugin(&host_plugin) {
            Ok(_) => count += 1,
            Err(e) => errs.push(format!("host: {e}")),
        }
        for inst in discover_all(cfg) {
            if inst.kind != KIND_PROFILE || inst.profile_dir.trim().is_empty() {
                continue;
            }
            let prof_home = Path::new(&inst.profile_dir).join("home");
            if prof_home.is_dir() {
                match extract_antigravity_plugin(&plugin_dir_in(&prof_home)) {
                    Ok(_) => count += 1,
                    Err(e) => errs.push(format!("{}: {e}", inst.id)),
                }
            }
        }
        if errs.is_empty() {
            SetupStep {
                id: "plugin".into(),
                name: "Embedded Antigravity Plugin".into(),
                status: "ok".into(),
                detail: format!("extracted plugin into {count} location(s)"),
            }
        } else {
            SetupStep {
                id: "plugin".into(),
                name: "Embedded Antigravity Plugin".into(),
                status: "error".into(),
                detail: errs.join("; "),
            }
        }
    });

    // Step 6: runtime
    steps.push(if opts.skip_runtime {
        SetupStep {
            id: "runtime".into(),
            name: "Runtime Verification".into(),
            status: "skipped".into(),
            detail: "skipped by option".into(),
        }
    } else {
        let st = service_status();
        SetupStep {
            id: "runtime".into(),
            name: "Runtime Verification".into(),
            status: "ok".into(),
            detail: format!(
                "listenAddr={}, serviceInstalled={}, serviceRunning={}",
                cfg.listen_addr, st.installed, st.running
            ),
        }
    });

    let ok = steps.iter().all(|s| s.status != "error");
    SetupReport { ok, steps }
}

/// Performs a clean uninstall of AgyMate hooks, sidecar, plugin, optional background service,
/// optional desktop app, and optional purged config/data directories.
pub fn run_uninstall(cfg: &Config, opts: &UninstallOpts) -> UninstallReport {
    let mut report = UninstallReport {
        ok: true,
        dry_run: opts.dry_run,
        ..Default::default()
    };

    // 1. Background service
    if opts.no_service {
        report.skipped.push("service (--no-service)".into());
    } else if opts.dry_run {
        report.removed.push("service (dry-run)".into());
    } else if is_isolated_sandbox_home() {
        report
            .skipped
            .push("service (isolated sandbox HOME guard)".into());
    } else {
        match uninstall_service() {
            Ok(st) => report.removed.push(format!("service: {}", st.details)),
            Err(e) => report.errors.push(format!("service: {e}")),
        }
    }

    // 2. Hooks
    if opts.dry_run {
        report.removed.push("hooks (dry-run)".into());
    } else {
        match uninstall_hooks(Path::new(&cfg.paths.profiles_dir)) {
            Ok(paths) => report
                .removed
                .push(format!("hooks: cleaned {} file(s)", paths.len())),
            Err(e) => report.errors.push(format!("hooks: {e}")),
        }
    }

    // 3. Sidecar
    if opts.dry_run {
        report.removed.push("sidecar (dry-run)".into());
    } else {
        match uninstall_sidecar_for_profiles(cfg) {
            Ok(paths) => report
                .removed
                .push(format!("sidecar: removed {} dir(s)", paths.len())),
            Err(e) => report.errors.push(format!("sidecar: {e}")),
        }
    }

    // 4. Plugin directories
    let mut plugin_dirs = vec![plugin_dir_in(&host_home_dir())];
    for inst in discover_all(cfg) {
        if inst.kind == KIND_PROFILE && !inst.profile_dir.trim().is_empty() {
            plugin_dirs.push(plugin_dir_in(&Path::new(&inst.profile_dir).join("home")));
        }
    }
    for pdir in plugin_dirs {
        if !pdir.exists() {
            continue;
        }
        if opts.dry_run {
            report
                .removed
                .push(format!("plugin: {} (dry-run)", pdir.display()));
        } else if let Err(e) = fs::remove_dir_all(&pdir) {
            report
                .errors
                .push(format!("plugin {}: {e}", pdir.display()));
        } else {
            report.removed.push(format!("plugin: {}", pdir.display()));
        }
    }

    // 5. Optional macOS desktop app removal (respects --keep-app and isolated home guard)
    if cfg!(target_os = "macos") {
        let app_bundle = PathBuf::from("/Applications/AgyMate.app");
        if opts.keep_app {
            report.skipped.push("AgyMate.app (--keep-app)".into());
        } else if is_isolated_sandbox_home() {
            report
                .skipped
                .push("AgyMate.app (isolated sandbox HOME guard)".into());
        } else if app_bundle.exists() {
            if opts.dry_run {
                report
                    .removed
                    .push(format!("{} (dry-run)", app_bundle.display()));
            } else if let Err(e) = fs::remove_dir_all(&app_bundle) {
                report
                    .errors
                    .push(format!("remove {}: {e}", app_bundle.display()));
            } else {
                report.removed.push(app_bundle.display().to_string());
            }
        }
    }

    // 6. Optional --purge of config & data dirs
    if opts.purge {
        for dir in [config_dir(), data_dir()] {
            if !dir.exists() {
                continue;
            }
            if opts.dry_run {
                report
                    .removed
                    .push(format!("purge: {} (dry-run)", dir.display()));
            } else if let Err(e) = fs::remove_dir_all(&dir) {
                report
                    .errors
                    .push(format!("purge {}: {e}", dir.display()));
            } else {
                report.removed.push(format!("purge: {}", dir.display()));
            }
        }
    } else {
        report
            .skipped
            .push("config & data dirs preserved (pass --purge to remove)".into());
    }

    report.ok = report.errors.is_empty();
    report
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn extract_antigravity_plugin_writes_embedded_files_and_script_permissions() {
        let tmp = tempfile::tempdir().unwrap();
        let target = tmp.path().join("plugins").join("agymate");
        let extracted = extract_antigravity_plugin(&target).unwrap();
        assert!(!extracted.is_empty());
        assert!(target.join("plugin.json").is_file());
        assert!(target.join("mcp_config.json").is_file());
        assert!(target.join("scripts").join("run-mcp.sh").is_file());
        assert!(target.join("skills").join("agymate").join("SKILL.md").is_file());

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(target.join("scripts").join("run-mcp.sh"))
                .unwrap()
                .permissions()
                .mode();
            assert_eq!(mode & 0o111, 0o111, "run-mcp.sh must be executable");
        }

        // Re-extracting onto an existing directory must atomically replace it cleanly
        let extracted2 = extract_antigravity_plugin(&target).unwrap();
        assert_eq!(extracted.len(), extracted2.len());
    }

    #[test]
    fn dry_run_setup_and_uninstall_make_no_changes() {
        let tmp = tempfile::tempdir().unwrap();
        let mut cfg = Config::default();
        cfg.paths.profiles_dir = tmp.path().join("profiles").to_string_lossy().into_owned();

        let setup_rep = run_setup(
            &cfg,
            &SetupOpts {
                dry_run: true,
                ..Default::default()
            },
        );
        assert!(setup_rep.ok);
        assert_eq!(setup_rep.steps.len(), 6);

        let uninst_rep = run_uninstall(
            &cfg,
            &UninstallOpts {
                dry_run: true,
                purge: true,
                no_service: true,
                keep_app: true,
            },
        );
        assert!(uninst_rep.ok);
        assert!(uninst_rep.dry_run);
    }
}
