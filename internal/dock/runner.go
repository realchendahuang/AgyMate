package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Engine is the Pure Go background subagent orchestration runtime for Gemini.app.
type Engine struct {
	cfg      EngineConfig
	stateDir string
}

// NewEngine creates a new Engine with resolved state directory and defaults.
func NewEngine(cfg EngineConfig) *Engine {
	return &Engine{
		cfg:      cfg,
		stateDir: DefaultStateDir(cfg.StateDir),
	}
}

// StateDir returns the active persistent state directory.
func (e *Engine) StateDir() string {
	return e.stateDir
}

func (e *Engine) ensureStateDirs() error {
	return os.MkdirAll(e.tasksDirPath(), 0o700)
}

func (e *Engine) logf(format string, args ...any) {
	if e.cfg.LogFunc != nil {
		e.cfg.LogFunc(format, args...)
		return
	}
	fmt.Fprintf(os.Stderr, "[agymate-dock] "+format+"\n", args...)
}

func (e *Engine) emit(ev Event) {
	if e.cfg.OnEvent != nil {
		e.cfg.OnEvent(ev)
	}
}

func (e *Engine) helperCallTimeout() time.Duration {
	if e.cfg.HelperTimeoutSec > 0 {
		sec := math.Max(MinHelperCallTimeoutSec, e.cfg.HelperTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_HELPER_TIMEOUT_SEC", HelperCallTimeoutSec, MinHelperCallTimeoutSec) * float64(time.Second))
}

func (e *Engine) helperConvStatusTimeout() time.Duration {
	if e.cfg.ConvStatusTimeoutSec > 0 {
		sec := math.Max(MinHelperCallTimeoutSec, e.cfg.ConvStatusTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_CONV_STATUS_TIMEOUT_SEC", HelperConvStatusTimeoutSec, MinHelperCallTimeoutSec) * float64(time.Second))
}

func (e *Engine) dispatchTimeout() time.Duration {
	if e.cfg.DispatchTimeoutSec > 0 {
		sec := math.Max(MinDispatchTimeoutSec, e.cfg.DispatchTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_DISPATCH_TIMEOUT_SEC", DispatchTimeoutSec, MinDispatchTimeoutSec) * float64(time.Second))
}

// RunHelperJSON invokes gemini-ax-helper with args, parses the last JSON line from stdout,
// and records conv-status / dispatch latency metrics.
func (e *Engine) RunHelperJSON(ctx context.Context, args []string, timeout time.Duration) (int, HelperResponse) {
	if ctx == nil {
		ctx = context.Background()
	}
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return ExitHelperError, HelperResponse{
			OK:    false,
			Code:  ExitHelperError,
			Error: err.Error(),
		}
	}

	subcmd := "helper"
	if len(args) > 0 {
		subcmd = args[0]
	}
	if timeout <= 0 {
		if subcmd == "conv-status" {
			timeout = e.helperConvStatusTimeout()
		} else {
			timeout = e.helperCallTimeout()
		}
	}
	minTimeout := time.Duration(MinHelperCallTimeoutSec * float64(time.Second))
	if timeout < minTimeout {
		timeout = minTimeout
	}

	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	t0 := time.Now()
	cmd := exec.CommandContext(rctx, helper, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	elapsed := time.Since(t0).Seconds()

	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		e.RecordHelperMetric(subcmd, elapsed, false, true, ExitMountOrPoolFailed)
		return ExitMountOrPoolFailed, HelperResponse{
			OK:      false,
			Code:    ExitMountOrPoolFailed,
			Timeout: true,
			Error:   fmt.Sprintf("gemini-ax-helper %s 超时（超过 %.1fs）", subcmd, timeout.Seconds()),
		}
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			e.RecordHelperMetric(subcmd, elapsed, false, false, ExitHelperError)
			return ExitHelperError, HelperResponse{
				OK:    false,
				Code:  ExitHelperError,
				Error: fmt.Sprintf("执行 gemini-ax-helper 失败：%v", runErr),
			}
		}
	}

	var resp HelperResponse
	parsed := false
	rawOut := strings.TrimSpace(stdout.String())
	if rawOut != "" {
		lines := strings.Split(rawOut, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			ln := strings.TrimSpace(lines[i])
			if strings.HasPrefix(ln, "{") && strings.HasSuffix(ln, "}") {
				if json.Unmarshal([]byte(ln), &resp) == nil {
					parsed = true
					break
				}
			}
		}
	}
	if !parsed {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = rawOut
		}
		if errMsg == "" {
			errMsg = fmt.Sprintf("gemini-ax-helper 异常退出（退出码 %d）", exitCode)
		}
		resp = HelperResponse{
			OK:    exitCode == 0,
			Code:  exitCode,
			Error: errMsg,
		}
	}
	e.RecordHelperMetric(subcmd, elapsed, exitCode == 0 && resp.OK, resp.Timeout, exitCode)
	return exitCode, resp
}

// Check runs helper environment & TCC accessibility diagnostics.
func (e *Engine) Check(ctx context.Context) (int, HelperResponse) {
	return e.RunHelperJSON(ctx, []string{"check"}, 15*time.Second)
}

// Dump returns raw stdout/stderr from `gemini-ax-helper dump`.
func (e *Engine) Dump(ctx context.Context) (int, string, error) {
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return ExitHelperError, "", err
	}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rctx, helper, "dump")
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), string(out), nil
		}
		return ExitHelperError, string(out), err
	}
	return 0, string(out), nil
}

// ResolveMount resolves the deepest connected parent folder for targetDir without touching Gemini UI.
func (e *Engine) ResolveMount(ctx context.Context, targetDir string) (int, HelperResponse) {
	if strings.TrimSpace(targetDir) == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "resolve-mount 必须指定目标目录"}
	}
	canon := CanonicalPath(targetDir)
	return e.RunHelperJSON(ctx, []string{"resolve-mount", "--dir", canon}, 15*time.Second)
}

// ConnectFolder connects a parent folder in Gemini.app under dispatch.lock.
func (e *Engine) ConnectFolder(ctx context.Context, dir string) (int, HelperResponse) {
	canon := CanonicalPath(dir)
	st, err := os.Stat(canon)
	if err != nil || !st.IsDir() {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: fmt.Sprintf("目录不存在或不是文件夹：%s", canon)}
	}
	_ = e.ensureStateDirs()
	lease, ok, lerr := AcquireFairLock(ctx, e.stateDir, "connect-folder", LockPriorityLow, 60*time.Second)
	if lerr != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{"connect-folder", "--dir", canon}, e.helperCallTimeout())
}

// SetupRoots pre-connects a list of parent directories (defaults to ~/work, ~/Projects).
func (e *Engine) SetupRoots(ctx context.Context, roots []string) (int, []HelperResponse) {
	if len(roots) == 0 {
		roots = DefaultParentRoots(e.cfg.ParentRoots)
	}
	var results []HelperResponse
	failed := 0
	for _, raw := range roots {
		canon := CanonicalPath(raw)
		st, err := os.Stat(canon)
		if err != nil || !st.IsDir() {
			e.logf("跳过不存在的目录：%s", canon)
			continue
		}
		code, resp := e.ConnectFolder(ctx, canon)
		results = append(results, resp)
		if code != 0 || !resp.OK {
			failed++
		}
	}
	if failed > 0 {
		return ExitMountOrPoolFailed, results
	}
	return ExitOK, results
}

// PoolFree inspects idle reusable slot availability for targetDir without touching Gemini UI.
func (e *Engine) PoolFree(ctx context.Context, targetDir string) (int, PoolFreeReport) {
	canon := CanonicalPath(targetDir)
	code, rm := e.ResolveMount(ctx, canon)
	mountMode := "unconnected"
	mountDir := ""
	if code == 0 && rm.OK {
		if rm.FolderMode != "" {
			mountMode = rm.FolderMode
		}
		if mountMode == "exact" || mountMode == "parent" {
			mountDir = CanonicalPath(rm.MountDir)
		}
	}
	if mountDir == "" {
		return 1, PoolFreeReport{
			OK:          false,
			FolderMode:  mountMode,
			TargetDir:   canon,
			FreeConvIDs: []string{},
		}
	}

	pool := e.LoadPool()
	preferred, _ := e.PoolCandidatesForMount(pool, mountDir, time.Now())
	busyCount := 0
	for _, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		if CanonicalPath(entry.MountDir) != mountDir {
			continue
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			busyCount++
		}
	}
	freeCount := len(preferred)
	rep := PoolFreeReport{
		OK:            freeCount > 0,
		FreeCount:     freeCount,
		BusyCount:     busyCount,
		TotalForMount: freeCount + busyCount,
		FolderMode:    mountMode,
		MountDir:      mountDir,
		TargetDir:     canon,
		FreeConvIDs:   preferred,
	}
	if freeCount > 0 {
		return 0, rep
	}
	return 1, rep
}

func (e *Engine) waitPreparedSlotIdle(ctx context.Context, cid string, maxWait time.Duration) bool {
	if strings.TrimSpace(cid) == "" || maxWait <= 0 {
		return true
	}
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		code, resp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", cid}, 10*time.Second)
		if code == 0 && resp.OK && resp.ConvFound {
			if !resp.InProgress && !resp.NeedsAttention {
				return true
			}
		} else {
			return true
		}
		if !sleepCtx(ctx, 500*time.Millisecond) {
			return false
		}
	}
	return false
}

// PreparePoolResult summarizes one pre-created pool slot.
type PreparePoolResult struct {
	ConvID        string `json:"convId"`
	MountDir      string `json:"mountDir"`
	SlotIdleReady bool   `json:"slotIdleReady"`
}

// PreparePool creates count reusable mounted slots under dir.
func (e *Engine) PreparePool(ctx context.Context, dir string, count int) (int, []PreparePoolResult, error) {
	canon := CanonicalPath(dir)
	st, err := os.Stat(canon)
	if err != nil || !st.IsDir() {
		return ExitBadArgs, nil, fmt.Errorf("目录不存在或不是文件夹：%s", canon)
	}
	if count < 1 {
		count = 1
	}
	_ = e.ensureStateDirs()

	var created []PreparePoolResult
	for i := 0; i < count; i++ {
		lease, ok, lerr := AcquireFairLock(ctx, e.stateDir, "prepare-pool", LockPriorityLow, e.dispatchTimeout())
		if lerr != nil {
			return ExitInterrupted, created, lerr
		}
		if !ok {
			return ExitMountOrPoolFailed, created, errors.New("等待派发锁超时")
		}
		code, resp := e.RunHelperJSON(ctx, []string{"prepare-pool-slot", "--dir", canon}, e.helperCallTimeout())
		if code == 0 && resp.OK {
			cid := strings.TrimSpace(resp.ConvID)
			mountDir := CanonicalPath(firstNonEmptyStr(resp.MountDir, canon))
			idleReady := true
			if resp.SlotIdleReady != nil && !*resp.SlotIdleReady {
				idleReady = e.waitPreparedSlotIdle(ctx, cid, time.Duration(DefaultPrepareIdleWaitSec*float64(time.Second)))
			}
			if cid != "" {
				pool := e.LoadPool()
				ReapDeadPoolLeases(pool)
				pool.Conversations[cid] = &PoolEntry{
					MountDir:   mountDir,
					Status:     "idle",
					BusyPID:    0,
					TaskID:     "",
					Turns:      0,
					LastUsedTS: float64(time.Now().UnixNano()) / 1e9,
				}
				_ = e.SavePool(pool)
			}
			lease.Release()
			created = append(created, PreparePoolResult{
				ConvID:        cid,
				MountDir:      mountDir,
				SlotIdleReady: idleReady,
			})
			e.emit(Event{
				Kind:      EventPoolUpdated,
				Timestamp: time.Now(),
				ConvID:    cid,
				Dir:       mountDir,
			})
		} else {
			lease.Release()
			rc := code
			if rc == 0 {
				rc = ExitMountOrPoolFailed
			}
			return rc, created, fmt.Errorf("%s", firstNonEmptyStr(resp.Error, fmt.Sprintf("预建槽位失败（退出码 %d）", rc)))
		}
	}
	return ExitOK, created, nil
}

// DismissBackupPrompt clicks "继续" on Gemini's backup-limit prompt under high-priority lock.
func (e *Engine) DismissBackupPrompt(ctx context.Context, nonBlocking bool) (bool, HelperResponse) {
	_ = e.ensureStateDirs()
	wait := 15 * time.Second
	if nonBlocking {
		wait = 0
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dismiss-backup", LockPriorityHigh, wait)
	if err != nil || !ok {
		return false, HelperResponse{OK: true, LockBusy: true}
	}
	defer lease.Release()
	code, resp := e.RunHelperJSON(ctx, []string{"dismiss-backup-prompt"}, e.helperCallTimeout())
	return code == 0 && resp.BackupSkipped, resp
}

// TryCheckConvStatus performs a high-priority locked conv-status check.
func (e *Engine) TryCheckConvStatus(ctx context.Context, convID string, allowTool bool) (bool, HelperResponse) {
	_ = e.ensureStateDirs()
	waitSec := envFloat("GEMINI_APP_STATUS_LOCK_WAIT_SEC", StatusLockWaitSec, MinLockWaitTestSec)
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "conv-status", LockPriorityHigh, time.Duration(waitSec*float64(time.Second)))
	if err != nil || !ok {
		return false, HelperResponse{OK: true, LockBusy: true}
	}
	defer lease.Release()
	argv := []string{"conv-status", "--conv-id", convID}
	if allowTool {
		argv = append(argv, "--allow-tool-confirmation")
	}
	code, resp := e.RunHelperJSON(ctx, argv, e.helperConvStatusTimeout())
	return code == 0 && resp.OK, resp
}

// StopActiveConversation attempts to stop a running conversation via click-stop / stop-conv.
func (e *Engine) StopActiveConversation(ctx context.Context, convID string) bool {
	convID = strings.TrimSpace(convID)
	if convID == "" {
		return false
	}
	_ = e.ensureStateDirs()
	waitSec := envFloat("GEMINI_APP_STOP_LOCK_WAIT_SEC", StopLockWaitSec, MinLockWaitTestSec)
	// Use a detached context with bounded timeout so cancellation signals still verify stop.
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Duration((waitSec+StopHelperTimeoutSec*2)*float64(time.Second)))
	defer cancel()
	lease, ok, err := AcquireFairLock(stopCtx, e.stateDir, "stop-conv", LockPriorityHigh, time.Duration(waitSec*float64(time.Second)))
	if err != nil || !ok {
		e.logf("暂不能核实会话 %s 已停：派发锁忙", convID)
		return false
	}
	defer lease.Release()
	helperTimeout := time.Duration(StopHelperTimeoutSec * float64(time.Second))
	code, resp := e.RunHelperJSON(stopCtx, []string{"click-stop", "--conv-id", convID}, helperTimeout)
	if code == ExitBadArgs || (code != 0 && !resp.Stopped && strings.Contains(strings.ToLower(resp.Error), "click-stop")) {
		code, resp = e.RunHelperJSON(stopCtx, []string{"stop-conv", "--conv-id", convID}, helperTimeout)
	}
	stopped := code == 0 && resp.Stopped
	if !stopped {
		e.logf("未核实会话 %s 已停：%s", convID, firstNonEmptyStr(resp.Error, fmt.Sprintf("exit %d", code)))
	}
	return stopped
}

// CheckConvHealthLocked verifies that convID is idle and healthy for followup while holding lock.
func (e *Engine) CheckConvHealthLocked(ctx context.Context, convID string, pool *PoolState) (bool, int, string, HelperResponse) {
	if pool != nil {
		if entry := pool.Conversations[convID]; entry != nil && entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 仍在运行中（PID %d），无法追问，请改用新派", convID, entry.BusyPID), HelperResponse{ConvID: convID, InProgress: true}
		}
	}
	code, resp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
	if code != 0 || !resp.OK || !resp.ConvFound {
		return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 未找到或不可用，无法追问，请改用新派", convID), resp
	}
	if resp.NeedsAttention {
		return false, ExitNeedsAttention, fmt.Sprintf("原会话 %s 处于「需要注意」(等人确认)，无法追问，请改用新派", convID), resp
	}
	if resp.InProgress {
		return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 仍在运行中，无法追问，请改用新派", convID), resp
	}
	return true, 0, "ok", resp
}

// ConvHealth acquires dispatch.lock and checks whether convID is healthy for followup.
func (e *Engine) ConvHealth(ctx context.Context, convID string) (bool, int, string, HelperResponse) {
	if strings.TrimSpace(convID) == "" {
		return false, ExitBadArgs, "conv-health 需要 --conv-id <会话ID>", HelperResponse{}
	}
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "conv-health", LockPriorityLow, 60*time.Second)
	if err != nil || !ok {
		return false, ExitMountOrPoolFailed, "等待派发锁超时", HelperResponse{}
	}
	defer lease.Release()
	pool := e.LoadPool()
	if ReapDeadPoolLeases(pool) {
		_ = e.SavePool(pool)
	}
	return e.CheckConvHealthLocked(ctx, convID, pool)
}

// SteerConvLocked interrupts a running conversation if needed and sends a redirected prompt.
func (e *Engine) SteerConvLocked(ctx context.Context, convID, mountDir, prompt string) (bool, string, HelperResponse) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "steer-conv", LockPriorityLow, 60*time.Second)
	if err != nil || !ok {
		return false, "等待派发锁超时", HelperResponse{}
	}
	defer lease.Release()

	stCode, stResp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
	if stCode != 0 || !stResp.OK || !stResp.ConvFound {
		return false, firstNonEmptyStr(stResp.Error, fmt.Sprintf("侧边栏未找到会话 %s", convID)), stResp
	}
	if stResp.InProgress {
		stopCode, stopResp := e.RunHelperJSON(ctx, []string{"stop-conv", "--conv-id", convID}, e.helperCallTimeout())
		if stopCode != 0 || !stopResp.OK || !stopResp.Stopped {
			return false, firstNonEmptyStr(stopResp.Error, fmt.Sprintf("停止会话 %s 失败", convID)), stopResp
		}
	}
	cCode, cResp := e.RunHelperJSON(ctx, []string{
		"continue-conv",
		"--conv-id", convID,
		"--mount-dir", mountDir,
		"--prompt", prompt,
	}, e.helperCallTimeout())
	if cCode == 0 && cResp.OK && cResp.Continued {
		return true, "ok", cResp
	}
	return false, firstNonEmptyStr(cResp.Error, cResp.Message, "发送中途插话指令失败"), cResp
}

// ContinueConvLocked sends a continuation prompt to an already-leased conversation.
func (e *Engine) ContinueConvLocked(ctx context.Context, convID, mountDir, prompt string) (int, HelperResponse) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "continue-conv", LockPriorityLow, 60*time.Second)
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{
		"continue-conv",
		"--conv-id", convID,
		"--mount-dir", mountDir,
		"--prompt", prompt,
	}, e.helperCallTimeout())
}

// RenameConv renames a sidebar conversation title (best-effort, <=28 runes).
func (e *Engine) RenameConv(ctx context.Context, convID, title string) (int, HelperResponse) {
	convID = strings.TrimSpace(convID)
	title = truncateRunes(title, MaxConvTitleChars)
	if convID == "" || title == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "rename-conv 需要 --conv-id 和 --title"}
	}
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "rename-conv", LockPriorityLow, 30*time.Second)
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{"rename-conv", "--conv-id", convID, "--title", title}, time.Duration(RenameHelperTimeoutSec*float64(time.Second)))
}

func (e *Engine) renameConversationBestEffort(ctx context.Context, convID, title string) (bool, string) {
	cid := strings.TrimSpace(convID)
	title = truncateRunes(title, MaxConvTitleChars)
	if cid == "" || title == "" {
		return false, ""
	}
	code, resp := e.RunHelperJSON(ctx, []string{"rename-conv", "--conv-id", cid, "--title", title}, time.Duration(RenameHelperTimeoutSec*float64(time.Second)))
	if code == 0 && resp.OK {
		return true, ""
	}
	errStr := firstNonEmptyStr(resp.Error, resp.Message, fmt.Sprintf("exit %d", code))
	e.logf("警告：重命名会话 %s 为「%s」失败（code=%d：%s），不影响任务继续。", cid, title, code, errStr)
	return false, errStr
}

// ProbeModelTier reads Gemini.app's active model tier via AX without guessing.
func (e *Engine) ProbeModelTier(ctx context.Context) (bool, string, string) {
	t := 5 * time.Second
	if ht := e.helperCallTimeout(); ht < t {
		t = ht
	}
	code, resp := e.RunHelperJSON(ctx, []string{"read-model"}, t)
	if code == 0 && resp.OK {
		return resp.ModelReadable, resp.ModelTier, resp.Message
	}
	return false, "", firstNonEmptyStr(resp.Error, fmt.Sprintf("read-model 不可读（退出码 %d）", code))
}

func createTaskDir(projectDir string) (string, string, error) {
	base := time.Now().Format("20060102-150405")
	root := filepath.Join(projectDir, ".gemini-task")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", "", err
	}
	candidate := base
	for idx := 1; ; idx++ {
		dir := filepath.Join(root, candidate)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return candidate, dir, nil
		}
		if !os.IsExist(err) {
			return "", "", err
		}
		candidate = fmt.Sprintf("%s-%02d", base, idx)
	}
}

func touchAliveFile(taskDir string, ts time.Time) {
	p := filepath.Join(taskDir, AliveFilename)
	_ = os.WriteFile(p, []byte(fmt.Sprintf("%.3f\n", float64(ts.UnixNano())/1e9)), 0o600)
}

func latestTaskDirMtime(taskDir string) float64 {
	var latest float64
	if st, err := os.Stat(taskDir); err == nil {
		latest = float64(st.ModTime().UnixNano()) / 1e9
	}
	_ = filepath.WalkDir(taskDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Name() == AliveFilename {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			mt := float64(info.ModTime().UnixNano()) / 1e9
			if mt > latest {
				latest = mt
			}
		}
		return nil
	})
	return latest
}

func saveTaskState(stateFile string, st *TaskState) {
	_ = WriteJSONAtomic(stateFile, st, 0o600)
}

func appendRunHelperOptions(args []string, opts RunOptions) []string {
	if v := strings.TrimSpace(opts.Model); v != "" {
		args = append(args, "--model", v)
	}
	if v := strings.TrimSpace(opts.Mode); v != "" {
		args = append(args, "--mode", v)
	}
	if v := strings.TrimSpace(opts.Tool); v != "" {
		args = append(args, "--tool", v)
	}
	if v := strings.TrimSpace(opts.Notebook); v != "" {
		args = append(args, "--notebook", v)
	}
	if v := strings.TrimSpace(opts.Gem); v != "" {
		args = append(args, "--gem", v)
	}
	for _, ap := range opts.Attachments {
		if v := strings.TrimSpace(ap); v != "" {
			args = append(args, "--attach", v)
		}
	}
	if opts.NewConv {
		args = append(args, "--new-conv")
	}
	return args
}

func (e *Engine) dispatchNewConversationLocked(
	ctx context.Context,
	projectDir, mountDir, prompt, taskID string,
	myPID int,
	extraExcluded map[string]struct{},
	allowOpenPanel bool,
	convTitle, appTag string,
	opts RunOptions,
) (int, HelperResponse, string) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dispatch-new", LockPriorityLow, e.dispatchTimeout())
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}, ""
	}
	defer lease.Release()

	pool := e.LoadPool()
	if ReapDeadPoolLeases(pool) {
		_ = e.SavePool(pool)
	}
	exclSet := map[string]struct{}{}
	for cid := range pool.Conversations {
		exclSet[cid] = struct{}{}
	}
	for cid := range extraExcluded {
		exclSet[cid] = struct{}{}
	}
	allExcluded := make([]string, 0, len(exclSet))
	for cid := range exclSet {
		allExcluded = append(allExcluded, cid)
	}
	sort.Strings(allExcluded)

	helperArgs := []string{"dispatch", "--dir", projectDir, "--prompt", prompt, "--skip-post-wait"}
	if mountDir != "" {
		helperArgs = append(helperArgs, "--mount-dir", mountDir)
	}
	helperArgs = appendRunHelperOptions(helperArgs, opts)
	for _, cid := range allExcluded {
		helperArgs = append(helperArgs, "--exclude-conv", cid)
	}
	helperArgs = append(helperArgs, "--allow-folder-menu")
	if allowOpenPanel {
		helperArgs = append(helperArgs, "--allow-open-panel")
	}

	code, resp := e.RunHelperJSON(ctx, helperArgs, e.helperCallTimeout())
	newCID := ""
	if code == 0 && resp.OK {
		newCID = strings.TrimSpace(resp.ConvID)
		actualMount := CanonicalPath(firstNonEmptyStr(resp.MountDir, mountDir, projectDir))
		if newCID != "" {
			prevTurns := 0
			if prev := pool.Conversations[newCID]; prev != nil {
				prevTurns = prev.Turns
			}
			falseVal := false
			pool.Conversations[newCID] = &PoolEntry{
				MountDir:    actualMount,
				Status:      "busy",
				BusyPID:     myPID,
				TaskID:      taskID,
				Turns:       prevTurns + 1,
				LastUsedTS:  float64(time.Now().UnixNano()) / 1e9,
				LastDone:    &falseVal,
				LastOutcome: "running",
				ConvTitle:   convTitle,
				AppTag:      appTag,
			}
			_ = e.SavePool(pool)
			if convTitle != "" {
				e.renameConversationBestEffort(ctx, newCID, convTitle)
			}
		}
	}
	return code, resp, newCID
}

// Run executes the complete zero-popup dispatch, monitoring, auto-continuation, quality-gating,
// and lease-cleanup lifecycle for one Gemini.app Task mode job.
func (e *Engine) Run(ctx context.Context, opts RunOptions) RunResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if !opts.NewConv && legacyPythonTasksActive() {
		opts.NewConv = true
	}
	if err := e.ensureStateDirs(); err != nil {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("初始化状态目录失败：%v", err)}
	}

	// Circuit-breaker check
	if paused, receipt := e.IsPaused(); paused {
		reason := "连续同类失败触发停工熔断"
		if receipt != nil && receipt.Reason != "" {
			reason = fmt.Sprintf("停工熔断生效中（原因：%s，时间：%s），请修复后在面板点击「恢复派发」或执行 agymate dock resume", receipt.Reason, receipt.At)
		}
		return RunResult{ExitCode: ExitMountOrPoolFailed, Status: "failed", AppState: "failed", Error: reason}
	}

	projectDir := CanonicalPath(opts.Dir)
	if st, err := os.Stat(projectDir); err != nil || !st.IsDir() {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("项目文件夹不存在或不是目录：%s", projectDir)}
	}

	var briefContent []byte
	var briefSrcPath string
	var briefStem string
	if strings.TrimSpace(opts.BriefPath) != "" {
		briefSrcPath = CanonicalPath(opts.BriefPath)
		raw, err := os.ReadFile(briefSrcPath)
		if err != nil {
			return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("任务书文件不存在或不可读：%s (%v)", briefSrcPath, err)}
		}
		briefContent = raw
		briefStem = strings.TrimSuffix(filepath.Base(briefSrcPath), filepath.Ext(briefSrcPath))
	} else if strings.TrimSpace(opts.BriefText) != "" {
		briefContent = []byte(opts.BriefText)
		briefStem = "task"
	} else {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: "必须指定任务书文件 (--brief) 或任务内容 (brief_text)"}
	}

	timeoutMin := opts.TimeoutMin
	if timeoutMin == 0 {
		timeoutMin = DefaultTimeoutMin
	}
	if timeoutMin < 0 {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: "--timeout 必须大于 0（单位：分钟）"}
	}
	pollSec := opts.PollSec
	if pollSec <= 0 {
		pollSec = DefaultPollSec
	}
	if pollSec < MinPollSec {
		pollSec = MinPollSec
	}

	allowOpenPanel := opts.AllowOpenPanel || strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_ALLOW_OPEN_PANEL")) == "1"
	allowFolderMenu := opts.AllowFolderMenu || strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_ALLOW_FOLDER_MENU")) == "1"

	queuedTime := time.Now()
	queuedTS := float64(queuedTime.UnixNano()) / 1e9
	dispatchTimeout := e.dispatchTimeout()
	dispatchDeadline := queuedTime.Add(dispatchTimeout)

	resolveTimeout := e.helperCallTimeout()
	if dispatchTimeout < resolveTimeout {
		resolveTimeout = dispatchTimeout
	}
	resCode, resMount := e.RunHelperJSON(ctx, []string{"resolve-mount", "--dir", projectDir}, resolveTimeout)
	mountMode := "unconnected"
	mountDir := ""
	if resCode == 0 && resMount.OK {
		if resMount.FolderMode != "" {
			mountMode = resMount.FolderMode
		}
		if mountMode == "exact" || mountMode == "parent" {
			mountDir = resMount.MountDir
		}
	}

	taskID, taskDir, err := createTaskDir(projectDir)
	if err != nil {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("创建任务目录失败：%v", err)}
	}
	briefDst := filepath.Join(taskDir, "brief.md")
	resultPath := filepath.Join(taskDir, "result.md")
	if err := os.WriteFile(briefDst, briefContent, 0o600); err != nil {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("写入任务书副本失败：%v", err)}
	}

	targetConvID := strings.TrimSpace(opts.ConvID)
	prompt := BuildPrompt(projectDir, mountDir, taskID)
	if targetConvID != "" {
		prompt = BuildFollowupPrompt(projectDir, mountDir, taskID)
	}

	requestedModelTier := DetectBriefModelTier(briefDst)
	modelReadable, modelTier, modelNote := false, "", "default_tier_no_probe"
	if requestedModelTier == "strongest" || strings.TrimSpace(os.Getenv("GEMINI_APP_PROBE_MODEL")) == "1" {
		modelReadable, modelTier, modelNote = e.ProbeModelTier(ctx)
		if requestedModelTier == "strongest" && !modelReadable {
			e.logf("提示：任务书标记 [重]/[方案]（期望最强思考档），但 Gemini.app 模型档位 AX 不可读：%s", modelNote)
		}
	}
	qualityGateEnabled := ShouldEnableQualityGate(opts.QualityGate, briefDst)

	baseTimeoutSec := timeoutMin * 60.0
	lineName := strings.TrimSpace(opts.Line)
	appTag := strings.TrimSpace(opts.AppTag)
	convTitle := truncateRunes(opts.ConvTitle, MaxConvTitleChars)
	if convTitle == "" && lineName != "" {
		tagFallback := appTag
		if tagFallback == "" && len(taskID) >= AppTagLen {
			tagFallback = taskID[len(taskID)-AppTagLen:]
		}
		convTitle = FormatConvTitle(lineName, briefStem, tagFallback)
	}

	myPID := os.Getpid()
	stateFile := filepath.Join(e.tasksDirPath(), fmt.Sprintf("%s-%d.json", taskID, myPID))
	steerFilePath := strings.TrimSpace(opts.SteerFile)
	if steerFilePath == "" {
		steerFilePath = strings.TrimSpace(os.Getenv("GEMINI_APP_STEER_FILE"))
	}
	if steerFilePath == "" && opts.ManagedByHub {
		steerFilePath = filepath.Join(taskDir, ".steer")
	}

	state := &TaskState{
		Line:               lineName,
		AppTag:             appTag,
		ConvTitle:          convTitle,
		TaskID:             taskID,
		BatchID:            opts.BatchID,
		Profile:            opts.Profile,
		Mode:               opts.Mode,
		Tool:               opts.Tool,
		Notebook:           opts.Notebook,
		Gem:                opts.Gem,
		Model:              opts.Model,
		Attachments:        append([]string(nil), opts.Attachments...),
		RequestedTier:      opts.RequestedTier,
		PID:                myPID,
		Status:             "queued",
		AppState:           "queued",
		RequestedModelTier: requestedModelTier,
		ModelReadable:      modelReadable,
		ModelTier:          modelTier,
		ModelNote:          modelNote,
		Dir:                projectDir,
		ProjectDir:         projectDir,
		MountDir:           firstNonEmptyStr(mountDir, projectDir),
		BriefSrc:           briefSrcPath,
		BriefCopy:          briefDst,
		ResultPath:         resultPath,
		Prompt:             prompt,
		TimeoutMin:         timeoutMin,
		StartedAt:          queuedTime.Format("2006-01-02T15:04:05"),
		StartedTS:          queuedTS,
		QueuedAt:           queuedTS,
		ManagedByHub:       opts.ManagedByHub,
		SteerFile:          steerFilePath,
		StateFile:          stateFile,
	}
	saveTaskState(stateFile, state)
	e.emit(Event{
		Kind:       EventTaskQueued,
		Timestamp:  queuedTime,
		TaskID:     taskID,
		Dir:        projectDir,
		ResultPath: resultPath,
		Title:      firstNonEmptyStr(convTitle, filepath.Base(projectDir)),
	})

	if mountMode == "unconnected" && !allowOpenPanel {
		errMsg := fmt.Sprintf(
			"目标目录 %s 不在任何已连接父目录内（当前已连接 %d 个）。为避免弹出系统选择框抢占前台，默认禁止走 open-panel；请先在 Gemini.app 关联父目录或运行 `agymate dock connect-folder --dir <父目录>`，或显式加 --allow-open-panel。",
			projectDir, len(resMount.ConnectedFolders),
		)
		rc := ExitMountOrPoolFailed
		el := round2(time.Since(queuedTime).Seconds())
		state.Status = "failed"
		state.AppState = "failed"
		state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
		state.Error = errMsg
		state.ExitCode = &rc
		state.ElapsedSec = &el
		saveTaskState(stateFile, state)
		e.RegisterOutcome(taskID, "repo-unmounted")
		e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, Dir: projectDir, Message: errMsg, ExitCode: rc})
		return RunResult{ExitCode: rc, TaskID: taskID, ResultPath: resultPath, Status: "failed", AppState: "failed", Error: errMsg, ElapsedSec: el, StateFile: stateFile}
	}

	var leasedConvID string
	var leaseLastDone *bool
	leaseLastOutcome := "unfinished"
	defer func() {
		if leasedConvID != "" {
			e.ReleasePoolLease(context.Background(), leasedConvID, myPID, taskID, leaseLastDone, leaseLastOutcome)
		}
	}()

	code := ExitMountOrPoolFailed
	var resp HelperResponse
	redispatchCount := 0
	forceNewConv := false
	localExcluded := map[string]struct{}{}
	var dispatchEnterTime time.Time
	renameOK := false
	renameErr := ""

	if targetConvID != "" {
		rem := time.Until(dispatchDeadline)
		lease, locked, lerr := AcquireFairLock(ctx, e.stateDir, "followup-dispatch", LockPriorityLow, rem)
		if lerr != nil {
			return e.handlePreStartCancel(stateFile, state, queuedTime, lerr)
		}
		if !locked {
			code = ExitMountOrPoolFailed
			resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("等待派发锁超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
		} else {
			dispatchEnterTime = time.Now()
			pool := e.LoadPool()
			if ReapDeadPoolLeases(pool) {
				_ = e.SavePool(pool)
			}
			if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool, "dispatch"); restarted {
				pool = e.LoadPool()
				if ReapDeadPoolLeases(pool) {
					_ = e.SavePool(pool)
				}
			}
			healthy, hCode, hErr, _ := e.CheckConvHealthLocked(ctx, targetConvID, pool)
			if !healthy {
				code = hCode
				resp = HelperResponse{OK: false, Code: hCode, Error: hErr, ConvID: targetConvID}
			} else {
				remDispatch := time.Until(dispatchDeadline)
				if remDispatch <= 0 {
					code = ExitMountOrPoolFailed
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				} else {
					targetMount := firstNonEmptyStr(mountDir, projectDir)
					callTimeout := e.helperCallTimeout()
					if remDispatch < callTimeout {
						callTimeout = remDispatch
					}
					cCode, cResp := e.RunHelperJSON(ctx, appendRunHelperOptions([]string{
						"continue-conv",
						"--conv-id", targetConvID,
						"--mount-dir", targetMount,
						"--prompt", prompt,
					}, opts), callTimeout)
					if cCode == 0 && cResp.OK && cResp.Continued {
						code = 0
						resp = cResp
						resp.DispatchMode = "followup"
						resp.ConvID = targetConvID
						if resp.MountDir == "" {
							resp.MountDir = targetMount
						}
						actualMount := CanonicalPath(firstNonEmptyStr(resp.MountDir, targetMount))
						prev := pool.Conversations[targetConvID]
						prevTurns := 0
						effTitle := convTitle
						effTag := appTag
						if prev != nil {
							prevTurns = prev.Turns
							if effTitle == "" {
								effTitle = prev.ConvTitle
							}
							if effTag == "" {
								effTag = prev.AppTag
							}
						}
						falseVal := false
						pool.Conversations[targetConvID] = &PoolEntry{
							MountDir:    actualMount,
							Status:      "busy",
							BusyPID:     myPID,
							TaskID:      taskID,
							Turns:       prevTurns + 1,
							LastUsedTS:  float64(time.Now().UnixNano()) / 1e9,
							LastDone:    &falseVal,
							LastOutcome: "running",
							ConvTitle:   effTitle,
							AppTag:      effTag,
						}
						_ = e.SavePool(pool)
						leasedConvID = targetConvID
						if convTitle != "" {
							renameOK, renameErr = e.renameConversationBestEffort(ctx, targetConvID, convTitle)
						}
					} else {
						var errF string
						switch {
						case cResp.Timeout:
							code = ExitMountOrPoolFailed
							errF = firstNonEmptyStr(cResp.Error, fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds())))
						case cResp.NeedsAttention:
							code = ExitNeedsAttention
							errF = fmt.Sprintf("原会话 %s 处于「需要注意」(等人确认)，无法追问，请改用新派", targetConvID)
						case cResp.InProgress:
							code = ExitConvUnhealthy
							errF = fmt.Sprintf("原会话 %s 仍在运行中，无法追问，请改用新派", targetConvID)
						default:
							if cCode != 0 {
								code = cCode
							} else {
								code = ExitConvUnhealthy
							}
							errF = fmt.Sprintf("%s，请改用新派", firstNonEmptyStr(cResp.Error, cResp.Message, "同一对话追问失败"))
						}
						resp = HelperResponse{OK: false, Code: code, Error: errF, ConvID: targetConvID}
					}
				}
			}
			lease.Release()
		}
	} else {
		for {
			if ctx.Err() != nil {
				return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
			}
			if !time.Now().Before(dispatchDeadline) {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}

			// Step 1 (short lock): read pool & reap dead leases & check preventive restart
			var prefCandidates, exclCandidates []string
			checkedRestartThisIter := false
			lease1, locked1, lerr1 := AcquireFairLock(ctx, e.stateDir, "pool-read", LockPriorityLow, time.Until(dispatchDeadline))
			if lerr1 != nil {
				return e.handlePreStartCancel(stateFile, state, queuedTime, lerr1)
			}
			if !locked1 {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("等待派发锁超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}
			if dispatchEnterTime.IsZero() {
				dispatchEnterTime = time.Now()
			}
			pool1 := e.LoadPool()
			if ReapDeadPoolLeases(pool1) {
				_ = e.SavePool(pool1)
			}
			checkedRestartThisIter = true
			if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool1, "dispatch"); restarted {
				pool1 = e.LoadPool()
				if ReapDeadPoolLeases(pool1) {
					_ = e.SavePool(pool1)
				}
			}
			prefCandidates, exclCandidates = e.PoolCandidatesForMount(pool1, firstNonEmptyStr(mountDir, projectDir), time.Now())
			if forceNewConv {
				prefCandidates = nil
				exclSet := map[string]struct{}{}
				for _, c := range exclCandidates {
					exclSet[c] = struct{}{}
				}
				for c := range pool1.Conversations {
					exclSet[c] = struct{}{}
				}
				for c := range localExcluded {
					exclSet[c] = struct{}{}
				}
				exclCandidates = sortedKeys(exclSet)
			}
			lease1.Release()

			// Step 2 (per-candidate short locks): live conv-status precheck up to MaxLiveConvChecks
			precheckedBad := map[string]struct{}{}
			if !forceNewConv && len(prefCandidates) > 0 {
				checksDone := 0
				foundHealthy := false
				for _, cid := range prefCandidates {
					if foundHealthy || checksDone >= MaxLiveConvChecks {
						break
					}
					rem := time.Until(dispatchDeadline)
					if rem <= 0 {
						break
					}
					chkTimeout := e.helperConvStatusTimeout()
					if rem < chkTimeout {
						chkTimeout = rem
					}
					checksDone++
					leaseChk, lockedChk, lerrChk := AcquireFairLock(ctx, e.stateDir, "precheck-conv-status", LockPriorityLow, rem)
					if lerrChk != nil {
						return e.handlePreStartCancel(stateFile, state, queuedTime, lerrChk)
					}
					if !lockedChk {
						break
					}
					chkCode, chkData := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", cid}, chkTimeout)
					switch {
					case chkData.Timeout:
						precheckedBad[cid] = struct{}{}
						e.logf("跳过候选复用会话 %s：实时 conv-status 查询超时。", cid)
					case chkCode == 0 && chkData.OK && chkData.ConvFound:
						if chkData.NeedsAttention {
							precheckedBad[cid] = struct{}{}
							pNow := e.LoadPool()
							if entry := pNow.Conversations[cid]; entry != nil {
								fVal := false
								entry.LastDone = &fVal
								entry.LastOutcome = "needs_attention"
								_ = e.SavePool(pNow)
							}
							e.logf("跳过候选复用会话 %s：实时状态为「需要注意」(等人确认)。", cid)
						} else if chkData.InProgress {
							precheckedBad[cid] = struct{}{}
							e.logf("跳过候选复用会话 %s：实时状态仍为「进行中」。", cid)
						} else {
							foundHealthy = true
						}
					case chkCode == 0 && chkData.OK && !chkData.ConvFound:
						precheckedBad[cid] = struct{}{}
						e.logf("跳过候选复用会话 %s：侧边栏未找到该会话。", cid)
					default:
						precheckedBad[cid] = struct{}{}
						e.logf("跳过候选复用会话 %s：实时 conv-status 失败（code=%d：%s）。", cid, chkCode, firstNonEmptyStr(chkData.Error, "helper error"))
					}
					leaseChk.Release()
				}
			}

			if !time.Now().Before(dispatchDeadline) {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}

			// Step 3 (short lock): dispatch with --skip-post-wait and atomically lease conv_id
			lease3, locked3, lerr3 := AcquireFairLock(ctx, e.stateDir, "dispatch", LockPriorityLow, time.Until(dispatchDeadline))
			if lerr3 != nil {
				return e.handlePreStartCancel(stateFile, state, queuedTime, lerr3)
			}
			if !locked3 {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("等待派发锁超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}
			pool3 := e.LoadPool()
			if ReapDeadPoolLeases(pool3) {
				_ = e.SavePool(pool3)
			}
			if !checkedRestartThisIter {
				if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool3, "dispatch"); restarted {
					pool3 = e.LoadPool()
					if ReapDeadPoolLeases(pool3) {
						_ = e.SavePool(pool3)
					}
				}
			}
			preferredConvs, excludedConvs := e.PoolCandidatesForMount(pool3, firstNonEmptyStr(mountDir, projectDir), time.Now())
			if forceNewConv {
				preferredConvs = nil
				exclSet := map[string]struct{}{}
				for _, c := range excludedConvs {
					exclSet[c] = struct{}{}
				}
				for c := range pool3.Conversations {
					exclSet[c] = struct{}{}
				}
				for c := range localExcluded {
					exclSet[c] = struct{}{}
				}
				excludedConvs = sortedKeys(exclSet)
			} else {
				exclSet := map[string]struct{}{}
				for _, c := range excludedConvs {
					exclSet[c] = struct{}{}
				}
				for _, c := range exclCandidates {
					exclSet[c] = struct{}{}
				}
				for c := range localExcluded {
					exclSet[c] = struct{}{}
				}
				for c := range precheckedBad {
					exclSet[c] = struct{}{}
				}
				filteredPref := make([]string, 0, len(preferredConvs))
				for _, c := range preferredConvs {
					if _, bad := exclSet[c]; !bad {
						filteredPref = append(filteredPref, c)
					}
				}
				preferredConvs = filteredPref
				excludedConvs = sortedKeys(exclSet)
			}

			remDispatch := time.Until(dispatchDeadline)
			if remDispatch <= 0 {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
			} else {
				helperArgs := []string{"dispatch", "--dir", projectDir, "--prompt", prompt, "--skip-post-wait"}
				if mountDir != "" {
					helperArgs = append(helperArgs, "--mount-dir", mountDir)
				}
				helperArgs = appendRunHelperOptions(helperArgs, opts)
				for _, cid := range preferredConvs {
					helperArgs = append(helperArgs, "--preferred-conv", cid)
				}
				for _, cid := range excludedConvs {
					helperArgs = append(helperArgs, "--exclude-conv", cid)
				}
				if allowFolderMenu || forceNewConv {
					helperArgs = append(helperArgs, "--allow-folder-menu")
				}
				if allowOpenPanel {
					helperArgs = append(helperArgs, "--allow-open-panel")
				}
				callTimeout := e.helperCallTimeout()
				if remDispatch < callTimeout {
					callTimeout = remDispatch
				}
				code, resp = e.RunHelperJSON(ctx, helperArgs, callTimeout)
				if code == 0 && resp.OK {
					cid := strings.TrimSpace(resp.ConvID)
					actualMount := CanonicalPath(firstNonEmptyStr(resp.MountDir, mountDir, projectDir))
					if cid != "" {
						prevTurns := 0
						if prev := pool3.Conversations[cid]; prev != nil {
							prevTurns = prev.Turns
						}
						falseVal := false
						pool3.Conversations[cid] = &PoolEntry{
							MountDir:    actualMount,
							Status:      "busy",
							BusyPID:     myPID,
							TaskID:      taskID,
							Turns:       prevTurns + 1,
							LastUsedTS:  float64(time.Now().UnixNano()) / 1e9,
							LastDone:    &falseVal,
							LastOutcome: "running",
							ConvTitle:   convTitle,
							AppTag:      appTag,
						}
						_ = e.SavePool(pool3)
						leasedConvID = cid
						if convTitle != "" {
							renameOK, renameErr = e.renameConversationBestEffort(ctx, cid, convTitle)
						}
					}
				} else if code == ExitSendFailed && firstNonEmptyStr(resp.DispatchMode, "reuse") != "new_menu" && redispatchCount < MaxRedispatchNewConv {
					if badCID := strings.TrimSpace(resp.ConvID); badCID != "" {
						localExcluded[badCID] = struct{}{}
						if entry := pool3.Conversations[badCID]; entry != nil {
							fVal := false
							entry.LastDone = &fVal
							entry.LastOutcome = "failed"
							_ = e.SavePool(pool3)
						}
					}
				}
			}
			lease3.Release()

			if code == 0 && resp.OK {
				break
			}
			if !time.Now().Before(dispatchDeadline) {
				code = ExitMountOrPoolFailed
				if resp.Error == "" {
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				}
				break
			}
			if code == ExitSendFailed && firstNonEmptyStr(resp.DispatchMode, "reuse") != "new_menu" && redispatchCount < MaxRedispatchNewConv {
				redispatchCount++
				forceNewConv = true
				e.logf("警告：任务 %s 派发发送失败（退出码 14），改开新对话重派（第 %d/%d 次）。", taskID, redispatchCount, MaxRedispatchNewConv)
				continue
			}
			if code == ExitMountOrPoolFailed && resp.PoolAllBusy && time.Now().Before(dispatchDeadline) {
				waitDur := time.Duration(math.Min(pollSec, 2.0) * float64(time.Second))
				if !sleepCtx(ctx, waitDur) {
					return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
				}
				continue
			}
			break
		}
	}

	if code == 0 && resp.OK && leasedConvID == "" && strings.TrimSpace(resp.ConvID) == "" {
		code = ExitMountOrPoolFailed
		resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "派发未拿到 conv_id"}
	}
	if code != 0 || !resp.OK {
		fVal := false
		leaseLastDone = &fVal
		leaseLastOutcome = "failed"
		rc := code
		if rc == 0 {
			rc = ExitSendFailed
		}
		errMsg := firstNonEmptyStr(resp.Error, fmt.Sprintf("派发任务失败（退出码 %d）", rc))
		el := round2(time.Since(queuedTime).Seconds())
		state.Status = "failed"
		state.AppState = "failed"
		state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
		state.Error = errMsg
		state.ExitCode = &rc
		state.RedispatchCount = redispatchCount
		state.ElapsedSec = &el
		saveTaskState(stateFile, state)
		e.RegisterOutcome(taskID, fmt.Sprintf("dispatch-%d", rc))
		e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: targetConvID, Dir: projectDir, Message: errMsg, ExitCode: rc, ElapsedSec: el})
		return RunResult{ExitCode: rc, TaskID: taskID, ConvID: targetConvID, ResultPath: resultPath, Status: "failed", AppState: "failed", Error: errMsg, ElapsedSec: el, StateFile: stateFile}
	}

	// Dispatched successfully: enter monitoring loop
	startedTime := time.Now()
	startedTS := float64(startedTime.UnixNano()) / 1e9
	if dispatchEnterTime.IsZero() {
		dispatchEnterTime = queuedTime
	}
	queueWaitSec := round2(math.Max(0, dispatchEnterTime.Sub(queuedTime).Seconds()))
	dispatchSec := round2(math.Max(0, startedTime.Sub(dispatchEnterTime).Seconds()))
	queueSec := round2(math.Max(0, startedTime.Sub(queuedTime).Seconds()))
	deadlineTS := startedTS + baseTimeoutSec
	maxDeadlineTS := startedTS + baseTimeoutSec*MaxTimeoutMultiplier

	actualMount := firstNonEmptyStr(resp.MountDir, mountDir, projectDir)
	activeConvID := firstNonEmptyStr(leasedConvID, strings.TrimSpace(resp.ConvID))
	dispatchMode := firstNonEmptyStr(resp.DispatchMode, "reuse")

	state.DispatchedAt = startedTS
	state.StartedTS = startedTS
	state.DeadlineTS = deadlineTS
	state.StartedAt = startedTime.Format("2006-01-02T15:04:05")
	state.QueueSeconds = queueSec
	state.QueueWaitSeconds = queueWaitSec
	state.DispatchSeconds = dispatchSec
	state.Status = "running"
	state.AppState = "working"
	state.AppCheckedAt = state.StartedAt
	state.ForegroundSec = resp.ForegroundSec
	state.FolderMode = resp.FolderMode
	state.DispatchMode = dispatchMode
	state.ConvID = activeConvID
	state.ConvTitle = convTitle
	state.AppTag = appTag
	if convTitle != "" {
		rok := renameOK
		state.RenameOK = &rok
		state.RenameError = renameErr
	}
	state.MountDir = actualMount
	state.PrevApp = resp.PrevApp
	state.BackupSkipped = resp.BackupSkipped
	if resp.BackupSkipped {
		state.BackupSkippedCount = 1
	}
	state.DesktopRestored = resp.DesktopRestored
	state.GeminiPrevState = resp.GeminiPrevState
	state.RestoreSteps = resp.RestoreSteps
	state.RestoreSec = resp.RestoreSec
	touchAliveFile(taskDir, startedTime)
	saveTaskState(stateFile, state)

	e.emit(Event{
		Kind:       EventTaskStarted,
		Timestamp:  startedTime,
		TaskID:     taskID,
		ConvID:     activeConvID,
		Dir:        projectDir,
		ResultPath: resultPath,
		Title:      firstNonEmptyStr(convTitle, filepath.Base(projectDir)),
		Message:    fmt.Sprintf("模式=%s · 挂载=%s", dispatchMode, actualMount),
	})
	e.logf("任务 %s 已后台派发（模式=%s，挂载=%s，会话=%s，占用前台 %.2fs），等待 %s 末行 DONE（超时 %.1f 分钟）...",
		taskID, dispatchMode, actualMount, activeConvID, resp.ForegroundSec, resultPath, timeoutMin)

	backupCheckSec := envFloat("GEMINI_APP_RUN_BACKUP_CHECK_SEC", BackupCheckIntervalSec, MinBackupCheckIntervalSec)
	continueCheckSec := envFloat("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", ContinueCheckIntervalSec, MinContinueCheckIntervalSec)
	convLostThresholdSec := envFloat("GEMINI_APP_RUN_CONV_LOST_SEC", ConvLostThresholdSec, MinConvLostThresholdSec)
	needsAttentionFailSec := envFloat("GEMINI_APP_RUN_NEEDS_ATTENTION_SEC", NeedsAttentionFailSec, MinNeedsAttentionFailSec)
	lockBusyAlertSec := envFloat("GEMINI_APP_LOCK_BUSY_ALERT_SECS", LockBusyAlertSec, MinLockBusyAlertSec)
	maxTotalContinue := envInt("GEMINI_APP_RUN_MAX_TOTAL_CONTINUE", MaxTotalContinueCount, 1)
	extendActiveWindowSec := envFloat("GEMINI_APP_ACTIVE_WINDOW_SECS", ExtendActiveWindowSec, MinExtendTestSec)
	extendStepSec := envFloat("GEMINI_APP_EXTEND_STEP_SECS", ExtendStepSec, MinExtendTestSec)
	activityFile := strings.TrimSpace(os.Getenv("GEMINI_APP_ACTIVITY_FILE"))

	lastBackupCheck := startedTS
	lastContinueCheck := startedTS
	var convNotFoundSince float64
	var needsAttentionSince float64
	var lockBusySince float64
	lockBusyAlerted := false
	continueCount := 0
	noProgressContinueCount := 0
	continueSendFailCount := 0
	steeredCount := 0
	extendedCount := 0
	qualityFollowupCount := 0

	alivePath := filepath.Join(taskDir, AliveFilename)
	initialAliveMtime := fileMtimeSec(alivePath)
	lastResultSize := fileSizeBytes(resultPath)
	lastResultGrowTS := 0.0
	lastCheckedFileActivity := latestTaskDirMtime(taskDir)
	lastProgressResultSize := lastResultSize
	lastProgressFileActivity := lastCheckedFileActivity

	for {
		if ctx.Err() != nil {
			stopped := e.StopActiveConversation(ctx, activeConvID)
			fVal := false
			leaseLastDone = &fVal
			leaseLastOutcome = "cancelled"
			el := round2(time.Since(startedTime).Seconds())
			rc := ExitInterrupted
			state.StopVerified = &stopped
			state.Status = "cancelled"
			state.AppState = "failed"
			state.Error = "任务被用户中断"
			state.ExitCode = &rc
			state.ElapsedSec = &el
			state.GenerateSeconds = el
			state.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
			saveTaskState(stateFile, state)
			e.emit(Event{Kind: EventTaskCancelled, Timestamp: time.Now(), TaskID: taskID, ConvID: activeConvID, Dir: projectDir, ElapsedSec: el, ExitCode: rc})
			return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "cancelled", AppState: "failed", MountDir: actualMount, ElapsedSec: el, Error: state.Error, StateFile: stateFile}
		}

		// Track result.md growth
		if curSz := fileSizeBytes(resultPath); curSz > lastResultSize {
			lastResultSize = curSz
			lastResultGrowTS = float64(time.Now().UnixNano()) / 1e9
			if curSz > lastProgressResultSize && noProgressContinueCount > 0 {
				noProgressContinueCount = 0
				lastProgressResultSize = curSz
			}
		}

		// Check completion (DONE marker)
		done, detail := CheckResultDone(resultPath)
		if done {
			if !sleepCtx(ctx, time.Duration(DoneRecheckDelaySec*float64(time.Second))) {
				continue
			}
			if done2, _ := CheckResultDone(resultPath); done2 {
				if qualityGateEnabled {
					qOK, qIssues := CheckResultQuality(resultPath, briefDst, projectDir)
					if !qOK {
						if qualityFollowupCount < MaxQualityFollowups && activeConvID != "" {
							if serr := StripTrailingDone(resultPath); serr != nil {
								e.logf("警告：任务 %s 移除末尾 DONE 失败（%v），跳过追问并降级为 partial 交回。", taskID, serr)
							} else {
								qualityFollowupCount++
								qPrompt := BuildQualityFollowupPrompt(projectDir, actualMount, taskID, qIssues, qualityFollowupCount)
								qCode, qData := e.ContinueConvLocked(ctx, activeConvID, actualMount, qPrompt)
								state.QualityFollowups = qualityFollowupCount
								state.QualityIssues = qIssues
								state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
								if qCode == 0 && qData.OK && qData.Continued {
									touchAliveFile(taskDir, time.Now())
									state.AppState = "working"
									saveTaskState(stateFile, state)
									e.logf("任务 %s 交回自检未过（%s），已同会话追问第 %d/%d 轮。", taskID, strings.Join(qIssues, "；"), qualityFollowupCount, MaxQualityFollowups)
									continue
								}
								e.logf("警告：任务 %s 交回自检追问发送失败（退出码 %d），降级为 partial 交回。", taskID, qCode)
							}
						}
						if derr := DowngradeResultToPartial(resultPath, qIssues); derr != nil {
							e.logf("警告：任务 %s 降级 result.md 为 partial 失败：%v", taskID, derr)
						}
						state.QualityDowngraded = true
						state.QualityIssues = qIssues
						e.logf("任务 %s 追问 %d/%d 轮后仍未达标，已降级为 状态: partial 交回主线。", taskID, qualityFollowupCount, MaxQualityFollowups)
					}
				}

				tVal := true
				leaseLastDone = &tVal
				leaseLastOutcome = "done"
				doneTime := time.Now()
				el := round2(doneTime.Sub(startedTime).Seconds())
				rc := ExitOK
				state.Status = "done"
				state.AppState = "done"
				state.AppCheckedAt = doneTime.Format("2006-01-02T15:04:05")
				state.FinishedAt = state.AppCheckedAt
				state.ElapsedSec = &el
				state.GenerateSeconds = el
				state.ContinueCount = continueCount
				state.RedispatchCount = redispatchCount
				state.Steered = steeredCount
				state.Extended = extendedCount
				state.QualityFollowups = qualityFollowupCount
				state.ExitCode = &rc
				saveTaskState(stateFile, state)
				e.RegisterOutcome(taskID, "")
				resText, _ := os.ReadFile(resultPath)
				e.logf("任务 %s 完成，耗时 %s（排队 %.1fs / 派发 %.1fs / 生成 %.1fs）。", taskID, FormatDuration(el), queueSec, dispatchSec, el)
				e.emit(Event{
					Kind:       EventTaskDone,
					Timestamp:  doneTime,
					TaskID:     taskID,
					ConvID:     activeConvID,
					Dir:        projectDir,
					ResultPath: resultPath,
					Title:      firstNonEmptyStr(convTitle, filepath.Base(projectDir)),
					ElapsedSec: el,
					ExitCode:   0,
				})
				return RunResult{
					ExitCode:   ExitOK,
					TaskID:     taskID,
					ConvID:     activeConvID,
					ResultPath: resultPath,
					ResultText: string(resText),
					Status:     "done",
					AppState:   "done",
					MountDir:   actualMount,
					ElapsedSec: el,
					StateFile:  stateFile,
				}
			}
		}

		// Consume mid-flight steer file if present
		if steerFilePath != "" && activeConvID != "" {
			if st, serr := os.Stat(steerFilePath); serr == nil && !st.IsDir() {
				pending := fmt.Sprintf("%s.%d.pending", steerFilePath, steeredCount+1)
				consumed := fmt.Sprintf("%s.%d.done", steerFilePath, steeredCount+1)
				if rerr := os.Rename(steerFilePath, pending); rerr != nil {
					e.logf("警告：任务 %s 暂存中途插话文件失败（保留原文件）：%v", taskID, rerr)
				} else {
					rawMsg, _ := os.ReadFile(pending)
					steerMsg := strings.TrimSpace(string(rawMsg))
					if steerMsg == "" {
						_ = os.Rename(pending, consumed)
					} else {
						steerPrompt := BuildSteerPrompt(projectDir, actualMount, taskID, steerMsg)
						if okS, errS, _ := e.SteerConvLocked(ctx, activeConvID, actualMount, steerPrompt); okS {
							_ = os.Rename(pending, consumed)
							steeredCount++
							state.Steered = steeredCount
							state.AppState = "working"
							state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
							touchAliveFile(taskDir, time.Now())
							saveTaskState(stateFile, state)
							e.logf("任务 %s 已执行第 %d 次中途插话（会话=%s），继续等待结果...", taskID, steeredCount, activeConvID)
						} else {
							failedPath := fmt.Sprintf("%s.%d.failed", steerFilePath, steeredCount+1)
							_ = os.Rename(pending, failedPath)
							e.logf("警告：任务 %s 中途插话失败（已保留于 %s）：%s", taskID, failedPath, errS)
						}
					}
				}
			}
		}

		nowTS := float64(time.Now().UnixNano()) / 1e9

		// Check timeout & active auto-extension (up to 3x)
		if nowTS >= deadlineTS {
			curAlive := fileMtimeSec(alivePath)
			aliveRecent := curAlive > initialAliveMtime && (nowTS-curAlive) <= extendActiveWindowSec
			resultRecent := lastResultGrowTS > 0 && (nowTS-lastResultGrowTS) <= extendActiveWindowSec
			fileAt := readActivityFileAt(activityFile)
			filesRecent := fileAt >= startedTS && (nowTS-fileAt) <= extendActiveWindowSec
			if (aliveRecent || resultRecent || filesRecent) && deadlineTS < maxDeadlineTS-1e-6 {
				deadlineTS = math.Min(maxDeadlineTS, deadlineTS+extendStepSec)
				extendedCount++
				state.Extended = extendedCount
				state.DeadlineTS = deadlineTS
				saveTaskState(stateFile, state)
				e.logf("任务 %s 仍在产出，自动延长时限（第 %d 次，延长至总计 %s）。", taskID, extendedCount, FormatDuration(deadlineTS-startedTS))
				continue
			}

			fVal := false
			leaseLastDone = &fVal
			leaseLastOutcome = "timeout"
			stopped := e.StopActiveConversation(ctx, activeConvID)
			el := round2(nowTS - startedTS)
			rc := ExitTimeout
			reason := fmt.Sprintf("等待超时（已等 %.1f 分钟，实际 %s）：%s", timeoutMin, FormatDuration(el), detail)
			state.StopVerified = &stopped
			state.Status = "timeout"
			if state.AppState != "lost" {
				state.AppState = "failed"
			}
			state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
			state.FinishedAt = state.AppCheckedAt
			state.Error = reason
			state.ExitCode = &rc
			state.ContinueCount = continueCount
			state.RedispatchCount = redispatchCount
			state.Steered = steeredCount
			state.Extended = extendedCount
			state.QualityFollowups = qualityFollowupCount
			state.ElapsedSec = &el
			state.GenerateSeconds = el
			saveTaskState(stateFile, state)
			e.RegisterOutcome(taskID, "timeout")
			e.emit(Event{
				Kind:       EventTaskTimeout,
				Timestamp:  time.Now(),
				TaskID:     taskID,
				ConvID:     activeConvID,
				Dir:        projectDir,
				ResultPath: resultPath,
				Title:      firstNonEmptyStr(convTitle, filepath.Base(projectDir)),
				Message:    reason,
				ElapsedSec: el,
				ExitCode:   rc,
			})
			return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "timeout", AppState: state.AppState, MountDir: actualMount, ElapsedSec: el, Error: reason, StateFile: stateFile}
		}

		// Periodic non-blocking backup prompt check
		if nowTS-lastBackupCheck >= backupCheckSec {
			lastBackupCheck = nowTS
			if skippedLate, _ := e.DismissBackupPrompt(ctx, true); skippedLate {
				state.BackupSkipped = true
				state.BackupSkippedCount++
				saveTaskState(stateFile, state)
				e.logf("任务 %s 等待期间检测到备份上限提示，已后台点击「继续」跳过备份。", taskID)
			}
		}

		// Periodic conv-status patrol (60s default)
		if activeConvID != "" && nowTS-lastContinueCheck >= continueCheckSec {
			lastContinueCheck = nowTS
			chkOK, chkData := e.TryCheckConvStatus(ctx, activeConvID, true)
			if e.ShouldAttemptAutoRestart() {
				waitSec := envFloat("GEMINI_APP_STATUS_LOCK_WAIT_SEC", StatusLockWaitSec, MinLockWaitTestSec)
				if rLease, rLocked, rErr := AcquireFairLock(ctx, e.stateDir, "app-restart", LockPriorityLow, time.Duration(waitSec*float64(time.Second))); rErr == nil && rLocked {
					poolNow := e.LoadPool()
					if ReapDeadPoolLeases(poolNow) {
						_ = e.SavePool(poolNow)
					}
					e.MaybeAutoRestartLocked(ctx, poolNow, "poll")
					rLease.Release()
				}
			}

			workFileAt := readActivityFileAt(activityFile)
			latestFileActivity := math.Max(latestTaskDirMtime(taskDir), workFileAt)
			filesMoved := latestFileActivity > lastCheckedFileActivity
			lastCheckedFileActivity = latestFileActivity
			checkedTime := time.Now()
			checkedISO := checkedTime.Format("2006-01-02T15:04:05")

			if !chkOK && chkData.LockBusy {
				if lockBusySince == 0 {
					lockBusySince = nowTS
				}
				lockBusyDur := nowTS - lockBusySince
				resultRecentNow := lastResultGrowTS > 0 && (nowTS-lastResultGrowTS) <= extendActiveWindowSec
				dirRecentNow := latestFileActivity > startedTS && (nowTS-latestFileActivity) <= extendActiveWindowSec
				state.LockBusy = true
				state.LockBusySince = time.Unix(int64(lockBusySince), 0).Format("2006-01-02T15:04:05")
				if (filesMoved || resultRecentNow || dirRecentNow) && state.AppState != "needs_attention" {
					touchAliveFile(taskDir, checkedTime)
					state.AppState = "working"
				}
				if !lockBusyAlerted && lockBusyDur >= lockBusyAlertSec {
					lockBusyAlerted = true
					state.LockBusyAlerted = true
					msg := fmt.Sprintf("Gemini App 派发锁拥堵｜任务：%s｜会话：%s｜已连续 %.1f 分钟(%ds) 抢不到 dispatch.lock",
						taskID, activeConvID, lockBusyDur/60.0, int(lockBusyDur))
					e.RecordLocalAlert("lock_busy", msg)
					e.emit(Event{Kind: EventLockBusy, Timestamp: checkedTime, TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: msg})
				}
				saveTaskState(stateFile, state)
				continue
			}

			if chkOK {
				lockBusySince = 0
				lockBusyAlerted = false
				state.LockBusy = false
				state.LockBusySince = ""
				state.LockBusyAlerted = false
			}

			if chkOK && !chkData.ConvFound {
				needsAttentionSince = 0
				state.NeedsAttentionSince = ""
				state.AppCheckedAt = checkedISO
				state.ContinueCount = continueCount
				if convNotFoundSince == 0 {
					convNotFoundSince = nowTS
				}
				noFoundSec := nowTS - convNotFoundSince
				idleDirSec := nowTS - latestFileActivity
				if noFoundSec >= convLostThresholdSec && idleDirSec >= convLostThresholdSec {
					fVal := false
					leaseLastDone = &fVal
					leaseLastOutcome = "lost"
					rc := ExitConvLost
					el := round2(nowTS - startedTS)
					msg := fmt.Sprintf("会话 %s 连续 %s 未在侧边栏找到且任务目录无文件变动，已判定失联", activeConvID, FormatDuration(noFoundSec))
					state.AppState = "lost"
					state.AppStateLostAt = checkedISO
					state.Status = "failed"
					state.FinishedAt = checkedISO
					state.Error = msg
					state.ExitCode = &rc
					state.ElapsedSec = &el
					saveTaskState(stateFile, state)
					e.RegisterOutcome(taskID, "lost")
					e.emit(Event{Kind: EventTaskFailed, Timestamp: checkedTime, TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: msg, ExitCode: rc, ElapsedSec: el})
					return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "lost", MountDir: actualMount, ElapsedSec: el, Error: msg, StateFile: stateFile}
				}
				saveTaskState(stateFile, state)
			} else if chkOK && chkData.ConvFound {
				convNotFoundSince = 0
				state.AppCheckedAt = checkedISO
				if filesMoved || latestFileActivity > lastProgressFileActivity || lastResultSize > lastProgressResultSize {
					lastProgressFileActivity = math.Max(lastProgressFileActivity, latestFileActivity)
					if lastResultSize > lastProgressResultSize {
						lastProgressResultSize = lastResultSize
					}
					noProgressContinueCount = 0
				}
				state.ContinueCount = continueCount

				switch {
				case chkData.ToolAllowed != "":
					e.logf("[%s] 会话 %s 已自动放行工具 %s", checkedISO, activeConvID, chkData.ToolAllowed)
					noProgressContinueCount = 0
					lastProgressFileActivity = math.Max(lastProgressFileActivity, latestFileActivity)
					if lastResultSize > lastProgressResultSize {
						lastProgressResultSize = lastResultSize
					}
					needsAttentionSince = 0
					state.NeedsAttentionSince = ""
					state.AppState = "working"
					touchAliveFile(taskDir, checkedTime)
					saveTaskState(stateFile, state)

				case chkData.NeedsAttention:
					state.AppState = "needs_attention"
					firstAlert := false
					if needsAttentionSince == 0 {
						needsAttentionSince = nowTS
						state.NeedsAttentionSince = checkedISO
						firstAlert = true
						e.logf("警告：任务 %s 会话 %s 处于「需要注意」(等人确认)，满 %s 仍未完成将按失败交回。", taskID, activeConvID, FormatDuration(needsAttentionFailSec))
					}
					if firstAlert {
						e.emit(Event{
							Kind:       EventTaskNeedsAttention,
							Timestamp:  checkedTime,
							TaskID:     taskID,
							ConvID:     activeConvID,
							Dir:        projectDir,
							ResultPath: resultPath,
							Title:      firstNonEmptyStr(convTitle, filepath.Base(projectDir)),
							Message:    fmt.Sprintf("会话 %s 停留在「需要注意」（可能需要人工审批命令或网络权限），满 %s 将超时交回", activeConvID, FormatDuration(needsAttentionFailSec)),
							ElapsedSec: round2(nowTS - startedTS),
						})
					}
					if doneNow, _ := CheckResultDone(resultPath); doneNow {
						saveTaskState(stateFile, state)
						continue
					}
					if nowTS-needsAttentionSince >= needsAttentionFailSec {
						fVal := false
						leaseLastDone = &fVal
						leaseLastOutcome = "needs_attention"
						stopped := e.StopActiveConversation(ctx, activeConvID)
						el := round2(nowTS - startedTS)
						rc := ExitNeedsAttention
						reason := fmt.Sprintf("Gemini App 对话在等人确认(需要注意)，会话 %s", activeConvID)
						state.StopVerified = &stopped
						state.Status = "failed"
						state.AppState = "needs_attention"
						state.FinishedAt = checkedISO
						state.Error = reason
						state.ExitCode = &rc
						state.ElapsedSec = &el
						saveTaskState(stateFile, state)
						e.RegisterOutcome(taskID, "needs-attention")
						e.emit(Event{Kind: EventTaskFailed, Timestamp: checkedTime, TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: reason, ExitCode: rc, ElapsedSec: el})
						return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "needs_attention", MountDir: actualMount, ElapsedSec: el, Error: reason, StateFile: stateFile}
					}
					saveTaskState(stateFile, state)

				case chkData.InProgress:
					needsAttentionSince = 0
					state.NeedsAttentionSince = ""
					noProgressContinueCount = 0
					lastProgressFileActivity = math.Max(lastProgressFileActivity, latestFileActivity)
					if lastResultSize > lastProgressResultSize {
						lastProgressResultSize = lastResultSize
					}
					continueSendFailCount = 0
					touchAliveFile(taskDir, checkedTime)
					state.AppState = "working"
					saveTaskState(stateFile, state)

				default:
					needsAttentionSince = 0
					state.NeedsAttentionSince = ""
					doneNow, detailNow := CheckResultDone(resultPath)
					if doneNow {
						saveTaskState(stateFile, state)
						continue
					}
					if filesMoved {
						state.AppState = "working"
						saveTaskState(stateFile, state)
						continue
					}
					if noProgressContinueCount < MaxContinueCount && continueCount < maxTotalContinue {
						state.AppState = "stopped_retrying"
						saveTaskState(stateFile, state)
						contPrompt := BuildContinuePrompt(projectDir, actualMount, taskID)
						cCode, cData := e.ContinueConvLocked(ctx, activeConvID, actualMount, contPrompt)
						if cData.BackupSkipped {
							state.BackupSkipped = true
							state.BackupSkippedCount++
							saveTaskState(stateFile, state)
						}
						switch {
						case cCode == 0 && cData.OK && cData.NeedsAttention:
							needsAttentionSince = float64(time.Now().UnixNano()) / 1e9
							state.AppState = "needs_attention"
							state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
							state.NeedsAttentionSince = state.AppCheckedAt
							saveTaskState(stateFile, state)
						case cCode == 0 && cData.OK && cData.InProgress:
							continueSendFailCount = 0
							noProgressContinueCount = 0
							touchAliveFile(taskDir, time.Now())
							state.AppState = "working"
							state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
							saveTaskState(stateFile, state)
						case cCode == 0 && cData.OK && cData.Continued:
							continueSendFailCount = 0
							continueCount++
							noProgressContinueCount++
							lastProgressResultSize = lastResultSize
							lastProgressFileActivity = latestFileActivity
							touchAliveFile(taskDir, time.Now())
							state.ContinueCount = continueCount
							state.NoProgressContinueCount = noProgressContinueCount
							state.AppState = "stopped_retrying"
							state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
							state.LastContinueAt = state.AppCheckedAt
							saveTaskState(stateFile, state)
							lastContinueCheck = float64(time.Now().UnixNano()) / 1e9
							e.logf("任务 %s 检测到会话 %s 已停止且无 DONE，已发送第 %d/%d 次续跑提示。", taskID, activeConvID, continueCount, MaxContinueCount)
						default:
							continueSendFailCount++
							errDetail := firstNonEmptyStr(cData.Error, fmt.Sprintf("续跑发送失败（退出码 %d）", cCode))
							state.AppState = "stopped_retrying"
							state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
							state.LastContinueError = errDetail
							saveTaskState(stateFile, state)
							e.logf("警告：任务 %s 续跑失败（连续第 %d/%d 次）：%s", taskID, continueSendFailCount, MaxContinueSendFails, errDetail)

							if continueSendFailCount >= MaxContinueSendFails {
								if redispatchCount < MaxRedispatchNewConv {
									oldCID := activeConvID
									redispatchCount++
									localExcluded[oldCID] = struct{}{}
									fVal := false
									e.ReleasePoolLease(context.Background(), leasedConvID, myPID, taskID, &fVal, "failed")
									leasedConvID = ""
									rCode, rResp, newCID := e.dispatchNewConversationLocked(
										ctx, projectDir, mountDir, prompt, taskID, myPID,
										localExcluded, allowOpenPanel, convTitle, appTag, opts,
									)
									if rCode == 0 && rResp.OK {
										leasedConvID = newCID
										activeConvID = firstNonEmptyStr(newCID, rResp.ConvID)
										actualMount = firstNonEmptyStr(rResp.MountDir, actualMount)
										continueSendFailCount = 0
										continueCount = 0
										noProgressContinueCount = 0
										needsAttentionSince = 0
										convNotFoundSince = 0
										state.NeedsAttentionSince = ""
										touchAliveFile(taskDir, time.Now())
										state.ConvID = activeConvID
										state.DispatchMode = firstNonEmptyStr(rResp.DispatchMode, "new_menu")
										state.RedispatchCount = redispatchCount
										state.AppState = "working"
										state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
										saveTaskState(stateFile, state)
										lastContinueCheck = float64(time.Now().UnixNano()) / 1e9
										e.logf("任务 %s 在会话 %s 连续 %d 次续跑失败，已改开新对话 %s 重派。", taskID, oldCID, MaxContinueSendFails, activeConvID)
									} else {
										rc := rCode
										if rc == 0 {
											rc = ExitSendFailed
										}
										el := round2(time.Since(startedTime).Seconds())
										reason := fmt.Sprintf("会话 %s 连续 %d 次续跑失败，改开新对话重派仍失败：%s", oldCID, MaxContinueSendFails, firstNonEmptyStr(rResp.Error, fmt.Sprintf("退出码 %d", rc)))
										fVal2 := false
										leaseLastDone = &fVal2
										leaseLastOutcome = "failed"
										state.Status = "failed"
										state.AppState = "failed"
										state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
										state.FinishedAt = state.AppCheckedAt
										state.Error = reason
										state.ExitCode = &rc
										state.RedispatchCount = redispatchCount
										state.ElapsedSec = &el
										saveTaskState(stateFile, state)
										e.RegisterOutcome(taskID, "redispatch-failed")
										e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: oldCID, Dir: projectDir, Message: reason, ExitCode: rc, ElapsedSec: el})
										return RunResult{ExitCode: rc, TaskID: taskID, ConvID: oldCID, ResultPath: resultPath, Status: "failed", AppState: "failed", MountDir: actualMount, ElapsedSec: el, Error: reason, StateFile: stateFile}
									}
								} else {
									rc := cCode
									if rc == 0 {
										rc = ExitContinueExhausted
									}
									el := round2(time.Since(startedTime).Seconds())
									reason := fmt.Sprintf("会话 %s 连续 %d 次续跑发送失败（已换新对话重派 %d/%d 次仍失败）：%s", activeConvID, continueSendFailCount, redispatchCount, MaxRedispatchNewConv, errDetail)
									fVal := false
									leaseLastDone = &fVal
									leaseLastOutcome = "continue_exhausted"
									state.Status = "failed"
									state.AppState = "failed"
									state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
									state.FinishedAt = state.AppCheckedAt
									state.Error = reason
									state.ExitCode = &rc
									state.ContinueCount = continueCount
									state.RedispatchCount = redispatchCount
									state.ElapsedSec = &el
									saveTaskState(stateFile, state)
									e.RegisterOutcome(taskID, "continue-exhausted")
									e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: reason, ExitCode: rc, ElapsedSec: el})
									return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "failed", MountDir: actualMount, ElapsedSec: el, Error: reason, StateFile: stateFile}
								}
							}
						}
					} else {
						// Double-check before declaring continue-exhausted
						finalOK, finalData := e.TryCheckConvStatus(ctx, activeConvID, true)
						if finalOK && finalData.ConvFound {
							if finalData.ToolAllowed != "" || finalData.InProgress {
								noProgressContinueCount = 0
								state.NoProgressContinueCount = 0
								state.AppState = "working"
								state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
								touchAliveFile(taskDir, time.Now())
								saveTaskState(stateFile, state)
								e.logf("任务 %s 判停前复核会话 %s 仍在运行，重置续跑额度并继续等待。", taskID, activeConvID)
								continue
							}
							if finalData.NeedsAttention {
								if needsAttentionSince == 0 {
									needsAttentionSince = float64(time.Now().UnixNano()) / 1e9
									state.NeedsAttentionSince = time.Now().Format("2006-01-02T15:04:05")
								}
								state.AppState = "needs_attention"
								state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
								saveTaskState(stateFile, state)
								continue
							}
						}
						fVal := false
						leaseLastDone = &fVal
						leaseLastOutcome = "continue_exhausted"
						el := round2(time.Since(startedTime).Seconds())
						rc := ExitContinueExhausted
						reason := fmt.Sprintf("会话 %s 提前停止，已续跑 %d/%d 次（累计 %d/%d 次）仍未写出末行 DONE（已运行 %s）：%s",
							activeConvID, noProgressContinueCount, MaxContinueCount, continueCount, maxTotalContinue, FormatDuration(el), detailNow)
						state.Status = "failed"
						state.AppState = "failed"
						state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
						state.FinishedAt = state.AppCheckedAt
						state.Error = reason
						state.ExitCode = &rc
						state.ContinueCount = continueCount
						state.NoProgressContinueCount = noProgressContinueCount
						state.RedispatchCount = redispatchCount
						state.ElapsedSec = &el
						saveTaskState(stateFile, state)
						e.RegisterOutcome(taskID, "continue-exhausted")
						e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: activeConvID, Dir: projectDir, ResultPath: resultPath, Message: reason, ExitCode: rc, ElapsedSec: el})
						return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "failed", MountDir: actualMount, ElapsedSec: el, Error: reason, StateFile: stateFile}
					}
				}
			}
		}

		remToDeadline := deadlineTS - nowTS
		sleepSec := math.Min(pollSec, math.Max(0.2, remToDeadline))
		if !sleepCtx(ctx, time.Duration(sleepSec*float64(time.Second))) {
			continue
		}
	}
}

func (e *Engine) handlePreStartCancel(stateFile string, state *TaskState, queuedTime time.Time, err error) RunResult {
	rc := ExitMountOrPoolFailed
	el := round2(time.Since(queuedTime).Seconds())
	state.Status = "failed"
	state.AppState = "failed"
	state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
	state.FinishedAt = state.AppCheckedAt
	state.ExitCode = &rc
	state.Error = fmt.Sprintf("派发未开工前中断（%v），退出 13 供上层重试或回落", err)
	state.ElapsedSec = &el
	saveTaskState(stateFile, state)
	e.emit(Event{Kind: EventTaskCancelled, Timestamp: time.Now(), TaskID: state.TaskID, Dir: state.Dir, Message: state.Error, ExitCode: rc})
	return RunResult{ExitCode: rc, TaskID: state.TaskID, ResultPath: state.ResultPath, Status: "failed", AppState: "failed", Error: state.Error, ElapsedSec: el, StateFile: stateFile}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func fileSizeBytes(p string) int64 {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return st.Size()
}

func fileMtimeSec(p string) float64 {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return float64(st.ModTime().UnixNano()) / 1e9
}

func readActivityFileAt(p string) float64 {
	if p == "" {
		return 0
	}
	var doc struct {
		At float64 `json:"at"`
	}
	if ReadJSONFile(p, &doc) {
		return doc.At
	}
	return 0
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
