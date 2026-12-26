package dock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestJSON(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func TestParseBatchSpec(t *testing.T) {
	spec, err := ParseBatchSpec([]byte(`[{"dir":"/tmp/a","brief_text":"x"}]`))
	if err != nil || len(spec.Tasks) != 1 || spec.Tasks[0].Dir != "/tmp/a" {
		t.Fatalf("array parse failed: %+v err=%v", spec, err)
	}
	spec, err = ParseBatchSpec([]byte(`{"batch_id":"b1","max_concurrent":2,"tasks":[{"dir":"/tmp/a","brief_text":"x"}]}`))
	if err != nil || spec.BatchID != "b1" || spec.MaxConcurrent != 2 {
		t.Fatalf("object parse failed: %+v err=%v", spec, err)
	}
	if _, err := ParseBatchSpec([]byte(`{"tasks":[]}`)); err == nil {
		t.Fatalf("expected empty tasks error")
	}
	if _, err := ParseBatchSpec(nil); err == nil {
		t.Fatalf("expected empty spec error")
	}
}

func TestReadBatchStatusFromManifest(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(EngineConfig{StateDir: dir})
	writeTestJSON(t, filepath.Join(dir, "batches", "b1.json"), BatchManifest{
		BatchID:   "b1",
		CreatedAt: "2026-12-26T12:00:00",
		Tasks: []BatchTaskRecord{
			{TaskID: "t1", Dir: "/tmp/a"},
			{TaskID: "t2", Dir: "/tmp/b"},
		},
	})
	writeTestJSON(t, filepath.Join(dir, "tasks", "t1-111.json"), TaskState{
		TaskID: "t1", PID: 111, Status: "done", Dir: "/tmp/a",
	})
	writeTestJSON(t, filepath.Join(dir, "tasks", "t2-222.json"), TaskState{
		TaskID: "t2", PID: 222, Status: "running", Dir: "/tmp/b", StartedTS: float64(time.Now().Unix() - 5),
	})

	status, err := mgr.ReadBatch("b1")
	if err != nil {
		t.Fatalf("ReadBatch: %v", err)
	}
	if status.Total != 2 || status.Done != 1 || status.Active != 1 || status.Status != "running" {
		t.Fatalf("unexpected status: %+v", status)
	}

	writeTestJSON(t, filepath.Join(dir, "tasks", "t2-222.json"), TaskState{
		TaskID: "t2", PID: 222, Status: "done", Dir: "/tmp/b",
	})
	status, err = mgr.ReadBatch("b1")
	if err != nil {
		t.Fatalf("ReadBatch: %v", err)
	}
	if status.Done != 2 || status.Active != 0 || status.Status != "done" {
		t.Fatalf("unexpected final status: %+v", status)
	}

	if batches := mgr.ListBatches(10); len(batches) != 1 || batches[0].BatchID != "b1" {
		t.Fatalf("ListBatches = %+v", batches)
	}
}

func TestStartBatchValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", t.TempDir())
	mgr := NewManager(EngineConfig{StateDir: dir})
	if _, err := mgr.StartBatch(nil, BatchSpec{}); err == nil {
		t.Fatalf("expected empty batch error")
	}
	if _, err := mgr.StartBatch(nil, BatchSpec{Tasks: []BatchTaskSpec{{Dir: filepath.Join(dir, "missing"), BriefText: "x"}}}); err == nil {
		t.Fatalf("expected missing dir error")
	}
	if _, err := mgr.StartBatch(nil, BatchSpec{Tasks: []BatchTaskSpec{{Dir: dir}}}); err == nil {
		t.Fatalf("expected missing brief error")
	}
	if got := sanitizeBatchID("my batch/2026"); got != "my-batch-2026" {
		t.Fatalf("sanitizeBatchID = %q", got)
	}
}

func TestNativeSnapshotToFleetAndMerge(t *testing.T) {
	now := time.Now()
	snap := Snapshot{
		StateDir: t.TempDir(),
		Pool:     PoolSummary{Total: 1, Idle: 1},
		RunningTasks: []TaskState{{
			TaskID: "native-1", Status: "running", AppState: "working", Dir: "/tmp/a",
			RequestedModelTier: "Neon", ModelTier: "Neon", Profile: "code", StartedTS: float64(now.Unix() - 10),
		}},
		RecentTasks: []TaskState{{
			TaskID: "native-2", Status: "done", Dir: "/tmp/b", ActualModel: "Neon",
			StartedTS: float64(now.Unix() - 100), ElapsedSec: func() *float64 { v := 42.0; return &v }(),
		}},
	}
	native := NativeSnapshotToFleet(snap, now)
	if !native.Available || native.ActiveCount != 1 || len(native.RecentTasks) != 1 {
		t.Fatalf("unexpected native fleet: %+v", native)
	}
	if native.ActiveTasks[0].Source != "native" || native.ActiveTasks[0].RequestedTier != "Neon" {
		t.Fatalf("unexpected native task mapping: %+v", native.ActiveTasks[0])
	}
	if native.RecentTasks[0].ElapsedSec != 42 {
		t.Fatalf("elapsed mapping = %v", native.RecentTasks[0].ElapsedSec)
	}
	if native.Window24h.TotalRuns != 1 || native.Window24h.DoneCount != 1 {
		t.Fatalf("unexpected native window: %+v", native.Window24h)
	}

	legacy := FleetSnapshot{
		Available: true,
		StateDir:  "/tmp/legacy-state",
		ActiveTasks: []FleetTask{
			{TaskID: "native-1", Status: "running", Source: ""},
			{TaskID: "legacy-1", Status: "running", Timestamp: now.Unix() - 5},
		},
		Window24h: FleetWindowStats{TotalRuns: 2, DoneCount: 1, FailedCount: 1, SuccessRate: 50, AvgLatencySec: 10, ModelDistribution: map[string]int{"Neon": 2}},
		Window7d:  FleetWindowStats{TotalRuns: 2, DoneCount: 1, FailedCount: 1, SuccessRate: 50, AvgLatencySec: 10, ModelDistribution: map[string]int{"Neon": 2}},
	}
	merged := MergeFleetSnapshots(native, legacy)
	if merged.ActiveCount != 2 {
		t.Fatalf("merged active count = %d, want 2 (%+v)", merged.ActiveCount, merged.ActiveTasks)
	}
	if merged.LegacyStateDir != "/tmp/legacy-state" || merged.NativeStateDir != snap.StateDir {
		t.Fatalf("state dirs not tracked: %+v", merged)
	}
	for _, task := range merged.ActiveTasks {
		if task.TaskID == "legacy-1" && task.Source != "legacy" {
			t.Fatalf("legacy source not marked: %+v", task)
		}
	}
	if merged.Window24h.TotalRuns != 3 || merged.Window24h.DoneCount != 2 {
		t.Fatalf("window merge = %+v", merged.Window24h)
	}
	if merged.Window24h.SuccessRate != 66.7 {
		t.Fatalf("success rate = %v", merged.Window24h.SuccessRate)
	}
}
