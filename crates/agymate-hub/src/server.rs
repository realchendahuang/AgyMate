//! Axum router assembly and loopback-only HTTP server runner.

use crate::handlers_core::{
    get_config, get_doctor, get_events, get_health, get_overview, post_doctor_fix,
    post_notify_test, put_config,
};
use crate::handlers_dock::{
    get_dock, get_dock_batch, get_dock_batches, get_dock_task, get_geminidock_conversations,
    get_geminidock_fleet, get_geminidock_guardian, get_geminidock_skills, post_dock_batch,
    post_dock_batch_cancel, post_dock_build_helper, post_dock_connect_folder, post_dock_dispatch,
    post_dock_mode, post_dock_pool_prepare, post_dock_pool_remove, post_dock_pool_reset,
    post_dock_resolve_mount, post_dock_resume, post_dock_task_steer, post_dock_task_stop,
    post_geminidock_gc, post_geminidock_guardian_approve_all, post_geminidock_guardian_install,
    post_geminidock_guardian_mode, post_geminidock_guardian_uninstall,
};
use crate::handlers_instances::{
    post_instance_delete, post_instance_focus, post_instance_heal, post_instance_launch,
    post_instance_restart, post_instance_stop, post_instances_resume, post_instances_sync,
    post_instances_version_ack, post_profiles_create,
};
use crate::handlers_ops::{
    get_updater_job, get_updater_status, post_cdp_sync, post_hooks_ingest, post_updater_apply,
    post_updater_fix_permissions,
};
use crate::handlers_telemetry::{
    get_cache, get_conversation, get_conversation_export, get_quota_history, get_quota_recommend,
    get_sessions, get_telemetry, get_telemetry_export_csv, get_telemetry_heatmap,
    post_cache_clean, post_sessions_export, post_telemetry_save_csv,
};
use crate::security::{fallback_or_static, security_middleware, serve_index};
use crate::state::{HubState, spawn_background_poller};
use agymate_core::config::Config;
use agymate_core::listen::validate_loopback_addr;
use anyhow::{Context, Result};
use axum::Router;
use axum::extract::DefaultBodyLimit;
use axum::middleware;
use axum::routing::{get, post};
use std::net::SocketAddr;
use std::sync::Arc;
use tokio::net::TcpListener;
use tokio::sync::watch;
use tracing::info;

const MAX_BODY_BYTES: usize = 1024 * 1024; // 1 MiB

/// Builds the complete AgyMate Hub Axum `Router` with all API routes, embedded web UI,
/// 1 MiB JSON body cap, and loopback + token security middleware.
pub fn build_router(state: Arc<HubState>) -> Router {
    Router::new()
        // Core
        .route("/api/health", get(get_health))
        .route("/api/events", get(get_events))
        .route("/api/overview", get(get_overview))
        .route("/api/config", get(get_config).put(put_config))
        .route("/api/notify/test", post(post_notify_test))
        .route("/api/doctor", get(get_doctor))
        .route("/api/doctor/fix", post(post_doctor_fix))
        // Telemetry, conversations, quota, sessions, cache
        .route("/api/telemetry", get(get_telemetry))
        .route("/api/telemetry/heatmap", get(get_telemetry_heatmap))
        .route("/api/telemetry/export.csv", get(get_telemetry_export_csv))
        .route("/api/telemetry/save-csv", post(post_telemetry_save_csv))
        .route("/api/conversation", get(get_conversation))
        .route("/api/conversation/export", get(get_conversation_export))
        .route("/api/quota/history", get(get_quota_history))
        .route("/api/quota/recommend", get(get_quota_recommend))
        .route("/api/sessions", get(get_sessions))
        .route("/api/sessions/export", post(post_sessions_export))
        .route("/api/cache", get(get_cache))
        .route("/api/cache/clean", post(post_cache_clean))
        // Instances & profiles
        .route("/api/instances/sync", post(post_instances_sync))
        .route("/api/instances/resume", post(post_instances_resume))
        .route("/api/instances/version-ack", post(post_instances_version_ack))
        .route("/api/instances/{id}/focus", post(post_instance_focus))
        .route("/api/instances/{id}/launch", post(post_instance_launch))
        .route("/api/instances/{id}/stop", post(post_instance_stop))
        .route("/api/instances/{id}/heal", post(post_instance_heal))
        .route("/api/instances/{id}/delete", post(post_instance_delete))
        .route("/api/instances/{id}/restart", post(post_instance_restart))
        .route("/api/profiles/create", post(post_profiles_create))
        // CDP, hooks, updater
        .route("/api/cdp/inject-now", post(post_cdp_sync))
        .route("/api/cdp/sync", post(post_cdp_sync))
        .route("/api/hooks/ingest", post(post_hooks_ingest))
        .route("/api/updater/status", get(get_updater_status))
        .route("/api/updater/job", get(get_updater_job))
        .route(
            "/api/updater/fix-permissions",
            post(post_updater_fix_permissions),
        )
        .route("/api/updater/apply", post(post_updater_apply))
        // Dock
        .route("/api/dock", get(get_dock))
        .route("/api/dock/mode", post(post_dock_mode))
        .route("/api/dock/dispatch", post(post_dock_dispatch))
        .route("/api/dock/tasks/{id}", get(get_dock_task))
        .route("/api/dock/tasks/{id}/stop", post(post_dock_task_stop))
        .route("/api/dock/tasks/{id}/cancel", post(post_dock_task_stop))
        .route("/api/dock/tasks/{id}/steer", post(post_dock_task_steer))
        .route("/api/dock/batch", post(post_dock_batch))
        .route("/api/dock/batches", get(get_dock_batches))
        .route("/api/dock/batches/{id}", get(get_dock_batch))
        .route("/api/dock/batches/{id}/cancel", post(post_dock_batch_cancel))
        .route("/api/dock/pool/prepare", post(post_dock_pool_prepare))
        .route("/api/dock/pool/{cid}/reset", post(post_dock_pool_reset))
        .route("/api/dock/pool/{cid}/remove", post(post_dock_pool_remove))
        .route("/api/dock/connect-folder", post(post_dock_connect_folder))
        .route("/api/dock/resolve-mount", post(post_dock_resolve_mount))
        .route("/api/dock/resume", post(post_dock_resume))
        .route("/api/dock/build-helper", post(post_dock_build_helper))
        // GeminiDock aliases & fleet/guardian endpoints
        .route("/api/geminidock/batch", post(post_dock_batch))
        .route("/api/geminidock/batches", get(get_dock_batches))
        .route("/api/geminidock/batches/{id}", get(get_dock_batch))
        .route(
            "/api/geminidock/batches/{id}/cancel",
            post(post_dock_batch_cancel),
        )
        .route("/api/geminidock/fleet", get(get_geminidock_fleet))
        .route("/api/geminidock/guardian", get(get_geminidock_guardian))
        .route(
            "/api/geminidock/guardian/install",
            post(post_geminidock_guardian_install),
        )
        .route(
            "/api/geminidock/guardian/uninstall",
            post(post_geminidock_guardian_uninstall),
        )
        .route(
            "/api/geminidock/guardian/mode",
            post(post_geminidock_guardian_mode),
        )
        .route(
            "/api/geminidock/guardian/approve-all",
            post(post_geminidock_guardian_approve_all),
        )
        .route("/api/geminidock/gc", post(post_geminidock_gc))
        .route(
            "/api/geminidock/tasks/{id}/cancel",
            post(post_dock_task_stop),
        )
        .route(
            "/api/geminidock/tasks/{id}/steer",
            post(post_dock_task_steer),
        )
        .route(
            "/api/geminidock/conversations",
            get(get_geminidock_conversations),
        )
        .route("/api/geminidock/skills", get(get_geminidock_skills))
        // Embedded static Web UI & unknown /api/* 404 fallback
        .route("/", get(serve_index))
        .fallback(fallback_or_static)
        .layer(DefaultBodyLimit::max(MAX_BODY_BYTES))
        .layer(middleware::from_fn_with_state(
            Arc::clone(&state),
            security_middleware,
        ))
        .with_state(state)
}

/// Validates loopback listen address, starts the background poller, and serves the AgyMate Hub.
pub async fn serve(cfg: Config, addr_override: Option<String>) -> Result<()> {
    let state = HubState::new(cfg, addr_override)?;
    let sock_addr = validate_loopback_addr(&state.listen_addr)?;
    let listener = TcpListener::bind(sock_addr)
        .await
        .with_context(|| format!("bind loopback listener on {sock_addr}"))?;

    let (shutdown_tx, shutdown_rx) = watch::channel(false);
    let poller = spawn_background_poller(Arc::clone(&state), shutdown_rx);
    let app = build_router(Arc::clone(&state));

    info!("AgyMate Hub listening on http://{sock_addr}");
    axum::serve(
        listener,
        app.into_make_service_with_connect_info::<SocketAddr>(),
    )
    .with_graceful_shutdown(shutdown_signal())
    .await
    .context("hub server exited with error")?;

    let _ = shutdown_tx.send(true);
    let _ = poller.await;
    Ok(())
}

async fn shutdown_signal() {
    let ctrl_c = async {
        let _ = tokio::signal::ctrl_c().await;
    };
    #[cfg(unix)]
    let terminate = async {
        if let Ok(mut sig) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            sig.recv().await;
        }
    };
    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();

    tokio::select! {
        _ = ctrl_c => {}
        _ = terminate => {}
    }
}
