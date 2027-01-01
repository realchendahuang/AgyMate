//! Cross-platform CLI shim generator for `~/.local/bin/{geminidock,grun,gswarm}` (`.cmd` on Windows).

use agymate_core::binary::resolve_cli_binary;
use agymate_core::paths::{host_home_dir, write_bytes_atomic};
use anyhow::Result;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};

pub const SHIM_NAMES: &[&str] = &["geminidock", "grun", "gswarm"];

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ShimReport {
    pub bin_dir: String,
    pub agymate_bin: String,
    pub installed: Vec<String>,
    pub removed: Vec<String>,
}

pub fn default_shim_dir() -> PathBuf {
    host_home_dir().join(".local").join("bin")
}

/// Renders the Unix POSIX shell shim for `geminidock`, `grun`, or `gswarm`.
pub fn render_unix_shim(name: &str, agymate_bin: &str) -> String {
    let quoted_bin = format!("'{}'", agymate_bin.replace('\'', "'\\''"));
    match name {
        "geminidock" => format!(
            "#!/usr/bin/env sh\n# Managed by AgyMate\nexec {quoted_bin} dock \"$@\"\n"
        ),
        "gswarm" => format!(
            "#!/usr/bin/env sh\n# Managed by AgyMate\nexec {quoted_bin} swarm \"$@\"\n"
        ),
        "grun" => format!(
            r#"#!/usr/bin/env sh
# Managed by AgyMate
if [ "$#" -eq 0 ]; then
  exec {quoted_bin} dock status
fi
case "$1" in
  run|mode|on|off|auto|status|check|batch|batches|watch|peek|steer|cancel|stop|gc|perf|chat|media|install-shim|install-shell-mcp|guardian|mcp|shell-mcp|debug|dump|dismiss-backup|dismiss-backup-prompt|conv-activity|conv-health|prepare-pool|pool-free|pool-status|setup-roots|connect-folder|build-helper|rename-conv|read-model|print-mcp-config|followup|resume|list|resolve-mount|-h|--help)
    exec {quoted_bin} dock "$@"
    ;;
  *)
    exec {quoted_bin} dock run "$@"
    ;;
esac
"#
        ),
        _ => format!("#!/usr/bin/env sh\nexec {quoted_bin} \"$@\"\n"),
    }
}

/// Renders the Windows `.cmd` shim for `geminidock`, `grun`, or `gswarm`.
pub fn render_windows_shim(name: &str, agymate_bin: &str) -> String {
    let bin = format!("\"{}\"", agymate_bin.replace('"', "\"\""));
    match name {
        "geminidock" => format!("@echo off\r\n{bin} dock %*\r\n"),
        "gswarm" => format!("@echo off\r\n{bin} swarm %*\r\n"),
        "grun" => format!(
            "@echo off\r\n\
if \"%~1\"==\"\" (\r\n  {bin} dock status\r\n  exit /b %ERRORLEVEL%\r\n)\r\n\
for %%C in (run mode on off auto status check batch batches watch peek steer cancel stop gc perf chat media install-shim install-shell-mcp guardian mcp shell-mcp debug dump dismiss-backup dismiss-backup-prompt conv-activity conv-health prepare-pool pool-free pool-status setup-roots connect-folder build-helper rename-conv read-model print-mcp-config followup resume list resolve-mount -h --help) do (\r\n  if /I \"%~1\"==\"%%C\" (\r\n    {bin} dock %*\r\n    exit /b %ERRORLEVEL%\r\n  )\r\n)\r\n\
{bin} dock run %*\r\n"
        ),
        _ => format!("@echo off\r\n{bin} %*\r\n"),
    }
}

/// Installs `{geminidock,grun,gswarm}` shims into `bin_dir` (default `~/.local/bin`).
pub fn install_shims(
    bin_dir_override: Option<&Path>,
    cli_bin_override: Option<&str>,
    dry_run: bool,
) -> Result<ShimReport> {
    let bin_dir = bin_dir_override
        .map(Path::to_path_buf)
        .unwrap_or_else(default_shim_dir);
    let agymate_bin = resolve_cli_binary(cli_bin_override)
        .to_string_lossy()
        .into_owned();
    let mut report = ShimReport {
        bin_dir: bin_dir.to_string_lossy().into_owned(),
        agymate_bin: agymate_bin.clone(),
        ..Default::default()
    };

    for &name in SHIM_NAMES {
        let filename = if cfg!(windows) {
            format!("{name}.cmd")
        } else {
            name.to_string()
        };
        let path = bin_dir.join(&filename);
        if !dry_run {
            let content = if cfg!(windows) {
                render_windows_shim(name, &agymate_bin)
            } else {
                render_unix_shim(name, &agymate_bin)
            };
            write_bytes_atomic(&path, content.as_bytes(), 0o755)?;
        }
        report.installed.push(path.to_string_lossy().into_owned());
    }
    Ok(report)
}

/// Uninstalls `{geminidock,grun,gswarm}` shims from `bin_dir` (default `~/.local/bin`).
pub fn uninstall_shims(bin_dir_override: Option<&Path>, dry_run: bool) -> Result<ShimReport> {
    let bin_dir = bin_dir_override
        .map(Path::to_path_buf)
        .unwrap_or_else(default_shim_dir);
    let mut report = ShimReport {
        bin_dir: bin_dir.to_string_lossy().into_owned(),
        ..Default::default()
    };

    for &name in SHIM_NAMES {
        for candidate in [bin_dir.join(name), bin_dir.join(format!("{name}.cmd"))] {
            if candidate.exists() {
                if !dry_run {
                    fs::remove_file(&candidate)?;
                }
                report.removed.push(candidate.to_string_lossy().into_owned());
            }
        }
    }
    Ok(report)
}

/// Installs the `gemini-shell-mcp` entry into Gemini.app / Antigravity MCP config (`~/.gemini/settings.json`).
pub fn install_shell_mcp_config(dry_run: bool) -> Result<PathBuf> {
    let settings_path = host_home_dir().join(".gemini").join("settings.json");
    if dry_run {
        return Ok(settings_path);
    }
    let cli_bin = resolve_cli_binary(None).to_string_lossy().into_owned();
    let mut doc: serde_json::Value = fs::read_to_string(&settings_path)
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .filter(|v: &serde_json::Value| v.is_object())
        .unwrap_or_else(|| serde_json::json!({}));

    let servers = doc
        .as_object_mut()
        .unwrap()
        .entry("mcpServers")
        .or_insert_with(|| serde_json::json!({}));
    if let Some(map) = servers.as_object_mut() {
        map.insert(
            "gemini-shell-mcp".to_string(),
            serde_json::json!({
                "command": cli_bin,
                "args": ["dock", "shell-mcp"],
            }),
        );
    }
    let mut bytes = serde_json::to_vec_pretty(&doc)?;
    bytes.push(b'\n');
    write_bytes_atomic(&settings_path, &bytes, 0o600)?;
    Ok(settings_path)
}
