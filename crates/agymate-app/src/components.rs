//! Reusable Tone UI v1.3 primitives built on `nsh-core` and `nsh-base::theme()`.
//! Design discipline:
//! - Solid-first paper surfaces, whitespace over nested borders
//! - Single primary CTA per screen; 90/9/1 color restraint; zero glow
//! - Font weights strictly 400 / 500 / 600; body text >= 12px; tabular-nums for metrics

use crate::theme_tokens::{
    tone_ai, tone_ai_ink, tone_ai_soft, tone_bg_recessed, tone_danger, tone_danger_ink,
    tone_danger_soft, tone_success, tone_success_ink, tone_success_soft, tone_warning,
    tone_warning_ink, tone_warning_soft,
};
use nsh_base::theme;
use nsh_core::prelude::*;

/// Semantic color tone for status pills, progress bars, and feedback surfaces.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SemanticTone {
    Neutral,
    Success,
    Warning,
    Danger,
    Ai,
}

impl SemanticTone {
    pub fn fg(self) -> AdaptiveColor {
        match self {
            Self::Neutral => theme().muted_foreground,
            Self::Success => tone_success_ink(),
            Self::Warning => tone_warning_ink(),
            Self::Danger => tone_danger_ink(),
            Self::Ai => tone_ai_ink(),
        }
    }

    pub fn bg_soft(self) -> AdaptiveColor {
        match self {
            Self::Neutral => tone_bg_recessed(),
            Self::Success => tone_success_soft(),
            Self::Warning => tone_warning_soft(),
            Self::Danger => tone_danger_soft(),
            Self::Ai => tone_ai_soft(),
        }
    }

    pub fn fill(self) -> AdaptiveColor {
        match self {
            Self::Neutral => theme().primary,
            Self::Success => tone_success(),
            Self::Warning => tone_warning(),
            Self::Danger => tone_danger(),
            Self::Ai => tone_ai(),
        }
    }
}

/// Standard solid paper card surface (`theme().card` + 1px hairline border + 10px radius).
pub fn card_surface() -> View {
    view()
        .bg(move || theme().card)
        .border_1()
        .border_color(move || theme().border)
        .rounded(px(10.0))
        .p(px(16.0))
}

/// Top header bar for every view: concise title on the left, optional actions on the right.
pub fn page_header(
    title: impl Fn() -> String + 'static,
    right: impl IntoElement,
) -> View {
    view()
        .flex_row()
        .items_center()
        .justify_between()
        .gap(px(12.0))
        .pb(px(14.0))
        .border_b_1()
        .border_b_color(move || theme().border)
        .child(
            text(title)
                .text_size(px(20.0))
                .font_weight(FontWeight::SEMIBOLD)
                .text_color(move || theme().foreground),
        )
        .child(right)
}

/// Section subheading with optional tabular count/metadata.
pub fn section_heading(
    title: impl Fn() -> String + 'static,
    meta: impl Fn() -> String + 'static,
) -> View {
    view()
        .flex_row()
        .items_center()
        .justify_between()
        .gap(px(8.0))
        .child(
            text(title)
                .text_size(px(14.0))
                .font_weight(FontWeight::SEMIBOLD)
                .text_color(move || theme().foreground),
        )
        .child(
            text(meta)
                .text_size(px(12.0))
                .font_weight(FontWeight::NORMAL)
                .tabular_nums()
                .text_color(move || theme().muted_foreground),
        )
}

/// Compact KPI metric tile with tabular numerals and optional secondary hint.
pub fn kpi_card(
    label: impl Fn() -> String + 'static,
    value: impl Fn() -> String + 'static,
    subtext: impl Fn() -> String + 'static,
    tone: SemanticTone,
) -> View {
    card_surface()
        .flex_1()
        .min_w(px(180.0))
        .flex_col()
        .gap(px(6.0))
        .child(
            text(label)
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().muted_foreground),
        )
        .child(
            text(value)
                .text_size(px(22.0))
                .font_weight(FontWeight::SEMIBOLD)
                .tabular_nums()
                .text_color(move || match tone {
                    SemanticTone::Neutral => theme().foreground,
                    other => other.fg(),
                }),
        )
        .child(
            text(subtext)
                .text_size(px(12.0))
                .tabular_nums()
                .text_color(move || theme().muted_foreground),
        )
}

/// Restrained semantic status badge (pill radius, 12px medium text, zero glow).
pub fn status_badge(label: impl Into<String>, tone: SemanticTone) -> View {
    let text_str = label.into();
    view()
        .px(px(8.0))
        .py(px(3.0))
        .rounded_full()
        .bg(move || tone.bg_soft())
        .child(
            text(text_str)
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .tabular_nums()
                .text_color(move || tone.fg()),
        )
}

/// Reactive semantic status badge.
pub fn status_badge_reactive(
    label: impl Fn() -> String + 'static,
    tone_fn: impl Fn() -> SemanticTone + Copy + 'static,
) -> View {
    view()
        .px(px(8.0))
        .py(px(3.0))
        .rounded_full()
        .bg(move || tone_fn().bg_soft())
        .child(
            text(label)
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .tabular_nums()
                .text_color(move || tone_fn().fg()),
        )
}

/// Primary CTA button (maximum one per screen per Tone UI P0-05).
pub fn primary_button(
    label: impl Fn() -> String + 'static,
    on_press: impl Fn() + 'static,
) -> View {
    view()
        .px(px(14.0))
        .py(px(8.0))
        .rounded(px(8.0))
        .bg(move || theme().primary)
        .cursor_pointer()
        .hover(|s| s.opacity(0.9))
        .active(|s| s.opacity(0.75))
        .on_press(on_press)
        .child(
            text(label)
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().primary_foreground),
        )
}

/// Secondary hairline button for non-primary actions.
pub fn secondary_button(
    label: impl Fn() -> String + 'static,
    on_press: impl Fn() + 'static,
) -> View {
    view()
        .px(px(12.0))
        .py(px(7.0))
        .rounded(px(8.0))
        .bg(move || theme().card)
        .border_1()
        .border_color(move || theme().border)
        .cursor_pointer()
        .hover(|s| s.bg(theme().accent))
        .active(|s| s.opacity(0.75))
        .on_press(on_press)
        .child(
            text(label)
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().foreground),
        )
}

/// Compact inline action button for dense table/list rows.
pub fn row_action_button(
    label: impl Into<String>,
    on_press: impl Fn() + 'static,
) -> View {
    let text_str = label.into();
    view()
        .px(px(9.0))
        .py(px(5.0))
        .rounded(px(6.0))
        .bg(move || theme().secondary)
        .border_1()
        .border_color(move || theme().border)
        .cursor_pointer()
        .hover(|s| s.bg(theme().accent))
        .active(|s| s.opacity(0.75))
        .on_press(on_press)
        .child(
            text(text_str)
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().foreground),
        )
}

/// Destructive button (for explicit irreversible actions).
pub fn danger_button(
    label: impl Fn() -> String + 'static,
    on_press: impl Fn() + 'static,
) -> View {
    view()
        .px(px(14.0))
        .py(px(8.0))
        .rounded(px(8.0))
        .bg(tone_danger)
        .cursor_pointer()
        .hover(|s| s.opacity(0.9))
        .active(|s| s.opacity(0.75))
        .on_press(on_press)
        .child(
            text(label)
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().primary_foreground),
        )
}

/// Segmented control pill item (for tabs, time presets, offload mode, etc.).
pub fn segmented_item(
    label: impl Fn() -> String + 'static,
    active: impl Fn() -> bool + Copy + 'static,
    on_press: impl Fn() + 'static,
) -> View {
    view()
        .px(px(11.0))
        .py(px(6.0))
        .rounded(px(6.0))
        .cursor_pointer()
        .bg(move || {
            if active() {
                theme().card
            } else {
                AdaptiveColor::TRANSPARENT
            }
        })
        .border_1()
        .border_color(move || {
            if active() {
                theme().border
            } else {
                AdaptiveColor::TRANSPARENT
            }
        })
        .on_press(on_press)
        .child(
            text(label)
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || {
                    if active() {
                        theme().foreground
                    } else {
                        theme().muted_foreground
                    }
                }),
        )
}

/// Segmented control track container.
pub fn segmented_track() -> View {
    view()
        .flex_row()
        .items_center()
        .gap(px(2.0))
        .p(px(3.0))
        .rounded(px(8.0))
        .bg(tone_bg_recessed)
}

/// Clean horizontal progress bar (`0.0..=100.0`).
pub fn progress_bar(pct: f64, tone: SemanticTone) -> View {
    let clamped = (pct.clamp(0.0, 100.0) / 100.0) as f32;
    view()
        .w_full()
        .h(px(6.0))
        .rounded_full()
        .overflow_hidden()
        .bg(tone_bg_recessed)
        .child(
            view()
                .h_full()
                .w(relative(clamped))
                .rounded_full()
                .bg(move || tone.fill()),
        )
}

/// Setting toggle row with clear label, hint, and crisp binary pill switch.
pub fn toggle_row(
    label: impl Fn() -> String + 'static,
    hint: impl Fn() -> String + 'static,
    checked: impl Fn() -> bool + Copy + 'static,
    on_toggle: impl Fn() + 'static,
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
        .child(
            view()
                .w(px(40.0))
                .h(px(22.0))
                .p(px(2.0))
                .rounded_full()
                .cursor_pointer()
                .flex_row()
                .items_center()
                .bg(move || {
                    if checked() {
                        tone_success()
                    } else {
                        theme().border
                    }
                })
                .on_press(on_toggle)
                .child(
                    view()
                        .w(px(18.0))
                        .h(px(18.0))
                        .rounded_full()
                        .bg(move || theme().card)
                        .ml(move || if checked() { px(18.0) } else { px(0.0) }),
                ),
        )
}

/// Human-readable empty state with clear next step (Tone UI P1-10).
pub fn empty_state(
    title: impl Fn() -> String + 'static,
    hint: impl Fn() -> String + 'static,
) -> View {
    card_surface()
        .py(px(28.0))
        .items_center()
        .justify_center()
        .flex_col()
        .gap(px(6.0))
        .child(
            text(title)
                .text_size(px(14.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(move || theme().foreground),
        )
        .child(
            text(hint)
                .text_size(px(12.0))
                .text_color(move || theme().muted_foreground),
        )
}
