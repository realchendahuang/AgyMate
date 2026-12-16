package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func TestDockAPIRoutesAndAuthGuard(t *testing.T) {
	stateDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Dock.Enabled = true
	cfg.Dock.StateDir = stateDir

	srv := NewServer(cfg, nil)
	h := srv.Handler()

	// Seed a paused receipt & one pool slot to verify read + mutating routes.
	eng := srv.dockMgr.Engine()
	eng.RegisterOutcome("t1", "dispatch-14")
	eng.RegisterOutcome("t2", "dispatch-14")
	eng.RegisterOutcome("t3", "dispatch-14")

	pool := eng.LoadPool()
	pool.Conversations["conv-api-1"] = &dock.PoolEntry{
		MountDir:      t.TempDir(),
		Status:        "idle",
		Turns:         2,
		ReservedUntil: 9999999999,
	}
	if err := eng.SavePool(pool); err != nil {
		t.Fatalf("SavePool: %v", err)
	}

	// Seed one task artifact on disk
	taskDir := filepath.Join(t.TempDir(), ".gemini-task", "20261214-203000")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	resPath := filepath.Join(taskDir, "result.md")
	_ = os.WriteFile(resPath, []byte("测试输出\nDONE\n"), 0o644)
	_ = dock.WriteJSONAtomic(filepath.Join(stateDir, "tasks", "20261214-203000-1.json"), &dock.TaskState{
		TaskID:     "20261214-203000",
		PID:        1,
		Status:     "done",
		AppState:   "done",
		Dir:        filepath.Dir(filepath.Dir(taskDir)),
		ResultPath: resPath,
		ConvID:     "conv-api-1",
	}, 0o644)

	// 1. GET /api/dock works on loopback
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/dock", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/dock expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var snap dock.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode /api/dock: %v", err)
	}
	if !snap.Health.Paused || snap.Pool.Reserved != 1 {
		t.Fatalf("unexpected dock snapshot: paused=%v reserved=%d", snap.Health.Paused, snap.Pool.Reserved)
	}

	// 2. GET /api/dock/tasks/{id} returns result.md
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/dock/tasks/20261214-203000", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/dock/tasks expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var art dock.TaskArtifacts
	if err := json.Unmarshal(rec.Body.Bytes(), &art); err != nil || !art.ResultDone {
		t.Fatalf("expected ResultDone=true, got %+v err=%v", art, err)
	}

	// 3. POST /api/dock/resume without X-AgyMate-Token must be rejected (401)
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/dock/resume", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 4. POST /api/dock/resume with valid token clears pause
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/dock/resume", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on resume, got %d: %s", rec.Code, rec.Body.String())
	}
	if paused, _ := eng.IsPaused(); paused {
		t.Fatalf("expected circuit breaker cleared after resume")
	}

	// 5. POST /api/dock/pool/{cid}/reset releases reservation
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/dock/pool/conv-api-1/reset", bytes.NewReader([]byte("{}")))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on pool reset, got %d: %s", rec.Code, rec.Body.String())
	}
	if cur := srv.dockMgr.Snapshot(req.Context(), false); cur.Pool.Idle != 1 || cur.Pool.Reserved != 0 {
		t.Fatalf("expected slot idle=1 reserved=0 after reset, got %+v", cur.Pool)
	}
}
