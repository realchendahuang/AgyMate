use crate::paths::host_home_dir;
use std::path::{Path, PathBuf};

/// Returns true if `path` points to a macOS `.app` desktop bundle executable or `agymate-desktop`.
pub fn is_desktop_app_executable(path: &Path) -> bool {
    let lower = path.to_string_lossy().to_ascii_lowercase();
    if lower.contains(".app/contents/macos/") || lower.contains(".app\\contents\\macos\\") {
        return true;
    }
    matches!(
        path.file_name()
            .and_then(|n| n.to_str())
            .map(|s| s.to_ascii_lowercase())
            .as_deref(),
        Some("agymate-desktop" | "agymate-desktop.exe")
    )
}

/// Returns true if `path` is a valid CLI `agymate` binary (not the desktop companion).
pub fn is_cli_binary_path(path: &Path) -> bool {
    if is_desktop_app_executable(path) {
        return false;
    }
    matches!(
        path.file_name()
            .and_then(|n| n.to_str())
            .map(|s| s.to_ascii_lowercase())
            .as_deref(),
        Some("agymate" | "agymate.exe")
    )
}

/// Resolves the `agymate` CLI binary path with explicit -> current_exe -> PATH -> `~/.local/bin/agymate`.
pub fn resolve_cli_binary(explicit: Option<&str>) -> PathBuf {
    if let Some(p) = explicit
        && !p.trim().is_empty()
    {
        return PathBuf::from(p.trim());
    }
    if let Ok(exe) = std::env::current_exe()
        && is_cli_binary_path(&exe)
    {
        return exe;
    }
    if let Ok(path_var) = std::env::var("PATH") {
        let bin_name = if cfg!(windows) {
            "agymate.exe"
        } else {
            "agymate"
        };
        for dir in std::env::split_paths(&path_var) {
            let candidate = dir.join(bin_name);
            if candidate.is_file() && is_cli_binary_path(&candidate) {
                return candidate;
            }
        }
    }
    let fallback_name = if cfg!(windows) {
        "agymate.exe"
    } else {
        "agymate"
    };
    host_home_dir().join(".local").join("bin").join(fallback_name)
}
