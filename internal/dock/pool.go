package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func (e *Engine) poolFilePath() string {
	return filepath.Join(e.stateDir, "conv_pool.json")
}

func (e *Engine) tasksDirPath() string {
	return filepath.Join(e.stateDir, "tasks")
}

func (e *Engine) maxIdlePerMount() int {
	if e.cfg.MaxIdlePerMount >= MinIdleConvsPerMount {
		return e.cfg.MaxIdlePerMount
	}
	return envInt("GEMINI_APP_RUN_MAX_IDLE_PER_MOUNT", MaxIdleConvsPerMount, MinIdleConvsPerMount)
}

func (e *Engine) reserveSeconds() float64 {
	if e.cfg.ReserveSec > 0 {
		return e.cfg.ReserveSec
	}
	return envFloat("GEMINI_APP_RUN_RESERVE_SEC", ReserveSeconds, 0)
}

// LoadPool loads conv_pool.json from stateDir, returning an empty initialized pool on error.
func (e *Engine) LoadPool() *PoolState {
	pool := &PoolState{Conversations: map[string]*PoolEntry{}}
	if !ReadJSONFile(e.poolFilePath(), pool) || pool.Conversations == nil {
		pool.Conversations = map[string]*PoolEntry{}
	}
	return pool
}

// SavePool prunes excess idle conversations per mount and writes conv_pool.json atomically.
func (e *Engine) SavePool(pool *PoolState) error {
	if pool == nil {
		return nil
	}
	if pool.Conversations == nil {
		pool.Conversations = map[string]*PoolEntry{}
	}
	PruneIdlePoolEntries(pool, e.maxIdlePerMount(), time.Now())
	return WriteJSONAtomic(e.poolFilePath(), pool, 0o600)
}

// savePoolWarn persists conv_pool.json and logs a warning with operation details on failure.
func (e *Engine) savePoolWarn(pool *PoolState, op string) {
	if err := e.SavePool(pool); err != nil {
		e.logf("[dock] warn: SavePool(%s) 写盘失败: %v", op, err)
	}
}

// appendConvLedgerWarn appends a conversation ledger record and logs a warning on failure.
func (e *Engine) appendConvLedgerWarn(entry ConvLedgerEntry, op string) {
	if err := AppendConvLedger(e.stateDir, entry); err != nil {
		e.logf("[dock] warn: AppendConvLedger(%s, conv=%s) 写盘失败: %v", op, entry.ConvID, err)
	}
}

// ReapDeadPoolLeases reclaims busy slots whose owning PID has exited.
func ReapDeadPoolLeases(pool *PoolState) bool {
	if pool == nil || len(pool.Conversations) == 0 {
		return false
	}
	changed := false
	for _, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		if entry.Status == "busy" && !PIDAlive(entry.BusyPID) {
			entry.Status = "idle"
			entry.BusyPID = 0
			entry.TaskID = ""
			changed = true
		}
	}
	return changed
}

// CountBusyPoolConvs returns the number of conversations currently leased by alive processes.
func CountBusyPoolConvs(pool *PoolState) int {
	if pool == nil {
		return 0
	}
	count := 0
	for _, entry := range pool.Conversations {
		if entry != nil && entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			count++
		}
	}
	return count
}

// HasBusyPoolConvs returns true when any conversation is leased by an alive process.
func HasBusyPoolConvs(pool *PoolState) bool {
	return CountBusyPoolConvs(pool) > 0
}

// CountGlobalRunningTasks counts alive busy slots in conv_pool.json and reconciles
// any alive "running" tasks in tasks/*.json without double-counting by conv_id or task_id.
func (e *Engine) CountGlobalRunningTasks(pool *PoolState) int {
	if pool == nil {
		pool = e.LoadPool()
		ReapDeadPoolLeases(pool)
	}
	seenConv := map[string]struct{}{}
	seenTask := map[string]struct{}{}
	count := 0
	for cid, entry := range pool.Conversations {
		if entry == nil || entry.Status != "busy" || !PIDAlive(entry.BusyPID) {
			continue
		}
		count++
		if c := strings.TrimSpace(cid); c != "" {
			seenConv[c] = struct{}{}
		}
		if tid := strings.TrimSpace(entry.TaskID); tid != "" {
			seenTask[tid] = struct{}{}
		}
	}
	for _, st := range e.ListAllTasks() {
		if st.Status != "running" || !PIDAlive(st.PID) {
			continue
		}
		if tid := strings.TrimSpace(st.TaskID); tid != "" {
			if _, ok := seenTask[tid]; ok {
				continue
			}
			seenTask[tid] = struct{}{}
		}
		if cid := strings.TrimSpace(st.ConvID); cid != "" {
			if _, ok := seenConv[cid]; ok {
				continue
			}
			seenConv[cid] = struct{}{}
		}
		count++
	}
	return count
}

// DefaultGlobalGatePollInterval is the lock-free polling interval while waiting for a Gemini.app running slot.
const DefaultGlobalGatePollInterval = 2500 * time.Millisecond

// WaitForGlobalRunningSlot polls lock-free until the global running task count drops below
// GlobalMaxRunningTasks(), or until ctx is cancelled or deadline is reached.
// It never holds dispatch.lock while sleeping so high-priority conv-status/stop/cancel remain responsive.
func (e *Engine) WaitForGlobalRunningSlot(
	ctx context.Context,
	deadline time.Time,
	pollInterval time.Duration,
	onWait func(running, maxRunning int),
) (bool, int, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if pollInterval <= 0 {
		pollInterval = DefaultGlobalGatePollInterval
	}
	for {
		if err := ctx.Err(); err != nil {
			return false, 0, e.EffectiveMaxRunning(), err
		}
		maxRunning := e.EffectiveMaxRunning()
		pool := e.LoadPool()
		ReapDeadPoolLeases(pool)
		running := e.CountGlobalRunningTasks(pool)
		if running < maxRunning {
			return true, running, maxRunning, nil
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return false, running, maxRunning, nil
		}
		if onWait != nil {
			onWait(running, maxRunning)
		}
		waitDur := pollInterval
		if !deadline.IsZero() {
			if rem := time.Until(deadline); rem < waitDur {
				waitDur = rem
			}
		}
		if waitDur <= 0 {
			return false, running, maxRunning, nil
		}
		if !sleepCtx(ctx, waitDur) {
			return false, running, maxRunning, ctx.Err()
		}
	}
}

// PruneIdlePoolEntries keeps at most limit idle slots and at most MaxReservedPerMount
// active reserved slots per canonical mount_dir.
// Active busy slots are never pruned. When non-busy reserved slots under a mount exceed
// MaxReservedPerMount, the oldest reserved slots (by LastUsedTS) automatically release
// their reservation and enter normal idle pruning so the pool stays bounded.
func PruneIdlePoolEntries(pool *PoolState, limit int, now time.Time) int {
	if pool == nil || len(pool.Conversations) == 0 {
		return 0
	}
	if limit < MinIdleConvsPerMount {
		limit = MinIdleConvsPerMount
	}
	nowTS := float64(now.UnixNano()) / 1e9

	// 1. Cap active reserved (non-busy) slots per canonical mount_dir.
	type reservedCand struct {
		lastUsedTS    float64
		reservedUntil float64
		cid           string
	}
	reservedByMount := map[string][]reservedCand{}
	for cid, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			continue
		}
		if entry.ReservedUntil <= nowTS {
			continue
		}
		mountKey := ""
		if entry.MountDir != "" {
			mountKey = CanonicalPath(entry.MountDir)
		}
		reservedByMount[mountKey] = append(reservedByMount[mountKey], reservedCand{
			lastUsedTS:    entry.LastUsedTS,
			reservedUntil: entry.ReservedUntil,
			cid:           cid,
		})
	}
	for _, rlist := range reservedByMount {
		if len(rlist) <= MaxReservedPerMount {
			continue
		}
		// Keep the newest MaxReservedPerMount reserved slots; unreserve older ones.
		sort.Slice(rlist, func(i, j int) bool {
			if rlist[i].lastUsedTS != rlist[j].lastUsedTS {
				return rlist[i].lastUsedTS > rlist[j].lastUsedTS
			}
			if rlist[i].reservedUntil != rlist[j].reservedUntil {
				return rlist[i].reservedUntil > rlist[j].reservedUntil
			}
			return rlist[i].cid < rlist[j].cid
		})
		for _, stale := range rlist[MaxReservedPerMount:] {
			if entry := pool.Conversations[stale.cid]; entry != nil {
				entry.ReservedUntil = 0
			}
		}
	}

	// 2. Prune idle/unhealthy (including newly unreserved) slots beyond limit per mount.
	type cand struct {
		healthRank int
		negLastTS  float64
		turns      int
		cid        string
	}
	byMount := map[string][]cand{}
	for cid, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			continue
		}
		if entry.ReservedUntil > nowTS {
			continue
		}
		mountKey := ""
		if entry.MountDir != "" {
			mountKey = CanonicalPath(entry.MountDir)
		}
		healthy := (entry.LastDone == nil || *entry.LastDone) && (entry.LastOutcome == "" || entry.LastOutcome == "done")
		rank := 1
		if healthy {
			rank = 0
		}
		byMount[mountKey] = append(byMount[mountKey], cand{
			healthRank: rank,
			negLastTS:  -entry.LastUsedTS,
			turns:      entry.Turns,
			cid:        cid,
		})
	}
	pruned := 0
	for _, list := range byMount {
		if len(list) <= limit {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].healthRank != list[j].healthRank {
				return list[i].healthRank < list[j].healthRank
			}
			if list[i].negLastTS != list[j].negLastTS {
				return list[i].negLastTS < list[j].negLastTS
			}
			if list[i].turns != list[j].turns {
				return list[i].turns < list[j].turns
			}
			return list[i].cid < list[j].cid
		})
		for _, drop := range list[limit:] {
			delete(pool.Conversations, drop.cid)
			pruned++
		}
	}
	return pruned
}

func (e *Engine) latestTaskUnfinishedConvIDs() map[string]bool {
	return latestTaskUnfinishedConvIDsFrom(e.ListAllTasks())
}

func latestTaskUnfinishedConvIDsFrom(tasks []TaskState) map[string]bool {
	type rec struct {
		startedTS float64
		status    string
		appState  string
	}
	latest := map[string]rec{}
	for _, st := range tasks {
		if st.ConvID == "" {
			continue
		}
		prev, ok := latest[st.ConvID]
		if !ok || st.StartedTS >= prev.startedTS {
			latest[st.ConvID] = rec{
				startedTS: st.StartedTS,
				status:    st.Status,
				appState:  st.AppState,
			}
		}
	}
	out := map[string]bool{}
	for cid, r := range latest {
		if r.status != "done" || r.appState == "needs_attention" {
			out[cid] = true
		}
	}
	return out
}

// PoolCandidatesForMount partitions pool entries into preferred reusable slots for mountDir
// and excluded conversation IDs (busy, reserved, unhealthy, or belonging to another mount).
func (e *Engine) PoolCandidatesForMount(pool *PoolState, mountDir string, now time.Time) (preferred []string, excluded []string) {
	if pool == nil {
		return nil, nil
	}
	mountCanon := ""
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	unfinished := e.latestTaskUnfinishedConvIDs()
	nowTS := float64(now.UnixNano()) / 1e9

	type prefItem struct {
		turns      int
		lastUsedTS float64
		cid        string
	}
	var prefs []prefItem
	exclSet := map[string]struct{}{}

	for cid, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		emount := ""
		if entry.MountDir != "" {
			emount = CanonicalPath(entry.MountDir)
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			exclSet[cid] = struct{}{}
			continue
		}
		if entry.ReservedUntil > nowTS {
			exclSet[cid] = struct{}{}
			continue
		}
		lastDoneFalse := entry.LastDone != nil && !*entry.LastDone
		badOutcome := entry.LastOutcome != "" && entry.LastOutcome != "done"
		unknownUnfinished := entry.LastDone == nil && unfinished[cid]
		if lastDoneFalse || badOutcome || unknownUnfinished {
			exclSet[cid] = struct{}{}
			continue
		}
		if mountCanon != "" && emount == mountCanon {
			prefs = append(prefs, prefItem{turns: entry.Turns, lastUsedTS: entry.LastUsedTS, cid: cid})
		} else if emount != "" && mountCanon != "" && emount != mountCanon {
			exclSet[cid] = struct{}{}
		}
	}

	sort.Slice(prefs, func(i, j int) bool {
		if prefs[i].turns != prefs[j].turns {
			return prefs[i].turns < prefs[j].turns
		}
		if prefs[i].lastUsedTS != prefs[j].lastUsedTS {
			return prefs[i].lastUsedTS < prefs[j].lastUsedTS
		}
		return prefs[i].cid < prefs[j].cid
	})
	preferred = make([]string, 0, len(prefs))
	for _, p := range prefs {
		preferred = append(preferred, p.cid)
	}
	excluded = make([]string, 0, len(exclSet))
	for cid := range exclSet {
		excluded = append(excluded, cid)
	}
	sort.Strings(excluded)
	return preferred, excluded
}

// ReleasePoolLease releases a leased conversation slot under high-priority lock.
// When completed cleanly, it sets the owner reservation window (default 15 minutes).
func (e *Engine) ReleasePoolLease(ctx context.Context, convID string, ownerPID int, taskID string, lastDone *bool, lastOutcome string) {
	if strings.TrimSpace(convID) == "" {
		return
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "release-lease", LockPriorityHigh, 15*time.Second)
	if err != nil || !ok {
		return
	}
	defer lease.Release()

	pool := e.LoadPool()
	entry := pool.Conversations[convID]
	if entry == nil {
		return
	}
	// Match by PID (and taskID when running multiple goroutines inside the same Hub process).
	if entry.BusyPID != ownerPID {
		return
	}
	if taskID != "" && entry.TaskID != "" && entry.TaskID != taskID {
		return
	}
	nowTS := float64(time.Now().UnixNano()) / 1e9
	entry.Status = "idle"
	entry.BusyPID = 0
	entry.TaskID = ""
	entry.LastUsedTS = nowTS
	if lastDone != nil {
		b := *lastDone
		entry.LastDone = &b
	}
	if lastOutcome != "" {
		entry.LastOutcome = lastOutcome
	}
	if (lastDone != nil && *lastDone) || lastOutcome == "done" {
		if resSec := e.reserveSeconds(); resSec > 0 {
			entry.ReservedUntil = nowTS + resSec
		} else {
			entry.ReservedUntil = 0
		}
	}
	e.savePoolWarn(pool, "release-pool-lease")
	e.emit(Event{
		Kind:      EventPoolUpdated,
		Timestamp: time.Now(),
		ConvID:    convID,
	})
}

// BuildPoolSummary builds a rich, UI-ready summary of all pool slots without acquiring locks.
func (e *Engine) BuildPoolSummary(now time.Time) PoolSummary {
	return e.BuildPoolSummaryWithTasks(now, e.ListAllTasks())
}

// BuildPoolSummaryWithTasks builds a pool summary reusing a pre-scanned task slice so
// callers such as Manager.Snapshot avoid scanning tasks/*.json twice.
func (e *Engine) BuildPoolSummaryWithTasks(now time.Time, tasks []TaskState) PoolSummary {
	pool := e.LoadPool()
	unfinished := latestTaskUnfinishedConvIDsFrom(tasks)
	nowTS := float64(now.UnixNano()) / 1e9

	summary := PoolSummary{
		Slots: make([]PoolSlotView, 0, len(pool.Conversations)),
	}
	cids := make([]string, 0, len(pool.Conversations))
	for cid := range pool.Conversations {
		cids = append(cids, cid)
	}
	sort.Strings(cids)

	for _, cid := range cids {
		entry := pool.Conversations[cid]
		if entry == nil {
			continue
		}
		summary.Total++
		view := PoolSlotView{
			ConvID:        cid,
			MountDir:      entry.MountDir,
			RawStatus:     entry.Status,
			BusyPID:       entry.BusyPID,
			TaskID:        entry.TaskID,
			Turns:         entry.Turns,
			LastUsedTS:    entry.LastUsedTS,
			LastOutcome:   entry.LastOutcome,
			ReservedUntil: entry.ReservedUntil,
			ConvTitle:     entry.ConvTitle,
			AppTag:        entry.AppTag,
		}
		lastDoneFalse := entry.LastDone != nil && !*entry.LastDone
		badOutcome := entry.LastOutcome != "" && entry.LastOutcome != "done"
		unknownUnfinished := entry.LastDone == nil && unfinished[cid]

		switch {
		case entry.Status == "busy" && PIDAlive(entry.BusyPID):
			view.Status = "busy"
			summary.Busy++
		case entry.ReservedUntil > nowTS:
			view.Status = "reserved"
			view.ReservedLeftS = int64(entry.ReservedUntil - nowTS)
			summary.Reserved++
		case lastDoneFalse || badOutcome || unknownUnfinished:
			view.Status = "unhealthy"
			summary.Unhealthy++
		default:
			view.Status = "idle"
			summary.Idle++
		}
		summary.Slots = append(summary.Slots, view)
	}
	return summary
}

// ClearSlotReservation resets an idle/reserved/unhealthy slot back to clean idle so it can be reused immediately.
func (e *Engine) ClearSlotReservation(ctx context.Context, convID string) error {
	convID = strings.TrimSpace(convID)
	if convID == "" {
		return fmt.Errorf("缺少会话 ID")
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "pool-reset-slot", LockPriorityHigh, 10*time.Second)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("等待派发锁超时")
	}
	defer lease.Release()

	pool := e.LoadPool()
	entry := pool.Conversations[convID]
	if entry == nil {
		return fmt.Errorf("槽位不存在：%s", convID)
	}
	if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
		return fmt.Errorf("会话 %s 正在运行中，无法重置", convID)
	}
	trueVal := true
	entry.Status = "idle"
	entry.BusyPID = 0
	entry.TaskID = ""
	entry.ReservedUntil = 0
	entry.LastDone = &trueVal
	entry.LastOutcome = "done"
	if err := e.SavePool(pool); err != nil {
		return err
	}
	e.emit(Event{Kind: EventPoolUpdated, Timestamp: time.Now(), ConvID: convID})
	return nil
}

// RemovePoolSlot removes a non-busy conversation entry from conv_pool.json (never touches Gemini.app sidebar).
func (e *Engine) RemovePoolSlot(ctx context.Context, convID string) error {
	convID = strings.TrimSpace(convID)
	if convID == "" {
		return fmt.Errorf("缺少会话 ID")
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "pool-remove-slot", LockPriorityHigh, 10*time.Second)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("等待派发锁超时")
	}
	defer lease.Release()

	pool := e.LoadPool()
	entry := pool.Conversations[convID]
	if entry == nil {
		return nil
	}
	if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
		return fmt.Errorf("会话 %s 正在运行中，请先停止任务再移除槽位", convID)
	}
	delete(pool.Conversations, convID)
	if err := e.SavePool(pool); err != nil {
		return err
	}
	e.emit(Event{Kind: EventPoolUpdated, Timestamp: time.Now(), ConvID: convID})
	return nil
}

type cachedTaskFile struct {
	mtimeNano int64
	size      int64
	state     TaskState
}

var (
	taskFileCacheMu sync.Mutex
	taskFileCache   = make(map[string]cachedTaskFile)
)

// ListAllTasks loads all task state files sorted by modification time descending.
// Uses an mtime+size keyed in-memory cache to avoid redundant JSON parsing on hot paths.
func (e *Engine) ListAllTasks() []TaskState {
	dir := e.tasksDirPath()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type fileMeta struct {
		path      string
		mtime     time.Time
		mtimeNano int64
		size      int64
	}
	files := make([]fileMeta, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, name)
		seen[p] = struct{}{}
		files = append(files, fileMeta{
			path:      p,
			mtime:     info.ModTime(),
			mtimeNano: info.ModTime().UnixNano(),
			size:      info.Size(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime.After(files[j].mtime)
	})

	out := make([]TaskState, 0, len(files))
	taskFileCacheMu.Lock()
	var missed []int
	for idx, f := range files {
		if ent, ok := taskFileCache[f.path]; ok && ent.mtimeNano == f.mtimeNano && ent.size == f.size {
			out = append(out, ent.state)
		} else {
			out = append(out, TaskState{})
			missed = append(missed, idx)
		}
	}
	// Prune deleted files under this tasks dir to keep cache bounded.
	prefix := dir + string(filepath.Separator)
	for cachedPath := range taskFileCache {
		if strings.HasPrefix(cachedPath, prefix) {
			if _, ok := seen[cachedPath]; !ok {
				delete(taskFileCache, cachedPath)
			}
		}
	}
	taskFileCacheMu.Unlock()

	if len(missed) == 0 {
		return out
	}

	updates := make(map[string]cachedTaskFile, len(missed))
	validMask := make([]bool, len(files))
	for i := range validMask {
		validMask[i] = true
	}
	for _, idx := range missed {
		f := files[idx]
		var st TaskState
		if !ReadJSONFile(f.path, &st) {
			validMask[idx] = false
			continue
		}
		st.StateFile = f.path
		out[idx] = st
		updates[f.path] = cachedTaskFile{
			mtimeNano: f.mtimeNano,
			size:      f.size,
			state:     st,
		}
	}
	if len(updates) > 0 {
		taskFileCacheMu.Lock()
		for k, v := range updates {
			taskFileCache[k] = v
		}
		// Hard cap cache size against tests/long-running hubs across many dirs.
		if len(taskFileCache) > 2048 {
			taskFileCache = updates
		}
		taskFileCacheMu.Unlock()
	}

	filtered := out[:0]
	for i, st := range out {
		if validMask[i] {
			filtered = append(filtered, st)
		}
	}
	return filtered
}
