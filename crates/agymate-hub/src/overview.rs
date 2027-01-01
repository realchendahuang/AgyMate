//! Overview aggregation, RPC quota/trajectory enrichment, account grouping, and quota recommendations.

use crate::state::HubState;
use agymate_cdp::TargetStatus;
use agymate_core::config::Config;
use agymate_core::state::{CachedAccountState, CachedBucket, RunwayEstimate};
use agymate_core::version::VERSION;
use agymate_dock::DockModeStatus;
use agymate_instances::{Instance, discover_all};
use agymate_ops::LiveSession;
use agymate_rpc::{ContextWindow, HubDaemonInfo, QuotaBucket, TrajectorySummary};
use agymate_telemetry::check_step_waiting_approval_in_dirs;
use chrono::Utc;
use futures_util::future::join_all;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::collections::BTreeMap;
use std::sync::Arc;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AccountSlotView {
    pub id: String,
    pub kind: String,
    pub label: String,
    pub running: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub: Option<agymate_instances::HubInfo>,
    pub cdp_port: u16,
    pub live_state: String,
    pub active_sessions: usize,
    pub version_stale: bool,
    pub runtime_stale: bool,
    pub app_version: String,
    pub recorded_app_version: String,
    pub runtime_version: String,
    pub host_keychain_linked: bool,
    pub account_mismatch: String,
    pub read_only_lifecycle: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AccountOverview {
    pub key: String,
    pub email: String,
    pub display_name: String,
    pub plan_name: String,
    pub tier_id: String,
    pub online_count: usize,
    pub live_state: String,
    pub active_sessions: usize,
    pub cached_quota: bool,
    pub buckets: Vec<QuotaBucket>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context: Option<ContextWindow>,
    pub today_usd: f64,
    pub today_tokens: i64,
    pub today_cache_hit_rate: f64,
    pub instances: Vec<AccountSlotView>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct OverviewDockSummary {
    pub enabled: bool,
    pub offload_mode: String,
    pub slot_overflow_policy: String,
    pub app_running: bool,
    pub effective_target: String,
    pub reason: String,
    pub slots_running: usize,
    pub slots_max: usize,
    pub slots_available: usize,
}

impl From<DockModeStatus> for OverviewDockSummary {
    fn from(ms: DockModeStatus) -> Self {
        Self {
            enabled: ms.offload_mode != "off",
            offload_mode: ms.offload_mode,
            slot_overflow_policy: ms.slot_overflow_policy,
            app_running: ms.app_running,
            effective_target: ms.effective_target,
            reason: ms.reason,
            slots_running: ms.slots_running,
            slots_max: ms.slots_max,
            slots_available: ms.slots_available,
        }
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct OverviewSnapshot {
    pub generated_at: String,
    pub version: String,
    pub config: Config,
    pub instances: Vec<Instance>,
    pub accounts: Vec<AccountOverview>,
    pub live_sessions: Vec<LiveSession>,
    pub cdp_targets: Vec<TargetStatus>,
    pub dock: OverviewDockSummary,
    pub today_usd: f64,
    pub today_tokens: i64,
    pub today_saved_usd: f64,
}

struct InstanceRpcResult {
    email: String,
    name: String,
    plan_name: String,
    tier_id: String,
    buckets: Vec<QuotaBucket>,
    trajectories: Vec<TrajectorySummary>,
    context: Option<ContextWindow>,
}

/// Collects a full overview snapshot, refreshing instances, RPC status/quotas/trajectories,
/// live sessions, and today's telemetry rollup.
pub async fn collect_overview(state: &Arc<HubState>, force_refresh: bool) -> OverviewSnapshot {
    if !force_refresh
        && let Ok(guard) = state.overview_cache.read()
        && let Some(cached) = guard.as_ref()
    {
        return cached.clone();
    }

    let cfg = state.config_snapshot();
    let cfg_for_disc = cfg.clone();
    let instances = tokio::task::spawn_blocking(move || discover_all(&cfg_for_disc))
        .await
        .unwrap_or_default();

    // Query live Connect-RPC endpoints concurrently for running instances with a hub daemon.
    let rpc_futs = instances.iter().map(|inst| {
        let rpc = state.rpc.clone();
        let inst_c = inst.clone();
        async move {
            let Some(ref hub) = inst_c.hub else {
                return (inst_c.id.clone(), None);
            };
            if !inst_c.running || hub.http_port == 0 {
                return (inst_c.id.clone(), None);
            }
            let daemon = HubDaemonInfo {
                pid: hub.pid,
                http_port: hub.http_port,
                https_port: hub.https_port,
                ls_version: hub.ls_version.clone(),
                csrf_token: hub.csrf_token.clone(),
            };
            let user_status = rpc.get_user_status(&daemon).await.ok();
            let email = user_status
                .as_ref()
                .map(|u| u.email.trim().to_string())
                .filter(|s| !s.is_empty())
                .unwrap_or_else(|| inst_c.email.clone());
            let email_key = if email.is_empty() {
                inst_c.id.clone()
            } else {
                email.clone()
            };
            let buckets = rpc
                .retrieve_quota_summary(&daemon, &email_key, None)
                .await
                .unwrap_or_default();
            let trajectories = rpc
                .get_all_trajectories(&daemon)
                .await
                .unwrap_or_default();
            let context = if let Some(first) = trajectories.first() {
                rpc.get_context_window(&daemon, &inst_c.id, &first.cascade_id, first.step_count)
                    .await
                    .ok()
                    .flatten()
            } else {
                None
            };
            let res = InstanceRpcResult {
                email,
                name: user_status.as_ref().map(|u| u.name.clone()).unwrap_or_default(),
                plan_name: user_status
                    .as_ref()
                    .map(|u| u.plan_name.clone())
                    .unwrap_or_default(),
                tier_id: user_status
                    .as_ref()
                    .map(|u| u.tier_id.clone())
                    .unwrap_or_default(),
                buckets,
                trajectories,
                context,
            };
            (inst_c.id.clone(), Some(res))
        }
    });

    let rpc_results: BTreeMap<String, InstanceRpcResult> = join_all(rpc_futs)
        .await
        .into_iter()
        .filter_map(|(id, res)| res.map(|r| (id, r)))
        .collect();

    // Update persistent quota history + account cache and reconcile live sessions.
    let now_unix = Utc::now().timestamp();
    {
        if let Ok(mut pst) = state.persistent.write() {
            for inst in &instances {
                if let Some(rpc_res) = rpc_results.get(&inst.id) {
                    let email_key = if !rpc_res.email.trim().is_empty() {
                        rpc_res.email.trim().to_ascii_lowercase()
                    } else if !inst.email.trim().is_empty() {
                        inst.email.trim().to_ascii_lowercase()
                    } else {
                        inst.id.to_ascii_lowercase()
                    };
                    if !rpc_res.email.trim().is_empty() {
                        pst.instance_accounts
                            .insert(inst.id.clone(), rpc_res.email.trim().to_string());
                    }
                    if !rpc_res.buckets.is_empty() {
                        for b in &rpc_res.buckets {
                            let bkey = format!(
                                "{email_key}:{}",
                                if b.bucket_id.is_empty() {
                                    &b.display_name
                                } else {
                                    &b.bucket_id
                                }
                            );
                            pst.record_quota_point(
                                &bkey,
                                b.remaining_fraction,
                                b.reset_unix,
                                now_unix,
                            );
                        }
                        pst.account_cache.insert(
                            email_key,
                            CachedAccountState {
                                email: rpc_res.email.clone(),
                                user_name: rpc_res.name.clone(),
                                plan_name: rpc_res.plan_name.clone(),
                                tier_id: rpc_res.tier_id.clone(),
                                buckets: rpc_res.buckets.iter().map(CachedBucket::from).collect(),
                                updated_at: now_unix,
                            },
                        );
                    }
                }
            }
        }
    }
    state.save_persistent();

    // Reconcile RPC trajectories into SessionTracker.
    for inst in &instances {
        if let Some(rpc_res) = rpc_results.get(&inst.id) {
            let dirs = inst.gemini_dirs.clone();
            state.sessions.reconcile_rpc(&inst.id, &rpc_res.trajectories, |cid| {
                check_step_waiting_approval_in_dirs(&dirs, cid)
            });
        }
    }

    let live_sessions = state.sessions.list_live();

    // Today's telemetry rollup (non-blocking thread).
    let telemetry = Arc::clone(&state.telemetry);
    let inst_for_tel = instances.clone();
    let mode_for_tel = cfg.pricing.mode.clone();
    let sub_for_tel = cfg.pricing.ultra_monthly_usd;
    let today_report = tokio::task::spawn_blocking(move || {
        telemetry.query_report_with_sub(
            &inst_for_tel,
            "today",
            &mode_for_tel,
            "all",
            "all",
            "all",
            sub_for_tel,
        )
    })
    .await
    .unwrap_or_default();

    let pst_snap = state.persistent.read().expect("persistent read").clone();

    // Group instances into accounts.
    let mut acct_map: BTreeMap<String, AccountOverview> = BTreeMap::new();
    for inst in &instances {
        let rpc_res = rpc_results.get(&inst.id);
        let email = rpc_res
            .map(|r| r.email.trim().to_string())
            .filter(|s| !s.is_empty())
            .or_else(|| {
                if !inst.email.trim().is_empty() {
                    Some(inst.email.trim().to_string())
                } else {
                    pst_snap.instance_accounts.get(&inst.id).cloned()
                }
            })
            .unwrap_or_default();
        let key = if !email.is_empty() {
            email.to_ascii_lowercase()
        } else {
            format!("instance:{}", inst.id)
        };
        let display_name = if !email.is_empty() {
            email.clone()
        } else {
            inst.name.clone()
        };

        let inst_live: Vec<&LiveSession> = live_sessions
            .iter()
            .filter(|s| s.instance_id == inst.id)
            .collect();
        let inst_active = inst_live
            .iter()
            .filter(|s| matches!(s.status.as_str(), "running" | "waiting_approval"))
            .count();
        let inst_live_state = if inst_live.iter().any(|s| s.status == "waiting_approval") {
            "waiting_approval".to_string()
        } else if inst_live.iter().any(|s| s.status == "running") {
            "running".to_string()
        } else {
            "idle".to_string()
        };

        let slot = AccountSlotView {
            id: inst.id.clone(),
            kind: inst.kind.clone(),
            label: inst.name.clone(),
            running: inst.running,
            hub: inst.hub.clone(),
            cdp_port: inst.cdp_port,
            live_state: inst_live_state.clone(),
            active_sessions: inst_active,
            version_stale: inst.version_stale,
            runtime_stale: inst.runtime_stale,
            app_version: inst.app_version.clone(),
            recorded_app_version: inst.last_app_version.clone(),
            runtime_version: inst.runtime_version.clone(),
            host_keychain_linked: inst.host_keychain_linked,
            account_mismatch: inst.account_mismatch.clone(),
            read_only_lifecycle: inst.read_only_lifecycle,
        };

        let entry = acct_map
            .entry(key.clone())
            .or_insert_with(|| AccountOverview {
                key: key.clone(),
                email: email.clone(),
                display_name,
                live_state: "idle".to_string(),
                ..Default::default()
            });

        if inst.running {
            entry.online_count += 1;
        }
        entry.active_sessions += inst_active;
        if inst_live_state == "waiting_approval"
            || (inst_live_state == "running" && entry.live_state != "waiting_approval")
        {
            entry.live_state = inst_live_state;
        }

        if let Some(r) = rpc_res {
            if !r.plan_name.is_empty() && entry.plan_name.is_empty() {
                entry.plan_name = r.plan_name.clone();
            }
            if !r.tier_id.is_empty() && entry.tier_id.is_empty() {
                entry.tier_id = r.tier_id.clone();
            }
            if !r.buckets.is_empty() {
                entry.cached_quota = false;
                entry.buckets = r
                    .buckets
                    .iter()
                    .cloned()
                    .map(|mut b| {
                        let bkey = format!(
                            "{key}:{}",
                            if b.bucket_id.is_empty() {
                                &b.display_name
                            } else {
                                &b.bucket_id
                            }
                        );
                        b.runway = Some(pst_snap.estimate_runway(
                            &bkey,
                            b.remaining_fraction,
                            b.reset_unix,
                        ));
                        b
                    })
                    .collect();
            }
            if r.context.is_some() && entry.context.is_none() {
                entry.context = r.context.clone();
            }
        }
        entry.instances.push(slot);
    }

    // Hydrate offline accounts from persistent account_cache and merge today's telemetry per account.
    for (key, acct) in acct_map.iter_mut() {
        if acct.buckets.is_empty()
            && let Some(cached) = pst_snap.account_cache.get(key)
        {
            acct.cached_quota = true;
            if acct.plan_name.is_empty() {
                acct.plan_name = cached.plan_name.clone();
            }
            if acct.tier_id.is_empty() {
                acct.tier_id = cached.tier_id.clone();
            }
            acct.buckets = cached
                .buckets
                .iter()
                .map(|cb| QuotaBucket {
                    group_name: cb.group_name.clone(),
                    bucket_id: cb.bucket_id.clone(),
                    display_name: cb.display_name.clone(),
                    description: cb.description.clone(),
                    window: cb.window.clone(),
                    disabled: cb.disabled,
                    remaining_fraction: cb.remaining_fraction,
                    remaining_pct: cb.remaining_pct,
                    reset_time: cb.reset_time.clone(),
                    reset_unix: cb.reset_unix,
                    runway: Some(RunwayEstimate::default()),
                })
                .collect();
        }
        if let Some(agg) = today_report
            .by_account
            .iter()
            .find(|a| a.account.eq_ignore_ascii_case(&acct.email))
        {
            acct.today_usd = agg.total_usd;
            acct.today_tokens = agg.total_tokens;
            acct.today_cache_hit_rate = agg.cache_rate;
        }
    }

    let dock_status: OverviewDockSummary = state.dock_engine().mode_status().into();

    let snapshot = OverviewSnapshot {
        generated_at: Utc::now().to_rfc3339(),
        version: VERSION.to_string(),
        config: cfg.masked_copy(),
        instances,
        accounts: acct_map.into_values().collect(),
        live_sessions,
        cdp_targets: state.cdp.cached_targets(),
        dock: dock_status,
        today_usd: today_report.summary.total_usd,
        today_tokens: today_report.summary.total_tokens,
        today_saved_usd: today_report.summary.saved_by_cache_usd,
    };

    if let Ok(mut guard) = state.overview_cache.write() {
        *guard = Some(snapshot.clone());
    }
    snapshot
}

/// Computes the best account/instance recommendation for a quota pool (`auto | gemini | claude`).
pub fn recommend_quota(ov: &OverviewSnapshot, pool: &str) -> Value {
    let pool_norm = match pool.trim().to_ascii_lowercase().as_str() {
        "gemini" => "gemini",
        "claude" => "claude",
        _ => "auto",
    };

    let mut online_candidates: Vec<Value> = Vec::new();
    let mut standby_candidates: Vec<Value> = Vec::new();

    for acct in &ov.accounts {
        let matching_buckets: Vec<&QuotaBucket> = acct
            .buckets
            .iter()
            .filter(|b| !b.disabled && bucket_matches_pool(b, pool_norm))
            .collect();
        let active_buckets = if matching_buckets.is_empty() {
            acct.buckets.iter().filter(|b| !b.disabled).collect::<Vec<_>>()
        } else {
            matching_buckets
        };
        let (min_pct, window_name) = active_buckets
            .iter()
            .min_by(|a, b| a.remaining_pct.total_cmp(&b.remaining_pct))
            .map(|b| (b.remaining_pct, b.display_name.clone()))
            .unwrap_or((100.0, pool_norm.to_string()));

        let running_slot = acct
            .instances
            .iter()
            .find(|s| s.running && s.account_mismatch.is_empty());
        let any_slot = acct
            .instances
            .iter()
            .find(|s| s.account_mismatch.is_empty());

        if let Some(slot) = running_slot {
            online_candidates.push(json!({
                "instanceId": slot.id,
                "email": acct.email,
                "displayName": acct.display_name,
                "planName": acct.plan_name,
                "remainingPct": min_pct,
                "windowName": window_name,
                "pool": pool_norm,
                "running": true,
            }));
        } else if let Some(slot) = any_slot {
            standby_candidates.push(json!({
                "instanceId": slot.id,
                "email": acct.email,
                "displayName": acct.display_name,
                "planName": acct.plan_name,
                "remainingPct": min_pct,
                "windowName": window_name,
                "pool": pool_norm,
                "running": false,
            }));
        }
    }

    online_candidates.sort_by(|a, b| {
        b["remainingPct"]
            .as_f64()
            .unwrap_or(0.0)
            .total_cmp(&a["remainingPct"].as_f64().unwrap_or(0.0))
    });
    standby_candidates.sort_by(|a, b| {
        b["remainingPct"]
            .as_f64()
            .unwrap_or(0.0)
            .total_cmp(&a["remainingPct"].as_f64().unwrap_or(0.0))
    });

    if let Some(best) = online_candidates.first() {
        json!({
            "ok": true,
            "pool": pool_norm,
            "instanceId": best["instanceId"],
            "email": best["email"],
            "displayName": best["displayName"],
            "remainingPct": best["remainingPct"],
            "windowName": best["windowName"],
            "running": true,
            "candidates": online_candidates,
            "standbyCandidates": standby_candidates,
        })
    } else {
        json!({
            "ok": false,
            "pool": pool_norm,
            "reason": "no online instance with quota available",
            "candidates": online_candidates,
            "standbyCandidates": standby_candidates,
        })
    }
}

fn bucket_matches_pool(b: &QuotaBucket, pool: &str) -> bool {
    if pool == "auto" {
        return true;
    }
    let hay = format!(
        "{} {} {}",
        b.group_name.to_ascii_lowercase(),
        b.bucket_id.to_ascii_lowercase(),
        b.display_name.to_ascii_lowercase()
    );
    match pool {
        "gemini" => hay.contains("gemini") || hay.contains("neon") || hay.contains("flash"),
        "claude" => hay.contains("claude") || hay.contains("opus") || hay.contains("sonnet"),
        _ => true,
    }
}
