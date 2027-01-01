use crate::account::read_app_bundle_version;
use crate::discovery::{
    NON_ID_CHARS_RE, default_user_data_dirs, discover_all, find_ide_app_pid, find_main_app_pid,
    find_profile_pid, invalidate_profile_inspect_cache, is_pid_alive, list_processes,
    same_app_version,
};
use crate::shell_bridge::{shell_single_quote, sync_shell_home_bridge};
use crate::symlinks::{
    BackupSession, heal_home_symlinks, heal_home_symlinks_with_options, is_valid_symlink_policy,
    set_dir_mode_700, sync_shared_gemini_config,
};
use crate::types::{
    CreateProfileOpts, ERR_READ_ONLY_LIFECYCLE, HealOpts, HealReport, Instance, KIND_IDE,
    KIND_MAIN, LaunchOpts, LaunchResult, ProcEntry, ProfileMeta, SYMLINK_POLICY_FULL,
    SYMLINK_POLICY_NONE,
};
use agymate_core::Config;
use agymate_core::binary::resolve_cli_binary;
use agymate_core::paths::{expand_tilde, host_home_dir, write_bytes_atomic};
use anyhow::{Context, Result, bail};
use chrono::Local;
use regex::Regex;
use serde_json::{Map, Value};
use std::collections::{HashMap, HashSet};
use std::fs::{self, OpenOptions};
use std::path::{Component, Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::{Arc, LazyLock, Mutex};
use std::time::{Duration, Instant};

static VALID_PROFILE_NAME_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$").unwrap());
static SECRET_KEY_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?i)key|token|secret|password|credential|auth|signature|private").unwrap());
static SECRET_ARG_FLAG_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?i)(--?(?:api[-_]?key|token|secret|password|auth(?:[-_]?token)?)=)([^\s]+)").unwrap());
static SECRET_URL_PARAM_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?i)([?&](?:api[-_]?key|key|token|access_token|secret|password|auth)=)([^&\s]+)").unwrap());

static PROFILE_LOCKS: LazyLock<Mutex<HashMap<String, Arc<Mutex<()>>>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));

const EPHEMERAL_CACHE_DIRS: &[&str] = &[
    "Code Cache",
    "GPUCache",
    "DawnGraphiteCache",
    "DawnWebGPUCache",
    "GraphiteDawnCache",
    "Cache",
];

fn lock_profile(name: &str) -> Arc<Mutex<()>> {
    let mut map = PROFILE_LOCKS.lock().unwrap_or_else(|e| e.into_inner());
    map.entry(name.to_string())
        .or_insert_with(|| Arc::new(Mutex::new(())))
        .clone()
}

/// Validates profile name safety (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`),
/// rejecting reserved slots (`main`, `ide`, `all`, `custom`), separators, and `..`.
pub fn validate_profile_name(name: &str) -> Result<()> {
    if name == KIND_MAIN || name == KIND_IDE {
        bail!("{ERR_READ_ONLY_LIFECYCLE}");
    }
    if name == "all" || name == "custom" {
        bail!("保留实例名称 {name:?} 不可用于隔离沙盒");
    }
    if name.contains('\0')
        || name.contains('/')
        || name.contains('\\')
        || name.contains(':')
        || name.contains("..")
    {
        bail!("实例名称 {name:?} 包含非法路径字符或相对路径片段");
    }
    if !VALID_PROFILE_NAME_RE.is_match(name) {
        bail!(
            "实例名称 {name:?} 格式无效（需以字母或数字开头，仅允许字母、数字、点、下划线或连字符，长度不超过 64）"
        );
    }
    Ok(())
}

/// Verifies that `profiles_dir` points to a safe, dedicated container directory and never
/// to a filesystem root, user home directory (or its ancestors), system directory, or OS temp root.
pub fn validate_profiles_dir(raw_dir: &str) -> Result<PathBuf> {
    let trimmed = raw_dir.trim();
    if trimmed.is_empty() || trimmed.contains('\0') {
        bail!("隔离实例目录（profilesDir）不能为空或包含空字节");
    }
    let expanded = expand_tilde(trimmed);
    let abs = make_abs_clean(&expanded)?;
    if abs.parent().is_none() {
        bail!("拒绝将文件系统根目录设为隔离实例目录: {}", abs.display());
    }

    let real_dir = resolve_existing_prefix_path(&abs);
    if real_dir.parent().is_none() {
        bail!(
            "拒绝将文件系统根目录设为隔离实例目录: {}",
            real_dir.display()
        );
    }

    let host_home = host_home_dir();
    if !host_home.as_os_str().is_empty() {
        let real_home = resolve_existing_prefix_path(&host_home);
        if real_dir == real_home || is_strict_subpath(&real_dir, &real_home) {
            bail!(
                "拒绝将用户主目录或其父目录设为隔离实例目录: {}",
                abs.display()
            );
        }
    }
    if let Some(cur_home) = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from)
        .filter(|p| !p.as_os_str().is_empty())
    {
        let real_cur = resolve_existing_prefix_path(&cur_home);
        if real_dir == real_cur || is_strict_subpath(&real_dir, &real_cur) {
            bail!(
                "拒绝将用户主目录或其父目录设为隔离实例目录: {}",
                abs.display()
            );
        }
    }

    let temp_root = resolve_existing_prefix_path(&std::env::temp_dir());
    if real_dir == temp_root {
        bail!(
            "拒绝直接将系统临时根目录设为隔离实例目录: {}",
            abs.display()
        );
    }

    const BLOCKED_ROOTS: &[&str] = &[
        "/etc",
        "/private/etc",
        "/var",
        "/private/var",
        "/usr",
        "/bin",
        "/sbin",
        "/System",
        "/Library",
        "/Applications",
        "/opt",
        "/tmp",
        "/private/tmp",
        "/private",
        "/Users",
        "/home",
        "/root",
    ];
    let abs_str = abs.to_string_lossy();
    let real_str = real_dir.to_string_lossy();
    for b in BLOCKED_ROOTS {
        if abs_str.eq_ignore_ascii_case(b) || real_str.eq_ignore_ascii_case(b) {
            bail!("拒绝将系统目录设为隔离实例目录: {}", abs.display());
        }
    }

    if let Ok(linfo) = fs::symlink_metadata(&abs) {
        if linfo.file_type().is_symlink() {
            let st = fs::metadata(&abs).ok();
            if !st.is_some_and(|m| m.is_dir()) {
                bail!("隔离实例目录符号链接无效或不是目录: {}", abs.display());
            }
        } else if !linfo.is_dir() {
            bail!("隔离实例路径不是目录: {}", abs.display());
        }
    }

    Ok(abs)
}

fn make_abs_clean(p: &Path) -> Result<PathBuf> {
    let abs = if p.is_absolute() {
        p.to_path_buf()
    } else {
        std::env::current_dir()?.join(p)
    };
    let mut out = PathBuf::new();
    for comp in abs.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            other => out.push(other.as_os_str()),
        }
    }
    Ok(out)
}

/// Returns true if `target` is strictly underneath `base` (i.e. `base` is an ancestor of `target`).
fn is_strict_subpath(base: &Path, target: &Path) -> bool {
    target != base && target.starts_with(base)
}

fn resolve_existing_prefix_path(p: &Path) -> PathBuf {
    let mut cur = p.to_path_buf();
    let mut suffix = Vec::new();
    loop {
        if let Ok(resolved) = fs::canonicalize(&cur) {
            let mut full = resolved;
            for part in suffix.into_iter().rev() {
                full.push(part);
            }
            return full;
        }
        let Some(name) = cur.file_name().map(|n| n.to_os_string()) else {
            return p.to_path_buf();
        };
        let Some(parent) = cur.parent() else {
            return p.to_path_buf();
        };
        if parent == cur {
            return p.to_path_buf();
        }
        suffix.push(name);
        cur = parent.to_path_buf();
    }
}

/// Validates both `profiles_dir` and `name`, ensuring the resulting profile directory is
/// a direct, non-symlink child strictly contained inside `profiles_dir`.
pub fn resolve_profile_dir(cfg: &Config, name: &str) -> Result<(PathBuf, PathBuf)> {
    validate_profile_name(name)?;
    let profiles_root = validate_profiles_dir(&cfg.paths.profiles_dir)?;
    let profile_dir = profiles_root.join(name);
    if profile_dir.parent() != Some(profiles_root.as_path())
        || profile_dir.file_name().and_then(|n| n.to_str()) != Some(name)
    {
        bail!("不安全的实例目录路径 {name:?}");
    }

    let real_root = resolve_existing_prefix_path(&profiles_root);
    if let Ok(linfo) = fs::symlink_metadata(&profile_dir) {
        if linfo.file_type().is_symlink() {
            bail!("拒绝操作符号链接实例目录 {name:?}");
        }
        if !linfo.is_dir() {
            bail!("实例路径不是目录 {name:?}");
        }
        let real_profile = resolve_existing_prefix_path(&profile_dir);
        if real_profile.parent() != Some(real_root.as_path())
            || real_profile.file_name().and_then(|n| n.to_str()) != Some(name)
        {
            bail!("实例目录解析后逃逸出 ProfilesDir 边界: {name:?}");
        }
        for sub in ["home", "data"] {
            let sub_path = profile_dir.join(sub);
            if let Ok(sinfo) = fs::symlink_metadata(&sub_path)
                && sinfo.file_type().is_symlink()
            {
                bail!("拒绝操作含符号链接子目录 {sub} 的实例 {name:?}");
            }
        }
    }

    Ok((profiles_root, profile_dir))
}

fn has_profile_layout_marker(profile_dir: &Path) -> bool {
    profile_dir.join("profile.json").is_file()
        || profile_dir.join("data").is_dir()
        || profile_dir.join("home").is_dir()
}

pub fn read_profile_meta(profile_dir: &Path) -> ProfileMeta {
    let mut meta = fs::read_to_string(profile_dir.join("profile.json"))
        .ok()
        .and_then(|raw| serde_json::from_str::<ProfileMeta>(&raw).ok())
        .unwrap_or_default();
    if meta.symlink_policy.is_empty() {
        meta.symlink_policy = SYMLINK_POLICY_FULL.to_string();
    }
    meta
}

pub fn write_profile_meta(profile_dir: &Path, meta: &ProfileMeta) -> Result<()> {
    let mut raw = serde_json::to_vec_pretty(meta)?;
    raw.push(b'\n');
    write_bytes_atomic(&profile_dir.join("profile.json"), &raw, 0o600)
}

/// Provisions a new isolated profile with symlink policy, shell HOME bridge,
/// optional sanitized host config inheritance, and updater suppression.
pub fn create_profile(cfg: &Config, opts: &CreateProfileOpts) -> Result<ProfileMeta> {
    let name = opts.name.trim();
    let (_, profile_dir) = resolve_profile_dir(cfg, name)?;
    if profile_dir.is_dir() {
        bail!("隔离实例 {name:?} 已存在");
    }
    let policy = if opts.links_policy.trim().is_empty() {
        SYMLINK_POLICY_FULL
    } else {
        opts.links_policy.trim()
    };
    if !is_valid_symlink_policy(policy) {
        bail!("无效的符号链接策略 {policy:?}（可选: full / minimal / none）");
    }

    let home_dir = profile_dir.join("home");
    let data_dir = profile_dir.join("data");
    fs::create_dir_all(home_dir.join(".gemini").join("config"))?;
    fs::create_dir_all(data_dir.join("User"))?;

    let real_home = host_home_dir();
    heal_home_symlinks(&real_home, &home_dir, policy);
    let _ = sync_shell_home_bridge(
        &real_home,
        &home_dir,
        policy,
        std::env::consts::OS,
        false,
        None,
    );

    if opts.inherit_from == "host" {
        inherit_sanitized_host_config(&real_home, &home_dir, &data_dir, opts.inherit_mcp);
    }
    if policy != SYMLINK_POLICY_NONE {
        let _ = sync_shared_gemini_config(&real_home, &home_dir, false, None);
    }

    let _ = suppress_sandbox_autoupdate(&data_dir);
    let main_ver = read_app_bundle_version(&expand_tilde(&cfg.paths.main_app_path));
    let meta = ProfileMeta {
        name: name.to_string(),
        description: opts.description.trim().to_string(),
        symlink_policy: policy.to_string(),
        inherited_from: opts.inherit_from.clone(),
        created_at: Local::now().to_rfc3339(),
        version: 1,
        last_app_version: main_ver,
    };
    write_profile_meta(&profile_dir, &meta)?;
    harden_profile_perms(&profile_dir);
    invalidate_profile_inspect_cache(&profile_dir);
    Ok(meta)
}

fn inherit_sanitized_host_config(
    real_home: &Path,
    tgt_home: &Path,
    tgt_data: &Path,
    inherit_mcp: bool,
) {
    let (main_data_dir, _) = default_user_data_dirs(real_home);
    let src_app_support = main_data_dir.join("User");
    let tgt_user = tgt_data.join("User");
    for fn_name in ["settings.json", "keybindings.json"] {
        let src = src_app_support.join(fn_name);
        if let Ok(bytes) = fs::read(&src) {
            let _ = write_bytes_atomic(&tgt_user.join(fn_name), &bytes, 0o600);
        }
    }

    let src_gemini = real_home.join(".gemini");
    let tgt_cfg_dir = tgt_home.join(".gemini").join("config");
    if let Ok(raw) = fs::read_to_string(src_gemini.join("config").join("config.json"))
        && let Ok(Value::Object(root)) = serde_json::from_str::<Value>(&raw)
        && let Some(Value::Object(mut us)) = root.get("userSettings").cloned()
    {
        us.remove("remoteControlHostname");
        let sanitized = serde_json::json!({ "userSettings": us });
        if let Ok(out) = serde_json::to_vec_pretty(&sanitized) {
            let _ = write_bytes_atomic(&tgt_cfg_dir.join("config.json"), &out, 0o600);
        }
    }

    if inherit_mcp
        && let Ok(raw) = fs::read_to_string(src_gemini.join("config").join("mcp_config.json"))
        && let Ok(mut root) = serde_json::from_str::<Value>(&raw)
        && let Some(srvs) = root.get_mut("mcpServers").and_then(Value::as_object_mut)
    {
        for sv in srvs.values_mut() {
            if let Some(m) = sv.as_object_mut() {
                for field in ["env", "headers"] {
                    if let Some(sub) = m.get_mut(field).and_then(Value::as_object_mut) {
                        for (k, v) in sub.iter_mut() {
                            if SECRET_KEY_RE.is_match(k) {
                                *v = Value::String(String::new());
                            }
                        }
                    }
                }
                if let Some(u) = m.get("url").and_then(Value::as_str).map(ToString::to_string)
                    && !u.is_empty()
                {
                    let redacted = SECRET_URL_PARAM_RE.replace_all(&u, "${1}").into_owned();
                    m.insert("url".to_string(), Value::String(redacted));
                }
                if let Some(args) = m.get_mut("args").and_then(Value::as_array_mut) {
                    for a in args.iter_mut() {
                        if let Some(s) = a.as_str() {
                            let s = SECRET_ARG_FLAG_RE.replace_all(s, "${1}").into_owned();
                            let s = SECRET_URL_PARAM_RE.replace_all(&s, "${1}").into_owned();
                            *a = Value::String(s);
                        }
                    }
                }
            }
        }
        if let Ok(out) = serde_json::to_vec_pretty(&root) {
            let _ = write_bytes_atomic(&tgt_cfg_dir.join("mcp_config.json"), &out, 0o600);
        }
    }
}

/// Repairs stale locks, broken home symlinks, shell bridge, obsolete caches, and auto-update flags.
/// Rejects `main` and `ide`.
pub fn heal_profile(cfg: &Config, name: &str, opts: &HealOpts) -> Result<HealReport> {
    validate_profile_name(name)?;
    let lock = lock_profile(name);
    let _guard = lock.lock().unwrap_or_else(|e| e.into_inner());
    let procs = list_processes();
    heal_profile_unlocked(cfg, name, opts, &procs)
}

/// Upgrades an isolated profile's `symlink_policy` to `"full"`, safely migrating shadowed dirs.
pub fn upgrade_profile_links(cfg: &Config, name: &str) -> Result<HealReport> {
    heal_profile(
        cfg,
        name,
        &HealOpts {
            upgrade_policy: SYMLINK_POLICY_FULL.to_string(),
            migrate_shadowed: true,
            ..Default::default()
        },
    )
}

pub(crate) fn heal_profile_unlocked(
    cfg: &Config,
    name: &str,
    opts: &HealOpts,
    procs: &[ProcEntry],
) -> Result<HealReport> {
    let (_, profile_dir) = resolve_profile_dir(cfg, name)?;
    if !profile_dir.is_dir() {
        bail!("未找到隔离实例 {name:?} ({})", profile_dir.display());
    }
    if !opts.upgrade_policy.is_empty() && !is_valid_symlink_policy(&opts.upgrade_policy) {
        bail!(
            "无效的符号链接策略 {:?}（可选: full / minimal / none）",
            opts.upgrade_policy
        );
    }

    let mut report = HealReport {
        profile: name.to_string(),
        ..Default::default()
    };
    let home_dir = profile_dir.join("home");
    let data_dir = profile_dir.join("data");
    let running = find_profile_pid(&profile_dir, &data_dir, procs) > 0;

    let real_home = host_home_dir();
    let mut meta = read_profile_meta(&profile_dir);
    let mut meta_dirty = false;
    if meta.name.is_empty() {
        meta.name = name.to_string();
        meta_dirty = true;
    }
    if meta.version == 0 {
        meta.version = 1;
        meta_dirty = true;
    }
    if !running && meta.created_at.trim().is_empty() {
        meta.created_at = Local::now().to_rfc3339();
        meta_dirty = true;
    }
    report.policy_before = meta.symlink_policy.clone();
    report.policy_after = meta.symlink_policy.clone();

    if !opts.upgrade_policy.is_empty() && opts.upgrade_policy != meta.symlink_policy {
        meta.symlink_policy = opts.upgrade_policy.clone();
        meta_dirty = true;
        report.policy_after = meta.symlink_policy.clone();
        report.policy_upgraded = true;
    }
    if meta_dirty {
        write_profile_meta(&profile_dir, &meta).context("更新实例元数据失败")?;
        meta_dirty = false;
    }

    let mut backup = BackupSession::new(&profile_dir);
    let sym_res = heal_home_symlinks_with_options(
        &real_home,
        &home_dir,
        &meta.symlink_policy,
        std::env::consts::OS,
        opts.migrate_shadowed,
        backup.as_mut(),
    );
    let (bridge_updated, bridge_migrated) = sync_shell_home_bridge(
        &real_home,
        &home_dir,
        &meta.symlink_policy,
        std::env::consts::OS,
        opts.migrate_shadowed,
        backup.as_mut(),
    );

    let mut migrated = sym_res.migrated;
    migrated.extend(bridge_migrated);
    report.symlinks_repaired = sym_res.repaired;
    report.symlinks_removed = sym_res.removed;
    report.symlinks_migrated = migrated;
    report.shell_bridge_updated = bridge_updated;

    if !opts.skip_gemini_sync && meta.symlink_policy != SYMLINK_POLICY_NONE {
        report.gemini_synced = sync_shared_gemini_config(
            &real_home,
            &home_dir,
            opts.migrate_shadowed,
            backup.as_mut(),
        );
    }
    if let Some(ref b) = backup
        && let Some(ref root) = b.root
    {
        report.backup_dir = root.to_string_lossy().into_owned();
    }

    let cur_ver = read_app_bundle_version(&expand_tilde(&cfg.paths.main_app_path));
    report.app_version = cur_ver.clone();

    if running {
        report.skipped_running = true;
        report.needs_restart =
            !cur_ver.is_empty() && !same_app_version(&meta.last_app_version, &cur_ver);
        invalidate_profile_inspect_cache(&profile_dir);
        return Ok(report);
    }

    // Clean stale locks
    for lock_name in [
        "SingletonLock",
        "SingletonSocket",
        "SingletonCookie",
        "DevToolsActivePort",
    ] {
        let lp = data_dir.join(lock_name);
        if fs::symlink_metadata(&lp).is_ok() && fs::remove_file(&lp).is_ok() {
            report.locks_cleaned.push(lock_name.to_string());
        }
    }
    let run_pid = profile_dir.join("run.pid");
    if fs::symlink_metadata(&run_pid).is_ok() && fs::remove_file(&run_pid).is_ok() {
        report.locks_cleaned.push("run.pid".to_string());
    }

    report.old_version = meta.last_app_version.clone();
    report.new_version = cur_ver.clone();
    report.version_changed =
        !cur_ver.is_empty() && !same_app_version(&meta.last_app_version, &cur_ver);

    if (report.version_changed || opts.force) && data_dir.is_dir() {
        for cdir in EPHEMERAL_CACHE_DIRS {
            let full = data_dir.join(cdir);
            if full.is_dir() && fs::remove_dir_all(&full).is_ok() {
                report.caches_purged.push((*cdir).to_string());
            }
        }
    }

    if !cur_ver.is_empty() && !same_app_version(&meta.last_app_version, &cur_ver) {
        meta.last_app_version = cur_ver;
        meta_dirty = true;
    }
    if meta_dirty {
        write_profile_meta(&profile_dir, &meta).context("记录实例版本失败")?;
    }

    report.updater_suppressed = suppress_sandbox_autoupdate(&data_dir);
    harden_profile_perms(&profile_dir);
    invalidate_profile_inspect_cache(&profile_dir);
    Ok(report)
}

fn update_json_flag_atomic(path: &Path, key: &str, val: &str) -> bool {
    let mut data: Map<String, Value> = Map::new();
    match fs::read(path) {
        Ok(raw) if !raw.iter().all(|b| b.is_ascii_whitespace()) => {
            let cleaned = strip_jsonc(&raw);
            if !cleaned.is_empty() {
                match serde_json::from_slice::<Value>(&cleaned) {
                    Ok(Value::Object(m)) => data = m,
                    _ => return false,
                }
            }
        }
        Ok(_) => {}
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
        Err(_) => return false,
    }
    if data.get(key).and_then(Value::as_str) == Some(val) {
        return false;
    }
    data.insert(key.to_string(), Value::String(val.to_string()));
    let Ok(mut b) = serde_json::to_vec_pretty(&Value::Object(data)) else {
        return false;
    };
    b.push(b'\n');
    write_bytes_atomic(path, &b, 0o600).is_ok()
}

pub fn suppress_sandbox_autoupdate(data_dir: &Path) -> bool {
    let mut modified = update_json_flag_atomic(
        &data_dir.join("app_storage.json"),
        "autoCheckForUpdates",
        "false",
    );
    if update_json_flag_atomic(
        &data_dir.join("User").join("settings.json"),
        "update.mode",
        "none",
    ) {
        modified = true;
    }
    modified
}

fn harden_profile_perms(profile_dir: &Path) {
    let dirs = [
        profile_dir.to_path_buf(),
        profile_dir.join("data"),
        profile_dir.join("home"),
        profile_dir.join("home").join(".gemini"),
        profile_dir.join("home").join(".gemini").join("config"),
        profile_dir.join("data").join("User"),
    ];
    for d in &dirs {
        if d.is_dir() {
            set_dir_mode_700(d);
        }
    }
}

/// Launches `main`, `ide`, or an isolated profile according to `id` and `opts`.
pub fn launch_instance(cfg: &Config, id: &str, opts: &LaunchOpts) -> Result<LaunchResult> {
    match id {
        KIND_MAIN => {
            if opts.restart_with_cdp {
                restart_main_app_with_cdp(cfg, false, &opts.workspace)
            } else {
                launch_main_app(cfg, false, &opts.workspace, opts.enable_cdp)
            }
        }
        KIND_IDE => {
            if opts.restart_with_cdp {
                restart_main_app_with_cdp(cfg, true, &opts.workspace)
            } else {
                launch_main_app(cfg, true, &opts.workspace, opts.enable_cdp)
            }
        }
        name => {
            let pid = launch_profile(cfg, name, &opts.workspace, opts.force_heal)?;
            Ok(LaunchResult {
                instance_id: name.to_string(),
                pid,
                already_running: false,
                already_cdp: cfg.cdp.enabled && cfg.cdp.window_hud,
                restarted: false,
            })
        }
    }
}

/// Starts an isolated profile using the official Antigravity client.
pub fn launch_profile(
    cfg: &Config,
    name: &str,
    workspace: &str,
    force_heal: bool,
) -> Result<u32> {
    validate_profile_name(name)?;
    let lock = lock_profile(name);
    let _guard = lock.lock().unwrap_or_else(|e| e.into_inner());

    let (_, profile_dir) = resolve_profile_dir(cfg, name)?;
    if !profile_dir.is_dir() {
        bail!("隔离实例 {name:?} 不存在");
    }
    let data_dir = profile_dir.join("data");
    let home_dir = profile_dir.join("home");

    let procs = list_processes();
    let existing = find_profile_pid(&profile_dir, &data_dir, &procs);
    if existing > 0 {
        return Ok(existing);
    }

    heal_profile_unlocked(
        cfg,
        name,
        &HealOpts {
            force: force_heal,
            ..Default::default()
        },
        &procs,
    )?;

    let app_bin = resolve_app_binary(cfg);
    if !app_bin.is_file() {
        bail!("未找到 Antigravity 可执行文件: {}", app_bin.display());
    }

    let resolved_data = fs::canonicalize(&data_dir).unwrap_or_else(|_| data_dir.clone());
    let resolved_home = fs::canonicalize(&home_dir).unwrap_or_else(|_| home_dir.clone());

    let args = build_profile_launch_args_for_os(
        cfg,
        &resolved_data,
        workspace,
        std::env::consts::OS,
    )?;

    let log_dir = profile_dir.join("logs");
    fs::create_dir_all(&log_dir).context("创建日志目录失败")?;
    set_dir_mode_700(&log_dir);
    let log_path = log_dir.join(format!(
        "launch-{}-{}.log",
        Local::now().format("%Y%m%d-%H%M%S"),
        std::process::id()
    ));

    let real_home = host_home_dir();
    let app_ver = read_app_bundle_version(&expand_tilde(&cfg.paths.main_app_path));
    let base_env: Vec<(String, String)> = std::env::vars().collect();
    let full_env = build_profile_env_for_os(
        &resolved_home,
        &real_home,
        &app_ver,
        std::env::consts::OS,
        &base_env,
    );
    let env_overrides = collect_profile_env_overrides(&full_env);

    let pid = launch_app_platform(
        &app_bin,
        true,
        &args,
        Some(&full_env),
        &env_overrides,
        Some(&log_path),
        Some(&|| find_profile_pid(&profile_dir, &data_dir, &list_processes())),
    )?;

    if pid > 0 {
        let _ = write_bytes_atomic(
            &profile_dir.join("run.pid"),
            pid.to_string().as_bytes(),
            0o600,
        );
    }
    prune_launch_logs(&log_dir, 10);
    Ok(pid)
}

/// Launches the official Antigravity (or Antigravity IDE) client with optional CDP.
pub fn launch_main_app(
    cfg: &Config,
    use_ide: bool,
    workspace: &str,
    enable_cdp: bool,
) -> Result<LaunchResult> {
    let target_kind = if use_ide { KIND_IDE } else { KIND_MAIN };
    let target_label = if use_ide {
        "Antigravity IDE"
    } else {
        "Antigravity"
    };
    let app_bin = if use_ide {
        resolve_ide_binary(cfg)
    } else {
        resolve_app_binary(cfg)
    };
    if app_bin.as_os_str().is_empty() || !app_bin.is_file() {
        bail!("未找到 {target_label} 可执行文件: {}", app_bin.display());
    }

    let mut args = Vec::new();
    if enable_cdp {
        args.push("--remote-debugging-port=0".to_string());
    }
    let abs_ws = if !workspace.trim().is_empty() {
        let ws = make_abs_clean(&expand_tilde(workspace))?;
        if !ws.is_dir() {
            bail!("工作区目录不存在: {workspace}");
        }
        let s = ws.to_string_lossy().into_owned();
        args.push(s.clone());
        s
    } else {
        String::new()
    };

    for inst in discover_all(cfg) {
        if inst.id != target_kind || !inst.running {
            continue;
        }
        if enable_cdp && inst.cdp_port == 0 {
            bail!(
                "{target_label} 当前已在无 CDP 调试口模式下运行 (PID {})。请点击「开启浮窗」优雅重启，或退出客户端 (⌘Q) 后运行 `agymate launch`",
                inst.pid
            );
        }
        if abs_ws.is_empty() {
            let _ = focus_instance(&inst);
            return Ok(LaunchResult {
                instance_id: target_kind.to_string(),
                pid: inst.pid,
                already_running: true,
                already_cdp: inst.cdp_port > 0,
                restarted: false,
            });
        }
        launch_app_platform(&app_bin, false, &[abs_ws], None, &[], None, None)?;
        return Ok(LaunchResult {
            instance_id: target_kind.to_string(),
            pid: inst.pid,
            already_running: true,
            already_cdp: inst.cdp_port > 0,
            restarted: false,
        });
    }

    let main_app_path = expand_tilde(&cfg.paths.main_app_path);
    let ide_app_path = expand_tilde(&cfg.paths.ide_app_path);

    let pid = launch_app_platform(
        &app_bin,
        true,
        &args,
        None,
        &[],
        None,
        Some(&|| {
            let procs = list_processes();
            if use_ide {
                find_ide_app_pid(&procs, &ide_app_path)
            } else {
                find_main_app_pid(&procs, &main_app_path)
            }
        }),
    )?;

    Ok(LaunchResult {
        instance_id: target_kind.to_string(),
        pid,
        already_running: false,
        already_cdp: enable_cdp,
        restarted: false,
    })
}

/// Gracefully restarts the official Antigravity (or IDE) client with `--remote-debugging-port=0`.
pub fn restart_main_app_with_cdp(
    cfg: &Config,
    use_ide: bool,
    workspace: &str,
) -> Result<LaunchResult> {
    let target_kind = if use_ide { KIND_IDE } else { KIND_MAIN };
    let target_label = if use_ide {
        "Antigravity IDE"
    } else {
        "Antigravity"
    };

    let running_inst = discover_all(cfg)
        .into_iter()
        .find(|i| i.id == target_kind && i.running);

    let Some(inst) = running_inst else {
        return launch_main_app(cfg, use_ide, workspace, true);
    };
    if inst.cdp_port > 0 {
        if workspace.trim().is_empty() {
            let _ = focus_instance(&inst);
            return Ok(LaunchResult {
                instance_id: target_kind.to_string(),
                pid: inst.pid,
                already_running: true,
                already_cdp: true,
                restarted: false,
            });
        }
        return launch_main_app(cfg, use_ide, workspace, true);
    }
    if inst.pid == 0 {
        bail!("检测到 {target_label} 后台仍在运行但未找到主窗口进程，请先完全退出 (⌘Q) 后重试");
    }

    stop_process_tree(inst.pid, false).with_context(|| {
        format!(
            "等待 {target_label} (PID {}) 优雅退出超时，请先手动退出 (⌘Q) 后再试",
            inst.pid
        )
    })?;
    std::thread::sleep(Duration::from_millis(350));

    let mut res = launch_main_app(cfg, use_ide, workspace, true)?;
    res.restarted = true;
    Ok(res)
}

/// Stops a running isolated profile. Strictly rejects `main` and `ide`.
pub fn stop_instance(cfg: &Config, id: &str, force: bool) -> Result<()> {
    validate_profile_name(id)?;
    let lock = lock_profile(id);
    let _guard = lock.lock().unwrap_or_else(|e| e.into_inner());
    stop_profile_unlocked(cfg, id, force)
}

fn stop_profile_unlocked(cfg: &Config, name: &str, force: bool) -> Result<()> {
    let (_, profile_dir) = resolve_profile_dir(cfg, name)?;
    if !profile_dir.is_dir() {
        bail!("隔离实例 {name:?} 不存在");
    }
    let data_dir = profile_dir.join("data");
    let procs = list_processes();
    let pid = find_profile_pid(&profile_dir, &data_dir, &procs);
    if pid == 0 {
        let _ = fs::remove_file(profile_dir.join("run.pid"));
        return Ok(());
    }
    stop_process_tree(pid, force)
        .with_context(|| format!("实例 {name:?} (PID {pid}) 仍在运行，可尝试强制停止"))?;
    let _ = fs::remove_file(profile_dir.join("run.pid"));
    Ok(())
}

/// Deletes an isolated sandbox profile directory and its macOS launcher bundle.
/// Strictly rejects `main` and `ide`.
pub fn delete_profile(cfg: &Config, name: &str, force_stop: bool) -> Result<()> {
    let name = name.trim();
    validate_profile_name(name)?;
    let lock = lock_profile(name);
    let _guard = lock.lock().unwrap_or_else(|e| e.into_inner());

    let (_, profile_dir) = resolve_profile_dir(cfg, name)?;
    if !profile_dir.is_dir() {
        bail!("隔离实例 {name:?} 不存在");
    }
    if !has_profile_layout_marker(&profile_dir) {
        bail!("拒绝删除非 AgyMate 隔离实例目录 {name:?}（缺少 profile.json / data / home 标记）");
    }

    let procs = list_processes();
    let pid = find_profile_pid(&profile_dir, &profile_dir.join("data"), &procs);
    if pid > 0 {
        if !force_stop {
            bail!("实例 {name:?} 正在运行 (PID {pid})，请先停止后再删除");
        }
        stop_profile_unlocked(cfg, name, true)?;
    }

    fs::remove_dir_all(&profile_dir)?;
    invalidate_profile_inspect_cache(&profile_dir);

    if cfg!(target_os = "macos") {
        let real_home = host_home_dir();
        if !real_home.as_os_str().is_empty() {
            let apps_dir = real_home.join("Applications");
            let stub_path = apps_dir.join(format!("Antigravity ({name}).app"));
            if stub_path.parent() == Some(apps_dir.as_path())
                && let Ok(linfo) = fs::symlink_metadata(&stub_path)
                && !linfo.file_type().is_symlink()
            {
                let _ = fs::remove_dir_all(&stub_path);
            }
        }
    }
    Ok(())
}

/// Brings an Antigravity instance window to the foreground on macOS.
pub fn focus_instance(inst: &Instance) -> Result<()> {
    #[cfg(target_os = "macos")]
    {
        if inst.pid > 0 && is_pid_alive(inst.pid) {
            let script = format!(
                "tell application \"System Events\" to set frontmost of first process whose unix id is {} to true",
                inst.pid
            );
            if Command::new("osascript")
                .args(["-e", &script])
                .status()
                .map(|s| s.success())
                .unwrap_or(false)
            {
                return Ok(());
            }
        }
        if (inst.kind == KIND_MAIN || inst.kind == KIND_IDE) && !inst.app_path.is_empty() {
            let status = Command::new("open").args(["-a", &inst.app_path]).status()?;
            if status.success() {
                return Ok(());
            }
        }
        bail!("instance {:?} has no active window PID to focus", inst.id)
    }
    #[cfg(not(target_os = "macos"))]
    {
        bail!("focus window unsupported on this platform ({})", inst.id)
    }
}

pub fn should_inject_legacy_ssh_env(app_version: &str) -> bool {
    let v = app_version.trim();
    if v.is_empty() {
        return false;
    }
    let v = v
        .strip_prefix('v')
        .or_else(|| v.strip_prefix('V'))
        .unwrap_or(v);
    let end = v.find(['-', '+', ' ']).unwrap_or(v.len());
    let mut parts = v[..end].split('.');
    let (Some(maj), Some(min)) = (parts.next(), parts.next()) else {
        return false;
    };
    let (Ok(major), Ok(minor)) = (maj.parse::<u32>(), min.parse::<u32>()) else {
        return false;
    };
    major < 2 || (major == 2 && minor < 36)
}

pub fn build_profile_launch_args_for_os(
    cfg: &Config,
    resolved_data: &Path,
    workspace: &str,
    os: &str,
) -> Result<Vec<String>> {
    let mut args = vec![format!(
        "--user-data-dir={}",
        resolved_data.to_string_lossy()
    )];
    if os == "macos" || os == "darwin" {
        args.push("--use-mock-keychain".to_string());
    }
    if cfg.cdp.enabled && cfg.cdp.window_hud {
        args.push("--remote-debugging-port=0".to_string());
    }
    if !workspace.trim().is_empty() {
        let abs_ws = make_abs_clean(&expand_tilde(workspace))?;
        if !abs_ws.is_dir() {
            bail!("工作区目录不存在: {workspace}");
        }
        args.push(abs_ws.to_string_lossy().into_owned());
    }
    Ok(args)
}

pub fn build_profile_env_for_os(
    resolved_home: &Path,
    real_home: &Path,
    app_version: &str,
    os: &str,
    base_env: &[(String, String)],
) -> Vec<(String, String)> {
    let mut out = Vec::with_capacity(base_env.len() + 16);
    let mut present: HashSet<String> = HashSet::with_capacity(base_env.len());
    for (k, v) in base_env {
        match k.as_str() {
            "HOME"
            | "USERPROFILE"
            | "APPDATA"
            | "LOCALAPPDATA"
            | "SSH_CONNECTION"
            | "SSH_CLIENT"
            | "ELECTRON_RUN_AS_NODE"
            | "AGYMATE_HOST_HOME"
            | "REAL_HOME" => continue,
            _ => {
                if !v.trim().is_empty() {
                    present.insert(k.clone());
                }
                out.push((k.clone(), v.clone()));
            }
        }
    }
    let home_str = resolved_home.to_string_lossy().into_owned();
    out.push(("HOME".to_string(), home_str.clone()));
    if !real_home.as_os_str().is_empty() {
        let real_str = real_home.to_string_lossy().into_owned();
        out.push(("AGYMATE_HOST_HOME".to_string(), real_str.clone()));
        out.push(("REAL_HOME".to_string(), real_str));
    }
    if should_inject_legacy_ssh_env(app_version) {
        out.push((
            "SSH_CONNECTION".to_string(),
            "127.0.0.1 50000 127.0.0.1 22".to_string(),
        ));
        out.push(("SSH_CLIENT".to_string(), "127.0.0.1 50000 22".to_string()));
    }
    if (os == "macos" || os == "darwin") && !real_home.as_os_str().is_empty() {
        let darwin_tool_envs = [
            ("XDG_CONFIG_HOME", real_home.join(".config")),
            ("XDG_DATA_HOME", real_home.join(".local").join("share")),
            ("XDG_CACHE_HOME", real_home.join(".cache")),
            ("GOPATH", real_home.join("go")),
            ("CARGO_HOME", real_home.join(".cargo")),
            ("RUSTUP_HOME", real_home.join(".rustup")),
            ("BUN_INSTALL", real_home.join(".bun")),
            (
                "ANDROID_HOME",
                real_home.join("Library").join("Android").join("sdk"),
            ),
            (
                "ANDROID_SDK_ROOT",
                real_home.join("Library").join("Android").join("sdk"),
            ),
        ];
        for (key, path) in darwin_tool_envs {
            if !present.contains(key) && path.is_dir() {
                out.push((key.to_string(), path.to_string_lossy().into_owned()));
            }
        }
    }
    if os == "windows" {
        let roaming = resolved_home.join("AppData").join("Roaming");
        let local = resolved_home.join("AppData").join("Local");
        let _ = fs::create_dir_all(&roaming);
        let _ = fs::create_dir_all(&local);
        out.push(("USERPROFILE".to_string(), home_str));
        out.push(("APPDATA".to_string(), roaming.to_string_lossy().into_owned()));
        out.push((
            "LOCALAPPDATA".to_string(),
            local.to_string_lossy().into_owned(),
        ));
    }
    out
}

pub fn collect_profile_env_overrides(full_env: &[(String, String)]) -> Vec<(String, String)> {
    if !cfg!(target_os = "macos") {
        return Vec::new();
    }
    const WANT: &[&str] = &[
        "HOME",
        "AGYMATE_HOST_HOME",
        "REAL_HOME",
        "SSH_CONNECTION",
        "SSH_CLIENT",
        "XDG_CONFIG_HOME",
        "XDG_DATA_HOME",
        "XDG_CACHE_HOME",
        "GOPATH",
        "CARGO_HOME",
        "RUSTUP_HOME",
        "BUN_INSTALL",
        "ANDROID_HOME",
        "ANDROID_SDK_ROOT",
        "HTTP_PROXY",
        "HTTPS_PROXY",
        "ALL_PROXY",
        "NO_PROXY",
        "http_proxy",
        "https_proxy",
        "all_proxy",
        "no_proxy",
        "TMPDIR",
        "LANG",
        "LC_ALL",
        "LC_CTYPE",
        "SSL_CERT_FILE",
        "SSL_CERT_DIR",
        "NODE_EXTRA_CA_CERTS",
        "PATH",
    ];
    let want_set: HashSet<&str> = WANT.iter().copied().collect();
    let mut idx_by_key: HashMap<String, usize> = HashMap::new();
    let mut out: Vec<(String, String)> = Vec::new();
    for (k, v) in full_env {
        if !want_set.contains(k.as_str()) {
            continue;
        }
        if let Some(&prev) = idx_by_key.get(k) {
            out[prev] = (k.clone(), v.clone());
        } else {
            idx_by_key.insert(k.clone(), out.len());
            out.push((k.clone(), v.clone()));
        }
    }
    out
}

pub fn app_bundle_from_binary(app_bin: &Path) -> Option<PathBuf> {
    let mut dir = app_bin.parent()?;
    while let Some(parent) = dir.parent() {
        if dir.file_name().and_then(|n| n.to_str()) == Some("MacOS")
            && parent.file_name().and_then(|n| n.to_str()) == Some("Contents")
        {
            let bundle = parent.parent()?;
            if bundle
                .file_name()
                .and_then(|n| n.to_str())
                .is_some_and(|n| n.ends_with(".app"))
                && bundle.is_dir()
            {
                return Some(bundle.to_path_buf());
            }
            return None;
        }
        if parent == dir {
            break;
        }
        dir = parent;
    }
    None
}

pub fn stderr_log_path_for(log_path: &Path) -> PathBuf {
    let s = log_path.to_string_lossy();
    if let Some(stem) = s.strip_suffix(".log") {
        PathBuf::from(format!("{stem}.err.log"))
    } else {
        PathBuf::from(format!("{s}.err.log"))
    }
}

pub fn build_darwin_open_args(
    bundle_path: &Path,
    new_instance: bool,
    args: &[String],
    env_overrides: &[(String, String)],
    log_path: Option<&Path>,
) -> Vec<String> {
    let mut out = Vec::with_capacity(args.len() + env_overrides.len() * 2 + 10);
    if new_instance {
        out.push("-n".to_string());
    }
    out.push("-a".to_string());
    out.push(bundle_path.to_string_lossy().into_owned());
    if let Some(lp) = log_path
        && !lp.as_os_str().is_empty()
    {
        out.push("--stdout".to_string());
        out.push(lp.to_string_lossy().into_owned());
        out.push("--stderr".to_string());
        out.push(stderr_log_path_for(lp).to_string_lossy().into_owned());
    }
    for (k, v) in env_overrides {
        if !k.trim().is_empty() {
            out.push("--env".to_string());
            out.push(format!("{k}={v}"));
        }
    }
    if !new_instance {
        let mut flag_args = Vec::new();
        for a in args {
            if a.starts_with('-') {
                flag_args.push(a.clone());
            } else if !a.trim().is_empty() {
                out.push(a.clone());
            }
        }
        if !flag_args.is_empty() {
            out.push("--args".to_string());
            out.extend(flag_args);
        }
        return out;
    }
    if !args.is_empty() {
        out.push("--args".to_string());
        out.extend(args.iter().cloned());
    }
    out
}

fn strip_inherited_launcher_env() -> Vec<(String, String)> {
    std::env::vars()
        .filter(|(k, _)| !matches!(k.as_str(), "ELECTRON_RUN_AS_NODE" | "SSH_CONNECTION" | "SSH_CLIENT"))
        .collect()
}

fn create_private_log_file(path: &Path) -> Result<()> {
    let mut opts = OpenOptions::new();
    opts.create(true).write(true).truncate(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        opts.mode(0o600);
    }
    opts.open(path)?;
    Ok(())
}

fn remove_if_empty(path: &Path) {
    if let Ok(m) = fs::metadata(path)
        && m.len() == 0
    {
        let _ = fs::remove_file(path);
    }
}

fn launch_app_platform(
    app_bin: &Path,
    new_instance: bool,
    args: &[String],
    env: Option<&[(String, String)]>,
    env_overrides: &[(String, String)],
    log_path: Option<&Path>,
    wait_for_pid: Option<&dyn Fn() -> u32>,
) -> Result<u32> {
    #[cfg(target_os = "macos")]
    {
        let darwin_open = Path::new("/usr/bin/open");
        if let Some(bundle_path) = app_bundle_from_binary(app_bin)
            && darwin_open.is_file()
        {
            let err_log_path = log_path.map(stderr_log_path_for);
            if let Some(lp) = log_path {
                create_private_log_file(lp)?;
                if let Some(ref elp) = err_log_path
                    && let Err(e) = create_private_log_file(elp)
                {
                    remove_if_empty(lp);
                    return Err(e);
                }
            }
            let open_args = build_darwin_open_args(
                &bundle_path,
                new_instance,
                args,
                env_overrides,
                log_path,
            );
            let mut cmd = Command::new(darwin_open);
            cmd.args(&open_args);
            cmd.env_clear();
            if let Some(ev) = env {
                cmd.envs(ev.iter().map(|(k, v)| (k, v)));
            } else {
                cmd.envs(strip_inherited_launcher_env());
            }
            let out = cmd.output()?;
            if !out.status.success() {
                if let Some(lp) = log_path {
                    remove_if_empty(lp);
                }
                if let Some(ref elp) = err_log_path {
                    remove_if_empty(elp);
                }
                let msg = String::from_utf8_lossy(&out.stderr).trim().to_string();
                if msg.is_empty() {
                    bail!("通过 LaunchServices 启动 {} 失败", bundle_path.display());
                } else {
                    bail!(
                        "通过 LaunchServices 启动 {} 失败: {msg}",
                        bundle_path.display()
                    );
                }
            }
            if let Some(wait_fn) = wait_for_pid {
                let deadline = Instant::now() + Duration::from_secs(10);
                let mut sleep_dur = Duration::from_millis(100);
                while Instant::now() < deadline {
                    let pid = wait_fn();
                    if pid > 0 {
                        return Ok(pid);
                    }
                    let rem = deadline.saturating_duration_since(Instant::now());
                    if rem.is_zero() {
                        break;
                    }
                    std::thread::sleep(sleep_dur.min(rem));
                    if sleep_dur < Duration::from_millis(500) {
                        sleep_dur += Duration::from_millis(100);
                    }
                }
            }
            return Ok(0);
        }
    }

    let _ = (new_instance, env_overrides);
    let pid = launch_detached_exec(app_bin, args, env, log_path)?;
    if let Some(wait_fn) = wait_for_pid {
        let found = wait_fn();
        if found > 0 {
            return Ok(found);
        }
    }
    Ok(pid)
}

fn launch_detached_exec(
    app_bin: &Path,
    args: &[String],
    env: Option<&[(String, String)]>,
    log_path: Option<&Path>,
) -> Result<u32> {
    let mut cmd = Command::new(app_bin);
    cmd.args(args);
    cmd.env_clear();
    if let Some(ev) = env {
        cmd.envs(ev.iter().map(|(k, v)| (k, v)));
    } else {
        cmd.envs(strip_inherited_launcher_env());
    }
    if let Some(lp) = log_path {
        let mut opts = OpenOptions::new();
        opts.create(true).write(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let file = opts.open(lp)?;
        let file_err = file.try_clone()?;
        cmd.stdout(Stdio::from(file));
        cmd.stderr(Stdio::from(file_err));
    } else {
        cmd.stdout(Stdio::null());
        cmd.stderr(Stdio::null());
    }
    cmd.stdin(Stdio::null());

    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        unsafe {
            cmd.pre_exec(|| {
                libc::setsid();
                Ok(())
            });
        }
    }

    let child = cmd.spawn().inspect_err(|_| {
        if let Some(lp) = log_path {
            remove_if_empty(lp);
        }
    })?;
    Ok(child.id())
}

pub fn stop_process_tree(pid: u32, force: bool) -> Result<()> {
    if pid == 0 || !is_pid_alive(pid) {
        return Ok(());
    }
    #[cfg(unix)]
    {
        let raw_pid = i32::try_from(pid).context("PID out of range")?;
        let pgid = unsafe { libc::getpgid(raw_pid) };
        let sig = if force { libc::SIGKILL } else { libc::SIGTERM };
        let rc = unsafe { libc::kill(raw_pid, sig) };
        if rc != 0 {
            let err = std::io::Error::last_os_error();
            if err.raw_os_error() != Some(libc::ESRCH) {
                return Err(err.into());
            }
        }
        let deadline = Instant::now() + Duration::from_millis(2500);
        while Instant::now() < deadline {
            if !is_pid_alive(pid) {
                break;
            }
            std::thread::sleep(Duration::from_millis(100));
        }

        if pgid == raw_pid && pgid > 1 {
            unsafe {
                libc::kill(-pgid, sig);
            }
            if is_pid_alive(pid) {
                let grp_deadline = Instant::now() + Duration::from_secs(1);
                while Instant::now() < grp_deadline {
                    if !is_pid_alive(pid) {
                        break;
                    }
                    std::thread::sleep(Duration::from_millis(100));
                }
            }
        }

        if is_pid_alive(pid) && force {
            if pgid == raw_pid && pgid > 1 {
                unsafe {
                    libc::kill(-pgid, libc::SIGKILL);
                }
            }
            unsafe {
                libc::kill(raw_pid, libc::SIGKILL);
            }
            let kill_deadline = Instant::now() + Duration::from_secs(1);
            while Instant::now() < kill_deadline {
                if !is_pid_alive(pid) {
                    break;
                }
                std::thread::sleep(Duration::from_millis(100));
            }
        }

        if is_pid_alive(pid) {
            bail!("process {pid} is still running");
        }
        Ok(())
    }
    #[cfg(windows)]
    {
        let mut args = vec!["/PID".to_string(), pid.to_string(), "/T".to_string()];
        if force {
            args.push("/F".to_string());
        }
        let out = Command::new("taskkill").args(&args).output()?;
        if !out.status.success() && is_pid_alive(pid) {
            bail!(
                "taskkill failed: {}",
                String::from_utf8_lossy(&out.stderr).trim()
            );
        }
        let deadline = Instant::now() + Duration::from_secs(3);
        while Instant::now() < deadline {
            if !is_pid_alive(pid) {
                return Ok(());
            }
            std::thread::sleep(Duration::from_millis(100));
        }
        if is_pid_alive(pid) {
            bail!("process {pid} is still running");
        }
        Ok(())
    }
}

fn resolve_app_binary(cfg: &Config) -> PathBuf {
    let main_path = expand_tilde(&cfg.paths.main_app_path);
    if cfg!(target_os = "macos") {
        if !main_path.as_os_str().is_empty() {
            let bin = main_path.join("Contents").join("MacOS").join("Antigravity");
            if bin.is_file() {
                return bin;
            }
        }
        let user_app = host_home_dir()
            .join("Applications")
            .join("Antigravity.app")
            .join("Contents")
            .join("MacOS")
            .join("Antigravity");
        if user_app.is_file() {
            return user_app;
        }
        return main_path.join("Contents").join("MacOS").join("Antigravity");
    }
    if main_path.is_file() {
        return main_path;
    }
    if let Ok(path_var) = std::env::var("PATH") {
        for cand in ["antigravity", "Antigravity.exe", "Antigravity"] {
            for dir in std::env::split_paths(&path_var) {
                let p = dir.join(cand);
                if p.is_file() {
                    return p;
                }
            }
        }
    }
    main_path
}

fn resolve_ide_binary(cfg: &Config) -> PathBuf {
    let ide_path = expand_tilde(&cfg.paths.ide_app_path);
    if cfg!(target_os = "macos") && !ide_path.as_os_str().is_empty() {
        for name in ["Antigravity IDE", "Antigravity"] {
            let bin = ide_path.join("Contents").join("MacOS").join(name);
            if bin.is_file() {
                return bin;
            }
        }
    }
    ide_path
}

fn prune_launch_logs(log_dir: &Path, keep: usize) {
    let Ok(entries) = fs::read_dir(log_dir) else {
        return;
    };
    struct Pair {
        mt: std::time::SystemTime,
        files: Vec<PathBuf>,
    }
    let mut by_stem: HashMap<String, Pair> = HashMap::new();
    for ent in entries.flatten() {
        let name = ent.file_name();
        let Some(name_str) = name.to_str() else {
            continue;
        };
        if !name_str.starts_with("launch-") || !name_str.ends_with(".log") {
            continue;
        }
        let path = ent.path();
        let Ok(mt) = fs::metadata(&path).and_then(|m| m.modified()) else {
            continue;
        };
        let stem = name_str
            .strip_suffix(".err.log")
            .or_else(|| name_str.strip_suffix(".log"))
            .unwrap_or(name_str)
            .to_string();
        let entry = by_stem.entry(stem).or_insert_with(|| Pair {
            mt,
            files: Vec::new(),
        });
        if mt > entry.mt {
            entry.mt = mt;
        }
        entry.files.push(path);
    }
    if by_stem.len() <= keep {
        return;
    }
    let mut items: Vec<Pair> = by_stem.into_values().collect();
    items.sort_by_key(|a| std::cmp::Reverse(a.mt));
    for p in items.into_iter().skip(keep) {
        for f in p.files {
            let _ = fs::remove_file(f);
        }
    }
}

/// Creates or repairs `~/Applications/Antigravity (<name>).app` on macOS.
pub fn ensure_macos_launcher_stub(name: &str) -> Result<()> {
    validate_profile_name(name)?;
    if !cfg!(target_os = "macos") {
        return Ok(());
    }
    let real_home = host_home_dir();
    let apps_dir = real_home.join("Applications");
    fs::create_dir_all(&apps_dir)?;
    let app_path = apps_dir.join(format!("Antigravity ({name}).app"));
    if app_path.parent() != Some(apps_dir.as_path()) {
        bail!("unsafe launcher bundle path for {name:?}");
    }
    let cli_bin = resolve_cli_binary(None);
    let slug = NON_ID_CHARS_RE
        .replace_all(&name.to_ascii_lowercase(), "-")
        .trim_matches(|c| c == '-' || c == '.')
        .to_string();
    let slug = if slug.is_empty() {
        "profile".to_string()
    } else {
        slug
    };
    let log_file = real_home
        .join("Library")
        .join("Logs")
        .join("AgyMate-launcher.log");
    let log_dir = log_file.parent().unwrap_or(&real_home);
    let script = format!(
        "#!/bin/sh\nmkdir -p {}\nexec {} profile launch {} >>{} 2>&1 &\n",
        shell_single_quote(&log_dir.to_string_lossy()),
        shell_single_quote(&cli_bin.to_string_lossy()),
        shell_single_quote(name),
        shell_single_quote(&log_file.to_string_lossy()),
    );
    write_macos_launcher_bundle(
        &app_path,
        &format!("io.agymate.profile.{slug}"),
        &format!("Antigravity ({name})"),
        resolve_antigravity_icon(None, &real_home).as_deref(),
        &script,
    )
}

/// Creates `~/Applications/Antigravity (AgyMate).app` on macOS.
pub fn ensure_main_app_launcher_stub(cfg: &Config) -> Result<PathBuf> {
    if !cfg!(target_os = "macos") {
        bail!("快捷启动器 .app 仅支持 macOS（其他平台请直接运行 `agymate launch`）");
    }
    let real_home = host_home_dir();
    if real_home.as_os_str().is_empty() {
        bail!("无法解析宿主用户主目录");
    }
    let apps_dir = real_home.join("Applications");
    fs::create_dir_all(&apps_dir)?;
    let app_path = apps_dir.join("Antigravity (AgyMate).app");
    let cli_bin = resolve_cli_binary(None);
    let log_file = real_home
        .join("Library")
        .join("Logs")
        .join("AgyMate-launcher.log");
    let log_dir = log_file.parent().unwrap_or(&real_home);
    let script = format!(
        "#!/bin/sh\nmkdir -p {}\nexec {} launch >>{} 2>&1 &\n",
        shell_single_quote(&log_dir.to_string_lossy()),
        shell_single_quote(&cli_bin.to_string_lossy()),
        shell_single_quote(&log_file.to_string_lossy()),
    );
    let main_app = expand_tilde(&cfg.paths.main_app_path);
    write_macos_launcher_bundle(
        &app_path,
        "io.agymate.launcher.main",
        "Antigravity (AgyMate)",
        resolve_antigravity_icon(Some(&main_app), &real_home).as_deref(),
        &script,
    )?;
    Ok(app_path)
}

fn resolve_antigravity_icon(main_app_dir: Option<&Path>, real_home: &Path) -> Option<PathBuf> {
    let mut cands = Vec::new();
    if let Some(m) = main_app_dir
        && !m.as_os_str().is_empty()
    {
        cands.push(m.join("Contents").join("Resources").join("icon.icns"));
    }
    cands.push(PathBuf::from(
        "/Applications/Antigravity.app/Contents/Resources/icon.icns",
    ));
    if !real_home.as_os_str().is_empty() {
        cands.push(
            real_home
                .join("Applications")
                .join("Antigravity.app")
                .join("Contents")
                .join("Resources")
                .join("icon.icns"),
        );
    }
    cands.into_iter().find(|p| p.is_file())
}

fn write_macos_launcher_bundle(
    app_path: &Path,
    bundle_id: &str,
    bundle_name: &str,
    icon_src: Option<&Path>,
    exec_script: &str,
) -> Result<()> {
    if app_path.exists() {
        fs::remove_dir_all(app_path)?;
    }
    let contents_dir = app_path.join("Contents");
    let macos_dir = contents_dir.join("MacOS");
    let res_dir = contents_dir.join("Resources");
    fs::create_dir_all(&macos_dir)?;

    let mut icon_block = String::new();
    if let Some(src) = icon_src
        && let Ok(raw_icon) = fs::read(src)
        && !raw_icon.is_empty()
        && fs::create_dir_all(&res_dir).is_ok()
        && fs::write(res_dir.join("icon.icns"), &raw_icon).is_ok()
    {
        icon_block = "\t<key>CFBundleIconFile</key>\n\t<string>icon</string>\n".to_string();
    }

    let plist = format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>launcher</string>
{icon_block}	<key>CFBundleIdentifier</key>
	<string>{bundle_id}</string>
	<key>CFBundleName</key>
	<string>{bundle_name}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>LSUIElement</key>
	<true/>
</dict>
</plist>
"#
    );
    fs::write(contents_dir.join("Info.plist"), plist)?;
    let launcher_path = macos_dir.join("launcher");
    fs::write(&launcher_path, exec_script)?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&launcher_path, fs::Permissions::from_mode(0o755))?;
    }
    Ok(())
}

/// Removes `//` line comments, `/* */` block comments, and trailing commas outside string literals.
pub fn strip_jsonc(src: &[u8]) -> Vec<u8> {
    let n = src.len();
    let mut out = Vec::with_capacity(n);
    let mut in_str = false;
    let mut escaped = false;
    let mut i = 0usize;
    while i < n {
        let c = src[i];
        if in_str {
            out.push(c);
            if escaped {
                escaped = false;
            } else if c == b'\\' {
                escaped = true;
            } else if c == b'"' {
                in_str = false;
            }
            i += 1;
            continue;
        }
        if c == b'"' {
            in_str = true;
            out.push(c);
            i += 1;
            continue;
        }
        if c == b'/' && i + 1 < n {
            if src[i + 1] == b'/' {
                i += 2;
                while i < n && src[i] != b'\n' {
                    i += 1;
                }
                if i < n {
                    out.push(b'\n');
                    i += 1;
                }
                continue;
            }
            if src[i + 1] == b'*' {
                i += 2;
                while i + 1 < n && !(src[i] == b'*' && src[i + 1] == b'/') {
                    i += 1;
                }
                if i + 1 < n {
                    i += 2;
                } else {
                    i = n;
                }
                continue;
            }
        }
        out.push(c);
        i += 1;
    }

    let mut cleaned = Vec::with_capacity(out.len());
    in_str = false;
    escaped = false;
    let m = out.len();
    for j in 0..m {
        let c = out[j];
        if in_str {
            cleaned.push(c);
            if escaped {
                escaped = false;
            } else if c == b'\\' {
                escaped = true;
            } else if c == b'"' {
                in_str = false;
            }
            continue;
        }
        if c == b'"' {
            in_str = true;
            cleaned.push(c);
            continue;
        }
        if c == b',' {
            let mut k = j + 1;
            while k < m && matches!(out[k], b' ' | b'\t' | b'\r' | b'\n') {
                k += 1;
            }
            if k < m && (out[k] == b'}' || out[k] == b']') {
                continue;
            }
        }
        cleaned.push(c);
    }

    let start = cleaned
        .iter()
        .position(|b| !b.is_ascii_whitespace())
        .unwrap_or(cleaned.len());
    let end = cleaned
        .iter()
        .rposition(|b| !b.is_ascii_whitespace())
        .map(|p| p + 1)
        .unwrap_or(start);
    cleaned[start..end].to_vec()
}
