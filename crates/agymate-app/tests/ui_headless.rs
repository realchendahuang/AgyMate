//! Headless UI integration tests for `agymate-app` powered by `nsh-engine` + `nsh-testing`.

use agymate_app::App;
use nsh_core::geometry::{Size, px};
use nsh_engine::EngineConfig;
use nsh_testing::{Headless, windowed_root};
use std::time::Duration;

fn start_desktop_app() -> Headless {
    let mut cfg = EngineConfig::new(windowed_root::<App>());
    cfg.viewport = Size::new(px(1240.0), px(820.0));
    Headless::start(cfg).expect("start headless AgyMate app")
}

#[test]
fn overview_renders_and_switches_all_seven_views() {
    let mut app = start_desktop_app();

    // 1. Overview renders cleanly without panics
    app.wait_for("AgyMate").expect("brand header");
    app.wait_for("id:nav-overview").expect("sidebar overview nav");
    // Ensure we start on Overview (either Zh or En depending on host config)
    let is_en = app.shows("Account Quotas");
    if is_en {
        // Normalize to Chinese for deterministic assertions, then test English toggle below
        app.press("id:btn-lang-toggle").expect("switch to Zh");
    }
    app.wait_for("账号配额池").expect("overview accounts section");
    app.wait_for("多开实例").expect("overview instances section");

    // 2. Switch across all 7 views via sidebar clicks
    app.press("id:nav-telemetry").expect("switch to Telemetry");
    app.wait_for("模型成本构成").expect("telemetry model breakdown");
    app.wait_for("12 周活跃热力图").expect("telemetry heatmap");

    app.press("id:nav-sessions").expect("switch to Sessions");
    app.wait_for("会话列表").expect("sessions list heading");
    app.wait_for("上下文法医检查器").expect("sessions detail inspector");

    app.press("id:nav-dock").expect("switch to Dock");
    app.wait_for("15 路并发槽位水位").expect("dock concurrency gauge");
    app.wait_for("Guardian 自动审批守护").expect("dock guardian default subtab");

    app.press("id:nav-doctor").expect("switch to Doctor");
    app.wait_for("一键修复").expect("doctor primary CTA");
    app.wait_for("诊断检查项").expect("doctor checks heading");

    app.press("id:nav-storage").expect("switch to Storage");
    app.wait_for("安全清理").expect("storage clean CTA");
    app.wait_for("可安全释放空间").expect("storage reclaimable metric");

    app.press("id:nav-settings").expect("switch to Settings");
    app.wait_for("保存设置").expect("settings save CTA");
    app.wait_for("常规与计价").expect("settings general tab");

    // Back to Overview
    app.press("id:nav-overview").expect("return to Overview");
    app.wait_for("今日账单").expect("overview KPI strip");
}

#[test]
fn dock_subtabs_and_settings_tabs_switch_cleanly() {
    let mut app = start_desktop_app();
    app.wait_for("AgyMate").expect("mount");
    if app.shows("Account Quotas") {
        app.press("id:btn-lang-toggle").expect("normalize to Zh");
    }

    // Dock sub-tabs: Guardian -> Conversations -> Skills
    app.press("id:nav-dock").expect("open Dock");
    app.wait_for("Guardian 自动审批守护").expect("Guardian tab active");

    app.press("id:dock-tab-conversations").expect("open Conversations tab");
    app.wait_for("Dock 任务与 Swarm 运行队列").expect("Conversations tab active");

    app.press("id:dock-tab-skills").expect("open Skills tab");
    app.wait_for("Gemini.app 可见 0").expect("Skills visible badge");

    // Settings tabs: General -> Window -> Notify -> Dock
    app.press("id:nav-settings").expect("open Settings");
    app.wait_for("界面语言").expect("Settings General active");

    app.press("id:settings-tab-window").expect("open Window tab");
    app.wait_for("菜单栏托盘展示").expect("Settings Window active");

    app.press("id:settings-tab-notify").expect("open Notify tab");
    app.wait_for("启用 Telegram 通知").expect("Settings Notify active");

    app.press("id:settings-tab-dock").expect("open Dock tab");
    app.wait_for("15 槽位溢出策略").expect("Settings Dock active");
}

#[test]
fn bilingual_toggle_updates_rendered_text_live() {
    let mut app = start_desktop_app();
    app.wait_for("AgyMate").expect("mount");
    if app.shows("Account Quotas") {
        app.press("id:btn-lang-toggle").expect("normalize to Zh");
    }

    app.wait_for("账号配额池").expect("Chinese copy visible");
    app.press("id:btn-lang-toggle").expect("toggle to English");
    app.wait_for("Account Quotas").expect("English copy visible");
    app.wait_for("Today Cost").expect("English KPI visible");
    app.wait_for("Instances").expect("English instances heading");

    // Toggle back to Chinese
    app.press("id:btn-lang-toggle").expect("toggle back to Chinese");
    app.wait_for("账号配额池").expect("Chinese copy restored");
    app.wait_for("今日账单").expect("Chinese KPI restored");
}

#[test]
fn command_palette_and_create_profile_modal_interactions() {
    let mut app = start_desktop_app();
    app.wait_for("AgyMate").expect("mount");
    if app.shows("Account Quotas") {
        app.press("id:btn-lang-toggle").expect("normalize to Zh");
    }

    // Open Command Palette via button (and verify fuzzy filter + navigation)
    app.press("id:btn-cmd-k").expect("open command palette");
    app.wait_for("id:cmd-palette-modal").expect("command palette visible");
    app.wait_for("id:cmd-doctor").expect("doctor command listed");

    // Filter command palette to "doctor"
    app.type_text("id:cmd-palette-input", "doctor")
        .expect("type filter query");
    app.wait_for("id:cmd-doctor").expect("filtered doctor command still present");
    app.wait_for_gone("id:cmd-telemetry", Duration::from_secs(2))
        .expect("unrelated telemetry command filtered out");

    // Execute command -> jumps to Doctor view & closes palette
    app.press("id:cmd-doctor").expect("select doctor command");
    app.wait_for("诊断检查项").expect("navigated to Doctor view");
    app.wait_for_gone("id:cmd-palette-modal", Duration::from_secs(2))
        .expect("command palette closed");

    // Open Create Profile modal & verify input + close via Escape
    app.press("id:btn-new-profile").expect("open create profile modal");
    app.wait_for("id:create-profile-modal").expect("create profile modal visible");
    app.wait_for("新建隔离沙盒实例").expect("create profile title");
    app.type_text("id:create-profile-name-input", "work-sandbox")
        .expect("type profile name");
    app.press_key("escape").expect("press Escape to close modal");
    app.wait_for_gone("id:create-profile-modal", Duration::from_secs(2))
        .expect("create profile modal closed on Escape");
}
