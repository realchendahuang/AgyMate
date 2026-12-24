package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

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

func TestGeminiDockFleetHTTPRoute(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Colab.Enabled = false

	// 1. Missing state dir returns 200 OK with graceful idle snapshot
	missingDir := filepath.Join(t.TempDir(), "no-geminidock-yet")
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", "")
	t.Setenv("GEMINI_APP_STATE_DIR", missingDir)

	srv := NewServer(cfg, nil)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/geminidock/fleet", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/fleet (missing dir) expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var emptySnap dock.FleetSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &emptySnap); err != nil {
		t.Fatalf("decode empty fleet response: %v", err)
	}
	if !emptySnap.OK || emptySnap.Available || emptySnap.TotalRuns24h != 0 {
		t.Fatalf("unexpected empty fleet snapshot: %+v", emptySnap)
	}

	// 2. Populated state dir with active task, metrics.jsonl (including malformed line), and batch
	fleetDir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", fleetDir)
	if err := os.MkdirAll(filepath.Join(fleetDir, "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fleetDir, "batches"), 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	// Use current process PID so dock.PIDAlive(os.Getpid()) is guaranteed true cross-platform.
	liveTask := `{"task_id":"task-active-1","pid":` + strconv.Itoa(os.Getpid()) + `,"status":"running","dir":"/repo/alpha","conv_id":"sidebar.conversation.c_live","started_ts":` + strconv.FormatInt(now-15, 10) + `,"actual_model":"Neon","profile":"code","batch_id":"batch-live"}`
	if err := os.WriteFile(filepath.Join(fleetDir, "tasks", "task-active-1.json"), []byte(liveTask), 0o644); err != nil {
		t.Fatal(err)
	}

	metrics := "" +
		`{"ts":` + strconv.FormatInt(now-60, 10) + `,"task_id":"task-done-1","status":"done","actual_model":"Helium","elapsed_sec":14.5,"profile":"code","dir":"/repo/alpha","batch_id":"batch-live"}` + "\n" +
		`{"ts":` + strconv.FormatInt(now-120, 10) + `,"task_id":"task-done-2","status":"done","actual_model":"Neon","fallback_from":"Carbon","elapsed_sec":25.5,"profile":"research","dir":"/repo/beta"}` + "\n" +
		`{corrupt json line` + "\n"
	if err := os.WriteFile(filepath.Join(fleetDir, "metrics.jsonl"), []byte(metrics), 0o644); err != nil {
		t.Fatal(err)
	}

	batch := `{"batch_id":"batch-live","created_at":"2026-12-24T18:00:00Z","tasks":[{"task_id":"task-active-1"},{"task_id":"task-done-1"}]}`
	if err := os.WriteFile(filepath.Join(fleetDir, "batches", "batch-live.json"), []byte(batch), 0o644); err != nil {
		t.Fatal(err)
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/geminidock/fleet?refresh=1&limit=5", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/fleet expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var snap dock.FleetSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode fleet response: %v", err)
	}
	if !snap.OK || !snap.Available {
		t.Fatalf("expected OK=true Available=true, got %+v", snap)
	}
	if snap.ActiveCount != 1 || snap.TotalRuns24h != 2 || snap.TotalRuns7d != 2 {
		t.Fatalf("unexpected counts: active=%d r24=%d r7=%d", snap.ActiveCount, snap.TotalRuns24h, snap.TotalRuns7d)
	}
	if snap.SuccessRate != 100.0 || snap.AvgLatencySec != 20.0 || snap.FallbackCount != 1 {
		t.Fatalf("unexpected metrics: rate=%.1f lat=%.2f fb=%d", snap.SuccessRate, snap.AvgLatencySec, snap.FallbackCount)
	}
	if snap.ModelDistribution["Helium"] != 1 || snap.ModelDistribution["Neon"] != 1 || snap.ModelDistribution["Carbon"] != 0 {
		t.Fatalf("unexpected model distribution: %+v", snap.ModelDistribution)
	}
	if len(snap.ActiveBatches) != 1 || snap.ActiveBatches[0].BatchID != "batch-live" {
		t.Fatalf("unexpected active batches: %+v", snap.ActiveBatches)
	}
	if snap.MalformedLines != 1 {
		t.Fatalf("expected MalformedLines=1, got %d", snap.MalformedLines)
	}

	// 3. Overview includes geminiDockFleet when available
	ov := srv.BuildOverview()
	if ov.GeminiDockFleet == nil || !ov.GeminiDockFleet.Available || ov.GeminiDockFleet.ActiveCount != 1 {
		t.Fatalf("expected Overview.GeminiDockFleet populated, got %+v", ov.GeminiDockFleet)
	}
}
