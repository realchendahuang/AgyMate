use crate::paths::{state_path, write_bytes_atomic};
use anyhow::{Context, Result};
use chrono::Utc;
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

const FOURTEEN_DAYS_SECS: i64 = 14 * 86_400;
const TWO_HOURS_SECS: i64 = 2 * 3600;
const TWENTY_FOUR_HOURS_SECS: i64 = 24 * 3600;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct QuotaPoint {
    pub ts: i64,
    pub remaining: f64,
    #[serde(default)]
    pub reset_ts: i64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CachedBucket {
    pub group_name: String,
    pub bucket_id: String,
    pub display_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    #[serde(default)]
    pub window: String,
    #[serde(default)]
    pub disabled: bool,
    pub remaining_fraction: f64,
    pub remaining_pct: f64,
    #[serde(default)]
    pub reset_time: String,
    #[serde(default)]
    pub reset_unix: i64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CachedAccountState {
    pub email: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub user_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub plan_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tier_id: String,
    #[serde(default)]
    pub buckets: Vec<CachedBucket>,
    #[serde(default)]
    pub updated_at: i64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PersistentState {
    #[serde(default)]
    pub quota_history: BTreeMap<String, Vec<QuotaPoint>>,
    #[serde(default)]
    pub low_quota_sent: BTreeMap<String, i64>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub quota_low_seen: BTreeMap<String, i64>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub quota_refill_sent: BTreeMap<String, i64>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub account_cache: BTreeMap<String, CachedAccountState>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub instance_accounts: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub hidden_colab_accounts: BTreeMap<String, bool>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host_app_version: String,
    #[serde(default)]
    pub host_app_version_at: i64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub profile_snapshot: Vec<String>,
    #[serde(default)]
    pub profile_snapshot_at: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub version_update_from: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub version_update_to: String,
    #[serde(default)]
    pub version_update_at: i64,
    #[serde(default)]
    pub version_update_ack_at: i64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub version_update_resume: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RunwayEstimate {
    pub burn_pct_per_hour: f64,
    pub runway_seconds: Option<i64>,
    pub will_exhaust_before_reset: bool,
}

impl PersistentState {
    pub fn load() -> Result<Self> {
        Self::load_from(&state_path())
    }

    pub fn load_from(path: &Path) -> Result<Self> {
        if !path.exists() {
            return Ok(Self::default());
        }
        let raw = fs::read_to_string(path)
            .with_context(|| format!("read state {}", path.display()))?;
        let state: Self = serde_json::from_str(&raw)
            .with_context(|| format!("parse state {}", path.display()))?;
        Ok(state)
    }

    pub fn save(&self) -> Result<()> {
        self.save_to(&state_path())
    }

    pub fn save_to(&self, path: &Path) -> Result<()> {
        let bytes = serde_json::to_vec_pretty(self)?;
        write_bytes_atomic(path, &bytes, 0o600)
    }

    /// Records a quota sample and performs 14-day tiered downsampling:
    /// - 0..2h: every change + 5m idle heartbeat
    /// - 2h..24h: 15m buckets
    /// - 24h..14d: 1h buckets
    pub fn record_quota_point(&mut self, key: &str, remaining: f64, reset_ts: i64, now_ts: i64) {
        let pts = self.quota_history.entry(key.to_string()).or_default();
        let should_push = match pts.last() {
            None => true,
            Some(last) => {
                (last.remaining - remaining).abs() > 0.001
                    || last.reset_ts != reset_ts
                    || (now_ts - last.ts) >= 300
            }
        };
        if should_push {
            pts.push(QuotaPoint {
                ts: now_ts,
                remaining: remaining.clamp(0.0, 1.0),
                reset_ts,
            });
        }
        downsample_quota_points(pts, now_ts);
    }

    pub fn estimate_runway(&self, key: &str, current_remaining: f64, reset_unix: i64) -> RunwayEstimate {
        let Some(pts) = self.quota_history.get(key) else {
            return RunwayEstimate::default();
        };
        let now = Utc::now().timestamp();
        let window_start = now - 3600;
        let recent: Vec<&QuotaPoint> = pts.iter().filter(|p| p.ts >= window_start).collect();
        if recent.len() < 2 {
            return RunwayEstimate::default();
        }
        // Accumulate net drops (ignoring refills where remaining jumps upward)
        let mut total_drop = 0.0;
        let mut dt_total = 0_i64;
        for pair in recent.windows(2) {
            let dt = pair[1].ts - pair[0].ts;
            if dt <= 0 {
                continue;
            }
            let diff = pair[0].remaining - pair[1].remaining;
            if diff >= 0.0 {
                total_drop += diff;
                dt_total += dt;
            }
        }
        if dt_total < 60 || total_drop <= 0.0005 {
            return RunwayEstimate::default();
        }
        let drop_per_sec = total_drop / (dt_total as f64);
        let burn_pct_per_hour = drop_per_sec * 3600.0 * 100.0;
        let runway_secs = if current_remaining <= 0.0 {
            Some(0)
        } else {
            Some((current_remaining / drop_per_sec).round() as i64)
        };
        let will_exhaust_before_reset = match runway_secs {
            Some(r) if reset_unix > now => r < (reset_unix - now),
            _ => false,
        };
        RunwayEstimate {
            burn_pct_per_hour,
            runway_seconds: runway_secs,
            will_exhaust_before_reset,
        }
    }
}

fn downsample_quota_points(pts: &mut Vec<QuotaPoint>, now_ts: i64) {
    let cutoff = now_ts - FOURTEEN_DAYS_SECS;
    pts.retain(|p| p.ts >= cutoff);
    if pts.len() <= 64 {
        return;
    }

    let mut kept = Vec::with_capacity(pts.len());
    let mut last_bucket: Option<(i64, i64)> = None;

    for pt in pts.iter() {
        let age = now_ts - pt.ts;
        if age <= TWO_HOURS_SECS {
            kept.push(pt.clone());
        } else {
            let bucket_size = if age <= TWENTY_FOUR_HOURS_SECS {
                900
            } else {
                3600
            };
            let bucket_id = pt.ts / bucket_size;
            if last_bucket != Some((bucket_size, bucket_id)) {
                kept.push(pt.clone());
                last_bucket = Some((bucket_size, bucket_id));
            } else if let Some(slot) = kept.last_mut() {
                *slot = pt.clone();
            }
        }
    }
    *pts = kept;
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn runway_ignores_refill_and_estimates_burn() {
        let mut st = PersistentState::default();
        let now = Utc::now().timestamp();
        st.record_quota_point("acc:gemini", 0.80, now + 7200, now - 1800);
        st.record_quota_point("acc:gemini", 0.60, now + 7200, now);
        let est = st.estimate_runway("acc:gemini", 0.60, now + 7200);
        assert!(est.burn_pct_per_hour > 35.0 && est.burn_pct_per_hour < 45.0);
        assert!(est.runway_seconds.unwrap() > 5000);
        assert!(est.will_exhaust_before_reset);
    }
}
