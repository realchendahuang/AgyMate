//! Embedded macOS Swift Accessibility helper (`axhelper/*.swift`) & Windows PowerShell UIA runner.

#[cfg(target_os = "macos")]
use crate::gate::get_gemini_app_pids;
#[cfg(target_os = "windows")]
use crate::gate::is_gemini_app_running;
use crate::types::{EXIT_HELPER_ERROR, EXIT_OK, EXIT_TIMEOUT, HelperResponse, PlatformInfo};
use agymate_core::paths::{config_dir, data_dir, write_bytes_atomic};
use anyhow::{Context, Result, bail};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{LazyLock, Mutex};
use std::time::Duration;

/// All 8 embedded Swift Accessibility helper modules (compiled on-demand on macOS).
pub const EMBEDDED_SWIFT_MODULES: &[(&str, &str)] = &[
    ("00_common.swift", include_str!("../axhelper/00_common.swift")),
    ("10_ax_core.swift", include_str!("../axhelper/10_ax_core.swift")),
    (
        "20_media_and_features.swift",
        include_str!("../axhelper/20_media_and_features.swift"),
    ),
    ("30_dispatch.swift", include_str!("../axhelper/30_dispatch.swift")),
    ("40_conv_ops.swift", include_str!("../axhelper/40_conv_ops.swift")),
    (
        "50_approval_and_locks.swift",
        include_str!("../axhelper/50_approval_and_locks.swift"),
    ),
    ("60_guardian.swift", include_str!("../axhelper/60_guardian.swift")),
    ("main.swift", include_str!("../axhelper/main.swift")),
];

pub const DEFAULT_GEMINI_APP_PATH_MACOS: &str = "/Applications/Gemini.app";
pub const BUILTIN_WINDOWS_UIA_HELPER: &str = "__builtin_windows_uia__";

static EMBEDDED_HELPER_SHA256: LazyLock<String> = LazyLock::new(|| {
    let mut hasher = Sha256::new();
    for (name, src) in EMBEDDED_SWIFT_MODULES {
        hasher.update(name.as_bytes());
        hasher.update([0u8]);
        hasher.update(src.as_bytes());
        hasher.update([0u8]);
    }
    hex::encode(hasher.finalize())
});

static HELPER_BUILD_MU: LazyLock<Mutex<()>> = LazyLock::new(|| Mutex::new(()));

/// Returns the deterministic SHA-256 digest of all 8 embedded Swift helper modules.
pub fn embedded_helper_sha256() -> &'static str {
    &EMBEDDED_HELPER_SHA256
}

/// Default path for the compiled macOS `gemini-ax-helper` binary.
pub fn default_helper_cache_path() -> PathBuf {
    data_dir().join("dock").join("gemini-ax-helper")
}

/// Path for hot-overridable Windows UIA selector configuration.
pub fn win_uia_selectors_path() -> PathBuf {
    config_dir().join("win_uia_selectors.json")
}

/// Windows UIA button & control selectors, hot-overridable via `~/.config/agymate/win_uia_selectors.json`.
/// Deny keywords are ALWAYS checked strictly before Approve keywords.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WinUiaSelectors {
    #[serde(default = "default_win_process_names")]
    pub process_names: Vec<String>,
    #[serde(default = "default_win_deny_keywords")]
    pub deny_keywords: Vec<String>,
    #[serde(default = "default_win_approve_keywords")]
    pub approve_keywords: Vec<String>,
    #[serde(default = "default_win_composer_names")]
    pub composer_names: Vec<String>,
    #[serde(default = "default_win_send_names")]
    pub send_button_names: Vec<String>,
}

fn default_win_process_names() -> Vec<String> {
    vec!["Gemini".to_string(), "Gemini.exe".to_string()]
}

fn default_win_deny_keywords() -> Vec<String> {
    vec![
        "deny".to_string(),
        "reject".to_string(),
        "cancel".to_string(),
        "decline".to_string(),
        "block".to_string(),
        "don't allow".to_string(),
        "do not allow".to_string(),
        "拒绝".to_string(),
        "取消".to_string(),
        "不允许".to_string(),
        "阻止".to_string(),
    ]
}

fn default_win_approve_keywords() -> Vec<String> {
    vec![
        "allow".to_string(),
        "approve".to_string(),
        "run".to_string(),
        "accept".to_string(),
        "continue".to_string(),
        "允许".to_string(),
        "批准".to_string(),
        "继续".to_string(),
        "运行".to_string(),
    ]
}

fn default_win_composer_names() -> Vec<String> {
    vec![
        "Ask Gemini".to_string(),
        "Message Gemini".to_string(),
        "Prompt".to_string(),
    ]
}

fn default_win_send_names() -> Vec<String> {
    vec!["Send".to_string(), "Submit".to_string(), "发送".to_string()]
}

impl Default for WinUiaSelectors {
    fn default() -> Self {
        Self {
            process_names: default_win_process_names(),
            deny_keywords: default_win_deny_keywords(),
            approve_keywords: default_win_approve_keywords(),
            composer_names: default_win_composer_names(),
            send_button_names: default_win_send_names(),
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum UiaButtonDecision {
    Deny,
    Approve,
    Ignore,
}

impl WinUiaSelectors {
    /// Loads selectors from `override_path` (or `~/.config/agymate/win_uia_selectors.json`),
    /// merging defaults if missing or invalid.
    pub fn load(override_path: Option<&Path>) -> Self {
        let path = override_path
            .map(Path::to_path_buf)
            .unwrap_or_else(win_uia_selectors_path);
        let Ok(raw) = fs::read_to_string(&path) else {
            return Self::default();
        };
        serde_json::from_str(&raw).unwrap_or_default()
    }

    /// Classifies a button label with **Deny checked strictly before Approve**
    /// (so e.g. `"Don't Allow"` or `"拒绝/不允许"` is NEVER misclassified as Approve).
    pub fn classify_button(&self, label: &str) -> UiaButtonDecision {
        let low = label.trim().to_ascii_lowercase();
        if low.is_empty() {
            return UiaButtonDecision::Ignore;
        }
        for kw in &self.deny_keywords {
            let k = kw.trim().to_ascii_lowercase();
            if !k.is_empty() && low.contains(&k) {
                return UiaButtonDecision::Deny;
            }
        }
        for kw in &self.approve_keywords {
            let k = kw.trim().to_ascii_lowercase();
            if !k.is_empty() && low.contains(&k) {
                return UiaButtonDecision::Approve;
            }
        }
        UiaButtonDecision::Ignore
    }
}

/// Probes host OS, Gemini.app install/run state, `swiftc`, and helper binary readiness.
pub fn probe_platform(helper_override: Option<&str>) -> PlatformInfo {
    let mut info = PlatformInfo {
        os: std::env::consts::OS.to_string(),
        arch: std::env::consts::ARCH.to_string(),
        ..Default::default()
    };

    #[cfg(target_os = "macos")]
    {
        info.app_path = DEFAULT_GEMINI_APP_PATH_MACOS.to_string();
        if let Ok(out) = Command::new("/usr/bin/sw_vers")
            .arg("-productVersion")
            .output()
        {
            info.macos_version = String::from_utf8_lossy(&out.stdout).trim().to_string();
        }
        let major = info
            .macos_version
            .split('.')
            .next()
            .and_then(|s| s.parse::<u32>().ok())
            .unwrap_or(0);
        if std::env::consts::ARCH != "aarch64" {
            info.supported = false;
            info.unsupported_msg = format!(
                "官方 /Applications/Gemini.app 仅支持 Apple Silicon (arm64)，当前架构为 {}",
                std::env::consts::ARCH
            );
        } else if major > 0 && major < 15 {
            info.supported = false;
            info.unsupported_msg = format!(
                "官方 /Applications/Gemini.app 需要 macOS 15 (Sequoia) 及以上，当前为 macOS {}",
                info.macos_version
            );
        } else {
            info.supported = true;
        }

        info.app_installed = Path::new(DEFAULT_GEMINI_APP_PATH_MACOS).is_dir();
        if info.app_installed {
            let pids = get_gemini_app_pids();
            if !pids.is_empty() {
                info.app_running = true;
                info.app_uptime_sec = pids
                    .iter()
                    .map(|p| p.uptime_sec)
                    .fold(0.0_f64, f64::max);
            }
        }
        if let Some(sc) = find_in_path("swiftc") {
            info.swiftc_path = sc.to_string_lossy().into_owned();
        }
        let hp = resolve_helper_path_hint(helper_override);
        info.helper_path = hp.to_string_lossy().into_owned();
        if hp.is_file() {
            let sha_path = PathBuf::from(format!("{}.sha256", hp.display()));
            if let Ok(cur) = fs::read_to_string(&sha_path) {
                if cur.trim() == embedded_helper_sha256() {
                    info.helper_built = true;
                }
            } else if helper_override.map(|s| !s.trim().is_empty()).unwrap_or(false) {
                info.helper_built = true;
            }
        }
    }

    #[cfg(target_os = "windows")]
    {
        info.supported = true;
        info.app_running = is_gemini_app_running();
        info.helper_path = BUILTIN_WINDOWS_UIA_HELPER.to_string();
        info.helper_built = true;
    }

    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        let _ = (helper_override, is_gemini_app_running, get_gemini_app_pids);
        info.supported = false;
        info.unsupported_msg = format!(
            "当前平台 {} 暂不支持原生 Gemini.app 桌面自动化（可使用 cli / api 后端）",
            std::env::consts::OS
        );
    }

    info
}

fn resolve_helper_path_hint(override_path: Option<&str>) -> PathBuf {
    if let Some(ov) = override_path {
        let t = ov.trim();
        if !t.is_empty() {
            return PathBuf::from(t);
        }
    }
    for key in ["AGYMATE_DOCK_HELPER_BIN", "GEMINI_APP_RUN_HELPER_BIN"] {
        if let Ok(val) = std::env::var(key) {
            let t = val.trim();
            if !t.is_empty() {
                return PathBuf::from(t);
            }
        }
    }
    default_helper_cache_path()
}

/// Ensures the platform helper binary is ready.
/// - On macOS: compiles embedded `axhelper/*.swift` via `swiftc -O -framework Cocoa -framework ApplicationServices`
///   into `~/.local/share/agymate/dock/gemini-ax-helper` with `.sha256` cache.
/// - On Windows: returns `BUILTIN_WINDOWS_UIA_HELPER`.
/// - On other platforms: returns an unsupported error.
pub fn ensure_helper_binary(helper_override: Option<&str>) -> Result<PathBuf> {
    if let Some(ov) = helper_override {
        let t = ov.trim();
        if !t.is_empty() {
            return Ok(PathBuf::from(t));
        }
    }
    for key in ["AGYMATE_DOCK_HELPER_BIN", "GEMINI_APP_RUN_HELPER_BIN"] {
        if let Ok(val) = std::env::var(key) {
            let t = val.trim();
            if !t.is_empty() {
                return Ok(PathBuf::from(t));
            }
        }
    }

    #[cfg(target_os = "macos")]
    {
        ensure_macos_helper_binary()
    }
    #[cfg(target_os = "windows")]
    {
        Ok(PathBuf::from(BUILTIN_WINDOWS_UIA_HELPER))
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        bail!(
            "native desktop helper is unsupported on {}",
            std::env::consts::OS
        )
    }
}

#[cfg(target_os = "macos")]
fn ensure_macos_helper_binary() -> Result<PathBuf> {
    let helper_path = default_helper_cache_path();
    let sha_path = PathBuf::from(format!("{}.sha256", helper_path.display()));
    let want_sha = embedded_helper_sha256();

    let _guard = HELPER_BUILD_MU.lock().unwrap();

    if helper_path.is_file()
        && let Ok(cur_sha) = fs::read_to_string(&sha_path)
            && cur_sha.trim() == want_sha {
                return Ok(helper_path);
            }

    let swiftc = find_in_path("swiftc").ok_or_else(|| {
        anyhow::anyhow!(
            "未检测到 swiftc，无法编译内置 macOS 辅助功能助手 gemini-ax-helper。请先运行 xcode-select --install"
        )
    })?;

    let cache_dir = helper_path
        .parent()
        .ok_or_else(|| anyhow::anyhow!("invalid helper path"))?;
    fs::create_dir_all(cache_dir)?;

    let tmp_src = tempfile::Builder::new()
        .prefix(".ax_helper_src.")
        .tempdir_in(cache_dir)
        .context("create temp dir for Swift sources")?;

    let mut src_paths = Vec::with_capacity(EMBEDDED_SWIFT_MODULES.len());
    for (name, content) in EMBEDDED_SWIFT_MODULES {
        let p = tmp_src.path().join(name);
        fs::write(&p, content).with_context(|| format!("write Swift source {name}"))?;
        src_paths.push(p);
    }

    let tmp_bin = cache_dir.join(format!(
        ".gemini-ax-helper.tmp.{}.{}",
        std::process::id(),
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0)
    ));

    let mut cmd = Command::new(&swiftc);
    cmd.args(["-O", "-framework", "Cocoa", "-framework", "ApplicationServices"]);
    for sp in &src_paths {
        cmd.arg(sp);
    }
    cmd.arg("-o").arg(&tmp_bin);

    let output = cmd.output().context("invoke swiftc for gemini-ax-helper")?;
    if !output.status.success() {
        let _ = fs::remove_file(&tmp_bin);
        let stderr = String::from_utf8_lossy(&output.stderr);
        bail!("编译内置 gemini-ax-helper 失败：{}", stderr.trim());
    }

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&tmp_bin, fs::Permissions::from_mode(0o755))?;
    }

    // Best-effort clear quarantine & ad-hoc sign for smooth TCC authorization.
    if let Some(codesign) = find_in_path("codesign") {
        let sign_id = std::env::var("AGYMATE_CODESIGN_IDENTITY").unwrap_or_default();
        let mut c = Command::new(codesign);
        c.args(["--force", "--identifier", "io.agymate.dock.ax-helper"]);
        if sign_id.trim().is_empty() || sign_id.trim() == "-" {
            c.args(["--sign", "-"]);
        } else {
            c.args(["--options", "runtime", "--timestamp", "--sign", sign_id.trim()]);
        }
        c.arg(&tmp_bin);
        let _ = c.output();
    }

    fs::rename(&tmp_bin, &helper_path).context("install compiled gemini-ax-helper")?;
    write_bytes_atomic(&sha_path, format!("{want_sha}\n").as_bytes(), 0o600)?;
    Ok(helper_path)
}

/// Runs a helper subcommand with bounded timeout and parses its JSON `HelperResponse`.
pub async fn run_helper_json(
    helper_override: Option<&str>,
    args: &[String],
    timeout: Duration,
) -> (i32, HelperResponse) {
    let helper = match ensure_helper_binary(helper_override) {
        Ok(p) => p,
        Err(e) => {
            return (
                EXIT_HELPER_ERROR,
                HelperResponse {
                    ok: false,
                    code: EXIT_HELPER_ERROR,
                    error: e.to_string(),
                    ..Default::default()
                },
            );
        }
    };

    if helper == Path::new(BUILTIN_WINDOWS_UIA_HELPER) {
        return run_windows_uia_helper(args, timeout).await;
    }

    let mut cmd = tokio::process::Command::new(&helper);
    cmd.args(args)
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::piped());

    let child = match cmd.spawn() {
        Ok(c) => c,
        Err(e) => {
            return (
                EXIT_HELPER_ERROR,
                HelperResponse {
                    ok: false,
                    code: EXIT_HELPER_ERROR,
                    error: format!("启动 helper 失败: {e}"),
                    ..Default::default()
                },
            );
        }
    };

    match tokio::time::timeout(timeout, child.wait_with_output()).await {
        Ok(Ok(out)) => {
            let exit_code = out.status.code().unwrap_or(if out.status.success() {
                EXIT_OK
            } else {
                EXIT_HELPER_ERROR
            });
            let stdout = String::from_utf8_lossy(&out.stdout);
            let trimmed = stdout.trim();
            if let Ok(mut parsed) = serde_json::from_str::<HelperResponse>(trimmed) {
                if parsed.code == 0 && exit_code != 0 {
                    parsed.code = exit_code;
                }
                return (exit_code, parsed);
            }
            // Attempt to parse the last JSON line if extra diagnostic lines appeared.
            if let Some(last_json) = trimmed.lines().rev().find(|l| l.trim().starts_with('{'))
                && let Ok(mut parsed) = serde_json::from_str::<HelperResponse>(last_json.trim()) {
                    if parsed.code == 0 && exit_code != 0 {
                        parsed.code = exit_code;
                    }
                    return (exit_code, parsed);
                }
            let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
            (
                if exit_code == 0 {
                    EXIT_HELPER_ERROR
                } else {
                    exit_code
                },
                HelperResponse {
                    ok: false,
                    code: if exit_code == 0 {
                        EXIT_HELPER_ERROR
                    } else {
                        exit_code
                    },
                    error: if !stderr.is_empty() {
                        stderr
                    } else {
                        format!("helper 输出非有效 JSON: {}", trimmed.chars().take(240).collect::<String>())
                    },
                    ..Default::default()
                },
            )
        }
        Ok(Err(e)) => (
            EXIT_HELPER_ERROR,
            HelperResponse {
                ok: false,
                code: EXIT_HELPER_ERROR,
                error: format!("等待 helper 进程失败: {e}"),
                ..Default::default()
            },
        ),
        Err(_) => (
            EXIT_TIMEOUT,
            HelperResponse {
                ok: false,
                code: EXIT_TIMEOUT,
                timeout: true,
                error: format!("helper 子命令超时 ({:.1}s)", timeout.as_secs_f64()),
                ..Default::default()
            },
        ),
    }
}

async fn run_windows_uia_helper(args: &[String], timeout: Duration) -> (i32, HelperResponse) {
    #[cfg(target_os = "windows")]
    {
        let selectors = WinUiaSelectors::load(None);
        let subcmd = args.first().map(String::as_str).unwrap_or("");
        let dry_run = args.iter().any(|a| a == "--dry-run");
        let sel_json = serde_json::to_string(&selectors).unwrap_or_else(|_| "{}".into());
        let script = build_windows_uia_script(subcmd, &sel_json, dry_run);
        let mut cmd = tokio::process::Command::new("powershell");
        cmd.args(["-NoProfile", "-NonInteractive", "-Command", &script])
            .stdout(std::process::Stdio::piped())
            .stderr(std::process::Stdio::piped());
        let Ok(child) = cmd.spawn() else {
            return (
                EXIT_HELPER_ERROR,
                HelperResponse {
                    ok: false,
                    code: EXIT_HELPER_ERROR,
                    error: "failed to spawn powershell for Windows UIA".into(),
                    ..Default::default()
                },
            );
        };
        match tokio::time::timeout(timeout, child.wait_with_output()).await {
            Ok(Ok(out)) => {
                let s = String::from_utf8_lossy(&out.stdout).trim().to_string();
                if let Ok(resp) = serde_json::from_str::<HelperResponse>(&s) {
                    return (if resp.ok { EXIT_OK } else { resp.code }, resp);
                }
                (
                    EXIT_HELPER_ERROR,
                    HelperResponse {
                        ok: false,
                        code: EXIT_HELPER_ERROR,
                        error: String::from_utf8_lossy(&out.stderr).trim().to_string(),
                        ..Default::default()
                    },
                )
            }
            Ok(Err(e)) => (
                EXIT_HELPER_ERROR,
                HelperResponse {
                    ok: false,
                    code: EXIT_HELPER_ERROR,
                    error: e.to_string(),
                    ..Default::default()
                },
            ),
            Err(_) => (
                EXIT_TIMEOUT,
                HelperResponse {
                    ok: false,
                    code: EXIT_TIMEOUT,
                    timeout: true,
                    error: "Windows UIA helper timed out".into(),
                    ..Default::default()
                },
            ),
        }
    }
    #[cfg(not(target_os = "windows"))]
    {
        let _ = (args, timeout);
        (
            EXIT_HELPER_ERROR,
            HelperResponse {
                ok: false,
                code: EXIT_HELPER_ERROR,
                error: "Windows UIA helper is only available on Windows".into(),
                ..Default::default()
            },
        )
    }
}

/// Builds a PowerShell UIA script that enforces Deny-before-Approve button matching.
pub fn build_windows_uia_script(subcmd: &str, selectors_json: &str, dry_run: bool) -> String {
    let escaped_json = selectors_json.replace('\'', "''");
    let dry_flag = if dry_run { "$true" } else { "$false" };
    format!(
        r#"
Add-Type -AssemblyName UIAutomationClient
$sel = '{escaped_json}' | ConvertFrom-Json
$dryRun = {dry_flag}
$subcmd = '{subcmd}'
$approved = 0
$blocked = 0
$root = [System.Windows.Automation.AutomationElement]::RootElement
$btns = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, (New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty, [System.Windows.Automation.ControlType]::Button)))
foreach ($b in $btns) {{
  $name = ($b.Current.Name | Out-String).Trim().ToLower()
  if (-not $name) {{ continue }}
  $isDeny = $false
  foreach ($dk in $sel.denyKeywords) {{ if ($dk -and $name.Contains($dk.ToLower())) {{ $isDeny = $true; break }} }}
  if ($isDeny) {{ $blocked++; continue }}
  $isApprove = $false
  foreach ($ak in $sel.approveKeywords) {{ if ($ak -and $name.Contains($ak.ToLower())) {{ $isApprove = $true; break }} }}
  if ($isApprove -and $subcmd -like 'approve*') {{
    if (-not $dryRun) {{
      try {{ $b.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke() }} catch {{}}
    }}
    $approved++
  }}
}}
@{{ ok = $true; code = 0; approved_count = $approved; blocked_count = $blocked; dry_run = $dryRun }} | ConvertTo-Json -Compress
"#
    )
}

pub(crate) fn find_in_path(bin: &str) -> Option<PathBuf> {
    let path_var = std::env::var_os("PATH")?;
    for dir in std::env::split_paths(&path_var) {
        let candidate = dir.join(bin);
        if candidate.is_file() {
            return Some(candidate);
        }
        #[cfg(windows)]
        {
            let exe = dir.join(format!("{bin}.exe"));
            if exe.is_file() {
                return Some(exe);
            }
        }
    }
    None
}
