//! `agymate-hub`: Local loopback HTTP/SSE telemetry Hub server and embedded static Web UI.
#![recursion_limit = "256"]

pub mod handlers_core;
pub mod handlers_dock;
pub mod handlers_instances;
pub mod handlers_ops;
pub mod handlers_telemetry;
pub mod hud_builder;
pub mod overview;
pub mod security;
pub mod server;
pub mod state;

pub use overview::{AccountOverview, OverviewDockSummary, OverviewSnapshot, collect_overview};
pub use security::EmbeddedWebAssets;
pub use server::{build_router, serve};
pub use state::{HubState, MAX_SSE_SUBSCRIBERS, SseGuard, UpdaterJobState};

#[cfg(test)]
mod tests {
    use super::*;
    use agymate_core::Config;
    use axum::body::Body;
    use axum::extract::ConnectInfo;
    use axum::http::header::{ACCESS_CONTROL_ALLOW_ORIGIN, CACHE_CONTROL, CONTENT_TYPE, HOST, ORIGIN};
    use axum::http::{Method, Request, StatusCode};
    use futures_util::StreamExt;
    use serde_json::{Value, json};
    use std::net::SocketAddr;
    use tower::ServiceExt;

    const TEST_TOKEN: &str = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    fn test_state() -> std::sync::Arc<HubState> {
        let tmp = std::env::temp_dir().join(format!("agymate-hub-test-{}", uuid::Uuid::new_v4()));
        let mut cfg = Config {
            listen_addr: "127.0.0.1:3778".to_string(),
            ..Default::default()
        };
        cfg.paths.profiles_dir = tmp.join("profiles").to_string_lossy().into_owned();
        cfg.dock.state_dir = tmp.join("dock").to_string_lossy().into_owned();
        HubState::for_test(cfg, TEST_TOKEN)
    }

    fn loopback_req(method: Method, uri: &str) -> axum::http::request::Builder {
        Request::builder()
            .method(method)
            .uri(uri)
            .header(HOST, "127.0.0.1:3778")
            .extension(ConnectInfo(SocketAddr::from(([127, 0, 0, 1], 54321))))
    }

    async fn read_json(resp: axum::response::Response) -> Value {
        let bytes = axum::body::to_bytes(resp.into_body(), 2 * 1024 * 1024)
            .await
            .unwrap();
        serde_json::from_slice(&bytes).unwrap()
    }

    #[tokio::test]
    async fn health_is_unauthenticated_and_non_loopback_rejected() {
        let app = build_router(test_state());

        let resp = app
            .clone()
            .oneshot(loopback_req(Method::GET, "/api/health").body(Body::empty()).unwrap())
            .await
            .unwrap();
        assert_eq!(resp.status(), StatusCode::OK);
        let body = read_json(resp).await;
        assert_eq!(body["ok"], true);
        assert_eq!(body["runtime"], "rust+nsh");

        // Non-loopback ConnectInfo -> 403
        let remote_req = Request::builder()
            .method(Method::GET)
            .uri("/api/health")
            .header(HOST, "127.0.0.1:3778")
            .extension(ConnectInfo(SocketAddr::from(([192, 168, 1, 9], 1234))))
            .body(Body::empty())
            .unwrap();
        let resp_remote = app.clone().oneshot(remote_req).await.unwrap();
        assert_eq!(resp_remote.status(), StatusCode::FORBIDDEN);

        // Invalid Host header -> 403
        let bad_host = Request::builder()
            .method(Method::GET)
            .uri("/api/health")
            .header(HOST, "evil.example.com")
            .extension(ConnectInfo(SocketAddr::from(([127, 0, 0, 1], 1234))))
            .body(Body::empty())
            .unwrap();
        let resp_host = app.clone().oneshot(bad_host).await.unwrap();
        assert_eq!(resp_host.status(), StatusCode::FORBIDDEN);

        // Disallowed Origin -> 403
        let bad_origin = loopback_req(Method::GET, "/api/health")
            .header(ORIGIN, "https://evil.example.com")
            .body(Body::empty())
            .unwrap();
        let resp_orig = app.oneshot(bad_origin).await.unwrap();
        assert_eq!(resp_orig.status(), StatusCode::FORBIDDEN);
    }

    #[tokio::test]
    async fn overview_auth_and_cors_suppression_on_unauthorized() {
        let app = build_router(test_state());

        // 1. Without token + loopback Origin -> 401 and NO Access-Control-Allow-Origin
        let unauth_req = loopback_req(Method::GET, "/api/overview")
            .header(ORIGIN, "http://127.0.0.1:3778")
            .body(Body::empty())
            .unwrap();
        let unauth_resp = app.clone().oneshot(unauth_req).await.unwrap();
        assert_eq!(unauth_resp.status(), StatusCode::UNAUTHORIZED);
        assert!(
            unauth_resp.headers().get(ACCESS_CONTROL_ALLOW_ORIGIN).is_none(),
            "CORS header must be suppressed on unauthorized /api/* GET"
        );

        // 2. With valid X-AgyMate-Token -> 200 and CORS header present
        let auth_req = loopback_req(Method::GET, "/api/overview")
            .header(ORIGIN, "http://127.0.0.1:3778")
            .header("X-AgyMate-Token", TEST_TOKEN)
            .body(Body::empty())
            .unwrap();
        let auth_resp = app.clone().oneshot(auth_req).await.unwrap();
        assert_eq!(auth_resp.status(), StatusCode::OK);
        assert_eq!(
            auth_resp
                .headers()
                .get(ACCESS_CONTROL_ALLOW_ORIGIN)
                .unwrap()
                .to_str()
                .unwrap(),
            "http://127.0.0.1:3778"
        );
        let body = read_json(auth_resp).await;
        assert!(body.get("instances").is_some());
        assert!(body.get("dock").is_some());

        // 3. Bearer token also accepted
        let bearer_req = loopback_req(Method::GET, "/api/config?masked=1")
            .header("Authorization", format!("Bearer {TEST_TOKEN}"))
            .body(Body::empty())
            .unwrap();
        let bearer_resp = app.oneshot(bearer_req).await.unwrap();
        assert_eq!(bearer_resp.status(), StatusCode::OK);
    }

    #[tokio::test]
    async fn config_put_and_get_and_dock_mode() {
        let app = build_router(test_state());

        let put_req = loopback_req(Method::PUT, "/api/config")
            .header("X-AgyMate-Token", TEST_TOKEN)
            .header(CONTENT_TYPE, "application/json")
            .body(Body::from(
                json!({
                    "language": "zh",
                    "pricing": { "currency": "CNY" }
                })
                .to_string(),
            ))
            .unwrap();
        let put_resp = app.clone().oneshot(put_req).await.unwrap();
        assert_eq!(put_resp.status(), StatusCode::OK);
        let updated = read_json(put_resp).await;
        assert_eq!(updated["language"], "zh");
        assert_eq!(updated["pricing"]["currency"], "CNY");

        let get_req = loopback_req(Method::GET, "/api/config?masked=1")
            .header("X-AgyMate-Token", TEST_TOKEN)
            .body(Body::empty())
            .unwrap();
        let get_resp = app.clone().oneshot(get_req).await.unwrap();
        assert_eq!(get_resp.status(), StatusCode::OK);
        let fetched = read_json(get_resp).await;
        assert_eq!(fetched["language"], "zh");
        assert_eq!(fetched["pricing"]["currency"], "CNY");

        // Switch dock offloadMode to "off"
        let mode_req = loopback_req(Method::POST, "/api/dock/mode")
            .header("X-AgyMate-Token", TEST_TOKEN)
            .header(CONTENT_TYPE, "application/json")
            .body(Body::from(json!({ "offloadMode": "off" }).to_string()))
            .unwrap();
        let mode_resp = app.oneshot(mode_req).await.unwrap();
        assert_eq!(mode_resp.status(), StatusCode::OK);
        let mode_body = read_json(mode_resp).await;
        assert_eq!(mode_body["ok"], true);
        assert_eq!(mode_body["modeStatus"]["offloadMode"], "off");
        assert_eq!(mode_body["modeStatus"]["effectiveTarget"], "native");
    }

    #[tokio::test]
    async fn protected_main_stop_returns_403_and_unknown_api_returns_404() {
        let app = build_router(test_state());

        for action in ["stop", "heal", "delete", "restart"] {
            let req = loopback_req(Method::POST, &format!("/api/instances/main/{action}"))
                .header("X-AgyMate-Token", TEST_TOKEN)
                .header(CONTENT_TYPE, "application/json")
                .body(Body::from("{}"))
                .unwrap();
            let resp = app.clone().oneshot(req).await.unwrap();
            assert_eq!(
                resp.status(),
                StatusCode::FORBIDDEN,
                "expected 403 for main/{action}"
            );
        }

        // Unknown /api/nope -> 404
        let req_404 = loopback_req(Method::GET, "/api/nope")
            .header("X-AgyMate-Token", TEST_TOKEN)
            .body(Body::empty())
            .unwrap();
        let resp_404 = app.clone().oneshot(req_404).await.unwrap();
        assert_eq!(resp_404.status(), StatusCode::NOT_FOUND);
        let body_404 = read_json(resp_404).await;
        assert_eq!(body_404["ok"], false);
        assert_eq!(body_404["error"], "unknown API route");
    }

    #[tokio::test]
    async fn index_injects_meta_token_and_sse_emits_connected() {
        let state = test_state();
        let app = build_router(state);

        // 1. Embedded index.html injects <meta name="agymate-token"> with Cache-Control: no-store
        let idx_req = loopback_req(Method::GET, "/").body(Body::empty()).unwrap();
        let idx_resp = app.clone().oneshot(idx_req).await.unwrap();
        assert_eq!(idx_resp.status(), StatusCode::OK);
        assert_eq!(
            idx_resp.headers().get(CACHE_CONTROL).unwrap().to_str().unwrap(),
            "no-store"
        );
        let html_bytes = axum::body::to_bytes(idx_resp.into_body(), 2 * 1024 * 1024)
            .await
            .unwrap();
        let html = String::from_utf8_lossy(&html_bytes);
        assert!(html.contains(&format!(
            r#"<meta name="agymate-token" content="{TEST_TOKEN}">"#
        )));

        // 2. SSE /api/events requires no auth and emits initial event: connected
        let sse_req = loopback_req(Method::GET, "/api/events")
            .body(Body::empty())
            .unwrap();
        let sse_resp = app.clone().oneshot(sse_req).await.unwrap();
        assert_eq!(sse_resp.status(), StatusCode::OK);
        let mut data_stream = sse_resp.into_body().into_data_stream();
        let first_chunk = data_stream.next().await.unwrap().unwrap();
        let text = String::from_utf8_lossy(&first_chunk);
        assert!(text.contains("event: connected"), "got: {text}");
        assert!(text.contains(r#"data: {"ok":true}"#), "got: {text}");

        // 3. OPTIONS preflight returns 204 with CORS headers
        let opt_req = loopback_req(Method::OPTIONS, "/api/overview")
            .header(ORIGIN, "tauri://localhost")
            .body(Body::empty())
            .unwrap();
        let opt_resp = app.oneshot(opt_req).await.unwrap();
        assert_eq!(opt_resp.status(), StatusCode::NO_CONTENT);
        assert_eq!(
            opt_resp
                .headers()
                .get(ACCESS_CONTROL_ALLOW_ORIGIN)
                .unwrap()
                .to_str()
                .unwrap(),
            "tauri://localhost"
        );
    }

    #[tokio::test]
    async fn sse_subscriber_cap_returns_503_and_releases_on_drop() {
        let state = test_state();
        let mut guards = Vec::new();
        for _ in 0..MAX_SSE_SUBSCRIBERS {
            guards.push(SseGuard::try_acquire(&state.sse_count).unwrap());
        }
        assert!(SseGuard::try_acquire(&state.sse_count).is_none());

        let app = build_router(state.clone());
        let resp_full = app
            .clone()
            .oneshot(
                loopback_req(Method::GET, "/api/events")
                    .body(Body::empty())
                    .unwrap(),
            )
            .await
            .unwrap();
        assert_eq!(resp_full.status(), StatusCode::SERVICE_UNAVAILABLE);

        // Dropping one guard frees a slot immediately
        guards.pop();
        let resp_ok = app
            .oneshot(
                loopback_req(Method::GET, "/api/events")
                    .body(Body::empty())
                    .unwrap(),
            )
            .await
            .unwrap();
        assert_eq!(resp_ok.status(), StatusCode::OK);
    }
}
