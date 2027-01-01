//! Tone UI v1.3 Radix Sand Light/Dark theme token helpers backed by `theme.json`
//! and `nsh_base::theme()`.

use nsh_base::theme;
use nsh_core::prelude::*;

/// Embedded Tone UI Radix Sand light/dark theme tokens.
pub const THEME_JSON: &str = include_str!("../theme.json");

/// Installs `theme.json` into NSH's reactive token store.
pub fn apply_tone_theme() {
    if let Ok(tokens) = nsh_base::tokens_of(Some(THEME_JSON)) {
        set_tokens(tokens);
    }
}

fn color_token(name: &str, light_hex: u32, dark_hex: u32) -> AdaptiveColor {
    theme()
        .color(name)
        .unwrap_or_else(|| AdaptiveColor::new(rgb(light_hex), rgb(dark_hex)))
}

pub fn tone_bg_recessed() -> AdaptiveColor {
    color_token("tone-bg-recessed", 0xeeeeea, 0x131312)
}

pub fn tone_ink_faint() -> AdaptiveColor {
    color_token("tone-ink-faint", 0x63625d, 0x929088)
}

pub fn tone_border_strong() -> AdaptiveColor {
    color_token("tone-border-strong", 0xd2d1cb, 0x43423d)
}

pub fn tone_success() -> AdaptiveColor {
    color_token("tone-success", 0x1a7e64, 0x17785e)
}

pub fn tone_success_ink() -> AdaptiveColor {
    color_token("tone-success-ink", 0x156f57, 0x1fd8a4)
}

pub fn tone_success_soft() -> AdaptiveColor {
    color_token("tone-success-soft", 0xeef8f3, 0x122620)
}

pub fn tone_warning() -> AdaptiveColor {
    color_token("tone-warning", 0xd99b18, 0xffc53d)
}

pub fn tone_warning_ink() -> AdaptiveColor {
    color_token("tone-warning-ink", 0x8a4f00, 0xffca16)
}

pub fn tone_warning_soft() -> AdaptiveColor {
    color_token("tone-warning-soft", 0xfcf8e3, 0x282112)
}

pub fn tone_danger() -> AdaptiveColor {
    color_token("tone-danger", 0xce2d32, 0xc6292e)
}

pub fn tone_danger_ink() -> AdaptiveColor {
    color_token("tone-danger-ink", 0xbf2328, 0xff9592)
}

pub fn tone_danger_soft() -> AdaptiveColor {
    color_token("tone-danger-soft", 0xfdf1f2, 0x2c1516)
}

pub fn tone_ai() -> AdaptiveColor {
    color_token("tone-ai", 0x5b5bd6, 0x5858d2)
}

pub fn tone_ai_ink() -> AdaptiveColor {
    color_token("tone-ai-ink", 0x524ec2, 0xb1a9ff)
}

pub fn tone_ai_soft() -> AdaptiveColor {
    color_token("tone-ai-soft", 0xf4f4fd, 0x1b1a30)
}

pub fn tone_brand_dot() -> AdaptiveColor {
    color_token("tone-brand-dot", 0xe54d2e, 0xe54d2e)
}
