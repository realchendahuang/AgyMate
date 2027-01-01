use crate::paths::host_home_dir;
use regex::Regex;
use std::sync::LazyLock;

static PEM_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?s)-----BEGIN [A-Z0-9 ]+PRIVATE KEY-----.*?-----END [A-Z0-9 ]+PRIVATE KEY-----")
        .unwrap()
});
static BEARER_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)(Bearer\s+)[A-Za-z0-9._\-+/=]{16,}").unwrap()
});
static API_KEY_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\b(sk-[A-Za-z0-9_-]{16,}|AIza[0-9A-Za-z_\-]{20,}|ghp_[A-Za-z0-9]{20,}|ya29\.[A-Za-z0-9._\-]{20,})\b")
        .unwrap()
});
static TELEGRAM_TOKEN_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b\d{8,12}:[A-Za-z0-9_-]{28,}\b").unwrap());
static EMAIL_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b").unwrap());

/// Redacts sensitive secrets, PEM blocks, emails, and host home paths for safe export & alerts.
pub fn redact_text(input: &str) -> String {
    let mut out = PEM_RE.replace_all(input, "[REDACTED_PRIVATE_KEY]").into_owned();
    out = BEARER_RE.replace_all(&out, "${1}[REDACTED_TOKEN]").into_owned();
    out = API_KEY_RE.replace_all(&out, "[REDACTED_KEY]").into_owned();
    out = TELEGRAM_TOKEN_RE
        .replace_all(&out, "[REDACTED_TG_TOKEN]")
        .into_owned();
    out = EMAIL_RE.replace_all(&out, "[REDACTED_EMAIL]").into_owned();

    let home = host_home_dir().to_string_lossy().into_owned();
    if home.len() > 2 {
        out = out.replace(&home, "~");
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn redacts_tokens_and_emails() {
        let s = "Authorization: Bearer abcdefghijklmnopqrstuvwx email=user@example.com key=sk-1234567890abcdef1234";
        let r = redact_text(s);
        assert!(!r.contains("abcdefghijklmnopqrstuvwx"));
        assert!(!r.contains("user@example.com"));
        assert!(!r.contains("sk-1234567890"));
    }
}
