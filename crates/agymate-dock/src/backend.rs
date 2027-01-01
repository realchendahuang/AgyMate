//! Pluggable worker backends: `DesktopBackend` (Gemini.app / Windows UIA), `CliBackend`
//! (`gemini-cli` / `claude` / `codex` with process-group cleanup & 10 MiB cap), and pure Rust
//! `ApiBackend` (Gemini REST API with `x-goog-api-key` header + error redaction).

use crate::engine::DockEngine;
use crate::helper::{find_in_path, probe_platform};
use crate::runner::{
    check_result_done, ensure_result_file_with_done, generate_task_id, write_task_record,
};
use crate::shell_mcp::{ShellMcpServer, kill_process_group, shell_mcp_tools_schema};
use crate::types::{
    BACKEND_API, BACKEND_CLAUDE, BACKEND_CODEX, BACKEND_DESKTOP, BACKEND_GEMINI_CLI,
    BACKEND_WINDOWS_UIA, DEFAULT_TIMEOUT_MIN, EXIT_APP_UNAVAILABLE, EXIT_BAD_ARGS,
    EXIT_HELPER_ERROR, EXIT_OK, EXIT_TIMEOUT, RunOptions, RunResult, TaskArtifacts, TaskRecord,
    canonical_path, normalize_backend, now_local_iso, now_unix_f64, round2, truncate_chars,
    MAX_CONV_TITLE_CHARS,
};
use agymate_core::paths::{expand_tilde, write_bytes_atomic};
use agymate_core::redact::redact_text;
use serde_json::{Value, json};
use std::fs;
use std::future::Future;
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::process::Stdio;
use std::time::{Duration, Instant};

pub const CLI_BACKEND_OUTPUT_CAP: usize = 10 * 1024 * 1024;
const MAX_API_TOOL_LOOP_TURNS: usize = 24;
const DEFAULT_GEMINI_API_BASE: &str = "https://generativelanguage.googleapis.com";
const DEFAULT_GEMINI_API_MODEL: &str = "gemini-2.5-pro";

pub type BackendFuture<'a> = Pin<Box<dyn Future<Output = RunResult> + Send + 'a>>;

/// Unified worker backend abstraction across Desktop, Headless CLI, and Pure REST API.
pub trait WorkerBackend: Send + Sync {
    fn name(&self) -> &str;
    fn kind(&self) -> &str;
    fn available(&self, engine: &DockEngine) -> (bool, String);
    fn run<'a>(&'a self, engine: &'a DockEngine, opts: RunOptions) -> BackendFuture<'a>;
}

/// Drops Gemini.app UI tier/display aliases (`Neon`, `Carbon`, `Helium`, `fast`, `balanced`, `heavy`)
/// before passing `-m` / `--model` to headless CLIs or REST APIs.
pub fn sanitize_headless_model(model: &str) -> String {
    let trimmed = model.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    match trimmed.to_ascii_lowercase().as_str() {
        "neon" | "carbon" | "helium" | "hydrogen" | "fast" | "balanced" | "heavy" | "auto"
        | "default" | "thinking" | "pro" | "flash" => String::new(),
        _ => trimmed.to_string(),
    }
}

/// Resolves a backend implementation by name (`gemini-app`, `windows-uia`, `gemini-cli`, `claude`, `codex`, `api`).
pub fn resolve_backend(raw: &str) -> Box<dyn WorkerBackend> {
    match normalize_backend(raw).as_str() {
        BACKEND_GEMINI_CLI => Box::new(CliBackend::new(BACKEND_GEMINI_CLI)),
        BACKEND_CLAUDE => Box::new(CliBackend::new(BACKEND_CLAUDE)),
        BACKEND_CODEX => Box::new(CliBackend::new(BACKEND_CODEX)),
        BACKEND_API => Box::new(ApiBackend::new()),
        BACKEND_WINDOWS_UIA => Box::new(DesktopBackend::new(BACKEND_WINDOWS_UIA)),
        _ => Box::new(DesktopBackend::new(BACKEND_DESKTOP)),
    }
}

/// Desktop Gemini.app (macOS AX / Windows UIA) worker backend.
pub struct DesktopBackend {
    name: String,
}

impl DesktopBackend {
    pub fn new(name: impl Into<String>) -> Self {
        Self {
            name: normalize_backend(&name.into()),
        }
    }
}

impl WorkerBackend for DesktopBackend {
    fn name(&self) -> &str {
        &self.name
    }

    fn kind(&self) -> &str {
        "desktop"
    }

    fn available(&self, engine: &DockEngine) -> (bool, String) {
        let info = probe_platform(engine.helper_override());
        if !info.supported {
            return (false, info.unsupported_msg);
        }
        if info.app_installed || cfg!(target_os = "windows") {
            (
                true,
                format!(
                    "desktop backend {} ready (running={})",
                    self.name, info.app_running
                ),
            )
        } else {
            (false, format!("{} not installed", info.app_path))
        }
    }

    fn run<'a>(&'a self, engine: &'a DockEngine, opts: RunOptions) -> BackendFuture<'a> {
        Box::pin(async move { crate::runner::run_desktop_task(engine, opts).await })
    }
}

/// Headless CLI worker backend (`gemini-cli`, `claude`, `codex`).
pub struct CliBackend {
    name: String,
}

impl CliBackend {
    pub fn new(name: impl Into<String>) -> Self {
        Self {
            name: normalize_backend(&name.into()),
        }
    }

    fn env_override_key(&self) -> &'static str {
        match self.name.as_str() {
            BACKEND_GEMINI_CLI => "AGYMATE_BACKEND_GEMINI_BIN",
            BACKEND_CLAUDE => "AGYMATE_BACKEND_CLAUDE_BIN",
            BACKEND_CODEX => "AGYMATE_BACKEND_CODEX_BIN",
            _ => "",
        }
    }

    fn default_binary(&self) -> &'static str {
        match self.name.as_str() {
            BACKEND_GEMINI_CLI => "gemini",
            BACKEND_CLAUDE => "claude",
            BACKEND_CODEX => "codex",
            _ => "",
        }
    }

    pub fn resolve_binary(&self) -> (Option<PathBuf>, String) {
        let env_key = self.env_override_key();
        if !env_key.is_empty()
            && let Ok(ov) = std::env::var(env_key) {
                let t = ov.trim();
                if !t.is_empty() {
                    let expanded = expand_tilde(t);
                    if t.contains('/') || t.contains('\\') {
                        if expanded.is_file() {
                            return (
                                Some(expanded.clone()),
                                format!("{env_key}: {}", expanded.display()),
                            );
                        }
                        return (None, format!("{env_key} does not exist: {}", expanded.display()));
                    }
                    if let Some(found) = find_in_path(t) {
                        return (Some(found.clone()), format!("{env_key}: {}", found.display()));
                    }
                    return (None, format!("{env_key} not found in PATH: {t}"));
                }
            }
        let bin = self.default_binary();
        if bin.is_empty() {
            return (None, format!("unsupported CLI backend: {}", self.name));
        }
        if let Some(found) = find_in_path(bin) {
            (Some(found.clone()), format!("found `{bin}` at {}", found.display()))
        } else {
            (None, format!("`{bin}` not found in PATH"))
        }
    }

    pub fn build_args(&self, prompt: &str, model: &str) -> Vec<String> {
        let clean_model = sanitize_headless_model(model);
        match self.name.as_str() {
            BACKEND_GEMINI_CLI => {
                let mut args = vec!["-p".to_string(), prompt.to_string(), "--yolo".to_string()];
                if !clean_model.is_empty() {
                    args.push("-m".to_string());
                    args.push(clean_model);
                }
                args
            }
            BACKEND_CLAUDE => {
                let mut args = vec![
                    "-p".to_string(),
                    prompt.to_string(),
                    "--dangerously-skip-permissions".to_string(),
                ];
                if !clean_model.is_empty() {
                    args.push("--model".to_string());
                    args.push(clean_model);
                }
                args
            }
            BACKEND_CODEX => {
                let mut args = vec![
                    "exec".to_string(),
                    prompt.to_string(),
                    "--full-auto".to_string(),
                ];
                if !clean_model.is_empty() {
                    args.push("-m".to_string());
                    args.push(clean_model);
                }
                args
            }
            _ => vec![prompt.to_string()],
        }
    }
}

impl WorkerBackend for CliBackend {
    fn name(&self) -> &str {
        &self.name
    }

    fn kind(&self) -> &str {
        "cli"
    }

    fn available(&self, _engine: &DockEngine) -> (bool, String) {
        let (bin, detail) = self.resolve_binary();
        (bin.is_some(), detail)
    }

    fn run<'a>(&'a self, engine: &'a DockEngine, opts: RunOptions) -> BackendFuture<'a> {
        Box::pin(async move {
            let (bin_opt, detail) = self.resolve_binary();
            let Some(bin_path) = bin_opt else {
                return RunResult {
                    exit_code: EXIT_APP_UNAVAILABLE,
                    status: "failed".into(),
                    app_state: "failed".into(),
                    error: format!("CLI backend {} unavailable: {detail}", self.name),
                    ..Default::default()
                };
            };

            let setup = match prepare_headless_task(engine, &self.name, &opts) {
                Ok(s) => s,
                Err(res) => return res,
            };

            let prompt = build_headless_prompt(
                &setup.project_dir,
                &setup.brief_dst,
                &setup.result_path,
                &setup.brief_text,
            );
            let mut rec = setup.record;
            rec.prompt = prompt.clone();
            let _ = write_task_record(&setup.state_file, &rec);

            let args = self.build_args(&prompt, &opts.model);
            let mut cmd = tokio::process::Command::new(&bin_path);
            cmd.args(&args)
                .current_dir(&setup.project_dir)
                .stdout(Stdio::piped())
                .stderr(Stdio::piped())
                .stdin(Stdio::null());

            #[cfg(unix)]
            unsafe {
                cmd.pre_exec(|| {
                    libc::setpgid(0, 0);
                    Ok(())
                });
            }

            let mut child = match cmd.spawn() {
                Ok(c) => c,
                Err(e) => {
                    return finalize_headless_task(
                        engine,
                        rec,
                        &setup.state_file,
                        &setup.artifacts,
                        setup.started,
                        EXIT_HELPER_ERROR,
                        "failed",
                        "failed",
                        String::new(),
                        format!("CLI {} spawn failed: {e}", self.name),
                    );
                }
            };

            let child_pid = child.id();
            let mut out_pipe = child.stdout.take();
            let mut err_pipe = child.stderr.take();

            let out_task = tokio::spawn(async move {
                let mut buf = Vec::new();
                if let Some(ref mut r) = out_pipe {
                    read_capped_bytes(r, &mut buf, CLI_BACKEND_OUTPUT_CAP).await;
                }
                buf
            });
            let err_task = tokio::spawn(async move {
                let mut buf = Vec::new();
                if let Some(ref mut r) = err_pipe {
                    read_capped_bytes(r, &mut buf, CLI_BACKEND_OUTPUT_CAP).await;
                }
                buf
            });

            let timeout_dur = Duration::from_secs_f64(setup.timeout_min * 60.0);
            let wait_res = tokio::time::timeout(timeout_dur, child.wait()).await;
            let (timed_out, exit_ok, raw_code) = match wait_res {
                Ok(Ok(st)) => (false, st.success(), st.code().unwrap_or(1)),
                Ok(Err(_)) => (false, false, EXIT_HELPER_ERROR),
                Err(_) => {
                    kill_process_group(child_pid);
                    let _ = child.kill().await;
                    let _ = child.wait().await;
                    (true, false, EXIT_TIMEOUT)
                }
            };

            let stdout = String::from_utf8_lossy(&out_task.await.unwrap_or_default()).into_owned();
            let stderr = String::from_utf8_lossy(&err_task.await.unwrap_or_default()).into_owned();

            if timed_out {
                return finalize_headless_task(
                    engine,
                    rec,
                    &setup.state_file,
                    &setup.artifacts,
                    setup.started,
                    EXIT_TIMEOUT,
                    "timeout",
                    "failed",
                    String::new(),
                    format!("CLI {} timed out after {:.1}m", self.name, setup.timeout_min),
                );
            }

            if !exit_ok && !check_result_done(&setup.result_path) {
                let err_detail = if !stderr.trim().is_empty() {
                    stderr.trim().to_string()
                } else {
                    format!("CLI {} exited with code {raw_code}", self.name)
                };
                return finalize_headless_task(
                    engine,
                    rec,
                    &setup.state_file,
                    &setup.artifacts,
                    setup.started,
                    raw_code,
                    "failed",
                    "failed",
                    String::new(),
                    redact_text(&err_detail),
                );
            }

            match ensure_result_file_with_done(&setup.result_path, &stdout) {
                Ok(text) => finalize_headless_task(
                    engine,
                    rec,
                    &setup.state_file,
                    &setup.artifacts,
                    setup.started,
                    EXIT_OK,
                    "done",
                    "done",
                    text,
                    String::new(),
                ),
                Err(e) => finalize_headless_task(
                    engine,
                    rec,
                    &setup.state_file,
                    &setup.artifacts,
                    setup.started,
                    EXIT_HELPER_ERROR,
                    "failed",
                    "failed",
                    String::new(),
                    e.to_string(),
                ),
            }
        })
    }
}

/// Pure Rust Gemini REST API worker backend with `x-goog-api-key` header and local tool loop.
pub struct ApiBackend {
    base_url_override: Option<String>,
    api_key_override: Option<String>,
    model_override: Option<String>,
}

impl Default for ApiBackend {
    fn default() -> Self {
        Self::new()
    }
}

impl ApiBackend {
    pub fn new() -> Self {
        Self {
            base_url_override: None,
            api_key_override: None,
            model_override: None,
        }
    }

    pub fn with_overrides(
        base_url: Option<String>,
        api_key: Option<String>,
        model: Option<String>,
    ) -> Self {
        Self {
            base_url_override: base_url,
            api_key_override: api_key,
            model_override: model,
        }
    }

    fn resolve_api_key(&self) -> String {
        if let Some(ref k) = self.api_key_override
            && !k.trim().is_empty() {
                return k.trim().to_string();
            }
        for key in ["AGYMATE_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"] {
            if let Ok(v) = std::env::var(key) {
                let t = v.trim();
                if !t.is_empty() {
                    return t.to_string();
                }
            }
        }
        String::new()
    }

    fn resolve_base_url(&self) -> String {
        if let Some(ref u) = self.base_url_override
            && !u.trim().is_empty() {
                return u.trim().trim_end_matches('/').to_string();
            }
        if let Ok(u) = std::env::var("AGYMATE_API_BASE_URL") {
            let t = u.trim();
            if !t.is_empty() {
                return t.trim_end_matches('/').to_string();
            }
        }
        DEFAULT_GEMINI_API_BASE.to_string()
    }

    fn resolve_model(&self, requested: &str) -> String {
        let clean = sanitize_headless_model(requested);
        if !clean.is_empty() {
            return clean;
        }
        if let Some(ref m) = self.model_override
            && !m.trim().is_empty() {
                return m.trim().to_string();
            }
        if let Ok(m) = std::env::var("AGYMATE_API_MODEL") {
            let t = m.trim();
            if !t.is_empty() {
                return t.to_string();
            }
        }
        DEFAULT_GEMINI_API_MODEL.to_string()
    }

    async fn run_gemini_loop(
        &self,
        base_url: &str,
        api_key: &str,
        model: &str,
        system_prompt: &str,
        user_prompt: &str,
        timeout: Duration,
    ) -> anyhow::Result<String> {
        let client = reqwest::Client::builder().timeout(timeout).build()?;
        let endpoint = format!(
            "{}/v1beta/models/{}:generateContent",
            base_url.trim_end_matches('/'),
            model
        );

        let mcp_srv = ShellMcpServer::new();
        let func_decls: Vec<Value> = shell_mcp_tools_schema()
            .into_iter()
            .map(|t| {
                json!({
                    "name": t["name"],
                    "description": t["description"],
                    "parameters": t["inputSchema"],
                })
            })
            .collect();

        let mut contents = vec![json!({
            "role": "user",
            "parts": [{ "text": user_prompt }]
        })];

        for turn in 0..MAX_API_TOOL_LOOP_TURNS {
            let req_body = json!({
                "system_instruction": { "parts": [{ "text": system_prompt }] },
                "contents": contents,
                "tools": [{ "functionDeclarations": func_decls }]
            });

            let mut req = client.post(&endpoint).json(&req_body);
            if !api_key.is_empty() {
                req = req.header("x-goog-api-key", api_key);
            }
            let resp = req
                .send()
                .await
                .map_err(|e| anyhow::anyhow!("{}", redact_text(&format!("HTTP request failed: {e}"))))?;

            let status = resp.status();
            let raw_text = resp.text().await.unwrap_or_default();
            if !status.is_success() {
                anyhow::bail!(
                    "Gemini REST API HTTP {} (turn {}): {}",
                    status.as_u16(),
                    turn + 1,
                    redact_text(&raw_text.chars().take(400).collect::<String>())
                );
            }

            let parsed: Value = serde_json::from_str(&raw_text).map_err(|e| {
                anyhow::anyhow!("invalid JSON response from Gemini REST API: {e}")
            })?;
            if let Some(err_msg) = parsed
                .get("error")
                .and_then(|e| e.get("message"))
                .and_then(Value::as_str)
            {
                anyhow::bail!("Gemini REST API error: {}", redact_text(err_msg));
            }

            let Some(model_content) = parsed
                .get("candidates")
                .and_then(Value::as_array)
                .and_then(|arr| arr.first())
                .and_then(|c| c.get("content"))
                .cloned()
            else {
                anyhow::bail!("Gemini REST API returned empty candidates");
            };

            let parts = model_content
                .get("parts")
                .and_then(Value::as_array)
                .cloned()
                .unwrap_or_default();

            let mut calls = Vec::new();
            let mut texts = Vec::new();
            for p in &parts {
                if let Some(fc) = p.get("functionCall")
                    && let Some(name) = fc.get("name").and_then(Value::as_str) {
                        let args = fc.get("args").cloned().unwrap_or_else(|| json!({}));
                        calls.push((name.to_string(), args));
                    }
                if let Some(t) = p.get("text").and_then(Value::as_str)
                    && !t.trim().is_empty() {
                        texts.push(t.to_string());
                    }
            }

            if calls.is_empty() {
                return Ok(texts.join("\n").trim().to_string());
            }

            contents.push(model_content);
            let mut resp_parts = Vec::with_capacity(calls.len());
            for (tool_name, tool_args) in calls {
                let (_, outcome, unknown) = mcp_srv.dispatch_tool(&tool_name, &tool_args).await;
                let resp_obj = if unknown {
                    json!({
                        "output": format!("ERROR: unknown tool {tool_name}"),
                        "is_error": true
                    })
                } else {
                    json!({
                        "output": outcome.text,
                        "is_error": outcome.is_error
                    })
                };
                resp_parts.push(json!({
                    "functionResponse": {
                        "name": tool_name,
                        "response": resp_obj
                    }
                }));
            }
            contents.push(json!({
                "role": "user",
                "parts": resp_parts
            }));
        }

        anyhow::bail!("exceeded max API tool call turns ({MAX_API_TOOL_LOOP_TURNS})")
    }
}

impl WorkerBackend for ApiBackend {
    fn name(&self) -> &str {
        BACKEND_API
    }

    fn kind(&self) -> &str {
        "api"
    }

    fn available(&self, _engine: &DockEngine) -> (bool, String) {
        let key = self.resolve_api_key();
        if key.is_empty() {
            (
                false,
                "missing AGYMATE_API_KEY / GEMINI_API_KEY / GOOGLE_API_KEY".into(),
            )
        } else {
            (true, format!("Gemini REST API ({})", self.resolve_base_url()))
        }
    }

    fn run<'a>(&'a self, engine: &'a DockEngine, opts: RunOptions) -> BackendFuture<'a> {
        Box::pin(async move {
            let api_key = self.resolve_api_key();
            if api_key.is_empty() {
                return RunResult {
                    exit_code: EXIT_APP_UNAVAILABLE,
                    status: "failed".into(),
                    app_state: "failed".into(),
                    error: "API backend unavailable: missing GEMINI_API_KEY".into(),
                    ..Default::default()
                };
            }

            let setup = match prepare_headless_task(engine, BACKEND_API, &opts) {
                Ok(s) => s,
                Err(res) => return res,
            };

            let model = self.resolve_model(&opts.model);
            let base_url = self.resolve_base_url();
            let prompt = build_headless_prompt(
                &setup.project_dir,
                &setup.brief_dst,
                &setup.result_path,
                &setup.brief_text,
            );
            let system_prompt =
                "You are an autonomous software engineering worker. Use the provided local host tools to inspect, edit, and verify code in the target workspace, then write the final report to the requested result.md ending with a standalone DONE line.";

            let timeout = Duration::from_secs_f64(setup.timeout_min * 60.0);
            match self
                .run_gemini_loop(&base_url, &api_key, &model, system_prompt, &prompt, timeout)
                .await
            {
                Ok(reply) => match ensure_result_file_with_done(&setup.result_path, &reply) {
                    Ok(text) => finalize_headless_task(
                        engine,
                        setup.record,
                        &setup.state_file,
                        &setup.artifacts,
                        setup.started,
                        EXIT_OK,
                        "done",
                        "done",
                        text,
                        String::new(),
                    ),
                    Err(e) => finalize_headless_task(
                        engine,
                        setup.record,
                        &setup.state_file,
                        &setup.artifacts,
                        setup.started,
                        EXIT_HELPER_ERROR,
                        "failed",
                        "failed",
                        String::new(),
                        redact_text(&e.to_string()),
                    ),
                },
                Err(e) => finalize_headless_task(
                    engine,
                    setup.record,
                    &setup.state_file,
                    &setup.artifacts,
                    setup.started,
                    EXIT_HELPER_ERROR,
                    "failed",
                    "failed",
                    String::new(),
                    redact_text(&e.to_string()),
                ),
            }
        })
    }
}

struct HeadlessTaskSetup {
    project_dir: PathBuf,
    brief_dst: PathBuf,
    brief_text: String,
    result_path: PathBuf,
    state_file: PathBuf,
    artifacts: TaskArtifacts,
    timeout_min: f64,
    started: Instant,
    record: TaskRecord,
}

#[allow(clippy::result_large_err)]
fn prepare_headless_task(
    engine: &DockEngine,
    backend_name: &str,
    opts: &RunOptions,
) -> Result<HeadlessTaskSetup, RunResult> {
    let project_dir = canonical_path(&opts.dir);
    if !project_dir.is_dir() {
        return Err(RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("project dir does not exist: {}", opts.dir),
            ..Default::default()
        });
    }

    let brief_text = if !opts.brief_text.trim().is_empty() {
        opts.brief_text.clone()
    } else if !opts.brief_path.trim().is_empty() {
        match fs::read_to_string(canonical_path(&opts.brief_path)) {
            Ok(s) => s,
            Err(e) => {
                return Err(RunResult {
                    exit_code: EXIT_BAD_ARGS,
                    status: "failed".into(),
                    app_state: "failed".into(),
                    error: format!("failed to read brief {}: {e}", opts.brief_path),
                    ..Default::default()
                });
            }
        }
    } else {
        return Err(RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: "missing brief_text or brief_path".into(),
            ..Default::default()
        });
    };

    let task_id = generate_task_id();
    let task_dir = project_dir.join(".gemini-task").join(&task_id);
    if let Err(e) = fs::create_dir_all(&task_dir) {
        return Err(RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("create task dir failed: {e}"),
            ..Default::default()
        });
    }
    let brief_dst = task_dir.join("brief.md");
    let result_path = task_dir.join("result.md");
    if let Err(e) = write_bytes_atomic(&brief_dst, brief_text.as_bytes(), 0o600) {
        return Err(RunResult {
            exit_code: EXIT_BAD_ARGS,
            status: "failed".into(),
            app_state: "failed".into(),
            error: format!("write brief copy failed: {e}"),
            ..Default::default()
        });
    }

    let timeout_min = if opts.timeout_min > 0.0 {
        opts.timeout_min
    } else {
        DEFAULT_TIMEOUT_MIN
    };
    let started_ts = now_unix_f64();
    let started_iso = now_local_iso();
    let pid = std::process::id() as i32;
    let state_file = engine.tasks_dir().join(format!("{task_id}-{pid}.json"));

    let record = TaskRecord {
        line: opts.line.trim().to_string(),
        app_tag: opts.app_tag.trim().to_string(),
        conv_title: truncate_chars(&opts.conv_title, MAX_CONV_TITLE_CHARS),
        task_id: task_id.clone(),
        batch_id: opts.batch_id.clone(),
        profile: opts.profile.clone(),
        mode: if opts.mode.trim().is_empty() {
            backend_name.to_string()
        } else {
            opts.mode.clone()
        },
        model: opts.model.clone(),
        pid,
        status: "running".into(),
        app_state: "working".into(),
        app_checked_at: started_iso.clone(),
        dir: project_dir.to_string_lossy().into_owned(),
        project_dir: project_dir.to_string_lossy().into_owned(),
        mount_dir: project_dir.to_string_lossy().into_owned(),
        brief_src: opts.brief_path.clone(),
        brief_copy: brief_dst.to_string_lossy().into_owned(),
        result_path: result_path.to_string_lossy().into_owned(),
        timeout_min,
        started_at: started_iso,
        started_ts,
        queued_at: started_ts,
        dispatched_at: started_ts,
        deadline_ts: started_ts + timeout_min * 60.0,
        dispatch_mode: backend_name.to_string(),
        folder_mode: "exact".into(),
        managed_by_hub: opts.managed_by_hub,
        state_file: state_file.to_string_lossy().into_owned(),
        ..Default::default()
    };
    let _ = write_task_record(&state_file, &record);

    let artifacts = TaskArtifacts {
        task_dir: task_dir.to_string_lossy().into_owned(),
        brief_path: brief_dst.to_string_lossy().into_owned(),
        result_path: result_path.to_string_lossy().into_owned(),
        steer_path: task_dir.join(".steer").to_string_lossy().into_owned(),
        downloaded_files: Vec::new(),
    };

    Ok(HeadlessTaskSetup {
        project_dir,
        brief_dst,
        brief_text,
        result_path,
        state_file,
        artifacts,
        timeout_min,
        started: Instant::now(),
        record,
    })
}

#[allow(clippy::too_many_arguments)]
fn finalize_headless_task(
    engine: &DockEngine,
    mut rec: TaskRecord,
    state_file: &Path,
    artifacts: &TaskArtifacts,
    started: Instant,
    exit_code: i32,
    status: &str,
    app_state: &str,
    result_text: String,
    error: String,
) -> RunResult {
    let elapsed = round2(started.elapsed().as_secs_f64());
    let done_iso = now_local_iso();
    rec.status = status.to_string();
    rec.app_state = app_state.to_string();
    rec.app_checked_at = done_iso.clone();
    rec.finished_at = done_iso;
    rec.elapsed_sec = Some(elapsed);
    rec.generate_seconds = elapsed;
    rec.exit_code = Some(exit_code);
    rec.error = error.clone();
    let _ = write_task_record(state_file, &rec);
    engine.record_task_perf(&rec);

    RunResult {
        exit_code,
        task_id: rec.task_id,
        conv_id: rec.conv_id,
        status: status.to_string(),
        app_state: app_state.to_string(),
        mount_dir: rec.mount_dir,
        result_path: rec.result_path,
        result_text,
        elapsed_sec: elapsed,
        error,
        state_file: state_file.to_string_lossy().into_owned(),
        downloaded_files: Vec::new(),
        artifacts: Some(artifacts.clone()),
        fallback_action: String::new(),
        fallback_reason: String::new(),
    }
}

fn build_headless_prompt(
    project_dir: &Path,
    brief_path: &Path,
    result_path: &Path,
    brief_text: &str,
) -> String {
    format!(
        "工作目录：{}\n任务书路径：{}\n结果输出路径：{}\n\n请严格在工作目录内按以下任务书完成全部改动与验证。\n完成后将最终结果报告写入 {}，并在最后一行单独写 DONE。\n\n=== 任务书内容 ===\n{}\n",
        project_dir.display(),
        brief_path.display(),
        result_path.display(),
        result_path.display(),
        brief_text.trim()
    )
}

async fn read_capped_bytes<R: tokio::io::AsyncRead + Unpin>(
    reader: &mut R,
    out: &mut Vec<u8>,
    cap: usize,
) {
    use tokio::io::AsyncReadExt;
    let mut chunk = [0u8; 8192];
    while let Ok(n) = reader.read(&mut chunk).await {
        if n == 0 {
            break;
        }
        let rem = cap.saturating_sub(out.len());
        if rem > 0 {
            out.extend_from_slice(&chunk[..n.min(rem)]);
        }
    }
}
