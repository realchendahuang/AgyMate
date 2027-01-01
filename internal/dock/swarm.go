package dock

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var swarmBoardMu sync.Mutex

// SwarmTask is one DAG node in a native swarm plan. The field names mirror
// GeminiDock's plan.json so existing plans keep working.
type SwarmTask struct {
	ID          string          `json:"id"`
	Title       string          `json:"title,omitempty"`
	Brief       string          `json:"brief,omitempty"`
	BriefText   string          `json:"brief_text,omitempty"`
	DependsOn   []string        `json:"depends_on,omitempty"`
	OwnedPaths  []string        `json:"owned_paths,omitempty"`
	Worktree    bool            `json:"worktree,omitempty"`
	ChatMode    bool            `json:"chat_mode,omitempty"`
	Mode        string          `json:"mode,omitempty"`
	Backend     string          `json:"backend,omitempty"`
	Profile     string          `json:"profile,omitempty"`
	Model       string          `json:"model,omitempty"`
	Tier        string          `json:"tier,omitempty"`
	Timeout     float64         `json:"timeout,omitempty"`
	QualityGate bool            `json:"quality_gate,omitempty"`
	ConvTitle   string          `json:"conv_title,omitempty"`
	Tool        string          `json:"tool,omitempty"`
	Notebook    string          `json:"notebook,omitempty"`
	Gem         string          `json:"gem,omitempty"`
	Attachments []string        `json:"attachments,omitempty"`
	Review      json.RawMessage `json:"review,omitempty"`
}

// SwarmPlan is the native swarm plan.
type SwarmPlan struct {
	Goal          string      `json:"goal"`
	ProjectRoot   string      `json:"project_root"`
	BaseBranch    string      `json:"base_branch,omitempty"`
	Backend       string      `json:"backend,omitempty"`
	MaxConcurrent int         `json:"max_concurrent,omitempty"`
	OnFull        string      `json:"on_full,omitempty"`
	Tasks         []SwarmTask `json:"tasks"`
}

// SwarmNodeState is the runtime state of one node.
type SwarmNodeState struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"` // pending|running|done|failed|needs_human|overflow
	TaskID       string  `json:"task_id,omitempty"`
	ConvID       string  `json:"conv_id,omitempty"`
	Branch       string  `json:"branch,omitempty"`
	WorktreePath string  `json:"worktree_path,omitempty"`
	ResultPath   string  `json:"result_path,omitempty"`
	Error        string  `json:"error,omitempty"`
	StartedAt    string  `json:"started_at,omitempty"`
	FinishedAt   string  `json:"finished_at,omitempty"`
	ElapsedSec   float64 `json:"elapsed_sec,omitempty"`
}

// SwarmRunState is persisted at .gemini-swarm/<run_id>/state.json.
type SwarmRunState struct {
	RunID          string                     `json:"run_id"`
	Goal           string                     `json:"goal"`
	ProjectRoot    string                     `json:"project_root"`
	Status         string                     `json:"status"`
	StartedAt      string                     `json:"started_at,omitempty"`
	FinishedAt     string                     `json:"finished_at,omitempty"`
	FallbackAction string                     `json:"fallback_action,omitempty"`
	FallbackReason string                     `json:"fallback_reason,omitempty"`
	OverflowNodes  []string                   `json:"overflow_nodes,omitempty"`
	OverflowNotice string                     `json:"overflow_notice,omitempty"`
	SlotsRunning   int                        `json:"slots_running,omitempty"`
	SlotsMax       int                        `json:"slots_max,omitempty"`
	SlotsAvailable int                        `json:"slots_available,omitempty"`
	Plan           SwarmPlan                  `json:"plan"`
	Nodes          map[string]*SwarmNodeState `json:"nodes"`
}

// SwarmBoardEntry is one append-only board.jsonl row.
type SwarmBoardEntry struct {
	Seq     int    `json:"seq"`
	TS      string `json:"ts"`
	Author  string `json:"author"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
	TaskID  string `json:"task_id,omitempty"`
}

// LoadSwarmPlan reads and validates a plan.json.
func LoadSwarmPlan(path string) (SwarmPlan, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return SwarmPlan{}, err
	}
	var plan SwarmPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return SwarmPlan{}, fmt.Errorf("解析 plan.json 失败：%w", err)
	}
	return plan, nil
}

// ValidateSwarmPlan checks IDs, dependencies, cycles, and owned-path overlap.
func ValidateSwarmPlan(plan SwarmPlan) error {
	if len(plan.Tasks) == 0 {
		return fmt.Errorf("plan.tasks 不能为空")
	}
	if strings.TrimSpace(plan.ProjectRoot) == "" || strings.ContainsRune(plan.ProjectRoot, '\x00') {
		return fmt.Errorf("plan.project_root 不能为空或包含空字节")
	}
	if strings.ContainsRune(plan.BaseBranch, '\x00') {
		return fmt.Errorf("plan.base_branch 包含非法空字节")
	}
	ids := map[string]bool{}
	for _, t := range plan.Tasks {
		if err := ValidateSwarmTaskID(t.ID); err != nil {
			return err
		}
		if ids[t.ID] {
			return fmt.Errorf("task.id 重复：%s", t.ID)
		}
		if strings.ContainsRune(t.Brief, '\x00') {
			return fmt.Errorf("task %s 的 brief 路径包含非法空字节", t.ID)
		}
		for _, op := range t.OwnedPaths {
			if strings.ContainsRune(op, '\x00') {
				return fmt.Errorf("task %s 的 owned_paths 包含非法空字节", t.ID)
			}
			clean := filepath.ToSlash(strings.TrimSpace(op))
			if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || strings.HasSuffix(clean, "/..") {
				return fmt.Errorf("task %s 的 owned_paths 包含越界路径：%q", t.ID, op)
			}
		}
		ids[t.ID] = true
	}
	for _, t := range plan.Tasks {
		for _, dep := range t.DependsOn {
			if !ids[dep] {
				return fmt.Errorf("task %s 依赖不存在的节点 %s", t.ID, dep)
			}
			if dep == t.ID {
				return fmt.Errorf("task %s 不能依赖自身", t.ID)
			}
		}
		if strings.TrimSpace(t.Brief) == "" && strings.TrimSpace(t.BriefText) == "" && strings.TrimSpace(t.Title) == "" {
			return fmt.Errorf("task %s 需要 brief / brief_text / title", t.ID)
		}
	}
	if _, err := swarmTopoWaves(plan.Tasks); err != nil {
		return err
	}
	for i := 0; i < len(plan.Tasks); i++ {
		for j := i + 1; j < len(plan.Tasks); j++ {
			if overlap := ownedPathsOverlap(plan.Tasks[i].OwnedPaths, plan.Tasks[j].OwnedPaths); overlap != "" {
				return fmt.Errorf("task %s 与 %s 的 owned_paths 冲突：%s", plan.Tasks[i].ID, plan.Tasks[j].ID, overlap)
			}
		}
	}
	return nil
}

// SwarmWaves returns topological dependency waves for a plan.
func SwarmWaves(plan SwarmPlan) ([][]string, error) {
	return swarmTopoWaves(plan.Tasks)
}

// swarmTopoWaves groups tasks into dependency waves.
func swarmTopoWaves(tasks []SwarmTask) ([][]string, error) {
	deps := map[string][]string{}
	byID := map[string]SwarmTask{}
	for _, t := range tasks {
		deps[t.ID] = append([]string(nil), t.DependsOn...)
		byID[t.ID] = t
	}
	state := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	var order []string
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("检测到依赖环：%s", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dep := range deps[id] {
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("依赖不存在：%s -> %s", id, dep)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = 2
		order = append(order, id)
		return nil
	}
	ids := make([]string, 0, len(tasks))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	done := map[string]bool{}
	var waves [][]string
	for len(done) < len(order) {
		var wave []string
		for _, id := range order {
			if done[id] {
				continue
			}
			ready := true
			for _, dep := range deps[id] {
				if !done[dep] {
					ready = false
					break
				}
			}
			if ready {
				wave = append(wave, id)
			}
		}
		if len(wave) == 0 {
			return nil, fmt.Errorf("无法推进依赖拓扑")
		}
		sort.Strings(wave)
		for _, id := range wave {
			done[id] = true
		}
		waves = append(waves, wave)
	}
	return waves, nil
}

func ownedPathsOverlap(a, b []string) string {
	for _, pa := range a {
		pa = normalizeOwnedPath(pa)
		if pa == "" {
			continue
		}
		for _, pb := range b {
			pb = normalizeOwnedPath(pb)
			if pb == "" {
				continue
			}
			if pathPrefixOverlap(pa, pb) {
				return pa + " <-> " + pb
			}
		}
	}
	return ""
}

func normalizeOwnedPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	return p
}

func pathPrefixOverlap(a, b string) bool {
	if a == b {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// SwarmStateDir returns .gemini-swarm/<run_id> under projectRoot.
func SwarmStateDir(projectRoot, runID string) string {
	return filepath.Join(projectRoot, ".gemini-swarm", runID)
}

// SwarmStateDirSafe validates runID and guarantees the returned state directory
// stays strictly inside <projectRoot>/.gemini-swarm without symlink escapes.
func SwarmStateDirSafe(projectRoot, runID string) (string, error) {
	root := CanonicalPath(projectRoot)
	if root == "" || strings.ContainsRune(root, '\x00') {
		return "", fmt.Errorf("project_root 无效")
	}
	runID = strings.TrimSpace(runID)
	if err := ValidateSwarmRunID(runID); err != nil {
		return "", err
	}
	base := filepath.Join(root, ".gemini-swarm")
	return ResolveContainedPath(base, runID)
}

// NewSwarmRunID returns a timestamped run id.
func NewSwarmRunID() string {
	return time.Now().Format("20060102-150405")
}

// RunSwarm executes a plan using a dynamic in-degree ready-queue concurrent scheduler
// so newly unblocked nodes start immediately without waiting for slower sibling nodes.
func swarmUsesDesktopBackend(plan SwarmPlan) bool {
	if isNonDesktopBackendRequest(plan.Backend) {
		return false
	}
	for _, t := range plan.Tasks {
		eff := firstNonEmptyStr(t.Backend, plan.Backend)
		if !isNonDesktopBackendRequest(eff) {
			return true
		}
	}
	return false
}

func (m *Manager) RunSwarm(ctx context.Context, plan SwarmPlan, runID string, resume bool, dryRun bool) (SwarmRunState, error) {
	if err := ValidateSwarmPlan(plan); err != nil {
		return SwarmRunState{}, err
	}
	root := CanonicalPath(plan.ProjectRoot)
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return SwarmRunState{}, fmt.Errorf("project_root 不存在：%s", root)
	}
	runID = strings.TrimSpace(runID)
	if runID == "" {
		runID = NewSwarmRunID()
	}
	usesDesktop := swarmUsesDesktopBackend(plan)
	if !dryRun && usesDesktop {
		if blocked := m.Engine().EvaluateOffloadGate(BackendDesktop, false); blocked != nil {
			return SwarmRunState{
				RunID:          runID,
				Goal:           plan.Goal,
				ProjectRoot:    root,
				Status:         "fallback",
				FallbackAction: blocked.FallbackAction,
				FallbackReason: blocked.FallbackReason,
				Plan:           plan,
				Nodes:          map[string]*SwarmNodeState{},
			}, blocked
		}
	}
	runDir, err := SwarmStateDirSafe(root, runID)
	if err != nil {
		return SwarmRunState{}, err
	}
	if err := os.MkdirAll(filepath.Join(runDir, "worktrees"), 0o700); err != nil {
		return SwarmRunState{}, err
	}
	maxConc := ClampMaxConcurrent(plan.MaxConcurrent, DefaultBatchMaxConcurrent)
	plan.MaxConcurrent = maxConc
	state := SwarmRunState{
		RunID:       runID,
		Goal:        plan.Goal,
		ProjectRoot: root,
		Status:      "running",
		StartedAt:   time.Now().Format("2006-01-02T15:04:05"),
		Plan:        plan,
		Nodes:       map[string]*SwarmNodeState{},
	}
	for _, t := range plan.Tasks {
		state.Nodes[t.ID] = &SwarmNodeState{ID: t.ID, Status: "pending"}
	}
	if resume {
		if prev, err := LoadSwarmRun(root, runID); err == nil {
			for id, n := range prev.Nodes {
				if cur, ok := state.Nodes[id]; ok {
					cur.Status = n.Status
					cur.TaskID = n.TaskID
					cur.ConvID = n.ConvID
					cur.Branch = n.Branch
					cur.WorktreePath = n.WorktreePath
					cur.ResultPath = n.ResultPath
					cur.Error = n.Error
					cur.StartedAt = n.StartedAt
					cur.FinishedAt = n.FinishedAt
					cur.ElapsedSec = n.ElapsedSec
				}
			}
		}
	}
	if err := writeSwarmState(runDir, state); err != nil {
		return state, err
	}
	if dryRun {
		state.Status = "planned"
		writeSwarmStateWarn(m.Engine().logf, runDir, state, "dry-run")
		return state, nil
	}

	// Build dependency graph (remainingDeps / dependents).
	byID := make(map[string]SwarmTask, len(plan.Tasks))
	remainingDeps := make(map[string]int, len(plan.Tasks))
	dependents := make(map[string][]string, len(plan.Tasks))
	terminal := make(map[string]bool, len(plan.Tasks))
	for _, t := range plan.Tasks {
		byID[t.ID] = t
		if resume && state.Nodes[t.ID] != nil && state.Nodes[t.ID].Status == "done" {
			terminal[t.ID] = true
		}
	}
	for _, t := range plan.Tasks {
		if terminal[t.ID] {
			continue
		}
		seenDep := make(map[string]bool, len(t.DependsOn))
		for _, dep := range t.DependsOn {
			if seenDep[dep] {
				continue
			}
			seenDep[dep] = true
			if terminal[dep] {
				continue
			}
			remainingDeps[t.ID]++
			dependents[dep] = append(dependents[dep], t.ID)
		}
	}
	for dep := range dependents {
		sort.Strings(dependents[dep])
	}

	baseRef := strings.TrimSpace(plan.BaseBranch)
	if baseRef == "" {
		baseRef = "HEAD"
	}

	readyCh := make(chan string, len(plan.Tasks))
	var stateMu sync.Mutex
	var wtMu sync.Mutex
	readyClosed := false

	maybeCloseReadyLocked := func() {
		if !readyClosed && len(terminal) == len(plan.Tasks) {
			readyClosed = true
			close(readyCh)
		}
	}

	cascadeFailLocked := func(failedID string) {
		queue := append([]string(nil), dependents[failedID]...)
		for len(queue) > 0 {
			depID := queue[0]
			queue = queue[1:]
			if terminal[depID] {
				continue
			}
			terminal[depID] = true
			n := state.Nodes[depID]
			n.Status = "failed"
			n.Error = fmt.Sprintf("前置节点 %s 失败", failedID)
			n.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
			appendSwarmBoard(runDir, SwarmBoardEntry{
				Author:  "agymate",
				Kind:    "node_failed",
				Message: fmt.Sprintf("%s failed: %s", depID, n.Error),
				TaskID:  depID,
			})
			queue = append(queue, dependents[depID]...)
		}
	}

	// Enqueue all initially ready nodes (in-degree == 0) in deterministic order.
	var initialReady []string
	pendingCount := 0
	for _, t := range plan.Tasks {
		if !terminal[t.ID] {
			pendingCount++
			if remainingDeps[t.ID] == 0 {
				initialReady = append(initialReady, t.ID)
			}
		}
	}
	sort.Strings(initialReady)

	workerCount := maxConc
	if usesDesktop && pendingCount > 0 && m.Engine().SlotOverflowPolicy(plan.OnFull) == OverflowPolicyFallback {
		running, maxR, avail := m.Engine().SlotCapacity()
		state.SlotsRunning = running
		state.SlotsMax = maxR
		state.SlotsAvailable = avail

		if avail <= 0 {
			nowISO := time.Now().Format("2006-01-02T15:04:05")
			var overflowNodes []string
			for _, t := range plan.Tasks {
				if terminal[t.ID] {
					continue
				}
				overflowNodes = append(overflowNodes, t.ID)
			}
			sort.Strings(overflowNodes)
			notice := fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（%d/%d），全部 %d 个蜂群节点已转原生接管（%s）。请立即使用原生 /swarm 或 invoke_subagent 并行承接。", running, maxR, len(overflowNodes), strings.Join(overflowNodes, ", "))
			for _, id := range overflowNodes {
				terminal[id] = true
				n := state.Nodes[id]
				n.Status = "overflow"
				n.Error = notice
				n.FinishedAt = nowISO
			}
			state.Status = "overflow"
			state.FinishedAt = nowISO
			state.FallbackAction = "native_swarm"
			state.FallbackReason = "slots_full"
			state.OverflowNodes = overflowNodes
			state.OverflowNotice = notice
			writeSwarmStateWarn(m.Engine().logf, runDir, state, "run-overflow")
			appendSwarmBoard(runDir, SwarmBoardEntry{
				Author:  "agymate",
				Kind:    "overflow_native_swarm",
				Message: notice,
			})
			m.Engine().logf("%s", notice)
			return state, &DispatchBlockedError{
				ExitCode:       ExitSlotsFull,
				FallbackAction: "native_swarm",
				FallbackReason: "slots_full",
				SlotsRunning:   running,
				SlotsMax:       maxR,
				SlotsAvailable: 0,
				OverflowItems:  overflowNodes,
				Message:        notice,
			}
		}

		if avail < len(initialReady) {
			nowISO := time.Now().Format("2006-01-02T15:04:05")
			excess := append([]string(nil), initialReady[avail:]...)
			initialReady = initialReady[:avail]
			if workerCount > avail {
				workerCount = avail
			}
			overflowSet := map[string]struct{}{}
			queue := append([]string(nil), excess...)
			for len(queue) > 0 {
				oid := queue[0]
				queue = queue[1:]
				if terminal[oid] {
					continue
				}
				terminal[oid] = true
				overflowSet[oid] = struct{}{}
				queue = append(queue, dependents[oid]...)
			}
			overflowNodes := sortedKeys(overflowSet)
			notice := fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 当前剩余 %d 个槽位（%d/%d），前 %d 个就绪节点已投入 Gemini.app，超出节点（%s）已立即溢出。请主控 AI 立即用原生 /swarm 或 invoke_subagent 并行接管上述溢出节点。", avail, running, maxR, avail, strings.Join(overflowNodes, ", "))
			for _, id := range overflowNodes {
				n := state.Nodes[id]
				n.Status = "overflow"
				n.Error = notice
				n.FinishedAt = nowISO
			}
			state.FallbackAction = "native_swarm"
			state.FallbackReason = "slots_full"
			state.OverflowNodes = overflowNodes
			state.OverflowNotice = notice
			writeSwarmStateWarn(m.Engine().logf, runDir, state, "partial-overflow")
			appendSwarmBoard(runDir, SwarmBoardEntry{
				Author:  "agymate",
				Kind:    "overflow_native_swarm",
				Message: notice,
			})
			m.Engine().logf("%s", notice)
		}
	}

	for _, id := range initialReady {
		readyCh <- id
	}
	maybeCloseReadyLocked()

	if workerCount > len(plan.Tasks) {
		workerCount = len(plan.Tasks)
	}
	if workerCount < 1 {
		workerCount = 1
	}

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range readyCh {
				t := byID[id]
				dir := root
				branch := ""
				wtPath := ""
				if t.Worktree {
					branch = fmt.Sprintf("swarm/%s/%s", runID, id)
					var wtErr error
					wtPath, wtErr = ResolveContainedPath(filepath.Join(runDir, "worktrees"), id)
					if wtErr == nil {
						wtMu.Lock()
						wtErr = createSwarmWorktree(ctx, root, wtPath, branch, baseRef)
						wtMu.Unlock()
					}
					if wtErr != nil {
						stateMu.Lock()
						if !terminal[id] {
							terminal[id] = true
							n := state.Nodes[id]
							n.Status = "failed"
							n.Error = wtErr.Error()
							n.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
							appendSwarmBoard(runDir, SwarmBoardEntry{Author: "agymate", Kind: "worktree_failed", Message: wtErr.Error(), TaskID: id})
							appendSwarmBoard(runDir, SwarmBoardEntry{Author: "agymate", Kind: "node_failed", Message: fmt.Sprintf("%s failed: %s", id, wtErr.Error()), TaskID: id})
							cascadeFailLocked(id)
							writeSwarmStateWarn(m.Engine().logf, runDir, state, "worktree-failed:"+id)
							maybeCloseReadyLocked()
						}
						stateMu.Unlock()
						continue
					}
					dir = wtPath
				}

				stateMu.Lock()
				if terminal[id] {
					stateMu.Unlock()
					continue
				}
				n := state.Nodes[id]
				n.Status = "running"
				n.Error = ""
				n.StartedAt = time.Now().Format("2006-01-02T15:04:05")
				if t.Worktree {
					n.Branch = branch
					n.WorktreePath = wtPath
				}
				writeSwarmStateWarn(m.Engine().logf, runDir, state, "node-running:"+id)
				stateMu.Unlock()

				appendSwarmBoard(runDir, SwarmBoardEntry{
					Author:  "agymate",
					Kind:    "node_started",
					Message: fmt.Sprintf("%s started", id),
					TaskID:  id,
				})

				briefText := t.BriefText
				if briefText == "" && t.Title != "" && t.Brief == "" {
					briefText = "# " + t.Title + "\n"
				}
				runOpts := RunOptions{
					Dir:           dir,
					BriefPath:     t.Brief,
					BriefText:     briefText,
					ConvTitle:     t.ConvTitle,
					TimeoutMin:    t.Timeout,
					QualityGate:   t.QualityGate,
					Mode:          t.Mode,
					Backend:       firstNonEmptyStr(t.Backend, plan.Backend),
					Profile:       t.Profile,
					Model:         t.Model,
					RequestedTier: t.Tier,
					Tool:          t.Tool,
					Notebook:      t.Notebook,
					Gem:           t.Gem,
					Attachments:   append([]string(nil), t.Attachments...),
					NewConv:       true,
					ManagedByHub:  true,
					BatchID:       fmt.Sprintf("swarm-%s", runID),
				}
				res := m.Engine().Run(ctx, runOpts)

				stateMu.Lock()
				n = state.Nodes[id]
				n.TaskID = res.TaskID
				n.ConvID = res.ConvID
				n.ResultPath = res.ResultPath
				n.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
				if res.ElapsedSec > 0 {
					n.ElapsedSec = res.ElapsedSec
				}
				succeeded := res.Status == "done" && res.ExitCode == 0
				if succeeded {
					n.Status = "done"
					n.Error = ""
					terminal[id] = true
					for _, depID := range dependents[id] {
						if terminal[depID] {
							continue
						}
						remainingDeps[depID]--
						if remainingDeps[depID] == 0 {
							readyCh <- depID
						}
					}
				} else {
					n.Status = "failed"
					n.Error = firstNonEmptyStr(res.Error, "任务未完成："+res.Status)
					terminal[id] = true
					cascadeFailLocked(id)
				}
				writeSwarmStateWarn(m.Engine().logf, runDir, state, "node-finished:"+id)
				maybeCloseReadyLocked()
				nodeStatus := n.Status
				nodeErr := n.Error
				stateMu.Unlock()

				msg := fmt.Sprintf("%s %s", id, nodeStatus)
				if nodeErr != "" {
					msg = fmt.Sprintf("%s %s: %s", id, nodeStatus, nodeErr)
				}
				appendSwarmBoard(runDir, SwarmBoardEntry{
					Author:  "agymate",
					Kind:    "node_" + nodeStatus,
					Message: msg,
					TaskID:  id,
				})
			}
		}()
	}
	wg.Wait()

	var firstFailedID string
	hasOverflow := len(state.OverflowNodes) > 0
	for _, t := range plan.Tasks {
		n := state.Nodes[t.ID]
		if n != nil && n.Status == "overflow" {
			hasOverflow = true
			continue
		}
		if n == nil || n.Status != "done" {
			if firstFailedID == "" {
				firstFailedID = t.ID
			}
		}
	}
	state.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
	if firstFailedID != "" {
		state.Status = "failed"
		writeSwarmStateWarn(m.Engine().logf, runDir, state, "run-failed")
		return state, fmt.Errorf("节点 %s 失败：%s", firstFailedID, state.Nodes[firstFailedID].Error)
	}
	if hasOverflow {
		state.Status = "partial_overflow"
		writeSwarmStateWarn(m.Engine().logf, runDir, state, "run-partial-overflow")
		return state, nil
	}
	state.Status = "done"
	writeSwarmStateWarn(m.Engine().logf, runDir, state, "run-done")
	return state, nil
}

// LoadSwarmRun reads .gemini-swarm/<run>/state.json.
func LoadSwarmRun(projectRoot, runID string) (SwarmRunState, error) {
	runDir, err := SwarmStateDirSafe(projectRoot, runID)
	if err != nil {
		return SwarmRunState{}, err
	}
	path, err := ResolveContainedPath(runDir, "state.json")
	if err != nil {
		return SwarmRunState{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return SwarmRunState{}, err
	}
	var state SwarmRunState
	if err := json.Unmarshal(raw, &state); err != nil {
		return SwarmRunState{}, err
	}
	if state.Nodes == nil {
		state.Nodes = map[string]*SwarmNodeState{}
	}
	return state, nil
}

// ReadSwarmBoard reads board.jsonl entries.
func ReadSwarmBoard(projectRoot, runID string, tail int) ([]SwarmBoardEntry, error) {
	runDir, err := SwarmStateDirSafe(projectRoot, runID)
	if err != nil {
		return nil, err
	}
	path, err := ResolveContainedPath(runDir, "board.jsonl")
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []SwarmBoardEntry
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e SwarmBoardEntry
		if json.Unmarshal([]byte(line), &e) == nil {
			out = append(out, e)
		}
	}
	if tail > 0 && len(out) > tail {
		out = out[len(out)-tail:]
	}
	return out, nil
}

// MergeSwarmRun squash-merges done node branches in topological order.
func MergeSwarmRun(ctx context.Context, state SwarmRunState, dryRun bool, verifyCmd string, cleanup bool) (SwarmRunState, error) {
	runDir, err := SwarmStateDirSafe(state.ProjectRoot, state.RunID)
	if err != nil {
		return state, err
	}
	worktreesBase := filepath.Join(runDir, "worktrees")
	root := CanonicalPath(state.ProjectRoot)
	if dirty, err := gitDirty(ctx, root); err != nil {
		return state, err
	} else if dirty {
		return state, fmt.Errorf("目标仓库有未提交改动，拒绝合并")
	}
	waves, err := swarmTopoWaves(state.Plan.Tasks)
	if err != nil {
		return state, err
	}
	for _, wave := range waves {
		for _, id := range wave {
			n := state.Nodes[id]
			if n == nil || n.Status != "done" || n.Branch == "" {
				continue
			}
			if !dryRun && n.WorktreePath != "" {
				safeWT, werr := EnsurePathWithin(worktreesBase, n.WorktreePath)
				if werr != nil {
					return state, fmt.Errorf("worktree 路径校验失败（%s）：%w", id, werr)
				}
				if cerr := autoCommitSwarmWorktree(ctx, safeWT, state.RunID, id); cerr != nil {
					return state, fmt.Errorf("快照提交 %s 失败（已保留 worktree 防止丢代码）：%w", id, cerr)
				}
			}
			if dryRun {
				continue
			}
			if err := runGit(ctx, root, "merge", "--squash", n.Branch); err != nil {
				_ = runGit(ctx, root, "reset", "--hard", "HEAD")
				return state, fmt.Errorf("合并 %s 失败：%w", id, err)
			}
			if strings.TrimSpace(verifyCmd) != "" {
				if err := runShell(ctx, root, verifyCmd); err != nil {
					_ = runGit(ctx, root, "reset", "--hard", "HEAD")
					return state, fmt.Errorf("验收命令失败，已回滚：%w", err)
				}
			}
			if runGit(ctx, root, "diff", "--cached", "--quiet") != nil {
				if err := runGit(ctx, root, "commit", "-m", "swarm: merge "+id); err != nil {
					_ = runGit(ctx, root, "reset", "--hard", "HEAD")
					return state, fmt.Errorf("提交合并 %s 失败：%w", id, err)
				}
			}
		}
	}
	if cleanup {
		CleanSwarmRun(ctx, state)
	}
	state.Status = "merged"
	return state, nil
}

// CleanSwarmRun removes worktrees and branches strictly contained in the swarm run's worktrees dir.
func CleanSwarmRun(ctx context.Context, state SwarmRunState) {
	runDir, err := SwarmStateDirSafe(state.ProjectRoot, state.RunID)
	if err != nil {
		return
	}
	worktreesBase := filepath.Join(runDir, "worktrees")
	expectedBranchPrefix := fmt.Sprintf("swarm/%s/", state.RunID)
	for _, n := range state.Nodes {
		if n == nil {
			continue
		}
		if n.WorktreePath != "" {
			if safeWT, werr := EnsurePathWithin(worktreesBase, n.WorktreePath); werr == nil {
				_ = runGit(ctx, state.ProjectRoot, "worktree", "remove", "--force", safeWT)
			}
		}
		if n.Branch != "" && strings.HasPrefix(n.Branch, expectedBranchPrefix) {
			_ = runGit(ctx, state.ProjectRoot, "branch", "-D", n.Branch)
		}
	}
}

func createSwarmWorktree(ctx context.Context, root, path, branch, baseRef string) error {
	// Reuse an existing worktree/branch on resume.
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := runGit(ctx, root, "rev-parse", "--verify", baseRef); err != nil {
		if baseRef != "HEAD" {
			baseRef = "HEAD"
		} else {
			return fmt.Errorf("base_ref 无效 %s：%w", baseRef, err)
		}
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "worktree", "add", "-b", branch, path, baseRef)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Branch may already exist (resume); retry without -b.
		cmd = exec.CommandContext(ctx, "git", "-C", root, "worktree", "add", path, branch)
		out2, err2 := cmd.CombinedOutput()
		if err2 != nil {
			return fmt.Errorf("git worktree add 失败：%v\n%s%s", err, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}
	return nil
}

func gitDirty(ctx context.Context, root string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, ".gemini-swarm") || strings.Contains(line, ".gemini-task") || strings.Contains(line, "plan.json") {
			continue
		}
		return true, nil
	}
	return false, nil
}

// autoCommitSwarmWorktree snapshots uncommitted node output before merging.
func autoCommitSwarmWorktree(ctx context.Context, wtPath, runID, nodeID string) error {
	if st, err := os.Stat(wtPath); err != nil || !st.IsDir() {
		return nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", wtPath, "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return err
	}
	// Stage all non-ignored changes first, then unstage runtime metadata directories
	// so repos that already ignore .gemini-task/.gemini-swarm never fail git add.
	add := exec.CommandContext(ctx, "git", "-C", wtPath, "add", "-A")
	if addOut, addErr := add.CombinedOutput(); addErr != nil {
		return fmt.Errorf("git add worktree 失败：%v %s", addErr, strings.TrimSpace(string(addOut)))
	}
	_ = exec.CommandContext(ctx, "git", "-C", wtPath, "reset", "-q", "HEAD", "--", ".gemini-task", ".gemini-swarm").Run()
	if runGit(ctx, wtPath, "diff", "--cached", "--quiet") == nil {
		return nil
	}
	commit := exec.CommandContext(ctx, "git", "-C", wtPath, "commit", "-m", fmt.Sprintf("swarm(%s): %s", runID, nodeID))
	if commitOut, commitErr := commit.CombinedOutput(); commitErr != nil {
		msg := strings.TrimSpace(string(commitOut))
		if strings.Contains(msg, "nothing to commit") || strings.Contains(msg, "no changes added") {
			return nil
		}
		return fmt.Errorf("git commit worktree 失败：%v %s", commitErr, msg)
	}
	return nil
}

func runGit(ctx context.Context, root string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runShell(ctx context.Context, dir, command string) error {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func writeSwarmState(runDir string, state SwarmRunState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := AtomicWriteFile(filepath.Join(runDir, "state.json"), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	planRaw, err := json.MarshalIndent(state.Plan, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(filepath.Join(runDir, "plan.json"), append(planRaw, '\n'), 0o600)
}

func writeSwarmStateWarn(logf func(string, ...any), runDir string, state SwarmRunState, op string) {
	if err := writeSwarmState(runDir, state); err != nil {
		if logf != nil {
			logf("[swarm] warn: writeSwarmState(%s, run=%s) 写盘失败: %v", op, state.RunID, err)
		} else {
			fmt.Fprintf(os.Stderr, "[swarm] warn: writeSwarmState(%s, run=%s) 写盘失败: %v\n", op, state.RunID, err)
		}
	}
}

func appendSwarmBoard(runDir string, entry SwarmBoardEntry) {
	swarmBoardMu.Lock()
	defer swarmBoardMu.Unlock()
	path := filepath.Join(runDir, "board.jsonl")
	seq := 1
	if rf, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(rf)
		sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) != "" {
				seq++
			}
		}
		_ = rf.Close()
	}
	entry.Seq = seq
	entry.TS = time.Now().Format("2006-01-02T15:04:05")
	raw, _ := json.Marshal(entry)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}
