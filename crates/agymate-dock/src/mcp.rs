//! `DockMcpServer`: JSON-RPC 2.0 MCP server implementing `agymate_core::mcpproto::McpHandler`
//! with ALL 17 tools (`dispatch`, `followup`, `status`, `pool_status`, `resolve_mount`, `batch`,
//! `watch`, `cancel`, `batches`, `chat`, `media`, `gc`, `swarm_run`, `swarm_status`, `swarm_merge`,
//! `guardian_approve`, `list`).

use crate::batch::{BatchRunner, parse_batch_spec};
use crate::engine::DockEngine;
use crate::guardian::approve_all;
use crate::swarm::{load_swarm_run, merge_swarm, run_swarm};
use crate::types::{
    ChatOptions, DEFAULT_TIMEOUT_MIN, GCOptions, MediaOptions, RunOptions, SwarmPlan,
};
use agymate_core::mcpproto::{AsyncHandlerFuture, McpError, McpHandler, ServerMeta, ToolResult};
use serde_json::{Value, json};
use std::path::Path;
use std::time::Duration;

pub const DOCK_MCP_SERVER_NAME: &str = "agymate-dock";

/// Canonical list of all 17 Dock MCP tool names.
pub const DOCK_MCP_TOOL_NAMES: &[&str] = &[
    "dispatch",
    "followup",
    "status",
    "pool_status",
    "resolve_mount",
    "batch",
    "watch",
    "cancel",
    "batches",
    "chat",
    "media",
    "gc",
    "swarm_run",
    "swarm_status",
    "swarm_merge",
    "guardian_approve",
    "list",
];

pub struct DockMcpServer {
    engine: DockEngine,
    batches: BatchRunner,
}

impl DockMcpServer {
    pub fn new(engine: DockEngine) -> Self {
        let batches = BatchRunner::new(engine.clone());
        Self { engine, batches }
    }

    pub fn engine(&self) -> &DockEngine {
        &self.engine
    }

    pub fn batches(&self) -> &BatchRunner {
        &self.batches
    }
}

impl McpHandler for DockMcpServer {
    fn meta(&self) -> ServerMeta {
        ServerMeta {
            name: DOCK_MCP_SERVER_NAME.to_string(),
            title: Some("AgyMate Dock MCP".to_string()),
            version: agymate_core::version::VERSION.to_string(),
            protocol_version: "2024-11-05".to_string(),
            capabilities: json!({ "tools": {} }),
        }
    }

    fn tools_list(&self) -> Value {
        json!({ "tools": dock_mcp_tools_schema() })
    }

    fn is_async_tool(&self, name: &str) -> bool {
        matches!(
            name,
            "dispatch" | "followup" | "chat" | "media" | "swarm_run" | "swarm_merge"
        )
    }

    fn call_tool(&self, name: String, args: Value) -> AsyncHandlerFuture {
        let engine = self.engine.clone();
        let batches = self.batches.clone();
        Box::pin(async move { dispatch_dock_tool(&engine, &batches, &name, &args).await })
    }
}

async fn dispatch_dock_tool(
    engine: &DockEngine,
    batches: &BatchRunner,
    name: &str,
    args: &Value,
) -> Result<Value, McpError> {
    match name {
        "dispatch" => {
            let dir = arg_str(args, "dir");
            let brief_text = arg_str(args, "brief_text");
            if dir.is_empty() || brief_text.is_empty() {
                return Ok(tool_err("dispatch requires `dir` and `brief_text`"));
            }
            let res = engine
                .run(RunOptions {
                    dir,
                    brief_text,
                    timeout_min: arg_f64(args, "timeout", DEFAULT_TIMEOUT_MIN),
                    conv_title: arg_str(args, "conv_title"),
                    quality_gate: arg_bool(args, "quality_gate"),
                    model: arg_str(args, "model"),
                    backend: arg_str(args, "backend"),
                    ..Default::default()
                })
                .await;
            if res.exit_code != 0 {
                return Ok(tool_err(format!(
                    "dispatch failed (exit {}): {}",
                    res.exit_code, res.error
                )));
            }
            Ok(tool_json(&json!({
                "task_id": res.task_id,
                "result_path": res.result_path,
                "conv_id": res.conv_id,
                "elapsed_sec": res.elapsed_sec,
                "result": res.result_text,
            })))
        }

        "followup" => {
            let conv_id = arg_str(args, "conv_id");
            let dir = arg_str(args, "dir");
            let text = arg_str(args, "text");
            if conv_id.is_empty() || dir.is_empty() || text.is_empty() {
                return Ok(tool_err("followup requires `conv_id`, `dir`, and `text`"));
            }
            let timeout = arg_f64(args, "timeout", DEFAULT_TIMEOUT_MIN);
            let res = engine.followup(&conv_id, &dir, &text, timeout).await;
            if res.exit_code != 0 {
                return Ok(tool_err(format!(
                    "followup failed (exit {}): {}",
                    res.exit_code, res.error
                )));
            }
            Ok(tool_json(&json!({
                "task_id": res.task_id,
                "result_path": res.result_path,
                "conv_id": res.conv_id,
                "elapsed_sec": res.elapsed_sec,
                "result": res.result_text,
            })))
        }

        "status" => {
            let show_all = arg_bool(args, "all");
            let mut snap = engine.snapshot(if show_all { 200 } else { 8 });
            if !show_all && snap.recent_tasks.len() > 8 {
                snap.recent_tasks.truncate(8);
            }
            Ok(tool_json(&json!({
                "active_user": snap.active_user_alias,
                "paused": snap.health.paused,
                "mode_status": snap.mode_status,
                "queued": snap.queued_tasks,
                "running": snap.running_tasks,
                "recent": snap.recent_tasks,
            })))
        }

        "pool_status" => {
            let snap = engine.snapshot(8);
            Ok(tool_json(&json!({
                "pool": snap.pool,
                "health": snap.health,
            })))
        }

        "resolve_mount" => {
            let dir = arg_str(args, "dir");
            if dir.is_empty() {
                return Ok(tool_err("resolve_mount requires `dir`"));
            }
            let (code, resp) = engine.resolve_mount(&dir).await;
            let val = serde_json::to_value(&resp).unwrap_or_else(|_| json!({}));
            if code != 0 || !resp.ok {
                return Ok(tool_err(
                    serde_json::to_string_pretty(&val).unwrap_or_else(|_| "{}".into()),
                ));
            }
            Ok(tool_json(&val))
        }

        "batch" => {
            let Some(raw_spec) = args.get("spec") else {
                return Ok(tool_err("batch requires `spec`"));
            };
            let bytes = match serde_json::to_vec(raw_spec) {
                Ok(b) => b,
                Err(e) => return Ok(tool_err(format!("invalid spec: {e}"))),
            };
            let mut spec = match parse_batch_spec(&bytes) {
                Ok(s) => s,
                Err(e) => return Ok(tool_err(format!("parse batch spec failed: {e}"))),
            };
            if let Some(mc) = args.get("max_concurrent").and_then(Value::as_u64)
                && mc > 0 {
                    spec.max_concurrent = mc as usize;
                }
            match batches.start_batch(spec).await {
                Ok(manifest) => Ok(tool_json(&serde_json::to_value(manifest).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(format!("batch start failed: {e}"))),
            }
        }

        "watch" => {
            let batch_id = arg_str(args, "batch_id");
            if batch_id.is_empty() {
                return Ok(tool_err("watch requires `batch_id`"));
            }
            let timeout = Duration::from_secs_f64(arg_f64(args, "timeout_min", 30.0) * 60.0);
            match batches.watch_batch(&batch_id, timeout).await {
                Ok(st) => Ok(tool_json(&serde_json::to_value(st).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(format!("watch failed: {e}"))),
            }
        }

        "cancel" => {
            let task_id = arg_str(args, "task_id");
            if task_id.is_empty() {
                return Ok(tool_err("cancel requires `task_id`"));
            }
            match engine.cancel_task(&task_id).await {
                Ok(stopped) => Ok(tool_json(&json!({
                    "ok": true,
                    "task_id": task_id,
                    "stopped": stopped,
                }))),
                Err(e) => Ok(tool_err(format!("cancel failed: {e}"))),
            }
        }

        "batches" => {
            let limit = args.get("limit").and_then(Value::as_u64).unwrap_or(20) as usize;
            let list = batches.list_batches(limit);
            Ok(tool_json(&serde_json::to_value(list).unwrap_or(json!([]))))
        }

        "chat" => {
            let res = engine
                .chat(ChatOptions {
                    dir: arg_str(args, "dir"),
                    prompt: arg_str(args, "prompt"),
                    model: arg_str(args, "model"),
                    tool: arg_str(args, "tool"),
                    attachments: arg_strings(args, "attachments"),
                    timeout_min: arg_f64(args, "timeout_min", DEFAULT_TIMEOUT_MIN),
                    ephemeral: arg_bool(args, "ephemeral"),
                })
                .await;
            let val = serde_json::to_value(&res).unwrap_or(json!({}));
            if res.exit_code != 0 {
                Ok(tool_err(serde_json::to_string_pretty(&val).unwrap_or_default()))
            } else {
                Ok(tool_json(&val))
            }
        }

        "media" => {
            let res = engine
                .media(MediaOptions {
                    kind: arg_str(args, "kind"),
                    prompt: arg_str(args, "prompt"),
                    out_dir: arg_str(args, "out_dir"),
                    dir: arg_str(args, "dir"),
                    model: arg_str(args, "model"),
                    tool: arg_str(args, "tool"),
                    timeout_min: arg_f64(args, "timeout_min", DEFAULT_TIMEOUT_MIN),
                    ephemeral: arg_bool(args, "ephemeral"),
                })
                .await;
            let val = serde_json::to_value(&res).unwrap_or(json!({}));
            if res.exit_code != 0 {
                Ok(tool_err(serde_json::to_string_pretty(&val).unwrap_or_default()))
            } else {
                Ok(tool_json(&val))
            }
        }

        "gc" => {
            let opts = GCOptions {
                max_age_hours: args.get("max_age_hours").and_then(Value::as_u64).unwrap_or(72),
                keep: args.get("keep").and_then(Value::as_u64).unwrap_or(50) as usize,
                sidebar: arg_bool(args, "sidebar"),
                dry_run: arg_bool(args, "dry_run"),
            };
            match engine.gc(opts).await {
                Ok(res) => Ok(tool_json(&serde_json::to_value(res).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        "swarm_run" => {
            let Some(plan_val) = args.get("plan") else {
                return Ok(tool_err("swarm_run requires `plan`"));
            };
            let plan: SwarmPlan = match serde_json::from_value(plan_val.clone()) {
                Ok(p) => p,
                Err(e) => return Ok(tool_err(format!("invalid swarm plan: {e}"))),
            };
            let run_id = arg_str(args, "run_id");
            let run_id_opt = if run_id.is_empty() {
                None
            } else {
                Some(run_id.as_str())
            };
            match run_swarm(
                engine,
                plan,
                run_id_opt,
                arg_bool(args, "resume"),
                arg_bool(args, "dry_run"),
            )
            .await
            {
                Ok(st) => Ok(tool_json(&serde_json::to_value(st).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        "swarm_status" => {
            let project_root = arg_str(args, "project_root");
            let run_id = arg_str(args, "run_id");
            if project_root.is_empty() || run_id.is_empty() {
                return Ok(tool_err("swarm_status requires `project_root` and `run_id`"));
            }
            match load_swarm_run(Path::new(&project_root), &run_id) {
                Ok(st) => Ok(tool_json(&serde_json::to_value(st).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        "swarm_merge" => {
            let project_root = arg_str(args, "project_root");
            let run_id = arg_str(args, "run_id");
            if project_root.is_empty() || run_id.is_empty() {
                return Ok(tool_err("swarm_merge requires `project_root` and `run_id`"));
            }
            let st = match load_swarm_run(Path::new(&project_root), &run_id) {
                Ok(s) => s,
                Err(e) => return Ok(tool_err(e.to_string())),
            };
            let verify = arg_str(args, "verify_cmd");
            let verify_opt = if verify.is_empty() {
                None
            } else {
                Some(verify.as_str())
            };
            match merge_swarm(&st, arg_bool(args, "dry_run"), verify_opt, arg_bool(args, "cleanup"))
            {
                Ok(merged) => Ok(tool_json(&serde_json::to_value(merged).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        "guardian_approve" => {
            let scope = arg_str(args, "scope");
            let dry_run = arg_bool(args, "dry_run");
            match approve_all(engine, &scope, None, dry_run).await {
                Ok(resp) => Ok(tool_json(&serde_json::to_value(resp).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        "list" => {
            let command = arg_str(args, "command");
            let subcmd = match command.as_str() {
                "tools" => "list-tools",
                "models" => "list-models",
                "notebooks" => "list-notebooks",
                "gems" => "list-gems",
                "library" => "list-library",
                "scheduled" => "list-scheduled",
                _ => {
                    return Ok(tool_err(
                        "list.command must be one of: tools, models, notebooks, gems, library, scheduled",
                    ));
                }
            };
            match engine.list_helper(subcmd).await {
                Ok(resp) => Ok(tool_json(&serde_json::to_value(resp).unwrap_or(json!({})))),
                Err(e) => Ok(tool_err(e.to_string())),
            }
        }

        unknown => Err(McpError {
            code: -32601,
            message: format!("Unknown tool: {unknown}"),
        }),
    }
}

/// Returns the JSON schema definitions for all 17 Dock MCP tools.
pub fn dock_mcp_tools_schema() -> Vec<Value> {
    vec![
        json!({
            "name": "dispatch",
            "description": "向本机 Gemini.app 任务模式后台派发新任务并等待 result.md 末行 DONE 完成。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "dir": { "type": "string" },
                    "brief_text": { "type": "string" },
                    "timeout": { "type": "number", "default": 15 },
                    "conv_title": { "type": "string" },
                    "quality_gate": { "type": "boolean", "default": false },
                    "model": { "type": "string" },
                    "backend": { "type": "string" }
                },
                "required": ["dir", "brief_text"]
            }
        }),
        json!({
            "name": "followup",
            "description": "在已有会话（conv_id）中继续追问并等待 result.md 完成。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "conv_id": { "type": "string" },
                    "dir": { "type": "string" },
                    "text": { "type": "string" },
                    "timeout": { "type": "number", "default": 15 }
                },
                "required": ["conv_id", "dir", "text"]
            }
        }),
        json!({
            "name": "status",
            "description": "查看 AgyMate Dock 当前排队、在跑与最近任务状态汇总。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "all": { "type": "boolean", "default": false }
                }
            }
        }),
        json!({
            "name": "pool_status",
            "description": "查看复用会话池槽位状态与健康度。",
            "inputSchema": { "type": "object", "properties": {} }
        }),
        json!({
            "name": "resolve_mount",
            "description": "只读解析目标目录在 Gemini.app 中匹配到的最深已连接父目录。",
            "inputSchema": {
                "type": "object",
                "properties": { "dir": { "type": "string" } },
                "required": ["dir"]
            }
        }),
        json!({
            "name": "batch",
            "description": "原生并发派发一批任务（并发上限 15，受 15 槽位溢出策略控制）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "spec": { "type": "object" },
                    "max_concurrent": { "type": "number" }
                },
                "required": ["spec"]
            }
        }),
        json!({
            "name": "watch",
            "description": "等待一个 batch 完成并返回最终状态。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "batch_id": { "type": "string" },
                    "timeout_min": { "type": "number", "default": 30 }
                },
                "required": ["batch_id"]
            }
        }),
        json!({
            "name": "cancel",
            "description": "取消一个原生 Dock 任务。",
            "inputSchema": {
                "type": "object",
                "properties": { "task_id": { "type": "string" } },
                "required": ["task_id"]
            }
        }),
        json!({
            "name": "batches",
            "description": "列出最近的原生 batch 状态。",
            "inputSchema": {
                "type": "object",
                "properties": { "limit": { "type": "number", "default": 20 } }
            }
        }),
        json!({
            "name": "chat",
            "description": "轻量 Gemini.app 对话并读回助手回复。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "prompt": { "type": "string" },
                    "dir": { "type": "string" },
                    "model": { "type": "string" },
                    "tool": { "type": "string" },
                    "attachments": { "type": "array", "items": { "type": "string" } },
                    "timeout_min": { "type": "number", "default": 15 },
                    "ephemeral": { "type": "boolean", "default": false }
                },
                "required": ["prompt"]
            }
        }),
        json!({
            "name": "media",
            "description": "在 Gemini.app 生成媒体（图片/视频/音频等）并导出。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "kind": { "type": "string" },
                    "prompt": { "type": "string" },
                    "out_dir": { "type": "string" },
                    "dir": { "type": "string" },
                    "model": { "type": "string" },
                    "tool": { "type": "string" },
                    "timeout_min": { "type": "number", "default": 15 },
                    "ephemeral": { "type": "boolean", "default": false }
                },
                "required": ["prompt"]
            }
        }),
        json!({
            "name": "gc",
            "description": "清理过期的任务/批次状态文件，并可选清理托管侧栏会话。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "max_age_hours": { "type": "number", "default": 72 },
                    "keep": { "type": "number", "default": 50 },
                    "sidebar": { "type": "boolean", "default": false },
                    "dry_run": { "type": "boolean", "default": false }
                }
            }
        }),
        json!({
            "name": "swarm_run",
            "description": "按 Ready-Queue DAG 并发执行 Swarm 计划（支持 worktree 隔离与溢出分流）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "plan": { "type": "object" },
                    "run_id": { "type": "string" },
                    "resume": { "type": "boolean", "default": false },
                    "dry_run": { "type": "boolean", "default": false }
                },
                "required": ["plan"]
            }
        }),
        json!({
            "name": "swarm_status",
            "description": "查询指定 Swarm 运行状态。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "project_root": { "type": "string" },
                    "run_id": { "type": "string" }
                },
                "required": ["project_root", "run_id"]
            }
        }),
        json!({
            "name": "swarm_merge",
            "description": "原子 squash 合并 Swarm 完成的 worktree 分支并可选执行验证命令（失败自动回滚）。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "project_root": { "type": "string" },
                    "run_id": { "type": "string" },
                    "verify_cmd": { "type": "string" },
                    "dry_run": { "type": "boolean", "default": false },
                    "cleanup": { "type": "boolean", "default": false }
                },
                "required": ["project_root", "run_id"]
            }
        }),
        json!({
            "name": "guardian_approve",
            "description": "按 fail-closed 审批策略清扫 Gemini.app 待确认卡片。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "scope": { "type": "string", "enum": ["all", "managed", "pause"] },
                    "dry_run": { "type": "boolean", "default": false }
                }
            }
        }),
        json!({
            "name": "list",
            "description": "列出 Gemini.app 工具/模型/Notebook/Gems/素材库/定时任务。",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "command": {
                        "type": "string",
                        "enum": ["tools", "models", "notebooks", "gems", "library", "scheduled"]
                    }
                },
                "required": ["command"]
            }
        }),
    ]
}

fn tool_json(val: &Value) -> Value {
    serde_json::to_value(ToolResult::json_text(val)).unwrap_or_else(|_| json!({}))
}

fn tool_err(msg: impl Into<String>) -> Value {
    serde_json::to_value(ToolResult::error(msg)).unwrap_or_else(|_| json!({}))
}

fn arg_str(args: &Value, key: &str) -> String {
    args.get(key)
        .and_then(Value::as_str)
        .map(str::trim)
        .unwrap_or("")
        .to_string()
}

fn arg_f64(args: &Value, key: &str, def: f64) -> f64 {
    args.get(key)
        .and_then(Value::as_f64)
        .filter(|v| *v > 0.0)
        .unwrap_or(def)
}

fn arg_bool(args: &Value, key: &str) -> bool {
    args.get(key).and_then(Value::as_bool).unwrap_or(false)
}

fn arg_strings(args: &Value, key: &str) -> Vec<String> {
    match args.get(key) {
        Some(Value::Array(arr)) => arr
            .iter()
            .filter_map(Value::as_str)
            .map(ToString::to_string)
            .collect(),
        Some(Value::String(s)) if !s.trim().is_empty() => vec![s.trim().to_string()],
        _ => Vec::new(),
    }
}
