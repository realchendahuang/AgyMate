package dock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateLegacyState(t *testing.T) {
	source := t.TempDir()
	dest := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", source)

	writeTestJSON(t, filepath.Join(source, "tasks", "done-1.json"), TaskState{
		TaskID: "done-1", PID: 1, Status: "done", Dir: "/tmp/a",
	})
	writeTestJSON(t, filepath.Join(source, "batches", "b1.json"), BatchManifest{
		BatchID: "b1", CreatedAt: "2026-12-26T12:00:00",
		Tasks: []BatchTaskRecord{{TaskID: "done-1"}},
	})
	if err := os.WriteFile(filepath.Join(source, "conv_pool.json"), []byte(`{"conversations":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "conv_ledger.jsonl"), []byte("{\"conv_id\":\"c1\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(EngineConfig{StateDir: dest})
	report, err := mgr.MigrateLegacyState("", false, false)
	if err != nil {
		t.Fatalf("MigrateLegacyState: %v", err)
	}
	if report.ActiveTasks != 0 {
		t.Fatalf("ActiveTasks = %d", report.ActiveTasks)
	}
	for _, rel := range []string{"tasks/done-1.json", "batches/b1.json", "conv_pool.json", "conv_ledger.jsonl"} {
		if _, err := os.Stat(filepath.Join(dest, rel)); err != nil {
			t.Fatalf("missing migrated %s: %v", rel, err)
		}
	}

	// An active task must block a non-forced migration.
	writeTestJSON(t, filepath.Join(source, "tasks", "active-1.json"), TaskState{
		TaskID: "active-1", PID: os.Getpid(), Status: "running", Dir: "/tmp/b",
	})
	if _, err := mgr.MigrateLegacyState("", false, false); err == nil {
		t.Fatalf("expected active-task migration error")
	}
	report, err = mgr.MigrateLegacyState("", false, true)
	if err != nil {
		t.Fatalf("forced migration: %v", err)
	}
	if report.ActiveTasks != 1 {
		t.Fatalf("forced ActiveTasks = %d", report.ActiveTasks)
	}
	raw, err := os.ReadFile(filepath.Join(dest, "tasks", "active-1.json"))
	if err != nil {
		t.Fatalf("forced active task not copied: %v", err)
	}
	var st TaskState
	if err := json.Unmarshal(raw, &st); err != nil || st.TaskID != "active-1" {
		t.Fatalf("copied task malformed: %v %+v", err, st)
	}
}
