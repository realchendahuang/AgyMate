use crate::types::AccountInfo;
use base64::Engine;
use base64::engine::general_purpose::{URL_SAFE, URL_SAFE_NO_PAD};
use chrono::{DateTime, Utc};
use rusqlite::{Connection, OpenFlags};
use serde_json::Value;
use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{LazyLock, Mutex};
use std::time::UNIX_EPOCH;

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Hash)]
pub(crate) struct FileSig {
    pub exists: bool,
    pub mtime_nano: i128,
    pub size: u64,
}

pub(crate) fn stat_file_sig(path: &Path) -> FileSig {
    if path.as_os_str().is_empty() {
        return FileSig::default();
    }
    let Ok(meta) = fs::metadata(path) else {
        return FileSig::default();
    };
    let mtime_nano = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_nanos() as i128)
        .unwrap_or(0);
    FileSig {
        exists: true,
        mtime_nano,
        size: meta.len(),
    }
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
struct EmailCacheKey {
    app_storage: FileSig,
    vscdb: FileSig,
    vscdb_wal: FileSig,
}

#[derive(Debug, Clone)]
struct EmailCacheEntry {
    key: EmailCacheKey,
    email: String,
}

#[derive(Debug, Clone)]
struct AppVersionCacheEntry {
    sig: FileSig,
    version: String,
}

static EMAIL_CACHE: LazyLock<Mutex<HashMap<PathBuf, EmailCacheEntry>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));
static APP_VER_CACHE: LazyLock<Mutex<HashMap<PathBuf, AppVersionCacheEntry>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));

/// Reads `google_accounts.json` and Antigravity standalone OAuth token files
/// (`jetski-standalone-oauth-token-unified` on v2.41+ and legacy `jetski-standalone-oauth-token`),
/// supporting both JSON (with persistent refresh_token) and legacy JWT formats.
pub fn extract_account_info(profile_dir: &Path) -> AccountInfo {
    extract_account_from_gemini_root(&profile_dir.join("home").join(".gemini"))
}

pub(crate) fn select_standalone_oauth_token_path(gemini_dir: &Path) -> PathBuf {
    let unified_path = gemini_dir.join("jetski-standalone-oauth-token-unified");
    let legacy_path = gemini_dir.join("jetski-standalone-oauth-token");

    let u_info = fs::metadata(&unified_path).ok();
    let l_info = fs::metadata(&legacy_path).ok();
    let u_ok = u_info
        .as_ref()
        .is_some_and(|m| !m.is_dir() && m.len() > 0);
    let l_ok = l_info
        .as_ref()
        .is_some_and(|m| !m.is_dir() && m.len() > 0);

    match (u_ok, l_ok) {
        (true, true) => {
            if gemini_dir.join("antigravity-unified-session").exists() {
                return unified_path;
            }
            let u_mod = u_info.and_then(|m| m.modified().ok());
            let l_mod = l_info.and_then(|m| m.modified().ok());
            if let (Some(lm), Some(um)) = (l_mod, u_mod)
                && lm > um
            {
                return legacy_path;
            }
            unified_path
        }
        (true, false) => unified_path,
        (false, true) => legacy_path,
        (false, false) => legacy_path,
    }
}

/// Extracts Google account metadata from a `.gemini` directory.
pub fn extract_account_from_gemini_root(gemini_dir: &Path) -> AccountInfo {
    let mut info = AccountInfo::default();
    if !gemini_dir.is_dir() {
        return info;
    }

    if let Ok(raw) = fs::read_to_string(gemini_dir.join("google_accounts.json"))
        && let Ok(val) = serde_json::from_str::<Value>(&raw)
        && let Some(active) = val.get("active").and_then(Value::as_str)
        && !active.is_empty()
    {
        info.email = active.to_string();
    }

    let tok_path = select_standalone_oauth_token_path(gemini_dir);
    let Ok(raw_str) = fs::read_to_string(&tok_path) else {
        return info;
    };
    let tok_raw = raw_str.trim();
    if tok_raw.is_empty() {
        return info;
    }
    info.has_token = true;

    if let Ok(v) = serde_json::from_str::<Value>(tok_raw) {
        let id_email = v
            .get("id_token_email")
            .and_then(Value::as_str)
            .unwrap_or("");
        let token_obj = v.get("token");
        let access = token_obj
            .and_then(|t| t.get("access_token"))
            .and_then(Value::as_str)
            .unwrap_or("");
        let refresh = token_obj
            .and_then(|t| t.get("refresh_token"))
            .and_then(Value::as_str)
            .unwrap_or("");
        let expiry = token_obj
            .and_then(|t| t.get("expiry"))
            .and_then(Value::as_str)
            .unwrap_or("");
        let expires_at = token_obj
            .and_then(|t| t.get("expires_at"))
            .and_then(Value::as_str)
            .unwrap_or("");

        if !id_email.is_empty() || !refresh.is_empty() || !access.is_empty() {
            if !id_email.is_empty() {
                info.email = id_email.to_string();
            }
            if !refresh.is_empty() {
                info.has_refresh_token = true;
            }
            if !expiry.is_empty() {
                info.token_exp = expiry.to_string();
            } else if !expires_at.is_empty() {
                info.token_exp = expires_at.to_string();
            }
            return info;
        }
    }

    // Legacy pure JWT fallback
    if let Some(claims) = decode_jwt_payload(tok_raw) {
        if info.email.is_empty()
            && let Some(em) = claims.get("email").and_then(Value::as_str)
        {
            info.email = em.to_string();
        }
        if let Some(exp) = claims.get("exp").and_then(Value::as_f64)
            && exp > 0.0
            && let Some(dt) = DateTime::<Utc>::from_timestamp(exp as i64, 0)
        {
            info.token_exp = dt.to_rfc3339();
        }
    }
    info
}

/// Inspects an Antigravity user-data-dir for cached login email via `app_storage.json`
/// or strictly read-only `User/globalStorage/state.vscdb`.
pub fn extract_email_from_user_data_dir(user_data_dir: &Path) -> String {
    if user_data_dir.as_os_str().is_empty() {
        return String::new();
    }
    let clean_dir = user_data_dir.to_path_buf();
    let app_storage_path = clean_dir.join("app_storage.json");
    let vscdb_path = clean_dir.join("User").join("globalStorage").join("state.vscdb");
    let mut wal_os = vscdb_path.as_os_str().to_os_string();
    wal_os.push("-wal");
    let vscdb_wal_path = PathBuf::from(wal_os);

    let cache_key = EmailCacheKey {
        app_storage: stat_file_sig(&app_storage_path),
        vscdb: stat_file_sig(&vscdb_path),
        vscdb_wal: stat_file_sig(&vscdb_wal_path),
    };

    if let Ok(guard) = EMAIL_CACHE.lock()
        && let Some(ent) = guard.get(&clean_dir)
        && ent.key == cache_key
    {
        return ent.email.clone();
    }

    let email = extract_email_from_user_data_dir_uncached(&app_storage_path, &vscdb_path, cache_key);
    if let Ok(mut guard) = EMAIL_CACHE.lock() {
        guard.insert(
            clean_dir,
            EmailCacheEntry {
                key: cache_key,
                email: email.clone(),
            },
        );
    }
    email
}

fn extract_email_from_user_data_dir_uncached(
    app_storage_path: &Path,
    vscdb_path: &Path,
    sigs: EmailCacheKey,
) -> String {
    if sigs.app_storage.exists
        && let Ok(raw) = fs::read_to_string(app_storage_path)
        && let Ok(Value::Object(map)) = serde_json::from_str::<Value>(&raw)
    {
        let email = pick_login_email_from_map(&map);
        if !email.is_empty() {
            return email;
        }
    }

    if !sigs.vscdb.exists {
        return String::new();
    }

    let Ok(conn) = Connection::open_with_flags(
        vscdb_path,
        OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    ) else {
        return String::new();
    };
    if conn
        .execute_batch("PRAGMA query_only = ON; PRAGMA busy_timeout = 500;")
        .is_err()
    {
        return String::new();
    }

    let val: Option<String> = conn
        .query_row(
            "SELECT value FROM ItemTable WHERE key = 'google.google-antigravity' LIMIT 1",
            [],
            |row| row.get(0),
        )
        .ok();

    let Some(val) = val.filter(|s| !s.is_empty()) else {
        return String::new();
    };
    let Ok(Value::Object(outer)) = serde_json::from_str::<Value>(&val) else {
        return String::new();
    };

    if let Some(sub_val) = outer.get("antigravity-storage") {
        match sub_val {
            Value::Object(sub_map) => {
                let email = pick_login_email_from_map(sub_map);
                if !email.is_empty() {
                    return email;
                }
            }
            Value::String(sub_str) if !sub_str.is_empty() => {
                if let Ok(Value::Object(sub_map)) = serde_json::from_str::<Value>(sub_str) {
                    let email = pick_login_email_from_map(&sub_map);
                    if !email.is_empty() {
                        return email;
                    }
                }
            }
            _ => {}
        }
    }

    pick_login_email_from_map(&outer)
}

fn pick_login_email_from_map(m: &serde_json::Map<String, Value>) -> String {
    for key in [
        "agy.onboarding.lastLoginUsername",
        "jetski.onboarding.lastLoginUsername",
    ] {
        if let Some(v) = m.get(key).and_then(Value::as_str) {
            let trimmed = v.trim();
            if trimmed.contains('@') {
                return trimmed.to_string();
            }
        }
    }
    String::new()
}

pub(crate) fn decode_jwt_payload(jwt_str: &str) -> Option<serde_json::Map<String, Value>> {
    let mut parts = jwt_str.trim().split('.');
    let _header = parts.next()?;
    let payload = parts.next()?;
    let decoded = URL_SAFE_NO_PAD
        .decode(payload)
        .or_else(|_| URL_SAFE.decode(payload))
        .ok()?;
    match serde_json::from_slice::<Value>(&decoded).ok()? {
        Value::Object(map) => Some(map),
        _ => None,
    }
}

pub(crate) fn token_is_expired(exp_str: &str) -> bool {
    let trimmed = exp_str.trim();
    if trimmed.is_empty() {
        return false;
    }
    let Ok(dt) = DateTime::parse_from_rfc3339(trimmed) else {
        return false;
    };
    dt.with_timezone(&Utc) < Utc::now()
}

pub(crate) fn classify_auth_state(acc: &AccountInfo, empty_default: &str) -> String {
    if acc.has_refresh_token {
        return "ok".to_string();
    }
    if acc.has_token {
        if token_is_expired(&acc.token_exp) {
            return "expired".to_string();
        }
        return "no_refresh_token".to_string();
    }
    empty_default.to_string()
}

/// Reads `CFBundleShortVersionString` from an app bundle's `Info.plist` on macOS.
pub fn read_app_bundle_version(app_path: &Path) -> String {
    if !cfg!(target_os = "macos") || app_path.as_os_str().is_empty() {
        return String::new();
    }
    let plist = app_path.join("Contents").join("Info.plist");
    let sig = stat_file_sig(&plist);
    if !sig.exists {
        return String::new();
    }

    if let Ok(guard) = APP_VER_CACHE.lock()
        && let Some(ent) = guard.get(&plist)
        && ent.sig == sig
    {
        return ent.version.clone();
    }

    let ver = Command::new("/usr/libexec/PlistBuddy")
        .args(["-c", "Print :CFBundleShortVersionString"])
        .arg(&plist)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
        .unwrap_or_default();

    if let Ok(mut guard) = APP_VER_CACHE.lock() {
        guard.insert(
            plist,
            AppVersionCacheEntry {
                sig,
                version: ver.clone(),
            },
        );
    }
    ver
}
