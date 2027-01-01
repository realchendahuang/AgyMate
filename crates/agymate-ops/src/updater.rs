//! Antigravity client updater diagnostics, Zip-Slip safe archive validation,
//! permission repair, and macOS atomic bundle replacement with rollback.

use agymate_core::config::Config;
use agymate_core::paths::{expand_tilde, host_home_dir};
use agymate_instances::read_app_bundle_version;
use anyhow::{Context, Result, bail};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha512};
use std::fs::{self, File};
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::Command;
use subtle::ConstantTimeEq;
use zip::ZipArchive;

/// Diagnostic status of Antigravity.app and any pending Squirrel/ShipIt update.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct UpdaterStatus {
    /// `"up_to_date" | "pending_ready" | "blocked_permissions" | "corrupted_pending" | "not_installed" | "unsupported"`
    pub state: String,
    pub app_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub current_version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pending_version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pending_zip: String,
    pub quarantined: bool,
    pub owner_mismatch: bool,
    pub message: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub details: Vec<String>,
}

/// Options controlling [`apply_pending_update`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ApplyOpts {
    #[serde(default)]
    pub dry_run: bool,
    #[serde(default)]
    pub quit_running: bool,
    #[serde(default)]
    pub skip_codesign_verify: bool,
}

/// Result returned by [`apply_pending_update`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ApplyResult {
    pub applied: bool,
    pub dry_run: bool,
    pub previous_version: String,
    pub new_version: String,
    pub app_path: String,
    pub message: String,
}

/// Result returned by [`fix_permissions`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FixPermissionsResult {
    pub fixed: bool,
    pub app_path: String,
    pub command: String,
    pub message: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase")]
struct UpdateInfoJson {
    #[serde(default)]
    file_name: String,
    #[serde(default)]
    sha512: String,
    #[serde(default)]
    version: String,
}

/// Validates a ZIP archive against Zip-Slip path traversal, absolute paths, drive prefixes,
/// NUL bytes, and symlink entries.
pub fn validate_zip_safe(zip_path: &Path) -> Result<()> {
    let file = File::open(zip_path)
        .with_context(|| format!("open zip archive {}", zip_path.display()))?;
    let mut archive = ZipArchive::new(file)
        .with_context(|| format!("read zip archive {}", zip_path.display()))?;

    for idx in 0..archive.len() {
        let entry = archive
            .by_index(idx)
            .with_context(|| format!("read zip entry #{idx}"))?;
        let name = entry.name();

        if name.contains('\0') {
            bail!("zip-slip rejected: NUL byte in entry {name:?}");
        }
        let normalized = name.replace('\\', "/");
        if normalized.starts_with('/') {
            bail!("zip-slip rejected: absolute path entry {name:?}");
        }
        let bytes = normalized.as_bytes();
        if bytes.len() >= 2 && bytes[1] == b':' && bytes[0].is_ascii_alphabetic() {
            bail!("zip-slip rejected: drive-prefixed entry {name:?}");
        }
        if normalized.split('/').any(|seg| seg == "..") {
            bail!("zip-slip rejected: parent directory traversal in entry {name:?}");
        }
        // Reject Unix symlink entries (both via zip crate helper and explicit S_IFLNK mode bits)
        if entry.is_symlink()
            || entry
                .unix_mode()
                .is_some_and(|mode| (mode & 0o170000) == 0o120000)
        {
            bail!("zip-slip rejected: symlink entry {name:?}");
        }
    }
    Ok(())
}

fn resolve_app_path(cfg: &Config) -> PathBuf {
    let raw = cfg.paths.main_app_path.trim();
    if raw.is_empty() {
        PathBuf::from("/Applications/Antigravity.app")
    } else {
        expand_tilde(raw)
    }
}

fn default_update_cache_dir() -> PathBuf {
    host_home_dir()
        .join("Library")
        .join("Caches")
        .join("com.google.antigravity.ShipIt")
}

/// Diagnoses Antigravity.app ownership, quarantine status, and pending ShipIt updates.
pub fn diagnose(cfg: &Config) -> UpdaterStatus {
    let app_path = resolve_app_path(cfg);
    let app_path_str = app_path.to_string_lossy().into_owned();

    if !cfg!(target_os = "macos") {
        return UpdaterStatus {
            state: "unsupported".to_string(),
            app_path: app_path_str,
            message: format!("updater diagnostics are only supported on macOS (current: {})", std::env::consts::OS),
            ..Default::default()
        };
    }

    if !app_path.is_dir() {
        return UpdaterStatus {
            state: "not_installed".to_string(),
            app_path: app_path_str,
            message: "Antigravity.app not found".to_string(),
            ..Default::default()
        };
    }

    let current_version = read_app_bundle_version(&app_path);
    let mut details = Vec::new();
    let owner_mismatch = check_owner_mismatch(&app_path, &mut details);
    let quarantined = check_quarantine(&app_path, &mut details);

    let pending_dir = default_update_cache_dir().join("pending");
    let meta_path = pending_dir.join("update-info.json");

    let mut pending_version = String::new();
    let mut pending_zip = String::new();
    let mut corrupted = false;
    let mut has_pending = false;

    if meta_path.is_file() {
        match fs::read_to_string(&meta_path)
            .ok()
            .and_then(|raw| serde_json::from_str::<UpdateInfoJson>(&raw).ok())
        {
            Some(meta) if !meta.file_name.trim().is_empty() => {
                pending_version = meta.version.clone();
                let zip_candidate = pending_dir.join(&meta.file_name);
                if zip_candidate.is_file() {
                    pending_zip = zip_candidate.to_string_lossy().into_owned();
                    if let Err(e) = validate_zip_safe(&zip_candidate) {
                        corrupted = true;
                        details.push(format!("pending zip failed safety check: {e}"));
                    } else if !meta.sha512.trim().is_empty()
                        && let Err(e) = verify_file_sha512(&zip_candidate, &meta.sha512)
                    {
                        corrupted = true;
                        details.push(format!("pending zip sha512 mismatch: {e}"));
                    } else {
                        has_pending = true;
                    }
                } else {
                    corrupted = true;
                    details.push(format!("pending zip missing: {}", zip_candidate.display()));
                }
            }
            _ => {
                corrupted = true;
                details.push(format!("malformed {}", meta_path.display()));
            }
        }
    }

    let (state, message) = if corrupted {
        (
            "corrupted_pending".to_string(),
            "Pending update archive is missing or corrupted".to_string(),
        )
    } else if owner_mismatch {
        (
            "blocked_permissions".to_string(),
            "Antigravity.app ownership mismatch blocks automatic updates".to_string(),
        )
    } else if has_pending {
        (
            "pending_ready".to_string(),
            format!(
                "Pending update {} is verified and ready to apply",
                if pending_version.is_empty() {
                    "archive"
                } else {
                    &pending_version
                }
            ),
        )
    } else {
        (
            "up_to_date".to_string(),
            if quarantined {
                "Antigravity.app is up to date (quarantine attribute present)".to_string()
            } else {
                "Antigravity.app is up to date".to_string()
            },
        )
    };

    UpdaterStatus {
        state,
        app_path: app_path_str,
        current_version,
        pending_version,
        pending_zip,
        quarantined,
        owner_mismatch,
        message,
        details,
    }
}

#[cfg(unix)]
fn check_owner_mismatch(app_path: &Path, details: &mut Vec<String>) -> bool {
    use std::os::unix::fs::MetadataExt;
    let Ok(meta) = fs::metadata(app_path) else {
        return false;
    };
    let owner_uid = meta.uid();
    let current_uid = unsafe { libc::getuid() };
    if owner_uid != current_uid {
        details.push(format!(
            "bundle owned by uid {owner_uid}, expected current uid {current_uid}"
        ));
        return true;
    }
    false
}

#[cfg(not(unix))]
fn check_owner_mismatch(_app_path: &Path, _details: &mut Vec<String>) -> bool {
    false
}

fn check_quarantine(app_path: &Path, details: &mut Vec<String>) -> bool {
    if !cfg!(target_os = "macos") {
        return false;
    }
    let ok = Command::new("xattr")
        .args(["-p", "com.apple.quarantine"])
        .arg(app_path)
        .output()
        .map(|o| o.status.success())
        .unwrap_or(false);
    if ok {
        details.push("com.apple.quarantine attribute is set".to_string());
    }
    ok
}

fn verify_file_sha512(path: &Path, expected: &str) -> Result<()> {
    let mut f = File::open(path).with_context(|| format!("open {}", path.display()))?;
    let mut hasher = Sha512::new();
    let mut buf = [0u8; 64 * 1024];
    loop {
        let n = f.read(&mut buf)?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
    }
    let actual_bytes = hasher.finalize();
    let actual_hex = hex::encode(actual_bytes);
    let exp = expected.trim().to_ascii_lowercase();

    // Support both hex and standard base64 encodings of SHA-512.
    if exp.len() == 128 && exp.chars().all(|c| c.is_ascii_hexdigit()) {
        if bool::from(actual_hex.as_bytes().ct_eq(exp.as_bytes())) {
            return Ok(());
        }
        bail!("SHA-512 hex mismatch");
    }

    // Try base64 comparison using simple standard base64 encoding.
    let actual_b64 = base64_encode(&actual_bytes);
    if bool::from(actual_b64.as_bytes().ct_eq(expected.trim().as_bytes())) {
        return Ok(());
    }
    bail!("SHA-512 digest mismatch")
}

fn base64_encode(input: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(input.len().div_ceil(3) * 4);
    for chunk in input.chunks(3) {
        let b0 = chunk[0] as u32;
        let b1 = chunk.get(1).copied().unwrap_or(0) as u32;
        let b2 = chunk.get(2).copied().unwrap_or(0) as u32;
        let triple = (b0 << 16) | (b1 << 8) | b2;
        out.push(TABLE[((triple >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((triple >> 12) & 0x3f) as usize] as char);
        if chunk.len() > 1 {
            out.push(TABLE[((triple >> 6) & 0x3f) as usize] as char);
        } else {
            out.push('=');
        }
        if chunk.len() > 2 {
            out.push(TABLE[(triple & 0x3f) as usize] as char);
        } else {
            out.push('=');
        }
    }
    out
}

/// Repairs ownership and quarantine attributes on `Antigravity.app` (macOS only).
pub fn fix_permissions(cfg: &Config, interactive: bool) -> Result<FixPermissionsResult> {
    let app_path = resolve_app_path(cfg);
    let app_str = app_path.to_string_lossy().into_owned();
    if !cfg!(target_os = "macos") {
        return Ok(FixPermissionsResult {
            fixed: false,
            app_path: app_str,
            command: String::new(),
            message: "unsupported on non-macOS platforms".to_string(),
        });
    }
    if !app_path.is_dir() {
        bail!("Antigravity.app not found at {}", app_path.display());
    }

    let user = std::env::var("USER").unwrap_or_else(|_| "root".to_string());
    let cmd_str = format!(
        "sudo chown -R {}:staff '{}' && xattr -dr com.apple.quarantine '{}'",
        user,
        app_str.replace('\'', "'\\''"),
        app_str.replace('\'', "'\\''"),
    );

    // Clear quarantine without elevation first if possible.
    let _ = Command::new("xattr")
        .args(["-dr", "com.apple.quarantine"])
        .arg(&app_path)
        .output();

    let mut details = Vec::new();
    let needs_chown = check_owner_mismatch(&app_path, &mut details);
    if !needs_chown {
        return Ok(FixPermissionsResult {
            fixed: true,
            app_path: app_str,
            command: cmd_str,
            message: "ownership already matches current user; quarantine cleared".to_string(),
        });
    }

    if !interactive {
        return Ok(FixPermissionsResult {
            fixed: false,
            app_path: app_str,
            command: cmd_str.clone(),
            message: format!("elevated privileges required; run: {cmd_str}"),
        });
    }

    let script = format!(
        "do shell script \"chown -R {}:staff '{}' && xattr -dr com.apple.quarantine '{}'\" with administrator privileges",
        user,
        app_str.replace('\'', "'\\''"),
        app_str.replace('\'', "'\\''"),
    );
    let out = Command::new("osascript")
        .args(["-e", &script])
        .output()
        .context("invoke osascript administrator prompt")?;
    if !out.status.success() {
        bail!(
            "permission fix failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }

    Ok(FixPermissionsResult {
        fixed: true,
        app_path: app_str,
        command: cmd_str,
        message: "ownership and quarantine repaired".to_string(),
    })
}

/// Verifies and atomically applies a pending macOS ShipIt update with backup/rollback.
pub fn apply_pending_update(cfg: &Config, opts: &ApplyOpts) -> Result<ApplyResult> {
    let status = diagnose(cfg);
    if !cfg!(target_os = "macos") {
        return Ok(ApplyResult {
            applied: false,
            dry_run: opts.dry_run,
            previous_version: status.current_version,
            new_version: String::new(),
            app_path: status.app_path,
            message: "unsupported".to_string(),
        });
    }
    if status.state != "pending_ready" {
        bail!("cannot apply update in state '{}': {}", status.state, status.message);
    }

    let app_path = PathBuf::from(&status.app_path);
    let zip_path = PathBuf::from(&status.pending_zip);
    let meta_path = default_update_cache_dir()
        .join("pending")
        .join("update-info.json");
    let meta: UpdateInfoJson = serde_json::from_str(
        &fs::read_to_string(&meta_path)
            .with_context(|| format!("read {}", meta_path.display()))?,
    )?;

    // 1. Validate zip safety and SHA-512.
    validate_zip_safe(&zip_path)?;
    if !meta.sha512.trim().is_empty() {
        verify_file_sha512(&zip_path, &meta.sha512)?;
    }

    if opts.dry_run {
        return Ok(ApplyResult {
            applied: false,
            dry_run: true,
            previous_version: status.current_version,
            new_version: status.pending_version,
            app_path: status.app_path,
            message: "dry-run verification succeeded (SHA-512 and Zip-Slip checks passed)".to_string(),
        });
    }

    // 2. Extract into a staging directory alongside target app.
    let parent = app_path
        .parent()
        .ok_or_else(|| anyhow::anyhow!("app_path has no parent"))?;
    let staging = tempfile::Builder::new()
        .prefix(".agymate-update-")
        .tempdir_in(parent)
        .context("create staging dir")?;
    extract_zip_safe(&zip_path, staging.path())?;

    let staged_app = find_extracted_app(staging.path())
        .ok_or_else(|| anyhow::anyhow!("no .app bundle found inside update archive"))?;

    // 3. Verify macOS code signature unless explicitly skipped.
    if !opts.skip_codesign_verify {
        let cs = Command::new("codesign")
            .args(["--verify", "--deep", "--strict"])
            .arg(&staged_app)
            .output()
            .context("run codesign --verify")?;
        if !cs.status.success() {
            bail!(
                "codesign verification failed: {}",
                String::from_utf8_lossy(&cs.stderr).trim()
            );
        }
    }

    let new_ver = {
        let v = read_app_bundle_version(&staged_app);
        if v.is_empty() {
            status.pending_version.clone()
        } else {
            v
        }
    };

    // 4. Atomic swap with backup & rollback.
    let backup_path = parent.join(format!(
        ".Antigravity.app.bak-{}",
        chrono::Utc::now().timestamp_nanos_opt().unwrap_or(0)
    ));
    fs::rename(&app_path, &backup_path).with_context(|| {
        format!(
            "move existing bundle {} to backup {}",
            app_path.display(),
            backup_path.display()
        )
    })?;

    if let Err(err) = fs::rename(&staged_app, &app_path) {
        let _ = fs::rename(&backup_path, &app_path);
        bail!("atomic bundle swap failed (rolled back): {err}");
    }

    let _ = fs::remove_dir_all(&backup_path);

    Ok(ApplyResult {
        applied: true,
        dry_run: false,
        previous_version: status.current_version,
        new_version: new_ver,
        app_path: status.app_path,
        message: "pending update applied cleanly".to_string(),
    })
}

fn extract_zip_safe(zip_path: &Path, dest: &Path) -> Result<()> {
    validate_zip_safe(zip_path)?;
    let file = File::open(zip_path)?;
    let mut archive = ZipArchive::new(file)?;
    for i in 0..archive.len() {
        let mut entry = archive.by_index(i)?;
        let rel = entry.name().replace('\\', "/");
        let out_path = dest.join(&rel);
        if entry.is_dir() {
            fs::create_dir_all(&out_path)?;
        } else {
            if let Some(p) = out_path.parent() {
                fs::create_dir_all(p)?;
            }
            let mut out = File::create(&out_path)?;
            io::copy(&mut entry, &mut out)?;
            #[cfg(unix)]
            if let Some(mode) = entry.unix_mode() {
                use std::os::unix::fs::PermissionsExt;
                let perm = mode & 0o777;
                if perm != 0 {
                    let _ = fs::set_permissions(&out_path, fs::Permissions::from_mode(perm));
                }
            }
        }
    }
    Ok(())
}

fn find_extracted_app(root: &Path) -> Option<PathBuf> {
    let entries = fs::read_dir(root).ok()?;
    for ent in entries.flatten() {
        let p = ent.path();
        if p.is_dir()
            && p.extension()
                .and_then(|e| e.to_str())
                .is_some_and(|e| e.eq_ignore_ascii_case("app"))
        {
            return Some(p);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;
    use zip::write::SimpleFileOptions;

    fn write_test_zip(path: &Path, entries: &[(&str, Option<u32>, &[u8])]) {
        let file = File::create(path).unwrap();
        let mut zw = zip::ZipWriter::new(file);
        for (name, unix_mode, data) in entries {
            let mut opts = SimpleFileOptions::default();
            if let Some(m) = unix_mode {
                opts = opts.unix_permissions(*m);
            }
            zw.start_file(*name, opts).unwrap();
            zw.write_all(data).unwrap();
        }
        zw.finish().unwrap();
    }

    #[test]
    fn validate_zip_safe_rejects_zip_slip_absolute_and_symlinks() {
        let tmp = tempfile::tempdir().unwrap();

        // 1. Safe zip passes
        let safe = tmp.path().join("safe.zip");
        write_test_zip(&safe, &[("Antigravity.app/Contents/Info.plist", Some(0o644), b"<plist/>")]);
        assert!(validate_zip_safe(&safe).is_ok());

        // 2. Parent traversal rejected
        let trav = tmp.path().join("trav.zip");
        write_test_zip(&trav, &[("../../etc/evil", Some(0o644), b"bad")]);
        assert!(validate_zip_safe(&trav).is_err());

        // 3. Windows backslash traversal rejected
        let win_trav = tmp.path().join("win_trav.zip");
        write_test_zip(&win_trav, &[("foo\\..\\..\\evil", Some(0o644), b"bad")]);
        assert!(validate_zip_safe(&win_trav).is_err());

        // 4. Absolute path rejected
        let abs = tmp.path().join("abs.zip");
        write_test_zip(&abs, &[("/etc/passwd", Some(0o644), b"bad")]);
        assert!(validate_zip_safe(&abs).is_err());

        // 5. Symlink entry rejected
        let sym = tmp.path().join("sym.zip");
        {
            let file = File::create(&sym).unwrap();
            let mut zw = zip::ZipWriter::new(file);
            zw.add_symlink("evil_link", "/etc/passwd", SimpleFileOptions::default())
                .unwrap();
            zw.finish().unwrap();
        }
        assert!(validate_zip_safe(&sym).is_err());
    }
}
