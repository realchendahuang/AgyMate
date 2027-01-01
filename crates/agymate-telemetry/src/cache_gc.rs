//! Brain & Conversations UUID cache inventory and safe cleanup.
//! Strictly isolated from the read-only SQLite telemetry reader: never opens DBs for writing,
//! only inventories/removes non-protected UUID directories/files and evicts deleted paths from cache.

use crate::store::{TelemetryStore, UUID_RE, build_account_lookup, matches_filter};
use crate::types::{CacheItem, CacheSummary, CleanResult};
use agymate_instances::Instance;
use chrono::{DateTime, Utc};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::time::SystemTime;

impl TelemetryStore {
    /// Inventories UUID-named `brain/` and `conversations/` entries across instances.
    /// The newest `keep_count` items per Gemini directory and any UUID in `active_ids`
    /// are marked `protected = true`.
    pub fn scan_cache(
        &self,
        instances: &[Instance],
        keep_count: usize,
        active_ids: &HashSet<String>,
    ) -> CacheSummary {
        let keep_count = if keep_count == 0 { 20 } else { keep_count };
        let (metas, _) = self.get_summaries(instances);

        let mut summary = CacheSummary {
            keep_count,
            ..Default::default()
        };
        let mut seen_gdirs: HashSet<PathBuf> = HashSet::new();

        for inst in instances {
            let acct = inst.email.trim();
            for gdir in &inst.gemini_dirs {
                let gpath = PathBuf::from(gdir);
                if !seen_gdirs.insert(gpath.clone()) {
                    continue;
                }
                let mut item_map: HashMap<String, CacheItem> = HashMap::new();

                // 1. brain/<uuid>/
                let brain_dir = gpath.join("brain");
                if let Ok(entries) = fs::read_dir(&brain_dir) {
                    for ent in entries.flatten() {
                        if !ent.file_type().map(|t| t.is_dir()).unwrap_or(false) {
                            continue;
                        }
                        let Some(id) = ent.file_name().to_str().map(ToString::to_string) else {
                            continue;
                        };
                        if !UUID_RE.is_match(&id) {
                            continue;
                        }
                        let (sz, mt) = dir_size_and_mod(&ent.path());
                        let entry = item_map.entry(id.clone()).or_insert_with(|| {
                            let title = metas
                                .get(&format!("{}:{id}", inst.id))
                                .map(|m| m.title.clone())
                                .unwrap_or_default();
                            CacheItem {
                                instance_id: inst.id.clone(),
                                account: acct.to_string(),
                                uuid: id,
                                title,
                                brain_bytes: 0,
                                conv_bytes: 0,
                                total_bytes: 0,
                                mod_time: DateTime::<Utc>::from_timestamp(0, 0).unwrap(),
                                protected: false,
                                gemini_dir: gdir.clone(),
                            }
                        });
                        entry.brain_bytes += sz;
                        entry.total_bytes += sz;
                        if mt > entry.mod_time {
                            entry.mod_time = mt;
                        }
                    }
                }

                // 2. conversations/<uuid>.{db,db-wal,db-shm,pb}
                let conv_dir = gpath.join("conversations");
                if let Ok(entries) = fs::read_dir(&conv_dir) {
                    for ent in entries.flatten() {
                        if ent.file_type().map(|t| t.is_dir()).unwrap_or(true) {
                            continue;
                        }
                        let Some(name) = ent.file_name().to_str().map(ToString::to_string) else {
                            continue;
                        };
                        let Some(id) = strip_conv_ext(&name) else {
                            continue;
                        };
                        if !UUID_RE.is_match(id) {
                            continue;
                        }
                        let Ok(meta) = ent.metadata() else {
                            continue;
                        };
                        let sz = meta.len() as i64;
                        let mt = meta
                            .modified()
                            .map(DateTime::<Utc>::from)
                            .unwrap_or_else(|_| DateTime::<Utc>::from_timestamp(0, 0).unwrap());

                        let entry = item_map.entry(id.to_string()).or_insert_with(|| {
                            let title = metas
                                .get(&format!("{}:{id}", inst.id))
                                .map(|m| m.title.clone())
                                .unwrap_or_default();
                            CacheItem {
                                instance_id: inst.id.clone(),
                                account: acct.to_string(),
                                uuid: id.to_string(),
                                title,
                                brain_bytes: 0,
                                conv_bytes: 0,
                                total_bytes: 0,
                                mod_time: DateTime::<Utc>::from_timestamp(0, 0).unwrap(),
                                protected: false,
                                gemini_dir: gdir.clone(),
                            }
                        });
                        entry.conv_bytes += sz;
                        entry.total_bytes += sz;
                        if mt > entry.mod_time {
                            entry.mod_time = mt;
                        }
                    }
                }

                let mut inst_items: Vec<CacheItem> = item_map.into_values().collect();
                inst_items.sort_by_key(|a| std::cmp::Reverse(a.mod_time));
                for (i, it) in inst_items.iter_mut().enumerate() {
                    if i < keep_count || active_ids.contains(&it.uuid) {
                        it.protected = true;
                    } else {
                        summary.reclaimable_bytes += it.total_bytes;
                    }
                    summary.total_bytes += it.total_bytes;
                    *summary.by_instance.entry(inst.id.clone()).or_insert(0) += it.total_bytes;
                    if !acct.is_empty() {
                        *summary
                            .by_account
                            .entry(acct.to_ascii_lowercase())
                            .or_insert(0) += it.total_bytes;
                    }
                }
                summary.items.extend(inst_items);
            }
        }

        summary.items.sort_by(|a, b| {
            a.protected
                .cmp(&b.protected)
                .then_with(|| b.total_bytes.cmp(&a.total_bytes))
        });
        summary
    }

    /// Removes non-protected UUID caches matching `instance_filter`.
    /// When `dry_run` is true, computes exact counts/bytes/UUIDs without deleting anything.
    pub fn clean_cache(
        &self,
        instances: &[Instance],
        keep_count: usize,
        instance_filter: &str,
        active_ids: &HashSet<String>,
        dry_run: bool,
    ) -> CleanResult {
        let scan = self.scan_cache(instances, keep_count, active_ids);
        let (acct_by_inst, _) = build_account_lookup(instances);

        let mut res = CleanResult {
            dry_run,
            ..Default::default()
        };
        let mut removed_db_paths: Vec<PathBuf> = Vec::new();

        for it in scan.items {
            if it.protected {
                continue;
            }
            let acct = acct_by_inst
                .get(&it.instance_id)
                .map(String::as_str)
                .unwrap_or("");
            if !matches_filter(&it.instance_id, acct, instance_filter) {
                continue;
            }
            if !UUID_RE.is_match(&it.uuid) {
                continue;
            }

            if dry_run {
                if it.total_bytes > 0 {
                    res.deleted_count += 1;
                    res.freed_bytes += it.total_bytes;
                    res.deleted_uuids.push(it.uuid);
                }
                continue;
            }

            let mut freed = 0i64;
            let brain_target = Path::new(&it.gemini_dir).join("brain").join(&it.uuid);
            if brain_target.is_dir() && fs::remove_dir_all(&brain_target).is_ok() {
                freed += it.brain_bytes;
            }

            let conv_dir = Path::new(&it.gemini_dir).join("conversations");
            let db_path = conv_dir.join(format!("{}.db", it.uuid));
            let mut db_removed = true;
            if let Ok(meta) = fs::metadata(&db_path) {
                let sz = meta.len() as i64;
                if fs::remove_file(&db_path).is_ok() {
                    freed += sz;
                    removed_db_paths.push(db_path);
                } else {
                    db_removed = false;
                }
            }
            if db_removed {
                for ext in [".db-wal", ".db-shm", ".pb"] {
                    let p = conv_dir.join(format!("{}{ext}", it.uuid));
                    if let Ok(meta) = fs::metadata(&p)
                        && fs::remove_file(&p).is_ok()
                    {
                        freed += meta.len() as i64;
                    }
                }
            }

            if freed > 0 {
                res.deleted_count += 1;
                res.freed_bytes += freed;
                res.deleted_uuids.push(it.uuid);
            }
        }

        if !dry_run && !removed_db_paths.is_empty() {
            self.evict_deleted_dbs(&removed_db_paths);
        }
        res
    }
}

fn strip_conv_ext(name: &str) -> Option<&str> {
    for ext in [".db-wal", ".db-shm", ".db", ".pb"] {
        if let Some(stem) = name.strip_suffix(ext) {
            return Some(stem);
        }
    }
    None
}

fn dir_size_and_mod(dir: &Path) -> (i64, DateTime<Utc>) {
    let mut total = 0i64;
    let mut latest = SystemTime::UNIX_EPOCH;
    let mut stack = vec![dir.to_path_buf()];
    while let Some(cur) = stack.pop() {
        let Ok(entries) = fs::read_dir(&cur) else {
            continue;
        };
        for ent in entries.flatten() {
            let Ok(ft) = ent.file_type() else {
                continue;
            };
            if ft.is_symlink() {
                continue;
            }
            if ft.is_dir() {
                stack.push(ent.path());
            } else if let Ok(meta) = ent.metadata() {
                total += meta.len() as i64;
                if let Ok(mt) = meta.modified()
                    && mt > latest
                {
                    latest = mt;
                }
            }
        }
    }
    (total, DateTime::<Utc>::from(latest))
}
