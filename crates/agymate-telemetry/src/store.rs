//! Incremental read-only SQLite WAL telemetry store and report aggregation engine.

use crate::detail::compute_speed_metrics;
use crate::gemini_cli::{
    CachedGeminiFile, collect_gemini_cli_records, matches_source, normalize_source, record_source,
};
use crate::pricing::{
    PricingResolver, compute_call_cost_and_savings, estimate_cache_bust_waste_usd_with_pricing,
    load_active_pricing_overrides, rates_for_mode, resolve_model_name_with_enums,
};
use crate::protobuf::{decode_gen_metadata, decode_step_metadata, ProtoUsageFields};
use crate::types::{
    ANTIGRAVITY_SOURCE, AccountAggregate, BurnRate, CallRecord, CascadeSpeedSummary,
    ConversationDetail, EfficiencyInsight, GEMINI_CLI_SOURCE, HeatmapDay, IMAGE_GEN_UNIT_COST,
    ImageEvent, InstAggregate, ModelAggregate, MonthlyROI, RecentCall, TelemetryReport,
    TelemetrySummary, TrendBucket, WorkspaceAggregate,
};
use agymate_core::paths::host_home_dir;
use agymate_instances::Instance;
use anyhow::Result;
use chrono::{DateTime, Datelike, Local, TimeZone, Utc};
use regex::Regex;
use rusqlite::{Connection, OpenFlags};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, LazyLock, Mutex, RwLock};
use std::time::{Instant, UNIX_EPOCH};

pub(crate) const MAX_DETAIL_CACHE_ENTRIES: usize = 64;

pub(crate) static UUID_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
        .unwrap()
});

/// Strictly read-only SQLite opener. Never creates or mutates any database or WAL file.
pub fn open_read_only_sqlite(db_path: &Path) -> Result<Connection> {
    let conn = Connection::open_with_flags(
        db_path,
        OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    )?;
    conn.execute_batch("PRAGMA query_only = ON; PRAGMA busy_timeout = 1500;")?;
    Ok(conn)
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Hash)]
pub(crate) struct FileSig {
    pub db_mtime: i128,
    pub db_size: u64,
    pub wal_mtime: i128,
    pub wal_size: u64,
}

pub(crate) fn stat_sig(db_path: &Path) -> FileSig {
    let mut s = FileSig::default();
    if let Ok(info) = fs::metadata(db_path) {
        s.db_mtime = info
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos() as i128)
            .unwrap_or(0);
        s.db_size = info.len();
    }
    let mut wal_os = db_path.as_os_str().to_os_string();
    wal_os.push("-wal");
    if let Ok(info) = fs::metadata(Path::new(&wal_os)) {
        s.wal_mtime = info
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos() as i128)
            .unwrap_or(0);
        s.wal_size = info.len();
    }
    s
}

#[derive(Debug, Clone)]
pub(crate) struct CachedDb {
    pub sig: FileSig,
    pub records: Vec<CallRecord>,
    pub images: Vec<ImageEvent>,
}

#[derive(Debug, Clone, Default)]
pub(crate) struct SummaryMeta {
    pub instance_id: String,
    pub cascade_id: String,
    pub title: String,
    pub parent_id: String,
    pub workspace: String,
    pub status: String,
    pub step_count: i32,
    pub modified_at: String,
}

#[derive(Debug, Clone)]
pub(crate) struct CachedDetail {
    pub sig: FileSig,
    pub pricing_gen: u64,
    pub title: String,
    pub workspace: String,
    pub detail: ConversationDetail,
    pub used_at: u64,
}

#[derive(Default)]
pub(crate) struct SnapshotMemo {
    pub speed_cache: HashMap<String, HashMap<String, CascadeSpeedSummary>>,
    pub heat_cache: HashMap<String, Vec<HeatmapDay>>,
    pub saved_cache: HashMap<String, f64>,
}

/// Immutable point-in-time view of parsed telemetry records, image events, and summaries.
pub struct Snapshot {
    pub(crate) inst_key: String,
    pub(crate) sum_gen: u64,
    pub(crate) records: Vec<CallRecord>,
    pub(crate) images: Vec<ImageEvent>,
    pub(crate) summary_meta: HashMap<String, SummaryMeta>,
    pub(crate) max_rec_ts: i64,
    pub(crate) memo: Mutex<SnapshotMemo>,
}

impl Snapshot {
    pub fn records(&self) -> &[CallRecord] {
        &self.records
    }

    pub fn images(&self) -> &[ImageEvent] {
        &self.images
    }

    /// Computes today's cache savings for `inst_filter` directly from an immutable Snapshot.
    pub fn today_saved_by_cache_usd(
        &self,
        instances: &[Instance],
        mode: &str,
        inst_filter: &str,
    ) -> f64 {
        if self.records.is_empty() {
            return 0.0;
        }
        let mode = if mode.is_empty() { "std" } else { mode };
        if mode == "nc_std" || mode == "nc_promo" {
            return 0.0;
        }
        let now = Local::now();
        let (start_ts, end_ts, _, _) = resolve_bounds("today", now);
        let mut pr = PricingResolver::new();

        let cache_key = if end_ts >= self.max_rec_ts {
            let tz_off = now.offset().local_minus_utc();
            let k = format!(
                "{mode}\x1d{}\x1d{start_ts}:{tz_off}\x1d{}",
                build_account_filter_cache_key(instances, inst_filter),
                pr.generation
            );
            if let Ok(memo) = self.memo.lock()
                && let Some(&cached) = memo.saved_cache.get(&k)
            {
                return cached;
            }
            Some(k)
        } else {
            None
        };

        let (acct_by_inst, _) = build_account_lookup(instances);
        let mut total_saved = 0.0f64;
        for r in &self.records {
            if r.cache_read <= 0 || r.timestamp < start_ts || r.timestamp > end_ts {
                continue;
            }
            let acct = acct_by_inst.get(&r.instance_id).map(String::as_str).unwrap_or("");
            if !matches_filter(&r.instance_id, acct, inst_filter) {
                continue;
            }
            let p = pr.pricing_for_model(&r.model_name, &r.model_id);
            let (r_in, r_cache, _) = rates_for_mode(p, mode);
            let saved = (r.cache_read as f64) * (r_in - r_cache) / 1_000_000.0;
            if saved > 0.0 {
                total_saved += saved;
            }
        }

        if let Some(k) = cache_key
            && let Ok(mut memo) = self.memo.lock()
        {
            memo.saved_cache.insert(k, total_saved);
        }
        total_saved
    }
}

pub type ModelLabelFn = Arc<dyn Fn(&str) -> Option<String> + Send + Sync>;

#[derive(Default)]
struct SnapState {
    latest_snap: Option<Arc<Snapshot>>,
    latest_sum_key: String,
    latest_sum_gen: u64,
    latest_sum_map: Option<Arc<HashMap<String, SummaryMeta>>>,
    gemini_cli_tmp_dir: Option<PathBuf>,
}

#[derive(Default)]
struct SummaryCollectState {
    summary_sigs: HashMap<PathBuf, FileSig>,
    summary_by_db: HashMap<PathBuf, Vec<SummaryMeta>>,
}

#[derive(Default)]
pub(crate) struct CollectState {
    pub db_cache: HashMap<PathBuf, CachedDb>,
    pub gemini_cli_cache: HashMap<PathBuf, CachedGeminiFile>,
    pub gemini_cli_records: Vec<CallRecord>,
}

#[derive(Default)]
pub(crate) struct DetailCacheState {
    pub entries: HashMap<String, CachedDetail>,
    pub seq: u64,
}

/// Incremental read-only SQLite WAL telemetry store with bounded 64-entry detail LRU cache.
pub struct TelemetryStore {
    snap: RwLock<SnapState>,
    sum_collect: Mutex<SummaryCollectState>,
    pub(crate) collect: Mutex<CollectState>,
    pub(crate) detail_cache: RwLock<DetailCacheState>,
    pub(crate) label_fn: Option<ModelLabelFn>,
}

impl Default for TelemetryStore {
    fn default() -> Self {
        Self::new(None)
    }
}

impl TelemetryStore {
    pub fn new(label_fn: Option<ModelLabelFn>) -> Self {
        Self {
            snap: RwLock::new(SnapState::default()),
            sum_collect: Mutex::new(SummaryCollectState::default()),
            collect: Mutex::new(CollectState::default()),
            detail_cache: RwLock::new(DetailCacheState::default()),
            label_fn,
        }
    }

    /// Overrides the root directory scanned for Gemini CLI session files (`<dir>/**/chats/session-*.json`).
    pub fn set_gemini_cli_tmp_dir(&self, dir: Option<PathBuf>) {
        if let Ok(mut guard) = self.snap.write() {
            guard.gemini_cli_tmp_dir = dir;
        }
    }

    pub(crate) fn effective_gemini_cli_tmp_dir(&self) -> PathBuf {
        if let Ok(guard) = self.snap.read()
            && let Some(ref d) = guard.gemini_cli_tmp_dir
        {
            return d.clone();
        }
        let home = host_home_dir();
        if home.as_os_str().is_empty() {
            PathBuf::new()
        } else {
            home.join(".gemini").join("tmp")
        }
    }

    pub fn latest_snapshot(&self) -> Option<Arc<Snapshot>> {
        self.snap
            .read()
            .ok()
            .and_then(|g| g.latest_snap.clone())
    }

    pub fn snapshot(&self, instances: &[Instance]) -> Arc<Snapshot> {
        let (snap, _) = self.collect_snapshot(instances);
        snap
    }

    pub fn today_saved_by_cache_usd(
        &self,
        instances: &[Instance],
        mode: &str,
        inst_filter: &str,
    ) -> f64 {
        self.snapshot(instances)
            .today_saved_by_cache_usd(instances, mode, inst_filter)
    }

    pub(crate) fn evict_deleted_dbs(&self, db_paths: &[PathBuf]) {
        if db_paths.is_empty() {
            return;
        }
        if let Ok(mut c) = self.collect.lock() {
            for p in db_paths {
                c.db_cache.remove(p);
            }
        }
        if let Ok(mut d) = self.detail_cache.write() {
            let prefixes: Vec<String> = db_paths
                .iter()
                .map(|p| format!("{}\0", p.to_string_lossy()))
                .collect();
            d.entries
                .retain(|k, _| !prefixes.iter().any(|pref| k.starts_with(pref)));
        }
        if let Ok(mut s) = self.snap.write() {
            s.latest_snap = None;
        }
    }

    pub(crate) fn get_summaries(
        &self,
        instances: &[Instance],
    ) -> (Arc<HashMap<String, SummaryMeta>>, u64) {
        struct SumTarget {
            inst_id: String,
            db_path: PathBuf,
        }
        let mut targets = Vec::new();
        let mut active_dbs: HashSet<PathBuf> = HashSet::new();
        let mut key_builder = String::new();
        for inst in instances {
            for gdir in &inst.gemini_dirs {
                let sum_db = Path::new(gdir).join("conversation_summaries.db");
                if !sum_db.is_file() {
                    continue;
                }
                key_builder.push_str(&inst.id);
                key_builder.push('=');
                key_builder.push_str(&sum_db.to_string_lossy());
                key_builder.push('\x1e');
                active_dbs.insert(sum_db.clone());
                targets.push(SumTarget {
                    inst_id: inst.id.clone(),
                    db_path: sum_db,
                });
            }
        }

        let mut sc = self
            .sum_collect
            .lock()
            .unwrap_or_else(|e| e.into_inner());

        let mut changed = false;
        let mut seen_refreshed: HashSet<PathBuf> = HashSet::with_capacity(active_dbs.len());
        for tgt in &targets {
            if !seen_refreshed.insert(tgt.db_path.clone()) {
                continue;
            }
            let sig = stat_sig(&tgt.db_path);
            if sc.summary_sigs.get(&tgt.db_path) == Some(&sig) {
                continue;
            }
            let Ok(conn) = open_read_only_sqlite(&tgt.db_path) else {
                continue;
            };
            let mut stmt = match conn.prepare(
                "SELECT conversation_id, COALESCE(title, ''), COALESCE(parent_conversation_id, ''), \
                 COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), \
                 COALESCE(last_modified_time, '') FROM conversation_summaries",
            ) {
                Ok(s) => s,
                Err(_) => continue,
            };
            let rows_res = stmt.query_map([], |row| {
                let cid: String = row.get(0)?;
                let title: String = row.get(1)?;
                let pid: String = row.get(2)?;
                let ws: String = row.get(3)?;
                let status: String = row.get(4)?;
                let steps: i32 = row.get(5)?;
                let mod_at: String = row.get(6)?;
                Ok(SummaryMeta {
                    instance_id: String::new(),
                    cascade_id: cid,
                    title,
                    parent_id: pid,
                    workspace: clean_workspace_uri(&ws),
                    status,
                    step_count: steps,
                    modified_at: mod_at,
                })
            });
            if let Ok(iter) = rows_res {
                let mut parsed = Vec::new();
                for r in iter.flatten() {
                    parsed.push(r);
                }
                sc.summary_by_db.insert(tgt.db_path.clone(), parsed);
                sc.summary_sigs.insert(tgt.db_path.clone(), sig);
                changed = true;
            }
        }

        let prev_len = sc.summary_sigs.len();
        sc.summary_sigs.retain(|k, _| active_dbs.contains(k));
        sc.summary_by_db.retain(|k, _| active_dbs.contains(k));
        if sc.summary_sigs.len() != prev_len {
            changed = true;
        }

        {
            let sg = self.snap.read().unwrap_or_else(|e| e.into_inner());
            if !changed
                && sg.latest_sum_key == key_builder
                && let Some(ref m) = sg.latest_sum_map
            {
                return (m.clone(), sg.latest_sum_gen);
            }
        }

        let total: usize = targets
            .iter()
            .map(|t| sc.summary_by_db.get(&t.db_path).map_or(0, Vec::len))
            .sum();
        let mut next_map = HashMap::with_capacity(total);
        for tgt in &targets {
            if let Some(list) = sc.summary_by_db.get(&tgt.db_path) {
                for m in list {
                    let mut copy = m.clone();
                    copy.instance_id = tgt.inst_id.clone();
                    next_map.insert(format!("{}:{}", tgt.inst_id, copy.cascade_id), copy);
                }
            }
        }
        let next_arc = Arc::new(next_map);
        let mut sg = self.snap.write().unwrap_or_else(|e| e.into_inner());
        sg.latest_sum_key = key_builder;
        sg.latest_sum_gen = sg.latest_sum_gen.wrapping_add(1);
        sg.latest_sum_map = Some(next_arc.clone());
        (next_arc, sg.latest_sum_gen)
    }

    pub(crate) fn collect_snapshot(&self, instances: &[Instance]) -> (Arc<Snapshot>, f64) {
        let t0 = Instant::now();
        let gemini_tmp_dir = self.effective_gemini_cli_tmp_dir();
        let inst_key = format!(
            "{}\x1d{}",
            build_inst_list_key(instances),
            gemini_tmp_dir.to_string_lossy()
        );

        let (sum_meta, sum_gen) = self.get_summaries(instances);

        struct DbTarget {
            inst_id: String,
            path: PathBuf,
            sig: FileSig,
        }
        let mut targets = Vec::new();
        let mut seen_paths: HashSet<PathBuf> = HashSet::new();
        let mut seen_cids: HashSet<String> = HashSet::new();

        for inst in instances {
            for gdir in &inst.gemini_dirs {
                let conv_dir = Path::new(gdir).join("conversations");
                let Ok(entries) = fs::read_dir(&conv_dir) else {
                    continue;
                };
                for ent in entries.flatten() {
                    let path = ent.path();
                    if path.extension().and_then(|e| e.to_str()) != Some("db") {
                        continue;
                    }
                    let Some(cid) = path.file_stem().and_then(|s| s.to_str()) else {
                        continue;
                    };
                    let dedup_key = format!("{}:{cid}", inst.id);
                    if seen_paths.contains(&path) || seen_cids.contains(&dedup_key) {
                        continue;
                    }
                    seen_paths.insert(path.clone());
                    seen_cids.insert(dedup_key);
                    let sig = stat_sig(&path);
                    targets.push(DbTarget {
                        inst_id: inst.id.clone(),
                        path,
                        sig,
                    });
                }
            }
        }

        let mut cs = self.collect.lock().unwrap_or_else(|e| e.into_inner());
        let prev_db_len = cs.db_cache.len();
        cs.db_cache.retain(|k, _| seen_paths.contains(k));
        let stale_removed = cs.db_cache.len() != prev_db_len;

        let mut dirty_indices = Vec::new();
        for (i, tgt) in targets.iter().enumerate() {
            let up_to_date = cs
                .db_cache
                .get(&tgt.path)
                .is_some_and(|c| c.sig == tgt.sig);
            if !up_to_date {
                dirty_indices.push(i);
            }
        }

        let (gemini_recs, gemini_changed) = {
            let CollectState {
                gemini_cli_cache,
                gemini_cli_records,
                ..
            } = &mut *cs;
            collect_gemini_cli_records(&gemini_tmp_dir, gemini_cli_cache, gemini_cli_records)
        };

        let prev = self
            .snap
            .read()
            .ok()
            .and_then(|g| g.latest_snap.clone());

        if let Some(prev_snap) = prev
            && prev_snap.inst_key == inst_key
            && prev_snap.sum_gen == sum_gen
            && !stale_removed
            && dirty_indices.is_empty()
            && !gemini_changed
        {
            let elapsed_ms = t0.elapsed().as_micros() as f64 / 1000.0;
            return (prev_snap, elapsed_ms);
        }

        for idx in dirty_indices {
            let tgt = &targets[idx];
            if let Some((recs, imgs)) = self.parse_single_db(&tgt.inst_id, &tgt.path) {
                cs.db_cache.insert(
                    tgt.path.clone(),
                    CachedDb {
                        sig: tgt.sig,
                        records: recs,
                        images: imgs,
                    },
                );
            }
        }

        let mut total_recs = gemini_recs.len();
        let mut total_imgs = 0usize;
        for tgt in &targets {
            if let Some(c) = cs.db_cache.get(&tgt.path) {
                total_recs += c.records.len();
                total_imgs += c.images.len();
            }
        }
        let mut all_records = Vec::with_capacity(total_recs);
        let mut all_images = Vec::with_capacity(total_imgs);
        for tgt in &targets {
            if let Some(c) = cs.db_cache.get(&tgt.path) {
                all_records.extend(c.records.iter().cloned());
                all_images.extend(c.images.iter().cloned());
            }
        }
        all_records.extend(gemini_recs);

        let max_rec_ts = all_records
            .iter()
            .map(|r| r.timestamp)
            .max()
            .unwrap_or(0);

        let next_snap = Arc::new(Snapshot {
            inst_key,
            sum_gen,
            records: all_records,
            images: all_images,
            summary_meta: (*sum_meta).clone(),
            max_rec_ts,
            memo: Mutex::new(SnapshotMemo::default()),
        });

        if let Ok(mut sg) = self.snap.write() {
            sg.latest_snap = Some(next_snap.clone());
        }
        let elapsed_ms = t0.elapsed().as_micros() as f64 / 1000.0;
        (next_snap, elapsed_ms)
    }

    fn parse_single_db(&self, inst_id: &str, db_path: &Path) -> Option<(Vec<CallRecord>, Vec<ImageEvent>)> {
        let cid = db_path
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_string();
        let (enum_overrides, _) = load_active_pricing_overrides();
        let conn = open_read_only_sqlite(db_path).ok()?;

        struct StepEntry {
            ts: i64,
            u9: ProtoUsageFields,
        }
        let mut step_map: HashMap<String, StepEntry> = HashMap::new();
        let mut step_idx_ts: HashMap<i32, i64> = HashMap::new();
        let mut img_events: Vec<ImageEvent> = Vec::new();
        let mut ok = true;

        if let Ok(mut stmt) = conn.prepare("SELECT idx, metadata FROM steps WHERE metadata IS NOT NULL") {
            let rows_res = stmt.query_map([], |row| {
                let idx: i32 = row.get(0)?;
                let meta: Vec<u8> = row.get(1)?;
                Ok((idx, meta))
            });
            match rows_res {
                Ok(iter) => {
                    for row in iter {
                        let Ok((idx, meta)) = row else {
                            ok = false;
                            continue;
                        };
                        let dm = decode_step_metadata(&meta);
                        step_idx_ts.insert(idx, dm.timestamp);
                        if dm.tool_name == "generate_image" {
                            img_events.push(ImageEvent {
                                timestamp: dm.timestamp,
                                instance_id: inst_id.to_string(),
                                cascade_id: cid.clone(),
                            });
                        }
                        if let Some(u9) = dm.usage {
                            let bot_id = if u9.bot_id.is_empty() {
                                format!("step_{idx}")
                            } else {
                                u9.bot_id.clone()
                            };
                            step_map.insert(
                                bot_id,
                                StepEntry {
                                    ts: dm.timestamp,
                                    u9,
                                },
                            );
                        }
                    }
                }
                Err(_) => ok = false,
            }
        } else {
            ok = false;
        }

        let mut records: Vec<CallRecord> = Vec::new();
        let mut seen_bots: HashSet<String> = HashSet::new();

        if let Ok(mut stmt) = conn.prepare("SELECT idx, data FROM gen_metadata") {
            let rows_res = stmt.query_map([], |row| {
                let gidx: i32 = row.get(0)?;
                let blob: Vec<u8> = row.get(1)?;
                Ok((gidx, blob))
            });
            match rows_res {
                Ok(iter) => {
                    for row in iter {
                        let Ok((gidx, blob)) = row else {
                            ok = false;
                            continue;
                        };
                        let Some(gm) = decode_gen_metadata(&blob) else {
                            continue;
                        };
                        let bot_id = if gm.usage.bot_id.is_empty() {
                            format!("gen_{gidx}")
                        } else {
                            gm.usage.bot_id.clone()
                        };
                        seen_bots.insert(bot_id.clone());

                        let mut ts = 0i64;
                        if let Some(se) = step_map.get(&bot_id) {
                            ts = se.ts;
                        } else if let Some(lsi) = gm.last_step_index {
                            if let Some(&t) = step_idx_ts.get(&lsi) {
                                ts = t;
                            } else if let Some(&t) = step_idx_ts.get(&(lsi + 1)) {
                                ts = t;
                            }
                        }
                        if ts == 0 && gm.usage.ts > 1_000_000_000 {
                            ts = gm.usage.ts;
                        }

                        let inp = gm.usage.input;
                        let out = gm.usage.output;
                        let cache = gm.usage.cache;
                        if inp == 0 && cache == 0 && out == 0 {
                            continue;
                        }

                        let model_name = resolve_model_name_with_enums(
                            gm.model_enum,
                            &gm.model_id,
                            &gm.model_name,
                            self.label_fn.as_deref(),
                            &enum_overrides,
                        );
                        records.push(CallRecord {
                            source: ANTIGRAVITY_SOURCE.to_string(),
                            gen_index: gidx,
                            timestamp: ts,
                            instance_id: inst_id.to_string(),
                            cascade_id: cid.clone(),
                            model_enum: gm.model_enum,
                            model_id: gm.model_id,
                            model_name,
                            input: inp,
                            cache_read: cache,
                            output: out,
                            thinking: gm.usage.thinking,
                            response_out: gm.usage.resp,
                            ttft_ms: gm.ttft_ms,
                            stream_ms: gm.stream_ms,
                        });
                    }
                }
                Err(_) => ok = false,
            }
        } else {
            ok = false;
        }

        for (bot_id, se) in step_map {
            if seen_bots.contains(&bot_id) {
                continue;
            }
            if se.u9.input == 0 && se.u9.cache == 0 && se.u9.output == 0 {
                continue;
            }
            let model_name = resolve_model_name_with_enums(
                se.u9.model_enum,
                "",
                "",
                self.label_fn.as_deref(),
                &enum_overrides,
            );
            records.push(CallRecord {
                source: ANTIGRAVITY_SOURCE.to_string(),
                gen_index: 0,
                timestamp: se.ts,
                instance_id: inst_id.to_string(),
                cascade_id: cid.clone(),
                model_enum: se.u9.model_enum,
                model_id: String::new(),
                model_name,
                input: se.u9.input,
                cache_read: se.u9.cache,
                output: se.u9.output,
                thinking: se.u9.thinking,
                response_out: se.u9.resp,
                ttft_ms: 0,
                stream_ms: 0,
            });
        }

        if ok { Some((records, img_events)) } else { None }
    }

    /// Queries aggregated token telemetry & API valuation.
    pub fn query_report(
        &self,
        instances: &[Instance],
        preset: &str,
        mode: &str,
        instance_filter: &str,
        workspace_filter: &str,
        source: &str,
    ) -> TelemetryReport {
        self.query_report_with_sub(
            instances,
            preset,
            mode,
            instance_filter,
            workspace_filter,
            source,
            0.0,
        )
    }

    /// Queries aggregated token telemetry & API valuation including optional monthly subscription ROI baseline.
    #[allow(clippy::too_many_arguments)]
    pub fn query_report_with_sub(
        &self,
        instances: &[Instance],
        preset: &str,
        mode: &str,
        instance_filter: &str,
        workspace_filter: &str,
        source: &str,
        ultra_sub_usd: f64,
    ) -> TelemetryReport {
        let preset = if preset.trim().is_empty() {
            "today"
        } else {
            preset.trim()
        };
        let mode = if mode.trim().is_empty() {
            "std"
        } else {
            mode.trim()
        };
        let workspace_filter = {
            let w = workspace_filter.trim();
            if w.is_empty() { "all" } else { w }
        };
        let norm_source = normalize_source(source);
        let ultra_sub_usd = ultra_sub_usd.max(0.0);

        let (snap, scan_ms) = self.collect_snapshot(instances);
        let records = &snap.records;
        let imgs = &snap.images;
        let metas = &snap.summary_meta;

        let mut has_agy = !imgs.is_empty();
        let mut has_gemini = false;
        for r in records {
            if record_source(&r.source) == GEMINI_CLI_SOURCE {
                has_gemini = true;
            } else {
                has_agy = true;
            }
            if has_agy && has_gemini {
                break;
            }
        }
        let mut available_sources = Vec::new();
        if has_agy {
            available_sources.push(ANTIGRAVITY_SOURCE.to_string());
        }
        if has_gemini {
            available_sources.push(GEMINI_CLI_SOURCE.to_string());
        }

        let mut pr = PricingResolver::new();
        let now = Local::now();
        let now_unix = now.timestamp();
        let (start_ts, end_ts, preset_label, gran) = resolve_bounds(preset, now);

        let month_start = Local
            .with_ymd_and_hms(now.year(), now.month(), 1, 0, 0, 0)
            .single()
            .map(|dt| dt.timestamp())
            .unwrap_or(0);
        let mut main_month_usd = 0.0f64;
        let mut all_month_usd = 0.0f64;

        let cut_15m = now_unix - 900;
        let mut tokens_15m = 0i64;
        let mut usd_15m = 0.0f64;
        let mut calls_15m = 0usize;

        #[derive(Default)]
        struct ModelBucket {
            calls: usize,
            inp: i64,
            cache: i64,
            out: i64,
            usd: f64,
        }
        struct WsBucket {
            agg: WorkspaceAggregate,
            session_set: HashSet<String>,
            model_cost: HashMap<String, f64>,
        }
        struct RecentCandidate<'a> {
            rec: &'a CallRecord,
            acct: String,
            eff_ws: String,
            usd: f64,
        }
        struct WindowRec<'a> {
            rec: &'a CallRecord,
            eff_ws: String,
            ws_match: bool,
        }

        let mut model_map: HashMap<String, ModelBucket> = HashMap::new();
        let mut inst_map: HashMap<String, InstAggregate> = HashMap::new();
        let mut acct_map: HashMap<String, AccountAggregate> = HashMap::new();
        let mut acct_inst_set: HashMap<String, HashSet<String>> = HashMap::new();
        let mut ws_map: HashMap<String, WsBucket> = HashMap::new();
        let mut trend_map: HashMap<String, TrendBucket> = HashMap::new();
        let (acct_by_inst, label_by_inst) = build_account_lookup(instances);

        let mut summary = TelemetrySummary::default();
        let mut recent_cands: Vec<RecentCandidate<'_>> = Vec::new();
        let mut window_all_records: Vec<WindowRec<'_>> = Vec::new();
        let mut total_workspace_usd = 0.0f64;

        for r in records {
            if !matches_source(&r.source, norm_source) {
                continue;
            }
            let acct = acct_by_inst
                .get(&r.instance_id)
                .map(String::as_str)
                .unwrap_or("");
            let in_month = r.timestamp >= month_start && r.timestamp <= now_unix;
            let inst_match = matches_filter(&r.instance_id, acct, instance_filter);
            if !in_month && !inst_match {
                continue;
            }

            let mut eff_ws = String::new();
            let mut is_subagent = false;
            let mut ws_match = false;
            let mut in_15m = false;
            let mut in_window = false;
            if inst_match {
                in_window = r.timestamp >= start_ts && r.timestamp <= end_ts;
                let is_15m_ts = r.timestamp >= cut_15m && r.timestamp <= now_unix;
                if in_window || is_15m_ts {
                    let (w, sub) = resolve_effective_workspace(metas, &r.instance_id, &r.cascade_id);
                    eff_ws = w;
                    is_subagent = sub;
                    ws_match = matches_workspace_filter(&eff_ws, workspace_filter);
                    in_15m = ws_match && is_15m_ts;
                }
            }

            if !in_month && !in_15m && !in_window {
                continue;
            }

            let p = pr.pricing_for_model(&r.model_name, &r.model_id);
            let (cc, saved_usd) = compute_call_cost_and_savings(
                p,
                r.input,
                r.cache_read,
                r.output,
                r.thinking,
                r.response_out,
                mode,
            );

            if in_month {
                all_month_usd += cc.total_usd;
                if r.instance_id == "main" {
                    main_month_usd += cc.total_usd;
                }
            }
            if !inst_match {
                continue;
            }
            if in_15m {
                tokens_15m += r.input + r.cache_read + r.output;
                usd_15m += cc.total_usd;
                calls_15m += 1;
            }
            if !in_window {
                continue;
            }

            let wb = ws_map.entry(eff_ws.clone()).or_insert_with(|| WsBucket {
                agg: WorkspaceAggregate {
                    workspace: eff_ws.clone(),
                    name: workspace_display_name(&eff_ws),
                    ..Default::default()
                },
                session_set: HashSet::new(),
                model_cost: HashMap::new(),
            });
            wb.agg.calls += 1;
            if is_subagent {
                wb.agg.subagent_calls += 1;
                wb.agg.subagent_cost_usd += cc.total_usd;
            }
            wb.agg.input_tokens += r.input;
            wb.agg.cache_tokens += r.cache_read;
            wb.agg.output_tokens += r.output;
            wb.agg.total_tokens += r.input + r.cache_read + r.output;
            wb.agg.total_usd += cc.total_usd;
            wb.agg.saved_usd += saved_usd;
            if r.timestamp > wb.agg.last_active_at {
                wb.agg.last_active_at = r.timestamp;
            }
            let base_sess_key = format!("{}:{}", r.instance_id, r.cascade_id);
            let sess_key = metas
                .get(&base_sess_key)
                .filter(|m| !m.parent_id.trim().is_empty())
                .map(|m| format!("{}:{}", r.instance_id, m.parent_id.trim()))
                .unwrap_or(base_sess_key);
            wb.session_set.insert(sess_key);
            *wb.model_cost.entry(r.model_name.clone()).or_insert(0.0) += cc.total_usd;
            total_workspace_usd += cc.total_usd;

            window_all_records.push(WindowRec {
                rec: r,
                eff_ws: eff_ws.clone(),
                ws_match,
            });

            if !ws_match {
                continue;
            }

            summary.calls += 1;
            summary.input_tokens += r.input;
            summary.cache_tokens += r.cache_read;
            summary.output_tokens += r.output;
            summary.total_tokens += r.input + r.cache_read + r.output;
            summary.total_usd += cc.total_usd;
            summary.saved_by_cache_usd += saved_usd;
            summary.cost_breakdown.input_usd += cc.input_usd;
            summary.cost_breakdown.cache_usd += cc.cache_usd;
            summary.cost_breakdown.output_usd += cc.output_usd;
            summary.cost_breakdown.thinking_usd += cc.thinking_usd;
            summary.cost_breakdown.total_usd += cc.total_usd;

            let mb = model_map.entry(r.model_name.clone()).or_default();
            mb.calls += 1;
            mb.inp += r.input;
            mb.cache += r.cache_read;
            mb.out += r.output;
            mb.usd += cc.total_usd;

            let ia = inst_map
                .entry(r.instance_id.clone())
                .or_insert_with(|| InstAggregate {
                    instance_id: r.instance_id.clone(),
                    account: acct.to_string(),
                    ..Default::default()
                });
            ia.calls += 1;
            ia.input_tokens += r.input;
            ia.cache_tokens += r.cache_read;
            ia.total_tokens += r.input + r.cache_read + r.output;
            ia.total_usd += cc.total_usd;

            let acct_display = if !acct.is_empty() {
                acct.to_string()
            } else if let Some(lbl) = label_by_inst.get(&r.instance_id).filter(|s| !s.is_empty()) {
                lbl.clone()
            } else {
                r.instance_id.clone()
            };
            let acct_key = if acct.is_empty() {
                format!("slot:{}", r.instance_id)
            } else {
                acct.to_ascii_lowercase()
            };
            let aa = acct_map
                .entry(acct_key.clone())
                .or_insert_with(|| AccountAggregate {
                    account: acct_display,
                    ..Default::default()
                });
            aa.calls += 1;
            aa.input_tokens += r.input;
            aa.cache_tokens += r.cache_read;
            aa.output_tokens += r.output;
            aa.total_tokens += r.input + r.cache_read + r.output;
            aa.total_usd += cc.total_usd;
            acct_inst_set
                .entry(acct_key)
                .or_default()
                .insert(r.instance_id.clone());

            let (b_key, b_label) = bucket_for_timestamp(r.timestamp, gran);
            let tb = trend_map
                .entry(b_key.clone())
                .or_insert_with(|| TrendBucket {
                    key: b_key,
                    label: b_label,
                    ..Default::default()
                });
            tb.input_tokens += r.input;
            tb.cache_tokens += r.cache_read;
            tb.output_tokens += r.output;
            tb.total_usd += cc.total_usd;
            tb.calls += 1;

            recent_cands.push(RecentCandidate {
                rec: r,
                acct: acct.to_string(),
                eff_ws,
                usd: cc.total_usd,
            });
        }

        // Window-level and per-workspace compaction & cache-bust health metrics.
        if !window_all_records.is_empty() {
            window_all_records.sort_by(|a, b| {
                a.rec
                    .instance_id
                    .cmp(&b.rec.instance_id)
                    .then_with(|| a.rec.cascade_id.cmp(&b.rec.cascade_id))
                    .then_with(|| a.rec.timestamp.cmp(&b.rec.timestamp))
                    .then_with(|| a.rec.gen_index.cmp(&b.rec.gen_index))
            });
            let mut prev_key = String::new();
            let mut prev_model = String::new();
            let mut prev_prompt = 0i64;
            let mut prev_cache_pct = 0.0f64;

            for wr in &window_all_records {
                let r = wr.rec;
                let ckey = format!("{}:{}", r.instance_id, r.cascade_id);
                if ckey != prev_key {
                    prev_key = ckey;
                    prev_model.clear();
                    prev_prompt = 0;
                    prev_cache_pct = 0.0;
                }
                let prompt = r.input + r.cache_read;
                let cache_pct = if prompt > 0 {
                    (r.cache_read as f64) * 100.0 / (prompt as f64)
                } else {
                    0.0
                };
                let compacted = prev_prompt > 0
                    && prev_prompt - prompt > 5000
                    && (prompt as f64) <= (prev_prompt as f64) * 0.75;
                if compacted {
                    if let Some(wb) = ws_map.get_mut(&wr.eff_ws) {
                        wb.agg.compacted_turns += 1;
                    }
                    if wr.ws_match {
                        summary.compacted_turns += 1;
                    }
                }
                if !compacted
                    && prev_prompt >= 15_000
                    && prompt >= 15_000
                    && cache_pct < 40.0
                    && (prev_cache_pct >= 70.0
                        || (!prev_model.is_empty() && prev_model != r.model_name))
                {
                    let p = pr.pricing_for_model(&r.model_name, &r.model_id);
                    let waste =
                        estimate_cache_bust_waste_usd_with_pricing(p, r.input, r.cache_read, mode);
                    if let Some(wb) = ws_map.get_mut(&wr.eff_ws) {
                        wb.agg.cache_busts += 1;
                        wb.agg.wasted_usd += waste;
                    }
                    if wr.ws_match {
                        summary.cache_bust_count += 1;
                        summary.estimated_wasted_usd += waste;
                    }
                }
                prev_prompt = prompt;
                prev_cache_pct = cache_pct;
                prev_model = r.model_name.clone();
            }
        }

        if matches_source(ANTIGRAVITY_SOURCE, norm_source) {
            for img in imgs {
                let acct = acct_by_inst
                    .get(&img.instance_id)
                    .map(String::as_str)
                    .unwrap_or("");
                if !matches_filter(&img.instance_id, acct, instance_filter) {
                    continue;
                }
                if img.timestamp >= month_start && img.timestamp <= now_unix {
                    all_month_usd += IMAGE_GEN_UNIT_COST;
                    if img.instance_id == "main" {
                        main_month_usd += IMAGE_GEN_UNIT_COST;
                    }
                }
                if img.timestamp >= start_ts && img.timestamp <= end_ts {
                    let (img_ws, _) =
                        resolve_effective_workspace(metas, &img.instance_id, &img.cascade_id);
                    if let Some(wb) = ws_map.get_mut(&img_ws) {
                        wb.agg.total_usd += IMAGE_GEN_UNIT_COST;
                        total_workspace_usd += IMAGE_GEN_UNIT_COST;
                    }
                    if matches_workspace_filter(&img_ws, workspace_filter) {
                        summary.image_calls += 1;
                        summary.image_usd += IMAGE_GEN_UNIT_COST;
                        summary.total_usd += IMAGE_GEN_UNIT_COST;
                        summary.cost_breakdown.total_usd += IMAGE_GEN_UNIT_COST;
                    }
                }
            }
        }

        let prompt_denom = summary.input_tokens + summary.cache_tokens;
        if prompt_denom > 0 {
            summary.cache_hit_rate =
                (summary.cache_tokens as f64) * 100.0 / (prompt_denom as f64);
        }
        if summary.saved_by_cache_usd < 0.0 {
            summary.saved_by_cache_usd = 0.0;
        }

        let mut by_model: Vec<ModelAggregate> = model_map
            .into_iter()
            .map(|(name, mb)| {
                let tot = mb.inp + mb.cache + mb.out;
                let share = if summary.total_usd > 0.0 {
                    mb.usd * 100.0 / summary.total_usd
                } else {
                    0.0
                };
                ModelAggregate {
                    model_name: name,
                    calls: mb.calls,
                    input_tokens: mb.inp,
                    cache_tokens: mb.cache,
                    output_tokens: mb.out,
                    total_tokens: tot,
                    total_usd: mb.usd,
                    share_pct: share,
                }
            })
            .collect();
        by_model.sort_by(|a, b| b.total_usd.total_cmp(&a.total_usd));

        let mut by_instance: Vec<InstAggregate> = inst_map
            .into_values()
            .map(|mut ia| {
                let den = ia.input_tokens + ia.cache_tokens;
                if den > 0 {
                    ia.cache_rate = (ia.cache_tokens as f64) * 100.0 / (den as f64);
                }
                ia
            })
            .collect();
        by_instance.sort_by(|a, b| b.total_usd.total_cmp(&a.total_usd));

        let mut by_account: Vec<AccountAggregate> = acct_map
            .into_iter()
            .map(|(key, mut aa)| {
                let den = aa.input_tokens + aa.cache_tokens;
                if den > 0 {
                    aa.cache_rate = (aa.cache_tokens as f64) * 100.0 / (den as f64);
                }
                if let Some(set) = acct_inst_set.remove(&key) {
                    let mut ids: Vec<String> = set.into_iter().collect();
                    ids.sort();
                    aa.instance_ids = ids;
                }
                aa
            })
            .collect();
        by_account.sort_by(|a, b| b.total_usd.total_cmp(&a.total_usd));

        let mut by_workspace: Vec<WorkspaceAggregate> = ws_map
            .into_values()
            .map(|mut wb| {
                wb.agg.sessions = wb.session_set.len();
                let den = wb.agg.input_tokens + wb.agg.cache_tokens;
                if den > 0 {
                    wb.agg.cache_rate = (wb.agg.cache_tokens as f64) * 100.0 / (den as f64);
                }
                if total_workspace_usd > 0.0 {
                    wb.agg.share_pct = wb.agg.total_usd * 100.0 / total_workspace_usd;
                }
                let mut top_model = String::new();
                let mut top_cost = -1.0f64;
                for (mn, mc) in &wb.model_cost {
                    if *mc > top_cost || (*mc == top_cost && mn < &top_model) {
                        top_cost = *mc;
                        top_model = mn.clone();
                    }
                }
                wb.agg.top_model = top_model;
                wb.agg.efficiency_score = compute_workspace_efficiency_score(&wb.agg);
                wb.agg
            })
            .collect();
        by_workspace.sort_by(|a, b| {
            b.total_usd
                .total_cmp(&a.total_usd)
                .then_with(|| b.calls.cmp(&a.calls))
        });

        let insights = build_efficiency_insights(&summary, &by_workspace, workspace_filter);

        let mut trend: Vec<TrendBucket> = trend_map.into_values().collect();
        trend.sort_by(|a, b| a.key.cmp(&b.key));

        recent_cands.sort_by_key(|a| std::cmp::Reverse(a.rec.timestamp));
        recent_cands.truncate(30);
        let recent_calls: Vec<RecentCall> = recent_cands
            .into_iter()
            .map(|cand| {
                let r = cand.rec;
                let mut title = metas
                    .get(&format!("{}:{}", r.instance_id, r.cascade_id))
                    .map(|m| m.title.clone())
                    .unwrap_or_default();
                if title.is_empty() {
                    title = r.cascade_id.chars().take(8).collect();
                }
                let sm = compute_speed_metrics(
                    r.input,
                    r.cache_read,
                    r.output,
                    r.response_out,
                    r.ttft_ms,
                    r.stream_ms,
                );
                let time_str = if r.timestamp > 0 {
                    DateTime::<Utc>::from_timestamp(r.timestamp, 0)
                        .map(|dt| dt.with_timezone(&Local).format("%m-%d %H:%M:%S").to_string())
                        .unwrap_or_default()
                } else {
                    String::new()
                };
                RecentCall {
                    source: record_source(&r.source).to_string(),
                    timestamp: r.timestamp,
                    time_str,
                    instance_id: r.instance_id.clone(),
                    account: cand.acct,
                    cascade_id: r.cascade_id.clone(),
                    title,
                    workspace_name: workspace_display_name(&cand.eff_ws),
                    workspace: cand.eff_ws,
                    model_name: r.model_name.clone(),
                    input_tokens: r.input,
                    cache_tokens: r.cache_read,
                    output_tokens: r.output,
                    thinking_tokens: r.thinking,
                    response_tokens: r.response_out,
                    ttft_ms: r.ttft_ms,
                    stream_ms: r.stream_ms,
                    total_ms: sm.total_ms,
                    tps: sm.tps,
                    prefill_tps: sm.prefill_tps,
                    usd: cand.usd,
                }
            })
            .collect();

        let roi_multiple = if ultra_sub_usd > 0.0 {
            all_month_usd / ultra_sub_usd
        } else {
            0.0
        };

        TelemetryReport {
            preset: preset.to_string(),
            preset_label,
            mode: mode.to_string(),
            instance: instance_filter.to_string(),
            workspace: if workspace_filter == "all" {
                String::new()
            } else {
                workspace_filter.to_string()
            },
            source: if norm_source.is_empty() {
                "all".to_string()
            } else {
                norm_source.to_string()
            },
            available_sources,
            granularity: gran.to_string(),
            scan_ms,
            summary,
            burn_rate_15m: BurnRate {
                tokens_per_min: (tokens_15m as f64) / 15.0,
                usd_per_hour: usd_15m * 4.0,
                calls_15m,
            },
            by_model,
            by_instance,
            by_account,
            by_workspace,
            trend,
            recent_calls,
            month_roi: MonthlyROI {
                main_month_usd,
                all_month_usd,
                sub_usd: ultra_sub_usd,
                roi_multiple,
            },
            insights,
        }
    }
}

fn compute_workspace_efficiency_score(ws: &WorkspaceAggregate) -> i32 {
    if ws.calls == 0 {
        return 0;
    }
    if ws.input_tokens + ws.cache_tokens <= 0 {
        return 80;
    }
    let waste_ratio = if ws.total_usd > 0.0 && ws.wasted_usd > 0.0 {
        (ws.wasted_usd / ws.total_usd).min(1.0)
    } else {
        0.0
    };
    let bust_rate = (ws.cache_busts as f64 / ws.calls as f64).min(1.0);
    let raw = ws.cache_rate * 0.75 + (1.0 - waste_ratio) * 25.0 - bust_rate * 20.0;
    (raw.round() as i32).clamp(1, 100)
}

fn build_efficiency_insights(
    summary: &TelemetrySummary,
    by_ws: &[WorkspaceAggregate],
    workspace_filter: &str,
) -> Vec<EfficiencyInsight> {
    let mut insights = Vec::new();

    // 1. Top cache-bust waste workspace
    let worst_bust = by_ws
        .iter()
        .filter(|ws| matches_workspace_filter(&ws.workspace, workspace_filter) && ws.cache_busts > 0)
        .max_by(|a, b| {
            a.wasted_usd
                .total_cmp(&b.wasted_usd)
                .then_with(|| a.cache_busts.cmp(&b.cache_busts))
        });

    if let Some(wb) = worst_bust
        && (wb.cache_busts >= 2 || wb.wasted_usd >= 0.05)
    {
        let sev = if wb.wasted_usd >= 1.0 || wb.cache_busts >= 4 {
            "high"
        } else {
            "warn"
        };
        insights.push(EfficiencyInsight {
            id: format!("cache_bust:{}", wb.name),
            severity: sev.to_string(),
            workspace: wb.workspace.clone(),
            title: format!("{} 发生 {} 次缓存击穿", wb.name, wb.cache_busts),
            detail: format!(
                "中途切模型或大上下文失效额外花费约 ${:.2}；建议单任务固定同一模型或及时开启新对话。",
                wb.wasted_usd
            ),
            saved_usd: wb.wasted_usd,
        });
    } else if summary.cache_bust_count > 0 && summary.estimated_wasted_usd >= 0.05 {
        let sev = if summary.estimated_wasted_usd >= 1.0 || summary.cache_bust_count >= 4 {
            "high"
        } else {
            "warn"
        };
        insights.push(EfficiencyInsight {
            id: "cache_bust:overall".to_string(),
            severity: sev.to_string(),
            workspace: String::new(),
            title: format!("当前窗口发生 {} 次缓存击穿", summary.cache_bust_count),
            detail: format!(
                "额外花费约 ${:.2}；建议单任务固定同一模型并减少长间隔后继续旧会话。",
                summary.estimated_wasted_usd
            ),
            saved_usd: summary.estimated_wasted_usd,
        });
    }

    // 2. Low cache hit rate workspace
    let low_cache_ws = by_ws
        .iter()
        .filter(|ws| {
            matches_workspace_filter(&ws.workspace, workspace_filter)
                && ws.calls >= 5
                && ws.total_usd >= 0.25
                && (ws.input_tokens + ws.cache_tokens) >= 50_000
                && ws.cache_rate < 55.0
        })
        .max_by(|a, b| a.total_usd.total_cmp(&b.total_usd));

    if let Some(lc) = low_cache_ws {
        let potential = (lc.total_usd * ((75.0 - lc.cache_rate) / 100.0) * 0.6).max(0.0);
        insights.push(EfficiencyInsight {
            id: format!("low_cache:{}", lc.name),
            severity: "warn".to_string(),
            workspace: lc.workspace.clone(),
            title: format!("{} 缓存命中率偏低 ({:.0}%)", lc.name, lc.cache_rate),
            detail: format!(
                "共 {} 次调用、花费 ${:.2}；将规则收敛到固定前缀并减少频繁改动系统提示词可显著省额。",
                lc.calls, lc.total_usd
            ),
            saved_usd: potential,
        });
    }

    // 3. Heavy subagent cost share
    let heavy_sub_ws = by_ws
        .iter()
        .filter(|ws| {
            matches_workspace_filter(&ws.workspace, workspace_filter)
                && ws.subagent_calls >= 3
                && ws.total_usd >= 0.20
                && ws.subagent_cost_usd > 0.0
                && (ws.subagent_cost_usd / ws.total_usd) >= 0.35
        })
        .max_by(|a, b| a.subagent_cost_usd.total_cmp(&b.subagent_cost_usd));

    if let Some(hs) = heavy_sub_ws {
        let share = hs.subagent_cost_usd * 100.0 / hs.total_usd;
        let sev = if share >= 60.0 { "warn" } else { "info" };
        insights.push(EfficiencyInsight {
            id: format!("subagent_share:{}", hs.name),
            severity: sev.to_string(),
            workspace: hs.workspace.clone(),
            title: format!(
                "{} 子代理占比 {:.0}% (${:.2})",
                hs.name, share, hs.subagent_cost_usd
            ),
            detail: format!(
                "子代理产生 {} 次调用；将只读探索/搜索子任务路由到 Flash 档模型可进一步降本。",
                hs.subagent_calls
            ),
            saved_usd: 0.0,
        });
    }

    // 4. Frequent context compaction
    if summary.compacted_turns >= 3 {
        insights.push(EfficiencyInsight {
            id: "compaction_pressure".to_string(),
            severity: "info".to_string(),
            workspace: String::new(),
            title: format!("触发 {} 次上下文压缩", summary.compacted_turns),
            detail: "长会话反复压缩会重置前缀缓存并拉高首字延迟，建议按子任务拆分为独立会话。"
                .to_string(),
            saved_usd: 0.0,
        });
    }

    // 5. Positive cache savings highlight
    if summary.saved_by_cache_usd >= 0.50 && summary.cache_hit_rate >= 70.0 {
        insights.push(EfficiencyInsight {
            id: "cache_savings_win".to_string(),
            severity: "info".to_string(),
            workspace: String::new(),
            title: format!(
                "前缀缓存已省下 ${:.2} (命中 {:.0}%)",
                summary.saved_by_cache_usd, summary.cache_hit_rate
            ),
            detail: "当前窗口提示词缓存复用良好，持续保持模型稳定即可维持高性价比。".to_string(),
            saved_usd: summary.saved_by_cache_usd,
        });
    }

    let sev_rank = |s: &str| match s {
        "high" => 3,
        "warn" => 2,
        _ => 1,
    };
    insights.sort_by(|a, b| {
        sev_rank(&b.severity)
            .cmp(&sev_rank(&a.severity))
            .then_with(|| b.saved_usd.total_cmp(&a.saved_usd))
    });
    insights.truncate(5);
    insights
}

pub(crate) fn build_inst_list_key(instances: &[Instance]) -> String {
    let mut b = String::new();
    for (i, inst) in instances.iter().enumerate() {
        if i > 0 {
            b.push('\x1e');
        }
        b.push_str(&inst.id);
        b.push('=');
        for (j, d) in inst.gemini_dirs.iter().enumerate() {
            if j > 0 {
                b.push('\x1f');
            }
            b.push_str(d);
        }
    }
    b
}

pub(crate) fn build_account_lookup(
    instances: &[Instance],
) -> (HashMap<String, String>, HashMap<String, String>) {
    let mut acct_by_inst = HashMap::with_capacity(instances.len());
    let mut label_by_inst = HashMap::with_capacity(instances.len());
    for inst in instances {
        acct_by_inst.insert(inst.id.clone(), inst.email.trim().to_string());
        label_by_inst.insert(inst.id.clone(), inst.name.trim().to_string());
    }
    (acct_by_inst, label_by_inst)
}

pub(crate) fn build_account_filter_cache_key(instances: &[Instance], inst_filter: &str) -> String {
    let f = inst_filter.trim();
    if !f.starts_with("acct:") {
        return f.to_string();
    }
    let mut pairs: Vec<String> = instances
        .iter()
        .map(|inst| format!("{}={}", inst.id, inst.email.trim().to_ascii_lowercase()))
        .collect();
    pairs.sort();
    format!("{f}\x1e{}", pairs.join("\x1f"))
}

pub(crate) fn matches_filter(inst_id: &str, account: &str, filter: &str) -> bool {
    let filter = filter.trim();
    if filter.is_empty() || filter == "all" {
        return true;
    }
    if let Some(target) = filter.strip_prefix("acct:") {
        let target = target.trim();
        if target.is_empty() {
            return true;
        }
        return !account.is_empty() && account.trim().eq_ignore_ascii_case(target);
    }
    inst_id == filter
}

pub(crate) fn normalize_workspace_path(ws: &str) -> String {
    let ws = ws.trim();
    if ws.is_empty() {
        return String::new();
    }
    if ws.len() > 1 {
        ws.trim_end_matches(['/', '\\']).to_string()
    } else {
        ws.to_string()
    }
}

pub(crate) fn workspace_display_name(ws: &str) -> String {
    let norm = normalize_workspace_path(ws);
    if norm.is_empty() {
        return "Unassigned".to_string();
    }
    Path::new(&norm)
        .file_name()
        .and_then(|s| s.to_str())
        .filter(|s| !s.is_empty() && *s != "." && *s != "/")
        .map(ToString::to_string)
        .unwrap_or(norm)
}

pub(crate) fn resolve_effective_workspace(
    metas: &HashMap<String, SummaryMeta>,
    inst_id: &str,
    cascade_id: &str,
) -> (String, bool) {
    let Some(m) = metas.get(&format!("{inst_id}:{cascade_id}")) else {
        return (String::new(), false);
    };
    let is_subagent = !m.parent_id.trim().is_empty();
    let mut cur = m;
    let mut visited: HashSet<&str> = HashSet::with_capacity(4);
    for _ in 0..8 {
        let ws = normalize_workspace_path(&cur.workspace);
        if !ws.is_empty() {
            return (ws, is_subagent);
        }
        let pid = cur.parent_id.trim();
        if pid.is_empty() || !visited.insert(pid) {
            break;
        }
        let Some(next) = metas.get(&format!("{inst_id}:{pid}")) else {
            break;
        };
        cur = next;
    }
    (String::new(), is_subagent)
}

pub(crate) fn matches_workspace_filter(ws: &str, filter: &str) -> bool {
    let filter = filter.trim();
    if filter.is_empty() || filter == "all" {
        return true;
    }
    let norm_ws = normalize_workspace_path(ws);
    if filter == "__unassigned__" {
        return norm_ws.is_empty();
    }
    norm_ws.eq_ignore_ascii_case(&normalize_workspace_path(filter))
}

pub(crate) fn clean_workspace_uri(raw: &str) -> String {
    let mut s = raw.trim().to_string();
    if s.is_empty() || s == "[]" {
        return String::new();
    }
    if s.starts_with('[')
        && let Ok(arr) = serde_json::from_str::<Vec<String>>(&s)
        && let Some(first) = arr.into_iter().next()
    {
        s = first;
    }
    s.strip_prefix("file://").unwrap_or(&s).to_string()
}

pub(crate) fn resolve_bounds(
    preset: &str,
    now: DateTime<Local>,
) -> (i64, i64, String, &'static str) {
    let end_ts = now.timestamp();
    match preset {
        "last_1h" => (end_ts - 3600, end_ts, "最近 1 小时".to_string(), "5m"),
        "last_5h" => (end_ts - 5 * 3600, end_ts, "最近 5 小时".to_string(), "15m"),
        "last_24h" => (end_ts - 86_400, end_ts, "最近 24 小时".to_string(), "1h"),
        "since_monday" => {
            let wd = now.weekday().num_days_from_monday() as i64;
            let mon_date = now.date_naive() - chrono::Duration::days(wd);
            let mon_ts = Local
                .from_local_datetime(&mon_date.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp())
                .unwrap_or(end_ts - wd * 86_400);
            (
                mon_ts,
                end_ts,
                format!("本周 ({} 起)", mon_date.format("%m-%d")),
                "1d",
            )
        }
        "last_7d" => (end_ts - 7 * 86_400, end_ts, "最近 7 天".to_string(), "1d"),
        "last_30d" => (end_ts - 30 * 86_400, end_ts, "最近 30 天".to_string(), "1d"),
        "yesterday" => {
            let today_date = now.date_naive();
            let yest_date = today_date - chrono::Duration::days(1);
            let start = Local
                .from_local_datetime(&yest_date.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp())
                .unwrap_or(end_ts - 86_400);
            let end = Local
                .from_local_datetime(&today_date.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp() - 1)
                .unwrap_or(end_ts);
            (
                start,
                end,
                format!("昨日 ({})", yest_date.format("%m-%d")),
                "1h",
            )
        }
        "this_month" => {
            let m_date = now.date_naive().with_day(1).unwrap_or(now.date_naive());
            let m_ts = Local
                .from_local_datetime(&m_date.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp())
                .unwrap_or(0);
            (
                m_ts,
                end_ts,
                format!("本月 ({} 起)", m_date.format("%m-%d")),
                "1d",
            )
        }
        "all" | "all_time" => (0, end_ts, "全部历史".to_string(), "1d"),
        _ => {
            let today_date = now.date_naive();
            let start = Local
                .from_local_datetime(&today_date.and_hms_opt(0, 0, 0).unwrap())
                .earliest()
                .map(|dt| dt.timestamp())
                .unwrap_or(end_ts - 86_400);
            (
                start,
                end_ts,
                format!("今日 ({})", today_date.format("%m-%d")),
                "1h",
            )
        }
    }
}

pub(crate) fn bucket_for_timestamp(ts: i64, gran: &str) -> (String, String) {
    let dt = DateTime::<Utc>::from_timestamp(ts, 0)
        .unwrap_or_else(Utc::now)
        .with_timezone(&Local);
    match gran {
        "5m" => {
            let m = (dt.format("%M").to_string().parse::<u32>().unwrap_or(0) / 5) * 5;
            let key = format!("{} {:02}:{:02}", dt.format("%Y-%m-%d"), dt.format("%H"), m);
            let lbl = format!("{}:{:02}", dt.format("%H"), m);
            (key, lbl)
        }
        "15m" => {
            let m = (dt.format("%M").to_string().parse::<u32>().unwrap_or(0) / 15) * 15;
            let key = format!("{} {:02}:{:02}", dt.format("%Y-%m-%d"), dt.format("%H"), m);
            let lbl = format!("{}:{:02}", dt.format("%H"), m);
            (key, lbl)
        }
        "1h" => (
            dt.format("%Y-%m-%d %H").to_string(),
            dt.format("%H:00").to_string(),
        ),
        _ => (
            dt.format("%Y-%m-%d").to_string(),
            dt.format("%m-%d").to_string(),
        ),
    }
}
