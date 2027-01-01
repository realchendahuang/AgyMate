use crate::discovery::{current_app_version, discover_all, same_app_version};
use crate::lifecycle::{heal_profile, launch_profile, stop_instance, validate_profile_name};
use crate::types::{
    ERR_READ_ONLY_LIFECYCLE, HealOpts, KIND_IDE, KIND_MAIN, KIND_PROFILE, ProfileSyncResult,
    ResumeReport, SyncOpts, SyncReport,
};
use agymate_core::Config;
use std::collections::{HashMap, HashSet};
use std::time::Duration;

/// Converges isolated profiles to the installed Antigravity bundle.
/// Stopped profiles are safely healed; running profiles are only restarted if `opts.restart_running` is true.
pub fn sync_profiles(cfg: &Config, opts: &SyncOpts) -> SyncReport {
    let mut report = SyncReport {
        installed_version: current_app_version(cfg),
        ..Default::default()
    };

    let wanted: HashSet<String> = opts
        .profiles
        .iter()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect();
    let mut seen: HashSet<String> = HashSet::with_capacity(wanted.len());

    for inst in discover_all(cfg) {
        if inst.kind != KIND_PROFILE {
            continue;
        }
        if !wanted.is_empty() && !wanted.contains(&inst.id) {
            continue;
        }
        seen.insert(inst.id.clone());
        report.checked += 1;

        let mut res = ProfileSyncResult {
            profile: inst.id.clone(),
            old_version: inst.last_app_version.clone(),
            new_version: inst.app_version.clone(),
            ..Default::default()
        };

        if inst.running && opts.restart_running {
            if let Err(err) = stop_instance(cfg, &inst.id, false) {
                res.status = "error".to_string();
                res.error = err.to_string();
                report.errors.push(format!("{}: {err}", inst.id));
            } else {
                std::thread::sleep(Duration::from_millis(300));
                if let Err(err) = launch_profile(cfg, &inst.id, "", false) {
                    res.status = "error".to_string();
                    res.error = err.to_string();
                    report.errors.push(format!("{}: {err}", inst.id));
                } else {
                    res.status = "restarted".to_string();
                    report.restarted += 1;
                }
            }
        } else if inst.running {
            res.status = "running".to_string();
            res.needs_restart = inst.runtime_stale
                || (!inst.last_app_version.is_empty()
                    && !same_app_version(&inst.last_app_version, &inst.app_version));
        } else {
            match heal_profile(cfg, &inst.id, &HealOpts::default()) {
                Err(err) => {
                    res.status = "error".to_string();
                    res.error = err.to_string();
                    report.errors.push(format!("{}: {err}", inst.id));
                }
                Ok(hrep) => {
                    if !hrep.new_version.is_empty() {
                        res.new_version = hrep.new_version.clone();
                    }
                    res.caches_purged = hrep.caches_purged.clone();
                    res.needs_restart = hrep.needs_restart;
                    if hrep.version_changed
                        || !hrep.caches_purged.is_empty()
                        || hrep.policy_upgraded
                        || !hrep.symlinks_repaired.is_empty()
                        || !hrep.symlinks_migrated.is_empty()
                        || !hrep.shell_bridge_updated.is_empty()
                        || !hrep.gemini_synced.is_empty()
                        || hrep.updater_suppressed
                    {
                        res.status = "synced".to_string();
                        report.synced += 1;
                    } else {
                        res.status = "up-to-date".to_string();
                        report.up_to_date += 1;
                    }
                }
            }
        }

        report.results.push(res);
    }

    for id in &wanted {
        if seen.contains(id) {
            continue;
        }
        if id == KIND_MAIN || id == KIND_IDE {
            report.errors.push(format!("{id}: {ERR_READ_ONLY_LIFECYCLE}"));
        } else {
            report.errors.push(format!("{id}: 未找到该隔离实例"));
        }
    }

    report
}

/// Relaunches stopped isolated profiles with a staggered 600ms delay.
pub fn resume_profiles(cfg: &Config, ids: &[String]) -> ResumeReport {
    let mut running = HashSet::new();
    let mut known = HashMap::new();
    for inst in discover_all(cfg) {
        if inst.kind != KIND_PROFILE {
            continue;
        }
        if inst.running {
            running.insert(inst.id.clone());
        }
        known.insert(inst.id.clone(), inst);
    }

    let mut report = ResumeReport::default();
    let mut first = true;
    for raw_id in ids {
        let id = raw_id.trim();
        if id.is_empty() {
            continue;
        }
        if let Err(err) = validate_profile_name(id) {
            report.errors.push(format!("{id}: {err}"));
            continue;
        }
        if !known.contains_key(id) || running.contains(id) {
            report.skipped.push(id.to_string());
            continue;
        }
        if !first {
            std::thread::sleep(Duration::from_millis(600));
        }
        first = false;
        if let Err(err) = launch_profile(cfg, id, "", false) {
            report.errors.push(format!("{id}: {err}"));
            continue;
        }
        report.started.push(id.to_string());
    }
    report
}
