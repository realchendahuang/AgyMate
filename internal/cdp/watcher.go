// Package cdp manages DevToolsActivePort discovery and Shadow-DOM micro-capsule
// HUD rendering inside Antigravity windows.
package cdp

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

//go:embed hud.js
var hudScript string

var localPageURLRe = regexp.MustCompile(`^https?://(127\.0\.0\.1|localhost):\d+/`)

// TargetStatus summarizes the CDP state of one Antigravity page target.
type TargetStatus struct {
	InstanceID string `json:"instanceId"`
	Port       int    `json:"port"`
	TargetID   string `json:"targetId"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	WSURL      string `json:"wsUrl"`
	HUDActive  bool   `json:"hudActive"`
	LastError  string `json:"lastError,omitempty"`
}

// HUDData is pushed into each window's Shadow-DOM HUD (titlebar + composer ring + popover).
type HUDData struct {
	InstanceID       string                     `json:"instanceId,omitempty"`
	Lang             string                     `json:"lang,omitempty"`
	Badge            string                     `json:"badge"`
	Account          string                     `json:"account"`
	AccountCount     int                        `json:"accountCount,omitempty"`
	PlanName         string                     `json:"planName,omitempty"`
	State            string                     `json:"state"`
	StateLabel       string                     `json:"stateLabel,omitempty"`
	Position         string                     `json:"position"`
	HubURL           string                     `json:"hubUrl"`
	ActiveCascadeID  string                     `json:"activeCascadeId,omitempty"`
	ActiveTitle      string                     `json:"activeTitle,omitempty"`
	ActiveModel      string                     `json:"activeModel,omitempty"`
	BurnHint         string                     `json:"burnHint,omitempty"`
	CachedQuota      bool                       `json:"cachedQuota,omitempty"`
	Compacted        bool                       `json:"compacted,omitempty"`
	CheckpointIndex  int                        `json:"checkpointIndex"`
	TruncationReason string                     `json:"truncationReason,omitempty"`
	RequestBudget    int64                      `json:"requestBudget,omitempty"`
	ContextUsed      int64                      `json:"contextUsed"`
	ContextMax       int64                      `json:"contextMax"`
	ContextPct       float64                    `json:"contextPct"`
	ContextWarnPct   int                        `json:"contextWarnPct"`
	ContextHealth    string                     `json:"contextHealth,omitempty"`
	CompactHint      string                     `json:"compactHint,omitempty"`
	SpikeCount       int                        `json:"spikeCount,omitempty"`
	CacheBustCount   int                        `json:"cacheBustCount,omitempty"`
	WastedLabel      string                     `json:"wastedLabel,omitempty"`
	QuotaLabel       string                     `json:"quotaLabel"`
	QuotaPct         float64                    `json:"quotaPct"`
	TodayCostLabel   string                     `json:"todayCostLabel"`
	CurrencySymbol   string                     `json:"currencySymbol,omitempty"`
	TodayTokens      int64                      `json:"todayTokens"`
	CacheHitRate     float64                    `json:"cacheHitRate"`
	CacheSavedLabel  string                     `json:"cacheSavedLabel,omitempty"`
	LastTPS          float64                    `json:"lastTps,omitempty"`
	AvgTPS           float64                    `json:"avgTps,omitempty"`
	PeakTPS          float64                    `json:"peakTps,omitempty"`
	LastTTFTMs       int64                      `json:"lastTtftMs,omitempty"`
	LastPrefillTPS   float64                    `json:"lastPrefillTps,omitempty"`
	LastOutputTokens int64                      `json:"lastOutputTokens,omitempty"`
	ColabLabel       string                     `json:"colabLabel,omitempty"`
	ColabBurning     bool                       `json:"colabBurning,omitempty"`
	Buckets          []HUDBucket                `json:"buckets,omitempty"`
	Models           []HUDModelQuota            `json:"models,omitempty"`
	Breakdown        []HUDBreakdown             `json:"breakdown,omitempty"`
	CascadeContexts  map[string]HUDContextBrief `json:"cascadeContexts,omitempty"`
	RecentTurns      []HUDTurnBrief             `json:"recentTurns,omitempty"`
	Accounts         []HUDAccountBrief          `json:"accounts,omitempty"`
	Heatmap          []HUDHeatDay               `json:"heatmap,omitempty"`
}

// HUDBucket displays one rate-limit row & trend sparkline inside the HUD popover.
type HUDBucket struct {
	ID                  string    `json:"id,omitempty"`
	Name                string    `json:"name"`
	Group               string    `json:"group,omitempty"`
	Window              string    `json:"window,omitempty"`
	Description         string    `json:"description,omitempty"`
	Disabled            bool      `json:"disabled,omitempty"`
	Pct                 float64   `json:"pct"`
	ResetLeft           string    `json:"resetLeft"`
	BurnHint            string    `json:"burnHint,omitempty"`
	BurnPctPerHour      float64   `json:"burnPctPerHour,omitempty"`
	HoursUntilEmpty     float64   `json:"hoursUntilEmpty,omitempty"`
	MinutesUntilEmpty   int       `json:"minutesUntilEmpty,omitempty"`
	ExhaustAtUnix       int64     `json:"exhaustAtUnix,omitempty"`
	SafeBurnPctPerHour  float64   `json:"safeBurnPctPerHour,omitempty"`
	PaceRatio           float64   `json:"paceRatio,omitempty"`
	ExhaustsBeforeReset bool      `json:"exhaustsBeforeReset,omitempty"`
	Trend               []float64 `json:"trend,omitempty"`
}

// HUDModelQuota displays per-model quota inside the quota tab.
type HUDModelQuota struct {
	Label     string  `json:"label"`
	ModelID   string  `json:"modelId,omitempty"`
	Pct       float64 `json:"pct"`
	ResetLeft string  `json:"resetLeft,omitempty"`
}

// HUDBreakdown displays one Context group row (and optional children) inside the /context tab.
type HUDBreakdown struct {
	Key      string         `json:"key,omitempty"`
	Name     string         `json:"name"`
	Tokens   int64          `json:"tokens"`
	Children []HUDBreakdown `json:"children,omitempty"`
}

// HUDContextBrief provides per-conversation context & speed isolation across tabs/split panes.
type HUDContextBrief struct {
	CascadeID        string         `json:"cascadeId"`
	Title            string         `json:"title,omitempty"`
	Model            string         `json:"model,omitempty"`
	Used             int64          `json:"used"`
	Max              int64          `json:"max"`
	RequestBudget    int64          `json:"requestBudget,omitempty"`
	Pct              float64        `json:"pct"`
	Compacted        bool           `json:"compacted,omitempty"`
	CheckpointIndex  int            `json:"checkpointIndex"`
	TruncationReason string         `json:"truncationReason,omitempty"`
	LastTPS          float64        `json:"lastTps,omitempty"`
	LastTTFTMs       int64          `json:"lastTtftMs,omitempty"`
	LastPrefillTPS   float64        `json:"lastPrefillTps,omitempty"`
	LastOutputTokens int64          `json:"lastOutputTokens,omitempty"`
	CacheHitRate     float64        `json:"cacheHitRate,omitempty"`
	Breakdown        []HUDBreakdown `json:"breakdown,omitempty"`
}

// HUDTurnBrief provides lightweight turn curve & inspector preview points.
type HUDTurnBrief struct {
	Turn            int     `json:"turn"`
	TimeStr         string  `json:"timeStr,omitempty"`
	Model           string  `json:"model,omitempty"`
	PromptTokens    int64   `json:"promptTokens"`
	ContextDelta    int64   `json:"contextDelta"`
	OutputTokens    int64   `json:"outputTokens"`
	ThinkingTokens  int64   `json:"thinkingTokens,omitempty"`
	ResponseTokens  int64   `json:"responseTokens,omitempty"`
	TTFTMs          int64   `json:"ttftMs,omitempty"`
	StreamMs        int64   `json:"streamMs,omitempty"`
	TPS             float64 `json:"tps,omitempty"`
	PrefillTPS      float64 `json:"prefillTps,omitempty"`
	CacheHitPct     float64 `json:"cacheHitPct,omitempty"`
	Compacted       bool    `json:"compacted,omitempty"`
	Spike           bool    `json:"spike,omitempty"`
	CacheBust       bool    `json:"cacheBust,omitempty"`
	CacheBustReason string  `json:"cacheBustReason,omitempty"`
	UserSnippet     string  `json:"userSnippet,omitempty"`
}

// HUDAccountBrief summarizes an account's tightest quota in the multi-account strip.
type HUDAccountBrief struct {
	Email        string  `json:"email"`
	PlanName     string  `json:"planName,omitempty"`
	TightestPct  float64 `json:"tightestPct"`
	Active       bool    `json:"active,omitempty"`
	RunningSlots int     `json:"runningSlots,omitempty"`
}

// HUDHeatDay represents a compact daily activity cell for the 12-week heatmap.
type HUDHeatDay struct {
	Date   string  `json:"date"`
	Tokens int64   `json:"tokens"`
	Calls  int     `json:"calls"`
	USD    float64 `json:"usd,omitempty"`
	Level  int     `json:"level"`
}

const (
	hudVerifyInterval  = 30 * time.Second
	cdpListHTTPTimeout = 900 * time.Millisecond
	cdpEvalTimeout     = 6 * time.Second
)

func isLoopbackWSURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// SyncResult reports both the discovered CDP targets and whether anything actually changed
// during a sync pass, enabling strict change-driven Hub SSE broadcasting.
type SyncResult struct {
	Targets        []TargetStatus
	TargetsChanged bool
	HUDPushed      bool
	EvalCount      int
}

type hudTargetState struct {
	url          string
	hudFP        string
	dataHash     [32]byte
	hasDataHash  bool
	active       bool
	lastVerifyAt time.Time
}

// Watcher maintains CDP target state and Shadow-DOM HUD lifecycles.
type Watcher struct {
	httpClient *http.Client
	mu         sync.Mutex
	hudFP      string
	lastSeen   map[string]time.Time
	hudState   map[string]hudTargetState
	lastStatus []TargetStatus
}

var loopbackWSHTTPClient = newLoopbackHTTPClient(cdpEvalTimeout)

func newLoopbackHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil, // Loopback CDP endpoints must bypass HTTP_PROXY/ALL_PROXY
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     30 * time.Second,
		},
	}
}

// NewWatcher creates a CDP manager.
func NewWatcher() *Watcher {
	hudSum := sha256.Sum256([]byte(hudScript))
	return &Watcher{
		httpClient: newLoopbackHTTPClient(cdpListHTTPTimeout),
		hudFP:      "agy-hud-" + hex.EncodeToString(hudSum[:])[:16],
		lastSeen:   make(map[string]time.Time),
		hudState:   make(map[string]hudTargetState),
	}
}

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// ScanTargets discovers live Antigravity page targets on instances with DevToolsActivePort.
func (w *Watcher) ScanTargets(ctx context.Context, instList []instances.Instance) []TargetStatus {
	type probeItem struct {
		idx  int
		inst instances.Instance
	}
	var toProbe []probeItem
	for _, inst := range instList {
		if inst.CDPPort <= 0 {
			continue
		}
		toProbe = append(toProbe, probeItem{idx: len(toProbe), inst: inst})
	}
	if len(toProbe) == 0 {
		return nil
	}

	perInst := make([][]TargetStatus, len(toProbe))
	probeOne := func(item probeItem) {
		targets, err := w.listJSON(ctx, item.inst.CDPPort)
		if err != nil {
			return
		}
		var list []TargetStatus
		for _, t := range targets {
			if !isAntigravityPageTarget(item.inst, t) {
				continue
			}
			list = append(list, TargetStatus{
				InstanceID: item.inst.ID,
				Port:       item.inst.CDPPort,
				TargetID:   t.ID,
				Title:      t.Title,
				URL:        t.URL,
				WSURL:      t.WebSocketDebuggerURL,
			})
		}
		perInst[item.idx] = list
	}

	if len(toProbe) == 1 {
		probeOne(toProbe[0])
	} else {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for _, item := range toProbe {
			wg.Add(1)
			go func(it probeItem) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				probeOne(it)
			}(item)
		}
		wg.Wait()
	}

	var out []TargetStatus
	for _, list := range perInst {
		out = append(out, list...)
	}
	return out
}

// isAntigravityPageTarget reports whether a CDP target is an Antigravity UI window
// rather than an unrelated loopback page opened inside the built-in browser pane
// (such as a local dev server on localhost:3000) or a sidecar.
func isAntigravityPageTarget(inst instances.Instance, t cdpTarget) bool {
	if t.Type != "page" || t.WebSocketDebuggerURL == "" || !isLoopbackWSURL(t.WebSocketDebuggerURL) || !localPageURLRe.MatchString(t.URL) {
		return false
	}
	if inst.Hub != nil && (inst.Hub.HTTPPort > 0 || inst.Hub.HTTPSPort > 0) {
		parsed, err := url.Parse(t.URL)
		if err != nil {
			return false
		}
		port, err := strconv.Atoi(parsed.Port())
		if err != nil || port <= 0 {
			return false
		}
		return port == inst.Hub.HTTPPort || port == inst.Hub.HTTPSPort
	}
	// Before Hub ports are discovered (e.g. during the 3s CDP fast-path on launch),
	// require an Antigravity window title so embedded browser pages are skipped.
	return hasAntigravityTitle(t.Title)
}

func hasAntigravityTitle(title string) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	return trimmed == "Antigravity" ||
		strings.HasSuffix(trimmed, " - Antigravity") ||
		strings.HasSuffix(trimmed, " — Antigravity") ||
		strings.HasPrefix(trimmed, "Antigravity ")
}

func (w *Watcher) listJSON(ctx context.Context, port int) ([]cdpTarget, error) {
	reqCtx, cancel := context.WithTimeout(ctx, cdpListHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil {
		return nil, err
	}
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []cdpTarget
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func targetStatusSlicesEqual(a, b []TargetStatus) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SyncAll scans live targets and injects the window HUD when enabled.
// When force is true, it bypasses per-target throttles and hash deduplication.
func (w *Watcher) SyncAll(ctx context.Context, instList []instances.Instance, cfg config.Config, hudFn func(instID string) *HUDData, force bool) []TargetStatus {
	return w.SyncAllDetailed(ctx, instList, cfg, hudFn, force).Targets
}

// SyncAllDetailed performs change-aware CDP synchronization:
//   - Reuses a single lazy WebSocket connection per target per pass (0 dials when unchanged).
//   - Skips pushing HUDData when its SHA-256 fingerprint, hudFP, and URL are unchanged
//     (with a tiny periodic liveness verify to self-heal manual page reloads).
//   - Reports TargetsChanged so callers broadcast SSE "cdp" strictly on real state transitions.
func (w *Watcher) SyncAllDetailed(ctx context.Context, instList []instances.Instance, cfg config.Config, hudFn func(instID string) *HUDData, force bool) SyncResult {
	if !cfg.CDP.Enabled {
		w.mu.Lock()
		changed := len(w.lastStatus) > 0
		w.lastStatus = nil
		clear(w.lastSeen)
		clear(w.hudState)
		w.mu.Unlock()
		return SyncResult{TargetsChanged: changed}
	}

	targets := w.ScanTargets(ctx, instList)

	hudAllowed := make(map[string]bool, len(cfg.CDP.HUDInstances))
	for _, id := range cfg.CDP.HUDInstances {
		hudAllowed[id] = true
	}

	now := time.Now()
	hfpJSON, err := json.Marshal(w.hudFP)
	if err != nil {
		return SyncResult{}
	}

	var (
		hudPushed bool
		evalCount int
		resMu     sync.Mutex
	)
	runTarget := func(tgt *TargetStatus) {
		localPushed, localEvals := w.syncSingleTarget(ctx, tgt, cfg, hfpJSON, hudAllowed, hudFn, force, now)
		resMu.Lock()
		if localPushed {
			hudPushed = true
		}
		evalCount += localEvals
		resMu.Unlock()
	}
	if len(targets) == 1 {
		runTarget(&targets[0])
	} else if len(targets) > 1 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 6)
		for i := range targets {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				runTarget(&targets[idx])
			}(i)
		}
		wg.Wait()
	}

	activeKeys := make(map[string]struct{}, len(targets))
	for _, tgt := range targets {
		activeKeys[tgt.InstanceID+"|"+tgt.TargetID] = struct{}{}
	}
	w.mu.Lock()
	for k := range w.lastSeen {
		rawKey := strings.TrimPrefix(k, "hudoff:")
		if _, ok := activeKeys[rawKey]; !ok {
			delete(w.lastSeen, k)
		}
	}
	for k := range w.hudState {
		if _, ok := activeKeys[k]; !ok {
			delete(w.hudState, k)
		}
	}
	targetsChanged := !targetStatusSlicesEqual(w.lastStatus, targets)
	w.lastStatus = targets
	w.mu.Unlock()

	return SyncResult{
		Targets:        targets,
		TargetsChanged: targetsChanged,
		HUDPushed:      hudPushed,
		EvalCount:      evalCount,
	}
}

func (w *Watcher) syncSingleTarget(
	ctx context.Context,
	tgt *TargetStatus,
	cfg config.Config,
	hfpJSON []byte,
	hudAllowed map[string]bool,
	hudFn func(instID string) *HUDData,
	force bool,
	now time.Time,
) (bool, int) {
	key := tgt.InstanceID + "|" + tgt.TargetID
	sess := newEvalSession(tgt.WSURL)
	defer sess.close()
	pushed := false
	evals := 0

	wantHUD := cfg.CDP.WindowHUD && (len(hudAllowed) == 0 || hudAllowed[tgt.InstanceID])
	if wantHUD && hudFn != nil {
		if data := hudFn(tgt.InstanceID); data != nil {
			dataJSON, jerr := json.Marshal(data)
			if jerr != nil {
				if tgt.LastError == "" {
					tgt.LastError = jerr.Error()
				}
			} else {
				dataHash := sha256.Sum256(dataJSON)

				w.mu.Lock()
				st, hasSt := w.hudState[key]
				w.mu.Unlock()

				unchanged := !force && hasSt && st.active && st.hudFP == w.hudFP &&
					st.url == tgt.URL && st.hasDataHash && st.dataHash == dataHash

				needPush := !unchanged
				if unchanged {
					if now.Sub(st.lastVerifyAt) < hudVerifyInterval {
						tgt.HUDActive = true
					} else {
						// Periodic tiny liveness probe to self-heal manual window reloads without resending HUDData.
						evals++
						v, verr := sess.eval(ctx, fmt.Sprintf(`window.__agymateHudFp === %s && typeof window.__agymateHudUpdate === 'function'`, hfpJSON))
						if verr != nil {
							if tgt.LastError == "" {
								tgt.LastError = verr.Error()
							}
							w.mu.Lock()
							st.active = false
							w.hudState[key] = st
							w.mu.Unlock()
						} else if alive, ok := v.(bool); ok && alive {
							tgt.HUDActive = true
							w.mu.Lock()
							st.lastVerifyAt = now
							w.hudState[key] = st
							w.mu.Unlock()
						} else {
							needPush = true
						}
					}
				}

				if needPush {
					// Fast path: update existing HUD in place without resending & reparsing ~129KB hud.js.
					fastExpr := fmt.Sprintf(`(()=>{
						if (window.__agymateHudFp === %s && typeof window.__agymateHudUpdate === 'function') {
							window.__agymateHudUpdate(%s);
							return 'ok';
						}
						return 'install';
					})()`, hfpJSON, dataJSON)
					evals++
					val, err := sess.eval(ctx, fastExpr)
					if err == nil && (val == "ok" || val == true) {
						tgt.HUDActive = true
						pushed = true
					} else if err == nil && val == "install" {
						installExpr := fmt.Sprintf(`(()=>{
							if (typeof window.__agymateHudRemove === 'function') {
								try { window.__agymateHudRemove(); } catch (e) {}
							}
							try { delete window.__agymateHudRemove; } catch (e) { window.__agymateHudRemove = undefined; }
							%s
							window.__agymateHudFp = %s;
							if (typeof window.__agymateHudUpdate === 'function') {
								window.__agymateHudUpdate(%s);
								return true;
							}
							return false;
						})()`, hudScript, hfpJSON, dataJSON)
						evals++
						if ival, ierr := sess.eval(ctx, installExpr); ierr != nil {
							if tgt.LastError == "" {
								tgt.LastError = ierr.Error()
							}
						} else if b, ok := ival.(bool); ok && b {
							tgt.HUDActive = true
							pushed = true
						}
					} else if err != nil {
						if tgt.LastError == "" {
							tgt.LastError = err.Error()
						}
					}

					w.mu.Lock()
					if tgt.HUDActive {
						w.hudState[key] = hudTargetState{
							url:          tgt.URL,
							hudFP:        w.hudFP,
							dataHash:     dataHash,
							hasDataHash:  true,
							active:       true,
							lastVerifyAt: now,
						}
					} else {
						delete(w.hudState, key)
					}
					w.mu.Unlock()
				}
			}
		}
		w.mu.Lock()
		delete(w.lastSeen, "hudoff:"+key)
		w.mu.Unlock()
	} else if !wantHUD {
		w.mu.Lock()
		hadOff := !w.lastSeen["hudoff:"+key].IsZero()
		wasActive := w.hudState[key].active
		w.mu.Unlock()
		if force || !hadOff || wasActive {
			evals++
			if _, rerr := sess.eval(ctx, `if (typeof window.__agymateHudRemove === 'function') { window.__agymateHudRemove(); delete window.__agymateHudFp; }`); rerr != nil {
				if tgt.LastError == "" {
					tgt.LastError = rerr.Error()
				}
			} else {
				pushed = true
				w.mu.Lock()
				w.lastSeen["hudoff:"+key] = now
				delete(w.hudState, key)
				w.mu.Unlock()
			}
		}
	}

	return pushed, evals
}

// ProbeTargetStatus inspects live #agymate-hud-host shadowRoot state
// on every reachable CDP page target.
func (w *Watcher) ProbeTargetStatus(ctx context.Context, instList []instances.Instance) []TargetStatus {
	targets := w.ScanTargets(ctx, instList)
	for i := range targets {
		val, err := Eval(ctx, targets[i].WSURL, `({hud: Boolean(document.getElementById('agymate-hud-host')?.shadowRoot)})`)
		if err != nil {
			targets[i].LastError = err.Error()
			continue
		}
		if m, ok := val.(map[string]any); ok {
			if b, ok := m["hud"].(bool); ok {
				targets[i].HUDActive = b
			}
		}
	}
	return targets
}

// LastStatus returns the latest cached CDP target states.
func (w *Watcher) LastStatus() []TargetStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	cp := make([]TargetStatus, len(w.lastStatus))
	copy(cp, w.lastStatus)
	return cp
}

// evalSession lazily opens and reuses a single CDP WebSocket connection across
// multiple Runtime.evaluate calls within one target sync pass, then closes cleanly.
type evalSession struct {
	wsURL  string
	conn   *websocket.Conn
	nextID int
}

func newEvalSession(wsURL string) *evalSession {
	return &evalSession{wsURL: wsURL}
}

func (s *evalSession) abort() {
	if s.conn == nil {
		return
	}
	_ = s.conn.CloseNow()
	s.conn = nil
}

func (s *evalSession) close() {
	if s.conn == nil {
		return
	}
	_ = s.conn.Close(websocket.StatusNormalClosure, "")
	_ = s.conn.CloseNow()
	s.conn = nil
}

func (s *evalSession) eval(ctx context.Context, expression string) (any, error) {
	reused := s.conn != nil
	val, err := s.evalOnce(ctx, expression)
	if err != nil && reused {
		// Peer may have closed the connection after the previous response; retry once on a fresh dial.
		s.abort()
		return s.evalOnce(ctx, expression)
	}
	return val, err
}

func (s *evalSession) evalOnce(ctx context.Context, expression string) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, cdpEvalTimeout)
	defer cancel()

	if s.conn == nil {
		if !isLoopbackWSURL(s.wsURL) {
			return nil, fmt.Errorf("refusing non-loopback CDP websocket URL: %q", s.wsURL)
		}
		conn, _, err := websocket.Dial(cctx, s.wsURL, &websocket.DialOptions{
			HTTPClient: loopbackWSHTTPClient,
		})
		if err != nil {
			return nil, err
		}
		conn.SetReadLimit(16 * 1024 * 1024)
		s.conn = conn
	}

	s.nextID++
	reqID := s.nextID
	req, err := json.Marshal(map[string]any{
		"id":     reqID,
		"method": "Runtime.evaluate",
		"params": map[string]any{
			"expression":    expression,
			"returnByValue": true,
			"awaitPromise":  true,
		},
	})
	if err != nil {
		return nil, err
	}
	if err := s.conn.Write(cctx, websocket.MessageText, req); err != nil {
		s.abort()
		return nil, err
	}

	for {
		_, msgBytes, err := s.conn.Read(cctx)
		if err != nil {
			s.abort()
			return nil, err
		}
		var resp struct {
			ID    int `json:"id"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Result struct {
				Result struct {
					Value any `json:"value"`
				} `json:"result"`
				ExceptionDetails *struct {
					Text string `json:"text"`
				} `json:"exceptionDetails"`
			} `json:"result"`
		}
		if json.Unmarshal(msgBytes, &resp) != nil || resp.ID != reqID {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("cdp error: %s", resp.Error.Message)
		}
		if resp.Result.ExceptionDetails != nil {
			return nil, fmt.Errorf("js exception: %s", resp.Result.ExceptionDetails.Text)
		}
		return resp.Result.Result.Value, nil
	}
}

// Eval evaluates a JavaScript expression in a CDP WebSocket target and returns the decoded value.
func Eval(ctx context.Context, wsURL, expression string) (any, error) {
	sess := newEvalSession(wsURL)
	defer sess.close()
	return sess.evalOnce(ctx, expression)
}

// FormatResetCountdown renders a localized Chinese reset countdown such as "1小时17分", "6天20小时", or "15分钟".
func FormatResetCountdown(resetUnix int64) string {
	if resetUnix <= 0 {
		return ""
	}
	return formatResetDiff(resetUnix - time.Now().Unix())
}

func formatResetDiff(diff int64) string {
	if diff <= 0 {
		return "即将重置"
	}
	if diff < 60 {
		return "不足1分钟"
	}
	mins := diff / 60
	hrs := mins / 60
	days := hrs / 24
	if days > 0 {
		remHrs := hrs % 24
		if remHrs > 0 {
			return fmt.Sprintf("%d天%d小时", days, remHrs)
		}
		return fmt.Sprintf("%d天", days)
	}
	if hrs > 0 {
		remMins := mins % 60
		if remMins > 0 {
			return fmt.Sprintf("%d小时%d分", hrs, remMins)
		}
		return fmt.Sprintf("%d小时", hrs)
	}
	return fmt.Sprintf("%d分钟", mins)
}
