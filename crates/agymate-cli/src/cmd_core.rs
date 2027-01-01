//! Core CLI commands: init, setup, uninstall, config, serve, service, open, launch,
//! doctor, update-agy, install-hooks, hook, sidecar-proxy, mcp, and version.

use crate::shims::{install_shell_mcp_config, install_shims, uninstall_shims};
use agymate_core::Config;
use agymate_core::paths::config_path;
use agymate_core::redact::redact_text;
use agymate_core::version::VersionInfo;
use agymate_instances::{
    LaunchOpts, discover_all, ensure_main_app_launcher_stub, launch_instance,
};
use agymate_mcpapp::McpAppServer;
use agymate_ops::{
    ApplyOpts, SetupOpts, UninstallOpts, apply_pending_update, diagnose, fix_permissions,
    ingest_from_stdin, install_hooks, install_service, restart_service, run_checks, run_fix,
    run_setup, run_sidecar_proxy, run_uninstall, service_status, uninstall_service,
};
use anyhow::{Result, bail};
use clap::{Args, Subcommand};
use serde_json::json;
use std::path::Path;
use std::process::Command;

#[derive(Debug, Args)]
pub struct InitArgs {
    #[arg(long)]
    pub dry_run: bool,
    #[arg(long)]
    pub json: bool,
    #[arg(long)]
    pub no_shim: bool,
    #[arg(long)]
    pub no_shell_mcp: bool,
}

#[derive(Debug, Args)]
pub struct SetupArgs {
    #[arg(long)]
    pub bin: Option<String>,
    #[arg(long)]
    pub dry_run: bool,
    #[arg(long)]
    pub minimal: bool,
    #[arg(long)]
    pub no_service: bool,
    #[arg(long)]
    pub no_hooks: bool,
    #[arg(long)]
    pub no_sidecar: bool,
    #[arg(long)]
    pub no_plugin: bool,
    #[arg(long)]
    pub with_sidecar: bool,
    #[arg(long)]
    pub with_plugin: bool,
    #[arg(long)]
    pub no_wait: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct UninstallArgs {
    #[arg(long)]
    pub dry_run: bool,
    #[arg(long)]
    pub purge: bool,
    #[arg(long)]
    pub no_service: bool,
    #[arg(long)]
    pub keep_app: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct ConfigArgs {
    #[command(subcommand)]
    pub cmd: ConfigCmd,
}

#[derive(Debug, Subcommand)]
pub enum ConfigCmd {
    Path,
    Show {
        #[arg(long)]
        unmasked: bool,
    },
    Set {
        key: String,
        value: String,
    },
    Reset {
        #[arg(long)]
        yes: bool,
    },
}

#[derive(Debug, Args)]
pub struct ServeArgs {
    #[arg(long)]
    pub addr: Option<String>,
}

#[derive(Debug, Args)]
pub struct ServiceArgs {
    #[command(subcommand)]
    pub cmd: ServiceCmd,
}

#[derive(Debug, Subcommand)]
pub enum ServiceCmd {
    Install {
        #[arg(long)]
        bin: Option<String>,
    },
    Uninstall,
    Restart,
    Status {
        #[arg(long)]
        json: bool,
    },
}

#[derive(Debug, Args)]
pub struct OpenArgs {
    pub view: Option<String>,
    #[arg(long)]
    pub web: bool,
}

#[derive(Debug, Args)]
pub struct LaunchArgs {
    pub workspace: Option<String>,
    #[arg(long)]
    pub ide: bool,
    #[arg(long)]
    pub instance: Option<String>,
    #[arg(long)]
    pub no_cdp: bool,
    #[arg(long)]
    pub restart: bool,
    #[arg(long)]
    pub install_app: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct DoctorArgs {
    #[arg(long)]
    pub fix: bool,
    #[arg(long)]
    pub json: bool,
    #[arg(long)]
    pub redact: bool,
}

#[derive(Debug, Args)]
pub struct UpdateAgyArgs {
    #[arg(long)]
    pub status: bool,
    #[arg(long)]
    pub fix_permissions: bool,
    #[arg(long)]
    pub apply: bool,
    #[arg(long)]
    pub dry_run: bool,
    #[arg(long)]
    pub relaunch: bool,
    #[arg(long)]
    pub quit_running: bool,
    #[arg(long)]
    pub interactive: bool,
    #[arg(long)]
    pub force: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct HookArgs {
    #[arg(long)]
    pub event: Option<String>,
}

#[derive(Debug, Args)]
pub struct VersionArgs {
    #[arg(long)]
    pub json: bool,
}

pub fn run_init(cfg: &Config, args: InitArgs) -> Result<i32> {
    let setup_report = run_setup(
        cfg,
        &SetupOpts {
            dry_run: args.dry_run,
            ..Default::default()
        },
    );
    let shims = if args.no_shim {
        None
    } else {
        Some(install_shims(None, None, args.dry_run)?)
    };
    let shell_mcp = if args.no_shell_mcp {
        None
    } else {
        Some(
            install_shell_mcp_config(args.dry_run)?
                .to_string_lossy()
                .into_owned(),
        )
    };

    if args.json {
        println!(
            "{}",
            serde_json::to_string_pretty(&json!({
                "ok": setup_report.ok,
                "setup": setup_report,
                "shims": shims,
                "shellMcp": shell_mcp,
            }))?
        );
    } else {
        for s in &setup_report.steps {
            println!("[{}] {}: {}", s.status, s.name, s.detail);
        }
        if let Some(sh) = shims {
            println!("Shims: {}", sh.installed.join(", "));
        }
        if let Some(p) = shell_mcp {
            println!("Shell MCP configured: {p}");
        }
    }
    Ok(if setup_report.ok { 0 } else { 1 })
}

pub fn run_setup_cmd(cfg: &Config, args: SetupArgs) -> Result<i32> {
    let opts = SetupOpts {
        cli_bin: args.bin,
        skip_service: args.no_service || args.minimal,
        skip_hooks: args.no_hooks,
        skip_sidecar: !args.with_sidecar || args.no_sidecar || args.minimal,
        skip_plugin: !args.with_plugin || args.no_plugin,
        skip_runtime: args.no_wait,
        dry_run: args.dry_run,
    };
    let report = run_setup(cfg, &opts);
    if args.json {
        println!("{}", serde_json::to_string_pretty(&report)?);
    } else {
        for s in &report.steps {
            println!("[{}] {}: {}", s.status, s.name, s.detail);
        }
    }
    Ok(if report.ok { 0 } else { 1 })
}

pub fn run_uninstall_cmd(cfg: &Config, args: UninstallArgs) -> Result<i32> {
    let report = run_uninstall(
        cfg,
        &UninstallOpts {
            dry_run: args.dry_run,
            purge: args.purge,
            no_service: args.no_service,
            keep_app: args.keep_app,
        },
    );
    let _ = uninstall_shims(None, args.dry_run);

    if args.json {
        println!("{}", serde_json::to_string_pretty(&report)?);
    } else {
        for r in &report.removed {
            println!("removed: {r}");
        }
        for s in &report.skipped {
            println!("skipped: {s}");
        }
        for e in &report.errors {
            eprintln!("error: {e}");
        }
    }
    Ok(if report.ok { 0 } else { 1 })
}

pub fn run_config_cmd(args: ConfigArgs) -> Result<i32> {
    match args.cmd {
        ConfigCmd::Path => {
            println!("{}", config_path().display());
        }
        ConfigCmd::Show { unmasked } => {
            let cfg = Config::load()?;
            let out = if unmasked { cfg } else { cfg.masked_copy() };
            println!("{}", serde_json::to_string_pretty(&out)?);
        }
        ConfigCmd::Set { key, value } => {
            let mut cfg = Config::load()?;
            cfg.set_dotted_key(&key, &value)?;
            cfg.save()?;
            println!("updated {key}");
        }
        ConfigCmd::Reset { yes } => {
            if !yes {
                bail!("pass --yes to confirm resetting config.json to defaults");
            }
            let cfg = Config::default();
            cfg.save()?;
            println!("reset {} to defaults", config_path().display());
        }
    }
    Ok(0)
}

pub async fn run_serve_cmd(cfg: Config, args: ServeArgs) -> Result<i32> {
    agymate_hub::serve(cfg, args.addr).await?;
    Ok(0)
}

pub fn run_service_cmd(args: ServiceArgs) -> Result<i32> {
    match args.cmd {
        ServiceCmd::Install { bin } => {
            let st = install_service(bin.as_deref())?;
            println!("{}", serde_json::to_string_pretty(&st)?);
        }
        ServiceCmd::Uninstall => {
            let st = uninstall_service()?;
            println!("{}", serde_json::to_string_pretty(&st)?);
        }
        ServiceCmd::Restart => {
            let st = restart_service()?;
            println!("{}", serde_json::to_string_pretty(&st)?);
        }
        ServiceCmd::Status { json } => {
            let st = service_status();
            if json {
                println!("{}", serde_json::to_string_pretty(&st)?);
            } else {
                println!(
                    "service={} installed={} running={} ({})",
                    st.label, st.installed, st.running, st.details
                );
            }
        }
    }
    Ok(0)
}

pub fn run_open_cmd(cfg: &Config, args: OpenArgs) -> Result<i32> {
    let base = format!("http://{}", cfg.listen_addr);
    let url = match args.view.as_deref().map(str::trim) {
        Some(v) if !v.is_empty() => format!("{base}/#{v}"),
        _ => base,
    };

    if !args.web && cfg!(target_os = "macos") && Path::new("/Applications/AgyMate.app").is_dir() {
        let status = Command::new("open").args(["-a", "AgyMate"]).status()?;
        if status.success() {
            return Ok(0);
        }
    }

    #[cfg(target_os = "macos")]
    {
        Command::new("open").arg(&url).status()?;
    }
    #[cfg(target_os = "linux")]
    {
        Command::new("xdg-open").arg(&url).status()?;
    }
    #[cfg(target_os = "windows")]
    {
        Command::new("cmd").args(["/C", "start", "", &url]).status()?;
    }
    println!("{url}");
    Ok(0)
}

pub fn run_launch_cmd(cfg: &Config, args: LaunchArgs) -> Result<i32> {
    if args.install_app {
        let stub = ensure_main_app_launcher_stub(cfg)?;
        if args.json {
            println!(
                "{}",
                serde_json::to_string_pretty(&json!({
                    "ok": true,
                    "launcherApp": stub.to_string_lossy(),
                }))?
            );
        } else {
            println!("installed launcher stub: {}", stub.display());
        }
        return Ok(0);
    }

    let target_id = if let Some(inst) = args.instance.as_deref().filter(|s| !s.trim().is_empty()) {
        inst.to_string()
    } else if args.ide {
        "ide".to_string()
    } else if let Some(ws) = args.workspace.as_deref()
        && let Some(bound) = cfg.resolve_workspace_binding(ws)
    {
        bound
    } else {
        "main".to_string()
    };

    let opts = LaunchOpts {
        workspace: args.workspace.unwrap_or_default(),
        force_heal: false,
        enable_cdp: !args.no_cdp && cfg.cdp.enabled,
        restart_with_cdp: args.restart,
    };

    let res = launch_instance(cfg, &target_id, &opts)?;
    if args.json {
        println!("{}", serde_json::to_string_pretty(&res)?);
    } else {
        println!(
            "launched {} (pid={}, alreadyRunning={})",
            res.instance_id, res.pid, res.already_running
        );
    }
    Ok(0)
}

pub fn run_doctor_cmd(cfg: &Config, args: DoctorArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let fix = if args.fix {
        Some(run_fix(cfg, &instances))
    } else {
        None
    };
    let fresh_instances = if args.fix {
        discover_all(cfg)
    } else {
        instances
    };
    let report = run_checks(cfg, &fresh_instances, &[]);

    let output = if args.json {
        serde_json::to_string_pretty(&json!({
            "doctor": report,
            "fix": fix,
        }))?
    } else {
        let mut lines = Vec::new();
        for c in &report.checks {
            let tag = match c.status {
                agymate_ops::CheckStatus::Ok => "OK",
                agymate_ops::CheckStatus::Warn => "WARN",
                agymate_ops::CheckStatus::Error => "ERR",
            };
            lines.push(format!("[{tag}] {}: {}", c.name, c.summary));
            if !c.remediation.is_empty() {
                lines.push(format!("      -> {}", c.remediation));
            }
        }
        if let Some(ref f) = fix {
            for item in &f.fixed {
                lines.push(format!("fixed: {item}"));
            }
            for err in &f.errors {
                lines.push(format!("fix error: {err}"));
            }
        }
        lines.join("\n")
    };

    let final_out = if args.redact {
        redact_text(&output)
    } else {
        output
    };
    println!("{final_out}");
    Ok(if report.counts.error > 0 { 1 } else { 0 })
}

pub fn run_update_agy_cmd(cfg: &Config, args: UpdateAgyArgs) -> Result<i32> {
    if args.fix_permissions {
        let res = fix_permissions(cfg, args.interactive)?;
        if args.json {
            println!("{}", serde_json::to_string_pretty(&res)?);
        } else {
            println!("{}", res.message);
        }
        return Ok(if res.fixed { 0 } else { 1 });
    }

    if args.apply {
        let res = apply_pending_update(
            cfg,
            &ApplyOpts {
                dry_run: args.dry_run,
                quit_running: args.quit_running || args.force,
                skip_codesign_verify: false,
            },
        )?;
        if args.relaunch && res.applied && !args.dry_run {
            let _ = launch_instance(
                cfg,
                "main",
                &LaunchOpts {
                    enable_cdp: cfg.cdp.enabled,
                    ..Default::default()
                },
            );
        }
        if args.json {
            println!("{}", serde_json::to_string_pretty(&res)?);
        } else {
            println!("{}", res.message);
        }
        return Ok(0);
    }

    // Default / --status
    let st = diagnose(cfg);
    if args.json {
        println!("{}", serde_json::to_string_pretty(&st)?);
    } else {
        println!(
            "state={} current={} pending={} message={}",
            st.state, st.current_version, st.pending_version, st.message
        );
    }
    Ok(0)
}

pub fn run_install_hooks_cmd(cfg: &Config) -> Result<i32> {
    let paths = install_hooks(Path::new(&cfg.paths.profiles_dir))?;
    println!("installed hooks into {} file(s)", paths.len());
    Ok(0)
}

pub async fn run_hook_cmd(cfg: &Config, args: HookArgs) -> Result<i32> {
    ingest_from_stdin(cfg, args.event.as_deref()).await?;
    Ok(0)
}

pub async fn run_sidecar_proxy_cmd(cfg: &Config) -> Result<i32> {
    run_sidecar_proxy(cfg).await?;
    Ok(0)
}

pub async fn run_mcp_cmd(cfg: &Config) -> Result<i32> {
    let srv = McpAppServer::from_config(cfg)?;
    srv.run_stdio().await?;
    Ok(0)
}

pub fn run_version_cmd(args: VersionArgs) -> Result<i32> {
    let info = VersionInfo::default();
    if args.json {
        println!("{}", serde_json::to_string_pretty(&info)?);
    } else {
        println!("agymate {}", info.full_version);
    }
    Ok(0)
}
