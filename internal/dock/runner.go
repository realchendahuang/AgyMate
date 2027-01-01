package dock

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var (
	// globalGatePollInterval is the lock-free polling interval while waiting for a Gemini.app running slot (2-3s).
	globalGatePollInterval = DefaultGlobalGatePollInterval
	// taskLimitRetryDelay is the lock-free backoff delay when Gemini.app reports its 15-task limit (5-10s).
	taskLimitRetryDelay = 6 * time.Second
	taskIDSeq           atomic.Uint64
)

// Engine is the Pure Go background subagent orchestration runtime for Gemini.app.
type Engine struct {
	cfg      EngineConfig
	stateDir string
}

const (
	defaultEarlyLostSec     = 60.0
	minEarlyLostConsecutive = 2
)

func earlyLostThresholdSec() float64 {
	if raw := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_EARLY_LOST_SEC")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v
		}
	}
	return defaultEarlyLostSec
}

// shouldFastFailEarlyLost determines whether a conversation that vanished from the sidebar
// shortly after dispatch with zero task-directory output should converge immediately
// instead of waiting for the full 10-minute tolerant lost threshold.
func shouldFastFailEarlyLost(sinceDispatchSec, sinceLastArtifactChangeSec float64, consecutiveLost int, resultExists bool) bool {
	if resultExists {
		return false
	}
	if consecutiveLost < minEarlyLostConsecutive {
		return false
	}
	threshold := earlyLostThresholdSec()
	if sinceDispatchSec < threshold {
		return false
	}
	if sinceLastArtifactChangeSec >= 0 && (sinceLastArtifactChangeSec < threshold || sinceLastArtifactChangeSec+1e-6 < sinceDispatchSec) {
		return false
	}
	return true
}

// Run executes the complete zero-popup dispatch, monitoring, auto-continuation, quality-gating,
// and lease-cleanup lifecycle for one Gemini.app Task mode job.
func (e *Engine) Run(ctx context.Context, opts RunOptions) RunResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := e.ensureStateDirs(); err != nil {
		return RunResult{ExitCode: ExitBadArgs, Status: "failed", Error: fmt.Sprintf("初始化状态目录失败：%v", err)}
	}

	// Cross-platform backend dispatch: explicit non-desktop backend or automatic headless fallback
	// (keep explicit HelperBin overrides on the native desktop path for unit tests).
	reqBackend := strings.TrimSpace(opts.Backend)
	if reqBackend != "" || strings.TrimSpace(e.cfg.HelperBin) == "" {
		resolvedName, backend, berr := ResolveBackend(reqBackend, e)
		if berr != nil {
			// Only surface resolution errors directly when caller explicitly asked for a backend
			// or the host platform has no desktop driver support.
			if reqBackend != "" && !strings.EqualFold(reqBackend, BackendAuto) {
				return RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: berr.Error()}
			}
			if !ProbePlatform(e.cfg.HelperBin).Supported {
				return RunResult{ExitCode: ExitHelperError, Status: "failed", AppState: "failed", Error: berr.Error()}
			}
		} else if backend != nil && !IsDesktopBackend(resolvedName) {
			return backend.Run(ctx, e, opts)
		}
	}

	// Three-state offload gate (0ms short-circuit before creating task dir or invoking helper).
	if blocked := e.EvaluateOffloadGate(reqBackend, opts.ForceOffload); blocked != nil {
		return RunResult{
			ExitCode:       blocked.ExitCode,
			Status:         "fallback",
			AppState:       "fallback",
			FallbackAction: blocked.FallbackAction,
			FallbackReason: blocked.FallbackReason,
			Error:          blocked.Message,
		}
	}
	// Pre-dispatch slot overflow gate (0ms short-circuit when fallback policy and slots are full).
	if slotBlocked := e.EvaluateSlotGate(opts.OnFull); slotBlocked != nil {
		return RunResult{
			ExitCode:       slotBlocked.ExitCode,
			Status:         "fallback",
			AppState:       "fallback",
			FallbackAction: slotBlocked.FallbackAction,
			FallbackReason: slotBlocked.FallbackReason,
			SlotsRunning:   slotBlocked.SlotsRunning,
			SlotsMax:       slotBlocked.SlotsMax,
			SlotsAvailable: slotBlocked.SlotsAvailable,
			Error:          slotBlocked.Message,
		}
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
	_ = EnrichBriefWithRouting(briefDst, opts.Profile)

	promptRouting := PromptRoutingForProfile(opts.Profile)
	targetConvID := strings.TrimSpace(opts.ConvID)
	codebaseMapUsed := targetConvID == "" && hasCodebaseMap(projectDir)
	prompt := BuildPromptWithOptions(projectDir, mountDir, taskID, promptRouting)
	if targetConvID != "" {
		prompt = BuildFollowupPromptWithOptions(projectDir, mountDir, taskID, promptRouting)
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
		CodebaseMapUsed:    codebaseMapUsed,
		ManagedByHub:       opts.ManagedByHub,
		SteerFile:          steerFilePath,
		StateFile:          stateFile,
	}
	saveTaskState(stateFile, state)
	defer func() {
		if state != nil && isTerminalTaskStatus(state.Status) {
			e.RecordTaskPerf(state)
		}
	}()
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
	hitTaskLimit := false
	slotsFullFallback := false
	slotsFullRunning := 0
	slotsFullMax := e.EffectiveMaxRunning()
	overflowPolicy := e.SlotOverflowPolicy(opts.OnFull)
	lastGateLog := time.Time{}

	recordGateWait := func(running, maxRunning int) {
		msg := fmt.Sprintf("等待 Gemini.app 运行槽位释放（当前 %d/%d）", running, maxRunning)
		state.Status = "queued"
		state.AppState = "queued"
		state.Error = msg
		saveTaskState(stateFile, state)
		if lastGateLog.IsZero() || time.Since(lastGateLog) >= 15*time.Second {
			e.logf("任务 %s：%s", taskID, msg)
			lastGateLog = time.Now()
		}
	}
	recordTaskLimitBackoff := func(hint string) {
		msg := fmt.Sprintf("Gemini.app 触发运行任务上限（%d），退避等待槽位释放后重试", GeminiAppMaxRunningTasks)
		if strings.TrimSpace(hint) != "" {
			msg = fmt.Sprintf("%s：%s", msg, strings.TrimSpace(hint))
		}
		state.Status = "queued"
		state.AppState = "queued"
		state.Error = msg
		saveTaskState(stateFile, state)
		e.logf("任务 %s：%s", taskID, msg)
	}
	sleepBackoff := func(dur time.Duration) bool {
		if rem := time.Until(dispatchDeadline); rem < dur {
			dur = rem
		}
		if dur <= 0 {
			return false
		}
		return sleepCtx(ctx, dur)
	}

	if targetConvID != "" {
		for {
			if ctx.Err() != nil {
				return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
			}
			// Lock-free global concurrency gate before acquiring followup-dispatch lock.
			if overflowPolicy == OverflowPolicyFallback {
				runningNow, maxR, avail := e.SlotCapacity()
				if avail <= 0 {
					hitTaskLimit = true
					slotsFullFallback = true
					slotsFullRunning = runningNow
					slotsFullMax = maxR
					code = ExitSlotsFull
					break
				}
			} else {
				slotOK, runningNow, maxRunning, werr := e.WaitForGlobalRunningSlot(ctx, dispatchDeadline, globalGatePollInterval, recordGateWait)
				if werr != nil {
					return e.handlePreStartCancel(stateFile, state, queuedTime, werr)
				}
				if !slotOK {
					hitTaskLimit = true
					code = ExitMountOrPoolFailed
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, TaskLimitReached: true, Error: fmt.Sprintf("等待 Gemini.app 运行槽位释放超时（当前 %d/%d，超过 %s）", runningNow, maxRunning, FormatDuration(dispatchTimeout.Seconds()))}
					break
				}
			}

			rem := time.Until(dispatchDeadline)
			lease, locked, lerr := AcquireFairLock(ctx, e.stateDir, "followup-dispatch", LockPriorityHigh, rem)
			if lerr != nil {
				return e.handlePreStartCancel(stateFile, state, queuedTime, lerr)
			}
			if !locked {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("等待派发锁超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}
			dispatchEnterTime = time.Now()
			pool := e.LoadPool()
			if ReapDeadPoolLeases(pool) {
				e.savePoolWarn(pool, "followup-reap-leases")
			}
			// Re-verify global running count atomically under lock before dispatching.
			if maxR := e.EffectiveMaxRunning(); e.CountGlobalRunningTasks(pool) >= maxR {
				runningUnderLock := e.CountGlobalRunningTasks(pool)
				lease.Release()
				if overflowPolicy == OverflowPolicyFallback {
					hitTaskLimit = true
					slotsFullFallback = true
					slotsFullRunning = runningUnderLock
					slotsFullMax = maxR
					code = ExitSlotsFull
					break
				}
				recordGateWait(runningUnderLock, maxR)
				if !time.Now().Before(dispatchDeadline) {
					hitTaskLimit = true
					code = ExitMountOrPoolFailed
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, TaskLimitReached: true, Error: fmt.Sprintf("等待 Gemini.app 运行槽位释放超时（当前 %d/%d，超过 %s）", runningUnderLock, maxR, FormatDuration(dispatchTimeout.Seconds()))}
					break
				}
				if !sleepBackoff(globalGatePollInterval) {
					if ctx.Err() != nil {
						return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
					}
					continue
				}
				continue
			}

			if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool, "dispatch"); restarted {
				pool = e.LoadPool()
				if ReapDeadPoolLeases(pool) {
					e.savePoolWarn(pool, "followup-post-restart-reap")
				}
			}
			healthy, hCode, hErr, _ := e.CheckConvHealthLocked(ctx, targetConvID, pool)
			retryTaskLimit := false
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
						e.savePoolWarn(pool, "followup-lease-slot")
						leasedConvID = targetConvID
						if convTitle != "" {
							renameOK, renameErr = e.renameConversationBestEffort(ctx, targetConvID, convTitle)
						}
					} else if IsTaskLimitReachedError(cResp, cResp.Error) {
						hitTaskLimit = true
						retryTaskLimit = true
						code = ExitMountOrPoolFailed
						resp = cResp
						resp.OK = false
						resp.TaskLimitReached = true
						if resp.Error == "" {
							resp.Error = fmt.Sprintf("Gemini.app 当前正在运行的任务过多（上限：%d 个）", GeminiAppMaxRunningTasks)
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

			if code == 0 && resp.OK {
				break
			}
			if retryTaskLimit {
				if overflowPolicy == OverflowPolicyFallback {
					slotsFullFallback = true
					r, m, _ := e.SlotCapacity()
					if r < m {
						r = m
					}
					slotsFullRunning = r
					slotsFullMax = m
					code = ExitSlotsFull
					break
				}
				if time.Now().Before(dispatchDeadline) {
					recordTaskLimitBackoff(firstNonEmptyStr(resp.LimitHint, resp.Error))
					if !sleepBackoff(taskLimitRetryDelay) {
						if ctx.Err() != nil {
							return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
						}
						break
					}
					continue
				}
			}
			break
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

			// Lock-free global concurrency gate before acquiring any dispatch lock.
			if overflowPolicy == OverflowPolicyFallback {
				runningNow, maxR, avail := e.SlotCapacity()
				if avail <= 0 {
					hitTaskLimit = true
					slotsFullFallback = true
					slotsFullRunning = runningNow
					slotsFullMax = maxR
					code = ExitSlotsFull
					break
				}
			} else {
				slotOK, runningNow, maxRunning, werr := e.WaitForGlobalRunningSlot(ctx, dispatchDeadline, globalGatePollInterval, recordGateWait)
				if werr != nil {
					return e.handlePreStartCancel(stateFile, state, queuedTime, werr)
				}
				if !slotOK {
					hitTaskLimit = true
					code = ExitMountOrPoolFailed
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, TaskLimitReached: true, Error: fmt.Sprintf("等待 Gemini.app 运行槽位释放超时（当前 %d/%d，超过 %s）", runningNow, maxRunning, FormatDuration(dispatchTimeout.Seconds()))}
					break
				}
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
				e.savePoolWarn(pool1, "dispatch-phase1-reap")
			}
			checkedRestartThisIter = true
			if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool1, "dispatch"); restarted {
				pool1 = e.LoadPool()
				if ReapDeadPoolLeases(pool1) {
					e.savePoolWarn(pool1, "dispatch-phase1-post-restart-reap")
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

			// Step 2: live candidate precheck up to MaxLiveConvChecks (single batch call when >1 candidate, safe single fallback)
			precheckedBad := map[string]struct{}{}
			if !forceNewConv && len(prefCandidates) > 0 {
				var batchUsed bool
				var precheckErr error
				precheckedBad, batchUsed, precheckErr = e.precheckCandidatesWithMeta(ctx, prefCandidates, dispatchDeadline)
				if batchUsed {
					state.BatchPrecheckUsed = true
				}
				if precheckErr != nil {
					return e.handlePreStartCancel(stateFile, state, queuedTime, precheckErr)
				}
			}

			if !time.Now().Before(dispatchDeadline) {
				code = ExitMountOrPoolFailed
				resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: fmt.Sprintf("派发阶段超时（超过 %s 未拿到会话）", FormatDuration(dispatchTimeout.Seconds()))}
				break
			}

			// Step 3 (short lock): atomically re-check global cap, dispatch with --skip-post-wait and lease conv_id
			lease3, locked3, lerr3 := AcquireFairLock(ctx, e.stateDir, "dispatch", LockPriorityHigh, time.Until(dispatchDeadline))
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
				e.savePoolWarn(pool3, "dispatch-phase3-reap")
			}
			if maxR := e.EffectiveMaxRunning(); e.CountGlobalRunningTasks(pool3) >= maxR {
				runningUnderLock := e.CountGlobalRunningTasks(pool3)
				lease3.Release()
				if overflowPolicy == OverflowPolicyFallback {
					hitTaskLimit = true
					slotsFullFallback = true
					slotsFullRunning = runningUnderLock
					slotsFullMax = maxR
					code = ExitSlotsFull
					break
				}
				recordGateWait(runningUnderLock, maxR)
				if !time.Now().Before(dispatchDeadline) {
					hitTaskLimit = true
					code = ExitMountOrPoolFailed
					resp = HelperResponse{OK: false, Code: ExitMountOrPoolFailed, TaskLimitReached: true, Error: fmt.Sprintf("等待 Gemini.app 运行槽位释放超时（当前 %d/%d，超过 %s）", runningUnderLock, maxR, FormatDuration(dispatchTimeout.Seconds()))}
					break
				}
				if !sleepBackoff(globalGatePollInterval) {
					if ctx.Err() != nil {
						return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
					}
					continue
				}
				continue
			}

			if !checkedRestartThisIter {
				if restarted, _ := e.MaybeAutoRestartLocked(ctx, pool3, "dispatch"); restarted {
					pool3 = e.LoadPool()
					if ReapDeadPoolLeases(pool3) {
						e.savePoolWarn(pool3, "dispatch-phase3-post-restart-reap")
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
						e.savePoolWarn(pool3, "dispatch-lease-slot")
						leasedConvID = cid
						if convTitle != "" {
							renameOK, renameErr = e.renameConversationBestEffort(ctx, cid, convTitle)
						}
					}
				} else if IsTaskLimitReachedError(resp, resp.Error) {
					hitTaskLimit = true
					resp.TaskLimitReached = true
				} else if code == ExitSendFailed && firstNonEmptyStr(resp.DispatchMode, "reuse") != "new_menu" && redispatchCount < MaxRedispatchNewConv {
					if badCID := strings.TrimSpace(resp.ConvID); badCID != "" {
						localExcluded[badCID] = struct{}{}
						if entry := pool3.Conversations[badCID]; entry != nil {
							fVal := false
							entry.LastDone = &fVal
							entry.LastOutcome = "failed"
							e.savePoolWarn(pool3, "dispatch-reuse-failed")
						}
					}
				}
			}
			lease3.Release()

			if code == 0 && resp.OK {
				break
			}
			if IsTaskLimitReachedError(resp, resp.Error) {
				hitTaskLimit = true
				if overflowPolicy == OverflowPolicyFallback {
					slotsFullFallback = true
					r, m, _ := e.SlotCapacity()
					if r < m {
						r = m
					}
					slotsFullRunning = r
					slotsFullMax = m
					code = ExitSlotsFull
					break
				}
				if time.Now().Before(dispatchDeadline) {
					recordTaskLimitBackoff(firstNonEmptyStr(resp.LimitHint, resp.Error))
					if !sleepBackoff(taskLimitRetryDelay) {
						if ctx.Err() != nil {
							return e.handlePreStartCancel(stateFile, state, queuedTime, ctx.Err())
						}
						break
					}
					continue
				}
				code = ExitMountOrPoolFailed
				if resp.Error == "" {
					resp.Error = fmt.Sprintf("Gemini.app 当前正在运行的任务过多（上限：%d 个），等待超时", GeminiAppMaxRunningTasks)
				}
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

	if slotsFullFallback {
		fVal := false
		leaseLastDone = &fVal
		leaseLastOutcome = "fallback"
		rc := ExitSlotsFull
		errMsg := fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（%d/%d）。请勿排队等待，立即使用原生 /swarm 或 invoke_subagent 承接本任务。", slotsFullRunning, slotsFullMax)
		el := round2(time.Since(queuedTime).Seconds())
		state.Status = "fallback"
		state.AppState = "fallback"
		state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
		state.FinishedAt = state.AppCheckedAt
		state.Error = errMsg
		state.ExitCode = &rc
		state.RedispatchCount = redispatchCount
		state.ElapsedSec = &el
		saveTaskState(stateFile, state)
		e.RegisterOutcome(taskID, "task-limit-reached")
		e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: targetConvID, Dir: projectDir, Message: errMsg, ExitCode: rc, ElapsedSec: el})
		return RunResult{
			ExitCode:       rc,
			TaskID:         taskID,
			ConvID:         targetConvID,
			ResultPath:     resultPath,
			Status:         "fallback",
			AppState:       "fallback",
			FallbackAction: "native_swarm",
			FallbackReason: "slots_full",
			SlotsRunning:   slotsFullRunning,
			SlotsMax:       slotsFullMax,
			SlotsAvailable: 0,
			Error:          errMsg,
			ElapsedSec:     el,
			StateFile:      stateFile,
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
		failureKind := fmt.Sprintf("dispatch-%d", rc)
		if hitTaskLimit || IsTaskLimitReachedError(resp, errMsg) {
			failureKind = "task-limit-reached"
		}
		e.RegisterOutcome(taskID, failureKind)
		e.emit(Event{Kind: EventTaskFailed, Timestamp: time.Now(), TaskID: taskID, ConvID: targetConvID, Dir: projectDir, Message: errMsg, ExitCode: rc, ElapsedSec: el})
		return RunResult{ExitCode: rc, TaskID: taskID, ConvID: targetConvID, ResultPath: resultPath, Status: "failed", AppState: "failed", Error: errMsg, ElapsedSec: el, StateFile: stateFile}
	}

	// Dispatched successfully: enter monitoring loop
	state.Error = ""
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
	ledgerStartedAt := state.StartedAt
	e.appendConvLedgerWarn(ConvLedgerEntry{
		ConvID:    activeConvID,
		TaskID:    taskID,
		Dir:       projectDir,
		Mode:      firstNonEmptyStr(opts.Mode, "task"),
		CreatedAt: ledgerStartedAt,
		Status:    "running",
		Model:     firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
	}, "task-start")
	defer func() {
		if activeConvID != "" && isTerminalTaskStatus(state.Status) {
			fin := state.FinishedAt
			if fin == "" {
				fin = time.Now().Format("2006-01-02T15:04:05")
			}
			e.appendConvLedgerWarn(ConvLedgerEntry{
				ConvID:     activeConvID,
				TaskID:     taskID,
				Dir:        projectDir,
				Mode:       firstNonEmptyStr(opts.Mode, "task"),
				CreatedAt:  ledgerStartedAt,
				FinishedAt: fin,
				Status:     state.Status,
				Model:      firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
			}, "task-finish")
		}
	}()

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

	// 若常驻 LaunchAgent 尚无 TCC 权限（waiting_tcc），由当前已继承宿主 TCC 权限的 dock run
	// 自动拉起会话级事件驱动 AXObserver guardian，确保允许框 ~150ms–2s 自动放行而非干等 60s 巡检。
	var stopSessionGuardian func()
	if stopFn, started := e.StartSessionGuardian(ctx); started {
		stopSessionGuardian = stopFn
		e.logf("已为任务 %s 拉起会话级事件审批守护（自动继承宿主辅助功能权限，实时放行允许框）。", taskID)
	}
	defer func() {
		if stopSessionGuardian != nil {
			stopSessionGuardian()
		}
	}()

	backupWindowSec := envFloat("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", BackupCheckWindowSec, MinBackupCheckIntervalSec)
	backupProbeOffsets := backupProbeSchedule(backupWindowSec)
	backupProbeIdx := 0
	continueCheckSec := envFloat("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", ContinueCheckIntervalSec, MinContinueCheckIntervalSec)
	activeSkipWindowSec := envFloat("GEMINI_APP_RUN_ACTIVE_SKIP_SEC", ActiveLocalSkipWindowSec, MinActiveLocalSkipWindowSec)
	convLostThresholdSec := envFloat("GEMINI_APP_RUN_CONV_LOST_SEC", ConvLostThresholdSec, MinConvLostThresholdSec)
	needsAttentionFailSec := envFloat("GEMINI_APP_RUN_NEEDS_ATTENTION_SEC", NeedsAttentionFailSec, MinNeedsAttentionFailSec)
	lockBusyAlertSec := envFloat("GEMINI_APP_LOCK_BUSY_ALERT_SECS", LockBusyAlertSec, MinLockBusyAlertSec)
	maxTotalContinue := envInt("GEMINI_APP_RUN_MAX_TOTAL_CONTINUE", MaxTotalContinueCount, 1)
	extendActiveWindowSec := envFloat("GEMINI_APP_ACTIVE_WINDOW_SECS", ExtendActiveWindowSec, MinExtendTestSec)
	extendStepSec := envFloat("GEMINI_APP_EXTEND_STEP_SECS", ExtendStepSec, MinExtendTestSec)
	activityFile := strings.TrimSpace(os.Getenv("GEMINI_APP_ACTIVITY_FILE"))
	localPollSec := math.Min(pollSec, MaxLocalResultPollSec)

	lastGuardianCheck := startedTS
	lastContinueCheck := startedTS
	activeDispatchTS := startedTS
	var convNotFoundSince float64
	consecutiveLost := 0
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
	initialTaskDirMtime := latestTaskDirMtime(taskDir)
	lastLocalActivityTS := 0.0
	if lastResultSize > 0 {
		lastResultGrowTS = fileMtimeSec(resultPath)
		lastLocalActivityTS = lastResultGrowTS
	}
	lastCheckedFileActivity := initialTaskDirMtime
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
			if lastResultGrowTS > lastLocalActivityTS {
				lastLocalActivityTS = lastResultGrowTS
			}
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
								qPrompt := BuildQualityFollowupPromptWithOptions(projectDir, actualMount, taskID, qIssues, qualityFollowupCount, promptRouting)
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
						steerPrompt := BuildSteerPromptWithOptions(projectDir, actualMount, taskID, steerMsg, promptRouting)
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

		// Lightweight lock-free session guardian takeover check
		if stopSessionGuardian == nil && nowTS-lastGuardianCheck >= GuardianTakeoverCheckSec {
			lastGuardianCheck = nowTS
			if stopFn, started := e.StartSessionGuardian(ctx); started {
				stopSessionGuardian = stopFn
				e.logf("检测到后台守护未就绪，任务 %s 已自动接管会话级事件审批守护。", taskID)
			}
		}

		// Bounded early-window non-blocking backup prompt check (at most 3 probes within first 45s, then STOP)
		elapsedSinceStart := nowTS - startedTS
		if backupProbeIdx < len(backupProbeOffsets) {
			if elapsedSinceStart > backupWindowSec {
				backupProbeIdx = len(backupProbeOffsets)
			} else if elapsedSinceStart >= backupProbeOffsets[backupProbeIdx] {
				backupProbeIdx++
				for backupProbeIdx < len(backupProbeOffsets) && elapsedSinceStart >= backupProbeOffsets[backupProbeIdx] {
					backupProbeIdx++
				}
				skippedLate, bResp := e.DismissBackupPrompt(ctx, true)
				if !bResp.LockBusy {
					state.BackupProbes++
				}
				if skippedLate {
					state.BackupSkipped = true
					state.BackupSkippedCount++
					e.logf("任务 %s 等待期间检测到备份上限提示，已后台点击「继续」跳过备份。", taskID)
				}
				if !bResp.LockBusy || skippedLate {
					saveTaskState(stateFile, state)
				}
			}
		}

		// Periodic conv-status patrol (60s default; skips AX lock if local activity moved within 90s)
		if activeConvID != "" && nowTS-lastContinueCheck >= continueCheckSec {
			lastContinueCheck = nowTS
			workFileAt := readActivityFileAt(activityFile)
			dirMtime := latestTaskDirMtime(taskDir)
			latestFileActivity := math.Max(dirMtime, workFileAt)
			filesMoved := latestFileActivity > lastCheckedFileActivity
			if dirMtime > initialTaskDirMtime && dirMtime > lastLocalActivityTS {
				lastLocalActivityTS = dirMtime
			}
			if workFileAt >= startedTS && workFileAt > lastLocalActivityTS {
				lastLocalActivityTS = workFileAt
			}
			if lastResultGrowTS > lastLocalActivityTS {
				lastLocalActivityTS = lastResultGrowTS
			}
			if filesMoved || latestFileActivity > lastProgressFileActivity || lastResultSize > lastProgressResultSize {
				lastProgressFileActivity = math.Max(lastProgressFileActivity, latestFileActivity)
				if lastResultSize > lastProgressResultSize {
					lastProgressResultSize = lastResultSize
				}
				noProgressContinueCount = 0
			}
			lastCheckedFileActivity = latestFileActivity
			checkedTime := time.Now()
			checkedISO := checkedTime.Format("2006-01-02T15:04:05")

			if shouldSkipConvStatusForLocalActivity(nowTS, lastLocalActivityTS, activeSkipWindowSec, state.AppState) {
				state.ActiveSkipCount++
				touchAliveFile(taskDir, checkedTime)
				state.AppState = "working"
				state.AppCheckedAt = checkedISO
				saveTaskState(stateFile, state)
				continue
			}

			chkOK, chkData := e.TryCheckConvStatus(ctx, activeConvID, true)
			if e.ShouldAttemptAutoRestart() {
				waitSec := envFloat("GEMINI_APP_STATUS_LOCK_WAIT_SEC", StatusLockWaitSec, MinLockWaitTestSec)
				if rLease, rLocked, rErr := AcquireFairLock(ctx, e.stateDir, "app-restart", LockPriorityLow, time.Duration(waitSec*float64(time.Second))); rErr == nil && rLocked {
					poolNow := e.LoadPool()
					if ReapDeadPoolLeases(poolNow) {
						e.savePoolWarn(poolNow, "poll-reap-leases")
					}
					e.MaybeAutoRestartLocked(ctx, poolNow, "poll")
					rLease.Release()
				}
			}

			postWorkFileAt := readActivityFileAt(activityFile)
			postDirMtime := latestTaskDirMtime(taskDir)
			postLatestActivity := math.Max(postDirMtime, postWorkFileAt)
			if postLatestActivity > latestFileActivity {
				filesMoved = true
				latestFileActivity = postLatestActivity
				lastCheckedFileActivity = postLatestActivity
			}
			if postDirMtime > initialTaskDirMtime && postDirMtime > lastLocalActivityTS {
				lastLocalActivityTS = postDirMtime
			}
			if postWorkFileAt >= startedTS && postWorkFileAt > lastLocalActivityTS {
				lastLocalActivityTS = postWorkFileAt
			}
			checkedTime = time.Now()
			checkedISO = checkedTime.Format("2006-01-02T15:04:05")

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
				consecutiveLost++
				sinceDispatchSec := math.Max(0, nowTS-activeDispatchTS)
				sinceLastArtifactChangeSec := sinceDispatchSec
				if latestFileActivity > initialTaskDirMtime {
					sinceLastArtifactChangeSec = math.Max(0, nowTS-latestFileActivity)
				}
				if lastResultGrowTS > activeDispatchTS {
					sinceLastArtifactChangeSec = math.Min(sinceLastArtifactChangeSec, math.Max(0, nowTS-lastResultGrowTS))
				}
				resultStat, resultStatErr := os.Stat(resultPath)
				resultExists := resultStatErr == nil && !resultStat.IsDir()

				if shouldFastFailEarlyLost(sinceDispatchSec, sinceLastArtifactChangeSec, consecutiveLost, resultExists) {
					if redispatchCount < MaxRedispatchNewConv {
						oldCID := activeConvID
						redispatchCount++
						localExcluded[oldCID] = struct{}{}
						e.logf("警告：任务 %s 会话 %s 派发后 %s 内连续 %d 次失联且任务目录无任何产出，触发早期失联快检，改开新对话（--new-conv）自动重派（第 %d/%d 次）。",
							taskID, oldCID, FormatDuration(sinceDispatchSec), consecutiveLost, redispatchCount, MaxRedispatchNewConv)
						fVal := false
						e.ReleasePoolLease(context.Background(), leasedConvID, myPID, taskID, &fVal, "lost")
						leasedConvID = ""
						redispatchOpts := opts
						redispatchOpts.NewConv = true
						rCode, rResp, newCID := e.dispatchNewConversationLocked(
							ctx, projectDir, mountDir, prompt, taskID, myPID,
							localExcluded, allowOpenPanel, convTitle, appTag, redispatchOpts,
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
							consecutiveLost = 0
							nowRedispatch := time.Now()
							activeDispatchTS = float64(nowRedispatch.UnixNano()) / 1e9
							touchAliveFile(taskDir, nowRedispatch)
							initialTaskDirMtime = latestTaskDirMtime(taskDir)
							lastCheckedFileActivity = initialTaskDirMtime
							lastContinueCheck = activeDispatchTS
							state.NeedsAttentionSince = ""
							state.ConvID = activeConvID
							state.DispatchMode = firstNonEmptyStr(rResp.DispatchMode, "new_menu")
							state.RedispatchCount = redispatchCount
							state.AppState = "working"
							nowRedispatchISO := nowRedispatch.Format("2006-01-02T15:04:05")
							state.AppCheckedAt = nowRedispatchISO
							saveTaskState(stateFile, state)
							e.appendConvLedgerWarn(ConvLedgerEntry{
								ConvID:     oldCID,
								TaskID:     taskID,
								Dir:        projectDir,
								Mode:       firstNonEmptyStr(opts.Mode, "task"),
								CreatedAt:  ledgerStartedAt,
								FinishedAt: nowRedispatchISO,
								Status:     "failed",
								Model:      firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
							}, "fast-lost-redispatch-old")
							ledgerStartedAt = nowRedispatchISO
							e.appendConvLedgerWarn(ConvLedgerEntry{
								ConvID:    activeConvID,
								TaskID:    taskID,
								Dir:       projectDir,
								Mode:      firstNonEmptyStr(opts.Mode, "task"),
								CreatedAt: ledgerStartedAt,
								Status:    "running",
								Model:     firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
							}, "fast-lost-redispatch-new")
							e.logf("任务 %s 早期失联快检已成功切换至新对话 %s 继续执行。", taskID, activeConvID)
							continue
						}
						fVal2 := false
						leaseLastDone = &fVal2
						leaseLastOutcome = "lost"
						rc := ExitConvLost
						el := round2(time.Since(startedTime).Seconds())
						msg := fmt.Sprintf("会话 %s 早期失联（派发后 %s 连续 %d 次失联且无产出），改开新对话重派失败：%s",
							oldCID, FormatDuration(sinceDispatchSec), consecutiveLost, firstNonEmptyStr(rResp.Error, fmt.Sprintf("退出码 %d", rCode)))
						state.AppState = "lost"
						state.AppStateLostAt = checkedISO
						state.Status = "failed"
						state.FinishedAt = checkedISO
						state.Error = msg
						state.ExitCode = &rc
						state.RedispatchCount = redispatchCount
						state.ElapsedSec = &el
						saveTaskState(stateFile, state)
						e.RegisterOutcome(taskID, "lost")
						e.emit(Event{Kind: EventTaskFailed, Timestamp: checkedTime, TaskID: taskID, ConvID: oldCID, Dir: projectDir, Message: msg, ExitCode: rc, ElapsedSec: el})
						return RunResult{ExitCode: rc, TaskID: taskID, ConvID: oldCID, ResultPath: resultPath, Status: "failed", AppState: "lost", MountDir: actualMount, ElapsedSec: el, Error: msg, StateFile: stateFile}
					}

					fVal := false
					leaseLastDone = &fVal
					leaseLastOutcome = "lost"
					rc := ExitConvLost
					el := round2(nowTS - startedTS)
					msg := fmt.Sprintf("会话 %s 派发后 %s 内连续 %d 次未在侧边栏找到且任务目录无新产出（已重派 %d/%d 次），触发早期失联快检退出",
						activeConvID, FormatDuration(sinceDispatchSec), consecutiveLost, redispatchCount, MaxRedispatchNewConv)
					e.logf("警告：任务 %s %s", taskID, msg)
					state.AppState = "lost"
					state.AppStateLostAt = checkedISO
					state.Status = "failed"
					state.FinishedAt = checkedISO
					state.Error = msg
					state.ExitCode = &rc
					state.RedispatchCount = redispatchCount
					state.ElapsedSec = &el
					saveTaskState(stateFile, state)
					e.RegisterOutcome(taskID, "lost")
					e.emit(Event{Kind: EventTaskFailed, Timestamp: checkedTime, TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: msg, ExitCode: rc, ElapsedSec: el})
					return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "lost", MountDir: actualMount, ElapsedSec: el, Error: msg, StateFile: stateFile}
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
					state.RedispatchCount = redispatchCount
					state.ElapsedSec = &el
					saveTaskState(stateFile, state)
					e.RegisterOutcome(taskID, "lost")
					e.emit(Event{Kind: EventTaskFailed, Timestamp: checkedTime, TaskID: taskID, ConvID: activeConvID, Dir: projectDir, Message: msg, ExitCode: rc, ElapsedSec: el})
					return RunResult{ExitCode: rc, TaskID: taskID, ConvID: activeConvID, ResultPath: resultPath, Status: "failed", AppState: "lost", MountDir: actualMount, ElapsedSec: el, Error: msg, StateFile: stateFile}
				}
				saveTaskState(stateFile, state)
			} else if chkOK && chkData.ConvFound {
				convNotFoundSince = 0
				consecutiveLost = 0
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
						contPrompt := BuildContinuePromptWithOptions(projectDir, actualMount, taskID, promptRouting)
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
										consecutiveLost = 0
										activeDispatchTS = float64(time.Now().UnixNano()) / 1e9
										state.NeedsAttentionSince = ""
										touchAliveFile(taskDir, time.Now())
										state.ConvID = activeConvID
										state.DispatchMode = firstNonEmptyStr(rResp.DispatchMode, "new_menu")
										state.RedispatchCount = redispatchCount
										state.AppState = "working"
										state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
										saveTaskState(stateFile, state)
										nowRedispatchISO := time.Now().Format("2006-01-02T15:04:05")
										e.appendConvLedgerWarn(ConvLedgerEntry{
											ConvID:     oldCID,
											TaskID:     taskID,
											Dir:        projectDir,
											Mode:       firstNonEmptyStr(opts.Mode, "task"),
											CreatedAt:  ledgerStartedAt,
											FinishedAt: nowRedispatchISO,
											Status:     "failed",
											Model:      firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
										}, "stall-redispatch-old")
										ledgerStartedAt = nowRedispatchISO
										e.appendConvLedgerWarn(ConvLedgerEntry{
											ConvID:    activeConvID,
											TaskID:    taskID,
											Dir:       projectDir,
											Mode:      firstNonEmptyStr(opts.Mode, "task"),
											CreatedAt: ledgerStartedAt,
											Status:    "running",
											Model:     firstNonEmptyStr(state.ActualModel, opts.Model, state.ModelTier),
										}, "stall-redispatch-new")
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
		sleepSec := math.Min(localPollSec, math.Max(0.05, remToDeadline))
		if !sleepCtx(ctx, time.Duration(sleepSec*float64(time.Second))) {
			continue
		}
	}
}
