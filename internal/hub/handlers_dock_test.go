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
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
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
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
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

	// 1. Missing state dir returns 200 OK with graceful idle snapshot
	missingDir := filepath.Join(t.TempDir(), "no-geminidock-yet")
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", "")
	t.Setenv("GEMINI_APP_STATE_DIR", missingDir)

	srv := NewServer(cfg, nil)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/geminidock/fleet", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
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
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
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

func TestGETRefreshSideEffectAuthAndPathGuards(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Dock.Enabled = true
	cfg.Dock.StateDir = t.TempDir()

	srv := NewServer(cfg, nil)
	h := srv.Handler()
	tok := srv.AuthToken()

	// 1. GET ?refresh=1 endpoints with subprocess/disk side-effects must reject unauthenticated requests with 401.
	for _, p := range []string{
		"/api/dock?refresh=1",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, p, nil, ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without token expected 401, got %d: %s", p, rec.Code, rec.Body.String())
		}
		recAuth := httptest.NewRecorder()
		h.ServeHTTP(recAuth, newLoopbackReq(http.MethodGet, p, nil, tok))
		if recAuth.Code != http.StatusOK {
			t.Fatalf("GET %s with token expected 200, got %d: %s", p, recAuth.Code, recAuth.Body.String())
		}
	}

	// 2. Traversal IDs on batch & task routes must return 400 Bad Request.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/dock/batches/..%2Fsecret"},
		{http.MethodGet, "/api/dock/batches/bad..id"},
		{http.MethodPost, "/api/dock/batches/bad..id/cancel"},
		{http.MethodGet, "/api/dock/tasks/bad..id"},
		{http.MethodPost, "/api/dock/tasks/bad..id/stop"},
		{http.MethodPost, "/api/dock/tasks/task_123/steer"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(tc.method, tc.path, []byte(`{}`), tok))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s expected 400, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. PUT /api/config must reject unsafe paths.profilesDir.
	for _, badDir := range []string{"/", "~", "/etc"} {
		body, _ := json.Marshal(map[string]any{
			"paths": map[string]any{"profilesDir": badDir},
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodPut, "/api/config", body, tok))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT /api/config with profilesDir=%q expected 400, got %d: %s", badDir, rec.Code, rec.Body.String())
		}
	}
}

func TestReadConversationLedgerRingBufferBound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conv_ledger.jsonl")
	var b bytes.Buffer
	for i := 1; i <= 120; i++ {
		b.WriteString(`{"conv_id":"c_` + strconv.Itoa(i) + `","task_id":"t_` + strconv.Itoa(i) + `","status":"done"}` + "\n")
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	items, total := readConversationLedger(path, 10)
	if total != 120 || len(items) != 10 {
		t.Fatalf("expected total=120 len=10, got total=%d len=%d", total, len(items))
	}
	if items[0].ConvID != "c_120" || items[9].ConvID != "c_111" {
		t.Fatalf("unexpected ring buffer order: first=%s last=%s", items[0].ConvID, items[9].ConvID)
	}
}

func TestDockModeEndpointAndDispatchBlockedErrors(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Dock.Enabled = true
	cfg.Dock.OffloadMode = config.DockOffloadAuto
	cfg.Dock.SlotOverflowPolicy = config.DockOverflowFallback
	cfg.Dock.MaxRunning = 15
	cfg.Dock.StateDir = t.TempDir()

	srv := NewServer(cfg, nil)
	h := srv.Handler()
	tok := srv.AuthToken()

	// 1. Unauthenticated POST /api/dock/mode -> 401
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/mode", []byte(`{"offloadMode":"off"}`), ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/dock/mode without token expected 401, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Invalid enum values -> 400
	for _, body := range []string{
		`{"offloadMode":"bogus"}`,
		`{"slotOverflowPolicy":"drop"}`,
		`{"maxRunning":0}`,
		`{"maxRunning":16}`,
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/mode", []byte(body), tok))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/dock/mode %s expected 400, got %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	// 3. Valid switch to off -> persists to disk, links enabled=false, updates snapshot & overview
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/mode", []byte(`{"offloadMode":"off","slotOverflowPolicy":"queue","maxRunning":8}`), tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/dock/mode off expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var modeResp struct {
		OK         bool              `json:"ok"`
		DockConfig config.DockConfig `json:"dockConfig"`
		Dock       dock.Snapshot     `json:"dock"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &modeResp); err != nil {
		t.Fatalf("decode mode response: %v", err)
	}
	if !modeResp.OK || modeResp.DockConfig.Enabled || modeResp.DockConfig.OffloadMode != config.DockOffloadOff ||
		modeResp.DockConfig.SlotOverflowPolicy != config.DockOverflowQueue || modeResp.DockConfig.MaxRunning != 8 {
		t.Fatalf("unexpected dockConfig after off: %+v", modeResp.DockConfig)
	}
	if modeResp.Dock.OffloadMode != dock.OffloadModeOff || modeResp.Dock.SlotOverflowPolicy != dock.OverflowPolicyQueue || modeResp.Dock.MaxRunning != 8 {
		t.Fatalf("unexpected dock snapshot after off: %+v", modeResp.Dock)
	}

	persisted, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if persisted.Dock.Enabled || persisted.Dock.OffloadMode != config.DockOffloadOff || persisted.Dock.MaxRunning != 8 {
		t.Fatalf("expected persisted dock config to match, got %+v", persisted.Dock)
	}

	// 4. Overview reflects updated dock offloadMode & maxRunning
	ov := srv.BuildOverview()
	if ov.Dock == nil || ov.Dock.OffloadMode != dock.OffloadModeOff || ov.Dock.MaxRunning != 8 {
		t.Fatalf("expected overview.Dock updated, got %+v", ov.Dock)
	}

	// 5. POST /api/dock/dispatch while off -> 409 Conflict with structured DispatchBlockedError fields
	workDir := t.TempDir()
	dispatchBody, _ := json.Marshal(map[string]any{
		"dir":       workDir,
		"briefText": "hello",
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/dispatch", dispatchBody, tok))
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/dock/dispatch while off expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
	var blockedResp struct {
		OK             bool   `json:"ok"`
		Code           int    `json:"code"`
		FallbackAction string `json:"fallback_action"`
		FallbackReason string `json:"fallback_reason"`
		Error          string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &blockedResp); err != nil {
		t.Fatalf("decode blocked dispatch response: %v", err)
	}
	if blockedResp.OK || blockedResp.Code != dock.ExitOffloadDisabled || blockedResp.FallbackAction != "native" || blockedResp.FallbackReason != "offload_disabled" {
		t.Fatalf("unexpected blocked dispatch payload: %+v", blockedResp)
	}

	// 6. POST /api/dock/batch while off -> 409 Conflict with structured DispatchBlockedError
	batchBody, _ := json.Marshal(dock.BatchSpec{
		Tasks: []dock.BatchTaskSpec{
			{Dir: workDir, Name: "item1", BriefText: "hello"},
		},
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/batch", batchBody, tok))
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/dock/batch while off expected 409, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. Switch to on + fallback + maxRunning=1 and saturate 1 slot -> 429 Too Many Requests
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/mode", []byte(`{"offloadMode":"on","slotOverflowPolicy":"fallback","maxRunning":1}`), tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/dock/mode on expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !srv.Config().Dock.Enabled || srv.Config().Dock.OffloadMode != config.DockOffloadOn {
		t.Fatalf("expected in-memory dock config enabled=true offloadMode=on, got %+v", srv.Config().Dock)
	}
	eng := srv.dockMgr.Engine()
	pool := eng.LoadPool()
	pool.Conversations["conv-busy-1"] = &dock.PoolEntry{
		MountDir: workDir,
		Status:   "busy",
		BusyPID:  os.Getpid(),
		TaskID:   "task-busy-1",
	}
	if err := eng.SavePool(pool); err != nil {
		t.Fatalf("SavePool: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/dispatch", dispatchBody, tok))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("POST /api/dock/dispatch with full slots expected 429, got %d: %s", rec.Code, rec.Body.String())
	}
	var slotsResp struct {
		OK             bool   `json:"ok"`
		Code           int    `json:"code"`
		FallbackAction string `json:"fallback_action"`
		FallbackReason string `json:"fallback_reason"`
		SlotsRunning   int    `json:"slots_running"`
		SlotsMax       int    `json:"slots_max"`
		SlotsAvailable int    `json:"slots_available"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &slotsResp); err != nil {
		t.Fatalf("decode slots_full response: %v", err)
	}
	if slotsResp.Code != dock.ExitSlotsFull || slotsResp.FallbackAction != "native_swarm" || slotsResp.SlotsRunning != 1 || slotsResp.SlotsMax != 1 || slotsResp.SlotsAvailable != 0 {
		t.Fatalf("unexpected slots_full payload: %+v", slotsResp)
	}

	// 8. Switch back to auto -> persists and syncs
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/dock/mode", []byte(`{"offloadMode":"auto"}`), tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/dock/mode auto expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if srv.Config().Dock.OffloadMode != config.DockOffloadAuto || !srv.Config().Dock.Enabled {
		t.Fatalf("expected auto+enabled, got %+v", srv.Config().Dock)
	}
}
