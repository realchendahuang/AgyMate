// Package dock implements AgyMate's native Pure Go background subagent orchestration
// engine for macOS /Applications/Gemini.app (Task mode), embedding the native Swift
// Accessibility helper and preserving zero-CGO cross-platform builds.
//
// Scheduling architecture, zero-popup conversation pool semantics, and the embedded
// ax_helper.swift are adapted from GeminiDock (MIT License, see NOTICE).
package dock

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// GeminiAppMaxRunningTasks is the empirical hard concurrency ceiling enforced by
// macOS /Applications/Gemini.app ("当前正在运行的任务过多（上限：15 个）").
const GeminiAppMaxRunningTasks = 15

// EnvDockMaxRunning overrides the global running-task gate ceiling (clamped to 1..15).
const EnvDockMaxRunning = "AGYMATE_DOCK_MAX_RUNNING"

// GlobalMaxRunningTasks returns the active global running-task cap for Gemini.app.
// Defaults to GeminiAppMaxRunningTasks (15) and honors AGYMATE_DOCK_MAX_RUNNING,
// always clamped within [1, GeminiAppMaxRunningTasks].
func GlobalMaxRunningTasks() int {
	raw := strings.TrimSpace(os.Getenv(EnvDockMaxRunning))
	if raw == "" {
		return GeminiAppMaxRunningTasks
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return GeminiAppMaxRunningTasks
	}
	if v < 1 {
		return 1
	}
	if v > GeminiAppMaxRunningTasks {
		return GeminiAppMaxRunningTasks
	}
	return v
}

// ClampMaxConcurrent normalizes a requested concurrency value using defaultVal
// when n <= 0, and clamps the result to [1, GeminiAppMaxRunningTasks].
func ClampMaxConcurrent(n, defaultVal int) int {
	if n <= 0 {
		n = defaultVal
	}
	if n <= 0 {
		n = 1
	}
	if n > GeminiAppMaxRunningTasks {
		return GeminiAppMaxRunningTasks
	}
	return n
}

// Standard exit codes compatible with GeminiDock CLI conventions.
const (
	ExitOK                = 0
	ExitBadArgs           = 2
	ExitNoAccessibility   = 10
	ExitAppUnavailable    = 11
	ExitTaskModeFailed    = 12
	ExitMountOrPoolFailed = 13
	ExitSendFailed        = 14
	ExitHelperError       = 15
	ExitContinueExhausted = 16
	ExitNeedsAttention    = 17
	ExitConvUnhealthy     = 18
	ExitConvLost          = 19
	ExitOffloadDisabled   = 20
	ExitSlotsFull         = 21
	ExitTimeout           = 124
	ExitInterrupted       = 130

	OffloadModeAuto        = "auto"
	OffloadModeOn          = "on"
	OffloadModeOff         = "off"
	OverflowPolicyFallback = "fallback"
	OverflowPolicyQueue    = "queue"
)

// Priority levels for FairLock.
const (
	LockPriorityHigh = 0 // dispatch, dispatch-new, followup-dispatch, dispatch-chat, dispatch-media, continue-conv, steer-conv, stop-conv, release-lease
	LockPriorityLow  = 1 // conv-status, dismiss-backup, precheck-conv-status, pool-read, delete-conv, prepare-pool, connect-folder, app-restart
)

// Default scheduling constants matching battle-tested GeminiDock thresholds.
const (
	DefaultTimeoutMin             = 15.0
	DefaultPollSec                = 0.5
	MaxLocalResultPollSec         = 0.5
	ChatMediaPollSec              = 2.0
	MinPollSec                    = 0.1
	DoneRecheckDelaySec           = 0.2
	BackupCheckIntervalSec        = 4.0
	MinBackupCheckIntervalSec     = 0.1
	BackupCheckWindowSec          = 45.0
	MaxBackupCheckProbes          = 3
	GuardianTakeoverCheckSec      = 15.0
	ActiveLocalSkipWindowSec      = 90.0
	MinActiveLocalSkipWindowSec   = 0.05
	ContinueCheckIntervalSec      = 60.0
	MinContinueCheckIntervalSec   = 0.2
	MaxContinueCount              = 2
	MaxTotalContinueCount         = 12
	MaxContinueSendFails          = 3
	MaxLiveConvChecks             = 3
	MaxRedispatchNewConv          = 1
	NeedsAttentionFailSec         = 300.0
	MinNeedsAttentionFailSec      = 0.2
	ConvLostThresholdSec          = 600.0
	MinConvLostThresholdSec       = 0.2
	AliveFilename                 = ".alive"
	StopHelperTimeoutSec          = 6.0
	ExtendActiveWindowSec         = 600.0
	ExtendStepSec                 = 1800.0
	MaxTimeoutMultiplier          = 3.0
	MinExtendTestSec              = 0.05
	ReserveSeconds                = 15 * 60
	MaxConvTitleChars             = 28
	RenameHelperTimeoutSec        = 10.0
	AppTagLen                     = 4
	HelperCallTimeoutSec          = 150.0
	HelperConvStatusTimeoutSec    = 60.0
	MinHelperCallTimeoutSec       = 0.2
	DispatchTimeoutSec            = 480.0
	MinDispatchTimeoutSec         = 0.2
	LockQueuePollSec              = 0.05
	LockTicketGraceSec            = 0.5
	LockBusyAlertSec              = 300.0
	MinLockBusyAlertSec           = 0.2
	StatusLockWaitSec             = 45.0
	StopLockWaitSec               = 120.0
	MinLockWaitTestSec            = 0.05
	MaxIdleConvsPerMount          = 3
	MinIdleConvsPerMount          = 1
	MaxReservedPerMount           = 8
	HelperMetricsMaxLines         = 200
	HelperMetricsKeepLines        = 100
	SlowConvStatusWindow          = 5
	SlowConvStatusMedianSec       = 15.0
	SlowDispatchTimeoutStreak     = 2
	AppRestartCooldownSec         = 1800.0
	MinAppRestartCooldownSec      = 0.1
	AppMaxUptimeSec               = 72000.0 // 20h preventive restart threshold
	MinAppMaxUptimeSec            = 0.1
	AppQuitCmdTimeoutSec          = 10.0
	AppQuitWaitSec                = 20.0
	AppKillWaitSec                = 5.0
	AppLaunchWaitSec              = 30.0
	AppRestartPollSec             = 0.5
	AppPostRestartProbeTimeoutSec = 20.0
	MaxQualityFollowups           = 2
	FailureStreakThreshold        = 3
	DefaultPrepareIdleWaitSec     = 15.0
)

// BatchConvStatus mirrors BatchConvStatus emitted by ax_helper.swift's conv-status-batch command.
type BatchConvStatus struct {
	ConvFound      bool   `json:"conv_found"`
	InProgress     bool   `json:"in_progress"`
	NeedsAttention bool   `json:"needs_attention"`
	SidebarDesc    string `json:"sidebar_desc,omitempty"`
	RateLimited    bool   `json:"rate_limited,omitempty"`
}

// HelperResponse mirrors JSONResult emitted by ax_helper.swift.
type HelperResponse struct {
	OK                    bool                       `json:"ok"`
	Code                  int                        `json:"code"`
	Message               string                     `json:"message,omitempty"`
	Error                 string                     `json:"error,omitempty"`
	Timeout               bool                       `json:"timeout,omitempty"`
	LockBusy              bool                       `json:"lock_busy,omitempty"`
	FolderMode            string                     `json:"folder_mode,omitempty"`
	MountDir              string                     `json:"mount_dir,omitempty"`
	TargetDir             string                     `json:"target_dir,omitempty"`
	ForegroundSec         float64                    `json:"foreground_sec,omitempty"`
	PrevApp               string                     `json:"prev_app,omitempty"`
	WindowTitle           string                     `json:"window_title,omitempty"`
	Trusted               *bool                      `json:"trusted,omitempty"`
	GeminiRunning         *bool                      `json:"gemini_running,omitempty"`
	GeminiInstalled       *bool                      `json:"gemini_installed,omitempty"`
	ConnectedFolders      []string                   `json:"connected_folders,omitempty"`
	ActiveUserAlias       string                     `json:"active_user_alias,omitempty"`
	RecommendedRoots      map[string]bool            `json:"recommended_roots,omitempty"`
	BackupSkipped         bool                       `json:"backup_skipped,omitempty"`
	ConvID                string                     `json:"conv_id,omitempty"`
	DispatchMode          string                     `json:"dispatch_mode,omitempty"`
	PoolAllBusy           bool                       `json:"pool_all_busy,omitempty"`
	DesktopRestored       bool                       `json:"desktop_restored,omitempty"`
	GeminiPrevState       string                     `json:"gemini_prev_state,omitempty"`
	RestoreSteps          []string                   `json:"restore_steps,omitempty"`
	RestoreSec            *float64                   `json:"restore_sec,omitempty"`
	ConvFound             bool                       `json:"conv_found,omitempty"`
	InProgress            bool                       `json:"in_progress,omitempty"`
	NeedsAttention        bool                       `json:"needs_attention,omitempty"`
	SidebarBusy           bool                       `json:"sidebar_busy,omitempty"`
	HasStopButton         bool                       `json:"has_stop_button,omitempty"`
	SidebarDesc           string                     `json:"sidebar_desc,omitempty"`
	Continued             bool                       `json:"continued,omitempty"`
	SidebarScrolled       bool                       `json:"sidebar_scrolled,omitempty"`
	SidebarScrollBefore   *float64                   `json:"sidebar_scroll_before,omitempty"`
	SidebarScrollAfter    *float64                   `json:"sidebar_scroll_after,omitempty"`
	PressFallbackSelected bool                       `json:"press_fallback_selected,omitempty"`
	Stopped               bool                       `json:"stopped,omitempty"`
	ToolAllowed           string                     `json:"tool_allowed,omitempty"`
	Renamed               bool                       `json:"renamed,omitempty"`
	ConvTitle             string                     `json:"conv_title,omitempty"`
	ModelTier             string                     `json:"model_tier,omitempty"`
	ModelReadable         bool                       `json:"model_readable,omitempty"`
	ComposerReady         *bool                      `json:"composer_ready,omitempty"`
	ComposerHasDraft      bool                       `json:"composer_has_draft,omitempty"`
	ComposerDraftLen      int                        `json:"composer_draft_len,omitempty"`
	ComposerDraftText     string                     `json:"composer_draft_text,omitempty"`
	SlotIdleReady         *bool                      `json:"slot_idle_ready,omitempty"`
	StepTimingsMs         map[string]float64         `json:"step_timings_ms,omitempty"`
	ReplyText             string                     `json:"reply_text,omitempty"`
	DownloadedFiles       []string                   `json:"downloaded_files,omitempty"`
	ApprovedCount         int                        `json:"approved_count,omitempty"`
	BlockedCount          int                        `json:"blocked_count,omitempty"`
	Approvals             []map[string]any           `json:"approvals,omitempty"`
	AvailableModels       []string                   `json:"available_models,omitempty"`
	RateLimited           bool                       `json:"rate_limited,omitempty"`
	TaskLimitReached      bool                       `json:"task_limit_reached,omitempty"`
	LimitHint             string                     `json:"limit_hint,omitempty"`
	DryRun                bool                       `json:"dry_run,omitempty"`
	Matched               []string                   `json:"matched,omitempty"`
	Missing               []string                   `json:"missing,omitempty"`
	Deleted               []string                   `json:"deleted,omitempty"`
	SkippedBusy           []string                   `json:"skipped_busy,omitempty"`
	Failed                []string                   `json:"failed,omitempty"`
	Conversations         map[string]BatchConvStatus `json:"conversations,omitempty"`
	WindowUnavailable     string                     `json:"window_unavailable_reason,omitempty"`
}

// IsTaskLimitReachedError reports whether a helper response or error string indicates
// macOS Gemini.app rejected starting a new task due to its 15 running-tasks hard cap.
func IsTaskLimitReachedError(resp HelperResponse, errText string) bool {
	if resp.TaskLimitReached {
		return true
	}
	candidates := []string{resp.Error, resp.Message, resp.LimitHint, errText}
	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if matchTaskLimitText(s) {
			return true
		}
	}
	return false
}

func matchTaskLimitText(s string) bool {
	zhKeywords := []string{
		"当前正在运行的任务过多",
		"上限：15",
		"上限:15",
		"上限: 15",
		"请等待部分任务完成后再启动新任务",
	}
	for _, kw := range zhKeywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	lower := strings.ToLower(s)
	enKeywords := []string{
		"too many running tasks",
		"limit: 15",
		"limit:15",
		"maximum number of running tasks",
		"task_limit_reached",
	}
	for _, kw := range enKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// PoolEntry stores lease and reuse metadata for one Gemini.app Task conversation.
type PoolEntry struct {
	MountDir      string  `json:"mount_dir"`
	Status        string  `json:"status"` // idle | busy
	BusyPID       int     `json:"busy_pid"`
	TaskID        string  `json:"task_id"`
	Turns         int     `json:"turns"`
	LastUsedTS    float64 `json:"last_used_ts"`
	LastDone      *bool   `json:"last_done,omitempty"`
	LastOutcome   string  `json:"last_outcome,omitempty"`
	ReservedUntil float64 `json:"reserved_until,omitempty"`
	ConvTitle     string  `json:"conv_title,omitempty"`
	AppTag        string  `json:"app_tag,omitempty"`
}

// PoolState represents conv_pool.json on disk.
type PoolState struct {
	Conversations map[string]*PoolEntry `json:"conversations"`
}

// TaskState represents tasks/<task_id>-<pid>.json on disk, wire-compatible with GeminiDock.
type TaskState struct {
	Line                    string   `json:"line,omitempty"`
	AppTag                  string   `json:"app_tag,omitempty"`
	ConvTitle               string   `json:"conv_title,omitempty"`
	TaskID                  string   `json:"task_id"`
	BatchID                 string   `json:"batch_id,omitempty"`
	Profile                 string   `json:"profile,omitempty"`
	Mode                    string   `json:"mode,omitempty"`
	Tool                    string   `json:"tool,omitempty"`
	Notebook                string   `json:"notebook,omitempty"`
	Gem                     string   `json:"gem,omitempty"`
	Model                   string   `json:"model,omitempty"`
	Attachments             []string `json:"attachments,omitempty"`
	RequestedTier           string   `json:"requested_tier,omitempty"`
	ResolvedTier            string   `json:"resolved_tier,omitempty"`
	ActualModel             string   `json:"actual_model,omitempty"`
	FallbackFrom            string   `json:"fallback_from,omitempty"`
	PID                     int      `json:"pid"`
	Status                  string   `json:"status"`    // queued | dispatching | running | done | failed | timeout | cancelled | exited
	AppState                string   `json:"app_state"` // queued | working | needs_attention | stopped_retrying | done | failed | lost
	ContinueCount           int      `json:"continue_count"`
	NoProgressContinueCount int      `json:"no_progress_continue_count,omitempty"`
	RedispatchCount         int      `json:"redispatch_count,omitempty"`
	Steered                 int      `json:"steered"`
	Extended                int      `json:"extended"`
	QualityFollowups        int      `json:"quality_followups"`
	QualityDowngraded       bool     `json:"quality_downgraded,omitempty"`
	QualityIssues           []string `json:"quality_issues,omitempty"`
	RequestedModelTier      string   `json:"requested_model_tier,omitempty"`
	ModelReadable           bool     `json:"model_readable,omitempty"`
	ModelTier               string   `json:"model_tier,omitempty"`
	ModelNote               string   `json:"model_note,omitempty"`
	AppCheckedAt            string   `json:"app_checked_at,omitempty"`
	AppStateLostAt          string   `json:"app_state_lost_at,omitempty"`
	NeedsAttentionSince     string   `json:"needs_attention_since,omitempty"`
	LastContinueAt          string   `json:"last_continue_at,omitempty"`
	LastContinueError       string   `json:"last_continue_error,omitempty"`
	LockBusy                bool     `json:"lock_busy,omitempty"`
	LockBusySince           string   `json:"lock_busy_since,omitempty"`
	LockBusyAlerted         bool     `json:"lock_busy_alerted,omitempty"`
	Dir                     string   `json:"dir"`
	ProjectDir              string   `json:"project_dir,omitempty"`
	MountDir                string   `json:"mount_dir"`
	BriefSrc                string   `json:"brief_src,omitempty"`
	BriefCopy               string   `json:"brief_copy,omitempty"`
	ResultPath              string   `json:"result_path"`
	Prompt                  string   `json:"prompt,omitempty"`
	TimeoutMin              float64  `json:"timeout_min"`
	StartedAt               string   `json:"started_at"`
	FinishedAt              string   `json:"finished_at,omitempty"`
	StartedTS               float64  `json:"started_ts"`
	QueuedAt                float64  `json:"queued_at"`
	DispatchedAt            float64  `json:"dispatched_at,omitempty"`
	DeadlineTS              float64  `json:"deadline_ts,omitempty"`
	QueueSeconds            float64  `json:"queue_seconds,omitempty"`
	QueueWaitSeconds        float64  `json:"queue_wait_seconds,omitempty"`
	DispatchSeconds         float64  `json:"dispatch_seconds,omitempty"`
	GenerateSeconds         float64  `json:"generate_seconds,omitempty"`
	ElapsedSec              *float64 `json:"elapsed_sec,omitempty"`
	ForegroundSec           float64  `json:"foreground_sec,omitempty"`
	FolderMode              string   `json:"folder_mode,omitempty"`
	DispatchMode            string   `json:"dispatch_mode,omitempty"`
	ConvID                  string   `json:"conv_id,omitempty"`
	RenameOK                *bool    `json:"rename_ok,omitempty"`
	RenameError             string   `json:"rename_error,omitempty"`
	PrevApp                 string   `json:"prev_app,omitempty"`
	BackupSkipped           bool     `json:"backup_skipped,omitempty"`
	BackupSkippedCount      int      `json:"backup_skipped_count,omitempty"`
	BackupProbes            int      `json:"backup_probes,omitempty"`
	ActiveSkipCount         int      `json:"active_skip_count,omitempty"`
	CodebaseMapUsed         bool     `json:"codebase_map_used,omitempty"`
	BatchPrecheckUsed       bool     `json:"batch_precheck_used,omitempty"`
	DesktopRestored         bool     `json:"desktop_restored,omitempty"`
	GeminiPrevState         string   `json:"gemini_prev_state,omitempty"`
	RestoreSteps            []string `json:"restore_steps,omitempty"`
	RestoreSec              *float64 `json:"restore_sec,omitempty"`
	StopVerified            *bool    `json:"stop_verified,omitempty"`
	Error                   string   `json:"error,omitempty"`
	ExitCode                *int     `json:"exit_code,omitempty"`
	ManagedByHub            bool     `json:"managed_by_hub,omitempty"`
	SteerFile               string   `json:"steer_file,omitempty"`
	// Enriched runtime fields (not required on disk)
	StateFile string `json:"-"`
}

// HelperMetric records one conv-status or dispatch helper execution latency.
type HelperMetric struct {
	TS          float64 `json:"ts"`
	Subcmd      string  `json:"subcmd"`
	DurationSec float64 `json:"duration_sec"`
	OK          bool    `json:"ok"`
	Timeout     bool    `json:"timeout"`
	Code        int     `json:"code"`
}

// AppHealthState persists auto-restart history in app_health.json.
type AppHealthState struct {
	LastRestartTS     float64 `json:"last_restart_ts,omitempty"`
	LastRestartAt     string  `json:"last_restart_at,omitempty"`
	LastRestartReason string  `json:"last_restart_reason,omitempty"`
	LastRestartOK     bool    `json:"last_restart_ok,omitempty"`
	RestartCount      int     `json:"restart_count,omitempty"`
}

// FailureStreakLedger persists consecutive failure tracking in gemini-app-health.json.
type FailureStreakLedger struct {
	Recent [][]string `json:"recent"`
	Paused bool       `json:"paused"`
}

// PauseReceipt represents the circuit-breaker marker file gemini-app-paused.
type PauseReceipt struct {
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// PlatformInfo describes host capability for running Gemini.app native automation.
type PlatformInfo struct {
	GOOS           string  `json:"goos"`
	GOARCH         string  `json:"goarch"`
	MacOSVersion   string  `json:"macosVersion,omitempty"`
	Supported      bool    `json:"supported"`
	UnsupportedMsg string  `json:"unsupportedMsg,omitempty"`
	AppPath        string  `json:"appPath"`
	AppInstalled   bool    `json:"appInstalled"`
	AppRunning     bool    `json:"appRunning"`
	AppUptimeSec   float64 `json:"appUptimeSec,omitempty"`
	SwiftcPath     string  `json:"swiftcPath,omitempty"`
	HelperPath     string  `json:"helperPath,omitempty"`
	HelperBuilt    bool    `json:"helperBuilt"`
}

// PoolSlotView is an enriched UI/API view of one pool conversation slot.
type PoolSlotView struct {
	ConvID        string  `json:"convId"`
	MountDir      string  `json:"mountDir"`
	Status        string  `json:"status"` // idle | busy | reserved | unhealthy
	RawStatus     string  `json:"rawStatus"`
	BusyPID       int     `json:"busyPid,omitempty"`
	TaskID        string  `json:"taskId,omitempty"`
	Turns         int     `json:"turns"`
	LastUsedTS    float64 `json:"lastUsedTs,omitempty"`
	LastOutcome   string  `json:"lastOutcome,omitempty"`
	ReservedUntil float64 `json:"reservedUntil,omitempty"`
	ReservedLeftS int64   `json:"reservedLeftSec,omitempty"`
	ConvTitle     string  `json:"convTitle,omitempty"`
	AppTag        string  `json:"appTag,omitempty"`
}

// PoolSummary aggregates slot counts across the conversation pool.
type PoolSummary struct {
	Total     int            `json:"total"`
	Idle      int            `json:"idle"`
	Busy      int            `json:"busy"`
	Reserved  int            `json:"reserved"`
	Unhealthy int            `json:"unhealthy"`
	Slots     []PoolSlotView `json:"slots"`
}

// HealthSummary exposes latency, slowness, restart, and circuit-breaker telemetry.
type HealthSummary struct {
	Slow                bool          `json:"slow"`
	SlowReason          string        `json:"slowReason,omitempty"`
	ConvStatusMedianSec float64       `json:"convStatusMedianSec"`
	SampleCount         int           `json:"sampleCount"`
	RestartCount        int           `json:"restartCount"`
	LastRestartAt       string        `json:"lastRestartAt,omitempty"`
	LastRestartReason   string        `json:"lastRestartReason,omitempty"`
	Paused              bool          `json:"paused"`
	Pause               *PauseReceipt `json:"pause,omitempty"`
}

// Snapshot is the complete read-model served by Hub API, CLI, and Dashboard.
type Snapshot struct {
	Enabled            bool            `json:"enabled"`
	OffloadMode        string          `json:"offloadMode"`
	SlotOverflowPolicy string          `json:"slotOverflowPolicy"`
	MaxRunning         int             `json:"maxRunning"`
	SlotsRunning       int             `json:"slotsRunning"`
	SlotsAvailable     int             `json:"slotsAvailable"`
	StateDir           string          `json:"stateDir"`
	CheckedAt          int64           `json:"checkedAt"`
	Platform           PlatformInfo    `json:"platform"`
	Trusted            *bool           `json:"trusted,omitempty"`
	ActiveUserAlias    string          `json:"activeUserAlias,omitempty"`
	ConnectedFolders   []string        `json:"connectedFolders,omitempty"`
	RecommendedRoots   map[string]bool `json:"recommendedRoots,omitempty"`
	Pool               PoolSummary     `json:"pool"`
	RunningTasks       []TaskState     `json:"runningTasks"`
	QueuedTasks        []TaskState     `json:"queuedTasks"`
	RecentTasks        []TaskState     `json:"recentTasks"`
	Health             HealthSummary   `json:"health"`
	LastCheckError     string          `json:"lastCheckError,omitempty"`
}

// PoolFreeReport matches `pool-free --json`.
type PoolFreeReport struct {
	OK            bool     `json:"ok"`
	FreeCount     int      `json:"free_count"`
	BusyCount     int      `json:"busy_count"`
	TotalForMount int      `json:"total_for_mount"`
	FolderMode    string   `json:"folder_mode"`
	MountDir      string   `json:"mount_dir"`
	TargetDir     string   `json:"target_dir"`
	FreeConvIDs   []string `json:"free_conv_ids"`
}

// RunOptions configures one task dispatch or followup run.
type RunOptions struct {
	Dir             string
	BriefPath       string
	BriefText       string // alternative to BriefPath; written directly into .gemini-task/<id>/brief.md
	ConvID          string // non-empty for followup in an existing conversation
	ConvTitle       string
	AppTag          string
	Line            string
	SteerFile       string
	QualityGate     bool
	TimeoutMin      float64
	PollSec         float64
	AllowFolderMenu bool
	AllowOpenPanel  bool
	ManagedByHub    bool
	BatchID         string
	Backend         string
	Profile         string
	RequestedTier   string
	Mode            string
	Tool            string
	Notebook        string
	Gem             string
	Model           string
	Attachments     []string
	NewConv         bool
	ChatOut         string
	OnFull          string // "" | "fallback" | "queue"
	ForceOffload    bool
}

// RunResult summarizes the outcome of Engine.Run.
type RunResult struct {
	ExitCode       int     `json:"exit_code"`
	TaskID         string  `json:"task_id,omitempty"`
	ConvID         string  `json:"conv_id,omitempty"`
	ResultPath     string  `json:"result_path,omitempty"`
	ResultText     string  `json:"result_text,omitempty"`
	Status         string  `json:"status,omitempty"`
	AppState       string  `json:"app_state,omitempty"`
	MountDir       string  `json:"mount_dir,omitempty"`
	ElapsedSec     float64 `json:"elapsed_sec,omitempty"`
	Error          string  `json:"error,omitempty"`
	StateFile      string  `json:"state_file,omitempty"`
	FallbackAction string  `json:"fallback_action,omitempty"` // native | native_swarm
	FallbackReason string  `json:"fallback_reason,omitempty"` // offload_disabled | app_not_running | slots_full
	SlotsRunning   int     `json:"slots_running,omitempty"`
	SlotsMax       int     `json:"slots_max,omitempty"`
	SlotsAvailable int     `json:"slots_available,omitempty"`
}

// EventKind categorizes lifecycle events emitted by Engine during execution.
type EventKind string

const (
	EventTaskQueued         EventKind = "task_queued"
	EventTaskStarted        EventKind = "task_started"
	EventTaskNeedsAttention EventKind = "task_needs_attention"
	EventTaskDone           EventKind = "task_done"
	EventTaskFailed         EventKind = "task_failed"
	EventTaskTimeout        EventKind = "task_timeout"
	EventTaskCancelled      EventKind = "task_cancelled"
	EventAppRestarted       EventKind = "app_restarted"
	EventLockBusy           EventKind = "lock_busy"
	EventPoolUpdated        EventKind = "pool_updated"
	EventCircuitPaused      EventKind = "circuit_paused"
)

// Event carries structured lifecycle signals to Hub SSE and notification dispatchers.
type Event struct {
	Kind       EventKind `json:"kind"`
	Timestamp  time.Time `json:"timestamp"`
	TaskID     string    `json:"taskId,omitempty"`
	ConvID     string    `json:"convId,omitempty"`
	Dir        string    `json:"dir,omitempty"`
	ResultPath string    `json:"resultPath,omitempty"`
	Title      string    `json:"title,omitempty"`
	Message    string    `json:"message,omitempty"`
	ElapsedSec float64   `json:"elapsedSec,omitempty"`
	ExitCode   int       `json:"exitCode,omitempty"`
}

// EngineConfig configures Engine paths, timeouts, and observability hooks.
type EngineConfig struct {
	StateDir             string
	HelperBin            string
	ParentRoots          []string
	MaxIdlePerMount      int
	ReserveSec           float64
	AutoRestart          *bool
	DisableAutoRestart   bool
	HelperTimeoutSec     float64
	ConvStatusTimeoutSec float64
	DispatchTimeoutSec   float64
	OffloadMode          string
	SlotOverflowPolicy   string
	MaxRunning           int
	AppRunningCheck      func() bool
	LogFunc              func(format string, args ...any)
	OnEvent              func(Event)
}

// LockHoldEntry is appended to lock_hold.jsonl for lock latency diagnostics.
type LockHoldEntry struct {
	TS       float64 `json:"ts"`
	PID      int     `json:"pid"`
	Action   string  `json:"action"`
	Priority int     `json:"priority"`
	WaitSec  float64 `json:"wait_sec"`
	HoldSec  float64 `json:"hold_sec"`
}
