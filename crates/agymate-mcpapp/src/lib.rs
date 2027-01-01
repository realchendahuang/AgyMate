//! Antigravity native MCP App server (`agymate_hub`).
//! Reuses `agymate_core::mcpproto` and `agymate_core::HubClient`.

use agymate_core::Config;
use agymate_core::hubclient::HubClient;
use agymate_core::mcpproto::{
    AsyncHandlerFuture, McpError, McpHandler, ServerMeta, ToolResult, run_stdio_server,
};
use agymate_core::version::VERSION;
use anyhow::Result;
use serde_json::{Value, json};
use std::sync::Arc;

pub const EMBEDDED_APP_HTML: &str = include_str!("../assets/app.html");
pub const APP_RESOURCE_URI: &str = "ui://agymate/app.html";

pub struct McpAppServer {
    client: HubClient,
}

impl McpAppServer {
    pub fn from_config(cfg: &Config) -> Result<Self> {
        Ok(Self {
            client: HubClient::from_config(cfg)?,
        })
    }

    pub fn new(client: HubClient) -> Self {
        Self { client }
    }

    pub async fn run_stdio(self) -> Result<()> {
        run_stdio_server(Arc::new(self)).await
    }

    fn load_app_html(&self) -> String {
        if let Ok(path) = std::env::var("AGYMATE_MCP_APP_HTML")
            && !path.trim().is_empty()
            && let Ok(html) = std::fs::read_to_string(path.trim())
        {
            return html;
        }
        EMBEDDED_APP_HTML.to_string()
    }
}

impl McpHandler for McpAppServer {
    fn meta(&self) -> ServerMeta {
        ServerMeta {
            name: "agymate_hub".to_string(),
            title: Some("AgyMate".to_string()),
            version: VERSION.to_string(),
            protocol_version: "2025-06-18".to_string(),
            capabilities: json!({
                "tools": { "listChanged": false },
                "resources": { "subscribe": false, "listChanged": false },
                "extensions": {
                    "io.modelcontextprotocol/ui": {
                        "mimeTypes": ["text/html;profile=mcp-app"]
                    }
                }
            }),
        }
    }

    fn resources_list(&self) -> Option<Value> {
        Some(json!({
            "resources": [{
                "uri": APP_RESOURCE_URI,
                "name": "AgyMate Dashboard",
                "mimeType": "text/html;profile=mcp-app",
                "_meta": {
                    "ui": { "prefersBorder": false }
                }
            }]
        }))
    }

    fn resources_templates_list(&self) -> Option<Value> {
        Some(json!({ "resourceTemplates": [] }))
    }

    fn resources_read(&self, uri: &str) -> Option<Result<Value, McpError>> {
        if uri == APP_RESOURCE_URI {
            Some(Ok(json!({
                "contents": [{
                    "uri": APP_RESOURCE_URI,
                    "mimeType": "text/html;profile=mcp-app",
                    "text": self.load_app_html(),
                }]
            })))
        } else {
            None
        }
    }

    fn tools_list(&self) -> Value {
        json!({
            "tools": [
                {
                    "name": "open_dashboard",
                    "description": "Open the interactive AgyMate Dashboard MCP App",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "tab": { "type": "string", "enum": ["overview", "telemetry", "sessions", "profiles", "doctor"] }
                        }
                    },
                    "_meta": {
                        "ui": { "resourceUri": APP_RESOURCE_URI },
                        "com.google.antigravity/ui": { "entrypoints": ["aux_pane", "global"] }
                    }
                },
                {
                    "name": "get_status",
                    "description": "Get live Antigravity accounts, quota remaining, reset timers, and active instances",
                    "inputSchema": { "type": "object", "properties": {} },
                    "_meta": { "ui": { "resourceUri": APP_RESOURCE_URI } }
                },
                {
                    "name": "get_tokens",
                    "description": "Query read-only SQLite token usage and equivalent API billing",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "preset": { "type": "string" },
                            "mode": { "type": "string" },
                            "instance": { "type": "string" },
                            "workspace": { "type": "string" },
                            "source": { "type": "string" }
                        }
                    }
                },
                {
                    "name": "search_sessions",
                    "description": "Full-text search Antigravity conversation sessions across all instances",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "query": { "type": "string" },
                            "instance": { "type": "string" },
                            "workspace": { "type": "string" },
                            "limit": { "type": "integer" }
                        }
                    }
                },
                {
                    "name": "recommend_quota",
                    "description": "Recommend best account/instance to switch to based on quota and runway",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "pool": { "type": "string", "enum": ["auto", "gemini", "claude"] }
                        }
                    }
                },
                {
                    "name": "export_session",
                    "description": "Export a conversation transcript in digest/full/handoff mode with optional secret redaction",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "cascadeId": { "type": "string" },
                            "instance": { "type": "string" },
                            "mode": { "type": "string", "enum": ["digest", "full", "handoff"] },
                            "redact": { "type": "boolean" },
                            "lang": { "type": "string", "enum": ["zh", "en"] }
                        }
                    }
                },
                {
                    "name": "run_doctor",
                    "description": "Run local AgyMate health diagnostics and optional safe autofix",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "fix": { "type": "boolean" }
                        }
                    }
                },
                {
                    "name": "get_geminidock_fleet",
                    "description": "Get GeminiDock & Swarm subagent fleet status, active slots, and guardian state",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "limit": { "type": "integer" }
                        }
                    }
                },
                {
                    "name": "app_query",
                    "description": "Internal MCP App data query bridge",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "section": { "type": "string" },
                            "preset": { "type": "string" },
                            "mode": { "type": "string" },
                            "instance": { "type": "string" },
                            "workspace": { "type": "string" },
                            "source": { "type": "string" },
                            "pool": { "type": "string" },
                            "query": { "type": "string" },
                            "limit": { "type": "integer" },
                            "keep": { "type": "integer" },
                            "refresh": { "type": "boolean" }
                        }
                    },
                    "_meta": { "ui": { "visibility": ["app"] } }
                },
                {
                    "name": "app_action",
                    "description": "Internal MCP App mutation bridge",
                    "inputSchema": {
                        "type": "object",
                        "properties": {
                            "action": { "type": "string" },
                            "instance": { "type": "string" },
                            "currency": { "type": "string" },
                            "restart": { "type": "boolean" }
                        },
                        "required": ["action"]
                    },
                    "_meta": { "ui": { "visibility": ["app"] } }
                }
            ]
        })
    }

    fn call_tool(&self, name: String, args: Value) -> AsyncHandlerFuture {
        let client = self.client.clone();
        Box::pin(async move {
            let hub_url = client.base_url().to_string();
            let result = match name.as_str() {
                "open_dashboard" => {
                    let tab = args
                        .get("tab")
                        .and_then(Value::as_str)
                        .unwrap_or("overview");
                    match client.get_json::<Value>("/api/overview").await {
                        Ok(ov) => ToolResult::json_text(&json!({
                            "view": "dashboard",
                            "tab": tab,
                            "hubUrl": hub_url,
                            "hubOnline": true,
                            "overview": ov,
                        })),
                        Err(e) => ToolResult::json_text(&json!({
                            "view": "dashboard",
                            "tab": tab,
                            "hubUrl": hub_url,
                            "hubOnline": false,
                            "error": e.to_string(),
                        })),
                    }
                }
                "get_status" => match client.get_json::<Value>("/api/overview").await {
                    Ok(ov) => ToolResult::json_text(&json!({
                        "view": "inline",
                        "tab": "overview",
                        "hubUrl": hub_url,
                        "hubOnline": true,
                        "overview": ov,
                    })),
                    Err(e) => ToolResult::json_text(&json!({
                        "view": "inline",
                        "tab": "overview",
                        "hubUrl": hub_url,
                        "hubOnline": false,
                        "error": e.to_string(),
                    })),
                },
                "get_tokens" => {
                    let q = build_query(&[
                        ("preset", str_arg(&args, "preset")),
                        ("mode", str_arg(&args, "mode")),
                        ("instance", str_arg(&args, "instance")),
                        ("workspace", str_arg(&args, "workspace")),
                        ("source", str_arg(&args, "source")),
                    ]);
                    wrap_hub_get(&client, &format!("/api/telemetry{q}"), "telemetry").await
                }
                "search_sessions" => {
                    let limit_str = args
                        .get("limit")
                        .and_then(Value::as_i64)
                        .map(|n| n.to_string());
                    let q = build_query(&[
                        ("q", str_arg(&args, "query")),
                        ("instance", str_arg(&args, "instance")),
                        ("workspace", str_arg(&args, "workspace")),
                        ("limit", limit_str.as_deref()),
                    ]);
                    wrap_hub_get(&client, &format!("/api/sessions{q}"), "sessions").await
                }
                "recommend_quota" => {
                    let pool = str_arg(&args, "pool").unwrap_or("auto");
                    wrap_hub_get(
                        &client,
                        &format!("/api/quota/recommend?pool={pool}"),
                        "recommendation",
                    )
                    .await
                }
                "export_session" => {
                    let mode = str_arg(&args, "mode").unwrap_or("handoff");
                    let redact = if args.get("redact").and_then(Value::as_bool).unwrap_or(true) {
                        "1"
                    } else {
                        "0"
                    };
                    let q = build_query(&[
                        ("cascadeId", str_arg(&args, "cascadeId")),
                        ("instance", str_arg(&args, "instance")),
                        ("mode", Some(mode)),
                        ("redact", Some(redact)),
                        ("lang", str_arg(&args, "lang")),
                    ]);
                    wrap_hub_get(&client, &format!("/api/conversation/export{q}"), "export").await
                }
                "run_doctor" => {
                    let fix = args.get("fix").and_then(Value::as_bool).unwrap_or(false);
                    if fix {
                        match client.post_json::<Value>("/api/doctor/fix", None).await {
                            Ok(v) => ToolResult::json_text(&json!({
                                "hubUrl": hub_url,
                                "hubOnline": true,
                                "doctor": v.get("doctor"),
                                "fix": v.get("fix"),
                            })),
                            Err(e) => ToolResult::error(e.to_string()),
                        }
                    } else {
                        wrap_hub_get(&client, "/api/doctor", "doctor").await
                    }
                }
                "get_geminidock_fleet" => {
                    let limit = args.get("limit").and_then(Value::as_i64).unwrap_or(15);
                    wrap_hub_get(
                        &client,
                        &format!("/api/geminidock/fleet?limit={limit}"),
                        "fleet",
                    )
                    .await
                }
                "app_query" => {
                    let section = str_arg(&args, "section").unwrap_or("overview");
                    let path = match section {
                        "telemetry" => {
                            let q = build_query(&[
                                ("preset", str_arg(&args, "preset")),
                                ("mode", str_arg(&args, "mode")),
                                ("instance", str_arg(&args, "instance")),
                                ("workspace", str_arg(&args, "workspace")),
                                ("source", str_arg(&args, "source")),
                            ]);
                            format!("/api/telemetry{q}")
                        }
                        "sessions" => {
                            let limit_s = args
                                .get("limit")
                                .and_then(Value::as_i64)
                                .map(|n| n.to_string());
                            let q = build_query(&[
                                ("q", str_arg(&args, "query")),
                                ("instance", str_arg(&args, "instance")),
                                ("workspace", str_arg(&args, "workspace")),
                                ("limit", limit_s.as_deref()),
                            ]);
                            format!("/api/sessions{q}")
                        }
                        "recommend" => format!(
                            "/api/quota/recommend?pool={}",
                            str_arg(&args, "pool").unwrap_or("auto")
                        ),
                        "doctor" => "/api/doctor".to_string(),
                        "cache" => format!(
                            "/api/cache?keep={}",
                            args.get("keep").and_then(Value::as_i64).unwrap_or(20)
                        ),
                        "geminidock_fleet" => format!(
                            "/api/geminidock/fleet?limit={}",
                            args.get("limit").and_then(Value::as_i64).unwrap_or(15)
                        ),
                        _ => {
                            if args.get("refresh").and_then(Value::as_bool).unwrap_or(false) {
                                "/api/overview?refresh=1".to_string()
                            } else {
                                "/api/overview".to_string()
                            }
                        }
                    };
                    match client.get_json::<Value>(&path).await {
                        Ok(v) => ToolResult::json_text(&v),
                        Err(e) => ToolResult::error(e.to_string()),
                    }
                }
                "app_action" => {
                    let action = str_arg(&args, "action").unwrap_or("");
                    let inst = str_arg(&args, "instance").unwrap_or("");
                    let res = match action {
                        "doctor_fix" => client.post_json::<Value>("/api/doctor/fix", None).await,
                        "set_currency" => {
                            let cur = str_arg(&args, "currency").unwrap_or("USD");
                            client
                                .put_json::<Value>(
                                    "/api/config",
                                    &json!({ "pricing": { "currency": cur } }),
                                )
                                .await
                        }
                        "profile_focus" => {
                            client
                                .post_json::<Value>(&format!("/api/instances/{inst}/focus"), None)
                                .await
                        }
                        "profile_launch" => {
                            client
                                .post_json::<Value>(
                                    &format!("/api/instances/{inst}/launch"),
                                    Some(&json!({})),
                                )
                                .await
                        }
                        "relaunch_cdp" => {
                            client
                                .post_json::<Value>(
                                    &format!("/api/instances/{inst}/launch"),
                                    Some(&json!({ "restartForCdp": true })),
                                )
                                .await
                        }
                        "profile_stop" => {
                            if matches!(inst, "main" | "ide" | "") {
                                return Ok(serde_json::to_value(ToolResult::error(
                                    "cannot stop protected instance main/ide",
                                ))
                                .unwrap());
                            }
                            client
                                .post_json::<Value>(
                                    &format!("/api/instances/{inst}/stop"),
                                    Some(&json!({})),
                                )
                                .await
                        }
                        "profile_heal" => {
                            if matches!(inst, "main" | "ide" | "") {
                                return Ok(serde_json::to_value(ToolResult::error(
                                    "cannot heal protected instance main/ide",
                                ))
                                .unwrap());
                            }
                            client
                                .post_json::<Value>(
                                    &format!("/api/instances/{inst}/heal"),
                                    Some(&json!({})),
                                )
                                .await
                        }
                        "profile_sync" => {
                            let restart =
                                args.get("restart").and_then(Value::as_bool).unwrap_or(false);
                            let body = if !inst.is_empty() && inst != "main" && inst != "ide" {
                                json!({ "profiles": [inst], "restart": restart })
                            } else {
                                json!({ "restart": restart })
                            };
                            client
                                .post_json::<Value>("/api/instances/sync", Some(&body))
                                .await
                        }
                        other => {
                            return Ok(serde_json::to_value(ToolResult::error(format!(
                                "unsupported app_action: {other}"
                            )))
                            .unwrap());
                        }
                    };
                    match res {
                        Ok(v) => ToolResult::json_text(&v),
                        Err(e) => ToolResult::error(e.to_string()),
                    }
                }
                other => {
                    return Err(McpError {
                        code: -32601,
                        message: format!("unknown tool: {other}"),
                    });
                }
            };
            Ok(serde_json::to_value(result).unwrap())
        })
    }
}

async fn wrap_hub_get(client: &HubClient, path: &str, key: &str) -> ToolResult {
    let hub_url = client.base_url();
    match client.get_json::<Value>(path).await {
        Ok(data) => ToolResult::json_text(&json!({
            "hubUrl": hub_url,
            "hubOnline": true,
            key: data,
        })),
        Err(e) => ToolResult::json_text(&json!({
            "hubUrl": hub_url,
            "hubOnline": false,
            "error": e.to_string(),
        })),
    }
}

fn str_arg<'a>(args: &'a Value, key: &str) -> Option<&'a str> {
    args.get(key).and_then(Value::as_str).filter(|s| !s.is_empty())
}

fn build_query(pairs: &[(&str, Option<&str>)]) -> String {
    let parts: Vec<String> = pairs
        .iter()
        .filter_map(|(k, v)| v.map(|val| format!("{k}={}", urlencoding(val))))
        .collect();
    if parts.is_empty() {
        String::new()
    } else {
        format!("?{}", parts.join("&"))
    }
}

fn urlencoding(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn mcpapp_lists_all_10_tools_and_resource() {
        let srv = McpAppServer::new(HubClient::new("http://127.0.0.1:3778", None).unwrap());
        let list = srv.tools_list();
        let tools = list["tools"].as_array().unwrap();
        assert_eq!(tools.len(), 10);
        let res = srv.resources_read(APP_RESOURCE_URI).unwrap().unwrap();
        assert!(!res["contents"][0]["text"].as_str().unwrap().is_empty());
    }
}
