package dock

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerSnapshotCachesAndInvalidates(t *testing.T) {
	stateDir := t.TempDir()
	mgr := NewManager(EngineConfig{StateDir: stateDir})

	s1 := mgr.Snapshot(context.Background(), false)
	// Write a new task JSON directly on disk; within 2.5s TTL the cached snapshot should be served.
	taskPath := filepath.Join(stateDir, "tasks", "task-cache-1.json")
	if err := WriteJSONAtomic(taskPath, TaskState{
		TaskID:    "task-cache-1",
		Status:    "done",
		ConvID:    "conv-1",
		StartedTS: float64(time.Now().Unix()),
	}, 0o600); err != nil {
		t.Fatal(err)
	}

	s2 := mgr.Snapshot(context.Background(), false)
	if len(s2.RecentTasks) != len(s1.RecentTasks) {
		t.Fatalf("expected cached snapshot within TTL to keep %d recent tasks, got %d", len(s1.RecentTasks), len(s2.RecentTasks))
	}

	// Explicit invalidation must observe the newly written task immediately.
	mgr.InvalidateSnapshot()
	s3 := mgr.Snapshot(context.Background(), false)
	if len(s3.RecentTasks) != 1 || s3.RecentTasks[0].TaskID != "task-cache-1" {
		t.Fatalf("expected invalidated snapshot to load task-cache-1, got %+v", s3.RecentTasks)
	}

	// Verify BuildPoolSummaryWithTasks matches BuildPoolSummary.
	eng := mgr.Engine()
	now := time.Now()
	p1 := eng.BuildPoolSummary(now)
	p2 := eng.BuildPoolSummaryWithTasks(now, eng.ListAllTasks())
	if p1.Total != p2.Total || p1.Idle != p2.Idle || p1.Busy != p2.Busy || p1.Unhealthy != p2.Unhealthy {
		t.Fatalf("BuildPoolSummaryWithTasks mismatch: %+v vs %+v", p1, p2)
	}
}
