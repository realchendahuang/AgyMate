//! `agymate dock` (and `grun`/`geminidock` shims) CLI subcommands with full exit-code propagation.

use crate::shims::{install_shell_mcp_config, install_shims};
use agymate_core::Config;
use agymate_core::mcpproto::run_stdio_server;
use agymate_dock::{
    BatchRunner, ChatOptions, DispatchBlockedError, DockEngine, DockMcpServer, EXIT_OK, GCOptions,
    MediaOptions, RunOptions, ShellMcpServer, approve_all, build_pool_summary,
    ensure_helper_binary, guardian_status_snapshot, init_guardian_policy, install_launch_agent,
    load_pool, normalize_offload_mode, normalize_overflow_policy, parse_batch_spec, probe_platform,
    quit_gemini_app, run_guardian_loop, run_helper_json, save_pool, set_guardian_mode,
    show_guardian_policy, uninstall_launch_agent,
};
use anyhow::{Result, bail};
use clap::{Args, Subcommand};
use serde_json::json;
use std::fs;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

#[derive(Debug, Args)]
pub struct DockArgs {
    #[command(subcommand)]
    pub cmd: Option<DockCmd>,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct DockRunArgs {
    #[arg(long, default_value = ".")]
    pub dir: String,
    #[arg(long, default_value = "")]
    pub brief: String,
    #[arg(long, default_value = "")]
    pub brief_text: String,
    #[arg(long, default_value = "")]
    pub conv_id: String,
    #[arg(long, default_value = "")]
    pub conv_title: String,
    #[arg(long, default_value = "")]
    pub model: String,
    #[arg(long, default_value = "")]
    pub tier: String,
    #[arg(long, default_value = "")]
    pub backend: String,
    #[arg(long, default_value = "")]
    pub profile: String,
    #[arg(long, default_value = "")]
    pub mode: String,
    #[arg(long, default_value = "")]
    pub tool: String,
    #[arg(long, default_value = "")]
    pub notebook: String,
    #[arg(long, default_value = "")]
    pub gem: String,
    #[arg(long = "attach")]
    pub attachments: Vec<String>,
    #[arg(long, default_value_t = 15.0)]
    pub timeout: f64,
    #[arg(long, default_value_t = 0.5)]
    pub poll: f64,
    #[arg(long)]
    pub quality_gate: bool,
    #[arg(long)]
    pub force_offload: bool,
    #[arg(long, default_value = "")]
    pub on_full: String,
    #[arg(long)]
    pub ephemeral: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Subcommand)]
pub enum DockCmd {
    /// Dispatch a single task to Gemini.app or an alternate worker backend.
    Run(Box<DockRunArgs>),
    /// Query or update the Dock offload mode (auto | on | off) and slot capacity.
    Mode {
        mode: Option<String>,
        #[arg(long)]
        overflow_policy: Option<String>,
        #[arg(long)]
        max_running: Option<usize>,
        #[arg(long)]
        quit_app: bool,
        #[arg(long)]
        json: bool,
    },
    /// Shortcut to enable forced offload mode (`on`).
    On {
        #[arg(long)]
        json: bool,
    },
    /// Shortcut to disable offload (`off`), optionally quitting Gemini.app.
    Off {
        #[arg(long)]
        quit_app: bool,
        #[arg(long)]
        json: bool,
    },
    /// Shortcut to set automatic follow mode (`auto`).
    Auto {
        #[arg(long)]
        json: bool,
    },
    /// Show live Dock status, pool, platform, and active tasks.
    Status {
        #[arg(long, default_value_t = 20)]
        limit: usize,
        #[arg(long)]
        json: bool,
    },
    /// Probe platform, Gemini.app, accessibility helper, and slot readiness.
    Check {
        #[arg(long)]
        json: bool,
    },
    /// Start a concurrent batch from a JSON spec file.
    Batch {
        spec: String,
        #[arg(long)]
        watch: bool,
        #[arg(long, default_value_t = 30.0)]
        timeout: f64,
        #[arg(long)]
        json: bool,
    },
    /// Watch a running batch until completion.
    Watch {
        batch_id: String,
        #[arg(long, default_value_t = 30.0)]
        timeout: f64,
        #[arg(long)]
        json: bool,
    },
    /// Peek at a task's current state and result.md output.
    Peek {
        task_id: String,
        #[arg(long)]
        json: bool,
    },
    /// Inject a mid-flight steer instruction into a running task.
    Steer {
        task_id: String,
        message: String,
    },
    /// Cancel a running task or batch.
    Cancel {
        id: String,
        #[arg(long)]
        batch: bool,
        #[arg(long)]
        json: bool,
    },
    /// Garbage-collect old task/batch state files and optional managed sidebar conversations.
    Gc {
        #[arg(long, default_value_t = 72)]
        max_age_hours: u64,
        #[arg(long, default_value_t = 50)]
        keep: usize,
        #[arg(long)]
        sidebar: bool,
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        json: bool,
    },
    /// Generate latency and lock-contention performance report.
    Perf {
        #[arg(long, default_value_t = 24)]
        hours: u64,
        #[arg(long)]
        json: bool,
    },
    /// Run a lightweight single-turn chat prompt.
    Chat {
        prompt: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long, default_value = "")]
        model: String,
        #[arg(long, default_value = "")]
        tool: String,
        #[arg(long = "attach")]
        attachments: Vec<String>,
        #[arg(long, default_value_t = 10.0)]
        timeout: f64,
        #[arg(long)]
        ephemeral: bool,
        #[arg(long)]
        json: bool,
    },
    /// Generate media assets (image/video/audio) via Gemini.app.
    Media {
        #[arg(long, default_value = "image")]
        kind: String,
        prompt: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long, default_value = "")]
        out_dir: String,
        #[arg(long, default_value = "")]
        model: String,
        #[arg(long, default_value = "")]
        tool: String,
        #[arg(long, default_value_t = 15.0)]
        timeout: f64,
        #[arg(long)]
        ephemeral: bool,
        #[arg(long)]
        json: bool,
    },
    /// Install `~/.local/bin/{geminidock,grun,gswarm}` shims.
    InstallShim {
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        json: bool,
    },
    /// Configure `gemini-shell-mcp` in `~/.gemini/settings.json`.
    InstallShellMcp {
        #[arg(long)]
        dry_run: bool,
    },
    /// Manage the fail-closed approval Guardian.
    Guardian(GuardianArgs),
    /// Run the 17-tool Dock MCP server over stdio.
    Mcp,
    /// Run the 5-tool zero-popup `gemini-shell-mcp` server over stdio.
    ShellMcp,
    /// Print Dock diagnostic debug info.
    Debug {
        #[arg(long)]
        json: bool,
    },

    // --- Hidden plumbing & helper compatibility subcommands ---
    #[command(hide = true)]
    Dump,
    #[command(hide = true, alias = "dismiss-backup")]
    DismissBackupPrompt,
    #[command(hide = true)]
    ConvActivity {
        #[arg(long)]
        conv_id: String,
    },
    #[command(hide = true)]
    ConvHealth {
        #[arg(long)]
        conv_id: String,
    },
    #[command(hide = true)]
    PreparePool {
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long, default_value_t = 2)]
        count: usize,
    },
    #[command(hide = true)]
    PoolFree {
        conv_id: String,
    },
    #[command(hide = true)]
    PoolStatus {
        #[arg(long)]
        json: bool,
    },
    #[command(hide = true)]
    SetupRoots {
        roots: Vec<String>,
    },
    #[command(hide = true)]
    ConnectFolder {
        #[arg(long, default_value = ".")]
        dir: String,
    },
    #[command(hide = true)]
    BuildHelper,
    #[command(hide = true)]
    RenameConv {
        #[arg(long)]
        conv_id: String,
        #[arg(long)]
        title: String,
    },
    #[command(hide = true)]
    ReadModel,
    #[command(hide = true)]
    PrintMcpConfig,
    #[command(hide = true)]
    Followup {
        #[arg(long)]
        conv_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long)]
        text: String,
        #[arg(long, default_value_t = 15.0)]
        timeout: f64,
        #[arg(long)]
        json: bool,
    },
    #[command(hide = true)]
    Stop {
        task_id: String,
        #[arg(long)]
        conv_id: Option<String>,
    },
    #[command(hide = true)]
    Resume,
    #[command(hide = true)]
    Batches {
        #[arg(long, default_value_t = 20)]
        limit: usize,
        #[arg(long)]
        json: bool,
    },
    #[command(hide = true)]
    List {
        #[arg(default_value = "models")]
        what: String,
    },
    #[command(hide = true)]
    ResolveMount {
        #[arg(long, default_value = ".")]
        dir: String,
    },
}

#[derive(Debug, Args)]
pub struct GuardianArgs {
    #[command(subcommand)]
    pub cmd: Option<GuardianCmd>,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Subcommand)]
pub enum GuardianCmd {
    Status {
        #[arg(long)]
        json: bool,
    },
    Install {
        #[arg(long, default_value = "2s")]
        interval: String,
        #[arg(long, default_value = "managed")]
        scope: String,
    },
    Uninstall,
    Mode {
        mode: String,
    },
    ApproveAll {
        #[arg(long, default_value = "")]
        scope: String,
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        json: bool,
    },
    Loop {
        #[arg(long, default_value = "2s")]
        interval: String,
        #[arg(long, default_value = "managed")]
        scope: String,
        #[arg(long)]
        policy: Option<String>,
    },
    Policy {
        #[command(subcommand)]
        cmd: GuardianPolicyCmd,
    },
}

#[derive(Debug, Subcommand)]
pub enum GuardianPolicyCmd {
    Init {
        #[arg(long, default_value = "managed")]
        mode: String,
    },
    Show {
        #[arg(long)]
        json: bool,
    },
}

pub fn format_mode_status(cfg: &Config, json_out: bool) -> Result<String> {
    let engine = DockEngine::new(cfg.dock.clone());
    let ms = engine.mode_status();
    if json_out {
        Ok(serde_json::to_string_pretty(&ms)?)
    } else {
        Ok(format!(
            "offloadMode={} effectiveTarget={} appRunning={} slots={}/{} (avail={}) reason={}",
            ms.offload_mode,
            ms.effective_target,
            ms.app_running,
            ms.slots_running,
            ms.slots_max,
            ms.slots_available,
            ms.reason
        ))
    }
}

fn update_dock_mode(
    cfg: &Config,
    new_mode: Option<&str>,
    overflow_policy: Option<&str>,
    max_running: Option<usize>,
    quit_app: bool,
    json_out: bool,
) -> Result<i32> {
    let mut updated = cfg.clone();
    let mut mutated = false;
    if let Some(m) = new_mode {
        let norm = normalize_offload_mode(m);
        updated.dock.offload_mode = norm.to_string();
        updated.dock.enabled = norm != "off";
        mutated = true;
    }
    if let Some(p) = overflow_policy {
        updated.dock.slot_overflow_policy = normalize_overflow_policy(p).to_string();
        mutated = true;
    }
    if let Some(n) = max_running {
        updated.dock.max_running = n.clamp(1, 15);
        mutated = true;
    }
    if mutated {
        updated.save()?;
    }
    if quit_app {
        let _ = quit_gemini_app();
    }
    println!("{}", format_mode_status(&updated, json_out)?);
    Ok(EXIT_OK)
}

pub async fn run_dock_cmd(cfg: &Config, args: DockArgs) -> Result<i32> {
    let engine = DockEngine::new(cfg.dock.clone());
    let cmd = args.cmd.unwrap_or(DockCmd::Status {
        limit: 20,
        json: args.json,
    });

    match cmd {
        DockCmd::Run(run_args) => {
            let DockRunArgs {
                dir,
                brief,
                brief_text,
                conv_id,
                conv_title,
                model,
                tier,
                backend,
                profile,
                mode,
                tool,
                notebook,
                gem,
                attachments,
                timeout,
                poll,
                quality_gate,
                force_offload,
                on_full,
                ephemeral,
                json,
            } = *run_args;
            let res = engine
                .run(RunOptions {
                    dir,
                    brief_path: brief,
                    brief_text,
                    conv_id,
                    conv_title,
                    model,
                    requested_tier: tier,
                    backend,
                    profile,
                    mode,
                    tool,
                    notebook,
                    gem,
                    attachments,
                    timeout_min: timeout,
                    poll_sec: poll,
                    quality_gate,
                    force_offload,
                    on_full,
                    ephemeral,
                    ..Default::default()
                })
                .await;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                if !res.result_text.is_empty() {
                    println!("{}", res.result_text);
                }
                if !res.error.is_empty() {
                    eprintln!("{}", res.error);
                }
            }
            Ok(res.exit_code)
        }
        DockCmd::Mode {
            mode,
            overflow_policy,
            max_running,
            quit_app,
            json,
        } => update_dock_mode(
            cfg,
            mode.as_deref(),
            overflow_policy.as_deref(),
            max_running,
            quit_app,
            json,
        ),
        DockCmd::On { json } => update_dock_mode(cfg, Some("on"), None, None, false, json),
        DockCmd::Off { quit_app, json } => {
            update_dock_mode(cfg, Some("off"), None, None, quit_app, json)
        }
        DockCmd::Auto { json } => update_dock_mode(cfg, Some("auto"), None, None, false, json),
        DockCmd::Status { limit, json } => {
            let snap = engine.snapshot(limit);
            if json {
                println!("{}", serde_json::to_string_pretty(&snap)?);
            } else {
                println!(
                    "Dock target={} mode={} slots={}/{} running={} queued={} pool={}",
                    snap.mode_status.effective_target,
                    snap.mode_status.offload_mode,
                    snap.mode_status.slots_running,
                    snap.mode_status.slots_max,
                    snap.running_tasks.len(),
                    snap.queued_tasks.len(),
                    snap.pool.total
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::Check { json } => {
            let plat = probe_platform(engine.helper_override());
            let ms = engine.mode_status();
            let out = json!({
                "ok": plat.supported,
                "platform": plat,
                "modeStatus": ms,
            });
            if json {
                println!("{}", serde_json::to_string_pretty(&out)?);
            } else {
                println!(
                    "os={} supported={} appInstalled={} appRunning={} helperBuilt={} target={}",
                    plat.os,
                    plat.supported,
                    plat.app_installed,
                    plat.app_running,
                    plat.helper_built,
                    ms.effective_target
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::Batch {
            spec,
            watch,
            timeout,
            json,
        } => {
            let raw = fs::read(&spec)?;
            let parsed = parse_batch_spec(&raw)?;
            let runner = BatchRunner::new(engine.clone());
            match runner.start_batch(parsed).await {
                Ok(manifest) => {
                    if watch {
                        let st = runner
                            .watch_batch(
                                &manifest.batch_id,
                                Duration::from_secs_f64((timeout * 60.0).max(1.0)),
                            )
                            .await?;
                        if json {
                            println!("{}", serde_json::to_string_pretty(&st)?);
                        } else {
                            println!(
                                "batch={} status={} done={}/{}",
                                st.batch_id, st.status, st.done, st.total
                            );
                        }
                    } else if json {
                        println!("{}", serde_json::to_string_pretty(&manifest)?);
                    } else {
                        println!("started batch={} tasks={}", manifest.batch_id, manifest.tasks.len());
                    }
                    if !manifest.overflow_tasks.is_empty() {
                        Ok(agymate_dock::EXIT_SLOTS_FULL)
                    } else {
                        Ok(EXIT_OK)
                    }
                }
                Err(err) => {
                    if let Some(blocked) = err.downcast_ref::<DispatchBlockedError>() {
                        if json {
                            println!("{}", serde_json::to_string_pretty(blocked)?);
                        } else {
                            eprintln!("{}", blocked.message);
                        }
                        return Ok(blocked.exit_code);
                    }
                    Err(err)
                }
            }
        }
        DockCmd::Watch {
            batch_id,
            timeout,
            json,
        } => {
            let runner = BatchRunner::new(engine);
            let st = runner
                .watch_batch(&batch_id, Duration::from_secs_f64((timeout * 60.0).max(1.0)))
                .await?;
            if json {
                println!("{}", serde_json::to_string_pretty(&st)?);
            } else {
                println!(
                    "batch={} status={} done={}/{} failed={}",
                    st.batch_id, st.status, st.done, st.total, st.failed
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::Peek { task_id, json } => {
            let (rec, text) = engine.peek_task(&task_id)?;
            if json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "task": rec,
                        "resultText": text,
                    }))?
                );
            } else {
                println!("task={} status={}", rec.task_id, rec.status);
                if !text.is_empty() {
                    println!("{text}");
                }
            }
            Ok(EXIT_OK)
        }
        DockCmd::Steer { task_id, message } => {
            let p = engine.steer_task(&task_id, &message).await?;
            println!("steered {task_id} -> {}", p.display());
            Ok(EXIT_OK)
        }
        DockCmd::Cancel { id, batch, json } => {
            if batch {
                let runner = BatchRunner::new(engine);
                let st = runner.cancel_batch(&id).await?;
                if json {
                    println!("{}", serde_json::to_string_pretty(&st)?);
                } else {
                    println!("cancelled batch {}", st.batch_id);
                }
            } else {
                let stopped = engine.cancel_task(&id).await?;
                if json {
                    println!("{}", serde_json::to_string_pretty(&json!({ "ok": true, "stopped": stopped }))?);
                } else {
                    println!("cancel {id}: stopped={stopped}");
                }
            }
            Ok(EXIT_OK)
        }
        DockCmd::Gc {
            max_age_hours,
            keep,
            sidebar,
            dry_run,
            json,
        } => {
            let res = engine
                .gc(GCOptions {
                    max_age_hours,
                    keep,
                    sidebar,
                    dry_run,
                })
                .await?;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                println!(
                    "dryRun={} removedTasks={} removedBatches={}",
                    res.dry_run, res.removed_tasks, res.removed_batches
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::Perf { hours, json } => {
            let rep = engine.perf_report(hours);
            if json {
                println!("{}", serde_json::to_string_pretty(&rep)?);
            } else {
                println!(
                    "tasks={} successRate={:.1}% elapsedP90={:.2}s lockWaitP90={:.2}s",
                    rep.total_tasks, rep.success_rate, rep.elapsed_sec.p90, rep.lock_wait_sec.p90
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::Chat {
            prompt,
            dir,
            model,
            tool,
            attachments,
            timeout,
            ephemeral,
            json,
        } => {
            let res = engine
                .chat(ChatOptions {
                    dir,
                    prompt,
                    model,
                    tool,
                    attachments,
                    timeout_min: timeout,
                    ephemeral,
                })
                .await;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else if !res.result_text.is_empty() {
                println!("{}", res.result_text);
            } else if !res.error.is_empty() {
                eprintln!("{}", res.error);
            }
            Ok(res.exit_code)
        }
        DockCmd::Media {
            kind,
            prompt,
            dir,
            out_dir,
            model,
            tool,
            timeout,
            ephemeral,
            json,
        } => {
            let res = engine
                .media(MediaOptions {
                    kind,
                    prompt,
                    out_dir,
                    dir,
                    model,
                    tool,
                    timeout_min: timeout,
                    ephemeral,
                })
                .await;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                println!("status={} files={:?}", res.status, res.downloaded_files);
            }
            Ok(res.exit_code)
        }
        DockCmd::InstallShim { dry_run, json } => {
            let rep = install_shims(None, None, dry_run)?;
            if json {
                println!("{}", serde_json::to_string_pretty(&rep)?);
            } else {
                println!("installed shims: {}", rep.installed.join(", "));
            }
            Ok(EXIT_OK)
        }
        DockCmd::InstallShellMcp { dry_run } => {
            let p = install_shell_mcp_config(dry_run)?;
            println!("configured gemini-shell-mcp in {}", p.display());
            Ok(EXIT_OK)
        }
        DockCmd::Guardian(g) => run_guardian_cmd(&engine, g).await,
        DockCmd::Mcp => {
            let srv = Arc::new(DockMcpServer::new(engine));
            run_stdio_server(srv).await?;
            Ok(EXIT_OK)
        }
        DockCmd::ShellMcp => {
            let srv = Arc::new(ShellMcpServer::new());
            run_stdio_server(srv).await?;
            Ok(EXIT_OK)
        }
        DockCmd::Debug { json } => {
            let snap = engine.snapshot(10);
            if json {
                println!("{}", serde_json::to_string_pretty(&snap)?);
            } else {
                println!("stateDir={}", snap.state_dir);
                println!("helperPath={}", snap.platform.helper_path);
                println!("helperBuilt={}", snap.platform.helper_built);
            }
            Ok(EXIT_OK)
        }
        // Hidden subcommands
        DockCmd::Dump => run_raw_helper(&engine, &["dump"]).await,
        DockCmd::DismissBackupPrompt => run_raw_helper(&engine, &["dismiss-backup-prompt"]).await,
        DockCmd::ConvActivity { conv_id } => {
            run_raw_helper(&engine, &["conv-activity", "--conv-id", &conv_id]).await
        }
        DockCmd::ConvHealth { conv_id } => {
            run_raw_helper(&engine, &["conv-health", "--conv-id", &conv_id]).await
        }
        DockCmd::PreparePool { dir, count } => {
            let c = count.clamp(1, 5).to_string();
            run_raw_helper(&engine, &["prepare-pool", "--dir", &dir, "--count", &c]).await
        }
        DockCmd::PoolFree { conv_id } => {
            let mut pool = load_pool(engine.state_dir());
            if let Some(e) = pool.conversations.get_mut(&conv_id) {
                e.status = "idle".into();
                e.busy_pid = 0;
                e.task_id.clear();
                e.reserved_until = 0.0;
                save_pool(engine.state_dir(), &pool)?;
                println!("freed {conv_id}");
            } else {
                bail!("pool conv not found: {conv_id}");
            }
            Ok(EXIT_OK)
        }
        DockCmd::PoolStatus { json } => {
            let pool = load_pool(engine.state_dir());
            let summary = build_pool_summary(&pool, agymate_dock::now_unix_f64());
            if json {
                println!("{}", serde_json::to_string_pretty(&summary)?);
            } else {
                println!(
                    "pool total={} idle={} busy={} reserved={} unhealthy={}",
                    summary.total, summary.idle, summary.busy, summary.reserved, summary.unhealthy
                );
            }
            Ok(EXIT_OK)
        }
        DockCmd::SetupRoots { roots } => {
            let mut next = cfg.clone();
            next.dock.parent_roots = roots;
            next.save()?;
            println!("updated dock.parentRoots");
            Ok(EXIT_OK)
        }
        DockCmd::ConnectFolder { dir } => {
            run_raw_helper(&engine, &["connect-folder", "--dir", &dir]).await
        }
        DockCmd::BuildHelper => {
            let p = ensure_helper_binary(engine.helper_override())?;
            println!("{}", p.display());
            Ok(EXIT_OK)
        }
        DockCmd::RenameConv { conv_id, title } => {
            run_raw_helper(
                &engine,
                &["rename-conv", "--conv-id", &conv_id, "--title", &title],
            )
            .await
        }
        DockCmd::ReadModel => run_raw_helper(&engine, &["read-model"]).await,
        DockCmd::PrintMcpConfig => {
            let cli_bin = agymate_core::binary::resolve_cli_binary(None)
                .to_string_lossy()
                .into_owned();
            println!(
                "{}",
                serde_json::to_string_pretty(&json!({
                    "mcpServers": {
                        "agymate-dock": { "command": cli_bin, "args": ["dock", "mcp"] },
                        "gemini-shell-mcp": { "command": cli_bin, "args": ["dock", "shell-mcp"] }
                    }
                }))?
            );
            Ok(EXIT_OK)
        }
        DockCmd::Followup {
            conv_id,
            dir,
            text,
            timeout,
            json,
        } => {
            let res = engine.followup(&conv_id, &dir, &text, timeout).await;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else if !res.result_text.is_empty() {
                println!("{}", res.result_text);
            }
            Ok(res.exit_code)
        }
        DockCmd::Stop { task_id, conv_id } => {
            let stopped = engine.stop_task(&task_id, conv_id.as_deref()).await?;
            println!("stopped={stopped}");
            Ok(EXIT_OK)
        }
        DockCmd::Resume => {
            let _ = fs::remove_file(engine.state_dir().join("gemini-app-paused"));
            let _ = fs::remove_file(engine.state_dir().join("gemini-app-health.json"));
            println!("resumed dock");
            Ok(EXIT_OK)
        }
        DockCmd::Batches { limit, json } => {
            let runner = BatchRunner::new(engine);
            let list = runner.list_batches(limit);
            if json {
                println!("{}", serde_json::to_string_pretty(&list)?);
            } else {
                for b in list {
                    println!("{} status={} {}/{}", b.batch_id, b.status, b.done, b.total);
                }
            }
            Ok(EXIT_OK)
        }
        DockCmd::List { what } => {
            let subcmd = if what.starts_with("list-") {
                what
            } else {
                format!("list-{what}")
            };
            let resp = engine.list_helper(&subcmd).await?;
            println!("{}", serde_json::to_string_pretty(&resp)?);
            Ok(EXIT_OK)
        }
        DockCmd::ResolveMount { dir } => {
            let (code, resp) = engine.resolve_mount(&dir).await;
            println!("{}", serde_json::to_string_pretty(&resp)?);
            Ok(code)
        }
    }
}

async fn run_raw_helper(engine: &DockEngine, args: &[&str]) -> Result<i32> {
    let owned: Vec<String> = args.iter().map(|s| (*s).to_string()).collect();
    let (code, resp) =
        run_helper_json(engine.helper_override(), &owned, Duration::from_secs(30)).await;
    println!("{}", serde_json::to_string_pretty(&resp)?);
    Ok(code)
}

async fn run_guardian_cmd(engine: &DockEngine, args: GuardianArgs) -> Result<i32> {
    let cmd = args
        .cmd
        .unwrap_or(GuardianCmd::Status { json: args.json });
    match cmd {
        GuardianCmd::Status { json } => {
            let snap = guardian_status_snapshot(Some(engine.state_dir()), None);
            if json {
                println!("{}", serde_json::to_string_pretty(&snap)?);
            } else {
                println!(
                    "mode={} running={} failClosed={} approved24h={}",
                    snap.mode, snap.running, snap.fail_closed, snap.approved_count
                );
            }
        }
        GuardianCmd::Install { interval, scope } => {
            let plist = install_launch_agent(&interval, &scope)?;
            println!("installed guardian LaunchAgent: {}", plist.display());
        }
        GuardianCmd::Uninstall => {
            uninstall_launch_agent()?;
            println!("uninstalled guardian LaunchAgent");
        }
        GuardianCmd::Mode { mode } => {
            let p = set_guardian_mode(&mode, None)?;
            println!("updated guardian mode={} ({})", mode, p.display());
        }
        GuardianCmd::ApproveAll {
            scope,
            dry_run,
            json,
        } => {
            let resp = approve_all(engine, &scope, None, dry_run).await?;
            if json {
                println!("{}", serde_json::to_string_pretty(&resp)?);
            } else {
                println!(
                    "approved={} blocked={} dryRun={}",
                    resp.approved_count, resp.blocked_count, resp.dry_run
                );
            }
        }
        GuardianCmd::Loop {
            interval,
            scope,
            policy,
        } => {
            let dur = parse_duration_secs(&interval);
            let (tx, rx) = tokio::sync::watch::channel(false);
            tokio::spawn(async move {
                let _ = tokio::signal::ctrl_c().await;
                let _ = tx.send(true);
            });
            run_guardian_loop(
                engine,
                dur,
                &scope,
                policy.as_deref().map(Path::new),
                rx,
            )
            .await?;
        }
        GuardianCmd::Policy { cmd } => match cmd {
            GuardianPolicyCmd::Init { mode } => {
                let p = init_guardian_policy(&mode, None)?;
                println!("initialized guardian policy: {}", p.display());
            }
            GuardianPolicyCmd::Show { json } => {
                let pol = show_guardian_policy(None);
                if json {
                    println!("{}", serde_json::to_string_pretty(&pol)?);
                } else {
                    println!(
                        "path={} effectiveMode={} failClosed={}",
                        pol.path, pol.effective_mode, pol.fail_closed
                    );
                }
            }
        },
    }
    Ok(EXIT_OK)
}

fn parse_duration_secs(raw: &str) -> Duration {
    let s = raw.trim().to_ascii_lowercase();
    if let Some(ms) = s.strip_suffix("ms")
        && let Ok(n) = ms.parse::<u64>()
    {
        return Duration::from_millis(n.max(200));
    }
    let stripped = s.strip_suffix('s').unwrap_or(&s);
    let secs = stripped.parse::<f64>().unwrap_or(2.0).max(0.5);
    Duration::from_secs_f64(secs)
}
