//! `DockEngine`: central orchestration state manager (state dir, config, fair lock, pool,
//! ledger, tasks, control ops: cancel/stop/steer/peek/resolve-mount, snapshot, gc, perf).

use crate::fair_lock::{LockPriority, acquire_fair_lock_async};
use crate::gate::{
    compute_dock_mode_status, effective_max_running, evaluate_offload_gate, evaluate_slot_gate,
    is_gemini_app_running,
};
use crate::helper::{probe_platform, run_helper_json};
use crate::ledger::{append_conv_ledger, load_managed_convs};
use crate::pool::{
    build_pool_summary, count_global_running_tasks, load_pool, reap_dead_pool_leases, save_pool,
};
use crate::runner::{read_task_record, write_task_record};
use crate::types::{
    AppHealthState, DeleteConversationsResult, DockHealthView, DockModeStatus, DockSnapshot,
    EXIT_OK, FailureStreakLedger, GCOptions, GCResult, GateDecision, HelperMetric, HelperResponse,
    LatencyStats, LedgerEntry, LockHoldEntry, PauseReceipt, PerfRecommendation, PerfReport,
    ReasonCount, RunOptions, RunResult, TaskRecord, is_non_desktop_backend,
    is_terminal_task_status, is_valid_sidebar_conv_id, now_local_iso, now_unix_f64, pid_alive,
    round2, validate_steer_message,
};
use agymate_core::config::DockConfig;
use agymate_core::paths::{dock_state_dir, expand_tilde, write_bytes_atomic};
use anyhow::{Result, bail};
use serde_json::{Value, json};
use std::collections::{BTreeMap, HashSet};
use std::fs::{self, OpenOptions};
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

const DELETE_CONV_BATCH_SIZE: usize = 3;

pub type AppRunningCheckFn = Arc<dyn Fn() -> bool + Send + Sync>;

/// Core orchestration engine for `agymate-dock`.
#[derive(Clone)]
pub struct DockEngine {
    cfg: DockConfig,
    state_dir: PathBuf,
    helper_override: Option<String>,
    app_running_check: Option<AppRunningCheckFn>,
}

impl Default for DockEngine {
    fn default() -> Self {
        Self::new(DockConfig::default())
    }
}

impl DockEngine {
    pub fn new(cfg: DockConfig) -> Self {
        let state_dir = if !cfg.state_dir.trim().is_empty() {
            expand_tilde(cfg.state_dir.trim())
        } else {
            dock_state_dir()
        };
        Self {
            cfg,
            state_dir,
            helper_override: None,
            app_running_check: None,
        }
    }

    pub fn with_state_dir(mut self, dir: impl Into<PathBuf>) -> Self {
        self.state_dir = dir.into();
        self
    }

    pub fn with_helper_override(mut self, bin: impl Into<String>) -> Self {
        self.helper_override = Some(bin.into());
        self
    }

    pub fn with_app_running_check(mut self, f: AppRunningCheckFn) -> Self {
        self.app_running_check = Some(f);
        self
    }

    pub fn config(&self) -> &DockConfig {
        &self.cfg
    }

    pub fn state_dir(&self) -> &Path {
        &self.state_dir
    }

    pub fn tasks_dir(&self) -> PathBuf {
        self.state_dir.join("tasks")
    }

    pub fn batches_dir(&self) -> PathBuf {
        self.state_dir.join("batches")
    }

    pub fn helper_override(&self) -> Option<&str> {
        self.helper_override.as_deref()
    }

    pub fn ensure_state_dirs(&self) -> Result<()> {
        fs::create_dir_all(&self.state_dir)?;
        fs::create_dir_all(self.tasks_dir())?;
        fs::create_dir_all(self.batches_dir())?;
        fs::create_dir_all(self.state_dir.join("lock_queue"))?;
        Ok(())
    }

    pub fn is_app_running(&self) -> bool {
        if let Some(ref f) = self.app_running_check {
            return f();
        }
        is_gemini_app_running()
    }

    /// Returns `(running, max_running, available)` across live pool leases & tasks.
    pub fn slot_capacity(&self) -> (usize, usize, usize) {
        let max_r = effective_max_running(&self.cfg);
        let mut pool = load_pool(&self.state_dir);
        reap_dead_pool_leases(&mut pool);
        let running = count_global_running_tasks(&self.state_dir, &pool);
        let avail = max_r.saturating_sub(running);
        (running, max_r, avail)
    }

    pub fn mode_status(&self) -> DockModeStatus {
        let (running, _, _) = self.slot_capacity();
        compute_dock_mode_status(&self.cfg, self.is_app_running(), running)
    }

    pub fn check_offload_gate(&self, backend: &str, force_offload: bool) -> GateDecision {
        if force_offload || is_non_desktop_backend(backend) {
            let (running, max_r, _) = self.slot_capacity();
            return GateDecision::allow(running, max_r);
        }
        evaluate_offload_gate(&self.cfg, self.is_app_running(), force_offload)
    }

    pub fn check_slot_gate(&self, on_full: Option<&str>) -> GateDecision {
        let (running, _, _) = self.slot_capacity();
        evaluate_slot_gate(&self.cfg, running, on_full)
    }

    /// Executes a task via the resolved worker backend (`desktop` / `cli` / `api`).
    pub async fn run(&self, opts: RunOptions) -> RunResult {
        let backend = crate::backend::resolve_backend(&opts.backend);
        backend.run(self, opts).await
    }

    /// Executes a follow-up turn on an existing conversation ID.
    pub async fn followup(
        &self,
        conv_id: &str,
        dir: &str,
        text: &str,
        timeout_min: f64,
    ) -> RunResult {
        self.run(RunOptions {
            dir: dir.to_string(),
            conv_id: conv_id.to_string(),
            brief_text: text.to_string(),
            timeout_min,
            ..Default::default()
        })
        .await
    }

    /// Runs a lightweight chat prompt via desktop helper.
    pub async fn chat(&self, opts: crate::types::ChatOptions) -> RunResult {
        crate::runner::run_chat_task(self, opts).await
    }

    /// Runs a media generation prompt via desktop helper.
    pub async fn media(&self, opts: crate::types::MediaOptions) -> RunResult {
        crate::runner::run_media_task(self, opts).await
    }

    /// Lists all persisted task records sorted newest first.
    pub fn list_all_tasks(&self) -> Vec<TaskRecord> {
        let Ok(entries) = fs::read_dir(self.tasks_dir()) else {
            return Vec::new();
        };
        let mut records = Vec::new();
        for ent in entries.filter_map(|e| e.ok()) {
            let path = ent.path();
            if path.extension().and_then(|s| s.to_str()) != Some("json") {
                continue;
            }
            if let Ok(mut rec) = read_task_record(&path) {
                rec.state_file = path.to_string_lossy().into_owned();
                // Mark orphaned running tasks whose worker PID died.
                if matches!(rec.status.as_str(), "queued" | "dispatching" | "running")
                    && rec.pid > 0
                    && !pid_alive(rec.pid)
                {
                    rec.status = "exited".to_string();
                }
                records.push(rec);
            }
        }
        records.sort_by(|a, b| {
            b.started_ts
                .total_cmp(&a.started_ts)
                .then_with(|| b.task_id.cmp(&a.task_id))
        });
        records
    }

    /// Finds one task record by `task_id`.
    pub fn find_task(&self, task_id: &str) -> Option<TaskRecord> {
        let target = task_id.trim();
        if target.is_empty() {
            return None;
        }
        self.list_all_tasks()
            .into_iter()
            .find(|t| t.task_id == target)
    }

    /// Returns a live summary of the engine (platform, mode, pool, health, tasks).
    pub fn snapshot(&self, recent_limit: usize) -> DockSnapshot {
        let limit = if recent_limit == 0 { 20 } else { recent_limit };
        let mut pool = load_pool(&self.state_dir);
        reap_dead_pool_leases(&mut pool);
        let now_ts = now_unix_f64();
        let pool_summary = build_pool_summary(&pool, now_ts);

        let all = self.list_all_tasks();
        let mut queued = Vec::new();
        let mut running = Vec::new();
        let mut recent = Vec::new();
        for rec in all {
            match rec.status.as_str() {
                "queued" => queued.push(rec),
                "dispatching" | "running" => running.push(rec),
                _ => {
                    if recent.len() < limit {
                        recent.push(rec);
                    }
                }
            }
        }

        let health = self.read_health_view();
        DockSnapshot {
            state_dir: self.state_dir.to_string_lossy().into_owned(),
            checked_at: now_ts as i64,
            platform: probe_platform(self.helper_override()),
            mode_status: self.mode_status(),
            active_user_alias: String::new(),
            pool: pool_summary,
            health,
            queued_tasks: queued,
            running_tasks: running,
            recent_tasks: recent,
        }
    }

    fn read_health_view(&self) -> DockHealthView {
        let pause_path = self.state_dir.join("gemini-app-paused");
        let (paused, pause_reason) = if let Ok(raw) = fs::read_to_string(&pause_path) {
            if let Ok(pr) = serde_json::from_str::<PauseReceipt>(&raw) {
                (true, pr.reason)
            } else {
                (true, raw.trim().to_string())
            }
        } else {
            (false, String::new())
        };
        let streak: FailureStreakLedger = fs::read_to_string(self.state_dir.join("gemini-app-health.json"))
            .ok()
            .and_then(|s| serde_json::from_str(&s).ok())
            .unwrap_or_default();
        let app_health: AppHealthState = fs::read_to_string(self.state_dir.join("app_health.json"))
            .ok()
            .and_then(|s| serde_json::from_str(&s).ok())
            .unwrap_or_default();
        DockHealthView {
            paused: paused || streak.paused,
            pause_reason,
            recent_failures: streak.recent.len(),
            restart_count: app_health.restart_count,
        }
    }

    /// Writes a mid-flight steer instruction into `<task_dir>/.steer` (and optionally sends via helper).
    pub async fn steer_task(&self, task_id: &str, message: &str) -> Result<PathBuf> {
        validate_steer_message(message)?;
        let Some(rec) = self.find_task(task_id) else {
            bail!("task not found: {task_id}");
        };
        let steer_path = if !rec.steer_file.trim().is_empty() {
            PathBuf::from(&rec.steer_file)
        } else if !rec.result_path.trim().is_empty() {
            Path::new(&rec.result_path)
                .parent()
                .unwrap_or_else(|| Path::new(&rec.dir))
                .join(".steer")
        } else {
            Path::new(&rec.dir)
                .join(".gemini-task")
                .join(&rec.task_id)
                .join(".steer")
        };
        write_bytes_atomic(&steer_path, format!("{}\n", message.trim()).as_bytes(), 0o600)?;
        Ok(steer_path)
    }

    /// Peeks at a task's current state and partial/complete `result.md` content.
    pub fn peek_task(&self, task_id: &str) -> Result<(TaskRecord, String)> {
        let Some(rec) = self.find_task(task_id) else {
            bail!("task not found: {task_id}");
        };
        let text = if !rec.result_path.is_empty() {
            fs::read_to_string(&rec.result_path).unwrap_or_default()
        } else {
            String::new()
        };
        Ok((rec, text))
    }

    /// Cancels/stops a running task by signalling its worker PID, updating its state file,
    /// and sending `stop-conv` to the helper when a `conv_id` is attached.
    pub async fn stop_task(&self, task_id: &str, conv_id_override: Option<&str>) -> Result<bool> {
        let found = self.find_task(task_id);
        let conv_id = conv_id_override
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(ToString::to_string)
            .or_else(|| found.as_ref().map(|r| r.conv_id.clone()))
            .unwrap_or_default();

        let mut stopped = false;

        if let Some(mut rec) = found {
            #[cfg(unix)]
            if rec.pid > 0 && rec.pid != std::process::id() as i32 && pid_alive(rec.pid) {
                unsafe {
                    let _ = libc::kill(rec.pid as libc::pid_t, libc::SIGTERM);
                }
                stopped = true;
            }
            if !is_terminal_task_status(&rec.status) {
                rec.status = "cancelled".to_string();
                rec.app_state = "failed".to_string();
                rec.finished_at = now_local_iso();
                rec.error = "cancelled by user".to_string();
                rec.exit_code = Some(crate::types::EXIT_INTERRUPTED);
                if !rec.state_file.is_empty() {
                    let _ = write_task_record(Path::new(&rec.state_file), &rec);
                }
                stopped = true;
            }
        }

        if is_valid_sidebar_conv_id(&conv_id) {
            if let Ok(Some(_lease)) = acquire_fair_lock_async(
                self.state_dir.clone(),
                "stop-conv".into(),
                LockPriority::High,
                Some(Duration::from_secs(15)),
            )
            .await
            {
                let args = vec![
                    "stop-conv".to_string(),
                    "--conv-id".to_string(),
                    conv_id.clone(),
                ];
                let (code, resp) =
                    run_helper_json(self.helper_override(), &args, Duration::from_secs(10)).await;
                if code == EXIT_OK && (resp.ok || resp.stopped) {
                    stopped = true;
                }
            }
            let mut pool = load_pool(&self.state_dir);
            if let Some(entry) = pool.conversations.get_mut(&conv_id) {
                entry.status = "idle".to_string();
                entry.busy_pid = 0;
                entry.task_id.clear();
                entry.reserved_until = 0.0;
                let _ = save_pool(&self.state_dir, &pool);
            }
        }

        Ok(stopped)
    }

    pub async fn cancel_task(&self, task_id: &str) -> Result<bool> {
        self.stop_task(task_id, None).await
    }

    /// Resolves the deepest connected parent folder in Gemini.app for `dir`.
    pub async fn resolve_mount(&self, dir: &str) -> (i32, HelperResponse) {
        let args = vec!["resolve-mount".to_string(), "--dir".to_string(), dir.to_string()];
        run_helper_json(self.helper_override(), &args, Duration::from_secs(30)).await
    }

    /// Invokes a read-only `list-*` helper subcommand (`list-tools`, `list-models`, etc.).
    pub async fn list_helper(&self, subcmd: &str) -> Result<HelperResponse> {
        let args = vec![subcmd.to_string()];
        let (code, resp) =
            run_helper_json(self.helper_override(), &args, Duration::from_secs(30)).await;
        if code != EXIT_OK && !resp.ok {
            bail!(
                "helper {subcmd} failed (exit {code}): {}",
                if resp.error.is_empty() {
                    &resp.message
                } else {
                    &resp.error
                }
            );
        }
        Ok(resp)
    }

    /// Deletes managed `sidebar.conversation.*` entries via batched `delete-conv` helper calls.
    pub async fn delete_conversations(
        &self,
        conv_ids: &[String],
        dry_run: bool,
    ) -> Result<DeleteConversationsResult> {
        let mut res = DeleteConversationsResult {
            dry_run,
            ..Default::default()
        };
        let mut seen = HashSet::new();
        let clean: Vec<String> = conv_ids
            .iter()
            .map(|s| s.trim().to_string())
            .filter(|cid| is_valid_sidebar_conv_id(cid) && seen.insert(cid.clone()))
            .collect();
        if clean.is_empty() {
            return Ok(res);
        }
        res.requested = clean.clone();
        self.ensure_state_dirs()?;

        for chunk in clean.chunks(DELETE_CONV_BATCH_SIZE) {
            let Some(_lease) = acquire_fair_lock_async(
                self.state_dir.clone(),
                "delete-conv".into(),
                LockPriority::Low,
                Some(Duration::from_secs(60)),
            )
            .await?
            else {
                bail!("timed out waiting for fair lock during delete-conv");
            };

            let mut args = vec![
                "delete-conv".to_string(),
                "--conv-id".to_string(),
                chunk.join(","),
            ];
            if dry_run {
                args.push("--dry-run".to_string());
            }
            let (_code, resp) =
                run_helper_json(self.helper_override(), &args, Duration::from_secs(60)).await;

            extend_unique(&mut res.matched, &resp.matched);
            extend_unique(&mut res.missing, &resp.missing);
            extend_unique(&mut res.deleted, &resp.deleted);
            extend_unique(&mut res.skipped_busy, &resp.skipped_busy);
            extend_unique(&mut res.failed, &resp.failed);

            if !dry_run && !resp.deleted.is_empty() {
                let mut pool = load_pool(&self.state_dir);
                let now_iso = now_local_iso();
                let mut changed = false;
                for cid in &resp.deleted {
                    if let Some(entry) = pool.conversations.get(cid)
                        && !(entry.status == "busy" && pid_alive(entry.busy_pid)) {
                            pool.conversations.remove(cid);
                            changed = true;
                        }
                    let _ = append_conv_ledger(
                        &self.state_dir,
                        &LedgerEntry {
                            conv_id: cid.clone(),
                            finished_at: now_iso.clone(),
                            status: "deleted".into(),
                            owned_by_geminidock: Some(true),
                            ..Default::default()
                        },
                    );
                }
                if changed {
                    let _ = save_pool(&self.state_dir, &pool);
                }
            }
        }
        Ok(res)
    }

    /// Garbage-collects stale terminal task/batch state files and optionally old managed sidebar convs.
    pub async fn gc(&self, opts: GCOptions) -> Result<GCResult> {
        let mut res = GCResult {
            dry_run: opts.dry_run,
            state_dir: self.state_dir.to_string_lossy().into_owned(),
            sidebar_enabled: opts.sidebar,
            ..Default::default()
        };
        let now = SystemTime::now();
        let max_age = Duration::from_secs(opts.max_age_hours.max(1) * 3600);

        // 1. Prune terminal task state files older than max_age beyond keep count.
        if let Ok(entries) = fs::read_dir(self.tasks_dir()) {
            let mut terminal_files: Vec<(PathBuf, SystemTime)> = Vec::new();
            for ent in entries.filter_map(|e| e.ok()) {
                let p = ent.path();
                if p.extension().and_then(|s| s.to_str()) != Some("json") {
                    continue;
                }
                let Ok(rec) = read_task_record(&p) else {
                    continue;
                };
                if !is_terminal_task_status(&rec.status) && rec.pid > 0 && pid_alive(rec.pid) {
                    res.kept_tasks += 1;
                    continue;
                }
                let mtime = ent
                    .metadata()
                    .and_then(|m| m.modified())
                    .unwrap_or(UNIX_EPOCH);
                terminal_files.push((p, mtime));
            }
            terminal_files.sort_by_key(|a| std::cmp::Reverse(a.1));
            for (idx, (path, mtime)) in terminal_files.into_iter().enumerate() {
                let age = now.duration_since(mtime).unwrap_or_default();
                if idx >= opts.keep && age >= max_age {
                    res.removed_tasks += 1;
                    res.removed_files.push(path.to_string_lossy().into_owned());
                    if !opts.dry_run {
                        let _ = fs::remove_file(&path);
                    }
                } else {
                    res.kept_tasks += 1;
                }
            }
        }

        // 2. Prune batch manifest files older than max_age beyond keep count.
        if let Ok(entries) = fs::read_dir(self.batches_dir()) {
            let mut batch_files: Vec<(PathBuf, SystemTime)> = Vec::new();
            for ent in entries.filter_map(|e| e.ok()) {
                let p = ent.path();
                if p.extension().and_then(|s| s.to_str()) != Some("json") {
                    continue;
                }
                let mtime = ent
                    .metadata()
                    .and_then(|m| m.modified())
                    .unwrap_or(UNIX_EPOCH);
                batch_files.push((p, mtime));
            }
            batch_files.sort_by_key(|a| std::cmp::Reverse(a.1));
            for (idx, (path, mtime)) in batch_files.into_iter().enumerate() {
                let age = now.duration_since(mtime).unwrap_or_default();
                if idx >= opts.keep && age >= max_age {
                    res.removed_batches += 1;
                    res.removed_files.push(path.to_string_lossy().into_owned());
                    if !opts.dry_run {
                        let _ = fs::remove_file(&path);
                    }
                } else {
                    res.kept_batches += 1;
                }
            }
        }

        // 3. Optional sidebar GC (strictly whitelisted managed conversations, never busy/reserved).
        if opts.sidebar {
            let managed = load_managed_convs(&self.state_dir);
            let pool = load_pool(&self.state_dir);
            let now_ts = now_unix_f64();
            let cutoff_ts = now_ts as i64 - (opts.max_age_hours.max(1) as i64) * 3600;
            let mut candidates = Vec::new();

            for (cid, rec) in managed {
                if !rec.owned || rec.deleted {
                    continue;
                }
                if let Some(pe) = pool.conversations.get(&cid)
                    && ((pe.status == "busy" && pid_alive(pe.busy_pid)) || pe.reserved_until > now_ts)
                    {
                        res.sidebar_protected += 1;
                        continue;
                    }
                if rec.last_active_ts > 0 && rec.last_active_ts < cutoff_ts {
                    candidates.push(cid);
                } else {
                    res.sidebar_protected += 1;
                }
            }
            res.sidebar_candidates = candidates.clone();
            if !candidates.is_empty() {
                match self.delete_conversations(&candidates, opts.dry_run).await {
                    Ok(del) => {
                        res.sidebar_deleted = del.deleted;
                        res.sidebar_missing = del.missing;
                        res.sidebar_skipped_busy = del.skipped_busy;
                        res.sidebar_failed = del.failed;
                    }
                    Err(e) => {
                        res.sidebar_error = e.to_string();
                    }
                }
            }
        }

        Ok(res)
    }

    /// Appends a completed task's metrics to `<stateDir>/metrics.jsonl`.
    pub fn record_task_perf(&self, rec: &TaskRecord) {
        let path = self.state_dir.join("metrics.jsonl");
        let _ = fs::create_dir_all(&self.state_dir);
        let row = json!({
            "ts": now_unix_f64(),
            "iso_ts": now_local_iso(),
            "task_id": rec.task_id,
            "status": rec.status,
            "exit_code": rec.exit_code.unwrap_or(0),
            "requested_tier": rec.requested_tier,
            "resolved_tier": rec.resolved_tier,
            "actual_model": if rec.actual_model.is_empty() { &rec.model } else { &rec.actual_model },
            "model_tier": rec.model_tier,
            "fallback_from": rec.fallback_from,
            "elapsed_sec": rec.elapsed_sec.unwrap_or(0.0),
            "dispatch_sec": rec.dispatch_seconds,
            "profile": rec.profile,
            "dir": rec.dir,
            "conv_id": rec.conv_id,
            "batch_id": rec.batch_id,
            "error": rec.error,
        });
        if let Ok(mut bytes) = serde_json::to_vec(&row) {
            bytes.push(b'\n');
            if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
                let _ = f.write_all(&bytes);
            }
        }
    }

    /// Aggregates latency, lock contention, helper errors, and MCP metrics into a `PerfReport`.
    pub fn perf_report(&self, window_hours: u64) -> PerfReport {
        let hours = window_hours.max(1);
        let cutoff = now_unix_f64() - (hours as f64) * 3600.0;

        let mut elapsed_vals = Vec::new();
        let mut dispatch_vals = Vec::new();
        let mut total_tasks = 0usize;
        let mut done_tasks = 0usize;
        let mut failed_tasks = 0usize;
        let mut err_counts: BTreeMap<String, usize> = BTreeMap::new();

        for rec in self.list_all_tasks() {
            if rec.started_ts > 0.0 && rec.started_ts < cutoff {
                continue;
            }
            if !is_terminal_task_status(&rec.status) {
                continue;
            }
            total_tasks += 1;
            if rec.status == "done" {
                done_tasks += 1;
            } else {
                failed_tasks += 1;
                if !rec.error.trim().is_empty() {
                    let key: String = rec
                        .error
                        .lines()
                        .next()
                        .unwrap_or("")
                        .chars()
                        .take(64)
                        .collect();
                    *err_counts.entry(key).or_default() += 1;
                }
            }
            if let Some(el) = rec.elapsed_sec {
                elapsed_vals.push(el);
            }
            if rec.dispatch_seconds > 0.0 {
                dispatch_vals.push(rec.dispatch_seconds);
            }
        }

        let mut lock_waits = Vec::new();
        let mut lock_holds = Vec::new();
        if let Ok(f) = fs::File::open(self.state_dir.join("lock_hold.jsonl")) {
            for line in BufReader::new(f).lines().map_while(Result::ok) {
                if let Ok(e) = serde_json::from_str::<LockHoldEntry>(line.trim())
                    && e.ts >= cutoff {
                        lock_waits.push(e.wait_sec);
                        lock_holds.push(e.hold_sec);
                    }
            }
        }

        let mut helper_calls = 0usize;
        let mut helper_errs = 0usize;
        if let Ok(f) = fs::File::open(self.state_dir.join("helper_metrics.jsonl")) {
            for line in BufReader::new(f).lines().map_while(Result::ok) {
                if let Ok(m) = serde_json::from_str::<HelperMetric>(line.trim())
                    && m.ts >= cutoff {
                        helper_calls += 1;
                        if !m.ok {
                            helper_errs += 1;
                        }
                    }
            }
        }

        let mut mcp_total = 0usize;
        let mut mcp_errs = 0usize;
        if let Ok(f) = fs::File::open(self.state_dir.join("mcp_tool_metrics.jsonl")) {
            for line in BufReader::new(f).lines().map_while(Result::ok) {
                if let Ok(v) = serde_json::from_str::<Value>(line.trim()) {
                    let ts = v.get("ts").and_then(Value::as_f64).unwrap_or(0.0);
                    if ts >= cutoff {
                        mcp_total += 1;
                        if v.get("ok").and_then(Value::as_bool) == Some(false) {
                            mcp_errs += 1;
                        }
                    }
                }
            }
        }

        let success_rate = if total_tasks > 0 {
            round2((done_tasks as f64 / total_tasks as f64) * 100.0)
        } else {
            100.0
        };
        let helper_error_rate = if helper_calls > 0 {
            round2((helper_errs as f64 / helper_calls as f64) * 100.0)
        } else {
            0.0
        };
        let mcp_error_rate = if mcp_total > 0 {
            round2((mcp_errs as f64 / mcp_total as f64) * 100.0)
        } else {
            0.0
        };

        let mut top_errors: Vec<ReasonCount> = err_counts
            .into_iter()
            .map(|(reason, count)| ReasonCount { reason, count })
            .collect();
        top_errors.sort_by(|a, b| b.count.cmp(&a.count).then_with(|| a.reason.cmp(&b.reason)));
        top_errors.truncate(5);

        let lock_wait_stats = compute_latency_stats(&lock_waits);
        let mut recs = Vec::new();
        if lock_wait_stats.p90 > 5.0 {
            recs.push(PerfRecommendation {
                priority: "high".into(),
                area: "fair_lock".into(),
                title: "派发锁排队延迟偏高".into(),
                evidence: format!("lock_wait P90 = {:.2}s", lock_wait_stats.p90),
                action: "适当降低单批并发数或分流至原生 /swarm".into(),
            });
        }
        if helper_error_rate > 15.0 && helper_calls >= 5 {
            recs.push(PerfRecommendation {
                priority: "high".into(),
                area: "helper".into(),
                title: "AX Helper 失败率偏高".into(),
                evidence: format!("helper error rate = {helper_error_rate:.1}% ({helper_errs}/{helper_calls})"),
                action: "检查辅助功能权限（TCC）或重启 Gemini.app".into(),
            });
        }
        if recs.is_empty() {
            recs.push(PerfRecommendation {
                priority: "normal".into(),
                area: "overall".into(),
                title: "运行状态健康".into(),
                evidence: format!("success_rate={success_rate:.1}%, tasks={total_tasks}"),
                action: "保持当前调度配置即可".into(),
            });
        }

        PerfReport {
            generated_at: now_local_iso(),
            window_hours: hours,
            state_dir: self.state_dir.to_string_lossy().into_owned(),
            total_tasks,
            done_tasks,
            failed_tasks,
            success_rate,
            elapsed_sec: compute_latency_stats(&elapsed_vals),
            dispatch_sec: compute_latency_stats(&dispatch_vals),
            lock_wait_sec: lock_wait_stats,
            lock_hold_sec: compute_latency_stats(&lock_holds),
            helper_calls,
            helper_error_rate,
            mcp_total_calls: mcp_total,
            mcp_error_rate,
            top_errors,
            recommendations: recs,
        }
    }
}

fn extend_unique(dst: &mut Vec<String>, src: &[String]) {
    for item in src {
        let s = item.trim();
        if !s.is_empty() && !dst.iter().any(|x| x == s) {
            dst.push(s.to_string());
        }
    }
}

pub fn compute_latency_stats(vals: &[f64]) -> LatencyStats {
    if vals.is_empty() {
        return LatencyStats::default();
    }
    let mut sorted = vals.to_vec();
    sorted.sort_by(|a, b| a.total_cmp(b));
    let sum: f64 = sorted.iter().sum();
    LatencyStats {
        count: sorted.len(),
        p50: round2(percentile_sorted(&sorted, 0.50)),
        p90: round2(percentile_sorted(&sorted, 0.90)),
        avg: round2(sum / sorted.len() as f64),
        max: round2(*sorted.last().unwrap_or(&0.0)),
    }
}

fn percentile_sorted(sorted: &[f64], p: f64) -> f64 {
    let n = sorted.len();
    if n == 0 {
        return 0.0;
    }
    if n == 1 || p <= 0.0 {
        return sorted[0];
    }
    if p >= 1.0 {
        return sorted[n - 1];
    }
    let rank = p * (n - 1) as f64;
    let lo = rank.floor() as usize;
    let hi = rank.ceil() as usize;
    if lo == hi {
        sorted[lo]
    } else {
        let frac = rank - lo as f64;
        sorted[lo] * (1.0 - frac) + sorted[hi] * frac
    }
}
