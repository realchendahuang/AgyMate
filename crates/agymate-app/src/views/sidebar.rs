//! Left navigation sidebar following Tone UI v1.3:
//! Brand mark (`AgyMate` + `#e54d2e` dot + Hub status pill) ->
//! Workspace (4 core views) -> Operations (2 tools) -> Footer (`Settings`, `⌘K`, `中文/EN`, `+ New Profile`).

use crate::i18n::Copy;
use crate::state::{ActiveView, AppState};
use crate::theme_tokens::{
    tone_brand_dot, tone_danger_ink, tone_danger_soft, tone_ink_faint, tone_success_ink,
    tone_success_soft,
};
use nsh_base::theme;
use nsh_core::prelude::*;

pub fn sidebar_view(state: AppState) -> View {
    view()
        .w(px(224.0))
        .h_full()
        .flex_shrink_0()
        .bg(move || theme().sidebar)
        .border_r_1()
        .border_r_color(move || theme().sidebar_border)
        .flex_col()
        .justify_between()
        .p(px(14.0))
        .child(
            view()
                .flex_col()
                .gap(px(18.0))
                // Brand header
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .px(px(6.0))
                        .pt(px(2.0))
                        .child(
                            view()
                                .flex_row()
                                .items_center()
                                .gap(px(8.0))
                                .child(
                                    view()
                                        .w(px(9.0))
                                        .h(px(9.0))
                                        .rounded_full()
                                        .bg(tone_brand_dot),
                                )
                                .child(
                                    text("AgyMate")
                                        .text_size(px(15.0))
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .text_color(move || theme().sidebar_foreground),
                                ),
                        )
                        .child(
                            view()
                                .px(px(7.0))
                                .py(px(2.0))
                                .rounded_full()
                                .bg(move || {
                                    if state.hub_online.get() {
                                        tone_success_soft()
                                    } else {
                                        tone_danger_soft()
                                    }
                                })
                                .child(
                                    text(move || {
                                        let lang = state.lang.get();
                                        if state.hub_online.get() {
                                            Copy::hub_online(lang).to_string()
                                        } else {
                                            Copy::hub_offline(lang).to_string()
                                        }
                                    })
                                    .text_size(px(12.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(move || {
                                        if state.hub_online.get() {
                                            tone_success_ink()
                                        } else {
                                            tone_danger_ink()
                                        }
                                    }),
                                ),
                        ),
                )
                // Workspace group (4 core views)
                .child(
                    view()
                        .flex_col()
                        .gap(px(3.0))
                        .child(nav_group_label(move || {
                            Copy::nav_workspace(state.lang.get()).to_string()
                        }))
                        .child(nav_item(
                            state,
                            ActiveView::Overview,
                            "nav-overview",
                            move || Copy::nav_overview(state.lang.get()).to_string(),
                            "⌘1",
                        ))
                        .child(nav_item(
                            state,
                            ActiveView::Telemetry,
                            "nav-telemetry",
                            move || Copy::nav_telemetry(state.lang.get()).to_string(),
                            "⌘2",
                        ))
                        .child(nav_item(
                            state,
                            ActiveView::Sessions,
                            "nav-sessions",
                            move || Copy::nav_sessions(state.lang.get()).to_string(),
                            "⌘3",
                        ))
                        .child(nav_item(
                            state,
                            ActiveView::Dock,
                            "nav-dock",
                            move || Copy::nav_dock(state.lang.get()).to_string(),
                            "⌘4",
                        )),
                )
                // Operations group (2 ops tools)
                .child(
                    view()
                        .flex_col()
                        .gap(px(3.0))
                        .child(nav_group_label(move || {
                            Copy::nav_ops(state.lang.get()).to_string()
                        }))
                        .child(nav_item(
                            state,
                            ActiveView::Doctor,
                            "nav-doctor",
                            move || Copy::nav_doctor(state.lang.get()).to_string(),
                            "⌘5",
                        ))
                        .child(nav_item(
                            state,
                            ActiveView::Storage,
                            "nav-storage",
                            move || Copy::nav_storage(state.lang.get()).to_string(),
                            "⌘6",
                        )),
                ),
        )
        // Footer controls
        .child(
            view()
                .flex_col()
                .gap(px(6.0))
                .pt(px(12.0))
                .border_t_1()
                .border_t_color(move || theme().sidebar_border)
                .child(nav_item(
                    state,
                    ActiveView::Settings,
                    "nav-settings",
                    move || Copy::nav_settings(state.lang.get()).to_string(),
                    "⌘7",
                ))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .gap(px(6.0))
                        .child(
                            view()
                                .flex_1()
                                .test_id("btn-cmd-k")
                                .px(px(10.0))
                                .py(px(7.0))
                                .rounded(px(8.0))
                                .bg(move || theme().card)
                                .border_1()
                                .border_color(move || theme().border)
                                .cursor_pointer()
                                .hover(|s| s.bg(theme().sidebar_accent))
                                .on_press(move || state.cmd_palette_open.set(true))
                                .child(
                                    text(move || Copy::cmd_k_label(state.lang.get()).to_string())
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().muted_foreground),
                                ),
                        )
                        .child(
                            view()
                                .test_id("btn-lang-toggle")
                                .px(px(10.0))
                                .py(px(7.0))
                                .rounded(px(8.0))
                                .bg(move || theme().card)
                                .border_1()
                                .border_color(move || theme().border)
                                .cursor_pointer()
                                .hover(|s| s.bg(theme().sidebar_accent))
                                .on_press(move || state.lang.update(|l| *l = l.toggle()))
                                .child(
                                    text(move || Copy::lang_toggle(state.lang.get()).to_string())
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().foreground),
                                ),
                        ),
                )
                .child(
                    view()
                        .test_id("btn-new-profile")
                        .w_full()
                        .px(px(12.0))
                        .py(px(8.0))
                        .rounded(px(8.0))
                        .bg(move || theme().sidebar_primary)
                        .cursor_pointer()
                        .items_center()
                        .justify_center()
                        .hover(|s| s.opacity(0.9))
                        .active(|s| s.opacity(0.75))
                        .on_press(move || state.create_modal_open.set(true))
                        .child(
                            text(move || Copy::new_profile(state.lang.get()).to_string())
                                .text_size(px(13.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(move || theme().sidebar_primary_foreground),
                        ),
                ),
        )
}

fn nav_group_label(label: impl Fn() -> String + 'static) -> View {
    view().px(px(8.0)).pb(px(4.0)).child(
        text(label)
            .text_size(px(12.0))
            .font_weight(FontWeight::MEDIUM)
            .text_color(tone_ink_faint),
    )
}

fn nav_item(
    state: AppState,
    target: ActiveView,
    tid: &'static str,
    label: impl Fn() -> String + 'static,
    shortcut: &'static str,
) -> View {
    view()
        .test_id(tid)
        .flex_row()
        .items_center()
        .justify_between()
        .px(px(10.0))
        .py(px(8.0))
        .rounded(px(8.0))
        .cursor_pointer()
        .bg(move || {
            if state.active_view.get() == target {
                theme().sidebar_accent
            } else {
                AdaptiveColor::TRANSPARENT
            }
        })
        .hover(|s| s.bg(theme().sidebar_accent))
        .on_press(move || state.navigate(target))
        .child(
            text(label)
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || {
                    if state.active_view.get() == target {
                        theme().sidebar_accent_foreground
                    } else {
                        theme().muted_foreground
                    }
                }),
        )
        .child(
            text(shortcut)
                .text_size(px(12.0))
                .tabular_nums()
                .text_color(tone_ink_faint),
        )
}
