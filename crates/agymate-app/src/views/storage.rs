//! Storage / Cache view (`缓存`):
//! Keep-count selector (`10`/`20`/`50`), Total & Reclaimable bytes metrics,
//! Per-instance cache breakdown, and Safe Clean CTA with inline confirmation (no native alert).

use crate::components::{
    SemanticTone, card_surface, danger_button, empty_state, kpi_card, page_header, primary_button,
    secondary_button, section_heading, segmented_item, segmented_track, status_badge,
};
use crate::data::{clean_cache, fmt_bytes, refresh_cache};
use crate::i18n::Copy;
use crate::state::AppState;
use crate::theme_tokens::{tone_danger_ink, tone_danger_soft};
use nsh_base::theme;
use nsh_core::prelude::*;

pub fn storage_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(18.0))
        .child(page_header(
            move || Copy::nav_storage(state.lang.get()).to_string(),
            view()
                .flex_row()
                .items_center()
                .gap(px(10.0))
                // Keep-count selector (10 / 20 / 50)
                .child(
                    segmented_track()
                        .child(keep_pill(state, 10))
                        .child(keep_pill(state, 20))
                        .child(keep_pill(state, 50)),
                )
                .child(primary_button(
                    move || state.lang.get().t("安全清理", "Safe Clean").to_string(),
                    move || state.confirm_clean_open.set(true),
                )),
        ))
        // Inline Confirmation Panel (Tone UI P1-10: explicit consequence, zero native alert)
        .child(when(
            move || state.confirm_clean_open.get(),
            move || {
                view()
                    .flex_row()
                    .items_center()
                    .justify_between()
                    .gap(px(12.0))
                    .p(px(14.0))
                    .rounded(px(10.0))
                    .bg(tone_danger_soft)
                    .border_1()
                    .border_color(move || theme().border)
                    .child(
                        view()
                            .flex_1()
                            .flex_col()
                            .gap(px(2.0))
                            .child(
                                text(move || {
                                    let lang = state.lang.get();
                                    let keep = state.cache_keep_count.get();
                                    let bytes = state.cache_data.get().reclaimable_bytes;
                                    format!(
                                        "{} ({}, {} {})",
                                        lang.t("确认执行安全缓存清理？", "Confirm safe cache cleanup?"),
                                        fmt_bytes(bytes),
                                        lang.t("保留最近", "keeping latest"),
                                        keep
                                    )
                                })
                                .text_size(px(13.0))
                                .font_weight(FontWeight::SEMIBOLD)
                                .text_color(tone_danger_ink),
                            )
                            .child(
                                text(move || {
                                    state
                                        .lang
                                        .get()
                                        .t(
                                            "仅删除超出保留数的旧 Brain/Conversations 缓存，不影响活跃会话与主数据库。",
                                            "Only removes old Brain/Conversations entries past keep-count; active sessions stay protected.",
                                        )
                                        .to_string()
                                })
                                .text_size(px(12.0))
                                .text_color(move || theme().muted_foreground),
                            ),
                    )
                    .child(
                        view()
                            .flex_row()
                            .items_center()
                            .gap(px(8.0))
                            .child(secondary_button(
                                move || Copy::cancel(state.lang.get()).to_string(),
                                move || state.confirm_clean_open.set(false),
                            ))
                            .child(danger_button(
                                move || state.lang.get().t("确认清理", "Confirm Clean").to_string(),
                                move || clean_cache(state, state.cache_keep_count.get_untracked()),
                            )),
                    )
            },
        ))
        // Storage Metrics Strip
        .child(
            view()
                .flex_row()
                .flex_wrap()
                .gap(px(12.0))
                .child(kpi_card(
                    move || state.lang.get().t("可安全释放空间", "Reclaimable Space").to_string(),
                    move || fmt_bytes(state.cache_data.get().reclaimable_bytes),
                    move || {
                        format!(
                            "{} {}",
                            state.lang.get().t("每实例保留最近", "Keeping latest"),
                            state.cache_keep_count.get()
                        )
                    },
                    SemanticTone::Success,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("本地缓存总占用", "Total Cache Footprint").to_string(),
                    move || fmt_bytes(state.cache_data.get().total_bytes),
                    move || {
                        format!(
                            "{} {}",
                            state.cache_data.get().items.len(),
                            state.lang.get().t("条会话目录", "session dirs")
                        )
                    },
                    SemanticTone::Neutral,
                )),
        )
        // Per-Instance Cache Breakdown
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || state.lang.get().t("按实例空间分布", "Per-Instance Breakdown").to_string(),
                    move || format!("{}", state.cache_data.get().by_instance.len()),
                ))
                .child(dynamic(move || {
                    let cache = state.cache_data.get();
                    let lang = state.lang.get();
                    if cache.by_instance.is_empty() {
                        return empty_state(
                            move || lang.t("暂无缓存扫描结果", "No cache breakdown yet").to_string(),
                            move || {
                                lang.t(
                                    "连接本地 Hub 后将自动扫描各实例的 Brain 与 Conversations 磁盘占用。",
                                    "Connect local Hub to scan Brain and Conversations footprint per instance.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut list = view().flex_col().gap(px(8.0));
                    for (inst_id, bytes) in cache.by_instance {
                        list = list.child(
                            card_surface()
                                .py(px(11.0))
                                .flex_row()
                                .items_center()
                                .justify_between()
                                .child(
                                    text(inst_id)
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().foreground),
                                )
                                .child(status_badge(fmt_bytes(bytes), SemanticTone::Neutral)),
                        );
                    }
                    list
                })),
        )
}

fn keep_pill(state: AppState, count: usize) -> View {
    segmented_item(
        move || {
            let lang = state.lang.get();
            format!("{} {count}", lang.t("保留", "Keep"))
        },
        move || state.cache_keep_count.get() == count,
        move || {
            state.cache_keep_count.set(count);
            refresh_cache(state, count);
        },
    )
}
