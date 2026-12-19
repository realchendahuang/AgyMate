package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	pauseFilename          = "gemini-app-paused"
	failureLedgerFilename  = "gemini-app-health.json"
	alertsLogMaxBytes      = 512 << 10
	alertsLogKeepLines     = 500
	metricsCompactMinBytes = 24 << 10
)

var (
	healthStateMu sync.Mutex
	healthLogMu   sync.Mutex
)

func (e *Engine) metricsFilePath() string {
	return filepath.Join(e.stateDir, "helper_metrics.jsonl")
}

func (e *Engine) appHealthFilePath() string {
	return filepath.Join(e.stateDir, "app_health.json")
}

func (e *Engine) alertsFilePath() string {
	return filepath.Join(e.stateDir, "alerts.jsonl")
}

func (e *Engine) pauseFilePath() string {
	return filepath.Join(e.stateDir, pauseFilename)
}

func (e *Engine) failureLedgerPath() string {
	return filepath.Join(e.stateDir, failureLedgerFilename)
}

// RecordLocalAlert appends an alert entry to alerts.jsonl and logs to stderr/callback.
func (e *Engine) RecordLocalAlert(kind, text string) {
	_ = os.MkdirAll(e.stateDir, 0o700)
	entry := map[string]string{
		"ts":   time.Now().Format("2006-01-02T15:04:05"),
		"kind": kind,
		"text": text,
	}
	if raw, err := json.Marshal(entry); err == nil {
		healthLogMu.Lock()
		path := e.alertsFilePath()
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(raw, '\n'))
			st, serr := f.Stat()
			_ = f.Close()
			if serr == nil && st.Size() > alertsLogMaxBytes {
				trimJSONLLines(path, alertsLogKeepLines)
			}
		}
		healthLogMu.Unlock()
	}
	e.logf("%s", text)
}

// RecordHelperMetric appends a conv-status or dispatch latency sample to helper_metrics.jsonl,
// compacting once line count exceeds HelperMetricsMaxLines.
func (e *Engine) RecordHelperMetric(subcmd string, durSec float64, ok, timedOut bool, code int) {
	if subcmd != "conv-status" && subcmd != "dispatch" {
		return
	}
	_ = os.MkdirAll(e.stateDir, 0o700)
	if durSec < 0 {
		durSec = 0
	}
	entry := HelperMetric{
		TS:          math.Round(float64(time.Now().UnixNano())/1e5) / 1e4,
		Subcmd:      subcmd,
		DurationSec: math.Round(durSec*1e4) / 1e4,
		OK:          ok,
		Timeout:     timedOut,
		Code:        code,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	healthLogMu.Lock()
	defer healthLogMu.Unlock()
	path := e.metricsFilePath()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	st, serr := f.Stat()
	_ = f.Close()
	if serr != nil || st.Size() < metricsCompactMinBytes {
		return
	}

	all, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(all), "\n"), "\n")
	if len(lines) > HelperMetricsMaxLines {
		kept := strings.Join(lines[len(lines)-HelperMetricsKeepLines:], "\n") + "\n"
		_ = AtomicWriteFile(path, []byte(kept), 0o600)
	}
}

// LoadHelperMetrics reads recorded helper metrics strictly newer than sinceTS.
func (e *Engine) LoadHelperMetrics(sinceTS float64) []HelperMetric {
	raw, err := os.ReadFile(e.metricsFilePath())
	if err != nil {
		return nil
	}
	var out []HelperMetric
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var m HelperMetric
		if json.Unmarshal([]byte(ln), &m) != nil {
			continue
		}
		if m.TS <= sinceTS {
			continue
		}
		out = append(out, m)
	}
	return out
}

// LoadAppHealthState reads app_health.json.
func (e *Engine) LoadAppHealthState() AppHealthState {
	var st AppHealthState
	ReadJSONFile(e.appHealthFilePath(), &st)
	return st
}

// SaveAppHealthState writes app_health.json atomically.
func (e *Engine) SaveAppHealthState(st AppHealthState) {
	_ = WriteJSONAtomic(e.appHealthFilePath(), st, 0o600)
}

// SlowEvalDetails holds quantitative latency signals from EvaluateAppSlow.
type SlowEvalDetails struct {
	ReasonType          string
	ConvStatusMedianSec float64
	SampleCount         int
	TimeoutStreak       int
}

// EvaluateAppSlow checks whether recent helper telemetry indicates Gemini.app AX degradation.
func (e *Engine) EvaluateAppSlow(metrics []HelperMetric, sinceTS float64) (bool, string, SlowEvalDetails) {
	if metrics == nil {
		if sinceTS < 0 {
			sinceTS = e.LoadAppHealthState().LastRestartTS
		}
		metrics = e.LoadHelperMetrics(sinceTS)
	}
	var csSamples []float64
	var dpSamples []HelperMetric
	for _, m := range metrics {
		switch m.Subcmd {
		case "conv-status":
			csSamples = append(csSamples, m.DurationSec)
		case "dispatch":
			dpSamples = append(dpSamples, m)
		}
	}
	if len(csSamples) > SlowConvStatusWindow {
		csSamples = csSamples[len(csSamples)-SlowConvStatusWindow:]
	}
	csMedian := medianFloat64(csSamples)
	details := SlowEvalDetails{
		ConvStatusMedianSec: math.Round(csMedian*100) / 100,
		SampleCount:         len(csSamples),
	}
	if len(csSamples) >= SlowConvStatusWindow && csMedian > SlowConvStatusMedianSec {
		details.ReasonType = "conv_status_slow"
		return true, fmt.Sprintf("最近 %d 次 conv-status 中位数 %.1fs > %.1fs", len(csSamples), csMedian, SlowConvStatusMedianSec), details
	}
	if len(dpSamples) >= SlowDispatchTimeoutStreak {
		tail := dpSamples[len(dpSamples)-SlowDispatchTimeoutStreak:]
		allTimeout := true
		for _, m := range tail {
			if !m.Timeout {
				allTimeout = false
				break
			}
		}
		if allTimeout {
			details.ReasonType = "dispatch_timeout_streak"
			details.TimeoutStreak = len(tail)
			return true, fmt.Sprintf("连续 %d 次 dispatch 超时", len(tail)), details
		}
	}
	return false, "ok", details
}

func medianFloat64(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2.0
}

func (e *Engine) isAutoRestartEnabled() bool {
	if e.cfg.DisableAutoRestart {
		return false
	}
	if e.cfg.AutoRestart != nil {
		return *e.cfg.AutoRestart
	}
	if strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_DISABLE_AUTO_RESTART")) == "1" {
		return false
	}
	if strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_ENABLE_AUTO_RESTART")) == "1" {
		return true
	}
	// Never kill host Gemini.app when running against an injected mock helper unless explicitly enabled.
	if strings.TrimSpace(e.cfg.HelperBin) != "" ||
		strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")) != "" ||
		strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")) != "" {
		return false
	}
	return true
}

func (e *Engine) restartCooldownSec() float64 {
	return envFloat("GEMINI_APP_RESTART_COOLDOWN_SECS", AppRestartCooldownSec, MinAppRestartCooldownSec)
}

func (e *Engine) maxUptimeSec() float64 {
	return envFloat("GEMINI_APP_MAX_UPTIME_SECS", AppMaxUptimeSec, MinAppMaxUptimeSec)
}

// ShouldAttemptAutoRestart does a lock-free pre-check before contending on dispatch.lock.
func (e *Engine) ShouldAttemptAutoRestart() bool {
	if !e.isAutoRestartEnabled() {
		return false
	}
	health := e.LoadAppHealthState()
	now := float64(time.Now().UnixNano()) / 1e9
	if health.LastRestartTS > 0 && (now-health.LastRestartTS) < e.restartCooldownSec() {
		return false
	}
	isSlow, _, _ := e.EvaluateAppSlow(nil, health.LastRestartTS)
	return isSlow
}

// InspectComposerDraft reads whether Gemini.app's composer contains an unsent draft
// without activating the window or touching the clipboard.
func (e *Engine) InspectComposerDraft(ctx context.Context, includeText bool) (bool, int, string) {
	hasDraft, draftLen, draftText, _ := e.inspectComposerDraftChecked(ctx, includeText)
	return hasDraft, draftLen, draftText
}

func (e *Engine) inspectComposerDraftChecked(ctx context.Context, includeText bool) (bool, int, string, bool) {
	args := []string{"composer-ready"}
	if includeText {
		args = append(args, "--include-draft")
	}
	code, resp := e.RunHelperJSON(ctx, args, 5*time.Second)
	if code != 0 || !resp.OK {
		return false, 0, "", false
	}
	return resp.ComposerHasDraft, resp.ComposerDraftLen, resp.ComposerDraftText, true
}

// BackupComposerDraft persists unsent draft text to a 0600 file before a forced slow-restart.
func (e *Engine) BackupComposerDraft(draftText string) string {
	if strings.TrimSpace(draftText) == "" {
		return ""
	}
	_ = os.MkdirAll(e.stateDir, 0o700)
	name := fmt.Sprintf("draft-backup-%s-%d.txt", time.Now().Format("20060102-150405"), os.Getpid())
	path := filepath.Join(e.stateDir, name)
	if err := AtomicWriteFile(path, []byte(draftText), 0o600); err != nil {
		return ""
	}
	return path
}

// MaybeAutoRestartLocked evaluates Gemini.app health under dispatch.lock and performs
// either slow-degradation recovery (with draft backup + busy conversation resume) or
// 20h preventive restart when idle and draft-free.
func (e *Engine) MaybeAutoRestartLocked(ctx context.Context, pool *PoolState, trigger string) (bool, string) {
	if !e.isAutoRestartEnabled() {
		return false, "disabled"
	}
	now := float64(time.Now().UnixNano()) / 1e9
	health := e.LoadAppHealthState()
	if health.LastRestartTS > 0 && (now-health.LastRestartTS) < e.restartCooldownSec() {
		return false, "cooldown"
	}

	isSlow, slowReason, details := e.EvaluateAppSlow(nil, health.LastRestartTS)
	var reason, beforeTiming string
	if isSlow {
		reason = slowReason
		if details.ReasonType == "conv_status_slow" {
			beforeTiming = fmt.Sprintf("conv-status 中位数 %.1fs", details.ConvStatusMedianSec)
		} else {
			streak := details.TimeoutStreak
			if streak <= 0 {
				streak = SlowDispatchTimeoutStreak
			}
			beforeTiming = fmt.Sprintf("连续 %d 次 dispatch 超时", streak)
		}
		hasDraft, draftLen, draftText, ok := e.inspectComposerDraftChecked(ctx, true)
		if !ok {
			e.logf("警告：故障重启前检查输入框草稿失败，无法确认是否存在未发送草稿。")
		} else if hasDraft {
			if backupPath := e.BackupComposerDraft(draftText); backupPath != "" {
				e.logf("检测到输入框未发送草稿（%d 字），故障重启前已备份至 %s", draftLen, backupPath)
			}
		}
	} else {
		uptimeSec, running := GetGeminiAppUptimeSec()
		maxUp := e.maxUptimeSec()
		if running && uptimeSec >= maxUp && !HasBusyPoolConvs(pool) {
			hasDraft, draftLen, _, ok := e.inspectComposerDraftChecked(ctx, false)
			if !ok {
				e.logf("跳过主动预防重启：检查输入框草稿失败，避免误丢未发送草稿。")
				return false, "composer_check_failed"
			}
			if hasDraft {
				e.logf("跳过主动预防重启：检测到 Gemini 输入框存在未发送草稿（%d 字），待发送或清空后再重启。", draftLen)
				return false, "composer_draft"
			}
			reason = fmt.Sprintf("主动预防：App 已连续运行 %s（超过 %s）且无 busy 会话", FormatDuration(uptimeSec), FormatDuration(maxUp))
			csNote := "无近期样本"
			if details.SampleCount > 0 {
				csNote = fmt.Sprintf("conv-status 中位数 %.1fs", details.ConvStatusMedianSec)
			}
			beforeTiming = fmt.Sprintf("运行时长 %s（%s）", FormatDuration(uptimeSec), csNote)
		} else {
			return false, "healthy"
		}
	}

	var busyCIDs []string
	for cid, entry := range pool.Conversations {
		if entry != nil && entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			busyCIDs = append(busyCIDs, cid)
		}
	}
	sort.Strings(busyCIDs)
	probeCID := ""
	if len(busyCIDs) > 0 {
		probeCID = busyCIDs[0]
	}

	e.logf("触发 Gemini App 自动重启（入口=%s）：%s", trigger, reason)
	ok, afterTiming, elapsed := e.RestartGeminiAppProcess(ctx, probeCID)

	restartNow := time.Now()
	health.LastRestartTS = math.Round(float64(restartNow.UnixNano())/1e5) / 1e4
	health.LastRestartAt = restartNow.Format("2006-01-02T15:04:05")
	health.LastRestartReason = reason
	health.LastRestartOK = ok
	health.RestartCount++
	e.SaveAppHealthState(health)

	resumed := 0
	if ok && len(busyCIDs) > 0 {
		resumed = e.resumeBusyConversationsLocked(ctx, pool, busyCIDs)
	}

	msg := fmt.Sprintf("Gemini App 自动重启恢复｜原因：%s｜耗时：%s -> %s｜续跑会话：%d/%d",
		reason, beforeTiming, afterTiming, resumed, len(busyCIDs))
	e.RecordLocalAlert("app_restart", msg)
	e.emit(Event{
		Kind:       EventAppRestarted,
		Timestamp:  restartNow,
		Title:      "Gemini App 自动重启",
		Message:    msg,
		ElapsedSec: elapsed,
	})
	return ok, reason
}

func (e *Engine) resumeBusyConversationsLocked(ctx context.Context, pool *PoolState, busyCIDs []string) int {
	resumed := 0
	for _, cid := range busyCIDs {
		entry := pool.Conversations[cid]
		if entry == nil {
			continue
		}
		projectDir := e.projectDirForTask(entry.TaskID, entry.MountDir)
		mountDir := entry.MountDir
		if mountDir == "" {
			mountDir = projectDir
		}
		prompt := BuildContinuePrompt(projectDir, mountDir, entry.TaskID)
		code, resp := e.RunHelperJSON(ctx, []string{
			"continue-conv",
			"--conv-id", cid,
			"--mount-dir", mountDir,
			"--prompt", prompt,
		}, e.helperCallTimeout())
		if code == 0 && resp.OK && (resp.Continued || resp.InProgress) {
			resumed++
			e.logf("App 重启后已触发会话 %s（任务 %s）续跑。", cid, entry.TaskID)
		} else {
			e.logf("警告：App 重启后触发会话 %s 续跑未确认成功：%s", cid, firstNonEmptyStr(resp.Error, fmt.Sprintf("exit %d", code)))
		}
	}
	return resumed
}

func (e *Engine) projectDirForTask(taskID, fallbackMount string) string {
	if taskID != "" {
		for _, st := range e.ListAllTasks() {
			if st.TaskID == taskID {
				if st.ProjectDir != "" {
					return st.ProjectDir
				}
				if st.Dir != "" {
					return st.Dir
				}
			}
		}
	}
	if fallbackMount != "" {
		return fallbackMount
	}
	return "."
}

// IsPaused returns whether the circuit-breaker pause marker is currently active.
func (e *Engine) IsPaused() (bool, *PauseReceipt) {
	var receipt PauseReceipt
	if !ReadJSONFile(e.pauseFilePath(), &receipt) {
		if _, err := os.Stat(e.pauseFilePath()); err == nil {
			return true, &PauseReceipt{Reason: "paused"}
		}
		return false, nil
	}
	return true, &receipt
}

// ClearPause removes the circuit-breaker pause marker and resets the failure streak ledger.
func (e *Engine) ClearPause() error {
	healthStateMu.Lock()
	if err := os.Remove(e.pauseFilePath()); err != nil && !os.IsNotExist(err) {
		healthStateMu.Unlock()
		return err
	}
	ledger := FailureStreakLedger{Recent: [][]string{}, Paused: false}
	_ = WriteJSONAtomic(e.failureLedgerPath(), ledger, 0o600)
	healthStateMu.Unlock()
	e.emit(Event{
		Kind:      EventPoolUpdated,
		Timestamp: time.Now(),
		Title:     "已解除停工熔断",
		Message:   "GeminiDock 停工开关已清除，恢复正常派发",
	})
	return nil
}

// RegisterOutcome tracks consecutive identical failures and trips the circuit-breaker
// after FailureStreakThreshold(3) consecutive failures of the same category.
func (e *Engine) RegisterOutcome(runID, failureKind string) bool {
	if runID == "" {
		return false
	}
	healthStateMu.Lock()
	_ = os.MkdirAll(e.stateDir, 0o700)
	var ledger FailureStreakLedger
	ReadJSONFile(e.failureLedgerPath(), &ledger)

	pausedNow, _ := e.IsPaused()
	if ledger.Paused && !pausedNow {
		ledger.Recent = nil
		ledger.Paused = false
	}

	ignored := map[string]bool{
		"repo-unmounted":     true,
		"paused":             true,
		"lost":               true,
		"continue-exhausted": true,
		"needs-attention":    true,
	}
	if !ignored[failureKind] {
		dup := false
		for _, item := range ledger.Recent {
			if len(item) >= 1 && item[0] == runID {
				dup = true
				break
			}
		}
		if !dup {
			ledger.Recent = append(ledger.Recent, []string{runID, failureKind})
			if len(ledger.Recent) > FailureStreakThreshold {
				ledger.Recent = ledger.Recent[len(ledger.Recent)-FailureStreakThreshold:]
			}
		}
	}

	tripped := false
	if failureKind != "" && len(ledger.Recent) == FailureStreakThreshold {
		allSame := true
		for _, item := range ledger.Recent {
			if len(item) < 2 || item[1] != failureKind {
				allSame = false
				break
			}
		}
		if allSame {
			if !pausedNow {
				receipt := PauseReceipt{
					Reason: failureKind,
					At:     time.Now().Format(time.RFC3339),
				}
				_ = WriteJSONAtomic(e.pauseFilePath(), receipt, 0o600)
				tripped = true
			}
			ledger.Paused = true
		}
	}
	_ = WriteJSONAtomic(e.failureLedgerPath(), ledger, 0o600)
	healthStateMu.Unlock()

	if tripped {
		msg := fmt.Sprintf("GeminiDock 连续 %d 次出现同类失败（%s），已自动触发停工熔断；排查修复后可在控制台或执行 `agymate dock resume` 恢复。", FailureStreakThreshold, failureKind)
		e.RecordLocalAlert("circuit_paused", msg)
		e.emit(Event{
			Kind:      EventCircuitPaused,
			Timestamp: time.Now(),
			Title:     "子代理连续失败已停工熔断",
			Message:   msg,
		})
	}
	return tripped
}

// HealthSummary computes a point-in-time snapshot of slowness, restarts, and circuit breaker state.
func (e *Engine) HealthSummary() HealthSummary {
	st := e.LoadAppHealthState()
	isSlow, reason, details := e.EvaluateAppSlow(nil, st.LastRestartTS)
	paused, receipt := e.IsPaused()
	hs := HealthSummary{
		Slow:                isSlow,
		ConvStatusMedianSec: details.ConvStatusMedianSec,
		SampleCount:         details.SampleCount,
		RestartCount:        st.RestartCount,
		LastRestartAt:       st.LastRestartAt,
		LastRestartReason:   st.LastRestartReason,
		Paused:              paused,
		Pause:               receipt,
	}
	if isSlow {
		hs.SlowReason = reason
	}
	return hs
}
