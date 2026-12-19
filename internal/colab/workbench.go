package colab

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WorkbenchEventKind classifies significant cloud compute events forwarded to SSE & Telegram/Webhook.
type WorkbenchEventKind string

const (
	EventWorkbenchChanged  WorkbenchEventKind = "changed"
	EventDeployReady       WorkbenchEventKind = "deploy_ready"
	EventDeployFailed      WorkbenchEventKind = "deploy_failed"
	EventCostGuardStopped  WorkbenchEventKind = "cost_guard_stopped"
	EventNotebookCompleted WorkbenchEventKind = "notebook_completed"
)

// WorkbenchEvent carries structured alert data when a cloud deployment completes or hits a cost guard.
type WorkbenchEvent struct {
	Kind         WorkbenchEventKind `json:"kind"`
	Session      string             `json:"session,omitempty"`
	DeploymentID string             `json:"deploymentId,omitempty"`
	Repo         string             `json:"repo,omitempty"`
	LocalURL     string             `json:"localUrl,omitempty"`
	Message      string             `json:"message,omitempty"`
}

// StartSessionOptions specifies parameters for provisioning a watchdog-protected Colab GPU VM.
type StartSessionOptions struct {
	Name            string  `json:"name"`
	Account         string  `json:"account,omitempty"`
	GPU             string  `json:"gpu"`                       // T4 | L4 | A100 | H100 | G4 | CPU
	HighMem         bool    `json:"highMem"`                   // forbidden on G4/H100
	MinVRAMGiB      int     `json:"minVramGib,omitempty"`      // e.g. 60 for A100-80GB VRAM lottery
	MaxAttempts     int     `json:"maxAttempts,omitempty"`     // default 3 when MinVRAMGiB > 0
	MaxHours        float64 `json:"maxHours,omitempty"`        // VM watchdog hard deadline (default 4h)
	IdleTimeoutMin  int     `json:"idleTimeoutMin,omitempty"`  // VM watchdog idle auto-unassign (default 30m)
	SpendingCapCCU  float64 `json:"spendingCapCcu,omitempty"`  // Host cost guard: max CCU spent since start
	BalanceFloorCCU float64 `json:"balanceFloorCcu,omitempty"` // Host cost guard: stop if balance drops below floor
}

// ManagedSession tracks a Colab VM provisioned through AgyMate's workbench.
type ManagedSession struct {
	Name            string  `json:"name"`
	Account         string  `json:"account,omitempty"`
	StateFile       string  `json:"stateFile"`
	RequestedGPU    string  `json:"requestedGpu"`
	ActualGPU       string  `json:"actualGpu,omitempty"`
	VRAMMiB         int     `json:"vramMib"`
	VRAMGiB         float64 `json:"vramGib"`
	HighMem         bool    `json:"highMem"`
	Region          string  `json:"region,omitempty"`
	Endpoint        string  `json:"endpoint,omitempty"`
	Status          string  `json:"status"` // provisioning | ready | stopping | stopped | failed
	StartedAt       int64   `json:"startedAt"`
	DeadlineEpoch   int64   `json:"deadlineEpoch"`
	IdleTimeoutMin  int     `json:"idleTimeoutMin"`
	StartBalanceCCU float64 `json:"startBalanceCcu,omitempty"`
	SpendingCapCCU  float64 `json:"spendingCapCcu,omitempty"`
	BalanceFloorCCU float64 `json:"balanceFloorCcu,omitempty"`
	Attempts        int     `json:"attempts"`
	LastError       string  `json:"lastError,omitempty"`
}

// DeployModelOptions configures one-click Hugging Face GGUF deployment onto a Colab GPU.
type DeployModelOptions struct {
	Repo            string  `json:"repo"`              // e.g. unsloth/Qwen3-30B-A3B-GGUF
	Quant           string  `json:"quant,omitempty"`   // default "auto"
	Ctx             int     `json:"ctx,omitempty"`     // 0 = auto
	KV              string  `json:"kv,omitempty"`      // auto | f16 | q8_0 | q4_0
	MMProj          string  `json:"mmproj,omitempty"`  // auto | off
	Alias           string  `json:"alias,omitempty"`   // OpenAI model alias
	APIKey          string  `json:"apiKey,omitempty"`  // optional Bearer key for llama-server
	HFToken         string  `json:"hfToken,omitempty"` // optional HF token for gated repos
	Session         string  `json:"session,omitempty"` // reuse existing session or auto-create
	Account         string  `json:"account,omitempty"`
	GPU             string  `json:"gpu,omitempty"` // default L4
	HighMem         bool    `json:"highMem,omitempty"`
	MinVRAMGiB      int     `json:"minVramGib,omitempty"`
	MaxHours        float64 `json:"maxHours,omitempty"`
	IdleTimeoutMin  int     `json:"idleTimeoutMin,omitempty"`
	SpendingCapCCU  float64 `json:"spendingCapCcu,omitempty"`
	BalanceFloorCCU float64 `json:"balanceFloorCcu,omitempty"`
	RemotePort      int     `json:"remotePort,omitempty"` // default 8000 (8080 forbidden)
	LocalPort       int     `json:"localPort,omitempty"`  // 0 = auto pick free loopback port
}

// ModelDeployment tracks one GGUF OpenAI-compatible model server running on Colab + its local tunnel.
type ModelDeployment struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"` // "llama-cpp" | "notebook-job"
	Session       string         `json:"session"`
	Account       string         `json:"account,omitempty"`
	Repo          string         `json:"repo,omitempty"`
	NotebookURL   string         `json:"notebookUrl,omitempty"`
	Quant         string         `json:"quant,omitempty"`
	Ctx           int            `json:"ctx,omitempty"`
	Alias         string         `json:"alias,omitempty"`
	GPU           string         `json:"gpu,omitempty"`
	RemotePort    int            `json:"remotePort"`
	LocalPort     int            `json:"localPort"`
	TunnelID      string         `json:"tunnelId,omitempty"`
	State         string         `json:"state"` // provisioning | running | ready | done | failed | stopped
	Stage         string         `json:"stage,omitempty"`
	Progress      float64        `json:"progress"`
	Message       string         `json:"message,omitempty"`
	OpenAIBaseURL string         `json:"openaiBaseUrl,omitempty"`
	WebUIURL      string         `json:"webUiUrl,omitempty"`
	Outputs       map[string]any `json:"outputs,omitempty"`
	HasAPIKey     bool           `json:"hasApiKey,omitempty"`
	RunDir        string         `json:"runDir,omitempty"`
	StatusFile    string         `json:"statusFile,omitempty"`
	StartedAt     int64          `json:"startedAt"`
	UpdatedAt     int64          `json:"updatedAt"`
	LastError     string         `json:"lastError,omitempty"`
}

// NotebookJobOptions configures an offline headless Jupyter/Colab notebook run.
type NotebookJobOptions struct {
	NotebookURL    string  `json:"notebookUrl"`
	ParametersJSON string  `json:"parametersJson,omitempty"`
	HFToken        string  `json:"hfToken,omitempty"`
	Session        string  `json:"session,omitempty"`
	Account        string  `json:"account,omitempty"`
	GPU            string  `json:"gpu,omitempty"` // T4 | L4 | A100 | CPU
	MaxHours       float64 `json:"maxHours,omitempty"`
	IdleTimeoutMin int     `json:"idleTimeoutMin,omitempty"`
	RemotePort     int     `json:"remotePort,omitempty"` // default 8001
	LocalPort      int     `json:"localPort,omitempty"`
}

// WorkbenchSnapshot aggregates CLI readiness, CCU pool telemetry, managed VMs, model deployments,
// active loopback tunnels, and curated presets for GET /api/colab/workbench.
type WorkbenchSnapshot struct {
	UpdatedAt   int64             `json:"updatedAt"`
	CLI         CLIStatus         `json:"cli"`
	Pool        Snapshot          `json:"pool"`
	Sessions    []ManagedSession  `json:"sessions"`
	Deployments []ModelDeployment `json:"deployments"`
	Tunnels     []TunnelView      `json:"tunnels"`
	Presets     []ModelPreset     `json:"presets"`
}

type persistedWorkbench struct {
	Sessions    []ManagedSession  `json:"sessions"`
	Deployments []ModelDeployment `json:"deployments"`
	UpdatedAt   int64             `json:"updatedAt"`
}

// Workbench orchestrates GPU provisioning, VM watchdogs, proxy-guarded loopback SSH tunnels,
// GGUF OpenAI model deployments, and offline notebook runs on top of google-colab-cli.
type Workbench struct {
	mu          sync.RWMutex
	driver      *CLIDriver
	tunnels     *TunnelManager
	collector   *Collector
	statePath   string
	onEvent     func(WorkbenchEvent)
	cliCache    *CLIStatus
	sessions    map[string]*ManagedSession
	deployments map[string]*ModelDeployment
	cancels     map[string]context.CancelFunc
	nowFn       func() time.Time
}

// NewWorkbench constructs a Colab Workbench bound to an existing Collector.
func NewWorkbench(collector *Collector, stateDir string, onEvent func(WorkbenchEvent)) *Workbench {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultWorkbenchDir()
	}
	drv := NewCLIDriver(stateDir)
	wb := &Workbench{
		driver:      drv,
		collector:   collector,
		statePath:   filepath.Join(stateDir, "workbench.json"),
		onEvent:     onEvent,
		sessions:    make(map[string]*ManagedSession),
		deployments: make(map[string]*ModelDeployment),
		cancels:     make(map[string]context.CancelFunc),
		nowFn:       time.Now,
	}
	wb.tunnels = NewTunnelManager(drv, func() {
		wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged})
	})
	wb.loadLocked()
	return wb
}

func (wb *Workbench) now() time.Time {
	if wb.nowFn != nil {
		return wb.nowFn()
	}
	return time.Now()
}

func (wb *Workbench) emit(ev WorkbenchEvent) {
	if wb.onEvent != nil {
		wb.onEvent(ev)
	}
}

// Driver returns the underlying CLIDriver (used by tests and CLI subcommands).
func (wb *Workbench) Driver() *CLIDriver {
	return wb.driver
}

// Tunnels returns the loopback SSH TunnelManager.
func (wb *Workbench) Tunnels() *TunnelManager {
	return wb.tunnels
}

func (wb *Workbench) loadLocked() {
	raw, err := os.ReadFile(wb.statePath)
	if err != nil {
		return
	}
	var p persistedWorkbench
	if err := json.Unmarshal(raw, &p); err != nil {
		return
	}
	for i := range p.Sessions {
		s := p.Sessions[i]
		if s.Name != "" {
			cp := s
			wb.sessions[s.Name] = &cp
		}
	}
	for i := range p.Deployments {
		d := p.Deployments[i]
		if d.ID != "" {
			cp := d
			wb.deployments[d.ID] = &cp
		}
	}
}

func (wb *Workbench) saveLocked() {
	if wb.statePath == "" {
		return
	}
	p := persistedWorkbench{
		UpdatedAt:   wb.now().Unix(),
		Sessions:    make([]ManagedSession, 0, len(wb.sessions)),
		Deployments: make([]ModelDeployment, 0, len(wb.deployments)),
	}
	for _, s := range wb.sessions {
		p.Sessions = append(p.Sessions, *s)
	}
	for _, d := range wb.deployments {
		p.Deployments = append(p.Deployments, *d)
	}
	if err := os.MkdirAll(filepath.Dir(wb.statePath), 0o700); err != nil {
		return
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(wb.statePath)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(wb.statePath)+".*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpPath, wb.statePath); err != nil {
		return
	}
	cleanup = false
}

// CheckCLI probes local google-colab-cli / ssh / ed25519 key readiness and caches the result.
func (wb *Workbench) CheckCLI(ctx context.Context) CLIStatus {
	st := wb.driver.CheckCLI(ctx)
	wb.mu.Lock()
	cp := st
	wb.cliCache = &cp
	wb.mu.Unlock()
	return st
}

// Snapshot builds a fast, non-blocking WorkbenchSnapshot for GET /api/colab/workbench.
func (wb *Workbench) Snapshot(ctx context.Context, refreshCLI bool) WorkbenchSnapshot {
	var cli CLIStatus
	wb.mu.RLock()
	if wb.cliCache != nil && !refreshCLI {
		cli = *wb.cliCache
	}
	wb.mu.RUnlock()
	if refreshCLI || cli.CheckedAt == 0 {
		cli = wb.CheckCLI(ctx)
	}

	var pool Snapshot
	if wb.collector != nil {
		pool = wb.collector.Last()
	}

	wb.mu.RLock()
	sessions := make([]ManagedSession, 0, len(wb.sessions))
	for _, s := range wb.sessions {
		sessions = append(sessions, *s)
	}
	deps := make([]ModelDeployment, 0, len(wb.deployments))
	for _, d := range wb.deployments {
		deps = append(deps, *d)
	}
	wb.mu.RUnlock()

	sort.Slice(sessions, func(i, j int) bool { return sessions[i].StartedAt > sessions[j].StartedAt })
	sort.Slice(deps, func(i, j int) bool { return deps[i].StartedAt > deps[j].StartedAt })

	return WorkbenchSnapshot{
		UpdatedAt:   wb.now().Unix(),
		CLI:         cli,
		Pool:        pool,
		Sessions:    sessions,
		Deployments: deps,
		Tunnels:     wb.tunnels.List(),
		Presets:     CuratedModelPresets(),
	}
}

// StartSession provisions a GPU VM with optional A100 VRAM lottery (`MinVRAMGiB`) and starts the VM-side watchdog.
func (wb *Workbench) StartSession(ctx context.Context, opts StartSessionOptions) (ManagedSession, error) {
	normGPU, err := NormalizeGPU(opts.GPU)
	if err != nil {
		return ManagedSession{}, err
	}
	if err := ValidateHighMemForGPU(normGPU, opts.HighMem); err != nil {
		return ManagedSession{}, err
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = strings.ToLower(normGPU) + "-" + randomShortID("vm")[3:]
	}
	if err := ValidateSessionName(name); err != nil {
		return ManagedSession{}, err
	}
	if opts.MaxHours <= 0 {
		opts.MaxHours = 4.0
	}
	if opts.MaxHours > 24 {
		opts.MaxHours = 24
	}
	if opts.IdleTimeoutMin == 0 {
		opts.IdleTimeoutMin = 30
	}
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		if opts.MinVRAMGiB > 0 {
			maxAttempts = 3
		} else {
			maxAttempts = 1
		}
	}
	if maxAttempts > 6 {
		maxAttempts = 6
	}

	stateFile := wb.driver.AccountStatePath(opts.Account)
	startBal := wb.currentAccountBalance(opts.Account)

	sess := ManagedSession{
		Name:            name,
		Account:         strings.TrimSpace(opts.Account),
		StateFile:       stateFile,
		RequestedGPU:    normGPU,
		HighMem:         opts.HighMem,
		Status:          "provisioning",
		StartedAt:       wb.now().Unix(),
		IdleTimeoutMin:  opts.IdleTimeoutMin,
		StartBalanceCCU: startBal,
		SpendingCapCCU:  opts.SpendingCapCCU,
		BalanceFloorCCU: opts.BalanceFloorCCU,
	}

	wb.mu.Lock()
	cp := sess
	wb.sessions[name] = &cp
	wb.saveLocked()
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name})

	var lastProbe GPUProbeResult
	var provErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		sess.Attempts = attempt
		if err := wb.driver.NewSession(ctx, stateFile, name, normGPU, opts.HighMem); err != nil {
			provErr = err
			break
		}
		probe, err := wb.driver.ProbeGPU(ctx, stateFile, name)
		if err != nil {
			if opts.MinVRAMGiB > 0 {
				sess.LastError = fmt.Sprintf("显存探测失败（跳过抽卡释放，避免误删已分配 VM）：%v", err)
			}
			provErr = nil
			break
		}
		lastProbe = probe
		sess.ActualGPU = probe.GPUName
		sess.VRAMMiB = probe.VRAMMiB
		sess.VRAMGiB = probe.VRAMGiB
		if opts.MinVRAMGiB > 0 && probe.VRAMMiB < opts.MinVRAMGiB*1024 {
			provErr = fmt.Errorf("第 %d/%d 次抽卡仅分配到 %.1f GiB (%s)，低于要求的 %d GiB，已自动释放重试",
				attempt, maxAttempts, probe.VRAMGiB, probe.GPUName, opts.MinVRAMGiB)
			_ = wb.driver.StopSession(ctx, stateFile, name)
			if attempt < maxAttempts {
				continue
			}
			break
		}
		provErr = nil
		break
	}

	if provErr != nil {
		sess.Status = "failed"
		sess.LastError = provErr.Error()
		wb.mu.Lock()
		cp := sess
		wb.sessions[name] = &cp
		wb.saveLocked()
		wb.mu.Unlock()
		wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name, Message: provErr.Error()})
		return sess, provErr
	}

	if rec, ok := ReadStateFileSession(stateFile, name); ok {
		sess.Region = rec.Region
		sess.Endpoint = rec.Endpoint
	}

	deadline, wdErr := wb.driver.StartWatchdog(ctx, stateFile, name, WatchdogStartConfig{
		MaxDuration: time.Duration(opts.MaxHours * float64(time.Hour)),
		IdleTimeout: time.Duration(opts.IdleTimeoutMin) * time.Minute,
		Grace:       5 * time.Minute,
	})
	if wdErr != nil {
		stopErr := wb.driver.StopSession(context.Background(), stateFile, name)
		if stopErr != nil {
			sess.LastError = fmt.Sprintf("看门狗启动失败（%v），且自动释放 VM 失败：%v（请立即手动执行 colab stop -s %s）", wdErr, stopErr, name)
		} else {
			sess.LastError = fmt.Sprintf("看门狗启动失败，已自动释放 VM 防止失控计费：%v", wdErr)
		}
		sess.Status = "failed"
		wb.mu.Lock()
		cp = sess
		wb.sessions[name] = &cp
		wb.saveLocked()
		wb.mu.Unlock()
		wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name, Message: sess.LastError})
		return sess, errors.New(sess.LastError)
	}
	sess.DeadlineEpoch = deadline
	if sess.ActualGPU == "" && lastProbe.GPUName != "" {
		sess.ActualGPU = lastProbe.GPUName
	}
	sess.Status = "ready"

	wb.mu.Lock()
	cp = sess
	wb.sessions[name] = &cp
	wb.saveLocked()
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name})
	return sess, nil
}

// ExtendSession extends the VM watchdog deadline by delta (default +2h).
func (wb *Workbench) ExtendSession(ctx context.Context, name string, delta time.Duration) (ManagedSession, error) {
	if delta <= 0 {
		delta = 2 * time.Hour
	}
	wb.mu.RLock()
	sess, ok := wb.sessions[name]
	var stateFile string
	if ok {
		stateFile = sess.StateFile
	}
	wb.mu.RUnlock()
	if !ok {
		return ManagedSession{}, fmt.Errorf("未找到受管会话 %q", name)
	}
	deadline, err := wb.driver.ExtendWatchdog(ctx, stateFile, name, delta)
	if err != nil {
		return ManagedSession{}, err
	}
	wb.mu.Lock()
	if cur, exists := wb.sessions[name]; exists {
		cur.DeadlineEpoch = deadline
		wb.saveLocked()
		out := *cur
		wb.mu.Unlock()
		wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name})
		return out, nil
	}
	wb.mu.Unlock()
	return ManagedSession{}, fmt.Errorf("会话 %q 已被移除", name)
}

// StopSession closes all SSH tunnels bound to name first, cancels deployment pollers, and stops the VM.
func (wb *Workbench) StopSession(ctx context.Context, name string) error {
	if err := ValidateSessionName(name); err != nil {
		return err
	}
	wb.tunnels.CloseForSession(name)

	wb.mu.Lock()
	sess, ok := wb.sessions[name]
	stateFile := wb.driver.AccountStatePath("")
	if ok {
		stateFile = sess.StateFile
		sess.Status = "stopping"
	}
	for id, dep := range wb.deployments {
		if strings.EqualFold(dep.Session, name) && (dep.State == "provisioning" || dep.State == "running" || dep.State == "ready") {
			if cancel, has := wb.cancels[id]; has {
				cancel()
				delete(wb.cancels, id)
			}
			dep.State = "stopped"
			dep.Message = "关联 GPU 会话已释放"
			dep.UpdatedAt = wb.now().Unix()
		}
	}
	wb.saveLocked()
	wb.mu.Unlock()

	err := wb.driver.StopSession(ctx, stateFile, name)
	wb.mu.Lock()
	if cur, exists := wb.sessions[name]; exists {
		if err != nil {
			cur.LastError = err.Error()
		} else {
			cur.Status = "stopped"
			cur.LastError = ""
		}
		wb.saveLocked()
	}
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, Session: name})
	return err
}

// DeployModel starts an asynchronous Hugging Face GGUF deployment onto a Colab GPU and mounts it to 127.0.0.1.
func (wb *Workbench) DeployModel(parentCtx context.Context, opts DeployModelOptions) (ModelDeployment, error) {
	repo, err := normalizeHFRepo(opts.Repo)
	if err != nil {
		return ModelDeployment{}, err
	}

	remotePort := opts.RemotePort
	if remotePort == 0 {
		remotePort = 8000
	}
	if remotePort < 1 || remotePort > 65535 {
		return ModelDeployment{}, fmt.Errorf("无效的远端端口：%d", remotePort)
	}
	if remotePort == 8080 {
		return ModelDeployment{}, errors.New("禁止在 VM 8080 端口部署模型（与 Colab 内置服务冲突），请使用 8000 等端口")
	}
	localPort := opts.LocalPort
	if localPort < 0 || localPort > 65535 {
		return ModelDeployment{}, fmt.Errorf("无效的本地端口：%d", localPort)
	}
	if localPort == 0 {
		p, err := PickFreeLoopbackPort(11435)
		if err != nil {
			return ModelDeployment{}, err
		}
		localPort = p
	}
	gpu := opts.GPU
	if strings.TrimSpace(gpu) == "" {
		gpu = "L4"
	}
	normGPU, err := NormalizeGPU(gpu)
	if err != nil {
		return ModelDeployment{}, err
	}
	if err := ValidateHighMemForGPU(normGPU, opts.HighMem); err != nil {
		return ModelDeployment{}, err
	}

	depID := randomShortID("dep")
	sessName := strings.TrimSpace(opts.Session)
	if sessName == "" {
		sessName = "llm-" + depID[4:]
	}
	if err := ValidateSessionName(sessName); err != nil {
		return ModelDeployment{}, err
	}
	quant := strings.TrimSpace(opts.Quant)
	if quant == "" {
		quant = "auto"
	}
	runDir := fmt.Sprintf("%s/runs/%s", remoteWorkbenchDir, depID)
	statusFile := runDir + "/status.json"

	nowTS := wb.now().Unix()
	dep := ModelDeployment{
		ID:            depID,
		Kind:          "llama-cpp",
		Session:       sessName,
		Account:       strings.TrimSpace(opts.Account),
		Repo:          repo,
		Quant:         quant,
		Ctx:           opts.Ctx,
		Alias:         strings.TrimSpace(opts.Alias),
		GPU:           normGPU,
		RemotePort:    remotePort,
		LocalPort:     localPort,
		State:         "provisioning",
		Stage:         "provision",
		Progress:      0.05,
		Message:       fmt.Sprintf("正在分配 Colab %s GPU 并初始化安全看门狗…", normGPU),
		OpenAIBaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", localPort),
		WebUIURL:      fmt.Sprintf("http://127.0.0.1:%d/", localPort),
		HasAPIKey:     strings.TrimSpace(opts.APIKey) != "",
		RunDir:        runDir,
		StatusFile:    statusFile,
		StartedAt:     nowTS,
		UpdatedAt:     nowTS,
	}

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	runCtx, cancel := context.WithCancel(parentCtx)

	wb.mu.Lock()
	cp := dep
	wb.deployments[depID] = &cp
	wb.cancels[depID] = cancel
	wb.saveLocked()
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, DeploymentID: depID, Session: sessName, Repo: repo})

	go wb.runModelDeployLoop(runCtx, depID, opts, dep)
	return dep, nil
}

func (wb *Workbench) runModelDeployLoop(ctx context.Context, depID string, opts DeployModelOptions, initial ModelDeployment) {
	defer func() {
		wb.mu.Lock()
		delete(wb.cancels, depID)
		wb.mu.Unlock()
	}()

	stateFile := wb.driver.AccountStatePath(opts.Account)
	// Reuse existing ready session if requested, otherwise provision a fresh GPU VM.
	wb.mu.RLock()
	existing, hasExisting := wb.sessions[initial.Session]
	needProvision := !hasExisting || existing.Status != "ready"
	if hasExisting && existing.StateFile != "" {
		stateFile = existing.StateFile
	}
	wb.mu.RUnlock()

	if needProvision {
		sess, err := wb.StartSession(ctx, StartSessionOptions{
			Name:            initial.Session,
			Account:         opts.Account,
			GPU:             initial.GPU,
			HighMem:         opts.HighMem,
			MinVRAMGiB:      opts.MinVRAMGiB,
			MaxHours:        opts.MaxHours,
			IdleTimeoutMin:  opts.IdleTimeoutMin,
			SpendingCapCCU:  opts.SpendingCapCCU,
			BalanceFloorCCU: opts.BalanceFloorCCU,
		})
		if err != nil {
			wb.failDeployment(depID, "分配 GPU 失败："+err.Error())
			return
		}
		stateFile = sess.StateFile
	}

	wb.updateDeployment(depID, func(d *ModelDeployment) {
		d.State = "running"
		d.Stage = "detect"
		d.Progress = 0.15
		d.Message = "正在上传 llama_worker.py 并在 VM 后台拉起 CUDA llama-server…"
	})

	envMap := map[string]string{
		"PLUGIN_RUN_DIR":         initial.RunDir,
		"PLUGIN_STATUS_FILE":     initial.StatusFile,
		"PLUGIN_HEARTBEAT":       remoteHeartbeatPath,
		"PLUGIN_INPUT_REPO":      initial.Repo,
		"PLUGIN_INPUT_QUANT":     initial.Quant,
		"PLUGIN_INPUT_CTX":       strconv.Itoa(opts.Ctx),
		"PLUGIN_INPUT_PORT":      strconv.Itoa(initial.RemotePort),
		"PLUGIN_INPUT_ALIAS":     opts.Alias,
		"PLUGIN_INPUT_KV":        firstNonEmptyColab(opts.KV, "auto"),
		"PLUGIN_INPUT_MMPROJ":    firstNonEmptyColab(opts.MMProj, "auto"),
		"PLUGIN_INPUT_MTP":       "auto",
		"PLUGIN_INPUT_LLAMA_TAG": "latest",
		"PLUGIN_INPUT_API_KEY":   opts.APIKey,
		"PLUGIN_HF_TOKEN":        opts.HFToken,
	}

	if err := wb.launchDetachedWorker(ctx, stateFile, initial.Session, initial.RunDir, "worker.py", llamaWorkerScript, envMap); err != nil {
		wb.failDeployment(depID, "拉起模型部署守护进程失败："+err.Error())
		return
	}

	wb.pollWorkerUntilTerminal(ctx, depID, stateFile, initial, "/health")
}

// RunNotebookJob launches a headless .ipynb notebook execution on Colab and exposes /content/outputs locally.
func (wb *Workbench) RunNotebookJob(parentCtx context.Context, opts NotebookJobOptions) (ModelDeployment, error) {
	nbURL := strings.TrimSpace(opts.NotebookURL)
	if !strings.HasPrefix(strings.ToLower(nbURL), "https://") {
		return ModelDeployment{}, errors.New("笔记本链接必须以 https:// 开头（支持 GitHub / Hugging Face / Open in Colab / 公开 Drive 链接）")
	}
	remotePort := opts.RemotePort
	if remotePort == 0 {
		remotePort = 8001
	}
	if remotePort < 1 || remotePort > 65535 {
		return ModelDeployment{}, fmt.Errorf("无效的远端端口：%d", remotePort)
	}
	if remotePort == 8080 {
		return ModelDeployment{}, errors.New("禁止使用 VM 8080 端口，请使用 8001")
	}
	localPort := opts.LocalPort
	if localPort < 0 || localPort > 65535 {
		return ModelDeployment{}, fmt.Errorf("无效的本地端口：%d", localPort)
	}
	if localPort == 0 {
		p, err := PickFreeLoopbackPort(18001)
		if err != nil {
			return ModelDeployment{}, err
		}
		localPort = p
	}
	gpu := opts.GPU
	if strings.TrimSpace(gpu) == "" {
		gpu = "T4"
	}
	normGPU, err := NormalizeGPU(gpu)
	if err != nil {
		return ModelDeployment{}, err
	}

	depID := randomShortID("nb")
	sessName := strings.TrimSpace(opts.Session)
	if sessName == "" {
		sessName = "nb-" + depID[3:]
	}
	if err := ValidateSessionName(sessName); err != nil {
		return ModelDeployment{}, err
	}
	runDir := fmt.Sprintf("%s/runs/%s", remoteWorkbenchDir, depID)
	statusFile := runDir + "/status.json"

	nowTS := wb.now().Unix()
	dep := ModelDeployment{
		ID:          depID,
		Kind:        "notebook-job",
		Session:     sessName,
		Account:     strings.TrimSpace(opts.Account),
		NotebookURL: nbURL,
		GPU:         normGPU,
		RemotePort:  remotePort,
		LocalPort:   localPort,
		State:       "provisioning",
		Stage:       "provision",
		Progress:    0.05,
		Message:     fmt.Sprintf("正在分配 Colab %s 运行时准备执行离线 Notebook…", normGPU),
		WebUIURL:    fmt.Sprintf("http://127.0.0.1:%d/", localPort),
		RunDir:      runDir,
		StatusFile:  statusFile,
		StartedAt:   nowTS,
		UpdatedAt:   nowTS,
	}

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	runCtx, cancel := context.WithCancel(parentCtx)

	wb.mu.Lock()
	cp := dep
	wb.deployments[depID] = &cp
	wb.cancels[depID] = cancel
	wb.saveLocked()
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, DeploymentID: depID, Session: sessName})

	go func() {
		defer func() {
			wb.mu.Lock()
			delete(wb.cancels, depID)
			wb.mu.Unlock()
		}()
		sess, err := wb.StartSession(runCtx, StartSessionOptions{
			Name:           sessName,
			Account:        opts.Account,
			GPU:            normGPU,
			MaxHours:       opts.MaxHours,
			IdleTimeoutMin: opts.IdleTimeoutMin,
		})
		if err != nil {
			wb.failDeployment(depID, "分配运行时失败："+err.Error())
			return
		}
		envMap := map[string]string{
			"PLUGIN_RUN_DIR":          runDir,
			"PLUGIN_STATUS_FILE":      statusFile,
			"PLUGIN_HEARTBEAT":        remoteHeartbeatPath,
			"PLUGIN_INPUT_NOTEBOOK":   nbURL,
			"PLUGIN_INPUT_PARAMETERS": opts.ParametersJSON,
			"PLUGIN_INPUT_PORT":       strconv.Itoa(remotePort),
			"PLUGIN_INPUT_HF_TOKEN":   opts.HFToken,
		}
		if err := wb.launchDetachedWorker(runCtx, sess.StateFile, sessName, runDir, "notebook_worker.py", notebookWorkerScript, envMap); err != nil {
			wb.failDeployment(depID, "拉起 Notebook 执行器失败："+err.Error())
			return
		}
		wb.pollWorkerUntilTerminal(runCtx, depID, sess.StateFile, dep, "/")
	}()

	return dep, nil
}

// StopDeployment stops a deployment's poller and tunnel, and optionally releases the underlying Colab VM.
func (wb *Workbench) StopDeployment(ctx context.Context, depID string, stopSession bool) error {
	wb.mu.Lock()
	dep, ok := wb.deployments[depID]
	if !ok {
		wb.mu.Unlock()
		return fmt.Errorf("未找到部署记录 %q", depID)
	}
	if cancel, has := wb.cancels[depID]; has {
		cancel()
		delete(wb.cancels, depID)
	}
	tunnelID := dep.TunnelID
	sessName := dep.Session
	dep.State = "stopped"
	dep.Message = "已手动停止"
	dep.UpdatedAt = wb.now().Unix()
	wb.saveLocked()
	wb.mu.Unlock()

	if tunnelID != "" {
		wb.tunnels.Stop(tunnelID)
	}
	if stopSession && sessName != "" {
		return wb.StopSession(ctx, sessName)
	}
	wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, DeploymentID: depID, Session: sessName})
	return nil
}

// EvaluateCostGuards checks every running managed session against its SpendingCapCCU and BalanceFloorCCU,
// automatically closing tunnels and terminating the VM if breached.
func (wb *Workbench) EvaluateCostGuards(ctx context.Context, snap Snapshot) []WorkbenchEvent {
	if !snap.OK {
		return nil
	}
	wb.mu.RLock()
	var breached []struct {
		session string
		reason  string
	}
	for _, s := range wb.sessions {
		if s.Status != "ready" {
			continue
		}
		bal := balanceForAccountInSnapshot(snap, s.Account)
		if bal < 0 {
			continue
		}
		if s.BalanceFloorCCU > 0 && bal <= s.BalanceFloorCCU {
			breached = append(breached, struct {
				session string
				reason  string
			}{
				session: s.Name,
				reason:  fmt.Sprintf("余额 %.1f CCU 已触及止损底线 %.1f CCU，自动释放 VM %s", bal, s.BalanceFloorCCU, s.Name),
			})
			continue
		}
		if s.SpendingCapCCU > 0 && s.StartBalanceCCU > 0 {
			spent := s.StartBalanceCCU - bal
			if spent >= s.SpendingCapCCU {
				breached = append(breached, struct {
					session string
					reason  string
				}{
					session: s.Name,
					reason:  fmt.Sprintf("本次会话已消耗 %.1f CCU 达到上限 %.1f CCU，自动释放 VM %s", spent, s.SpendingCapCCU, s.Name),
				})
			}
		}
	}
	wb.mu.RUnlock()

	var events []WorkbenchEvent
	for _, b := range breached {
		msg := b.reason
		if err := wb.StopSession(ctx, b.session); err != nil {
			msg = fmt.Sprintf("%s（但自动停止失败：%v，请立即手动释放 VM）", b.reason, err)
		}
		ev := WorkbenchEvent{
			Kind:    EventCostGuardStopped,
			Session: b.session,
			Message: msg,
		}
		events = append(events, ev)
		wb.emit(ev)
	}
	return events
}

func (wb *Workbench) launchDetachedWorker(ctx context.Context, stateFile, session, runDir, filename, scriptContent string, envMap map[string]string) error {
	scriptB64 := base64.StdEncoding.EncodeToString([]byte(scriptContent))
	envJSON, err := json.Marshal(envMap)
	if err != nil {
		return err
	}
	envB64 := base64.StdEncoding.EncodeToString(envJSON)
	py := fmt.Sprintf(`
import base64, json, os, subprocess, sys
os.makedirs(%q, exist_ok=True)
script_path = os.path.join(%q, %q)
with open(script_path, "wb") as fh:
    fh.write(base64.b64decode(%q))
os.chmod(script_path, 0o755)
extra_env = json.loads(base64.b64decode(%q).decode("utf-8"))
env = dict(os.environ)
env.update(extra_env)
with open(os.path.join(%q, "worker.log"), "wb") as log_fh:
    p = subprocess.Popen(
        [sys.executable, "-u", script_path],
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=log_fh,
        stderr=subprocess.STDOUT,
        start_new_session=True,
        close_fds=True,
    )
print("AGYMATE_WORKER:" + json.dumps({"pid": p.pid}))
`, runDir, runDir, filename, scriptB64, envB64, runDir)

	_, err = wb.driver.ExecPython(ctx, stateFile, session, py, 45*time.Second)
	return err
}

func (wb *Workbench) pollWorkerUntilTerminal(ctx context.Context, depID, stateFile string, initial ModelDeployment, healthPath string) {
	const (
		baseInterval    = 4 * time.Second
		maxBackoff      = 15 * time.Second
		readyInterval   = 30 * time.Second
		maxExecFailures = 10
	)
	waitDur := baseInterval
	consecutiveFails := 0
	tunnelOpened := false

	for {
		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		py := fmt.Sprintf(`
import json, os
p = %q
if os.path.exists(p):
    with open(p, encoding="utf-8") as fh:
        print("AGYMATE_STATUS:" + fh.read().strip())
else:
    print("AGYMATE_STATUS:{}")
`, initial.StatusFile)
		out, err := wb.driver.ExecPython(ctx, stateFile, initial.Session, py, 20*time.Second)
		if err != nil {
			consecutiveFails++
			if consecutiveFails >= maxExecFailures {
				wb.failDeployment(depID, fmt.Sprintf("连续 %d 次轮询 VM 状态失败：%v", consecutiveFails, err))
				return
			}
			waitDur = waitDur * 2
			if waitDur > maxBackoff {
				waitDur = maxBackoff
			}
			continue
		}
		consecutiveFails = 0
		if tunnelOpened {
			waitDur = readyInterval
		} else {
			waitDur = baseInterval
		}

		raw, ok := extractMarkerJSON(out, "AGYMATE_STATUS:")
		if !ok || raw == "{}" {
			continue
		}
		var st struct {
			State    string         `json:"state"`
			Stage    string         `json:"stage"`
			Message  string         `json:"message"`
			Progress *float64       `json:"progress"`
			Outputs  map[string]any `json:"outputs"`
		}
		if json.Unmarshal([]byte(raw), &st) != nil {
			continue
		}

		wb.updateDeployment(depID, func(d *ModelDeployment) {
			if st.Stage != "" {
				d.Stage = st.Stage
			}
			if st.Message != "" {
				d.Message = st.Message
			}
			if st.Progress != nil {
				d.Progress = *st.Progress
			}
			if len(st.Outputs) > 0 {
				d.Outputs = st.Outputs
			}
		})

		switch st.State {
		case "failed":
			wb.failDeployment(depID, firstNonEmptyColab(st.Message, "VM Worker 执行失败"))
			return
		case "ready", "done":
			if !tunnelOpened {
				tv, terr := wb.tunnels.Start(ctx, TunnelSpec{
					Session:      initial.Session,
					Account:      initial.Account,
					StateFile:    stateFile,
					LocalPort:    initial.LocalPort,
					RemotePort:   initial.RemotePort,
					Label:        firstNonEmptyColab(initial.Repo, initial.NotebookURL),
					HealthPath:   healthPath,
					DeploymentID: depID,
				})
				if terr != nil {
					wb.failDeployment(depID, fmt.Sprintf("服务已就绪，但建立 127.0.0.1 SSH 隧道失败：%v（注意：关联 GPU VM %s 仍在运行，请手动释放避免继续计费）", terr, initial.Session))
					return
				}
				tunnelOpened = true
				localURL := fmt.Sprintf("http://127.0.0.1:%d/v1", tv.LocalPort)
				if initial.Kind == "notebook-job" {
					localURL = fmt.Sprintf("http://127.0.0.1:%d/", tv.LocalPort)
				}
				wb.updateDeployment(depID, func(d *ModelDeployment) {
					d.State = st.State
					d.Progress = 1.0
					d.TunnelID = tv.ID
					d.LocalPort = tv.LocalPort
					if d.Kind == "llama-cpp" {
						d.OpenAIBaseURL = fmt.Sprintf("http://127.0.0.1:%d/v1", tv.LocalPort)
					}
					d.WebUIURL = fmt.Sprintf("http://127.0.0.1:%d/", tv.LocalPort)
				})
				evKind := EventDeployReady
				if initial.Kind == "notebook-job" {
					evKind = EventNotebookCompleted
				}
				wb.emit(WorkbenchEvent{
					Kind:         evKind,
					DeploymentID: depID,
					Session:      initial.Session,
					Repo:         initial.Repo,
					LocalURL:     localURL,
					Message:      st.Message,
				})
			}
			if st.State == "done" {
				return
			}
			// For llama-cpp "ready", keep lightweight monitoring so post-ready crashes update state.
			waitDur = readyInterval
		}
	}
}

func (wb *Workbench) updateDeployment(depID string, fn func(*ModelDeployment)) {
	wb.mu.Lock()
	dep, ok := wb.deployments[depID]
	if ok {
		fn(dep)
		dep.UpdatedAt = wb.now().Unix()
		wb.saveLocked()
	}
	wb.mu.Unlock()
	if ok {
		wb.emit(WorkbenchEvent{Kind: EventWorkbenchChanged, DeploymentID: depID, Session: dep.Session, Repo: dep.Repo})
	}
}

func (wb *Workbench) failDeployment(depID, msg string) {
	wb.mu.Lock()
	dep, ok := wb.deployments[depID]
	var sess, repo string
	if ok {
		dep.State = "failed"
		dep.Message = msg
		dep.LastError = msg
		dep.UpdatedAt = wb.now().Unix()
		sess = dep.Session
		repo = dep.Repo
		wb.saveLocked()
	}
	wb.mu.Unlock()
	wb.emit(WorkbenchEvent{Kind: EventDeployFailed, DeploymentID: depID, Session: sess, Repo: repo, Message: msg})
}

func (wb *Workbench) currentAccountBalance(account string) float64 {
	if wb.collector == nil {
		return 0
	}
	bal := balanceForAccountInSnapshot(wb.collector.Last(), account)
	if bal < 0 {
		return 0
	}
	return bal
}

func balanceForAccountInSnapshot(snap Snapshot, account string) float64 {
	if !snap.OK {
		return -1
	}
	target := strings.TrimSpace(account)
	if len(snap.Accounts) > 0 && target != "" {
		for _, a := range snap.Accounts {
			if a.OK && strings.EqualFold(strings.TrimSpace(a.Account), target) {
				return a.CurrentBalance
			}
		}
		return -1
	}
	return snap.CurrentBalance
}

func firstNonEmptyColab(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
