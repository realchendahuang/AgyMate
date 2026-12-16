package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/colab"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/perks"
)

func TestPerksAndColabWorkbenchHandlers(t *testing.T) {
	cfg := config.DefaultConfig()
	srv := NewServer(cfg, nil)
	dir := t.TempDir()
	srv.perksMgr = perks.NewManagerWithPaths(filepath.Join(dir, "perks.json"), filepath.Join(dir, "key"))
	srv.colabWB = colab.NewWorkbench(srv.colabCollector, filepath.Join(dir, "colab"), nil)

	h := srv.Handler()
	tok := srv.AuthToken()

	// 1. GET /api/perks succeeds without mutating token.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/perks", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/perks status=%d body=%s", rec.Code, rec.Body.String())
	}
	var perksSnap perks.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &perksSnap); err != nil {
		t.Fatalf("unmarshal perks snapshot: %v", err)
	}
	if len(perksSnap.Perks) != 7 || len(perksSnap.ClaimSteps) != 4 {
		t.Fatalf("unexpected perks snapshot counts: perks=%d steps=%d", len(perksSnap.Perks), len(perksSnap.ClaimSteps))
	}

	// 2. POST /api/perks/checkin without token must be rejected with 401/403.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/perks/checkin", bytes.NewBufferString(`{"claimCurrentMonth":true}`))
	req.RemoteAddr = "127.0.0.1:50000"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("expected auth rejection on POST /api/perks/checkin without token, got %d", rec.Code)
	}

	// 3. POST /api/perks/checkin with valid token updates state.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/perks/checkin", bytes.NewBufferString(`{"claimCurrentMonth":true,"planTier":"ultra_20x"}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-AgyMate-Token", tok)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/perks/checkin with token failed: %d %s", rec.Code, rec.Body.String())
	}
	var checkResp struct {
		OK    bool           `json:"ok"`
		Perks perks.Snapshot `json:"perks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &checkResp); err != nil || !checkResp.OK || !checkResp.Perks.ROI.GCPClaimedThisMonth {
		t.Fatalf("unexpected checkin response: %s", rec.Body.String())
	}

	// 4. GET /api/colab/workbench returns presets and CLI status.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3778/api/colab/workbench", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/colab/workbench failed: %d %s", rec.Code, rec.Body.String())
	}
	var wbSnap colab.WorkbenchSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &wbSnap); err != nil {
		t.Fatalf("unmarshal workbench: %v", err)
	}
	if len(wbSnap.Presets) < 4 {
		t.Fatalf("expected curated GGUF presets, got %d", len(wbSnap.Presets))
	}

	// 5. POST /api/colab/deploy rejects invalid repo and port 8080 cleanly.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3778/api/colab/deploy", bytes.NewBufferString(`{"repo":"unsloth/Qwen3-0.6B-GGUF","remotePort":8080}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-AgyMate-Token", tok)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for VM port 8080, got %d %s", rec.Code, rec.Body.String())
	}
}
