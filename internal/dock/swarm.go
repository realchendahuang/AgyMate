package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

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
	MaxConcurrent int         `json:"max_concurrent,omitempty"`
	Tasks         []SwarmTask `json:"tasks"`
}

// SwarmNodeState is the runtime state of one node.
type SwarmNodeState struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"` // pending|running|done|failed|needs_human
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
	RunID       string                     `json:"run_id"`
	Goal        string                     `json:"goal"`
	ProjectRoot string                     `json:"project_root"`
	Status      string                     `json:"status"`
	StartedAt   string                     `json:"started_at,omitempty"`
	FinishedAt  string                     `json:"finished_at,omitempty"`
	Plan        SwarmPlan                  `json:"plan"`
	Nodes       map[string]*SwarmNodeState `json:"nodes"`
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
	if strings.TrimSpace(plan.ProjectRoot) == "" {
		return fmt.Errorf("plan.project_root 不能为空")
	}
	ids := map[string]bool{}
	for _, t := range plan.Tasks {
		if strings.TrimSpace(t.ID) == "" {
			return fmt.Errorf("task.id 不能为空")
		}
		if ids[t.ID] {
			return fmt.Errorf("task.id 重复：%s", t.ID)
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

// NewSwarmRunID returns a timestamped run id.
func NewSwarmRunID() string {
	return time.Now().Format("20060102-150405")
}

// RunSwarm executes a plan wave by wave using the native batch scheduler.
func (m *Manager) RunSwarm(ctx context.Context, plan SwarmPlan, runID string, resume bool, dryRun bool) (SwarmRunState, error) {
	if err := ValidateSwarmPlan(plan); err != nil {
		return SwarmRunState{}, err
	}
	root := CanonicalPath(plan.ProjectRoot)
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return SwarmRunState{}, fmt.Errorf("project_root 不存在：%s", root)
	}
	if runID == "" {
		runID = NewSwarmRunID()
	}
	runDir := SwarmStateDir(root, runID)
	if err := os.MkdirAll(filepath.Join(runDir, "worktrees"), 0o700); err != nil {
		return SwarmRunState{}, err
	}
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
				}
			}
		}
	}
	if err := writeSwarmState(runDir, state); err != nil {
		return state, err
	}
	if dryRun {
		state.Status = "planned"
		_ = writeSwarmState(runDir, state)
		return state, nil
	}

	waves, err := swarmTopoWaves(plan.Tasks)
	if err != nil {
		return state, err
	}
	byID := map[string]SwarmTask{}
	for _, t := range plan.Tasks {
		byID[t.ID] = t
	}
	baseRef := strings.TrimSpace(plan.BaseBranch)
	if baseRef == "" {
		baseRef = "HEAD"
	}
	maxConc := plan.MaxConcurrent
	if maxConc <= 0 {
		maxConc = 4
	}

	for _, wave := range waves {
		// Skip nodes already done when resuming.
		var pending []string
		for _, id := range wave {
			if resume && state.Nodes[id] != nil && state.Nodes[id].Status == "done" {
				continue
			}
			pending = append(pending, id)
		}
		if len(pending) == 0 {
			continue
		}
		spec := BatchSpec{BatchID: fmt.Sprintf("swarm-%s-%d", runID, time.Now().UnixNano()), MaxConcurrent: maxConc, AllowLegacy: true}
		for _, id := range pending {
			t := byID[id]
			dir := root
			branch := ""
			wtPath := ""
			if t.Worktree {
				branch = fmt.Sprintf("swarm/%s/%s", runID, id)
				wtPath = filepath.Join(runDir, "worktrees", id)
				if err := createSwarmWorktree(ctx, root, wtPath, branch, baseRef); err != nil {
					state.Nodes[id].Status = "failed"
					state.Nodes[id].Error = err.Error()
					state.Nodes[id].FinishedAt = time.Now().Format("2006-01-02T15:04:05")
					appendSwarmBoard(runDir, SwarmBoardEntry{Author: "agymate", Kind: "worktree_failed", Message: err.Error(), TaskID: id})
					_ = writeSwarmState(runDir, state)
					return state, err
				}
				dir = wtPath
				state.Nodes[id].Branch = branch
				state.Nodes[id].WorktreePath = wtPath
			}
			state.Nodes[id].Status = "running"
			state.Nodes[id].StartedAt = time.Now().Format("2006-01-02T15:04:05")
			briefText := t.BriefText
			if briefText == "" && t.Title != "" && t.Brief == "" {
				briefText = "# " + t.Title + "\n"
			}
			spec.Tasks = append(spec.Tasks, BatchTaskSpec{
				Dir:         dir,
				Brief:       t.Brief,
				BriefText:   briefText,
				Name:        t.ID,
				ConvTitle:   t.ConvTitle,
				Timeout:     t.Timeout,
				QualityGate: t.QualityGate,
				Mode:        t.Mode,
				Profile:     t.Profile,
				Model:       t.Model,
				Tool:        t.Tool,
				Notebook:    t.Notebook,
				Gem:         t.Gem,
				Attachments: t.Attachments,
			})
		}
		_ = writeSwarmState(runDir, state)
		manifest, err := m.StartBatch(ctx, spec)
		if err != nil {
			state.Status = "failed"
			state.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
			_ = writeSwarmState(runDir, state)
			return state, err
		}
		batchStatus, werr := m.WatchBatch(ctx, manifest.BatchID, 24*time.Hour)
		if werr != nil && batchStatus.Status == "" {
			state.Status = "failed"
			_ = writeSwarmState(runDir, state)
			return state, werr
		}
		for i, id := range pending {
			n := state.Nodes[id]
			if i < len(batchStatus.Tasks) {
				st := batchStatus.Tasks[i]
				n.TaskID = st.TaskID
				n.ConvID = st.ConvID
				n.ResultPath = st.ResultPath
				switch st.Status {
				case "done":
					n.Status = "done"
				case "failed", "timeout", "cancelled", "exited":
					n.Status = "failed"
					n.Error = st.Error
				default:
					n.Status = "failed"
					n.Error = "任务未完成：" + st.Status
				}
				n.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
				if st.ElapsedSec > 0 {
					n.ElapsedSec = st.ElapsedSec
				}
			}
			appendSwarmBoard(runDir, SwarmBoardEntry{Author: "agymate", Kind: "node_" + n.Status, Message: fmt.Sprintf("%s %s", id, n.Status), TaskID: id})
		}
		_ = writeSwarmState(runDir, state)
		for _, id := range pending {
			if state.Nodes[id].Status != "done" {
				state.Status = "failed"
				state.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
				_ = writeSwarmState(runDir, state)
				return state, fmt.Errorf("节点 %s 失败：%s", id, state.Nodes[id].Error)
			}
		}
	}
	state.Status = "done"
	state.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
	_ = writeSwarmState(runDir, state)
	return state, nil
}

// LoadSwarmRun reads .gemini-swarm/<run>/state.json.
func LoadSwarmRun(projectRoot, runID string) (SwarmRunState, error) {
	path := filepath.Join(SwarmStateDir(projectRoot, runID), "state.json")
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
	path := filepath.Join(SwarmStateDir(projectRoot, runID), "board.jsonl")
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
	root := state.ProjectRoot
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
				_ = autoCommitSwarmWorktree(ctx, n.WorktreePath, state.RunID, id)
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
			_ = runGit(ctx, root, "commit", "-m", "swarm: merge "+id)
		}
	}
	if cleanup {
		CleanSwarmRun(ctx, state)
	}
	state.Status = "merged"
	return state, nil
}

// CleanSwarmRun removes worktrees and branches.
func CleanSwarmRun(ctx context.Context, state SwarmRunState) {
	for _, n := range state.Nodes {
		if n.WorktreePath != "" {
			_ = runGit(ctx, state.ProjectRoot, "worktree", "remove", "--force", n.WorktreePath)
		}
		if n.Branch != "" {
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
	add := exec.CommandContext(ctx, "git", "-C", wtPath, "add", "-A", "--", ".", ":(exclude).gemini-task", ":(exclude).gemini-swarm")
	if addOut, addErr := add.CombinedOutput(); addErr != nil {
		return fmt.Errorf("git add worktree 失败：%v %s", addErr, strings.TrimSpace(string(addOut)))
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

func appendSwarmBoard(runDir string, entry SwarmBoardEntry) {
	path := filepath.Join(runDir, "board.jsonl")
	entries, _ := ReadSwarmBoard(filepath.Dir(filepath.Dir(runDir)), filepath.Base(runDir), 0)
	entry.Seq = len(entries) + 1
	entry.TS = time.Now().Format("2006-01-02T15:04:05")
	raw, _ := json.Marshal(entry)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}
