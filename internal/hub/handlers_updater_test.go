package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

func newLoopbackReq(method, target string, body []byte, token string) *http.Request {
	var r *http.Request
	if body != nil {
		r = httptest.NewRequest(method, target, bytes.NewReader(body))
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	r.Host = "127.0.0.1:3778"
	r.RemoteAddr = "127.0.0.1:54321"
	if token != "" {
		r.Header.Set("X-AgyMate-Token", token)
	}
	return r
}

func TestUpdaterHTTPRoutesAndAuth(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:3778"
	cfg.Colab.Enabled = false

	srv := NewServer(cfg, nil)

	diagCalls := 0
	currentState := updater.StateBlockedPermissions
	srv.updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		diagCalls++
		return updater.Status{
			Supported:         true,
			AppPath:           "/Applications/Antigravity.app",
			AppExists:         true,
			InstalledVersion:  "1.20.0",
			PendingExists:     true,
			PendingVersion:    "1.21.0",
			UpdateAvailable:   true,
			OwnershipMismatch: currentState == updater.StateBlockedPermissions,
			State:             currentState,
			FixCommand:        "sudo chown -R alice:staff /Applications/Antigravity.app",
		}
	}

	var gotInteractive bool
	srv.updaterFixPermsFn = func(_ context.Context, _ updater.Options, interactive bool) (updater.ActionResult, error) {
		gotInteractive = interactive
		currentState = updater.StatePendingReady
		return updater.ActionResult{
			Action:  "fix_permissions",
			OK:      true,
			Changed: true,
			Summary: "permissions fixed",
		}, nil
	}

	var gotApplyOpts updater.ApplyOptions
	srv.updaterApplyFn = func(_ context.Context, opts updater.ApplyOptions) (updater.ActionResult, error) {
		gotApplyOpts = opts
		currentState = updater.StateUpToDate
		return updater.ActionResult{
			Action:          "apply_update",
			OK:              true,
			DryRun:          opts.DryRun,
			Changed:         !opts.DryRun,
			PreviousVersion: "1.20.0",
			NewVersion:      "1.21.0",
			Summary:         "updated",
		}, nil
	}

	h := srv.Handler()

	// 1. GET /api/updater/status
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/updater/status", nil, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/updater/status expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var statusResp struct {
		OK      bool           `json:"ok"`
		Updater updater.Status `json:"updater"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !statusResp.OK || statusResp.Updater.State != updater.StateBlockedPermissions {
		t.Fatalf("unexpected status response: %+v", statusResp)
	}

	// 2. POST /api/updater/fix-permissions without token -> 401 (both via Handler and direct call)
	unauthReq := newLoopbackReq(http.MethodPost, "/api/updater/fix-permissions", []byte(`{}`), "")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, unauthReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	recDirect := httptest.NewRecorder()
	srv.handleUpdaterFixPermissions(recDirect, newLoopbackReq(http.MethodPost, "/api/updater/fix-permissions", []byte(`{}`), ""))
	if recDirect.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on direct handler call without token, got %d", recDirect.Code)
	}

	// 3. POST /api/updater/fix-permissions with token (default interactive=true)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/updater/fix-permissions", []byte(`{}`), srv.AuthToken()))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/updater/fix-permissions expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !gotInteractive {
		t.Fatalf("expected default interactive=true")
	}
	var fixResp struct {
		OK      bool                 `json:"ok"`
		Result  updater.ActionResult `json:"result"`
		Updater updater.Status       `json:"updater"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &fixResp); err != nil {
		t.Fatalf("decode fix resp: %v", err)
	}
	if !fixResp.OK || !fixResp.Result.OK || fixResp.Updater.State != updater.StatePendingReady {
		t.Fatalf("unexpected fix resp: %+v", fixResp)
	}

	// 4. POST /api/updater/apply without token -> 401
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/updater/apply", []byte(`{}`), ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token on apply, got %d", rec.Code)
	}

	// 5. POST /api/updater/apply with token and default options
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/updater/apply", []byte(`{}`), srv.AuthToken()))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/updater/apply expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotApplyOpts.DryRun || !gotApplyOpts.QuitRunning || !gotApplyOpts.Relaunch || !gotApplyOpts.AllowPrivilegePrompt || gotApplyOpts.Force {
		t.Fatalf("unexpected default ApplyOptions: %+v", gotApplyOpts)
	}
	var applyResp struct {
		OK      bool                 `json:"ok"`
		Result  updater.ActionResult `json:"result"`
		Updater updater.Status       `json:"updater"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &applyResp); err != nil {
		t.Fatalf("decode apply resp: %v", err)
	}
	if !applyResp.OK || applyResp.Result.NewVersion != "1.21.0" || applyResp.Updater.State != updater.StateUpToDate {
		t.Fatalf("unexpected apply resp: %+v", applyResp)
	}

	// 6. POST /api/updater/apply error propagation
	srv.updaterApplyFn = func(_ context.Context, _ updater.ApplyOptions) (updater.ActionResult, error) {
		return updater.ActionResult{Action: "apply_update", OK: false, Summary: "checksum failed"}, updater.ErrSHA512Mismatch
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLoopbackReq(http.MethodPost, "/api/updater/apply", []byte(`{"dryRun":true,"relaunch":false}`), srv.AuthToken()))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on SHA512 mismatch, got %d: %s", rec.Code, rec.Body.String())
	}
	if diagCalls < 4 {
		t.Fatalf("expected fresh diagnose after each action, got %d calls", diagCalls)
	}
}

func TestUpdaterAsyncLifecycle(t *testing.T) {
	isolateHubTestEnv(t)
	s := NewServer(config.DefaultConfig(), nil)
	gate := make(chan struct{})
	s.updaterApplyFn = func(ctx context.Context, _ updater.ApplyOptions) (updater.ActionResult, error) {
		select {
		case <-gate:
			return updater.ActionResult{}, updater.ErrSHA512Mismatch
		case <-ctx.Done():
			return updater.ActionResult{}, ctx.Err()
		}
	}
	h := s.Handler()
	post := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := newLoopbackReq(http.MethodPost, "/api/updater/"+path, []byte(`{"async":true}`), s.AuthToken())
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		h.ServeHTTP(rec, req.WithContext(ctx))
		return rec
	}
	r := post("apply")
	var ack struct{ Job updateJob }
	if r.Code != 202 || json.Unmarshal(r.Body.Bytes(), &ack) != nil || !ack.Job.Running || ack.Job.ID == "" {
		t.Fatal(r.Code, r.Body)
	}
	if dup := post("fix-permissions"); dup.Code != 409 {
		t.Error(dup.Code)
	}
	close(gate)
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLoopbackReq("GET", "/api/updater/job?id="+ack.Job.ID, nil, s.AuthToken()))
		var job updateJob
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &job) != nil {
			t.Fatal(rec.Code, rec.Body)
		}
		if !job.Running {
			if job.Error != updater.ErrSHA512Mismatch.Error() {
				t.Fatal(job)
			}
			return
		}
	}
	t.Fatal("missing update outcome")
}
