use crate::symlinks::{BackupSession, move_to_backup, path_exists_or_symlink, set_dir_mode_700};
use crate::types::SYMLINK_POLICY_NONE;
use anyhow::{Context, Result};
use std::collections::HashSet;
use std::fs;
use std::io::Write;
use std::path::Path;

pub const SHELL_BRIDGE_MARKER: &str = "# agymate-managed-shell-bridge";
pub const SHELL_BRIDGE_VERSION: &str = "v1";

pub const ALL_SHELL_BRIDGE_CANDIDATES: &[&str] =
    &[".zshenv", ".bashrc", ".bash_profile", ".profile"];

pub fn is_shell_bridge_candidate(name: &str) -> bool {
    ALL_SHELL_BRIDGE_CANDIDATES.contains(&name)
}

pub(crate) fn shell_single_quote(s: &str) -> String {
    format!("'{}'", s.replace('\'', "'\"'\"'"))
}

/// Returns the shell startup rc files inside an isolated profile home that AgyMate
/// manages as HOME-restoring bridge shims on Unix.
pub fn shell_bridge_items_for_host(real_home: &Path, os: &str) -> Vec<&'static str> {
    if os == "windows" {
        return Vec::new();
    }
    let mut items = vec![".zshenv", ".bashrc"];
    let has_bash_profile = !real_home.as_os_str().is_empty()
        && path_exists_or_symlink(&real_home.join(".bash_profile"));
    let has_profile =
        !real_home.as_os_str().is_empty() && path_exists_or_symlink(&real_home.join(".profile"));
    if has_bash_profile {
        items.push(".bash_profile");
    }
    if has_profile || !has_bash_profile {
        items.push(".profile");
    }
    items
}

fn trim_trailing_sep(s: &str) -> String {
    let trimmed = s.trim_end_matches(['/', '\\']);
    if trimmed.is_empty() {
        "/".to_string()
    } else {
        trimmed.to_string()
    }
}

fn sandbox_home_match_patterns(profile_home: &Path) -> String {
    let raw = profile_home.to_string_lossy();
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed == "." {
        return String::new();
    }
    let clean_prof = trim_trailing_sep(trimmed);
    let mut patterns = vec![shell_single_quote(&clean_prof)];
    if let Ok(resolved) = fs::canonicalize(profile_home) {
        let clean_resolved = trim_trailing_sep(&resolved.to_string_lossy());
        if !clean_resolved.is_empty() && clean_resolved != clean_prof {
            patterns.push(shell_single_quote(&clean_resolved));
        }
    }
    patterns.join("|")
}

/// Renders the POSIX shell HOME-restoring bridge script for `rc_name`.
pub fn render_shell_bridge_script(real_home: &Path, profile_home: &Path, rc_name: &str) -> String {
    let clean_real = real_home.to_string_lossy().trim().to_string();
    let patterns = sandbox_home_match_patterns(profile_home);
    if clean_real.is_empty() || patterns.is_empty() {
        return String::new();
    }
    let mut b = String::with_capacity(1024);
    b.push_str(&format!("{SHELL_BRIDGE_MARKER} {SHELL_BRIDGE_VERSION}\n"));
    b.push_str("# Keeps sandbox HOME for Antigravity/VS Code startup env probes so isolated\n");
    b.push_str("# profiles remain account-isolated, while restoring host HOME for agent commands\n");
    b.push_str("# and interactive terminals (macOS Keychain, ~/Library/*, host dotfiles).\n");
    b.push_str("_agymate_src_home=\"${AGYMATE_HOST_HOME:-${REAL_HOME:-}}\"\n");
    b.push_str(&format!(
        "[ -n \"$_agymate_src_home\" ] || _agymate_src_home={}\n",
        shell_single_quote(&clean_real)
    ));
    b.push_str("if [ \"$_agymate_src_home\" != \"/\" ]; then\n");
    b.push_str("  _agymate_src_home=\"${_agymate_src_home%/}\"\n");
    b.push_str("fi\n");
    b.push_str("if [ -z \"${ANTIGRAVITY_RESOLVING_ENVIRONMENT:-}\" ] \\\n");
    b.push_str("  && [ -z \"${VSCODE_RESOLVING_ENVIRONMENT:-}\" ] \\\n");
    b.push_str("  && [ -z \"${AGYMATE_KEEP_SANDBOX_HOME:-}\" ]; then\n");
    b.push_str("  _agymate_cur_home=\"${HOME:-}\"\n");
    b.push_str("  if [ \"$_agymate_cur_home\" != \"/\" ]; then\n");
    b.push_str("    _agymate_cur_home=\"${_agymate_cur_home%/}\"\n");
    b.push_str("  fi\n");
    b.push_str("  case \"$_agymate_cur_home\" in\n");
    b.push_str(&format!("    {patterns})\n"));
    b.push_str("      if [ -n \"$_agymate_src_home\" ] && [ -d \"$_agymate_src_home\" ] && [ \"$_agymate_cur_home\" != \"$_agymate_src_home\" ]; then\n");
    b.push_str("        export AGYMATE_SANDBOX_HOME=\"$_agymate_cur_home\"\n");
    b.push_str("        export HOME=\"$_agymate_src_home\"\n");
    b.push_str("      fi\n");
    b.push_str("      ;;\n");
    b.push_str("  esac\n");
    b.push_str("  unset _agymate_cur_home\n");
    b.push_str("fi\n");
    b.push_str(&format!(
        "if [ -n \"$_agymate_src_home\" ] && [ -r \"$_agymate_src_home/{rc_name}\" ]; then\n"
    ));
    b.push_str(&format!("  . \"$_agymate_src_home/{rc_name}\"\n"));
    b.push_str("fi\n");
    b.push_str("unset _agymate_src_home\n");
    b
}

pub fn is_managed_shell_bridge_file(path: &Path) -> Option<String> {
    let linfo = fs::symlink_metadata(path).ok()?;
    if linfo.is_dir() || linfo.file_type().is_symlink() {
        return None;
    }
    let raw = fs::read_to_string(path).ok()?;
    if raw.contains(SHELL_BRIDGE_MARKER) {
        Some(raw)
    } else {
        None
    }
}

/// Atomically writes `data` to `dst` via temp file + rename (0o600), NEVER following symlinks.
pub fn write_file_atomic_no_follow(dst: &Path, data: &[u8], unix_mode: u32) -> Result<()> {
    let parent = dst
        .parent()
        .ok_or_else(|| anyhow::anyhow!("destination has no parent: {}", dst.display()))?;
    fs::create_dir_all(parent)
        .with_context(|| format!("create parent dir {}", parent.display()))?;
    set_dir_mode_700(parent);

    let mut tmp = tempfile::Builder::new()
        .prefix(".agymate-bridge-")
        .suffix(".tmp")
        .tempfile_in(parent)
        .with_context(|| format!("create temp bridge file in {}", parent.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(tmp.path(), fs::Permissions::from_mode(unix_mode))?;
    }
    #[cfg(not(unix))]
    let _ = unix_mode;

    tmp.write_all(data)?;
    tmp.as_file().sync_all()?;
    tmp.persist(dst)
        .map_err(|e| anyhow::anyhow!("atomic rename to {} failed: {}", dst.display(), e.error))?;
    Ok(())
}

/// Installs or updates AgyMate-managed shell rc bridge shims inside `profile_home`.
/// Returns `(updated, migrated)`.
pub fn sync_shell_home_bridge(
    real_home: &Path,
    profile_home: &Path,
    policy: &str,
    os: &str,
    migrate_shadowed: bool,
    mut backup: Option<&mut BackupSession>,
) -> (Vec<String>, Vec<String>) {
    let mut updated = Vec::new();
    let mut migrated = Vec::new();

    if os == "windows"
        || real_home.as_os_str().is_empty()
        || !profile_home.is_dir()
        || real_home == profile_home
    {
        return (updated, migrated);
    }

    if policy == SYMLINK_POLICY_NONE {
        for rc_name in ALL_SHELL_BRIDGE_CANDIDATES {
            let dst = profile_home.join(rc_name);
            if is_managed_shell_bridge_file(&dst).is_some() && fs::remove_file(&dst).is_ok() {
                updated.push((*rc_name).to_string());
            }
        }
        return (updated, migrated);
    }

    let desired = shell_bridge_items_for_host(real_home, os);
    let desired_set: HashSet<&str> = desired.iter().copied().collect();

    for rc_name in &desired {
        let want = render_shell_bridge_script(real_home, profile_home, rc_name);
        if want.is_empty() {
            continue;
        }
        let dst = profile_home.join(rc_name);
        match fs::symlink_metadata(&dst) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                if write_file_atomic_no_follow(&dst, want.as_bytes(), 0o600).is_ok() {
                    updated.push((*rc_name).to_string());
                }
            }
            Err(_) => {}
            Ok(linfo) if linfo.file_type().is_symlink() => {
                // Atomically replace legacy host symlink without writing through it.
                if write_file_atomic_no_follow(&dst, want.as_bytes(), 0o600).is_ok() {
                    updated.push((*rc_name).to_string());
                }
            }
            Ok(_) => {
                if let Some(raw) = is_managed_shell_bridge_file(&dst) {
                    if raw != want
                        && write_file_atomic_no_follow(&dst, want.as_bytes(), 0o600).is_ok()
                    {
                        updated.push((*rc_name).to_string());
                    }
                    continue;
                }
                if !migrate_shadowed {
                    continue;
                }
                if let Some(bs) = backup.as_deref_mut()
                    && let Ok(backup_dst) = move_to_backup(&dst, rc_name, bs)
                {
                    if write_file_atomic_no_follow(&dst, want.as_bytes(), 0o600).is_ok() {
                        updated.push((*rc_name).to_string());
                        migrated.push((*rc_name).to_string());
                    } else {
                        let _ = fs::rename(&backup_dst, &dst);
                    }
                }
            }
        }
    }

    // Remove stale managed bridge files that are no longer desired.
    for rc_name in ALL_SHELL_BRIDGE_CANDIDATES {
        if desired_set.contains(rc_name) {
            continue;
        }
        let dst = profile_home.join(rc_name);
        if is_managed_shell_bridge_file(&dst).is_some() {
            let _ = fs::remove_file(&dst);
        }
    }

    (updated, migrated)
}

/// Reports whether an isolated profile on Unix is missing an up-to-date shell HOME bridge.
pub fn is_shell_bridge_missing(
    real_home: &Path,
    profile_home: &Path,
    policy: &str,
    os: &str,
) -> bool {
    if os == "windows"
        || policy == SYMLINK_POLICY_NONE
        || real_home.as_os_str().is_empty()
        || !profile_home.is_dir()
        || real_home == profile_home
    {
        return false;
    }
    for rc_name in shell_bridge_items_for_host(real_home, os) {
        let want = render_shell_bridge_script(real_home, profile_home, rc_name);
        if want.is_empty() {
            continue;
        }
        let dst = profile_home.join(rc_name);
        match is_managed_shell_bridge_file(&dst) {
            Some(raw) if raw == want => {}
            _ => return true,
        }
    }
    false
}
