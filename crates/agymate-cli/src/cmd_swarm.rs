//! Fleet telemetry (`agymate fleet`) and DAG Swarm orchestration (`agymate swarm` / `gswarm`).

use agymate_core::Config;
use agymate_core::paths::{expand_tilde, write_bytes_atomic};
use agymate_dock::{
    DispatchBlockedError, DockEngine, EXIT_OK, EXIT_SLOTS_FULL, FleetCollector, GCOptions,
    SwarmBoardEvent, append_swarm_board, clean_swarm, guardian_status_snapshot, init_plan,
    load_plan, load_swarm_run, merge_swarm, read_swarm_board, resume_swarm, run_swarm,
    validate_plan,
};
use anyhow::{Result, bail};
use clap::{Args, Subcommand};
use std::path::{Path, PathBuf};

#[derive(Debug, Args)]
pub struct FleetArgs {
    #[command(subcommand)]
    pub cmd: Option<FleetCmd>,
    #[arg(long)]
    pub json: bool,
    #[arg(long, default_value_t = 15)]
    pub limit: usize,
}

#[derive(Debug, Subcommand)]
pub enum FleetCmd {
    Status {
        #[arg(long)]
        json: bool,
        #[arg(long, default_value_t = 15)]
        limit: usize,
    },
    Guardian {
        #[arg(long)]
        json: bool,
    },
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
}

#[derive(Debug, Args)]
pub struct SwarmArgs {
    #[command(subcommand)]
    pub cmd: SwarmCmd,
}

#[derive(Debug, Subcommand)]
pub enum SwarmCmd {
    Init {
        #[arg(long, default_value = "code")]
        template: String,
        #[arg(long, default_value = "")]
        goal: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(short, long)]
        out: Option<String>,
    },
    Validate {
        plan: String,
        #[arg(long)]
        json: bool,
    },
    Run {
        #[arg(long)]
        plan: Option<String>,
        #[arg(value_name = "PLAN")]
        plan_pos: Option<String>,
        #[arg(long)]
        run_id: Option<String>,
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        json: bool,
    },
    Status {
        run_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long)]
        json: bool,
    },
    Board {
        run_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long)]
        post: Option<String>,
        #[arg(long, default_value = "coordinator")]
        author: String,
        #[arg(long)]
        json: bool,
    },
    Merge {
        run_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        verify: Option<String>,
        #[arg(long)]
        cleanup: bool,
        #[arg(long)]
        json: bool,
    },
    Clean {
        run_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
    },
    Resume {
        run_id: String,
        #[arg(long, default_value = ".")]
        dir: String,
        #[arg(long)]
        json: bool,
    },
}

pub async fn run_fleet_cmd(cfg: &Config, args: FleetArgs) -> Result<i32> {
    let state_dir = if cfg.dock.state_dir.trim().is_empty() {
        None
    } else {
        Some(expand_tilde(&cfg.dock.state_dir))
    };

    match args.cmd.unwrap_or(FleetCmd::Status {
        json: args.json,
        limit: args.limit,
    }) {
        FleetCmd::Status { json, limit } => {
            let collector = FleetCollector::new(state_dir);
            let snap = collector.collect(true, limit);
            if json {
                println!("{}", serde_json::to_string_pretty(&snap)?);
            } else {
                println!(
                    "Fleet active={} runs24h={} successRate={:.1}% swarms={}",
                    snap.active_count,
                    snap.total_runs24h,
                    snap.success_rate,
                    snap.active_swarms.len()
                );
            }
        }
        FleetCmd::Guardian { json } => {
            let snap = guardian_status_snapshot(state_dir.as_deref(), None);
            if json {
                println!("{}", serde_json::to_string_pretty(&snap)?);
            } else {
                println!(
                    "Guardian mode={} running={} failClosed={} approved24h={}",
                    snap.mode, snap.running, snap.fail_closed, snap.approved_count
                );
            }
        }
        FleetCmd::Gc {
            max_age_hours,
            keep,
            sidebar,
            dry_run,
            json,
        } => {
            let engine = DockEngine::new(cfg.dock.clone());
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
                    "GC dryRun={} removedTasks={} removedBatches={} sidebarDeleted={}",
                    res.dry_run,
                    res.removed_tasks,
                    res.removed_batches,
                    res.sidebar_deleted.len()
                );
            }
        }
    }
    Ok(EXIT_OK)
}

pub async fn run_swarm_cmd(cfg: &Config, args: SwarmArgs) -> Result<i32> {
    let engine = DockEngine::new(cfg.dock.clone());

    match args.cmd {
        SwarmCmd::Init {
            template,
            goal,
            dir,
            out,
        } => {
            let plan = init_plan(&template, &goal, &dir)?;
            let mut bytes = serde_json::to_vec_pretty(&plan)?;
            bytes.push(b'\n');
            if let Some(out_path) = out {
                write_bytes_atomic(Path::new(&out_path), &bytes, 0o644)?;
                println!("wrote swarm plan to {out_path}");
            } else {
                println!("{}", String::from_utf8_lossy(&bytes));
            }
            Ok(EXIT_OK)
        }
        SwarmCmd::Validate { plan, json } => {
            let p = load_plan(Path::new(&plan))?;
            validate_plan(&p)?;
            if json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&serde_json::json!({
                        "ok": true,
                        "tasks": p.tasks.len(),
                    }))?
                );
            } else {
                println!("plan valid ({} tasks)", p.tasks.len());
            }
            Ok(EXIT_OK)
        }
        SwarmCmd::Run {
            plan,
            plan_pos,
            run_id,
            dry_run,
            json,
        } => {
            let path = plan
                .or(plan_pos)
                .ok_or_else(|| anyhow::anyhow!("missing plan file path (use --plan <file> or positional)"))?;
            let p = load_plan(Path::new(&path))?;
            match run_swarm(&engine, p, run_id.as_deref(), false, dry_run).await {
                Ok(st) => {
                    if json {
                        println!("{}", serde_json::to_string_pretty(&st)?);
                    } else {
                        println!("swarm run={} status={}", st.run_id, st.status);
                        if !st.overflow_notice.is_empty() {
                            eprintln!("{}", st.overflow_notice);
                        }
                    }
                    if !st.overflow_nodes.is_empty() {
                        Ok(EXIT_SLOTS_FULL)
                    } else if st.status == "done" || st.status == "planned" {
                        Ok(EXIT_OK)
                    } else {
                        Ok(1)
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
        SwarmCmd::Status { run_id, dir, json } => {
            let st = load_swarm_run(&PathBuf::from(dir), &run_id)?;
            if json {
                println!("{}", serde_json::to_string_pretty(&st)?);
            } else {
                println!("swarm run={} status={}", st.run_id, st.status);
                for n in st.nodes.values() {
                    println!("  - {:<16} {:<10} {}", n.id, n.status, n.error);
                }
            }
            Ok(EXIT_OK)
        }
        SwarmCmd::Board {
            run_id,
            dir,
            post,
            author,
            json,
        } => {
            let root = PathBuf::from(dir);
            if let Some(msg) = post {
                let run_dir = root.join(".gemini-swarm").join(&run_id);
                if !run_dir.is_dir() {
                    bail!("swarm run directory not found: {}", run_dir.display());
                }
                append_swarm_board(
                    &run_dir,
                    SwarmBoardEvent {
                        author,
                        kind: "note".into(),
                        message: msg,
                        ..Default::default()
                    },
                );
            }
            let events = read_swarm_board(&root, &run_id)?;
            if json {
                println!("{}", serde_json::to_string_pretty(&events)?);
            } else {
                for ev in events {
                    println!("#{} [{}] {}: {}", ev.seq, ev.kind, ev.author, ev.message);
                }
            }
            Ok(EXIT_OK)
        }
        SwarmCmd::Merge {
            run_id,
            dir,
            dry_run,
            verify,
            cleanup,
            json,
        } => {
            let st = load_swarm_run(&PathBuf::from(dir), &run_id)?;
            let res = merge_swarm(&st, dry_run, verify.as_deref(), cleanup)?;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                println!(
                    "merge run={} verified={} rolledBack={} merged={}",
                    res.run_id,
                    res.verified,
                    res.rolled_back,
                    res.merged_nodes.join(",")
                );
                if !res.error.is_empty() {
                    eprintln!("{}", res.error);
                }
            }
            Ok(if res.verified && !res.rolled_back {
                EXIT_OK
            } else {
                1
            })
        }
        SwarmCmd::Clean { run_id, dir } => {
            let cleaned = clean_swarm(&PathBuf::from(dir), &run_id)?;
            println!("cleaned {cleaned} worktree(s) for {run_id}");
            Ok(EXIT_OK)
        }
        SwarmCmd::Resume { run_id, dir, json } => {
            match resume_swarm(&engine, &PathBuf::from(dir), &run_id).await {
                Ok(st) => {
                    if json {
                        println!("{}", serde_json::to_string_pretty(&st)?);
                    } else {
                        println!("resumed swarm run={} status={}", st.run_id, st.status);
                    }
                    Ok(if st.status == "done" { EXIT_OK } else { 1 })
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
    }
}
