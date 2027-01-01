//! Per-conversation detail, speed summaries, activity heatmap, FTS transcript restore,
//! and deterministic context-health forensics (`compacted`, `spike`, `cacheBust`, `healthGrade`).

use crate::pricing::{
    PricingResolver, compute_call_cost_with_pricing, estimate_cache_bust_waste_usd_with_pricing,
    load_active_pricing_overrides_with_gen, resolve_model_name_with_enums,
};
use crate::protobuf::{
    DecodedStepPayload, decode_gen_metadata, decode_step_metadata, decode_step_payload,
};
use crate::store::{
    CachedDetail, MAX_DETAIL_CACHE_ENTRIES, ModelLabelFn, Snapshot, TelemetryStore, UUID_RE,
    build_account_filter_cache_key, build_account_lookup, clean_workspace_uri, matches_filter,
    open_read_only_sqlite, stat_sig,
};
use crate::types::{
    CallRecord, CascadeSpeedSummary, CheckpointDetail, ConversationDetail, ForensicsEvent,
    ForensicsSummary, HeatmapDay, IMAGE_GEN_UNIT_COST, RestoredChunk, ToolTokenStat, TurnDetail,
    TurnTool,
};
use agymate_instances::Instance;
use chrono::{DateTime, Duration, Local, TimeZone, Utc};
use regex::Regex;
use rusqlite::Connection;
use serde_json::Value;
use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::LazyLock;

static XML_TAG_STRIP_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"</?(?:USER_REQUEST|ADDITIONAL_METADATA|CONTEXT_SUMMARY|SYSTEM_MESSAGE)[^>]*>")
        .unwrap()
});
static MULTI_NEWLINE_RE: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"\n{3,}").unwrap());

#[derive(Debug, Clone, Copy, Default)]
pub(crate) struct SpeedMetrics {
    pub total_ms: i64,
    pub tps: f64,
    pub stream_tps: f64,
    pub prefill_tps: f64,
    pub cache_pct: f64,
}

pub(crate) fn compute_speed_metrics(
    inp: i64,
    cache: i64,
    out: i64,
    resp: i64,
    ttft_ms: i64,
    stream_ms: i64,
) -> SpeedMetrics {
    let total_ms = ttft_ms + stream_ms;
    let tps = if total_ms > 0 && out > 0 {
        round1((out as f64) / ((total_ms as f64) / 1000.0))
    } else {
        0.0
    };
    let eff_resp = if resp > 0 { resp } else { out };
    let stream_tps = if stream_ms >= 100 && eff_resp > 0 {
        round1((eff_resp as f64) / ((stream_ms as f64) / 1000.0))
    } else {
        tps
    };
    let prompt_tok = inp + cache;
    let prefill_tps = if ttft_ms > 0 && prompt_tok > 0 {
        ((prompt_tok as f64) / ((ttft_ms as f64) / 1000.0)).round()
    } else {
        0.0
    };
    let cache_pct = if prompt_tok > 0 {
        round1((cache as f64) * 100.0 / (prompt_tok as f64))
    } else {
        0.0
    };
    SpeedMetrics {
        total_ms,
        tps,
        stream_tps,
        prefill_tps,
        cache_pct,
    }
}

pub(crate) fn round1(v: f64) -> f64 {
    (v * 10.0).round() / 10.0
}

impl Snapshot {
    /// Computes speed/compaction summaries per conversation from this immutable Snapshot.
    pub fn summarize_latest_by_cascade(
        &self,
        instances: &[Instance],
        inst_filter: &str,
    ) -> HashMap<String, CascadeSpeedSummary> {
        if self.records.is_empty() {
            return HashMap::new();
        }
        let cache_key = build_account_filter_cache_key(instances, inst_filter);
        if let Ok(memo) = self.memo.lock()
            && let Some(cached) = memo.speed_cache.get(&cache_key)
        {
            return cached.clone();
        }

        let (acct_by_inst, _) = build_account_lookup(instances);
        let mut filtered: Vec<&CallRecord> = self
            .records
            .iter()
            .filter(|r| {
                let acct = acct_by_inst.get(&r.instance_id).map(String::as_str).unwrap_or("");
                matches_filter(&r.instance_id, acct, inst_filter)
            })
            .collect();

        filtered.sort_by(|a, b| {
            a.instance_id
                .cmp(&b.instance_id)
                .then_with(|| a.cascade_id.cmp(&b.cascade_id))
                .then_with(|| a.timestamp.cmp(&b.timestamp))
                .then_with(|| a.gen_index.cmp(&b.gen_index))
        });

        struct Accum {
            sum: CascadeSpeedSummary,
            last_ts: i64,
            last_gidx: i32,
            tps_sum: f64,
            tps_count: usize,
            prev_prm: i64,
        }
        let mut by_cid: HashMap<String, Accum> = HashMap::new();

        for r in filtered {
            let key = format!("{}:{}", r.instance_id, r.cascade_id);
            let a = by_cid.entry(key).or_insert_with(|| Accum {
                sum: CascadeSpeedSummary {
                    cascade_id: r.cascade_id.clone(),
                    ..Default::default()
                },
                last_ts: 0,
                last_gidx: i32::MIN,
                tps_sum: 0.0,
                tps_count: 0,
                prev_prm: 0,
            });
            a.sum.calls += 1;
            let prompt = r.input + r.cache_read;
            if a.prev_prm > 0
                && a.prev_prm - prompt > 5000
                && (prompt as f64) <= (a.prev_prm as f64) * 0.75
            {
                a.sum.compacted_turns += 1;
            }
            a.prev_prm = prompt;

            let sm = compute_speed_metrics(
                r.input,
                r.cache_read,
                r.output,
                r.response_out,
                r.ttft_ms,
                r.stream_ms,
            );
            if sm.tps > 0.0 {
                a.tps_sum += sm.tps;
                a.tps_count += 1;
                if sm.tps > a.sum.peak_tps {
                    a.sum.peak_tps = sm.tps;
                }
            }
            let is_newer =
                r.timestamp > a.last_ts || (r.timestamp == a.last_ts && r.gen_index >= a.last_gidx);
            if is_newer {
                a.last_ts = r.timestamp;
                a.last_gidx = r.gen_index;
                a.sum.model_name = r.model_name.clone();
                a.sum.last_ttft_ms = r.ttft_ms;
                a.sum.last_stream_ms = r.stream_ms;
                a.sum.last_output_tokens = r.output;
                a.sum.last_prompt_tokens = prompt;
                a.sum.last_cache_hit_pct = sm.cache_pct;
                if sm.tps > 0.0 {
                    a.sum.last_tps = sm.tps;
                }
                if sm.prefill_tps > 0.0 {
                    a.sum.last_prefill_tps = sm.prefill_tps;
                }
            }
        }

        let mut out: HashMap<String, CascadeSpeedSummary> = HashMap::with_capacity(by_cid.len());
        let mut out_ts: HashMap<String, i64> = HashMap::with_capacity(by_cid.len());
        for (_, mut a) in by_cid {
            if a.tps_count > 0 {
                a.sum.avg_tps = round1(a.tps_sum / a.tps_count as f64);
            }
            let cid = a.sum.cascade_id.clone();
            let replace = match out_ts.get(&cid) {
                None => true,
                Some(&prev_ts) => {
                    a.last_ts > prev_ts
                        || (a.last_ts == prev_ts
                            && a.sum.calls > out.get(&cid).map_or(0, |x| x.calls))
                }
            };
            if replace {
                out_ts.insert(cid.clone(), a.last_ts);
                out.insert(cid, a.sum);
            }
        }

        if let Ok(mut memo) = self.memo.lock() {
            memo.speed_cache.insert(cache_key, out.clone());
        }
        out
    }

    /// Returns chronologically ordered daily token/cost activity over the trailing `weeks`.
    pub fn heatmap(
        &self,
        instances: &[Instance],
        inst_filter: &str,
        mode: &str,
        weeks: usize,
    ) -> Vec<HeatmapDay> {
        let weeks = if weeks == 0 { 12 } else { weeks.min(53) };
        let mode = {
            let m = mode.trim();
            if m.is_empty() { "std" } else { m }
        };

        let mut pr = PricingResolver::new();
        let now = Local::now();
        let today = now.date_naive();
        let total_days = weeks * 7;
        let start_day = today - Duration::days((total_days - 1) as i64);
        let start_ts = Local
            .from_local_datetime(&start_day.and_hms_opt(0, 0, 0).unwrap())
            .earliest()
            .map(|dt| dt.timestamp())
            .unwrap_or(0);

        let tz_off = now.offset().local_minus_utc();
        let cache_key = format!(
            "{mode}\x1d{}\x1d{weeks}\x1d{start_ts}:{tz_off}\x1d{}",
            build_account_filter_cache_key(instances, inst_filter),
            pr.generation
        );
        if let Ok(memo) = self.memo.lock()
            && let Some(cached) = memo.heat_cache.get(&cache_key)
        {
            return cached.clone();
        }

        let (acct_by_inst, _) = build_account_lookup(instances);
        let mut day_starts = Vec::with_capacity(total_days + 1);
        let mut days = Vec::with_capacity(total_days);
        for i in 0..total_days {
            let d = start_day + Duration::days(i as i64);
            let ts = Local
                .from_local_datetime(&d.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp())
                .unwrap_or(start_ts + (i as i64) * 86_400);
            day_starts.push(ts);
            days.push(HeatmapDay {
                date: d.format("%Y-%m-%d").to_string(),
                calls: 0,
                tokens: 0,
                cost_usd: 0.0,
                level: 0,
            });
        }
        let tomorrow = today + Duration::days(1);
        let end_ts = Local
            .from_local_datetime(&tomorrow.and_hms_opt(0, 0, 0).unwrap())
            .earliest()
            .map(|dt| dt.timestamp())
            .unwrap_or(day_starts.last().copied().unwrap_or(0) + 86_400);
        day_starts.push(end_ts);

        let day_index = |ts: i64| -> Option<usize> {
            if ts < day_starts[0] || ts >= day_starts[total_days] {
                return None;
            }
            let guess = ((ts - day_starts[0]) / 86_400) as usize;
            if guess < total_days && ts >= day_starts[guess] && ts < day_starts[guess + 1] {
                return Some(guess);
            }
            let pos = day_starts[1..=total_days].partition_point(|&bound| bound <= ts);
            if pos < total_days { Some(pos) } else { None }
        };

        for r in &self.records {
            if r.timestamp < start_ts {
                continue;
            }
            let acct = acct_by_inst.get(&r.instance_id).map(String::as_str).unwrap_or("");
            if !matches_filter(&r.instance_id, acct, inst_filter) {
                continue;
            }
            let Some(idx) = day_index(r.timestamp) else {
                continue;
            };
            let p = pr.pricing_for_model(&r.model_name, &r.model_id);
            let cc = compute_call_cost_with_pricing(
                p,
                r.input,
                r.cache_read,
                r.output,
                r.thinking,
                r.response_out,
                mode,
            );
            days[idx].calls += 1;
            days[idx].tokens += r.input + r.cache_read + r.output;
            days[idx].cost_usd += cc.total_usd;
        }

        for img in &self.images {
            if img.timestamp < start_ts {
                continue;
            }
            let acct = acct_by_inst
                .get(&img.instance_id)
                .map(String::as_str)
                .unwrap_or("");
            if !matches_filter(&img.instance_id, acct, inst_filter) {
                continue;
            }
            let Some(idx) = day_index(img.timestamp) else {
                continue;
            };
            days[idx].calls += 1;
            days[idx].cost_usd += IMAGE_GEN_UNIT_COST;
        }

        let max_tokens = days.iter().map(|d| d.tokens).max().unwrap_or(0);
        for d in &mut days {
            if d.tokens > 0 && max_tokens > 0 {
                let ratio = (d.tokens as f64) / (max_tokens as f64);
                d.level = if ratio >= 0.75 {
                    4
                } else if ratio >= 0.45 {
                    3
                } else if ratio >= 0.18 {
                    2
                } else {
                    1
                };
            } else if d.calls > 0 {
                d.level = 1;
            }
        }

        if let Ok(mut memo) = self.memo.lock() {
            memo.heat_cache.insert(cache_key, days.clone());
        }
        days
    }
}

impl TelemetryStore {
    pub fn summarize_latest_by_cascade(
        &self,
        instances: &[Instance],
        inst_filter: &str,
    ) -> HashMap<String, CascadeSpeedSummary> {
        self.snapshot(instances)
            .summarize_latest_by_cascade(instances, inst_filter)
    }

    pub fn heatmap(
        &self,
        instances: &[Instance],
        inst_filter: &str,
        mode: &str,
        weeks: usize,
    ) -> Vec<HeatmapDay> {
        self.snapshot(instances)
            .heatmap(instances, inst_filter, mode, weeks)
    }

    /// Rebuilds a readable transcript from `conversations_fts` when `<cascadeId>.db` has been pruned.
    pub(crate) fn restore_transcript_from_fts(
        &self,
        instances: &[Instance],
        inst_filter: &str,
        cascade_id: &str,
    ) -> Option<ConversationDetail> {
        if !UUID_RE.is_match(cascade_id) {
            return None;
        }

        let try_inst = |inst: &Instance| -> Option<ConversationDetail> {
            for gdir in &inst.gemini_dirs {
                let sum_db = Path::new(gdir).join("conversation_summaries.db");
                if !sum_db.is_file() {
                    continue;
                }
                let Ok(conn) = open_read_only_sqlite(&sum_db) else {
                    continue;
                };
                let (title, ws): (String, String) = conn
                    .query_row(
                        "SELECT COALESCE(title, ''), COALESCE(workspace_uris, '') \
                         FROM conversation_summaries WHERE conversation_id = ?1",
                        [cascade_id],
                        |r| Ok((r.get(0)?, r.get(1)?)),
                    )
                    .unwrap_or_default();

                let Ok(mut stmt) = conn.prepare(
                    "SELECT chunk_index, COALESCE(user_body, ''), COALESCE(agent_body, '') \
                     FROM conversations_fts \
                     WHERE conversation_id = ?1 AND chunk_index >= 0 \
                     ORDER BY chunk_index ASC",
                ) else {
                    continue;
                };
                let Ok(rows) = stmt.query_map([cascade_id], |r| {
                    Ok((r.get::<_, i32>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
                }) else {
                    continue;
                };

                let mut chunks = Vec::new();
                for row in rows.flatten() {
                    let (idx, user, agent) = row;
                    if !user.trim().is_empty() || !agent.trim().is_empty() {
                        chunks.push(RestoredChunk {
                            index: idx,
                            user,
                            agent,
                        });
                    }
                }
                if !chunks.is_empty() {
                    return Some(ConversationDetail {
                        instance_id: inst.id.clone(),
                        cascade_id: cascade_id.to_string(),
                        title,
                        workspace: clean_workspace_uri(&ws),
                        restored: true,
                        restored_chunks: chunks,
                        ..Default::default()
                    });
                }
            }
            None
        };

        for inst in instances {
            if !inst_filter.is_empty() && inst_filter != "all" && inst.id != inst_filter {
                continue;
            }
            if let Some(d) = try_inst(inst) {
                return Some(d);
            }
        }
        if !inst_filter.is_empty() && inst_filter != "all" {
            for inst in instances {
                if inst.id == inst_filter {
                    continue;
                }
                if let Some(d) = try_inst(inst) {
                    return Some(d);
                }
            }
        }
        None
    }

    /// Parses per-turn timing, snippets, tool token bills, checkpoints, and forensics
    /// (`compacted`, `spike`, `cacheBust`, `healthGrade`) for one cascade, with a bounded 64-entry LRU cache.
    pub fn conversation_detail(
        &self,
        instances: &[Instance],
        instance_id: &str,
        cascade_id: &str,
        mode: &str,
    ) -> ConversationDetail {
        let mut detail = ConversationDetail {
            cascade_id: cascade_id.to_string(),
            ..Default::default()
        };
        if !UUID_RE.is_match(cascade_id) {
            return detail;
        }
        let mode = if mode.trim().is_empty() {
            "std"
        } else {
            mode.trim()
        };

        let (metas, _) = self.get_summaries(instances);
        let found_db = find_conversation_db(instances, instance_id, cascade_id);

        if let Some((ref db_path, ref resolved_inst)) = found_db {
            if let Some(sm) = metas.get(&format!("{resolved_inst}:{cascade_id}")) {
                detail.title = sm.title.clone();
                detail.workspace = sm.workspace.clone();
            }
            detail.instance_id = resolved_inst.clone();

            let (enum_overrides, rules, pricing_gen) = load_active_pricing_overrides_with_gen();
            let mut pr = PricingResolver::from_rules(rules, pricing_gen);

            let sig = stat_sig(db_path);
            let cache_key = format!("{}\0{mode}", db_path.to_string_lossy());
            if let Ok(guard) = self.detail_cache.read()
                && let Some(cached) = guard.entries.get(&cache_key)
                && cached.sig == sig
                && cached.pricing_gen == pricing_gen
                && cached.title == detail.title
                && cached.workspace == detail.workspace
                && cached.detail.instance_id == *resolved_inst
            {
                return cached.detail.clone();
            }

            let Ok(conn) = open_read_only_sqlite(db_path) else {
                return detail;
            };
            let (parsed_steps, steps_ok) = parse_conversation_steps(&conn, false);
            detail.checkpoints = parsed_steps.checkpoints;

            let (gen_rows, gen_ok) = parse_gen_metadata_rows(
                &conn,
                &parsed_steps.ts_by_step,
                self.label_fn.as_ref(),
                &enum_overrides,
            );
            if !gen_ok && gen_rows.is_empty() {
                return detail;
            }

            let mut turns: Vec<TurnDetail> = Vec::with_capacity(gen_rows.len());
            let mut prev_prompt = 0i64;
            let mut prev_cache_pct = 0.0f64;
            let mut prev_ts = 0i64;
            let mut prev_model = String::new();
            let mut tps_sum = 0.0f64;
            let mut tps_count = 0usize;

            for gr in gen_rows {
                let prompt = gr.inp + gr.cache;
                let mut delta = prompt;
                let mut compacted = false;
                if prev_prompt > 0 {
                    delta = prompt - prev_prompt;
                    if prev_prompt - prompt > 5000
                        && (prompt as f64) <= (prev_prompt as f64) * 0.75
                    {
                        compacted = true;
                        detail.compacted_count += 1;
                    }
                }

                let sm = compute_speed_metrics(
                    gr.inp,
                    gr.cache,
                    gr.out,
                    gr.resp,
                    gr.ttft_ms,
                    gr.stream_ms,
                );
                let p = pr.pricing_for_model(&gr.model_name, &gr.mid);
                let cc = compute_call_cost_with_pricing(
                    p, gr.inp, gr.cache, gr.out, gr.think, gr.resp, mode,
                );

                let is_spike = !turns.is_empty()
                    && !compacted
                    && (delta >= 25_000
                        || (prev_prompt > 0
                            && delta >= 15_000
                            && (delta as f64) >= (prev_prompt as f64) * 0.25));

                let mut is_cache_bust = false;
                let mut bust_reason = String::new();
                let mut wasted_usd = 0.0f64;
                if !turns.is_empty() && prompt >= 15_000 && sm.cache_pct < 40.0 {
                    if compacted {
                        is_cache_bust = true;
                        bust_reason = "compaction".to_string();
                    } else if prev_prompt >= 15_000
                        && (prev_cache_pct >= 70.0
                            || (!prev_model.is_empty() && prev_model != gr.model_name))
                    {
                        is_cache_bust = true;
                        bust_reason = if !prev_model.is_empty() && prev_model != gr.model_name {
                            "model_switch".to_string()
                        } else if prev_ts > 0 && gr.ts > 0 && gr.ts - prev_ts >= 300 {
                            "idle_ttl".to_string()
                        } else {
                            "prefix_change".to_string()
                        };
                        wasted_usd = estimate_cache_bust_waste_usd_with_pricing(
                            p, gr.inp, gr.cache, mode,
                        );
                    }
                }

                prev_prompt = prompt;
                prev_cache_pct = sm.cache_pct;
                if gr.ts > 0 {
                    prev_ts = gr.ts;
                }
                prev_model = gr.model_name.clone();

                detail.total_input_tokens += gr.inp;
                detail.total_cache_tokens += gr.cache;
                detail.total_output_tokens += gr.out;
                detail.total_thinking_tokens += gr.think;
                detail.total_response_tokens += gr.resp;
                detail.total_usd += cc.total_usd;
                detail.model_name = gr.model_name.clone();
                if gr.out > 0 {
                    detail.last_output_tokens = gr.out;
                }
                if sm.tps > 0.0 {
                    tps_sum += sm.tps;
                    tps_count += 1;
                    detail.last_tps = sm.tps;
                    if sm.tps > detail.peak_tps {
                        detail.peak_tps = sm.tps;
                    }
                }
                if gr.ttft_ms > 0 {
                    detail.last_ttft_ms = gr.ttft_ms;
                }
                if sm.prefill_tps > 0.0 {
                    detail.last_prefill_tps = sm.prefill_tps;
                }

                let time_str = if gr.ts > 0 {
                    DateTime::<Utc>::from_timestamp(gr.ts, 0)
                        .map(|dt| dt.with_timezone(&Local).format("%H:%M:%S").to_string())
                        .unwrap_or_default()
                } else {
                    String::new()
                };

                turns.push(TurnDetail {
                    turn: turns.len() + 1,
                    gen_index: gr.gidx,
                    timestamp: gr.ts,
                    time_str,
                    model_name: gr.model_name,
                    prompt_tokens: prompt,
                    input_tokens: gr.inp,
                    cache_tokens: gr.cache,
                    context_delta: delta,
                    output_tokens: gr.out,
                    thinking_tokens: gr.think,
                    response_tokens: gr.resp,
                    ttft_ms: gr.ttft_ms,
                    stream_ms: gr.stream_ms,
                    total_ms: sm.total_ms,
                    tps: sm.tps,
                    stream_tps: sm.stream_tps,
                    prefill_tps: sm.prefill_tps,
                    cache_hit_pct: sm.cache_pct,
                    cost_usd: cc.total_usd,
                    compacted,
                    spike: is_spike,
                    cache_bust: is_cache_bust,
                    cache_bust_reason: bust_reason,
                    wasted_usd,
                    user_snippet: parsed_steps
                        .user_by_gen
                        .get(&gr.gidx)
                        .cloned()
                        .unwrap_or_default(),
                    agent_snippet: parsed_steps
                        .agent_by_gen
                        .get(&gr.gidx)
                        .cloned()
                        .unwrap_or_default(),
                    tools: parsed_steps
                        .tools_by_gen
                        .get(&gr.gidx)
                        .cloned()
                        .unwrap_or_default(),
                });
            }

            if tps_count > 0 {
                detail.avg_tps = round1(tps_sum / tps_count as f64);
            }
            let prompt_den = detail.total_input_tokens + detail.total_cache_tokens;
            if prompt_den > 0 {
                detail.cache_hit_pct =
                    round1((detail.total_cache_tokens as f64) * 100.0 / (prompt_den as f64));
            }
            if !turns.is_empty() {
                detail.forensics = Some(build_forensics_summary(&turns, detail.cache_hit_pct));
            }
            if turns.len() > 60 {
                turns = turns.split_off(turns.len() - 60);
            }
            detail.turns = turns;

            if steps_ok
                && gen_ok
                && let Ok(mut guard) = self.detail_cache.write()
            {
                guard.seq = guard.seq.wrapping_add(1);
                let seq = guard.seq;
                if guard.entries.len() >= MAX_DETAIL_CACHE_ENTRIES
                    && !guard.entries.contains_key(&cache_key)
                    && let Some(oldest_key) = guard
                        .entries
                        .iter()
                        .min_by_key(|(_, v)| v.used_at)
                        .map(|(k, _)| k.clone())
                {
                    guard.entries.remove(&oldest_key);
                }
                guard.entries.insert(
                    cache_key,
                    CachedDetail {
                        sig,
                        pricing_gen,
                        title: detail.title.clone(),
                        workspace: detail.workspace.clone(),
                        detail: detail.clone(),
                        used_at: seq,
                    },
                );
            }

            return detail;
        }

        // DB not found on disk -> try FTS transcript restore
        if let Some(mut restored) = self.restore_transcript_from_fts(instances, instance_id, cascade_id)
        {
            if let Some(sm) = metas.get(&format!("{}:{cascade_id}", restored.instance_id)) {
                if restored.title.is_empty() {
                    restored.title = sm.title.clone();
                }
                if restored.workspace.is_empty() {
                    restored.workspace = sm.workspace.clone();
                }
            }
            return restored;
        }

        // Transcript gone and nothing indexed -> preserve summary metadata if available
        for inst in instances {
            if !instance_id.is_empty() && instance_id != "all" && inst.id != instance_id {
                continue;
            }
            if let Some(sm) = metas.get(&format!("{}:{cascade_id}", inst.id)) {
                detail.instance_id = inst.id.clone();
                detail.title = sm.title.clone();
                detail.workspace = sm.workspace.clone();
                break;
            }
        }
        detail
    }
}

pub(crate) fn find_conversation_db(
    instances: &[Instance],
    inst_filter: &str,
    cascade_id: &str,
) -> Option<(PathBuf, String)> {
    if !UUID_RE.is_match(cascade_id) {
        return None;
    }
    let search = |match_filter: bool| -> Option<(PathBuf, String)> {
        for inst in instances {
            if match_filter
                && !inst_filter.is_empty()
                && inst_filter != "all"
                && inst.id != inst_filter
            {
                continue;
            }
            for gdir in &inst.gemini_dirs {
                let conv_dir = Path::new(gdir).join("conversations");
                let cand = conv_dir.join(format!("{cascade_id}.db"));
                if cand.parent() != Some(conv_dir.as_path()) {
                    continue;
                }
                if cand.is_file() {
                    return Some((cand, inst.id.clone()));
                }
            }
        }
        None
    };
    search(true).or_else(|| {
        if !inst_filter.is_empty() && inst_filter != "all" {
            search(false)
        } else {
            None
        }
    })
}

pub(crate) struct ParsedConversationSteps {
    pub user_by_gen: HashMap<i32, String>,
    pub agent_by_gen: HashMap<i32, String>,
    pub tools_by_gen: HashMap<i32, Vec<TurnTool>>,
    pub ts_by_step: HashMap<i32, i64>,
    pub checkpoints: Vec<CheckpointDetail>,
}

pub(crate) fn parse_conversation_steps(
    conn: &Connection,
    full_body: bool,
) -> (ParsedConversationSteps, bool) {
    let mut out = ParsedConversationSteps {
        user_by_gen: HashMap::new(),
        agent_by_gen: HashMap::new(),
        tools_by_gen: HashMap::new(),
        ts_by_step: HashMap::new(),
        checkpoints: Vec::new(),
    };
    let Ok(mut stmt) = conn.prepare(
        "SELECT idx, step_type, metadata, \
         CASE WHEN step_type IN (14, 15, 23) THEN step_payload ELSE NULL END \
         FROM steps ORDER BY idx ASC",
    ) else {
        return (out, false);
    };
    let Ok(rows) = stmt.query_map([], |row| {
        Ok((
            row.get::<_, i32>(0)?,
            row.get::<_, i32>(1)?,
            row.get::<_, Option<Vec<u8>>>(2)?,
            row.get::<_, Option<Vec<u8>>>(3)?,
        ))
    }) else {
        return (out, false);
    };

    let mut pending_user = String::new();
    let mut ok = true;

    for row in rows {
        let Ok((idx, stype, meta, pay)) = row else {
            ok = false;
            continue;
        };
        let dm = meta
            .as_deref()
            .map(decode_step_metadata)
            .unwrap_or_default();
        if dm.timestamp > 0 {
            out.ts_by_step.insert(idx, dm.timestamp);
        }

        if let Some(pay_bytes) = pay.as_deref() {
            match decode_step_payload(stype, pay_bytes) {
                DecodedStepPayload::UserInput { text } => {
                    let cleaned = if full_body {
                        clean_export_body(&text)
                    } else {
                        clean_snippet(&text, 180)
                    };
                    if !cleaned.is_empty() {
                        pending_user = cleaned;
                    }
                }
                DecodedStepPayload::Checkpoint {
                    index,
                    start_step,
                    end_step,
                    intent,
                } => {
                    let cleaned = if full_body {
                        clean_export_body(&intent)
                    } else {
                        clean_snippet(&intent, 100)
                    };
                    out.checkpoints.push(CheckpointDetail {
                        index,
                        start_step,
                        end_step,
                        intent: cleaned,
                    });
                }
                DecodedStepPayload::PlannerResponse { text } => {
                    if let Some(g_idx) = dm.gen_index {
                        let cleaned = if full_body {
                            clean_export_body(&text)
                        } else {
                            clean_snippet(&text, 200)
                        };
                        if !cleaned.is_empty() {
                            out.agent_by_gen.insert(g_idx, cleaned);
                        }
                    }
                }
                DecodedStepPayload::None => {}
            }
        }

        let Some(g_idx) = dm.gen_index else {
            continue;
        };
        if !pending_user.is_empty() && !out.user_by_gen.contains_key(&g_idx) {
            out.user_by_gen.insert(g_idx, std::mem::take(&mut pending_user));
        }
        let tool_name = dm.tool_name.trim();
        if !tool_name.is_empty() {
            let mut tok = dm.tool_tokens;
            if tok <= 0 && !dm.tool_args_json.is_empty() {
                tok = ((dm.tool_args_json.len() / 4).max(1)) as i64;
            }
            out.tools_by_gen.entry(g_idx).or_default().push(TurnTool {
                name: tool_name.to_string(),
                summary: summarize_tool_args(&dm.tool_args_json),
                tokens: tok,
            });
        }
    }

    (out, ok)
}

pub(crate) struct ParsedGenRow {
    pub gidx: i32,
    pub ts: i64,
    pub mid: String,
    pub model_name: String,
    pub inp: i64,
    pub out: i64,
    pub cache: i64,
    pub think: i64,
    pub resp: i64,
    pub ttft_ms: i64,
    pub stream_ms: i64,
}

pub(crate) fn parse_gen_metadata_rows(
    conn: &Connection,
    ts_by_step: &HashMap<i32, i64>,
    label_fn: Option<&ModelLabelFn>,
    enum_overrides: &HashMap<u64, String>,
) -> (Vec<ParsedGenRow>, bool) {
    let Ok(mut stmt) = conn.prepare("SELECT idx, data FROM gen_metadata ORDER BY idx ASC") else {
        return (Vec::new(), false);
    };
    let Ok(rows) = stmt.query_map([], |row| {
        Ok((row.get::<_, i32>(0)?, row.get::<_, Vec<u8>>(1)?))
    }) else {
        return (Vec::new(), false);
    };

    let mut out = Vec::new();
    let mut ok = true;
    for row in rows {
        let Ok((gidx, blob)) = row else {
            ok = false;
            continue;
        };
        let Some(gm) = decode_gen_metadata(&blob) else {
            continue;
        };
        let inp = gm.usage.input;
        let out_tok = gm.usage.output;
        let cache = gm.usage.cache;
        let think = gm.usage.thinking;
        let mut resp = gm.usage.resp;
        if resp <= 0 && out_tok > think {
            resp = out_tok - think;
        }
        if inp == 0 && cache == 0 && out_tok == 0 {
            continue;
        }
        let mut ts = 0i64;
        if let Some(step_no) = gm.last_step_index {
            if let Some(&t) = ts_by_step.get(&step_no) {
                ts = t;
            } else if let Some(&t) = ts_by_step.get(&(step_no + 1)) {
                ts = t;
            }
        }
        if ts == 0 && gm.usage.ts > 1_000_000_000 {
            ts = gm.usage.ts;
        }
        let model_name = resolve_model_name_with_enums(
            gm.model_enum,
            &gm.model_id,
            &gm.model_name,
            label_fn.map(|f| f.as_ref()),
            enum_overrides,
        );
        out.push(ParsedGenRow {
            gidx,
            ts,
            mid: gm.model_id,
            model_name,
            inp,
            out: out_tok,
            cache,
            think,
            resp,
            ttft_ms: gm.ttft_ms,
            stream_ms: gm.stream_ms,
        });
    }
    (out, ok)
}

fn build_forensics_summary(turns: &[TurnDetail], overall_cache_pct: f64) -> ForensicsSummary {
    let mut fs = ForensicsSummary {
        health_grade: "healthy".to_string(),
        total_turns: turns.len(),
        ..Default::default()
    };
    let mut tool_agg: HashMap<String, ToolTokenStat> = HashMap::new();
    let mut turns_since_compact = 0usize;
    let mut non_compact_busts = 0usize;

    for t in turns {
        if t.prompt_tokens > fs.peak_prompt_tokens {
            fs.peak_prompt_tokens = t.prompt_tokens;
        }
        if t.compacted {
            turns_since_compact = 0;
        } else {
            turns_since_compact += 1;
        }

        let mut top_tool_name = String::new();
        let mut top_tool_note = String::new();
        let mut top_tool_tok = 0i64;
        for tl in &t.tools {
            if tl.tokens >= top_tool_tok {
                top_tool_tok = tl.tokens;
                top_tool_name = tl.name.clone();
                top_tool_note = tl.summary.clone();
            }
            let st = tool_agg
                .entry(tl.name.clone())
                .or_insert_with(|| ToolTokenStat {
                    name: tl.name.clone(),
                    ..Default::default()
                });
            st.calls += 1;
            st.total_tokens += tl.tokens;
            if tl.tokens > st.max_tokens {
                st.max_tokens = tl.tokens;
                if !tl.summary.is_empty() {
                    st.sample = tl.summary.clone();
                }
            } else if st.sample.is_empty() && !tl.summary.is_empty() {
                st.sample = tl.summary.clone();
            }
        }

        if t.spike {
            fs.spike_count += 1;
            let reason = if !top_tool_name.is_empty() {
                "tool_payload"
            } else {
                "context_growth"
            };
            fs.spikes.push(ForensicsEvent {
                turn: t.turn,
                time_str: t.time_str.clone(),
                kind: "spike".to_string(),
                reason: reason.to_string(),
                delta_tokens: t.context_delta,
                prompt_tokens: t.prompt_tokens,
                cache_hit_pct: 0.0,
                wasted_usd: 0.0,
                model_name: t.model_name.clone(),
                top_tool: top_tool_name,
                top_tool_note,
            });
        }

        if t.cache_bust {
            if t.cache_bust_reason != "compaction" {
                non_compact_busts += 1;
                fs.cache_bust_count += 1;
                fs.estimated_wasted_usd += t.wasted_usd;
            }
            fs.cache_busts.push(ForensicsEvent {
                turn: t.turn,
                time_str: t.time_str.clone(),
                kind: "cache_bust".to_string(),
                reason: t.cache_bust_reason.clone(),
                delta_tokens: 0,
                prompt_tokens: t.prompt_tokens,
                cache_hit_pct: t.cache_hit_pct,
                wasted_usd: t.wasted_usd,
                model_name: t.model_name.clone(),
                top_tool: String::new(),
                top_tool_note: String::new(),
            });
        }
    }

    let mut tools: Vec<ToolTokenStat> = tool_agg.into_values().collect();
    tools.sort_by(|a, b| {
        b.total_tokens
            .cmp(&a.total_tokens)
            .then_with(|| b.calls.cmp(&a.calls))
    });
    tools.truncate(8);
    fs.top_tools = tools;

    if let Some(last) = turns.last() {
        let start = turns.len().saturating_sub(2);
        let recent_bust = turns[start..].iter().any(|t| {
            t.cache_bust && t.cache_bust_reason != "compaction" && t.prompt_tokens >= 40_000
        });
        if last.prompt_tokens >= 120_000 && !last.compacted {
            fs.compact_recommended = true;
            fs.compact_reason = "high_usage".to_string();
        } else if recent_bust {
            fs.compact_recommended = true;
            fs.compact_reason = "cache_drop".to_string();
        } else if turns_since_compact >= 20 && last.prompt_tokens >= 80_000 {
            fs.compact_recommended = true;
            fs.compact_reason = "long_uncompacted".to_string();
        }
    }

    fs.health_grade = if non_compact_busts >= 2
        || fs.estimated_wasted_usd >= 0.50
        || (turns.len() >= 12 && overall_cache_pct < 55.0 && fs.peak_prompt_tokens >= 40_000)
    {
        "critical".to_string()
    } else if non_compact_busts >= 1 || fs.spike_count >= 2 || fs.peak_prompt_tokens >= 120_000 {
        "watch".to_string()
    } else {
        "healthy".to_string()
    };

    fs
}

pub(crate) fn clean_snippet(raw: &str, max_chars: usize) -> String {
    let stripped = XML_TAG_STRIP_RE.replace_all(raw, " ");
    let joined = stripped.split_whitespace().collect::<Vec<_>>().join(" ");
    if joined.is_empty() {
        return String::new();
    }
    truncate_chars(&joined, max_chars)
}

pub(crate) fn clean_export_body(raw: &str) -> String {
    let s = XML_TAG_STRIP_RE.replace_all(raw, "");
    let s = s.replace("\r\n", "\n");
    let s = MULTI_NEWLINE_RE.replace_all(&s, "\n\n");
    s.trim().to_string()
}

pub(crate) fn truncate_chars(s: &str, max_chars: usize) -> String {
    if max_chars == 0 || s.chars().count() <= max_chars {
        return s.to_string();
    }
    let prefix: String = s.chars().take(max_chars.saturating_sub(1)).collect();
    format!("{prefix}…")
}

pub(crate) fn summarize_tool_args(args_json: &str) -> String {
    if args_json.trim().is_empty() {
        return String::new();
    }
    let Ok(Value::Object(map)) = serde_json::from_str::<Value>(args_json) else {
        return String::new();
    };
    for k in [
        "Path",
        "AbsolutePath",
        "FilePath",
        "TargetFile",
        "DirectoryPath",
    ] {
        if let Some(v) = map.get(k).and_then(Value::as_str)
            && !v.trim().is_empty()
        {
            return truncate_chars(v.trim(), 64);
        }
    }
    if let Some(s) = map.get("toolSummary").and_then(Value::as_str)
        && !s.trim().is_empty()
    {
        return truncate_chars(s.trim(), 64);
    }
    if let Some(c) = map.get("CommandLine").and_then(Value::as_str)
        && !c.trim().is_empty()
    {
        let first_line = c.trim().lines().next().unwrap_or("");
        return truncate_chars(first_line, 64);
    }
    for k in [
        "query",
        "Query",
        "SearchTerm",
        "Pattern",
        "Url",
        "Uri",
        "Role",
    ] {
        if let Some(v) = map.get(k).and_then(Value::as_str)
            && !v.trim().is_empty()
        {
            return truncate_chars(v.trim(), 64);
        }
    }
    String::new()
}
