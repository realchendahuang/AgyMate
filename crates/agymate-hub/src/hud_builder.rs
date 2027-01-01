//! Per-instance CDP Shadow-DOM HUD payload assembly and incremental synchronization.
//! Builds the complete `HUDData` JSON expected by `crates/agymate-cdp/assets/hud.js`
//! (topbar capsule, composer ring + TPS, and 4-tab floating popover).

use crate::overview::{AccountOverview, OverviewSnapshot};
use crate::state::HubState;
use agymate_cdp::{HudPayload, TargetStatus};
use agymate_core::config::PricingConfig;
use agymate_instances::Instance;
use agymate_rpc::{ContextWindow, QuotaBucket};
use agymate_telemetry::{ConversationDetail, HeatmapDay, InstAggregate, TelemetryReport};
use chrono::Utc;
use serde_json::{Value, json};
use std::collections::HashMap;
use std::sync::Arc;

/// Synchronizes per-instance rich `HUDData` payloads across all reachable Antigravity CDP targets.
pub async fn sync_cdp_hud(state: &Arc<HubState>, ov: &OverviewSnapshot) -> Vec<TargetStatus> {
    let cfg = state.config_snapshot();
    if !cfg.cdp.enabled || !cfg.cdp.window_hud {
        return Vec::new();
    }

    let instances = ov.instances.clone();
    if instances.is_empty() {
        return Vec::new();
    }

    // Gather today's telemetry report & 12-week heatmap in a single blocking pass.
    let tel = Arc::clone(&state.telemetry);
    let inst_tel = instances.clone();
    let mode_tel = cfg.pricing.mode.clone();
    let sub_tel = cfg.pricing.ultra_monthly_usd;
    let (today_report, heatmap_days, speed_map) = tokio::task::spawn_blocking(move || {
        let rep = tel.query_report_with_sub(
            &inst_tel,
            "today",
            &mode_tel,
            "all",
            "all",
            "all",
            sub_tel,
        );
        let heat = tel.heatmap(&inst_tel, "all", &mode_tel, 12);
        let speeds = tel.summarize_latest_by_cascade(&inst_tel, "all");
        (rep, heat, speeds)
    })
    .await
    .unwrap_or_default();

    // Collect active cascade details per instance (bounded to active cascades).
    let mut active_cascades: Vec<(String, String)> = Vec::new();
    for inst in &instances {
        if let Some(cid) = resolve_active_cascade_id(ov, inst) {
            active_cascades.push((inst.id.clone(), cid));
        }
    }
    let tel2 = Arc::clone(&state.telemetry);
    let inst_tel2 = instances.clone();
    let mode_tel2 = cfg.pricing.mode.clone();
    let detail_map: HashMap<String, ConversationDetail> = tokio::task::spawn_blocking(move || {
        let mut map = HashMap::new();
        for (inst_id, cid) in active_cascades {
            let detail = tel2.conversation_detail(&inst_tel2, &inst_id, &cid, &mode_tel2);
            if !detail.cascade_id.is_empty() || !detail.turns.is_empty() {
                map.insert(inst_id, detail);
            }
        }
        map
    })
    .await
    .unwrap_or_default();

    let pst_snap = state.persistent.read().expect("persistent read").clone();
    let by_inst_today: HashMap<String, &InstAggregate> = today_report
        .by_instance
        .iter()
        .map(|a| (a.instance_id.clone(), a))
        .collect();

    // Pre-build multi-account strip shared across windows.
    let base_accounts = build_hud_accounts(ov);
    let heat_json = build_hud_heatmap(&heatmap_days);

    // Pre-build per-instance JSON payloads.
    let mut per_inst: HashMap<String, HudPayload> = HashMap::with_capacity(instances.len());
    for inst in &instances {
        let acct = find_account_for_instance(ov, &inst.id);
        let today_agg = resolve_today_agg(inst, &by_inst_today, &today_report);
        let detail = detail_map.get(&inst.id);
        let active_cid = resolve_active_cascade_id(ov, inst);
        let speed_fallback = active_cid.as_deref().and_then(|c| speed_map.get(c));

        let payload = build_instance_hud_json(
            state,
            ov,
            inst,
            acct,
            today_agg,
            today_report.summary.saved_by_cache_usd,
            detail,
            speed_fallback,
            &base_accounts,
            &heat_json,
            &pst_snap,
        );
        per_inst.insert(inst.id.clone(), HudPayload::new(payload));
    }

    state
        .cdp
        .sync_all_with_builder(&instances, |inst| {
            per_inst
                .get(&inst.id)
                .cloned()
                .unwrap_or_else(|| HudPayload::new(json!({})))
        })
        .await
}

#[allow(clippy::too_many_arguments)]
fn build_instance_hud_json(
    state: &HubState,
    ov: &OverviewSnapshot,
    inst: &Instance,
    acct: Option<&AccountOverview>,
    today_agg: Option<&InstAggregate>,
    today_saved_usd: f64,
    detail: Option<&ConversationDetail>,
    speed: Option<&agymate_telemetry::CascadeSpeedSummary>,
    base_accounts: &[Value],
    heat_json: &[Value],
    pst: &agymate_core::PersistentState,
) -> Value {
    let cfg = state.config_snapshot();
    let now = Utc::now().timestamp();
    let badge = match inst.kind.as_str() {
        "main" => "主窗口".to_string(),
        "ide" => "IDE".to_string(),
        _ => inst.name.clone(),
    };
    let account = acct
        .map(|a| a.email.clone())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| inst.email.clone());
    let plan_name = acct
        .map(|a| localize_plan_name(&a.plan_name, &a.tier_id))
        .unwrap_or_default();

    let slot = acct.and_then(|a| a.instances.iter().find(|s| s.id == inst.id));
    let live_state = slot
        .map(|s| s.live_state.as_str())
        .unwrap_or("idle");
    let state_label = match live_state {
        "running" => "运行中",
        "waiting_approval" => "等待确认",
        "error" => "异常",
        _ => "空闲",
    };

    let ctx_win: Option<&ContextWindow> = acct.and_then(|a| a.context.as_ref());
    let active_cid = resolve_active_cascade_id(ov, inst).unwrap_or_default();
    let active_title = detail
        .map(|d| d.title.clone())
        .filter(|s| !s.is_empty())
        .or_else(|| {
            ov.live_sessions
                .iter()
                .find(|s| s.instance_id == inst.id && !s.workspace.is_empty())
                .map(|s| s.workspace.clone())
        })
        .unwrap_or_default();
    let active_model = ctx_win
        .map(|c| c.model.clone())
        .filter(|s| !s.is_empty())
        .or_else(|| detail.map(|d| d.model_name.clone()))
        .unwrap_or_default();

    // Buckets & primary quota
    let buckets = acct.map(|a| a.buckets.as_slice()).unwrap_or(&[]);
    let cached_quota = acct.map(|a| a.cached_quota).unwrap_or(false);
    let acct_key = acct
        .map(|a| a.key.as_str())
        .unwrap_or(inst.id.as_str());
    let hud_buckets: Vec<Value> = buckets
        .iter()
        .map(|b| build_hud_bucket(b, acct_key, pst, now))
        .collect();
    let (quota_label, quota_pct, burn_hint) = pick_primary_quota(buckets, &active_model);

    // Context window
    let mut ctx_used = ctx_win.map(|c| c.estimated_tokens_used as i64).unwrap_or(0);
    let mut ctx_max = ctx_win.map(|c| c.max_context_tokens as i64).unwrap_or(0);
    let mut ctx_pct = ctx_win.map(|c| c.pct).unwrap_or(0.0);
    let checkpoint_index: i64 = ctx_win
        .map(|c| if c.checkpoint_index > 0 { c.checkpoint_index as i64 } else { -1 })
        .unwrap_or(-1);
    let truncation_reason = ctx_win
        .map(|c| c.truncation_reason.clone())
        .unwrap_or_default();
    let breakdown: Vec<Value> = ctx_win
        .map(|c| {
            c.breakdown
                .iter()
                .map(|g| json!({ "key": g.name, "name": g.name, "tokens": g.tokens }))
                .collect()
        })
        .unwrap_or_default();

    // Fallback context from telemetry detail when RPC ContextWindow isn't active yet
    if ctx_used == 0
        && let Some(d) = detail
        && let Some(last) = d.turns.last()
    {
        ctx_used = last.prompt_tokens;
        if ctx_max == 0 && ctx_used > 0 {
            ctx_max = 1_000_000;
            ctx_pct = ((ctx_used as f64) / (ctx_max as f64) * 1000.0).round() / 10.0;
        }
    }

    // Today's cost & tokens
    let today_usd = today_agg.map(|a| a.total_usd).unwrap_or(ov.today_usd);
    let today_tokens = today_agg.map(|a| a.total_tokens).unwrap_or(ov.today_tokens);
    let cache_hit_rate = today_agg
        .map(|a| a.cache_rate)
        .or_else(|| detail.map(|d| d.cache_hit_pct))
        .unwrap_or(0.0);
    let cur_sym = if cfg.pricing.currency.eq_ignore_ascii_case("CNY") {
        "¥"
    } else {
        "$"
    };

    // Speed metrics (TPS / TTFT)
    let last_tps = detail
        .map(|d| d.last_tps)
        .filter(|&v| v > 0.0)
        .or_else(|| speed.map(|s| s.last_tps))
        .unwrap_or(0.0);
    let avg_tps = detail
        .map(|d| d.avg_tps)
        .filter(|&v| v > 0.0)
        .or_else(|| speed.map(|s| s.avg_tps))
        .unwrap_or(0.0);
    let peak_tps = detail
        .map(|d| d.peak_tps)
        .filter(|&v| v > 0.0)
        .or_else(|| speed.map(|s| s.peak_tps))
        .unwrap_or(0.0);
    let last_ttft_ms = detail
        .map(|d| d.last_ttft_ms)
        .filter(|&v| v > 0)
        .or_else(|| speed.map(|s| s.last_ttft_ms))
        .unwrap_or(0);
    let last_prefill_tps = detail
        .map(|d| d.last_prefill_tps)
        .filter(|&v| v > 0.0)
        .or_else(|| speed.map(|s| s.last_prefill_tps))
        .unwrap_or(0.0);
    let last_output_tokens = detail
        .map(|d| d.last_output_tokens)
        .filter(|&v| v > 0)
        .or_else(|| speed.map(|s| s.last_output_tokens))
        .unwrap_or(0);

    // Forensics & recent turns
    let forensics = detail.and_then(|d| d.forensics.as_ref());
    let context_health = forensics
        .map(|f| f.health_grade.clone())
        .unwrap_or_default();
    let compact_hint = forensics
        .filter(|f| f.compact_recommended)
        .map(|f| f.compact_reason.clone())
        .unwrap_or_default();
    let spike_count = forensics.map(|f| f.spike_count).unwrap_or(0);
    let cache_bust_count = forensics.map(|f| f.cache_bust_count).unwrap_or(0);
    let wasted_label = forensics
        .filter(|f| f.estimated_wasted_usd >= 0.01)
        .map(|f| format_money(f.estimated_wasted_usd, &cfg.pricing))
        .unwrap_or_default();

    let recent_turns: Vec<Value> = detail
        .map(|d| {
            let start = d.turns.len().saturating_sub(24);
            d.turns[start..]
                .iter()
                .map(|t| {
                    json!({
                        "turn": t.turn,
                        "timeStr": t.time_str,
                        "model": t.model_name,
                        "promptTokens": t.prompt_tokens,
                        "contextDelta": t.context_delta,
                        "outputTokens": t.output_tokens,
                        "thinkingTokens": t.thinking_tokens,
                        "responseTokens": t.response_tokens,
                        "ttftMs": t.ttft_ms,
                        "streamMs": t.stream_ms,
                        "tps": t.tps,
                        "prefillTps": t.prefill_tps,
                        "cacheHitPct": t.cache_hit_pct,
                        "compacted": t.compacted,
                        "spike": t.spike,
                        "cacheBust": t.cache_bust,
                        "cacheBustReason": t.cache_bust_reason,
                        "userSnippet": t.user_snippet,
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    // Mark current account active in multi-account strip
    let accounts_for_win: Vec<Value> = base_accounts
        .iter()
        .map(|a| {
            let mut obj = a.clone();
            if let Some(m) = obj.as_object_mut() {
                let is_this = !account.is_empty()
                    && m.get("email")
                        .and_then(Value::as_str)
                        .is_some_and(|e| e.eq_ignore_ascii_case(&account));
                m.insert("active".into(), Value::Bool(is_this));
            }
            obj
        })
        .collect();

    let mut cascade_contexts = serde_json::Map::new();
    if !active_cid.is_empty() && (ctx_used > 0 || last_tps > 0.0) {
        cascade_contexts.insert(
            active_cid.clone(),
            json!({
                "cascadeId": active_cid,
                "title": active_title,
                "model": active_model,
                "used": ctx_used,
                "max": ctx_max,
                "pct": ctx_pct,
                "compacted": checkpoint_index >= 0,
                "checkpointIndex": checkpoint_index,
                "truncationReason": truncation_reason,
                "lastTps": last_tps,
                "lastTtftMs": last_ttft_ms,
                "lastPrefillTps": last_prefill_tps,
                "lastOutputTokens": last_output_tokens,
                "cacheHitRate": cache_hit_rate,
                "breakdown": breakdown,
            }),
        );
    }

    json!({
        "instanceId": inst.id,
        "lang": cfg.language,
        "badge": badge,
        "account": account,
        "accountCount": ov.accounts.len(),
        "planName": plan_name,
        "state": live_state,
        "stateLabel": state_label,
        "position": cfg.cdp.hud_position,
        "hubUrl": format!("http://{}", state.listen_addr),
        "hubToken": state.hub_token,
        "activeCascadeId": active_cid,
        "activeTitle": active_title,
        "activeModel": active_model,
        "burnHint": burn_hint,
        "cachedQuota": cached_quota,
        "compacted": checkpoint_index >= 0,
        "checkpointIndex": checkpoint_index,
        "truncationReason": truncation_reason,
        "contextUsed": ctx_used,
        "contextMax": ctx_max,
        "contextPct": ctx_pct,
        "contextWarnPct": cfg.context_warn_pct,
        "contextHealth": context_health,
        "compactHint": compact_hint,
        "spikeCount": spike_count,
        "cacheBustCount": cache_bust_count,
        "wastedLabel": wasted_label,
        "quotaLabel": quota_label,
        "quotaPct": quota_pct,
        "todayCostLabel": format_money(today_usd, &cfg.pricing),
        "currencySymbol": cur_sym,
        "todayTokens": today_tokens,
        "cacheHitRate": cache_hit_rate,
        "cacheSavedLabel": if today_saved_usd >= 0.01 { format_money(today_saved_usd, &cfg.pricing) } else { String::new() },
        "lastTps": last_tps,
        "avgTps": avg_tps,
        "peakTps": peak_tps,
        "lastTtftMs": last_ttft_ms,
        "lastPrefillTps": last_prefill_tps,
        "lastOutputTokens": last_output_tokens,
        "buckets": hud_buckets,
        "breakdown": breakdown,
        "cascadeContexts": cascade_contexts,
        "recentTurns": recent_turns,
        "accounts": accounts_for_win,
        "heatmap": heat_json,
    })
}

fn find_account_for_instance<'a>(
    ov: &'a OverviewSnapshot,
    inst_id: &str,
) -> Option<&'a AccountOverview> {
    ov.accounts
        .iter()
        .find(|a| a.instances.iter().any(|s| s.id == inst_id))
}

fn resolve_today_agg<'a>(
    inst: &Instance,
    by_inst: &HashMap<String, &'a InstAggregate>,
    today_report: &'a TelemetryReport,
) -> Option<&'a InstAggregate> {
    if let Some(agg) = by_inst.get(&inst.id)
        && (agg.calls > 0 || inst.kind != "ide")
    {
        return Some(*agg);
    }
    if inst.kind == "ide"
        && let Some(main_agg) = by_inst.get("main")
    {
        return Some(*main_agg);
    }
    let _ = today_report;
    by_inst.get(&inst.id).copied()
}

fn resolve_active_cascade_id(ov: &OverviewSnapshot, inst: &Instance) -> Option<String> {
    if let Some(acct) = find_account_for_instance(ov, &inst.id)
        && let Some(ctx) = &acct.context
        && !ctx.cascade_id.trim().is_empty()
    {
        return Some(ctx.cascade_id.clone());
    }
    ov.live_sessions
        .iter()
        .find(|s| s.instance_id == inst.id && !s.cascade_id.trim().is_empty())
        .map(|s| s.cascade_id.clone())
}

fn build_hud_bucket(
    b: &QuotaBucket,
    acct_key: &str,
    pst: &agymate_core::PersistentState,
    now: i64,
) -> Value {
    let reset_left = format_reset_countdown(b.reset_unix, now);
    let runway = b.runway.as_ref();
    let burn_pct = runway.map(|r| r.burn_pct_per_hour).unwrap_or(0.0);
    let runway_secs = runway.and_then(|r| r.runway_seconds);
    let exhausts = runway.map(|r| r.will_exhaust_before_reset).unwrap_or(false);
    let hours_until_empty = runway_secs.map(|s| (s as f64) / 3600.0).unwrap_or(0.0);
    let mins_until_empty = runway_secs.map(|s| (s / 60).max(0)).unwrap_or(0);
    let burn_hint = if exhausts && mins_until_empty > 0 {
        format!("约 {} 耗尽", format_duration_short(runway_secs.unwrap_or(0)))
    } else if !reset_left.is_empty() {
        format!("{reset_left} 重置")
    } else {
        String::new()
    };

    let hist_key = format!(
        "{}:{}",
        acct_key.to_ascii_lowercase(),
        if b.bucket_id.is_empty() {
            &b.display_name
        } else {
            &b.bucket_id
        }
    );
    let trend: Vec<f64> = pst
        .quota_history
        .get(&hist_key)
        .map(|pts| {
            let start = pts.len().saturating_sub(24);
            pts[start..]
                .iter()
                .map(|p| (p.remaining * 1000.0).round() / 10.0)
                .collect()
        })
        .unwrap_or_default();

    let name = if b.display_name.is_empty() {
        b.bucket_id.clone()
    } else {
        b.display_name.clone()
    };

    json!({
        "id": b.bucket_id,
        "name": name,
        "group": b.group_name,
        "window": b.window,
        "description": b.description,
        "disabled": b.disabled,
        "pct": b.remaining_pct,
        "resetLeft": reset_left,
        "burnHint": burn_hint,
        "burnPctPerHour": burn_pct,
        "hoursUntilEmpty": hours_until_empty,
        "minutesUntilEmpty": mins_until_empty,
        "exhaustsBeforeReset": exhausts,
        "trend": trend,
    })
}

fn pick_primary_quota(buckets: &[QuotaBucket], active_model: &str) -> (String, f64, String) {
    let active: Vec<&QuotaBucket> = buckets.iter().filter(|b| !b.disabled).collect();
    if active.is_empty() {
        return (String::new(), -1.0, String::new());
    }
    let model_lower = active_model.to_ascii_lowercase();
    let preferred = if model_lower.contains("claude") || model_lower.contains("sonnet") || model_lower.contains("opus") {
        active.iter().copied().find(|b| {
            b.group_name.to_ascii_lowercase().contains("claude")
                || b.display_name.to_ascii_lowercase().contains("claude")
        })
    } else if model_lower.contains("gemini") || model_lower.contains("neon") || model_lower.contains("argon") {
        active.iter().copied().find(|b| {
            b.group_name.to_ascii_lowercase().contains("gemini")
                || b.display_name.to_ascii_lowercase().contains("gemini")
        })
    } else {
        None
    };

    let chosen = preferred.unwrap_or_else(|| {
        active
            .iter()
            .copied()
            .min_by(|a, b| {
                a.remaining_pct
                    .partial_cmp(&b.remaining_pct)
                    .unwrap_or(std::cmp::Ordering::Equal)
            })
            .unwrap()
    });

    let label = if !chosen.display_name.is_empty() {
        chosen.display_name.clone()
    } else {
        chosen.group_name.clone()
    };
    let now = Utc::now().timestamp();
    let reset_left = format_reset_countdown(chosen.reset_unix, now);
    let burn_hint = if let Some(r) = &chosen.runway
        && r.will_exhaust_before_reset
        && let Some(secs) = r.runway_seconds
    {
        format!("约 {} 耗尽", format_duration_short(secs))
    } else if !reset_left.is_empty() {
        format!("{reset_left} 后重置")
    } else {
        String::new()
    };
    (label, chosen.remaining_pct, burn_hint)
}

fn build_hud_accounts(ov: &OverviewSnapshot) -> Vec<Value> {
    ov.accounts
        .iter()
        .map(|a| {
            let tightest = a
                .buckets
                .iter()
                .filter(|b| !b.disabled)
                .map(|b| b.remaining_pct)
                .reduce(f64::min)
                .unwrap_or(-1.0);
            json!({
                "email": if a.email.is_empty() { a.display_name.clone() } else { a.email.clone() },
                "planName": localize_plan_name(&a.plan_name, &a.tier_id),
                "tightestPct": tightest,
                "active": false,
                "runningSlots": a.online_count,
            })
        })
        .collect()
}

fn build_hud_heatmap(days: &[HeatmapDay]) -> Vec<Value> {
    days.iter()
        .map(|d| {
            json!({
                "date": d.date,
                "tokens": d.tokens,
                "calls": d.calls,
                "usd": d.cost_usd,
                "level": d.level,
            })
        })
        .collect()
}

fn localize_plan_name(plan_name: &str, tier_id: &str) -> String {
    let raw = if !plan_name.trim().is_empty() {
        plan_name.trim()
    } else {
        tier_id.trim()
    };
    let lower = raw.to_ascii_lowercase();
    if lower.contains("ultra") {
        "Ultra".to_string()
    } else if lower.contains("pro") {
        "Pro".to_string()
    } else if lower.contains("free") {
        "Free".to_string()
    } else {
        raw.to_string()
    }
}

fn format_money(usd: f64, pricing: &PricingConfig) -> String {
    if pricing.currency.eq_ignore_ascii_case("CNY") {
        let rate = if pricing.usd_to_cny > 0.0 {
            pricing.usd_to_cny
        } else {
            7.20
        };
        format!("¥{:.2}", usd.max(0.0) * rate)
    } else {
        format!("${:.2}", usd.max(0.0))
    }
}

fn format_reset_countdown(reset_unix: i64, now: i64) -> String {
    if reset_unix <= now {
        return String::new();
    }
    format_duration_short(reset_unix - now)
}

fn format_duration_short(secs: i64) -> String {
    let s = secs.max(0);
    let days = s / 86_400;
    let hours = (s % 86_400) / 3600;
    let mins = (s % 3600) / 60;
    if days > 0 {
        format!("{days}d {hours}h")
    } else if hours > 0 {
        format!("{hours}h {mins}m")
    } else {
        format!("{}m", mins.max(1))
    }
}
