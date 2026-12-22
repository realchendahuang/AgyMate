package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// HasBusyPoolConvs returns true when any conversation is leased by an alive process.
func HasBusyPoolConvs(pool *PoolState) bool {
	if pool == nil {
		return false
	}
	for _, entry := range pool.Conversations {
		if entry != nil && entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			return true
		}
	}
	return false
}

// PruneIdlePoolEntries keeps at most limit idle slots per canonical mount_dir.
// Active busy slots and slots inside their owner reservation window are never pruned.
func PruneIdlePoolEntries(pool *PoolState, limit int, now time.Time) int {
	if pool == nil || len(pool.Conversations) <= limit {
		return 0
	}
	if limit < MinIdleConvsPerMount {
		limit = MinIdleConvsPerMount
	}
	nowTS := float64(now.UnixNano()) / 1e9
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
// When completed cleanly, it sets the 2-hour owner reservation window.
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
	_ = e.SavePool(pool)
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

// ListAllTasks loads all task state files sorted by modification time descending.
func (e *Engine) ListAllTasks() []TaskState {
	dir := e.tasksDirPath()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type fileMeta struct {
		path  string
		mtime time.Time
	}
	files := make([]fileMeta, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		files = append(files, fileMeta{
			path:  filepath.Join(dir, ent.Name()),
			mtime: info.ModTime(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime.After(files[j].mtime)
	})
	out := make([]TaskState, 0, len(files))
	for _, f := range files {
		var st TaskState
		if !ReadJSONFile(f.path, &st) {
			continue
		}
		st.StateFile = f.path
		out = append(out, st)
	}
	return out
}
