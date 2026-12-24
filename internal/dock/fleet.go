package dock

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	defaultGeminiDockCLIStateDir = "/tmp/gemini-app-run-state"
	defaultFleetRecentLimit      = 15
	maxFleetRecentLimit          = 50
	defaultFleetBatchLimit       = 10
	defaultFleetCacheTTL         = 2 * time.Second
)

// FleetWindowStats holds aggregated GeminiDock task metrics for a time window (24h or 7d).
type FleetWindowStats struct {
	TotalRuns           int            `json:"totalRuns"`
	DoneCount           int            `json:"doneCount"`
	FailedCount         int            `json:"failedCount"`
	SuccessRate         float64        `json:"successRate"`
	AvgLatencySec       float64        `json:"avgLatencySec"`
	FallbackCount       int            `json:"fallbackCount"`
	ModelDistribution   map[string]int `json:"modelDistribution"`
	ProfileDistribution map[string]int `json:"profileDistribution,omitempty"`
}

// FleetTask represents a single active or completed GeminiDock worker task.
type FleetTask struct {
	TaskID        string  `json:"taskId"`
	Status        string  `json:"status"`
	AppState      string  `json:"appState,omitempty"`
	RequestedTier string  `json:"requestedTier,omitempty"`
	ResolvedTier  string  `json:"resolvedTier,omitempty"`
	ActualModel   string  `json:"actualModel,omitempty"`
	FallbackFrom  string  `json:"fallbackFrom,omitempty"`
	ElapsedSec    float64 `json:"elapsedSec"`
	Profile       string  `json:"profile,omitempty"`
	Dir           string  `json:"dir,omitempty"`
	ConvID        string  `json:"convId,omitempty"`
	BatchID       string  `json:"batchId,omitempty"`
	Error         string  `json:"error,omitempty"`
	ExitCode      int     `json:"exitCode,omitempty"`
	PID           int     `json:"pid,omitempty"`
	Timestamp     int64   `json:"timestamp,omitempty"`
	ISOTimestamp  string  `json:"isoTimestamp,omitempty"`
}

// FleetBatch summarizes a GeminiDock batch dispatch.
type FleetBatch struct {
	BatchID   string `json:"batchId"`
	CreatedAt string `json:"createdAt,omitempty"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Active    int    `json:"active"`
	Failed    int    `json:"failed"`
	Status    string `json:"status"`
}

// FleetSwarm summarizes an active or recent GeminiDock DAG swarm state if present.
type FleetSwarm struct {
	RunID       string `json:"runId"`
	Status      string `json:"status"`
	TotalNodes  int    `json:"totalNodes"`
	DoneNodes   int    `json:"doneNodes"`
	ActiveNodes int    `json:"activeNodes"`
	FailedNodes int    `json:"failedNodes"`
	Dir         string `json:"dir,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

// FleetSnapshot is the structured read-only telemetry payload returned by GET /api/geminidock/fleet.
type FleetSnapshot struct {
	OK                  bool             `json:"ok"`
	Available           bool             `json:"available"`
	StateDir            string           `json:"stateDir"`
	GeneratedAt         int64            `json:"generatedAt"`
	ActiveCount         int              `json:"activeCount"`
	ActiveTasks         []FleetTask      `json:"activeTasks"`
	Window24h           FleetWindowStats `json:"window24h"`
	Window7d            FleetWindowStats `json:"window7d"`
	TotalRuns24h        int              `json:"totalRuns24h"`
	TotalRuns7d         int              `json:"totalRuns7d"`
	SuccessRate         float64          `json:"successRate"`
	AvgLatencySec       float64          `json:"avgLatencySec"`
	FallbackCount       int              `json:"fallbackCount"`
	ModelDistribution   map[string]int   `json:"modelDistribution"`
	ProfileDistribution map[string]int   `json:"profileDistribution,omitempty"`
	RecentTasks         []FleetTask      `json:"recentTasks"`
	ActiveBatches       []FleetBatch     `json:"activeBatches"`
	RecentBatches       []FleetBatch     `json:"recentBatches"`
	ActiveSwarms        []FleetSwarm     `json:"activeSwarms,omitempty"`
	LedgerConvCount     int              `json:"ledgerConvCount,omitempty"`
	MalformedLines      int              `json:"malformedLines,omitempty"`
}

// FleetCollector reads GeminiDock CLI telemetry from disk in strictly read-only mode.
type FleetCollector struct {
	stateDirOverride string
	nowFn            func() time.Time
	pidAliveFn       func(int) bool
	cacheTTL         time.Duration

	mu          sync.Mutex
	cachedAt    time.Time
	cachedDir   string
	cachedLimit int
	cachedSnap  FleetSnapshot
}

// NewFleetCollector creates a read-only collector for GeminiDock's local state directory.
func NewFleetCollector(stateDirOverride string) *FleetCollector {
	return &FleetCollector{
		stateDirOverride: strings.TrimSpace(stateDirOverride),
		nowFn:            time.Now,
		pidAliveFn:       PIDAlive,
		cacheTTL:         defaultFleetCacheTTL,
	}
}

// ResolveFleetStateDir locates GeminiDock CLI's state directory without creating it.
// Priority: explicit override -> GEMINI_APP_RUN_STATE_DIR -> GEMINI_APP_STATE_DIR
// -> /tmp/gemini-app-run-state (if present) -> ~/.local/state/geminidock (if present)
// -> /tmp/gemini-app-run-state.
func ResolveFleetStateDir(override string) string {
	if s := strings.TrimSpace(override); s != "" {
		return config.ExpandPath(s)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_STATE_DIR")); env != "" {
		return config.ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_STATE_DIR")); env != "" {
		return config.ExpandPath(env)
	}
	if fi, err := os.Stat(defaultGeminiDockCLIStateDir); err == nil && fi.IsDir() {
		return defaultGeminiDockCLIStateDir
	}
	if home := hostHome(); home != "" {
		alt := filepath.Join(home, ".local", "state", "geminidock")
		if fi, err := os.Stat(alt); err == nil && fi.IsDir() {
			return alt
		}
	}
	return defaultGeminiDockCLIStateDir
}

// Collect returns a read-only FleetSnapshot, using a short TTL cache unless force is true.
func (c *FleetCollector) Collect(force bool, recentLimit int) FleetSnapshot {
	if recentLimit <= 0 {
		recentLimit = defaultFleetRecentLimit
	}
	if recentLimit > maxFleetRecentLimit {
		recentLimit = maxFleetRecentLimit
	}
	stateDir := ResolveFleetStateDir(c.stateDirOverride)
	now := c.now()

	if !force && c.cacheTTL > 0 {
		c.mu.Lock()
		if c.cachedDir == stateDir && c.cachedLimit == recentLimit && !c.cachedAt.IsZero() && now.Sub(c.cachedAt) < c.cacheTTL {
			snap := cloneFleetSnapshot(c.cachedSnap)
			c.mu.Unlock()
			return snap
		}
		c.mu.Unlock()
	}

	snap := c.collectUncached(stateDir, now, recentLimit)
	c.mu.Lock()
	c.cachedAt = now
	c.cachedDir = stateDir
	c.cachedLimit = recentLimit
	c.cachedSnap = cloneFleetSnapshot(snap)
	c.mu.Unlock()
	return snap
}

func (c *FleetCollector) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *FleetCollector) pidAlive(pid int) bool {
	if c.pidAliveFn != nil {
		return c.pidAliveFn(pid)
	}
	return PIDAlive(pid)
}

type rawFleetTaskJSON struct {
	TaskID             string  `json:"task_id"`
	PID                int     `json:"pid"`
	Status             string  `json:"status"`
	AppState           string  `json:"app_state"`
	Dir                string  `json:"dir"`
	ConvID             string  `json:"conv_id"`
	StartedTS          float64 `json:"started_ts"`
	StartedAt          string  `json:"started_at"`
	FinishedAt         string  `json:"finished_at"`
	ElapsedSec         float64 `json:"elapsed_sec"`
	RequestedTier      string  `json:"requested_tier"`
	RequestedModelTier string  `json:"requested_model_tier"`
	ResolvedTier       string  `json:"resolved_tier"`
	ActualModel        string  `json:"actual_model"`
	ModelTier          string  `json:"model_tier"`
	FallbackFrom       string  `json:"fallback_from"`
	Profile            string  `json:"profile"`
	BatchID            string  `json:"batch_id"`
	Error              string  `json:"error"`
	ExitCode           int     `json:"exit_code"`
}

type rawFleetMetricLine struct {
	TS            float64 `json:"ts"`
	ISOTS         string  `json:"iso_ts"`
	TaskID        string  `json:"task_id"`
	Status        string  `json:"status"`
	ExitCode      int     `json:"exit_code"`
	RequestedTier string  `json:"requested_tier"`
	ResolvedTier  string  `json:"resolved_tier"`
	ActualModel   string  `json:"actual_model"`
	ModelTier     string  `json:"model_tier"`
	FallbackFrom  string  `json:"fallback_from"`
	ElapsedSec    float64 `json:"elapsed_sec"`
	Profile       string  `json:"profile"`
	Dir           string  `json:"dir"`
	ConvID        string  `json:"conv_id"`
	BatchID       string  `json:"batch_id"`
	Error         string  `json:"error"`
}

type rawFleetBatchJSON struct {
	BatchID   string `json:"batch_id"`
	CreatedAt string `json:"created_at"`
	Tasks     []struct {
		TaskID string `json:"task_id"`
		Name   string `json:"name"`
		Dir    string `json:"dir"`
	} `json:"tasks"`
}

type rawFleetLedgerLine struct {
	ConvID            string `json:"conv_id"`
	OwnedByGeminiDock *bool  `json:"owned_by_geminidock"`
}

type rawFleetSwarmJSON struct {
	RunID     string          `json:"run_id"`
	Status    string          `json:"status"`
	Dir       string          `json:"dir"`
	UpdatedAt string          `json:"updated_at"`
	Nodes     json.RawMessage `json:"nodes"`
}

func newEmptyModelDistribution() map[string]int {
	return map[string]int{
		"Helium": 0,
		"Neon":   0,
		"Carbon": 0,
	}
}

func emptyFleetSnapshot(stateDir string, now time.Time) FleetSnapshot {
	w24 := FleetWindowStats{ModelDistribution: newEmptyModelDistribution()}
	w7 := FleetWindowStats{ModelDistribution: newEmptyModelDistribution()}
	return FleetSnapshot{
		OK:                true,
		Available:         false,
		StateDir:          stateDir,
		GeneratedAt:       now.Unix(),
		ActiveCount:       0,
		ActiveTasks:       []FleetTask{},
		Window24h:         w24,
		Window7d:          w7,
		ModelDistribution: newEmptyModelDistribution(),
		RecentTasks:       []FleetTask{},
		ActiveBatches:     []FleetBatch{},
		RecentBatches:     []FleetBatch{},
	}
}

func (c *FleetCollector) collectUncached(stateDir string, now time.Time, recentLimit int) FleetSnapshot {
	snap := emptyFleetSnapshot(stateDir, now)

	fi, err := os.Stat(stateDir)
	if err != nil || !fi.IsDir() {
		return snap
	}

	// 1. Read tasks/*.json (active + historical fallback)
	activeTasks, diskTerminalByID, allTaskStatus := c.readTaskFiles(filepath.Join(stateDir, "tasks"), now)

	// 2. Read metrics.jsonl (authoritative completed telemetry)
	metricRecords, malformedLines := readMetricsJSONL(filepath.Join(stateDir, "metrics.jsonl"))
	snap.MalformedLines = malformedLines

	seenMetricIDs := make(map[string]bool, len(metricRecords))
	metricStatusByID := make(map[string]string, len(metricRecords))
	for _, rec := range metricRecords {
		if rec.TaskID != "" {
			seenMetricIDs[rec.TaskID] = true
			metricStatusByID[rec.TaskID] = rec.Status
		}
	}

	// Merge any terminal task JSON records that predate metrics.jsonl without double-counting.
	combinedTerminal := make([]FleetTask, 0, len(metricRecords)+len(diskTerminalByID))
	combinedTerminal = append(combinedTerminal, metricRecords...)
	for id, t := range diskTerminalByID {
		if id != "" && seenMetricIDs[id] {
			continue
		}
		combinedTerminal = append(combinedTerminal, t)
	}

	// 3. Aggregate 24h and 7d windows.
	snap.Window24h = aggregateFleetWindow(combinedTerminal, now.Add(-24*time.Hour).Unix())
	snap.Window7d = aggregateFleetWindow(combinedTerminal, now.Add(-7*24*time.Hour).Unix())
	snap.TotalRuns24h = snap.Window24h.TotalRuns
	snap.TotalRuns7d = snap.Window7d.TotalRuns
	snap.SuccessRate = snap.Window24h.SuccessRate
	snap.AvgLatencySec = snap.Window24h.AvgLatencySec
	snap.FallbackCount = snap.Window24h.FallbackCount
	snap.ModelDistribution = copyIntMap(snap.Window24h.ModelDistribution)
	if len(snap.Window24h.ProfileDistribution) > 0 {
		snap.ProfileDistribution = copyIntMap(snap.Window24h.ProfileDistribution)
	}

	// 4. Active tasks + recent tasks list.
	snap.ActiveTasks = activeTasks
	snap.ActiveCount = len(activeTasks)
	snap.RecentTasks = buildRecentFleetTasks(activeTasks, combinedTerminal, recentLimit)

	// 5. Read batches/*.json.
	activeBatches, recentBatches := readBatchFiles(filepath.Join(stateDir, "batches"), allTaskStatus, metricStatusByID)
	snap.ActiveBatches = activeBatches
	snap.RecentBatches = recentBatches

	// 6. Optional conv_ledger.jsonl count and active swarms.
	snap.LedgerConvCount = readLedgerConvCount(filepath.Join(stateDir, "conv_ledger.jsonl"))
	snap.ActiveSwarms = readSwarmFiles(stateDir)

	if len(activeTasks) > 0 || len(combinedTerminal) > 0 || len(recentBatches) > 0 || len(snap.ActiveSwarms) > 0 || snap.LedgerConvCount > 0 {
		snap.Available = true
	}
	return snap
}

func (c *FleetCollector) readTaskFiles(tasksDir string, now time.Time) ([]FleetTask, map[string]FleetTask, map[string]string) {
	entries, err := os.ReadDir(tasksDir)
	if err != nil {
		return []FleetTask{}, map[string]FleetTask{}, map[string]string{}
	}

	type parsedItem struct {
		task     FleetTask
		isActive bool
		mtime    int64
	}
	byID := make(map[string]parsedItem)
	var anon []parsedItem

	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		fullPath := filepath.Join(tasksDir, name)
		raw, rerr := os.ReadFile(fullPath)
		if rerr != nil {
			continue
		}
		var doc rawFleetTaskJSON
		if jerr := json.Unmarshal(raw, &doc); jerr != nil {
			continue
		}
		var mtime int64
		if info, serr := ent.Info(); serr == nil {
			mtime = info.ModTime().Unix()
		}

		status := strings.ToLower(strings.TrimSpace(doc.Status))
		if status == "" {
			status = strings.ToLower(strings.TrimSpace(doc.AppState))
		}
		if status == "" {
			status = "unknown"
		}

		isActive := isActiveFleetStatus(status) && c.pidAlive(doc.PID)
		if isActiveFleetStatus(status) && !isActive {
			// Process no longer alive; avoid reporting dead worker as active.
			status = "exited"
		}

		ts := resolveTaskTimestamp(doc.FinishedAt, doc.StartedAt, doc.StartedTS, doc.ElapsedSec, mtime)
		elapsed := doc.ElapsedSec
		if isActive && elapsed <= 0 && doc.StartedTS > 0 {
			diff := float64(now.Unix()) - doc.StartedTS
			if diff > 0 {
				elapsed = math.Round(diff*10) / 10
			}
		}
		if elapsed < 0 {
			elapsed = 0
		}

		reqTier := strings.TrimSpace(doc.RequestedTier)
		if reqTier == "" {
			reqTier = inferTierFromHint(doc.RequestedModelTier)
		}
		resTier := strings.TrimSpace(doc.ResolvedTier)
		model := normalizeFleetModel(doc.ActualModel, doc.ModelTier, resTier, reqTier)

		isoTS := strings.TrimSpace(doc.FinishedAt)
		if isActive || isoTS == "" {
			isoTS = strings.TrimSpace(doc.StartedAt)
		}
		if isoTS == "" && ts > 0 {
			isoTS = time.Unix(ts, 0).Format("2006-01-02T15:04:05")
		}

		taskID := strings.TrimSpace(doc.TaskID)
		if taskID == "" {
			taskID = strings.TrimSuffix(name, ".json")
		}

		ft := FleetTask{
			TaskID:        taskID,
			Status:        status,
			AppState:      strings.TrimSpace(doc.AppState),
			RequestedTier: reqTier,
			ResolvedTier:  resTier,
			ActualModel:   model,
			FallbackFrom:  strings.TrimSpace(doc.FallbackFrom),
			ElapsedSec:    round2(elapsed),
			Profile:       strings.TrimSpace(doc.Profile),
			Dir:           strings.TrimSpace(doc.Dir),
			ConvID:        strings.TrimSpace(doc.ConvID),
			BatchID:       strings.TrimSpace(doc.BatchID),
			Error:         strings.TrimSpace(doc.Error),
			ExitCode:      doc.ExitCode,
			PID:           doc.PID,
			Timestamp:     ts,
			ISOTimestamp:  isoTS,
		}

		item := parsedItem{task: ft, isActive: isActive, mtime: mtime}
		if taskID == "" {
			anon = append(anon, item)
			continue
		}
		if prev, exists := byID[taskID]; exists {
			if shouldPreferTaskItem(item.task, item.isActive, item.mtime, prev.task, prev.isActive, prev.mtime) {
				byID[taskID] = item
			}
		} else {
			byID[taskID] = item
		}
	}

	active := make([]FleetTask, 0)
	terminal := make(map[string]FleetTask)
	statuses := make(map[string]string, len(byID))

	processItem := func(it parsedItem) {
		if it.task.TaskID != "" {
			statuses[it.task.TaskID] = it.task.Status
		}
		if it.isActive {
			active = append(active, it.task)
		} else if isTerminalFleetStatus(it.task.Status) {
			if it.task.TaskID != "" {
				terminal[it.task.TaskID] = it.task
			}
		}
	}
	for _, it := range byID {
		processItem(it)
	}
	for _, it := range anon {
		processItem(it)
	}

	sort.Slice(active, func(i, j int) bool {
		if active[i].Timestamp != active[j].Timestamp {
			return active[i].Timestamp > active[j].Timestamp
		}
		return active[i].TaskID > active[j].TaskID
	})
	return active, terminal, statuses
}

func shouldPreferTaskItem(a FleetTask, aActive bool, aMtime int64, b FleetTask, bActive bool, bMtime int64) bool {
	if aActive != bActive {
		return aActive
	}
	aTerm := isTerminalFleetStatus(a.Status)
	bTerm := isTerminalFleetStatus(b.Status)
	if aTerm != bTerm {
		return aTerm
	}
	if a.Timestamp != b.Timestamp {
		return a.Timestamp > b.Timestamp
	}
	if aMtime != bMtime {
		return aMtime > bMtime
	}
	return a.ElapsedSec > b.ElapsedSec
}

func readMetricsJSONL(path string) ([]FleetTask, int) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer f.Close()

	var out []FleetTask
	malformed := 0

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec rawFleetMetricLine
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			malformed++
			continue
		}
		status := strings.ToLower(strings.TrimSpace(rec.Status))
		if status == "" {
			malformed++
			continue
		}
		var ts int64
		if rec.TS > 0 {
			ts = int64(rec.TS)
		} else if parsed, ok := parseFleetTime(rec.ISOTS); ok {
			ts = parsed
		}
		isoTS := strings.TrimSpace(rec.ISOTS)
		if isoTS == "" && ts > 0 {
			isoTS = time.Unix(ts, 0).Format("2006-01-02T15:04:05")
		}
		elapsed := rec.ElapsedSec
		if elapsed < 0 {
			elapsed = 0
		}
		model := normalizeFleetModel(rec.ActualModel, rec.ModelTier, rec.ResolvedTier, rec.RequestedTier)
		out = append(out, FleetTask{
			TaskID:        strings.TrimSpace(rec.TaskID),
			Status:        status,
			RequestedTier: strings.TrimSpace(rec.RequestedTier),
			ResolvedTier:  strings.TrimSpace(rec.ResolvedTier),
			ActualModel:   model,
			FallbackFrom:  strings.TrimSpace(rec.FallbackFrom),
			ElapsedSec:    round2(elapsed),
			Profile:       strings.TrimSpace(rec.Profile),
			Dir:           strings.TrimSpace(rec.Dir),
			ConvID:        strings.TrimSpace(rec.ConvID),
			BatchID:       strings.TrimSpace(rec.BatchID),
			Error:         strings.TrimSpace(rec.Error),
			ExitCode:      rec.ExitCode,
			Timestamp:     ts,
			ISOTimestamp:  isoTS,
		})
	}
	return out, malformed
}

func aggregateFleetWindow(records []FleetTask, cutoffUnix int64) FleetWindowStats {
	stats := FleetWindowStats{
		ModelDistribution: newEmptyModelDistribution(),
	}
	profiles := make(map[string]int)
	var latSum float64
	var latCount int

	for _, r := range records {
		if r.Timestamp > 0 && r.Timestamp < cutoffUnix {
			continue
		}
		if r.Timestamp == 0 {
			continue
		}
		stats.TotalRuns++
		switch strings.ToLower(strings.TrimSpace(r.Status)) {
		case "done":
			stats.DoneCount++
		default:
			stats.FailedCount++
		}
		if r.ElapsedSec > 0 {
			latSum += r.ElapsedSec
			latCount++
		}
		if strings.TrimSpace(r.FallbackFrom) != "" {
			stats.FallbackCount++
		}
		model := normalizeFleetModel(r.ActualModel, "", r.ResolvedTier, r.RequestedTier)
		if model != "" {
			stats.ModelDistribution[model]++
		}
		if p := strings.TrimSpace(r.Profile); p != "" {
			profiles[p]++
		}
	}

	if stats.TotalRuns > 0 {
		stats.SuccessRate = math.Round(float64(stats.DoneCount)*1000.0/float64(stats.TotalRuns)) / 10.0
	}
	if latCount > 0 {
		stats.AvgLatencySec = round2(latSum / float64(latCount))
	}
	if len(profiles) > 0 {
		stats.ProfileDistribution = profiles
	}
	return stats
}

func buildRecentFleetTasks(active, terminal []FleetTask, limit int) []FleetTask {
	seenActive := make(map[string]bool, len(active))
	for _, t := range active {
		if t.TaskID != "" {
			seenActive[t.TaskID] = true
		}
	}

	termSorted := make([]FleetTask, 0, len(terminal))
	for _, t := range terminal {
		if t.TaskID != "" && seenActive[t.TaskID] {
			continue
		}
		termSorted = append(termSorted, t)
	}
	sort.Slice(termSorted, func(i, j int) bool {
		if termSorted[i].Timestamp != termSorted[j].Timestamp {
			return termSorted[i].Timestamp > termSorted[j].Timestamp
		}
		return termSorted[i].TaskID > termSorted[j].TaskID
	})

	combined := make([]FleetTask, 0, len(active)+len(termSorted))
	combined = append(combined, active...)
	combined = append(combined, termSorted...)
	if len(combined) > limit {
		combined = combined[:limit]
	}
	return combined
}

func readBatchFiles(batchesDir string, taskStatuses, metricStatuses map[string]string) ([]FleetBatch, []FleetBatch) {
	entries, err := os.ReadDir(batchesDir)
	if err != nil {
		return []FleetBatch{}, []FleetBatch{}
	}

	type batchRow struct {
		batch FleetBatch
		ts    int64
	}
	var rows []batchRow

	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(batchesDir, name))
		if rerr != nil {
			continue
		}
		var doc rawFleetBatchJSON
		if jerr := json.Unmarshal(raw, &doc); jerr != nil {
			continue
		}
		batchID := strings.TrimSpace(doc.BatchID)
		if batchID == "" {
			batchID = strings.TrimSuffix(name, ".json")
		}
		var done, active, failed int
		for _, t := range doc.Tasks {
			tid := strings.TrimSpace(t.TaskID)
			st := taskStatuses[tid]
			if st == "" {
				st = metricStatuses[tid]
			}
			switch strings.ToLower(st) {
			case "queued", "dispatching", "running":
				active++
			case "done":
				done++
			case "failed", "timeout", "cancelled", "exited", "error":
				failed++
			}
		}
		total := len(doc.Tasks)
		bStatus := "idle"
		switch {
		case active > 0:
			bStatus = "active"
		case total > 0 && done == total:
			bStatus = "done"
		case failed > 0 && done == 0:
			bStatus = "failed"
		case failed > 0:
			bStatus = "partial"
		}

		var ts int64
		if parsed, ok := parseFleetTime(doc.CreatedAt); ok {
			ts = parsed
		} else if info, serr := ent.Info(); serr == nil {
			ts = info.ModTime().Unix()
		}

		rows = append(rows, batchRow{
			batch: FleetBatch{
				BatchID:   batchID,
				CreatedAt: strings.TrimSpace(doc.CreatedAt),
				Total:     total,
				Done:      done,
				Active:    active,
				Failed:    failed,
				Status:    bStatus,
			},
			ts: ts,
		})
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ts != rows[j].ts {
			return rows[i].ts > rows[j].ts
		}
		return rows[i].batch.BatchID > rows[j].batch.BatchID
	})

	activeOut := make([]FleetBatch, 0)
	recentOut := make([]FleetBatch, 0, min(len(rows), defaultFleetBatchLimit))
	for _, r := range rows {
		if r.batch.Active > 0 {
			activeOut = append(activeOut, r.batch)
		}
		if len(recentOut) < defaultFleetBatchLimit {
			recentOut = append(recentOut, r.batch)
		}
	}
	return activeOut, recentOut
}

func readLedgerConvCount(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()

	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 32*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec rawFleetLedgerLine
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		cid := strings.TrimSpace(rec.ConvID)
		if cid == "" {
			continue
		}
		if rec.OwnedByGeminiDock != nil && !*rec.OwnedByGeminiDock {
			continue
		}
		seen[cid] = struct{}{}
	}
	return len(seen)
}

func readSwarmFiles(stateDir string) []FleetSwarm {
	candidates := []string{
		filepath.Join(stateDir, "swarms"),
		filepath.Join(stateDir, "swarm"),
	}
	var out []FleetSwarm
	seen := make(map[string]bool)

	for _, dir := range candidates {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(dir, ent.Name()))
			if rerr != nil {
				continue
			}
			var doc rawFleetSwarmJSON
			if jerr := json.Unmarshal(raw, &doc); jerr != nil {
				continue
			}
			runID := strings.TrimSpace(doc.RunID)
			if runID == "" {
				runID = strings.TrimSuffix(ent.Name(), ".json")
			}
			if seen[runID] {
				continue
			}
			seen[runID] = true

			total, done, active, failed := countSwarmNodes(doc.Nodes)
			status := strings.ToLower(strings.TrimSpace(doc.Status))
			if status == "" {
				switch {
				case active > 0:
					status = "running"
				case failed > 0:
					status = "failed"
				case total > 0 && done == total:
					status = "done"
				default:
					status = "idle"
				}
			}
			out = append(out, FleetSwarm{
				RunID:       runID,
				Status:      status,
				TotalNodes:  total,
				DoneNodes:   done,
				ActiveNodes: active,
				FailedNodes: failed,
				Dir:         strings.TrimSpace(doc.Dir),
				UpdatedAt:   strings.TrimSpace(doc.UpdatedAt),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].RunID > out[j].RunID
	})
	return out
}

func countSwarmNodes(raw json.RawMessage) (total, done, active, failed int) {
	if len(raw) == 0 {
		return 0, 0, 0, 0
	}
	type nodeInfo struct {
		Status string `json:"status"`
	}
	classify := func(st string) {
		total++
		switch strings.ToLower(strings.TrimSpace(st)) {
		case "done", "completed", "merged":
			done++
		case "running", "dispatching", "queued", "reviewing":
			active++
		case "failed", "timeout", "cancelled", "needs_human":
			failed++
		}
	}
	var asMap map[string]nodeInfo
	if json.Unmarshal(raw, &asMap) == nil && len(asMap) > 0 {
		for _, n := range asMap {
			classify(n.Status)
		}
		return
	}
	var asSlice []nodeInfo
	if json.Unmarshal(raw, &asSlice) == nil && len(asSlice) > 0 {
		for _, n := range asSlice {
			classify(n.Status)
		}
	}
	return
}

func isActiveFleetStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "dispatching", "running":
		return true
	default:
		return false
	}
}

func isTerminalFleetStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "failed", "timeout", "cancelled", "exited", "error":
		return true
	default:
		return false
	}
}

func normalizeFleetModel(actualModel, modelTier, resolvedTier, requestedTier string) string {
	for _, raw := range []string{actualModel, modelTier} {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		low := strings.ToLower(s)
		switch {
		case strings.Contains(low, "helium") || strings.Contains(low, "flash") || low == "fast":
			return "Helium"
		case strings.Contains(low, "neon") || strings.Contains(low, "thinking") || low == "balanced":
			return "Neon"
		case strings.Contains(low, "carbon") || strings.Contains(low, "deep") || strings.Contains(low, "ultra") || low == "heavy":
			return "Carbon"
		default:
			return s
		}
	}
	for _, tier := range []string{resolvedTier, requestedTier} {
		switch strings.ToLower(strings.TrimSpace(tier)) {
		case "fast":
			return "Helium"
		case "balanced":
			return "Neon"
		case "heavy":
			return "Carbon"
		}
	}
	return ""
}

func inferTierFromHint(hint string) string {
	low := strings.ToLower(strings.TrimSpace(hint))
	switch {
	case low == "":
		return ""
	case strings.HasPrefix(low, "carbon") || strings.Contains(low, "heavy"):
		return "heavy"
	case strings.HasPrefix(low, "neon") || strings.Contains(low, "balanced"):
		return "balanced"
	case strings.HasPrefix(low, "helium") || strings.HasPrefix(low, "flash") || strings.Contains(low, "fast"):
		return "fast"
	default:
		return ""
	}
}

func resolveTaskTimestamp(finishedAt, startedAt string, startedTS, elapsedSec float64, mtime int64) int64 {
	if ts, ok := parseFleetTime(finishedAt); ok {
		return ts
	}
	if startedTS > 0 {
		if elapsedSec > 0 {
			return int64(startedTS + elapsedSec)
		}
		return int64(startedTS)
	}
	if ts, ok := parseFleetTime(startedAt); ok {
		return ts
	}
	return mtime
}

func parseFleetTime(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}

func copyIntMap(src map[string]int) map[string]int {
	if src == nil {
		return nil
	}
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneFleetSnapshot(src FleetSnapshot) FleetSnapshot {
	dst := src
	dst.ActiveTasks = append([]FleetTask(nil), src.ActiveTasks...)
	dst.RecentTasks = append([]FleetTask(nil), src.RecentTasks...)
	dst.ActiveBatches = append([]FleetBatch(nil), src.ActiveBatches...)
	dst.RecentBatches = append([]FleetBatch(nil), src.RecentBatches...)
	if src.ActiveSwarms != nil {
		dst.ActiveSwarms = append([]FleetSwarm(nil), src.ActiveSwarms...)
	}
	dst.ModelDistribution = copyIntMap(src.ModelDistribution)
	dst.ProfileDistribution = copyIntMap(src.ProfileDistribution)
	dst.Window24h.ModelDistribution = copyIntMap(src.Window24h.ModelDistribution)
	dst.Window24h.ProfileDistribution = copyIntMap(src.Window24h.ProfileDistribution)
	dst.Window7d.ModelDistribution = copyIntMap(src.Window7d.ModelDistribution)
	dst.Window7d.ProfileDistribution = copyIntMap(src.Window7d.ProfileDistribution)
	return dst
}
