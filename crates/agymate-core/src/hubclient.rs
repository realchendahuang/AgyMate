//! Unified local Hub loopback client with automatic `X-AgyMate-Token` injection
//! and transparent 401 token-reload retry.

use crate::config::Config;
use crate::paths::read_hub_token;
use anyhow::{Context, Result, bail};
use reqwest::{Client, Method, StatusCode};
use serde::de::DeserializeOwned;
use serde_json::Value;
use std::sync::{Arc, RwLock};
use std::time::Duration;

#[derive(Clone)]
pub struct HubClient {
    base_url: String,
    token: Arc<RwLock<Option<String>>>,
    http: Client,
}

impl HubClient {
    pub fn from_config(cfg: &Config) -> Result<Self> {
        Self::new(&format!("http://{}", cfg.listen_addr), read_hub_token())
    }

    pub fn new(base_url: &str, token: Option<String>) -> Result<Self> {
        let http = Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(15))
            .build()
            .context("build loopback HubClient")?;
        Ok(Self {
            base_url: base_url.trim_end_matches('/').to_string(),
            token: Arc::new(RwLock::new(token)),
            http,
        })
    }

    pub fn base_url(&self) -> &str {
        &self.base_url
    }

    pub fn current_token(&self) -> Option<String> {
        self.token.read().ok().and_then(|g| g.clone())
    }

    pub fn reload_token(&self) -> Option<String> {
        let fresh = read_hub_token();
        if let Ok(mut g) = self.token.write() {
            *g = fresh.clone();
        }
        fresh
    }

    pub async fn health(&self) -> Result<Value> {
        self.request_json(Method::GET, "/api/health", None).await
    }

    pub async fn get_json<T: DeserializeOwned>(&self, path_and_query: &str) -> Result<T> {
        let v = self.request_json(Method::GET, path_and_query, None).await?;
        Ok(serde_json::from_value(v)?)
    }

    pub async fn post_json<T: DeserializeOwned>(
        &self,
        path_and_query: &str,
        body: Option<&Value>,
    ) -> Result<T> {
        let v = self
            .request_json(Method::POST, path_and_query, body)
            .await?;
        Ok(serde_json::from_value(v)?)
    }

    pub async fn put_json<T: DeserializeOwned>(
        &self,
        path_and_query: &str,
        body: &Value,
    ) -> Result<T> {
        let v = self
            .request_json(Method::PUT, path_and_query, Some(body))
            .await?;
        Ok(serde_json::from_value(v)?)
    }

    pub async fn request_json(
        &self,
        method: Method,
        path_and_query: &str,
        body: Option<&Value>,
    ) -> Result<Value> {
        let url = format!("{}{}", self.base_url, path_and_query);
        for attempt in 0..2 {
            let mut req = self.http.request(method.clone(), &url);
            if let Some(tok) = self.current_token() {
                req = req.header("X-AgyMate-Token", tok);
            }
            if let Some(b) = body {
                req = req.json(b);
            }
            let resp = req
                .send()
                .await
                .with_context(|| format!("hub request {method} {url}"))?;
            let status = resp.status();
            if status == StatusCode::UNAUTHORIZED && attempt == 0 {
                self.reload_token();
                continue;
            }
            let text = resp.text().await.unwrap_or_default();
            if !status.is_success() {
                bail!("hub {method} {path_and_query} failed ({status}): {text}");
            }
            let val: Value = serde_json::from_str(&text)
                .with_context(|| format!("parse JSON from {path_and_query}: {text}"))?;
            return Ok(val);
        }
        bail!("hub request {method} {path_and_query} unauthorized after token reload")
    }
}
