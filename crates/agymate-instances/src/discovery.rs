use crate::account::{
    FileSig, classify_auth_state, extract_account_from_gemini_root, extract_account_info,
    extract_email_from_user_data_dir, read_app_bundle_version, stat_file_sig,
};
use crate::lifecycle::read_profile_meta;
use crate::shell_bridge::is_shell_bridge_missing;
use crate::symlinks::{host_keychain_linked, inspect_broken_symlinks, inspect_profile_dev_sync};
use crate::types::{HubInfo, Instance, KIND_CUSTOM, KIND_IDE, KIND_MAIN, KIND_PROFILE, ProcEntry};
use agymate_core::Config;
use agymate_core::paths::{expand_tilde, host_home_dir};
use regex::Regex;
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{LazyLock, Mutex};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const PROFILE_INSPECT_CACHE_TTL: Duration = Duration::from_secs(30);

pub(crate) static NON_ID_CHARS_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"[^a-z0-9._-]+").unwrap());

#[derive(Debug, Clone, PartialEq, Eq)]
struct ProfileInspectKey {
    real_home: PathBuf,
    policy: String,
    os: String,
    real_sig: FileSig,
    home_sig: FileSig,
    home_lib_sig: FileSig,
    meta_sig: FileSig,
}

#[derive(Debug, Clone, Default)]
struct ProfileInspectResult {
    missing_dev: Vec<String>,
    shadowed_dev: Vec<String>,
    broken_count: usize,
    broken_names: Vec<String>,
    shell_bridge_missing: bool,
}

struct ProfileInspectCacheEntry {
    key: ProfileInspectKey,
    res: ProfileInspectResult,
    cached_at: Instant,
}

static PROFILE_INSPECT_CACHE: LazyLock<Mutex<HashMap<PathBuf, ProfileInspectCacheEntry>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));

pub fn invalidate_profile_inspect_cache(profile_dir: &Path) {
    if profile_dir.as_os_str().is_empty() {
        return;
    }
    if let Ok(mut guard) = PROFILE_INSPECT_CACHE.lock() {
        guard.remove(profile_dir);
    }
}

fn inspect_profile_cached(
    profile_dir: &Path,
    real_home: &Path,
    home_dir: &Path,
    policy: &str,
    os: &str,
) -> ProfileInspectResult {
    let key = ProfileInspectKey {
        real_home: real_home.to_path_buf(),
        policy: policy.to_string(),
        os: os.to_string(),
        real_sig: stat_file_sig(real_home),
        home_sig: stat_file_sig(home_dir),
        home_lib_sig: stat_file_sig(&home_dir.join("Library")),
        meta_sig: stat_file_sig(&profile_dir.join("profile.json")),
    };
    let now = Instant::now();
    if let Ok(guard) = PROFILE_INSPECT_CACHE.lock()
        && let Some(ent) = guard.get(profile_dir)
        && ent.key == key
        && now.duration_since(ent.cached_at) < PROFILE_INSPECT_CACHE_TTL
    {
        return ent.res.clone();
    }

    let (missing_dev, shadowed_dev) = inspect_profile_dev_sync(real_home, home_dir, policy, os);
    let (broken_count, broken_names) = inspect_broken_symlinks(home_dir);
    let shell_bridge_missing = is_shell_bridge_missing(real_home, home_dir, policy, os);
    let res = ProfileInspectResult {
        missing_dev,
        shadowed_dev,
        broken_count,
        broken_names,
        shell_bridge_missing,
    };

    if let Ok(mut guard) = PROFILE_INSPECT_CACHE.lock() {
        guard.insert(
            profile_dir.to_path_buf(),
            ProfileInspectCacheEntry {
                key,
                res: res.clone(),
                cached_at: now,
            },
        );
    }
    res
}

/// Lists local OS processes (`ps -eo pid=,ppid=,args=` on Unix, PowerShell CIM on Windows).
pub fn list_processes() -> Vec<ProcEntry> {
    #[cfg(unix)]
    {
        let out = Command::new("ps")
            .args(["-eo", "pid=,ppid=,args="])
            .output()
            .ok()
            .filter(|o| o.status.success())
            .or_else(|| {
                Command::new("ps")
                    .args(["-axo", "pid=,ppid=,command="])
                    .output()
                    .ok()
                    .filter(|o| o.status.success())
            });
        match out {
            Some(o) => parse_unix_ps_output(&String::from_utf8_lossy(&o.stdout)),
            None => Vec::new(),
        }
    }
    #[cfg(windows)]
    {
        const PS_SCRIPT: &str = "$p = Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,CommandLine,Name; if ($p) { $p | ConvertTo-Json -Compress }";
        let out = Command::new("powershell")
            .args(["-NoProfile", "-NonInteractive", "-Command", PS_SCRIPT])
            .output()
            .ok()
            .filter(|o| o.status.success());
        match out {
            Some(o) => parse_windows_process_json(&o.stdout),
            None => Vec::new(),
        }
    }
}

pub fn parse_unix_ps_output(raw: &str) -> Vec<ProcEntry> {
    let mut res = Vec::new();
    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let mut parts = trimmed.split_whitespace();
        let (Some(pid_str), Some(ppid_str), Some(_)) = (parts.next(), parts.next(), parts.next())
        else {
            continue;
        };
        let (Ok(pid), Ok(ppid)) = (pid_str.parse::<u32>(), ppid_str.parse::<u32>()) else {
            continue;
        };
        let rest = trimmed[pid_str.len()..].trim_start();
        let cmd = rest[ppid_str.len()..].trim_start();
        res.push(ProcEntry {
            pid,
            ppid,
            command: cmd.to_string(),
        });
    }
    res
}

pub fn parse_windows_process_json(raw: &[u8]) -> Vec<ProcEntry> {
    let trimmed = std::str::from_utf8(raw).unwrap_or("").trim();
    if trimmed.is_empty() {
        return Vec::new();
    }
    #[derive(serde::Deserialize)]
    struct WinProc {
        #[serde(rename = "ProcessId", default)]
        process_id: u32,
        #[serde(rename = "ParentProcessId", default)]
        parent_process_id: u32,
        #[serde(rename = "CommandLine", default)]
        command_line: Option<String>,
        #[serde(rename = "Name", default)]
        name: Option<String>,
    }
    let items: Vec<WinProc> = if trimmed.starts_with('[') {
        serde_json::from_str(trimmed).unwrap_or_default()
    } else if let Ok(single) = serde_json::from_str::<WinProc>(trimmed) {
        vec![single]
    } else {
        Vec::new()
    };

    let mut res = Vec::with_capacity(items.len());
    for it in items {
        if it.process_id == 0 {
            continue;
        }
        let cmd = it
            .command_line
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .or_else(|| it.name.as_deref().map(str::trim).filter(|s| !s.is_empty()));
        let Some(cmd) = cmd else { continue };
        res.push(ProcEntry {
            pid: it.process_id,
            ppid: it.parent_process_id,
            command: cmd.to_string(),
        });
    }
    res
}

/// Reports whether a process with the given PID currently exists.
pub fn is_pid_alive(pid: u32) -> bool {
    if pid == 0 {
        return false;
    }
    #[cfg(unix)]
    {
        let Ok(raw_pid) = i32::try_from(pid) else {
            return false;
        };
        let rc = unsafe { libc::kill(raw_pid, 0) };
        if rc == 0 {
            return true;
        }
        std::io::Error::last_os_error().raw_os_error() == Some(libc::EPERM)
    }
    #[cfg(windows)]
    {
        let pid_str = pid.to_string();
        let Ok(out) = Command::new("tasklist")
            .args(["/FI", &format!("PID eq {pid_str}"), "/NH", "/FO", "CSV"])
            .output()
        else {
            return false;
        };
        for line in String::from_utf8_lossy(&out.stdout).lines() {
            let line = line.trim();
            if line.is_empty() || line.starts_with("INFO:") {
                continue;
            }
            for field in line.split(',') {
                if field.trim_matches(|c| c == '"' || c == ' ' || c == '\r' || c == '\t') == pid_str
                {
                    return true;
                }
            }
        }
        false
    }
}

/// Scans `main`, optional `ide`, isolated profiles under `cfg.paths.profiles_dir`,
/// and any running ad-hoc `--user-data-dir=` Antigravity processes.
pub fn discover_all(cfg: &Config) -> Vec<Instance> {
    let procs = list_processes();
    discover_all_with_procs(cfg, &procs)
}

/// Deterministic variant of [`discover_all`] accepting a pre-captured process table.
pub fn discover_all_with_procs(cfg: &Config, procs: &[ProcEntry]) -> Vec<Instance> {
    let real_home = host_home_dir();
    let main_app_path = expand_tilde(&cfg.paths.main_app_path);
    let ide_app_path = if cfg.paths.ide_app_path.trim().is_empty() {
        PathBuf::new()
    } else {
        expand_tilde(&cfg.paths.ide_app_path)
    };
    let profiles_dir = expand_tilde(&cfg.paths.profiles_dir);

    let (main_data_dir, ide_data_dir) = default_user_data_dirs(&real_home);
    let main_gemini = real_home.join(".gemini").join("antigravity");
    let cli_gemini = real_home.join(".gemini").join("antigravity-cli");
    let ide_gemini = real_home.join(".gemini").join("antigravity-ide");

    let main_pid = find_main_app_pid(procs, &main_app_path);
    let ide_pid = find_ide_app_pid(procs, &ide_app_path);

    let main_app_version = read_app_bundle_version(&main_app_path);
    let ide_app_version = read_app_bundle_version(&ide_app_path);

    let ide_gemini_dirs = if ide_gemini.is_dir() {
        vec![ide_gemini.to_string_lossy().into_owned()]
    } else {
        Vec::new()
    };

    let mut main_email = extract_email_from_user_data_dir(&main_data_dir);
    if main_email.is_empty() {
        main_email = extract_account_from_gemini_root(&real_home.join(".gemini")).email;
    }
    let ide_email = extract_email_from_user_data_dir(&ide_data_dir);

    let mut main_inst = Instance {
        id: KIND_MAIN.to_string(),
        kind: KIND_MAIN.to_string(),
        name: "Antigravity".to_string(),
        read_only_lifecycle: true,
        app_path: main_app_path.to_string_lossy().into_owned(),
        data_dir: main_data_dir.to_string_lossy().into_owned(),
        home_dir: real_home.to_string_lossy().into_owned(),
        gemini_dirs: existing_dirs(&[main_gemini.clone(), cli_gemini]),
        primary_gemini_dir: main_gemini.to_string_lossy().into_owned(),
        pid: main_pid,
        cdp_port: read_dev_tools_port(&main_data_dir),
        email: main_email,
        auth_state: "keychain_managed".to_string(),
        app_version: main_app_version.clone(),
        ..Default::default()
    };

    let mut ide_inst = Instance {
        id: KIND_IDE.to_string(),
        kind: KIND_IDE.to_string(),
        name: "Antigravity IDE".to_string(),
        read_only_lifecycle: true,
        app_path: ide_app_path.to_string_lossy().into_owned(),
        data_dir: ide_data_dir.to_string_lossy().into_owned(),
        home_dir: real_home.to_string_lossy().into_owned(),
        gemini_dirs: ide_gemini_dirs.clone(),
        primary_gemini_dir: ide_gemini.to_string_lossy().into_owned(),
        pid: ide_pid,
        cdp_port: read_dev_tools_port(&ide_data_dir),
        email: ide_email,
        auth_state: "keychain_managed".to_string(),
        app_version: ide_app_version,
        ..Default::default()
    };

    let mut profile_insts = Vec::new();
    if let Ok(entries) = fs::read_dir(&profiles_dir) {
        let mut names = Vec::new();
        for ent in entries.flatten() {
            if !ent.file_type().map(|t| t.is_dir()).unwrap_or(false) {
                continue;
            }
            let Some(name) = ent.file_name().to_str().map(ToString::to_string) else {
                continue;
            };
            let pdir = profiles_dir.join(&name);
            if pdir.join("profile.json").is_file()
                || pdir.join("data").is_dir()
                || pdir.join("home").is_dir()
            {
                names.push(name);
            }
        }
        names.sort();
        for name in names {
            let pdir = profiles_dir.join(&name);
            profile_insts.push(discover_profile_with_app_version(
                &pdir,
                &name,
                &main_app_path,
                &main_app_version,
                procs,
            ));
        }
    }

    let mut known = Vec::with_capacity(2 + profile_insts.len());
    known.push(main_inst.clone());
    known.push(ide_inst.clone());
    known.extend(profile_insts.iter().cloned());

    let mut adhoc_insts = discover_adhoc_instances(procs, &known, &main_app_path);

    let shared_hubs = read_alive_hubs_from_dirs(
        &[main_gemini.join("daemon"), ide_gemini.join("daemon")],
        procs,
    );
    let (main_hub, ide_hub) =
        assign_hubs_by_ancestry(procs, &shared_hubs, main_pid, ide_pid, &mut adhoc_insts);

    main_inst.hub = main_hub;
    main_inst.running = main_pid > 0 || main_inst.hub.is_some();
    if !main_inst.running {
        main_inst.cdp_port = 0;
    }

    ide_inst.hub = ide_hub;
    ide_inst.running = ide_pid > 0 || ide_inst.hub.is_some();
    if !ide_inst.running {
        ide_inst.cdp_port = 0;
    }

    let has_ide = path_exists(&ide_app_path)
        || ide_inst.running
        || !ide_gemini_dirs.is_empty()
        || !ide_inst.email.is_empty();
    let has_other = has_ide || !profile_insts.is_empty() || !adhoc_insts.is_empty();

    let mut out = Vec::new();
    if path_exists(&main_app_path)
        || main_inst.running
        || !main_inst.email.is_empty()
        || !main_inst.gemini_dirs.is_empty()
        || !has_other
    {
        out.push(main_inst);
    }
    if has_ide {
        out.push(ide_inst);
    }
    out.extend(profile_insts);
    out.extend(adhoc_insts);
    out
}

pub fn default_user_data_dirs(real_home: &Path) -> (PathBuf, PathBuf) {
    if cfg!(target_os = "linux") {
        let cfg_home = std::env::var("XDG_CONFIG_HOME")
            .ok()
            .filter(|s| !s.trim().is_empty())
            .map(PathBuf::from)
            .unwrap_or_else(|| real_home.join(".config"));
        (cfg_home.join("Antigravity"), cfg_home.join("Antigravity IDE"))
    } else if cfg!(target_os = "windows") {
        let app_data = std::env::var("APPDATA")
            .ok()
            .filter(|s| !s.trim().is_empty())
            .map(PathBuf::from)
            .unwrap_or_else(|| real_home.join("AppData").join("Roaming"));
        (app_data.join("Antigravity"), app_data.join("Antigravity IDE"))
    } else {
        let app_support = real_home.join("Library").join("Application Support");
        (
            app_support.join("Antigravity"),
            app_support.join("Antigravity IDE"),
        )
    }
}

fn discover_profile_with_app_version(
    profile_dir: &Path,
    name: &str,
    app_path: &Path,
    app_version: &str,
    procs: &[ProcEntry],
) -> Instance {
    let home_dir = profile_dir.join("home");
    let data_dir = profile_dir.join("data");
    let meta = read_profile_meta(profile_dir);

    let std_gemini = home_dir.join(".gemini").join("antigravity");
    let cli_gemini = home_dir.join(".gemini").join("antigravity-cli");
    let legacy_box_gemini = home_dir.join(".gemini").join("antigravitybox");
    let gemini_dirs = existing_dirs(&[
        std_gemini.clone(),
        cli_gemini,
        legacy_box_gemini.clone(),
    ]);

    let pid = find_profile_pid(profile_dir, &data_dir, procs);
    let hub = find_latest_alive_hub(
        &[std_gemini.join("daemon"), legacy_box_gemini.join("daemon")],
        procs,
    );

    let mut acc = extract_account_info(profile_dir);
    let token_email = acc.email.clone();
    if acc.email.is_empty() {
        acc.email = extract_email_from_user_data_dir(&data_dir);
    }
    let auth_state = classify_auth_state(&acc, "missing");

    let display_name = if !meta.description.trim().is_empty() {
        meta.description.trim().to_string()
    } else {
        name.to_ascii_uppercase()
    };

    let running = pid > 0 || hub.is_some();
    let cdp_port = if running {
        read_dev_tools_port(&data_dir)
    } else {
        0
    };

    let real_home = host_home_dir();
    let inspect = inspect_profile_cached(
        profile_dir,
        &real_home,
        &home_dir,
        &meta.symlink_policy,
        std::env::consts::OS,
    );

    let runtime_version = hub
        .as_ref()
        .map(|h| h.ls_version.trim().to_string())
        .unwrap_or_default();
    let version_mismatch =
        !app_version.is_empty() && !same_app_version(&meta.last_app_version, app_version);
    let version_stale = !running && version_mismatch;
    let runtime_stale = running
        && !app_version.is_empty()
        && ((!runtime_version.is_empty() && !same_app_version(&runtime_version, app_version))
            || (!meta.last_app_version.is_empty() && version_mismatch));
    let env_drift_count = inspect.missing_dev.len() + inspect.shadowed_dev.len();

    Instance {
        id: name.to_string(),
        kind: KIND_PROFILE.to_string(),
        name: display_name,
        description: meta.description,
        running,
        pid,
        email: acc.email,
        auth_state,
        profile_dir: profile_dir.to_string_lossy().into_owned(),
        home_dir: home_dir.to_string_lossy().into_owned(),
        data_dir: data_dir.to_string_lossy().into_owned(),
        gemini_dirs,
        hub,
        symlink_policy: meta.symlink_policy,
        version_stale,
        runtime_stale,
        app_version: app_version.to_string(),
        last_app_version: meta.last_app_version.trim().to_string(),
        host_keychain_linked: host_keychain_linked(&home_dir),
        env_drift_count,
        shell_bridge_missing: inspect.shell_bridge_missing,
        read_only_lifecycle: false,
        app_path: app_path.to_string_lossy().into_owned(),
        primary_gemini_dir: std_gemini.to_string_lossy().into_owned(),
        cdp_port,
        access_token_exp: acc.token_exp,
        has_refresh_token: acc.has_refresh_token,
        broken_symlinks: inspect.broken_count,
        broken_symlink_names: inspect.broken_names,
        sandbox_account: token_email,
        account_mismatch: String::new(),
        missing_dev_symlinks: inspect.missing_dev,
        shadowed_dev_dirs: inspect.shadowed_dev,
        runtime_version,
    }
}

/// Compares Antigravity version strings tolerantly (leading `v`, build suffixes, whitespace).
/// An empty side never matches.
pub fn same_app_version(a: &str, b: &str) -> bool {
    let na = normalize_app_version(a);
    let nb = normalize_app_version(b);
    !na.is_empty() && !nb.is_empty() && na == nb
}

pub fn normalize_app_version(v: &str) -> String {
    let s = v.trim();
    let s = s
        .strip_prefix('v')
        .or_else(|| s.strip_prefix('V'))
        .unwrap_or(s);
    let end = s.find(['-', '+', ' ']).unwrap_or(s.len());
    s[..end].trim().to_string()
}

/// Returns the installed official Antigravity bundle version.
pub fn current_app_version(cfg: &Config) -> String {
    read_app_bundle_version(&expand_tilde(&cfg.paths.main_app_path))
}

fn walk_ancestors(
    proc_by_pid: &HashMap<u32, &ProcEntry>,
    start_pid: u32,
    include_self: bool,
    mut predicate: impl FnMut(&ProcEntry) -> bool,
) -> bool {
    if start_pid == 0 {
        return false;
    }
    let mut cur = start_pid;
    let mut seen = HashSet::with_capacity(8);
    for hop in 0..16 {
        if cur == 0 || !seen.insert(cur) {
            break;
        }
        let Some(&ent) = proc_by_pid.get(&cur) else {
            break;
        };
        if (hop > 0 || include_self) && predicate(ent) {
            return true;
        }
        if ent.ppid <= 1 {
            break;
        }
        cur = ent.ppid;
    }
    false
}

fn has_ancestor_pid(proc_by_pid: &HashMap<u32, &ProcEntry>, pid: u32, target_pid: u32) -> bool {
    if pid == 0 || target_pid == 0 {
        return false;
    }
    if pid == target_pid {
        return true;
    }
    walk_ancestors(proc_by_pid, pid, true, |ent| ent.ppid == target_pid)
}

fn is_ide_cmd(cmd: &str) -> bool {
    cmd.contains("Antigravity IDE.app")
        || cmd.contains("antigravity-ide")
        || cmd.contains("--app_data_dir antigravity-ide")
        || cmd.contains("--app_data_dir=antigravity-ide")
}

fn has_ide_in_ancestry(proc_by_pid: &HashMap<u32, &ProcEntry>, pid: u32) -> bool {
    walk_ancestors(proc_by_pid, pid, true, |ent| is_ide_cmd(&ent.command))
}

pub(crate) fn assign_hubs_by_ancestry(
    procs: &[ProcEntry],
    shared_hubs: &[HubInfo],
    main_pid: u32,
    ide_pid: u32,
    adhoc: &mut [Instance],
) -> (Option<HubInfo>, Option<HubInfo>) {
    let proc_by_pid: HashMap<u32, &ProcEntry> = procs.iter().map(|p| (p.pid, p)).collect();
    let mut claimed: HashSet<u32> = HashSet::new();

    for inst in adhoc.iter_mut() {
        if let Some(ref h) = inst.hub {
            claimed.insert(h.pid);
            continue;
        }
        if inst.pid == 0 {
            continue;
        }
        for h in shared_hubs {
            if claimed.contains(&h.pid) {
                continue;
            }
            if has_ancestor_pid(&proc_by_pid, h.pid, inst.pid) {
                inst.hub = Some(h.clone());
                claimed.insert(h.pid);
                break;
            }
        }
    }

    let mut main_hub: Option<HubInfo> = None;
    let mut ide_hub: Option<HubInfo> = None;

    // Pass 1: strict ancestry matching for IDE and Main.
    for h in shared_hubs {
        if claimed.contains(&h.pid) {
            continue;
        }
        let is_ide = (ide_pid > 0 && has_ancestor_pid(&proc_by_pid, h.pid, ide_pid))
            || has_ide_in_ancestry(&proc_by_pid, h.pid);
        if is_ide {
            claimed.insert(h.pid);
            if ide_hub.is_none() {
                ide_hub = Some(h.clone());
            }
            continue;
        }
        if main_pid > 0 && has_ancestor_pid(&proc_by_pid, h.pid, main_pid) {
            claimed.insert(h.pid);
            if main_hub.is_none() {
                main_hub = Some(h.clone());
            }
        }
    }

    // Pass 2: headless/detached fallback when a hub was reparented to PPID 1.
    if main_hub.is_none() {
        for h in shared_hubs {
            if claimed.contains(&h.pid) {
                continue;
            }
            if (ide_pid > 0 && has_ancestor_pid(&proc_by_pid, h.pid, ide_pid))
                || has_ide_in_ancestry(&proc_by_pid, h.pid)
            {
                continue;
            }
            let adhoc_owned = adhoc
                .iter()
                .any(|inst| inst.pid > 0 && has_ancestor_pid(&proc_by_pid, h.pid, inst.pid));
            if adhoc_owned {
                continue;
            }
            main_hub = Some(h.clone());
            claimed.insert(h.pid);
            break;
        }
    }

    (main_hub, ide_hub)
}

#[derive(Clone)]
struct HubCandidate {
    hub: HubInfo,
    mtime: SystemTime,
}

pub fn read_alive_hubs_from_dirs(daemon_dirs: &[PathBuf], procs: &[ProcEntry]) -> Vec<HubInfo> {
    let mut by_pid: HashMap<u32, HubCandidate> = HashMap::new();
    for dir in daemon_dirs {
        for c in read_alive_hub_candidates(dir, procs) {
            let replace = by_pid
                .get(&c.hub.pid)
                .map(|prev| c.mtime > prev.mtime)
                .unwrap_or(true);
            if replace {
                by_pid.insert(c.hub.pid, c);
            }
        }
    }
    let mut list: Vec<HubCandidate> = by_pid.into_values().collect();
    list.sort_by_key(|a| std::cmp::Reverse(a.mtime));
    list.into_iter().map(|c| c.hub).collect()
}

pub fn find_latest_alive_hub(daemon_dirs: &[PathBuf], procs: &[ProcEntry]) -> Option<HubInfo> {
    for d in daemon_dirs {
        let hubs = read_alive_hub_candidates(d, procs);
        if let Some(first) = hubs.into_iter().next() {
            return Some(first.hub);
        }
    }
    None
}

fn read_alive_hub_candidates(daemon_dir: &Path, procs: &[ProcEntry]) -> Vec<HubCandidate> {
    let Ok(entries) = fs::read_dir(daemon_dir) else {
        return Vec::new();
    };
    let proc_alive: HashSet<u32> = procs.iter().map(|p| p.pid).collect();
    let mut list = Vec::new();

    for ent in entries.flatten() {
        let name = ent.file_name();
        let Some(name_str) = name.to_str() else {
            continue;
        };
        if !name_str.starts_with("hub_") || !name_str.ends_with(".json") {
            continue;
        }
        let path = ent.path();
        let Ok(raw) = fs::read_to_string(&path) else {
            continue;
        };
        let Ok(mut hub) = serde_json::from_str::<HubInfo>(&raw) else {
            continue;
        };
        if hub.pid == 0 || hub.http_port == 0 {
            continue;
        }
        if !procs.is_empty() {
            if !proc_alive.contains(&hub.pid) {
                continue;
            }
        } else if !is_pid_alive(hub.pid) {
            continue;
        }
        hub.file_path = path.to_string_lossy().into_owned();
        let mtime = fs::metadata(&path)
            .and_then(|m| m.modified())
            .unwrap_or(UNIX_EPOCH);
        list.push(HubCandidate { hub, mtime });
    }

    list.sort_by_key(|a| std::cmp::Reverse(a.mtime));
    list
}

fn has_binary_prefix(cmd: &str, prefix: &str) -> bool {
    if prefix.is_empty() || !cmd.starts_with(prefix) {
        return false;
    }
    if cmd.len() == prefix.len() {
        return true;
    }
    matches!(cmd.as_bytes()[prefix.len()], b' ' | b'\t')
}

pub(crate) fn find_main_app_pid(procs: &[ProcEntry], main_app_path: &Path) -> u32 {
    if cfg!(target_os = "macos") {
        let bin_suffix = main_app_path
            .join("Contents")
            .join("MacOS")
            .join("Antigravity")
            .to_string_lossy()
            .into_owned();
        for p in procs {
            if has_binary_prefix(&p.command, &bin_suffix)
                && !p.command.contains("Helper")
                && !p.command.contains("--user-data-dir=")
            {
                return p.pid;
            }
        }
        return 0;
    }
    let main_str = main_app_path.to_string_lossy();
    for p in procs {
        if p.command.contains("--type=") || p.command.contains("--user-data-dir=") {
            continue;
        }
        let lower = p.command.to_ascii_lowercase();
        if ((!main_str.is_empty() && has_binary_prefix(&p.command, &main_str))
            || lower.contains("antigravity"))
            && !lower.contains("agymate")
            && !lower.contains("language_server")
        {
            return p.pid;
        }
    }
    0
}

pub(crate) fn find_ide_app_pid(procs: &[ProcEntry], ide_app_path: &Path) -> u32 {
    if ide_app_path.as_os_str().is_empty() {
        return 0;
    }
    if cfg!(target_os = "macos") {
        let macos_dir = format!(
            "{}{}",
            ide_app_path.join("Contents").join("MacOS").to_string_lossy(),
            std::path::MAIN_SEPARATOR
        );
        for p in procs {
            if p.command.starts_with(&macos_dir) && !p.command.contains("Helper") {
                return p.pid;
            }
        }
        return 0;
    }
    let ide_str = ide_app_path.to_string_lossy();
    for p in procs {
        if !p.command.contains("--type=") && has_binary_prefix(&p.command, &ide_str) {
            return p.pid;
        }
    }
    0
}

fn discover_adhoc_instances(
    procs: &[ProcEntry],
    known: &[Instance],
    default_app_path: &Path,
) -> Vec<Instance> {
    let mut known_dirs: HashSet<PathBuf> = HashSet::new();
    let mut used_ids: HashSet<String> = HashSet::new();
    for inst in known {
        used_ids.insert(inst.id.clone());
        add_known_dir(&mut known_dirs, Path::new(&inst.data_dir));
    }

    let mut extra = Vec::new();
    for p in procs {
        if p.command.contains("--type=") || p.command.contains("Helper") {
            continue;
        }
        if !p.command.to_ascii_lowercase().contains("antigravity") {
            continue;
        }
        let udir = extract_user_data_dir(&p.command);
        if udir.is_empty() {
            continue;
        }
        let clean = PathBuf::from(&udir);
        let resolved = fs::canonicalize(&clean).unwrap_or_else(|_| clean.clone());
        if known_dirs.contains(&clean) || known_dirs.contains(&resolved) {
            continue;
        }
        if !clean.is_dir() {
            continue;
        }
        add_known_dir(&mut known_dirs, &clean);

        let mut base = clean
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or("instance")
            .to_string();
        if base.eq_ignore_ascii_case("data")
            && let Some(parent) = clean
                .parent()
                .and_then(|p| p.file_name())
                .and_then(|s| s.to_str())
            && !parent.is_empty()
        {
            base = parent.to_string();
        }
        let slug = NON_ID_CHARS_RE
            .replace_all(&base.to_ascii_lowercase(), "-")
            .trim_matches(|c| c == '-' || c == '.')
            .to_string();
        let slug = if slug.is_empty() {
            "instance".to_string()
        } else {
            slug
        };
        let mut id = format!("custom-{slug}");
        if used_ids.contains(&id) {
            let mut n = 2usize;
            loop {
                let cand = format!("{id}-{n}");
                if !used_ids.contains(&cand) {
                    id = cand;
                    break;
                }
                n += 1;
            }
        }
        used_ids.insert(id.clone());

        let mut inst = Instance {
            id,
            kind: KIND_CUSTOM.to_string(),
            name: base,
            description: "外部 --user-data-dir 实例".to_string(),
            running: true,
            pid: p.pid,
            email: extract_email_from_user_data_dir(&clean),
            auth_state: "keychain_managed".to_string(),
            data_dir: clean.to_string_lossy().into_owned(),
            read_only_lifecycle: true,
            app_path: default_app_path.to_string_lossy().into_owned(),
            cdp_port: read_dev_tools_port(&clean),
            ..Default::default()
        };

        let parent = clean.parent().unwrap_or_else(|| Path::new(""));
        for cand_gemini in [
            parent.join("home").join(".gemini").join("antigravity"),
            parent.join(".gemini").join("antigravity"),
            clean.join(".gemini").join("antigravity"),
        ] {
            if cand_gemini.is_dir() {
                if let Some(gemini_root) = cand_gemini.parent() {
                    if let Some(home_dir) = gemini_root.parent() {
                        inst.home_dir = home_dir.to_string_lossy().into_owned();
                    }
                    let acc = extract_account_from_gemini_root(gemini_root);
                    if !acc.email.is_empty() {
                        inst.email = acc.email.clone();
                    }
                    if acc.has_token || acc.has_refresh_token {
                        inst.auth_state = classify_auth_state(&acc, "keychain_managed");
                        inst.access_token_exp = acc.token_exp;
                        inst.has_refresh_token = acc.has_refresh_token;
                    }
                }
                inst.primary_gemini_dir = cand_gemini.to_string_lossy().into_owned();
                inst.gemini_dirs = vec![inst.primary_gemini_dir.clone()];
                inst.hub = find_latest_alive_hub(&[cand_gemini.join("daemon")], procs);
                break;
            }
        }

        extra.push(inst);
    }

    extra.sort_by(|a, b| a.id.cmp(&b.id));
    extra
}

fn add_known_dir(set: &mut HashSet<PathBuf>, dir: &Path) {
    if dir.as_os_str().is_empty() {
        return;
    }
    set.insert(dir.to_path_buf());
    if let Ok(resolved) = fs::canonicalize(dir) {
        set.insert(resolved);
    }
}

pub fn extract_user_data_dir(cmd: &str) -> String {
    const FLAG: &str = "--user-data-dir=";
    let bytes = cmd.as_bytes();
    let mut idx = 0usize;
    while let Some(rel) = cmd[idx..].find(FLAG) {
        let pos = idx + rel;
        if pos > 0 && !matches!(bytes[pos - 1], b' ' | b'\t' | b'"' | b'\'') {
            idx = pos + FLAG.len();
            continue;
        }
        let rest = &cmd[pos + FLAG.len()..];
        if rest.is_empty() {
            return String::new();
        }
        let rbytes = rest.as_bytes();
        if rbytes[0] == b'"' || rbytes[0] == b'\'' {
            let quote = rbytes[0];
            let mut out = String::new();
            let mut i = 1usize;
            while i < rbytes.len() {
                if quote == b'"'
                    && rbytes[i] == b'\\'
                    && i + 1 < rbytes.len()
                    && (rbytes[i + 1] == b'"' || rbytes[i + 1] == b'\\')
                {
                    out.push(rbytes[i + 1] as char);
                    i += 2;
                    continue;
                }
                if rbytes[i] == quote {
                    return out;
                }
                out.push(rbytes[i] as char);
                i += 1;
            }
            return out;
        }
        let mut out = String::new();
        let mut i = 0usize;
        while i < rbytes.len() {
            if rbytes[i] == b'\\'
                && i + 1 < rbytes.len()
                && matches!(rbytes[i + 1], b' ' | b'\t' | b'\\')
            {
                out.push(rbytes[i + 1] as char);
                i += 2;
                continue;
            }
            if matches!(rbytes[i], b' ' | b'\t' | b'\r' | b'\n') {
                break;
            }
            out.push(rbytes[i] as char);
            i += 1;
        }
        return out;
    }
    String::new()
}

pub(crate) fn find_profile_pid(profile_dir: &Path, data_dir: &Path, procs: &[ProcEntry]) -> u32 {
    let resolved_data = fs::canonicalize(data_dir).unwrap_or_else(|_| data_dir.to_path_buf());
    let marker = format!("--user-data-dir={}", resolved_data.to_string_lossy());
    let marker_raw = format!("--user-data-dir={}", data_dir.to_string_lossy());

    if let Ok(raw) = fs::read_to_string(profile_dir.join("run.pid"))
        && let Ok(pid) = raw.trim().parse::<u32>()
        && pid > 0
    {
        for p in procs {
            if p.pid != pid || p.command.contains("--type=") {
                continue;
            }
            if has_exact_arg_token(&p.command, &marker)
                || (marker_raw != marker && has_exact_arg_token(&p.command, &marker_raw))
            {
                return pid;
            }
        }
    }

    for p in procs {
        if p.command.contains("--type=") {
            continue;
        }
        if has_exact_arg_token(&p.command, &marker)
            || (marker_raw != marker && has_exact_arg_token(&p.command, &marker_raw))
        {
            return p.pid;
        }
    }
    0
}

pub(crate) fn has_exact_arg_token(cmd: &str, token: &str) -> bool {
    if token.is_empty() {
        return false;
    }
    let bytes = cmd.as_bytes();
    let mut start = 0usize;
    while let Some(idx) = cmd[start..].find(token) {
        let pos = start + idx;
        let end = pos + token.len();
        let lead_ok = pos == 0 || matches!(bytes[pos - 1], b' ' | b'\t');
        let trail_ok = end == cmd.len() || matches!(bytes[end], b' ' | b'\t');
        if lead_ok && trail_ok {
            return true;
        }
        start = pos + 1;
    }
    false
}

/// Reads the ephemeral localhost CDP port written by Electron into `<userDataDir>/DevToolsActivePort`.
pub fn read_dev_tools_port(user_data_dir: &Path) -> u16 {
    if user_data_dir.as_os_str().is_empty() {
        return 0;
    }
    let Ok(raw) = fs::read_to_string(user_data_dir.join("DevToolsActivePort")) else {
        return 0;
    };
    let Some(first_line) = raw.trim().lines().next() else {
        return 0;
    };
    first_line.trim().parse::<u16>().unwrap_or(0)
}

fn existing_dirs(candidates: &[PathBuf]) -> Vec<String> {
    let mut out = Vec::new();
    let mut seen = HashSet::new();
    for d in candidates {
        if d.as_os_str().is_empty() {
            continue;
        }
        let s = d.to_string_lossy().into_owned();
        if seen.contains(&s) {
            continue;
        }
        if d.is_dir() {
            seen.insert(s.clone());
            out.push(s);
        }
    }
    out
}

fn path_exists(p: &Path) -> bool {
    !p.as_os_str().is_empty() && fs::metadata(p).is_ok()
}
