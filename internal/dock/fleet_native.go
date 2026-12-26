package dock

import (
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// NativeSnapshotToFleet converts the native AgyMate Dock snapshot into the
// GeminiDock-compatible FleetSnapshot shape so the dashboard can render one
// merged view without a second engine.
func NativeSnapshotToFleet(snap Snapshot, now time.Time) FleetSnapshot {
	stateDir := snap.StateDir
	active := make([]TaskState, 0, len(snap.RunningTasks)+len(snap.QueuedTasks))
	active = append(active, snap.RunningTasks...)
	active = append(active, snap.QueuedTasks...)

	activeFleet := make([]FleetTask, 0, len(active))
	statuses := make(map[string]string, len(active)+len(snap.RecentTasks))
	for _, st := range active {
		activeFleet = append(activeFleet, nativeTaskToFleet(st, now))
		if st.TaskID != "" {
			statuses[st.TaskID] = st.Status
		}
	}
	recentFleet := make([]FleetTask, 0, len(snap.RecentTasks))
	for _, st := range snap.RecentTasks {
		recentFleet = append(recentFleet, nativeTaskToFleet(st, now))
		if st.TaskID != "" {
			statuses[st.TaskID] = st.Status
		}
	}
	sortFleetTasks(recentFleet)

	activeBatches, recentBatches := readBatchFiles(filepath.Join(stateDir, "batches"), statuses, nil)
	for i := range activeBatches {
		activeBatches[i].Source = "native"
	}
	for i := range recentBatches {
		recentBatches[i].Source = "native"
	}

	out := FleetSnapshot{
		OK:              true,
		Available:       len(activeFleet) > 0 || len(recentFleet) > 0 || snap.Pool.Total > 0,
		StateDir:        stateDir,
		NativeStateDir:  stateDir,
		GeneratedAt:     snap.CheckedAt,
		ActiveCount:     len(activeFleet),
		ActiveTasks:     activeFleet,
		RecentTasks:     recentFleet,
		ActiveBatches:   activeBatches,
		RecentBatches:   recentBatches,
		LedgerConvCount: readLedgerConvCount(filepath.Join(stateDir, "conv_ledger.jsonl")),
		Toolchain: &FleetToolchain{
			Installed: true,
			BinDir:    "",
			Commands:  map[string]string{"agymate": "native"},
		},
	}
	if out.GeneratedAt == 0 {
		out.GeneratedAt = now.Unix()
	}
	out.Window24h = aggregateFleetWindow(recentFleet, now.Add(-24*time.Hour).Unix())
	out.Window7d = aggregateFleetWindow(recentFleet, now.Add(-7*24*time.Hour).Unix())
	out.TotalRuns24h = out.Window24h.TotalRuns
	out.TotalRuns7d = out.Window7d.TotalRuns
	out.SuccessRate = out.Window24h.SuccessRate
	out.AvgLatencySec = out.Window24h.AvgLatencySec
	out.FallbackCount = out.Window24h.FallbackCount
	out.ModelDistribution = copyIntMap(out.Window24h.ModelDistribution)
	if len(out.Window24h.ProfileDistribution) > 0 {
		out.ProfileDistribution = copyIntMap(out.Window24h.ProfileDistribution)
	}
	return out
}

func nativeTaskToFleet(st TaskState, now time.Time) FleetTask {
	elapsed := 0.0
	if st.ElapsedSec != nil {
		elapsed = *st.ElapsedSec
	} else if st.StartedTS > 0 && !isTerminalTaskStatus(st.Status) {
		elapsed = float64(now.Unix()) - st.StartedTS
	}
	exitCode := 0
	if st.ExitCode != nil {
		exitCode = *st.ExitCode
	}
	return FleetTask{
		TaskID:        st.TaskID,
		Status:        st.Status,
		AppState:      st.AppState,
		RequestedTier: firstNonEmptyStr(st.RequestedTier, st.RequestedModelTier),
		ResolvedTier:  firstNonEmptyStr(st.ResolvedTier, st.ModelTier),
		ActualModel:   firstNonEmptyStr(st.ActualModel, st.ModelTier),
		FallbackFrom:  st.FallbackFrom,
		ElapsedSec:    round2(elapsed),
		Profile:       st.Profile,
		Dir:           st.Dir,
		ConvID:        st.ConvID,
		BatchID:       st.BatchID,
		Error:         st.Error,
		ExitCode:      exitCode,
		PID:           st.PID,
		Timestamp:     int64(st.StartedTS),
		ISOTimestamp:  st.StartedAt,
		Source:        "native",
	}
}

// MergeFleetSnapshots combines the native engine read-model with legacy
// GeminiDock state so users see one dashboard during the migration window.
// Native entries win on duplicate TaskID/BatchID.
func MergeFleetSnapshots(native, legacy FleetSnapshot) FleetSnapshot {
	out := native
	out.Available = native.Available || legacy.Available
	out.NativeStateDir = native.StateDir
	out.LegacyStateDir = legacy.StateDir
	if strings.TrimSpace(out.StateDir) == "" {
		out.StateDir = legacy.StateDir
	}
	if out.GeneratedAt == 0 {
		out.GeneratedAt = legacy.GeneratedAt
	}

	for i := range legacy.ActiveTasks {
		if strings.TrimSpace(legacy.ActiveTasks[i].Source) == "" {
			legacy.ActiveTasks[i].Source = "legacy"
		}
	}
	for i := range legacy.RecentTasks {
		if strings.TrimSpace(legacy.RecentTasks[i].Source) == "" {
			legacy.RecentTasks[i].Source = "legacy"
		}
	}
	for i := range legacy.ActiveBatches {
		if strings.TrimSpace(legacy.ActiveBatches[i].Source) == "" {
			legacy.ActiveBatches[i].Source = "legacy"
		}
	}
	for i := range legacy.RecentBatches {
		if strings.TrimSpace(legacy.RecentBatches[i].Source) == "" {
			legacy.RecentBatches[i].Source = "legacy"
		}
	}

	out.ActiveTasks = mergeFleetTasks(native.ActiveTasks, legacy.ActiveTasks)
	out.ActiveCount = len(out.ActiveTasks)
	out.RecentTasks = mergeFleetTasks(native.RecentTasks, legacy.RecentTasks)
	out.RecentTasks = dropActiveFleetTasks(out.RecentTasks, out.ActiveTasks)
	if len(out.RecentTasks) > 50 {
		out.RecentTasks = out.RecentTasks[:50]
	}
	out.ActiveBatches = mergeFleetBatches(native.ActiveBatches, legacy.ActiveBatches)
	out.RecentBatches = mergeFleetBatches(native.RecentBatches, legacy.RecentBatches)
	out.ActiveSwarms = mergeFleetSwarms(native.ActiveSwarms, legacy.ActiveSwarms)

	out.Window24h = mergeFleetWindowStats(native.Window24h, legacy.Window24h)
	out.Window7d = mergeFleetWindowStats(native.Window7d, legacy.Window7d)
	out.TotalRuns24h = out.Window24h.TotalRuns
	out.TotalRuns7d = out.Window7d.TotalRuns
	out.SuccessRate = out.Window24h.SuccessRate
	out.AvgLatencySec = out.Window24h.AvgLatencySec
	out.FallbackCount = out.Window24h.FallbackCount
	out.ModelDistribution = copyIntMap(out.Window24h.ModelDistribution)
	if len(out.Window24h.ProfileDistribution) > 0 {
		out.ProfileDistribution = copyIntMap(out.Window24h.ProfileDistribution)
	}
	out.LedgerConvCount = max(native.LedgerConvCount, legacy.LedgerConvCount)
	out.MalformedLines = native.MalformedLines + legacy.MalformedLines
	if out.Toolchain == nil {
		out.Toolchain = legacy.Toolchain
	}
	if out.Guardian == nil {
		out.Guardian = legacy.Guardian
	}
	return out
}

func mergeFleetTasks(primary, secondary []FleetTask) []FleetTask {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]FleetTask, 0, len(primary)+len(secondary))
	appendAll := func(items []FleetTask) {
		for _, item := range items {
			if item.TaskID != "" {
				if _, ok := seen[item.TaskID]; ok {
					continue
				}
				seen[item.TaskID] = struct{}{}
			}
			out = append(out, item)
		}
	}
	appendAll(primary)
	appendAll(secondary)
	sortFleetTasks(out)
	return out
}

func sortFleetTasks(tasks []FleetTask) {
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].Timestamp != tasks[j].Timestamp {
			return tasks[i].Timestamp > tasks[j].Timestamp
		}
		return tasks[i].ISOTimestamp > tasks[j].ISOTimestamp
	})
}

func dropActiveFleetTasks(recent, active []FleetTask) []FleetTask {
	if len(recent) == 0 || len(active) == 0 {
		return recent
	}
	activeIDs := make(map[string]struct{}, len(active))
	for _, t := range active {
		if t.TaskID != "" {
			activeIDs[t.TaskID] = struct{}{}
		}
	}
	out := recent[:0]
	for _, t := range recent {
		if _, ok := activeIDs[t.TaskID]; ok {
			continue
		}
		out = append(out, t)
	}
	return out
}

func mergeFleetBatches(primary, secondary []FleetBatch) []FleetBatch {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]FleetBatch, 0, len(primary)+len(secondary))
	appendAll := func(items []FleetBatch) {
		for _, item := range items {
			if item.BatchID != "" {
				if _, ok := seen[item.BatchID]; ok {
					continue
				}
				seen[item.BatchID] = struct{}{}
			}
			out = append(out, item)
		}
	}
	appendAll(primary)
	appendAll(secondary)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

func mergeFleetSwarms(primary, secondary []FleetSwarm) []FleetSwarm {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]FleetSwarm, 0, len(primary)+len(secondary))
	appendAll := func(items []FleetSwarm) {
		for _, item := range items {
			if item.RunID != "" {
				if _, ok := seen[item.RunID]; ok {
					continue
				}
				seen[item.RunID] = struct{}{}
			}
			out = append(out, item)
		}
	}
	appendAll(primary)
	appendAll(secondary)
	return out
}

func mergeFleetWindowStats(a, b FleetWindowStats) FleetWindowStats {
	out := FleetWindowStats{
		TotalRuns:         a.TotalRuns + b.TotalRuns,
		DoneCount:         a.DoneCount + b.DoneCount,
		FailedCount:       a.FailedCount + b.FailedCount,
		FallbackCount:     a.FallbackCount + b.FallbackCount,
		ModelDistribution: mergeModelMaps(a.ModelDistribution, b.ModelDistribution),
	}
	if out.TotalRuns > 0 {
		out.SuccessRate = math.Round(float64(out.DoneCount)*1000.0/float64(out.TotalRuns)) / 10.0
		if a.TotalRuns > 0 && b.TotalRuns > 0 {
			out.AvgLatencySec = round2((a.AvgLatencySec*float64(a.TotalRuns) + b.AvgLatencySec*float64(b.TotalRuns)) / float64(out.TotalRuns))
		} else if a.TotalRuns > 0 {
			out.AvgLatencySec = a.AvgLatencySec
		} else {
			out.AvgLatencySec = b.AvgLatencySec
		}
	}
	profiles := mergeIntMaps(a.ProfileDistribution, b.ProfileDistribution)
	if len(profiles) > 0 {
		out.ProfileDistribution = profiles
	}
	return out
}

func mergeIntMaps(a, b map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range a {
		out[k] += v
	}
	for k, v := range b {
		out[k] += v
	}
	return out
}

func mergeModelMaps(a, b map[string]int) map[string]int {
	out := newEmptyModelDistribution()
	for k, v := range a {
		out[k] += v
	}
	for k, v := range b {
		out[k] += v
	}
	return out
}
