package dock

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestResolveFleetStateDirEnvPriority(t *testing.T) {
	dirRun := filepath.Join(t.TempDir(), "run-state")
	dirAlt := filepath.Join(t.TempDir(), "alt-state")
	dirOverride := filepath.Join(t.TempDir(), "override-state")

	t.Setenv("GEMINI_APP_RUN_STATE_DIR", dirRun)
	t.Setenv("GEMINI_APP_STATE_DIR", dirAlt)

	if got := ResolveFleetStateDir(dirOverride); got != dirOverride {
		t.Fatalf("override priority failed: got %q, want %q", got, dirOverride)
	}
	if got := ResolveFleetStateDir(""); got != dirRun {
		t.Fatalf("GEMINI_APP_RUN_STATE_DIR priority failed: got %q, want %q", got, dirRun)
	}

	t.Setenv("GEMINI_APP_RUN_STATE_DIR", "")
	if got := ResolveFleetStateDir(""); got != dirAlt {
		t.Fatalf("GEMINI_APP_STATE_DIR fallback failed: got %q, want %q", got, dirAlt)
	}
}

func TestFleetCollectorMissingDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	c := NewFleetCollector(missing)
	snap := c.Collect(true, 15)

	if !snap.OK {
		t.Fatalf("expected OK=true on missing dir")
	}
	if snap.Available {
		t.Fatalf("expected Available=false on missing dir")
	}
	if snap.StateDir != missing {
		t.Fatalf("StateDir = %q, want %q", snap.StateDir, missing)
	}
	if snap.ActiveCount != 0 || snap.TotalRuns24h != 0 || snap.TotalRuns7d != 0 {
		t.Fatalf("expected zero counts on missing dir, got active=%d r24=%d r7=%d", snap.ActiveCount, snap.TotalRuns24h, snap.TotalRuns7d)
	}
	if snap.ActiveTasks == nil || snap.RecentTasks == nil || snap.ActiveBatches == nil || snap.RecentBatches == nil {
		t.Fatalf("expected non-nil empty slices for clean JSON serialization")
	}
	for _, k := range []string{"Helium", "Neon", "Carbon"} {
		if v, ok := snap.ModelDistribution[k]; !ok || v != 0 {
			t.Fatalf("expected ModelDistribution[%q]=0, got %d (ok=%v)", k, v, ok)
		}
	}
}

func TestFleetCollectorMalformedJSONLAndAggregation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)

	ts1h := now.Add(-1 * time.Hour).Unix()
	ts2h := now.Add(-2 * time.Hour).Unix()
	ts3h := now.Add(-3 * time.Hour).Unix()
	ts4h := now.Add(-4 * time.Hour).Unix()
	ts3d := now.Add(-72 * time.Hour).Unix()
	ts10d := now.Add(-10 * 24 * time.Hour).Unix()

	metricsContent := "" +
		`{"ts":` + itoa64(ts1h) + `,"task_id":"t-he","status":"done","requested_tier":"fast","resolved_tier":"fast","actual_model":"Helium","elapsed_sec":10.0,"profile":"code","dir":"/repo/a"}` + "\n" +
		"\n" +
		`not valid json at all` + "\n" +
		`{"ts":` + itoa64(ts2h) + `,"task_id":"t-ne","status":"done","requested_tier":"heavy","resolved_tier":"balanced","actual_model":"Neon","fallback_from":"Carbon","elapsed_sec":20.0,"profile":"research","dir":"/repo/b"}` + "\n" +
		`{"ts":` + itoa64(ts3h) + `,"task_id":"t-ca","status":"failed","exit_code":14,"requested_tier":"heavy","resolved_tier":"heavy","actual_model":"Carbon","elapsed_sec":30.0,"profile":"code","dir":"/repo/c"}` + "\n" +
		`{"ts":` + itoa64(ts4h) + `,"task_id":"t-missing-status"}` + "\n" +
		`{truncated` + "\n" +
		`{"ts":` + itoa64(ts3d) + `,"task_id":"t-3d","status":"done","actual_model":"Carbon","elapsed_sec":40.0,"profile":"ops","dir":"/repo/d"}` + "\n" +
		`{"ts":` + itoa64(ts10d) + `,"task_id":"t-10d","status":"done","actual_model":"Helium","elapsed_sec":50.0,"profile":"code","dir":"/repo/old"}` + "\n"

	if err := os.WriteFile(filepath.Join(dir, "metrics.jsonl"), []byte(metricsContent), 0o644); err != nil {
		t.Fatal(err)
	}

	c := NewFleetCollector(dir)
	c.nowFn = func() time.Time { return now }
	snap := c.Collect(true, 10)

	if !snap.OK || !snap.Available {
		t.Fatalf("expected OK=true Available=true, got %+v", snap)
	}
	if snap.MalformedLines != 3 {
		t.Fatalf("MalformedLines = %d, want 3", snap.MalformedLines)
	}
	// 24h window: t-he (done, 10s), t-ne (done, 20s, fallback), t-ca (failed, 30s)
	if snap.TotalRuns24h != 3 || snap.Window24h.DoneCount != 2 || snap.Window24h.FailedCount != 1 {
		t.Fatalf("unexpected 24h window: %+v", snap.Window24h)
	}
	if snap.SuccessRate != 66.7 {
		t.Fatalf("SuccessRate = %.1f, want 66.7", snap.SuccessRate)
	}
	if snap.AvgLatencySec != 20.0 {
		t.Fatalf("AvgLatencySec = %.2f, want 20.00", snap.AvgLatencySec)
	}
	if snap.FallbackCount != 1 {
		t.Fatalf("FallbackCount = %d, want 1", snap.FallbackCount)
	}
	if snap.ModelDistribution["Helium"] != 1 || snap.ModelDistribution["Neon"] != 1 || snap.ModelDistribution["Carbon"] != 1 {
		t.Fatalf("unexpected 24h ModelDistribution: %+v", snap.ModelDistribution)
	}
	if snap.ProfileDistribution["code"] != 2 || snap.ProfileDistribution["research"] != 1 {
		t.Fatalf("unexpected 24h ProfileDistribution: %+v", snap.ProfileDistribution)
	}

	// 7d window includes t-3d (done, Carbon, 40s), excludes t-10d
	if snap.TotalRuns7d != 4 || snap.Window7d.DoneCount != 3 || snap.Window7d.FailedCount != 1 {
		t.Fatalf("unexpected 7d window: %+v", snap.Window7d)
	}
	if snap.Window7d.SuccessRate != 75.0 || snap.Window7d.AvgLatencySec != 25.0 {
		t.Fatalf("unexpected 7d rate/latency: rate=%.1f lat=%.2f", snap.Window7d.SuccessRate, snap.Window7d.AvgLatencySec)
	}
	if snap.Window7d.ModelDistribution["Carbon"] != 2 {
		t.Fatalf("expected 7d Carbon=2, got %+v", snap.Window7d.ModelDistribution)
	}
}

func TestFleetCollectorActiveTasksBatchesSwarmAndDedup(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)

	for _, sub := range []string{"tasks", "batches", "swarms"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Live active task (PID 42001 alive, elapsed computed from started_ts)
	activeTask := `{"task_id":"t-live","pid":42001,"status":"running","dir":"/repo/live","conv_id":"sidebar.conversation.c_1","started_ts":` + itoa64(now.Add(-45*time.Second).Unix()) + `,"resolved_tier":"balanced","actual_model":"Neon","profile":"code","batch_id":"batch-1"}`
	_ = os.WriteFile(filepath.Join(dir, "tasks", "t-live-42001.json"), []byte(activeTask), 0o644)

	// 2. Stale running task (PID 99999 dead -> must NOT count as active)
	staleTask := `{"task_id":"t-stale","pid":99999,"status":"running","dir":"/repo/stale","started_ts":` + itoa64(now.Add(-5*time.Minute).Unix()) + `,"actual_model":"Helium"}`
	_ = os.WriteFile(filepath.Join(dir, "tasks", "t-stale-99999.json"), []byte(staleTask), 0o644)

	// 3. Task present in BOTH tasks/*.json and metrics.jsonl -> must NOT be double counted
	dupTask := `{"task_id":"t-dup","pid":11111,"status":"done","dir":"/repo/dup","started_ts":` + itoa64(now.Add(-10*time.Minute).Unix()) + `,"elapsed_sec":12.0,"model_tier":"Helium"}`
	_ = os.WriteFile(filepath.Join(dir, "tasks", "t-dup-11111.json"), []byte(dupTask), 0o644)
	metricsLine := `{"ts":` + itoa64(now.Add(-10*time.Minute).Unix()) + `,"task_id":"t-dup","status":"done","actual_model":"Helium","elapsed_sec":12.0,"dir":"/repo/dup","batch_id":"batch-1"}` + "\n"
	_ = os.WriteFile(filepath.Join(dir, "metrics.jsonl"), []byte(metricsLine), 0o644)

	// 4. Legacy task only in tasks/*.json (no metrics.jsonl line yet) -> should be included
	legacyTask := `{"task_id":"t-legacy","pid":11112,"status":"done","dir":"/repo/legacy","started_ts":` + itoa64(now.Add(-20*time.Minute).Unix()) + `,"elapsed_sec":18.0,"model_tier":"Carbon"}`
	_ = os.WriteFile(filepath.Join(dir, "tasks", "t-legacy-11112.json"), []byte(legacyTask), 0o644)

	// Corrupt task JSON -> safely skipped
	_ = os.WriteFile(filepath.Join(dir, "tasks", "corrupt.json"), []byte("{bad"), 0o644)

	// 5. Batches: one active (batch-1), one done (batch-2), one corrupt
	batch1 := `{"batch_id":"batch-1","created_at":"2026-12-24T17:55:00Z","tasks":[{"task_id":"t-live"},{"task_id":"t-dup"}]}`
	batch2 := `{"batch_id":"batch-2","created_at":"2026-12-24T17:30:00Z","tasks":[{"task_id":"t-legacy"}]}`
	_ = os.WriteFile(filepath.Join(dir, "batches", "batch-1.json"), []byte(batch1), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "batches", "batch-2.json"), []byte(batch2), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "batches", "bad.json"), []byte("nope"), 0o644)

	// 6. Ledger JSONL
	ledger := "" +
		`{"conv_id":"sidebar.conversation.c_1","task_id":"t-live","owned_by_geminidock":true}` + "\n" +
		`{"conv_id":"sidebar.conversation.c_1","task_id":"t-live","owned_by_geminidock":true}` + "\n" +
		`{"conv_id":"sidebar.conversation.c_2","task_id":"t-dup","owned_by_geminidock":true}` + "\n" +
		`{"conv_id":"sidebar.conversation.c_user","owned_by_geminidock":false}` + "\n"
	_ = os.WriteFile(filepath.Join(dir, "conv_ledger.jsonl"), []byte(ledger), 0o644)

	// 7. Swarm state JSON
	swarmJSON := `{"run_id":"swarm-01","status":"running","dir":"/repo/app","updated_at":"2026-12-24T17:59:00Z","nodes":{"n1":{"status":"done"},"n2":{"status":"running"},"n3":{"status":"pending"}}}`
	_ = os.WriteFile(filepath.Join(dir, "swarms", "swarm-01.json"), []byte(swarmJSON), 0o644)

	c := NewFleetCollector(dir)
	c.nowFn = func() time.Time { return now }
	c.pidAliveFn = func(pid int) bool { return pid == 42001 }

	snap := c.Collect(true, 15)
	if !snap.Available {
		t.Fatalf("expected Available=true")
	}
	if snap.ActiveCount != 1 || len(snap.ActiveTasks) != 1 || snap.ActiveTasks[0].TaskID != "t-live" {
		t.Fatalf("expected 1 active task t-live, got count=%d tasks=%+v", snap.ActiveCount, snap.ActiveTasks)
	}
	if snap.ActiveTasks[0].ElapsedSec < 44 || snap.ActiveTasks[0].ElapsedSec > 46 {
		t.Fatalf("expected dynamic active elapsed ~45s, got %.2f", snap.ActiveTasks[0].ElapsedSec)
	}
	// Terminal runs: t-dup (done, Helium, 12s), t-legacy (done, Carbon, 18s), t-stale (exited, Helium, 0s)
	if snap.TotalRuns24h != 3 || snap.Window24h.DoneCount != 2 || snap.Window24h.FailedCount != 1 {
		t.Fatalf("unexpected deduped 24h runs: %+v", snap.Window24h)
	}
	if snap.ModelDistribution["Helium"] != 2 || snap.ModelDistribution["Carbon"] != 1 {
		t.Fatalf("unexpected ModelDistribution: %+v", snap.ModelDistribution)
	}
	// Active task comes first in RecentTasks
	if len(snap.RecentTasks) < 3 || snap.RecentTasks[0].TaskID != "t-live" {
		t.Fatalf("expected t-live first in RecentTasks, got %+v", snap.RecentTasks)
	}
	if len(snap.ActiveBatches) != 1 || snap.ActiveBatches[0].BatchID != "batch-1" || snap.ActiveBatches[0].Done != 1 || snap.ActiveBatches[0].Active != 1 {
		t.Fatalf("unexpected ActiveBatches: %+v", snap.ActiveBatches)
	}
	if len(snap.RecentBatches) != 2 {
		t.Fatalf("expected 2 RecentBatches, got %d", len(snap.RecentBatches))
	}
	if snap.LedgerConvCount != 2 {
		t.Fatalf("LedgerConvCount = %d, want 2", snap.LedgerConvCount)
	}
	if len(snap.ActiveSwarms) != 1 || snap.ActiveSwarms[0].TotalNodes != 3 || snap.ActiveSwarms[0].DoneNodes != 1 || snap.ActiveSwarms[0].ActiveNodes != 1 {
		t.Fatalf("unexpected ActiveSwarms: %+v", snap.ActiveSwarms)
	}
}

func itoa64(v int64) string {
	return strconv.FormatInt(v, 10)
}
