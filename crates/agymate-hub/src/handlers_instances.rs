//! Instance lifecycle, profile management, and version convergence HTTP handlers.

use crate::security::json_error;
use crate::state::HubState;
use agymate_instances::{
    CreateProfileOpts, ERR_READ_ONLY_LIFECYCLE, HealOpts, KIND_IDE, KIND_MAIN, LaunchOpts,
    SyncOpts, create_profile, delete_profile, discover_all, focus_instance, heal_profile,
    launch_instance, resume_profiles, stop_instance, sync_profiles,
};
use axum::Json;
use axum::extract::{Path as AxumPath, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use chrono::Utc;
use serde::Deserialize;
use serde_json::json;
use std::sync::Arc;

fn is_protected_id(id: &str) -> bool {
    let low = id.trim().to_ascii_lowercase();
    low == KIND_MAIN || low == KIND_IDE
}

/// `POST /api/instances/{id}/focus`.
pub async fn post_instance_focus(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
) -> Response {
    let cfg = state.config_snapshot();
    let res = tokio::task::spawn_blocking(move || -> anyhow::Result<()> {
        let instances = discover_all(&cfg);
        let inst = instances
            .iter()
            .find(|i| i.id == id)
            .ok_or_else(|| anyhow::anyhow!("instance not found: {id}"))?;
        focus_instance(inst)
    })
    .await;

    match res {
        Ok(Ok(())) => Json(json!({ "ok": true })).into_response(),
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct LaunchBody {
    #[serde(default)]
    pub workspace: String,
    #[serde(default)]
    pub force_heal: bool,
    #[serde(default)]
    pub enable_cdp: Option<bool>,
    #[serde(default, alias = "restartForCdp")]
    pub restart_with_cdp: bool,
}

/// `POST /api/instances/{id}/launch`.
pub async fn post_instance_launch(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<LaunchBody>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    let opts = LaunchOpts {
        workspace: req.workspace,
        force_heal: req.force_heal,
        enable_cdp: req.enable_cdp.unwrap_or(cfg.cdp.enabled),
        restart_with_cdp: req.restart_with_cdp,
    };

    let res = tokio::task::spawn_blocking(move || launch_instance(&cfg, &id, &opts)).await;
    match res {
        Ok(Ok(lr)) => {
            state.broadcast("overview");
            Json(json!({ "ok": true, "launch": lr })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct StopBody {
    #[serde(default)]
    pub force: bool,
}

/// `POST /api/instances/{id}/stop` (403 on `main` / `ide`).
pub async fn post_instance_stop(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<StopBody>>,
) -> Response {
    if is_protected_id(&id) {
        return json_error(StatusCode::FORBIDDEN, ERR_READ_ONLY_LIFECYCLE);
    }
    let force = body.map(|Json(v)| v.force).unwrap_or(false);
    let cfg = state.config_snapshot();
    let res = tokio::task::spawn_blocking(move || stop_instance(&cfg, &id, force)).await;
    match res {
        Ok(Ok(())) => {
            state.broadcast("overview");
            Json(json!({ "ok": true })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct HealBody {
    #[serde(default)]
    pub force: bool,
    #[serde(default)]
    pub upgrade_policy: String,
    #[serde(default)]
    pub migrate_shadowed: bool,
    #[serde(default)]
    pub skip_gemini_sync: bool,
}

/// `POST /api/instances/{id}/heal` (403 on `main` / `ide`).
pub async fn post_instance_heal(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<HealBody>>,
) -> Response {
    if is_protected_id(&id) {
        return json_error(StatusCode::FORBIDDEN, ERR_READ_ONLY_LIFECYCLE);
    }
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let opts = HealOpts {
        force: req.force,
        upgrade_policy: req.upgrade_policy,
        migrate_shadowed: req.migrate_shadowed,
        skip_gemini_sync: req.skip_gemini_sync,
    };
    let cfg = state.config_snapshot();
    let res = tokio::task::spawn_blocking(move || heal_profile(&cfg, &id, &opts)).await;
    match res {
        Ok(Ok(report)) => {
            state.broadcast("overview");
            Json(json!({ "ok": true, "report": report })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct DeleteBody {
    #[serde(default)]
    pub force: bool,
}

/// `POST /api/instances/{id}/delete` (403 on `main` / `ide`).
pub async fn post_instance_delete(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<DeleteBody>>,
) -> Response {
    if is_protected_id(&id) {
        return json_error(StatusCode::FORBIDDEN, ERR_READ_ONLY_LIFECYCLE);
    }
    let force = body.map(|Json(v)| v.force).unwrap_or(false);
    let cfg = state.config_snapshot();
    let res = tokio::task::spawn_blocking(move || delete_profile(&cfg, &id, force)).await;
    match res {
        Ok(Ok(())) => {
            state.broadcast("overview");
            Json(json!({ "ok": true })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

/// `POST /api/instances/{id}/restart` (403 on `main` / `ide`).
pub async fn post_instance_restart(
    State(state): State<Arc<HubState>>,
    AxumPath(id): AxumPath<String>,
    body: Option<Json<LaunchBody>>,
) -> Response {
    if is_protected_id(&id) {
        return json_error(StatusCode::FORBIDDEN, ERR_READ_ONLY_LIFECYCLE);
    }
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    let opts = LaunchOpts {
        workspace: req.workspace,
        force_heal: req.force_heal,
        enable_cdp: req.enable_cdp.unwrap_or(cfg.cdp.enabled),
        restart_with_cdp: req.restart_with_cdp,
    };
    let res = tokio::task::spawn_blocking(move || -> anyhow::Result<_> {
        let _ = stop_instance(&cfg, &id, false);
        launch_instance(&cfg, &id, &opts)
    })
    .await;

    match res {
        Ok(Ok(lr)) => {
            state.broadcast("overview");
            Json(json!({ "ok": true, "launch": lr })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SyncBody {
    #[serde(default)]
    pub profiles: Vec<String>,
    #[serde(default, alias = "restart")]
    pub restart_running: bool,
}

/// `POST /api/instances/sync`.
pub async fn post_instances_sync(
    State(state): State<Arc<HubState>>,
    body: Option<Json<SyncBody>>,
) -> impl IntoResponse {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let opts = SyncOpts {
        profiles: req.profiles,
        restart_running: req.restart_running,
    };
    let cfg = state.config_snapshot();
    let report = tokio::task::spawn_blocking(move || sync_profiles(&cfg, &opts))
        .await
        .unwrap_or_default();
    state.broadcast("overview");
    Json(json!({ "ok": report.errors.is_empty(), "report": report }))
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ResumeBody {
    #[serde(default)]
    pub profiles: Vec<String>,
}

/// `POST /api/instances/resume`.
pub async fn post_instances_resume(
    State(state): State<Arc<HubState>>,
    body: Option<Json<ResumeBody>>,
) -> impl IntoResponse {
    let req_profiles = body.map(|Json(v)| v.profiles).unwrap_or_default();
    let profiles = if !req_profiles.is_empty() {
        req_profiles
    } else {
        state
            .persistent
            .read()
            .map(|p| p.version_update_resume.clone())
            .unwrap_or_default()
    };
    let cfg = state.config_snapshot();
    let report = tokio::task::spawn_blocking(move || resume_profiles(&cfg, &profiles))
        .await
        .unwrap_or_default();
    if let Ok(mut pst) = state.persistent.write() {
        pst.version_update_resume.clear();
    }
    state.save_persistent();
    state.broadcast("overview");
    Json(json!({ "ok": report.errors.is_empty(), "report": report }))
}

/// `POST /api/instances/version-ack`.
pub async fn post_instances_version_ack(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let now = Utc::now().timestamp();
    if let Ok(mut pst) = state.persistent.write() {
        pst.version_update_ack_at = now;
    }
    state.save_persistent();
    state.broadcast("overview");
    Json(json!({ "ok": true, "ackAt": now }))
}

/// `POST /api/profiles/create`.
pub async fn post_profiles_create(
    State(state): State<Arc<HubState>>,
    Json(opts): Json<CreateProfileOpts>,
) -> Response {
    let cfg = state.config_snapshot();
    let should_launch = opts.launch;
    let name = opts.name.clone();
    let workspace = opts.workspace_path.clone();

    let res = tokio::task::spawn_blocking(move || -> anyhow::Result<_> {
        let meta = create_profile(&cfg, &opts)?;
        if should_launch {
            let _ = launch_instance(
                &cfg,
                &name,
                &LaunchOpts {
                    workspace,
                    enable_cdp: cfg.cdp.enabled,
                    ..Default::default()
                },
            );
        }
        Ok(meta)
    })
    .await;

    match res {
        Ok(Ok(meta)) => {
            state.broadcast("overview");
            Json(json!({ "ok": true, "profile": meta })).into_response()
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}
