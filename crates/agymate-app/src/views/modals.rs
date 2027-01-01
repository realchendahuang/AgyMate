//! Modal overlays:
//! 1. `⌘K` Command Palette (fuzzy filter across all 7 views + quick actions + Escape)
//! 2. Create Isolated Profile Dialog

use crate::components::{primary_button, secondary_button, segmented_item, segmented_track};
use crate::data::{create_profile, refresh_all};
use crate::i18n::Copy;
use crate::state::{ActiveView, AppState};
use nsh_base::theme;
use nsh_core::element::input;
use nsh_core::prelude::*;

struct CmdItem {
    id: &'static str,
    zh: &'static str,
    en: &'static str,
    keywords: &'static str,
    action: CmdAction,
}

#[derive(Clone, Copy)]
enum CmdAction {
    View(ActiveView),
    Refresh,
    ToggleLang,
    NewProfile,
}

const COMMANDS: &[CmdItem] = &[
    CmdItem {
        id: "cmd-overview",
        zh: "前往：总览",
        en: "Go to: Overview",
        keywords: "overview zonglan kpi quota",
        action: CmdAction::View(ActiveView::Overview),
    },
    CmdItem {
        id: "cmd-telemetry",
        zh: "前往：账单",
        en: "Go to: Billing",
        keywords: "billing telemetry zhangdan cost token",
        action: CmdAction::View(ActiveView::Telemetry),
    },
    CmdItem {
        id: "cmd-sessions",
        zh: "前往：会话",
        en: "Go to: Sessions",
        keywords: "sessions huihua search history",
        action: CmdAction::View(ActiveView::Sessions),
    },
    CmdItem {
        id: "cmd-dock",
        zh: "前往：子代理",
        en: "Go to: Subagents",
        keywords: "dock subagents swarm guardian skills zidaili",
        action: CmdAction::View(ActiveView::Dock),
    },
    CmdItem {
        id: "cmd-doctor",
        zh: "前往：体检",
        en: "Go to: Doctor",
        keywords: "doctor health fix tijian",
        action: CmdAction::View(ActiveView::Doctor),
    },
    CmdItem {
        id: "cmd-storage",
        zh: "前往：缓存",
        en: "Go to: Storage",
        keywords: "storage cache clean huancun",
        action: CmdAction::View(ActiveView::Storage),
    },
    CmdItem {
        id: "cmd-settings",
        zh: "前往：设置",
        en: "Go to: Settings",
        keywords: "settings config shezhi",
        action: CmdAction::View(ActiveView::Settings),
    },
    CmdItem {
        id: "cmd-refresh",
        zh: "操作：刷新全部数据",
        en: "Action: Refresh All Data",
        keywords: "refresh reload sync shuaxin",
        action: CmdAction::Refresh,
    },
    CmdItem {
        id: "cmd-lang",
        zh: "操作：切换语言 (中文 / English)",
        en: "Action: Switch Language (English / 中文)",
        keywords: "language lang zh en yuyan",
        action: CmdAction::ToggleLang,
    },
    CmdItem {
        id: "cmd-new-profile",
        zh: "操作：新建隔离实例",
        en: "Action: Create New Profile",
        keywords: "new profile create instance xinjian",
        action: CmdAction::NewProfile,
    },
];

pub fn command_palette_region(state: AppState) -> AnyElement {
    when(
        move || state.cmd_palette_open.get(),
        move || command_palette_modal(state),
    )
    .into_element()
}

pub fn create_profile_region(state: AppState) -> AnyElement {
    when(
        move || state.create_modal_open.get(),
        move || create_profile_modal(state),
    )
    .into_element()
}

fn command_palette_modal(state: AppState) -> View {
    view()
        .test_id("cmd-palette-modal")
        .absolute()
        .inset(px(0.0))
        .z_index(100)
        .bg(rgba(0x0000_0055))
        .items_center()
        .pt(px(88.0))
        .child(
            view()
                .w(px(520.0))
                .max_w(relative(0.9))
                .rounded(px(12.0))
                .bg(move || theme().popover)
                .border_1()
                .border_color(move || theme().border)
                .shadow_lg()
                .overflow_hidden()
                .flex_col()
                // Search header
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .gap(px(8.0))
                        .px(px(14.0))
                        .py(px(10.0))
                        .border_b_1()
                        .border_b_color(move || theme().border)
                        .child(
                            input()
                                .test_id("cmd-palette-input")
                                .flex_1()
                                .h(px(34.0))
                                .text_size(px(14.0))
                                .text_color(move || theme().popover_foreground)
                                .value(move || state.cmd_query.get())
                                .placeholder(move || {
                                    state
                                        .lang
                                        .get()
                                        .t("输入视图名称或命令… (Esc 关闭)", "Type a view or command… (Esc to close)")
                                        .to_string()
                                })
                                .auto_focus(true)
                                .on_change(move |v: &str| state.cmd_query.set(v.to_string()))
                                .on_key_press(move |k: &str| {
                                    if k.eq_ignore_ascii_case("Escape") {
                                        state.cmd_palette_open.set(false);
                                        state.cmd_query.set(String::new());
                                    }
                                }),
                        )
                        .child(secondary_button(
                            move || Copy::close(state.lang.get()).to_string(),
                            move || {
                                state.cmd_palette_open.set(false);
                                state.cmd_query.set(String::new());
                            },
                        )),
                )
                // Filtered results list
                .child(dynamic(move || {
                    let q = state.cmd_query.get().trim().to_ascii_lowercase();
                    let lang = state.lang.get();
                    let mut list = view().flex_col().p(px(6.0)).gap(px(2.0));
                    let mut matched = 0_usize;

                    for item in COMMANDS {
                        let label = lang.t(item.zh, item.en);
                        let matches = q.is_empty()
                            || label.to_ascii_lowercase().contains(&q)
                            || item.keywords.contains(&q);
                        if !matches {
                            continue;
                        }
                        matched += 1;
                        let act = item.action;
                        list = list.child(
                            view()
                                .test_id(item.id)
                                .px(px(10.0))
                                .py(px(8.0))
                                .rounded(px(7.0))
                                .cursor_pointer()
                                .hover(|s| s.bg(theme().accent))
                                .on_press(move || {
                                    state.cmd_palette_open.set(false);
                                    state.cmd_query.set(String::new());
                                    match act {
                                        CmdAction::View(v) => state.active_view.set(v),
                                        CmdAction::Refresh => refresh_all(state),
                                        CmdAction::ToggleLang => {
                                            state.lang.update(|l| *l = l.toggle())
                                        }
                                        CmdAction::NewProfile => {
                                            state.create_modal_open.set(true)
                                        }
                                    }
                                })
                                .child(
                                    text(label)
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().popover_foreground),
                                ),
                        );
                    }

                    if matched == 0 {
                        list = list.child(
                            view().p(px(16.0)).items_center().child(
                                text(lang.t("未找到匹配命令", "No matching commands"))
                                    .text_size(px(13.0))
                                    .text_color(move || theme().muted_foreground),
                            ),
                        );
                    }
                    list
                })),
        )
}

fn create_profile_modal(state: AppState) -> View {
    view()
        .test_id("create-profile-modal")
        .absolute()
        .inset(px(0.0))
        .z_index(100)
        .bg(rgba(0x0000_0055))
        .items_center()
        .justify_center()
        .child(
            view()
                .w(px(440.0))
                .max_w(relative(0.9))
                .p(px(20.0))
                .rounded(px(12.0))
                .bg(move || theme().popover)
                .border_1()
                .border_color(move || theme().border)
                .shadow_lg()
                .flex_col()
                .gap(px(14.0))
                .child(
                    text(move || {
                        state
                            .lang
                            .get()
                            .t("新建隔离沙盒实例", "Create Isolated Profile")
                            .to_string()
                    })
                    .text_size(px(16.0))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(move || theme().popover_foreground),
                )
                .child(
                    view()
                        .flex_col()
                        .gap(px(6.0))
                        .child(
                            text(move || state.lang.get().t("实例名称", "Profile Name").to_string())
                                .text_size(px(12.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(move || theme().muted_foreground),
                        )
                        .child(
                            input()
                                .test_id("create-profile-name-input")
                                .w_full()
                                .h(px(36.0))
                                .px(px(10.0))
                                .rounded(px(8.0))
                                .bg(move || theme().input)
                                .border_1()
                                .border_color(move || theme().border)
                                .text_size(px(14.0))
                                .text_color(move || theme().foreground)
                                .value(move || state.new_profile_name.get())
                                .placeholder(move || {
                                    state
                                        .lang
                                        .get()
                                        .t("例如：work 或 team-b", "e.g. work or team-b")
                                        .to_string()
                                })
                                .on_change(move |v: &str| state.new_profile_name.set(v.to_string()))
                                .on_key_press(move |k: &str| {
                                    if k.eq_ignore_ascii_case("Escape") {
                                        state.create_modal_open.set(false);
                                    }
                                }),
                        ),
                )
                .child(
                    view()
                        .flex_col()
                        .gap(px(6.0))
                        .child(
                            text(move || {
                                state
                                    .lang
                                    .get()
                                    .t("符号链接隔离策略", "Symlink Isolation Policy")
                                    .to_string()
                            })
                            .text_size(px(12.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(move || theme().muted_foreground),
                        )
                        .child(
                            segmented_track()
                                .child(symlink_pill(state, "minimal", "最小共享 (推荐)", "Minimal"))
                                .child(symlink_pill(state, "full", "完整共享", "Full"))
                                .child(symlink_pill(state, "none", "完全隔离", "None")),
                        ),
                )
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .justify_end()
                        .gap(px(8.0))
                        .pt(px(6.0))
                        .child(secondary_button(
                            move || Copy::cancel(state.lang.get()).to_string(),
                            move || state.create_modal_open.set(false),
                        ))
                        .child(primary_button(
                            move || state.lang.get().t("创建实例", "Create Profile").to_string(),
                            move || {
                                create_profile(
                                    state,
                                    state.new_profile_name.get_untracked(),
                                    state.new_profile_symlink.get_untracked(),
                                );
                            },
                        )),
                ),
        )
}

fn symlink_pill(state: AppState, policy: &'static str, zh: &'static str, en: &'static str) -> View {
    segmented_item(
        move || state.lang.get().t(zh, en).to_string(),
        move || state.new_profile_symlink.get() == policy,
        move || state.new_profile_symlink.set(policy.to_string()),
    )
}
