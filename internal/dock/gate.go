package dock

import (
	"fmt"
	"strconv"
	"strings"
)

// DispatchBlockedError is a structured error returned when offload gating or
// slot overflow fallback blocks dispatching to Gemini.app.
type DispatchBlockedError struct {
	ExitCode       int      `json:"exit_code"`
	FallbackAction string   `json:"fallback_action"`
	FallbackReason string   `json:"fallback_reason"`
	SlotsRunning   int      `json:"slots_running,omitempty"`
	SlotsMax       int      `json:"slots_max,omitempty"`
	SlotsAvailable int      `json:"slots_available,omitempty"`
	OverflowItems  []string `json:"overflow_items,omitempty"`
	Message        string   `json:"message"`
}

func (e *DispatchBlockedError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// NormalizeOffloadMode canonicalizes offloadMode to auto | on | off (default auto).
func NormalizeOffloadMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case OffloadModeAuto, OffloadModeOn, OffloadModeOff:
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return OffloadModeAuto
	}
}

// NormalizeOverflowPolicy canonicalizes slotOverflowPolicy to fallback | queue (default fallback).
func NormalizeOverflowPolicy(policy string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case OverflowPolicyFallback, OverflowPolicyQueue:
		return strings.ToLower(strings.TrimSpace(policy))
	default:
		return OverflowPolicyFallback
	}
}

// OffloadMode returns the effective normalized offload mode (auto | on | off).
// For backwards compatibility with existing unit tests that supply a mock HelperBin
// without configuring OffloadMode or AppRunningCheck, it defaults to OffloadModeOn.
func (e *Engine) OffloadMode() string {
	if strings.TrimSpace(e.cfg.OffloadMode) != "" {
		return NormalizeOffloadMode(e.cfg.OffloadMode)
	}
	if strings.TrimSpace(e.cfg.HelperBin) != "" && e.cfg.AppRunningCheck == nil {
		return OffloadModeOn
	}
	return OffloadModeAuto
}

// SlotOverflowPolicy returns the effective overflow policy (fallback | queue),
// honoring a non-empty per-call override first.
func (e *Engine) SlotOverflowPolicy(override string) string {
	if strings.TrimSpace(override) != "" {
		return NormalizeOverflowPolicy(override)
	}
	if strings.TrimSpace(e.cfg.SlotOverflowPolicy) != "" {
		return NormalizeOverflowPolicy(e.cfg.SlotOverflowPolicy)
	}
	return OverflowPolicyFallback
}

// EffectiveMaxRunning returns the active concurrent running-task ceiling clamped to [1, 15],
// taking the minimum of EngineConfig.MaxRunning (when > 0) and GlobalMaxRunningTasks().
func (e *Engine) EffectiveMaxRunning() int {
	maxR := GlobalMaxRunningTasks()
	if e != nil && e.cfg.MaxRunning > 0 {
		cfgMax := e.cfg.MaxRunning
		if cfgMax > GeminiAppMaxRunningTasks {
			cfgMax = GeminiAppMaxRunningTasks
		}
		if cfgMax < maxR {
			maxR = cfgMax
		}
	}
	if maxR < 1 {
		return 1
	}
	if maxR > GeminiAppMaxRunningTasks {
		return GeminiAppMaxRunningTasks
	}
	return maxR
}

// IsAppRunning reports whether the native Gemini desktop app main process is currently running.
func (e *Engine) IsAppRunning() bool {
	if e != nil && e.cfg.AppRunningCheck != nil {
		return e.cfg.AppRunningCheck()
	}
	helperOverride := ""
	if e != nil {
		helperOverride = e.cfg.HelperBin
	}
	return probePlatformFn(helperOverride).AppRunning
}

// SlotCapacity returns the current live running task count, effective max running cap,
// and remaining available slots.
func (e *Engine) SlotCapacity() (running, maxR, avail int) {
	maxR = e.EffectiveMaxRunning()
	pool := e.LoadPool()
	ReapDeadPoolLeases(pool)
	running = e.CountGlobalRunningTasks(pool)
	avail = maxR - running
	if avail < 0 {
		avail = 0
	}
	return running, maxR, avail
}

func isNonDesktopBackendRequest(backend string) bool {
	norm := NormalizeBackend(backend)
	if norm == BackendAuto || IsDesktopBackend(norm) {
		return false
	}
	return true
}

// EvaluateOffloadGate checks the three-state offload switch before any desktop dispatch.
// Non-desktop backends (e.g. cli/api) and forceOffload=true bypass this gate.
func (e *Engine) EvaluateOffloadGate(backend string, forceOffload bool) *DispatchBlockedError {
	if forceOffload || isNonDesktopBackendRequest(backend) {
		return nil
	}
	switch e.OffloadMode() {
	case OffloadModeOff:
		return &DispatchBlockedError{
			ExitCode:       ExitOffloadDisabled,
			FallbackAction: "native",
			FallbackReason: "offload_disabled",
			Message:        "[FALLBACK_TO_NATIVE] Gemini.app 下放开关已关闭（off）。请勿再尝试调用 grun/gswarm，立即使用 Antigravity 原生模式（直接执行 / invoke_subagent / 原生 /swarm）完成本任务。",
		}
	case OffloadModeAuto:
		if !e.IsAppRunning() {
			return &DispatchBlockedError{
				ExitCode:       ExitOffloadDisabled,
				FallbackAction: "native",
				FallbackReason: "app_not_running",
				Message:        "[FALLBACK_TO_NATIVE] 当前为自动跟随模式（auto），未检测到运行中的 Gemini.app（已跳过拉起）。请立即使用 Antigravity 原生模式（直接执行 / invoke_subagent / 原生 /swarm）完成本任务。",
			}
		}
	}
	return nil
}

// EvaluateSlotGate checks whether Gemini.app slots are full under the fallback overflow policy.
func (e *Engine) EvaluateSlotGate(onFullOverride string) *DispatchBlockedError {
	if e.SlotOverflowPolicy(onFullOverride) != OverflowPolicyFallback {
		return nil
	}
	running, maxR, avail := e.SlotCapacity()
	if avail > 0 {
		return nil
	}
	return &DispatchBlockedError{
		ExitCode:       ExitSlotsFull,
		FallbackAction: "native_swarm",
		FallbackReason: "slots_full",
		SlotsRunning:   running,
		SlotsMax:       maxR,
		SlotsAvailable: 0,
		Message:        fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（%d/%d）。请勿排队等待，立即使用原生 /swarm 或 invoke_subagent 承接本任务。", running, maxR),
	}
}

type geminiProc struct {
	PID       int
	UptimeSec float64
}

// parseDarwinGeminiPSOutput extracts strictly the main macOS Gemini.app process
// (/Applications/Gemini.app/Contents/MacOS/Gemini) from `ps -eo pid=,etime=,comm=` output,
// ignoring resident helper extensions like FinderSyncExtension or GeminiAppLauncher.
func parseDarwinGeminiPSOutput(psOut string) []geminiProc {
	var procs []geminiProc
	for _, line := range strings.Split(psOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		etime := fields[1]
		comm := strings.TrimSpace(strings.Join(fields[2:], " "))
		if comm == "/Applications/Gemini.app/Contents/MacOS/Gemini" {
			procs = append(procs, geminiProc{
				PID:       pid,
				UptimeSec: ParsePSEtimeSec(etime),
			})
		}
	}
	return procs
}
