//! Antigravity native Sidecar manifest registration and Axum loopback reverse proxy
//! with `ANTIGRAVITY_SIDECAR_UI_TOKEN` validation, `/preload.js` serving, and automatic
//! `X-AgyMate-Token` injection + 401 token-reload retry.

use agymate_core::binary::{is_desktop_app_executable, resolve_cli_binary};
use agymate_core::config::Config;
use agymate_core::paths::{host_home_dir, read_hub_token, write_bytes_atomic};
use agymate_instances::{KIND_PROFILE, discover_all};
use anyhow::{Context, Result, anyhow, bail};
use axum::Router;
use axum::body::{Body, Bytes};
use axum::extract::{Request, State};
use axum::http::{HeaderName, HeaderValue, StatusCode, header};
use axum::response::{IntoResponse, Response};
use reqwest::Client;
use serde_json::{Value, json};
use std::fs;
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::sync::{Arc, RwLock};
use std::task::{Context as TaskContext, Poll};
use std::time::Duration;
use subtle::ConstantTimeEq;
use tokio::net::TcpListener;
use tokio::sync::mpsc;

/// Returns `<home_dir>/.gemini/config/sidecars/agymate/sidecar.json`.
pub fn sidecar_manifest_path(home_dir: &Path) -> PathBuf {
    home_dir
        .join(".gemini")
        .join("config")
        .join("sidecars")
        .join("agymate")
        .join("sidecar.json")
}

/// Checks whether a valid AgyMate Sidecar manifest is installed under `home_dir`.
pub fn check_sidecar_in(home_dir: &Path, expected_cli_bin: Option<&str>) -> (bool, String) {
    let path = sidecar_manifest_path(home_dir);
    let Ok(raw) = fs::read_to_string(&path) else {
        return (false, format!("not registered: {}", path.display()));
    };
    let Ok(doc) = serde_json::from_str::<Value>(&raw) else {
        return (false, format!("invalid JSON in {}", path.display()));
    };
    let command = doc.get("command").and_then(Value::as_str).unwrap_or("");
    let has_web_ui = doc
        .get("has_web_ui")
        .and_then(Value::as_bool)
        .unwrap_or(false);
    if !has_web_ui || command.is_empty() {
        return (false, "sidecar.json missing command or has_web_ui".to_string());
    }
    if is_desktop_app_executable(Path::new(command)) {
        return (
            false,
            format!("sidecar command points to desktop app instead of CLI: {command}"),
        );
    }
    if let Some(exp) = expected_cli_bin
        && !exp.trim().is_empty()
        && command != exp.trim()
    {
        return (false, format!("command={command} (expected {exp})"));
    }
    let has_aux_pane = doc
        .pointer("/ui_config/views/0/entrypoint")
        .and_then(Value::as_str)
        == Some("SIDECAR_UI_ENTRYPOINT_AUX_PANE");
    if !has_aux_pane {
        return (false, "ui_config.views missing AUX_PANE entrypoint".to_string());
    }
    (true, path.to_string_lossy().into_owned())
}

/// Installs `~/.gemini/config/sidecars/agymate/sidecar.json` in the host home directory.
pub fn install_sidecar(cli_bin: Option<&str>) -> Result<PathBuf> {
    install_sidecar_in(&host_home_dir(), cli_bin)
}

/// Installs `<home_dir>/.gemini/config/sidecars/agymate/sidecar.json` atomically.
pub fn install_sidecar_in(home_dir: &Path, cli_bin: Option<&str>) -> Result<PathBuf> {
    let resolved = resolve_cli_binary(cli_bin);
    if is_desktop_app_executable(&resolved) {
        bail!(
            "refusing to register desktop app executable as sidecar command: {}",
            resolved.display()
        );
    }
    let path = sidecar_manifest_path(home_dir);
    let manifest = json!({
        "command": resolved.to_string_lossy(),
        "args": ["sidecar-proxy"],
        "restart_policy": "always",
        "display_name": "AgyMate",
        "description": "AgyMate — Antigravity quota, token telemetry, context window, and isolated multi-account manager.",
        "has_web_ui": true,
        "agent_permissions": {
            "allows_user_interactions": false
        },
        "ui_config": {
            "display_name": "AgyMate",
            "views": [
                {
                    "path": "/?mode=sidecar",
                    "entrypoint": "SIDECAR_UI_ENTRYPOINT_AUX_PANE",
                    "title": "AgyMate"
                }
            ]
        }
    });
    let mut bytes = serde_json::to_vec_pretty(&manifest)?;
    bytes.push(b'\n');
    write_bytes_atomic(&path, &bytes, 0o644)?;
    Ok(path)
}

/// Installs the sidecar manifest in the host home and every discovered isolated profile home.
pub fn install_sidecar_for_profiles(cfg: &Config, cli_bin: Option<&str>) -> Result<Vec<PathBuf>> {
    let mut installed = vec![install_sidecar(cli_bin)?];
    for inst in discover_all(cfg) {
        if inst.kind != KIND_PROFILE || inst.profile_dir.trim().is_empty() {
            continue;
        }
        let prof_home = Path::new(&inst.profile_dir).join("home");
        if prof_home.is_dir()
            && let Ok(p) = install_sidecar_in(&prof_home, cli_bin)
        {
            installed.push(p);
        }
    }
    Ok(installed)
}

/// Removes `~/.gemini/config/sidecars/agymate` from the host home directory.
pub fn uninstall_sidecar() -> Result<bool> {
    uninstall_sidecar_in(&host_home_dir())
}

/// Removes `<home_dir>/.gemini/config/sidecars/agymate` if it exists.
pub fn uninstall_sidecar_in(home_dir: &Path) -> Result<bool> {
    let manifest = sidecar_manifest_path(home_dir);
    let Some(dir) = manifest.parent() else {
        return Ok(false);
    };
    if !dir.exists() {
        return Ok(false);
    }
    fs::remove_dir_all(dir).with_context(|| format!("remove sidecar dir {}", dir.display()))?;
    Ok(true)
}

/// Removes the AgyMate sidecar registration from host home and all discovered isolated profiles.
pub fn uninstall_sidecar_for_profiles(cfg: &Config) -> Result<Vec<PathBuf>> {
    let mut removed = Vec::new();
    let host = host_home_dir();
    if uninstall_sidecar_in(&host)?
        && let Some(d) = sidecar_manifest_path(&host).parent()
    {
        removed.push(d.to_path_buf());
    }
    for inst in discover_all(cfg) {
        if inst.kind != KIND_PROFILE || inst.profile_dir.trim().is_empty() {
            continue;
        }
        let prof_home = Path::new(&inst.profile_dir).join("home");
        if uninstall_sidecar_in(&prof_home).unwrap_or(false)
            && let Some(d) = sidecar_manifest_path(&prof_home).parent()
        {
            removed.push(d.to_path_buf());
        }
    }
    Ok(removed)
}

#[derive(Clone)]
struct ProxyState {
    hub_base: String,
    ui_token: String,
    hub_token: Arc<RwLock<Option<String>>>,
    preload_path: Option<PathBuf>,
    http: Client,
}

impl ProxyState {
    fn current_hub_token(&self) -> Option<String> {
        self.hub_token.read().ok().and_then(|g| g.clone())
    }

    fn reload_hub_token(&self) -> Option<String> {
        let fresh = read_hub_token();
        if let Ok(mut g) = self.hub_token.write() {
            *g = fresh.clone();
        }
        fresh
    }
}

fn find_preload_js() -> Option<PathBuf> {
    let mut candidates = Vec::new();
    if let Ok(home) = std::env::var("HOME")
        && !home.trim().is_empty()
    {
        let h = PathBuf::from(home.trim());
        candidates.push(
            h.join(".gemini")
                .join("antigravity")
                .join("lib")
                .join("node_modules")
                .join("sidecar_sdk")
                .join("preload.js"),
        );
        candidates.push(
            h.join(".gemini")
                .join("config")
                .join("node_modules")
                .join("sidecar_sdk")
                .join("preload.js"),
        );
    }
    let host = host_home_dir();
    candidates.push(
        host.join(".gemini")
            .join("antigravity")
            .join("lib")
            .join("node_modules")
            .join("sidecar_sdk")
            .join("preload.js"),
    );
    candidates.push(
        host.join(".gemini")
            .join("config")
            .join("node_modules")
            .join("sidecar_sdk")
            .join("preload.js"),
    );
    candidates.into_iter().find(|p| p.is_file())
}

/// Starts the Axum loopback sidecar proxy on `127.0.0.1:$ANTIGRAVITY_SIDECAR_WEB_PORT`,
/// validating `x-sidecar-token` / `?token=` against `ANTIGRAVITY_SIDECAR_UI_TOKEN`,
/// serving `/preload.js`, and proxying requests to the local AgyMate Hub with `X-AgyMate-Token`
/// and transparent 401 token-reload retry.
pub async fn run_sidecar_proxy(cfg: &Config) -> Result<()> {
    let port_raw = std::env::var("ANTIGRAVITY_SIDECAR_WEB_PORT")
        .map_err(|_| anyhow!("missing ANTIGRAVITY_SIDECAR_WEB_PORT environment variable"))?;
    let port: u16 = port_raw
        .trim()
        .parse()
        .with_context(|| format!("invalid ANTIGRAVITY_SIDECAR_WEB_PORT: {port_raw}"))?;
    if port == 0 {
        bail!("ANTIGRAVITY_SIDECAR_WEB_PORT must be non-zero");
    }
    let ui_token = std::env::var("ANTIGRAVITY_SIDECAR_UI_TOKEN").unwrap_or_default();

    let listen_addr = if cfg.listen_addr.trim().is_empty() {
        agymate_core::config::DEFAULT_LISTEN_ADDR
    } else {
        cfg.listen_addr.trim()
    };
    let hub_base = if listen_addr.starts_with("http://") || listen_addr.starts_with("https://") {
        listen_addr.trim_end_matches('/').to_string()
    } else {
        format!("http://{}", listen_addr.trim_end_matches('/'))
    };

    let http = Client::builder()
        .no_proxy()
        .connect_timeout(Duration::from_secs(2))
        .build()
        .context("build loopback sidecar proxy client")?;

    let state = ProxyState {
        hub_base,
        ui_token,
        hub_token: Arc::new(RwLock::new(read_hub_token())),
        preload_path: find_preload_js(),
        http,
    };

    let app = build_sidecar_router(state);
    let addr = SocketAddr::from(([127, 0, 0, 1], port));
    let listener = TcpListener::bind(addr)
        .await
        .with_context(|| format!("bind sidecar proxy on {addr}"))?;
    tracing::info!("sidecar proxy listening on http://{addr}");
    axum::serve(listener, app)
        .await
        .context("serve sidecar proxy")?;
    Ok(())
}

fn build_sidecar_router(state: ProxyState) -> Router {
    Router::new().fallback(proxy_handler).with_state(state)
}

fn extract_query_param(query: &str, key: &str) -> Option<String> {
    url::form_urlencoded::parse(query.as_bytes())
        .find(|(k, _)| k == key)
        .map(|(_, v)| v.into_owned())
}

fn verify_sidecar_token(expected: &str, provided: Option<&str>) -> bool {
    if expected.is_empty() {
        return true;
    }
    let Some(got) = provided else {
        return false;
    };
    if got.len() != expected.len() {
        return false;
    }
    bool::from(got.as_bytes().ct_eq(expected.as_bytes()))
}

fn rewrite_upstream_query(path: &str, raw_query: Option<&str>) -> String {
    let mut pairs: Vec<(String, String)> = raw_query
        .map(|q| {
            url::form_urlencoded::parse(q.as_bytes())
                .filter(|(k, _)| k != "token")
                .map(|(k, v)| (k.into_owned(), v.into_owned()))
                .collect()
        })
        .unwrap_or_default();

    if path == "/" && !pairs.iter().any(|(k, _)| k == "mode") {
        pairs.push(("mode".to_string(), "sidecar".to_string()));
    }
    if pairs.is_empty() {
        return String::new();
    }
    let mut ser = url::form_urlencoded::Serializer::new(String::new());
    for (k, v) in pairs {
        ser.append_pair(&k, &v);
    }
    format!("?{}", ser.finish())
}

async fn proxy_handler(State(state): State<ProxyState>, req: Request) -> Response {
    let path = req.uri().path().to_string();
    let raw_query = req.uri().query().map(ToString::to_string);

    // 1. Serve /preload.js directly from local sidecar_sdk.
    if path == "/preload.js" {
        let js_body = state
            .preload_path
            .as_ref()
            .and_then(|p| fs::read_to_string(p).ok())
            .unwrap_or_else(|| "// AgyMate sidecar preload stub\n".to_string());
        return (
            StatusCode::OK,
            [
                (header::CONTENT_TYPE, "application/javascript; charset=utf-8"),
                (header::CACHE_CONTROL, "no-store"),
            ],
            js_body,
        )
            .into_response();
    }

    // 2. Validate sidecar UI token from `x-sidecar-token` header or `?token=` query parameter.
    let header_tok = req
        .headers()
        .get("x-sidecar-token")
        .and_then(|v| v.to_str().ok())
        .map(ToString::to_string);
    let query_tok = raw_query
        .as_deref()
        .and_then(|q| extract_query_param(q, "token"));
    let provided = header_tok.as_deref().or(query_tok.as_deref());

    if !verify_sidecar_token(&state.ui_token, provided) {
        return (
            StatusCode::UNAUTHORIZED,
            [(header::CONTENT_TYPE, "application/json; charset=utf-8")],
            r#"{"ok":false,"error":"invalid sidecar token"}"#,
        )
            .into_response();
    }

    // 3. Forward request to local Hub with `X-AgyMate-Token` + 401 token-reload retry.
    let method = req.method().clone();
    let req_headers = req.headers().clone();
    let body_bytes = match axum::body::to_bytes(req.into_body(), 16 * 1024 * 1024).await {
        Ok(b) => b,
        Err(e) => {
            return (
                StatusCode::BAD_REQUEST,
                format!("failed to read request body: {e}"),
            )
                .into_response();
        }
    };

    let upstream_query = rewrite_upstream_query(&path, raw_query.as_deref());
    let upstream_url = format!("{}{}{}", state.hub_base, path, upstream_query);

    let mut last_resp: Option<reqwest::Response> = None;
    for attempt in 0..2 {
        let Ok(rmethod) = reqwest::Method::from_bytes(method.as_str().as_bytes()) else {
            return (StatusCode::METHOD_NOT_ALLOWED, "unsupported method").into_response();
        };
        let mut builder = state.http.request(rmethod, &upstream_url);

        let mut has_hub_token_header = false;
        for (k, v) in &req_headers {
            let name = k.as_str();
            if name.eq_ignore_ascii_case("host")
                || name.eq_ignore_ascii_case("origin")
                || name.eq_ignore_ascii_case("connection")
                || name.eq_ignore_ascii_case("x-sidecar-token")
                || name.eq_ignore_ascii_case("content-length")
            {
                continue;
            }
            if name.eq_ignore_ascii_case("x-agymate-token") {
                has_hub_token_header = true;
            }
            if let (Ok(rk), Ok(rv)) = (
                reqwest::header::HeaderName::from_bytes(name.as_bytes()),
                reqwest::header::HeaderValue::from_bytes(v.as_bytes()),
            ) {
                builder = builder.header(rk, rv);
            }
        }
        if !has_hub_token_header
            && let Some(tok) = state.current_hub_token()
        {
            builder = builder.header("X-AgyMate-Token", tok);
        }
        if !body_bytes.is_empty() {
            builder = builder.body(body_bytes.clone());
        }

        match builder.send().await {
            Ok(resp) => {
                if resp.status() == reqwest::StatusCode::UNAUTHORIZED && attempt == 0 {
                    state.reload_hub_token();
                    continue;
                }
                last_resp = Some(resp);
                break;
            }
            Err(err) => {
                return offline_response(&path, &state.hub_base, &err.to_string());
            }
        }
    }

    let Some(mut upstream) = last_resp else {
        return offline_response(&path, &state.hub_base, "upstream unavailable");
    };

    let status = StatusCode::from_u16(upstream.status().as_u16()).unwrap_or(StatusCode::BAD_GATEWAY);
    let is_sse = upstream
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .is_some_and(|ct| ct.to_ascii_lowercase().contains("text/event-stream"));

    let mut resp_builder = Response::builder().status(status);
    for (k, v) in upstream.headers() {
        let name = k.as_str();
        if name.eq_ignore_ascii_case("transfer-encoding")
            || name.eq_ignore_ascii_case("connection")
            || (is_sse && name.eq_ignore_ascii_case("content-length"))
        {
            continue;
        }
        if let (Ok(ak), Ok(av)) = (
            HeaderName::from_bytes(name.as_bytes()),
            HeaderValue::from_bytes(v.as_bytes()),
        ) {
            resp_builder = resp_builder.header(ak, av);
        }
    }

    if is_sse {
        let (tx, rx) = mpsc::channel::<Result<Bytes, std::io::Error>>(32);
        tokio::spawn(async move {
            while let Ok(Some(chunk)) = upstream.chunk().await {
                if tx.send(Ok(chunk)).await.is_err() {
                    break;
                }
            }
        });
        return resp_builder
            .body(Body::from_stream(ChannelByteStream(rx)))
            .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response());
    }

    let bytes = upstream.bytes().await.unwrap_or_default();
    resp_builder
        .body(Body::from(bytes))
        .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response())
}

struct ChannelByteStream(mpsc::Receiver<Result<Bytes, std::io::Error>>);

impl futures_util::Stream for ChannelByteStream {
    type Item = Result<Bytes, std::io::Error>;

    fn poll_next(
        mut self: Pin<&mut Self>,
        cx: &mut TaskContext<'_>,
    ) -> Poll<Option<Self::Item>> {
        self.0.poll_recv(cx)
    }
}

fn offline_response(path: &str, hub_base: &str, err: &str) -> Response {
    if path.starts_with("/api/") {
        return (
            StatusCode::SERVICE_UNAVAILABLE,
            [
                (header::CONTENT_TYPE, "application/json; charset=utf-8"),
                (header::CACHE_CONTROL, "no-store"),
            ],
            r#"{"ok":false,"error":"AgyMate Hub is offline"}"#,
        )
            .into_response();
    }
    let html = format!(
        "<!doctype html><html><body style=\"font-family:system-ui;padding:24px\"><h3>AgyMate Hub Offline</h3><p>Could not connect to {hub_base}: {err}</p></body></html>"
    );
    (
        StatusCode::SERVICE_UNAVAILABLE,
        [
            (header::CONTENT_TYPE, "text/html; charset=utf-8"),
            (header::CACHE_CONTROL, "no-store"),
        ],
        html,
    )
        .into_response()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn install_check_and_uninstall_sidecar_in_tempdir() {
        let tmp = tempfile::tempdir().unwrap();
        let path = install_sidecar_in(tmp.path(), Some("/usr/local/bin/agymate")).unwrap();
        assert!(path.is_file());
        let (ok, _) = check_sidecar_in(tmp.path(), Some("/usr/local/bin/agymate"));
        assert!(ok);

        assert!(uninstall_sidecar_in(tmp.path()).unwrap());
        assert!(!path.exists());
        let (ok_after, _) = check_sidecar_in(tmp.path(), None);
        assert!(!ok_after);
    }

    #[test]
    fn sidecar_token_verification_and_query_rewrite() {
        assert!(verify_sidecar_token("secret-token", Some("secret-token")));
        assert!(!verify_sidecar_token("secret-token", Some("wrong")));
        assert!(!verify_sidecar_token("secret-token", None));
        assert!(verify_sidecar_token("", None));

        assert_eq!(
            rewrite_upstream_query("/", Some("token=abc&foo=1")),
            "?foo=1&mode=sidecar"
        );
        assert_eq!(
            rewrite_upstream_query("/api/health", Some("token=abc")),
            ""
        );
    }
}
