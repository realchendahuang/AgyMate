//! Operational infrastructure for AgyMate: outbound alerts (`notify`), lifecycle hooks &
//! live session tracking (`hooks`), OS background services (`service`), Antigravity client
//! updater (`updater`), native Sidecar proxy (`sidecar`), diagnostics/autofix (`doctor`),
//! and self-contained setup/uninstall (`setup`).

pub mod doctor;
pub mod hooks;
pub mod notify;
pub mod service;
pub mod setup;
pub mod sidecar;
pub mod updater;

pub use doctor::{CheckItem, CheckStatus, DoctorCounts, DoctorReport, FixReport, run_checks, run_fix};
pub use hooks::{
    EventPayload, LiveSession, SessionTracker, build_hook_spec, check_hooks_installed,
    ingest_from_stdin, install_hooks, uninstall_hooks,
};
pub use notify::{
    TestNotifyOverrides, TestNotifyResult, detect_webhook_format, is_blocked_webhook_ip,
    send_telegram, send_webhook, sign_webhook_payload, test_notify, validate_webhook_url,
};
pub use service::{
    LAUNCHD_LABEL, LEGACY_LAUNCHD_LABEL, SYSTEMD_UNIT_NAME, ServiceStatus, install_service,
    restart_service, service_status, uninstall_service,
};
pub use setup::{
    AntigravityPluginAssets, SetupOpts, SetupReport, SetupStep, UninstallOpts, UninstallReport,
    extract_antigravity_plugin, plugin_dir_in, run_setup, run_uninstall,
};
pub use sidecar::{
    check_sidecar_in, install_sidecar, install_sidecar_for_profiles, run_sidecar_proxy,
    sidecar_manifest_path, uninstall_sidecar, uninstall_sidecar_for_profiles,
};
pub use updater::{
    ApplyOpts, ApplyResult, FixPermissionsResult, UpdaterStatus, apply_pending_update, diagnose,
    fix_permissions, validate_zip_safe,
};
