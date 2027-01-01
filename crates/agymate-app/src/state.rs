//! Reactive NSH Signal state container for AgyMate desktop UI.

use crate::data::{
    CacheData, DockData, DoctorData, GuardianStatusData, LocalSkillItem, OverviewData,
    RecommendationItem, SessionDetailData, SessionHitItem, TelemetryData,
};
use crate::i18n::Lang;
use agymate_core::Config;
use nsh_core::prelude::*;

/// Primary navigation views (4 core workspace views + 2 ops tools + Settings).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum ActiveView {
    #[default]
    Overview,
    Telemetry,
    Sessions,
    Dock,
    Doctor,
    Storage,
    Settings,
}

impl ActiveView {
    pub const ALL: &'static [Self] = &[
        Self::Overview,
        Self::Telemetry,
        Self::Sessions,
        Self::Dock,
        Self::Doctor,
        Self::Storage,
        Self::Settings,
    ];
}

/// Sub-tabs inside the Subagents (`Dock`) view.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum DockSubTab {
    #[default]
    Guardian,
    Conversations,
    Skills,
}

/// Sub-tabs inside the `Settings` view.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum SettingsTab {
    #[default]
    General,
    Window,
    Notify,
    Dock,
}

/// Time-range filter presets in the Billing (`Telemetry`) view.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum TelemetryPreset {
    #[default]
    Today,
    Last24h,
    Last7d,
    Last30d,
    All,
}

impl TelemetryPreset {
    pub fn api_key(self) -> &'static str {
        match self {
            Self::Today => "today",
            Self::Last24h => "last_24h",
            Self::Last7d => "last_7d",
            Self::Last30d => "last_30d",
            Self::All => "all",
        }
    }
}

/// Equivalent API pricing mode.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum PricingMode {
    #[default]
    Std,
    Promo,
}

impl PricingMode {
    pub fn api_key(self) -> &'static str {
        match self {
            Self::Std => "std",
            Self::Promo => "promo",
        }
    }
}

/// Display currency.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Currency {
    #[default]
    Usd,
    Cny,
}

impl Currency {
    pub fn code(self) -> &'static str {
        match self {
            Self::Usd => "USD",
            Self::Cny => "CNY",
        }
    }
}

/// Transient user feedback toast.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ToastMessage {
    pub text: String,
    pub is_error: bool,
}

/// Shared reactive application state. Every field is a lightweight `Copy` `Signal`.
#[derive(Clone, Copy)]
pub struct AppState {
    // Navigation & Chrome
    pub active_view: Signal<ActiveView>,
    pub dock_subtab: Signal<DockSubTab>,
    pub settings_tab: Signal<SettingsTab>,
    pub lang: Signal<Lang>,
    pub hub_online: Signal<bool>,
    pub loading: Signal<bool>,
    pub last_updated: Signal<i64>,
    pub toast: Signal<Option<ToastMessage>>,

    // Modals & Overlays
    pub cmd_palette_open: Signal<bool>,
    pub cmd_query: Signal<String>,
    pub create_modal_open: Signal<bool>,
    pub new_profile_name: Signal<String>,
    pub new_profile_symlink: Signal<String>,

    // Overview
    pub overview_data: Signal<OverviewData>,
    pub recommendation: Signal<Option<RecommendationItem>>,

    // Telemetry
    pub telemetry_preset: Signal<TelemetryPreset>,
    pub pricing_mode: Signal<PricingMode>,
    pub currency: Signal<Currency>,
    pub telemetry_data: Signal<TelemetryData>,

    // Sessions
    pub session_query: Signal<String>,
    pub sessions_list: Signal<Vec<SessionHitItem>>,
    pub selected_session_id: Signal<Option<String>>,
    pub selected_session_detail: Signal<Option<SessionDetailData>>,

    // Dock / Subagents
    pub offload_mode: Signal<String>,
    pub guardian_mode: Signal<String>,
    pub dock_data: Signal<DockData>,
    pub guardian_data: Signal<GuardianStatusData>,
    pub skills_data: Signal<Vec<LocalSkillItem>>,

    // Doctor
    pub doctor_data: Signal<DoctorData>,
    pub doctor_fixing: Signal<bool>,

    // Storage / Cache
    pub cache_keep_count: Signal<usize>,
    pub cache_data: Signal<CacheData>,
    pub confirm_clean_open: Signal<bool>,

    // Settings
    pub config_draft: Signal<Config>,
    pub config_saving: Signal<bool>,
}

impl AppState {
    /// Initializes reactive state using local `Config` defaults (never panics).
    pub fn new() -> Self {
        let cfg = Config::load().unwrap_or_default();
        let initial_lang = Lang::from_config(&cfg.language);
        let initial_currency = if cfg.pricing.currency.eq_ignore_ascii_case("CNY") {
            Currency::Cny
        } else {
            Currency::Usd
        };
        let initial_pricing = if cfg.pricing.mode.eq_ignore_ascii_case("promo") {
            PricingMode::Promo
        } else {
            PricingMode::Std
        };
        let initial_offload = if cfg.dock.offload_mode.is_empty() {
            "auto".to_string()
        } else {
            cfg.dock.offload_mode.clone()
        };
        let initial_max_running = if cfg.dock.max_running == 0 {
            15
        } else {
            cfg.dock.max_running
        };

        Self {
            active_view: signal(ActiveView::Overview),
            dock_subtab: signal(DockSubTab::Guardian),
            settings_tab: signal(SettingsTab::General),
            lang: signal(initial_lang),
            hub_online: signal(false),
            loading: signal(false),
            last_updated: signal(0),
            toast: signal(None),

            cmd_palette_open: signal(false),
            cmd_query: signal(String::new()),
            create_modal_open: signal(false),
            new_profile_name: signal(String::new()),
            new_profile_symlink: signal("minimal".to_string()),

            overview_data: signal(OverviewData::default()),
            recommendation: signal(None),

            telemetry_preset: signal(TelemetryPreset::Today),
            pricing_mode: signal(initial_pricing),
            currency: signal(initial_currency),
            telemetry_data: signal(TelemetryData::default()),

            session_query: signal(String::new()),
            sessions_list: signal(Vec::new()),
            selected_session_id: signal(None),
            selected_session_detail: signal(None),

            offload_mode: signal(initial_offload.clone()),
            guardian_mode: signal("balanced".to_string()),
            dock_data: signal(DockData {
                enabled: cfg.dock.enabled,
                offload_mode: initial_offload,
                slot_overflow_policy: if cfg.dock.slot_overflow_policy.is_empty() {
                    "fallback".to_string()
                } else {
                    cfg.dock.slot_overflow_policy.clone()
                },
                max_running: initial_max_running,
                slots_running: 0,
                slots_available: initial_max_running,
                ..DockData::default()
            }),
            guardian_data: signal(GuardianStatusData {
                mode: "balanced".to_string(),
                ..GuardianStatusData::default()
            }),
            skills_data: signal(Vec::new()),

            doctor_data: signal(DoctorData::default()),
            doctor_fixing: signal(false),

            cache_keep_count: signal(20),
            cache_data: signal(CacheData {
                keep_count: 20,
                ..CacheData::default()
            }),
            confirm_clean_open: signal(false),

            config_draft: signal(cfg),
            config_saving: signal(false),
        }
    }

    /// Shows a brief feedback toast at the bottom-right corner.
    pub fn show_toast(&self, text: impl Into<String>, is_error: bool) {
        self.toast.set(Some(ToastMessage {
            text: text.into(),
            is_error,
        }));
    }

    /// Closes any open modal overlay (`Esc`).
    pub fn close_modals(&self) {
        self.cmd_palette_open.set(false);
        self.create_modal_open.set(false);
        self.confirm_clean_open.set(false);
    }

    /// Navigates to a view and closes command palette if open.
    pub fn navigate(&self, target: ActiveView) {
        self.active_view.set(target);
        self.cmd_palette_open.set(false);
    }
}

impl Default for AppState {
    fn default() -> Self {
        Self::new()
    }
}
