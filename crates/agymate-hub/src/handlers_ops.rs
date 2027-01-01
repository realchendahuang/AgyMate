//! CDP HUD sync/inject, Antigravity lifecycle hooks ingestion, and Antigravity updater handlers.

use crate::overview::collect_overview;
use crate::security::json_error;
use crate::state::{HubState, build_hud_payload_json};
use agymate_ops::{ApplyOpts, EventPayload, apply_pending_update, diagnose, fix_permissions};
use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use serde::Deserialize;
use serde_json::json;
use std::sync::Arc;

/// `POST /api/cdp/inject-now` and `POST /api/cdp/sync`.
pub async fn post_cdp_sync(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let ov = collect_overview(&state, true).await;
    let cfg = state.config_snapshot();
    let hud_data = build_hud_payload_json(&ov, &cfg);
    let targets = state.cdp.sync_all_detailed(&ov.instances, &hud_data).await;
    state.broadcast("cdp");
    Json(json!({
        "ok": true,
        "count": targets.len(),
        "injected": targets.iter().filter(|t| t.injected).count(),
        "targets": targets,
    }))
}

/// `POST /api/hooks/ingest`.
pub async fn post_hooks_ingest(
    State(state): State<Arc<HubState>>,
    Json(payload): Json<EventPayload>,
) -> impl IntoResponse {
    let session = state.sessions.ingest(payload);
    state.broadcast("sessions");
    state.broadcast("overview");
    Json(json!({
        "ok": true,
        "session": session,
    }))
}

/// `GET /api/updater/status`.
pub async fn get_updater_status(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let status = tokio::task::spawn_blocking(move || diagnose(&cfg))
        .await
        .unwrap_or_default();
    let job = state.updater_job.lock().map(|g| g.clone()).unwrap_or_default();
    Json(json!({
        "ok": true,
        "updater": status,
        "job": job,
    }))
}

/// `GET /api/updater/job`.
pub async fn get_updater_job(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let job = state.updater_job.lock().map(|g| g.clone()).unwrap_or_default();
    Json(json!({
        "ok": true,
        "job": job,
    }))
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct FixPermissionsBody {
    #[serde(default)]
    pub interactive: bool,
}

/// `POST /api/updater/fix-permissions`.
pub async fn post_updater_fix_permissions(
    State(state): State<Arc<HubState>>,
    body: Option<Json<FixPermissionsBody>>,
) -> Response {
    let interactive = body.map(|Json(v)| v.interactive).unwrap_or(false);
    let cfg = state.config_snapshot();
    state.set_updater_job_started("fix-permissions");

    let res = tokio::task::spawn_blocking(move || fix_permissions(&cfg, interactive)).await;
    match res {
        Ok(Ok(r)) => {
            state.set_updater_job_finished(r.fixed, r.message.clone(), String::new());
            state.broadcast("overview");
            Json(json!({ "ok": r.fixed, "result": r })).into_response()
        }
        Ok(Err(e)) => {
            state.set_updater_job_finished(false, String::new(), e.to_string());
            json_error(StatusCode::BAD_REQUEST, &e.to_string())
        }
        Err(e) => {
            state.set_updater_job_finished(false, String::new(), e.to_string());
            json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string())
        }
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ApplyUpdateBody {
    #[serde(default)]
    pub dry_run: bool,
    #[serde(default)]
    pub quit_running: bool,
    #[serde(default)]
    pub skip_codesign_verify: bool,
}

/// `POST /api/updater/apply`.
pub async fn post_updater_apply(
    State(state): State<Arc<HubState>>,
    body: Option<Json<ApplyUpdateBody>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    let opts = ApplyOpts {
        dry_run: req.dry_run,
        quit_running: req.quit_running,
        skip_codesign_verify: req.skip_codesign_verify,
    };
    state.set_updater_job_started("apply");

    let res = tokio::task::spawn_blocking(move || apply_pending_update(&cfg, &opts)).await;
    match res {
        Ok(Ok(r)) => {
            state.set_updater_job_finished(true, r.message.clone(), String::new());
            state.broadcast("overview");
            Json(json!({ "ok": true, "result": r })).into_response()
        }
        Ok(Err(e)) => {
            state.set_updater_job_finished(false, String::new(), e.to_string());
            json_error(StatusCode::BAD_REQUEST, &e.to_string())
        }
        Err(e) => {
            state.set_updater_job_finished(false, String::new(), e.to_string());
            json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string())
        }
    }
}
