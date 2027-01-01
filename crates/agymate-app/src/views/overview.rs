//! Overview view (`总览`): KPI strip, Best Account Recommendation banner,
//! Account Quota cards (progress bar + reset countdown + Runway warning),
//! and Multi-Instance list with quick actions (`Focus` / `Launch` / `Stop` / `Heal`).

use crate::components::{
    SemanticTone, card_surface, empty_state, kpi_card, page_header, primary_button, progress_bar,
    row_action_button, secondary_button, section_heading, status_badge,
};
use crate::data::{
    AccountItem, InstanceItem, fmt_cost, fmt_countdown, fmt_tokens, instance_action, refresh_all,
};
use crate::i18n::{Copy, Lang};
use crate::state::AppState;
use crate::theme_tokens::{tone_success_ink, tone_success_soft, tone_warning_ink, tone_warning_soft};
use nsh_base::theme;
use nsh_core::prelude::*;

pub fn overview_view(state: AppState) -> View {
    view()
        .flex_1()
        .flex_col()
        .gap(px(18.0))
        .child(page_header(
            move || Copy::nav_overview(state.lang.get()).to_string(),
            primary_button(
                move || {
                    let lang = state.lang.get();
                    if state.loading.get() {
                        Copy::refreshing(lang).to_string()
                    } else {
                        Copy::refresh(lang).to_string()
                    }
                },
                move || refresh_all(state),
            ),
        ))
        // Offline alert banner when Hub is unreachable
        .child(when(
            move || !state.hub_online.get(),
            move || {
                view()
                    .flex_row()
                    .items_center()
                    .justify_between()
                    .gap(px(12.0))
                    .px(px(14.0))
                    .py(px(10.0))
                    .rounded(px(10.0))
                    .bg(tone_warning_soft)
                    .border_1()
                    .border_color(move || theme().border)
                    .child(
                        text(move || Copy::offline_banner(state.lang.get()).to_string())
                            .text_size(px(12.0))
                            .text_color(tone_warning_ink),
                    )
                    .child(secondary_button(
                        move || Copy::retry(state.lang.get()).to_string(),
                        move || refresh_all(state),
                    ))
            },
        ))
        // KPI Summary Strip (4 metrics)
        .child(
            view()
                .flex_row()
                .flex_wrap()
                .gap(px(12.0))
                .child(kpi_card(
                    move || Copy::kpi_today_cost(state.lang.get()).to_string(),
                    move || {
                        let ov = state.overview_data.get();
                        let cur = state.currency.get();
                        let rate = state.config_draft.get().pricing.usd_to_cny;
                        fmt_cost(ov.today_summary.total_usd, cur, rate)
                    },
                    move || {
                        let ov = state.overview_data.get();
                        let lang = state.lang.get();
                        format!(
                            "{} {} · {} {:.0}%",
                            ov.today_summary.calls,
                            lang.t("次调用", "calls"),
                            lang.t("缓存命中", "cache"),
                            ov.today_summary.cache_hit_rate * 100.0
                        )
                    },
                    SemanticTone::Neutral,
                ))
                .child(kpi_card(
                    move || Copy::kpi_burn_rate(state.lang.get()).to_string(),
                    move || {
                        let ov = state.overview_data.get();
                        let cur = state.currency.get();
                        let rate = state.config_draft.get().pricing.usd_to_cny;
                        format!("{}/h", fmt_cost(ov.burn_rate15m.usd_per_hour, cur, rate))
                    },
                    move || {
                        let ov = state.overview_data.get();
                        let lang = state.lang.get();
                        format!(
                            "{:.0} tok/m · {} {}",
                            ov.burn_rate15m.tokens_per_min,
                            ov.burn_rate15m.calls15m,
                            lang.t("次/15m", "calls/15m")
                        )
                    },
                    SemanticTone::Ai,
                ))
                .child(kpi_card(
                    move || Copy::kpi_active_accounts(state.lang.get()).to_string(),
                    move || {
                        let ov = state.overview_data.get();
                        let active = ov.accounts.iter().filter(|a| a.online_count > 0).count();
                        format!("{active} / {}", ov.accounts.len())
                    },
                    move || {
                        let ov = state.overview_data.get();
                        let lang = state.lang.get();
                        format!(
                            "{} {}",
                            fmt_tokens(ov.today_summary.total_tokens),
                            lang.t("今日吞吐", "tokens today")
                        )
                    },
                    SemanticTone::Success,
                ))
                .child(kpi_card(
                    move || Copy::kpi_running_instances(state.lang.get()).to_string(),
                    move || {
                        let ov = state.overview_data.get();
                        let running = ov.instances.iter().filter(|i| i.running).count();
                        format!("{running} / {}", ov.instances.len())
                    },
                    move || {
                        let ov = state.overview_data.get();
                        let lang = state.lang.get();
                        format!(
                            "{} {}",
                            ov.live_sessions.len(),
                            lang.t("进行中会话", "live sessions")
                        )
                    },
                    SemanticTone::Neutral,
                )),
        )
        // Best Account Recommendation banner
        .child(dynamic(move || {
            let lang = state.lang.get();
            state.recommendation.get().map(|rec| {
                view()
                    .flex_row()
                    .items_center()
                    .justify_between()
                    .gap(px(12.0))
                    .px(px(14.0))
                    .py(px(12.0))
                    .rounded(px(10.0))
                    .bg(tone_success_soft)
                    .border_1()
                    .border_color(move || theme().border)
                    .child(
                        view()
                            .flex_col()
                            .gap(px(2.0))
                            .child(
                                text(format!(
                                    "{}: {}",
                                    Copy::best_account_title(lang),
                                    rec.account_email
                                ))
                                .text_size(px(13.0))
                                .font_weight(FontWeight::SEMIBOLD)
                                .text_color(tone_success_ink),
                            )
                            .child(
                                text(rec.reason)
                                    .text_size(px(12.0))
                                    .text_color(move || theme().muted_foreground),
                            ),
                    )
                    .child(status_badge(
                        format!("{:.0}%", rec.min_remaining_pct),
                        SemanticTone::Success,
                    ))
            })
        }))
        // Account Quota Cards Section
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || Copy::section_accounts(state.lang.get()).to_string(),
                    move || {
                        let count = state.overview_data.get().accounts.len();
                        format!("{count}")
                    },
                ))
                .child(dynamic(move || {
                    let ov = state.overview_data.get();
                    let lang = state.lang.get();
                    let cur = state.currency.get();
                    let rate = state.config_draft.get().pricing.usd_to_cny;

                    if ov.accounts.is_empty() {
                        return empty_state(
                            move || lang.t("暂无账号配额数据", "No account quota data").to_string(),
                            move || {
                                lang.t(
                                    "启动 Antigravity 并连接本地 Hub 后将自动展示配额池与重置倒计时。",
                                    "Launch Antigravity with Hub running to see live quota pools and reset timers.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut grid = view().flex_row().flex_wrap().gap(px(12.0));
                    for acct in ov.accounts {
                        grid = grid.child(account_quota_card(acct, lang, cur, rate));
                    }
                    grid
                })),
        )
        // Multi-Instance List Section
        .child(
            view()
                .flex_col()
                .gap(px(10.0))
                .child(section_heading(
                    move || Copy::section_instances(state.lang.get()).to_string(),
                    move || {
                        let count = state.overview_data.get().instances.len();
                        format!("{count}")
                    },
                ))
                .child(dynamic(move || {
                    let ov = state.overview_data.get();
                    let lang = state.lang.get();
                    let cur = state.currency.get();
                    let rate = state.config_draft.get().pricing.usd_to_cny;

                    if ov.instances.is_empty() {
                        return empty_state(
                            move || lang.t("暂未发现客户端实例", "No instances discovered").to_string(),
                            move || {
                                lang.t(
                                    "点击左下角「+ 新建实例」创建独立沙盒，或启动 Antigravity 主程序。",
                                    "Use '+ New Profile' in the sidebar to create an isolated profile, or launch Antigravity.",
                                )
                                .to_string()
                            },
                        );
                    }

                    let mut list = view().flex_col().gap(px(8.0));
                    for inst in ov.instances {
                        list = list.child(instance_row(state, inst, lang, cur, rate));
                    }
                    list
                })),
        )
}

fn account_quota_card(
    acct: AccountItem,
    lang: Lang,
    cur: crate::state::Currency,
    rate: f64,
) -> View {
    let title = if acct.email.is_empty() {
        acct.display_name.clone()
    } else {
        acct.email.clone()
    };
    let state_tone = match acct.live_state.as_str() {
        "running" => SemanticTone::Success,
        "waiting_approval" => SemanticTone::Warning,
        "idle" => SemanticTone::Ai,
        _ => SemanticTone::Neutral,
    };
    let state_label = match acct.live_state.as_str() {
        "running" => lang.t("运行中", "Running"),
        "waiting_approval" => lang.t("待审批", "Waiting"),
        "idle" => lang.t("在线空闲", "Idle"),
        _ => lang.t("离线", "Offline"),
    };

    let mut card = card_surface()
        .flex_1()
        .min_w(px(300.0))
        .flex_col()
        .gap(px(12.0))
        .child(
            view()
                .flex_row()
                .items_center()
                .justify_between()
                .gap(px(8.0))
                .child(
                    view()
                        .flex_col()
                        .gap(px(2.0))
                        .child(
                            text(title)
                                .text_size(px(14.0))
                                .font_weight(FontWeight::SEMIBOLD)
                                .text_color(move || theme().foreground),
                        )
                        .child(
                            text(format!(
                                "{} · {}",
                                if acct.plan_name.is_empty() {
                                    lang.t("标准账号", "Account").to_string()
                                } else {
                                    acct.plan_name.clone()
                                },
                                fmt_cost(acct.today_usd, cur, rate)
                            ))
                            .text_size(px(12.0))
                            .tabular_nums()
                            .text_color(move || theme().muted_foreground),
                        ),
                )
                .child(status_badge(state_label, state_tone)),
        );

    let mut buckets_col = view().flex_col().gap(px(10.0));
    for b in acct.buckets {
        let pct = b.remaining_pct.clamp(0.0, 100.0);
        let bar_tone = if pct <= 20.0 {
            SemanticTone::Danger
        } else if pct <= 50.0 {
            SemanticTone::Warning
        } else {
            SemanticTone::Success
        };
        let label = if b.display_name.is_empty() {
            b.group_name.clone()
        } else {
            b.display_name.clone()
        };
        let reset_label = fmt_countdown(b.reset_unix, lang);

        let mut header_row = view()
            .flex_row()
            .items_center()
            .justify_between()
            .gap(px(8.0))
            .child(
                text(label)
                    .text_size(px(12.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(move || theme().foreground),
            )
            .child(
                view()
                    .flex_row()
                    .items_center()
                    .gap(px(6.0))
                    .child(
                        text(format!("{pct:.0}% · {reset_label}"))
                            .text_size(px(12.0))
                            .tabular_nums()
                            .text_color(move || theme().muted_foreground),
                    ),
            );

        if b.will_exhaust_before_reset {
            header_row = header_row.child(status_badge(
                lang.t("预计提前耗尽", "Runway Risk"),
                SemanticTone::Warning,
            ));
        }

        buckets_col = buckets_col.child(
            view()
                .flex_col()
                .gap(px(4.0))
                .child(header_row)
                .child(progress_bar(pct, bar_tone)),
        );
    }

    card = card.child(buckets_col);
    card
}

fn instance_row(
    state: AppState,
    inst: InstanceItem,
    lang: Lang,
    cur: crate::state::Currency,
    rate: f64,
) -> View {
    let status_tone = if inst.running {
        SemanticTone::Success
    } else {
        SemanticTone::Neutral
    };
    let status_text = if inst.running {
        lang.t("运行中", "Running")
    } else {
        lang.t("已停止", "Stopped")
    };
    let id_focus = inst.id.clone();
    let id_launch = inst.id.clone();
    let id_stop = inst.id.clone();
    let id_heal = inst.id.clone();

    let display = if inst.name.is_empty() {
        inst.id.clone()
    } else {
        inst.name.clone()
    };
    let acct_meta = if inst.account.is_empty() {
        lang.t("未绑定账号", "Unbound").to_string()
    } else {
        inst.account.clone()
    };

    card_surface()
        .py(px(12.0))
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
                            text(display)
                                .text_size(px(14.0))
                                .font_weight(FontWeight::SEMIBOLD)
                                .text_color(move || theme().foreground),
                        )
                        .child(status_badge(status_text, status_tone)),
                )
                .child(
                    text(format!(
                        "{acct_meta} · {} · {} {}",
                        fmt_cost(inst.today_usd, cur, rate),
                        inst.today_calls,
                        lang.t("次调用", "calls")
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
                    lang.t("聚焦", "Focus"),
                    move || instance_action(state, id_focus.clone(), "focus"),
                ))
                .child(row_action_button(
                    lang.t("启动", "Launch"),
                    move || instance_action(state, id_launch.clone(), "launch"),
                ))
                .child(row_action_button(
                    lang.t("停止", "Stop"),
                    move || instance_action(state, id_stop.clone(), "stop"),
                ))
                .child(row_action_button(
                    lang.t("自愈", "Heal"),
                    move || instance_action(state, id_heal.clone(), "heal"),
                )),
        )
}
