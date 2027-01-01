//! Core Hub HTTP endpoints: health, SSE events, overview, config, notify test, and doctor.

use crate::overview::collect_overview;
use crate::security::json_error;
use crate::state::{HubState, SseGuard};
use agymate_core::version::VersionInfo;
use agymate_instances::discover_all;
use agymate_ops::{TestNotifyOverrides, run_checks, run_fix, test_notify};
use axum::Json;
use axum::extract::{Query, State};
use axum::http::StatusCode;
use axum::response::sse::{Event, KeepAlive, Sse};
use axum::response::{IntoResponse, Response};
use futures_util::stream::{self, Stream};
use serde::Deserialize;
use serde_json::{Value, json};
use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;
use tokio_stream::StreamExt;
use tokio_stream::wrappers::BroadcastStream;

/// `GET /api/health` (unauthenticated).
pub async fn get_health(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let ver = VersionInfo::default();
    Json(json!({
        "ok": true,
        "version": ver.version,
        "fullVersion": ver.full_version,
        "commit": ver.commit,
        "runtime": ver.runtime,
        "listenAddr": state.listen_addr,
    }))
}

/// `GET /api/events` (unauthenticated SSE stream, max 64 concurrent subscribers).
pub async fn get_events(State(state): State<Arc<HubState>>) -> Response {
    let Some(guard) = SseGuard::try_acquire(&state.sse_count) else {
        return json_error(
            StatusCode::SERVICE_UNAVAILABLE,
            "too many active SSE subscribers (max 64)",
        );
    };

    let rx = state.sse_tx.subscribe();
    let initial = stream::once(async {
        Ok::<Event, Infallible>(Event::default().event("connected").data(r#"{"ok":true}"#))
    });

    // Hold the RAII `guard` inside the stream so the subscriber slot is released on disconnect.
    let updates = BroadcastStream::new(rx).filter_map(move |msg| {
        let _keep_alive = &guard;
        match msg {
            Ok(kind) => {
                let data = serde_json::to_string(&kind).unwrap_or_else(|_| "\"overview\"".into());
                Some(Ok::<Event, Infallible>(
                    Event::default().event("update").data(data),
                ))
            }
            Err(_) => None,
        }
    });

    let stream: std::pin::Pin<Box<dyn Stream<Item = Result<Event, Infallible>> + Send>> =
        Box::pin(initial.chain(updates));

    Sse::new(stream)
        .keep_alive(
            KeepAlive::new()
                .interval(Duration::from_secs(15))
                .text("keepalive"),
        )
        .into_response()
}

#[derive(Debug, Deserialize, Default)]
pub struct RefreshQuery {
    #[serde(default)]
    pub refresh: Option<String>,
}

/// `GET /api/overview?refresh=1`.
pub async fn get_overview(
    State(state): State<Arc<HubState>>,
    Query(q): Query<RefreshQuery>,
) -> impl IntoResponse {
    let force = matches!(q.refresh.as_deref(), Some("1" | "true" | "yes"));
    let ov = collect_overview(&state, force).await;
    Json(ov)
}

#[derive(Debug, Deserialize, Default)]
pub struct ConfigQuery {
    #[serde(default)]
    pub masked: Option<String>,
}

/// `GET /api/config?masked=1`.
pub async fn get_config(
    State(state): State<Arc<HubState>>,
    Query(q): Query<ConfigQuery>,
) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let masked = !matches!(q.masked.as_deref(), Some("0" | "false" | "no"));
    if masked {
        Json(cfg.masked_copy())
    } else {
        Json(cfg)
    }
}

/// `PUT /api/config`.
pub async fn put_config(
    State(state): State<Arc<HubState>>,
    Json(patch): Json<Value>,
) -> Response {
    let updated = {
        let mut guard = state.config.write().expect("config write lock");
        let mut candidate = guard.clone();
        if let Err(e) = candidate.apply_json_update(&patch) {
            return json_error(StatusCode::BAD_REQUEST, &format!("invalid config update: {e}"));
        }
        if let Err(e) = state.save_config(&candidate) {
            return json_error(
                StatusCode::INTERNAL_SERVER_ERROR,
                &format!("failed to save config: {e}"),
            );
        }
        *guard = candidate.clone();
        candidate
    };

    state.refresh_dock_from_config(&updated);
    if let Ok(mut cache) = state.overview_cache.write() {
        *cache = None;
    }
    state.broadcast("config");
    state.broadcast("overview");

    Json(updated.masked_copy()).into_response()
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct NotifyTestRequest {
    #[serde(default)]
    pub channel: Option<String>,
    #[serde(flatten)]
    pub overrides: TestNotifyOverrides,
}

/// `POST /api/notify/test`.
pub async fn post_notify_test(
    State(state): State<Arc<HubState>>,
    body: Option<Json<NotifyTestRequest>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    match test_notify(&cfg, req.channel.as_deref(), Some(&req.overrides)).await {
        Ok(res) => Json(res).into_response(),
        Err(e) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
    }
}

/// `GET /api/doctor`.
pub async fn get_doctor(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let targets = state.cdp.cached_targets();
    let report = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        run_checks(&cfg, &instances, &targets)
    })
    .await
    .unwrap_or_default();
    Json(report)
}

/// `POST /api/doctor/fix`.
pub async fn post_doctor_fix(State(state): State<Arc<HubState>>) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let targets = state.cdp.cached_targets();
    let (fix, doctor) = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        let fix = run_fix(&cfg, &instances);
        let fresh_instances = discover_all(&cfg);
        let doctor = run_checks(&cfg, &fresh_instances, &targets);
        (fix, doctor)
    })
    .await
    .unwrap_or_default();

    state.broadcast("overview");
    Json(json!({
        "ok": fix.errors.is_empty(),
        "fix": fix,
        "doctor": doctor,
    }))
}
