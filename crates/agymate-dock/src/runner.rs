//! Desktop task dispatch & monitoring loop (`.gemini-task/<id>/result.md` trailing `DONE`,
//! `.steer` mid-flight consumption, quality gate, auto-extend, chat, and media modes).

use crate::engine::DockEngine;
use crate::fair_lock::{LockPriority, acquire_fair_lock_async};
use crate::helper::run_helper_json;
use crate::ledger::append_conv_ledger;
use crate::pool::{
    acquire_pool_lease, load_pool, prune_idle_pool_entries, reap_dead_pool_leases,
    release_pool_lease, save_pool, select_reusable_conv,
};
use crate::types::{
    ChatOptions, DEFAULT_POLL_SEC, DEFAULT_TIMEOUT_MIN, EXIT_BAD_ARGS, EXIT_HELPER_ERROR,
    EXIT_OK, EXIT_SEND_FAILED, EXIT_SLOTS_FULL, EXIT_TIMEOUT, EXTEND_ACTIVE_WINDOW_SEC,
    EXTEND_STEP_SEC, LedgerEntry, MAX_CONV_TITLE_CHARS, MAX_QUALITY_FOLLOWUPS,
    MAX_TIMEOUT_MULTIPLIER, MediaOptions, RunOptions, RunResult, TaskArtifacts, TaskRecord,
    canonical_path, is_task_limit_reached_error, is_valid_sidebar_conv_id, now_local_iso,
    now_unix_f64, round2, truncate_chars,
};
use agymate_core::paths::write_bytes_atomic;
use anyhow::Result;
use std::fs;
use std::path::Path;
use std::time::{Duration, Instant, SystemTime};
use uuid::Uuid;

/// Generates a short unique task ID (`YYYYMMDD-HHMMSS-<4hex>`).
pub fn generate_task_id() -> String {
    let ts = chrono::Local::now().format("%Y%m%d-%H%M%S");
    let short = &Uuid::new_v4().simple().to_string()[..6];
    format!("{ts}-{short}")
}

/// Atomically persists a `TaskRecord` to disk.
pub fn write_task_record(path: &Path, rec: &TaskRecord) -> Result<()> {
    let mut bytes = serde_json::to_vec_pretty(rec)?;
    bytes.push(b'\n');
    write_bytes_atomic(path, &bytes, 0o600)
}

/// Reads a `TaskRecord` from disk.
pub fn read_task_record(path: &Path) -> Result<TaskRecord> {
    let raw = fs::read_to_string(path)?;
    Ok(serde_json::from_str(&raw)?)
}

/// Returns `true` when `result_path` exists and its last non-empty line is exactly `DONE`.
pub fn check_result_done(result_path: &Path) -> bool {
    let Ok(raw) = fs::read_to_string(result_path) else {
        return false;
    };
    raw.lines()
        .rev()
        .map(str::trim)
        .find(|l| !l.is_empty())
        .map(|last| last == "DONE")
        .unwrap_or(false)
}

/// Ensures `result_path` exists and ends with a standalone `DONE` line.
pub fn ensure_result_file_with_done(result_path: &Path, fallback_text: &str) -> Result<String> {
    if check_result_done(result_path) {
        return Ok(fs::read_to_string(result_path)?);
    }
    let mut body = fallback_text.trim().to_string();
    if body.is_empty()
        && let Ok(existing) = fs::read_to_string(result_path)
            && !existing.trim().is_empty() {
                body = existing.trim().to_string();
            }
    if body.is_empty() {
        anyhow::bail!(
            "result content is empty and {} does not exist",
            result_path.display()
        );
    }
    let formatted = format!("{}\n\nDONE\n", body.trim_end_matches(['\r', '\n']));
    if let Some(parent) = result_path.parent() {
        fs::create_dir_all(parent)?;
    }
    write_bytes_atomic(result_path, formatted.as_bytes(), 0o600)?;
    Ok(formatted)
}

/// Evaluates whether a result report passes the optional five-section quality gate.
/// Returns a list of missing section diagnostics (empty = passed).
pub fn evaluate_quality_gate(result_text: &str) -> Vec<String> {
    let trimmed = result_text.trim();
    let mut issues = Vec::new();
    if trimmed.chars().count() < 80 {
        issues.push("报告过短（少于 80 字符），缺少足够交付细节".to_string());
    }
    let low = trimmed.to_ascii_lowercase();
    let has_summary = trimmed.contains("结论")
        || trimmed.contains("摘要")
        || low.contains("summary")
        || low.contains("overview");
    let has_changes = trimmed.contains("改动")
        || trimmed.contains("修改")
        || trimmed.contains("变更")
        || low.contains("changes")
        || low.contains("files");
    let has_verify = trimmed.contains("验证")
        || trimmed.contains("测试")
        || low.contains("test")
        || low.contains("verif");
    if !has_summary {
        issues.push("缺少结论/摘要段落".to_string());
    }
    if !has_changes {
        issues.push("缺少改动/文件清单段落".to_string());
    }
    if !has_verify {
        issues.push("缺少验证/测试结果段落".to_string());
    }
    issues
}

/// Checks and atomically consumes a mid-flight `.steer` file if present and non-empty.
pub fn consume_steer_file(steer_path: &Path) -> Option<String> {
    let raw = fs::read_to_string(steer_path).ok()?;
    let trimmed = raw.trim().to_string();
    let _ = fs::remove_file(steer_path);
    if trimmed.is_empty() {
        None
    } else {
        Some(trimmed)
    }
}

/// Runs a desktop Gemini.app Task-mode execution with gate checks, fair-lock dispatch,
/// pool lease lifecycle, `.steer` consumption, quality gate, and auto-extend.
pub async fn run_desktop_task(engine: &DockEngine, opts: RunOptions) -> RunResult {
    // 1. Lock-free offload gate
    let offload_dec = engine.check_offload_gate(&opts.backend, opts.force_offload);
    if !offload_dec.allowed {
        return RunResult {
            exit_code: offload_dec.exit_code,
            status: "fallback".into(),
            app_state: "failed".into(),
            error: offload_dec.message,
            fallback_action: offload_dec.fallback_action,
            fallback_reason: offload_dec.fallback_reason,
            ..Default::default()
        };
    }

    // 2. Lock-free 15-slot concurrency cap gate
    let on_full = if opts.on_full.trim().is_empty() {
        None
    } else {
        Some(opts.on_full.as_str())
    };
    let slot_dec = engine.check_slot_gate(on_full);
    if !slot_dec.allowed {
        return RunResult {
            exit_code: slot_dec.exit_code,
            status: "overflow".into(),
            app_state: "failed".into(),
            error: slot_dec.message,
            fallback_action: slot_dec.fallback_action,
            fallback_reason: slot_dec.fallback_reason,
            ..Default::default()
        };
    }

    let project_dir = canonical_path(&opts.dir);
    if !project_dir.is_dir() {
        return RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("目标目录不存在：{}", opts.dir),
            ..Default::default()
        };
    }

    let brief_text = if !opts.brief_text.trim().is_empty() {
        opts.brief_text.clone()
    } else if !opts.brief_path.trim().is_empty() {
        match fs::read_to_string(canonical_path(&opts.brief_path)) {
            Ok(s) => s,
            Err(e) => {
                return RunResult {
                    exit_code: EXIT_BAD_ARGS,
                    status: "failed".into(),
                    app_state: "failed".into(),
                    error: format!("读取任务书失败：{e}"),
                    ..Default::default()
                };
            }
        }
    } else {
        return RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: "必须提供 brief_text 或 brief_path".into(),
            ..Default::default()
        };
    };

    if let Err(e) = engine.ensure_state_dirs() {
        return RunResult {
            exit_code: EXIT_HELPER_ERROR,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("初始化状态目录失败：{e}"),
            ..Default::default()
        };
    }

    let task_id = generate_task_id();
    let task_dir = project_dir.join(".gemini-task").join(&task_id);
    if let Err(e) = fs::create_dir_all(&task_dir) {
        return RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("创建任务目录失败：{e}"),
            ..Default::default()
        };
    }

    let brief_dst = task_dir.join("brief.md");
    let result_path = task_dir.join("result.md");
    let steer_path = task_dir.join(".steer");
    if let Err(e) = write_bytes_atomic(&brief_dst, brief_text.as_bytes(), 0o600) {
        return RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("写入任务书副本失败：{e}"),
            ..Default::default()
        };
    }

    let timeout_min = if opts.timeout_min > 0.0 {
        opts.timeout_min
    } else if engine.config().default_timeout_min > 0.0 {
        engine.config().default_timeout_min
    } else {
        DEFAULT_TIMEOUT_MIN
    };
    let poll_sec = if opts.poll_sec >= 0.1 {
        opts.poll_sec
    } else {
        DEFAULT_POLL_SEC
    };

    let started = Instant::now();
    let started_ts = now_unix_f64();
    let started_iso = now_local_iso();
    let pid = std::process::id() as i32;
    let state_file = engine.tasks_dir().join(format!("{task_id}-{pid}.json"));
    let artifacts = TaskArtifacts {
        task_dir: task_dir.to_string_lossy().into_owned(),
        brief_path: brief_dst.to_string_lossy().into_owned(),
        result_path: result_path.to_string_lossy().into_owned(),
        steer_path: steer_path.to_string_lossy().into_owned(),
        downloaded_files: Vec::new(),
    };

    let mut rec = TaskRecord {
        line: opts.line.trim().to_string(),
        app_tag: opts.app_tag.trim().to_string(),
        conv_title: truncate_chars(&opts.conv_title, MAX_CONV_TITLE_CHARS),
        task_id: task_id.clone(),
        batch_id: opts.batch_id.clone(),
        profile: opts.profile.clone(),
        mode: if opts.mode.trim().is_empty() {
            "task".into()
        } else {
            opts.mode.clone()
        },
        tool: opts.tool.clone(),
        notebook: opts.notebook.clone(),
        gem: opts.gem.clone(),
        model: opts.model.clone(),
        attachments: opts.attachments.clone(),
        requested_tier: opts.requested_tier.clone(),
        pid,
        status: "queued".into(),
        app_state: "queued".into(),
        dir: project_dir.to_string_lossy().into_owned(),
        project_dir: project_dir.to_string_lossy().into_owned(),
        mount_dir: project_dir.to_string_lossy().into_owned(),
        brief_src: opts.brief_path.clone(),
        brief_copy: brief_dst.to_string_lossy().into_owned(),
        result_path: result_path.to_string_lossy().into_owned(),
        timeout_min,
        started_at: started_iso.clone(),
        started_ts,
        queued_at: started_ts,
        deadline_ts: started_ts + timeout_min * 60.0,
        steer_file: steer_path.to_string_lossy().into_owned(),
        managed_by_hub: opts.managed_by_hub,
        state_file: state_file.to_string_lossy().into_owned(),
        ..Default::default()
    };
    let _ = write_task_record(&state_file, &rec);

    // 3. Acquire high-priority fair lock to dispatch via helper
    let dispatch_t0 = Instant::now();
    let lease_opt = acquire_fair_lock_async(
        engine.state_dir().to_path_buf(),
        if opts.conv_id.is_empty() {
            "dispatch".into()
        } else {
            "followup-dispatch".into()
        },
        LockPriority::High,
        Some(Duration::from_secs(480)),
    )
    .await;

    let mut lease = match lease_opt {
        Ok(Some(l)) => l,
        Ok(None) => {
            return finalize_desktop(
                engine,
                &mut rec,
                &state_file,
                &artifacts,
                started,
                EXIT_TIMEOUT,
                "timeout",
                "failed",
                String::new(),
                "等待派发锁超时".into(),
            );
        }
        Err(e) => {
            return finalize_desktop(
                engine,
                &mut rec,
                &state_file,
                &artifacts,
                started,
                EXIT_HELPER_ERROR,
                "failed",
                "failed",
                String::new(),
                format!("获取派发锁失败：{e}"),
            );
        }
    };

    rec.status = "dispatching".into();
    rec.queue_seconds = round2(lease.wait_sec());
    let _ = write_task_record(&state_file, &rec);

    let prompt = build_task_prompt(&project_dir, &brief_dst, &result_path, &brief_text);
    rec.prompt = prompt.clone();

    let mut pool = load_pool(engine.state_dir());
    reap_dead_pool_leases(&mut pool);
    let reuse_cid = if is_valid_sidebar_conv_id(&opts.conv_id) {
        Some(opts.conv_id.clone())
    } else {
        select_reusable_conv(&pool, &project_dir.to_string_lossy(), now_unix_f64())
    };

    let mut helper_args = if let Some(ref cid) = reuse_cid {
        vec![
            "followup-dispatch".to_string(),
            "--conv-id".to_string(),
            cid.clone(),
            "--dir".to_string(),
            project_dir.to_string_lossy().into_owned(),
            "--prompt".to_string(),
            prompt,
        ]
    } else {
        vec![
            "dispatch".to_string(),
            "--dir".to_string(),
            project_dir.to_string_lossy().into_owned(),
            "--prompt".to_string(),
            prompt,
        ]
    };
    if !opts.model.trim().is_empty() {
        helper_args.push("--model".to_string());
        helper_args.push(opts.model.trim().to_string());
    }
    if !rec.conv_title.is_empty() {
        helper_args.push("--title".to_string());
        helper_args.push(rec.conv_title.clone());
    }

    let (code, resp) =
        run_helper_json(engine.helper_override(), &helper_args, Duration::from_secs(150)).await;
    rec.dispatch_seconds = round2(dispatch_t0.elapsed().as_secs_f64());

    if code != EXIT_OK || !resp.ok {
        lease.release();
        let err_msg = if !resp.error.is_empty() {
            resp.error.clone()
        } else if !resp.message.is_empty() {
            resp.message.clone()
        } else {
            format!("helper dispatch failed (exit {code})")
        };
        let exit_code = if is_task_limit_reached_error(&resp, &err_msg) {
            EXIT_SLOTS_FULL
        } else if code != 0 {
            code
        } else {
            EXIT_SEND_FAILED
        };
        return finalize_desktop(
            engine,
            &mut rec,
            &state_file,
            &artifacts,
            started,
            exit_code,
            "failed",
            "failed",
            String::new(),
            err_msg,
        );
    }

    let conv_id = if !resp.conv_id.trim().is_empty() {
        resp.conv_id.trim().to_string()
    } else {
        reuse_cid.unwrap_or_default()
    };
    let mount_dir = if !resp.mount_dir.trim().is_empty() {
        resp.mount_dir.trim().to_string()
    } else {
        project_dir.to_string_lossy().into_owned()
    };

    rec.conv_id = conv_id.clone();
    rec.mount_dir = mount_dir.clone();
    rec.folder_mode = resp.folder_mode.clone();
    rec.dispatch_mode = resp.dispatch_mode.clone();
    rec.model_tier = resp.model_tier.clone();
    rec.status = "running".into();
    rec.app_state = "working".into();
    rec.dispatched_at = now_unix_f64();
    rec.deadline_ts = rec.dispatched_at + timeout_min * 60.0;

    if is_valid_sidebar_conv_id(&conv_id) {
        acquire_pool_lease(
            &mut pool,
            &conv_id,
            &mount_dir,
            &task_id,
            pid,
            &rec.conv_title,
            &rec.app_tag,
        );
        let _ = save_pool(engine.state_dir(), &pool);
        let _ = append_conv_ledger(
            engine.state_dir(),
            &LedgerEntry {
                conv_id: conv_id.clone(),
                task_id: task_id.clone(),
                dir: rec.dir.clone(),
                mode: rec.mode.clone(),
                model: if !rec.model.is_empty() {
                    rec.model.clone()
                } else {
                    rec.model_tier.clone()
                },
                status: "running".into(),
                owned_by_geminidock: Some(true),
                created_at: started_iso.clone(),
                finished_at: String::new(),
            },
        );
    }
    lease.release();
    let _ = write_task_record(&state_file, &rec);

    // 4. Monitor loop: poll result.md for trailing DONE, consume .steer, quality gate, auto-extend
    let max_deadline_ts = rec.dispatched_at + (timeout_min * 60.0) * MAX_TIMEOUT_MULTIPLIER;
    let poll_dur = Duration::from_secs_f64(poll_sec);

    loop {
        // Consume mid-flight steer if queued
        if let Some(steer_msg) = consume_steer_file(&steer_path)
            && is_valid_sidebar_conv_id(&conv_id)
                && let Ok(Some(mut sl)) = acquire_fair_lock_async(
                    engine.state_dir().to_path_buf(),
                    "steer-conv".into(),
                    LockPriority::High,
                    Some(Duration::from_secs(30)),
                )
                .await
                {
                    let steer_args = vec![
                        "steer-conv".to_string(),
                        "--conv-id".to_string(),
                        conv_id.clone(),
                        "--prompt".to_string(),
                        steer_msg,
                    ];
                    let _ = run_helper_json(
                        engine.helper_override(),
                        &steer_args,
                        Duration::from_secs(30),
                    )
                    .await;
                    sl.release();
                    rec.steered += 1;
                    let _ = write_task_record(&state_file, &rec);
                }

        // Check result.md completion
        if check_result_done(&result_path) {
            let text = fs::read_to_string(&result_path).unwrap_or_default();
            if opts.quality_gate && rec.quality_followups < MAX_QUALITY_FOLLOWUPS {
                let issues = evaluate_quality_gate(&text);
                if !issues.is_empty() && is_valid_sidebar_conv_id(&conv_id) {
                    rec.quality_followups += 1;
                    rec.quality_issues = issues.clone();
                    let _ = write_task_record(&state_file, &rec);
                    let q_prompt = format!(
                        "请补充完善 {}，解决以下质量检查项后在末行重新写入 DONE：\n- {}",
                        result_path.display(),
                        issues.join("\n- ")
                    );
                    let _ = fs::remove_file(&result_path);
                    if let Ok(Some(mut ql)) = acquire_fair_lock_async(
                        engine.state_dir().to_path_buf(),
                        "steer-conv".into(),
                        LockPriority::High,
                        Some(Duration::from_secs(30)),
                    )
                    .await
                    {
                        let args = vec![
                            "steer-conv".to_string(),
                            "--conv-id".to_string(),
                            conv_id.clone(),
                            "--prompt".to_string(),
                            q_prompt,
                        ];
                        let _ = run_helper_json(
                            engine.helper_override(),
                            &args,
                            Duration::from_secs(30),
                        )
                        .await;
                        ql.release();
                    }
                    tokio::time::sleep(poll_dur).await;
                    continue;
                }
            }

            release_desktop_conv(engine, &conv_id, true, "done");
            return finalize_desktop(
                engine,
                &mut rec,
                &state_file,
                &artifacts,
                started,
                EXIT_OK,
                "done",
                "done",
                text,
                String::new(),
            );
        }

        // Auto-extend deadline if result.md or task_dir was modified recently
        let now = now_unix_f64();
        if now >= rec.deadline_ts {
            let recently_active = file_modified_within(&result_path, EXTEND_ACTIVE_WINDOW_SEC)
                || file_modified_within(&task_dir, EXTEND_ACTIVE_WINDOW_SEC);
            if recently_active && rec.deadline_ts < max_deadline_ts {
                rec.deadline_ts = (rec.deadline_ts + EXTEND_STEP_SEC).min(max_deadline_ts);
                rec.extended += 1;
                let _ = write_task_record(&state_file, &rec);
            } else {
                release_desktop_conv(engine, &conv_id, false, "timeout");
                return finalize_desktop(
                    engine,
                    &mut rec,
                    &state_file,
                    &artifacts,
                    started,
                    EXIT_TIMEOUT,
                    "timeout",
                    "failed",
                    fs::read_to_string(&result_path).unwrap_or_default(),
                    format!("任务超时（{timeout_min:.1} 分钟）"),
                );
            }
        }

        tokio::time::sleep(poll_dur).await;
    }
}

/// Runs a lightweight chat prompt via helper `dispatch-chat`.
pub async fn run_chat_task(engine: &DockEngine, opts: ChatOptions) -> RunResult {
    let offload = engine.check_offload_gate("gemini-app", false);
    if !offload.allowed {
        return RunResult {
            exit_code: offload.exit_code,
            status: "fallback".into(),
            error: offload.message,
            fallback_action: offload.fallback_action,
            fallback_reason: offload.fallback_reason,
            ..Default::default()
        };
    }
    let started = Instant::now();
    let mut args = vec!["dispatch-chat".to_string(), "--prompt".to_string(), opts.prompt];
    if !opts.dir.trim().is_empty() {
        args.push("--dir".to_string());
        args.push(opts.dir);
    }
    if !opts.model.trim().is_empty() {
        args.push("--model".to_string());
        args.push(opts.model);
    }
    if !opts.tool.trim().is_empty() {
        args.push("--tool".to_string());
        args.push(opts.tool);
    }
    let timeout = Duration::from_secs_f64(
        if opts.timeout_min > 0.0 {
            opts.timeout_min
        } else {
            DEFAULT_TIMEOUT_MIN
        } * 60.0,
    );
    let (code, resp) = run_helper_json(engine.helper_override(), &args, timeout).await;
    RunResult {
        exit_code: if resp.ok { EXIT_OK } else { code },
        conv_id: resp.conv_id,
        status: if resp.ok { "done".into() } else { "failed".into() },
        app_state: if resp.ok { "done".into() } else { "failed".into() },
        result_text: resp.reply_text,
        elapsed_sec: round2(started.elapsed().as_secs_f64()),
        error: resp.error,
        ..Default::default()
    }
}

/// Runs a media generation prompt via helper `dispatch-media`.
pub async fn run_media_task(engine: &DockEngine, opts: MediaOptions) -> RunResult {
    let offload = engine.check_offload_gate("gemini-app", false);
    if !offload.allowed {
        return RunResult {
            exit_code: offload.exit_code,
            status: "fallback".into(),
            error: offload.message,
            fallback_action: offload.fallback_action,
            fallback_reason: offload.fallback_reason,
            ..Default::default()
        };
    }
    let started = Instant::now();
    let mut args = vec![
        "dispatch-media".to_string(),
        "--kind".to_string(),
        if opts.kind.trim().is_empty() {
            "image".into()
        } else {
            opts.kind
        },
        "--prompt".to_string(),
        opts.prompt,
    ];
    if !opts.out_dir.trim().is_empty() {
        args.push("--out-dir".to_string());
        args.push(opts.out_dir);
    }
    if !opts.model.trim().is_empty() {
        args.push("--model".to_string());
        args.push(opts.model);
    }
    let timeout = Duration::from_secs_f64(
        if opts.timeout_min > 0.0 {
            opts.timeout_min
        } else {
            DEFAULT_TIMEOUT_MIN
        } * 60.0,
    );
    let (code, resp) = run_helper_json(engine.helper_override(), &args, timeout).await;
    RunResult {
        exit_code: if resp.ok { EXIT_OK } else { code },
        conv_id: resp.conv_id,
        status: if resp.ok { "done".into() } else { "failed".into() },
        app_state: if resp.ok { "done".into() } else { "failed".into() },
        result_text: resp.reply_text,
        downloaded_files: resp.downloaded_files,
        elapsed_sec: round2(started.elapsed().as_secs_f64()),
        error: resp.error,
        ..Default::default()
    }
}

fn release_desktop_conv(engine: &DockEngine, conv_id: &str, success: bool, outcome: &str) {
    if !is_valid_sidebar_conv_id(conv_id) {
        return;
    }
    let now_ts = now_unix_f64();
    let mut pool = load_pool(engine.state_dir());
    release_pool_lease(&mut pool, conv_id, success, outcome, success, now_ts);
    prune_idle_pool_entries(&mut pool, engine.config().max_idle_per_mount, now_ts);
    let _ = save_pool(engine.state_dir(), &pool);
    let _ = append_conv_ledger(
        engine.state_dir(),
        &LedgerEntry {
            conv_id: conv_id.to_string(),
            status: outcome.to_string(),
            finished_at: now_local_iso(),
            owned_by_geminidock: Some(true),
            ..Default::default()
        },
    );
}

#[allow(clippy::too_many_arguments)]
fn finalize_desktop(
    engine: &DockEngine,
    rec: &mut TaskRecord,
    state_file: &Path,
    artifacts: &TaskArtifacts,
    started: Instant,
    exit_code: i32,
    status: &str,
    app_state: &str,
    result_text: String,
    error: String,
) -> RunResult {
    let elapsed = round2(started.elapsed().as_secs_f64());
    let done_iso = now_local_iso();
    rec.status = status.to_string();
    rec.app_state = app_state.to_string();
    rec.app_checked_at = done_iso.clone();
    rec.finished_at = done_iso;
    rec.elapsed_sec = Some(elapsed);
    rec.generate_seconds = elapsed;
    rec.exit_code = Some(exit_code);
    rec.error = error.clone();
    let _ = write_task_record(state_file, rec);
    engine.record_task_perf(rec);

    RunResult {
        exit_code,
        task_id: rec.task_id.clone(),
        conv_id: rec.conv_id.clone(),
        status: status.to_string(),
        app_state: app_state.to_string(),
        mount_dir: rec.mount_dir.clone(),
        result_path: rec.result_path.clone(),
        result_text,
        elapsed_sec: elapsed,
        error,
        state_file: state_file.to_string_lossy().into_owned(),
        downloaded_files: Vec::new(),
        artifacts: Some(artifacts.clone()),
        fallback_action: String::new(),
        fallback_reason: String::new(),
    }
}

fn build_task_prompt(
    project_dir: &Path,
    brief_dst: &Path,
    result_path: &Path,
    brief_text: &str,
) -> String {
    format!(
        "工作目录：{}\n任务书路径：{}\n结果输出路径：{}\n\n请阅读任务书并在工作目录完成全部改动与验证。\n完成后将完整报告写入 {}，最后一行单独写 DONE。\n\n{}",
        project_dir.display(),
        brief_dst.display(),
        result_path.display(),
        result_path.display(),
        brief_text.trim()
    )
}

fn file_modified_within(path: &Path, window_sec: f64) -> bool {
    let Ok(meta) = fs::metadata(path) else {
        return false;
    };
    let Ok(mtime) = meta.modified() else {
        return false;
    };
    SystemTime::now()
        .duration_since(mtime)
        .map(|d| d.as_secs_f64() <= window_sec)
        .unwrap_or(false)
}
