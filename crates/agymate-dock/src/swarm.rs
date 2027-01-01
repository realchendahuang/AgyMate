//! Ready-Queue DAG Swarm orchestrator: `init_plan` (5 templates), `validate_plan`
//! (cycle detection & `owned_paths` overlap), dynamic in-degree ready-queue `run_swarm`,
//! git worktree isolation (`swarm/<run_id>/<node_id>`), overflow cascading, `board`,
//! `merge_swarm` (squash merge + `verify_cmd` rollback), `clean_swarm`, and `resume_swarm`.

use crate::engine::DockEngine;
use crate::gate::effective_overflow_policy;
use crate::types::{
    DEFAULT_BATCH_MAX_CONCURRENT, DispatchBlockedError, EXIT_SLOTS_FULL, OVERFLOW_POLICY_FALLBACK,
    RunOptions, SwarmBoardEvent, SwarmMergeResult, SwarmNodeState, SwarmPlan, SwarmState,
    SwarmTask, canonical_path, clamp_max_concurrent, is_non_desktop_backend, now_local_iso,
    resolve_contained_path, round2, validate_safe_id,
};
use agymate_core::paths::write_bytes_atomic;
use anyhow::{Result, bail};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet, VecDeque};
use std::fs::{self, OpenOptions};
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{Arc, LazyLock, Mutex as StdMutex};
use std::time::Instant;
use tokio::sync::{Mutex, mpsc};

static SWARM_BOARD_MU: LazyLock<StdMutex<()>> = LazyLock::new(|| StdMutex::new(()));

/// Generates a starter `SwarmPlan` for one of the 5 built-in templates:
/// `code` | `research` | `ui-audit` | `colab-ml` | `content-media`.
pub fn init_plan(template: &str, goal: &str, project_root: &str) -> Result<SwarmPlan> {
    let root = canonical_path(if project_root.trim().is_empty() {
        "."
    } else {
        project_root
    })
    .to_string_lossy()
    .into_owned();
    let goal_str = if goal.trim().is_empty() {
        format!("Native swarm plan ({template})")
    } else {
        goal.trim().to_string()
    };

    let tasks = match template.trim().to_ascii_lowercase().as_str() {
        "" | "code" => vec![
            SwarmTask {
                id: "task-1".into(),
                title: "Implement core module changes".into(),
                brief_text: "Implement scoped changes and unit tests inside owned_paths.\n".into(),
                worktree: true,
                owned_paths: vec!["src/".into()],
                profile: "code".into(),
                model: "Neon".into(),
                ..Default::default()
            },
            SwarmTask {
                id: "task-2".into(),
                title: "Integration verification".into(),
                brief_text: "Run integration tests and verify public API contract.\n".into(),
                depends_on: vec!["task-1".into()],
                worktree: false,
                profile: "code".into(),
                model: "Neon".into(),
                ..Default::default()
            },
        ],
        "research" => vec![
            SwarmTask {
                id: "survey-a".into(),
                title: "Primary domain survey".into(),
                brief_text: "Investigate architecture, trade-offs, and cite primary sources.\n".into(),
                mode: "research".into(),
                profile: "research".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
            SwarmTask {
                id: "synthesize".into(),
                title: "Synthesize findings".into(),
                brief_text: "Combine survey outputs into a structured recommendation.\n".into(),
                depends_on: vec!["survey-a".into()],
                mode: "research".into(),
                profile: "research".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
        ],
        "ui-audit" => vec![
            SwarmTask {
                id: "audit-visual".into(),
                title: "Visual & Tone UI compliance audit".into(),
                brief_text: "Inspect layout hierarchy, spacing, contrast, and CTA focus.\n".into(),
                profile: "ui-audit".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
            SwarmTask {
                id: "audit-a11y".into(),
                title: "Interaction & accessibility audit".into(),
                brief_text: "Verify keyboard navigation, focus rings, ARIA labels, and IME handling.\n".into(),
                profile: "ui-audit".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
        ],
        "colab-ml" => vec![
            SwarmTask {
                id: "prep-data".into(),
                title: "Dataset & feature preparation".into(),
                brief_text: "Prepare training/validation splits and verify schema.\n".into(),
                profile: "colab-ml".into(),
                model: "Neon".into(),
                worktree: true,
                owned_paths: vec!["data/".into()],
                ..Default::default()
            },
            SwarmTask {
                id: "train-eval".into(),
                title: "Train and evaluate baseline model".into(),
                brief_text: "Run training notebook/script and record validation metrics.\n".into(),
                depends_on: vec!["prep-data".into()],
                profile: "colab-ml".into(),
                model: "Neon".into(),
                worktree: true,
                owned_paths: vec!["experiments/".into()],
                ..Default::default()
            },
        ],
        "content-media" => vec![
            SwarmTask {
                id: "outline".into(),
                title: "Draft outline & storyboard".into(),
                brief_text: "Create audience-targeted outline, key hooks, and visual cues.\n".into(),
                profile: "content-media".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
            SwarmTask {
                id: "assets".into(),
                title: "Produce draft copy & visual assets".into(),
                brief_text: "Generate polished copy and companion media prompts.\n".into(),
                depends_on: vec!["outline".into()],
                profile: "content-media".into(),
                model: "Neon".into(),
                worktree: false,
                ..Default::default()
            },
        ],
        other => bail!(
            "unsupported swarm template {other:?} (expected: code|research|ui-audit|colab-ml|content-media)"
        ),
    };

    Ok(SwarmPlan {
        goal: goal_str,
        project_root: root,
        base_branch: String::new(),
        backend: String::new(),
        max_concurrent: DEFAULT_BATCH_MAX_CONCURRENT,
        on_full: String::new(),
        tasks,
    })
}

pub fn load_plan(path: &Path) -> Result<SwarmPlan> {
    let raw = fs::read_to_string(path)?;
    Ok(serde_json::from_str(&raw)?)
}

/// Validates task IDs, dependencies, cycle freedom, path traversal safety, and `owned_paths` overlaps.
pub fn validate_plan(plan: &SwarmPlan) -> Result<()> {
    if plan.tasks.is_empty() {
        bail!("plan.tasks must not be empty");
    }
    if plan.project_root.trim().is_empty() || plan.project_root.contains('\0') {
        bail!("plan.project_root must not be empty or contain NUL");
    }
    if plan.base_branch.contains('\0') {
        bail!("plan.base_branch must not contain NUL");
    }

    let mut ids = HashSet::new();
    for t in &plan.tasks {
        validate_safe_id("swarm task", &t.id)?;
        if !ids.insert(t.id.clone()) {
            bail!("duplicate task.id: {}", t.id);
        }
        if t.brief.contains('\0') {
            bail!("task {} brief contains NUL byte", t.id);
        }
        for op in &t.owned_paths {
            if op.contains('\0') {
                bail!("task {} owned_paths contains NUL byte", t.id);
            }
            let clean = op.trim().replace('\\', "/");
            if clean.starts_with('/')
                || clean == ".."
                || clean.starts_with("../")
                || clean.contains("/../")
                || clean.ends_with("/..")
            {
                bail!("task {} owned_paths contains out-of-bounds path: {op:?}", t.id);
            }
        }
    }

    for t in &plan.tasks {
        for dep in &t.depends_on {
            if !ids.contains(dep) {
                bail!("task {} depends on missing node {dep}", t.id);
            }
            if dep == &t.id {
                bail!("task {} cannot depend on itself", t.id);
            }
        }
        if t.brief.trim().is_empty() && t.brief_text.trim().is_empty() && t.title.trim().is_empty()
        {
            bail!("task {} requires brief, brief_text, or title", t.id);
        }
    }

    // Cycle detection via topological waves
    let _ = swarm_waves(plan)?;

    // Owned-path prefix overlap check across all pairs of tasks
    for i in 0..plan.tasks.len() {
        for j in (i + 1)..plan.tasks.len() {
            if let Some(overlap) =
                owned_paths_overlap(&plan.tasks[i].owned_paths, &plan.tasks[j].owned_paths)
            {
                bail!(
                    "owned_paths conflict between {} and {}: {overlap}",
                    plan.tasks[i].id,
                    plan.tasks[j].id
                );
            }
        }
    }
    Ok(())
}

/// Computes topological dependency waves and fails if a dependency cycle exists.
pub fn swarm_waves(plan: &SwarmPlan) -> Result<Vec<Vec<String>>> {
    let mut deps: HashMap<String, Vec<String>> = HashMap::new();
    for t in &plan.tasks {
        deps.insert(t.id.clone(), t.depends_on.clone());
    }

    let mut visit_state: HashMap<String, u8> = HashMap::new(); // 0 unvisited, 1 visiting, 2 done
    let mut order: Vec<String> = Vec::with_capacity(plan.tasks.len());

    fn dfs(
        id: &str,
        deps: &HashMap<String, Vec<String>>,
        state: &mut HashMap<String, u8>,
        order: &mut Vec<String>,
    ) -> Result<()> {
        match state.get(id).copied().unwrap_or(0) {
            1 => bail!("dependency cycle detected at node: {id}"),
            2 => return Ok(()),
            _ => {}
        }
        state.insert(id.to_string(), 1);
        if let Some(ds) = deps.get(id) {
            for d in ds {
                if !deps.contains_key(d) {
                    bail!("missing dependency: {id} -> {d}");
                }
                dfs(d, deps, state, order)?;
            }
        }
        state.insert(id.to_string(), 2);
        order.push(id.to_string());
        Ok(())
    }

    let mut sorted_ids: Vec<String> = deps.keys().cloned().collect();
    sorted_ids.sort();
    for id in &sorted_ids {
        dfs(id, &deps, &mut visit_state, &mut order)?;
    }

    let mut done = HashSet::new();
    let mut waves = Vec::new();
    while done.len() < order.len() {
        let mut wave = Vec::new();
        for id in &order {
            if done.contains(id) {
                continue;
            }
            let ready = deps
                .get(id)
                .map(|ds| ds.iter().all(|d| done.contains(d)))
                .unwrap_or(true);
            if ready {
                wave.push(id.clone());
            }
        }
        if wave.is_empty() {
            bail!("unable to advance topological order (cycle)");
        }
        wave.sort();
        for id in &wave {
            done.insert(id.clone());
        }
        waves.push(wave);
    }

    Ok(waves)
}

fn normalize_owned_path(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_end_matches('/').to_string()
}

fn owned_paths_overlap(a: &[String], b: &[String]) -> Option<String> {
    for pa in a {
        let na = normalize_owned_path(pa);
        if na.is_empty() {
            continue;
        }
        for pb in b {
            let nb = normalize_owned_path(pb);
            if nb.is_empty() {
                continue;
            }
            if na == nb
                || na.starts_with(&format!("{nb}/"))
                || nb.starts_with(&format!("{na}/"))
            {
                return Some(format!("{na} <-> {nb}"));
            }
        }
    }
    None
}

pub fn swarm_state_dir(project_root: &Path, run_id: &str) -> Result<PathBuf> {
    validate_safe_id("swarm run", run_id)?;
    let root = canonical_path(&project_root.to_string_lossy());
    if root.as_os_str().is_empty() {
        bail!("invalid project_root");
    }
    let base = root.join(".gemini-swarm");
    resolve_contained_path(&base, &[run_id])
}

pub fn new_swarm_run_id() -> String {
    chrono::Local::now().format("%Y%m%d-%H%M%S").to_string()
}

pub fn load_swarm_run(project_root: &Path, run_id: &str) -> Result<SwarmState> {
    let dir = swarm_state_dir(project_root, run_id)?;
    let raw = fs::read_to_string(dir.join("state.json"))?;
    Ok(serde_json::from_str(&raw)?)
}

pub fn read_swarm_board(project_root: &Path, run_id: &str) -> Result<Vec<SwarmBoardEvent>> {
    let dir = swarm_state_dir(project_root, run_id)?;
    let path = dir.join("board.jsonl");
    let Ok(f) = fs::File::open(&path) else {
        return Ok(Vec::new());
    };
    let mut events = Vec::new();
    for line in BufReader::new(f).lines().map_while(Result::ok) {
        let t = line.trim();
        if t.is_empty() {
            continue;
        }
        if let Ok(ev) = serde_json::from_str::<SwarmBoardEvent>(t) {
            events.push(ev);
        }
    }
    Ok(events)
}

pub fn append_swarm_board(run_dir: &Path, mut ev: SwarmBoardEvent) {
    let _guard = SWARM_BOARD_MU.lock().unwrap();
    let path = run_dir.join("board.jsonl");
    let seq = fs::read_to_string(&path)
        .map(|s| s.lines().filter(|l| !l.trim().is_empty()).count() + 1)
        .unwrap_or(1);
    ev.seq = seq;
    ev.ts = now_local_iso();
    if let Ok(mut bytes) = serde_json::to_vec(&ev) {
        bytes.push(b'\n');
        if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
            let _ = f.write_all(&bytes);
        }
    }
}

fn swarm_uses_desktop(plan: &SwarmPlan) -> bool {
    if is_non_desktop_backend(&plan.backend) {
        return false;
    }
    plan.tasks.iter().any(|t| {
        let eff = if t.backend.trim().is_empty() {
            &plan.backend
        } else {
            &t.backend
        };
        !is_non_desktop_backend(eff)
    })
}

/// Executes a validated `SwarmPlan` using a dynamic in-degree ready-queue concurrent scheduler.
pub async fn run_swarm(
    engine: &DockEngine,
    mut plan: SwarmPlan,
    run_id: Option<&str>,
    resume: bool,
    dry_run: bool,
) -> Result<SwarmState> {
    validate_plan(&plan)?;
    let root = canonical_path(&plan.project_root);
    if !root.is_dir() {
        bail!("project_root does not exist: {}", root.display());
    }
    plan.project_root = root.to_string_lossy().into_owned();

    let run_id = run_id
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(ToString::to_string)
        .unwrap_or_else(new_swarm_run_id);

    let uses_desktop = swarm_uses_desktop(&plan);
    if !dry_run && uses_desktop {
        let offload = engine.check_offload_gate("gemini-app", false);
        if let Some(blocked) = offload.into_blocked_error() {
            return Err(anyhow::Error::new(blocked));
        }
    }

    let run_dir = swarm_state_dir(&root, &run_id)?;
    fs::create_dir_all(run_dir.join("worktrees"))?;

    let max_conc = clamp_max_concurrent(plan.max_concurrent, DEFAULT_BATCH_MAX_CONCURRENT);
    plan.max_concurrent = max_conc;

    let mut nodes: BTreeMap<String, SwarmNodeState> = plan
        .tasks
        .iter()
        .map(|t| {
            (
                t.id.clone(),
                SwarmNodeState {
                    id: t.id.clone(),
                    status: "pending".into(),
                    ..Default::default()
                },
            )
        })
        .collect();

    if resume
        && let Ok(prev) = load_swarm_run(&root, &run_id) {
            for (id, prev_node) in prev.nodes {
                if let Some(cur) = nodes.get_mut(&id) {
                    *cur = prev_node;
                }
            }
        }

    let mut state = SwarmState {
        run_id: run_id.clone(),
        goal: plan.goal.clone(),
        project_root: root.to_string_lossy().into_owned(),
        status: if dry_run {
            "planned".into()
        } else {
            "running".into()
        },
        started_at: now_local_iso(),
        plan: plan.clone(),
        nodes,
        ..Default::default()
    };
    write_swarm_state(&run_dir, &state)?;
    if dry_run {
        return Ok(state);
    }

    // Slot overflow check for desktop swarms under fallback policy
    let on_full = if plan.on_full.trim().is_empty() {
        None
    } else {
        Some(plan.on_full.as_str())
    };
    let overflow_policy = effective_overflow_policy(engine.config(), on_full);
    let (slots_running, slots_max, slots_avail) = engine.slot_capacity();
    state.slots_running = slots_running;
    state.slots_max = slots_max;
    state.slots_available = slots_avail;

    if uses_desktop && overflow_policy == OVERFLOW_POLICY_FALLBACK && slots_avail == 0 {
        let all_ids: Vec<String> = plan.tasks.iter().map(|t| t.id.clone()).collect();
        let notice = format!(
            "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（{slots_running}/{slots_max}），全部 {} 个 Swarm 节点已溢出（{}）。请立即使用原生 /swarm 或 invoke_subagent 承接。",
            all_ids.len(),
            all_ids.join(", ")
        );
        state.status = "overflow".into();
        state.fallback_action = "native_swarm".into();
        state.fallback_reason = "slots_full".into();
        state.overflow_nodes = all_ids.clone();
        state.overflow_notice = notice.clone();
        for node in state.nodes.values_mut() {
            if node.status != "done" {
                node.status = "overflow".into();
                node.error = notice.clone();
            }
        }
        write_swarm_state(&run_dir, &state)?;
        return Err(anyhow::Error::new(DispatchBlockedError {
            exit_code: EXIT_SLOTS_FULL,
            fallback_action: "native_swarm".into(),
            fallback_reason: "slots_full".into(),
            slots_running,
            slots_max,
            slots_available: 0,
            overflow_items: all_ids,
            message: notice,
        }));
    }

    // Build dynamic in-degree ready queue
    let by_id: HashMap<String, SwarmTask> = plan
        .tasks
        .iter()
        .map(|t| (t.id.clone(), t.clone()))
        .collect();
    let mut remaining_deps: HashMap<String, usize> = HashMap::new();
    let mut dependents: HashMap<String, Vec<String>> = HashMap::new();
    let mut done_set: HashSet<String> = HashSet::new();

    for t in &plan.tasks {
        if resume && state.nodes.get(&t.id).map(|n| n.status.as_str()) == Some("done") {
            done_set.insert(t.id.clone());
        }
    }
    for t in &plan.tasks {
        if done_set.contains(&t.id) {
            continue;
        }
        let unique_deps: BTreeSet<&String> = t.depends_on.iter().collect();
        let mut count = 0usize;
        for d in unique_deps {
            if !done_set.contains(d.as_str()) {
                count += 1;
                dependents.entry(d.clone()).or_default().push(t.id.clone());
            }
        }
        remaining_deps.insert(t.id.clone(), count);
    }

    let mut ready_queue: VecDeque<String> = remaining_deps
        .iter()
        .filter(|(_, c)| **c == 0)
        .map(|(id, _)| id.clone())
        .collect();
    let mut sorted_initial: Vec<String> = ready_queue.drain(..).collect();
    sorted_initial.sort();
    ready_queue.extend(sorted_initial);

    let effective_conc = if uses_desktop && overflow_policy == OVERFLOW_POLICY_FALLBACK {
        max_conc.min(slots_avail.max(1))
    } else {
        max_conc
    };

    let base_ref = if plan.base_branch.trim().is_empty() {
        "HEAD".to_string()
    } else {
        plan.base_branch.trim().to_string()
    };

    let state_arc = Arc::new(Mutex::new(state));
    let wt_mu = Arc::new(Mutex::new(()));
    let (done_tx, mut done_rx) = mpsc::channel::<(String, bool, bool)>(plan.tasks.len().max(1));
    let mut inflight = 0usize;

    let spawn_node = |node_id: String,
                      task: SwarmTask,
                      engine: DockEngine,
                      root: PathBuf,
                      run_dir: PathBuf,
                      run_id: String,
                      base_ref: String,
                      plan_backend: String,
                      state_arc: Arc<Mutex<SwarmState>>,
                      wt_mu: Arc<Mutex<()>>,
                      done_tx: mpsc::Sender<(String, bool, bool)>| {
        tokio::spawn(async move {
            let started = Instant::now();
            let mut exec_dir = root.clone();
            let mut branch = String::new();
            let mut wt_path_str = String::new();

            if task.worktree {
                branch = format!("swarm/{run_id}/{}", task.id);
                let wt_dir = run_dir.join("worktrees").join(&task.id);
                let _g = wt_mu.lock().await;
                match create_swarm_worktree(&root, &wt_dir, &branch, &base_ref) {
                    Ok(()) => {
                        exec_dir = wt_dir.clone();
                        wt_path_str = wt_dir.to_string_lossy().into_owned();
                    }
                    Err(e) => {
                        let mut st = state_arc.lock().await;
                        if let Some(n) = st.nodes.get_mut(&node_id) {
                            n.status = "failed".into();
                            n.error = e.to_string();
                            n.finished_at = now_local_iso();
                        }
                        let _ = write_swarm_state(&run_dir, &st);
                        let _ = done_tx.send((node_id, false, false)).await;
                        return;
                    }
                }
            }

            {
                let mut st = state_arc.lock().await;
                if let Some(n) = st.nodes.get_mut(&node_id) {
                    n.status = "running".into();
                    n.started_at = now_local_iso();
                    n.branch = branch.clone();
                    n.worktree_path = wt_path_str.clone();
                }
                let _ = write_swarm_state(&run_dir, &st);
            }
            append_swarm_board(
                &run_dir,
                SwarmBoardEvent {
                    author: node_id.clone(),
                    kind: "started".into(),
                    message: format!("started node {}", task.id),
                    ..Default::default()
                },
            );

            let eff_backend = if !task.backend.trim().is_empty() {
                task.backend.clone()
            } else {
                plan_backend
            };
            let brief_text = if !task.brief_text.trim().is_empty() {
                task.brief_text.clone()
            } else if task.brief.trim().is_empty() {
                task.title.clone()
            } else {
                String::new()
            };

            let res = engine
                .run(RunOptions {
                    dir: exec_dir.to_string_lossy().into_owned(),
                    brief_path: task.brief.clone(),
                    brief_text,
                    conv_title: if task.conv_title.is_empty() {
                        task.title.clone()
                    } else {
                        task.conv_title.clone()
                    },
                    profile: task.profile.clone(),
                    mode: task.mode.clone(),
                    backend: eff_backend,
                    model: task.model.clone(),
                    requested_tier: task.tier.clone(),
                    tool: task.tool.clone(),
                    notebook: task.notebook.clone(),
                    gem: task.gem.clone(),
                    attachments: task.attachments.clone(),
                    timeout_min: task.timeout,
                    quality_gate: task.quality_gate,
                    ..Default::default()
                })
                .await;

            let is_overflow = res.exit_code == EXIT_SLOTS_FULL || res.status == "overflow";
            let ok = res.exit_code == 0 && res.status == "done";

            if ok && task.worktree && !wt_path_str.is_empty() {
                let _ = auto_commit_swarm_worktree(Path::new(&wt_path_str), &run_id, &task.id);
            }

            {
                let mut st = state_arc.lock().await;
                if let Some(n) = st.nodes.get_mut(&node_id) {
                    n.status = if ok {
                        "done".into()
                    } else if is_overflow {
                        "overflow".into()
                    } else {
                        "failed".into()
                    };
                    n.task_id = res.task_id.clone();
                    n.conv_id = res.conv_id.clone();
                    n.result_path = res.result_path.clone();
                    n.error = res.error.clone();
                    n.finished_at = now_local_iso();
                    n.elapsed_sec = round2(started.elapsed().as_secs_f64());
                }
                if is_overflow && !st.overflow_nodes.contains(&node_id) {
                    st.overflow_nodes.push(node_id.clone());
                    st.fallback_action = "native_swarm".into();
                    st.fallback_reason = "slots_full".into();
                }
                let _ = write_swarm_state(&run_dir, &st);
            }

            append_swarm_board(
                &run_dir,
                SwarmBoardEvent {
                    author: node_id.clone(),
                    kind: if ok { "done".into() } else { "failed".into() },
                    message: if ok {
                        format!("completed in {:.1}s", started.elapsed().as_secs_f64())
                    } else {
                        res.error
                    },
                    task_id: res.task_id,
                    ..Default::default()
                },
            );

            let _ = done_tx.send((node_id, ok, is_overflow)).await;
        });
    };

    loop {
        while inflight < effective_conc {
            let Some(nid) = ready_queue.pop_front() else {
                break;
            };
            let task = by_id[&nid].clone();
            inflight += 1;
            spawn_node(
                nid,
                task,
                engine.clone(),
                root.clone(),
                run_dir.clone(),
                run_id.clone(),
                base_ref.clone(),
                plan.backend.clone(),
                Arc::clone(&state_arc),
                Arc::clone(&wt_mu),
                done_tx.clone(),
            );
        }

        if inflight == 0 {
            break;
        }

        let Some((finished_id, ok, is_overflow)) = done_rx.recv().await else {
            break;
        };
        inflight -= 1;

        if ok {
            done_set.insert(finished_id.clone());
            if let Some(children) = dependents.get(&finished_id) {
                for child in children {
                    if let Some(rem) = remaining_deps.get_mut(child) {
                        *rem = rem.saturating_sub(1);
                        if *rem == 0 {
                            ready_queue.push_back(child.clone());
                        }
                    }
                }
            }
        } else if is_overflow {
            // Cascade overflow to all downstream dependents so native swarm takes them over.
            let mut stack = vec![finished_id];
            let mut st = state_arc.lock().await;
            while let Some(cur) = stack.pop() {
                if let Some(children) = dependents.get(&cur) {
                    for child in children {
                        if let Some(n) = st.nodes.get_mut(child)
                            && n.status == "pending" {
                                n.status = "overflow".into();
                                n.error = "[FALLBACK_TO_NATIVE_SWARM] upstream node overflowed".into();
                                if !st.overflow_nodes.contains(child) {
                                    st.overflow_nodes.push(child.clone());
                                }
                                stack.push(child.clone());
                            }
                    }
                }
            }
            let _ = write_swarm_state(&run_dir, &st);
        }
    }

    let mut final_state = state_arc.lock().await.clone();
    final_state.finished_at = now_local_iso();
    let total = final_state.nodes.len();
    let done_cnt = final_state
        .nodes
        .values()
        .filter(|n| n.status == "done")
        .count();
    let overflow_cnt = final_state
        .nodes
        .values()
        .filter(|n| n.status == "overflow")
        .count();
    final_state.status = if done_cnt == total {
        "done".into()
    } else if overflow_cnt > 0 {
        final_state.fallback_action = "native_swarm".into();
        final_state.fallback_reason = "slots_full".into();
        final_state.overflow_notice = format!(
            "[FALLBACK_TO_NATIVE_SWARM] {} 个节点因槽位已满溢出，请立即用原生 /swarm 接管：{}",
            final_state.overflow_nodes.len(),
            final_state.overflow_nodes.join(", ")
        );
        "partial_overflow".into()
    } else if done_cnt > 0 {
        "partial".into()
    } else {
        "failed".into()
    };
    write_swarm_state(&run_dir, &final_state)?;
    Ok(final_state)
}

/// Resumes an existing swarm run, skipping already-completed nodes.
pub async fn resume_swarm(
    engine: &DockEngine,
    project_root: &Path,
    run_id: &str,
) -> Result<SwarmState> {
    let prev = load_swarm_run(project_root, run_id)?;
    run_swarm(engine, prev.plan, Some(run_id), true, false).await
}

/// Squash-merges all completed worktree branches from a swarm run back into the repo,
/// running optional `verify_cmd` and rolling back to the saved pre-merge HEAD on failure.
pub fn merge_swarm(
    state: &SwarmState,
    dry_run: bool,
    verify_cmd: Option<&str>,
    cleanup: bool,
) -> Result<SwarmMergeResult> {
    let root = canonical_path(&state.project_root);
    let mut res = SwarmMergeResult {
        run_id: state.run_id.clone(),
        dry_run,
        verified: true,
        ..Default::default()
    };

    let mut nodes_to_merge: Vec<&SwarmNodeState> = state
        .nodes
        .values()
        .filter(|n| n.status == "done" && !n.branch.trim().is_empty())
        .collect();
    nodes_to_merge.sort_by(|a, b| a.id.cmp(&b.id));

    for node in &nodes_to_merge {
        if !node.worktree_path.is_empty() && !dry_run {
            let _ = auto_commit_swarm_worktree(Path::new(&node.worktree_path), &state.run_id, &node.id);
        }
    }

    if dry_run {
        res.merged_nodes = nodes_to_merge.iter().map(|n| n.id.clone()).collect();
        return Ok(res);
    }

    let orig_head = git_output(&root, &["rev-parse", "HEAD"])?;

    for node in &nodes_to_merge {
        let merge_res = run_git(&root, &["merge", "--squash", &node.branch]);
        if let Err(e) = merge_res {
            let _ = run_git(&root, &["reset", "--hard", orig_head.trim()]);
            res.verified = false;
            res.rolled_back = true;
            res.error = format!("squash merge failed for {}: {e}", node.id);
            return Ok(res);
        }
        // Only commit if squash staged changes
        if run_git(&root, &["diff", "--cached", "--quiet"]).is_err() {
            let msg = format!("swarm({}): merge {}", state.run_id, node.id);
            if let Err(e) = run_git(&root, &["commit", "-m", &msg]) {
                let _ = run_git(&root, &["reset", "--hard", orig_head.trim()]);
                res.verified = false;
                res.rolled_back = true;
                res.error = format!("commit failed for {}: {e}", node.id);
                return Ok(res);
            }
            res.merged_nodes.push(node.id.clone());
        } else {
            res.skipped_nodes.push(node.id.clone());
        }
    }

    if let Some(cmd_str) = verify_cmd.map(str::trim).filter(|s| !s.is_empty()) {
        let (sh, flag) = if cfg!(windows) {
            ("cmd", "/C")
        } else {
            ("/bin/sh", "-c")
        };
        let out = Command::new(sh).arg(flag).arg(cmd_str).current_dir(&root).output()?;
        if !out.status.success() {
            let _ = run_git(&root, &["reset", "--hard", orig_head.trim()]);
            res.verified = false;
            res.rolled_back = true;
            res.error = format!(
                "verify_cmd failed, rolled back to {}: {}",
                orig_head.trim(),
                String::from_utf8_lossy(&out.stderr).trim()
            );
            return Ok(res);
        }
    }

    if cleanup {
        let _ = clean_swarm(&root, &state.run_id);
    }

    Ok(res)
}

/// Removes worktrees and branches created for `run_id`.
pub fn clean_swarm(project_root: &Path, run_id: &str) -> Result<usize> {
    let root = canonical_path(&project_root.to_string_lossy());
    let state = load_swarm_run(&root, run_id)?;
    let mut cleaned = 0usize;
    let branch_prefix = format!("swarm/{run_id}/");

    for node in state.nodes.values() {
        if !node.worktree_path.is_empty() {
            let wt = Path::new(&node.worktree_path);
            let existed = wt.exists();
            let _ = run_git(&root, &["worktree", "remove", "--force", &node.worktree_path]);
            if wt.exists() {
                let _ = fs::remove_dir_all(wt);
            }
            if existed {
                cleaned += 1;
            }
        }
        if node.branch.starts_with(&branch_prefix) {
            let _ = run_git(&root, &["branch", "-D", &node.branch]);
        }
    }
    Ok(cleaned)
}

fn create_swarm_worktree(root: &Path, wt_path: &Path, branch: &str, base_ref: &str) -> Result<()> {
    if wt_path.is_dir() {
        return Ok(());
    }
    if let Some(parent) = wt_path.parent() {
        fs::create_dir_all(parent)?;
    }
    let eff_ref = if run_git(root, &["rev-parse", "--verify", base_ref]).is_ok() {
        base_ref
    } else {
        "HEAD"
    };
    let wt_s = wt_path.to_string_lossy().into_owned();
    if run_git(root, &["worktree", "add", "-b", branch, &wt_s, eff_ref]).is_err() {
        run_git(root, &["worktree", "add", &wt_s, branch])?;
    }
    Ok(())
}

fn auto_commit_swarm_worktree(wt_path: &Path, run_id: &str, node_id: &str) -> Result<()> {
    if !wt_path.is_dir() {
        return Ok(());
    }
    let status = git_output(wt_path, &["status", "--porcelain"])?;
    if status.trim().is_empty() {
        return Ok(());
    }
    run_git(wt_path, &["add", "-A"])?;
    let _ = run_git(wt_path, &["reset", "-q", "HEAD", "--", ".gemini-task", ".gemini-swarm"]);
    if run_git(wt_path, &["diff", "--cached", "--quiet"]).is_ok() {
        return Ok(());
    }
    run_git(
        wt_path,
        &["commit", "-m", &format!("swarm({run_id}): {node_id}")],
    )?;
    Ok(())
}

fn run_git(dir: &Path, args: &[&str]) -> Result<()> {
    let out = Command::new("git")
        .arg("-C")
        .arg(dir)
        .args(args)
        .output()?;
    if !out.status.success() {
        bail!(
            "git {} failed: {}",
            args.join(" "),
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }
    Ok(())
}

fn git_output(dir: &Path, args: &[&str]) -> Result<String> {
    let out = Command::new("git")
        .arg("-C")
        .arg(dir)
        .args(args)
        .output()?;
    if !out.status.success() {
        bail!(
            "git {} failed: {}",
            args.join(" "),
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }
    Ok(String::from_utf8_lossy(&out.stdout).into_owned())
}

fn write_swarm_state(run_dir: &Path, state: &SwarmState) -> Result<()> {
    let mut state_bytes = serde_json::to_vec_pretty(state)?;
    state_bytes.push(b'\n');
    write_bytes_atomic(&run_dir.join("state.json"), &state_bytes, 0o600)?;
    let mut plan_bytes = serde_json::to_vec_pretty(&state.plan)?;
    plan_bytes.push(b'\n');
    write_bytes_atomic(&run_dir.join("plan.json"), &plan_bytes, 0o600)?;
    Ok(())
}
