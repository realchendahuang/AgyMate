package hooks

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/notify"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

// LiveSession represents the real-time execution state of a conversation.
type LiveSession struct {
	ConversationID    string `json:"conversationId"`
	InstanceID        string `json:"instanceId"`
	Title             string `json:"title,omitempty"`
	Workspace         string `json:"workspace,omitempty"`
	Model             string `json:"model,omitempty"`
	State             string `json:"state"` // running | waiting_approval | idle | error
	LastEvent         string `json:"lastEvent,omitempty"`
	LastTool          string `json:"lastTool,omitempty"`
	TerminationReason string `json:"terminationReason,omitempty"`
	Error             string `json:"error,omitempty"`
	StartedAt         int64  `json:"startedAt"`
	UpdatedAt         int64  `json:"updatedAt"`
	DurationSec       int64  `json:"durationSec"`
	stuckAlertedAt    int64
	lastStepCount     int
}

// Tracker maintains live session states from Hooks + RPC + SQLite step inspection
// and dispatches Telegram/Webhook alerts asynchronously.
type Tracker struct {
	mu            sync.Mutex
	sessions      map[string]*LiveSession // key: conversationId
	notifier      *notify.Client
	getCfg        func() config.Config
	alertDispatch func(cfg config.Config, title, messageHTML string)
}

// NewTracker constructs a session state tracker.
func NewTracker(getCfg func() config.Config) *Tracker {
	return &Tracker{
		sessions: make(map[string]*LiveSession),
		notifier: notify.NewClient(),
		getCfg:   getCfg,
	}
}

// SetAlertDispatcher installs a custom asynchronous alert dispatcher (e.g. Hub's bounded alertSem queue).
func (t *Tracker) SetAlertDispatcher(fn func(cfg config.Config, title, messageHTML string)) {
	t.mu.Lock()
	t.alertDispatch = fn
	t.mu.Unlock()
}

func (t *Tracker) dispatchAlert(cfg config.Config, title, msg string) {
	if msg == "" {
		return
	}
	t.mu.Lock()
	fn := t.alertDispatch
	t.mu.Unlock()
	if fn != nil {
		fn(cfg, title, msg)
		return
	}
	go func(c config.Config, ttl, m string) {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_ = t.notifier.Dispatch(ctx, c, ttl, m)
	}(cfg, title, msg)
}

func (t *Tracker) config() config.Config {
	if t.getCfg != nil {
		return t.getCfg()
	}
	return config.DefaultConfig()
}

// Ingest handles one incoming lifecycle hook payload and triggers notifications if needed.
func (t *Tracker) Ingest(ev EventPayload) LiveSession {
	now := time.Now().Unix()
	// Snapshot config before acquiring t.mu to avoid lock-order inversion with caller mutexes.
	cfg := t.config()
	if ev.InstanceID == "" {
		ev.InstanceID = InferInstanceIDForDir(cfg.Paths.ProfilesDir, ev)
	}
	cid := ev.ConversationID
	if cid == "" {
		cid = "unknown-" + ev.InstanceID
	}

	var ws string
	if len(ev.WorkspacePaths) > 0 {
		ws = filepath.Base(ev.WorkspacePaths[0])
		if ws == "" || ws == "." || ws == "/" {
			ws = ev.WorkspacePaths[0]
		}
	}

	t.mu.Lock()
	sess := t.sessions[cid]
	if sess == nil {
		sess = &LiveSession{
			ConversationID: cid,
			InstanceID:     ev.InstanceID,
			StartedAt:      now,
		}
		t.sessions[cid] = sess
	}
	if ev.InstanceID != "" {
		sess.InstanceID = ev.InstanceID
	}
	if ws != "" {
		sess.Workspace = ws
	}
	if ev.ModelName != "" {
		sess.Model = ev.ModelName
	}
	if ev.LastUserInput != "" && sess.Title == "" {
		title := strings.TrimSpace(ev.LastUserInput)
		if len([]rune(title)) > 64 {
			title = string([]rune(title)[:64]) + "..."
		}
		sess.Title = title
	}
	sess.LastEvent = ev.HookEventName
	sess.UpdatedAt = now
	if ev.ToolCall != nil && ev.ToolCall.Name != "" {
		sess.LastTool = ev.ToolCall.Name
	}

	var sendMsg string
	switch ev.HookEventName {
	case "SessionStart", "PreInvocation":
		if sess.State != "running" {
			sess.StartedAt = now
		}
		sess.State = "running"
		sess.Error = ""
		sess.TerminationReason = ""
		sess.stuckAlertedAt = 0
	case "PostToolUse":
		sess.State = "running"
		sess.stuckAlertedAt = 0
	case "Stop":
		sess.TerminationReason = ev.TerminationReason
		sess.Error = ev.Error
		dur := now - sess.StartedAt
		if dur < 0 {
			dur = 0
		}
		sess.DurationSec = dur
		isErr := ev.Error != "" || (ev.TerminationReason != "" &&
			ev.TerminationReason != "NO_TOOL_CALL" &&
			ev.TerminationReason != "STOP_REASON_END_TURN" &&
			ev.TerminationReason != "USER_CANCELED")
		if isErr {
			sess.State = "error"
		} else {
			sess.State = "idle"
		}

		if cfg.HasAnyNotificationChannel() {
			if isErr && cfg.Telegram.NotifyOnError {
				sendMsg = notify.FormatSessionStop(sess.InstanceID, sess.Title, sess.Workspace, sess.Model, sess.TerminationReason, sess.Error, dur, true)
			} else if !isErr && cfg.Telegram.NotifyOnStop && ev.TerminationReason != "USER_CANCELED" && dur >= int64(cfg.Telegram.NotifyMinDurationSec) {
				sendMsg = notify.FormatSessionStop(sess.InstanceID, sess.Title, sess.Workspace, sess.Model, sess.TerminationReason, "", dur, false)
			}
		}
	}

	out := *sess
	t.mu.Unlock()

	t.dispatchAlert(cfg, "AgyMate Session", sendMsg)
	return out
}

// ReconcileRPC merges live RPC trajectories and SQLite permission checks into the tracker,
// catching running sessions even if hooks didn't fire yet and detecting stuck approvals.
func (t *Tracker) ReconcileRPC(inst instances.Instance, snap rpc.InstanceSnapshot) {
	now := time.Now().Unix()
	cfg := t.config()
	stuckThresh := int64(cfg.Telegram.NotifyOnStuckSec)
	if stuckThresh <= 0 {
		stuckThresh = 45
	}

	type approvalProbe struct {
		cascadeID string
		idleFor   int64
	}
	var probes []approvalProbe
	var alerts []string

	seenActive := make(map[string]bool, len(snap.Trajectories))
	t.mu.Lock()
	for _, tr := range snap.Trajectories {
		seenActive[tr.CascadeID] = true
		if !tr.Running && tr.Status != "CASCADE_RUN_STATUS_WAITING" {
			// Update title/idle if tracked
			if sess, ok := t.sessions[tr.CascadeID]; ok {
				if tr.Title != "" {
					sess.Title = tr.Title
				}
				if sess.State == "running" || sess.State == "waiting_approval" {
					sess.State = "idle"
					sess.UpdatedAt = now
				}
			}
			continue
		}

		sess := t.sessions[tr.CascadeID]
		if sess == nil {
			sess = &LiveSession{
				ConversationID: tr.CascadeID,
				InstanceID:     inst.ID,
				StartedAt:      now,
				UpdatedAt:      now,
				State:          "running",
				lastStepCount:  tr.StepCount,
			}
			t.sessions[tr.CascadeID] = sess
		} else if tr.StepCount > 0 && tr.StepCount != sess.lastStepCount {
			sess.lastStepCount = tr.StepCount
			sess.UpdatedAt = now
			sess.stuckAlertedAt = 0
		}
		if tr.Title != "" {
			sess.Title = tr.Title
		}
		if tr.Workspace != "" {
			sess.Workspace = filepath.Base(strings.TrimPrefix(tr.Workspace, "file://"))
		}
		if snap.Context != nil && snap.Context.CascadeID == tr.CascadeID && snap.Context.Model != "" {
			sess.Model = snap.Context.Model
		}
		if dur := now - sess.StartedAt; dur >= 0 {
			sess.DurationSec = dur
		} else {
			sess.DurationSec = 0
		}

		idleFor := now - sess.UpdatedAt
		if tr.Status == "CASCADE_RUN_STATUS_WAITING" {
			sess.State = "waiting_approval"
			if cfg.HasAnyNotificationChannel() && sess.stuckAlertedAt == 0 {
				sess.stuckAlertedAt = now
				alerts = append(alerts, notify.FormatWaitingAlert(inst.ID, sess.Title, sess.Workspace, idleFor))
			}
		} else if idleFor >= stuckThresh {
			probes = append(probes, approvalProbe{cascadeID: tr.CascadeID, idleFor: idleFor})
		} else {
			sess.State = "running"
		}
	}

	// Demote orphaned running/waiting sessions that vanished from the RPC Top-20 window
	// and went silent for >10 minutes, then expire idle/error sessions after 2 hours.
	for cid, sess := range t.sessions {
		if (sess.State == "running" || sess.State == "waiting_approval") &&
			sess.InstanceID == inst.ID &&
			!seenActive[cid] &&
			now-sess.UpdatedAt > 600 {
			sess.State = "idle"
			sess.UpdatedAt = now
		}
		if sess.State != "running" && sess.State != "waiting_approval" && now-sess.UpdatedAt > 7200 {
			delete(t.sessions, cid)
		}
	}
	t.mu.Unlock()

	if len(probes) > 0 {
		waitingSet := make(map[string]int64, len(probes))
		for _, p := range probes {
			if telemetry.CheckStepWaitingApproval(inst.GeminiDirs, p.cascadeID) {
				waitingSet[p.cascadeID] = p.idleFor
			}
		}
		t.mu.Lock()
		for _, p := range probes {
			sess, ok := t.sessions[p.cascadeID]
			if !ok {
				continue
			}
			if idleFor, waiting := waitingSet[p.cascadeID]; waiting {
				sess.State = "waiting_approval"
				if cfg.HasAnyNotificationChannel() && sess.stuckAlertedAt == 0 {
					sess.stuckAlertedAt = now
					alerts = append(alerts, notify.FormatWaitingAlert(inst.ID, sess.Title, sess.Workspace, idleFor))
				}
			} else if sess.State != "idle" && sess.State != "error" {
				sess.State = "running"
			}
		}
		t.mu.Unlock()
	}

	for _, msg := range alerts {
		t.dispatchAlert(cfg, "AgyMate Approval", msg)
	}
}

// Snapshot returns current tracked sessions ordered by active state and recency.
func (t *Tracker) Snapshot() []LiveSession {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().Unix()
	out := make([]LiveSession, 0, len(t.sessions))
	for _, s := range t.sessions {
		cp := *s
		if cp.State == "running" || cp.State == "waiting_approval" {
			if dur := now - cp.StartedAt; dur >= 0 {
				cp.DurationSec = dur
			} else {
				cp.DurationSec = 0
			}
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		ri := stateRank(out[i].State)
		rj := stateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

func stateRank(s string) int {
	switch s {
	case "waiting_approval":
		return 0
	case "running":
		return 1
	case "error":
		return 2
	default:
		return 3
	}
}
