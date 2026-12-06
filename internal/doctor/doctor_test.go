package doctor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestEnsureAndCheckSidecarIn(t *testing.T) {
	home := t.TempDir()
	cli := "/Users/example/.local/bin/agymate"

	ok, _ := CheckSidecarIn(home, cli)
	if ok {
		t.Fatal("expected CheckSidecarIn to be false before registration")
	}

	writtenPath, err := EnsureSidecarIn(home, cli)
	if err != nil {
		t.Fatalf("EnsureSidecarIn error: %v", err)
	}
	if _, err := os.Stat(writtenPath); err != nil {
		t.Fatalf("expected %s to exist: %v", writtenPath, err)
	}
	if _, err := os.Stat(writtenPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no lingering .tmp file next to %s", writtenPath)
	}

	ok, detail := CheckSidecarIn(home, cli)
	if !ok {
		t.Fatalf("expected CheckSidecarIn=true after EnsureSidecarIn, got false (%s)", detail)
	}
}

func TestCheckPluginIn(t *testing.T) {
	home := t.TempDir()
	if ok, _ := CheckPluginIn(home); ok {
		t.Fatal("expected CheckPluginIn=false before plugin installation")
	}

	pluginDir := PluginPathIn(home)
	if err := os.MkdirAll(filepath.Join(pluginDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(`{"name":"agymate"}`), 0o644)
	_ = os.WriteFile(filepath.Join(pluginDir, "mcp_config.json"), []byte(`{"mcpServers":{"hub":{"command":"bash"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(pluginDir, "scripts", "run-mcp.sh"), []byte("#!/bin/sh\n"), 0o755)

	ok, detail := CheckPluginIn(home)
	if !ok {
		t.Fatalf("expected CheckPluginIn=true, got false (%s)", detail)
	}
}

func TestRenderSidecarOfflineHTML(t *testing.T) {
	htmlDoc := renderSidecarOfflineHTML("http://127.0.0.1:3778", errors.New("dial tcp 127.0.0.1:3778: connect: connection refused <tag>"))
	for _, want := range []string{
		"AgyMate Hub 尚未启动",
		"agymate service restart",
		"立即重试",
		"2500",
		"@media (prefers-color-scheme: light)",
		"/api/health",
		"&lt;tag&gt;",
	} {
		if !strings.Contains(htmlDoc, want) {
			t.Fatalf("expected offline sidecar HTML to contain %q", want)
		}
	}
}

func TestRunSidecarProxyForwardsAndInjectsHubToken(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, "hub.token")
	t.Setenv("AGYMATE_HUB_TOKEN", tokPath)
	t.Setenv("AGYMATE_CONFIG", filepath.Join(dir, "config.json"))
	if err := os.WriteFile(tokPath, []byte("hub-secret-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	gotTokenCh := make(chan string, 4)
	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTokenCh <- r.Header.Get("X-AgyMate-Token")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer mockHub.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()

	t.Setenv("ANTIGRAVITY_SIDECAR_WEB_PORT", port)
	t.Setenv("ANTIGRAVITY_SIDECAR_UI_TOKEN", "sidecar-secret")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunSidecarProxy(ctx, mockHub.URL)
	}()

	proxyURL := "http://127.0.0.1:" + port
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, gerr := http.Get(proxyURL + "/api/health")
		if gerr == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sidecar proxy did not start: %v", gerr)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Drain the GET /api/health token check (unauthenticated GET must NOT receive Hub token)
	if tok := <-gotTokenCh; tok != "" {
		t.Fatalf("expected unauthenticated GET /api/health not to receive X-AgyMate-Token, got %q", tok)
	}

	// 0. Authenticated GET with X-Sidecar-Token DOES inject Hub token
	getAuthReq, _ := http.NewRequest(http.MethodGet, proxyURL+"/api/config", nil)
	getAuthReq.Header.Set("X-Sidecar-Token", "sidecar-secret")
	getAuthResp, err := http.DefaultClient.Do(getAuthReq)
	if err != nil {
		t.Fatal(err)
	}
	getAuthResp.Body.Close()
	if tok := <-gotTokenCh; tok != "hub-secret-123" {
		t.Fatalf("expected authed GET /api/config to receive injected X-AgyMate-Token, got %q", tok)
	}

	// 1. Missing sidecar token must be rejected 401 before reaching Hub
	unauthReq, _ := http.NewRequest(http.MethodPost, proxyURL+"/api/cdp/sync", strings.NewReader(`{}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when X-Sidecar-Token missing, got %d", unauthResp.StatusCode)
	}

	// 2. Valid X-Sidecar-Token causes sidecar proxy to inject X-AgyMate-Token if absent
	okReq, _ := http.NewRequest(http.MethodPost, proxyURL+"/api/cdp/sync", strings.NewReader(`{}`))
	okReq.Header.Set("X-Sidecar-Token", "sidecar-secret")
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid X-Sidecar-Token, got %d", okResp.StatusCode)
	}
	if tok := <-gotTokenCh; tok != "hub-secret-123" {
		t.Fatalf("expected injected X-AgyMate-Token=hub-secret-123, got %q", tok)
	}

	// 3. Explicit X-AgyMate-Token from frontend is preserved
	fwdReq, _ := http.NewRequest(http.MethodPost, proxyURL+"/api/cdp/sync", strings.NewReader(`{}`))
	fwdReq.Header.Set("X-Sidecar-Token", "sidecar-secret")
	fwdReq.Header.Set("X-AgyMate-Token", "frontend-token-456")
	fwdResp, err := http.DefaultClient.Do(fwdReq)
	if err != nil {
		t.Fatal(err)
	}
	fwdResp.Body.Close()
	if tok := <-gotTokenCh; tok != "frontend-token-456" {
		t.Fatalf("expected forwarded X-AgyMate-Token=frontend-token-456, got %q", tok)
	}

	cancel()
	if perr := <-errCh; perr != nil {
		t.Fatalf("RunSidecarProxy returned error on cancel: %v", perr)
	}
}

func TestDescribeMissingCDP(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.CDP.Enabled = true
	cfg.CDP.WindowHUD = true
	cfg.CDP.ZhInject = true

	insts := []instances.Instance{
		{ID: "main", Kind: instances.KindMain, Running: true, CDPPort: 0},
		{ID: "p4", Kind: instances.KindProfile, Running: true, CDPPort: 64382},
		{ID: "cdh", Kind: instances.KindProfile, Running: true, CDPPort: 0},
		{ID: "p2", Kind: instances.KindProfile, Running: false, CDPPort: 0},
	}
	targets := []cdp.TargetStatus{{InstanceID: "p4", Port: 64382, ZhInjected: true, HUDActive: true}}

	missing, note := describeMissingCDP(cfg, insts, targets, true, true)
	if len(missing) != 2 || missing[0] != "main" || missing[1] != "cdh" {
		t.Fatalf("missing = %v, want [main cdh]", missing)
	}
	if !strings.Contains(note, "agymate launch") || !strings.Contains(note, "cdh") {
		t.Fatalf("expected actionable guidance for main & cdh, got %q", note)
	}

	// When CDP is disabled, no missing-CDP warning should be emitted.
	cfgOff := cfg
	cfgOff.CDP.Enabled = false
	if m2, n2 := describeMissingCDP(cfgOff, insts, targets, true, true); len(m2) != 0 || n2 != "" {
		t.Fatalf("expected empty result when CDP disabled, got %v / %q", m2, n2)
	}

	// When all running instances have CDP ports, missing list should be empty.
	allOK := []instances.Instance{
		{ID: "p4", Kind: instances.KindProfile, Running: true, CDPPort: 64382},
		{ID: "p2", Kind: instances.KindProfile, Running: false, CDPPort: 0},
	}
	if m3, n3 := describeMissingCDP(cfg, allOK, targets, true, true); len(m3) != 0 || n3 != "" {
		t.Fatalf("expected no missing CDP when all running instances have ports, got %v / %q", m3, n3)
	}
}

func TestRunChecksSurfacesAccountMismatch(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()

	insts := []instances.Instance{
		{
			ID:                 "cdh",
			Kind:               instances.KindProfile,
			Account:            "sandbox@gmail.com",
			SandboxAccount:     "sandbox@gmail.com",
			AccountMismatch:    "owner@gmail.com",
			AuthState:          "ok",
			Running:            true,
			HostKeychainLinked: true,
		},
	}

	rep := RunChecks(cfg, insts, nil)
	var oauthCheck, linkCheck *CheckResult
	for i := range rep.Checks {
		switch rep.Checks[i].ID {
		case "profile_oauth":
			oauthCheck = &rep.Checks[i]
		case "profile_symlinks":
			linkCheck = &rep.Checks[i]
		}
	}
	if oauthCheck == nil {
		t.Fatal("expected profile_oauth check in report")
	}
	if oauthCheck.Status != "warn" {
		t.Fatalf("expected profile_oauth status=warn on account mismatch, got %q (%s)", oauthCheck.Status, oauthCheck.Summary)
	}
	if !strings.Contains(oauthCheck.Summary, "串号") ||
		!strings.Contains(oauthCheck.Detail, "owner@gmail.com") ||
		!strings.Contains(oauthCheck.Detail, "sandbox@gmail.com") {
		t.Fatalf("expected mismatch details in profile_oauth check, got summary=%q detail=%q", oauthCheck.Summary, oauthCheck.Detail)
	}
	if linkCheck != nil && linkCheck.Status == "ok" {
		// On darwin HostKeychainLinked must flag warn; on non-darwin linkCheck only checks BrokenSymlinks.
		if strings.Contains(linkCheck.Summary, "宿主钥匙串") {
			t.Fatalf("expected profile_symlinks warn when HostKeychainLinked=true, got ok (%s)", linkCheck.Summary)
		}
	}
}

func TestSidecarRejectsDesktopAppExecutable(t *testing.T) {
	home := t.TempDir()
	desktopExe := "/Applications/AgyMate.app/Contents/MacOS/AgyMate"

	// EnsureSidecarIn must never write the desktop .app bundle into sidecar.json.
	p, err := EnsureSidecarIn(home, desktopExe)
	if err != nil {
		t.Fatalf("EnsureSidecarIn error: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "AgyMate.app") {
		t.Fatalf("sidecar.json must not contain AgyMate.app:\n%s", string(raw))
	}

	// CheckSidecarIn must flag an existing contaminated sidecar.json as invalid.
	badManifest := `{
  "command": "/Applications/AgyMate.app/Contents/MacOS/AgyMate",
  "args": ["sidecar-proxy"],
  "has_web_ui": true,
  "ui_config": {"views": [{"path": "/?mode=sidecar", "entrypoint": "SIDECAR_UI_ENTRYPOINT_AUX_PANE"}]}
}`
	if err := os.WriteFile(p, []byte(badManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, detail := CheckSidecarIn(home, "")
	if ok {
		t.Fatalf("expected CheckSidecarIn=false for desktop .app command, got ok (%s)", detail)
	}
	if !strings.Contains(detail, "桌面端") {
		t.Fatalf("expected detail to explain desktop app mismatch, got %q", detail)
	}
}
