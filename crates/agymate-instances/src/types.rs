use serde::{Deserialize, Serialize};

pub const KIND_MAIN: &str = "main";
pub const KIND_IDE: &str = "ide";
pub const KIND_PROFILE: &str = "profile";
pub const KIND_CUSTOM: &str = "custom";

pub const SYMLINK_POLICY_FULL: &str = "full";
pub const SYMLINK_POLICY_MINIMAL: &str = "minimal";
pub const SYMLINK_POLICY_NONE: &str = "none";

pub const ERR_READ_ONLY_LIFECYCLE: &str =
    "默认客户端 (main) 与 IDE 客户端受保护，禁止执行启停、修复或删除操作";

/// Describes an active Antigravity language_server daemon hub (`daemon/hub_*.json`).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct HubInfo {
    pub pid: u32,
    pub http_port: u16,
    #[serde(default)]
    pub https_port: u16,
    #[serde(default)]
    pub ls_version: String,
    #[serde(default, skip_serializing, alias = "csrf_token")]
    pub csrf_token: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub file_path: String,
}

/// Extracted Google OAuth metadata inside an isolated profile or host `.gemini` root.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct AccountInfo {
    #[serde(default)]
    pub email: String,
    #[serde(default)]
    pub token_exp: String,
    #[serde(default)]
    pub has_token: bool,
    #[serde(default)]
    pub has_refresh_token: bool,
}

/// One discovered Antigravity desktop / IDE / isolated profile / custom slot.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct Instance {
    pub id: String,
    /// `"main" | "ide" | "profile" | "custom"`
    pub kind: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    pub running: bool,
    #[serde(default, skip_serializing_if = "is_zero_u32")]
    pub pid: u32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub email: String,
    /// `"ok" | "expired" | "missing" | "keychain_managed" | "no_refresh_token"`
    #[serde(default)]
    pub auth_state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub profile_dir: String,
    #[serde(default)]
    pub home_dir: String,
    #[serde(default)]
    pub data_dir: String,
    #[serde(default)]
    pub gemini_dirs: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub: Option<HubInfo>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub symlink_policy: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub version_stale: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub runtime_stale: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_app_version: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub host_keychain_linked: bool,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub env_drift_count: usize,
    #[serde(default, skip_serializing_if = "is_false")]
    pub shell_bridge_missing: bool,

    // Extended diagnostic & runtime fields matching legacy AgyMate schema
    #[serde(default)]
    pub read_only_lifecycle: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub primary_gemini_dir: String,
    #[serde(default, skip_serializing_if = "is_zero_u16")]
    pub cdp_port: u16,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub access_token_exp: String,
    #[serde(default)]
    pub has_refresh_token: bool,
    #[serde(default)]
    pub broken_symlinks: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub broken_symlink_names: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sandbox_account: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account_mismatch: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub missing_dev_symlinks: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub shadowed_dev_dirs: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub runtime_version: String,
}

impl Instance {
    pub fn is_protected(&self) -> bool {
        self.kind == KIND_MAIN || self.kind == KIND_IDE || self.read_only_lifecycle
    }
}

/// Mirrors `~/.antigravity-profiles/<name>/profile.json` on disk (snake_case for Go compatibility).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
pub struct ProfileMeta {
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub description: String,
    #[serde(default, alias = "symlinkPolicy")]
    pub symlink_policy: String,
    #[serde(default, skip_serializing_if = "String::is_empty", alias = "inheritedFrom")]
    pub inherited_from: String,
    #[serde(default, alias = "createdAt")]
    pub created_at: String,
    #[serde(default)]
    pub version: u32,
    #[serde(default, skip_serializing_if = "String::is_empty", alias = "lastAppVersion")]
    pub last_app_version: String,
}

/// Configures creation of a new isolated Antigravity profile.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct CreateProfileOpts {
    pub name: String,
    #[serde(default)]
    pub description: String,
    #[serde(default, alias = "symlinkPolicy")]
    pub links_policy: String,
    #[serde(default)]
    pub inherit_from: String,
    #[serde(default)]
    pub inherit_mcp: bool,
    #[serde(default)]
    pub launch: bool,
    #[serde(default)]
    pub workspace_path: String,
}

/// Configures sandbox profile healing and link synchronization.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct HealOpts {
    #[serde(default)]
    pub force: bool,
    #[serde(default)]
    pub upgrade_policy: String,
    #[serde(default)]
    pub migrate_shadowed: bool,
    #[serde(default)]
    pub skip_gemini_sync: bool,
}

/// Summarizes repairs performed on an isolated profile.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct HealReport {
    pub profile: String,
    pub skipped_running: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub locks_cleaned: Vec<String>,
    pub version_changed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub old_version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub new_version: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub caches_purged: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub symlinks_repaired: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub symlinks_removed: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub symlinks_migrated: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub shell_bridge_updated: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub backup_dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub policy_before: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub policy_after: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub policy_upgraded: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub gemini_synced: Vec<String>,
    pub updater_suppressed: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub app_version: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub needs_restart: bool,
}

/// Configures a profile convergence pass across isolated profiles.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SyncOpts {
    #[serde(default)]
    pub profiles: Vec<String>,
    #[serde(default)]
    pub restart_running: bool,
}

/// Describes one isolated profile's convergence to the installed client.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ProfileSyncResult {
    pub profile: String,
    /// `"synced" | "up-to-date" | "running" | "restarted" | "error"`
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub old_version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub new_version: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub caches_purged: Vec<String>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub needs_restart: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

/// Aggregates one convergence pass across isolated profiles.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SyncReport {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub installed_version: String,
    pub checked: usize,
    pub synced: usize,
    pub up_to_date: usize,
    pub restarted: usize,
    pub results: Vec<ProfileSyncResult>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub errors: Vec<String>,
}

/// Result of resuming a list of stopped isolated profiles.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ResumeReport {
    #[serde(default)]
    pub started: Vec<String>,
    #[serde(default)]
    pub skipped: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub errors: Vec<String>,
}

/// Options for launching an instance (main, ide, or isolated profile).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct LaunchOpts {
    #[serde(default)]
    pub workspace: String,
    #[serde(default)]
    pub force_heal: bool,
    #[serde(default)]
    pub enable_cdp: bool,
    #[serde(default)]
    pub restart_with_cdp: bool,
}

/// Result of launching an instance.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct LaunchResult {
    pub instance_id: String,
    #[serde(default)]
    pub pid: u32,
    #[serde(default)]
    pub already_running: bool,
    #[serde(default)]
    pub already_cdp: bool,
    #[serde(default)]
    pub restarted: bool,
}

/// Internal process table entry.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ProcEntry {
    pub pid: u32,
    pub ppid: u32,
    pub command: String,
}

fn is_false(b: &bool) -> bool {
    !*b
}

fn is_zero_u16(n: &u16) -> bool {
    *n == 0
}

fn is_zero_u32(n: &u32) -> bool {
    *n == 0
}

fn is_zero_usize(n: &usize) -> bool {
    *n == 0
}
