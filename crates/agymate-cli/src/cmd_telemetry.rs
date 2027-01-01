//! Telemetry, status, quota, handoff, search, export, and cache CLI commands.

use agymate_core::Config;
use agymate_core::hubclient::HubClient;
use agymate_core::paths::write_bytes_atomic;
use agymate_instances::{LaunchOpts, discover_all, focus_instance, launch_instance};
use agymate_telemetry::{ExportOptions, TelemetryStore, export_csv};
use anyhow::{Result, bail};
use clap::{Args, Subcommand};
use serde_json::{Value, json};
use std::collections::HashSet;
use std::io::Write;
use std::path::Path;
use std::process::{Command, Stdio};
use std::time::Duration;

#[derive(Debug, Args)]
pub struct StatusArgs {
    #[arg(long)]
    pub json: bool,
    #[arg(long)]
    pub watch: bool,
    #[arg(long, default_value_t = 5)]
    pub interval: u64,
}

#[derive(Debug, Args)]
pub struct QuotaArgs {
    #[arg(long)]
    pub best: bool,
    #[arg(long, default_value = "auto")]
    pub pool: String,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct HandoffArgs {
    #[arg(long, default_value = "auto")]
    pub pool: String,
    #[arg(long)]
    pub instance: Option<String>,
    #[arg(long)]
    pub cascade: Option<String>,
    #[arg(long)]
    pub copy: bool,
    #[arg(long)]
    pub focus: bool,
    #[arg(long)]
    pub launch: bool,
    #[arg(long)]
    pub no_redact: bool,
    #[arg(long)]
    pub out: Option<String>,
    #[arg(long, default_value = "zh")]
    pub lang: String,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct TokensArgs {
    #[arg(long, default_value = "today")]
    pub preset: String,
    #[arg(long)]
    pub mode: Option<String>,
    #[arg(long, default_value = "all")]
    pub instance: String,
    #[arg(long, default_value = "all")]
    pub workspace: String,
    #[arg(long)]
    pub cwd: bool,
    #[arg(long)]
    pub by_workspace: bool,
    #[arg(long, default_value = "all")]
    pub source: String,
    #[arg(long)]
    pub csv: bool,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct SearchArgs {
    pub query: String,
    #[arg(long, default_value = "all")]
    pub instance: String,
    #[arg(long, default_value = "all")]
    pub workspace: String,
    #[arg(long)]
    pub cwd: bool,
    #[arg(long, default_value_t = 20)]
    pub limit: usize,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct ExportArgs {
    pub cascade_id: Option<String>,
    #[arg(long, default_value = "digest")]
    pub mode: String,
    #[arg(long, default_value_t = true, action = clap::ArgAction::Set)]
    pub redact: bool,
    #[arg(long)]
    pub copy: bool,
    #[arg(long)]
    pub out: Option<String>,
    #[arg(long, default_value = "all")]
    pub instance: String,
    #[arg(long, default_value = "en")]
    pub lang: String,
    #[arg(long)]
    pub json: bool,
}

#[derive(Debug, Args)]
pub struct CacheArgs {
    #[command(subcommand)]
    pub cmd: CacheCmd,
}

#[derive(Debug, Subcommand)]
pub enum CacheCmd {
    Scan {
        #[arg(long, default_value_t = 20)]
        keep: usize,
        #[arg(long)]
        json: bool,
    },
    Clean {
        #[arg(long, default_value_t = 20)]
        keep: usize,
        #[arg(long, default_value = "all")]
        instance: String,
        #[arg(long)]
        dry_run: bool,
        #[arg(long)]
        json: bool,
    },
}

fn resolve_workspace_arg(workspace: &str, cwd: bool) -> String {
    if cwd {
        std::env::current_dir()
            .map(|p| p.to_string_lossy().into_owned())
            .unwrap_or_else(|_| workspace.to_string())
    } else {
        workspace.to_string()
    }
}

fn copy_to_clipboard(text: &str) -> Result<()> {
    #[cfg(target_os = "macos")]
    let mut child = Command::new("pbcopy").stdin(Stdio::piped()).spawn()?;
    #[cfg(target_os = "linux")]
    let mut child = Command::new("xclip")
        .args(["-selection", "clipboard"])
        .stdin(Stdio::piped())
        .spawn()?;
    #[cfg(target_os = "windows")]
    let mut child = Command::new("clip").stdin(Stdio::piped()).spawn()?;

    if let Some(mut stdin) = child.stdin.take() {
        stdin.write_all(text.as_bytes())?;
    }
    let _ = child.wait();
    Ok(())
}

pub async fn run_status_cmd(cfg: &Config, args: StatusArgs) -> Result<i32> {
    let client = HubClient::from_config(cfg).ok();
    loop {
        let payload = if let Some(ref c) = client
            && let Ok(ov) = c.get_json::<Value>("/api/overview").await
        {
            ov
        } else {
            let instances = discover_all(cfg);
            json!({
                "hubOnline": false,
                "instances": instances,
            })
        };

        if args.json {
            println!("{}", serde_json::to_string_pretty(&payload)?);
        } else {
            let insts = payload["instances"].as_array().cloned().unwrap_or_default();
            println!("AgyMate Status ({} instance(s)):", insts.len());
            for inst in insts {
                let id = inst["id"].as_str().unwrap_or("?");
                let running = inst["running"].as_bool().unwrap_or(false);
                let email = inst["email"].as_str().unwrap_or("");
                println!(
                    "  - {:<14} {:<8} {}",
                    id,
                    if running { "running" } else { "stopped" },
                    email
                );
            }
        }

        if !args.watch {
            break;
        }
        tokio::time::sleep(Duration::from_secs(args.interval.max(1))).await;
    }
    Ok(0)
}

pub async fn run_quota_cmd(cfg: &Config, args: QuotaArgs) -> Result<i32> {
    let client = HubClient::from_config(cfg)?;
    if args.best {
        let rec: Value = client
            .get_json(&format!("/api/quota/recommend?pool={}", args.pool))
            .await?;
        if args.json {
            println!("{}", serde_json::to_string_pretty(&rec)?);
        } else if rec["ok"].as_bool().unwrap_or(false) {
            println!(
                "best={} ({}) remaining={:.1}% [{}]",
                rec["instanceId"].as_str().unwrap_or(""),
                rec["email"].as_str().unwrap_or(""),
                rec["remainingPct"].as_f64().unwrap_or(0.0),
                rec["windowName"].as_str().unwrap_or("")
            );
        } else {
            println!(
                "no recommendation: {}",
                rec["reason"].as_str().unwrap_or("unavailable")
            );
        }
        return Ok(0);
    }

    let ov: Value = client.get_json("/api/overview").await?;
    let accounts = ov.get("accounts").cloned().unwrap_or_else(|| json!([]));
    if args.json {
        println!("{}", serde_json::to_string_pretty(&accounts)?);
    } else if let Some(arr) = accounts.as_array() {
        for a in arr {
            println!(
                "{} ({})",
                a["displayName"].as_str().unwrap_or("?"),
                a["planName"].as_str().unwrap_or("")
            );
            if let Some(buckets) = a["buckets"].as_array() {
                for b in buckets {
                    println!(
                        "  - {:<24} {:>5.1}%  reset={}",
                        b["displayName"].as_str().unwrap_or(""),
                        b["remainingPct"].as_f64().unwrap_or(0.0),
                        b["resetTime"].as_str().unwrap_or("")
                    );
                }
            }
        }
    }
    Ok(0)
}

pub async fn run_handoff_cmd(cfg: &Config, args: HandoffArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let store = TelemetryStore::default();
    let inst_filter = args.instance.as_deref().unwrap_or("all");

    let cascade_id = if let Some(cid) = args.cascade.as_deref().filter(|s| !s.trim().is_empty()) {
        cid.trim().to_string()
    } else {
        let hits = store.search_sessions(&instances, "", inst_filter, "all", 1, 0);
        match hits.first() {
            Some(h) => h.cascade_id.clone(),
            None => bail!("no conversation found for handoff"),
        }
    };

    let exp = store.export_conversation(
        &instances,
        inst_filter,
        &cascade_id,
        &cfg.pricing.mode,
        &ExportOptions {
            mode: "handoff".into(),
            redact: !args.no_redact,
            lang: args.lang,
            max_turns: 6,
        },
    )?;

    if let Some(ref out_path) = args.out {
        write_bytes_atomic(Path::new(out_path), exp.markdown.as_bytes(), 0o644)?;
    }
    if args.copy {
        let _ = copy_to_clipboard(&exp.markdown);
    }

    // Optional target instance focus/launch via recommendation or explicit instance.
    if args.focus || args.launch {
        let target_id = if let Some(ref inst) = args.instance {
            Some(inst.clone())
        } else if let Ok(c) = HubClient::from_config(cfg)
            && let Ok(rec) = c
                .get_json::<Value>(&format!("/api/quota/recommend?pool={}", args.pool))
                .await
        {
            rec["instanceId"].as_str().map(ToString::to_string)
        } else {
            None
        };

        if let Some(tid) = target_id {
            if args.launch {
                let _ = launch_instance(
                    cfg,
                    &tid,
                    &LaunchOpts {
                        enable_cdp: cfg.cdp.enabled,
                        ..Default::default()
                    },
                );
            }
            if args.focus
                && let Some(inst) = instances.iter().find(|i| i.id == tid)
            {
                let _ = focus_instance(inst);
            }
        }
    }

    if args.json {
        println!("{}", serde_json::to_string_pretty(&exp)?);
    } else if args.out.is_none() {
        println!("{}", exp.markdown);
    } else {
        println!("wrote handoff to {}", args.out.unwrap_or_default());
    }
    Ok(0)
}

pub fn run_tokens_cmd(cfg: &Config, args: TokensArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let store = TelemetryStore::default();
    let mode = args.mode.as_deref().unwrap_or(&cfg.pricing.mode);
    let ws = resolve_workspace_arg(&args.workspace, args.cwd);

    let rep = store.query_report_with_sub(
        &instances,
        &args.preset,
        mode,
        &args.instance,
        &ws,
        &args.source,
        cfg.pricing.ultra_monthly_usd,
    );

    if args.csv {
        let bytes = export_csv(&rep);
        std::io::stdout().write_all(&bytes)?;
        return Ok(0);
    }

    if args.json {
        println!("{}", serde_json::to_string_pretty(&rep)?);
        return Ok(0);
    }

    println!(
        "Preset={} Mode={} Calls={} Tokens={} Cost=${:.4} Saved=${:.4}",
        args.preset,
        mode,
        rep.summary.calls,
        rep.summary.total_tokens,
        rep.summary.total_usd,
        rep.summary.saved_by_cache_usd
    );
    if args.by_workspace {
        for w in &rep.by_workspace {
            println!(
                "  {:<28} calls={:<5} tokens={:<10} cost=${:.4}",
                w.name, w.calls, w.total_tokens, w.total_usd
            );
        }
    } else {
        for m in &rep.by_model {
            println!(
                "  {:<28} calls={:<5} tokens={:<10} cost=${:.4}",
                m.model_name, m.calls, m.total_tokens, m.total_usd
            );
        }
    }
    Ok(0)
}

pub fn run_search_cmd(cfg: &Config, args: SearchArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let store = TelemetryStore::default();
    let ws = resolve_workspace_arg(&args.workspace, args.cwd);
    let hits = store.search_sessions(&instances, &args.query, &args.instance, &ws, args.limit, 0);

    if args.json {
        println!("{}", serde_json::to_string_pretty(&hits)?);
    } else {
        for h in &hits {
            println!(
                "[{}] {} | {} | {}",
                h.instance_id, h.cascade_id, h.title, h.workspace
            );
            if !h.snippet.is_empty() {
                println!("    {}", h.snippet);
            }
        }
    }
    Ok(0)
}

pub fn run_export_cmd(cfg: &Config, args: ExportArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let store = TelemetryStore::default();
    let cid = if let Some(c) = args.cascade_id.as_deref().filter(|s| !s.trim().is_empty()) {
        c.trim().to_string()
    } else {
        let hits = store.search_sessions(&instances, "", &args.instance, "all", 1, 0);
        match hits.first() {
            Some(h) => h.cascade_id.clone(),
            None => bail!("no conversation found to export"),
        }
    };

    let exp = store.export_conversation(
        &instances,
        &args.instance,
        &cid,
        &cfg.pricing.mode,
        &ExportOptions {
            mode: args.mode,
            redact: args.redact,
            lang: args.lang,
            max_turns: 6,
        },
    )?;

    if let Some(ref out_path) = args.out {
        write_bytes_atomic(Path::new(out_path), exp.markdown.as_bytes(), 0o644)?;
    }
    if args.copy {
        let _ = copy_to_clipboard(&exp.markdown);
    }

    if args.json {
        println!("{}", serde_json::to_string_pretty(&exp)?);
    } else if args.out.is_none() {
        println!("{}", exp.markdown);
    } else {
        println!("exported {} to {}", exp.filename, args.out.unwrap_or_default());
    }
    Ok(0)
}

pub fn run_cache_cmd(cfg: &Config, args: CacheArgs) -> Result<i32> {
    let instances = discover_all(cfg);
    let store = TelemetryStore::default();
    let active = HashSet::new();

    match args.cmd {
        CacheCmd::Scan { keep, json } => {
            let summary = store.scan_cache(&instances, keep, &active);
            if json {
                println!("{}", serde_json::to_string_pretty(&summary)?);
            } else {
                println!(
                    "items={} totalBytes={} reclaimableBytes={} keep={}",
                    summary.items.len(),
                    summary.total_bytes,
                    summary.reclaimable_bytes,
                    summary.keep_count
                );
            }
        }
        CacheCmd::Clean {
            keep,
            instance,
            dry_run,
            json,
        } => {
            let res = store.clean_cache(&instances, keep, &instance, &active, dry_run);
            if json {
                println!("{}", serde_json::to_string_pretty(&res)?);
            } else {
                println!(
                    "dryRun={} deletedCount={} freedBytes={}",
                    res.dry_run, res.deleted_count, res.freed_bytes
                );
            }
        }
    }
    Ok(0)
}
