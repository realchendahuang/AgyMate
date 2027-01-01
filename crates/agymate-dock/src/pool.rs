//! Conversation pool lease management (`conv_pool.json`).

use crate::types::{
    MAX_IDLE_CONVS_PER_MOUNT, MAX_RESERVED_PER_MOUNT, PoolEntry, PoolSlotView, PoolState,
    PoolSummary, RESERVE_SECONDS, is_valid_sidebar_conv_id, now_unix_f64, pid_alive,
};
use agymate_core::paths::write_bytes_atomic;
use anyhow::Result;
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};

pub fn pool_path(state_dir: &Path) -> PathBuf {
    state_dir.join("conv_pool.json")
}

/// Loads `conv_pool.json`, returning an empty pool if missing or unreadable.
pub fn load_pool(state_dir: &Path) -> PoolState {
    let path = pool_path(state_dir);
    let Ok(raw) = fs::read_to_string(&path) else {
        return PoolState::default();
    };
    serde_json::from_str(&raw).unwrap_or_default()
}

/// Atomically saves `conv_pool.json` with 0600 permissions.
pub fn save_pool(state_dir: &Path, pool: &PoolState) -> Result<()> {
    let path = pool_path(state_dir);
    let mut bytes = serde_json::to_vec_pretty(pool)?;
    bytes.push(b'\n');
    write_bytes_atomic(&path, &bytes, 0o600)
}

/// Marks busy pool leases whose owner PID is no longer alive back to idle.
/// Returns the number of reaped leases.
pub fn reap_dead_pool_leases(pool: &mut PoolState) -> usize {
    let mut reaped = 0usize;
    for entry in pool.conversations.values_mut() {
        if entry.status == "busy" && (entry.busy_pid <= 0 || !pid_alive(entry.busy_pid)) {
            entry.status = "idle".to_string();
            entry.busy_pid = 0;
            entry.task_id.clear();
            if entry.last_outcome.is_empty() {
                entry.last_outcome = "reaped".to_string();
            }
            reaped += 1;
        }
    }
    reaped
}

/// Acquires/marks a conversation slot as busy in the pool.
pub fn acquire_pool_lease(
    pool: &mut PoolState,
    conv_id: &str,
    mount_dir: &str,
    task_id: &str,
    pid: i32,
    conv_title: &str,
    app_tag: &str,
) {
    let now = now_unix_f64();
    let entry = pool
        .conversations
        .entry(conv_id.to_string())
        .or_insert_with(|| PoolEntry {
            mount_dir: mount_dir.to_string(),
            status: "busy".to_string(),
            ..Default::default()
        });
    if !mount_dir.is_empty() {
        entry.mount_dir = mount_dir.to_string();
    }
    entry.status = "busy".to_string();
    entry.busy_pid = pid;
    entry.task_id = task_id.to_string();
    entry.turns += 1;
    entry.last_used_ts = now;
    entry.reserved_until = 0.0;
    if !conv_title.is_empty() {
        entry.conv_title = conv_title.to_string();
    }
    if !app_tag.is_empty() {
        entry.app_tag = app_tag.to_string();
    }
}

/// Releases a pool lease.
///
/// - When `success` is true and `reserve` is true, reserves the conversation for 15 minutes
///   (`RESERVE_SECONDS`) so follow-up turns reuse warm context, capped at `MAX_RESERVED_PER_MOUNT`
///   (8) reserved conversations per mount (oldest reservations are expired when exceeding 8).
/// - When `success` is false, records `last_done = Some(false)` and clears any reservation.
pub fn release_pool_lease(
    pool: &mut PoolState,
    conv_id: &str,
    success: bool,
    outcome: &str,
    reserve: bool,
    now_ts: f64,
) {
    let Some(entry) = pool.conversations.get_mut(conv_id) else {
        return;
    };
    entry.status = "idle".to_string();
    entry.busy_pid = 0;
    entry.task_id.clear();
    entry.last_used_ts = now_ts;
    entry.last_done = Some(success);
    entry.last_outcome = outcome.to_string();
    let mount_dir = entry.mount_dir.clone();

    if success && reserve {
        entry.reserved_until = now_ts + RESERVE_SECONDS;
        enforce_max_reserved_per_mount(pool, &mount_dir, now_ts);
    } else {
        entry.reserved_until = 0.0;
    }
}

fn enforce_max_reserved_per_mount(pool: &mut PoolState, mount_dir: &str, now_ts: f64) {
    let mut reserved: Vec<(String, f64)> = pool
        .conversations
        .iter()
        .filter(|(_, e)| {
            e.mount_dir == mount_dir && e.status == "idle" && e.reserved_until > now_ts
        })
        .map(|(cid, e)| (cid.clone(), e.last_used_ts))
        .collect();
    if reserved.len() <= MAX_RESERVED_PER_MOUNT {
        return;
    }
    // Sort oldest first so we expire excess reservations.
    reserved.sort_by(|a, b| a.1.total_cmp(&b.1).then_with(|| a.0.cmp(&b.0)));
    let overflow = reserved.len() - MAX_RESERVED_PER_MOUNT;
    for (cid, _) in reserved.into_iter().take(overflow) {
        if let Some(e) = pool.conversations.get_mut(&cid) {
            e.reserved_until = 0.0;
        }
    }
}

/// Prunes excess healthy idle (non-reserved, non-busy) pool entries per mount, keeping at most
/// `max_idle_per_mount` (defaults to `MAX_IDLE_CONVS_PER_MOUNT = 3` when 0).
/// Returns the evicted conversation IDs.
pub fn prune_idle_pool_entries(
    pool: &mut PoolState,
    max_idle_per_mount: usize,
    now_ts: f64,
) -> Vec<String> {
    let cap = if max_idle_per_mount == 0 {
        MAX_IDLE_CONVS_PER_MOUNT
    } else {
        max_idle_per_mount
    };

    let mut by_mount: BTreeMap<String, Vec<(String, f64)>> = BTreeMap::new();
    for (cid, entry) in &pool.conversations {
        if entry.status != "idle" {
            continue;
        }
        // Keep active reservations protected from idle pruning.
        if entry.reserved_until > now_ts {
            continue;
        }
        // Only count healthy idle entries (last_done != Some(false)).
        if entry.last_done == Some(false) {
            continue;
        }
        by_mount
            .entry(entry.mount_dir.clone())
            .or_default()
            .push((cid.clone(), entry.last_used_ts));
    }

    let mut evicted = Vec::new();
    for (_mount, mut items) in by_mount {
        if items.len() <= cap {
            continue;
        }
        // Keep the newest `cap` entries, evict oldest.
        items.sort_by(|a, b| b.1.total_cmp(&a.1).then_with(|| a.0.cmp(&b.0)));
        for (cid, _) in items.into_iter().skip(cap) {
            pool.conversations.remove(&cid);
            evicted.push(cid);
        }
    }
    evicted
}

/// Selects a healthy idle, unreserved conversation for `mount_dir`, preferring most recently used.
pub fn select_reusable_conv(pool: &PoolState, mount_dir: &str, now_ts: f64) -> Option<String> {
    let mut candidates: Vec<(&String, f64)> = pool
        .conversations
        .iter()
        .filter(|(cid, e)| {
            is_valid_sidebar_conv_id(cid)
                && e.mount_dir == mount_dir
                && e.status == "idle"
                && e.reserved_until <= now_ts
                && e.last_done != Some(false)
        })
        .map(|(cid, e)| (cid, e.last_used_ts))
        .collect();
    candidates.sort_by(|a, b| b.1.total_cmp(&a.1).then_with(|| a.0.cmp(b.0)));
    candidates.first().map(|(cid, _)| (*cid).clone())
}

/// Counts live running tasks globally across both busy pool leases and active task state files.
pub fn count_global_running_tasks(state_dir: &Path, pool: &PoolState) -> usize {
    let mut active_keys: HashSet<String> = HashSet::new();

    for (cid, entry) in &pool.conversations {
        if entry.status == "busy" && entry.busy_pid > 0 && pid_alive(entry.busy_pid) {
            if !entry.task_id.is_empty() {
                active_keys.insert(format!("task:{}", entry.task_id));
            } else {
                active_keys.insert(format!("conv:{cid}"));
            }
        }
    }

    let tasks_dir = state_dir.join("tasks");
    if let Ok(entries) = fs::read_dir(&tasks_dir) {
        for ent in entries.filter_map(|e| e.ok()) {
            let name = ent.file_name().to_string_lossy().into_owned();
            if !name.ends_with(".json") {
                continue;
            }
            let Ok(raw) = fs::read_to_string(ent.path()) else {
                continue;
            };
            let Ok(rec) = serde_json::from_str::<crate::types::TaskRecord>(&raw) else {
                continue;
            };
            if matches!(rec.status.as_str(), "queued" | "dispatching" | "running")
                && rec.pid > 0
                && pid_alive(rec.pid)
            {
                active_keys.insert(format!("task:{}", rec.task_id));
            }
        }
    }

    active_keys.len()
}

/// Builds an enriched `PoolSummary` for snapshots and MCP `pool_status`.
pub fn build_pool_summary(pool: &PoolState, now_ts: f64) -> PoolSummary {
    let mut summary = PoolSummary::default();
    for (cid, entry) in &pool.conversations {
        let effective_status = if entry.status == "busy" && entry.busy_pid > 0 && pid_alive(entry.busy_pid) {
            summary.busy += 1;
            "busy"
        } else if entry.last_done == Some(false) {
            summary.unhealthy += 1;
            "unhealthy"
        } else if entry.reserved_until > now_ts {
            summary.reserved += 1;
            "reserved"
        } else {
            summary.idle += 1;
            "idle"
        };
        summary.total += 1;
        summary.slots.push(PoolSlotView {
            conv_id: cid.clone(),
            mount_dir: entry.mount_dir.clone(),
            status: effective_status.to_string(),
            raw_status: entry.status.clone(),
            busy_pid: entry.busy_pid,
            task_id: entry.task_id.clone(),
            turns: entry.turns,
            last_used_ts: entry.last_used_ts,
            reserved_until: entry.reserved_until,
            last_outcome: entry.last_outcome.clone(),
            conv_title: entry.conv_title.clone(),
        });
    }
    summary
}
