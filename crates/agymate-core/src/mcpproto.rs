//! Unified JSON-RPC 2.0 4 MiB bounded NDJSON MCP server protocol layer.
//! Shared by `agymate mcp` (agymate_hub), `agymate dock mcp`, and `agymate dock shell-mcp`.

use anyhow::Result;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::collections::HashMap;
use std::sync::Arc;
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::sync::Mutex;

pub const MAX_NDJSON_LINE_BYTES: usize = 4 * 1024 * 1024;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct McpRequest {
    #[serde(default)]
    pub jsonrpc: String,
    #[serde(default)]
    pub id: Option<Value>,
    pub method: String,
    #[serde(default)]
    pub params: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct McpError {
    pub code: i64,
    pub message: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct McpResponse {
    pub jsonrpc: String,
    pub id: Value,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub result: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<McpError>,
}

impl McpResponse {
    pub fn ok(id: Value, result: Value) -> Self {
        Self {
            jsonrpc: "2.0".to_string(),
            id,
            result: Some(result),
            error: None,
        }
    }

    pub fn err(id: Value, code: i64, message: impl Into<String>) -> Self {
        Self {
            jsonrpc: "2.0".to_string(),
            id,
            result: None,
            error: Some(McpError {
                code,
                message: message.into(),
            }),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ToolContent {
    #[serde(rename = "type")]
    pub kind: String,
    pub text: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ToolResult {
    pub content: Vec<ToolContent>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub structured_content: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub is_error: Option<bool>,
}

impl ToolResult {
    pub fn text(msg: impl Into<String>) -> Self {
        Self {
            content: vec![ToolContent {
                kind: "text".to_string(),
                text: msg.into(),
            }],
            structured_content: None,
            is_error: None,
        }
    }

    pub fn json_text(value: &Value) -> Self {
        Self {
            content: vec![ToolContent {
                kind: "text".to_string(),
                text: serde_json::to_string_pretty(value).unwrap_or_else(|_| "{}".into()),
            }],
            structured_content: Some(value.clone()),
            is_error: None,
        }
    }

    pub fn error(msg: impl Into<String>) -> Self {
        Self {
            content: vec![ToolContent {
                kind: "text".to_string(),
                text: msg.into(),
            }],
            structured_content: None,
            is_error: Some(true),
        }
    }
}

#[derive(Debug, Clone)]
pub struct ServerMeta {
    pub name: String,
    pub title: Option<String>,
    pub version: String,
    pub protocol_version: String,
    pub capabilities: Value,
}

pub type AsyncHandlerFuture =
    std::pin::Pin<Box<dyn std::future::Future<Output = Result<Value, McpError>> + Send>>;

pub trait McpHandler: Send + Sync + 'static {
    fn meta(&self) -> ServerMeta;
    fn tools_list(&self) -> Value;
    fn is_async_tool(&self, _name: &str) -> bool {
        false
    }
    fn call_tool(&self, name: String, args: Value) -> AsyncHandlerFuture;
    fn resources_list(&self) -> Option<Value> {
        None
    }
    fn resources_templates_list(&self) -> Option<Value> {
        None
    }
    fn resources_read(&self, _uri: &str) -> Option<Result<Value, McpError>> {
        None
    }
}

async fn write_response<W: AsyncWriteExt + Unpin>(
    writer: &Arc<Mutex<W>>,
    resp: &McpResponse,
) -> Result<()> {
    let mut line = serde_json::to_vec(resp)?;
    line.push(b'\n');
    let mut guard = writer.lock().await;
    guard.write_all(&line).await?;
    guard.flush().await?;
    Ok(())
}

/// Runs a bounded 4 MiB NDJSON MCP server over stdio with concurrent tool calls & cancellation.
pub async fn run_stdio_server<H: McpHandler>(handler: Arc<H>) -> Result<()> {
    let stdin = tokio::io::stdin();
    let stdout = tokio::io::stdout();
    run_stream_server(handler, stdin, stdout).await
}

pub async fn run_stream_server<H, R, W>(handler: Arc<H>, reader: R, writer: W) -> Result<()>
where
    H: McpHandler,
    R: tokio::io::AsyncRead + Unpin,
    W: AsyncWriteExt + Unpin + Send + 'static,
{
    let mut buf_reader = BufReader::new(reader);
    let writer = Arc::new(Mutex::new(writer));
    let inflight: Arc<Mutex<HashMap<String, tokio::task::AbortHandle>>> =
        Arc::new(Mutex::new(HashMap::new()));

    let mut raw = Vec::new();
    loop {
        raw.clear();
        let n = read_bounded_line(&mut buf_reader, &mut raw, MAX_NDJSON_LINE_BYTES).await?;
        if n == 0 {
            break;
        }
        if raw.len() > MAX_NDJSON_LINE_BYTES {
            let _ = write_response(
                &writer,
                &McpResponse::err(Value::Null, -32700, "request line exceeds 4 MiB limit"),
            )
            .await;
            continue;
        }
        let line = String::from_utf8_lossy(&raw).trim().to_string();
        if line.is_empty() {
            continue;
        }

        let req: McpRequest = match serde_json::from_str(&line) {
            Ok(r) => r,
            Err(e) => {
                if line.starts_with('{') {
                    let _ = write_response(
                        &writer,
                        &McpResponse::err(Value::Null, -32700, format!("parse error: {e}")),
                    )
                    .await;
                }
                continue;
            }
        };

        // Notifications (no id)
        if req.id.is_none() {
            if req.method == "notifications/cancelled"
                && let Some(req_id) = req.params.as_ref().and_then(|p| p.get("requestId"))
            {
                let key = req_id.to_string();
                if let Some(handle) = inflight.lock().await.remove(&key) {
                    handle.abort();
                }
            }
            continue;
        }

        let id = req.id.unwrap_or(Value::Null);
        match req.method.as_str() {
            "initialize" => {
                let meta = handler.meta();
                let requested_proto = req
                    .params
                    .as_ref()
                    .and_then(|p| p.get("protocolVersion"))
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .unwrap_or(&meta.protocol_version);
                let mut info = json!({
                    "name": meta.name,
                    "version": meta.version,
                });
                if let Some(title) = meta.title {
                    info["title"] = Value::String(title);
                }
                let _ = write_response(
                    &writer,
                    &McpResponse::ok(
                        id,
                        json!({
                            "protocolVersion": requested_proto,
                            "capabilities": meta.capabilities,
                            "serverInfo": info,
                        }),
                    ),
                )
                .await;
            }
            "ping" => {
                let _ = write_response(&writer, &McpResponse::ok(id, json!({}))).await;
            }
            "tools/list" => {
                let _ =
                    write_response(&writer, &McpResponse::ok(id, handler.tools_list())).await;
            }
            "resources/list" => {
                if let Some(res) = handler.resources_list() {
                    let _ = write_response(&writer, &McpResponse::ok(id, res)).await;
                } else {
                    let _ = write_response(
                        &writer,
                        &McpResponse::err(id, -32601, "method not found: resources/list"),
                    )
                    .await;
                }
            }
            "resources/templates/list" => {
                if let Some(res) = handler.resources_templates_list() {
                    let _ = write_response(&writer, &McpResponse::ok(id, res)).await;
                } else {
                    let _ = write_response(
                        &writer,
                        &McpResponse::ok(id, json!({ "resourceTemplates": [] })),
                    )
                    .await;
                }
            }
            "resources/read" => {
                let uri = req
                    .params
                    .as_ref()
                    .and_then(|p| p.get("uri"))
                    .and_then(Value::as_str)
                    .unwrap_or("");
                match handler.resources_read(uri) {
                    Some(Ok(v)) => {
                        let _ = write_response(&writer, &McpResponse::ok(id, v)).await;
                    }
                    Some(Err(e)) => {
                        let _ = write_response(&writer, &McpResponse::err(id, e.code, e.message))
                            .await;
                    }
                    None => {
                        let _ = write_response(
                            &writer,
                            &McpResponse::err(id, -32002, format!("resource not found: {uri}")),
                        )
                        .await;
                    }
                }
            }
            "tools/call" => {
                let Some(params) = req.params else {
                    let _ = write_response(
                        &writer,
                        &McpResponse::err(id, -32602, "missing tools/call params"),
                    )
                    .await;
                    continue;
                };
                let Some(name) = params.get("name").and_then(Value::as_str) else {
                    let _ = write_response(
                        &writer,
                        &McpResponse::err(id, -32602, "missing tool name"),
                    )
                    .await;
                    continue;
                };
                let args = params
                    .get("arguments")
                    .cloned()
                    .unwrap_or_else(|| json!({}));
                let name_owned = name.to_string();

                if handler.is_async_tool(&name_owned) {
                    let h = Arc::clone(&handler);
                    let w = Arc::clone(&writer);
                    let inf = Arc::clone(&inflight);
                    let key = id.to_string();
                    let id_clone = id.clone();
                    let join = tokio::spawn(async move {
                        let res = h.call_tool(name_owned, args).await;
                        inf.lock().await.remove(&key);
                        let resp = match res {
                            Ok(v) => McpResponse::ok(id_clone, v),
                            Err(e) => McpResponse::err(id_clone, e.code, e.message),
                        };
                        let _ = write_response(&w, &resp).await;
                    });
                    inflight.lock().await.insert(id.to_string(), join.abort_handle());
                } else {
                    let resp = match handler.call_tool(name_owned, args).await {
                        Ok(v) => McpResponse::ok(id, v),
                        Err(e) => McpResponse::err(id, e.code, e.message),
                    };
                    let _ = write_response(&writer, &resp).await;
                }
            }
            other => {
                let _ = write_response(
                    &writer,
                    &McpResponse::err(id, -32601, format!("method not found: {other}")),
                )
                .await;
            }
        }
    }

    Ok(())
}

async fn read_bounded_line<R: AsyncBufReadExt + Unpin>(
    reader: &mut R,
    out: &mut Vec<u8>,
    limit: usize,
) -> Result<usize> {
    let mut total = 0usize;
    loop {
        let available = reader.fill_buf().await?;
        if available.is_empty() {
            return Ok(total);
        }
        if let Some(nl) = available.iter().position(|&b| b == b'\n') {
            let take = nl + 1;
            if out.len() <= limit {
                out.extend_from_slice(&available[..take]);
            }
            reader.consume(take);
            total += take;
            return Ok(total);
        }
        let len = available.len();
        if out.len() <= limit {
            out.extend_from_slice(available);
        }
        reader.consume(len);
        total += len;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    struct Dummy;
    impl McpHandler for Dummy {
        fn meta(&self) -> ServerMeta {
            ServerMeta {
                name: "test".into(),
                title: None,
                version: "0.1.0".into(),
                protocol_version: "2024-11-05".into(),
                capabilities: json!({ "tools": {} }),
            }
        }
        fn tools_list(&self) -> Value {
            json!({ "tools": [{ "name": "echo" }] })
        }
        fn call_tool(&self, name: String, args: Value) -> AsyncHandlerFuture {
            Box::pin(async move {
                if name == "echo" {
                    Ok(serde_json::to_value(ToolResult::json_text(&args)).unwrap())
                } else {
                    Err(McpError {
                        code: -32601,
                        message: "unknown tool".into(),
                    })
                }
            })
        }
    }

    #[tokio::test]
    async fn handles_initialize_and_tool_call() {
        let input = b"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"echo\",\"arguments\":{\"ok\":true}}}\n";
        let (mut client_read, server_write) = tokio::io::duplex(8192);
        run_stream_server(Arc::new(Dummy), &input[..], server_write)
            .await
            .unwrap();
        let mut buf = String::new();
        tokio::io::AsyncReadExt::read_to_string(&mut client_read, &mut buf)
            .await
            .unwrap();
        assert!(buf.contains("\"serverInfo\""));
        assert!(buf.contains("\"structuredContent\""));
    }
}
