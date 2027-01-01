use crate::shell_bridge::shell_bridge_items_for_host;
use crate::types::{SYMLINK_POLICY_FULL, SYMLINK_POLICY_MINIMAL, SYMLINK_POLICY_NONE};
use agymate_core::paths::host_home_dir;
use anyhow::{Result, bail};
use chrono::Local;
use std::collections::HashSet;
use std::fs;
use std::path::{Path, PathBuf};

pub const LINK_ITEMS_MINIMAL: &[&str] = &[
    ".zshrc",
    ".zprofile",
    ".gitconfig",
    ".gitignore_global",
    "Desktop",
    "Documents",
    "Downloads",
    "Projects",
    "Developer",
];

pub const LINK_ITEMS_FULL: &[&str] = &[
    // Shell & Git (.zshenv/.bashrc/.bash_profile/.profile are managed as HOME-restoring bridges on Unix)
    ".zshrc",
    ".zprofile",
    ".gitconfig",
    ".gitignore_global",
    // Common user folders & code workspaces
    "Desktop",
    "Documents",
    "Downloads",
    "Projects",
    "Developer",
    "Code",
    "Workspace",
    "Workspaces",
    // Core credentials, XDG & tooling dirs
    ".ssh",
    ".gnupg",
    ".netrc",
    ".config",
    ".local",
    ".cache",
    // Node / JS / Bun / Package managers
    ".npmrc",
    ".yarnrc",
    ".npm",
    ".npm-global",
    ".yarn",
    ".bun",
    ".nvm",
    ".fnm",
    ".pnpm-store",
    // Languages & SDKs (Go / Rust / Python / Ruby / Java / Android / .NET)
    "go",
    ".cargo",
    ".rustup",
    ".pyenv",
    ".uv",
    ".pip",
    ".rye",
    ".rbenv",
    ".bundle",
    ".gradle",
    ".m2",
    ".android",
    ".dotnet",
    ".nuget",
    ".sdkman",
    ".asdf",
    ".mise",
    // Cloud / Containers / Local VMs
    ".docker",
    ".kube",
    ".aws",
    ".orbstack",
    ".lima",
    ".colima",
    // Local AI & CLI companion tools (linked only when present on host)
    ".agents",
    ".pi",
    ".cua-driver",
    ".ego-browser",
    ".claude",
    ".claude.json",
    ".codex",
    ".copilot",
    ".dsh",
    ".grok",
    ".lark-cli",
    ".opencli",
    ".minimax",
    ".mavis",
    ".factory",
];

/// Safe macOS Library SDK subdirectories (never Library root, Keychains,
/// Application Support, Caches, Logs, or Preferences).
pub const LINK_DARWIN_LIBRARY_SUBDIRS: &[&str] = &[
    "Library/Android",
    "Library/Python",
    "Library/Java",
    "Library/pnpm",
];

pub const GEMINI_SHARED_CONFIG_FILES: &[&str] = &["GEMINI.md", "AGENTS.md"];

pub const MAX_BROKEN_SYMLINK_NAMES: usize = 5;

pub fn is_valid_symlink_policy(policy: &str) -> bool {
    matches!(
        policy,
        SYMLINK_POLICY_FULL | SYMLINK_POLICY_MINIMAL | SYMLINK_POLICY_NONE
    )
}

/// Enforces hard isolation boundaries: `.gemini` root, `.antigravity-profiles`, `data`,
/// `Library` root, `Library/Keychains`, and stateful macOS Library app directories must
/// never be symlinked to the host.
pub fn is_forbidden_sync_item(rel: &str) -> bool {
    let trimmed = rel.trim().replace('\\', "/");
    let norm = clean_rel_slash(&trimmed);
    if norm.is_empty()
        || norm == "."
        || norm == ".."
        || norm.starts_with('/')
        || norm.starts_with("../")
    {
        return true;
    }
    let low = norm.to_ascii_lowercase();
    if matches!(
        low.as_str(),
        ".gemini" | ".antigravity-profiles" | "data" | "library"
    ) {
        return true;
    }
    const FORBIDDEN_PREFIXES: &[&str] = &[
        ".gemini/",
        ".antigravity-profiles/",
        "data/",
        "library/keychains",
        "library/application support",
        "library/caches",
        "library/logs",
        "library/preferences",
        "library/cookies",
        "library/httpstorages",
        "library/containers",
        "library/group containers",
    ];
    for prefix in FORBIDDEN_PREFIXES {
        let bare = prefix.trim_end_matches('/');
        if low == *prefix || low == bare || low.starts_with(&format!("{bare}/")) {
            return true;
        }
    }
    false
}

fn clean_rel_slash(s: &str) -> String {
    if s.is_empty() {
        return String::new();
    }
    if s.starts_with('/') {
        return s.to_string();
    }
    let mut parts: Vec<&str> = Vec::new();
    for seg in s.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                if let Some(&last) = parts.last()
                    && last != ".."
                {
                    parts.pop();
                } else {
                    parts.push("..");
                }
            }
            other => parts.push(other),
        }
    }
    if parts.is_empty() {
        ".".to_string()
    } else {
        parts.join("/")
    }
}

pub fn link_items_for_policy(policy: &str, os: &str) -> Vec<&'static str> {
    match policy {
        SYMLINK_POLICY_NONE => Vec::new(),
        SYMLINK_POLICY_MINIMAL => LINK_ITEMS_MINIMAL.to_vec(),
        _ => {
            let mut out = Vec::with_capacity(
                LINK_ITEMS_FULL.len()
                    + if os == "macos" || os == "darwin" {
                        LINK_DARWIN_LIBRARY_SUBDIRS.len()
                    } else {
                        0
                    },
            );
            out.extend_from_slice(LINK_ITEMS_FULL);
            if os == "macos" || os == "darwin" {
                out.extend_from_slice(LINK_DARWIN_LIBRARY_SUBDIRS);
            }
            out
        }
    }
}

/// Reports whether a symlink name or target points to a macOS TCC-protected user folder
/// (`Desktop`, `Documents`, `Downloads`, `Movies`, `Music`, `Pictures`, `Library`).
/// Calling `fs::metadata` on such a symlink follows it and triggers a macOS permission
/// prompt on every background poll, so discovery and healing must never stat it.
pub fn is_tcc_protected_symlink(name: &str, target: &Path) -> bool {
    is_tcc_protected_symlink_for_os(name, target, std::env::consts::OS, &host_home_dir())
}

pub fn is_tcc_protected_symlink_for_os(name: &str, target: &Path, os: &str, host_home: &Path) -> bool {
    if os != "macos" && os != "darwin" {
        return false;
    }
    if matches!(
        name.trim().to_ascii_lowercase().as_str(),
        "desktop" | "documents" | "downloads" | "movies" | "music" | "pictures" | "library"
    ) {
        return true;
    }
    if target.as_os_str().is_empty() || host_home.as_os_str().is_empty() {
        return false;
    }
    for folder in [
        "Desktop",
        "Documents",
        "Downloads",
        "Movies",
        "Music",
        "Pictures",
    ] {
        let protected = host_home.join(folder);
        if target == protected || target.starts_with(&protected) {
            return true;
        }
    }
    false
}

/// Reports whether the sandbox home still symlinks the host `Library/Keychains` directory.
pub fn host_keychain_linked(profile_home: &Path) -> bool {
    host_keychain_linked_for_os(profile_home, std::env::consts::OS)
}

pub fn host_keychain_linked_for_os(profile_home: &Path, os: &str) -> bool {
    if os != "macos" && os != "darwin" {
        return false;
    }
    let link = profile_home.join("Library").join("Keychains");
    fs::symlink_metadata(&link)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
}

pub struct BackupSession {
    profile_dir: PathBuf,
    timestamp: String,
    pub root: Option<PathBuf>,
}

impl BackupSession {
    pub fn new(profile_dir: &Path) -> Option<Self> {
        if profile_dir.as_os_str().is_empty() {
            return None;
        }
        Some(Self {
            profile_dir: profile_dir.to_path_buf(),
            timestamp: Local::now().format("%Y%m%d-%H%M%S").to_string(),
            root: None,
        })
    }

    pub fn ensure_root(&mut self) -> Result<PathBuf> {
        if let Some(ref r) = self.root {
            return Ok(r.clone());
        }
        let base = self
            .profile_dir
            .join("migrated-backup")
            .join(&self.timestamp);
        let mut cand = base.clone();
        let mut idx = 2usize;
        while path_exists_or_symlink(&cand) {
            cand = self
                .profile_dir
                .join("migrated-backup")
                .join(format!("{}-{idx}", self.timestamp));
            idx += 1;
        }
        fs::create_dir_all(&cand)?;
        set_dir_mode_700(&cand);
        self.root = Some(cand.clone());
        Ok(cand)
    }
}

pub fn path_exists_or_symlink(p: &Path) -> bool {
    fs::symlink_metadata(p).is_ok()
}

pub fn move_to_backup(
    dst: &Path,
    rel_path: &str,
    backup: &mut BackupSession,
) -> Result<PathBuf> {
    let root = backup.ensure_root()?;
    let backup_dst = root.join(rel_path);
    if let Some(parent) = backup_dst.parent() {
        fs::create_dir_all(parent)?;
        set_dir_mode_700(parent);
    }
    if fs::rename(dst, &backup_dst).is_ok() {
        return Ok(backup_dst);
    }
    copy_path_preserve_links(dst, &backup_dst)?;
    if let Ok(meta) = fs::symlink_metadata(dst) {
        if meta.is_dir() && !meta.file_type().is_symlink() {
            fs::remove_dir_all(dst)?;
        } else {
            fs::remove_file(dst)?;
        }
    }
    Ok(backup_dst)
}

pub fn copy_path_preserve_links(src: &Path, dst: &Path) -> Result<()> {
    let meta = fs::symlink_metadata(src)?;
    if meta.file_type().is_symlink() {
        let target = fs::read_link(src)?;
        if !create_link(&target, dst) {
            bail!("failed to preserve symlink {} -> {}", dst.display(), target.display());
        }
        return Ok(());
    }
    if meta.is_dir() {
        fs::create_dir_all(dst)?;
        #[cfg(unix)]
        {
            let _ = fs::set_permissions(dst, meta.permissions());
        }
        for ent in fs::read_dir(src)? {
            let ent = ent?;
            copy_path_preserve_links(&ent.path(), &dst.join(ent.file_name()))?;
        }
        return Ok(());
    }
    fs::copy(src, dst)?;
    #[cfg(unix)]
    {
        let _ = fs::set_permissions(dst, meta.permissions());
    }
    Ok(())
}

#[derive(Debug, Default)]
pub struct SymlinkHealResult {
    pub repaired: Vec<String>,
    pub removed: Vec<String>,
    pub migrated: Vec<String>,
}

pub fn heal_home_symlinks(
    real_home: &Path,
    profile_home: &Path,
    policy: &str,
) -> SymlinkHealResult {
    heal_home_symlinks_with_options(
        real_home,
        profile_home,
        policy,
        std::env::consts::OS,
        false,
        None,
    )
}

pub fn heal_home_symlinks_with_options(
    real_home: &Path,
    profile_home: &Path,
    policy: &str,
    os: &str,
    migrate_shadowed: bool,
    mut backup: Option<&mut BackupSession>,
) -> SymlinkHealResult {
    let mut res = SymlinkHealResult::default();
    if real_home.as_os_str().is_empty() || !profile_home.is_dir() {
        return res;
    }

    let mut desired_bridge: HashSet<&'static str> = HashSet::new();
    if policy != SYMLINK_POLICY_NONE {
        for b in shell_bridge_items_for_host(real_home, os) {
            desired_bridge.insert(b);
        }
    }

    // 1. Repair or remove broken symlinks in profile_home root.
    if let Ok(entries) = fs::read_dir(profile_home) {
        for ent in entries.flatten() {
            let name_os = ent.file_name();
            let Some(name) = name_os.to_str() else {
                continue;
            };
            if is_forbidden_sync_item(name) || desired_bridge.contains(name) {
                continue;
            }
            let dst = profile_home.join(name);
            let Ok(linfo) = fs::symlink_metadata(&dst) else {
                continue;
            };
            if !linfo.file_type().is_symlink() {
                continue;
            }
            if let Ok(target) = fs::read_link(&dst)
                && is_tcc_protected_symlink_for_os(name, &target, os, real_home)
            {
                continue;
            }
            if fs::metadata(&dst).is_ok() {
                continue;
            }
            // Broken symlink: remove and recreate if host has the item.
            let _ = fs::remove_file(&dst);
            let src = real_home.join(name);
            if is_tcc_protected_symlink_for_os(name, &src, os, real_home) {
                if create_link(&src, &dst) {
                    res.repaired.push(name.to_string());
                    continue;
                }
            } else if fs::metadata(&src).is_ok() && create_link(&src, &dst) {
                res.repaired.push(name.to_string());
                continue;
            }
            res.removed.push(name.to_string());
        }
    }

    // 2. Repair broken symlinks inside profile_home/Library on macOS (never Keychains or TCC).
    if os == "macos" || os == "darwin" {
        let prof_lib = profile_home.join("Library");
        if let Ok(lib_info) = fs::symlink_metadata(&prof_lib)
            && lib_info.is_dir()
            && !lib_info.file_type().is_symlink()
            && let Ok(lib_entries) = fs::read_dir(&prof_lib)
        {
            for ent in lib_entries.flatten() {
                let name_os = ent.file_name();
                let Some(name) = name_os.to_str() else {
                    continue;
                };
                let rel = format!("Library/{name}");
                if is_forbidden_sync_item(&rel) {
                    continue;
                }
                let dst = prof_lib.join(name);
                let Ok(fi) = fs::symlink_metadata(&dst) else {
                    continue;
                };
                if !fi.file_type().is_symlink() {
                    continue;
                }
                if let Ok(target) = fs::read_link(&dst)
                    && is_tcc_protected_symlink_for_os(&rel, &target, os, real_home)
                {
                    continue;
                }
                if fs::metadata(&dst).is_ok() {
                    continue;
                }
                let _ = fs::remove_file(&dst);
                let src = real_home.join("Library").join(name);
                if fs::metadata(&src).is_ok() && create_link(&src, &dst) {
                    res.repaired.push(rel);
                    continue;
                }
                res.removed.push(rel);
            }
        }
    }

    // 3. Ensure configured policy items exist (and optionally migrate shadowed real dirs/files).
    for item in link_items_for_policy(policy, os) {
        if is_forbidden_sync_item(item) {
            continue;
        }
        let (rep_item, mig_item) = sync_one_link_item(
            real_home,
            profile_home,
            item,
            os,
            migrate_shadowed,
            backup.as_deref_mut(),
        );
        if rep_item {
            res.repaired.push(item.to_string());
        }
        if mig_item {
            res.migrated.push(item.to_string());
        }
    }

    // 4. Hard isolation guard: actively remove Library/Keychains on macOS if present
    // (symlink or directory inside sandbox) so Antigravity >= 2.36 never leaks the host keychain.
    if os == "macos" || os == "darwin" {
        let prof_kc = profile_home.join("Library").join("Keychains");
        if let Ok(linfo) = fs::symlink_metadata(&prof_kc) {
            let deleted = if linfo.file_type().is_symlink() || !linfo.is_dir() {
                fs::remove_file(&prof_kc).is_ok()
            } else {
                fs::remove_dir_all(&prof_kc).is_ok()
            };
            if deleted {
                res.removed.push("Library/Keychains".to_string());
            }
        }
    }

    res
}

fn sync_one_link_item(
    real_home: &Path,
    profile_home: &Path,
    item: &str,
    os: &str,
    migrate_shadowed: bool,
    backup: Option<&mut BackupSession>,
) -> (bool, bool) {
    if is_forbidden_sync_item(item) {
        return (false, false);
    }
    let src = real_home.join(item);
    let dst = profile_home.join(item);
    if src == dst {
        return (false, false);
    }

    // Never stat TCC-protected folders on macOS (Desktop, Documents, Downloads, etc.).
    if is_tcc_protected_symlink_for_os(item, &src, os, real_home) {
        if fs::symlink_metadata(&dst).is_err() && create_link(&src, &dst) {
            return (true, false);
        }
        return (false, false);
    }

    let Ok(src_info) = fs::metadata(&src) else {
        return (false, false);
    };

    match fs::symlink_metadata(&dst) {
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            if let Some(parent) = dst.parent() {
                if fs::create_dir_all(parent).is_err() {
                    return (false, false);
                }
                set_dir_mode_700(parent);
            }
            if create_link(&src, &dst) {
                return (true, false);
            }
            (false, false)
        }
        Err(_) => (false, false),
        Ok(linfo) => {
            if linfo.file_type().is_symlink() {
                if let Ok(dst_info) = fs::metadata(&dst)
                    && is_same_file(&dst_info, &src_info, &dst, &src)
                {
                    return (false, false);
                }
                let _ = fs::remove_file(&dst);
                if create_link(&src, &dst) {
                    return (true, false);
                }
                return (false, false);
            }

            // Existing real dir or file shadowing the host symlink.
            if !migrate_shadowed {
                return (false, false);
            }

            if linfo.is_dir()
                && let Ok(mut rd) = fs::read_dir(&dst)
                && rd.next().is_none()
            {
                if fs::remove_dir(&dst).is_ok() {
                    if create_link(&src, &dst) {
                        return (false, true);
                    }
                    let _ = fs::create_dir_all(&dst);
                }
                return (false, false);
            }

            let Some(backup_sess) = backup else {
                return (false, false);
            };
            let Ok(backup_dst) = move_to_backup(&dst, item, backup_sess) else {
                return (false, false);
            };
            if create_link(&src, &dst) {
                return (false, true);
            }
            // Roll back atomically if symlink creation failed.
            let _ = fs::rename(&backup_dst, &dst);
            (false, false)
        }
    }
}

/// Synchronizes shared prompt/skill assets under `.gemini/config/` (`GEMINI.md`, `AGENTS.md`, `skills`)
/// while keeping `.gemini` root and per-profile files isolated.
pub fn sync_shared_gemini_config(
    real_home: &Path,
    profile_home: &Path,
    migrate_shadowed: bool,
    mut backup: Option<&mut BackupSession>,
) -> Vec<String> {
    let mut synced = Vec::new();
    if real_home.as_os_str().is_empty() || !profile_home.is_dir() {
        return synced;
    }
    let src_cfg_dir = real_home.join(".gemini").join("config");
    if !src_cfg_dir.is_dir() {
        return synced;
    }
    // Never write through a symlinked .gemini root.
    let prof_gemini = profile_home.join(".gemini");
    if let Ok(gi) = fs::symlink_metadata(&prof_gemini)
        && gi.file_type().is_symlink()
    {
        return synced;
    }
    let tgt_cfg_dir = prof_gemini.join("config");
    if fs::create_dir_all(&tgt_cfg_dir).is_err() {
        return synced;
    }
    set_dir_mode_700(&tgt_cfg_dir);

    // 1. Shared instruction files: GEMINI.md, AGENTS.md
    for fn_name in GEMINI_SHARED_CONFIG_FILES {
        let src = src_cfg_dir.join(fn_name);
        let Ok(src_info) = fs::metadata(&src) else {
            continue;
        };
        let dst = tgt_cfg_dir.join(fn_name);
        let rel_label = format!(".gemini/config/{fn_name}");
        match fs::symlink_metadata(&dst) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                if create_link(&src, &dst) {
                    synced.push(rel_label);
                }
            }
            Err(_) => {}
            Ok(linfo) if linfo.file_type().is_symlink() => {
                if let Ok(dst_info) = fs::metadata(&dst)
                    && is_same_file(&dst_info, &src_info, &dst, &src)
                {
                    continue;
                }
                let _ = fs::remove_file(&dst);
                if create_link(&src, &dst) {
                    synced.push(rel_label);
                }
            }
            Ok(_) => {
                if migrate_shadowed
                    && let Some(bs) = backup.as_deref_mut()
                    && let Ok(backup_dst) = move_to_backup(&dst, &rel_label, bs)
                {
                    if create_link(&src, &dst) {
                        synced.push(rel_label);
                    } else {
                        let _ = fs::rename(&backup_dst, &dst);
                    }
                }
            }
        }
    }

    // 2. Shared skills directory
    let src_skills = src_cfg_dir.join("skills");
    if let Ok(src_skills_info) = fs::metadata(&src_skills)
        && src_skills_info.is_dir()
    {
        let dst_skills = tgt_cfg_dir.join("skills");
        match fs::symlink_metadata(&dst_skills) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                if create_link(&src_skills, &dst_skills) {
                    synced.push(".gemini/config/skills".to_string());
                }
            }
            Ok(linfo) if linfo.file_type().is_symlink() => {
                let same = fs::metadata(&dst_skills)
                    .map(|di| is_same_file(&di, &src_skills_info, &dst_skills, &src_skills))
                    .unwrap_or(false);
                if !same {
                    let _ = fs::remove_file(&dst_skills);
                    if create_link(&src_skills, &dst_skills) {
                        synced.push(".gemini/config/skills".to_string());
                    }
                }
            }
            Ok(linfo) if linfo.is_dir() => {
                if let Ok(entries) = fs::read_dir(&src_skills) {
                    for ent in entries.flatten() {
                        let name_os = ent.file_name();
                        let Some(name) = name_os.to_str() else {
                            continue;
                        };
                        if name == ".DS_Store" {
                            continue;
                        }
                        let sub_src = src_skills.join(name);
                        if fs::metadata(&sub_src).is_err() {
                            continue;
                        }
                        let sub_dst = dst_skills.join(name);
                        let sub_label = format!(".gemini/config/skills/{name}");
                        match fs::symlink_metadata(&sub_dst) {
                            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                                if create_link(&sub_src, &sub_dst) {
                                    synced.push(sub_label);
                                }
                            }
                            Ok(sub_info)
                                if sub_info.file_type().is_symlink()
                                    && fs::metadata(&sub_dst).is_err() =>
                            {
                                let _ = fs::remove_file(&sub_dst);
                                if create_link(&sub_src, &sub_dst) {
                                    synced.push(sub_label);
                                }
                            }
                            _ => {}
                        }
                    }
                }
            }
            _ => {}
        }
    }

    synced
}

/// Compares host-existing full-policy dev/toolchain items against a profile's home directory
/// without touching TCC-protected folders or forbidden roots.
pub fn inspect_profile_dev_sync(
    real_home: &Path,
    profile_home: &Path,
    policy: &str,
    os: &str,
) -> (Vec<String>, Vec<String>) {
    if policy == SYMLINK_POLICY_NONE
        || real_home.as_os_str().is_empty()
        || !profile_home.is_dir()
    {
        return (Vec::new(), Vec::new());
    }
    let mut missing = Vec::new();
    let mut shadowed = Vec::new();
    for item in link_items_for_policy(SYMLINK_POLICY_FULL, os) {
        if is_forbidden_sync_item(item) {
            continue;
        }
        let src = real_home.join(item);
        if is_tcc_protected_symlink_for_os(item, &src, os, real_home) {
            continue;
        }
        let Ok(src_info) = fs::metadata(&src) else {
            continue;
        };
        let dst = profile_home.join(item);
        match fs::symlink_metadata(&dst) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                missing.push(item.to_string());
            }
            Err(_) => {}
            Ok(linfo) if !linfo.file_type().is_symlink() => {
                shadowed.push(item.to_string());
            }
            Ok(_) => {
                let same = fs::metadata(&dst)
                    .map(|di| is_same_file(&di, &src_info, &dst, &src))
                    .unwrap_or(false);
                if !same {
                    missing.push(item.to_string());
                }
            }
        }
    }
    missing.sort();
    shadowed.sort();
    (missing, shadowed)
}

pub fn inspect_broken_symlinks(dir: &Path) -> (usize, Vec<String>) {
    inspect_broken_symlinks_for_os(dir, std::env::consts::OS, &host_home_dir())
}

pub fn inspect_broken_symlinks_for_os(dir: &Path, os: &str, host_home: &Path) -> (usize, Vec<String>) {
    let Ok(entries) = fs::read_dir(dir) else {
        return (0, Vec::new());
    };
    let mut names = Vec::new();
    for ent in entries.flatten() {
        let name_os = ent.file_name();
        let Some(name) = name_os.to_str() else {
            continue;
        };
        let full = dir.join(name);
        let Ok(linfo) = fs::symlink_metadata(&full) else {
            continue;
        };
        if !linfo.file_type().is_symlink() {
            continue;
        }
        match fs::read_link(&full) {
            Ok(target) if !target.as_os_str().is_empty() => {
                if is_tcc_protected_symlink_for_os(name, &target, os, host_home) {
                    continue;
                }
                if fs::metadata(&full).is_err() {
                    names.push(name.to_string());
                }
            }
            _ => {
                names.push(name.to_string());
            }
        }
    }

    if os == "macos" || os == "darwin" {
        let lib_dir = dir.join("Library");
        if let Ok(lib_info) = fs::symlink_metadata(&lib_dir)
            && lib_info.is_dir()
            && !lib_info.file_type().is_symlink()
            && let Ok(lib_entries) = fs::read_dir(&lib_dir)
        {
            for ent in lib_entries.flatten() {
                let name_os = ent.file_name();
                let Some(name) = name_os.to_str() else {
                    continue;
                };
                if name.eq_ignore_ascii_case("Keychains") {
                    continue;
                }
                let full = lib_dir.join(name);
                let Ok(fi) = fs::symlink_metadata(&full) else {
                    continue;
                };
                if !fi.file_type().is_symlink() {
                    continue;
                }
                let rel = format!("Library/{name}");
                match fs::read_link(&full) {
                    Ok(target) if !target.as_os_str().is_empty() => {
                        if is_tcc_protected_symlink_for_os(&rel, &target, os, host_home) {
                            continue;
                        }
                        if fs::metadata(&full).is_err() {
                            names.push(rel);
                        }
                    }
                    _ => names.push(rel),
                }
            }
        }
    }

    let total = names.len();
    if total == 0 {
        return (0, Vec::new());
    }
    names.sort();
    names.truncate(MAX_BROKEN_SYMLINK_NAMES);
    (total, names)
}

pub fn create_link(src: &Path, dst: &Path) -> bool {
    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(src, dst).is_ok()
    }
    #[cfg(windows)]
    {
        let is_dir = fs::metadata(src).map(|m| m.is_dir()).unwrap_or(false);
        let ok = if is_dir {
            std::os::windows::fs::symlink_dir(src, dst).is_ok()
        } else {
            std::os::windows::fs::symlink_file(src, dst).is_ok()
        };
        if ok {
            return true;
        }
        if is_dir {
            return std::process::Command::new("powershell")
                .args([
                    "-NoProfile",
                    "-NonInteractive",
                    "-Command",
                    "New-Item -ItemType Junction -Path $env:AGYMATE_LINK_DST -Target $env:AGYMATE_LINK_SRC -Force | Out-Null",
                ])
                .env("AGYMATE_LINK_SRC", src)
                .env("AGYMATE_LINK_DST", dst)
                .status()
                .map(|s| s.success())
                .unwrap_or(false);
        }
        false
    }
}

pub(crate) fn is_same_file(a_meta: &fs::Metadata, b_meta: &fs::Metadata, a: &Path, b: &Path) -> bool {
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        let _ = (a, b);
        a_meta.dev() == b_meta.dev() && a_meta.ino() == b_meta.ino()
    }
    #[cfg(not(unix))]
    {
        let _ = (a_meta, b_meta);
        match (fs::canonicalize(a), fs::canonicalize(b)) {
            (Ok(ca), Ok(cb)) => ca == cb,
            _ => a == b,
        }
    }
}

pub(crate) fn set_dir_mode_700(path: &Path) {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(path, fs::Permissions::from_mode(0o700));
    }
    #[cfg(not(unix))]
    let _ = path;
}
