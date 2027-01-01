//! `FleetCollector`: read-only telemetry aggregator with 2s TTL cache covering tasks,
//! metrics, batches, ledger, swarms, local skills (`~/.gemini/config/skills` & `~/.agents/skills`),
//! and guardian status.

use crate::guardian::guardian_status_snapshot;
use crate::ledger::{parse_ledger_timestamp, read_ledger_conv_count};
use crate::types::{
    FleetBatch, FleetSnapshot, FleetSwarm, FleetTask, FleetToolchain, FleetWindowStats,
    LocalSkillItem, TaskRecord, is_terminal_task_status, pid_alive, round2,
};
use agymate_core::paths::{dock_state_dir, expand_tilde, host_home_dir};
use serde::Deserialize;
use serde_json::Value;
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const DEFAULT_FLEET_RECENT_LIMIT: usize = 15;
const MAX_FLEET_RECENT_LIMIT: usize = 50;
const DEFAULT_FLEET_BATCH_LIMIT: usize = 10;
const DEFAULT_FLEET_CACHE_TTL: Duration = Duration::from_secs(2);

struct FleetCache {
    cached_at: Option<Instant>,
    cached_dir: PathBuf,
    cached_limit: usize,
    snapshot: FleetSnapshot,
}

/// Read-only Fleet telemetry collector with 2s TTL cache.
pub struct FleetCollector {
    state_dir_override: Option<PathBuf>,
    home_dir_override: Option<PathBuf>,
    cache_ttl: Duration,
    cache: Mutex<FleetCache>,
}

impl Default for FleetCollector {
    fn default() -> Self {
        Self::new(None)
    }
}

impl FleetCollector {
    pub fn new(state_dir_override: Option<PathBuf>) -> Self {
        Self {
            state_dir_override,
            home_dir_override: None,
            cache_ttl: DEFAULT_FLEET_CACHE_TTL,
            cache: Mutex::new(FleetCache {
                cached_at: None,
                cached_dir: PathBuf::new(),
                cached_limit: 0,
                snapshot: FleetSnapshot::default(),
            }),
        }
    }

    pub fn with_home_dir(mut self, home: PathBuf) -> Self {
        self.home_dir_override = Some(home);
        self
    }

    pub fn with_cache_ttl(mut self, ttl: Duration) -> Self {
        self.cache_ttl = ttl;
        self
    }

    pub fn resolve_state_dir(&self) -> PathBuf {
        if let Some(ref p) = self.state_dir_override {
            return expand_tilde(&p.to_string_lossy());
        }
        for key in ["AGYMATE_DOCK_STATE_DIR", "GEMINI_APP_RUN_STATE_DIR", "GEMINI_APP_STATE_DIR"] {
            if let Ok(v) = std::env::var(key)
                && !v.trim().is_empty() {
                    return expand_tilde(v.trim());
                }
        }
        dock_state_dir()
    }

    fn home_dir(&self) -> PathBuf {
        self.home_dir_override
            .clone()
            .unwrap_or_else(host_home_dir)
    }

    /// Collects a `FleetSnapshot`, serving from the 2s TTL cache unless `force` is true.
    pub fn collect(&self, force: bool, recent_limit: usize) -> FleetSnapshot {
        let limit = if recent_limit == 0 {
            DEFAULT_FLEET_RECENT_LIMIT
        } else {
            recent_limit.min(MAX_FLEET_RECENT_LIMIT)
        };
        let state_dir = self.resolve_state_dir();

        if !force && !self.cache_ttl.is_zero() {
            let guard = self.cache.lock().unwrap();
            if let Some(at) = guard.cached_at
                && guard.cached_dir == state_dir
                    && guard.cached_limit == limit
                    && at.elapsed() < self.cache_ttl
                {
                    return guard.snapshot.clone();
                }
        }

        let snap = self.collect_uncached(&state_dir, limit);
        let mut guard = self.cache.lock().unwrap();
        guard.cached_at = Some(Instant::now());
        guard.cached_dir = state_dir;
        guard.cached_limit = limit;
        guard.snapshot = snap.clone();
        snap
    }

    fn collect_uncached(&self, state_dir: &Path, recent_limit: usize) -> FleetSnapshot {
        let now_unix = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_secs() as i64)
            .unwrap_or(0);
        let home = self.home_dir();
        let skills = scan_local_skills(&home);
        let guardian = guardian_status_snapshot(Some(state_dir), None);
        let toolchain = probe_toolchain();

        let mut snap = FleetSnapshot {
            ok: true,
            available: false,
            state_dir: state_dir.to_string_lossy().into_owned(),
            native_state_dir: state_dir.to_string_lossy().into_owned(),
            generated_at: now_unix,
            window24h: empty_window(),
            window7d: empty_window(),
            model_distribution: empty_model_distribution(),
            skills,
            toolchain: Some(toolchain),
            guardian: Some(guardian),
            ..Default::default()
        };

        if !state_dir.is_dir() {
            return snap;
        }

        // 1. Read tasks/*.json
        let (active_tasks, disk_terminal, all_task_status) =
            read_task_files(&state_dir.join("tasks"), now_unix);

        // 2. Read metrics.jsonl
        let (metric_records, malformed_lines) = read_metrics_jsonl(&state_dir.join("metrics.jsonl"));
        snap.malformed_lines = malformed_lines;

        let mut seen_metric_ids = HashSet::new();
        let mut metric_status_by_id = HashMap::new();
        for rec in &metric_records {
            if !rec.task_id.is_empty() {
                seen_metric_ids.insert(rec.task_id.clone());
                metric_status_by_id.insert(rec.task_id.clone(), rec.status.clone());
            }
        }

        let mut combined_terminal = metric_records;
        for (id, t) in disk_terminal {
            if !id.is_empty() && seen_metric_ids.contains(&id) {
                continue;
            }
            combined_terminal.push(t);
        }

        // 3. Aggregate 24h & 7d windows
        snap.window24h = aggregate_fleet_window(&combined_terminal, now_unix - 86_400);
        snap.window7d = aggregate_fleet_window(&combined_terminal, now_unix - 7 * 86_400);
        snap.total_runs24h = snap.window24h.total_runs;
        snap.total_runs7d = snap.window7d.total_runs;
        snap.success_rate = snap.window24h.success_rate;
        snap.avg_latency_sec = snap.window24h.avg_latency_sec;
        snap.fallback_count = snap.window24h.fallback_count;
        snap.model_distribution = snap.window24h.model_distribution.clone();
        snap.profile_distribution = snap.window24h.profile_distribution.clone();

        // 4. Active + Recent tasks
        snap.active_count = active_tasks.len();
        snap.active_tasks = active_tasks.clone();
        let mut recent = active_tasks;
        recent.extend(combined_terminal.iter().cloned());
        recent.sort_by(|a, b| {
            b.timestamp
                .cmp(&a.timestamp)
                .then_with(|| b.iso_timestamp.cmp(&a.iso_timestamp))
        });
        recent.truncate(recent_limit);
        snap.recent_tasks = recent;

        // 5. Batches
        let (active_batches, recent_batches) = read_batch_files(
            &state_dir.join("batches"),
            &all_task_status,
            &metric_status_by_id,
        );
        snap.active_batches = active_batches;
        snap.recent_batches = recent_batches;

        // 6. Ledger & Swarms
        snap.ledger_conv_count = read_ledger_conv_count(state_dir);
        snap.active_swarms = read_swarm_files(state_dir);

        if snap.active_count > 0
            || !combined_terminal.is_empty()
            || !snap.recent_batches.is_empty()
            || !snap.active_swarms.is_empty()
            || snap.ledger_conv_count > 0
        {
            snap.available = true;
        }
        snap
    }
}

/// Scans `~/.gemini/config/skills` and `~/.agents/skills` for installed local `SKILL.md` skills.
pub fn scan_local_skills(home: &Path) -> Vec<LocalSkillItem> {
    let roots = [
        ("gemini-config", home.join(".gemini/config/skills")),
        ("agents", home.join(".agents/skills")),
    ];
    let mut seen = HashSet::new();
    let mut out = Vec::new();

    for (source, dir) in roots {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        let mut subdirs: Vec<PathBuf> = entries.filter_map(|e| e.ok().map(|x| x.path())).collect();
        subdirs.sort();
        for sub in subdirs {
            if !sub.is_dir() {
                continue;
            }
            let skill_md = sub.join("SKILL.md");
            if !skill_md.is_file() {
                continue;
            }
            let name = sub
                .file_name()
                .and_then(|n| n.to_str())
                .unwrap_or("")
                .to_string();
            if name.is_empty() || !seen.insert(format!("{source}:{name}")) {
                continue;
            }
            let description = extract_skill_description(&skill_md);
            out.push(LocalSkillItem {
                name,
                path: skill_md.to_string_lossy().into_owned(),
                source: source.to_string(),
                description,
            });
        }
    }
    out.sort_by(|a, b| a.name.cmp(&b.name).then_with(|| a.source.cmp(&b.source)));
    out
}

fn extract_skill_description(skill_md: &Path) -> String {
    let Ok(raw) = fs::read_to_string(skill_md) else {
        return String::new();
    };
    let mut in_frontmatter = false;
    for (idx, line) in raw.lines().enumerate() {
        let trimmed = line.trim();
        if idx == 0 && trimmed == "---" {
            in_frontmatter = true;
            continue;
        }
        if in_frontmatter {
            if trimmed == "---" {
                break;
            }
            if let Some(rest) = trimmed.strip_prefix("description:") {
                return rest.trim().trim_matches('"').trim_matches('\'').to_string();
            }
        }
    }
    String::new()
}

fn empty_model_distribution() -> BTreeMap<String, usize> {
    let mut m = BTreeMap::new();
    m.insert("Helium".to_string(), 0);
    m.insert("Neon".to_string(), 0);
    m.insert("Carbon".to_string(), 0);
    m
}

fn empty_window() -> FleetWindowStats {
    FleetWindowStats {
        model_distribution: empty_model_distribution(),
        ..Default::default()
    }
}

fn normalize_model_bucket(raw: &str) -> Option<&'static str> {
    let low = raw.trim().to_ascii_lowercase();
    if low.contains("helium") || low == "fast" || low.contains("flash") {
        Some("Helium")
    } else if low.contains("neon") || low == "balanced" {
        Some("Neon")
    } else if low.contains("carbon") || low == "heavy" {
        Some("Carbon")
    } else {
        None
    }
}

fn aggregate_fleet_window(tasks: &[FleetTask], cutoff_unix: i64) -> FleetWindowStats {
    let mut stats = empty_window();
    let mut latency_sum = 0.0;
    let mut latency_cnt = 0usize;

    for t in tasks {
        if t.timestamp > 0 && t.timestamp < cutoff_unix {
            continue;
        }
        stats.total_runs += 1;
        if t.status == "done" {
            stats.done_count += 1;
        } else {
            stats.failed_count += 1;
        }
        if !t.fallback_from.is_empty() {
            stats.fallback_count += 1;
        }
        if t.elapsed_sec > 0.0 {
            latency_sum += t.elapsed_sec;
            latency_cnt += 1;
        }
        let model_hint = if !t.actual_model.is_empty() {
            &t.actual_model
        } else {
            &t.resolved_tier
        };
        if let Some(bucket) = normalize_model_bucket(model_hint) {
            *stats.model_distribution.entry(bucket.to_string()).or_default() += 1;
        }
        if !t.profile.is_empty() {
            *stats.profile_distribution.entry(t.profile.clone()).or_default() += 1;
        }
    }

    if stats.total_runs > 0 {
        stats.success_rate = round2((stats.done_count as f64 / stats.total_runs as f64) * 100.0);
    }
    if latency_cnt > 0 {
        stats.avg_latency_sec = round2(latency_sum / latency_cnt as f64);
    }
    stats
}

fn read_task_files(
    tasks_dir: &Path,
    now_unix: i64,
) -> (Vec<FleetTask>, HashMap<String, FleetTask>, HashMap<String, String>) {
    let mut active = Vec::new();
    let mut terminal = HashMap::new();
    let mut all_status = HashMap::new();

    let Ok(entries) = fs::read_dir(tasks_dir) else {
        return (active, terminal, all_status);
    };

    for ent in entries.filter_map(|e| e.ok()) {
        let p = ent.path();
        if p.extension().and_then(|s| s.to_str()) != Some("json") {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&p) else {
            continue;
        };
        let Ok(rec) = serde_json::from_str::<TaskRecord>(&raw) else {
            continue;
        };
        let ts = if rec.started_ts > 0.0 {
            rec.started_ts as i64
        } else {
            parse_ledger_timestamp(&rec.started_at).unwrap_or(0)
        };
        let is_live = !is_terminal_task_status(&rec.status) && rec.pid > 0 && pid_alive(rec.pid);
        let eff_status = if !is_terminal_task_status(&rec.status) && !is_live {
            "exited".to_string()
        } else {
            rec.status.clone()
        };
        let elapsed = rec.elapsed_sec.unwrap_or_else(|| {
            if is_live && ts > 0 {
                (now_unix - ts).max(0) as f64
            } else {
                0.0
            }
        });

        let ft = FleetTask {
            task_id: rec.task_id.clone(),
            status: eff_status.clone(),
            app_state: rec.app_state,
            requested_tier: rec.requested_tier,
            resolved_tier: if rec.resolved_tier.is_empty() {
                rec.model_tier.clone()
            } else {
                rec.resolved_tier
            },
            actual_model: if rec.actual_model.is_empty() {
                if rec.model.is_empty() {
                    rec.model_tier
                } else {
                    rec.model
                }
            } else {
                rec.actual_model
            },
            fallback_from: rec.fallback_from,
            elapsed_sec: round2(elapsed),
            profile: rec.profile,
            dir: rec.dir,
            conv_id: rec.conv_id,
            batch_id: rec.batch_id,
            error: rec.error,
            exit_code: rec.exit_code.unwrap_or(0),
            pid: rec.pid,
            timestamp: ts,
            iso_timestamp: rec.started_at,
            source: "native".into(),
        };

        if !ft.task_id.is_empty() {
            all_status.insert(ft.task_id.clone(), eff_status);
        }
        if is_live {
            active.push(ft);
        } else {
            terminal.insert(ft.task_id.clone(), ft);
        }
    }

    (active, terminal, all_status)
}

#[derive(Debug, Deserialize)]
struct RawMetricLine {
    #[serde(default)]
    ts: f64,
    #[serde(default)]
    iso_ts: String,
    #[serde(default)]
    task_id: String,
    #[serde(default)]
    status: String,
    #[serde(default)]
    exit_code: i32,
    #[serde(default)]
    requested_tier: String,
    #[serde(default)]
    resolved_tier: String,
    #[serde(default)]
    actual_model: String,
    #[serde(default)]
    model_tier: String,
    #[serde(default)]
    fallback_from: String,
    #[serde(default)]
    elapsed_sec: f64,
    #[serde(default)]
    profile: String,
    #[serde(default)]
    dir: String,
    #[serde(default)]
    conv_id: String,
    #[serde(default)]
    batch_id: String,
    #[serde(default)]
    error: String,
}

fn read_metrics_jsonl(path: &Path) -> (Vec<FleetTask>, usize) {
    let Ok(f) = fs::File::open(path) else {
        return (Vec::new(), 0);
    };
    let mut out = Vec::new();
    let mut malformed = 0usize;
    for line in BufReader::new(f).lines().map_while(Result::ok) {
        let t = line.trim();
        if t.is_empty() {
            continue;
        }
        match serde_json::from_str::<RawMetricLine>(t) {
            Ok(raw) => {
                let ts = if raw.ts > 0.0 {
                    raw.ts as i64
                } else {
                    parse_ledger_timestamp(&raw.iso_ts).unwrap_or(0)
                };
                out.push(FleetTask {
                    task_id: raw.task_id,
                    status: raw.status,
                    requested_tier: raw.requested_tier,
                    resolved_tier: if raw.resolved_tier.is_empty() {
                        raw.model_tier.clone()
                    } else {
                        raw.resolved_tier
                    },
                    actual_model: if raw.actual_model.is_empty() {
                        raw.model_tier
                    } else {
                        raw.actual_model
                    },
                    fallback_from: raw.fallback_from,
                    elapsed_sec: round2(raw.elapsed_sec),
                    profile: raw.profile,
                    dir: raw.dir,
                    conv_id: raw.conv_id,
                    batch_id: raw.batch_id,
                    error: raw.error,
                    exit_code: raw.exit_code,
                    timestamp: ts,
                    iso_timestamp: raw.iso_ts,
                    source: "native".into(),
                    ..Default::default()
                });
            }
            Err(_) => malformed += 1,
        }
    }
    (out, malformed)
}

fn read_batch_files(
    batches_dir: &Path,
    task_status: &HashMap<String, String>,
    metric_status: &HashMap<String, String>,
) -> (Vec<FleetBatch>, Vec<FleetBatch>) {
    let Ok(entries) = fs::read_dir(batches_dir) else {
        return (Vec::new(), Vec::new());
    };
    let mut all = Vec::new();
    for ent in entries.filter_map(|e| e.ok()) {
        let p = ent.path();
        if p.extension().and_then(|s| s.to_str()) != Some("json") {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&p) else {
            continue;
        };
        let Ok(v) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let batch_id = v
            .get("batch_id")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if batch_id.is_empty() {
            continue;
        }
        let created_at = v
            .get("created_at")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        let tasks = v
            .get("tasks")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default();
        let mut done = 0usize;
        let mut active = 0usize;
        let mut failed = 0usize;
        for t in &tasks {
            let tid = t.get("task_id").and_then(Value::as_str).unwrap_or("");
            let st = task_status
                .get(tid)
                .or_else(|| metric_status.get(tid))
                .map(String::as_str)
                .or_else(|| t.get("status").and_then(Value::as_str))
                .unwrap_or("pending");
            if st == "done" {
                done += 1;
            } else if is_terminal_task_status(st) {
                failed += 1;
            } else {
                active += 1;
            }
        }
        let status = if active > 0 {
            "running"
        } else if failed == 0 {
            "done"
        } else if done > 0 {
            "partial"
        } else {
            "failed"
        };
        all.push(FleetBatch {
            batch_id,
            created_at,
            total: tasks.len(),
            done,
            active,
            failed,
            status: status.to_string(),
            source: "native".into(),
        });
    }
    all.sort_by(|a, b| b.created_at.cmp(&a.created_at).then_with(|| b.batch_id.cmp(&a.batch_id)));
    let active: Vec<FleetBatch> = all.iter().filter(|b| b.status == "running").cloned().collect();
    all.truncate(DEFAULT_FLEET_BATCH_LIMIT);
    (active, all)
}

fn read_swarm_files(state_dir: &Path) -> Vec<FleetSwarm> {
    let swarms_dir = state_dir.join("swarms");
    let Ok(entries) = fs::read_dir(&swarms_dir) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for ent in entries.filter_map(|e| e.ok()) {
        let p = ent.path();
        let state_file = if p.is_dir() {
            p.join("state.json")
        } else if p.extension().and_then(|s| s.to_str()) == Some("json") {
            p
        } else {
            continue;
        };
        let Ok(raw) = fs::read_to_string(&state_file) else {
            continue;
        };
        let Ok(st) = serde_json::from_str::<crate::types::SwarmState>(&raw) else {
            continue;
        };
        let total = st.nodes.len();
        let done = st.nodes.values().filter(|n| n.status == "done").count();
        let active = st
            .nodes
            .values()
            .filter(|n| matches!(n.status.as_str(), "pending" | "running"))
            .count();
        let failed = total.saturating_sub(done + active);
        out.push(FleetSwarm {
            run_id: st.run_id,
            status: st.status,
            total_nodes: total,
            done_nodes: done,
            active_nodes: active,
            failed_nodes: failed,
            dir: st.project_root,
            updated_at: if st.finished_at.is_empty() {
                st.started_at
            } else {
                st.finished_at
            },
        });
    }
    out.sort_by(|a, b| b.updated_at.cmp(&a.updated_at));
    out
}

fn probe_toolchain() -> FleetToolchain {
    let mut commands = BTreeMap::new();
    for bin in ["agymate", "grun", "gswarm"] {
        if let Some(p) = crate::helper::find_in_path(bin) {
            commands.insert(bin.to_string(), p.to_string_lossy().into_owned());
        }
    }
    FleetToolchain {
        installed: true,
        bin_dir: commands
            .values()
            .next()
            .and_then(|p| Path::new(p).parent())
            .map(|p| p.to_string_lossy().into_owned())
            .unwrap_or_default(),
        commands,
    }
}
