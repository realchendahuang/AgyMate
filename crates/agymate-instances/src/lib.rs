//! Discovery, isolation, symlink/shell-bridge management, and lifecycle control for
//! local Antigravity instances (`main`, `ide`, isolated profiles, and custom `--user-data-dir`).

pub mod account;
pub mod discovery;
pub mod lifecycle;
pub mod shell_bridge;
pub mod symlinks;
pub mod types;
pub mod version_sync;

pub use account::{
    extract_account_from_gemini_root, extract_account_info, extract_email_from_user_data_dir,
    read_app_bundle_version,
};
pub use discovery::{
    current_app_version, default_user_data_dirs, discover_all, discover_all_with_procs,
    extract_user_data_dir, is_pid_alive, list_processes, normalize_app_version,
    read_dev_tools_port, same_app_version,
};
pub use lifecycle::{
    create_profile, delete_profile, ensure_macos_launcher_stub, ensure_main_app_launcher_stub,
    focus_instance, heal_profile, launch_instance, launch_main_app, launch_profile,
    read_profile_meta, resolve_profile_dir, restart_main_app_with_cdp, stop_instance,
    upgrade_profile_links, validate_profile_name, validate_profiles_dir, write_profile_meta,
};
pub use shell_bridge::{
    ALL_SHELL_BRIDGE_CANDIDATES, SHELL_BRIDGE_MARKER, SHELL_BRIDGE_VERSION,
    is_shell_bridge_missing, render_shell_bridge_script, sync_shell_home_bridge,
};
pub use symlinks::{
    heal_home_symlinks, heal_home_symlinks_with_options, host_keychain_linked,
    inspect_broken_symlinks, inspect_profile_dev_sync, is_forbidden_sync_item,
    is_tcc_protected_symlink, is_valid_symlink_policy, sync_shared_gemini_config,
};
pub use types::{
    AccountInfo, CreateProfileOpts, ERR_READ_ONLY_LIFECYCLE, HealOpts, HealReport, HubInfo,
    Instance, KIND_CUSTOM, KIND_IDE, KIND_MAIN, KIND_PROFILE, LaunchOpts, LaunchResult, ProcEntry,
    ProfileMeta, ProfileSyncResult, ResumeReport, SYMLINK_POLICY_FULL, SYMLINK_POLICY_MINIMAL,
    SYMLINK_POLICY_NONE, SyncOpts, SyncReport,
};
pub use version_sync::{resume_profiles, sync_profiles};

#[cfg(test)]
mod tests {
    use super::*;
    use agymate_core::Config;
    use base64::Engine;
    use base64::engine::general_purpose::URL_SAFE_NO_PAD;
    use rusqlite::Connection;
    use std::fs;
    use std::path::Path;

    #[test]
    fn validate_profile_name_rules() {
        assert!(validate_profile_name("work").is_ok());
        assert!(validate_profile_name("team_a-1.2").is_ok());
        assert!(validate_profile_name(&"a".repeat(64)).is_ok());
        assert!(validate_profile_name(&"a".repeat(65)).is_err());

        for bad in [
            "",
            "main",
            "ide",
            "all",
            "custom",
            ".hidden",
            "-dash",
            "a/b",
            "a\\b",
            "a:b",
            "a..b",
            "bad space",
            "null\0byte",
        ] {
            assert!(
                validate_profile_name(bad).is_err(),
                "expected {bad:?} to be rejected"
            );
        }
    }

    #[test]
    fn validate_profiles_dir_rejects_unsafe_paths() {
        assert!(validate_profiles_dir("").is_err());
        assert!(validate_profiles_dir("/").is_err());
        assert!(validate_profiles_dir("/etc").is_err());
        assert!(validate_profiles_dir("/tmp").is_err());
        assert!(validate_profiles_dir("/Users").is_err());

        let tmp = tempfile::tempdir().unwrap();
        let valid = tmp.path().join("profiles-container");
        fs::create_dir_all(&valid).unwrap();
        assert!(validate_profiles_dir(&valid.to_string_lossy()).is_ok());
    }

    #[test]
    fn forbidden_and_tcc_guards() {
        for forbidden in [
            ".gemini",
            ".gemini/config",
            ".antigravity-profiles",
            "data",
            "data/User",
            "Library",
            "Library/Keychains",
            "Library/Keychains/login.keychain-db",
            "Library/Application Support",
            "Library/Caches",
            "../escape",
            "/abs/path",
        ] {
            assert!(
                is_forbidden_sync_item(forbidden),
                "expected {forbidden:?} to be forbidden"
            );
        }
        assert!(!is_forbidden_sync_item(".zshrc"));
        assert!(!is_forbidden_sync_item(".cargo"));
        assert!(!is_forbidden_sync_item("Library/Android"));

        let fake_home = Path::new("/Users/tester");
        assert!(symlinks::is_tcc_protected_symlink_for_os(
            "Desktop",
            &fake_home.join("Desktop"),
            "macos",
            fake_home
        ));
        assert!(symlinks::is_tcc_protected_symlink_for_os(
            "custom-link",
            &fake_home.join("Documents").join("sub"),
            "macos",
            fake_home
        ));
        assert!(!symlinks::is_tcc_protected_symlink_for_os(
            ".cargo",
            &fake_home.join(".cargo"),
            "macos",
            fake_home
        ));
        assert!(!symlinks::is_tcc_protected_symlink_for_os(
            "Desktop",
            &fake_home.join("Desktop"),
            "linux",
            fake_home
        ));
    }

    #[test]
    fn account_extraction_json_jwt_app_storage_and_vscdb() {
        let tmp = tempfile::tempdir().unwrap();
        let prof_dir = tmp.path().join("p1");
        let gemini = prof_dir.join("home").join(".gemini");
        fs::create_dir_all(&gemini).unwrap();

        // 1. google_accounts.json + unified JSON token with refresh_token
        fs::write(
            gemini.join("google_accounts.json"),
            r#"{"active":"fallback@example.com"}"#,
        )
        .unwrap();
        fs::write(
            gemini.join("jetski-standalone-oauth-token-unified"),
            r#"{"id_token_email":"unified@example.com","token":{"access_token":"at","refresh_token":"rt","expiry":"2099-01-01T00:00:00Z"}}"#,
        )
        .unwrap();
        fs::write(gemini.join("antigravity-unified-session"), "1").unwrap();
        let acc = extract_account_info(&prof_dir);
        assert_eq!(acc.email, "unified@example.com");
        assert!(acc.has_token);
        assert!(acc.has_refresh_token);
        assert_eq!(acc.token_exp, "2099-01-01T00:00:00Z");

        // 2. Legacy JWT token fallback
        let prof2 = tmp.path().join("p2");
        let gemini2 = prof2.join("home").join(".gemini");
        fs::create_dir_all(&gemini2).unwrap();
        let header = URL_SAFE_NO_PAD.encode(r#"{"alg":"RS256"}"#);
        let payload = URL_SAFE_NO_PAD.encode(r#"{"email":"jwt@example.com","exp":4102444800}"#);
        fs::write(
            gemini2.join("jetski-standalone-oauth-token"),
            format!("{header}.{payload}.sig"),
        )
        .unwrap();
        let acc2 = extract_account_info(&prof2);
        assert_eq!(acc2.email, "jwt@example.com");
        assert!(acc2.has_token);
        assert!(!acc2.has_refresh_token);
        assert!(acc2.token_exp.starts_with("2100-01-01"));

        // 3. app_storage.json email extraction
        let ud1 = tmp.path().join("ud1");
        fs::create_dir_all(&ud1).unwrap();
        fs::write(
            ud1.join("app_storage.json"),
            r#"{"agy.onboarding.lastLoginUsername":"appstorage@example.com"}"#,
        )
        .unwrap();
        assert_eq!(
            extract_email_from_user_data_dir(&ud1),
            "appstorage@example.com"
        );

        // 4. Read-only SQLite state.vscdb ItemTable extraction
        let ud2 = tmp.path().join("ud2");
        let gs = ud2.join("User").join("globalStorage");
        fs::create_dir_all(&gs).unwrap();
        let db_path = gs.join("state.vscdb");
        {
            let conn = Connection::open(&db_path).unwrap();
            conn.execute_batch(
                "CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value TEXT);",
            )
            .unwrap();
            let val = serde_json::json!({
                "antigravity-storage": serde_json::json!({
                    "jetski.onboarding.lastLoginUsername": "vscdb@example.com"
                }).to_string()
            })
            .to_string();
            conn.execute(
                "INSERT INTO ItemTable (key, value) VALUES (?1, ?2)",
                ["google.google-antigravity", &val],
            )
            .unwrap();
        }
        assert_eq!(extract_email_from_user_data_dir(&ud2), "vscdb@example.com");
    }

    #[cfg(unix)]
    #[test]
    fn symlinks_keychain_removal_and_shell_bridge_atomic() {
        use std::os::unix::fs::PermissionsExt;

        let tmp = tempfile::tempdir().unwrap();
        let real_home = tmp.path().join("host_home");
        let prof_dir = tmp.path().join("profiles").join("work");
        let prof_home = prof_dir.join("home");
        fs::create_dir_all(&real_home).unwrap();
        fs::create_dir_all(&prof_home).unwrap();

        // Host dotfiles & dirs
        fs::write(real_home.join(".zshrc"), "# host zshrc\n").unwrap();
        fs::write(real_home.join(".zshenv"), "# host zshenv\n").unwrap();
        fs::create_dir_all(real_home.join(".cargo")).unwrap();
        fs::create_dir_all(real_home.join("Library").join("Keychains")).unwrap();

        // Pre-seed forbidden Library/Keychains symlink inside sandbox
        fs::create_dir_all(prof_home.join("Library")).unwrap();
        std::os::unix::fs::symlink(
            real_home.join("Library").join("Keychains"),
            prof_home.join("Library").join("Keychains"),
        )
        .unwrap();
        assert!(symlinks::host_keychain_linked_for_os(&prof_home, "macos"));

        // Pre-seed legacy symlink for .zshenv pointing to host .zshenv (must NOT overwrite host file!)
        std::os::unix::fs::symlink(real_home.join(".zshenv"), prof_home.join(".zshenv")).unwrap();

        let mut backup = symlinks::BackupSession::new(&prof_dir);
        let sym_res = heal_home_symlinks_with_options(
            &real_home,
            &prof_home,
            SYMLINK_POLICY_FULL,
            "macos",
            false,
            backup.as_mut(),
        );
        assert!(sym_res.removed.contains(&"Library/Keychains".to_string()));
        assert!(!symlinks::host_keychain_linked_for_os(&prof_home, "macos"));
        assert!(real_home.join("Library").join("Keychains").is_dir());
        assert!(prof_home.join(".cargo").is_symlink());
        assert!(prof_home.join(".zshrc").is_symlink());

        // Shell bridge replaces .zshenv symlink atomically with 0o600 real file without modifying host .zshenv
        let (updated, _) = sync_shell_home_bridge(
            &real_home,
            &prof_home,
            SYMLINK_POLICY_FULL,
            "macos",
            false,
            backup.as_mut(),
        );
        assert!(updated.contains(&".zshenv".to_string()));
        assert!(updated.contains(&".bashrc".to_string()));

        let zshenv_meta = fs::symlink_metadata(prof_home.join(".zshenv")).unwrap();
        assert!(!zshenv_meta.file_type().is_symlink());
        assert_eq!(zshenv_meta.permissions().mode() & 0o777, 0o600);
        let content = fs::read_to_string(prof_home.join(".zshenv")).unwrap();
        assert!(content.starts_with("# agymate-managed-shell-bridge v1\n"));
        assert_eq!(
            fs::read_to_string(real_home.join(".zshenv")).unwrap(),
            "# host zshenv\n"
        );
        assert!(!is_shell_bridge_missing(
            &real_home,
            &prof_home,
            SYMLINK_POLICY_FULL,
            "macos"
        ));
    }

    #[test]
    fn lifecycle_guards_reject_main_and_ide() {
        let tmp = tempfile::tempdir().unwrap();
        let mut cfg = Config::default();
        cfg.paths.profiles_dir = tmp.path().join("profiles").to_string_lossy().into_owned();
        cfg.paths.main_app_path = tmp.path().join("NoApp.app").to_string_lossy().into_owned();

        assert!(stop_instance(&cfg, "main", false).is_err());
        assert!(stop_instance(&cfg, "ide", true).is_err());
        assert!(heal_profile(&cfg, "main", &HealOpts::default()).is_err());
        assert!(heal_profile(&cfg, "ide", &HealOpts::default()).is_err());
        assert!(delete_profile(&cfg, "main", true).is_err());
        assert!(delete_profile(&cfg, "ide", true).is_err());
    }

    #[test]
    fn create_heal_discover_and_delete_profile() {
        let tmp = tempfile::tempdir().unwrap();
        let profiles_dir = tmp.path().join("profiles");
        fs::create_dir_all(&profiles_dir).unwrap();
        let mut cfg = Config::default();
        cfg.paths.profiles_dir = profiles_dir.to_string_lossy().into_owned();
        cfg.paths.main_app_path = tmp.path().join("NonExistent.app").to_string_lossy().into_owned();
        cfg.paths.ide_app_path = String::new();

        let meta = create_profile(
            &cfg,
            &CreateProfileOpts {
                name: "alpha".to_string(),
                description: "Work Sandbox".to_string(),
                links_policy: SYMLINK_POLICY_NONE.to_string(),
                ..Default::default()
            },
        )
        .unwrap();
        assert_eq!(meta.name, "alpha");
        assert_eq!(meta.symlink_policy, SYMLINK_POLICY_NONE);

        // Place a hub JSON with our own live PID so discovery detects it as running
        let daemon_dir = profiles_dir
            .join("alpha")
            .join("home")
            .join(".gemini")
            .join("antigravity")
            .join("daemon");
        fs::create_dir_all(&daemon_dir).unwrap();
        let my_pid = std::process::id();
        fs::write(
            daemon_dir.join("hub_1.json"),
            serde_json::json!({
                "pid": my_pid,
                "httpPort": 41234,
                "httpsPort": 41235,
                "lsVersion": "2.45.0",
                "csrfToken": "secret-csrf"
            })
            .to_string(),
        )
        .unwrap();

        let fake_procs = vec![ProcEntry {
            pid: my_pid,
            ppid: 1,
            command: "/usr/bin/language_server".to_string(),
        }];
        let list = discover_all_with_procs(&cfg, &fake_procs);
        let alpha = list.iter().find(|i| i.id == "alpha").expect("alpha found");
        assert_eq!(alpha.kind, KIND_PROFILE);
        assert!(alpha.running);
        let hub = alpha.hub.as_ref().expect("hub found");
        assert_eq!(hub.http_port, 41234);
        assert_eq!(hub.csrf_token, "secret-csrf");
        // Ensure CSRF token is omitted from serialized JSON
        let serialized = serde_json::to_string(hub).unwrap();
        assert!(!serialized.contains("secret-csrf"));

        // Heal with ephemeral cache dir present
        let cache_dir = profiles_dir.join("alpha").join("data").join("GPUCache");
        fs::create_dir_all(&cache_dir).unwrap();
        fs::write(cache_dir.join("blob"), b"data").unwrap();
        let hrep = heal_profile(
            &cfg,
            "alpha",
            &HealOpts {
                force: true,
                ..Default::default()
            },
        )
        .unwrap();
        assert!(hrep.caches_purged.contains(&"GPUCache".to_string()));
        assert!(!cache_dir.exists());

        // Delete profile cleanly
        delete_profile(&cfg, "alpha", false).unwrap();
        assert!(!profiles_dir.join("alpha").exists());
    }

    #[test]
    fn process_parsing_and_launch_args() {
        let ps = "  123     1 /Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir=/tmp/my data/p1\n  456   123 /usr/bin/helper --type=renderer\n";
        let procs = discovery::parse_unix_ps_output(ps);
        assert_eq!(procs.len(), 2);
        assert_eq!(procs[0].pid, 123);
        assert_eq!(procs[0].ppid, 1);

        assert_eq!(
            extract_user_data_dir(r#"Antigravity --user-data-dir="/Users/a b/data" --foo"#),
            "/Users/a b/data"
        );
        assert_eq!(
            extract_user_data_dir("Antigravity --user-data-dir=/Users/test/data --foo"),
            "/Users/test/data"
        );

        let cfg = Config::default();
        let args = lifecycle::build_profile_launch_args_for_os(
            &cfg,
            Path::new("/tmp/p1/data"),
            "",
            "macos",
        )
        .unwrap();
        assert!(args.contains(&"--user-data-dir=/tmp/p1/data".to_string()));
        assert!(args.contains(&"--use-mock-keychain".to_string()));
        assert!(args.contains(&"--remote-debugging-port=0".to_string()));
    }

    #[test]
    fn strip_jsonc_legacy_ssh_and_darwin_open_args() {
        let src = br#"{
            // comment with "quotes"
            "url": "https://example.com//not-a-comment",
            /* block
               comment */
            "items": [1, 2,],
        }"#;
        let cleaned = lifecycle::strip_jsonc(src);
        let parsed: serde_json::Value = serde_json::from_slice(&cleaned).unwrap();
        assert_eq!(parsed["url"], "https://example.com//not-a-comment");
        assert_eq!(parsed["items"], serde_json::json!([1, 2]));

        assert!(lifecycle::should_inject_legacy_ssh_env("2.35.9"));
        assert!(lifecycle::should_inject_legacy_ssh_env("v1.99.0"));
        assert!(!lifecycle::should_inject_legacy_ssh_env("2.36.0"));
        assert!(!lifecycle::should_inject_legacy_ssh_env("2.45.1"));
        assert!(!lifecycle::should_inject_legacy_ssh_env(""));

        let open_args = lifecycle::build_darwin_open_args(
            Path::new("/Applications/Antigravity.app"),
            true,
            &["--user-data-dir=/tmp/d".into(), "--use-mock-keychain".into()],
            &[("HOME".into(), "/tmp/h".into())],
            Some(Path::new("/tmp/launch.log")),
        );
        assert_eq!(open_args[0], "-n");
        assert_eq!(open_args[1], "-a");
        assert!(open_args.contains(&"--stdout".to_string()));
        assert!(open_args.contains(&"/tmp/launch.err.log".to_string()));
        assert!(open_args.contains(&"HOME=/tmp/h".to_string()));
        assert!(open_args.contains(&"--args".to_string()));
    }

    #[test]
    fn hub_ancestry_assignment_and_sync_profiles() {
        let procs = vec![
            ProcEntry {
                pid: 100,
                ppid: 1,
                command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity".into(),
            },
            ProcEntry {
                pid: 101,
                ppid: 100,
                command: "language_server_main".into(),
            },
            ProcEntry {
                pid: 200,
                ppid: 1,
                command: "/Applications/Antigravity IDE.app/Contents/MacOS/Antigravity IDE".into(),
            },
            ProcEntry {
                pid: 201,
                ppid: 200,
                command: "language_server_ide".into(),
            },
        ];
        let hubs = vec![
            HubInfo {
                pid: 101,
                http_port: 10001,
                ..Default::default()
            },
            HubInfo {
                pid: 201,
                http_port: 10002,
                ..Default::default()
            },
        ];
        let (main_hub, ide_hub) =
            discovery::assign_hubs_by_ancestry(&procs, &hubs, 100, 200, &mut []);
        assert_eq!(main_hub.unwrap().pid, 101);
        assert_eq!(ide_hub.unwrap().pid, 201);

        // sync_profiles rejects reserved names and syncs stopped profiles
        let tmp = tempfile::tempdir().unwrap();
        let profiles_dir = tmp.path().join("profiles");
        fs::create_dir_all(&profiles_dir).unwrap();
        let mut cfg = Config::default();
        cfg.paths.profiles_dir = profiles_dir.to_string_lossy().into_owned();
        cfg.paths.main_app_path = tmp.path().join("None.app").to_string_lossy().into_owned();
        cfg.paths.ide_app_path = String::new();

        create_profile(
            &cfg,
            &CreateProfileOpts {
                name: "beta".into(),
                links_policy: SYMLINK_POLICY_NONE.into(),
                ..Default::default()
            },
        )
        .unwrap();

        let report = sync_profiles(
            &cfg,
            &SyncOpts {
                profiles: vec!["beta".into(), "main".into()],
                restart_running: false,
            },
        );
        assert_eq!(report.checked, 1);
        assert!(report.errors.iter().any(|e| e.contains("main")));
    }

    #[cfg(unix)]
    #[test]
    fn migrate_shadowed_backs_up_non_empty_dir() {
        let tmp = tempfile::tempdir().unwrap();
        let real_home = tmp.path().join("host");
        let prof_dir = tmp.path().join("profiles").join("dev");
        let prof_home = prof_dir.join("home");
        fs::create_dir_all(real_home.join(".cargo")).unwrap();
        fs::create_dir_all(prof_home.join(".cargo")).unwrap();
        fs::write(prof_home.join(".cargo").join("local.toml"), "x = 1\n").unwrap();

        let mut backup = symlinks::BackupSession::new(&prof_dir);
        let res = heal_home_symlinks_with_options(
            &real_home,
            &prof_home,
            SYMLINK_POLICY_FULL,
            "linux",
            true,
            backup.as_mut(),
        );
        assert!(res.migrated.contains(&".cargo".to_string()));
        assert!(prof_home.join(".cargo").is_symlink());
        let backup_root = backup.unwrap().root.expect("backup created");
        assert!(backup_root.join(".cargo").join("local.toml").is_file());
    }
}
