//! Loopback-only security middleware, constant-time hub token authentication,
//! CORS enforcement, and embedded static Web UI serving with token injection.

use crate::state::HubState;
use agymate_core::listen::is_valid_loopback_host_header;
use axum::body::Body;
use axum::extract::{ConnectInfo, State};
use axum::http::header::{
    ACCESS_CONTROL_ALLOW_HEADERS, ACCESS_CONTROL_ALLOW_METHODS, ACCESS_CONTROL_ALLOW_ORIGIN,
    AUTHORIZATION, CACHE_CONTROL, CONTENT_TYPE, HOST, ORIGIN, VARY,
};
use axum::http::{HeaderMap, HeaderValue, Method, Request, StatusCode, Uri};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use rust_embed::RustEmbed;
use serde_json::json;
use std::net::SocketAddr;
use std::sync::Arc;
use subtle::ConstantTimeEq;
use url::Url;

/// Embedded static Web UI fallback (`crates/agymate-hub/assets/web/`).
#[derive(RustEmbed)]
#[folder = "assets/web"]
pub struct EmbeddedWebAssets;

/// JSON error helper for security / fallback responses.
pub fn json_error(status: StatusCode, msg: &str) -> Response {
    let body = serde_json::to_string(&json!({ "ok": false, "error": msg }))
        .unwrap_or_else(|_| r#"{"ok":false,"error":"internal error"}"#.to_string());
    Response::builder()
        .status(status)
        .header(CONTENT_TYPE, "application/json; charset=utf-8")
        .body(Body::from(body))
        .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response())
}

/// Checks whether an HTTP `Origin` header is allowed to access the local Hub.
/// Allows missing, `"null"`, loopback `http://`, or desktop/webview schemes.
pub fn is_allowed_origin(origin: Option<&str>) -> bool {
    let Some(raw) = origin else {
        return true;
    };
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.eq_ignore_ascii_case("null") {
        return true;
    }

    let lower = trimmed.to_ascii_lowercase();
    for scheme in [
        "wails://",
        "app://",
        "tauri://",
        "vscode-webview://",
        "antigravity://",
        "file://",
    ] {
        if lower.starts_with(scheme) {
            return true;
        }
    }

    let Ok(parsed) = Url::parse(trimmed) else {
        return false;
    };
    if parsed.scheme() != "http" {
        return false;
    }
    match parsed.host() {
        Some(url::Host::Domain(d)) => d.eq_ignore_ascii_case("localhost"),
        Some(url::Host::Ipv4(v4)) => v4.is_loopback(),
        Some(url::Host::Ipv6(v6)) => v6.is_loopback(),
        None => false,
    }
}

/// Extracts a caller token from `X-AgyMate-Token` or `Authorization: Bearer <token>`.
pub fn extract_request_token(headers: &HeaderMap) -> Option<&str> {
    if let Some(val) = headers.get("x-agymate-token").and_then(|v| v.to_str().ok()) {
        let trimmed = val.trim();
        if !trimmed.is_empty() {
            return Some(trimmed);
        }
    }
    if let Some(auth) = headers.get(AUTHORIZATION).and_then(|v| v.to_str().ok()) {
        let trimmed = auth.trim();
        if let Some(rest) = trimmed
            .strip_prefix("Bearer ")
            .or_else(|| trimmed.strip_prefix("bearer "))
        {
            let tok = rest.trim();
            if !tok.is_empty() {
                return Some(tok);
            }
        }
    }
    None
}

/// Constant-time comparison against `expected`.
pub fn token_matches(provided: Option<&str>, expected: &str) -> bool {
    let Some(got) = provided else {
        return false;
    };
    if expected.is_empty() || got.len() != expected.len() {
        return false;
    }
    bool::from(got.as_bytes().ct_eq(expected.as_bytes()))
}

fn is_auth_exempt_api(method: &Method, path: &str) -> bool {
    (matches!(*method, Method::GET | Method::HEAD) && path == "/api/health")
        || (*method == Method::GET && path == "/api/events")
}

fn attach_cors_headers(headers: &mut HeaderMap, origin: Option<&str>) {
    if let Some(orig) = origin
        && !orig.trim().is_empty()
        && let Ok(val) = HeaderValue::from_str(orig.trim())
    {
        headers.insert(ACCESS_CONTROL_ALLOW_ORIGIN, val);
        headers.insert(VARY, HeaderValue::from_static("Origin"));
        headers.insert(
            ACCESS_CONTROL_ALLOW_METHODS,
            HeaderValue::from_static("GET, POST, PUT, DELETE, OPTIONS"),
        );
        headers.insert(
            ACCESS_CONTROL_ALLOW_HEADERS,
            HeaderValue::from_static("Content-Type, X-AgyMate-Token, Authorization"),
        );
    }
}

/// Enforces loopback-only `ConnectInfo`, valid loopback `Host`, allowed `Origin`,
/// `OPTIONS` preflight, constant-time token auth on `/api/*`, and CORS suppression on unauthorized requests.
pub async fn security_middleware(
    State(state): State<Arc<HubState>>,
    req: Request<Body>,
    next: Next,
) -> Response {
    // 1. Strict loopback peer IP check when ConnectInfo is present.
    let has_connect_info = if let Some(ConnectInfo(addr)) =
        req.extensions().get::<ConnectInfo<SocketAddr>>()
    {
        if !addr.ip().is_loopback() {
            return json_error(StatusCode::FORBIDDEN, "forbidden: loopback access only");
        }
        true
    } else {
        false
    };

    // 2. Strict Host header check (prevents DNS rebinding).
    let host_header = req
        .headers()
        .get(HOST)
        .and_then(|v| v.to_str().ok())
        .map(str::trim);
    match host_header {
        Some(h) => {
            if !is_valid_loopback_host_header(h, &state.listen_addr) {
                return json_error(StatusCode::FORBIDDEN, "forbidden: invalid Host header");
            }
        }
        None if has_connect_info => {
            return json_error(StatusCode::FORBIDDEN, "forbidden: missing Host header");
        }
        None => {}
    }

    // 3. Strict Origin header check.
    let origin_owned = req
        .headers()
        .get(ORIGIN)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);
    if !is_allowed_origin(origin_owned.as_deref()) {
        return json_error(StatusCode::FORBIDDEN, "forbidden: origin not allowed");
    }

    let method = req.method().clone();
    let path = req.uri().path().to_string();

    // 4. Handle CORS preflight OPTIONS without requiring auth token.
    if method == Method::OPTIONS {
        let mut resp = Response::builder()
            .status(StatusCode::NO_CONTENT)
            .body(Body::empty())
            .unwrap_or_else(|_| StatusCode::NO_CONTENT.into_response());
        attach_cors_headers(resp.headers_mut(), origin_owned.as_deref());
        return resp;
    }

    // 5. Default-deny authentication on /api/* (except GET/HEAD /api/health and GET /api/events).
    let is_api = path == "/api" || path.starts_with("/api/");
    if is_api && !is_auth_exempt_api(&method, &path) {
        let provided = extract_request_token(req.headers());
        if !token_matches(provided, &state.hub_token) {
            // Explicitly do NOT attach CORS headers on unauthorized /api/* requests.
            return json_error(
                StatusCode::UNAUTHORIZED,
                "unauthorized: missing or invalid hub token",
            );
        }
    }

    let mut resp = next.run(req).await;
    if !(is_api && resp.status() == StatusCode::UNAUTHORIZED) {
        attach_cors_headers(resp.headers_mut(), origin_owned.as_deref());
    }
    resp
}

/// Fallback handler: returns 404 JSON for unknown `/api/*` routes, otherwise serves embedded web assets.
pub async fn fallback_or_static(
    State(state): State<Arc<HubState>>,
    uri: Uri,
) -> Response {
    let path = uri.path();
    if path == "/api" || path.starts_with("/api/") {
        return json_error(StatusCode::NOT_FOUND, "unknown API route");
    }

    let rel = path.trim_start_matches('/');
    let rel = if rel.is_empty() { "index.html" } else { rel };

    // Prevent path traversal attempts even against embedded assets.
    if rel.contains("..") || rel.contains('\\') {
        return json_error(StatusCode::NOT_FOUND, "asset not found");
    }

    serve_embedded_asset(&state.hub_token, rel)
}

/// Serves the root `index.html` with injected `<meta name="agymate-token">`.
pub async fn serve_index(State(state): State<Arc<HubState>>) -> Response {
    serve_embedded_asset(&state.hub_token, "index.html")
}

fn serve_embedded_asset(token: &str, rel: &str) -> Response {
    let Some(file) = EmbeddedWebAssets::get(rel) else {
        return StatusCode::NOT_FOUND.into_response();
    };

    if rel == "index.html" {
        let html = String::from_utf8_lossy(&file.data);
        let injected = inject_meta_token(&html, token);
        return Response::builder()
            .status(StatusCode::OK)
            .header(CONTENT_TYPE, "text/html; charset=utf-8")
            .header(CACHE_CONTROL, "no-store")
            .body(Body::from(injected))
            .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response());
    }

    let mime = mime_guess::from_path(rel)
        .first_or_octet_stream()
        .to_string();
    let cache = if rel.starts_with("fonts/") {
        "public, max-age=86400"
    } else {
        "no-cache"
    };

    Response::builder()
        .status(StatusCode::OK)
        .header(CONTENT_TYPE, mime)
        .header(CACHE_CONTROL, cache)
        .body(Body::from(file.data.into_owned()))
        .unwrap_or_else(|_| StatusCode::INTERNAL_SERVER_ERROR.into_response())
}

fn inject_meta_token(html: &str, token: &str) -> String {
    let escaped = token
        .replace('&', "&amp;")
        .replace('"', "&quot;")
        .replace('<', "&lt;")
        .replace('>', "&gt;");
    let meta = format!(r#"  <meta name="agymate-token" content="{escaped}">"#);
    if let Some(pos) = html.find("</head>") {
        let mut out = String::with_capacity(html.len() + meta.len() + 2);
        out.push_str(&html[..pos]);
        out.push_str(&meta);
        out.push('\n');
        out.push_str(&html[pos..]);
        out
    } else {
        format!("{meta}\n{html}")
    }
}
