//! Sessions view (`会话`):
//! Search input + filter bar, Live active sessions strip, scrollable session list with
//! workspace / step count / tokens / health grade badge (`healthy`/`watch`/`critical`),
//! and side-by-side Detail Inspector pane with Context Window breakdown, Forensics highlights,
//! and Export Markdown / Handoff actions.

use crate::components::{
    SemanticTone, card_surface, empty_state, page_header, progress_bar, secondary_button,
    section_heading, status_badge,
};
use crate::data::{
    SessionHitItem, export_session, fetch_session_detail, fmt_tokens, refresh_sessions,
};
use crate::i18n::{Copy, Lang};
use crate::state::AppState;
use nsh_base::theme;
use nsh_core::element::input;
use nsh_core::prelude::*;

pub fn sessions_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(16.0))
        .child(page_header(
            move || Copy::nav_sessions(state.lang.get()).to_string(),
            secondary_button(
                move || state.lang.get().t("重新检索", "Search").to_string(),
                move || refresh_sessions(state, state.session_query.get_untracked()),
            ),
        ))
        // Search Input Bar
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(10.0))
                .child(
                    input()
                        .test_id("sessions-search-input")
                        .flex_1()
                        .h(px(38.0))
                        .px(px(12.0))
                        .rounded(px(8.0))
                        .bg(move || theme().input)
                        .border_1()
                        .border_color(move || theme().border)
                        .text_size(px(14.0))
                        .text_color(move || theme().foreground)
                        .value(move || state.session_query.get())
                        .placeholder(move || {
                            state
                                .lang
                                .get()
                                .t("按标题、工作区或关键词检索历史会话…", "Search sessions by title, workspace, or keyword…")
                                .to_string()
                        })
                        .on_change(move |val: &str| {
                            state.session_query.set(val.to_string());
                        })
                        .on_submit(move |val: &str| {
                            state.session_query.set(val.to_string());
                            refresh_sessions(state, val.to_string());
                        }),
                ),
        )
        // Live Active Sessions Strip
        .child(dynamic(move || {
            let live = state.overview_data.get().live_sessions;
            let lang = state.lang.get();
            if live.is_empty() {
                return None;
            }
            let mut strip = view().flex_row().flex_wrap().gap(px(8.0));
            for ls in live {
                let tone = if ls.state == "waiting_approval" {
                    SemanticTone::Warning
                } else {
                    SemanticTone::Success
                };
                strip = strip.child(
                    card_surface()
                        .py(px(8.0))
                        .px(px(12.0))
                        .flex_row()
                        .items_center()
                        .gap(px(8.0))
                        .child(
                            text(if ls.title.is_empty() {
                                ls.cascade_id
                            } else {
                                ls.title
                            })
                            .text_size(px(12.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(move || theme().foreground),
                        )
                        .child(status_badge(
                            format!("{:.0}% · {} {}", ls.context_pct, ls.step_count, lang.t("步", "steps")),
                            tone,
                        )),
                );
            }
            Some(
                view()
                    .flex_col()
                    .gap(px(8.0))
                    .child(section_heading(
                        move || lang.t("进行中会话", "Live Active Sessions").to_string(),
                        String::new,
                    ))
                    .child(strip),
            )
        }))
        // Side-by-Side Split: Session List (Left) + Detail Inspector (Right)
        .child(
            view()
                .flex_1()
                .flex_row()
                .gap(px(14.0))
                // Left: Session List
                .child(
                    view()
                        .flex_1()
                        .min_w(px(360.0))
                        .flex_col()
                        .gap(px(8.0))
                        .child(section_heading(
                            move || state.lang.get().t("会话列表", "Session History").to_string(),
                            move || format!("{}", state.sessions_list.get().len()),
                        ))
                        .child(dynamic(move || {
                            let list = state.sessions_list.get();
                            let query = state.session_query.get().trim().to_ascii_lowercase();
                            let lang = state.lang.get();
                            let selected = state.selected_session_id.get();

                            let filtered: Vec<SessionHitItem> = list
                                .into_iter()
                                .filter(|item| {
                                    query.is_empty()
                                        || item.title.to_ascii_lowercase().contains(&query)
                                        || item.workspace.to_ascii_lowercase().contains(&query)
                                        || item.snippet.to_ascii_lowercase().contains(&query)
                                })
                                .collect();

                            if filtered.is_empty() {
                                return empty_state(
                                    move || lang.t("暂无匹配会话", "No matching sessions").to_string(),
                                    move || {
                                        lang.t(
                                            "输入关键词按回车检索，或确认本地 Hub 已运行。",
                                            "Type a keyword and press Enter, or verify local Hub is running.",
                                        )
                                        .to_string()
                                    },
                                );
                            }

                            let mut col = view().flex_col().gap(px(8.0));
                            for hit in filtered {
                                let is_selected = selected.as_deref() == Some(hit.cascade_id.as_str());
                                col = col.child(session_list_row(state, hit, is_selected, lang));
                            }
                            col
                        })),
                )
                // Right: Detail Inspector Pane
                .child(
                    view()
                        .w(px(380.0))
                        .flex_shrink_0()
                        .flex_col()
                        .gap(px(8.0))
                        .child(section_heading(
                            move || state.lang.get().t("上下文法医检查器", "Detail Inspector").to_string(),
                            String::new,
                        ))
                        .child(dynamic(move || detail_inspector_pane(state))),
                ),
        )
}

fn session_list_row(
    state: AppState,
    hit: SessionHitItem,
    is_selected: bool,
    lang: Lang,
) -> View {
    let grade = if hit.health_grade.is_empty() {
        if hit.context_pct >= 85.0 {
            "critical"
        } else if hit.context_pct >= 65.0 {
            "watch"
        } else {
            "healthy"
        }
    } else {
        hit.health_grade.as_str()
    };
    let (grade_label, grade_tone) = match grade {
        "critical" => (lang.t("高压", "Critical"), SemanticTone::Danger),
        "watch" => (lang.t("关注", "Watch"), SemanticTone::Warning),
        _ => (lang.t("健康", "Healthy"), SemanticTone::Success),
    };

    let inst_id = hit.instance_id.clone();
    let cascade_id = hit.cascade_id.clone();
    let title = if hit.title.is_empty() {
        hit.cascade_id.clone()
    } else {
        hit.title.clone()
    };
    let workspace = if hit.workspace.is_empty() {
        hit.instance_id.clone()
    } else {
        hit.workspace.clone()
    };

    card_surface()
        .py(px(11.0))
        .cursor_pointer()
        .border_color(move || {
            if is_selected {
                theme().primary
            } else {
                theme().border
            }
        })
        .hover(|s| s.bg(theme().accent))
        .on_press(move || {
            state.selected_session_id.set(Some(cascade_id.clone()));
            fetch_session_detail(state, inst_id.clone(), cascade_id.clone());
        })
        .flex_col()
        .gap(px(5.0))
        .child(
            view()
                .flex_row()
                .items_center()
                .justify_between()
                .gap(px(8.0))
                .child(
                    text(title)
                        .flex_1()
                        .text_size(px(13.0))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(move || theme().foreground),
                )
                .child(status_badge(grade_label, grade_tone)),
        )
        .child(
            text(format!(
                "{workspace} · {} {} · {} tok",
                hit.step_count,
                lang.t("步", "steps"),
                fmt_tokens(hit.total_tokens)
            ))
            .text_size(px(12.0))
            .tabular_nums()
            .text_color(move || theme().muted_foreground),
        )
}

fn detail_inspector_pane(state: AppState) -> View {
    let lang = state.lang.get();
    let Some(detail) = state.selected_session_detail.get() else {
        return empty_state(
            move || lang.t("选择一条会话查看详情", "Select a session to inspect").to_string(),
            move || {
                lang.t(
                    "查看上下文水位构成、缓存断崖法医线索，并支持脱敏导出 Markdown / Handoff。",
                    "Inspect context window usage, cache-cliff forensics, and export redacted Markdown or Handoff.",
                )
                .to_string()
            },
        );
    };

    let ctx_pct = detail.context_used_pct.clamp(0.0, 100.0);
    let ctx_tone = if ctx_pct >= 85.0 {
        SemanticTone::Danger
    } else if ctx_pct >= 65.0 {
        SemanticTone::Warning
    } else {
        SemanticTone::Success
    };

    let inst_md = detail.instance_id.clone();
    let cid_md = detail.cascade_id.clone();
    let inst_ho = detail.instance_id.clone();
    let cid_ho = detail.cascade_id.clone();

    let mut card = card_surface()
        .flex_col()
        .gap(px(12.0))
        .child(
            text(if detail.title.is_empty() {
                detail.cascade_id.clone()
            } else {
                detail.title.clone()
            })
            .text_size(px(15.0))
            .font_weight(FontWeight::SEMIBOLD)
            .text_color(move || theme().foreground),
        )
        .child(
            text(format!(
                "{} · {} {}",
                detail.workspace,
                detail.step_count,
                lang.t("步", "steps")
            ))
            .text_size(px(12.0))
            .tabular_nums()
            .text_color(move || theme().muted_foreground),
        )
        .child(
            view()
                .flex_col()
                .gap(px(4.0))
                .child(
                    view()
                        .flex_row()
                        .justify_between()
                        .child(
                            text(lang.t("上下文窗口占用", "Context Window"))
                                .text_size(px(12.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(move || theme().foreground),
                        )
                        .child(
                            text(format!("{ctx_pct:.1}%"))
                                .text_size(px(12.0))
                                .tabular_nums()
                                .text_color(move || theme().muted_foreground),
                        ),
                )
                .child(progress_bar(ctx_pct, ctx_tone)),
        )
        .child(
            text(format!(
                "In {} · Cache {} · Out {} · Hit {:.1}%",
                fmt_tokens(detail.input_tokens),
                fmt_tokens(detail.cache_tokens),
                fmt_tokens(detail.output_tokens),
                detail.cache_hit_rate * 100.0
            ))
            .text_size(px(12.0))
            .tabular_nums()
            .text_color(move || theme().muted_foreground),
        );

    if !detail.forensics.is_empty() {
        let mut f_col = view().flex_col().gap(px(6.0));
        for item in detail.forensics {
            f_col = f_col.child(
                view()
                    .p(px(8.0))
                    .rounded(px(6.0))
                    .bg(move || theme().secondary)
                    .flex_col()
                    .gap(px(2.0))
                    .child(
                        text(item.label)
                            .text_size(px(12.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(move || theme().foreground),
                    )
                    .child(
                        text(item.detail)
                            .text_size(px(12.0))
                            .text_color(move || theme().muted_foreground),
                    ),
            );
        }
        card = card.child(f_col);
    }

    card.child(
        view()
            .flex_row()
            .items_center()
            .gap(px(8.0))
            .pt(px(6.0))
            .child(secondary_button(
                move || lang.t("导出 Markdown", "Export Markdown").to_string(),
                move || export_session(state, inst_md.clone(), cid_md.clone(), "digest"),
            ))
            .child(secondary_button(
                move || lang.t("导出交接单", "Export Handoff").to_string(),
                move || export_session(state, inst_ho.clone(), cid_ho.clone(), "handoff"),
            )),
    )
}
