//! Isolated profile & workspace binding CLI commands (`agymate profile ...`).

use agymate_core::Config;
use agymate_instances::{
    CreateProfileOpts, HealOpts, LaunchOpts, SyncOpts, create_profile, delete_profile,
    discover_all, heal_profile, launch_instance, stop_instance, sync_profiles,
};
use anyhow::Result;
use clap::{Args, Subcommand};

#[derive(Debug, Args)]
pub struct ProfileArgs {
    #[command(subcommand)]
    pub cmd: ProfileCmd,
}

#[derive(Debug, Subcommand)]
pub enum ProfileCmd {
    List {
        #[arg(long)]
        json: bool,
    },
    Sync {
        #[arg(value_name = "PROFILE")]
        profiles: Vec<String>,
        #[arg(long)]
        restart: bool,
        #[arg(long)]
        json: bool,
    },
    Launch {
        name: String,
        #[arg(long, default_value = "")]
        workspace: String,
        #[arg(long)]
        force_heal: bool,
        #[arg(long)]
        no_cdp: bool,
        #[arg(long)]
        json: bool,
    },
    Stop {
        name: String,
        #[arg(long)]
        force: bool,
    },
    Heal {
        name: String,
        #[arg(long)]
        force: bool,
        #[arg(long, default_value = "")]
        upgrade_policy: String,
        #[arg(long)]
        migrate_shadowed: bool,
        #[arg(long)]
        json: bool,
    },
    Create {
        name: String,
        #[arg(long, default_value = "")]
        description: String,
        #[arg(long, default_value = "full")]
        links_policy: String,
        #[arg(long, default_value = "")]
        inherit_from: String,
        #[arg(long)]
        inherit_mcp: bool,
        #[arg(long)]
        launch: bool,
        #[arg(long)]
        json: bool,
    },
    Delete {
        name: String,
        #[arg(long)]
        force: bool,
    },
    Bind {
        path: String,
        instance: String,
    },
    Unbind {
        path: String,
    },
    Bindings {
        #[arg(long)]
        json: bool,
    },
}

pub fn run_profile_cmd(cfg: &Config, args: ProfileArgs) -> Result<i32> {
    match args.cmd {
        ProfileCmd::List { json } => {
            let list = discover_all(cfg);
            if json {
                println!("{}", serde_json::to_string_pretty(&list)?);
            } else {
                for inst in &list {
                    println!(
                        "{:<16} {:<8} {:<8} {}",
                        inst.id,
                        inst.kind,
                        if inst.running { "running" } else { "stopped" },
                        inst.email
                    );
                }
            }
        }
        ProfileCmd::Sync {
            profiles,
            restart,
            json,
        } => {
            let report = sync_profiles(
                cfg,
                &SyncOpts {
                    profiles,
                    restart_running: restart,
                },
            );
            if json {
                println!("{}", serde_json::to_string_pretty(&report)?);
            } else {
                println!(
                    "checked={} synced={} upToDate={} restarted={}",
                    report.checked, report.synced, report.up_to_date, report.restarted
                );
            }
            if !report.errors.is_empty() {
                return Ok(1);
            }
        }
        ProfileCmd::Launch {
            name,
            workspace,
            force_heal,
            no_cdp,
            json,
        } => {
            let res = launch_instance(
                cfg,
                &name,
                &LaunchOpts {
                    workspace,
                    force_heal,
                    enable_cdp: !no_cdp && cfg.cdp.enabled,
                    restart_with_cdp: false,
                },
            )?;
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                println!("launched {} (pid={})", res.instance_id, res.pid);
            }
        }
        ProfileCmd::Stop { name, force } => {
            stop_instance(cfg, &name, force)?;
            println!("stopped {name}");
        }
        ProfileCmd::Heal {
            name,
            force,
            upgrade_policy,
            migrate_shadowed,
            json,
        } => {
            let rep = heal_profile(
                cfg,
                &name,
                &HealOpts {
                    force,
                    upgrade_policy,
                    migrate_shadowed,
                    skip_gemini_sync: false,
                },
            )?;
            if json {
                println!("{}", serde_json::to_string_pretty(&rep)?);
            } else {
                println!(
                    "healed {} (repaired={}, removed={}, cachesPurged={})",
                    rep.profile,
                    rep.symlinks_repaired.len(),
                    rep.symlinks_removed.len(),
                    rep.caches_purged.len()
                );
            }
        }
        ProfileCmd::Create {
            name,
            description,
            links_policy,
            inherit_from,
            inherit_mcp,
            launch,
            json,
        } => {
            let meta = create_profile(
                cfg,
                &CreateProfileOpts {
                    name: name.clone(),
                    description,
                    links_policy,
                    inherit_from,
                    inherit_mcp,
                    launch,
                    workspace_path: String::new(),
                },
            )?;
            if launch {
                let _ = launch_instance(
                    cfg,
                    &name,
                    &LaunchOpts {
                        enable_cdp: cfg.cdp.enabled,
                        ..Default::default()
                    },
                );
            }
            if json {
                println!("{}", serde_json::to_string_pretty(&meta)?);
            } else {
                println!("created profile {} (policy={})", meta.name, meta.symlink_policy);
            }
        }
        ProfileCmd::Delete { name, force } => {
            delete_profile(cfg, &name, force)?;
            println!("deleted profile {name}");
        }
        ProfileCmd::Bind { path, instance } => {
            let mut next = cfg.clone();
            next.workspace_bindings.insert(path.clone(), instance.clone());
            next.save()?;
            println!("bound {path} -> {instance}");
        }
        ProfileCmd::Unbind { path } => {
            let mut next = cfg.clone();
            next.workspace_bindings.remove(&path);
            next.save()?;
            println!("unbound {path}");
        }
        ProfileCmd::Bindings { json } => {
            if json {
                println!("{}", serde_json::to_string_pretty(&cfg.workspace_bindings)?);
            } else if cfg.workspace_bindings.is_empty() {
                println!("(no workspace bindings)");
            } else {
                for (p, inst) in &cfg.workspace_bindings {
                    println!("{p} -> {inst}");
                }
            }
        }
    }
    Ok(0)
}
