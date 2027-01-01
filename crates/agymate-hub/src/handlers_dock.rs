//! Dock orchestration, batch management, conversation pool, and GeminiDock fleet/guardian HTTP handlers.

use crate::overview::OverviewDockSummary;
use crate::security::json_error;
use crate::state::HubState;
use agymate_core::paths::host_home_dir;
use agymate_dock::{
    DispatchBlockedError, GCOptions, RunOptions, approve_all, ensure_helper_binary,
    guardian_status_snapshot, install_launch_agent, load_managed_convs, load_pool,
    normalize_offload_mode, normalize_overflow_policy, parse_batch_spec, quit_gemini_app,
    run_helper_json, save_pool, scan_local_skills, set_guardian_mode, uninstall_launch_agent,
};
use axum::Json;
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use serde::Deserialize;
use serde_json::{Value, json};
use std::fs;
use std::sync::Arc;
use std::time::Duration;

#[derive(Debug, Deserialize, Default)]
pub struct DockQuery {
    #[serde(default)]
    pub limit: Option<usize>,
    #[serde(default)]
    pub refresh: Option<String>,
}

/// `GET /api/dock`.
pub async fn get_dock(
    State(state): State<Arc<HubState>>,
    Query(q): Query<DockQuery>,
) -> impl IntoResponse {
    let limit = q.limit.unwrap_or(20).clamp(1, 100);
    let engine = state.dock_engine();
    let snap = tokio::task::spawn_blocking(move || engine.snapshot(limit))
        .await
        .unwrap_or_default();
    Json(snap)
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct DockModeRequest {
    #[serde(default)]
    pub offload_mode: Option<String>,
    #[serde(default)]
    pub slot_overflow_policy: Option<String>,
    #[serde(default)]
    pub max_running: Option<usize>,
    #[serde(default)]
    pub quit_app: bool,
}

/// `POST /api/dock/mode`.
pub async fn post_dock_mode(
    State(state): State<Arc<HubState>>,
    Json(req): Json<DockModeRequest>,
) -> Response {
    let updated_cfg = {
        let mut guard = state.config.write().expect("config write lock");
        let mut candidate = guard.clone();
        if let Some(ref mode) = req.offload_mode {
            let norm = normalize_offload_mode(mode);
            candidate.dock.offload_mode = norm.to_string();
            candidate.dock.enabled = norm != "off";
        }
        if let Some(ref pol) = req.slot_overflow_policy {
            candidate.dock.slot_overflow_policy = normalize_overflow_policy(pol).to_string();
        }
        if let Some(max_r) = req.max_running {
            candidate.dock.max_running = max_r.clamp(1, 15);
        }
        candidate.normalize();
        if let Err(e) = state.save_config(&candidate) {
            return json_error(
                StatusCode::INTERNAL_SERVER_ERROR,
                &format!("failed to save dock mode config: {e}"),
            );
        }
        *guard = candidate.clone();
        candidate
    };

    if req.quit_app {
        let _ = tokio::task::spawn_blocking(quit_gemini_app).await;
    }

    state.refresh_dock_from_config(&updated_cfg);
    let mode_status = state.dock_engine().mode_status();
    let dock_summary: OverviewDockSummary = mode_status.clone().into();
    state.broadcast("dock");
    state.broadcast("config");
    state.broadcast("overview");

    Json(json!({
        "ok": true,
        "modeStatus": mode_status,
        "dock": dock_summary,
    }))
    .into_response()
}

/// `POST /api/dock/dispatch`.
pub async fn post_dock_dispatch(
    State(state): State<Arc<HubState>>,
    Json(mut opts): Json<RunOptions>,
) -> Response {
    if opts.dir.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "dir is required");
    }
    opts.managed_by_hub = true;
    let engine = state.dock_engine();

    let gate = engine.check_offload_gate(&opts.backend, opts.force_offload);
    if let Some(blocked) = gate.into_blocked_error() {
        return (
            StatusCode::CONFLICT,
            Json(json!({ "ok": false, "blocked": blocked, "error": blocked.message })),
        )
            .into_response();
    }

    let on_full = if opts.on_full.trim().is_empty() {
        None
    } else {
        Some(opts.on_full.as_str())
    };
    let slot_gate = engine.check_slot_gate(on_full);
    if let Some(blocked) = slot_gate.into_blocked_error() {
        return (
            StatusCode::TOO_MANY_REQUESTS,
            Json(json!({ "ok": false, "blocked": blocked, "error": blocked.message })),
        )
            .into_response();
    }

    // Spawn execution asynchronously so the HTTP call does not time out on long tasks.
    let state_bg = Arc::clone(&state);
    tokio::spawn(async move {
        let _ = engine.run(opts).await;
        state_bg.broadcast("dock");
    });

    state.broadcast("dock");
    Json(json!({ "ok": true, "dispatched": true })).into_response()
}

/// `GET /api/dock/tasks/{id}`.
pub async fn get_dock_task(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
) -> Response {
    let engine = state.dock_engine();
    match engine.peek_task(&id) {
        Ok((record, result_text)) => Json(json!({
            "ok": true,
            "task": record,
            "resultText": result_text,
        }))
        .into_response(),
        Err(e) => json_error(StatusCode::NOT_FOUND, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct StopTaskBody {
    #[serde(default)]
    pub conv_id: Option<String>,
}

/// `POST /api/dock/tasks/{id}/stop` & `POST /api/dock/tasks/{id}/cancel` & `POST /api/geminidock/tasks/{id}/cancel`.
pub async fn post_dock_task_stop(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<StopTaskBody>>,
) -> Response {
    let conv_id = body.and_then(|Json(v)| v.conv_id);
    let engine = state.dock_engine();
    match engine.stop_task(&id, conv_id.as_deref()).await {
        Ok(stopped) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "taskId": id, "stopped": stopped })).into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
pub struct SteerBody {
    #[serde(default, alias = "text")]
    pub message: String,
}

/// `POST /api/dock/tasks/{id}/steer` & `POST /api/geminidock/tasks/{id}/steer`.
pub async fn post_dock_task_steer(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    Json(req): Json<SteerBody>,
) -> Response {
    let engine = state.dock_engine();
    match engine.steer_task(&id, &req.message).await {
        Ok(path) => {
            state.broadcast("dock");
            Json(json!({
                "ok": true,
                "taskId": id,
                "steerFile": path.to_string_lossy(),
            }))
            .into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

/// `POST /api/dock/batch` & `POST /api/geminidock/batch`.
pub async fn post_dock_batch(
    State(state): State<Arc<HubState>>,
    Json(raw): Json<Value>,
) -> Response {
    let bytes = match serde_json::to_vec(&raw) {
        Ok(b) => b,
        Err(e) => return json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    };
    let spec = match parse_batch_spec(&bytes) {
        Ok(s) => s,
        Err(e) => return json_error(StatusCode::BAD_REQUEST, &format!("invalid batch spec: {e}")),
    };

    let runner = state.batch_runner();
    match runner.start_batch(spec).await {
        Ok(manifest) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "batch": manifest })).into_response()
        }
        Err(e) => {
            if let Some(blocked) = e.downcast_ref::<DispatchBlockedError>() {
                let code = if blocked.exit_code == agymate_dock::EXIT_SLOTS_FULL {
                    StatusCode::TOO_MANY_REQUESTS
                } else {
                    StatusCode::CONFLICT
                };
                return (
                    code,
                    Json(json!({ "ok": false, "blocked": blocked, "error": blocked.message })),
                )
                    .into_response();
            }
            json_error(StatusCode::BAD_REQUEST, &e.to_string())
        }
    }
}

/// `GET /api/dock/batches` & `GET /api/geminidock/batches`.
pub async fn get_dock_batches(
    State(state): State<Arc<HubState>>,
    Query(q): Query<DockQuery>,
) -> impl IntoResponse {
    let limit = q.limit.unwrap_or(20).clamp(1, 50);
    let runner = state.batch_runner();
    let batches = runner.list_batches(limit);
    Json(json!({ "ok": true, "batches": batches }))
}

/// `GET /api/dock/batches/{id}` & `GET /api/geminidock/batches/{id}`.
pub async fn get_dock_batch(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
) -> Response {
    let runner = state.batch_runner();
    match runner.read_batch(&id) {
        Ok(status) => Json(json!({ "ok": true, "batch": status })).into_response(),
        Err(e) => json_error(StatusCode::NOT_FOUND, &e.to_string()),
    }
}

/// `POST /api/dock/batches/{id}/cancel` & `POST /api/geminidock/batches/{id}/cancel`.
pub async fn post_dock_batch_cancel(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
) -> Response {
    let runner = state.batch_runner();
    match runner.cancel_batch(&id).await {
        Ok(status) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "batch": status })).into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
pub struct PoolPrepareBody {
    #[serde(default)]
    pub dir: String,
    #[serde(default)]
    pub count: usize,
}

/// `POST /api/dock/pool/prepare`.
pub async fn post_dock_pool_prepare(
    State(state): State<Arc<HubState>>,
    Json(req): Json<PoolPrepareBody>,
) -> Response {
    if req.dir.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "dir is required");
    }
    let count = req.count.clamp(1, 5);
    let engine = state.dock_engine();
    let args = vec![
        "prepare-pool".to_string(),
        "--dir".to_string(),
        req.dir,
        "--count".to_string(),
        count.to_string(),
    ];
    let (code, resp) = run_helper_json(engine.helper_override(), &args, Duration::from_secs(60)).await;
    state.broadcast("dock");
    Json(json!({ "ok": code == 0 && resp.ok, "code": code, "response": resp })).into_response()
}

/// `POST /api/dock/pool/{cid}/reset`.
pub async fn post_dock_pool_reset(
    State(state): State<Arc<HubState>>,
    AxumPath(cid): AxumPath<String>,
) -> Response {
    let engine = state.dock_engine();
    let mut pool = load_pool(engine.state_dir());
    let Some(entry) = pool.conversations.get_mut(&cid) else {
        return json_error(StatusCode::NOT_FOUND, &format!("pool conversation not found: {cid}"));
    };
    entry.status = "idle".to_string();
    entry.busy_pid = 0;
    entry.task_id.clear();
    entry.reserved_until = 0.0;
    entry.last_done = Some(true);
    entry.last_outcome = "reset".to_string();
    if let Err(e) = save_pool(engine.state_dir(), &pool) {
        return json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string());
    }
    state.broadcast("dock");
    Json(json!({ "ok": true, "convId": cid })).into_response()
}

/// `POST /api/dock/pool/{cid}/remove`.
pub async fn post_dock_pool_remove(
    State(state): State<Arc<HubState>>,
    AxumPath(cid): AxumPath<String>,
) -> Response {
    let engine = state.dock_engine();
    let mut pool = load_pool(engine.state_dir());
    if pool.conversations.remove(&cid).is_none() {
        return json_error(StatusCode::NOT_FOUND, &format!("pool conversation not found: {cid}"));
    }
    if let Err(e) = save_pool(engine.state_dir(), &pool) {
        return json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string());
    }
    state.broadcast("dock");
    Json(json!({ "ok": true, "convId": cid })).into_response()
}

#[derive(Debug, Deserialize, Default)]
pub struct DirBody {
    #[serde(default)]
    pub dir: String,
}

/// `POST /api/dock/connect-folder`.
pub async fn post_dock_connect_folder(
    State(state): State<Arc<HubState>>,
    Json(req): Json<DirBody>,
) -> Response {
    if req.dir.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "dir is required");
    }
    let engine = state.dock_engine();
    let args = vec!["connect-folder".to_string(), "--dir".to_string(), req.dir];
    let (code, resp) = run_helper_json(engine.helper_override(), &args, Duration::from_secs(30)).await;
    state.broadcast("dock");
    Json(json!({ "ok": code == 0 && resp.ok, "code": code, "response": resp })).into_response()
}

/// `POST /api/dock/resolve-mount`.
pub async fn post_dock_resolve_mount(
    State(state): State<Arc<HubState>>,
    Json(req): Json<DirBody>,
) -> Response {
    if req.dir.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "dir is required");
    }
    let engine = state.dock_engine();
    let (code, resp) = engine.resolve_mount(&req.dir).await;
    Json(json!({ "ok": code == 0 && resp.ok, "code": code, "response": resp })).into_response()
}

/// `POST /api/dock/resume` (clears pause/failure streak gate).
pub async fn post_dock_resume(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let engine = state.dock_engine();
    let dir = engine.state_dir().to_path_buf();
    let _ = fs::remove_file(dir.join("gemini-app-paused"));
    let _ = fs::remove_file(dir.join("gemini-app-health.json"));
    state.broadcast("dock");
    Json(json!({ "ok": true, "resumed": true }))
}

/// `POST /api/dock/build-helper`.
pub async fn post_dock_build_helper(State(state): State<Arc<HubState>>) -> Response {
    let engine = state.dock_engine();
    let override_opt = engine.helper_override().map(ToString::to_string);
    let res = tokio::task::spawn_blocking(move || ensure_helper_binary(override_opt.as_deref())).await;
    match res {
        Ok(Ok(path)) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "helperPath": path.to_string_lossy() })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

/// `GET /api/geminidock/fleet`.
pub async fn get_geminidock_fleet(
    State(state): State<Arc<HubState>>,
    Query(q): Query<DockQuery>,
) -> impl IntoResponse {
    let force = matches!(q.refresh.as_deref(), Some("1" | "true" | "yes"));
    let limit = q.limit.unwrap_or(15).clamp(1, 50);
    let snap = state.fleet.collect(force, limit);
    Json(snap)
}

/// `GET /api/geminidock/guardian`.
pub async fn get_geminidock_guardian(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let dir = state.dock_engine().state_dir().to_path_buf();
    let snap = tokio::task::spawn_blocking(move || guardian_status_snapshot(Some(&dir), None))
        .await
        .unwrap_or_default();
    Json(json!({ "ok": true, "guardian": snap }))
}

#[derive(Debug, Deserialize, Default)]
pub struct GuardianInstallBody {
    #[serde(default)]
    pub interval: String,
    #[serde(default)]
    pub scope: String,
}

/// `POST /api/geminidock/guardian/install`.
pub async fn post_geminidock_guardian_install(
    State(state): State<Arc<HubState>>,
    body: Option<Json<GuardianInstallBody>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let res = tokio::task::spawn_blocking(move || install_launch_agent(&req.interval, &req.scope)).await;
    match res {
        Ok(Ok(plist)) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "plistPath": plist.to_string_lossy() })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

/// `POST /api/geminidock/guardian/uninstall`.
pub async fn post_geminidock_guardian_uninstall(State(state): State<Arc<HubState>>) -> Response {
    let res = tokio::task::spawn_blocking(uninstall_launch_agent).await;
    match res {
        Ok(Ok(())) => {
            state.broadcast("dock");
            Json(json!({ "ok": true })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
pub struct GuardianModeBody {
    #[serde(default)]
    pub mode: String,
}

/// `POST /api/geminidock/guardian/mode`.
pub async fn post_geminidock_guardian_mode(
    State(state): State<Arc<HubState>>,
    Json(req): Json<GuardianModeBody>,
) -> Response {
    match set_guardian_mode(&req.mode, None) {
        Ok(path) => {
            state.broadcast("dock");
            let snap = guardian_status_snapshot(Some(state.dock_engine().state_dir()), None);
            Json(json!({
                "ok": true,
                "policyPath": path.to_string_lossy(),
                "guardian": snap,
            }))
            .into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct GuardianApproveBody {
    #[serde(default)]
    pub scope: String,
    #[serde(default)]
    pub dry_run: bool,
}

/// `POST /api/geminidock/guardian/approve-all`.
pub async fn post_geminidock_guardian_approve_all(
    State(state): State<Arc<HubState>>,
    body: Option<Json<GuardianApproveBody>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let engine = state.dock_engine();
    match approve_all(&engine, &req.scope, None, req.dry_run).await {
        Ok(resp) => {
            state.broadcast("dock");
            Json(json!({ "ok": resp.ok, "response": resp })).into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

/// `POST /api/geminidock/gc`.
pub async fn post_geminidock_gc(
    State(state): State<Arc<HubState>>,
    body: Option<Json<GCOptions>>,
) -> Response {
    let opts = body.map(|Json(v)| v).unwrap_or_default();
    let engine = state.dock_engine();
    match engine.gc(opts).await {
        Ok(res) => {
            state.broadcast("dock");
            Json(json!({ "ok": true, "result": res })).into_response()
        }
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

/// `GET /api/geminidock/conversations`.
pub async fn get_geminidock_conversations(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let dir = state.dock_engine().state_dir().to_path_buf();
    let convs = tokio::task::spawn_blocking(move || {
        let mut list: Vec<_> = load_managed_convs(&dir).into_values().collect();
        list.sort_by_key(|a| std::cmp::Reverse(a.last_active_ts));
        list
    })
    .await
    .unwrap_or_default();
    Json(json!({ "ok": true, "conversations": convs }))
}

/// `GET /api/geminidock/skills`.
pub async fn get_geminidock_skills() -> impl IntoResponse {
    let skills = tokio::task::spawn_blocking(|| scan_local_skills(&host_home_dir()))
        .await
        .unwrap_or_default();
    Json(json!({ "ok": true, "skills": skills }))
}
