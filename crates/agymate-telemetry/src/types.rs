use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

pub const ANTIGRAVITY_SOURCE: &str = "antigravity";
pub const GEMINI_CLI_SOURCE: &str = "gemini-cli";
pub const IMAGE_GEN_UNIT_COST: f64 = 0.04;

/// Per-1M-token prices in USD.
#[derive(Debug, Clone, Copy, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ModelPricing {
    pub promo_in: f64,
    pub promo_cache: f64,
    pub promo_out: f64,
    pub std_in: f64,
    pub std_cache: f64,
    pub std_out: f64,
}

/// Custom substring match rule loaded from `~/.config/agymate/pricing.json`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PricingOverrideRule {
    pub match_pattern: String,
    #[serde(default)]
    pub promo_in: f64,
    #[serde(default)]
    pub promo_cache: f64,
    #[serde(default)]
    pub promo_out: f64,
    #[serde(default)]
    pub std_in: f64,
    #[serde(default)]
    pub std_cache: f64,
    #[serde(default)]
    pub std_out: f64,
}

/// Optional user overrides loaded from `~/.config/agymate/pricing.json`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PricingOverrides {
    #[serde(default)]
    pub enums: BTreeMap<String, String>,
    #[serde(default)]
    pub models: Vec<RawPricingOverrideRule>,
}

/// Wire format matching Go's `pricing.json` (`"match"` key).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RawPricingOverrideRule {
    #[serde(rename = "match")]
    pub match_pattern: String,
    #[serde(default)]
    pub promo_in: f64,
    #[serde(default)]
    pub promo_cache: f64,
    #[serde(default)]
    pub promo_out: f64,
    #[serde(default)]
    pub std_in: f64,
    #[serde(default)]
    pub std_cache: f64,
    #[serde(default)]
    pub std_out: f64,
}

/// 4-part USD breakdown for one call or aggregate.
#[derive(Debug, Clone, Copy, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CostComponents {
    pub input_usd: f64,
    pub cache_usd: f64,
    pub output_usd: f64,
    pub thinking_usd: f64,
    pub total_usd: f64,
}

/// One parsed LLM call from `conversations/*.db` or Gemini CLI sessions.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CallRecord {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    pub gen_index: i32,
    pub timestamp: i64,
    pub instance_id: String,
    pub cascade_id: String,
    pub model_enum: u64,
    pub model_id: String,
    pub model_name: String,
    pub input: i64,
    pub cache_read: i64,
    pub output: i64,
    pub thinking: i64,
    pub response_out: i64,
    pub ttft_ms: i64,
    pub stream_ms: i64,
}

/// One `generate_image` tool invocation (`$0.04` unit cost).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ImageEvent {
    pub timestamp: i64,
    pub instance_id: String,
    pub cascade_id: String,
}

/// Full telemetry report payload returned by `TelemetryStore::query_report`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TelemetryReport {
    pub preset: String,
    pub preset_label: String,
    pub mode: String,
    pub instance: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub available_sources: Vec<String>,
    pub granularity: String,
    pub scan_ms: f64,
    pub summary: TelemetrySummary,
    pub burn_rate_15m: BurnRate,
    pub by_model: Vec<ModelAggregate>,
    pub by_instance: Vec<InstAggregate>,
    pub by_account: Vec<AccountAggregate>,
    pub by_workspace: Vec<WorkspaceAggregate>,
    pub trend: Vec<TrendBucket>,
    pub recent_calls: Vec<RecentCall>,
    pub month_roi: MonthlyROI,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub insights: Vec<EfficiencyInsight>,
}

/// Deterministic, actionable cost or cache hygiene finding.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EfficiencyInsight {
    pub id: String,
    /// `"info" | "warn" | "high"`
    pub severity: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    pub title: String,
    pub detail: String,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub saved_usd: f64,
}

/// Totals for the selected time window.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TelemetrySummary {
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub cache_hit_rate: f64,
    pub total_usd: f64,
    pub saved_by_cache_usd: f64,
    pub image_calls: usize,
    pub image_usd: f64,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub cache_bust_count: usize,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub compacted_turns: usize,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub estimated_wasted_usd: f64,
    pub cost_breakdown: CostComponents,
}

/// Live consumption speed over the trailing 15 minutes.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BurnRate {
    pub tokens_per_min: f64,
    pub usd_per_hour: f64,
    pub calls_15m: usize,
}

/// Monthly API value equivalent against an optional subscription baseline.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MonthlyROI {
    pub main_month_usd: f64,
    pub all_month_usd: f64,
    pub sub_usd: f64,
    pub roi_multiple: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ModelAggregate {
    pub model_name: String,
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub total_usd: f64,
    pub share_pct: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct InstAggregate {
    pub instance_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account: String,
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub total_tokens: i64,
    pub cache_rate: f64,
    pub total_usd: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AccountAggregate {
    pub account: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub instance_ids: Vec<String>,
    pub calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub cache_rate: f64,
    pub total_usd: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceAggregate {
    pub workspace: String,
    pub name: String,
    pub calls: usize,
    pub sessions: usize,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub subagent_calls: usize,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_tokens: i64,
    pub cache_rate: f64,
    pub total_usd: f64,
    pub saved_usd: f64,
    pub share_pct: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub top_model: String,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub last_active_at: i64,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub cache_busts: usize,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub wasted_usd: f64,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub compacted_turns: usize,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub subagent_cost_usd: f64,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub efficiency_score: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub bound_instance: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TrendBucket {
    pub key: String,
    pub label: String,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    pub total_usd: f64,
    pub calls: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RecentCall {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    pub timestamp: i64,
    pub time_str: String,
    pub instance_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account: String,
    pub cascade_id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace_name: String,
    pub model_name: String,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub output_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub thinking_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub response_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub ttft_ms: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub stream_ms: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub total_ms: i64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub tps: f64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub prefill_tps: f64,
    pub usd: f64,
}

/// One matched conversation across instances.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SearchHit {
    pub instance_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account: String,
    pub cascade_id: String,
    pub title: String,
    pub workspace: String,
    pub status: String,
    pub step_count: i32,
    pub modified_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub snippet: String,
}

/// Lightweight generation speed & latest turn metadata per conversation.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CascadeSpeedSummary {
    pub cascade_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_name: String,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub last_tps: f64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub peak_tps: f64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub avg_tps: f64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub last_ttft_ms: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub last_stream_ms: i64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub last_prefill_tps: f64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub last_output_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub last_prompt_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub last_cache_hit_pct: f64,
    pub calls: usize,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub compacted_turns: usize,
}

/// One calendar day cell of the GitHub-style activity heatmap.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct HeatmapDay {
    pub date: String,
    pub calls: usize,
    pub tokens: i64,
    pub cost_usd: f64,
    /// `0..=4`
    pub level: u8,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TurnTool {
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub summary: String,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub tokens: i64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TurnDetail {
    pub turn: usize,
    pub gen_index: i32,
    pub timestamp: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub time_str: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_name: String,
    pub prompt_tokens: i64,
    pub input_tokens: i64,
    pub cache_tokens: i64,
    pub context_delta: i64,
    pub output_tokens: i64,
    pub thinking_tokens: i64,
    pub response_tokens: i64,
    pub ttft_ms: i64,
    pub stream_ms: i64,
    pub total_ms: i64,
    pub tps: f64,
    pub stream_tps: f64,
    pub prefill_tps: f64,
    pub cache_hit_pct: f64,
    pub cost_usd: f64,
    #[serde(default, skip_serializing_if = "is_false")]
    pub compacted: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub spike: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub cache_bust: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub cache_bust_reason: String,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub wasted_usd: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub user_snippet: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub agent_snippet: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tools: Vec<TurnTool>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ForensicsEvent {
    pub turn: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub time_str: String,
    /// `"spike" | "cache_bust"`
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub delta_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub prompt_tokens: i64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub cache_hit_pct: f64,
    #[serde(default, skip_serializing_if = "is_zero_f64")]
    pub wasted_usd: f64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub top_tool: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub top_tool_note: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ToolTokenStat {
    pub name: String,
    pub calls: usize,
    pub total_tokens: i64,
    pub max_tokens: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sample: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ForensicsSummary {
    /// `"healthy" | "watch" | "critical"`
    pub health_grade: String,
    pub total_turns: usize,
    pub peak_prompt_tokens: i64,
    pub spike_count: usize,
    pub cache_bust_count: usize,
    pub estimated_wasted_usd: f64,
    pub compact_recommended: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub compact_reason: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub spikes: Vec<ForensicsEvent>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub cache_busts: Vec<ForensicsEvent>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub top_tools: Vec<ToolTokenStat>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CheckpointDetail {
    pub index: i32,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub start_step: i32,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub end_step: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub intent: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct RestoredChunk {
    pub index: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub user: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub agent: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ConversationDetail {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub instance_id: String,
    pub cascade_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model_name: String,
    pub last_tps: f64,
    pub avg_tps: f64,
    pub peak_tps: f64,
    pub last_ttft_ms: i64,
    pub last_prefill_tps: f64,
    pub last_output_tokens: i64,
    pub total_input_tokens: i64,
    pub total_cache_tokens: i64,
    pub total_output_tokens: i64,
    pub total_thinking_tokens: i64,
    pub total_response_tokens: i64,
    pub total_usd: f64,
    pub cache_hit_pct: f64,
    pub compacted_count: usize,
    pub turns: Vec<TurnDetail>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub checkpoints: Vec<CheckpointDetail>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub forensics: Option<ForensicsSummary>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub restored: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub restored_chunks: Vec<RestoredChunk>,
}

/// Controls conversation Markdown / Handoff export formatting and privacy redaction.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ExportOptions {
    /// `"digest" | "full" | "handoff"`
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub redact: bool,
    /// `"en" | "zh"`
    #[serde(default)]
    pub lang: String,
    /// Handoff recent turn cap (default 6).
    #[serde(default)]
    pub max_turns: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ConversationExport {
    pub cascade_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub instance_id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    pub mode: String,
    pub redacted: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub restored: bool,
    pub filename: String,
    pub markdown: String,
}

/// One cleanable conversation/brain UUID entry.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CacheItem {
    pub instance_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account: String,
    pub uuid: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    pub brain_bytes: i64,
    pub conv_bytes: i64,
    pub total_bytes: i64,
    pub mod_time: DateTime<Utc>,
    pub protected: bool,
    pub gemini_dir: String,
}

/// Brain + Conversations disk footprint summary across instances.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CacheSummary {
    pub keep_count: usize,
    pub total_bytes: i64,
    pub reclaimable_bytes: i64,
    pub items: Vec<CacheItem>,
    pub by_instance: BTreeMap<String, i64>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub by_account: BTreeMap<String, i64>,
}

/// Reports what was removed (or would be removed in `dry_run`) during `clean_cache`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CleanResult {
    pub deleted_count: usize,
    pub freed_bytes: i64,
    #[serde(default, skip_serializing_if = "is_false")]
    pub dry_run: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub deleted_uuids: Vec<String>,
}

fn is_false(b: &bool) -> bool {
    !*b
}
fn is_zero_i32(n: &i32) -> bool {
    *n == 0
}
fn is_zero_i64(n: &i64) -> bool {
    *n == 0
}
fn is_zero_usize(n: &usize) -> bool {
    *n == 0
}
fn is_zero_f64(n: &f64) -> bool {
    *n == 0.0
}
