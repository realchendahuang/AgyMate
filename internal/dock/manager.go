package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	managerSnapshotCacheTTL = 2500 * time.Millisecond
	minHelperProbeInterval  = 2 * time.Second
)

// Manager coordinates background GeminiDock tasks, low-overhead cached snapshots,
// cancellation, mid-flight steering, and result inspection for AgyMate Hub.
type Manager struct {
	mu              sync.RWMutex
	probeMu         sync.Mutex
	cfg             EngineConfig
	engine          *Engine
	enabled         bool
	lastCheckAt     time.Time
	lastCheckResp   *HelperResponse
	lastCheckErr    string
	cachedSnap      *Snapshot
	cachedSnapAt    time.Time
	runningCancels  map[string]context.CancelFunc
	runningSteerMap map[string]string
	batchMu         sync.Mutex
	batchCancels    map[string]context.CancelFunc
}

// NewManager constructs a thread-safe Manager backed by a Pure Go Engine.
func NewManager(cfg EngineConfig) *Manager {
	m := &Manager{
		cfg:             cfg,
		enabled:         true,
		runningCancels:  map[string]context.CancelFunc{},
		runningSteerMap: map[string]string{},
		batchCancels:    map[string]context.CancelFunc{},
	}
	m.engine = NewEngine(m.wrapEngineConfig(cfg))
	return m
}

func (m *Manager) wrapEngineConfig(cfg EngineConfig) EngineConfig {
	origOnEvent := cfg.OnEvent
	cfg.OnEvent = func(ev Event) {
		m.InvalidateSnapshot()
		if origOnEvent != nil {
			origOnEvent(ev)
		}
	}
	return cfg
}

// InvalidateSnapshot drops the short-lived cached Snapshot so the next read refreshes from disk.
func (m *Manager) InvalidateSnapshot() {
	m.mu.Lock()
	m.cachedSnap = nil
	m.cachedSnapAt = time.Time{}
	m.mu.Unlock()
}

// Engine returns the underlying scheduling Engine.
func (m *Manager) Engine() *Engine {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.engine
}

// Configure updates runtime Dock settings without discarding active task handles.
func (m *Manager) Configure(enabled bool, cfg EngineConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = enabled
	if cfg.OnEvent == nil {
		cfg.OnEvent = m.cfg.OnEvent
	}
	if cfg.LogFunc == nil {
		cfg.LogFunc = m.cfg.LogFunc
	}
	stateChanged := DefaultStateDir(cfg.StateDir) != DefaultStateDir(m.cfg.StateDir) ||
		strings.TrimSpace(cfg.HelperBin) != strings.TrimSpace(m.cfg.HelperBin)
	m.cfg = cfg
	m.engine = NewEngine(m.wrapEngineConfig(cfg))
	if m.batchCancels == nil {
		m.batchCancels = map[string]context.CancelFunc{}
	}
	m.cachedSnap = nil
	m.cachedSnapAt = time.Time{}
	if stateChanged {
		m.lastCheckAt = time.Time{}
		m.lastCheckResp = nil
		m.lastCheckErr = ""
	}
}

// Enabled reports whether Dock integration is enabled in config.
func (m *Manager) Enabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled
}

// Snapshot builds a low-overhead point-in-time view of GeminiDock platform readiness,
// active account, connected folders, conversation pool, tasks, and health telemetry.
// When probeHelper is true (or on explicit UI refresh), it invokes `gemini-ax-helper check`
// to refresh TCC trust status and connected folders.
func (m *Manager) Snapshot(ctx context.Context, probeHelper bool) Snapshot {
	now := time.Now()
	m.mu.RLock()
	enabled := m.enabled
	eng := m.engine
	helperOverride := m.cfg.HelperBin
	lastCheck := m.lastCheckResp
	lastCheckErr := m.lastCheckErr
	if !probeHelper && m.cachedSnap != nil && now.Sub(m.cachedSnapAt) < managerSnapshotCacheTTL {
		cp := *m.cachedSnap
		m.mu.RUnlock()
		return cp
	}
	m.mu.RUnlock()

	plat := ProbePlatform(helperOverride)
	if eng.cfg.AppRunningCheck != nil {
		plat.AppRunning = eng.IsAppRunning()
	}
	allTasks := eng.ListAllTasks()
	slotsRunning, slotsMax, slotsAvail := eng.SlotCapacity()
	snap := Snapshot{
		Enabled:            enabled,
		OffloadMode:        eng.OffloadMode(),
		SlotOverflowPolicy: eng.SlotOverflowPolicy(""),
		MaxRunning:         slotsMax,
		SlotsRunning:       slotsRunning,
		SlotsAvailable:     slotsAvail,
		StateDir:           eng.StateDir(),
		CheckedAt:          now.Unix(),
		Platform:           plat,
		ActiveUserAlias:    ResolveActiveUserAlias(),
		Pool:               eng.BuildPoolSummaryWithTasks(now, allTasks),
		RunningTasks:       []TaskState{},
		QueuedTasks:        []TaskState{},
		RecentTasks:        []TaskState{},
		Health:             eng.HealthSummary(),
	}

	// Invoke helper check only when explicitly requested AND helper is already compiled.
	// Never trigger swiftc compilation or disk writes from read-only Snapshot() calls;
	// explicit compilation must go through POST /api/dock/build-helper or CLI commands.
	shouldProbe := probeHelper && plat.Supported && plat.AppInstalled && plat.HelperBuilt
	if shouldProbe {
		m.probeMu.Lock()
		m.mu.RLock()
		recentCheck := !m.lastCheckAt.IsZero() && time.Since(m.lastCheckAt) < minHelperProbeInterval && m.lastCheckResp != nil
		if recentCheck {
			lastCheck = m.lastCheckResp
			lastCheckErr = m.lastCheckErr
		}
		m.mu.RUnlock()
		if !recentCheck {
			pctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			code, resp := eng.Check(pctx)
			cancel()
			m.mu.Lock()
			m.lastCheckAt = time.Now()
			if code == 0 && resp.OK {
				cp := resp
				m.lastCheckResp = &cp
				m.lastCheckErr = ""
				lastCheck = &cp
				lastCheckErr = ""
			} else {
				cp := resp
				m.lastCheckResp = &cp
				m.lastCheckErr = firstNonEmptyStr(resp.Error, fmt.Sprintf("check exit %d", code))
				lastCheck = &cp
				lastCheckErr = m.lastCheckErr
			}
			m.mu.Unlock()
		}
		m.probeMu.Unlock()
	}

	if lastCheck != nil {
		snap.Trusted = lastCheck.Trusted
		if lastCheck.ActiveUserAlias != "" {
			snap.ActiveUserAlias = lastCheck.ActiveUserAlias
		}
		snap.ConnectedFolders = lastCheck.ConnectedFolders
		snap.RecommendedRoots = lastCheck.RecommendedRoots
	}
	snap.LastCheckError = lastCheckErr

	// Partition tasks into queued, running, and recent history (reaping crashed PIDs).
	var active []TaskState
	for i := range allTasks {
		st := allTasks[i]
		switch st.Status {
		case "queued", "dispatching", "running":
			if !PIDAlive(st.PID) {
				st.Status = "exited"
				if st.Error == "" {
					st.Error = "轮询进程已异常退出"
				}
				snap.RecentTasks = append(snap.RecentTasks, st)
			} else {
				active = append(active, st)
			}
		default:
			snap.RecentTasks = append(snap.RecentTasks, st)
		}
	}

	for _, st := range active {
		if st.ConvID == "" && st.Status != "running" {
			snap.QueuedTasks = append(snap.QueuedTasks, st)
		} else {
			snap.RunningTasks = append(snap.RunningTasks, st)
		}
	}
	sort.Slice(snap.QueuedTasks, func(i, j int) bool {
		if snap.QueuedTasks[i].QueuedAt != snap.QueuedTasks[j].QueuedAt {
			return snap.QueuedTasks[i].QueuedAt < snap.QueuedTasks[j].QueuedAt
		}
		return snap.QueuedTasks[i].PID < snap.QueuedTasks[j].PID
	})
	if len(snap.RecentTasks) > 40 {
		snap.RecentTasks = snap.RecentTasks[:40]
	}
	cp := snap
	m.mu.Lock()
	if m.engine == eng {
		m.cachedSnap = &cp
		m.cachedSnapAt = time.Now()
	}
	m.mu.Unlock()
	return snap
}

// StartAsyncTask launches a background Engine.Run inside the Hub process and returns immediately
// once the task directory and brief.md are staged.
func (m *Manager) StartAsyncTask(parentCtx context.Context, opts RunOptions) (string, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	eng := m.Engine()
	if paused, receipt := eng.IsPaused(); paused {
		reason := "停工熔断生效中"
		if receipt != nil && receipt.Reason != "" {
			reason = fmt.Sprintf("停工熔断生效中（%s），请先点击恢复派发", receipt.Reason)
		}
		return "", fmt.Errorf("%s", reason)
	}
	canonDir := CanonicalPath(opts.Dir)
	if st, err := os.Stat(canonDir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("项目目录不存在：%s", canonDir)
	}
	if strings.TrimSpace(opts.BriefText) == "" && strings.TrimSpace(opts.BriefPath) == "" {
		return "", fmt.Errorf("任务说明不能为空")
	}

	opts.Dir = canonDir
	opts.ManagedByHub = true
	if opts.TimeoutMin <= 0 {
		opts.TimeoutMin = DefaultTimeoutMin
	}

	runCtx, cancel := context.WithCancel(parentCtx)
	// Reserve a lightweight handle ID mapped once task_id is created; also wrap OnEvent to register cancel by real taskID.
	launchKey := fmt.Sprintf("launch-%d", time.Now().UnixNano())
	m.mu.Lock()
	m.runningCancels[launchKey] = cancel
	m.cachedSnap = nil
	m.cachedSnapAt = time.Time{}
	m.mu.Unlock()

	var trackedTaskID string
	var trackMu sync.Mutex
	tidCh := make(chan string, 1)
	origOnEvent := eng.cfg.OnEvent
	subCfg := eng.cfg
	subCfg.OnEvent = func(ev Event) {
		m.InvalidateSnapshot()
		if ev.TaskID != "" {
			trackMu.Lock()
			if trackedTaskID == "" {
				trackedTaskID = ev.TaskID
				m.mu.Lock()
				m.runningCancels[ev.TaskID] = cancel
				if ev.ResultPath != "" {
					m.runningSteerMap[ev.TaskID] = filepath.Join(filepath.Dir(ev.ResultPath), ".steer")
				}
				m.mu.Unlock()
				select {
				case tidCh <- ev.TaskID:
				default:
				}
			}
			trackMu.Unlock()
		}
		if origOnEvent != nil {
			origOnEvent(ev)
		}
	}
	subEng := NewEngine(subCfg)

	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		defer func() {
			cancel()
			trackMu.Lock()
			tid := trackedTaskID
			trackMu.Unlock()
			m.mu.Lock()
			delete(m.runningCancels, launchKey)
			if tid != "" {
				delete(m.runningCancels, tid)
				delete(m.runningSteerMap, tid)
			}
			m.cachedSnap = nil
			m.cachedSnapAt = time.Time{}
			m.mu.Unlock()
		}()
		_ = subEng.Run(runCtx, opts)
	}()

	// Wait briefly (up to 1.5s) for task_id to be created so the UI can highlight it immediately.
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	select {
	case tid := <-tidCh:
		return tid, nil
	case <-doneCh:
		trackMu.Lock()
		tid := trackedTaskID
		trackMu.Unlock()
		if tid != "" {
			return tid, nil
		}
		return launchKey, nil
	case <-parentCtx.Done():
		return launchKey, parentCtx.Err()
	case <-timer.C:
		return launchKey, nil
	}
}

// StopTask cancels a Hub-managed task or directly stops the Gemini.app conversation for an external task.
func (m *Manager) StopTask(ctx context.Context, taskID, convID string) (bool, error) {
	taskID = strings.TrimSpace(taskID)
	convID = strings.TrimSpace(convID)
	if taskID != "" {
		if err := ValidateTaskID(taskID); err != nil {
			return false, err
		}
	}

	m.mu.RLock()
	cancelFn := m.runningCancels[taskID]
	m.mu.RUnlock()
	if cancelFn != nil {
		cancelFn()
		m.InvalidateSnapshot()
		return true, nil
	}

	eng := m.Engine()
	if convID == "" && taskID != "" {
		for _, st := range eng.ListAllTasks() {
			if st.TaskID == taskID {
				convID = st.ConvID
				break
			}
		}
	}
	if convID == "" {
		return false, fmt.Errorf("未找到运行中的任务或会话 ID")
	}
	stopped := eng.StopActiveConversation(ctx, convID)
	m.InvalidateSnapshot()
	return stopped, nil
}

// SteerTask writes a mid-flight redirection message to a running task's steer file or calls SteerConvLocked directly.
func (m *Manager) SteerTask(ctx context.Context, taskID, convID, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		return fmt.Errorf("插话内容不能为空")
	}
	taskID = strings.TrimSpace(taskID)
	convID = strings.TrimSpace(convID)
	if taskID != "" {
		if err := ValidateTaskID(taskID); err != nil {
			return err
		}
	}

	m.mu.RLock()
	steerFile := m.runningSteerMap[taskID]
	m.mu.RUnlock()

	eng := m.Engine()
	var targetTask *TaskState
	for _, st := range eng.ListAllTasks() {
		if (taskID != "" && st.TaskID == taskID) || (convID != "" && st.ConvID == convID && st.Status == "running") {
			cp := st
			targetTask = &cp
			break
		}
	}
	if steerFile == "" && targetTask != nil {
		steerFile = targetTask.SteerFile
	}
	if steerFile != "" {
		if err := AtomicWriteFile(steerFile, []byte(message+"\n"), 0o600); err == nil {
			m.InvalidateSnapshot()
			return nil
		}
	}
	if targetTask == nil {
		return fmt.Errorf("未找到可插话的运行中任务")
	}
	cid := firstNonEmptyStr(convID, targetTask.ConvID)
	if cid == "" {
		return fmt.Errorf("任务尚未分配会话 ID")
	}
	prompt := BuildSteerPromptWithOptions(targetTask.Dir, targetTask.MountDir, targetTask.TaskID, message, PromptRoutingForProfile(targetTask.Profile))
	ok, errMsg, _ := eng.SteerConvLocked(ctx, cid, targetTask.MountDir, prompt)
	if !ok {
		return fmt.Errorf("%s", errMsg)
	}
	m.InvalidateSnapshot()
	return nil
}

// TaskArtifacts holds brief.md and result.md content for UI preview.
type TaskArtifacts struct {
	Task        TaskState `json:"task"`
	BriefText   string    `json:"briefText"`
	ResultText  string    `json:"resultText"`
	ResultDone  bool      `json:"resultDone"`
	ResultNote  string    `json:"resultNote"`
	ResultBytes int64     `json:"resultBytes"`
}

// ReadTaskArtifacts loads task state, brief.md, and result.md for a given taskID.
func (m *Manager) ReadTaskArtifacts(taskID string) (TaskArtifacts, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return TaskArtifacts{}, fmt.Errorf("缺少 taskId")
	}
	if err := ValidateTaskID(taskID); err != nil {
		return TaskArtifacts{}, err
	}
	eng := m.Engine()
	for _, st := range eng.ListAllTasks() {
		if st.TaskID == taskID {
			art := TaskArtifacts{Task: st}
			if st.BriefCopy != "" {
				if raw, err := os.ReadFile(st.BriefCopy); err == nil {
					art.BriefText = capStringBytes(string(raw), 256<<10)
				}
			}
			if st.ResultPath != "" {
				art.ResultBytes = fileSizeBytes(st.ResultPath)
				art.ResultDone, art.ResultNote = CheckResultDone(st.ResultPath)
				if raw, err := os.ReadFile(st.ResultPath); err == nil {
					art.ResultText = capStringBytes(string(raw), 512<<10)
				}
			}
			return art, nil
		}
	}
	return TaskArtifacts{}, fmt.Errorf("未找到任务：%s", taskID)
}

func capStringBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n\n... (内容过长已截断) ..."
}
