//! Live Hub data models, formatting utilities, and async loopback fetch/mutation client.
//! All models use `#[serde(default)]` and gracefully degrade when the local Hub is offline.

use crate::i18n::Lang;
use crate::state::{AppState, Currency, PricingMode, TelemetryPreset};
use agymate_core::Config;
use agymate_core::hubclient::HubClient;
use chrono::Utc;
use nsh_core::prelude::spawn;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::collections::BTreeMap;

// ---------------------------------------------------------------------------
// Hub API Data Models
// ---------------------------------------------------------------------------

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BucketRunwayNested {
    pub burn_pct_per_hour: f64,
    pub runway_seconds: Option<i64>,
    pub will_exhaust_before_reset: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct QuotaBucketItem {
    pub group_name: String,
    pub bucket_id: String,
    pub display_name: String,
    pub window: String,
    pub remaining_fraction: f64,
    pub remaining_pct: f64,
    pub reset_time: String,
    pub reset_unix: i64,
    pub burn_pct_per_hour: f64,
    pub runway_seconds: Option<i64>,
    pub will_exhaust_before_reset: bool,
    pub runway: Option<BucketRunwayNested>,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct InstanceItem {
    pub id: String,
    pub name: String,
    pub kind: String,
    #[serde(alias = "email")]
    pub account: String,
    pub running: bool,
    pub live_state: String,
    pub active_sessions: usize,
    pub today_calls: usize,
    pub today_tokens: i64,
    pub today_usd: f64,
    pub today_cache_hit_rate: f64,
    pub cdp_port: u16,
    pub account_mismatch: String,
    pub runtime_stale: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AccountItem {
    pub key: String,
    pub email: String,
    pub display_name: String,
    pub plan_name: String,
    pub live_state: String,
    pub online_count: usize,
    pub total_slots: usize,
    pub active_sessions: usize,
    pub cached_quota: bool,
    pub buckets: Vec<QuotaBucketItem>,
    pub today_calls: usize,
    pub today_tokens: i64,
    pub today_usd: f64,
    pub today_cache_hit_rate: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TodaySummaryData {
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub cache_hit_rate: f64,
    pub total_usd: f64,
    pub saved_by_cache_usd: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BurnRateData {
    pub tokens_per_min: f64,
    pub usd_per_hour: f64,
    pub calls15m: usize,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MonthRoiData {
    pub main_month_usd: f64,
    pub all_month_usd: f64,
    pub sub_usd: f64,
    pub roi_multiple: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct LiveSessionItem {
    pub instance_id: String,
    pub cascade_id: String,
    pub title: String,
    pub workspace: String,
    pub state: String,
    pub step_count: usize,
    pub context_pct: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct OverviewData {
    pub version: String,
    pub updated_at: i64,
    pub accounts: Vec<AccountItem>,
    pub instances: Vec<InstanceItem>,
    pub today_summary: TodaySummaryData,
    pub today_usd: f64,
    pub today_tokens: i64,
    pub today_saved_usd: f64,
    pub burn_rate15m: BurnRateData,
    pub month_roi: MonthRoiData,
    pub live_sessions: Vec<LiveSessionItem>,
    pub doctor_counts: BTreeMap<String, usize>,
    pub dock: Option<DockData>,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecommendationItem {
    pub account_email: String,
    pub instance_id: String,
    pub reason: String,
    pub min_remaining_pct: f64,
    pub standby: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ModelBreakdownItem {
    pub model_name: String,
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub total_usd: f64,
    pub share_pct: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct WorkspaceCostItem {
    pub workspace: String,
    pub name: String,
    pub calls: usize,
    pub sessions: usize,
    pub total_tokens: i64,
    pub cache_rate: f64,
    pub total_usd: f64,
    pub saved_usd: f64,
    pub share_pct: f64,
    pub top_model: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TrendPointItem {
    pub key: String,
    pub label: String,
    pub calls: usize,
    pub total_usd: f64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TelemetryData {
    pub preset: String,
    pub mode: String,
    pub summary: TodaySummaryData,
    pub burn_rate15m: BurnRateData,
    pub by_model: Vec<ModelBreakdownItem>,
    pub by_workspace: Vec<WorkspaceCostItem>,
    pub trend: Vec<TrendPointItem>,
    pub month_roi: MonthRoiData,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionHitItem {
    pub instance_id: String,
    pub account: String,
    pub cascade_id: String,
    pub title: String,
    pub workspace: String,
    pub status: String,
    pub step_count: usize,
    pub total_tokens: i64,
    pub context_pct: f64,
    pub health_grade: String,
    pub modified_at: String,
    pub snippet: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ForensicsHighlight {
    pub kind: String,
    pub label: String,
    pub detail: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionDetailData {
    pub instance_id: String,
    pub cascade_id: String,
    pub title: String,
    pub workspace: String,
    pub step_count: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub context_used_pct: f64,
    pub cache_hit_rate: f64,
    pub health_grade: String,
    pub forensics: Vec<ForensicsHighlight>,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DockTaskItem {
    #[serde(alias = "task_id")]
    pub task_id: String,
    #[serde(alias = "conv_title")]
    pub conv_title: String,
    pub dir: String,
    pub status: String,
    #[serde(alias = "app_state")]
    pub app_state: String,
    pub model: String,
    #[serde(alias = "elapsed_sec")]
    pub elapsed_sec: u64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DockModeStatusNested {
    pub offload_mode: String,
    pub slot_overflow_policy: String,
    pub app_running: bool,
    pub slots_running: usize,
    pub slots_max: usize,
    pub slots_available: usize,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DockData {
    pub enabled: bool,
    pub offload_mode: String,
    pub slot_overflow_policy: String,
    pub max_running: usize,
    pub slots_running: usize,
    pub slots_available: usize,
    pub mode_status: Option<DockModeStatusNested>,
    pub running_tasks: Vec<DockTaskItem>,
    pub queued_tasks: Vec<DockTaskItem>,
    pub recent_tasks: Vec<DockTaskItem>,
    pub last_check_error: String,
}

impl DockData {
    pub fn normalize(mut self) -> Self {
        if let Some(ms) = self.mode_status.clone() {
            if self.offload_mode.is_empty() {
                self.offload_mode = ms.offload_mode;
            }
            if self.slot_overflow_policy.is_empty() {
                self.slot_overflow_policy = ms.slot_overflow_policy;
            }
            if self.max_running == 0 {
                self.max_running = ms.slots_max;
            }
            self.slots_running = ms.slots_running;
            self.slots_available = ms.slots_available;
            self.enabled = self.offload_mode != "off";
        }
        if self.max_running == 0 {
            self.max_running = 15;
        }
        self
    }
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct GuardianAuditItem {
    pub timestamp: String,
    pub conv_title: String,
    pub action: String,
    pub reason: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct GuardianStatusData {
    #[serde(alias = "launchAgentInstalled")]
    pub installed: bool,
    pub running: bool,
    pub pid: u32,
    pub mode: String,
    pub approved_count: usize,
    #[serde(alias = "blockedCount")]
    pub pending_count: usize,
    pub recent_audit: Vec<GuardianAuditItem>,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct LocalSkillItem {
    pub name: String,
    pub visible_in_gemini_app: bool,
    pub in_agents_dir: bool,
    pub isolated_anti_recursion: bool,
    pub source: String,
    pub path: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DoctorCheckItem {
    pub id: String,
    #[serde(alias = "name")]
    pub title: String,
    pub status: String, // ok | warn | error
    pub summary: String,
    pub detail: String,
    pub fixable: bool,
    #[serde(alias = "remediation")]
    pub fix_action: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DoctorCountsNested {
    pub ok: usize,
    pub warn: usize,
    pub error: usize,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DoctorData {
    pub main_version: String,
    pub ide_version: String,
    pub ok_count: usize,
    pub warn_count: usize,
    pub error_count: usize,
    pub counts: Option<DoctorCountsNested>,
    pub checks: Vec<DoctorCheckItem>,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct CacheEntryItem {
    pub instance_id: String,
    pub account: String,
    pub uuid: String,
    pub title: String,
    pub brain_bytes: i64,
    pub conv_bytes: i64,
    pub total_bytes: i64,
    pub protected: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct CacheData {
    pub keep_count: usize,
    pub total_bytes: i64,
    pub reclaimable_bytes: i64,
    pub items: Vec<CacheEntryItem>,
    pub by_instance: BTreeMap<String, i64>,
}

// ---------------------------------------------------------------------------
// Formatting Helpers (Tabular / Human-Readable)
// ---------------------------------------------------------------------------

pub fn fmt_cost(usd: f64, currency: Currency, usd_to_cny: f64) -> String {
    let rate = if usd_to_cny > 0.0 { usd_to_cny } else { 7.20 };
    match currency {
        Currency::Usd => format!("${:.2}", usd.max(0.0)),
        Currency::Cny => format!("¥{:.2}", (usd.max(0.0)) * rate),
    }
}

pub fn fmt_tokens(n: i64) -> String {
    let v = n.max(0) as f64;
    if v >= 1_000_000_000.0 {
        format!("{:.2}B", v / 1_000_000_000.0)
    } else if v >= 1_000_000.0 {
        format!("{:.2}M", v / 1_000_000.0)
    } else if v >= 1_000.0 {
        format!("{:.1}K", v / 1_000.0)
    } else {
        format!("{n}")
    }
}

pub fn fmt_bytes(bytes: i64) -> String {
    let v = bytes.max(0) as f64;
    const KB: f64 = 1024.0;
    const MB: f64 = 1024.0 * 1024.0;
    const GB: f64 = 1024.0 * 1024.0 * 1024.0;
    if v >= GB {
        format!("{:.2} GB", v / GB)
    } else if v >= MB {
        format!("{:.1} MB", v / MB)
    } else if v >= KB {
        format!("{:.0} KB", v / KB)
    } else {
        format!("{} B", bytes.max(0))
    }
}

pub fn fmt_countdown(reset_unix: i64, lang: Lang) -> String {
    if reset_unix <= 0 {
        return "—".to_string();
    }
    let diff = reset_unix - Utc::now().timestamp();
    if diff <= 0 {
        return lang.t("即将重置", "Resetting").to_string();
    }
    let mins = diff / 60;
    if mins < 1 {
        return lang.t("<1m", "<1m").to_string();
    }
    let hours = mins / 60;
    let rem_m = mins % 60;
    if hours >= 24 {
        let days = hours / 24;
        let rem_h = hours % 24;
        format!("{days}d {rem_h}h")
    } else if hours > 0 {
        format!("{hours}h {rem_m}m")
    } else {
        format!("{mins}m")
    }
}

pub fn fmt_duration(secs: u64) -> String {
    if secs >= 3600 {
        format!("{}h {}m", secs / 3600, (secs % 3600) / 60)
    } else if secs >= 60 {
        format!("{}m {}s", secs / 60, secs % 60)
    } else {
        format!("{secs}s")
    }
}

/// Computes the best account recommendation from current overview accounts when the Hub
/// doesn't return an explicit recommendation object.
pub fn compute_recommendation(accounts: &[AccountItem], lang: Lang) -> Option<RecommendationItem> {
    let mut best: Option<(&AccountItem, f64)> = None;
    for acct in accounts {
        let min_pct = acct
            .buckets
            .iter()
            .map(|b| b.remaining_pct)
            .fold(100.0_f64, f64::min);
        let effective_pct = if acct.buckets.is_empty() { 0.0 } else { min_pct };
        if best.is_none_or(|(_, bp)| effective_pct > bp) {
            best = Some((acct, effective_pct));
        }
    }
    let (acct, pct) = best?;
    let email = if acct.email.is_empty() {
        acct.display_name.clone()
    } else {
        acct.email.clone()
    };
    Some(RecommendationItem {
        account_email: email,
        instance_id: acct.key.clone(),
        reason: if pct >= 80.0 {
            lang.t("配额充足，建议优先使用", "High quota headroom available")
                .to_string()
        } else {
            lang.t("当前剩余配额最高", "Highest remaining quota pool")
                .to_string()
        },
        min_remaining_pct: pct,
        standby: acct.online_count == 0,
    })
}

/// Returns the lowest quota bucket percentage across all accounts for menu bar display.
pub fn lowest_quota_summary(overview: &OverviewData) -> (Option<f64>, Option<i64>) {
    let mut best_pct: Option<f64> = None;
    let mut next_reset: Option<i64> = None;
    for acct in &overview.accounts {
        for b in &acct.buckets {
            if best_pct.is_none_or(|cur| b.remaining_pct < cur) {
                best_pct = Some(b.remaining_pct);
                if b.reset_unix > 0 {
                    next_reset = Some(b.reset_unix);
                }
            }
        }
    }
    (best_pct, next_reset)
}

// ---------------------------------------------------------------------------
// Async Loopback Hub Client Bridge
// ---------------------------------------------------------------------------

fn build_client(state: &AppState) -> Option<HubClient> {
    let cfg = state.config_draft.get_untracked();
    HubClient::from_config(&cfg).ok()
}

/// Refreshes all live views from the local Hub asynchronously.
/// Never panics if Hub is offline; marks `hub_online = false` gracefully.
pub fn refresh_all(state: AppState) {
    if state.loading.get_untracked() {
        return;
    }
    let Some(client) = build_client(&state) else {
        state.hub_online.set(false);
        return;
    };
    state.loading.set(true);

    let preset = state.telemetry_preset.get_untracked().api_key();
    let mode = state.pricing_mode.get_untracked().api_key();
    let query = state.session_query.get_untracked();
    let keep = state.cache_keep_count.get_untracked();

    spawn(async move {
        let health_ok = client.health().await.is_ok();
        if !health_ok {
            state.hub_online.set(false);
            state.loading.set(false);
            return;
        }
        state.hub_online.set(true);

        // 1. Overview
        if let Ok(mut ov) = client.get_json::<OverviewData>("/api/overview").await {
            if ov.today_summary.total_usd == 0.0 && ov.today_usd > 0.0 {
                ov.today_summary.total_usd = ov.today_usd;
            }
            if ov.today_summary.total_tokens == 0 && ov.today_tokens > 0 {
                ov.today_summary.total_tokens = ov.today_tokens;
            }
            if ov.today_summary.saved_by_cache_usd == 0.0 && ov.today_saved_usd > 0.0 {
                ov.today_summary.saved_by_cache_usd = ov.today_saved_usd;
            }
            for acct in &mut ov.accounts {
                for b in &mut acct.buckets {
                    if let Some(r) = &b.runway {
                        b.burn_pct_per_hour = r.burn_pct_per_hour;
                        b.runway_seconds = r.runway_seconds;
                        b.will_exhaust_before_reset = r.will_exhaust_before_reset;
                    }
                }
            }
            if let Some(dock) = ov.dock.clone().map(DockData::normalize) {
                state.offload_mode.set(if dock.offload_mode.is_empty() {
                    "auto".to_string()
                } else {
                    dock.offload_mode.clone()
                });
                state.dock_data.set(dock);
            }
            let lang = state.lang.get_untracked();
            state
                .recommendation
                .set(compute_recommendation(&ov.accounts, lang));
            state.overview_data.set(ov);
        }

        // 2. Telemetry
        let tel_path = format!("/api/telemetry?preset={preset}&mode={mode}");
        if let Ok(val) = client.get_json::<Value>(&tel_path).await {
            let parsed = val
                .get("report")
                .cloned()
                .and_then(|r| serde_json::from_value::<TelemetryData>(r).ok())
                .or_else(|| serde_json::from_value::<TelemetryData>(val).ok());
            if let Some(tel) = parsed {
                state.telemetry_data.set(tel);
            }
        }

        // 3. Sessions
        let sess_path = if query.trim().is_empty() {
            "/api/sessions?limit=50".to_string()
        } else {
            format!("/api/sessions?limit=50&q={}", url_encode_simple(query.trim()))
        };
        if let Ok(val) = client.get_json::<Value>(&sess_path).await {
            let hits = val
                .get("hits")
                .or_else(|| val.get("items"))
                .cloned()
                .and_then(|v| serde_json::from_value::<Vec<SessionHitItem>>(v).ok())
                .unwrap_or_default();
            state.sessions_list.set(hits);
        }

        // 4. Dock + Fleet + Guardian + Skills
        if let Ok(dock) = client.get_json::<DockData>("/api/dock").await {
            let dock = dock.normalize();
            if !dock.offload_mode.is_empty() {
                state.offload_mode.set(dock.offload_mode.clone());
            }
            state.dock_data.set(dock);
        }
        if let Ok(val) = client.get_json::<Value>("/api/geminidock/guardian").await
            && let Some(mut g) = val
                .get("guardian")
                .cloned()
                .and_then(|v| serde_json::from_value::<GuardianStatusData>(v).ok())
        {
            if !g.running && g.pid > 0 {
                g.running = true;
            }
            if !g.mode.is_empty() {
                state.guardian_mode.set(g.mode.clone());
            }
            state.guardian_data.set(g);
        }
        if let Ok(val) = client.get_json::<Value>("/api/geminidock/skills").await
            && let Some(mut skills) = val
                .get("skills")
                .or_else(|| val.get("items"))
                .cloned()
                .and_then(|v| serde_json::from_value::<Vec<LocalSkillItem>>(v).ok())
        {
            for sk in &mut skills {
                if !sk.visible_in_gemini_app && !sk.in_agents_dir && !sk.source.is_empty() {
                    sk.in_agents_dir = sk.source.contains("agents");
                    sk.visible_in_gemini_app = sk.source.contains("gemini");
                }
            }
            state.skills_data.set(skills);
        }

        // 5. Doctor
        if let Ok(mut doc) = client.get_json::<DoctorData>("/api/doctor").await {
            if let Some(c) = &doc.counts {
                doc.ok_count = c.ok;
                doc.warn_count = c.warn;
                doc.error_count = c.error;
            }
            state.doctor_data.set(doc);
        }

        // 6. Cache
        let cache_path = format!("/api/cache?keep={keep}");
        if let Ok(cache) = client.get_json::<CacheData>(&cache_path).await {
            state.cache_data.set(cache);
        }

        // 7. Config
        if let Ok(cfg) = client.get_json::<Config>("/api/config").await {
            state.config_draft.set(cfg);
        }

        state.last_updated.set(Utc::now().timestamp());
        state.loading.set(false);
    });
}

/// Refreshes telemetry only when user switches preset/mode filters.
pub fn refresh_telemetry(state: AppState, preset: TelemetryPreset, mode: PricingMode) {
    let Some(client) = build_client(&state) else {
        return;
    };
    let p = preset.api_key();
    let m = mode.api_key();
    spawn(async move {
        let path = format!("/api/telemetry?preset={p}&mode={m}");
        if let Ok(val) = client.get_json::<Value>(&path).await {
            let parsed = val
                .get("report")
                .cloned()
                .and_then(|r| serde_json::from_value::<TelemetryData>(r).ok())
                .or_else(|| serde_json::from_value::<TelemetryData>(val).ok());
            if let Some(tel) = parsed {
                state.telemetry_data.set(tel);
            }
        }
    });
}

/// Refreshes session search results.
pub fn refresh_sessions(state: AppState, query: String) {
    let Some(client) = build_client(&state) else {
        return;
    };
    spawn(async move {
        let path = if query.trim().is_empty() {
            "/api/sessions?limit=50".to_string()
        } else {
            format!("/api/sessions?limit=50&q={}", url_encode_simple(query.trim()))
        };
        if let Ok(val) = client.get_json::<Value>(&path).await {
            let hits = val
                .get("hits")
                .or_else(|| val.get("items"))
                .cloned()
                .and_then(|v| serde_json::from_value::<Vec<SessionHitItem>>(v).ok())
                .unwrap_or_default();
            state.sessions_list.set(hits);
        }
    });
}

/// Fetches detailed session forensics for the selected conversation.
pub fn fetch_session_detail(state: AppState, instance_id: String, cascade_id: String) {
    let Some(client) = build_client(&state) else {
        return;
    };
    spawn(async move {
        let path = format!(
            "/api/conversation?instance={}&cascadeId={}",
            url_encode_simple(&instance_id),
            url_encode_simple(&cascade_id)
        );
        if let Ok(val) = client.get_json::<Value>(&path).await {
            let parsed = val
                .get("detail")
                .cloned()
                .and_then(|v| serde_json::from_value::<SessionDetailData>(v).ok())
                .or_else(|| serde_json::from_value::<SessionDetailData>(val).ok());
            if let Some(detail) = parsed {
                state.selected_session_detail.set(Some(detail));
            }
        }
    });
}

/// Runs an instance lifecycle action (`focus`, `launch`, `stop`, `heal`).
pub fn instance_action(state: AppState, id: String, action: &'static str) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        let path = format!("/api/instances/{}/{action}", url_encode_simple(&id));
        match client.post_json::<Value>(&path, Some(&json!({}))).await {
            Ok(_) => {
                let msg = format!("{action}: {id}");
                state.show_toast(msg, false);
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("操作失败", "Action failed")), true);
            }
        }
    });
}

/// Creates a new isolated sandbox profile via `POST /api/instances`.
pub fn create_profile(state: AppState, name: String, symlink_policy: String) {
    let lang = state.lang.get_untracked();
    let trimmed = name.trim().to_string();
    if trimmed.is_empty() {
        state.show_toast(lang.t("请输入实例名称", "Enter a profile name"), true);
        return;
    }
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        let body = json!({
            "name": trimmed,
            "linksPolicy": symlink_policy,
        });
        match client
            .post_json::<Value>("/api/profiles/create", Some(&body))
            .await {
            Ok(_) => {
                state.create_modal_open.set(false);
                state.new_profile_name.set(String::new());
                state.show_toast(
                    format!("{}: {trimmed}", lang.t("已创建实例", "Created profile")),
                    false,
                );
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(
                    format!("{}: {e}", lang.t("创建失败", "Create failed")),
                    true,
                );
            }
        }
    });
}

/// Sets the 3-state Dock offload mode (`auto` | `on` | `off`).
pub fn set_dock_offload_mode(state: AppState, mode: &'static str) {
    state.offload_mode.set(mode.to_string());
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        return;
    };
    spawn(async move {
        let body = json!({ "offloadMode": mode });
        match client.post_json::<Value>("/api/dock/mode", Some(&body)).await {
            Ok(_) => {
                state.show_toast(
                    format!("{}: {mode}", lang.t("已切换算力路由", "Offload mode")),
                    false,
                );
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("切换失败", "Switch failed")), true);
            }
        }
    });
}

/// Updates Guardian mode or triggers install / uninstall / approve-all.
pub fn guardian_action(state: AppState, endpoint: &'static str, body: Value) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        match client.post_json::<Value>(endpoint, Some(&body)).await {
            Ok(_) => {
                state.show_toast(lang.t("Guardian 操作已执行", "Guardian updated"), false);
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("操作失败", "Action failed")), true);
            }
        }
    });
}

/// Cancels or steers a Dock task.
pub fn dock_task_action(state: AppState, task_id: String, action: &'static str) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        let path = format!("/api/dock/tasks/{}/{action}", url_encode_simple(&task_id));
        match client.post_json::<Value>(&path, Some(&json!({}))).await {
            Ok(_) => {
                state.show_toast(format!("{action}: {task_id}"), false);
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("操作失败", "Action failed")), true);
            }
        }
    });
}

/// Executes one-click safe Doctor repair (`POST /api/doctor/fix`).
pub fn run_doctor_fix(state: AppState) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    state.doctor_fixing.set(true);
    spawn(async move {
        match client
            .post_json::<Value>("/api/doctor/fix", Some(&json!({})))
            .await
        {
            Ok(_) => {
                state.show_toast(lang.t("一键修复完成", "Auto-fix completed"), false);
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("修复失败", "Fix failed")), true);
            }
        }
        state.doctor_fixing.set(false);
    });
}

/// Refreshes cache scan for a given keep-count.
pub fn refresh_cache(state: AppState, keep: usize) {
    let Some(client) = build_client(&state) else {
        return;
    };
    spawn(async move {
        let path = format!("/api/cache?keep={keep}");
        if let Ok(cache) = client.get_json::<CacheData>(&path).await {
            state.cache_data.set(cache);
        }
    });
}

/// Safely cleans reclaimable cache entries (`POST /api/cache/clean`).
pub fn clean_cache(state: AppState, keep: usize) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        let body = json!({ "keepCount": keep });
        match client
            .post_json::<Value>("/api/cache/clean", Some(&body))
            .await
        {
            Ok(_) => {
                state.confirm_clean_open.set(false);
                state.show_toast(lang.t("安全清理已完成", "Safe clean completed"), false);
                refresh_cache(state, keep);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("清理失败", "Clean failed")), true);
            }
        }
    });
}

/// Exports a session in `digest` or `handoff` Markdown mode.
pub fn export_session(state: AppState, instance_id: String, cascade_id: String, mode: &'static str) {
    let lang = state.lang.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接", "Hub offline"), true);
        return;
    };
    spawn(async move {
        let body = json!({
            "items": [{ "instanceId": instance_id, "cascadeId": cascade_id }],
            "mode": mode,
            "redact": true,
            "lang": lang.code(),
        });
        match client
            .post_json::<Value>("/api/sessions/export", Some(&body))
            .await
        {
            Ok(_) => {
                state.show_toast(
                    format!("{}: {mode}", lang.t("已导出会话", "Exported session")),
                    false,
                );
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("导出失败", "Export failed")), true);
            }
        }
    });
}

/// Saves the edited configuration to Hub (`PUT /api/config`).
pub fn save_config(state: AppState) {
    let lang = state.lang.get_untracked();
    let cfg = state.config_draft.get_untracked();
    let Some(client) = build_client(&state) else {
        state.show_toast(lang.t("Hub 未连接，未能保存配置", "Hub offline, cannot save"), true);
        return;
    };
    state.config_saving.set(true);
    spawn(async move {
        let body = serde_json::to_value(&cfg).unwrap_or_else(|_| json!({}));
        match client.put_json::<Value>("/api/config", &body).await {
            Ok(_) => {
                state.show_toast(lang.t("配置已保存", "Settings saved"), false);
                refresh_all(state);
            }
            Err(e) => {
                state.show_toast(format!("{}: {e}", lang.t("保存失败", "Save failed")), true);
            }
        }
        state.config_saving.set(false);
    });
}

fn url_encode_simple(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    for b in raw.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(b as char);
            }
            b' ' => out.push_str("%20"),
            _ => out.push_str(&format!("%{:02X}", b)),
        }
    }
    out
}
