package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBatchMaxConcurrent mirrors GeminiDock's batch default concurrency.
	DefaultBatchMaxConcurrent = 4
	batchPollInterval         = 750 * time.Millisecond
	batchManifestLimit        = 20
)

var batchIDSanitizer = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// BatchTaskSpec is one task inside a native batch spec. It accepts the core
// GeminiDock fields used by the CLI: dir, brief / brief_text, timeout, poll,
// conv_title and quality_gate.
type BatchTaskSpec struct {
	Dir           string   `json:"dir"`
	Brief         string   `json:"brief,omitempty"`
	BriefText     string   `json:"brief_text,omitempty"`
	ConvID        string   `json:"conv_id,omitempty"`
	ConvTitle     string   `json:"conv_title,omitempty"`
	Name          string   `json:"name,omitempty"`
	ID            string   `json:"id,omitempty"`
	Timeout       float64  `json:"timeout,omitempty"`
	Poll          float64  `json:"poll,omitempty"`
	QualityGate   bool     `json:"quality_gate,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	Profile       string   `json:"profile,omitempty"`
	Model         string   `json:"model,omitempty"`
	Tool          string   `json:"tool,omitempty"`
	Notebook      string   `json:"notebook,omitempty"`
	Gem           string   `json:"gem,omitempty"`
	Attachments   []string `json:"attachments,omitempty"`
	Worktree      bool     `json:"worktree,omitempty"`
	RequestedTier string   `json:"tier,omitempty"`
}

// BatchSpec is a native batch dispatch spec. It accepts either a bare task
// array or {"batch_id": "...", "max_concurrent": N, "tasks": [...]}.
type BatchSpec struct {
	BatchID       string          `json:"batch_id,omitempty"`
	MaxConcurrent int             `json:"max_concurrent,omitempty"`
	AllowLegacy   bool            `json:"allow_legacy,omitempty"`
	Tasks         []BatchTaskSpec `json:"tasks"`
}

// BatchTaskRecord is the on-disk manifest entry, wire-compatible with GeminiDock's
// batches/<batch_id>.json format.
type BatchTaskRecord struct {
	TaskID     string `json:"task_id"`
	PID        int    `json:"pid,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Name       string `json:"name,omitempty"`
	ResultPath string `json:"result_path,omitempty"`
	StateFile  string `json:"state_file,omitempty"`
	LogPath    string `json:"log_path,omitempty"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
}

// BatchManifest is persisted at <stateDir>/batches/<batch_id>.json.
type BatchManifest struct {
	BatchID       string            `json:"batch_id"`
	CreatedAt     string            `json:"created_at"`
	MaxConcurrent int               `json:"max_concurrent,omitempty"`
	Tasks         []BatchTaskRecord `json:"tasks"`
}

// BatchTaskStatus is the live status of one batch task.
type BatchTaskStatus struct {
	TaskID     string  `json:"taskId"`
	Status     string  `json:"status"`
	AppState   string  `json:"appState,omitempty"`
	Dir        string  `json:"dir,omitempty"`
	ConvID     string  `json:"convId,omitempty"`
	ResultPath string  `json:"resultPath,omitempty"`
	Error      string  `json:"error,omitempty"`
	ElapsedSec float64 `json:"elapsedSec,omitempty"`
	PID        int     `json:"pid,omitempty"`
}

// BatchStatus is the live status of a whole batch.
type BatchStatus struct {
	BatchID   string            `json:"batchId"`
	Status    string            `json:"status"` // running | done | partial | failed
	Total     int               `json:"total"`
	Done      int               `json:"done"`
	Active    int               `json:"active"`
	Failed    int               `json:"failed"`
	CreatedAt string            `json:"createdAt,omitempty"`
	Tasks     []BatchTaskStatus `json:"tasks"`
}

// ParseBatchSpec accepts a JSON array or an object with a tasks array.
func ParseBatchSpec(raw []byte) (BatchSpec, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return BatchSpec{}, fmt.Errorf("batch 规格为空")
	}
	if strings.HasPrefix(trimmed, "[") {
		var tasks []BatchTaskSpec
		if err := json.Unmarshal(raw, &tasks); err != nil {
			return BatchSpec{}, fmt.Errorf("解析 batch 任务数组失败：%w", err)
		}
		return BatchSpec{Tasks: tasks}, nil
	}
	var spec BatchSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return BatchSpec{}, fmt.Errorf("解析 batch 规格失败：%w", err)
	}
	if len(spec.Tasks) == 0 {
		return BatchSpec{}, fmt.Errorf("batch 规格必须包含非空 tasks 数组")
	}
	return spec, nil
}

func sanitizeBatchID(raw string) string {
	id := strings.Trim(batchIDSanitizer.ReplaceAllString(strings.TrimSpace(raw), "-"), "-")
	if id == "" {
		id = "batch-" + time.Now().Format("20060102-150405")
	}
	return id
}

// StartBatch validates a batch spec, writes its manifest, and starts a
// concurrency-limited scheduler inside the Hub process. It returns as soon as
// the manifest is on disk; use WatchBatch/ReadBatch to observe progress.
func (m *Manager) StartBatch(ctx context.Context, spec BatchSpec) (BatchManifest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	engine := m.Engine()
	if paused, receipt := engine.IsPaused(); paused {
		reason := "停工熔断生效中"
		if receipt != nil && receipt.Reason != "" {
			reason = fmt.Sprintf("停工熔断生效中（%s），请先恢复派发", receipt.Reason)
		}
		return BatchManifest{}, fmt.Errorf("%s", reason)
	}
	if len(spec.Tasks) == 0 {
		return BatchManifest{}, fmt.Errorf("batch 任务列表不能为空")
	}
	if !spec.AllowLegacy {
		legacy := NewFleetCollector("").Collect(true, 5)
		if legacy.ActiveCount > 0 {
			return BatchManifest{}, fmt.Errorf("检测到 %d 个遗留 Python 任务仍在运行；等它们结束，或显式传 allow_legacy/--allow-legacy 后再启动原生 batch", legacy.ActiveCount)
		}
	}
	maxConcurrent := spec.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultBatchMaxConcurrent
	}
	if maxConcurrent > 32 {
		maxConcurrent = 32
	}

	validated := make([]BatchTaskSpec, 0, len(spec.Tasks))
	for idx, item := range spec.Tasks {
		dir := CanonicalPath(item.Dir)
		if dir == "" {
			return BatchManifest{}, fmt.Errorf("batch 第 %d 项缺少 dir", idx+1)
		}
		st, err := os.Stat(dir)
		if err != nil || !st.IsDir() {
			return BatchManifest{}, fmt.Errorf("batch 第 %d 项目录不存在：%s", idx+1, dir)
		}
		item.Dir = dir
		if strings.TrimSpace(item.Brief) != "" {
			brief := CanonicalPath(item.Brief)
			b, berr := os.Stat(brief)
			if berr != nil || b.IsDir() {
				return BatchManifest{}, fmt.Errorf("batch 第 %d 项 brief 文件不存在：%s", idx+1, brief)
			}
			item.Brief = brief
		} else if strings.TrimSpace(item.BriefText) == "" {
			return BatchManifest{}, fmt.Errorf("batch 第 %d 项必须提供 brief 或 brief_text", idx+1)
		}
		if item.Timeout <= 0 {
			item.Timeout = DefaultTimeoutMin
		}
		if item.Poll <= 0 {
			item.Poll = DefaultPollSec
		}
		validated = append(validated, item)
	}

	batchID, err := m.uniqueBatchID(sanitizeBatchID(spec.BatchID))
	if err != nil {
		return BatchManifest{}, err
	}
	records := make([]BatchTaskRecord, len(validated))
	for i, item := range validated {
		records[i] = BatchTaskRecord{Dir: item.Dir, Name: firstNonEmptyStr(item.Name, item.ID)}
	}
	manifest := BatchManifest{
		BatchID:       batchID,
		CreatedAt:     time.Now().Format("2006-01-02T15:04:05"),
		MaxConcurrent: maxConcurrent,
		Tasks:         records,
	}
	if err := m.writeBatchManifest(manifest); err != nil {
		return BatchManifest{}, err
	}

	batchCtx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.batchCancels == nil {
		m.batchCancels = map[string]context.CancelFunc{}
	}
	m.batchCancels[batchID] = cancel
	m.mu.Unlock()

	go m.runBatch(batchCtx, manifest, validated, maxConcurrent)
	return manifest, nil
}

func (m *Manager) runBatch(ctx context.Context, manifest BatchManifest, specs []BatchTaskSpec, maxConcurrent int) {
	defer func() {
		m.mu.Lock()
		delete(m.batchCancels, manifest.BatchID)
		m.mu.Unlock()
	}()

	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i := range specs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}

			item := specs[idx]
			dir := item.Dir
			if item.Worktree {
				root := CanonicalPath(item.Dir)
				wtPath := filepath.Join(m.Engine().StateDir(), "worktrees", "batch-"+manifest.BatchID, fmt.Sprintf("%02d", idx+1))
				branch := fmt.Sprintf("batch/%s/%02d", manifest.BatchID, idx+1)
				if err := createSwarmWorktree(ctx, root, wtPath, branch, "HEAD"); err != nil {
					rec := BatchTaskRecord{TaskID: fmt.Sprintf("error-%d", idx+1), Dir: root, Status: "failed", Error: err.Error()}
					m.updateBatchRecord(manifest.BatchID, idx, rec)
					return
				}
				dir = wtPath
			}
			opts := RunOptions{
				Dir:           dir,
				BriefPath:     item.Brief,
				BriefText:     item.BriefText,
				ConvID:        item.ConvID,
				ConvTitle:     item.ConvTitle,
				QualityGate:   item.QualityGate,
				TimeoutMin:    item.Timeout,
				PollSec:       item.Poll,
				ManagedByHub:  true,
				BatchID:       manifest.BatchID,
				Profile:       item.Profile,
				Mode:          item.Mode,
				Model:         item.Model,
				Tool:          item.Tool,
				Notebook:      item.Notebook,
				Gem:           item.Gem,
				Attachments:   append([]string(nil), item.Attachments...),
				RequestedTier: item.RequestedTier,
			}
			taskID, err := m.StartAsyncTask(ctx, opts)
			rec := BatchTaskRecord{
				TaskID: taskID,
				Dir:    dir,
				Name:   firstNonEmptyStr(item.Name, item.ID),
			}
			if err != nil {
				rec.TaskID = fmt.Sprintf("error-%d", idx+1)
				rec.Status = "failed"
				rec.Error = err.Error()
				m.updateBatchRecord(manifest.BatchID, idx, rec)
				return
			}
			if strings.HasPrefix(taskID, "launch-") {
				if resolved := m.resolveBatchTaskID(ctx, manifest.BatchID, item.Dir, 90*time.Second); resolved != "" {
					taskID = resolved
					rec.TaskID = resolved
				}
			}
			if st, ok := m.FindTask(taskID); ok {
				rec.PID = st.PID
				rec.ResultPath = st.ResultPath
				rec.StateFile = st.StateFile
				rec.Dir = firstNonEmptyStr(rec.Dir, st.Dir)
			}
			m.updateBatchRecord(manifest.BatchID, idx, rec)
			maxWait := time.Duration(item.Timeout*float64(time.Minute)) + 10*time.Minute
			m.waitTaskTerminal(ctx, taskID, maxWait)
		}(i)
	}
	wg.Wait()
}

func (m *Manager) updateBatchRecord(batchID string, index int, rec BatchTaskRecord) {
	m.batchMu.Lock()
	defer m.batchMu.Unlock()
	manifest, err := readBatchManifest(m.batchesDir(), batchID)
	if err != nil {
		return
	}
	if index < 0 || index >= len(manifest.Tasks) {
		return
	}
	existing := manifest.Tasks[index]
	if rec.TaskID != "" {
		existing.TaskID = rec.TaskID
	}
	if rec.PID != 0 {
		existing.PID = rec.PID
	}
	if rec.ResultPath != "" {
		existing.ResultPath = rec.ResultPath
	}
	if rec.StateFile != "" {
		existing.StateFile = rec.StateFile
	}
	if rec.Dir != "" {
		existing.Dir = rec.Dir
	}
	if rec.Name != "" {
		existing.Name = rec.Name
	}
	if rec.Status != "" {
		existing.Status = rec.Status
	}
	if rec.Error != "" {
		existing.Error = rec.Error
	}
	manifest.Tasks[index] = existing
	_ = m.writeBatchManifestLocked(manifest)
}

func (m *Manager) resolveBatchTaskID(ctx context.Context, batchID, dir string, timeout time.Duration) string {
	target := CanonicalPath(dir)
	deadline := time.Now().Add(timeout)
	for {
		for _, st := range m.Engine().ListAllTasks() {
			if st.BatchID == batchID && (target == "" || CanonicalPath(st.Dir) == target) {
				return st.TaskID
			}
		}
		if time.Now().After(deadline) {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(batchPollInterval):
		}
	}
}

func (m *Manager) waitTaskTerminal(ctx context.Context, taskID string, maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	for {
		if ctx.Err() != nil {
			return
		}
		if st, ok := m.FindTask(taskID); ok && isTerminalTaskStatus(st.Status) {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(batchPollInterval):
		}
	}
}

// FindTask returns the current state of a task by ID.
func (m *Manager) FindTask(taskID string) (TaskState, bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return TaskState{}, false
	}
	for _, st := range m.Engine().ListAllTasks() {
		if st.TaskID == taskID {
			return st, true
		}
	}
	return TaskState{}, false
}

// ReadBatch returns the live status of a batch without waiting.
func (m *Manager) ReadBatch(batchID string) (BatchStatus, error) {
	manifest, err := readBatchManifest(m.batchesDir(), batchID)
	if err != nil {
		return BatchStatus{}, err
	}
	states := map[string]TaskState{}
	for _, st := range m.Engine().ListAllTasks() {
		states[st.TaskID] = st
	}
	status := BatchStatus{
		BatchID:   manifest.BatchID,
		CreatedAt: manifest.CreatedAt,
		Total:     len(manifest.Tasks),
		Tasks:     make([]BatchTaskStatus, 0, len(manifest.Tasks)),
	}
	for _, rec := range manifest.Tasks {
		item := BatchTaskStatus{TaskID: rec.TaskID, Dir: rec.Dir, Status: "pending", PID: rec.PID}
		if st, ok := states[rec.TaskID]; ok {
			item.Status = st.Status
			item.AppState = st.AppState
			item.Dir = firstNonEmptyStr(st.Dir, item.Dir)
			item.ConvID = st.ConvID
			item.ResultPath = st.ResultPath
			item.Error = st.Error
			item.PID = st.PID
			if st.ElapsedSec != nil {
				item.ElapsedSec = *st.ElapsedSec
			} else if st.StartedTS > 0 {
				item.ElapsedSec = float64(time.Now().Unix()) - st.StartedTS
			}
		} else if rec.Status == "failed" {
			item.Status = "failed"
			item.Error = rec.Error
		}
		switch {
		case item.Status == "done":
			status.Done++
		case isTerminalTaskStatus(item.Status):
			status.Failed++
		case item.Status == "pending":
			status.Active++
		default:
			status.Active++
		}
		status.Tasks = append(status.Tasks, item)
	}
	switch {
	case status.Active > 0:
		status.Status = "running"
	case status.Failed == 0:
		status.Status = "done"
	case status.Done > 0:
		status.Status = "partial"
	default:
		status.Status = "failed"
	}
	return status, nil
}

// WatchBatch blocks until every task reaches a terminal state or the timeout expires.
func (m *Manager) WatchBatch(ctx context.Context, batchID string, timeout time.Duration) (BatchStatus, error) {
	if timeout <= 0 {
		timeout = 24 * time.Hour
	}
	deadline := time.Now().Add(timeout)
	for {
		status, err := m.ReadBatch(batchID)
		if err != nil {
			return BatchStatus{}, err
		}
		if status.Status != "running" {
			return status, nil
		}
		if time.Now().After(deadline) {
			return status, fmt.Errorf("等待 batch %s 超时（%s）", batchID, timeout)
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// CancelBatch cancels the scheduler and stops every started task in the batch.
func (m *Manager) CancelBatch(ctx context.Context, batchID string) (BatchStatus, error) {
	manifest, err := readBatchManifest(m.batchesDir(), batchID)
	if err != nil {
		return BatchStatus{}, err
	}
	m.mu.Lock()
	cancel := m.batchCancels[batchID]
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, rec := range manifest.Tasks {
		if rec.TaskID == "" {
			continue
		}
		if st, ok := m.FindTask(rec.TaskID); ok && !isTerminalTaskStatus(st.Status) {
			_, _ = m.StopTask(ctx, rec.TaskID, st.ConvID)
		}
	}
	return m.ReadBatch(batchID)
}

// ListBatches returns recent batch statuses, newest first.
func (m *Manager) ListBatches(limit int) []BatchStatus {
	dir := m.batchesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(name, ".json"))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	if limit <= 0 || limit > batchManifestLimit {
		limit = batchManifestLimit
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	out := make([]BatchStatus, 0, len(ids))
	for _, id := range ids {
		if status, err := m.ReadBatch(id); err == nil {
			out = append(out, status)
		}
	}
	return out
}

func isTerminalTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "failed", "timeout", "cancelled", "canceled", "exited":
		return true
	}
	return false
}

func (m *Manager) batchesDir() string {
	return filepath.Join(m.Engine().StateDir(), "batches")
}

func (m *Manager) uniqueBatchID(base string) (string, error) {
	dir := m.batchesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("创建 batch 状态目录失败：%w", err)
	}
	candidate := base
	for i := 1; i < 1000; i++ {
		path := filepath.Join(dir, candidate+".json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%02d", base, i)
	}
	return "", fmt.Errorf("无法为 batch 生成唯一 ID")
}

func (m *Manager) writeBatchManifest(manifest BatchManifest) error {
	m.batchMu.Lock()
	defer m.batchMu.Unlock()
	return m.writeBatchManifestLocked(manifest)
}

func (m *Manager) writeBatchManifestLocked(manifest BatchManifest) error {
	dir := m.batchesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(filepath.Join(dir, manifest.BatchID+".json"), append(raw, '\n'), 0o600)
}

func readBatchManifest(dir, batchID string) (BatchManifest, error) {
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return BatchManifest{}, fmt.Errorf("缺少 batch ID")
	}
	path := filepath.Join(dir, batchID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return BatchManifest{}, fmt.Errorf("未找到 batch %s", batchID)
	}
	var manifest BatchManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return BatchManifest{}, fmt.Errorf("解析 batch %s 失败：%w", batchID, err)
	}
	if manifest.BatchID == "" {
		manifest.BatchID = batchID
	}
	return manifest, nil
}
