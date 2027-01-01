//! `agymate-dock`: Pure Rust orchestration engine for Gemini.app desktop automation,
//! multi-backend workers (Desktop / CLI / REST API), fair-lock scheduling, conversation pool,
//! concurrent batches, Ready-Queue DAG Swarm, fail-closed Guardian, Fleet telemetry,
//! Dock MCP (17 tools), and Shell MCP (5 tools).

pub mod backend;
pub mod batch;
pub mod engine;
pub mod fair_lock;
pub mod fleet;
pub mod gate;
pub mod guardian;
pub mod helper;
pub mod ledger;
pub mod mcp;
pub mod pool;
pub mod runner;
pub mod shell_mcp;
pub mod swarm;
pub mod types;

pub use backend::{ApiBackend, CliBackend, DesktopBackend, WorkerBackend, resolve_backend, sanitize_headless_model};
pub use batch::{BatchRunner, parse_batch_spec};
pub use engine::DockEngine;
pub use fair_lock::{FairLockLease, LockPriority, acquire_fair_lock, acquire_fair_lock_async};
pub use fleet::{FleetCollector, scan_local_skills};
pub use gate::{
    compute_dock_mode_status, evaluate_offload_gate, evaluate_slot_gate, is_gemini_app_running,
    quit_gemini_app,
};
pub use guardian::{
    GUARDIAN_LAUNCH_AGENT_LABEL, approve_all, guardian_policy_path, guardian_status_snapshot,
    init_guardian_policy, install_launch_agent, resolve_effective_guardian_policy,
    run_guardian_loop, set_guardian_mode, show_guardian_policy, uninstall_launch_agent,
};
pub use helper::{
    EMBEDDED_SWIFT_MODULES, UiaButtonDecision, WinUiaSelectors, embedded_helper_sha256,
    ensure_helper_binary, probe_platform, run_helper_json,
};
pub use ledger::{append_conv_ledger, load_ledger_entries, load_managed_convs};
pub use mcp::{DOCK_MCP_TOOL_NAMES, DockMcpServer, dock_mcp_tools_schema};
pub use pool::{
    build_pool_summary, count_global_running_tasks, load_pool, prune_idle_pool_entries,
    reap_dead_pool_leases, release_pool_lease, save_pool, select_reusable_conv,
};
pub use runner::{check_result_done, consume_steer_file, evaluate_quality_gate};
pub use shell_mcp::{ShellMcpServer, compact_shell_output, shell_mcp_tools_schema};
pub use swarm::{
    append_swarm_board, clean_swarm, init_plan, load_plan, load_swarm_run, merge_swarm,
    read_swarm_board, resume_swarm, run_swarm, swarm_waves, validate_plan,
};
pub use types::*;
