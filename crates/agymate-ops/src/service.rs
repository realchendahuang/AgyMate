//! Cross-platform background service management (macOS launchd LaunchAgent,
//! Linux systemd --user unit, Windows stub) with sandbox and desktop-binary guards.

use agymate_core::binary::{is_desktop_app_executable, resolve_cli_binary};
use agymate_core::paths::{
    expand_tilde, host_home_dir, is_isolated_sandbox_home, write_bytes_atomic,
};
use anyhow::{Context, Result, bail};
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

/// Neutral macOS LaunchAgent label for AgyMate Hub.
pub const LAUNCHD_LABEL: &str = "io.agymate.hub";
/// Legacy personal macOS LaunchAgent label migrated automatically during install/uninstall.
pub const LEGACY_LAUNCHD_LABEL: &str = "com.realchendahuang.agymate.hub";
/// Linux systemd `--user` unit filename.
pub const SYSTEMD_UNIT_NAME: &str = "agymate.service";

/// Describes installation and runtime state of the AgyMate Hub background service.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ServiceStatus {
    pub installed: bool,
    pub running: bool,
    pub platform: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub unit_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub binary_path: String,
    pub label: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub details: String,
}

/// Returns `~/Library/LaunchAgents/io.agymate.hub.plist` under `home_dir`.
pub fn launchd_plist_path(home_dir: &Path) -> PathBuf {
    home_dir
        .join("Library")
        .join("LaunchAgents")
        .join(format!("{LAUNCHD_LABEL}.plist"))
}

/// Returns the legacy macOS LaunchAgent plist path under `home_dir`.
pub fn legacy_launchd_plist_path(home_dir: &Path) -> PathBuf {
    home_dir
        .join("Library")
        .join("LaunchAgents")
        .join(format!("{LEGACY_LAUNCHD_LABEL}.plist"))
}

/// Returns `~/.config/systemd/user/agymate.service` (honoring `XDG_CONFIG_HOME` when not isolated).
pub fn systemd_unit_path(home_dir: &Path) -> PathBuf {
    if !is_isolated_sandbox_home()
        && let Ok(xdg) = std::env::var("XDG_CONFIG_HOME")
        && !xdg.trim().is_empty()
    {
        return PathBuf::from(xdg.trim())
            .join("systemd")
            .join("user")
            .join(SYSTEMD_UNIT_NAME);
    }
    home_dir
        .join(".config")
        .join("systemd")
        .join("user")
        .join(SYSTEMD_UNIT_NAME)
}

/// Resolves and validates the CLI executable to register as the Hub background service.
/// Explicitly rejects macOS `.app` desktop binaries.
pub fn resolve_service_binary(bin_override: Option<&str>) -> Result<PathBuf> {
    let candidate = if let Some(raw) = bin_override
        && !raw.trim().is_empty()
    {
        expand_tilde(raw.trim())
    } else {
        resolve_cli_binary(None)
    };

    if is_desktop_app_executable(&candidate) {
        bail!(
            "refusing to register desktop app executable as Hub service: {}",
            candidate.display()
        );
    }
    let abs = if candidate.is_absolute() {
        candidate
    } else {
        std::env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .join(candidate)
    };
    let canonical = fs::canonicalize(&abs).unwrap_or(abs);
    if is_desktop_app_executable(&canonical) {
        bail!(
            "refusing to register desktop app executable as Hub service: {}",
            canonical.display()
        );
    }
    Ok(canonical)
}

fn ensure_not_isolated_home() -> Result<()> {
    if is_isolated_sandbox_home() {
        bail!("refusing to mutate host background service from an isolated sandbox HOME");
    }
    Ok(())
}

fn xml_escape(s: &str) -> String {
    s.replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
        .replace('\'', "&apos;")
}

/// Renders a macOS LaunchAgent plist running `<bin_path> serve`.
pub fn render_launchd_plist(bin_path: &Path, home_dir: &Path) -> String {
    let log_dir = home_dir.join("Library").join("Logs").join("agymate");
    let out_log = log_dir.join("agymate-hub.out.log");
    let err_log = log_dir.join("agymate-hub.err.log");
    let local_bin = home_dir.join(".local").join("bin");
    let path_env = format!(
        "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:{}",
        local_bin.display()
    );

    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>{label}</string>
  <key>ProgramArguments</key>
  <array>
    <string>{bin}</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>{path_env}</string>
  </dict>
  <key>StandardOutPath</key>
  <string>{out_log}</string>
  <key>StandardErrorPath</key>
  <string>{err_log}</string>
</dict>
</plist>
"#,
        label = xml_escape(LAUNCHD_LABEL),
        bin = xml_escape(&bin_path.to_string_lossy()),
        path_env = xml_escape(&path_env),
        out_log = xml_escape(&out_log.to_string_lossy()),
        err_log = xml_escape(&err_log.to_string_lossy()),
    )
}

fn escape_systemd_arg(s: &str) -> String {
    s.replace('\\', "\\\\")
        .replace('"', "\\\"")
        .replace('%', "%%")
        .replace('$', "$$")
}

/// Renders a Linux systemd `--user` unit running `<bin_path> serve`.
pub fn render_systemd_unit(bin_path: &Path) -> String {
    format!(
        r#"[Unit]
Description=AgyMate Local Hub
After=network.target

[Service]
Type=simple
Environment="PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin"
ExecStart="{bin}" serve
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
"#,
        bin = escape_systemd_arg(&bin_path.to_string_lossy())
    )
}

fn run_cmd(program: &str, args: &[&str]) -> std::io::Result<std::process::Output> {
    Command::new(program).args(args).output()
}

#[cfg(unix)]
fn current_uid() -> u32 {
    unsafe { libc::getuid() }
}

/// Installs (or updates) and starts the AgyMate Hub background service.
pub fn install_service(bin_override: Option<&str>) -> Result<ServiceStatus> {
    ensure_not_isolated_home()?;
    let bin = resolve_service_binary(bin_override)?;
    let home = host_home_dir();

    if cfg!(target_os = "macos") {
        install_launchd(&bin, &home)
    } else if cfg!(target_os = "linux") {
        install_systemd(&bin, &home)
    } else {
        bail!(
            "background service registration is unsupported on {}; run `{} serve` directly",
            std::env::consts::OS,
            bin.display()
        )
    }
}

/// Stops and removes the AgyMate Hub background service (and any legacy unit).
pub fn uninstall_service() -> Result<ServiceStatus> {
    ensure_not_isolated_home()?;
    let home = host_home_dir();

    if cfg!(target_os = "macos") {
        uninstall_launchd(&home)
    } else if cfg!(target_os = "linux") {
        uninstall_systemd(&home)
    } else {
        Ok(ServiceStatus {
            installed: false,
            running: false,
            platform: std::env::consts::OS.to_string(),
            unit_path: String::new(),
            binary_path: String::new(),
            label: String::new(),
            details: "unsupported platform".to_string(),
        })
    }
}

/// Restarts the installed AgyMate Hub background service.
pub fn restart_service() -> Result<ServiceStatus> {
    ensure_not_isolated_home()?;
    let home = host_home_dir();

    if cfg!(target_os = "macos") {
        #[cfg(unix)]
        {
            let target = format!("gui/{}/{LAUNCHD_LABEL}", current_uid());
            let plist = launchd_plist_path(&home);
            if !plist.is_file() {
                bail!("LaunchAgent not installed at {}", plist.display());
            }
            let domain = format!("gui/{}", current_uid());
            if run_cmd("launchctl", &["print", &target])
                .map(|o| !o.status.success())
                .unwrap_or(true)
            {
                let _ = run_cmd("launchctl", &["bootstrap", &domain, &plist.to_string_lossy()]);
            }
            let out = run_cmd("launchctl", &["kickstart", "-k", &target])
                .context("run launchctl kickstart")?;
            if !out.status.success() {
                bail!(
                    "launchctl kickstart failed: {}",
                    String::from_utf8_lossy(&out.stderr).trim()
                );
            }
            Ok(service_status())
        }
        #[cfg(not(unix))]
        {
            let _ = home;
            unreachable!()
        }
    } else if cfg!(target_os = "linux") {
        let out = run_cmd("systemctl", &["--user", "restart", SYSTEMD_UNIT_NAME])
            .context("run systemctl --user restart")?;
        if !out.status.success() {
            bail!(
                "systemctl restart failed: {}",
                String::from_utf8_lossy(&out.stderr).trim()
            );
        }
        Ok(service_status())
    } else {
        bail!(
            "background service restart is unsupported on {}",
            std::env::consts::OS
        )
    }
}

/// Inspects the current installation and runtime status of the Hub background service.
pub fn service_status() -> ServiceStatus {
    let home = host_home_dir();
    if cfg!(target_os = "macos") {
        status_launchd(&home)
    } else if cfg!(target_os = "linux") {
        status_systemd(&home)
    } else {
        ServiceStatus {
            installed: false,
            running: false,
            platform: std::env::consts::OS.to_string(),
            unit_path: String::new(),
            binary_path: String::new(),
            label: String::new(),
            details: "unsupported platform (run `agymate serve` manually)".to_string(),
        }
    }
}

#[cfg(target_os = "macos")]
fn cleanup_legacy_launchd(domain: &str, home: &Path) -> bool {
    let legacy_path = legacy_launchd_plist_path(home);
    let had_file = legacy_path.is_file();
    let legacy_target = format!("{domain}/{LEGACY_LAUNCHD_LABEL}");
    let loaded = run_cmd("launchctl", &["print", &legacy_target])
        .map(|o| o.status.success())
        .unwrap_or(false);
    if loaded {
        let _ = run_cmd("launchctl", &["bootout", &legacy_target]);
    }
    if had_file {
        let _ = fs::remove_file(&legacy_path);
    }
    had_file || loaded
}

#[cfg(target_os = "macos")]
fn install_launchd(bin: &Path, home: &Path) -> Result<ServiceStatus> {
    let log_dir = home.join("Library").join("Logs").join("agymate");
    fs::create_dir_all(&log_dir).with_context(|| format!("create log dir {}", log_dir.display()))?;

    let plist_path = launchd_plist_path(home);
    let content = render_launchd_plist(bin, home);
    write_bytes_atomic(&plist_path, content.as_bytes(), 0o644)?;

    let domain = format!("gui/{}", current_uid());
    let target = format!("{domain}/{LAUNCHD_LABEL}");
    let migrated = cleanup_legacy_launchd(&domain, home);

    if run_cmd("launchctl", &["print", &target])
        .map(|o| o.status.success())
        .unwrap_or(false)
    {
        let _ = run_cmd("launchctl", &["bootout", &target]);
        for _ in 0..20 {
            if run_cmd("launchctl", &["print", &target])
                .map(|o| !o.status.success())
                .unwrap_or(true)
            {
                break;
            }
            std::thread::sleep(Duration::from_millis(150));
        }
    }

    let plist_str = plist_path.to_string_lossy().into_owned();
    let mut bootstrapped = false;
    let mut last_err = String::new();
    for _ in 0..5 {
        match run_cmd("launchctl", &["bootstrap", &domain, &plist_str]) {
            Ok(o) if o.status.success() => {
                bootstrapped = true;
                break;
            }
            Ok(o) => {
                last_err = String::from_utf8_lossy(&o.stderr).trim().to_string();
                if run_cmd("launchctl", &["print", &target])
                    .map(|p| p.status.success())
                    .unwrap_or(false)
                {
                    bootstrapped = true;
                    break;
                }
            }
            Err(e) => last_err = e.to_string(),
        }
        std::thread::sleep(Duration::from_millis(200));
    }
    if !bootstrapped {
        bail!("launchctl bootstrap failed: {last_err}");
    }

    let out = run_cmd("launchctl", &["kickstart", "-k", &target])
        .context("run launchctl kickstart")?;
    if !out.status.success() {
        bail!(
            "launchctl kickstart failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }

    let mut st = status_launchd(home);
    if migrated {
        st.details = format!("migrated from {LEGACY_LAUNCHD_LABEL}; {}", st.details);
    }
    Ok(st)
}

#[cfg(not(target_os = "macos"))]
fn install_launchd(_bin: &Path, _home: &Path) -> Result<ServiceStatus> {
    bail!("launchd is only available on macOS")
}

#[cfg(target_os = "macos")]
fn uninstall_launchd(home: &Path) -> Result<ServiceStatus> {
    let domain = format!("gui/{}", current_uid());
    let migrated = cleanup_legacy_launchd(&domain, home);
    let target = format!("{domain}/{LAUNCHD_LABEL}");
    let _ = run_cmd("launchctl", &["bootout", &target]);

    let plist_path = launchd_plist_path(home);
    if plist_path.exists() {
        fs::remove_file(&plist_path)
            .with_context(|| format!("remove plist {}", plist_path.display()))?;
    }

    Ok(ServiceStatus {
        installed: false,
        running: false,
        platform: "macos".to_string(),
        unit_path: plist_path.to_string_lossy().into_owned(),
        binary_path: String::new(),
        label: LAUNCHD_LABEL.to_string(),
        details: if migrated {
            format!("removed {LAUNCHD_LABEL} and legacy {LEGACY_LAUNCHD_LABEL}")
        } else {
            format!("removed {LAUNCHD_LABEL}")
        },
    })
}

#[cfg(not(target_os = "macos"))]
fn uninstall_launchd(_home: &Path) -> Result<ServiceStatus> {
    bail!("launchd is only available on macOS")
}

fn extract_plist_binary(plist_path: &Path) -> String {
    let Ok(raw) = fs::read_to_string(plist_path) else {
        return String::new();
    };
    if let Some(arr_start) = raw.find("<key>ProgramArguments</key>")
        && let Some(str_start) = raw[arr_start..].find("<string>")
    {
        let after = &raw[arr_start + str_start + "<string>".len()..];
        if let Some(end) = after.find("</string>") {
            return after[..end].trim().to_string();
        }
    }
    String::new()
}

fn status_launchd(home: &Path) -> ServiceStatus {
    let plist_path = launchd_plist_path(home);
    let installed = plist_path.is_file();
    let binary_path = extract_plist_binary(&plist_path);

    let mut running = false;
    let mut details = if installed {
        "installed".to_string()
    } else {
        "not installed".to_string()
    };

    #[cfg(unix)]
    if cfg!(target_os = "macos") {
        let target = format!("gui/{}/{LAUNCHD_LABEL}", current_uid());
        if let Ok(out) = run_cmd("launchctl", &["print", &target])
            && out.status.success()
        {
            let stdout = String::from_utf8_lossy(&out.stdout);
            running = stdout.contains("state = running") || stdout.contains("pid = ");
            let mut state_str = String::new();
            let mut pid_str = String::new();
            for line in stdout.lines() {
                let t = line.trim();
                if let Some(s) = t.strip_prefix("state = ") {
                    state_str = s.to_string();
                } else if let Some(p) = t.strip_prefix("pid = ") {
                    pid_str = p.to_string();
                }
            }
            if !pid_str.is_empty() && !state_str.is_empty() {
                details = format!("state={state_str} pid={pid_str}");
            } else if !state_str.is_empty() {
                details = format!("state={state_str}");
            } else {
                details = "loaded".to_string();
            }
        }
    }

    ServiceStatus {
        installed,
        running,
        platform: "macos".to_string(),
        unit_path: plist_path.to_string_lossy().into_owned(),
        binary_path,
        label: LAUNCHD_LABEL.to_string(),
        details,
    }
}

fn install_systemd(bin: &Path, home: &Path) -> Result<ServiceStatus> {
    let unit_path = systemd_unit_path(home);
    let already_installed = unit_path.is_file();
    let unit_text = render_systemd_unit(bin);
    write_bytes_atomic(&unit_path, unit_text.as_bytes(), 0o644)?;

    let out = run_cmd("systemctl", &["--user", "daemon-reload"])
        .context("run systemctl --user daemon-reload")?;
    if !out.status.success() {
        bail!(
            "systemctl daemon-reload failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }
    let out = run_cmd("systemctl", &["--user", "enable", "--now", SYSTEMD_UNIT_NAME])
        .context("run systemctl --user enable --now")?;
    if !out.status.success() {
        bail!(
            "systemctl enable --now failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }
    if already_installed {
        let out = run_cmd("systemctl", &["--user", "restart", SYSTEMD_UNIT_NAME])
            .context("run systemctl --user restart")?;
        if !out.status.success() {
            bail!(
                "systemctl restart failed: {}",
                String::from_utf8_lossy(&out.stderr).trim()
            );
        }
    }
    Ok(status_systemd(home))
}

fn uninstall_systemd(home: &Path) -> Result<ServiceStatus> {
    let _ = run_cmd("systemctl", &["--user", "disable", "--now", SYSTEMD_UNIT_NAME]);
    let unit_path = systemd_unit_path(home);
    if unit_path.exists() {
        fs::remove_file(&unit_path)
            .with_context(|| format!("remove unit {}", unit_path.display()))?;
    }
    let _ = run_cmd("systemctl", &["--user", "daemon-reload"]);
    Ok(ServiceStatus {
        installed: false,
        running: false,
        platform: "linux".to_string(),
        unit_path: unit_path.to_string_lossy().into_owned(),
        binary_path: String::new(),
        label: SYSTEMD_UNIT_NAME.to_string(),
        details: format!("removed {SYSTEMD_UNIT_NAME}"),
    })
}

fn extract_systemd_binary(unit_path: &Path) -> String {
    let Ok(raw) = fs::read_to_string(unit_path) else {
        return String::new();
    };
    for line in raw.lines() {
        if let Some(rest) = line.trim().strip_prefix("ExecStart=") {
            let trimmed = rest.trim();
            if let Some(quoted) = trimmed.strip_prefix('"')
                && let Some(end) = quoted.find('"')
            {
                return quoted[..end].to_string();
            }
            return trimmed.split_whitespace().next().unwrap_or("").to_string();
        }
    }
    String::new()
}

fn status_systemd(home: &Path) -> ServiceStatus {
    let unit_path = systemd_unit_path(home);
    let installed = unit_path.is_file();
    let binary_path = extract_systemd_binary(&unit_path);
    let mut running = false;
    let mut details = if installed {
        "installed".to_string()
    } else {
        "not installed".to_string()
    };

    if let Ok(out) = run_cmd("systemctl", &["--user", "is-active", SYSTEMD_UNIT_NAME]) {
        let state = String::from_utf8_lossy(&out.stdout).trim().to_string();
        running = out.status.success() && state == "active";
        if !state.is_empty() {
            details = state;
        }
    }

    ServiceStatus {
        installed,
        running,
        platform: "linux".to_string(),
        unit_path: unit_path.to_string_lossy().into_owned(),
        binary_path,
        label: SYSTEMD_UNIT_NAME.to_string(),
        details,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_desktop_app_executable() {
        let res = resolve_service_binary(Some("/Applications/AgyMate.app/Contents/MacOS/AgyMate"));
        assert!(res.is_err());

        let res2 = resolve_service_binary(Some("/usr/local/bin/agymate-desktop"));
        assert!(res2.is_err());

        let ok = resolve_service_binary(Some("/usr/local/bin/agymate"));
        assert!(ok.is_ok());
    }

    #[test]
    fn renders_valid_launchd_and_systemd_units() {
        let plist = render_launchd_plist(
            Path::new("/Users/alice/.local/bin/agymate"),
            Path::new("/Users/alice"),
        );
        assert!(plist.contains("<string>io.agymate.hub</string>"));
        assert!(plist.contains("<string>/Users/alice/.local/bin/agymate</string>"));
        assert!(plist.contains("<string>serve</string>"));

        let unit = render_systemd_unit(Path::new("/home/alice/.local/bin/agymate"));
        assert!(unit.contains("ExecStart=\"/home/alice/.local/bin/agymate\" serve"));
        assert!(unit.contains("WantedBy=default.target"));
    }
}
