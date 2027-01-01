//! Chrome DevTools Protocol (CDP) target discovery and incremental Shadow-DOM HUD
//! synchronization for local Antigravity windows.

use agymate_instances::{HubInfo, Instance, read_dev_tools_port};
use anyhow::{Context, Result, bail};
use chrono::Utc;
use futures_util::{SinkExt, StreamExt, future::join_all};
use reqwest::Client;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::net::IpAddr;
use std::path::Path;
use std::sync::{Arc, Mutex, RwLock};
use std::time::Duration;
use tokio::net::TcpStream;
use tokio::time::timeout;
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::Message;
use url::Url;

/// Embedded Shadow-DOM micro-capsule HUD script injected into Antigravity windows.
pub const HUD_JS: &str = include_str!("../assets/hud.js");

const CDP_TCP_PROBE_TIMEOUT: Duration = Duration::from_millis(120);
const CDP_LIST_HTTP_TIMEOUT: Duration = Duration::from_millis(900);
const CDP_EVAL_TIMEOUT: Duration = Duration::from_secs(6);

/// Summarizes the CDP synchronization state of one Antigravity page target.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TargetStatus {
    pub instance_id: String,
    pub port: u16,
    pub target_id: String,
    pub title: String,
    pub url: String,
    pub ws_url: String,
    pub injected: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub hud_fingerprint: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_sync_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

/// Raw CDP target descriptor returned by `http://127.0.0.1:<port>/json/list`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CdpTarget {
    #[serde(default)]
    pub id: String,
    #[serde(default, rename = "type")]
    pub target_type: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub web_socket_debugger_url: String,
}

/// Serialized HUD JSON payload paired with its deterministic SHA-256 hex digest.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct HudPayload {
    pub data: Value,
    pub json: String,
    pub hash: String,
}

impl HudPayload {
    pub fn new(data: Value) -> Self {
        let json = serde_json::to_string(&data).unwrap_or_else(|_| "{}".to_string());
        let hash = hex::encode(Sha256::digest(json.as_bytes()));
        Self { data, json, hash }
    }

    pub fn from_ref(data: &Value) -> Self {
        Self::new(data.clone())
    }
}

/// Computes the deterministic fingerprint `agy-hud-<16hex>` for the embedded `hud.js`.
pub fn hud_script_fingerprint() -> String {
    let digest = Sha256::digest(HUD_JS.as_bytes());
    let hex_str = hex::encode(digest);
    format!("agy-hud-{}", &hex_str[..16])
}

/// Returns true if `raw` is a `ws://` or `wss://` URL targeting a loopback host.
pub fn is_loopback_ws_url(raw: &str) -> bool {
    let Ok(parsed) = Url::parse(raw.trim()) else {
        return false;
    };
    if !matches!(parsed.scheme(), "ws" | "wss") {
        return false;
    }
    is_loopback_url_host(&parsed)
}

fn is_loopback_http_url(raw: &str) -> bool {
    let Ok(parsed) = Url::parse(raw.trim()) else {
        return false;
    };
    if !matches!(parsed.scheme(), "http" | "https") {
        return false;
    }
    parsed.port().is_some() && is_loopback_url_host(&parsed)
}

fn is_loopback_url_host(parsed: &Url) -> bool {
    match parsed.host() {
        Some(url::Host::Domain(domain)) => domain.eq_ignore_ascii_case("localhost"),
        Some(url::Host::Ipv4(v4)) => v4.is_loopback(),
        Some(url::Host::Ipv6(v6)) => v6.is_loopback(),
        None => false,
    }
}

/// Returns true if `title` looks like an Antigravity application window title.
pub fn has_antigravity_title(title: &str) -> bool {
    let trimmed = title.trim();
    if trimmed.is_empty() {
        return false;
    }
    trimmed == "Antigravity"
        || trimmed.ends_with(" - Antigravity")
        || trimmed.ends_with(" — Antigravity")
        || trimmed.starts_with("Antigravity ")
}

/// Reports whether a CDP target is an Antigravity UI window rather than an unrelated
/// page (such as an embedded browser tab on `localhost:3000` or DevTools inspector).
pub fn is_antigravity_page_target(target: &CdpTarget, hub: Option<&HubInfo>) -> bool {
    if target.target_type != "page"
        || target.web_socket_debugger_url.is_empty()
        || !is_loopback_ws_url(&target.web_socket_debugger_url)
    {
        return false;
    }

    // Reject DevTools / extension frames immediately.
    let lower_url = target.url.trim().to_ascii_lowercase();
    if lower_url.starts_with("devtools://")
        || lower_url.starts_with("chrome-devtools://")
        || lower_url.starts_with("chrome-extension://")
    {
        return false;
    }

    if !is_loopback_http_url(&target.url) {
        return false;
    }

    if let Some(h) = hub
        && (h.http_port > 0 || h.https_port > 0)
    {
        let Ok(parsed) = Url::parse(&target.url) else {
            return false;
        };
        let Some(port) = parsed.port() else {
            return false;
        };
        return (h.http_port > 0 && port == h.http_port)
            || (h.https_port > 0 && port == h.https_port);
    }

    has_antigravity_title(&target.title)
}

#[derive(Debug, Clone)]
struct TargetSyncRecord {
    fingerprint: String,
    payload_hash: String,
    injected: bool,
}

/// Watches local Antigravity instances via CDP and maintains incremental HUD injection state.
#[derive(Clone)]
pub struct CdpWatcher {
    http: Client,
    fingerprint: String,
    state: Arc<Mutex<HashMap<String, TargetSyncRecord>>>,
    cached: Arc<RwLock<Vec<TargetStatus>>>,
}

impl Default for CdpWatcher {
    fn default() -> Self {
        Self::new()
    }
}

impl CdpWatcher {
    pub fn new() -> Self {
        let http = Client::builder()
            .no_proxy()
            .timeout(CDP_LIST_HTTP_TIMEOUT)
            .build()
            .expect("build loopback CDP HTTP client");
        Self {
            http,
            fingerprint: hud_script_fingerprint(),
            state: Arc::new(Mutex::new(HashMap::new())),
            cached: Arc::new(RwLock::new(Vec::new())),
        }
    }

    /// Returns the deterministic SHA-256 fingerprint of the embedded `hud.js`.
    pub fn hud_script_fingerprint(&self) -> String {
        self.fingerprint.clone()
    }

    /// Returns the most recently synchronized list of CDP targets.
    pub fn cached_targets(&self) -> Vec<TargetStatus> {
        self.cached
            .read()
            .map(|g| g.clone())
            .unwrap_or_default()
    }

    /// Resolves the CDP port for an instance, preferring `instance.cdp_port` and falling back
    /// to `<data_dir>/DevToolsActivePort`.
    pub fn resolve_cdp_port(instance: &Instance) -> u16 {
        if instance.cdp_port > 0 {
            return instance.cdp_port;
        }
        if instance.data_dir.trim().is_empty() {
            return 0;
        }
        read_dev_tools_port(Path::new(&instance.data_dir))
    }

    async fn list_targets(&self, port: u16) -> Result<Vec<CdpTarget>> {
        if port == 0 {
            return Ok(Vec::new());
        }
        // Fast loopback liveness probe so stale DevToolsActivePort files don't block.
        let addr = (IpAddr::from([127, 0, 0, 1]), port);
        if timeout(CDP_TCP_PROBE_TIMEOUT, TcpStream::connect(addr))
            .await
            .is_err()
        {
            bail!("CDP port {port} unreachable");
        }
        let url = format!("http://127.0.0.1:{port}/json/list");
        let resp = self
            .http
            .get(&url)
            .send()
            .await
            .with_context(|| format!("GET {url}"))?;
        if !resp.status().is_success() {
            bail!("CDP /json/list HTTP {}", resp.status());
        }
        let targets: Vec<CdpTarget> = resp.json().await.context("decode /json/list JSON")?;
        Ok(targets)
    }

    /// Scans all instances for live Antigravity CDP page targets without injecting scripts.
    pub async fn scan_targets(&self, instances: &[Instance]) -> Vec<TargetStatus> {
        let futs = instances.iter().map(|inst| async move {
            let port = Self::resolve_cdp_port(inst);
            if port == 0 {
                return Vec::new();
            }
            let Ok(targets) = self.list_targets(port).await else {
                return Vec::new();
            };
            targets
                .into_iter()
                .filter(|t| is_antigravity_page_target(t, inst.hub.as_ref()))
                .map(|t| TargetStatus {
                    instance_id: inst.id.clone(),
                    port,
                    target_id: t.id,
                    title: t.title,
                    url: t.url,
                    ws_url: t.web_socket_debugger_url,
                    injected: false,
                    hud_fingerprint: String::new(),
                    last_sync_at: String::new(),
                    error: String::new(),
                })
                .collect::<Vec<_>>()
        });
        join_all(futs).await.into_iter().flatten().collect()
    }

    /// Synchronizes the embedded HUD script and shared `hud_data` payload to every discovered
    /// Antigravity page target, updating incrementally only when injection is missing or the
    /// payload hash has changed.
    pub async fn sync_all_detailed(
        &self,
        instances: &[Instance],
        hud_data: &Value,
    ) -> Vec<TargetStatus> {
        let payload = HudPayload::from_ref(hud_data);
        self.sync_all_with_builder(instances, |_| payload.clone())
            .await
    }

    /// Synchronizes HUD payloads computed per instance via `payload_fn`.
    pub async fn sync_all_with_builder<F>(
        &self,
        instances: &[Instance],
        payload_fn: F,
    ) -> Vec<TargetStatus>
    where
        F: Fn(&Instance) -> HudPayload + Sync,
    {
        let discovered = self.scan_targets(instances).await;
        let inst_map: HashMap<&str, &Instance> = instances
            .iter()
            .map(|inst| (inst.id.as_str(), inst))
            .collect();

        let active_ids: HashSet<String> = discovered.iter().map(|t| t.target_id.clone()).collect();

        let sync_futs = discovered.into_iter().map(|mut status| {
            let payload = inst_map
                .get(status.instance_id.as_str())
                .map(|inst| payload_fn(inst))
                .unwrap_or_else(|| HudPayload::new(json!({})));
            async move {
                match self.sync_single_target(&status, &payload).await {
                    Ok(injected) => {
                        status.injected = injected;
                        status.hud_fingerprint = self.fingerprint.clone();
                        status.last_sync_at = Utc::now().to_rfc3339();
                    }
                    Err(err) => {
                        status.injected = false;
                        status.error = err.to_string();
                        status.last_sync_at = Utc::now().to_rfc3339();
                    }
                }
                status
            }
        });

        let results = join_all(sync_futs).await;

        // Prune target records that are no longer present.
        if let Ok(mut guard) = self.state.lock() {
            guard.retain(|tid, _| active_ids.contains(tid));
        }

        if let Ok(mut cache) = self.cached.write() {
            *cache = results.clone();
        }
        results
    }

    /// Removes the injected HUD from all currently discovered targets.
    pub async fn remove_all(&self, instances: &[Instance]) -> Vec<TargetStatus> {
        let discovered = self.scan_targets(instances).await;
        let futs = discovered.into_iter().map(|mut status| async move {
            let expr = "(() => { if (typeof window.__agymateHudRemove === 'function') { window.__agymateHudRemove(); return true; } return false; })()";
            match eval_js(&status.ws_url, expr).await {
                Ok(_) => {
                    status.injected = false;
                    status.hud_fingerprint.clear();
                    status.last_sync_at = Utc::now().to_rfc3339();
                    if let Ok(mut guard) = self.state.lock() {
                        guard.remove(&status.target_id);
                    }
                }
                Err(err) => {
                    status.error = err.to_string();
                    status.last_sync_at = Utc::now().to_rfc3339();
                }
            }
            status
        });
        let results = join_all(futs).await;
        if let Ok(mut cache) = self.cached.write() {
            *cache = results.clone();
        }
        results
    }

    async fn sync_single_target(
        &self,
        target: &TargetStatus,
        payload: &HudPayload,
    ) -> Result<bool> {
        if !is_loopback_ws_url(&target.ws_url) {
            bail!("refusing non-loopback CDP websocket URL: {}", target.ws_url);
        }

        let prev = self
            .state
            .lock()
            .ok()
            .and_then(|g| g.get(&target.target_id).cloned());

        let mut session = CdpWsSession::connect(&target.ws_url).await?;

        // 1. Check whether the current HUD script fingerprint is already active in the page.
        let fp_json = serde_json::to_string(&self.fingerprint)?;
        let check_expr = format!(
            "Boolean(typeof window.__agymateHudUpdate === 'function' && window.__agymateHudFp === {fp_json})"
        );
        let already_injected = session
            .evaluate(&check_expr)
            .await?
            .as_bool()
            .unwrap_or(false);

        let mut just_injected = false;
        if !already_injected {
            let inject_expr = format!(
                "(() => {{ window.__agymateHudFp = {fp_json};\n{HUD_JS}\nreturn typeof window.__agymateHudUpdate === 'function'; }})()"
            );
            let ok = session
                .evaluate(&inject_expr)
                .await?
                .as_bool()
                .unwrap_or(false);
            if !ok {
                let _ = session.close().await;
                bail!("HUD injection did not register window.__agymateHudUpdate");
            }
            just_injected = true;
        }

        // 2. Push HUD data only when freshly injected or payload hash changed.
        let hash_unchanged = !just_injected
            && prev
                .as_ref()
                .is_some_and(|p| {
                    p.injected
                        && p.fingerprint == self.fingerprint
                        && p.payload_hash == payload.hash
                });

        if !hash_unchanged {
            let update_expr = format!(
                "(() => {{ if (typeof window.__agymateHudUpdate === 'function') {{ window.__agymateHudUpdate({}); return true; }} return false; }})()",
                payload.json
            );
            let updated = session
                .evaluate(&update_expr)
                .await?
                .as_bool()
                .unwrap_or(false);
            if !updated {
                let _ = session.close().await;
                bail!("window.__agymateHudUpdate missing during payload sync");
            }
        }

        let _ = session.close().await;

        if let Ok(mut guard) = self.state.lock() {
            guard.insert(
                target.target_id.clone(),
                TargetSyncRecord {
                    fingerprint: self.fingerprint.clone(),
                    payload_hash: payload.hash.clone(),
                    injected: true,
                },
            );
        }

        Ok(true)
    }
}

/// Evaluates a single JavaScript expression against a loopback CDP WebSocket target.
pub async fn eval_js(ws_url: &str, expression: &str) -> Result<Value> {
    if !is_loopback_ws_url(ws_url) {
        bail!("refusing non-loopback CDP websocket URL: {ws_url}");
    }
    let mut session = CdpWsSession::connect(ws_url).await?;
    let val = session.evaluate(expression).await;
    let _ = session.close().await;
    val
}

struct CdpWsSession {
    stream: tokio_tungstenite::WebSocketStream<
        tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>,
    >,
    next_id: u64,
}

impl CdpWsSession {
    async fn connect(ws_url: &str) -> Result<Self> {
        let (stream, _) = timeout(CDP_EVAL_TIMEOUT, connect_async(ws_url))
            .await
            .with_context(|| format!("timeout connecting to CDP websocket {ws_url}"))?
            .with_context(|| format!("connect CDP websocket {ws_url}"))?;
        Ok(Self { stream, next_id: 0 })
    }

    async fn evaluate(&mut self, expression: &str) -> Result<Value> {
        self.next_id += 1;
        let req_id = self.next_id;
        let req = json!({
            "id": req_id,
            "method": "Runtime.evaluate",
            "params": {
                "expression": expression,
                "returnByValue": true,
                "awaitPromise": true
            }
        });
        let text = serde_json::to_string(&req)?;
        timeout(CDP_EVAL_TIMEOUT, self.stream.send(Message::Text(text.into())))
            .await
            .context("timeout writing CDP Runtime.evaluate")?
            .context("write CDP Runtime.evaluate")?;

        timeout(CDP_EVAL_TIMEOUT, async {
            while let Some(frame) = self.stream.next().await {
                let msg = frame.context("read CDP websocket frame")?;
                let payload_str = match msg {
                    Message::Text(t) => t.to_string(),
                    Message::Binary(b) => String::from_utf8_lossy(&b).into_owned(),
                    Message::Ping(p) => {
                        let _ = self.stream.send(Message::Pong(p)).await;
                        continue;
                    }
                    Message::Close(_) => bail!("CDP websocket closed before response"),
                    _ => continue,
                };

                let Ok(v) = serde_json::from_str::<Value>(&payload_str) else {
                    continue;
                };
                if v.get("id").and_then(Value::as_u64) != Some(req_id) {
                    continue;
                }
                if let Some(err_msg) = v.pointer("/error/message").and_then(Value::as_str) {
                    bail!("cdp error: {err_msg}");
                }
                if let Some(exc) = v
                    .pointer("/result/exceptionDetails/text")
                    .and_then(Value::as_str)
                {
                    bail!("js exception: {exc}");
                }
                return Ok(v
                    .pointer("/result/result/value")
                    .cloned()
                    .unwrap_or(Value::Null));
            }
            bail!("CDP websocket stream ended unexpectedly")
        })
        .await
        .context("timeout waiting for CDP Runtime.evaluate response")?
    }

    async fn close(&mut self) -> Result<()> {
        let _ = timeout(Duration::from_millis(500), self.stream.close(None)).await;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn make_target(target_type: &str, title: &str, url: &str, ws: &str) -> CdpTarget {
        CdpTarget {
            id: "t-1".into(),
            target_type: target_type.into(),
            title: title.into(),
            url: url.into(),
            web_socket_debugger_url: ws.into(),
        }
    }

    #[test]
    fn hud_script_fingerprint_is_deterministic_and_formatted() {
        let fp1 = hud_script_fingerprint();
        let fp2 = hud_script_fingerprint();
        assert_eq!(fp1, fp2);
        assert!(fp1.starts_with("agy-hud-"), "unexpected prefix: {fp1}");
        let hex_part = fp1.strip_prefix("agy-hud-").unwrap();
        assert_eq!(hex_part.len(), 16);
        assert!(hex_part.chars().all(|c| c.is_ascii_hexdigit()));

        let watcher = CdpWatcher::new();
        assert_eq!(watcher.hud_script_fingerprint(), fp1);
        assert!(!HUD_JS.is_empty());
    }

    #[test]
    fn hud_payload_hash_changes_with_data() {
        let p1 = HudPayload::new(json!({"quotaPct": 80}));
        let p2 = HudPayload::new(json!({"quotaPct": 80}));
        let p3 = HudPayload::new(json!({"quotaPct": 50}));
        assert_eq!(p1.hash, p2.hash);
        assert_eq!(p1.hash.len(), 64);
        assert_ne!(p1.hash, p3.hash);
    }

    #[test]
    fn is_antigravity_page_target_filters_correctly() {
        let hub = HubInfo {
            pid: 100,
            http_port: 41234,
            https_port: 41235,
            ..Default::default()
        };

        // Valid page matching hub HTTP port
        let valid_http = make_target(
            "page",
            "My Workspace",
            "http://127.0.0.1:41234/index.html",
            "ws://127.0.0.1:9222/devtools/page/1",
        );
        assert!(is_antigravity_page_target(&valid_http, Some(&hub)));

        // Valid page matching hub HTTPS port
        let valid_https = make_target(
            "page",
            "My Workspace",
            "https://localhost:41235/workbench",
            "wss://localhost:9222/devtools/page/2",
        );
        assert!(is_antigravity_page_target(&valid_https, Some(&hub)));

        // Unrelated localhost dev server on different port must be rejected when hub is known
        let unrelated_dev = make_target(
            "page",
            "Vite App",
            "http://127.0.0.1:3000/",
            "ws://127.0.0.1:9222/devtools/page/3",
        );
        assert!(!is_antigravity_page_target(&unrelated_dev, Some(&hub)));

        // Non-page target must be rejected
        let worker = make_target(
            "service_worker",
            "Antigravity",
            "http://127.0.0.1:41234/sw.js",
            "ws://127.0.0.1:9222/devtools/page/4",
        );
        assert!(!is_antigravity_page_target(&worker, Some(&hub)));

        // Non-loopback WebSocket URL must be rejected
        let remote_ws = make_target(
            "page",
            "Antigravity",
            "http://127.0.0.1:41234/",
            "ws://192.168.1.50:9222/devtools/page/5",
        );
        assert!(!is_antigravity_page_target(&remote_ws, Some(&hub)));

        // DevTools window must be rejected
        let devtools = make_target(
            "page",
            "DevTools - Antigravity",
            "devtools://devtools/bundled/inspector.html",
            "ws://127.0.0.1:9222/devtools/page/6",
        );
        assert!(!is_antigravity_page_target(&devtools, None));

        // Without hub info, falls back to Antigravity title match on loopback URL
        let fallback_ok = make_target(
            "page",
            "dotbox — Antigravity",
            "http://127.0.0.1:50000/",
            "ws://127.0.0.1:9222/devtools/page/7",
        );
        assert!(is_antigravity_page_target(&fallback_ok, None));

        let fallback_reject = make_target(
            "page",
            "Local Docs",
            "http://127.0.0.1:50000/",
            "ws://127.0.0.1:9222/devtools/page/8",
        );
        assert!(!is_antigravity_page_target(&fallback_reject, None));
    }
}
