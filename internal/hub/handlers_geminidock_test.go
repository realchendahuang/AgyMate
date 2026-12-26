package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestGeminiDockControlPlaneRoutesAndAuth(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Colab.Enabled = false

	stateDir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", stateDir)
	_ = os.WriteFile(filepath.Join(stateDir, "guardian.json"), []byte(`{"pid":0,"state":"idle","mode":"balanced"}`), 0o644)

	srv := NewServer(cfg, nil)
	h := srv.Handler()
	tok := srv.AuthToken()

	// 1. Native guardian status
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/geminidock/guardian?refresh=1", nil, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/guardian expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var gResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &gResp); err != nil {
		t.Fatalf("decode guardian: %v", err)
	}
	if gResp["ok"] != true || gResp["guardian"] == nil {
		t.Fatalf("unexpected guardian response: %+v", gResp)
	}

	// 2. All POST endpoints reject missing token with 401
	postPaths := []string{
		"/api/geminidock/guardian/install",
		"/api/geminidock/guardian/uninstall",
		"/api/geminidock/guardian/mode",
		"/api/geminidock/guardian/approve-all",
		"/api/geminidock/gc",
		"/api/geminidock/nightshift/run",
		"/api/geminidock/tasks/task-1/cancel",
		"/api/geminidock/tasks/task-1/steer",
	}
	for _, p := range postPaths {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, p, []byte(`{}`), ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s without token expected 401, got %d", p, rec.Code)
		}
	}

	// 3. Guardian install / uninstall / mode / approve-all (native, dry-run safe)
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/geminidock/guardian/install", `{"dryRun":true}`},
		{"/api/geminidock/guardian/uninstall", `{"dryRun":true}`},
		{"/api/geminidock/guardian/mode", `{"mode":"strict"}`},
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, tc.path, []byte(tc.body), tok))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", tc.path, rec.Code, rec.Body.String())
		}
	}
	if runtime.GOOS == "darwin" {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/guardian/approve-all", []byte(`{"dryRun":true}`), tok))
		if rec.Code != http.StatusOK {
			t.Fatalf("guardian approve-all = %d: %s", rec.Code, rec.Body.String())
		}
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/guardian/mode", []byte(`{"mode":"evil;rm"}`), tok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid guardian mode expected 400, got %d", rec.Code)
	}

	// 4. GC defaults and validation
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/gc", []byte(`{}`), tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("gc defaults = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/gc", []byte(`{"maxAgeHours":-1}`), tok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("negative gc maxAgeHours expected 400, got %d", rec.Code)
	}

	// 5. Nightshift recipes & run
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/geminidock/nightshift/recipes", nil, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("nightshift recipes = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/nightshift/run", []byte(`{"recipe":"sidebar-gc","dryRun":true}`), tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("nightshift run = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/nightshift/run", []byte(`{"recipe":"../bad"}`), tok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid recipe expected 400, got %d", rec.Code)
	}

	// 6. Unknown task cancel/steer now returns 404 (legacy tasks must be migrated first)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/tasks/task_123/cancel", nil, tok))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task cancel expected 404, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/tasks/task_123/steer", []byte(`{"message":"focus on tests"}`), tok))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task steer expected 404, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/geminidock/tasks/task_123/steer", []byte(`{"message":"   "}`), tok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty steer message expected 400, got %d", rec.Code)
	}
}

func TestGeminiDockConversationsLedgerAndTraversalGuard(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Colab.Enabled = false

	stateDir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", stateDir)

	projDir := t.TempDir()
	goodTaskDir := filepath.Join(projDir, ".gemini-task", "20261226-100000")
	if err := os.MkdirAll(goodTaskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	longResult := strings.Repeat("A", 400) + "\nDONE\n"
	if err := os.WriteFile(filepath.Join(goodTaskDir, "result.md"), []byte(longResult), 0o644); err != nil {
		t.Fatal(err)
	}

	// Secret file outside .gemini-task and a symlink trying to escape.
	secretPath := filepath.Join(projDir, "secret.txt")
	_ = os.WriteFile(secretPath, []byte("TOP_SECRET_DATA"), 0o644)
	escapeTaskDir := filepath.Join(projDir, ".gemini-task", "escape-task")
	_ = os.MkdirAll(escapeTaskDir, 0o755)
	_ = os.Symlink(secretPath, filepath.Join(escapeTaskDir, "result.md"))

	ledgerLines := []string{
		`{"conv_id":"c_old","task_id":"20261226-100000","dir":` + mustJSONStr(projDir) + `,"created_at":"2026-12-26T10:00:00Z","finished_at":"2026-12-26T10:05:00Z","status":"done","model":"Neon","owned_by_geminidock":true}`,
		`{"conv_id":"c_trav","task_id":"../../etc","dir":` + mustJSONStr(projDir) + `,"status":"failed","owned_by_geminidock":true}`,
		`{"conv_id":"c_sym","task_id":"escape-task","dir":` + mustJSONStr(projDir) + `,"status":"done","owned_by_geminidock":false}`,
	}
	if err := os.WriteFile(filepath.Join(stateDir, "conv_ledger.jsonl"), []byte(strings.Join(ledgerLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(cfg, nil)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/geminidock/conversations", nil, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/conversations expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK            bool                     `json:"ok"`
		Total         int                      `json:"total"`
		Conversations []ConversationLedgerItem `json:"conversations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	if !resp.OK || resp.Total != 3 || len(resp.Conversations) != 3 {
		t.Fatalf("unexpected conversations count: %+v", resp)
	}
	// Reverse chronological order: c_sym first, c_trav second, c_old third.
	if resp.Conversations[0].ConvID != "c_sym" || resp.Conversations[0].ResultPreview != "" {
		t.Fatalf("symlink escape must yield empty preview, got %+v", resp.Conversations[0])
	}
	if resp.Conversations[1].ConvID != "c_trav" || resp.Conversations[1].ResultPreview != "" {
		t.Fatalf("path traversal must yield empty preview, got %+v", resp.Conversations[1])
	}
	if resp.Conversations[2].ConvID != "c_old" || len(resp.Conversations[2].ResultPreview) != 300 {
		t.Fatalf("expected 300-byte preview for c_old, got len=%d item=%+v", len(resp.Conversations[2].ResultPreview), resp.Conversations[2])
	}
}

func TestGeminiDockSkillsScan(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Colab.Enabled = false

	geminiDir := filepath.Join(t.TempDir(), "gemini-skills")
	agentsDir := filepath.Join(t.TempDir(), "agents-skills")
	targetReal := filepath.Join(t.TempDir(), "real-shared-skill")
	_ = os.MkdirAll(geminiDir, 0o755)
	_ = os.MkdirAll(agentsDir, 0o755)
	_ = os.MkdirAll(targetReal, 0o755)

	// 1. Visible skill (symlink in geminiDir + dir in agentsDir)
	_ = os.Symlink(targetReal, filepath.Join(geminiDir, "shared-skill"))
	_ = os.MkdirAll(filepath.Join(agentsDir, "shared-skill"), 0o755)
	// 2. Anti-recursion isolated skills (only in agentsDir)
	_ = os.MkdirAll(filepath.Join(agentsDir, "gemini-app"), 0o755)
	_ = os.MkdirAll(filepath.Join(agentsDir, "gswarm"), 0o755)
	// 3. Regular skill only in geminiDir
	_ = os.MkdirAll(filepath.Join(geminiDir, "pdf-helper"), 0o755)

	t.Setenv("AGYMATE_GEMINI_SKILLS_DIR", geminiDir)
	t.Setenv("AGYMATE_AGENTS_SKILLS_DIR", agentsDir)

	srv := NewServer(cfg, nil)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/geminidock/skills", nil, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/geminidock/skills expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK            bool             `json:"ok"`
		Total         int              `json:"total"`
		VisibleCount  int              `json:"visibleCount"`
		IsolatedCount int              `json:"isolatedCount"`
		Skills        []LocalSkillItem `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode skills: %v", err)
	}
	if !resp.OK || resp.Total != 4 || resp.VisibleCount != 2 || resp.IsolatedCount != 2 {
		t.Fatalf("unexpected skill counts: %+v", resp)
	}
	byName := make(map[string]LocalSkillItem, len(resp.Skills))
	for _, sk := range resp.Skills {
		byName[sk.Name] = sk
	}
	if !byName["gemini-app"].IsolatedAntiRecursion || byName["gemini-app"].VisibleInGeminiApp || !byName["gemini-app"].InAgentsDir {
		t.Fatalf("expected gemini-app isolatedAntiRecursion=true, got %+v", byName["gemini-app"])
	}
	if !byName["gswarm"].IsolatedAntiRecursion {
		t.Fatalf("expected gswarm isolatedAntiRecursion=true, got %+v", byName["gswarm"])
	}
	if !byName["shared-skill"].VisibleInGeminiApp || !byName["shared-skill"].InAgentsDir || byName["shared-skill"].TargetPath == "" {
		t.Fatalf("expected shared-skill visible with resolved symlink target, got %+v", byName["shared-skill"])
	}
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
