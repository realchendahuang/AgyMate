use agymate_core::config::DockConfig;
use agymate_core::mcpproto::{McpHandler, run_stream_server};
use agymate_dock::backend::{CliBackend, WorkerBackend, sanitize_headless_model};
use agymate_dock::batch::{BatchRunner, parse_batch_spec};
use agymate_dock::engine::DockEngine;
use agymate_dock::fair_lock::{
    LockPriority, acquire_fair_lock, list_live_tickets, parse_ticket_pid,
};
use agymate_dock::fleet::{FleetCollector, scan_local_skills};
use agymate_dock::gate::{
    compute_dock_mode_status, evaluate_offload_gate, evaluate_slot_gate,
    parse_darwin_gemini_ps_output,
};
use agymate_dock::guardian::{
    init_guardian_policy, resolve_effective_guardian_policy, set_guardian_mode,
};
use agymate_dock::helper::{
    EMBEDDED_SWIFT_MODULES, UiaButtonDecision, WinUiaSelectors, embedded_helper_sha256,
};
use agymate_dock::ledger::{append_conv_ledger, load_ledger_entries, load_managed_convs};
use agymate_dock::mcp::{DOCK_MCP_TOOL_NAMES, DockMcpServer};
use agymate_dock::pool::{
    acquire_pool_lease, load_pool, prune_idle_pool_entries, reap_dead_pool_leases,
    release_pool_lease, save_pool, select_reusable_conv,
};
use agymate_dock::runner::{check_result_done, consume_steer_file, evaluate_quality_gate};
use agymate_dock::shell_mcp::{ShellMcpServer, compact_shell_output};
use agymate_dock::swarm::{
    init_plan, load_swarm_run, merge_swarm, run_swarm, swarm_waves, validate_plan,
};
use agymate_dock::types::{
    EXIT_OFFLOAD_DISABLED, EXIT_OK, EXIT_SLOTS_FULL, GEMINI_APP_MAX_RUNNING_TASKS, LedgerEntry,
    MAX_RESERVED_PER_MOUNT, PoolEntry, PoolState, RunOptions, SwarmNodeState, SwarmPlan,
    SwarmState, SwarmTask,
};
use serde_json::{Value, json};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::process::Command;
use std::sync::Arc;
use std::time::{Duration, SystemTime};
use tempfile::TempDir;

// ============================================================================
// 1. Gate, Offload, Slot Overflow & Process Parsing
// ============================================================================

#[test]
fn gate_offload_modes_and_force_bypass() {
    let mut cfg = DockConfig {
        offload_mode: "auto".into(),
        ..Default::default()
    };

    // auto + app not running -> exit 20 [FALLBACK_TO_NATIVE]
    let d = evaluate_offload_gate(&cfg, false, false);
    assert!(!d.allowed);
    assert_eq!(d.exit_code, EXIT_OFFLOAD_DISABLED);
    assert_eq!(d.fallback_action, "native");
    assert_eq!(d.fallback_reason, "app_not_running");
    assert!(d.message.contains("[FALLBACK_TO_NATIVE]"));

    // auto + app running -> allowed
    let d = evaluate_offload_gate(&cfg, true, false);
    assert!(d.allowed);
    assert_eq!(d.exit_code, EXIT_OK);

    // off -> exit 20 even when app is running
    cfg.offload_mode = "off".into();
    let d = evaluate_offload_gate(&cfg, true, false);
    assert!(!d.allowed);
    assert_eq!(d.exit_code, EXIT_OFFLOAD_DISABLED);
    assert_eq!(d.fallback_reason, "offload_disabled");
    assert!(d.message.contains("[FALLBACK_TO_NATIVE]"));

    // force_offload bypasses off mode
    let d = evaluate_offload_gate(&cfg, false, true);
    assert!(d.allowed);

    // on -> allowed even when app is not yet running
    cfg.offload_mode = "on".into();
    let d = evaluate_offload_gate(&cfg, false, false);
    assert!(d.allowed);

    let mode = compute_dock_mode_status(&cfg, false, 3);
    assert_eq!(mode.effective_target, "gemini_app");
    assert_eq!(mode.slots_running, 3);
    assert_eq!(mode.slots_max, GEMINI_APP_MAX_RUNNING_TASKS);
    assert_eq!(mode.slots_available, 12);
}

#[test]
fn gate_slot_cap_fallback_and_queue() {
    let cfg = DockConfig {
        max_running: 15,
        slot_overflow_policy: "fallback".into(),
        ..Default::default()
    };

    let ok_dec = evaluate_slot_gate(&cfg, 14, None);
    assert!(ok_dec.allowed);
    assert_eq!(ok_dec.slots_available, 1);

    // At 15/15 -> exit 21 [FALLBACK_TO_NATIVE_SWARM]
    let full_dec = evaluate_slot_gate(&cfg, 15, None);
    assert!(!full_dec.allowed);
    assert_eq!(full_dec.exit_code, EXIT_SLOTS_FULL);
    assert_eq!(full_dec.fallback_action, "native_swarm");
    assert_eq!(full_dec.fallback_reason, "slots_full");
    assert!(full_dec.message.contains("[FALLBACK_TO_NATIVE_SWARM]"));

    // Per-call override to queue allows waiting
    let queue_dec = evaluate_slot_gate(&cfg, 15, Some("queue"));
    assert!(queue_dec.allowed);
}

#[test]
fn darwin_ps_parser_filters_main_gemini_process_only() {
    let sample = "\
  101 01:02:03 /Applications/Gemini.app/Contents/PlugIns/FinderSyncExtension.appex/Contents/MacOS/FinderSyncExtension
  202 02:15:30 /Applications/Gemini.app/Contents/MacOS/Gemini
  303 00:05:10 /Applications/Gemini.app/Contents/Library/LoginItems/GeminiAppLauncher.app/Contents/MacOS/GeminiAppLauncher
";
    let procs = parse_darwin_gemini_ps_output(sample);
    assert_eq!(procs.len(), 1);
    assert_eq!(procs[0].pid, 202);
    assert!((procs[0].uptime_sec - (2.0 * 3600.0 + 15.0 * 60.0 + 30.0)).abs() < 0.01);
}

// ============================================================================
// 2. Fair Lock (Priority + FCFS + Dead PID Reaping + lock_hold.jsonl)
// ============================================================================

#[test]
fn fair_lock_acquire_contention_reap_and_metrics() {
    let tmp = TempDir::new().unwrap();
    let state_dir = tmp.path();

    // Acquire exclusive lock
    let mut lease = acquire_fair_lock(
        state_dir,
        "dispatch",
        LockPriority::High,
        Some(Duration::from_secs(2)),
    )
    .unwrap()
    .expect("should acquire lock");

    // Non-blocking second attempt must fail immediately
    let second = acquire_fair_lock(
        state_dir,
        "conv-status",
        LockPriority::Low,
        Some(Duration::ZERO),
    )
    .unwrap();
    assert!(second.is_none());

    // Release and verify lock_hold.jsonl written
    lease.release();
    let hold_log = fs::read_to_string(state_dir.join("lock_hold.jsonl")).unwrap();
    assert!(hold_log.contains("\"action\":\"dispatch\""));

    // Verify High priority ticket sorts ahead of Low priority ticket even if enqueued later
    let mut active = acquire_fair_lock(
        state_dir,
        "hold",
        LockPriority::High,
        Some(Duration::from_secs(2)),
    )
    .unwrap()
    .unwrap();
    let order = Arc::new(std::sync::Mutex::new(Vec::<&'static str>::new()));
    let sd1 = state_dir.to_path_buf();
    let ord1 = Arc::clone(&order);
    let t_low = std::thread::spawn(move || {
        let mut l = acquire_fair_lock(&sd1, "low", LockPriority::Low, Some(Duration::from_secs(5)))
            .unwrap()
            .unwrap();
        ord1.lock().unwrap().push("low");
        l.release();
    });
    std::thread::sleep(Duration::from_millis(40));
    let sd2 = state_dir.to_path_buf();
    let ord2 = Arc::clone(&order);
    let t_high = std::thread::spawn(move || {
        let mut l = acquire_fair_lock(&sd2, "high", LockPriority::High, Some(Duration::from_secs(5)))
            .unwrap()
            .unwrap();
        ord2.lock().unwrap().push("high");
        l.release();
    });
    std::thread::sleep(Duration::from_millis(80));
    active.release();
    t_low.join().unwrap();
    t_high.join().unwrap();
    assert_eq!(*order.lock().unwrap(), vec!["high", "low"]);

    // Verify dead-PID ticket reaping
    let queue_dir = state_dir.join("lock_queue");
    let dead_ticket = "01_0000000000000000001_99999999_000001.ticket";
    assert_eq!(parse_ticket_pid(dead_ticket), Some(99999999));
    fs::write(queue_dir.join(dead_ticket), "stale").unwrap();
    // Advance `now` by 2s so dead ticket exceeds grace window (0.5s)
    let future_now = SystemTime::now() + Duration::from_secs(2);
    let live = list_live_tickets(&queue_dir, future_now);
    assert!(live.is_empty());
    assert!(!queue_dir.join(dead_ticket).exists());
}

// ============================================================================
// 3. Pool Leases, 15m Reserve Cap (8), Idle Prune (3), and Ledger Whitelist
// ============================================================================

#[test]
fn pool_lease_reserve_cap_and_idle_pruning() {
    let tmp = TempDir::new().unwrap();
    let mut pool = PoolState::default();
    let mount = "/tmp/repo-a";
    let base_ts = 1_700_000_000.0;

    // Dead PID lease is reaped
    pool.conversations.insert(
        "sidebar.conversation.dead".into(),
        PoolEntry {
            mount_dir: mount.into(),
            status: "busy".into(),
            busy_pid: 99_999_999,
            task_id: "t-dead".into(),
            ..Default::default()
        },
    );
    assert_eq!(reap_dead_pool_leases(&mut pool), 1);
    assert_eq!(pool.conversations["sidebar.conversation.dead"].status, "idle");

    // Reserve 10 conversations on the same mount -> cap enforces MAX_RESERVED_PER_MOUNT (8)
    for i in 0..10 {
        let cid = format!("sidebar.conversation.res{i:02}");
        acquire_pool_lease(
            &mut pool,
            &cid,
            mount,
            &format!("t-{i}"),
            std::process::id() as i32,
            "",
            "",
        );
        release_pool_lease(&mut pool, &cid, true, "done", true, base_ts + i as f64);
    }
    let reserved_count = pool
        .conversations
        .values()
        .filter(|e| e.reserved_until > base_ts + 20.0)
        .count();
    assert_eq!(reserved_count, MAX_RESERVED_PER_MOUNT);

    // After reservations expire, pruning keeps at most 3 healthy idle entries per mount
    let later_ts = base_ts + 2000.0;
    let evicted = prune_idle_pool_entries(&mut pool, 3, later_ts);
    assert!(evicted.len() >= 7);
    let remaining_healthy = pool
        .conversations
        .values()
        .filter(|e| e.mount_dir == mount && e.status == "idle" && e.last_done != Some(false))
        .count();
    assert_eq!(remaining_healthy, 3);

    // Save/load round-trip and reusable selection
    save_pool(tmp.path(), &pool).unwrap();
    let reloaded = load_pool(tmp.path());
    assert_eq!(reloaded.conversations.len(), pool.conversations.len());
    assert!(select_reusable_conv(&reloaded, mount, later_ts).is_some());
}

#[test]
fn ledger_strictly_accepts_sidebar_conv_ids_and_merges_tasks() {
    let tmp = TempDir::new().unwrap();
    let bad = LedgerEntry {
        conv_id: "invalid-id".into(),
        status: "done".into(),
        ..Default::default()
    };
    assert!(!append_conv_ledger(tmp.path(), &bad).unwrap());

    let good = LedgerEntry {
        conv_id: "sidebar.conversation.abc123".into(),
        task_id: "task-1".into(),
        dir: "/tmp/demo".into(),
        mode: "task".into(),
        model: "Neon".into(),
        status: "done".into(),
        owned_by_geminidock: Some(true),
        created_at: "2026-01-01T10:00:00Z".into(),
        finished_at: "2026-01-01T10:05:00Z".into(),
    };
    assert!(append_conv_ledger(tmp.path(), &good).unwrap());

    let entries = load_ledger_entries(tmp.path());
    assert_eq!(entries.len(), 1);
    let managed = load_managed_convs(tmp.path());
    assert!(managed.contains_key("sidebar.conversation.abc123"));
    assert!(managed["sidebar.conversation.abc123"].owned);
    assert!(!managed["sidebar.conversation.abc123"].deleted);
}

// ============================================================================
// 4. Embedded Swift Helper & Windows UIA Selectors (Deny before Approve)
// ============================================================================

#[test]
fn helper_embeds_all_8_swift_modules_and_win_uia_denies_before_approving() {
    assert_eq!(EMBEDDED_SWIFT_MODULES.len(), 8);
    for (name, src) in EMBEDDED_SWIFT_MODULES {
        assert!(name.ends_with(".swift"));
        assert!(!src.is_empty(), "empty swift module {name}");
    }
    assert_eq!(embedded_helper_sha256().len(), 64);

    let sel = WinUiaSelectors::default();
    // "Don't Allow" contains "allow" AND "don't allow" -> MUST classify as Deny!
    assert_eq!(sel.classify_button("Don't Allow"), UiaButtonDecision::Deny);
    assert_eq!(sel.classify_button("不允许"), UiaButtonDecision::Deny);
    assert_eq!(sel.classify_button("Allow"), UiaButtonDecision::Approve);
    assert_eq!(sel.classify_button("允许"), UiaButtonDecision::Approve);
    assert_eq!(sel.classify_button("Settings"), UiaButtonDecision::Ignore);
}

// ============================================================================
// 5. Swarm Templates, Validation (Cycle / Owned Paths / Waves), and Merge Rollback
// ============================================================================

#[test]
fn swarm_templates_and_dag_validation() {
    for tpl in ["code", "research", "ui-audit", "colab-ml", "content-media"] {
        let plan = init_plan(tpl, "Test goal", ".").unwrap();
        assert!(validate_plan(&plan).is_ok(), "template {tpl} should be valid");
        let waves = swarm_waves(&plan).unwrap();
        assert!(!waves.is_empty());
    }

    // Cycle detection
    let cycle_plan = SwarmPlan {
        goal: "cycle".into(),
        project_root: ".".into(),
        tasks: vec![
            SwarmTask {
                id: "a".into(),
                title: "A".into(),
                depends_on: vec!["b".into()],
                ..Default::default()
            },
            SwarmTask {
                id: "b".into(),
                title: "B".into(),
                depends_on: vec!["a".into()],
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    let err = validate_plan(&cycle_plan).unwrap_err().to_string();
    assert!(err.contains("cycle"), "expected cycle error, got: {err}");

    // owned_paths overlap detection (parent/child prefix collision)
    let overlap_plan = SwarmPlan {
        goal: "overlap".into(),
        project_root: ".".into(),
        tasks: vec![
            SwarmTask {
                id: "a".into(),
                title: "A".into(),
                owned_paths: vec!["crates/agymate-dock/".into()],
                ..Default::default()
            },
            SwarmTask {
                id: "b".into(),
                title: "B".into(),
                owned_paths: vec!["crates/agymate-dock/src/swarm.rs".into()],
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    let err = validate_plan(&overlap_plan).unwrap_err().to_string();
    assert!(err.contains("owned_paths"), "expected overlap error, got: {err}");

    // Path traversal rejection in owned_paths
    let escape_plan = SwarmPlan {
        goal: "escape".into(),
        project_root: ".".into(),
        tasks: vec![SwarmTask {
            id: "a".into(),
            title: "A".into(),
            owned_paths: vec!["../secret".into()],
            ..Default::default()
        }],
        ..Default::default()
    };
    assert!(validate_plan(&escape_plan).is_err());

    // Topological waves order
    let dag = SwarmPlan {
        goal: "dag".into(),
        project_root: ".".into(),
        tasks: vec![
            SwarmTask {
                id: "n1".into(),
                title: "1".into(),
                ..Default::default()
            },
            SwarmTask {
                id: "n2".into(),
                title: "2".into(),
                depends_on: vec!["n1".into()],
                ..Default::default()
            },
            SwarmTask {
                id: "n3".into(),
                title: "3".into(),
                depends_on: vec!["n1".into()],
                ..Default::default()
            },
            SwarmTask {
                id: "n4".into(),
                title: "4".into(),
                depends_on: vec!["n2".into(), "n3".into()],
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    let waves = swarm_waves(&dag).unwrap();
    assert_eq!(
        waves,
        vec![
            vec!["n1".to_string()],
            vec!["n2".to_string(), "n3".to_string()],
            vec!["n4".to_string()]
        ]
    );
}

#[test]
fn swarm_merge_squash_and_rollback_on_verify_failure() {
    let tmp = TempDir::new().unwrap();
    let repo = tmp.path();

    let run_git = |args: &[&str]| {
        let out = Command::new("git")
            .arg("-C")
            .arg(repo)
            .args(args)
            .output()
            .unwrap();
        assert!(
            out.status.success(),
            "git {:?} failed: {}",
            args,
            String::from_utf8_lossy(&out.stderr)
        );
    };

    run_git(&["init"]);
    run_git(&["config", "user.email", "test@example.com"]);
    run_git(&["config", "user.name", "Test"]);
    fs::write(repo.join("README.md"), "base\n").unwrap();
    run_git(&["add", "."]);
    run_git(&["commit", "-m", "initial"]);

    // Create a branch with a change
    run_git(&["checkout", "-b", "swarm/run1/n1"]);
    fs::write(repo.join("feature.txt"), "hello swarm\n").unwrap();
    run_git(&["add", "."]);
    run_git(&["commit", "-m", "node n1 work"]);
    run_git(&["checkout", "-"]);

    let mut nodes = BTreeMap::new();
    nodes.insert(
        "n1".into(),
        SwarmNodeState {
            id: "n1".into(),
            status: "done".into(),
            branch: "swarm/run1/n1".into(),
            ..Default::default()
        },
    );
    let state = SwarmState {
        run_id: "run1".into(),
        goal: "test merge".into(),
        project_root: repo.to_string_lossy().into_owned(),
        status: "done".into(),
        nodes,
        ..Default::default()
    };

    // 1. Failing verify_cmd must roll back cleanly
    let fail_res = merge_swarm(&state, false, Some("exit 1"), false).unwrap();
    assert!(!fail_res.verified);
    assert!(fail_res.rolled_back);
    assert!(!repo.join("feature.txt").exists());

    // 2. Passing verify_cmd merges cleanly
    let ok_res = merge_swarm(&state, false, Some("test -f feature.txt"), false).unwrap();
    assert!(ok_res.verified);
    assert!(!ok_res.rolled_back);
    assert_eq!(ok_res.merged_nodes, vec!["n1".to_string()]);
    assert!(repo.join("feature.txt").exists());
}

// ============================================================================
// 6. Fail-Closed Guardian Policy
// ============================================================================

#[test]
fn guardian_policy_is_strictly_fail_closed() {
    let tmp = TempDir::new().unwrap();

    // 1. Missing file -> default managed baseline
    let missing = tmp.path().join("absent.json");
    let st = resolve_effective_guardian_policy(Some(&missing));
    assert!(!st.exists);
    assert!(!st.fail_closed);
    assert_eq!(st.effective_mode, "managed");
    assert!(st.allow_auto_approve);

    // 2. Corrupted JSON -> fail-closed to pause
    let corrupt = tmp.path().join("corrupt.json");
    fs::write(&corrupt, "{not valid json").unwrap();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&corrupt, fs::Permissions::from_mode(0o600)).unwrap();
    }
    let st = resolve_effective_guardian_policy(Some(&corrupt));
    assert!(st.fail_closed);
    assert_eq!(st.effective_mode, "pause");
    assert!(!st.allow_auto_approve);

    // 3. Unknown mode -> fail-closed to pause
    let unknown = tmp.path().join("unknown.json");
    fs::write(&unknown, r#"{"mode":"yolo"}"#).unwrap();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&unknown, fs::Permissions::from_mode(0o600)).unwrap();
    }
    let st = resolve_effective_guardian_policy(Some(&unknown));
    assert!(st.fail_closed);
    assert_eq!(st.effective_mode, "pause");
    assert!(!st.allow_auto_approve);

    // 4. Symlink -> fail-closed to pause
    #[cfg(unix)]
    {
        let valid = init_guardian_policy("managed", Some(&tmp.path().join("valid.json"))).unwrap();
        let sym = tmp.path().join("symlink.json");
        std::os::unix::fs::symlink(&valid, &sym).unwrap();
        let st = resolve_effective_guardian_policy(Some(&sym));
        assert!(st.fail_closed);
        assert_eq!(st.effective_mode, "pause");
        assert!(!st.allow_auto_approve);
    }

    // 5. Group-writable (0o664) -> fail-closed to pause
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let loose = init_guardian_policy("all", Some(&tmp.path().join("loose.json"))).unwrap();
        fs::set_permissions(&loose, fs::Permissions::from_mode(0o664)).unwrap();
        let st = resolve_effective_guardian_policy(Some(&loose));
        assert!(st.fail_closed);
        assert_eq!(st.effective_mode, "pause");
        assert!(!st.allow_auto_approve);
    }

    // 6. Valid mode transitions
    let pol_path = init_guardian_policy("balanced", Some(&tmp.path().join("ok.json"))).unwrap();
    let st = resolve_effective_guardian_policy(Some(&pol_path));
    assert!(!st.fail_closed);
    assert_eq!(st.effective_mode, "balanced");
    assert_eq!(st.helper_mode, "managed");
    assert!(st.allow_auto_approve);

    set_guardian_mode("strict", Some(&pol_path)).unwrap();
    let st = resolve_effective_guardian_policy(Some(&pol_path));
    assert!(!st.fail_closed);
    assert_eq!(st.effective_mode, "strict");
    assert_eq!(st.helper_mode, "pause");
    assert!(!st.allow_auto_approve);
}

// ============================================================================
// 7. Dock MCP Server (All 17 Tools)
// ============================================================================

#[tokio::test]
async fn dock_mcp_exposes_all_17_tools_and_handles_jsonrpc() {
    let tmp = TempDir::new().unwrap();
    let state_dir = tmp.path().join("state");
    let proj_dir = tmp.path().join("proj");
    fs::create_dir_all(&proj_dir).unwrap();

    let cfg = DockConfig {
        offload_mode: "off".into(),
        ..Default::default()
    };
    let engine = DockEngine::new(cfg)
        .with_state_dir(&state_dir)
        .with_app_running_check(Arc::new(|| false));
    let server = Arc::new(DockMcpServer::new(engine));

    // Verify all 17 tool names exist and async flags match contract
    let list_val = server.tools_list();
    let tools = list_val["tools"].as_array().unwrap();
    assert_eq!(tools.len(), 17);
    let names: HashSet<&str> = tools
        .iter()
        .map(|t| t["name"].as_str().unwrap())
        .collect();
    for expected in DOCK_MCP_TOOL_NAMES {
        assert!(names.contains(expected), "missing MCP tool: {expected}");
    }
    for async_name in ["dispatch", "followup", "chat", "media", "swarm_run", "swarm_merge"] {
        assert!(server.is_async_tool(async_name), "{async_name} should be async");
    }
    assert!(!server.is_async_tool("status"));
    assert!(!server.is_async_tool("pool_status"));

    // Drive full JSON-RPC stream: initialize + status + pool_status + swarm_run(dry_run) + swarm_status
    let reqs = format!(
        "{}\n{}\n{}\n{}\n{}\n",
        json!({"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}),
        json!({"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"status","arguments":{}}}),
        json!({"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"pool_status","arguments":{}}}),
        json!({
            "jsonrpc":"2.0","id":4,"method":"tools/call",
            "params":{
                "name":"swarm_run",
                "arguments":{
                    "run_id":"test-run-1",
                    "dry_run":true,
                    "plan":{
                        "goal":"dry",
                        "project_root": proj_dir.to_string_lossy(),
                        "tasks":[{"id":"t1","title":"demo","brief_text":"hi"}]
                    }
                }
            }
        }),
        json!({"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"gc","arguments":{"dry_run":true}}}),
    );

    let (mut client_read, server_write) = tokio::io::duplex(64 * 1024);
    run_stream_server(Arc::clone(&server), reqs.as_bytes(), server_write)
        .await
        .unwrap();

    // Give spawned async swarm_run a moment if still completing
    tokio::time::sleep(Duration::from_millis(100)).await;
    let mut out = String::new();
    tokio::io::AsyncReadExt::read_to_string(&mut client_read, &mut out)
        .await
        .unwrap();

    let responses: Vec<Value> = out
        .lines()
        .filter(|l| !l.trim().is_empty())
        .map(|l| serde_json::from_str(l).unwrap())
        .collect();
    assert_eq!(responses.len(), 5);
    assert!(responses.iter().any(|r| r["id"] == 1 && r["result"]["serverInfo"]["name"] == "agymate-dock"));
    assert!(responses.iter().any(|r| r["id"] == 2 && r["result"]["isError"].is_null()));
    assert!(responses.iter().any(|r| r["id"] == 3 && r["result"]["isError"].is_null()));
    assert!(responses.iter().any(|r| r["id"] == 4 && r["result"]["isError"].is_null()));
    assert!(responses.iter().any(|r| r["id"] == 5 && r["result"]["isError"].is_null()));

    // Verify swarm state written by dry_run
    let loaded = load_swarm_run(&proj_dir, "test-run-1").unwrap();
    assert_eq!(loaded.status, "planned");
}

// ============================================================================
// 8. Shell MCP Server (All 5 Tools + Noise Folding + Security + Metrics)
// ============================================================================

#[tokio::test]
async fn shell_mcp_all_5_tools_and_security_checks() {
    let tmp = TempDir::new().unwrap();
    let log_root = tmp.path().join("logs");
    let metrics_path = tmp.path().join("metrics.jsonl");
    let work_dir = tmp.path().join("work");
    fs::create_dir_all(&work_dir).unwrap();

    let srv = ShellMcpServer::with_paths(log_root.clone(), Some(metrics_path.clone()));
    let schema = srv.tools_list();
    assert_eq!(schema["tools"].as_array().unwrap().len(), 5);

    // 1. host_exec + alias run_command + spillover + read_log
    let (tool, out, unknown) = srv
        .dispatch_tool(
            "run_command",
            &json!({
                "command": "for i in $(seq 1 200); do echo \"line-$i-abcdefghijklmnopqrstuvwxyz0123456789\"; done",
                "cwd": work_dir.to_string_lossy(),
                "max_output": 1024
            }),
        )
        .await;
    assert!(!unknown);
    assert_eq!(tool, "host_exec");
    assert!(!out.is_error);
    assert!(out.text.contains("log_path="));

    // Extract spilled log path and read via read_log
    let log_path_str = out
        .text
        .lines()
        .next()
        .unwrap()
        .split("log_path=")
        .nth(1)
        .unwrap()
        .trim()
        .to_string();
    let (_, log_out, _) = srv
        .dispatch_tool("read_log", &json!({"path": log_path_str, "offset": 0, "limit": 512}))
        .await;
    assert!(!log_out.is_error);
    assert!(log_out.text.contains("line-1-"));

    // Symlink escape in read_log MUST be denied
    #[cfg(unix)]
    {
        let secret = tmp.path().join("outside_secret.txt");
        fs::write(&secret, "TOP_SECRET").unwrap();
        let sym = srv.log_root().join("escape.log");
        std::os::unix::fs::symlink(&secret, &sym).unwrap();
        let (_, escape_out, _) = srv
            .dispatch_tool("read_log", &json!({"path": "escape.log"}))
            .await;
        assert!(escape_out.is_error);
        assert!(!escape_out.text.contains("TOP_SECRET"));
    }

    // 2. host_exec process-group timeout
    let (_, timeout_out, _) = srv
        .dispatch_tool(
            "host_exec",
            &json!({"command": "sleep 5", "timeout_sec": 1}),
        )
        .await;
    assert!(timeout_out.is_error);
    assert_eq!(timeout_out.error_kind, "timeout");

    // 3. read_files (1-indexed L<n>:  + binary detection)
    let text_file = work_dir.join("sample.rs");
    fs::write(&text_file, "fn alpha() {}\nfn beta() {}\nfn gamma() {}\n").unwrap();
    let (_, rf_out, _) = srv
        .dispatch_tool(
            "read_files",
            &json!({"files": [{"path": text_file.to_string_lossy(), "start_line": 2, "end_line": 3}]}),
        )
        .await;
    assert!(!rf_out.is_error);
    assert!(rf_out.text.contains("L2: fn beta() {}"));
    assert!(rf_out.text.contains("L3: fn gamma() {}"));
    assert!(!rf_out.text.contains("L1:"));

    let bin_file = work_dir.join("blob.bin");
    fs::write(&bin_file, b"\x00\x01\x02binary\x00data").unwrap();
    let (_, bin_out, _) = srv
        .dispatch_tool("read_files", &json!({"path": bin_file.to_string_lossy()}))
        .await;
    assert!(bin_out.is_error);
    assert!(bin_out.text.contains("binary"));

    // 4. edit_file (atomic non-overlapping + overlap refusal)
    let (_, overlap_out, _) = srv
        .dispatch_tool(
            "edit_file",
            &json!({
                "path": text_file.to_string_lossy(),
                "edits": [
                    {"target": "fn alpha()", "replacement": "fn a()"},
                    {"target": "alpha()", "replacement": "x()"}
                ]
            }),
        )
        .await;
    assert!(overlap_out.is_error);
    assert_eq!(overlap_out.error_kind, "overlapping_edits");
    // File must remain untouched
    assert!(fs::read_to_string(&text_file).unwrap().contains("fn alpha()"));

    let (_, edit_ok, _) = srv
        .dispatch_tool(
            "edit_file",
            &json!({
                "path": text_file.to_string_lossy(),
                "edits": [
                    {"target": "fn alpha()", "replacement": "fn alpha_v2()"},
                    {"target": "fn gamma()", "replacement": "fn gamma_v2()"}
                ]
            }),
        )
        .await;
    assert!(!edit_ok.is_error);
    let edited = fs::read_to_string(&text_file).unwrap();
    assert!(edited.contains("fn alpha_v2()"));
    assert!(edited.contains("fn gamma_v2()"));

    // 5. rg_search
    let (_, rg_out, _) = srv
        .dispatch_tool(
            "rg_search",
            &json!({"pattern": "gamma_v2", "path": work_dir.to_string_lossy()}),
        )
        .await;
    assert!(!rg_out.is_error);
    assert!(rg_out.text.contains("gamma_v2"));

    // 6. Verify metrics JSONL logged
    let metrics_raw = fs::read_to_string(&metrics_path).unwrap();
    assert!(metrics_raw.contains("\"tool\":\"host_exec\""));
    assert!(metrics_raw.contains("\"tool\":\"edit_file\""));
    assert!(metrics_raw.contains("\"tool\":\"rg_search\""));
}

#[test]
fn noise_folding_strips_ansi_folds_duplicates_and_protects_errors() {
    let raw = "\x1b[32mbuilding\x1b[0m\ncompiling\ncompiling\ncompiling\ncompiling\nERROR: boom\nERROR: boom\nERROR: boom\nfoo.rs:42: bad\nfoo.rs:42: bad\nfoo.rs:42: bad\nprogress 10%\rprogress 100%\n";
    let (cleaned, saved) = compact_shell_output(raw);
    assert!(saved > 0);
    assert!(!cleaned.contains("\x1b[32m"));
    assert!(cleaned.contains("重复 3 次已折叠"));
    // Critical ERROR & file:line lines must NEVER be folded
    assert_eq!(cleaned.matches("ERROR: boom").count(), 3);
    assert_eq!(cleaned.matches("foo.rs:42: bad").count(), 3);
    assert!(cleaned.contains("progress 100%"));
    assert!(!cleaned.contains("progress 10%"));
}

// ============================================================================
// 9. Misc: sanitize_headless_model, runner helpers, FleetCollector & Skills
// ============================================================================

#[tokio::test]
async fn cli_backend_headless_model_runner_helpers_and_fleet() {
    assert_eq!(sanitize_headless_model("Neon"), "");
    assert_eq!(sanitize_headless_model("Carbon"), "");
    assert_eq!(sanitize_headless_model("balanced"), "");
    assert_eq!(sanitize_headless_model("gemini-2.5-pro"), "gemini-2.5-pro");

    let cli = CliBackend::new("gemini-cli");
    assert_eq!(cli.name(), "gemini-cli");
    assert_eq!(cli.kind(), "cli");
    assert_eq!(
        cli.build_args("hello", "Neon"),
        vec!["-p", "hello", "--yolo"]
    );
    assert_eq!(
        cli.build_args("hello", "gemini-2.5-pro"),
        vec!["-p", "hello", "--yolo", "-m", "gemini-2.5-pro"]
    );

    // Runner helpers: DONE check, steer consumption, quality gate
    let tmp = TempDir::new().unwrap();
    let res_path = tmp.path().join("result.md");
    fs::write(&res_path, "Working...\n").unwrap();
    assert!(!check_result_done(&res_path));
    fs::write(
        &res_path,
        "结论：本次重构已完成全部核心模块实现与接口对齐。\n改动：新增 crates/agymate-dock/src/runner.rs 并完善监控循环。\n验证：cargo test -p agymate-dock 全部 14 项测试通过，零警告无回归。\n\nDONE\n",
    )
    .unwrap();
    assert!(check_result_done(&res_path));
    assert!(evaluate_quality_gate(&fs::read_to_string(&res_path).unwrap()).is_empty());
    assert!(!evaluate_quality_gate("too short").is_empty());

    // End-to-end CliBackend execution with mock executable script
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mock_bin = tmp.path().join("mock_cli.sh");
        fs::write(&mock_bin, "#!/bin/sh\necho \"Mock CLI completed successfully\"\n").unwrap();
        fs::set_permissions(&mock_bin, fs::Permissions::from_mode(0o755)).unwrap();
        let proj_cli = tmp.path().join("proj_cli");
        fs::create_dir_all(&proj_cli).unwrap();
        unsafe {
            std::env::set_var("AGYMATE_BACKEND_GEMINI_BIN", &mock_bin);
        }
        let eng_cli = DockEngine::default().with_state_dir(tmp.path().join("state_cli"));
        let res = eng_cli
            .run(RunOptions {
                dir: proj_cli.to_string_lossy().into_owned(),
                brief_text: "say hello".into(),
                backend: "gemini-cli".into(),
                timeout_min: 1.0,
                ..Default::default()
            })
            .await;
        unsafe {
            std::env::remove_var("AGYMATE_BACKEND_GEMINI_BIN");
        }
        assert_eq!(res.exit_code, EXIT_OK);
        assert_eq!(res.status, "done");
        assert!(res.result_text.contains("Mock CLI completed successfully"));
        assert!(res.result_text.trim_end().ends_with("DONE"));
    }

    let steer_path = tmp.path().join(".steer");
    fs::write(&steer_path, "focus on tests\n").unwrap();
    assert_eq!(consume_steer_file(&steer_path).as_deref(), Some("focus on tests"));
    assert!(!steer_path.exists());

    // Batch spec parser (both bare array & object)
    let arr_spec = parse_batch_spec(br#"[{"dir":"/tmp","brief_text":"hi"}]"#).unwrap();
    assert_eq!(arr_spec.tasks.len(), 1);
    let obj_spec = parse_batch_spec(br#"{"batch_id":"b1","max_concurrent":99,"tasks":[{"dir":"/tmp","brief_text":"hi"}]}"#).unwrap();
    assert_eq!(obj_spec.batch_id, "b1");

    // Batch runner offload block when off
    let cfg = DockConfig {
        offload_mode: "off".into(),
        ..Default::default()
    };
    let engine = DockEngine::new(cfg).with_state_dir(tmp.path().join("state"));
    let runner = BatchRunner::new(engine);
    assert!(runner.start_batch(arr_spec).await.is_err());

    // FleetCollector skills scan + 2s TTL cache
    let fake_home = tmp.path().join("home");
    let skill_dir = fake_home.join(".agents/skills/gswarm");
    fs::create_dir_all(&skill_dir).unwrap();
    fs::write(
        skill_dir.join("SKILL.md"),
        "---\nname: gswarm\ndescription: Multi-agent DAG swarm\n---\n",
    )
    .unwrap();
    let skills = scan_local_skills(&fake_home);
    assert_eq!(skills.len(), 1);
    assert_eq!(skills[0].name, "gswarm");
    assert_eq!(skills[0].description, "Multi-agent DAG swarm");

    let collector = FleetCollector::new(Some(tmp.path().join("state"))).with_home_dir(fake_home);
    let snap1 = collector.collect(false, 10);
    let snap2 = collector.collect(false, 10);
    assert_eq!(snap1.generated_at, snap2.generated_at);
    assert_eq!(snap1.skills.len(), 1);

    // Swarm dry-run directly
    let proj = tmp.path().join("sw_proj");
    fs::create_dir_all(&proj).unwrap();
    let plan = init_plan("code", "demo", &proj.to_string_lossy()).unwrap();
    let eng2 = DockEngine::default().with_state_dir(tmp.path().join("state2"));
    let st = run_swarm(&eng2, plan, Some("dry1"), false, true).await.unwrap();
    assert_eq!(st.status, "planned");
}
