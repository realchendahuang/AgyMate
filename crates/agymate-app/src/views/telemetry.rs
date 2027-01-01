//! Billing / Telemetry view (`账单`):
//! Preset pills (`今日`/`24h`/`7天`/`30天`/`全部`), Pricing mode (`std`/`promo`), Currency (`USD`/`CNY`),
//! Summary KPIs, Model breakdown bars, Workspace cost table, and 12-week Activity Heatmap grid.

use crate::components::{
    SemanticTone, card_surface, empty_state, kpi_card, page_header, progress_bar, section_heading,
    segmented_item, segmented_track,
};
use crate::data::{fmt_cost, fmt_tokens, refresh_telemetry};
use crate::i18n::{Copy, Lang};
use crate::state::{AppState, Currency, PricingMode, TelemetryPreset};
use crate::theme_tokens::{tone_bg_recessed, tone_success, tone_success_soft};
use nsh_base::theme;
use nsh_core::prelude::*;

pub fn telemetry_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(18.0))
        .child(page_header(
            move || Copy::nav_telemetry(state.lang.get()).to_string(),
            view()
                .flex_row()
                .items_center()
                .gap(px(8.0))
                // Currency toggle
                .child(
                    segmented_track()
                        .child(segmented_item(
                            || "USD".to_string(),
                            move || state.currency.get() == Currency::Usd,
                            move || state.currency.set(Currency::Usd),
                        ))
                        .child(segmented_item(
                            || "CNY".to_string(),
                            move || state.currency.get() == Currency::Cny,
                            move || state.currency.set(Currency::Cny),
                        )),
                )
                // Pricing mode toggle
                .child(
                    segmented_track()
                        .child(segmented_item(
                            move || Copy::pricing_std(state.lang.get()).to_string(),
                            move || state.pricing_mode.get() == PricingMode::Std,
                            move || {
                                state.pricing_mode.set(PricingMode::Std);
                                refresh_telemetry(
                                    state,
                                    state.telemetry_preset.get_untracked(),
                                    PricingMode::Std,
                                );
                            },
                        ))
                        .child(segmented_item(
                            move || Copy::pricing_promo(state.lang.get()).to_string(),
                            move || state.pricing_mode.get() == PricingMode::Promo,
                            move || {
                                state.pricing_mode.set(PricingMode::Promo);
                                refresh_telemetry(
                                    state,
                                    state.telemetry_preset.get_untracked(),
                                    PricingMode::Promo,
                                );
                            },
                        )),
                ),
        ))
        // Time preset pills row
        .child(
            view().flex_row().items_center().child(
                segmented_track()
                    .child(preset_pill(state, TelemetryPreset::Today, Copy::preset_today))
                    .child(preset_pill(state, TelemetryPreset::Last24h, Copy::preset_24h))
                    .child(preset_pill(state, TelemetryPreset::Last7d, Copy::preset_7d))
                    .child(preset_pill(state, TelemetryPreset::Last30d, Copy::preset_30d))
                    .child(preset_pill(state, TelemetryPreset::All, Copy::preset_all)),
            ),
        )
        // Summary Metrics Strip
        .child(
            view()
                .flex_row()
                .flex_wrap()
                .gap(px(12.0))
                .child(kpi_card(
                    move || state.lang.get().t("等值账单", "Total Cost").to_string(),
                    move || {
                        let tel = state.telemetry_data.get();
                        let cur = state.currency.get();
                        let rate = state.config_draft.get().pricing.usd_to_cny;
                        fmt_cost(tel.summary.total_usd, cur, rate)
                    },
                    move || {
                        let tel = state.telemetry_data.get();
                        let cur = state.currency.get();
                        let rate = state.config_draft.get().pricing.usd_to_cny;
                        let lang = state.lang.get();
                        format!(
                            "{} {}",
                            lang.t("缓存节省", "Saved"),
                            fmt_cost(tel.summary.saved_by_cache_usd, cur, rate)
                        )
                    },
                    SemanticTone::Neutral,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("输入 / 缓存 Token", "Input / Cache").to_string(),
                    move || {
                        let s = state.telemetry_data.get().summary;
                        format!("{} / {}", fmt_tokens(s.input_tokens), fmt_tokens(s.cache_tokens))
                    },
                    move || {
                        let s = state.telemetry_data.get().summary;
                        format!("{} {}", s.calls, state.lang.get().t("次调用", "calls"))
                    },
                    SemanticTone::Ai,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("输出 Token", "Output Tokens").to_string(),
                    move || fmt_tokens(state.telemetry_data.get().summary.output_tokens),
                    move || {
                        let s = state.telemetry_data.get().summary;
                        format!(
                            "{} {}",
                            state.lang.get().t("总计", "Total"),
                            fmt_tokens(s.total_tokens)
                        )
                    },
                    SemanticTone::Neutral,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("缓存命中率", "Cache Hit Rate").to_string(),
                    move || {
                        let pct = state.telemetry_data.get().summary.cache_hit_rate * 100.0;
                        format!("{pct:.1}%")
                    },
                    move || {
                        let roi = state.telemetry_data.get().month_roi;
                        format!(
                            "{} {:.1}x",
                            state.lang.get().t("本月回本", "Monthly ROI"),
                            roi.roi_multiple
                        )
                    },
                    SemanticTone::Success,
                )),
        )
        // Model Breakdown Bars
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || state.lang.get().t("模型成本构成", "Model Breakdown").to_string(),
                    move || format!("{}", state.telemetry_data.get().by_model.len()),
                ))
                .child(dynamic(move || {
                    let tel = state.telemetry_data.get();
                    let lang = state.lang.get();
                    let cur = state.currency.get();
                    let rate = state.config_draft.get().pricing.usd_to_cny;

                    if tel.by_model.is_empty() {
                        return empty_state(
                            move || lang.t("该时间范围暂无模型调用记录", "No model usage in this window").to_string(),
                            move || {
                                lang.t(
                                    "切换为「7天」或「全部」查看历史只读 SQLite 账单。",
                                    "Switch to 7d or All to inspect historical read-only SQLite billing.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut card = card_surface().flex_col().gap(px(12.0));
                    for m in tel.by_model {
                        let share = m.share_pct.clamp(0.0, 100.0);
                        card = card.child(
                            view()
                                .flex_col()
                                .gap(px(4.0))
                                .child(
                                    view()
                                        .flex_row()
                                        .items_center()
                                        .justify_between()
                                        .child(
                                            text(m.model_name)
                                                .text_size(px(13.0))
                                                .font_weight(FontWeight::MEDIUM)
                                                .text_color(move || theme().foreground),
                                        )
                                        .child(
                                            text(format!(
                                                "{} · {} tok · {:.1}%",
                                                fmt_cost(m.total_usd, cur, rate),
                                                fmt_tokens(m.total_tokens),
                                                share
                                            ))
                                            .text_size(px(12.0))
                                            .tabular_nums()
                                            .text_color(move || theme().muted_foreground),
                                        ),
                                )
                                .child(progress_bar(share, SemanticTone::Ai)),
                        );
                    }
                    card
                })),
        )
        // Workspace Cost Table
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || state.lang.get().t("工作区成本排行", "Workspace Cost Table").to_string(),
                    move || format!("{}", state.telemetry_data.get().by_workspace.len()),
                ))
                .child(dynamic(move || {
                    let tel = state.telemetry_data.get();
                    let lang = state.lang.get();
                    let cur = state.currency.get();
                    let rate = state.config_draft.get().pricing.usd_to_cny;

                    if tel.by_workspace.is_empty() {
                        return empty_state(
                            move || lang.t("暂无工作区账单数据", "No workspace billing rows").to_string(),
                            move || {
                                lang.t(
                                    "连接本地 Hub 后将按项目目录自动汇总消耗。",
                                    "Connect local Hub to aggregate costs by workspace directory.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut table = card_surface()
                        .p(px(0.0))
                        .overflow_hidden()
                        .flex_col()
                        .child(
                            view()
                                .flex_row()
                                .items_center()
                                .px(px(16.0))
                                .py(px(10.0))
                                .bg(tone_bg_recessed)
                                .border_b_1()
                                .border_b_color(move || theme().border)
                                .child(
                                    text(lang.t("工作区", "Workspace"))
                                        .flex_1()
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    text(lang.t("调用", "Calls"))
                                        .w(px(72.0))
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    text(lang.t("Token", "Tokens"))
                                        .w(px(90.0))
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    text(lang.t("成本", "Cost"))
                                        .w(px(90.0))
                                        .text_size(px(12.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().muted_foreground),
                                ),
                        );

                    for ws in tel.by_workspace.into_iter().take(12) {
                        let ws_name = if ws.name.is_empty() {
                            ws.workspace.clone()
                        } else {
                            ws.name.clone()
                        };
                        table = table.child(
                            view()
                                .flex_row()
                                .items_center()
                                .px(px(16.0))
                                .py(px(10.0))
                                .border_b_1()
                                .border_b_color(move || theme().border)
                                .child(
                                    text(ws_name)
                                        .flex_1()
                                        .text_size(px(13.0))
                                        .text_color(move || theme().foreground),
                                )
                                .child(
                                    text(format!("{}", ws.calls))
                                        .w(px(72.0))
                                        .text_size(px(12.0))
                                        .tabular_nums()
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    text(fmt_tokens(ws.total_tokens))
                                        .w(px(90.0))
                                        .text_size(px(12.0))
                                        .tabular_nums()
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    text(fmt_cost(ws.total_usd, cur, rate))
                                        .w(px(90.0))
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .tabular_nums()
                                        .text_color(move || theme().foreground),
                                ),
                        );
                    }
                    table
                })),
        )
        // 12-Week Activity Heatmap Grid
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || state.lang.get().t("12 周活跃热力图", "12-Week Activity Heatmap").to_string(),
                    move || state.lang.get().t("84 天调用密度", "84-day density").to_string(),
                ))
                .child(dynamic(move || {
                    let trend = state.telemetry_data.get().trend;
                    let max_calls = trend.iter().map(|t| t.calls).max().unwrap_or(0);
                    let total_cells = 84_usize;

                    let mut weeks_row = view().flex_row().gap(px(4.0));
                    for week in 0..12_usize {
                        let mut col = view().flex_col().gap(px(4.0));
                        for day in 0..7_usize {
                            let idx = week * 7 + day;
                            let calls = if trend.len() >= total_cells {
                                trend[trend.len() - total_cells + idx].calls
                            } else if idx + trend.len() >= total_cells {
                                trend[idx + trend.len() - total_cells].calls
                            } else {
                                0
                            };
                            let level = heat_level(calls, max_calls);
                            col = col.child(
                                view()
                                    .w(px(14.0))
                                    .h(px(14.0))
                                    .rounded(px(3.0))
                                    .bg(move || heat_color(level)),
                            );
                        }
                        weeks_row = weeks_row.child(col);
                    }
                    card_surface().child(weeks_row)
                })),
        )
}

fn preset_pill(
    state: AppState,
    preset: TelemetryPreset,
    label_fn: fn(Lang) -> &'static str,
) -> View {
    segmented_item(
        move || label_fn(state.lang.get()).to_string(),
        move || state.telemetry_preset.get() == preset,
        move || {
            state.telemetry_preset.set(preset);
            refresh_telemetry(state, preset, state.pricing_mode.get_untracked());
        },
    )
}

fn heat_level(calls: usize, max_calls: usize) -> u8 {
    if calls == 0 || max_calls == 0 {
        return 0;
    }
    let ratio = calls as f64 / max_calls as f64;
    if ratio < 0.25 {
        1
    } else if ratio < 0.55 {
        2
    } else if ratio < 0.85 {
        3
    } else {
        4
    }
}

fn heat_color(level: u8) -> AdaptiveColor {
    match level {
        0 => tone_bg_recessed(),
        1 => tone_success_soft(),
        2 => tone_success().opacity(0.45),
        3 => tone_success().opacity(0.75),
        _ => tone_success(),
    }
}
