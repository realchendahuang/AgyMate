//! Outbound alert notifications (Telegram Bot API & SSRF-hardened Webhooks).

use agymate_core::config::{Config, TelegramConfig, WebhookConfig};
use anyhow::{Context, Result, anyhow, bail};
use chrono::Utc;
use hmac::{Hmac, Mac};
use reqwest::{Client, StatusCode, redirect};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use sha2::Sha256;
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr, SocketAddr};
use std::time::Duration;
use url::Url;

type HmacSha256 = Hmac<Sha256>;

const HTTP_TIMEOUT: Duration = Duration::from_secs(10);
const RETRY_BACKOFF: Duration = Duration::from_millis(300);

/// Optional overrides for testing notification channels without persisting config.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TestNotifyOverrides {
    #[serde(default)]
    pub telegram_bot_token: Option<String>,
    #[serde(default)]
    pub telegram_chat_id: Option<String>,
    #[serde(default)]
    pub webhook_url: Option<String>,
    #[serde(default)]
    pub webhook_format: Option<String>,
    #[serde(default)]
    pub webhook_secret: Option<String>,
    #[serde(default)]
    pub title: Option<String>,
    #[serde(default)]
    pub body: Option<String>,
}

/// Result summary for [`test_notify`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TestNotifyResult {
    pub ok: bool,
    pub sent_channels: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub errors: Vec<String>,
}

fn redact_token(msg: &str, secret: &str) -> String {
    if secret.is_empty() {
        return msg.to_string();
    }
    msg.replace(secret, "[REDACTED]")
}

/// Sends an HTML-formatted message via the Telegram Bot API with 1 retry on 5xx or transport
/// error after 300ms. Any returned error redacts `cfg.bot_token`.
pub async fn send_telegram(cfg: &TelegramConfig, text: &str) -> Result<()> {
    let token = cfg.bot_token.trim();
    let chat_id = cfg.chat_id.trim();
    if token.is_empty() || chat_id.is_empty() {
        bail!("telegram botToken and chatId must be configured");
    }

    let client = Client::builder()
        .timeout(HTTP_TIMEOUT)
        .build()
        .context("build telegram HTTP client")?;
    let url = format!("https://api.telegram.org/bot{token}/sendMessage");
    let body = json!({
        "chat_id": chat_id,
        "text": text,
        "parse_mode": "HTML",
        "disable_web_page_preview": true,
    });

    let mut last_err = String::new();
    for attempt in 0..2 {
        match client.post(&url).json(&body).send().await {
            Ok(resp) => {
                let status = resp.status();
                if status.is_success() {
                    return Ok(());
                }
                let resp_text = resp.text().await.unwrap_or_default();
                last_err = format!("telegram API HTTP {status}: {}", redact_token(&resp_text, token));
                if status.is_server_error() && attempt == 0 {
                    tokio::time::sleep(RETRY_BACKOFF).await;
                    continue;
                }
                return Err(anyhow!(redact_token(&last_err, token)));
            }
            Err(err) => {
                last_err = format!("telegram request failed: {}", redact_token(&err.to_string(), token));
                if attempt == 0 {
                    tokio::time::sleep(RETRY_BACKOFF).await;
                    continue;
                }
            }
        }
    }

    Err(anyhow!(redact_token(&last_err, token)))
}

/// Returns true if `ip` belongs to any private, loopback, link-local, multicast,
/// unspecified, CGNAT (`100.64.0.0/10`), broadcast, or internal IPv6 range that must be
/// blocked for outbound webhooks (SSRF defense).
pub fn is_blocked_webhook_ip(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => is_blocked_ipv4(v4),
        IpAddr::V6(v6) => is_blocked_ipv6(v6),
    }
}

fn is_blocked_ipv4(v4: Ipv4Addr) -> bool {
    let o = v4.octets();
    v4.is_loopback()
        || v4.is_private()
        || v4.is_link_local()
        || v4.is_multicast()
        || v4.is_unspecified()
        || v4.is_broadcast()
        // 0.0.0.0/8 ("this network")
        || o[0] == 0
        // CGNAT 100.64.0.0/10 (100.64.0.0 - 100.127.255.255)
        || (o[0] == 100 && (o[1] & 0b1100_0000) == 64)
        // IETF Protocol Assignments 192.0.0.0/24
        || (o[0] == 192 && o[1] == 0 && o[2] == 0)
        // Benchmarking 198.18.0.0/15
        || (o[0] == 198 && (o[1] == 18 || o[1] == 19))
        // Reserved / Future use 240.0.0.0/4
        || o[0] >= 240
}

fn is_blocked_ipv6(v6: Ipv6Addr) -> bool {
    if let Some(v4) = v6.to_ipv4_mapped() {
        return is_blocked_ipv4(v4);
    }
    let segs = v6.segments();
    v6.is_loopback()
        || v6.is_unspecified()
        || v6.is_multicast()
        // Unique-local fc00::/7
        || (segs[0] & 0xfe00) == 0xfc00
        // Link-local fe80::/10
        || (segs[0] & 0xffc0) == 0xfe80
        // Site-local deprecated fec0::/10
        || (segs[0] & 0xffc0) == 0xfec0
}

/// Validates a webhook URL against SSRF rules (scheme, metadata/localhost hostnames, and
/// DNS resolution verifying every resolved IP is public).
pub async fn validate_webhook_url(raw_url: &str) -> Result<Url> {
    let (url, _addrs) = resolve_and_validate_webhook_url(raw_url).await?;
    Ok(url)
}

/// Validates a webhook URL and returns the parsed URL along with verified public socket addresses
/// so callers can pin DNS resolution and prevent DNS rebinding.
pub async fn resolve_and_validate_webhook_url(raw_url: &str) -> Result<(Url, Vec<SocketAddr>)> {
    let trimmed = raw_url.trim();
    if trimmed.is_empty() {
        bail!("webhook URL must not be empty");
    }
    let parsed = Url::parse(trimmed).context("parse webhook URL")?;
    if !matches!(parsed.scheme(), "http" | "https") {
        bail!("webhook URL scheme must be http or https, got: {}", parsed.scheme());
    }
    let host_str = parsed
        .host_str()
        .ok_or_else(|| anyhow!("webhook URL missing host"))?;
    let host_norm = host_str.trim_end_matches('.').to_ascii_lowercase();

    if host_norm == "localhost"
        || host_norm.ends_with(".localhost")
        || host_norm == "metadata.google.internal"
        || host_norm == "metadata"
        || host_norm == "instance-data"
    {
        bail!("blocked webhook host: {host_str}");
    }

    let port = parsed
        .port_or_known_default()
        .ok_or_else(|| anyhow!("webhook URL missing port"))?;

    if let Some(ip) = parse_host_ip(&parsed) {
        if is_blocked_webhook_ip(ip) {
            bail!("blocked private/internal webhook IP: {ip}");
        }
        return Ok((parsed, vec![SocketAddr::new(ip, port)]));
    }

    let addrs: Vec<SocketAddr> = tokio::net::lookup_host((host_str, port))
        .await
        .with_context(|| format!("DNS lookup failed for webhook host {host_str}"))?
        .collect();
    if addrs.is_empty() {
        bail!("DNS lookup returned no addresses for {host_str}");
    }
    for addr in &addrs {
        if is_blocked_webhook_ip(addr.ip()) {
            bail!(
                "webhook host {host_str} resolved to blocked IP {}",
                addr.ip()
            );
        }
    }

    Ok((parsed, addrs))
}

fn parse_host_ip(parsed: &Url) -> Option<IpAddr> {
    match parsed.host()? {
        url::Host::Ipv4(v4) => Some(IpAddr::V4(v4)),
        url::Host::Ipv6(v6) => Some(IpAddr::V6(v6)),
        url::Host::Domain(d) => d.trim_matches(['[', ']']).parse::<IpAddr>().ok(),
    }
}

/// Auto-detects the webhook payload format from URL or explicit config override.
pub fn detect_webhook_format(url: &str, configured_format: &str) -> &'static str {
    match configured_format.trim().to_ascii_lowercase().as_str() {
        "discord" => return "discord",
        "slack" => return "slack",
        "feishu" => return "feishu",
        "dingtalk" => return "dingtalk",
        "wecom" => return "wecom",
        "bark" => return "bark",
        "generic" => return "generic",
        _ => {}
    }

    let low = url.to_ascii_lowercase();
    if low.contains("discord.com/api/webhooks") || low.contains("discordapp.com/api/webhooks") {
        "discord"
    } else if low.contains("hooks.slack.com") {
        "slack"
    } else if low.contains("open.feishu.cn") || low.contains("open.larksuite.com") {
        "feishu"
    } else if low.contains("oapi.dingtalk.com") {
        "dingtalk"
    } else if low.contains("qyapi.weixin.qq.com") {
        "wecom"
    } else if low.contains("api.day.app") || low.contains("/bark/") {
        "bark"
    } else {
        "generic"
    }
}

/// Computes `sha256=<hex>` HMAC-SHA256 signature for webhook payload verification.
pub fn sign_webhook_payload(secret: &str, body: &[u8]) -> String {
    let mut mac =
        HmacSha256::new_from_slice(secret.as_bytes()).expect("HMAC accepts keys of any size");
    mac.update(body);
    format!("sha256={}", hex::encode(mac.finalize().into_bytes()))
}

/// Formats a notification payload according to the detected webhook platform.
pub fn build_webhook_payload(format: &str, title: &str, body: &str, level: &str) -> Value {
    let lvl = level.trim().to_ascii_lowercase();
    match format {
        "discord" => {
            let color: u32 = match lvl.as_str() {
                "error" | "danger" | "critical" => 0xe5484d,
                "warn" | "warning" => 0xffc53d,
                "ok" | "success" => 0x17785e,
                _ => 0x0090ff,
            };
            json!({
                "embeds": [{
                    "title": title,
                    "description": body,
                    "color": color,
                    "timestamp": Utc::now().to_rfc3339(),
                }]
            })
        }
        "slack" => {
            json!({
                "text": format!("*{title}*\n{body}"),
                "blocks": [
                    {
                        "type": "header",
                        "text": { "type": "plain_text", "text": title }
                    },
                    {
                        "type": "section",
                        "text": { "type": "mrkdwn", "text": body }
                    }
                ]
            })
        }
        "feishu" => {
            json!({
                "msg_type": "text",
                "content": {
                    "text": format!("{title}\n{body}")
                }
            })
        }
        "dingtalk" => {
            json!({
                "msgtype": "markdown",
                "markdown": {
                    "title": title,
                    "text": format!("### {title}\n\n{body}")
                }
            })
        }
        "wecom" => {
            json!({
                "msgtype": "markdown",
                "markdown": {
                    "content": format!("### {title}\n{body}")
                }
            })
        }
        "bark" => {
            json!({
                "title": title,
                "body": body,
                "group": "AgyMate"
            })
        }
        _ => {
            json!({
                "source": "agymate",
                "level": if lvl.is_empty() { "info" } else { &lvl },
                "title": title,
                "body": body,
                "timestamp": Utc::now().to_rfc3339()
            })
        }
    }
}

/// Sends a notification to the configured webhook URL with SSRF protection, disabled
/// HTTP redirects, pinned DNS resolution, and optional HMAC-SHA256 signing.
pub async fn send_webhook(cfg: &WebhookConfig, title: &str, body: &str, level: &str) -> Result<()> {
    let (parsed, addrs) = resolve_and_validate_webhook_url(&cfg.url).await?;
    let format = detect_webhook_format(&cfg.url, &cfg.format);
    let payload = build_webhook_payload(format, title, body, level);
    let payload_bytes = serde_json::to_vec(&payload)?;

    let mut builder = Client::builder()
        .timeout(HTTP_TIMEOUT)
        .redirect(redirect::Policy::none());
    if let Some(url::Host::Domain(domain)) = parsed.host() {
        builder = builder.resolve_to_addrs(domain, &addrs);
    }
    let client = builder.build().context("build webhook HTTP client")?;

    let sig = if !cfg.secret.trim().is_empty() {
        Some(sign_webhook_payload(cfg.secret.trim(), &payload_bytes))
    } else {
        None
    };

    let mut last_err = String::new();
    for attempt in 0..2 {
        let mut req = client
            .post(parsed.as_str())
            .header("Content-Type", "application/json")
            .header("User-Agent", format!("AgyMate/{}", agymate_core::version::VERSION))
            .body(payload_bytes.clone());
        if let Some(ref s) = sig {
            req = req.header("X-AgyMate-Signature", s);
        }

        match req.send().await {
            Ok(resp) => {
                let status = resp.status();
                if status.is_success() {
                    return Ok(());
                }
                if status.is_redirection() {
                    bail!("webhook returned redirect ({status}), which is blocked for SSRF safety");
                }
                let text = resp.text().await.unwrap_or_default();
                last_err = format!("webhook HTTP {status}: {}", redact_token(&text, &cfg.secret));
                if (status.is_server_error() || status == StatusCode::TOO_MANY_REQUESTS)
                    && attempt == 0
                {
                    tokio::time::sleep(RETRY_BACKOFF).await;
                    continue;
                }
                bail!("{last_err}");
            }
            Err(err) => {
                last_err = format!("webhook request failed: {}", redact_token(&err.to_string(), &cfg.secret));
                if attempt == 0 {
                    tokio::time::sleep(RETRY_BACKOFF).await;
                    continue;
                }
            }
        }
    }

    bail!("{last_err}")
}

/// Sends a test notification via Telegram, Webhook, or all enabled channels, applying
/// optional unsaved overrides from the UI or CLI.
pub async fn test_notify(
    cfg: &Config,
    channel_override: Option<&str>,
    overrides: Option<&TestNotifyOverrides>,
) -> Result<TestNotifyResult> {
    let mut tg = cfg.telegram.clone();
    let mut wh = cfg.webhook.clone();
    let mut title = "AgyMate Test Notification".to_string();
    let mut body = format!(
        "AgyMate v{} notification channel is working.",
        agymate_core::version::VERSION
    );

    if let Some(ov) = overrides {
        if let Some(ref tok) = ov.telegram_bot_token
            && !tok.trim().is_empty()
        {
            tg.bot_token = tok.trim().to_string();
        }
        if let Some(ref cid) = ov.telegram_chat_id
            && !cid.trim().is_empty()
        {
            tg.chat_id = cid.trim().to_string();
        }
        if let Some(ref u) = ov.webhook_url
            && !u.trim().is_empty()
        {
            wh.url = u.trim().to_string();
        }
        if let Some(ref f) = ov.webhook_format
            && !f.trim().is_empty()
        {
            wh.format = f.trim().to_string();
        }
        if let Some(ref s) = ov.webhook_secret
            && !s.trim().is_empty()
        {
            wh.secret = s.trim().to_string();
        }
        if let Some(ref t) = ov.title
            && !t.trim().is_empty()
        {
            title = t.trim().to_string();
        }
        if let Some(ref b) = ov.body
            && !b.trim().is_empty()
        {
            body = b.trim().to_string();
        }
    }

    let target = channel_override
        .map(|s| s.trim().to_ascii_lowercase())
        .unwrap_or_default();

    let send_tg = match target.as_str() {
        "telegram" => true,
        "webhook" => false,
        "all" => !tg.bot_token.trim().is_empty() && !tg.chat_id.trim().is_empty(),
        _ => tg.enabled && !tg.bot_token.trim().is_empty() && !tg.chat_id.trim().is_empty(),
    };
    let send_wh = match target.as_str() {
        "webhook" => true,
        "telegram" => false,
        "all" => !wh.url.trim().is_empty(),
        _ => wh.enabled && !wh.url.trim().is_empty(),
    };

    if !send_tg && !send_wh {
        bail!("no notification channel enabled or selected for test");
    }

    let mut res = TestNotifyResult::default();
    if send_tg {
        let html_msg = format!("<b>{title}</b>\n{body}");
        match send_telegram(&tg, &html_msg).await {
            Ok(()) => res.sent_channels.push("telegram".to_string()),
            Err(e) => res.errors.push(format!("telegram: {e}")),
        }
    }
    if send_wh {
        match send_webhook(&wh, &title, &body, "info").await {
            Ok(()) => res.sent_channels.push("webhook".to_string()),
            Err(e) => res.errors.push(format!("webhook: {e}")),
        }
    }

    res.ok = !res.sent_channels.is_empty() && res.errors.is_empty();
    Ok(res)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ssrf_blocks_all_private_loopback_cgnat_linklocal_and_ipv6_ranges() {
        let blocked: &[&str] = &[
            "127.0.0.1",
            "127.255.255.254",
            "10.0.0.1",
            "10.255.255.255",
            "172.16.0.1",
            "172.31.255.255",
            "192.168.0.1",
            "192.168.1.100",
            "169.254.169.254", // AWS/GCP/Azure IMDS
            "169.254.0.1",
            "100.64.0.1",      // CGNAT start
            "100.127.255.254", // CGNAT end
            "0.0.0.0",
            "224.0.0.1",       // multicast
            "255.255.255.255", // broadcast
            "240.0.0.1",       // reserved
            "::1",
            "::",
            "fc00::1",
            "fd12:3456:789a::1",
            "fe80::1",
            "ff02::1",
            "::ffff:127.0.0.1",
            "::ffff:10.0.0.5",
            "::ffff:169.254.169.254",
            "::ffff:100.64.1.1",
        ];
        for raw in blocked {
            let ip: IpAddr = raw.parse().unwrap();
            assert!(
                is_blocked_webhook_ip(ip),
                "expected IP {raw} to be blocked"
            );
        }

        let allowed: &[&str] = &[
            "1.1.1.1",
            "8.8.8.8",
            "93.184.216.34",
            "100.63.255.255", // just below CGNAT
            "100.128.0.1",    // just above CGNAT
            "172.15.255.255",
            "172.32.0.1",
            "2606:4700:4700::1111",
        ];
        for raw in allowed {
            let ip: IpAddr = raw.parse().unwrap();
            assert!(
                !is_blocked_webhook_ip(ip),
                "expected public IP {raw} to be allowed"
            );
        }
    }

    #[tokio::test]
    async fn validate_webhook_url_blocks_schemes_localhost_and_metadata() {
        for bad in [
            "",
            "file:///etc/passwd",
            "ftp://example.com/hook",
            "http://localhost/hook",
            "http://sub.localhost:8080/hook",
            "http://127.0.0.1:3778/api/health",
            "http://[::1]:3778/hook",
            "http://metadata.google.internal/computeMetadata/v1/",
            "http://169.254.169.254/latest/meta-data/",
            "http://10.0.0.1/internal",
            "http://100.64.0.10/cgnat",
        ] {
            assert!(
                validate_webhook_url(bad).await.is_err(),
                "expected URL {bad:?} to be rejected"
            );
        }

        // Direct public IP literal passes without external DNS dependency
        assert!(validate_webhook_url("https://1.1.1.1/webhook").await.is_ok());
    }

    #[test]
    fn hmac_signature_and_format_detection() {
        // Known HMAC-SHA256 test vector: key="secret", msg="hello"
        let sig = sign_webhook_payload("secret", b"hello");
        assert_eq!(
            sig,
            "sha256=88aab3ede8d3adf94d26ab90d3bafd4a2083070c3bcce9c014ee04a443847c0b"
        );

        assert_eq!(
            detect_webhook_format("https://discord.com/api/webhooks/123/abc", "auto"),
            "discord"
        );
        assert_eq!(
            detect_webhook_format("https://hooks.slack.com/services/T/B/X", "auto"),
            "slack"
        );
        assert_eq!(
            detect_webhook_format("https://open.feishu.cn/open-apis/bot/v2/hook/x", "auto"),
            "feishu"
        );
        assert_eq!(
            detect_webhook_format("https://oapi.dingtalk.com/robot/send?access_token=x", "auto"),
            "dingtalk"
        );
        assert_eq!(
            detect_webhook_format("https://qyapi.weixin.qq.com/cgi-bin/webhook/send", "auto"),
            "wecom"
        );
        assert_eq!(
            detect_webhook_format("https://api.day.app/key123", "auto"),
            "bark"
        );
        assert_eq!(
            detect_webhook_format("https://example.com/hook", "auto"),
            "generic"
        );
        assert_eq!(
            detect_webhook_format("https://example.com/hook", "slack"),
            "slack"
        );
    }

    #[test]
    fn telegram_token_redaction_helper() {
        let tok = "123456789:AABBCCDD_super_secret";
        let err = format!("POST https://api.telegram.org/bot{tok}/sendMessage failed");
        let redacted = redact_token(&err, tok);
        assert!(!redacted.contains(tok));
        assert!(redacted.contains("[REDACTED]"));
    }
}
