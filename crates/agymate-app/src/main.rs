//! Native desktop binary entrypoint for AgyMate (`agymate-desktop`).

#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

#[cfg(target_os = "linux")]
use nsh_platform_linux as platform;
#[cfg(target_os = "macos")]
use nsh_platform_macos as platform;
#[cfg(target_os = "windows")]
use nsh_platform_windows as platform;

#[cfg(any(target_os = "linux", target_os = "macos", target_os = "windows"))]
fn main() -> impl std::process::Termination {
    env_logger::init();
    platform::run_app(
        platform::AppSource::Rust(platform::Root::of::<agymate_app::App>()),
        platform::AppOptions {
            title: "AgyMate".to_owned(),
            #[cfg(any(target_os = "linux", target_os = "windows"))]
            app_id: "io.agymate.app".to_owned(),
            size: (1240, 820),
            ..Default::default()
        },
    )
}

#[cfg(not(any(target_os = "linux", target_os = "macos", target_os = "windows")))]
compile_error!("agymate-desktop requires macOS, Linux, or Windows.");
