//! Telemetry, conversation detail/export, quota history/recommend, sessions FTS/ZIP, and cache GC handlers.

use crate::overview::{collect_overview, recommend_quota};
use crate::security::json_error;
use crate::state::HubState;
use agymate_core::paths::{host_home_dir, write_bytes_atomic};
use agymate_instances::discover_all;
use agymate_telemetry::{ExportOptions, export_csv};
use axum::Json;
use axum::body::Body;
use axum::extract::{Query, State};
use axum::http::header::{CONTENT_DISPOSITION, CONTENT_TYPE};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use chrono::{Local, Utc};
use serde::Deserialize;
use serde_json::{Value, json};
use std::collections::{BTreeMap, HashSet};
use std::sync::Arc;

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct TelemetryQuery {
    #[serde(default)]
    pub preset: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub workspace: Option<String>,
    #[serde(default)]
    pub source: Option<String>,
}

/// `GET /api/telemetry`.
pub async fn get_telemetry(
    State(state): State<Arc<HubState>>,
    Query(q): Query<TelemetryQuery>,
) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let preset = q.preset.unwrap_or_else(|| "today".into());
    let mode = q.mode.unwrap_or_else(|| cfg.pricing.mode.clone());
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let workspace = q.workspace.unwrap_or_else(|| "all".into());
    let source = q.source.unwrap_or_else(|| "all".into());
    let sub_usd = cfg.pricing.ultra_monthly_usd;
    let store = Arc::clone(&state.telemetry);

    let report = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.query_report_with_sub(&instances, &preset, &mode, &instance, &workspace, &source, sub_usd)
    })
    .await
    .unwrap_or_default();

    Json(report)
}

#[derive(Debug, Deserialize, Default)]
pub struct HeatmapQuery {
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub weeks: Option<usize>,
}

/// `GET /api/telemetry/heatmap`.
pub async fn get_telemetry_heatmap(
    State(state): State<Arc<HubState>>,
    Query(q): Query<HeatmapQuery>,
) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let mode = q.mode.unwrap_or_else(|| cfg.pricing.mode.clone());
    let weeks = q.weeks.unwrap_or(26).clamp(1, 52);
    let store = Arc::clone(&state.telemetry);

    let days = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.heatmap(&instances, &instance, &mode, weeks)
    })
    .await
    .unwrap_or_default();

    Json(json!({ "ok": true, "days": days }))
}

/// `GET /api/telemetry/export.csv`.
pub async fn get_telemetry_export_csv(
    State(state): State<Arc<HubState>>,
    Query(q): Query<TelemetryQuery>,
) -> Response {
    let cfg = state.config_snapshot();
    let preset = q.preset.unwrap_or_else(|| "last_30d".into());
    let mode = q.mode.unwrap_or_else(|| cfg.pricing.mode.clone());
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let workspace = q.workspace.unwrap_or_else(|| "all".into());
    let source = q.source.unwrap_or_else(|| "all".into());
    let sub_usd = cfg.pricing.ultra_monthly_usd;
    let store = Arc::clone(&state.telemetry);

    let bytes = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        let rep = store.query_report_with_sub(
            &instances, &preset, &mode, &instance, &workspace, &source, sub_usd,
        );
        export_csv(&rep)
    })
    .await
    .unwrap_or_default();

    let fname = format!("agymate-telemetry-{}.csv", Local::now().format("%Y%m%d-%H%M%S"));
    Response::builder()
        .status(StatusCode::OK)
        .header(CONTENT_TYPE, "text/csv; charset=utf-8")
        .header(
            CONTENT_DISPOSITION,
            format!("attachment; filename=\"{fname}\""),
        )
        .body(Body::from(bytes))
        .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response())
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SaveCsvRequest {
    #[serde(default)]
    pub preset: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub workspace: Option<String>,
    #[serde(default)]
    pub source: Option<String>,
}

/// `POST /api/telemetry/save-csv`.
pub async fn post_telemetry_save_csv(
    State(state): State<Arc<HubState>>,
    body: Option<Json<SaveCsvRequest>>,
) -> Response {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    let preset = req.preset.unwrap_or_else(|| "last_30d".into());
    let mode = req.mode.unwrap_or_else(|| cfg.pricing.mode.clone());
    let instance = req.instance.unwrap_or_else(|| "all".into());
    let workspace = req.workspace.unwrap_or_else(|| "all".into());
    let source = req.source.unwrap_or_else(|| "all".into());
    let sub_usd = cfg.pricing.ultra_monthly_usd;
    let store = Arc::clone(&state.telemetry);

    let res = tokio::task::spawn_blocking(move || -> anyhow::Result<String> {
        let instances = discover_all(&cfg);
        let rep = store.query_report_with_sub(
            &instances, &preset, &mode, &instance, &workspace, &source, sub_usd,
        );
        let bytes = export_csv(&rep);
        let home = host_home_dir();
        let target_dir = if home.join("Downloads").is_dir() {
            home.join("Downloads")
        } else {
            home
        };
        let fname = format!("agymate-telemetry-{}.csv", Local::now().format("%Y%m%d-%H%M%S"));
        let out_path = target_dir.join(fname);
        write_bytes_atomic(&out_path, &bytes, 0o644)?;
        Ok(out_path.to_string_lossy().into_owned())
    })
    .await;

    match res {
        Ok(Ok(path)) => Json(json!({ "ok": true, "path": path })).into_response(),
        Ok(Err(e)) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ConversationQuery {
    #[serde(default, alias = "cascade_id")]
    pub cascade_id: String,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
}

/// `GET /api/conversation`.
pub async fn get_conversation(
    State(state): State<Arc<HubState>>,
    Query(q): Query<ConversationQuery>,
) -> Response {
    if q.cascade_id.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "missing cascadeId");
    }
    let cfg = state.config_snapshot();
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let mode = q.mode.unwrap_or_else(|| cfg.pricing.mode.clone());
    let cid = q.cascade_id.clone();
    let store = Arc::clone(&state.telemetry);

    let detail = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.conversation_detail(&instances, &instance, &cid, &mode)
    })
    .await
    .unwrap_or_default();

    Json(detail).into_response()
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ConversationExportQuery {
    #[serde(default, alias = "cascade_id")]
    pub cascade_id: String,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub redact: Option<String>,
    #[serde(default)]
    pub lang: Option<String>,
    #[serde(default)]
    pub max_turns: Option<usize>,
}

/// `GET /api/conversation/export`.
pub async fn get_conversation_export(
    State(state): State<Arc<HubState>>,
    Query(q): Query<ConversationExportQuery>,
) -> Response {
    if q.cascade_id.trim().is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "missing cascadeId");
    }
    let cfg = state.config_snapshot();
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let pricing_mode = cfg.pricing.mode.clone();
    let cid = q.cascade_id.clone();
    let redact = !matches!(q.redact.as_deref(), Some("0" | "false" | "no"));
    let opts = ExportOptions {
        mode: q.mode.unwrap_or_else(|| "handoff".into()),
        redact,
        lang: q.lang.unwrap_or_else(|| "en".into()),
        max_turns: q.max_turns.unwrap_or(6),
    };
    let store = Arc::clone(&state.telemetry);

    let res = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.export_conversation(&instances, &instance, &cid, &pricing_mode, &opts)
    })
    .await;

    match res {
        Ok(Ok(exp)) => Json(json!({ "ok": true, "export": exp })).into_response(),
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
pub struct QuotaHistoryQuery {
    #[serde(default)]
    pub key: Option<String>,
    #[serde(default)]
    pub email: Option<String>,
    #[serde(default)]
    pub hours: Option<i64>,
}

/// `GET /api/quota/history`.
pub async fn get_quota_history(
    State(state): State<Arc<HubState>>,
    Query(q): Query<QuotaHistoryQuery>,
) -> impl IntoResponse {
    let hours = q.hours.unwrap_or(24).clamp(1, 336);
    let cutoff = Utc::now().timestamp() - hours * 3600;
    let key_filter = q.key.unwrap_or_default().trim().to_ascii_lowercase();
    let email_filter = q.email.unwrap_or_default().trim().to_ascii_lowercase();

    let pst = state.persistent.read().expect("persistent read");
    let mut series: BTreeMap<String, Vec<Value>> = BTreeMap::new();
    for (k, pts) in &pst.quota_history {
        let kl = k.to_ascii_lowercase();
        if !key_filter.is_empty() && kl != key_filter {
            continue;
        }
        if !email_filter.is_empty() && !kl.starts_with(&format!("{email_filter}:")) {
            continue;
        }
        let filtered: Vec<Value> = pts
            .iter()
            .filter(|p| p.ts >= cutoff)
            .map(|p| {
                json!({
                    "ts": p.ts,
                    "remaining": p.remaining,
                    "remainingPct": (p.remaining * 1000.0).round() / 10.0,
                    "resetTs": p.reset_ts,
                })
            })
            .collect();
        if !filtered.is_empty() {
            series.insert(k.clone(), filtered);
        }
    }

    Json(json!({
        "ok": true,
        "hours": hours,
        "series": series,
    }))
}

#[derive(Debug, Deserialize, Default)]
pub struct QuotaRecommendQuery {
    #[serde(default)]
    pub pool: Option<String>,
}

/// `GET /api/quota/recommend`.
pub async fn get_quota_recommend(
    State(state): State<Arc<HubState>>,
    Query(q): Query<QuotaRecommendQuery>,
) -> impl IntoResponse {
    let pool = q.pool.unwrap_or_else(|| "auto".into());
    let ov = collect_overview(&state, false).await;
    Json(recommend_quota(&ov, &pool))
}

#[derive(Debug, Deserialize, Default)]
pub struct SessionsQuery {
    #[serde(default)]
    pub q: Option<String>,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub workspace: Option<String>,
    #[serde(default)]
    pub limit: Option<usize>,
    #[serde(default)]
    pub offset: Option<usize>,
}

/// `GET /api/sessions`.
pub async fn get_sessions(
    State(state): State<Arc<HubState>>,
    Query(q): Query<SessionsQuery>,
) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let query_str = q.q.unwrap_or_default();
    let instance = q.instance.unwrap_or_else(|| "all".into());
    let workspace = q.workspace.unwrap_or_else(|| "all".into());
    let limit = q.limit.unwrap_or(50).clamp(1, 200);
    let offset = q.offset.unwrap_or(0);
    let store = Arc::clone(&state.telemetry);

    let hits = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.search_sessions(&instances, &query_str, &instance, &workspace, limit, offset)
    })
    .await
    .unwrap_or_default();

    let count = hits.len();
    Json(json!({
        "ok": true,
        "count": count,
        "hits": hits,
    }))
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SessionsExportRequest {
    #[serde(default, alias = "cascade_ids")]
    pub cascade_ids: Vec<String>,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub redact: Option<bool>,
    #[serde(default)]
    pub lang: Option<String>,
    #[serde(default)]
    pub max_turns: Option<usize>,
}

/// `POST /api/sessions/export` (ZIP).
pub async fn post_sessions_export(
    State(state): State<Arc<HubState>>,
    Json(req): Json<SessionsExportRequest>,
) -> Response {
    if req.cascade_ids.is_empty() {
        return json_error(StatusCode::BAD_REQUEST, "cascadeIds must not be empty");
    }
    let cfg = state.config_snapshot();
    let pricing_mode = cfg.pricing.mode.clone();
    let instance = req.instance.unwrap_or_else(|| "all".into());
    let ids = req.cascade_ids;
    let opts = ExportOptions {
        mode: req.mode.unwrap_or_else(|| "digest".into()),
        redact: req.redact.unwrap_or(true),
        lang: req.lang.unwrap_or_else(|| "en".into()),
        max_turns: req.max_turns.unwrap_or(6),
    };
    let store = Arc::clone(&state.telemetry);

    let res = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.export_sessions_zip(&instances, &ids, &instance, &pricing_mode, &opts)
    })
    .await;

    match res {
        Ok(Ok(bytes)) => {
            let fname = format!("agymate-sessions-{}.zip", Local::now().format("%Y%m%d-%H%M%S"));
            Response::builder()
                .status(StatusCode::OK)
                .header(CONTENT_TYPE, "application/zip")
                .header(
                    CONTENT_DISPOSITION,
                    format!("attachment; filename=\"{fname}\""),
                )
                .body(Body::from(bytes))
                .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response())
        }
        Ok(Err(e)) => json_error(StatusCode::BAD_REQUEST, &e.to_string()),
        Err(e) => json_error(StatusCode::INTERNAL_SERVER_ERROR, &e.to_string()),
    }
}

#[derive(Debug, Deserialize, Default)]
pub struct CacheQuery {
    #[serde(default)]
    pub keep: Option<usize>,
}

/// `GET /api/cache`.
pub async fn get_cache(
    State(state): State<Arc<HubState>>,
    Query(q): Query<CacheQuery>,
) -> impl IntoResponse {
    let cfg = state.config_snapshot();
    let keep = q.keep.unwrap_or(20).max(1);
    let active_ids: HashSet<String> = state
        .sessions
        .list_live()
        .into_iter()
        .filter(|s| matches!(s.status.as_str(), "running" | "waiting_approval"))
        .map(|s| s.cascade_id)
        .collect();
    let store = Arc::clone(&state.telemetry);

    let summary = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.scan_cache(&instances, keep, &active_ids)
    })
    .await
    .unwrap_or_default();

    Json(summary)
}

#[derive(Debug, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct CacheCleanRequest {
    #[serde(default)]
    pub keep: Option<usize>,
    #[serde(default)]
    pub instance: Option<String>,
    #[serde(default)]
    pub dry_run: Option<bool>,
}

/// `POST /api/cache/clean`.
pub async fn post_cache_clean(
    State(state): State<Arc<HubState>>,
    body: Option<Json<CacheCleanRequest>>,
) -> impl IntoResponse {
    let req = body.map(|Json(v)| v).unwrap_or_default();
    let cfg = state.config_snapshot();
    let keep = req.keep.unwrap_or(20).max(1);
    let inst_filter = req.instance.unwrap_or_else(|| "all".into());
    let dry_run = req.dry_run.unwrap_or(false);
    let active_ids: HashSet<String> = state
        .sessions
        .list_live()
        .into_iter()
        .filter(|s| matches!(s.status.as_str(), "running" | "waiting_approval"))
        .map(|s| s.cascade_id)
        .collect();
    let store = Arc::clone(&state.telemetry);

    let res = tokio::task::spawn_blocking(move || {
        let instances = discover_all(&cfg);
        store.clean_cache(&instances, keep, &inst_filter, &active_ids, dry_run)
    })
    .await
    .unwrap_or_default();

    if !dry_run {
        state.broadcast("overview");
    }
    Json(res)
}
