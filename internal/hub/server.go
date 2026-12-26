// Package hub implements AgyMate's loopback HTTP API server, SSE event broadcaster,
// background RPC/SQLite polling loop, and 3-second CDP injection watcher.
package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/colab"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/notify"
	"github.com/realchendahuang/AgyMate/internal/perks"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
	"github.com/realchendahuang/AgyMate/internal/updater"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"
)

// InstanceView combines discovered instance metadata with live RPC telemetry and today's cost.
type InstanceView struct {
	instances.Instance
	Snapshot          *rpc.InstanceSnapshot `json:"snapshot,omitempty"`
	TodayCalls        int                   `json:"todayCalls"`
	TodayTokens       int64                 `json:"todayTokens"`
	TodayUSD          float64               `json:"todayUsd"`
	TodayCacheHitRate float64               `json:"todayCacheHitRate"`
	LiveState         string                `json:"liveState"` // waiting_approval | running | idle | offline
	ActiveSessions    int                   `json:"activeSessions"`
	CDPTargets        []cdp.TargetStatus    `json:"cdpTargets,omitempty"`
}

// AccountView aggregates client slots, live or cached quota, context, and today's cost per Google account.
type AccountView struct {
	Key               string             `json:"key"` // "acct:<lower-email>" or slot ID when unbound
	Email             string             `json:"email,omitempty"`
	DisplayName       string             `json:"displayName"`
	UserName          string             `json:"userName,omitempty"`
	PlanName          string             `json:"planName,omitempty"`
	TierID            string             `json:"tierId,omitempty"`
	LiveState         string             `json:"liveState"` // waiting_approval | running | idle | offline
	OnlineCount       int                `json:"onlineCount"`
	TotalSlots        int                `json:"totalSlots"`
	ActiveSessions    int                `json:"activeSessions"`
	CachedQuota       bool               `json:"cachedQuota,omitempty"`
	QuotaUpdatedAt    int64              `json:"quotaUpdatedAt,omitempty"`
	Buckets           []rpc.QuotaBucket  `json:"buckets,omitempty"`
	Context           *rpc.ContextWindow `json:"context,omitempty"`
	TodayCalls        int                `json:"todayCalls"`
	TodayTokens       int64              `json:"todayTokens"`
	TodayUSD          float64            `json:"todayUsd"`
	TodayCacheHitRate float64            `json:"todayCacheHitRate"`
	Instances         []InstanceView     `json:"instances"`
}

// VersionUpdateView summarizes a detected official client auto-update and the outcome of
// the automatic sandbox convergence pass.
type VersionUpdateView struct {
	From             string   `json:"from,omitempty"`
	To               string   `json:"to,omitempty"`
	DetectedAt       int64    `json:"detectedAt,omitempty"`
	AutoSynced       int      `json:"autoSynced"`
	AutoSyncFailed   int      `json:"autoSyncFailed"`
	AutoSyncPending  bool     `json:"autoSyncPending,omitempty"`
	ResumeCandidates []string `json:"resumeCandidates,omitempty"`
}

// OverviewPayload is served by GET /api/overview for both the dashboard and menu bar.
type OverviewPayload struct {
	Version         string                     `json:"version"`
	Language        string                     `json:"language,omitempty"`
	UpdatedAt       int64                      `json:"updatedAt"`
	PollMs          float64                    `json:"pollMs"`
	Pricing         config.PricingConfig       `json:"pricing"`
	DoctorCounts    map[string]int             `json:"doctorCounts"`
	Accounts        []AccountView              `json:"accounts"`
	Instances       []InstanceView             `json:"instances"`
	TodaySummary    telemetry.TelemetrySummary `json:"todaySummary"`
	BurnRate15m     telemetry.BurnRate         `json:"burnRate15m"`
	MonthROI        telemetry.MonthlyROI       `json:"monthRoi"`
	LiveSessions    []hooks.LiveSession        `json:"liveSessions"`
	CDPTargets      []cdp.TargetStatus         `json:"cdpTargets"`
	Colab           colab.Snapshot             `json:"colab"`
	ColabAccounts   []colab.Snapshot           `json:"colabAccounts,omitempty"`
	Dock            *dock.Snapshot             `json:"dock,omitempty"`
	GeminiDockFleet *dock.FleetSnapshot        `json:"geminiDockFleet,omitempty"`

	// AppVersion is the installed official Antigravity bundle version.
	AppVersion string `json:"appVersion,omitempty"`
	// PendingRestart lists running isolated windows still executing the pre-update binary.
	PendingRestart []string `json:"pendingRestart,omitempty"`
	// VersionUpdate is present when an auto-update was detected and not yet acknowledged.
	VersionUpdate *VersionUpdateView `json:"versionUpdate,omitempty"`
	// WorkspaceBindings exposes configured workspace path -> instance ID bindings.
	WorkspaceBindings map[string]string `json:"workspaceBindings,omitempty"`
}

// OverviewResponse is an alias for OverviewPayload for cross-package API callers.
type OverviewResponse = OverviewPayload

// ContextEntry pairs one running instance ID with its active ContextWindow.
type ContextEntry struct {
	InstanceID string             `json:"instanceId"`
	Account    string             `json:"account,omitempty"`
	Label      string             `json:"label"`
	Context    *rpc.ContextWindow `json:"context"`
}

// Server orchestrates AgyMate's local HTTP server and background telemetry loops.
type Server struct {
	cfgMu             sync.RWMutex
	cfgSaveMu         sync.Mutex
	cfg               config.Config
	state             *config.PersistentState
	rpcClient         *rpc.Client
	store             *telemetry.Store
	tracker           *hooks.Tracker
	cdpWatcher        *cdp.Watcher
	colabCollector    *colab.Collector
	colabWB           *colab.Workbench
	dockMgr           *dock.Manager
	fleetCollector    *dock.FleetCollector
	cliBridge         *dock.CLIBridge
	geminiSkillsDir   string
	agentsSkillsDir   string
	updaterMu         sync.Mutex
	updaterJob        updateJob
	updaterBaseOpts   updater.Options
	updaterDiagnoseFn func(context.Context, updater.Options) updater.Status
	updaterFixPermsFn func(context.Context, updater.Options, bool) (updater.ActionResult, error)
	updaterApplyFn    func(context.Context, updater.ApplyOptions) (updater.ActionResult, error)
	perksMgr          *perks.Manager
	notifier          *notify.Client
	frontendFS        fs.FS
	authToken         string
	startedAt         int64

	bgWG         sync.WaitGroup
	pollMu       sync.Mutex
	cdpSyncMu    sync.Mutex
	mu           sync.RWMutex
	runCtx       context.Context
	bootDone     chan struct{}
	instList     []instances.Instance
	snapshots    map[string]rpc.InstanceSnapshot
	todayRep     telemetry.TelemetryReport
	instToday    map[string]telemetry.InstAggregate
	doctorRep    doctor.Report
	lastPollAt   int64
	lastPollMs   float64
	lastStateSav int64
	lastDocCheck int64

	versionSyncMu       sync.Mutex
	versionSyncInFlight bool
	lastVersionSync     *instances.SyncReport
	lastVersionSyncAt   int64

	alertSem chan struct{}

	sseMu sync.Mutex
	subs  map[chan string]struct{}
}

// NewServer constructs an AgyMate hub server.
func NewServer(cfg config.Config, frontendFS fs.FS) *Server {
	rpcCli := rpc.NewClient()
	authTok, err := config.LoadOrCreateHubToken()
	if err != nil || strings.TrimSpace(authTok) == "" {
		// Never fail open or degrade to a predictable timestamp token.
		buf := make([]byte, 32)
		if _, rerr := rand.Read(buf); rerr != nil {
			panic("hub: failed to generate ephemeral auth token: " + rerr.Error())
		}
		authTok = hex.EncodeToString(buf)
	}
	s := &Server{
		updaterBaseOpts: updater.Options{AppPath: config.ExpandPath(cfg.Paths.MainAppPath)},
		cfg:             cfg,
		state:           config.LoadState(""),
		rpcClient:       rpcCli,
		store:           telemetry.NewStore(rpcCli.ModelLabel),
		cdpWatcher:      cdp.NewWatcher(),
		colabCollector:  colab.NewCollector(),
		perksMgr:        perks.NewManager(),
		notifier:        notify.NewClient(),
		frontendFS:      frontendFS,
		authToken:       authTok,
		startedAt:       time.Now().Unix(),
		runCtx:          context.Background(),
		snapshots:       make(map[string]rpc.InstanceSnapshot),
		instToday:       make(map[string]telemetry.InstAggregate),
		alertSem:        make(chan struct{}, 8),
		subs:            make(map[chan string]struct{}),
	}
	s.tracker = hooks.NewTracker(s.Config)
	s.tracker.SetAlertDispatcher(s.sendAlertAsync)
	s.colabCollector.SetHiddenChecker(s.state.IsColabHidden)
	s.colabWB = colab.NewWorkbench(s.colabCollector, "", s.handleColabWorkbenchEvent)
	dockCfg := dockEngineConfigFromApp(cfg, s.handleDockEvent)
	s.dockMgr = dock.NewManager(dockCfg)
	s.dockMgr.Configure(cfg.Dock.Enabled, dockCfg)
	s.fleetCollector = dock.NewFleetCollector("")
	s.cliBridge = dock.NewCLIBridge("")
	return s
}

// AuthToken returns the local CSRF/auth token required by mutating API endpoints.
func (s *Server) AuthToken() string {
	return s.authToken
}

// Config returns a copy of the active runtime configuration.
func (s *Server) Config() config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

// SetConfig updates runtime config in memory.
func (s *Server) SetConfig(cfg config.Config) {
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
}

// Start runs the initial poll and background telemetry + CDP loops until ctx is canceled.
func (s *Server) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	bootCh := make(chan struct{})
	s.mu.Lock()
	s.runCtx = ctx
	s.bootDone = bootCh
	s.mu.Unlock()

	s.spawnBG(func() {
		s.PollOnce(ctx)
		close(bootCh)
		if s.Config().CDP.Enabled {
			s.SyncCDPOnce(ctx, false)
		}
		if s.dockMgr != nil {
			s.spawnBG(func() {
				plat := dock.ProbePlatform("")
				if plat.Supported && plat.AppInstalled && plat.HelperBuilt {
					pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					s.dockMgr.Snapshot(pctx, true)
					cancel()
					s.broadcast("dock")
				}
			})
		}

		for {
			sec := s.Config().PollIntervalSec
			if sec < 5 {
				sec = 5
			}
			if sec > 120 {
				sec = 120
			}
			timer := time.NewTimer(time.Duration(sec) * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				if s.colabWB != nil {
					s.colabWB.Tunnels().CloseAll()
				}
				_ = s.state.SaveIfDirty()
				return
			case <-timer.C:
				s.PollOnce(ctx)
			}
		}
	})

	s.spawnBG(func() {
		select {
		case <-bootCh:
		case <-ctx.Done():
			return
		}
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.Config().CDP.Enabled {
					s.SyncCDPOnce(ctx, false)
				}
			}
		}
	})
}

// Wait blocks until all tracked background goroutines spawned by Start or Hub handlers exit.
func (s *Server) Wait() {
	s.bgWG.Wait()
}

func (s *Server) spawnBG(fn func()) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		fn()
	}()
}

func (s *Server) schedulePollAsync(forceColab bool) {
	parent := s.backgroundCtx()
	if parent.Err() != nil {
		return
	}
	s.spawnBG(func() {
		pctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		s.PollOnceWithForce(pctx, forceColab)
	})
}

func (s *Server) waitBootPoll(ctx context.Context) {
	s.mu.RLock()
	ch := s.bootDone
	s.mu.RUnlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// PollOnce refreshes instance discovery, Connect-RPC snapshots, hook reconciliation,
// Colab telemetry, low-quota Telegram alerts, and today's SQLite cost summary.
func (s *Server) PollOnce(ctx context.Context) {
	s.PollOnceWithForce(ctx, false)
}

// PollOnceWithForce refreshes telemetry and optionally bypasses Colab's PollIntervalSec cache.
func (s *Server) PollOnceWithForce(ctx context.Context, forceColab bool) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()

	t0 := time.Now()
	cfg := s.Config()
	instList := instances.DiscoverAll(cfg)

	type rpcRes struct {
		id   string
		snap rpc.InstanceSnapshot
	}
	var wg sync.WaitGroup
	resCh := make(chan rpcRes, len(instList))

	for _, inst := range instList {
		if inst.Hub == nil {
			continue
		}
		wg.Add(1)
		go func(in instances.Instance) {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			expectedSandbox := ""
			if in.Kind == instances.KindProfile {
				expectedSandbox = in.SandboxAccount
			}
			snap := s.rpcClient.FetchInstanceForSandbox(rctx, in.ID, in.Hub, s.state, expectedSandbox)
			resCh <- rpcRes{id: in.ID, snap: snap}
		}(inst)
	}

	wg.Add(1)
	go func(ccfg config.ColabConfig) {
		defer wg.Done()
		csnap := s.colabCollector.Probe(ctx, ccfg, forceColab)
		if s.colabWB != nil {
			s.colabWB.EvaluateCostGuards(ctx, csnap)
		}
	}(cfg.Colab)

	wg.Wait()
	close(resCh)

	snaps := make(map[string]rpc.InstanceSnapshot, len(instList))
	for r := range resCh {
		snaps[r.id] = r.snap
	}

	now := time.Now()
	for i := range instList {
		inst := &instList[i]
		snap, hasSnap := snaps[inst.ID]
		s.reconcileInstanceSnapshot(cfg, inst, snap, hasSnap, now)
	}

	if cfg.HasAnyNotificationChannel() {
		for _, al := range s.colabCollector.EvaluateAccountAlerts(cfg.Colab, now) {
			colabSnap := al.Snapshot
			if al.BurnMsgNeeded {
				hwParts := make([]string, 0, len(colabSnap.Sessions))
				for _, sess := range colabSnap.Sessions {
					tag := sess.Name
					if sess.Orphan {
						tag = "孤儿[?]"
					}
					hwParts = append(hwParts, fmt.Sprintf("%s:%s", tag, sess.Accelerator))
				}
				msg := notify.FormatColabBurnAlert(
					colabSnap.Account,
					colabSnap.AssignmentsCount,
					colabSnap.OrphanCount,
					colabSnap.ActiveMinutes,
					colabSnap.ConsumptionRateHourly,
					colabSnap.CurrentBalance,
					strings.Join(hwParts, ", "),
				)
				s.sendAlertAsync(cfg, "AgyMate Colab Burn Alert", msg)
			}
			if al.LowMsgNeeded && cfg.Telegram.NotifyLowQuota {
				msg := notify.FormatColabLowBalanceAlert(colabSnap.Account, colabSnap.CurrentBalance, colabSnap.ConsumptionRateHourly)
				s.sendAlertAsync(cfg, "AgyMate Colab Low Balance", msg)
			}
		}
	}

	todayRep := s.store.QueryTelemetry(instList, "today", cfg.Pricing.Mode, "all", effectiveMonthlySubUSDWithState(cfg, snaps, s.state, now))
	instToday := make(map[string]telemetry.InstAggregate, len(todayRep.ByInstance))
	for _, a := range todayRep.ByInstance {
		instToday[a.InstanceID] = a
	}

	s.mu.Lock()
	shouldCompact := s.lastStateSav == 0
	s.mu.Unlock()
	if shouldCompact {
		s.state.CompactQuotaHistory(now)
	}

	s.mu.Lock()
	s.instList = instList
	s.snapshots = snaps
	s.todayRep = todayRep
	s.instToday = instToday
	s.lastPollAt = now.Unix()
	s.lastPollMs = float64(time.Since(t0).Microseconds()) / 1000.0
	shouldSave := s.state.IsDirty() && (s.lastStateSav == 0 || now.Unix()-s.lastStateSav >= 60)
	if shouldSave {
		s.lastStateSav = now.Unix()
	}
	s.mu.Unlock()

	// Detect official client auto-updates and converge stopped sandboxes automatically.
	// This runs after instList is published so the UI sees the new version immediately.
	s.noteHostAppVersion(cfg, instList, now)

	if shouldSave {
		_ = s.state.SaveIfDirty()
	}
	s.broadcast("overview")
}

// noteHostAppVersion records the installed Antigravity version, the current running profile
// set, and — when the version changed since the last poll — kicks off a background pass that
// heals every stopped sandbox (cache purge, symlink repair, version stamp, updater suppression).
// Running windows are never touched: they are still executing the pre-update binary and need an
// explicit graceful restart.
func (s *Server) noteHostAppVersion(cfg config.Config, instList []instances.Instance, now time.Time) {
	installed := ""
	runningProfiles := make([]string, 0, len(instList))
	for _, inst := range instList {
		if inst.Kind == instances.KindMain {
			installed = inst.AppVersion
		}
		if inst.Kind == instances.KindProfile && inst.Running {
			runningProfiles = append(runningProfiles, inst.ID)
		}
	}
	if installed == "" {
		return
	}
	prevVer := s.state.LastHostAppVersion()
	changed, previous := s.state.NoteHostAppVersion(installed, runningProfiles, now)
	if changed {
		// Persist the pre-update resume snapshot before the asynchronous heal pass starts.
		_ = s.state.SaveIfDirty()
		s.spawnBG(func() {
			s.syncSandboxesAfterUpdate(cfg, previous, installed)
		})
		return
	}
	// Persist the initial version baseline immediately; routine running-set updates follow the 60s throttle.
	if prevVer == "" && s.state.IsDirty() {
		_ = s.state.SaveIfDirty()
	}
}

// syncSandboxesAfterUpdate heals every stopped sandbox after a detected client update.
// It waits briefly so ShipIt can finish swapping the bundle, then records the result for the
// dashboard banner. Failures are reported per profile and never abort the whole pass.
func (s *Server) syncSandboxesAfterUpdate(cfg config.Config, from, to string) {
	s.versionSyncMu.Lock()
	if s.versionSyncInFlight {
		s.versionSyncMu.Unlock()
		return
	}
	s.versionSyncInFlight = true
	s.versionSyncMu.Unlock()
	defer func() {
		s.versionSyncMu.Lock()
		s.versionSyncInFlight = false
		s.versionSyncMu.Unlock()
	}()

	bg := s.backgroundCtx()
	select {
	case <-bg.Done():
		return
	case <-time.After(5 * time.Second):
	}

	rep := instances.SyncProfiles(cfg, instances.SyncOptions{})
	s.mu.Lock()
	s.lastVersionSync = &rep
	s.lastVersionSyncAt = time.Now().Unix()
	s.mu.Unlock()
	if len(rep.Results) > 0 {
		fmt.Printf("[version-sync] Antigravity %s -> %s: 已同步 %d 个实例，失败 %d 个\n",
			from, to, rep.Synced, len(rep.Errors))
	}
	s.broadcast("overview")
}

func (s *Server) reconcileInstanceSnapshot(cfg config.Config, inst *instances.Instance, snap rpc.InstanceSnapshot, hasSnap bool, now time.Time) {
	liveEmail := ""
	if hasSnap {
		liveEmail = strings.TrimSpace(snap.Email)
	}
	switch {
	case inst.Kind == instances.KindProfile && inst.SandboxAccount != "" &&
		liveEmail != "" && !strings.EqualFold(liveEmail, inst.SandboxAccount):
		// The sandbox token is the source of truth for isolated profiles. A live RPC
		// email that disagrees means Antigravity read another account (host keychain
		// leak on >= 2.36); keep the sandbox identity and surface the mismatch instead
		// of silently rewriting the instance to the foreign account.
		inst.Account = inst.SandboxAccount
		inst.AccountMismatch = liveEmail
	case liveEmail != "":
		inst.Account = liveEmail
	case strings.TrimSpace(inst.Account) == "":
		inst.Account = s.state.LastInstanceAccount(inst.ID)
	}
	if !hasSnap {
		return
	}
	s.tracker.ReconcileRPC(*inst, snap)

	// Buckets and plan metadata reported while mismatched belong to the leaked
	// host account, not this sandbox, so never write them into the sandbox's
	// persistent account cache or trigger alerts/refill bookkeeping from them.
	if inst.AccountMismatch != "" {
		return
	}
	email := strings.TrimSpace(firstNonEmpty(inst.Account, snap.Email))
	if email != "" && (len(snap.Buckets) > 0 || snap.PlanName != "" || snap.TierID != "") {
		s.state.RecordAccountSnapshot(inst.ID, config.CachedAccountState{
			Email:     email,
			UserName:  snap.UserName,
			PlanName:  snap.PlanName,
			TierID:    snap.TierID,
			Buckets:   toCachedBuckets(snap.Buckets),
			UpdatedAt: now.Unix(),
		})
	}

	acctKey := strings.ToLower(firstNonEmpty(inst.Account, snap.Email, inst.ID))
	acctLabel := firstNonEmpty(inst.Account, snap.Email, inst.Label, inst.ID)
	effLang := config.EffectiveLanguage(cfg.Language)
	for _, b := range snap.Buckets {
		if b.Disabled {
			continue
		}
		key := acctKey + ":" + b.BucketID
		refilled := s.state.EvaluateQuotaRefill(key, b.RemainingPct, cfg.QuotaWarnPct, b.ResetUnix, now)
		if cfg.HasAnyNotificationChannel() {
			if cfg.Telegram.NotifyLowQuota && b.RemainingPct <= float64(cfg.QuotaWarnPct) {
				if s.state.ShouldNotifyLowQuota(key, b.ResetUnix, now) {
					msg := notify.FormatLowQuotaAlert(acctLabel, b.DisplayName, b.Window, b.RemainingPct, b.ResetTime)
					s.sendAlertAsync(cfg, "AgyMate Quota Alert", msg)
				}
			}
			if cfg.Telegram.NotifyQuotaRefill && refilled {
				msg := notify.FormatQuotaRefillAlert(acctLabel, b.DisplayName, b.Window, b.RemainingPct, b.ResetTime, effLang)
				s.sendAlertAsync(cfg, "AgyMate Quota Refilled", msg)
			}
		}
	}
}

// Handler returns the HTTP router with loopback enforcement on every route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/overview", s.handleOverview)
	mux.HandleFunc("GET /api/colab", s.handleColabGet)
	mux.HandleFunc("GET /api/colab/workbench", s.handleColabWorkbenchGet)
	mux.HandleFunc("GET /api/colab/hf/inspect", s.handleColabHFInspect)
	mux.HandleFunc("POST /api/colab/sessions/start", s.handleColabSessionStart)
	mux.HandleFunc("POST /api/colab/sessions/{name}/extend", s.handleColabSessionExtend)
	mux.HandleFunc("POST /api/colab/sessions/{name}/stop", s.handleColabSessionStop)
	mux.HandleFunc("POST /api/colab/deploy", s.handleColabDeploy)
	mux.HandleFunc("POST /api/colab/deploy/{id}/stop", s.handleColabDeployStop)
	mux.HandleFunc("POST /api/colab/tunnels/start", s.handleColabTunnelStart)
	mux.HandleFunc("POST /api/colab/tunnels/{id}/stop", s.handleColabTunnelStop)
	mux.HandleFunc("POST /api/colab/notebook/run", s.handleColabNotebookRun)
	mux.HandleFunc("POST /api/colab/nuke", s.handleColabNuke)
	mux.HandleFunc("POST /api/colab/accounts/login", s.handleColabAccountLogin)
	mux.HandleFunc("GET /api/colab/oauth/callback", s.handleColabOAuthCallback)
	mux.HandleFunc("POST /api/colab/accounts/remove", s.handleColabAccountRemove)
	mux.HandleFunc("GET /api/dock", s.handleDockGet)
	mux.HandleFunc("POST /api/dock/batch", s.handleDockBatchStart)
	mux.HandleFunc("GET /api/dock/batches", s.handleDockBatchList)
	mux.HandleFunc("GET /api/dock/batches/{id}", s.handleDockBatchGet)
	mux.HandleFunc("POST /api/dock/batches/{id}/cancel", s.handleDockBatchCancel)
	mux.HandleFunc("GET /api/updater/job", s.handleUpdaterJob)
	mux.HandleFunc("GET /api/updater/status", s.handleUpdaterStatus)
	mux.HandleFunc("POST /api/updater/fix-permissions", s.handleUpdaterFixPermissions)
	mux.HandleFunc("POST /api/updater/apply", s.handleUpdaterApply)
	mux.HandleFunc("GET /api/geminidock/fleet", s.handleGeminiDockFleet)
	mux.HandleFunc("GET /api/geminidock/guardian", s.handleGeminiDockGuardianGet)
	mux.HandleFunc("POST /api/geminidock/guardian/install", s.handleGeminiDockGuardianInstall)
	mux.HandleFunc("POST /api/geminidock/guardian/uninstall", s.handleGeminiDockGuardianUninstall)
	mux.HandleFunc("POST /api/geminidock/guardian/mode", s.handleGeminiDockGuardianMode)
	mux.HandleFunc("POST /api/geminidock/guardian/approve-all", s.handleGeminiDockGuardianApproveAll)
	mux.HandleFunc("POST /api/geminidock/gc", s.handleGeminiDockGC)
	mux.HandleFunc("GET /api/geminidock/nightshift/recipes", s.handleGeminiDockNightshiftRecipes)
	mux.HandleFunc("POST /api/geminidock/nightshift/run", s.handleGeminiDockNightshiftRun)
	mux.HandleFunc("POST /api/geminidock/batch", s.handleDockBatchStart)
	mux.HandleFunc("GET /api/geminidock/batches", s.handleDockBatchList)
	mux.HandleFunc("GET /api/geminidock/batches/{id}", s.handleDockBatchGet)
	mux.HandleFunc("POST /api/geminidock/batches/{id}/cancel", s.handleDockBatchCancel)
	mux.HandleFunc("POST /api/geminidock/tasks/{id}/cancel", s.handleGeminiDockTaskCancel)
	mux.HandleFunc("POST /api/geminidock/tasks/{id}/steer", s.handleGeminiDockTaskSteer)
	mux.HandleFunc("GET /api/geminidock/conversations", s.handleGeminiDockConversations)
	mux.HandleFunc("GET /api/geminidock/skills", s.handleGeminiDockSkills)
	mux.HandleFunc("GET /api/dock/tasks/{id}", s.handleDockTaskDetail)
	mux.HandleFunc("POST /api/dock/dispatch", s.handleDockDispatch)
	mux.HandleFunc("POST /api/dock/tasks/{id}/stop", s.handleDockTaskStop)
	mux.HandleFunc("POST /api/dock/tasks/{id}/cancel", s.handleDockTaskStop)
	mux.HandleFunc("POST /api/dock/tasks/{id}/steer", s.handleDockTaskSteer)
	mux.HandleFunc("POST /api/dock/pool/prepare", s.handleDockPoolPrepare)
	mux.HandleFunc("POST /api/dock/pool/{cid}/reset", s.handleDockPoolReset)
	mux.HandleFunc("POST /api/dock/pool/{cid}/remove", s.handleDockPoolRemove)
	mux.HandleFunc("POST /api/dock/connect-folder", s.handleDockConnectFolder)
	mux.HandleFunc("POST /api/dock/resolve-mount", s.handleDockResolveMount)
	mux.HandleFunc("POST /api/dock/resume", s.handleDockResume)
	mux.HandleFunc("POST /api/dock/build-helper", s.handleDockBuildHelper)
	mux.HandleFunc("GET /api/perks", s.handlePerksGet)
	mux.HandleFunc("POST /api/perks/probe", s.handlePerksProbe)
	mux.HandleFunc("POST /api/perks/checkin", s.handlePerksCheckin)
	mux.HandleFunc("POST /api/perks/apikey", s.handlePerksAPIKey)
	mux.HandleFunc("POST /api/perks/apikey/verify", s.handlePerksAPIKeyVerify)
	mux.HandleFunc("POST /api/perks/budget-create", s.handlePerksBudgetCreate)
	mux.HandleFunc("GET /api/telemetry", s.handleTelemetry)
	mux.HandleFunc("GET /api/telemetry/heatmap", s.handleTelemetryHeatmap)
	mux.HandleFunc("GET /api/telemetry/export.csv", s.handleTelemetryCSV)
	mux.HandleFunc("POST /api/telemetry/save-csv", s.handleTelemetrySaveCSV)
	mux.HandleFunc("GET /api/conversation", s.handleConversation)
	mux.HandleFunc("GET /api/conversation/export", s.handleConversationExport)
	mux.HandleFunc("GET /api/quota/history", s.handleQuotaHistory)
	mux.HandleFunc("GET /api/quota/recommend", s.handleQuotaRecommend)
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("GET /api/doctor", s.handleDoctor)
	mux.HandleFunc("POST /api/doctor/fix", s.handleDoctorFix)
	mux.HandleFunc("POST /api/instances/{id}/focus", s.handleInstanceFocus)
	mux.HandleFunc("POST /api/instances/{id}/launch", s.handleInstanceLaunch)
	mux.HandleFunc("POST /api/instances/{id}/stop", s.handleInstanceStop)
	mux.HandleFunc("POST /api/instances/{id}/heal", s.handleInstanceHeal)
	mux.HandleFunc("POST /api/instances/{id}/delete", s.handleInstanceDelete)
	mux.HandleFunc("POST /api/instances/{id}/restart", s.handleInstanceRestart)
	mux.HandleFunc("POST /api/instances/sync", s.handleInstancesSync)
	mux.HandleFunc("POST /api/instances/resume", s.handleInstancesResume)
	mux.HandleFunc("POST /api/instances/version-ack", s.handleVersionAck)
	mux.HandleFunc("POST /api/profiles/create", s.handleProfileCreate)
	mux.HandleFunc("GET /api/cache", s.handleCacheScan)
	mux.HandleFunc("POST /api/cache/clean", s.handleCacheClean)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("POST /api/notify/test", s.handleNotifyTest)
	mux.HandleFunc("POST /api/cdp/inject-now", s.handleCDPInjectNow)
	mux.HandleFunc("POST /api/cdp/sync", s.handleCDPInjectNow)
	mux.HandleFunc("POST /api/hooks/ingest", s.handleHooksIngest)

	if s.frontendFS != nil {
		fileSrv := http.FileServerFS(s.frontendFS)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSONError(w, http.StatusNotFound, "unknown API route")
				return
			}
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
				if s.serveIndexHTML(w, r) {
					return
				}
			}
			switch {
			case strings.HasPrefix(r.URL.Path, "/fonts/"):
				w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
			case strings.HasSuffix(r.URL.Path, ".svg") || strings.HasSuffix(r.URL.Path, ".png"):
				w.Header().Set("Cache-Control", "private, max-age=3600")
			default:
				w.Header().Set("Cache-Control", "private, max-age=60")
			}
			fileSrv.ServeHTTP(w, r)
		})
	}

	return s.securityGuard(mux)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	s.sseMu.Lock()
	s.subs[ch] = struct{}{}
	s.sseMu.Unlock()
	defer func() {
		s.sseMu.Lock()
		delete(s.subs, ch)
		s.sseMu.Unlock()
	}()

	if _, err := fmt.Fprintf(w, "event: connected\ndata: {\"ok\":true}\n\n"); err != nil {
		return
	}
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			if _, err := fmt.Fprintf(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-ch:
			if _, err := fmt.Fprintf(w, "event: update\ndata: %q\n\n", ev); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) broadcast(kind string) {
	s.sseMu.Lock()
	for ch := range s.subs {
		select {
		case ch <- kind:
		default:
		}
	}
	s.sseMu.Unlock()
}

func (s *Server) backgroundCtx() context.Context {
	s.mu.RLock()
	ctx := s.runCtx
	s.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Server) nowOrDefault() time.Time {
	return time.Now()
}

func (s *Server) sendAlertAsync(cfg config.Config, title, msg string) {
	parent := s.backgroundCtx()
	if parent.Err() != nil {
		return
	}
	select {
	case s.alertSem <- struct{}{}:
		s.spawnBG(func() {
			defer func() { <-s.alertSem }()
			tctx, cancel := context.WithTimeout(parent, 6*time.Second)
			defer cancel()
			_ = s.notifier.Dispatch(tctx, cfg, title, msg)
		})
	default:
		// Alert dispatch queue saturated; drop overflow to prevent unbounded goroutine growth.
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (s *Server) cachedInstancesOrDiscover(cfg config.Config) []instances.Instance {
	s.mu.RLock()
	instList := make([]instances.Instance, len(s.instList))
	copy(instList, s.instList)
	s.mu.RUnlock()
	if len(instList) == 0 {
		return instances.DiscoverAll(cfg)
	}
	return instList
}

func (s *Server) activeCascadeIDs() map[string]bool {
	out := make(map[string]bool)
	for _, sess := range s.tracker.Snapshot() {
		if sess.State == "running" || sess.State == "waiting_approval" {
			out[sess.ConversationID] = true
		}
	}
	s.mu.RLock()
	for _, snap := range s.snapshots {
		for _, tr := range snap.Trajectories {
			if tr.Running {
				out[tr.CascadeID] = true
			}
		}
		if snap.Context != nil && snap.Context.CascadeID != "" {
			out[snap.Context.CascadeID] = true
		}
	}
	s.mu.RUnlock()
	return out
}

const maxOptionalJSONBytes = 1 << 20

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxOptionalJSONBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxOptionalJSONBytes {
		return fmt.Errorf("request body too large (max %d bytes)", maxOptionalJSONBytes)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": msg,
	})
}
