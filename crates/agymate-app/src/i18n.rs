//! Complete bilingual (Chinese / English) localization dictionary for AgyMate.

/// Supported UI display languages.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Lang {
    #[default]
    Zh,
    En,
}

impl Lang {
    /// Toggles between Chinese and English.
    pub fn toggle(self) -> Self {
        match self {
            Self::Zh => Self::En,
            Self::En => Self::Zh,
        }
    }

    /// Parses a language config string (`zh`, `en`, `auto`).
    pub fn from_config(raw: &str) -> Self {
        let lower = raw.trim().to_ascii_lowercase();
        if lower == "en" || lower.starts_with("en-") || lower.starts_with("en_") {
            Self::En
        } else {
            Self::Zh
        }
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::Zh => "zh",
            Self::En => "en",
        }
    }

    /// Inline bilingual string selector ensuring zero mixed-language leakage.
    #[inline]
    pub fn t(self, zh: &'static str, en: &'static str) -> &'static str {
        match self {
            Self::Zh => zh,
            Self::En => en,
        }
    }
}

/// Centralized labels for core navigation, menus, and common actions.
pub struct Copy;

impl Copy {
    pub fn nav_workspace(lang: Lang) -> &'static str {
        lang.t("工作台", "Workspace")
    }
    pub fn nav_ops(lang: Lang) -> &'static str {
        lang.t("运维工具", "Operations")
    }
    pub fn nav_overview(lang: Lang) -> &'static str {
        lang.t("总览", "Overview")
    }
    pub fn nav_telemetry(lang: Lang) -> &'static str {
        lang.t("账单", "Billing")
    }
    pub fn nav_sessions(lang: Lang) -> &'static str {
        lang.t("会话", "Sessions")
    }
    pub fn nav_dock(lang: Lang) -> &'static str {
        lang.t("子代理", "Subagents")
    }
    pub fn nav_doctor(lang: Lang) -> &'static str {
        lang.t("体检", "Doctor")
    }
    pub fn nav_storage(lang: Lang) -> &'static str {
        lang.t("缓存", "Storage")
    }
    pub fn nav_settings(lang: Lang) -> &'static str {
        lang.t("设置", "Settings")
    }

    pub fn hub_online(lang: Lang) -> &'static str {
        lang.t("Hub 在线", "Hub Online")
    }
    pub fn hub_offline(lang: Lang) -> &'static str {
        lang.t("Hub 离线", "Hub Offline")
    }
    pub fn refresh(lang: Lang) -> &'static str {
        lang.t("刷新数据", "Refresh")
    }
    pub fn refreshing(lang: Lang) -> &'static str {
        lang.t("刷新中…", "Refreshing…")
    }
    pub fn new_profile(lang: Lang) -> &'static str {
        lang.t("+ 新建实例", "+ New Profile")
    }
    pub fn lang_toggle(lang: Lang) -> &'static str {
        match lang {
            Lang::Zh => "EN",
            Lang::En => "中文",
        }
    }
    pub fn cmd_k_label(lang: Lang) -> &'static str {
        lang.t("快速跳转 ⌘K", "Quick Jump ⌘K")
    }
    pub fn offline_banner(lang: Lang) -> &'static str {
        lang.t(
            "本地 Hub (127.0.0.1:3778) 未连接。请运行 `agymate serve` 启动后点击重试。",
            "Local Hub (127.0.0.1:3778) is offline. Run `agymate serve` and retry.",
        )
    }
    pub fn retry(lang: Lang) -> &'static str {
        lang.t("立即重试", "Retry")
    }
    pub fn cancel(lang: Lang) -> &'static str {
        lang.t("取消", "Cancel")
    }
    pub fn confirm(lang: Lang) -> &'static str {
        lang.t("确认", "Confirm")
    }
    pub fn close(lang: Lang) -> &'static str {
        lang.t("关闭", "Close")
    }

    // Overview
    pub fn kpi_today_cost(lang: Lang) -> &'static str {
        lang.t("今日账单", "Today Cost")
    }
    pub fn kpi_burn_rate(lang: Lang) -> &'static str {
        lang.t("15m 燃耗速率", "15m Burn Rate")
    }
    pub fn kpi_active_accounts(lang: Lang) -> &'static str {
        lang.t("活跃账号", "Active Accounts")
    }
    pub fn kpi_running_instances(lang: Lang) -> &'static str {
        lang.t("运行中实例", "Running Instances")
    }
    pub fn section_accounts(lang: Lang) -> &'static str {
        lang.t("账号配额池", "Account Quotas")
    }
    pub fn section_instances(lang: Lang) -> &'static str {
        lang.t("多开实例", "Instances")
    }
    pub fn best_account_title(lang: Lang) -> &'static str {
        lang.t("推荐切号", "Recommended Account")
    }

    // Telemetry
    pub fn preset_today(lang: Lang) -> &'static str {
        lang.t("今日", "Today")
    }
    pub fn preset_24h(lang: Lang) -> &'static str {
        lang.t("24h", "24h")
    }
    pub fn preset_7d(lang: Lang) -> &'static str {
        lang.t("7天", "7d")
    }
    pub fn preset_30d(lang: Lang) -> &'static str {
        lang.t("30天", "30d")
    }
    pub fn preset_all(lang: Lang) -> &'static str {
        lang.t("全部", "All")
    }
    pub fn pricing_std(lang: Lang) -> &'static str {
        lang.t("标准计价", "Standard")
    }
    pub fn pricing_promo(lang: Lang) -> &'static str {
        lang.t("优惠计价", "Promo")
    }

    // Dock sub-tabs
    pub fn dock_tab_guardian(lang: Lang) -> &'static str {
        lang.t("守护审批", "Guardian")
    }
    pub fn dock_tab_conversations(lang: Lang) -> &'static str {
        lang.t("任务对话", "Conversations")
    }
    pub fn dock_tab_skills(lang: Lang) -> &'static str {
        lang.t("本地技能", "Skills")
    }

    // Settings tabs
    pub fn settings_tab_general(lang: Lang) -> &'static str {
        lang.t("常规与计价", "General & Pricing")
    }
    pub fn settings_tab_window(lang: Lang) -> &'static str {
        lang.t("窗口浮窗", "Window & HUD")
    }
    pub fn settings_tab_notify(lang: Lang) -> &'static str {
        lang.t("通知", "Notifications")
    }
    pub fn settings_tab_dock(lang: Lang) -> &'static str {
        lang.t("子代理", "Subagents")
    }
}
