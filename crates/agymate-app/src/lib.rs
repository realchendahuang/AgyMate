//! Pure Rust + NSH 0.12 native desktop application crate for AgyMate.
//!
//! Exports `App` as the root component and registers `#[native_module("agymate/native")]`.

pub mod components;
pub mod data;
pub mod desktop;
pub mod i18n;
pub mod state;
pub mod theme_tokens;
pub mod views;

use crate::data::refresh_all;
use crate::state::{ActiveView, AppState};
use crate::theme_tokens::{
    apply_tone_theme, tone_danger_ink, tone_danger_soft, tone_success_ink, tone_success_soft,
};
use nsh_base::theme;
use nsh_core::element::desktop::{current_window, window as app_window};
use nsh_core::prelude::*;
use std::time::Duration;

/// Native module registration (`agymate/native`).
#[native_module("agymate/native")]
fn native(registry: &mut Registry) {
    registry.register::<App>();
}

/// Root NSH application component for AgyMate desktop.
#[component]
pub fn App() -> impl IntoElement {
    apply_tone_theme();

    let state = AppState::new();
    provide_context(state);

    // Keyboard shortcuts: Cmd/Ctrl+K, Escape, Cmd/Ctrl+1..7, Cmd/Ctrl+R
    let global_always = KeyOptions {
        scope: KeyScope::App,
        when: nsh_core::keymap::When::Always,
        ..Default::default()
    };
    on_key_with("mod+k", global_always, move |_| {
        state.cmd_palette_open.update(|v| *v = !*v);
    });
    on_key_with("escape", global_always, move |_| {
        state.close_modals();
    });
    on_key_with("mod+1", global_always, move |_| state.navigate(ActiveView::Overview));
    on_key_with("mod+2", global_always, move |_| state.navigate(ActiveView::Telemetry));
    on_key_with("mod+3", global_always, move |_| state.navigate(ActiveView::Sessions));
    on_key_with("mod+4", global_always, move |_| state.navigate(ActiveView::Dock));
    on_key_with("mod+5", global_always, move |_| state.navigate(ActiveView::Doctor));
    on_key_with("mod+6", global_always, move |_| state.navigate(ActiveView::Storage));
    on_key_with("mod+7", global_always, move |_| state.navigate(ActiveView::Settings));
    on_key_with("mod+r", global_always, move |_| refresh_all(state));

    // Periodic background refresh (only starts after initial render; gracefully offline-safe).
    let poll_sec = state.config_draft.get_untracked().poll_interval_sec.clamp(5, 120);
    set_interval(Duration::from_secs(poll_sec), move || {
        refresh_all(state);
    });

    // Kick off initial non-blocking Hub refresh shortly after mount.
    set_timeout(Duration::from_millis(80), move || {
        refresh_all(state);
    });

    let content = move || {
        let win = current_window();
        desktop::setup_desktop(state, Some(win));

        view()
            .flex_1()
            .size_full()
            .flex_row()
            .bg(move || theme().background)
            .text_color(move || theme().foreground)
            // Left Sidebar
            .child(views::sidebar::sidebar_view(state))
            // Main Content Scroll Area
            .child(
                scroll()
                    .flex_1()
                    .h_full()
                    .child(
                        view()
                            .w_full()
                            .max_w(px(1160.0))
                            .p(px(24.0))
                            .child(dynamic(move || match state.active_view.get() {
                                ActiveView::Overview => views::overview::overview_view(state),
                                ActiveView::Telemetry => views::telemetry::telemetry_view(state),
                                ActiveView::Sessions => views::sessions::sessions_view(state),
                                ActiveView::Dock => views::dock::dock_view(state),
                                ActiveView::Doctor => views::doctor::doctor_view(state),
                                ActiveView::Storage => views::storage::storage_view(state),
                                ActiveView::Settings => views::settings::settings_view(state),
                            })),
                    ),
            )
            // Transient Toast Feedback
            .child(dynamic(move || {
                state.toast.get().map(|toast| {
                    let is_err = toast.is_error;
                    view()
                        .absolute()
                        .bottom(px(18.0))
                        .right(px(20.0))
                        .z_index(120)
                        .px(px(14.0))
                        .py(px(9.0))
                        .rounded(px(8.0))
                        .border_1()
                        .border_color(move || theme().border)
                        .bg(move || {
                            if is_err {
                                tone_danger_soft()
                            } else {
                                tone_success_soft()
                            }
                        })
                        .cursor_pointer()
                        .on_press(move || state.toast.set(None))
                        .child(
                            text(toast.text)
                                .text_size(px(13.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(move || {
                                    if is_err {
                                        tone_danger_ink()
                                    } else {
                                        tone_success_ink()
                                    }
                                }),
                        )
                })
            }))
            // Modal Overlays (⌘K Command Palette & Create Profile Dialog)
            .child(views::modals::command_palette_region(state))
            .child(views::modals::create_profile_region(state))
    };

    app_window()
        .id("main")
        .title("AgyMate")
        .default_size(size(px(1240.0), px(820.0)))
        .content(content)
}
