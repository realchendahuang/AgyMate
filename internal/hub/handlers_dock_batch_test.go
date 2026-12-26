package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func newDockTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	stateDir := t.TempDir()
	legacyDir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", legacyDir)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Dock.Enabled = true
	cfg.Dock.StateDir = stateDir
	return NewServer(cfg, nil), stateDir
}

func TestDockBatchRoutesAndMergedFleet(t *testing.T) {
	srv, stateDir := newDockTestServer(t)
	h := srv.Handler()

	_ = dock.WriteJSONAtomic(filepath.Join(stateDir, "batches", "b-test.json"), &dock.BatchManifest{
		BatchID:   "b-test",
		CreatedAt: "2026-12-26T12:00:00",
		Tasks:     []dock.BatchTaskRecord{{TaskID: "task-1", Dir: "/tmp/project"}},
	}, 0o600)
	_ = dock.WriteJSONAtomic(filepath.Join(stateDir, "tasks", "task-1-123.json"), &dock.TaskState{
		TaskID: "task-1", PID: 123, Status: "done", AppState: "done", Dir: "/tmp/project",
		RequestedModelTier: "Neon", ModelTier: "Neon", Profile: "code",
	}, 0o600)

	// 1. List batches
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/dock/batches", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/dock/batches = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Batches []dock.BatchStatus `json:"batches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode batches: %v", err)
	}
	if len(list.Batches) != 1 || list.Batches[0].BatchID != "b-test" || list.Batches[0].Status != "done" {
		t.Fatalf("unexpected batches: %+v", list.Batches)
	}

	// 2. Batch detail
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/dock/batches/b-test", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET batch detail = %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Start requires auth and a valid spec
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/dock/batch", bytes.NewReader([]byte(`{}`)))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/dock/batch without token = %d, want 401", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/dock/batch", bytes.NewReader([]byte(`{}`)))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/dock/batch empty spec = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 4. Merged fleet includes native task and marks its source
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/geminidock/fleet", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/fleet = %d: %s", rec.Code, rec.Body.String())
	}
	var fleet dock.FleetSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &fleet); err != nil {
		t.Fatalf("decode fleet: %v", err)
	}
	if fleet.NativeStateDir != stateDir {
		t.Fatalf("NativeStateDir = %q, want %q", fleet.NativeStateDir, stateDir)
	}
	if !fleet.Available {
		t.Fatalf("expected merged fleet available: %+v", fleet)
	}
	foundNative := false
	for _, task := range append(append([]dock.FleetTask{}, fleet.ActiveTasks...), fleet.RecentTasks...) {
		if task.TaskID == "task-1" {
			foundNative = task.Source == "native"
		}
	}
	if !foundNative {
		t.Fatalf("native task not marked in merged fleet: active=%+v recent=%+v", fleet.ActiveTasks, fleet.RecentTasks)
	}
}
