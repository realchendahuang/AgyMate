use crate::listen::validate_loopback_addr;
use crate::paths::{config_path, expand_tilde, host_home_dir, write_bytes_atomic};
use anyhow::{Context, Result, bail};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

pub const DEFAULT_LISTEN_ADDR: &str = "127.0.0.1:3778";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct Config {
    #[serde(default = "default_listen_addr")]
    pub listen_addr: String,
    #[serde(default = "default_language")]
    pub language: String,
    #[serde(default = "default_poll_interval_sec")]
    pub poll_interval_sec: u64,
    #[serde(default = "default_context_warn_pct")]
    pub context_warn_pct: u32,
    #[serde(default = "default_quota_warn_pct")]
    pub quota_warn_pct: u32,
    #[serde(default)]
    pub cdp: CdpConfig,
    #[serde(default)]
    pub telegram: TelegramConfig,
    #[serde(default)]
    pub webhook: WebhookConfig,
    #[serde(default)]
    pub pricing: PricingConfig,
    #[serde(default, alias = "box")]
    pub paths: PathsConfig,
    #[serde(default)]
    pub colab: ColabConfig,
    #[serde(default)]
    pub dock: DockConfig,
    #[serde(default)]
    pub desktop: DesktopConfig,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub workspace_bindings: BTreeMap<String, String>,
}

fn default_listen_addr() -> String {
    DEFAULT_LISTEN_ADDR.to_string()
}
fn default_language() -> String {
    "auto".to_string()
}
fn default_poll_interval_sec() -> u64 {
    15
}
fn default_context_warn_pct() -> u32 {
    80
}
fn default_quota_warn_pct() -> u32 {
    20
}
fn default_true() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CdpConfig {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default = "default_true")]
    pub window_hud: bool,
    #[serde(default = "default_hud_position")]
    pub hud_position: String,
    #[serde(default)]
    pub hud_instances: Vec<String>,
}

fn default_hud_position() -> String {
    "top-right".to_string()
}

impl Default for CdpConfig {
    fn default() -> Self {
        Self {
            enabled: true,
            window_hud: true,
            hud_position: default_hud_position(),
            hud_instances: Vec::new(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct TelegramConfig {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub bot_token: String,
    #[serde(default)]
    pub chat_id: String,
    #[serde(default = "default_true")]
    pub notify_on_stop: bool,
    #[serde(default = "default_true")]
    pub notify_on_error: bool,
    #[serde(default = "default_notify_min_duration")]
    pub notify_min_duration_sec: u64,
    #[serde(default = "default_notify_stuck")]
    pub notify_on_stuck_sec: u64,
    #[serde(default = "default_true")]
    pub notify_low_quota: bool,
    #[serde(default = "default_true")]
    pub notify_quota_refill: bool,
}

fn default_notify_min_duration() -> u64 {
    60
}
fn default_notify_stuck() -> u64 {
    45
}

impl Default for TelegramConfig {
    fn default() -> Self {
        Self {
            enabled: false,
            bot_token: String::new(),
            chat_id: String::new(),
            notify_on_stop: true,
            notify_on_error: true,
            notify_min_duration_sec: 60,
            notify_on_stuck_sec: 45,
            notify_low_quota: true,
            notify_quota_refill: true,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WebhookConfig {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub url: String,
    #[serde(default = "default_webhook_format")]
    pub format: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub secret: String,
}

fn default_webhook_format() -> String {
    "auto".to_string()
}

impl Default for WebhookConfig {
    fn default() -> Self {
        Self {
            enabled: false,
            url: String::new(),
            format: default_webhook_format(),
            secret: String::new(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PricingConfig {
    #[serde(default = "default_pricing_mode")]
    pub mode: String,
    #[serde(default = "default_usd_to_cny")]
    pub usd_to_cny: f64,
    #[serde(default = "default_currency")]
    pub currency: String,
    #[serde(default)]
    pub ultra_monthly_usd: f64,
}

fn default_pricing_mode() -> String {
    "std".to_string()
}
fn default_usd_to_cny() -> f64 {
    7.20
}
fn default_currency() -> String {
    "USD".to_string()
}

impl Default for PricingConfig {
    fn default() -> Self {
        Self {
            mode: default_pricing_mode(),
            usd_to_cny: default_usd_to_cny(),
            currency: default_currency(),
            ultra_monthly_usd: 0.0,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PathsConfig {
    #[serde(default = "default_main_app_path")]
    pub main_app_path: String,
    #[serde(default = "default_ide_app_path")]
    pub ide_app_path: String,
    #[serde(default = "default_profiles_dir")]
    pub profiles_dir: String,
}

fn default_main_app_path() -> String {
    if cfg!(target_os = "macos") {
        "/Applications/Antigravity.app".to_string()
    } else if cfg!(target_os = "windows") {
        host_home_dir()
            .join("AppData")
            .join("Local")
            .join("Programs")
            .join("Antigravity")
            .join("Antigravity.exe")
            .to_string_lossy()
            .into_owned()
    } else {
        "/usr/bin/antigravity".to_string()
    }
}

fn default_ide_app_path() -> String {
    if cfg!(target_os = "macos") {
        "/Applications/Antigravity IDE.app".to_string()
    } else {
        String::new()
    }
}

fn default_profiles_dir() -> String {
    host_home_dir()
        .join(".antigravity-profiles")
        .to_string_lossy()
        .into_owned()
}

impl Default for PathsConfig {
    fn default() -> Self {
        Self {
            main_app_path: default_main_app_path(),
            ide_app_path: default_ide_app_path(),
            profiles_dir: default_profiles_dir(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ColabConfig {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub cli_path: String,
    #[serde(default = "default_colab_poll")]
    pub poll_interval_sec: u64,
    #[serde(default = "default_colab_allowance")]
    pub monthly_allowance: f64,
    #[serde(default = "default_colab_warn_min")]
    pub warn_active_minutes: u32,
    #[serde(default = "default_colab_low_ccu")]
    pub low_balance_ccu: f64,
}

fn default_colab_poll() -> u64 {
    60
}
fn default_colab_allowance() -> f64 {
    2000.0
}
fn default_colab_warn_min() -> u32 {
    30
}
fn default_colab_low_ccu() -> f64 {
    200.0
}

impl Default for ColabConfig {
    fn default() -> Self {
        Self {
            enabled: false,
            cli_path: String::new(),
            poll_interval_sec: 60,
            monthly_allowance: 2000.0,
            warn_active_minutes: 30,
            low_balance_ccu: 200.0,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DockConfig {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub offload_mode: String,
    #[serde(default = "default_overflow_policy")]
    pub slot_overflow_policy: String,
    #[serde(default = "default_max_running")]
    pub max_running: usize,
    #[serde(default)]
    pub state_dir: String,
    #[serde(default)]
    pub parent_roots: Vec<String>,
    #[serde(default = "default_max_idle_per_mount")]
    pub max_idle_per_mount: usize,
    #[serde(default = "default_timeout_min")]
    pub default_timeout_min: f64,
    #[serde(default = "default_true")]
    pub auto_restart: bool,
    #[serde(default = "default_true")]
    pub notify_on_done: bool,
    #[serde(default = "default_true")]
    pub notify_on_attention: bool,
    #[serde(default = "default_true")]
    pub notify_on_failure: bool,
}

fn default_overflow_policy() -> String {
    "fallback".to_string()
}
fn default_max_running() -> usize {
    15
}
fn default_max_idle_per_mount() -> usize {
    3
}
fn default_timeout_min() -> f64 {
    15.0
}

impl Default for DockConfig {
    fn default() -> Self {
        Self {
            enabled: true,
            offload_mode: "auto".to_string(),
            slot_overflow_policy: default_overflow_policy(),
            max_running: 15,
            state_dir: String::new(),
            parent_roots: Vec::new(),
            max_idle_per_mount: 3,
            default_timeout_min: 15.0,
            auto_restart: true,
            notify_on_done: true,
            notify_on_attention: true,
            notify_on_failure: true,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DesktopConfig {
    #[serde(default = "default_menu_bar_mode")]
    pub menu_bar_mode: String,
}

fn default_menu_bar_mode() -> String {
    "quota_eta".to_string()
}

impl Default for DesktopConfig {
    fn default() -> Self {
        Self {
            menu_bar_mode: default_menu_bar_mode(),
        }
    }
}

impl Default for Config {
    fn default() -> Self {
        Self {
            listen_addr: default_listen_addr(),
            language: default_language(),
            poll_interval_sec: default_poll_interval_sec(),
            context_warn_pct: default_context_warn_pct(),
            quota_warn_pct: default_quota_warn_pct(),
            cdp: CdpConfig::default(),
            telegram: TelegramConfig::default(),
            webhook: WebhookConfig::default(),
            pricing: PricingConfig::default(),
            paths: PathsConfig::default(),
            colab: ColabConfig::default(),
            dock: DockConfig::default(),
            desktop: DesktopConfig::default(),
            workspace_bindings: BTreeMap::new(),
        }
    }
}

impl Config {
    pub fn load() -> Result<Self> {
        Self::load_from(&config_path())
    }

    pub fn load_from(path: &Path) -> Result<Self> {
        if !path.exists() {
            let mut cfg = Self::default();
            cfg.normalize();
            return Ok(cfg);
        }
        let raw = fs::read_to_string(path)
            .with_context(|| format!("read config {}", path.display()))?;
        let mut cfg: Self = serde_json::from_str(&raw)
            .with_context(|| format!("parse config {}", path.display()))?;
        cfg.normalize();
        Ok(cfg)
    }

    pub fn save(&self) -> Result<()> {
        self.save_to(&config_path())
    }

    pub fn save_to(&self, path: &Path) -> Result<()> {
        let mut copy = self.clone();
        copy.normalize();
        validate_loopback_addr(&copy.listen_addr)?;
        let bytes = serde_json::to_vec_pretty(&copy)?;
        write_bytes_atomic(path, &bytes, 0o600)
    }

    pub fn normalize(&mut self) {
        if self.listen_addr.trim().is_empty() {
            self.listen_addr = DEFAULT_LISTEN_ADDR.to_string();
        }
        self.language = normalize_language(&self.language);
        self.poll_interval_sec = self.poll_interval_sec.clamp(5, 120);
        self.context_warn_pct = self.context_warn_pct.clamp(1, 100);
        self.quota_warn_pct = self.quota_warn_pct.clamp(1, 100);

        if !matches!(
            self.cdp.hud_position.as_str(),
            "top-right" | "top-left" | "bottom-right" | "bottom-left"
        ) {
            self.cdp.hud_position = "top-right".to_string();
        }

        if !matches!(
            self.webhook.format.as_str(),
            "auto" | "generic" | "slack" | "discord" | "feishu" | "dingtalk" | "wecom" | "bark"
        ) {
            self.webhook.format = "auto".to_string();
        }

        if !matches!(
            self.pricing.mode.as_str(),
            "std" | "promo" | "nc_std" | "nc_promo"
        ) {
            self.pricing.mode = "std".to_string();
        }
        if !self.pricing.usd_to_cny.is_finite() || self.pricing.usd_to_cny <= 0.0 {
            self.pricing.usd_to_cny = 7.20;
        }
        self.pricing.currency = match self.pricing.currency.to_ascii_uppercase().as_str() {
            "CNY" => "CNY".to_string(),
            _ => "USD".to_string(),
        };
        if !self.pricing.ultra_monthly_usd.is_finite() || self.pricing.ultra_monthly_usd < 0.0 {
            self.pricing.ultra_monthly_usd = 0.0;
        }

        if self.paths.profiles_dir.trim().is_empty() {
            self.paths.profiles_dir = default_profiles_dir();
        } else {
            self.paths.profiles_dir = expand_tilde(&self.paths.profiles_dir)
                .to_string_lossy()
                .into_owned();
        }

        if self.colab.poll_interval_sec < 15 {
            self.colab.poll_interval_sec = 60;
        }

        // Normalize dock offloadMode <-> enabled consistency
        let mode = self.dock.offload_mode.trim().to_ascii_lowercase();
        self.dock.offload_mode = match mode.as_str() {
            "on" => "on".to_string(),
            "off" => "off".to_string(),
            "auto" => "auto".to_string(),
            "" => {
                if self.dock.enabled {
                    "auto".to_string()
                } else {
                    "off".to_string()
                }
            }
            _ => "auto".to_string(),
        };
        self.dock.enabled = self.dock.offload_mode != "off";

        self.dock.slot_overflow_policy = match self
            .dock
            .slot_overflow_policy
            .trim()
            .to_ascii_lowercase()
            .as_str()
        {
            "queue" => "queue".to_string(),
            _ => "fallback".to_string(),
        };
        if self.dock.max_running == 0 {
            self.dock.max_running = 15;
        }
        self.dock.max_running = self.dock.max_running.clamp(1, 15);
        if self.dock.max_idle_per_mount == 0 {
            self.dock.max_idle_per_mount = 3;
        }
        if !self.dock.default_timeout_min.is_finite() || self.dock.default_timeout_min <= 0.0 {
            self.dock.default_timeout_min = 15.0;
        }

        if !matches!(
            self.desktop.menu_bar_mode.as_str(),
            "quota" | "quota_eta" | "cost" | "off"
        ) {
            self.desktop.menu_bar_mode = "quota_eta".to_string();
        }
    }

    pub fn masked_copy(&self) -> Self {
        let mut copy = self.clone();
        if !copy.telegram.bot_token.is_empty() {
            copy.telegram.bot_token = mask_secret(&copy.telegram.bot_token);
        }
        if !copy.webhook.secret.is_empty() {
            copy.webhook.secret = mask_secret(&copy.webhook.secret);
        }
        copy
    }

    /// Deep-merges partial JSON preserving omitted nested sibling keys;
    /// ignores explicit `null` except inside `workspaceBindings` where `null` or `""` deletes keys.
    pub fn apply_json_update(&mut self, patch: &Value) -> Result<()> {
        let mut base = serde_json::to_value(&*self)?;
        merge_json_patch(&mut base, patch, false);
        let mut updated: Config = serde_json::from_value(base)?;

        // If user kept masked secret placeholder, preserve original secret
        if updated.telegram.bot_token == mask_secret(&self.telegram.bot_token)
            && !self.telegram.bot_token.is_empty()
        {
            updated.telegram.bot_token = self.telegram.bot_token.clone();
        }
        if updated.webhook.secret == mask_secret(&self.webhook.secret)
            && !self.webhook.secret.is_empty()
        {
            updated.webhook.secret = self.webhook.secret.clone();
        }

        // Handle dock enabled vs offloadMode when only one is supplied in patch
        if let Some(dock_obj) = patch.get("dock").and_then(Value::as_object) {
            if dock_obj.contains_key("enabled") && !dock_obj.contains_key("offloadMode") {
                updated.dock.offload_mode = if updated.dock.enabled {
                    "auto".to_string()
                } else {
                    "off".to_string()
                };
            } else if dock_obj.contains_key("offloadMode") {
                updated.dock.enabled = updated.dock.offload_mode != "off";
            }
        }

        updated.normalize();
        validate_loopback_addr(&updated.listen_addr)?;
        *self = updated;
        Ok(())
    }

    /// Sets a dotted config key (case-insensitive) as supported by `agymate config set <key> <val>`.
    pub fn set_dotted_key(&mut self, key: &str, raw_val: &str) -> Result<()> {
        let k = key.trim().to_ascii_lowercase();
        let v = raw_val.trim();
        match k.as_str() {
            "listenaddr" => {
                validate_loopback_addr(v)?;
                self.listen_addr = v.to_string();
            }
            "language" | "lang" => self.language = normalize_language(v),
            "pollintervalsec" => {
                let n: u64 = v.parse()?;
                if !(5..=120).contains(&n) {
                    bail!("pollIntervalSec must be between 5 and 120");
                }
                self.poll_interval_sec = n;
            }
            "contextwarnpct" => {
                let n: u32 = v.parse()?;
                if !(1..=100).contains(&n) {
                    bail!("contextWarnPct must be between 1 and 100");
                }
                self.context_warn_pct = n;
            }
            "quotawarnpct" => {
                let n: u32 = v.parse()?;
                if !(1..=100).contains(&n) {
                    bail!("quotaWarnPct must be between 1 and 100");
                }
                self.quota_warn_pct = n;
            }
            "pricing.currency" => self.pricing.currency = v.to_ascii_uppercase(),
            "pricing.mode" => self.pricing.mode = v.to_ascii_lowercase(),
            "pricing.usdtocny" => self.pricing.usd_to_cny = v.parse()?,
            "pricing.ultramonthlyusd" => self.pricing.ultra_monthly_usd = v.parse()?,
            "cdp.enabled" => self.cdp.enabled = parse_bool(v)?,
            "cdp.windowhud" => self.cdp.window_hud = parse_bool(v)?,
            "cdp.hudposition" => self.cdp.hud_position = v.to_string(),
            "telegram.enabled" => self.telegram.enabled = parse_bool(v)?,
            "telegram.bottoken" => self.telegram.bot_token = v.to_string(),
            "telegram.chatid" => self.telegram.chat_id = v.to_string(),
            "telegram.notifyonstop" => self.telegram.notify_on_stop = parse_bool(v)?,
            "telegram.notifyonerror" => self.telegram.notify_on_error = parse_bool(v)?,
            "telegram.notifymindurationsec" => self.telegram.notify_min_duration_sec = v.parse()?,
            "telegram.notifyonstucksec" => self.telegram.notify_on_stuck_sec = v.parse()?,
            "telegram.notifylowquota" => self.telegram.notify_low_quota = parse_bool(v)?,
            "telegram.notifyquotarefill" => self.telegram.notify_quota_refill = parse_bool(v)?,
            "webhook.enabled" => self.webhook.enabled = parse_bool(v)?,
            "webhook.url" => self.webhook.url = v.to_string(),
            "webhook.format" => self.webhook.format = v.to_ascii_lowercase(),
            "webhook.secret" => self.webhook.secret = v.to_string(),
            "dock.enabled" => {
                let on = parse_bool(v)?;
                self.dock.enabled = on;
                self.dock.offload_mode = if on { "auto".into() } else { "off".into() };
            }
            "dock.offloadmode" => {
                self.dock.offload_mode = v.to_ascii_lowercase();
                self.dock.enabled = self.dock.offload_mode != "off";
            }
            "dock.slotoverflowpolicy" => self.dock.slot_overflow_policy = v.to_ascii_lowercase(),
            "dock.maxrunning" => self.dock.max_running = v.parse::<usize>()?.clamp(1, 15),
            "dock.statedir" => self.dock.state_dir = v.to_string(),
            "dock.parentroots" => {
                if v.starts_with('[') {
                    self.dock.parent_roots = serde_json::from_str(v)?;
                } else {
                    self.dock.parent_roots = v
                        .split(',')
                        .map(str::trim)
                        .filter(|s| !s.is_empty())
                        .map(ToString::to_string)
                        .collect();
                }
            }
            "dock.maxidlepermount" => self.dock.max_idle_per_mount = v.parse()?,
            "dock.defaulttimeoutmin" => self.dock.default_timeout_min = v.parse()?,
            "dock.autorestart" => self.dock.auto_restart = parse_bool(v)?,
            "dock.notifyondone" => self.dock.notify_on_done = parse_bool(v)?,
            "dock.notifyonattention" => self.dock.notify_on_attention = parse_bool(v)?,
            "dock.notifyonfailure" => self.dock.notify_on_failure = parse_bool(v)?,
            "desktop.menubarmode" => self.desktop.menu_bar_mode = v.to_ascii_lowercase(),
            "paths.mainapppath" => self.paths.main_app_path = v.to_string(),
            "paths.ideapppath" => self.paths.ide_app_path = v.to_string(),
            "paths.profilesdir" => self.paths.profiles_dir = v.to_string(),
            _ => bail!("unsupported config key: {key}"),
        }
        self.normalize();
        Ok(())
    }

    /// Longest path-boundary prefix match in `workspace_bindings`.
    pub fn resolve_workspace_binding(&self, target_path: &str) -> Option<String> {
        let norm_target = normalize_path_str(target_path);
        let mut best: Option<(usize, &String)> = None;
        for (prefix, instance) in &self.workspace_bindings {
            let norm_prefix = normalize_path_str(prefix);
            let matches = norm_target == norm_prefix
                || norm_target
                    .strip_prefix(&norm_prefix)
                    .map(|rest| rest.starts_with('/') || rest.starts_with('\\'))
                    .unwrap_or(false);
            if matches {
                let len = norm_prefix.len();
                if best.map(|(b, _)| len > b).unwrap_or(true) {
                    best = Some((len, instance));
                }
            }
        }
        best.map(|(_, inst)| inst.clone())
    }
}

fn normalize_path_str(p: &str) -> String {
    let expanded = expand_tilde(p);
    let s = expanded.to_string_lossy().into_owned();
    s.trim_end_matches(['/', '\\']).to_string()
}

pub fn normalize_language(raw: &str) -> String {
    match raw.trim().to_ascii_lowercase().as_str() {
        "zh" | "zh-cn" | "zh_cn" | "zh-tw" | "zh-hans" => "zh".to_string(),
        "en" | "en-us" | "en_us" | "en-gb" => "en".to_string(),
        _ => "auto".to_string(),
    }
}

pub fn mask_secret(s: &str) -> String {
    let chars: Vec<char> = s.chars().collect();
    if chars.len() > 8 {
        let head: String = chars[..4].iter().collect();
        let tail: String = chars[chars.len() - 4..].iter().collect();
        format!("{head}...{tail}")
    } else if chars.is_empty() {
        String::new()
    } else {
        "...".to_string()
    }
}

fn parse_bool(s: &str) -> Result<bool> {
    match s.to_ascii_lowercase().as_str() {
        "1" | "true" | "yes" | "on" => Ok(true),
        "0" | "false" | "no" | "off" => Ok(false),
        _ => bail!("invalid boolean value: {s}"),
    }
}

fn merge_json_patch(base: &mut Value, patch: &Value, is_bindings_map: bool) {
    let (Some(base_obj), Some(patch_obj)) = (base.as_object_mut(), patch.as_object()) else {
        return;
    };
    for (k, v) in patch_obj {
        if is_bindings_map {
            if v.is_null() || v.as_str().map(|s| s.trim().is_empty()).unwrap_or(false) {
                base_obj.remove(k);
            } else {
                base_obj.insert(k.clone(), v.clone());
            }
            continue;
        }
        if v.is_null() {
            continue;
        }
        if k == "workspaceBindings" && v.is_object() {
            let entry = base_obj
                .entry(k.clone())
                .or_insert_with(|| Value::Object(serde_json::Map::new()));
            merge_json_patch(entry, v, true);
            continue;
        }
        if v.is_object()
            && let Some(existing) = base_obj.get_mut(k)
            && existing.is_object()
        {
            merge_json_patch(existing, v, false);
            continue;
        }
        base_obj.insert(k.clone(), v.clone());
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn partial_json_update_preserves_siblings_and_masks() {
        let mut cfg = Config::default();
        cfg.telegram.bot_token = "123456:ABCDEFGH9999".into();
        cfg.telegram.chat_id = "42".into();
        let patch = serde_json::json!({
            "telegram": { "enabled": true, "botToken": mask_secret("123456:ABCDEFGH9999") },
            "workspaceBindings": { "/Users/test/app": "work" }
        });
        cfg.apply_json_update(&patch).unwrap();
        assert!(cfg.telegram.enabled);
        assert_eq!(cfg.telegram.bot_token, "123456:ABCDEFGH9999");
        assert_eq!(cfg.telegram.chat_id, "42");
        assert_eq!(
            cfg.resolve_workspace_binding("/Users/test/app/src"),
            Some("work".to_string())
        );

        let del_patch = serde_json::json!({
            "workspaceBindings": { "/Users/test/app": null }
        });
        cfg.apply_json_update(&del_patch).unwrap();
        assert!(cfg.workspace_bindings.is_empty());
    }
}
