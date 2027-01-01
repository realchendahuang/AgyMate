//! `agymate` CLI binary entrypoint (Clap 4) with full Dock exit-code propagation.

mod cmd_core;
mod cmd_dock;
mod cmd_profile;
mod cmd_swarm;
mod cmd_telemetry;
mod shims;

use agymate_core::Config;
use anyhow::Result;
use clap::{Parser, Subcommand};
use std::process::ExitCode;

#[derive(Debug, Parser)]
#[command(
    name = "agymate",
    version = agymate_core::version::VERSION,
    about = "AgyMate — Antigravity local telemetry hub, multi-profile manager, and GeminiDock orchestrator"
)]
pub struct Cli {
    #[command(subcommand)]
    pub command: Commands,
}

#[derive(Debug, Subcommand)]
pub enum Commands {
    /// First-time initialization: setup, shims, and shell-mcp.
    Init(cmd_core::InitArgs),
    /// Run the 6-step idempotent setup pipeline.
    Setup(cmd_core::SetupArgs),
    /// Uninstall AgyMate service, hooks, sidecar, plugin, and shims.
    Uninstall(cmd_core::UninstallArgs),
    /// Inspect or edit AgyMate configuration.
    Config(cmd_core::ConfigArgs),
    /// Run the local loopback HTTP/SSE telemetry Hub server.
    Serve(cmd_core::ServeArgs),
    /// Manage the OS background service (launchd / systemd).
    Service(cmd_core::ServiceArgs),
    /// Open the AgyMate dashboard (desktop app or web UI).
    Open(cmd_core::OpenArgs),
    /// Launch Antigravity main, IDE, or workspace-bound profile.
    Launch(cmd_core::LaunchArgs),
    /// Show live accounts, instances, and Hub status.
    Status(cmd_telemetry::StatusArgs),
    /// Inspect remaining quotas or recommend the best account.
    Quota(cmd_telemetry::QuotaArgs),
    /// Generate a redacted session handoff brief and optionally switch account.
    Handoff(cmd_telemetry::HandoffArgs),
    /// Query SQLite token usage and equivalent API billing.
    Tokens(cmd_telemetry::TokensArgs),
    /// Full-text search Antigravity conversations across all instances.
    Search(cmd_telemetry::SearchArgs),
    /// Export a conversation transcript to Markdown.
    Export(cmd_telemetry::ExportArgs),
    /// Manage isolated Antigravity profiles and workspace bindings.
    Profile(cmd_profile::ProfileArgs),
    /// Run environment health diagnostics and optional safe autofix.
    Doctor(cmd_core::DoctorArgs),
    /// Scan or clean Brain/Conversations UUID caches.
    Cache(cmd_telemetry::CacheArgs),
    /// Diagnose, repair permissions, or apply pending Antigravity updates.
    UpdateAgy(cmd_core::UpdateAgyArgs),
    /// Inspect GeminiDock & Swarm subagent fleet telemetry.
    Fleet(cmd_swarm::FleetArgs),
    /// Orchestrate Ready-Queue DAG Swarms (also invoked via `gswarm`).
    Swarm(cmd_swarm::SwarmArgs),
    /// Orchestrate Gemini.app tasks, batches, pool, and MCP servers (also `grun`/`geminidock`).
    Dock(cmd_dock::DockArgs),
    /// Install Antigravity lifecycle hooks across host and profiles.
    InstallHooks,
    #[command(hide = true)]
    Hook(cmd_core::HookArgs),
    #[command(hide = true)]
    SidecarProxy,
    #[command(hide = true)]
    Mcp,
    /// Print build and version metadata.
    Version(cmd_core::VersionArgs),
}

async fn dispatch(cli: Cli) -> Result<i32> {
    match cli.command {
        Commands::Version(args) => cmd_core::run_version_cmd(args),
        Commands::Config(args) => cmd_core::run_config_cmd(args),
        Commands::Service(args) => cmd_core::run_service_cmd(args),
        other => {
            let cfg = Config::load().unwrap_or_default();
            match other {
                Commands::Init(args) => cmd_core::run_init(&cfg, args),
                Commands::Setup(args) => cmd_core::run_setup_cmd(&cfg, args),
                Commands::Uninstall(args) => cmd_core::run_uninstall_cmd(&cfg, args),
                Commands::Serve(args) => cmd_core::run_serve_cmd(cfg, args).await,
                Commands::Open(args) => cmd_core::run_open_cmd(&cfg, args),
                Commands::Launch(args) => cmd_core::run_launch_cmd(&cfg, args),
                Commands::Status(args) => cmd_telemetry::run_status_cmd(&cfg, args).await,
                Commands::Quota(args) => cmd_telemetry::run_quota_cmd(&cfg, args).await,
                Commands::Handoff(args) => cmd_telemetry::run_handoff_cmd(&cfg, args).await,
                Commands::Tokens(args) => cmd_telemetry::run_tokens_cmd(&cfg, args),
                Commands::Search(args) => cmd_telemetry::run_search_cmd(&cfg, args),
                Commands::Export(args) => cmd_telemetry::run_export_cmd(&cfg, args),
                Commands::Profile(args) => cmd_profile::run_profile_cmd(&cfg, args),
                Commands::Doctor(args) => cmd_core::run_doctor_cmd(&cfg, args),
                Commands::Cache(args) => cmd_telemetry::run_cache_cmd(&cfg, args),
                Commands::UpdateAgy(args) => cmd_core::run_update_agy_cmd(&cfg, args),
                Commands::Fleet(args) => cmd_swarm::run_fleet_cmd(&cfg, args).await,
                Commands::Swarm(args) => cmd_swarm::run_swarm_cmd(&cfg, args).await,
                Commands::Dock(args) => cmd_dock::run_dock_cmd(&cfg, args).await,
                Commands::InstallHooks => cmd_core::run_install_hooks_cmd(&cfg),
                Commands::Hook(args) => cmd_core::run_hook_cmd(&cfg, args).await,
                Commands::SidecarProxy => cmd_core::run_sidecar_proxy_cmd(&cfg).await,
                Commands::Mcp => cmd_core::run_mcp_cmd(&cfg).await,
                Commands::Version(_) | Commands::Config(_) | Commands::Service(_) => unreachable!(),
            }
        }
    }
}

#[tokio::main]
async fn main() -> ExitCode {
    tracing_subscriber::fmt()
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_default_env()
                .unwrap_or_else(|_| tracing_subscriber::EnvFilter::new("warn")),
        )
        .with_writer(std::io::stderr)
        .init();

    let cli = Cli::parse();
    match dispatch(cli).await {
        Ok(code) => ExitCode::from((code & 0xFF) as u8),
        Err(err) => {
            eprintln!("error: {err:#}");
            ExitCode::from(1)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use clap::Parser;
    use serde_json::Value;

    #[test]
    fn parses_core_telemetry_and_profile_commands() {
        let cases: &[&[&str]] = &[
            &["agymate", "init", "--dry-run", "--json", "--no-shim", "--no-shell-mcp"],
            &["agymate", "setup", "--dry-run", "--minimal", "--no-service", "--no-hooks", "--no-sidecar", "--no-plugin", "--no-wait", "--json"],
            &["agymate", "uninstall", "--dry-run", "--purge", "--no-service", "--keep-app", "--json"],
            &["agymate", "config", "path"],
            &["agymate", "config", "show", "--unmasked"],
            &["agymate", "config", "set", "pricing.currency", "CNY"],
            &["agymate", "config", "reset", "--yes"],
            &["agymate", "serve", "--addr", "127.0.0.1:4778"],
            &["agymate", "service", "status", "--json"],
            &["agymate", "open", "telemetry", "--web"],
            &["agymate", "launch", "/tmp/ws", "--ide", "--no-cdp", "--restart", "--json"],
            &["agymate", "status", "--json", "--watch", "--interval", "10"],
            &["agymate", "quota", "--best", "--pool", "gemini", "--json"],
            &["agymate", "handoff", "--pool", "claude", "--copy", "--no-redact", "--lang", "en", "--json"],
            &["agymate", "tokens", "--preset", "last_7d", "--mode", "promo", "--cwd", "--by-workspace", "--csv"],
            &["agymate", "search", "auth token", "--limit", "15", "--json"],
            &["agymate", "export", "--mode", "handoff", "--lang", "zh", "--json"],
            &["agymate", "profile", "list", "--json"],
            &["agymate", "profile", "create", "work", "--links-policy", "minimal", "--inherit-mcp"],
            &["agymate", "profile", "bind", "/Users/a/proj", "work"],
            &["agymate", "profile", "unbind", "/Users/a/proj"],
            &["agymate", "profile", "bindings", "--json"],
            &["agymate", "doctor", "--fix", "--json", "--redact"],
            &["agymate", "cache", "scan", "--keep", "10", "--json"],
            &["agymate", "cache", "clean", "--dry-run", "--instance", "main"],
            &["agymate", "update-agy", "--status", "--json"],
            &["agymate", "update-agy", "--apply", "--dry-run", "--relaunch", "--quit-running"],
            &["agymate", "fleet", "status", "--json"],
            &["agymate", "fleet", "guardian", "--json"],
            &["agymate", "fleet", "gc", "--dry-run", "--sidebar"],
            &["agymate", "install-hooks"],
            &["agymate", "hook", "--event", "Stop"],
            &["agymate", "sidecar-proxy"],
            &["agymate", "mcp"],
            &["agymate", "version", "--json"],
        ];

        for argv in cases {
            let parsed = Cli::try_parse_from(*argv);
            assert!(
                parsed.is_ok(),
                "failed to parse {:?}: {:?}",
                argv,
                parsed.err()
            );
        }
    }

    #[test]
    fn parses_swarm_and_dock_visible_and_hidden_subcommands() {
        let cases: &[&[&str]] = &[
            &["agymate", "swarm", "init", "--template", "code", "--goal", "ship"],
            &["agymate", "swarm", "validate", "plan.json", "--json"],
            &["agymate", "swarm", "run", "--plan", "plan.json", "--dry-run", "--json"],
            &["agymate", "swarm", "status", "run-1", "--json"],
            &["agymate", "swarm", "board", "run-1", "--post", "hello"],
            &["agymate", "swarm", "merge", "run-1", "--dry-run", "--verify", "cargo test"],
            &["agymate", "swarm", "clean", "run-1"],
            &["agymate", "swarm", "resume", "run-1"],
            // Dock visible
            &["agymate", "dock"],
            &["agymate", "dock", "run", "--dir", "/tmp/p", "--model", "Neon", "--brief-text", "hi"],
            &["agymate", "dock", "mode", "--json"],
            &["agymate", "dock", "mode", "off", "--quit-app", "--json"],
            &["agymate", "dock", "on", "--json"],
            &["agymate", "dock", "off", "--json"],
            &["agymate", "dock", "auto", "--json"],
            &["agymate", "dock", "status", "--json"],
            &["agymate", "dock", "check", "--json"],
            &["agymate", "dock", "batch", "spec.json", "--watch", "--json"],
            &["agymate", "dock", "watch", "batch-1"],
            &["agymate", "dock", "peek", "task-1", "--json"],
            &["agymate", "dock", "steer", "task-1", "keep going"],
            &["agymate", "dock", "cancel", "task-1"],
            &["agymate", "dock", "gc", "--dry-run", "--sidebar"],
            &["agymate", "dock", "perf", "--hours", "12", "--json"],
            &["agymate", "dock", "chat", "hello world", "--model", "Neon"],
            &["agymate", "dock", "media", "--kind", "image", "a mountain"],
            &["agymate", "dock", "install-shim", "--dry-run"],
            &["agymate", "dock", "install-shell-mcp", "--dry-run"],
            &["agymate", "dock", "guardian", "status", "--json"],
            &["agymate", "dock", "guardian", "mode", "managed"],
            &["agymate", "dock", "guardian", "policy", "init", "--mode", "strict"],
            &["agymate", "dock", "mcp"],
            &["agymate", "dock", "shell-mcp"],
            &["agymate", "dock", "debug", "--json"],
            // Dock hidden subcommands
            &["agymate", "dock", "dump"],
            &["agymate", "dock", "dismiss-backup-prompt"],
            &["agymate", "dock", "dismiss-backup"],
            &["agymate", "dock", "conv-activity", "--conv-id", "sidebar.conversation.1"],
            &["agymate", "dock", "conv-health", "--conv-id", "sidebar.conversation.1"],
            &["agymate", "dock", "prepare-pool", "--dir", "/tmp", "--count", "2"],
            &["agymate", "dock", "pool-free", "sidebar.conversation.1"],
            &["agymate", "dock", "pool-status", "--json"],
            &["agymate", "dock", "setup-roots", "/Users/a/code"],
            &["agymate", "dock", "connect-folder", "--dir", "/tmp"],
            &["agymate", "dock", "build-helper"],
            &["agymate", "dock", "rename-conv", "--conv-id", "sidebar.conversation.1", "--title", "demo"],
            &["agymate", "dock", "read-model"],
            &["agymate", "dock", "print-mcp-config"],
            &["agymate", "dock", "followup", "--conv-id", "sidebar.conversation.1", "--text", "next"],
            &["agymate", "dock", "stop", "task-1"],
            &["agymate", "dock", "resume"],
            &["agymate", "dock", "batches", "--json"],
            &["agymate", "dock", "list", "models"],
            &["agymate", "dock", "resolve-mount", "--dir", "/tmp"],
        ];

        for argv in cases {
            let parsed = Cli::try_parse_from(*argv);
            assert!(
                parsed.is_ok(),
                "failed to parse {:?}: {:?}",
                argv,
                parsed.err()
            );
        }
    }

    #[test]
    fn dock_mode_json_output_and_shim_generation() {
        let mut cfg = Config::default();
        cfg.dock.offload_mode = "off".to_string();
        cfg.dock.enabled = false;
        let out = cmd_dock::format_mode_status(&cfg, true).unwrap();
        let parsed: Value = serde_json::from_str(&out).unwrap();
        assert_eq!(parsed["offloadMode"], "off");
        assert_eq!(parsed["effectiveTarget"], "native");
        assert_eq!(parsed["reason"], "offload_disabled");
        assert_eq!(parsed["slotsMax"], 15);

        let tmp = tempfile::tempdir().unwrap();
        let rep = shims::install_shims(Some(tmp.path()), Some("/usr/local/bin/agymate"), false)
            .unwrap();
        assert_eq!(rep.installed.len(), 3);
        let grun_shim = shims::render_unix_shim("grun", "/usr/local/bin/agymate");
        assert!(grun_shim.contains("dock \"$@\""));
        assert!(grun_shim.contains("dock run \"$@\""));
        assert!(grun_shim.contains("dock status"));
        let gswarm_shim = shims::render_unix_shim("gswarm", "/usr/local/bin/agymate");
        assert!(gswarm_shim.contains("swarm \"$@\""));
        let gd_shim = shims::render_unix_shim("geminidock", "/usr/local/bin/agymate");
        assert!(gd_shim.contains("dock \"$@\""));

        let removed = shims::uninstall_shims(Some(tmp.path()), false).unwrap();
        assert_eq!(removed.removed.len(), 3);
    }
}
