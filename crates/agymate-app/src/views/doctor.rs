//! Doctor view (`体检`):
//! Health summary counts (OK / Warn / Error), One-click "一键修复" primary CTA,
//! and diagnostic check cards with status badges and remediation hints.

use crate::components::{
    SemanticTone, card_surface, empty_state, kpi_card, page_header, primary_button,
    section_heading, status_badge,
};
use crate::data::run_doctor_fix;
use crate::i18n::Copy;
use crate::state::AppState;
use nsh_base::theme;
use nsh_core::prelude::*;

pub fn doctor_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(18.0))
        .child(page_header(
            move || Copy::nav_doctor(state.lang.get()).to_string(),
            primary_button(
                move || {
                    let lang = state.lang.get();
                    if state.doctor_fixing.get() {
                        lang.t("修复中…", "Fixing…").to_string()
                    } else {
                        lang.t("一键修复", "Auto Fix").to_string()
                    }
                },
                move || run_doctor_fix(state),
            ),
        ))
        // Health Summary Strip (OK / Warn / Error)
        .child(
            view()
                .flex_row()
                .flex_wrap()
                .gap(px(12.0))
                .child(kpi_card(
                    move || state.lang.get().t("通过项", "Healthy").to_string(),
                    move || format!("{}", state.doctor_data.get().ok_count),
                    move || state.lang.get().t("环境正常", "Checks passed").to_string(),
                    SemanticTone::Success,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("警告项", "Warnings").to_string(),
                    move || format!("{}", state.doctor_data.get().warn_count),
                    move || state.lang.get().t("建议关注", "Recommended fixes").to_string(),
                    SemanticTone::Warning,
                ))
                .child(kpi_card(
                    move || state.lang.get().t("异常项", "Errors").to_string(),
                    move || format!("{}", state.doctor_data.get().error_count),
                    move || state.lang.get().t("需立即修复", "Needs attention").to_string(),
                    SemanticTone::Danger,
                )),
        )
        // Diagnostic Checks List
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || state.lang.get().t("诊断检查项", "Diagnostic Checks").to_string(),
                    move || format!("{}", state.doctor_data.get().checks.len()),
                ))
                .child(dynamic(move || {
                    let doc = state.doctor_data.get();
                    let lang = state.lang.get();

                    if doc.checks.is_empty() {
                        return empty_state(
                            move || lang.t("暂无诊断检查结果", "No diagnostic results yet").to_string(),
                            move || {
                                lang.t(
                                    "连接本地 Hub 后将自动检测 Antigravity 客户端、Hooks、CDP 与沙盒隔离状态。",
                                    "Connect local Hub to check Antigravity client, Hooks, CDP, and sandbox isolation.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut list = view().flex_col().gap(px(8.0));
                    for check in doc.checks {
                        let (lbl, tone) = match check.status.as_str() {
                            "ok" => (lang.t("正常", "OK"), SemanticTone::Success),
                            "warn" => (lang.t("警告", "Warn"), SemanticTone::Warning),
                            _ => (lang.t("异常", "Error"), SemanticTone::Danger),
                        };
                        let mut card = card_surface()
                            .py(px(12.0))
                            .flex_col()
                            .gap(px(6.0))
                            .child(
                                view()
                                    .flex_row()
                                    .items_center()
                                    .justify_between()
                                    .child(
                                        text(check.title)
                                            .text_size(px(14.0))
                                            .font_weight(FontWeight::SEMIBOLD)
                                            .text_color(move || theme().foreground),
                                    )
                                    .child(status_badge(lbl, tone)),
                            )
                            .child(
                                text(check.summary)
                                    .text_size(px(13.0))
                                    .text_color(move || theme().muted_foreground),
                            );

                        if !check.detail.is_empty() {
                            card = card.child(
                                text(check.detail)
                                    .text_size(px(12.0))
                                    .text_color(move || theme().muted_foreground),
                            );
                        }
                        if check.fixable && !check.fix_action.is_empty() {
                            card = card.child(
                                text(format!(
                                    "{}: {}",
                                    lang.t("修复建议", "Remediation"),
                                    check.fix_action
                                ))
                                .text_size(px(12.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(move || theme().foreground),
                            );
                        }
                        list = list.child(card);
                    }
                    list
                })),
        )
}
