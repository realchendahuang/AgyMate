//! Concurrent batch dispatcher (`max_concurrent` 1..15, `on_full` overflow handling,
//! manifest persistence under `<stateDir>/batches/`, watch, status, cancel).

use crate::engine::DockEngine;
use crate::gate::effective_overflow_policy;
use crate::types::{
    BatchManifest, BatchSpec, BatchStatus, BatchTaskRecord, BatchTaskSpec, BatchTaskStatus,
    DEFAULT_BATCH_MAX_CONCURRENT, DispatchBlockedError, EXIT_SLOTS_FULL, OVERFLOW_POLICY_FALLBACK,
    RunOptions, clamp_max_concurrent, is_non_desktop_backend, is_terminal_task_status,
    now_local_iso, now_unix_f64, resolve_contained_path, validate_safe_id,
};
use agymate_core::paths::write_bytes_atomic;
use anyhow::{Result, bail};
use std::collections::HashMap;
use std::fs;
use std::path::Path;
use std::sync::Arc;
use std::time::{Duration, Instant};
use tokio::sync::{Mutex, Semaphore};

const BATCH_MANIFEST_LIST_LIMIT: usize = 20;

/// Parses a `BatchSpec` from JSON (accepts either a `{ "tasks": [...] }` object or a bare array).
pub fn parse_batch_spec(raw: &[u8]) -> Result<BatchSpec> {
    let trimmed = std::str::from_utf8(raw)?.trim();
    if trimmed.starts_with('[') {
        let tasks: Vec<BatchTaskSpec> = serde_json::from_str(trimmed)?;
        return Ok(BatchSpec {
            tasks,
            ..Default::default()
        });
    }
    Ok(serde_json::from_str(trimmed)?)
}

/// Manages concurrent batches for a `DockEngine`.
#[derive(Clone)]
pub struct BatchRunner {
    engine: DockEngine,
    manifest_mu: Arc<Mutex<()>>,
    cancels: Arc<Mutex<HashMap<String, tokio::sync::watch::Sender<bool>>>>,
}

impl BatchRunner {
    pub fn new(engine: DockEngine) -> Self {
        Self {
            engine,
            manifest_mu: Arc::new(Mutex::new(())),
            cancels: Arc::new(Mutex::new(HashMap::new())),
        }
    }

    pub fn engine(&self) -> &DockEngine {
        &self.engine
    }

    /// Starts a batch asynchronously, persisting `<stateDir>/batches/<batch_id>.json`.
    /// Enforces `max_concurrent` clamped to `1..=15` and `on_full` overflow policy.
    pub async fn start_batch(&self, spec: BatchSpec) -> Result<BatchManifest> {
        if spec.tasks.is_empty() {
            bail!("batch spec must contain at least one task");
        }
        self.engine.ensure_state_dirs()?;

        let uses_desktop = spec
            .tasks
            .iter()
            .any(|t| !is_non_desktop_backend(&t.backend));
        if uses_desktop {
            let offload = self.engine.check_offload_gate("gemini-app", false);
            if let Some(blocked) = offload.into_blocked_error() {
                return Err(anyhow::Error::new(blocked));
            }
        }

        let max_concurrent = clamp_max_concurrent(spec.max_concurrent, DEFAULT_BATCH_MAX_CONCURRENT);
        let on_full_override = if spec.on_full.trim().is_empty() {
            None
        } else {
            Some(spec.on_full.as_str())
        };
        let overflow_policy = effective_overflow_policy(self.engine.config(), on_full_override);

        let (slots_running, slots_max, slots_avail) = self.engine.slot_capacity();
        let mut records: Vec<BatchTaskRecord> = spec
            .tasks
            .iter()
            .enumerate()
            .map(|(i, item)| BatchTaskRecord {
                task_id: format!("pending-{:02}", i + 1),
                dir: item.dir.clone(),
                name: batch_task_label(i, item),
                topic: item.topic.clone(),
                report_path: item.report_path.clone(),
                status: "pending".into(),
                ..Default::default()
            })
            .collect();

        let mut to_run: Vec<BatchTaskSpec> = spec.tasks.clone();
        let mut effective_conc = max_concurrent;
        let mut fallback_action = String::new();
        let mut fallback_reason = String::new();
        let mut overflow_tasks = Vec::new();
        let mut overflow_notice = String::new();

        if uses_desktop && overflow_policy == OVERFLOW_POLICY_FALLBACK {
            if slots_avail == 0 {
                for (i, item) in spec.tasks.iter().enumerate() {
                    overflow_tasks.push(batch_task_label(i, item));
                }
                overflow_notice = format!(
                    "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（{slots_running}/{slots_max}），全部 {} 个批处理任务已转原生接管（{}）。请立即使用原生 /swarm 或 invoke_subagent 并行承接。",
                    spec.tasks.len(),
                    overflow_tasks.join(", ")
                );
                return Err(anyhow::Error::new(DispatchBlockedError {
                    exit_code: EXIT_SLOTS_FULL,
                    fallback_action: "native_swarm".into(),
                    fallback_reason: "slots_full".into(),
                    slots_running,
                    slots_max,
                    slots_available: 0,
                    overflow_items: overflow_tasks,
                    message: overflow_notice,
                }));
            }
            if slots_avail < spec.tasks.len() {
                to_run = spec.tasks[..slots_avail].to_vec();
                effective_conc = effective_conc.min(slots_avail);
                for (i, item) in spec.tasks.iter().enumerate().skip(slots_avail) {
                    overflow_tasks.push(batch_task_label(i, item));
                }
                fallback_action = "native_swarm".into();
                fallback_reason = "slots_full".into();
                overflow_notice = format!(
                    "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 当前剩余 {slots_avail} 个槽位（{slots_running}/{slots_max}），前 {slots_avail} 个任务已投入 Gemini.app，超出任务（{}）已立即溢出。请立即使用原生 /swarm 或 invoke_subagent 并行接管上述溢出任务。",
                    overflow_tasks.join(", ")
                );
                for rec in records.iter_mut().skip(slots_avail) {
                    rec.status = "overflow".into();
                    rec.error = overflow_notice.clone();
                }
            }
        }

        let batch_id = self.unique_batch_id(&spec.batch_id)?;
        let manifest = BatchManifest {
            batch_id: batch_id.clone(),
            out_dir: spec.out_dir.trim().to_string(),
            created_at: now_local_iso(),
            max_concurrent,
            tasks: records,
            fallback_action,
            fallback_reason,
            overflow_tasks,
            overflow_notice,
            slots_running,
            slots_max,
            slots_available: slots_avail,
        };
        self.write_manifest(&manifest).await?;

        let (cancel_tx, cancel_rx) = tokio::sync::watch::channel(false);
        self.cancels.lock().await.insert(batch_id.clone(), cancel_tx);

        let runner = self.clone();
        let manifest_bg = manifest.clone();
        tokio::spawn(async move {
            runner
                .execute_batch_tasks(manifest_bg, to_run, effective_conc, cancel_rx)
                .await;
        });

        Ok(manifest)
    }

    async fn execute_batch_tasks(
        &self,
        manifest: BatchManifest,
        tasks: Vec<BatchTaskSpec>,
        max_concurrent: usize,
        cancel_rx: tokio::sync::watch::Receiver<bool>,
    ) {
        let sem = Arc::new(Semaphore::new(max_concurrent.max(1)));
        let mut handles = Vec::with_capacity(tasks.len());

        for (idx, item) in tasks.into_iter().enumerate() {
            let sem_c = Arc::clone(&sem);
            let runner = self.clone();
            let batch_id = manifest.batch_id.clone();
            let rx = cancel_rx.clone();

            handles.push(tokio::spawn(async move {
                let Ok(_permit) = sem_c.acquire_owned().await else {
                    return;
                };
                if *rx.borrow() {
                    runner
                        .update_record(
                            &batch_id,
                            idx,
                            BatchTaskRecord {
                                status: "cancelled".into(),
                                error: "batch cancelled".into(),
                                ..Default::default()
                            },
                        )
                        .await;
                    return;
                }

                let opts = RunOptions {
                    dir: item.dir.clone(),
                    brief_path: item.brief.clone(),
                    brief_text: item.brief_text.clone(),
                    conv_id: item.conv_id.clone(),
                    conv_title: item.conv_title.clone(),
                    quality_gate: item.quality_gate,
                    timeout_min: item.timeout,
                    poll_sec: item.poll,
                    managed_by_hub: true,
                    batch_id: batch_id.clone(),
                    backend: item.backend.clone(),
                    profile: item.profile.clone(),
                    mode: item.mode.clone(),
                    model: item.model.clone(),
                    tool: item.tool.clone(),
                    notebook: item.notebook.clone(),
                    gem: item.gem.clone(),
                    attachments: item.attachments.clone(),
                    requested_tier: item.requested_tier.clone(),
                    ..Default::default()
                };

                let res = runner.engine.run(opts).await;
                runner
                    .update_record(
                        &batch_id,
                        idx,
                        BatchTaskRecord {
                            task_id: res.task_id,
                            dir: item.dir,
                            result_path: res.result_path,
                            state_file: res.state_file,
                            status: res.status,
                            error: res.error,
                            ..Default::default()
                        },
                    )
                    .await;
            }));
        }

        for h in handles {
            let _ = h.await;
        }
        self.cancels.lock().await.remove(&manifest.batch_id);
    }

    async fn update_record(&self, batch_id: &str, idx: usize, patch: BatchTaskRecord) {
        let _guard = self.manifest_mu.lock().await;
        let Ok(mut manifest) = read_batch_manifest(&self.engine.batches_dir(), batch_id) else {
            return;
        };
        if idx >= manifest.tasks.len() {
            return;
        }
        let rec = &mut manifest.tasks[idx];
        if !patch.task_id.is_empty() {
            rec.task_id = patch.task_id;
        }
        if !patch.dir.is_empty() {
            rec.dir = patch.dir;
        }
        if !patch.result_path.is_empty() {
            rec.result_path = patch.result_path;
        }
        if !patch.state_file.is_empty() {
            rec.state_file = patch.state_file;
        }
        if !patch.status.is_empty() {
            rec.status = patch.status;
        }
        if !patch.error.is_empty() {
            rec.error = patch.error;
        }
        let _ = write_batch_manifest_unlocked(&self.engine.batches_dir(), &manifest);
    }

    /// Reads the live status of a batch without blocking.
    pub fn read_batch(&self, batch_id: &str) -> Result<BatchStatus> {
        let id = batch_id.trim();
        validate_safe_id("batch", id)?;
        let manifest = read_batch_manifest(&self.engine.batches_dir(), id)?;
        let all_tasks: HashMap<String, crate::types::TaskRecord> = self
            .engine
            .list_all_tasks()
            .into_iter()
            .map(|t| (t.task_id.clone(), t))
            .collect();
        Ok(build_batch_status(&manifest, &all_tasks))
    }

    /// Blocks until every task in `batch_id` reaches a terminal status or `timeout` expires.
    pub async fn watch_batch(&self, batch_id: &str, timeout: Duration) -> Result<BatchStatus> {
        let id = batch_id.trim();
        validate_safe_id("batch", id)?;
        let deadline = Instant::now() + timeout;
        loop {
            let status = self.read_batch(id)?;
            if status.status != "running" {
                return Ok(status);
            }
            if Instant::now() >= deadline {
                bail!("watch batch {id} timed out after {:.0}s", timeout.as_secs_f64());
            }
            tokio::time::sleep(Duration::from_millis(250)).await;
        }
    }

    /// Cancels a running batch and stops all its non-terminal tasks.
    pub async fn cancel_batch(&self, batch_id: &str) -> Result<BatchStatus> {
        let id = batch_id.trim();
        validate_safe_id("batch", id)?;
        if let Some(tx) = self.cancels.lock().await.remove(id) {
            let _ = tx.send(true);
        }
        let manifest = read_batch_manifest(&self.engine.batches_dir(), id)?;
        for rec in &manifest.tasks {
            if !rec.task_id.is_empty() && !rec.task_id.starts_with("pending-") {
                let _ = self.engine.cancel_task(&rec.task_id).await;
            }
        }
        self.read_batch(id)
    }

    /// Lists recent batches, newest first.
    pub fn list_batches(&self, limit: usize) -> Vec<BatchStatus> {
        let cap = if limit == 0 || limit > BATCH_MANIFEST_LIST_LIMIT {
            BATCH_MANIFEST_LIST_LIMIT
        } else {
            limit
        };
        let Ok(entries) = fs::read_dir(self.engine.batches_dir()) else {
            return Vec::new();
        };
        let mut ids: Vec<String> = entries
            .filter_map(|e| e.ok())
            .filter_map(|e| {
                let name = e.file_name().to_string_lossy().into_owned();
                if !name.starts_with('.') && name.ends_with(".json") {
                    let id = name.trim_end_matches(".json").to_string();
                    if validate_safe_id("batch", &id).is_ok() {
                        return Some(id);
                    }
                }
                None
            })
            .collect();
        ids.sort();
        ids.reverse();
        ids.truncate(cap);

        let all_tasks: HashMap<String, crate::types::TaskRecord> = self
            .engine
            .list_all_tasks()
            .into_iter()
            .map(|t| (t.task_id.clone(), t))
            .collect();

        ids.into_iter()
            .filter_map(|id| {
                read_batch_manifest(&self.engine.batches_dir(), &id)
                    .ok()
                    .map(|m| build_batch_status(&m, &all_tasks))
            })
            .collect()
    }

    fn unique_batch_id(&self, requested: &str) -> Result<String> {
        let base = if requested.trim().is_empty() {
            format!("batch-{}", chrono::Local::now().format("%Y%m%d-%H%M%S"))
        } else {
            let trimmed = requested.trim();
            validate_safe_id("batch", trimmed)?;
            trimmed.to_string()
        };
        let dir = self.engine.batches_dir();
        fs::create_dir_all(&dir)?;
        let mut candidate = base.clone();
        for i in 1..1000 {
            let p = resolve_contained_path(&dir, &[&format!("{candidate}.json")])?;
            if !p.exists() {
                return Ok(candidate);
            }
            candidate = format!("{base}-{i:02}");
        }
        bail!("unable to generate unique batch id")
    }

    async fn write_manifest(&self, manifest: &BatchManifest) -> Result<()> {
        let _guard = self.manifest_mu.lock().await;
        write_batch_manifest_unlocked(&self.engine.batches_dir(), manifest)
    }
}

fn batch_task_label(idx: usize, item: &BatchTaskSpec) -> String {
    if !item.name.trim().is_empty() {
        return item.name.trim().to_string();
    }
    if !item.id.trim().is_empty() {
        return item.id.trim().to_string();
    }
    format!("task-{:02}", idx + 1)
}

fn write_batch_manifest_unlocked(dir: &Path, manifest: &BatchManifest) -> Result<()> {
    validate_safe_id("batch", &manifest.batch_id)?;
    fs::create_dir_all(dir)?;
    let path = resolve_contained_path(dir, &[&format!("{}.json", manifest.batch_id)])?;
    let mut bytes = serde_json::to_vec_pretty(manifest)?;
    bytes.push(b'\n');
    write_bytes_atomic(&path, &bytes, 0o600)
}

pub fn read_batch_manifest(dir: &Path, batch_id: &str) -> Result<BatchManifest> {
    let id = batch_id.trim();
    validate_safe_id("batch", id)?;
    let path = resolve_contained_path(dir, &[&format!("{id}.json")])?;
    let raw = fs::read_to_string(&path)?;
    let mut manifest: BatchManifest = serde_json::from_str(&raw)?;
    if manifest.batch_id.is_empty() {
        manifest.batch_id = id.to_string();
    }
    Ok(manifest)
}

fn build_batch_status(
    manifest: &BatchManifest,
    tasks_by_id: &HashMap<String, crate::types::TaskRecord>,
) -> BatchStatus {
    let mut status = BatchStatus {
        batch_id: manifest.batch_id.clone(),
        created_at: manifest.created_at.clone(),
        total: manifest.tasks.len(),
        tasks: Vec::with_capacity(manifest.tasks.len()),
        ..Default::default()
    };
    let now_ts = now_unix_f64();

    for rec in &manifest.tasks {
        let mut item = BatchTaskStatus {
            task_id: rec.task_id.clone(),
            dir: rec.dir.clone(),
            status: if rec.status.is_empty() {
                "pending".into()
            } else {
                rec.status.clone()
            },
            result_path: rec.result_path.clone(),
            error: rec.error.clone(),
            pid: rec.pid,
            ..Default::default()
        };
        if let Some(st) = tasks_by_id.get(&rec.task_id) {
            item.status = st.status.clone();
            item.app_state = st.app_state.clone();
            if !st.dir.is_empty() {
                item.dir = st.dir.clone();
            }
            item.conv_id = st.conv_id.clone();
            item.result_path = st.result_path.clone();
            item.error = st.error.clone();
            item.pid = st.pid;
            item.elapsed_sec = st
                .elapsed_sec
                .unwrap_or_else(|| if st.started_ts > 0.0 { (now_ts - st.started_ts).max(0.0) } else { 0.0 });
        }
        if item.status == "done" {
            status.done += 1;
        } else if is_terminal_task_status(&item.status) {
            status.failed += 1;
        } else {
            status.active += 1;
        }
        status.tasks.push(item);
    }

    status.status = if status.active > 0 {
        "running".into()
    } else if status.failed == 0 {
        "done".into()
    } else if status.done > 0 {
        "partial".into()
    } else {
        "failed".into()
    };
    status
}
