use anyhow::{Context, Result};
use rand::RngCore;
use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};

/// Returns the true host home directory, escaping Antigravity isolated profile sandboxes
/// (`~/.antigravity-profiles/<name>/home`).
pub fn host_home_dir() -> PathBuf {
    for env_key in ["AGYMATE_HOST_HOME", "REAL_HOME"] {
        if let Ok(val) = std::env::var(env_key) {
            let trimmed = val.trim();
            if !trimmed.is_empty() {
                return PathBuf::from(trimmed);
            }
        }
    }

    let raw_home = std::env::var("HOME")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .map(PathBuf::from)
        .or_else(dirs::home_dir)
        .unwrap_or_else(|| PathBuf::from("."));

    if let Some(escaped) = escape_sandbox_home(&raw_home) {
        return escaped;
    }

    raw_home
}

/// Detects `.../.antigravity-profiles/<name>/home` or `<custom>/<name>/home` alongside
/// `profile.json` + `data/`, returning the parent host home when applicable.
pub fn escape_sandbox_home(home: &Path) -> Option<PathBuf> {
    let s = home.to_string_lossy();
    let sep = if s.contains('\\') { '\\' } else { '/' };
    let marker = format!("{sep}.antigravity-profiles{sep}");
    if let Some(idx) = s.find(&marker) {
        let host = &s[..idx];
        if !host.is_empty() {
            return Some(PathBuf::from(host));
        }
    }
    if home.file_name().and_then(|n| n.to_str()) == Some("home")
        && let Some(profile_root) = home.parent()
        && profile_root.join("profile.json").is_file()
        && profile_root.join("data").is_dir()
        && let Some(profiles_dir) = profile_root.parent()
        && let Some(host) = profiles_dir.parent()
    {
        return Some(host.to_path_buf());
    }
    None
}

/// Returns true if the current process is running inside an isolated profile HOME.
pub fn is_isolated_sandbox_home() -> bool {
    if let Ok(home) = std::env::var("HOME") {
        let p = PathBuf::from(home);
        if escape_sandbox_home(&p).is_some() {
            return true;
        }
    }
    false
}

pub fn expand_tilde(path: &str) -> PathBuf {
    if path == "~" {
        return host_home_dir();
    }
    if let Some(rest) = path.strip_prefix("~/").or_else(|| path.strip_prefix("~\\")) {
        return host_home_dir().join(rest);
    }
    PathBuf::from(path)
}

pub fn config_path() -> PathBuf {
    if let Ok(p) = std::env::var("AGYMATE_CONFIG")
        && !p.trim().is_empty()
    {
        return PathBuf::from(p.trim());
    }
    host_home_dir()
        .join(".config")
        .join("agymate")
        .join("config.json")
}

pub fn config_dir() -> PathBuf {
    config_path()
        .parent()
        .map(Path::to_path_buf)
        .unwrap_or_else(|| host_home_dir().join(".config").join("agymate"))
}

pub fn state_path() -> PathBuf {
    if let Ok(p) = std::env::var("AGYMATE_STATE")
        && !p.trim().is_empty()
    {
        return PathBuf::from(p.trim());
    }
    host_home_dir()
        .join(".local")
        .join("share")
        .join("agymate")
        .join("state.json")
}

pub fn data_dir() -> PathBuf {
    state_path()
        .parent()
        .map(Path::to_path_buf)
        .unwrap_or_else(|| host_home_dir().join(".local").join("share").join("agymate"))
}

pub fn hub_token_path() -> PathBuf {
    if let Ok(p) = std::env::var("AGYMATE_HUB_TOKEN")
        && !p.trim().is_empty()
    {
        return PathBuf::from(p.trim());
    }
    config_dir().join("hub.token")
}

pub fn pricing_path() -> PathBuf {
    if let Ok(p) = std::env::var("AGYMATE_PRICING")
        && !p.trim().is_empty()
    {
        return PathBuf::from(p.trim());
    }
    config_dir().join("pricing.json")
}

pub fn dock_state_dir() -> PathBuf {
    for key in ["AGYMATE_DOCK_STATE_DIR", "GEMINI_APP_RUN_STATE_DIR"] {
        if let Ok(p) = std::env::var(key)
            && !p.trim().is_empty()
        {
            return PathBuf::from(p.trim());
        }
    }
    data_dir().join("dock").join("state")
}

/// Atomically writes `bytes` to `path` via a temp file in the same directory, fsyncing and setting Unix permissions.
pub fn write_bytes_atomic(path: &Path, bytes: &[u8], unix_mode: u32) -> Result<()> {
    let parent = path
        .parent()
        .ok_or_else(|| anyhow::anyhow!("path has no parent: {}", path.display()))?;
    fs::create_dir_all(parent)
        .with_context(|| format!("create parent dir {}", parent.display()))?;

    let mut tmp = tempfile::NamedTempFile::new_in(parent)
        .with_context(|| format!("create temp file in {}", parent.display()))?;
    tmp.write_all(bytes)?;
    tmp.as_file().sync_all()?;

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let perms = fs::Permissions::from_mode(unix_mode);
        fs::set_permissions(tmp.path(), perms)?;
    }
    #[cfg(not(unix))]
    let _ = unix_mode;

    tmp.persist(path)
        .map_err(|e| anyhow::anyhow!("atomic rename to {} failed: {}", path.display(), e.error))?;
    Ok(())
}

/// Reads the existing hub token (64-char hex) if present and non-empty.
pub fn read_hub_token() -> Option<String> {
    let p = hub_token_path();
    let raw = fs::read_to_string(p).ok()?;
    let tok = raw.trim().to_string();
    if tok.len() >= 32 { Some(tok) } else { None }
}

/// Ensures `hub.token` exists on disk (32 random bytes -> 64 hex chars, 0600) and returns it.
pub fn ensure_hub_token() -> Result<String> {
    if let Some(tok) = read_hub_token() {
        return Ok(tok);
    }
    let mut buf = [0u8; 32];
    rand::thread_rng().fill_bytes(&mut buf);
    let tok = hex::encode(buf);
    write_bytes_atomic(&hub_token_path(), format!("{tok}\n").as_bytes(), 0o600)?;
    Ok(tok)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn escapes_antigravity_sandbox_home() {
        let p = PathBuf::from("/Users/alice/.antigravity-profiles/work/home");
        assert_eq!(
            escape_sandbox_home(&p),
            Some(PathBuf::from("/Users/alice"))
        );
        let normal = PathBuf::from("/Users/alice");
        assert_eq!(escape_sandbox_home(&normal), None);
    }

    #[test]
    fn atomic_write_creates_and_replaces() {
        let dir = tempfile::tempdir().unwrap();
        let target = dir.path().join("sub").join("file.json");
        write_bytes_atomic(&target, b"hello", 0o600).unwrap();
        assert_eq!(fs::read_to_string(&target).unwrap(), "hello");
        write_bytes_atomic(&target, b"world", 0o600).unwrap();
        assert_eq!(fs::read_to_string(&target).unwrap(), "world");
    }
}
