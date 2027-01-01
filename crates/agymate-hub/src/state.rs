//! Shared `HubState`, SSE subscriber registry (max 64 with RAII guard),
//! updater job tracker, and background polling loop.

use crate::overview::{OverviewSnapshot, collect_overview};
use agymate_cdp::CdpWatcher;
use agymate_core::config::Config;
use agymate_core::paths::ensure_hub_token;
use agymate_core::state::PersistentState;
use agymate_dock::{BatchRunner, DockEngine, FleetCollector};
use agymate_ops::SessionTracker;
use agymate_rpc::RpcClient;
use agymate_telemetry::TelemetryStore;
use anyhow::Result;
use chrono::Utc;
use serde::{Deserialize, Serialize};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::Duration;
use tokio::sync::{broadcast, watch};
use tracing::{debug, warn};

pub const MAX_SSE_SUBSCRIBERS: usize = 64;
const SSE_CHANNEL_CAPACITY: usize = 64;

/// Tracks asynchronous updater jobs (`fix-permissions` / `apply`).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct UpdaterJobState {
    pub running: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub started_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub message: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

/// RAII guard that decrements the active SSE subscriber counter when dropped.
pub struct SseGuard {
    counter: Arc<AtomicUsize>,
}

impl SseGuard {
    /// Atomically acquires a subscriber slot up to `MAX_SSE_SUBSCRIBERS`.
    pub fn try_acquire(counter: &Arc<AtomicUsize>) -> Option<Self> {
        let mut cur = counter.load(Ordering::SeqCst);
        loop {
            if cur >= MAX_SSE_SUBSCRIBERS {
                return None;
            }
            match counter.compare_exchange(cur, cur + 1, Ordering::SeqCst, Ordering::SeqCst) {
                Ok(_) => {
                    return Some(Self {
                        counter: Arc::clone(counter),
                    });
                }
                Err(actual) => cur = actual,
            }
        }
    }
}

impl Drop for SseGuard {
    fn drop(&mut self) {
        self.counter.fetch_sub(1, Ordering::SeqCst);
    }
}

/// Central shared state for the Axum HTTP/SSE Hub server.
pub struct HubState {
    pub listen_addr: String,
    pub hub_token: String,
    pub config: RwLock<Config>,
    pub persistent: RwLock<PersistentState>,
    pub rpc: RpcClient,
    pub telemetry: Arc<TelemetryStore>,
    pub cdp: CdpWatcher,
    pub sessions: SessionTracker,
    pub dock: RwLock<DockEngine>,
    pub batches: RwLock<BatchRunner>,
    pub fleet: FleetCollector,
    pub overview_cache: RwLock<Option<OverviewSnapshot>>,
    pub updater_job: Mutex<UpdaterJobState>,
    pub sse_tx: broadcast::Sender<String>,
    pub sse_count: Arc<AtomicUsize>,
    pub persist_changes: bool,
}

impl HubState {
    /// Creates a production `HubState` loading persistent state and ensuring `hub.token`.
    pub fn new(mut cfg: Config, addr_override: Option<String>) -> Result<Arc<Self>> {
        cfg.normalize();
        let listen_addr = addr_override
            .filter(|s| !s.trim().is_empty())
            .unwrap_or_else(|| cfg.listen_addr.clone());
        let hub_token = ensure_hub_token()?;
        let persistent = PersistentState::load().unwrap_or_default();
        Ok(Self::from_parts(cfg, listen_addr, hub_token, persistent, true))
    }

    /// Creates an isolated `HubState` for tests with an explicit token and no disk persistence.
    pub fn for_test(mut cfg: Config, token: impl Into<String>) -> Arc<Self> {
        cfg.normalize();
        let listen_addr = cfg.listen_addr.clone();
        Self::from_parts(cfg, listen_addr, token.into(), PersistentState::default(), false)
    }

    fn from_parts(
        cfg: Config,
        listen_addr: String,
        hub_token: String,
        persistent: PersistentState,
        persist_changes: bool,
    ) -> Arc<Self> {
        let dock_engine = DockEngine::new(cfg.dock.clone());
        let batch_runner = BatchRunner::new(dock_engine.clone());
        let fleet_state = if cfg.dock.state_dir.trim().is_empty() {
            None
        } else {
            Some(agymate_core::paths::expand_tilde(&cfg.dock.state_dir))
        };
        let (sse_tx, _) = broadcast::channel(SSE_CHANNEL_CAPACITY);

        Arc::new(Self {
            listen_addr,
            hub_token,
            config: RwLock::new(cfg),
            persistent: RwLock::new(persistent),
            rpc: RpcClient::new(),
            telemetry: Arc::new(TelemetryStore::default()),
            cdp: CdpWatcher::new(),
            sessions: SessionTracker::new(),
            dock: RwLock::new(dock_engine),
            batches: RwLock::new(batch_runner),
            fleet: FleetCollector::new(fleet_state),
            overview_cache: RwLock::new(None),
            updater_job: Mutex::new(UpdaterJobState::default()),
            sse_tx,
            sse_count: Arc::new(AtomicUsize::new(0)),
            persist_changes,
        })
    }

    pub fn config_snapshot(&self) -> Config {
        self.config.read().expect("config read lock").clone()
    }

    pub fn dock_engine(&self) -> DockEngine {
        self.dock.read().expect("dock read lock").clone()
    }

    pub fn batch_runner(&self) -> BatchRunner {
        self.batches.read().expect("batches read lock").clone()
    }

    /// Rebuilds the `DockEngine` and `BatchRunner` after a `Config.dock` update.
    pub fn refresh_dock_from_config(&self, cfg: &Config) {
        let engine = DockEngine::new(cfg.dock.clone());
        let runner = BatchRunner::new(engine.clone());
        if let Ok(mut g) = self.dock.write() {
            *g = engine;
        }
        if let Ok(mut g) = self.batches.write() {
            *g = runner;
        }
    }

    /// Saves `Config` to disk if persistence is enabled.
    pub fn save_config(&self, cfg: &Config) -> Result<()> {
        if self.persist_changes {
            cfg.save()?;
        }
        Ok(())
    }

    /// Saves `PersistentState` to disk if persistence is enabled.
    pub fn save_persistent(&self) {
        if !self.persist_changes {
            return;
        }
        if let Ok(guard) = self.persistent.read()
            && let Err(e) = guard.save()
        {
            warn!("failed to save persistent state: {e}");
        }
    }

    /// Broadcasts an SSE `update` kind (`"overview" | "dock" | "cdp" | "sessions" | "config"`).
    pub fn broadcast(&self, kind: &str) {
        let _ = self.sse_tx.send(kind.to_string());
    }

    pub fn set_updater_job_started(&self, action: &str) {
        if let Ok(mut j) = self.updater_job.lock() {
            *j = UpdaterJobState {
                running: true,
                action: action.to_string(),
                status: "running".to_string(),
                started_at: Utc::now().to_rfc3339(),
                finished_at: String::new(),
                message: format!("Running {action}..."),
                error: String::new(),
            };
        }
    }

    pub fn set_updater_job_finished(&self, ok: bool, message: String, error: String) {
        if let Ok(mut j) = self.updater_job.lock() {
            j.running = false;
            j.status = if ok { "ok".into() } else { "error".into() };
            j.finished_at = Utc::now().to_rfc3339();
            j.message = message;
            j.error = error;
        }
    }
}

/// Spawns the background polling loop that refreshes instances, RPC quotas/trajectories,
/// live sessions, optional CDP HUD sync, and broadcasts `"overview"` updates over SSE.
pub fn spawn_background_poller(
    state: Arc<HubState>,
    mut shutdown: watch::Receiver<bool>,
) -> tokio::task::JoinHandle<()> {
    tokio::spawn(async move {
        // Initial warm-up refresh.
        let _ = collect_overview(&state, true).await;
        state.broadcast("overview");

        loop {
            let interval_sec = state.config_snapshot().poll_interval_sec.clamp(5, 120);
            tokio::select! {
                _ = shutdown.changed() => {
                    if *shutdown.borrow() {
                        debug!("hub background poller shutting down");
                        break;
                    }
                }
                _ = tokio::time::sleep(Duration::from_secs(interval_sec)) => {
                    let ov = collect_overview(&state, true).await;
                    let cfg = state.config_snapshot();
                    if cfg.cdp.enabled && cfg.cdp.window_hud {
                        let hud_data = build_hud_payload_json(&ov, &cfg);
                        let _ = state.cdp.sync_all_detailed(&ov.instances, &hud_data).await;
                    }
                    state.broadcast("overview");
                }
            }
        }
    })
}

/// Builds a concise JSON payload pushed to the injected Shadow-DOM CDP HUD.
pub fn build_hud_payload_json(ov: &OverviewSnapshot, cfg: &Config) -> serde_json::Value {
    serde_json::json!({
        "position": cfg.cdp.hud_position,
        "currency": cfg.pricing.currency,
        "usdToCny": cfg.pricing.usd_to_cny,
        "todayUsd": ov.today_usd,
        "todayTokens": ov.today_tokens,
        "todaySavedUsd": ov.today_saved_usd,
        "accounts": ov.accounts,
        "liveSessions": ov.live_sessions,
        "dock": ov.dock,
    })
}
