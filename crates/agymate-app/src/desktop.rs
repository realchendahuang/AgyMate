//! Native desktop integration: system tray icon + live colored `TrayTitleRun`
//! and native application menu bar (`File` / `View` / `Window`).

use crate::data::{fmt_cost, fmt_countdown, lowest_quota_summary, refresh_all};
use crate::i18n::{Copy, Lang};
use crate::state::{ActiveView, AppState};
use nsh_core::desktop::{MenuRole, TrayTitleRun};
use nsh_core::element::desktop::{
    MenuItem, WindowRef, quit, set_application_menu, set_tray, tray,
};
use nsh_core::prelude::*;

/// Embedded monochrome tray icon asset (`assets/tray.png`).
const TRAY_ICON: ImageAsset = asset!("tray.png");

/// Sets up reactive native system tray and native application menu bindings.
/// Safely no-ops off desktop targets and inside headless test environments.
pub fn setup_desktop(state: AppState, main_win: Option<WindowRef>) {
    // 1. Reactive System Tray
    let win_for_tray = main_win.clone();
    effect(move || {
        let lang = state.lang.get();
        let ov = state.overview_data.get();
        let cfg = state.config_draft.get();
        let online = state.hub_online.get();
        let currency = state.currency.get();

        let mode = cfg.desktop.menu_bar_mode.as_str();
        let runs = build_tray_title_runs(&ov, mode, online, currency, cfg.pricing.usd_to_cny, lang);

        let tooltip = if online {
            format!(
                "AgyMate · {} {}",
                Copy::kpi_today_cost(lang),
                fmt_cost(ov.today_summary.total_usd, currency, cfg.pricing.usd_to_cny)
            )
        } else {
            format!("AgyMate · {}", Copy::hub_offline(lang))
        };

        let win_click = win_for_tray.clone();
        let win_menu = win_for_tray.clone();

        let mut items = Vec::new();
        items.push(
            MenuItem::new(Copy::refresh(lang)).on_select(move || {
                refresh_all(state);
            }),
        );
        items.push(MenuItem::separator());

        let views: &[(ActiveView, &str)] = &[
            (ActiveView::Overview, Copy::nav_overview(lang)),
            (ActiveView::Telemetry, Copy::nav_telemetry(lang)),
            (ActiveView::Sessions, Copy::nav_sessions(lang)),
            (ActiveView::Dock, Copy::nav_dock(lang)),
            (ActiveView::Doctor, Copy::nav_doctor(lang)),
            (ActiveView::Storage, Copy::nav_storage(lang)),
            (ActiveView::Settings, Copy::nav_settings(lang)),
        ];
        for &(target, label) in views {
            let win_item = win_menu.clone();
            items.push(MenuItem::new(label).on_select(move || {
                state.navigate(target);
                if let Some(w) = &win_item {
                    w.show();
                    w.focus();
                }
            }));
        }

        items.push(MenuItem::separator());
        items.push(
            MenuItem::new(lang.t("切换语言 (中文 / EN)", "Switch Language (EN / 中文)"))
                .on_select(move || {
                    state.lang.update(|l| *l = l.toggle());
                }),
        );
        items.push(MenuItem::separator());
        items.push(
            MenuItem::new(lang.t("退出 AgyMate", "Quit AgyMate"))
                .shortcut("mod+q")
                .on_select(quit),
        );

        set_tray(
            tray()
                .icon(TRAY_ICON)
                .tooltip(tooltip)
                .title(runs)
                .menu(items)
                .on_click(move |_ev| {
                    if let Some(w) = &win_click {
                        w.show();
                        w.focus();
                    }
                }),
        );
    });

    // 2. Reactive Native Application Menu
    effect(move || {
        let lang = state.lang.get();
        let app_menu = vec![
            MenuItem::submenu(
                "AgyMate",
                [
                    MenuItem::role(MenuRole::About),
                    MenuItem::separator(),
                    MenuItem::new(lang.t("偏好设置…", "Settings…"))
                        .shortcut("mod+,")
                        .on_select(move || state.navigate(ActiveView::Settings)),
                    MenuItem::separator(),
                    MenuItem::role(MenuRole::Hide),
                    MenuItem::role(MenuRole::HideOthers),
                    MenuItem::role(MenuRole::ShowAll),
                    MenuItem::separator(),
                    MenuItem::role(MenuRole::Quit),
                ],
            ),
            MenuItem::submenu(
                lang.t("文件", "File"),
                [
                    MenuItem::new(lang.t("新建隔离实例…", "New Profile…"))
                        .shortcut("mod+n")
                        .on_select(move || state.create_modal_open.set(true)),
                    MenuItem::new(Copy::refresh(lang))
                        .shortcut("mod+r")
                        .on_select(move || refresh_all(state)),
                    MenuItem::separator(),
                    MenuItem::role(MenuRole::Close),
                ],
            ),
            MenuItem::submenu(
                lang.t("视图", "View"),
                [
                    MenuItem::new(Copy::nav_overview(lang))
                        .shortcut("mod+1")
                        .on_select(move || state.navigate(ActiveView::Overview)),
                    MenuItem::new(Copy::nav_telemetry(lang))
                        .shortcut("mod+2")
                        .on_select(move || state.navigate(ActiveView::Telemetry)),
                    MenuItem::new(Copy::nav_sessions(lang))
                        .shortcut("mod+3")
                        .on_select(move || state.navigate(ActiveView::Sessions)),
                    MenuItem::new(Copy::nav_dock(lang))
                        .shortcut("mod+4")
                        .on_select(move || state.navigate(ActiveView::Dock)),
                    MenuItem::new(Copy::nav_doctor(lang))
                        .shortcut("mod+5")
                        .on_select(move || state.navigate(ActiveView::Doctor)),
                    MenuItem::new(Copy::nav_storage(lang))
                        .shortcut("mod+6")
                        .on_select(move || state.navigate(ActiveView::Storage)),
                    MenuItem::new(Copy::nav_settings(lang))
                        .shortcut("mod+7")
                        .on_select(move || state.navigate(ActiveView::Settings)),
                    MenuItem::separator(),
                    MenuItem::new(Copy::cmd_k_label(lang))
                        .shortcut("mod+k")
                        .on_select(move || state.cmd_palette_open.update(|v| *v = !*v)),
                    MenuItem::new(lang.t("切换语言 (中文 / EN)", "Toggle Language"))
                        .on_select(move || state.lang.update(|l| *l = l.toggle())),
                ],
            ),
            MenuItem::submenu(
                lang.t("窗口", "Window"),
                [
                    MenuItem::role(MenuRole::Minimize),
                    MenuItem::role(MenuRole::Zoom),
                    MenuItem::role(MenuRole::ToggleFullScreen),
                ],
            ),
        ];

        set_application_menu(app_menu);
    });
}

fn build_tray_title_runs(
    ov: &crate::data::OverviewData,
    mode: &str,
    online: bool,
    currency: crate::state::Currency,
    usd_to_cny: f64,
    lang: Lang,
) -> Vec<TrayTitleRun> {
    if mode == "icon_only" {
        return Vec::new();
    }
    if !online {
        return vec![TrayTitleRun::new(" --").color(rgb(0x929088))];
    }

    let (pct_opt, reset_opt) = lowest_quota_summary(ov);
    let cost_str = fmt_cost(ov.today_summary.total_usd, currency, usd_to_cny);

    match mode {
        "cost" => vec![TrayTitleRun::new(format!(" {cost_str}"))],
        "quota" => {
            if let Some(pct) = pct_opt {
                vec![quota_colored_run(pct)]
            } else {
                vec![TrayTitleRun::new(format!(" {cost_str}"))]
            }
        }
        _ => {
            // Default `quota_eta`: colored quota % + reset ETA (or cost fallback)
            if let Some(pct) = pct_opt {
                let mut runs = vec![quota_colored_run(pct)];
                if let Some(reset_unix) = reset_opt {
                    let eta = fmt_countdown(reset_unix, lang);
                    runs.push(TrayTitleRun::new(format!(" · {eta}")));
                }
                runs
            } else {
                vec![TrayTitleRun::new(format!(" {cost_str}"))]
            }
        }
    }
}

fn quota_colored_run(pct: f64) -> TrayTitleRun {
    let label = format!(" {:.0}%", pct.clamp(0.0, 100.0));
    if pct <= 20.0 {
        TrayTitleRun::new(label).color(rgb(0xce2d32))
    } else if pct <= 50.0 {
        TrayTitleRun::new(label).color(rgb(0xd99b18))
    } else {
        TrayTitleRun::new(label).color(rgb(0x1a7e64))
    }
}
