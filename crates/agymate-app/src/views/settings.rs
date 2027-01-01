//! Settings view (`设置`):
//! 4 tabs (`常规与计价` / `窗口浮窗` / `通知` / `子代理`) with real reactive controls
//! wired to `PUT /api/config` and save feedback toast.

use crate::components::{
    card_surface, page_header, primary_button, segmented_item, segmented_track, toggle_row,
};
use crate::data::save_config;
use crate::i18n::{Copy, Lang};
use crate::state::{AppState, Currency, PricingMode, SettingsTab};
use nsh_base::theme;
use nsh_core::element::input;
use nsh_core::prelude::*;

pub fn settings_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(16.0))
        .child(page_header(
            move || Copy::nav_settings(state.lang.get()).to_string(),
            primary_button(
                move || {
                    let lang = state.lang.get();
                    if state.config_saving.get() {
                        lang.t("保存中…", "Saving…").to_string()
                    } else {
                        lang.t("保存设置", "Save Settings").to_string()
                    }
                },
                move || save_config(state),
            ),
        ))
        // 4 Settings Tabs
        .child(
            view().flex_row().items_center().child(
                segmented_track()
                    .child(
                        segmented_item(
                            move || Copy::settings_tab_general(state.lang.get()).to_string(),
                            move || state.settings_tab.get() == SettingsTab::General,
                            move || state.settings_tab.set(SettingsTab::General),
                        )
                        .test_id("settings-tab-general"),
                    )
                    .child(
                        segmented_item(
                            move || Copy::settings_tab_window(state.lang.get()).to_string(),
                            move || state.settings_tab.get() == SettingsTab::Window,
                            move || state.settings_tab.set(SettingsTab::Window),
                        )
                        .test_id("settings-tab-window"),
                    )
                    .child(
                        segmented_item(
                            move || Copy::settings_tab_notify(state.lang.get()).to_string(),
                            move || state.settings_tab.get() == SettingsTab::Notify,
                            move || state.settings_tab.set(SettingsTab::Notify),
                        )
                        .test_id("settings-tab-notify"),
                    )
                    .child(
                        segmented_item(
                            move || Copy::settings_tab_dock(state.lang.get()).to_string(),
                            move || state.settings_tab.get() == SettingsTab::Dock,
                            move || state.settings_tab.set(SettingsTab::Dock),
                        )
                        .test_id("settings-tab-dock"),
                    ),
            ),
        )
        // Active Settings Tab Content
        .child(dynamic(move || match state.settings_tab.get() {
            SettingsTab::General => general_tab(state),
            SettingsTab::Window => window_tab(state),
            SettingsTab::Notify => notify_tab(state),
            SettingsTab::Dock => dock_tab(state),
        }))
}

fn general_tab(state: AppState) -> View {
    card_surface()
        .flex_col()
        .gap(px(14.0))
        // Language selector
        .child(setting_row(
            move || state.lang.get().t("界面语言", "Interface Language").to_string(),
            move || state.lang.get().t("实时切换全局中英文界面", "Switch UI language immediately").to_string(),
            segmented_track()
                .child(segmented_item(
                    || "中文".to_string(),
                    move || state.lang.get() == Lang::Zh,
                    move || {
                        state.lang.set(Lang::Zh);
                        state.config_draft.update(|c| c.language = "zh".to_string());
                    },
                ))
                .child(segmented_item(
                    || "English".to_string(),
                    move || state.lang.get() == Lang::En,
                    move || {
                        state.lang.set(Lang::En);
                        state.config_draft.update(|c| c.language = "en".to_string());
                    },
                )),
        ))
        // Currency selector
        .child(setting_row(
            move || state.lang.get().t("计费币种", "Display Currency").to_string(),
            move || state.lang.get().t("控制总览与账单显示货币", "Currency for cost summaries").to_string(),
            segmented_track()
                .child(segmented_item(
                    || "USD".to_string(),
                    move || state.currency.get() == Currency::Usd,
                    move || {
                        state.currency.set(Currency::Usd);
                        state
                            .config_draft
                            .update(|c| c.pricing.currency = "USD".to_string());
                    },
                ))
                .child(segmented_item(
                    || "CNY".to_string(),
                    move || state.currency.get() == Currency::Cny,
                    move || {
                        state.currency.set(Currency::Cny);
                        state
                            .config_draft
                            .update(|c| c.pricing.currency = "CNY".to_string());
                    },
                )),
        ))
        // Pricing Mode selector
        .child(setting_row(
            move || state.lang.get().t("默认计价口径", "Default Pricing Mode").to_string(),
            move || state.lang.get().t("标准 API 计价或优惠计价", "Standard vs promotional API rates").to_string(),
            segmented_track()
                .child(segmented_item(
                    move || Copy::pricing_std(state.lang.get()).to_string(),
                    move || state.pricing_mode.get() == PricingMode::Std,
                    move || {
                        state.pricing_mode.set(PricingMode::Std);
                        state
                            .config_draft
                            .update(|c| c.pricing.mode = "std".to_string());
                    },
                ))
                .child(segmented_item(
                    move || Copy::pricing_promo(state.lang.get()).to_string(),
                    move || state.pricing_mode.get() == PricingMode::Promo,
                    move || {
                        state.pricing_mode.set(PricingMode::Promo);
                        state
                            .config_draft
                            .update(|c| c.pricing.mode = "promo".to_string());
                    },
                )),
        ))
        // Loopback Listen Address
        .child(setting_input_row(
            move || state.lang.get().t("本地 Hub 地址", "Local Hub Address").to_string(),
            move || state.lang.get().t("仅允许本机回环地址 (127.0.0.1)", "Loopback address only (127.0.0.1)").to_string(),
            move || state.config_draft.get().listen_addr,
            move |val| state.config_draft.update(|c| c.listen_addr = val),
        ))
        // USD to CNY rate
        .child(setting_input_row(
            move || state.lang.get().t("USD / CNY 汇率", "USD / CNY Exchange Rate").to_string(),
            move || state.lang.get().t("用于人民币账单折算", "Used for CNY cost conversion").to_string(),
            move || format!("{:.2}", state.config_draft.get().pricing.usd_to_cny),
            move |val| {
                if let Ok(parsed) = val.trim().parse::<f64>()
                    && parsed > 0.0
                {
                    state.config_draft.update(|c| c.pricing.usd_to_cny = parsed);
                }
            },
        ))
}

fn window_tab(state: AppState) -> View {
    card_surface()
        .flex_col()
        .gap(px(14.0))
        // Menu bar display mode
        .child(setting_row(
            move || state.lang.get().t("菜单栏托盘展示", "Menu Bar Display Mode").to_string(),
            move || state.lang.get().t("控制顶部状态栏实时文字内容", "Controls live text next to tray icon").to_string(),
            segmented_track()
                .child(menubar_mode_pill(state, "quota_eta", "配额+倒计时", "Quota+ETA"))
                .child(menubar_mode_pill(state, "quota", "仅配额", "Quota"))
                .child(menubar_mode_pill(state, "cost", "今日账单", "Cost"))
                .child(menubar_mode_pill(state, "icon_only", "仅图标", "Icon")),
        ))
        // CDP enabled toggle
        .child(toggle_row(
            move || state.lang.get().t("启用 CDP 活性监听", "Enable CDP Watcher").to_string(),
            move || state.lang.get().t("监测运行中的 Antigravity 窗口状态", "Monitor live Antigravity windows over loopback CDP").to_string(),
            move || state.config_draft.get().cdp.enabled,
            move || state.config_draft.update(|c| c.cdp.enabled = !c.cdp.enabled),
        ))
        // Window HUD toggle
        .child(toggle_row(
            move || state.lang.get().t("启用窗口悬浮窗 HUD", "Enable Window HUD").to_string(),
            move || state.lang.get().t("在客户端角落展示配额与上下文水位", "Show quota & context pill inside client windows").to_string(),
            move || state.config_draft.get().cdp.window_hud,
            move || {
                state
                    .config_draft
                    .update(|c| c.cdp.window_hud = !c.cdp.window_hud)
            },
        ))
        // HUD position
        .child(setting_row(
            move || state.lang.get().t("悬浮窗锚点位置", "HUD Anchor Position").to_string(),
            move || state.lang.get().t("选择悬浮窗默认停靠角落", "Default corner for window HUD").to_string(),
            segmented_track()
                .child(hud_pos_pill(state, "top-right", "右上", "Top-R"))
                .child(hud_pos_pill(state, "top-left", "左上", "Top-L"))
                .child(hud_pos_pill(state, "bottom-right", "右下", "Bot-R"))
                .child(hud_pos_pill(state, "bottom-left", "左下", "Bot-L")),
        ))
}

fn notify_tab(state: AppState) -> View {
    card_surface()
        .flex_col()
        .gap(px(14.0))
        .child(toggle_row(
            move || state.lang.get().t("启用 Telegram 通知", "Enable Telegram Alerts").to_string(),
            move || state.lang.get().t("任务结束、低配额或异常时推送消息", "Send alerts on stop, error, or low quota").to_string(),
            move || state.config_draft.get().telegram.enabled,
            move || {
                state
                    .config_draft
                    .update(|c| c.telegram.enabled = !c.telegram.enabled)
            },
        ))
        .child(setting_input_row(
            move || "Telegram Chat ID".to_string(),
            move || state.lang.get().t("接收告警的目标会话 ID", "Target chat ID for alerts").to_string(),
            move || state.config_draft.get().telegram.chat_id,
            move |val| state.config_draft.update(|c| c.telegram.chat_id = val),
        ))
        .child(toggle_row(
            move || state.lang.get().t("启用 Webhook 通知", "Enable Webhook Alerts").to_string(),
            move || state.lang.get().t("支持 Slack / Discord / 飞书 / 钉钉 / 企业微信", "Supports Slack, Discord, Feishu, DingTalk, WeCom").to_string(),
            move || state.config_draft.get().webhook.enabled,
            move || {
                state
                    .config_draft
                    .update(|c| c.webhook.enabled = !c.webhook.enabled)
            },
        ))
        .child(setting_input_row(
            move || "Webhook URL".to_string(),
            move || state.lang.get().t("自定义回调地址（带 SSRF 防护）", "Custom callback URL with SSRF protection").to_string(),
            move || state.config_draft.get().webhook.url,
            move |val| state.config_draft.update(|c| c.webhook.url = val),
        ))
}

fn dock_tab(state: AppState) -> View {
    card_surface()
        .flex_col()
        .gap(px(14.0))
        .child(toggle_row(
            move || state.lang.get().t("启用子代理引擎 (Dock)", "Enable Subagent Dock Engine").to_string(),
            move || state.lang.get().t("允许向本机 Gemini.app 下放并发任务", "Allow offloading parallel tasks to local Gemini.app").to_string(),
            move || state.config_draft.get().dock.enabled,
            move || state.config_draft.update(|c| c.dock.enabled = !c.dock.enabled),
        ))
        .child(setting_row(
            move || state.lang.get().t("15 槽位溢出策略", "Slot Overflow Policy").to_string(),
            move || state.lang.get().t("超过并发上限时立即切回原生或排队", "Fallback to native immediately or queue when full").to_string(),
            segmented_track()
                .child(segmented_item(
                    move || state.lang.get().t("回退原生", "Fallback").to_string(),
                    move || state.config_draft.get().dock.slot_overflow_policy == "fallback",
                    move || {
                        state
                            .config_draft
                            .update(|c| c.dock.slot_overflow_policy = "fallback".to_string())
                    },
                ))
                .child(segmented_item(
                    move || state.lang.get().t("排队等待", "Queue").to_string(),
                    move || state.config_draft.get().dock.slot_overflow_policy == "queue",
                    move || {
                        state
                            .config_draft
                            .update(|c| c.dock.slot_overflow_policy = "queue".to_string())
                    },
                )),
        ))
        .child(toggle_row(
            move || state.lang.get().t("任务完成通知", "Notify on Task Completion").to_string(),
            move || state.lang.get().t("后台子代理任务完成时发出桌面提醒", "Alert when background subagent tasks finish").to_string(),
            move || state.config_draft.get().dock.notify_on_done,
            move || {
                state
                    .config_draft
                    .update(|c| c.dock.notify_on_done = !c.dock.notify_on_done)
            },
        ))
        .child(toggle_row(
            move || state.lang.get().t("自动重启异常任务", "Auto Restart Stalled Tasks").to_string(),
            move || state.lang.get().t("早期失联检测触发时自动恢复", "Automatically recover early-stalled tasks").to_string(),
            move || state.config_draft.get().dock.auto_restart,
            move || {
                state
                    .config_draft
                    .update(|c| c.dock.auto_restart = !c.dock.auto_restart)
            },
        ))
}

fn menubar_mode_pill(
    state: AppState,
    mode: &'static str,
    zh: &'static str,
    en: &'static str,
) -> View {
    segmented_item(
        move || state.lang.get().t(zh, en).to_string(),
        move || state.config_draft.get().desktop.menu_bar_mode == mode,
        move || {
            state
                .config_draft
                .update(|c| c.desktop.menu_bar_mode = mode.to_string())
        },
    )
}

fn hud_pos_pill(
    state: AppState,
    pos: &'static str,
    zh: &'static str,
    en: &'static str,
) -> View {
    segmented_item(
        move || state.lang.get().t(zh, en).to_string(),
        move || state.config_draft.get().cdp.hud_position == pos,
        move || {
            state
                .config_draft
                .update(|c| c.cdp.hud_position = pos.to_string())
        },
    )
}

fn setting_row(
    label: impl Fn() -> String + 'static,
    hint: impl Fn() -> String + 'static,
    control: impl IntoElement,
) -> View {
    view()
        .flex_row()
        .items_center()
        .justify_between()
        .gap(px(16.0))
        .py(px(10.0))
        .border_b_1()
        .border_b_color(move || theme().border)
        .child(
            view()
                .flex_1()
                .flex_col()
                .gap(px(2.0))
                .child(
                    text(label)
                        .text_size(px(13.0))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(move || theme().foreground),
                )
                .child(
                    text(hint)
                        .text_size(px(12.0))
                        .text_color(move || theme().muted_foreground),
                ),
        )
        .child(control)
}

fn setting_input_row(
    label: impl Fn() -> String + 'static,
    hint: impl Fn() -> String + 'static,
    value_fn: impl Fn() -> String + 'static,
    on_change_fn: impl Fn(String) + 'static,
) -> View {
    setting_row(
        label,
        hint,
        input()
            .w(px(240.0))
            .h(px(34.0))
            .px(px(10.0))
            .rounded(px(7.0))
            .bg(move || theme().input)
            .border_1()
            .border_color(move || theme().border)
            .text_size(px(13.0))
            .text_color(move || theme().foreground)
            .value(value_fn)
            .on_change(move |v: &str| on_change_fn(v.to_string())),
    )
}
