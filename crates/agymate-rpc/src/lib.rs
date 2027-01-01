//! Antigravity local Language Server Connect-RPC client.

use agymate_core::state::{CachedBucket, PersistentState, RunwayEstimate};
use anyhow::{Context, Result, bail};
use chrono::{DateTime, Utc};
use reqwest::Client;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::collections::{HashMap, VecDeque};
use std::sync::{Arc, Mutex};
use std::time::Duration;

const MAX_RESPONSE_BYTES: usize = 16 * 1024 * 1024;
const CONTEXT_CACHE_CAP: usize = 256;

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HubDaemonInfo {
    pub pid: u32,
    pub http_port: u16,
    #[serde(default)]
    pub https_port: u16,
    #[serde(default)]
    pub ls_version: String,
    #[serde(default)]
    pub csrf_token: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ModelConfigInfo {
    pub model_id: String,
    pub label: String,
    #[serde(default)]
    pub alias: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct UserStatus {
    pub name: String,
    pub email: String,
    pub tier_id: String,
    pub tier_name: String,
    pub plan_name: String,
    #[serde(default)]
    pub model_configs: Vec<ModelConfigInfo>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct QuotaBucket {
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
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub runway: Option<RunwayEstimate>,
}

impl From<&QuotaBucket> for CachedBucket {
    fn from(b: &QuotaBucket) -> Self {
        Self {
            group_name: b.group_name.clone(),
            bucket_id: b.bucket_id.clone(),
            display_name: b.display_name.clone(),
            description: b.description.clone(),
            window: b.window.clone(),
            disabled: b.disabled,
            remaining_fraction: b.remaining_fraction,
            remaining_pct: b.remaining_pct,
            reset_time: b.reset_time.clone(),
            reset_unix: b.reset_unix,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TrajectorySummary {
    pub cascade_id: String,
    pub title: String,
    pub status: String,
    pub running: bool,
    pub step_count: usize,
    pub last_modified_time: String,
    pub workspace_uri: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TokenBreakdownGroup {
    pub name: String,
    pub tokens: u64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ContextWindow {
    pub cascade_id: String,
    pub model: String,
    pub estimated_tokens_used: u64,
    pub max_context_tokens: u64,
    pub pct: f64,
    #[serde(default)]
    pub checkpoint_index: u64,
    #[serde(default)]
    pub truncation_reason: String,
    #[serde(default)]
    pub breakdown: Vec<TokenBreakdownGroup>,
}

struct ContextCache {
    order: VecDeque<String>,
    entries: HashMap<String, (usize, ContextWindow)>,
}

impl ContextCache {
    fn new() -> Self {
        Self {
            order: VecDeque::new(),
            entries: HashMap::new(),
        }
    }

    fn get(&self, key: &str, step_count: usize) -> Option<ContextWindow> {
        self.entries
            .get(key)
            .filter(|(steps, _)| *steps == step_count)
            .map(|(_, cw)| cw.clone())
    }

    fn put(&mut self, key: String, step_count: usize, cw: ContextWindow) {
        if let std::collections::hash_map::Entry::Occupied(mut e) = self.entries.entry(key.clone()) {
            e.insert((step_count, cw));
            return;
        }
        while self.order.len() >= CONTEXT_CACHE_CAP {
            if let Some(old) = self.order.pop_front() {
                self.entries.remove(&old);
            }
        }
        self.order.push_back(key.clone());
        self.entries.insert(key, (step_count, cw));
    }
}

#[derive(Clone)]
pub struct RpcClient {
    http: Client,
    ctx_cache: Arc<Mutex<ContextCache>>,
}

impl Default for RpcClient {
    fn default() -> Self {
        Self::new()
    }
}

impl RpcClient {
    pub fn new() -> Self {
        let http = Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(3))
            .build()
            .expect("build loopback RPC client");
        Self {
            http,
            ctx_cache: Arc::new(Mutex::new(ContextCache::new())),
        }
    }

    async fn call(&self, hub: &HubDaemonInfo, method: &str, extra: Value) -> Result<Value> {
        if hub.http_port == 0 {
            bail!("invalid hub http_port 0");
        }
        let url = format!(
            "http://127.0.0.1:{}/exa.language_server_pb.LanguageServerService/{method}",
            hub.http_port
        );
        let mut body = json!({
            "metadata": {
                "ideName": "antigravity",
                "extensionName": "antigravity",
                "locale": "en"
            }
        });
        if let (Some(base), Some(obj)) = (body.as_object_mut(), extra.as_object()) {
            for (k, v) in obj {
                base.insert(k.clone(), v.clone());
            }
        }

        let resp = self
            .http
            .post(&url)
            .header("Content-Type", "application/json")
            .header("Connect-Protocol-Version", "1")
            .header("x-codeium-csrf-token", &hub.csrf_token)
            .json(&body)
            .send()
            .await
            .with_context(|| format!("Connect-RPC {method} on port {}", hub.http_port))?;

        if !resp.status().is_success() {
            bail!("Connect-RPC {method} HTTP {}", resp.status());
        }
        let bytes = resp.bytes().await?;
        if bytes.len() > MAX_RESPONSE_BYTES {
            bail!("Connect-RPC {method} response exceeds 16 MiB");
        }
        let v: Value = serde_json::from_slice(&bytes)?;
        Ok(v)
    }

    pub async fn get_user_status(&self, hub: &HubDaemonInfo) -> Result<UserStatus> {
        let v = self.call(hub, "GetUserStatus", json!({})).await?;
        let us = v.get("userStatus").unwrap_or(&v);
        let mut model_configs = Vec::new();
        if let Some(arr) = us
            .pointer("/cascadeModelConfigData/clientModelConfigs")
            .and_then(Value::as_array)
        {
            for item in arr {
                let model_id = item
                    .pointer("/modelOrAlias/model")
                    .or_else(|| item.get("model"))
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                let alias = item
                    .pointer("/modelOrAlias/alias")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                let label = item
                    .get("label")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                if !model_id.is_empty() || !label.is_empty() {
                    model_configs.push(ModelConfigInfo {
                        model_id,
                        label,
                        alias,
                    });
                }
            }
        }
        Ok(UserStatus {
            name: str_at(us, "/name"),
            email: str_at(us, "/email"),
            tier_id: str_at(us, "/userTier/id"),
            tier_name: str_at(us, "/userTier/name"),
            plan_name: str_at(us, "/planStatus/planInfo/planName"),
            model_configs,
        })
    }

    pub async fn retrieve_quota_summary(
        &self,
        hub: &HubDaemonInfo,
        email_key: &str,
        state: Option<&mut PersistentState>,
    ) -> Result<Vec<QuotaBucket>> {
        let v = self
            .call(hub, "RetrieveUserQuotaSummary", json!({}))
            .await?;
        let groups = v
            .pointer("/response/groups")
            .or_else(|| v.get("groups"))
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default();

        let now = Utc::now().timestamp();
        let mut buckets = Vec::new();
        let mut state = state;

        for group in groups {
            let group_name = group
                .get("displayName")
                .or_else(|| group.get("groupName"))
                .or_else(|| group.get("name"))
                .and_then(Value::as_str)
                .unwrap_or("Default")
                .to_string();
            let raw_buckets = group
                .get("buckets")
                .and_then(Value::as_array)
                .cloned()
                .unwrap_or_default();
            for b in raw_buckets {
                let bucket_id = str_at(&b, "/bucketId");
                let display_name = {
                    let s = str_at(&b, "/displayName");
                    if s.is_empty() {
                        bucket_id.clone()
                    } else {
                        s
                    }
                };
                let frac = b
                    .get("remainingFraction")
                    .and_then(Value::as_f64)
                    .unwrap_or(0.0)
                    .clamp(0.0, 1.0);
                let reset_time = str_at(&b, "/resetTime");
                let reset_unix = parse_rfc3339_unix(&reset_time);
                let hist_key = format!(
                    "{}:{}",
                    email_key.to_ascii_lowercase(),
                    if bucket_id.is_empty() {
                        &display_name
                    } else {
                        &bucket_id
                    }
                );
                let runway = if let Some(st) = state.as_deref_mut() {
                    st.record_quota_point(&hist_key, frac, reset_unix, now);
                    Some(st.estimate_runway(&hist_key, frac, reset_unix))
                } else {
                    None
                };
                buckets.push(QuotaBucket {
                    group_name: group_name.clone(),
                    bucket_id,
                    display_name,
                    description: str_at(&b, "/description"),
                    window: str_at(&b, "/window"),
                    disabled: b.get("disabled").and_then(Value::as_bool).unwrap_or(false),
                    remaining_fraction: frac,
                    remaining_pct: (frac * 1000.0).round() / 10.0,
                    reset_time,
                    reset_unix,
                    runway,
                });
            }
        }
        Ok(buckets)
    }

    pub async fn get_all_trajectories(&self, hub: &HubDaemonInfo) -> Result<Vec<TrajectorySummary>> {
        let v = self
            .call(hub, "GetAllCascadeTrajectories", json!({}))
            .await?;
        let Some(map) = v.get("trajectorySummaries").and_then(Value::as_object) else {
            return Ok(Vec::new());
        };
        let mut list = Vec::new();
        for (cascade_id, item) in map {
            let ttype = str_at(item, "/trajectoryType");
            if !ttype.is_empty() && ttype != "CORTEX_TRAJECTORY_TYPE_CASCADE" {
                continue;
            }
            let status = str_at(item, "/status");
            let running = status == "CASCADE_RUN_STATUS_RUNNING";
            let title = str_at(item, "/summary");
            let step_count = item
                .get("stepCount")
                .and_then(Value::as_u64)
                .unwrap_or(0) as usize;
            let last_modified_time = str_at(item, "/lastModifiedTime");
            let workspace_uri = item
                .pointer("/workspaces/0/workspaceFolderAbsoluteUri")
                .and_then(Value::as_str)
                .unwrap_or("")
                .strip_prefix("file://")
                .unwrap_or("")
                .to_string();
            list.push(TrajectorySummary {
                cascade_id: cascade_id.clone(),
                title,
                status,
                running,
                step_count,
                last_modified_time,
                workspace_uri,
            });
        }
        list.sort_by(|a, b| {
            b.running
                .cmp(&a.running)
                .then_with(|| b.last_modified_time.cmp(&a.last_modified_time))
        });
        list.truncate(20);
        Ok(list)
    }

    pub async fn get_context_window(
        &self,
        hub: &HubDaemonInfo,
        instance_id: &str,
        cascade_id: &str,
        step_count: usize,
    ) -> Result<Option<ContextWindow>> {
        let cache_key = format!("{instance_id}:{cascade_id}");
        if step_count > 0
            && let Ok(guard) = self.ctx_cache.lock()
            && let Some(hit) = guard.get(&cache_key, step_count)
        {
            return Ok(Some(hit));
        }

        let v = self
            .call(
                hub,
                "GetCascadeTrajectoryGeneratorMetadata",
                json!({ "cascadeId": cascade_id }),
            )
            .await?;
        let Some(arr) = v.get("generatorMetadata").and_then(Value::as_array) else {
            return Ok(None);
        };

        for item in arr.iter().rev() {
            let Some(cm) = item.get("chatModel") else {
                continue;
            };
            let model = str_at(cm, "/model");
            let csm = cm.get("chatStartMetadata");
            let cwm = csm.and_then(|c| c.get("contextWindowMetadata"));
            let used = cwm
                .and_then(|w| w.get("estimatedTokensUsed"))
                .and_then(as_u64_lenient)
                .unwrap_or(0);
            let max_tok = cwm
                .and_then(|w| w.get("maxContextTokens"))
                .and_then(as_u64_lenient)
                .unwrap_or(0);
            if used == 0 && max_tok == 0 {
                continue;
            }
            let pct = if max_tok > 0 {
                ((used as f64) / (max_tok as f64) * 1000.0).round() / 10.0
            } else {
                0.0
            };
            let mut breakdown = Vec::new();
            if let Some(groups) = cwm
                .and_then(|w| w.pointer("/tokenBreakdown/groups"))
                .and_then(Value::as_array)
            {
                for g in groups {
                    let name = str_at(g, "/name");
                    let tokens = g.get("tokens").and_then(as_u64_lenient).unwrap_or(0);
                    if !name.is_empty() || tokens > 0 {
                        breakdown.push(TokenBreakdownGroup { name, tokens });
                    }
                }
            }
            let cw = ContextWindow {
                cascade_id: cascade_id.to_string(),
                model,
                estimated_tokens_used: used,
                max_context_tokens: max_tok,
                pct,
                checkpoint_index: csm
                    .and_then(|c| c.get("checkpointIndex"))
                    .and_then(as_u64_lenient)
                    .unwrap_or(0),
                truncation_reason: cwm
                    .and_then(|w| w.get("truncationReason"))
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string(),
                breakdown,
            };
            if step_count > 0
                && let Ok(mut guard) = self.ctx_cache.lock()
            {
                guard.put(cache_key, step_count, cw.clone());
            }
            return Ok(Some(cw));
        }

        Ok(None)
    }
}

fn str_at(v: &Value, pointer: &str) -> String {
    v.pointer(pointer)
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string()
}

fn as_u64_lenient(v: &Value) -> Option<u64> {
    v.as_u64()
        .or_else(|| v.as_str().and_then(|s| s.parse::<u64>().ok()))
}

fn parse_rfc3339_unix(s: &str) -> i64 {
    DateTime::parse_from_rfc3339(s)
        .map(|dt| dt.timestamp())
        .unwrap_or(0)
}
