//! Subagents / Dock view (`子代理`):
//! - 3-state Offload Mode segmented switcher (`Auto` / `On` / `Off`)
//! - 15-slot Concurrency Gauge (`slotsRunning / maxRunning`) + overflow policy badge
//! - 3 sub-tabs:
//!   1. `Guardian`: mode selector (`strict`/`balanced`/`auto`/`pause`), Install/Uninstall, Approve All, recent audit list
//!   2. `Conversations`: Active/Recent Dock tasks & Swarm runs with status, elapsed time, Cancel/Steer actions
//!   3. `Skills`: Local skills inventory (visible vs isolated anti-recursion counts)

use crate::components::{
    SemanticTone, card_surface, empty_state, page_header, primary_button, progress_bar,
    row_action_button, secondary_button, section_heading, segmented_item, segmented_track,
    status_badge,
};
use crate::data::{
    DockTaskItem, dock_task_action, fmt_duration, guardian_action, set_dock_offload_mode,
};
use crate::i18n::{Copy, Lang};
use crate::state::{AppState, DockSubTab};
use nsh_base::theme;
use nsh_core::prelude::*;
use serde_json::json;

pub fn dock_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(16.0))
        .child(page_header(
            move || Copy::nav_dock(state.lang.get()).to_string(),
            // 3-state Offload Mode Switcher (Auto / On / Off)
            segmented_track()
                .child(segmented_item(
                    || "Auto".to_string(),
                    move || state.offload_mode.get().eq_ignore_ascii_case("auto"),
                    move || set_dock_offload_mode(state, "auto"),
                ))
                .child(segmented_item(
                    || "On".to_string(),
                    move || state.offload_mode.get().eq_ignore_ascii_case("on"),
                    move || set_dock_offload_mode(state, "on"),
                ))
                .child(segmented_item(
                    || "Off".to_string(),
                    move || state.offload_mode.get().eq_ignore_ascii_case("off"),
                    move || set_dock_offload_mode(state, "off"),
                )),
        ))
        // 15-Slot Concurrency Gauge Card
        .child(dynamic(move || {
            let dock = state.dock_data.get();
            let lang = state.lang.get();
            let max_slots = dock.max_running.max(1);
            let running = dock.slots_running;
            let pct = (running as f64 / max_slots as f64) * 100.0;
            let tone = if running >= max_slots {
                SemanticTone::Danger
            } else if running >= (max_slots * 4) / 5 {
                SemanticTone::Warning
            } else {
                SemanticTone::Ai
            };
            let policy = if dock.slot_overflow_policy.is_empty() {
                "fallback"
            } else {
                dock.slot_overflow_policy.as_str()
            };

            card_surface()
                .flex_col()
                .gap(px(10.0))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .child(
                            view()
                                .flex_row()
                                .items_center()
                                .gap(px(8.0))
                                .child(
                                    text(lang.t("15 路并发槽位水位", "15-Slot Concurrency Gauge"))
                                        .text_size(px(14.0))
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .text_color(move || theme().foreground),
                                )
                                .child(status_badge(
                                    format!("{running} / {max_slots}"),
                                    tone,
                                )),
                        )
                        .child(status_badge(
                            format!(
                                "{}: {policy}",
                                lang.t("溢出策略", "Overflow")
                            ),
                            SemanticTone::Neutral,
                        )),
                )
                .child(progress_bar(pct, tone))
        }))
        // 3 Sub-Tabs Switcher
        .child(
            view().flex_row().items_center().child(
                segmented_track()
                    .child(
                        segmented_item(
                            move || Copy::dock_tab_guardian(state.lang.get()).to_string(),
                            move || state.dock_subtab.get() == DockSubTab::Guardian,
                            move || state.dock_subtab.set(DockSubTab::Guardian),
                        )
                        .test_id("dock-tab-guardian"),
                    )
                    .child(
                        segmented_item(
                            move || Copy::dock_tab_conversations(state.lang.get()).to_string(),
                            move || state.dock_subtab.get() == DockSubTab::Conversations,
                            move || state.dock_subtab.set(DockSubTab::Conversations),
                        )
                        .test_id("dock-tab-conversations"),
                    )
                    .child(
                        segmented_item(
                            move || Copy::dock_tab_skills(state.lang.get()).to_string(),
                            move || state.dock_subtab.get() == DockSubTab::Skills,
                            move || state.dock_subtab.set(DockSubTab::Skills),
                        )
                        .test_id("dock-tab-skills"),
                    ),
            ),
        )
        // Active Sub-Tab Body
        .child(dynamic(move || match state.dock_subtab.get() {
            DockSubTab::Guardian => guardian_subtab(state),
            DockSubTab::Conversations => conversations_subtab(state),
            DockSubTab::Skills => skills_subtab(state),
        }))
}

fn guardian_subtab(state: AppState) -> View {
    let lang = state.lang.get();
    let g = state.guardian_data.get();
    let audit_count = g.recent_audit.len();

    view()
        .flex_col()
        .gap(px(14.0))
        .child(
            card_surface()
                .flex_col()
                .gap(px(14.0))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .child(
                            view()
                                .flex_col()
                                .gap(px(3.0))
                                .child(
                                    text(lang.t("Guardian 自动审批守护", "Guardian Approval Daemon"))
                                        .text_size(px(14.0))
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .text_color(move || theme().foreground),
                                )
                                .child(
                                    text(format!(
                                        "{} {} · {} {}",
                                        lang.t("已自动放行", "Approved"),
                                        g.approved_count,
                                        lang.t("待审批", "Pending"),
                                        g.pending_count
                                    ))
                                    .text_size(px(12.0))
                                    .tabular_nums()
                                    .text_color(move || theme().muted_foreground),
                                ),
                        )
                        .child(status_badge(
                            if g.running {
                                lang.t("守护运行中", "Running")
                            } else if g.installed {
                                lang.t("已安装未运行", "Installed")
                            } else {
                                lang.t("未安装", "Not Installed")
                            },
                            if g.running {
                                SemanticTone::Success
                            } else {
                                SemanticTone::Neutral
                            },
                        )),
                )
                // Mode selector (strict / balanced / auto / pause)
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .flex_wrap()
                        .gap(px(10.0))
                        .child(
                            segmented_track()
                                .child(guardian_mode_btn(state, "strict", lang.t("严格", "Strict")))
                                .child(guardian_mode_btn(state, "balanced", lang.t("平衡", "Balanced")))
                                .child(guardian_mode_btn(state, "auto", lang.t("自动", "Auto")))
                                .child(guardian_mode_btn(state, "pause", lang.t("暂停", "Pause"))),
                        )
                        .child(
                            view()
                                .flex_row()
                                .items_center()
                                .gap(px(8.0))
                                .child(secondary_button(
                                    move || {
                                        if g.installed {
                                            lang.t("卸载守护", "Uninstall").to_string()
                                        } else {
                                            lang.t("安装守护", "Install").to_string()
                                        }
                                    },
                                    move || {
                                        let ep = if g.installed {
                                            "/api/geminidock/guardian/uninstall"
                                        } else {
                                            "/api/geminidock/guardian/install"
                                        };
                                        guardian_action(state, ep, json!({}));
                                    },
                                ))
                                .child(primary_button(
                                    move || lang.t("全部批准", "Approve All").to_string(),
                                    move || {
                                        guardian_action(
                                            state,
                                            "/api/geminidock/guardian/approve-all",
                                            json!({}),
                                        );
                                    },
                                )),
                        ),
                ),
        )
        // Recent Approval Audit List
        .child(section_heading(
            move || lang.t("近期审批审计", "Recent Approval Audit").to_string(),
            move || format!("{audit_count}"),
        ))
        .child(if g.recent_audit.is_empty() {
            empty_state(
                move || lang.t("暂无审批审计记录", "No recent audit events").to_string(),
                move || {
                    lang.t(
                        "开启 Guardian 后，所有自动放行与拦截动作都会在此留痕。",
                        "When Guardian is active, automated approvals and blocks appear here.",
                    )
                    .to_string()
                },
            )
        } else {
            let mut col = view().flex_col().gap(px(8.0));
            for item in g.recent_audit {
                col = col.child(
                    card_surface()
                        .py(px(10.0))
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .child(
                            view()
                                .flex_col()
                                .gap(px(2.0))
                                .child(
                                    text(item.conv_title)
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().foreground),
                                )
                                .child(
                                    text(format!("{} · {}", item.timestamp, item.reason))
                                        .text_size(px(12.0))
                                        .text_color(move || theme().muted_foreground),
                                ),
                        )
                        .child(status_badge(item.action, SemanticTone::Success)),
                );
            }
            col
        })
}

fn guardian_mode_btn(state: AppState, mode: &'static str, label: &'static str) -> View {
    segmented_item(
        move || label.to_string(),
        move || state.guardian_mode.get().eq_ignore_ascii_case(mode),
        move || {
            state.guardian_mode.set(mode.to_string());
            guardian_action(
                state,
                "/api/geminidock/guardian/mode",
                json!({ "mode": mode }),
            );
        },
    )
}

fn conversations_subtab(state: AppState) -> View {
    let lang = state.lang.get();
    let dock = state.dock_data.get();

    let mut all_tasks: Vec<DockTaskItem> = Vec::new();
    all_tasks.extend(dock.running_tasks);
    all_tasks.extend(dock.queued_tasks);
    all_tasks.extend(dock.recent_tasks);
    let task_count = all_tasks.len();

    view()
        .flex_col()
        .gap(px(10.0))
        .child(section_heading(
            move || lang.t("Dock 任务与 Swarm 运行队列", "Active & Recent Dock Tasks").to_string(),
            move || format!("{task_count}"),
        ))
        .child(if all_tasks.is_empty() {
            empty_state(
                move || lang.t("当前无运行中或近期子代理任务", "No active or recent subagent tasks").to_string(),
                move || {
                    lang.t(
                        "使用 `grun` 或 `/gswarm` 下发任务后，可在此实时追踪状态、干预或取消。",
                        "Dispatch tasks with `grun` or `/gswarm` to monitor, steer, or cancel them here.",
                    )
                    .to_string()
                },
            )
        } else {
            let mut list = view().flex_col().gap(px(8.0));
            for task in all_tasks {
                list = list.child(dock_task_row(state, task, lang));
            }
            list
        })
}

fn dock_task_row(state: AppState, task: DockTaskItem, lang: Lang) -> View {
    let tone = match task.status.as_str() {
        "running" | "dispatching" => SemanticTone::Ai,
        "done" => SemanticTone::Success,
        "failed" | "timeout" => SemanticTone::Danger,
        _ => SemanticTone::Neutral,
    };
    let title = if task.conv_title.is_empty() {
        task.task_id.clone()
    } else {
        task.conv_title.clone()
    };
    let id_cancel = task.task_id.clone();
    let id_steer = task.task_id.clone();

    card_surface()
        .py(px(11.0))
        .flex_row()
        .items_center()
        .justify_between()
        .gap(px(12.0))
        .child(
            view()
                .flex_1()
                .flex_col()
                .gap(px(3.0))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .gap(px(8.0))
                        .child(
                            text(title)
                                .text_size(px(13.0))
                                .font_weight(FontWeight::SEMIBOLD)
                                .text_color(move || theme().foreground),
                        )
                        .child(status_badge(task.status.clone(), tone)),
                )
                .child(
                    text(format!(
                        "{} · {} · {}",
                        if task.model.is_empty() { "Neon" } else { task.model.as_str() },
                        fmt_duration(task.elapsed_sec),
                        task.dir
                    ))
                    .text_size(px(12.0))
                    .tabular_nums()
                    .text_color(move || theme().muted_foreground),
                ),
        )
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(6.0))
                .child(row_action_button(
                    lang.t("干预", "Steer"),
                    move || dock_task_action(state, id_steer.clone(), "steer"),
                ))
                .child(row_action_button(
                    lang.t("取消", "Cancel"),
                    move || dock_task_action(state, id_cancel.clone(), "cancel"),
                )),
        )
}

fn skills_subtab(state: AppState) -> View {
    let lang = state.lang.get();
    let skills = state.skills_data.get();
    let visible_count = skills.iter().filter(|s| s.visible_in_gemini_app).count();
    let isolated_count = skills.iter().filter(|s| s.isolated_anti_recursion).count();

    view()
        .flex_col()
        .gap(px(12.0))
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(10.0))
                .child(status_badge(
                    format!("{} {visible_count}", lang.t("Gemini.app 可见", "Visible")),
                    SemanticTone::Success,
                ))
                .child(status_badge(
                    format!("{} {isolated_count}", lang.t("防递归隔离", "Isolated")),
                    SemanticTone::Warning,
                )),
        )
        .child(if skills.is_empty() {
            empty_state(
                move || lang.t("暂未扫描到本地技能清单", "No local skills discovered").to_string(),
                move || {
                    lang.t(
                        "连接 Hub 后将扫描 `~/.gemini/config/skills` 与 `~/.agents/skills` 的可见性。",
                        "Connect Hub to inspect skill visibility across `~/.gemini/config/skills` and `~/.agents/skills`.",
                    )
                    .to_string()
                },
            )
        } else {
            let mut list = view().flex_col().gap(px(8.0));
            for sk in skills {
                let (badge_lbl, badge_tone) = if sk.isolated_anti_recursion {
                    (lang.t("已隔离", "Isolated"), SemanticTone::Warning)
                } else if sk.visible_in_gemini_app {
                    (lang.t("可见", "Visible"), SemanticTone::Success)
                } else {
                    (lang.t("仅 Agents", "Agents Only"), SemanticTone::Neutral)
                };
                list = list.child(
                    card_surface()
                        .py(px(10.0))
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .child(
                            view()
                                .flex_col()
                                .gap(px(2.0))
                                .child(
                                    text(sk.name)
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(move || theme().foreground),
                                )
                                .child(
                                    text(sk.path)
                                        .text_size(px(12.0))
                                        .text_color(move || theme().muted_foreground),
                                ),
                        )
                        .child(status_badge(badge_lbl, badge_tone)),
                );
            }
            list
        })
}
