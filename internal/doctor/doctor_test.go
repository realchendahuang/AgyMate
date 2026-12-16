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
	"sync/atomic"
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

func TestRunSidecarProxyRetriesOn401AfterHubTokenRotation(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, "hub.token")
	t.Setenv("AGYMATE_HUB_TOKEN", tokPath)
	t.Setenv("AGYMATE_CONFIG", filepath.Join(dir, "config.json"))
	if err := os.WriteFile(tokPath, []byte("rotated-hub-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var attempts atomic.Int32
	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if r.Header.Get("X-AgyMate-Token") != "rotated-hub-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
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
	attempts.Store(0)

	req, _ := http.NewRequest(http.MethodPost, proxyURL+"/api/cdp/sync", strings.NewReader(`{"retry":true}`))
	req.Header.Set("X-Sidecar-Token", "sidecar-secret")
	req.Header.Set("X-AgyMate-Token", "stale-webview-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected sidecar proxy 401 retry -> 200, got %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 upstream attempts (stale 401 + refreshed 200), got %d", got)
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

func TestHostHomeDirSandboxAndTestIsolation(t *testing.T) {
	// 1. Standard t.Setenv("HOME", t.TempDir()) must stay isolated even if
	// AGYMATE_HOST_HOME / REAL_HOME are present in the outer shell.
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("AGYMATE_HOST_HOME", "/outer/host/home")
	t.Setenv("REAL_HOME", "/outer/real/home")
	t.Setenv("AGYMATE_CONFIG", "")
	t.Setenv("AGYMATE_STATE", "")

	if got := config.HostHomeDir(); got != tmpHome {
		t.Fatalf("HostHomeDir() in normal temp HOME = %q, want %q", got, tmpHome)
	}
	if got := config.ExpandPath("~/.antigravity-profiles"); got != filepath.Join(tmpHome, ".antigravity-profiles") {
		t.Fatalf("ExpandPath() in normal temp HOME = %q", got)
	}

	// 2. Sandbox HOME under .../.antigravity-profiles/<name>/home uses AGYMATE_HOST_HOME.
	fakeHost := t.TempDir()
	altHost := t.TempDir()
	sandboxHome := filepath.Join(fakeHost, ".antigravity-profiles", "bloyere", "home")
	if err := os.MkdirAll(sandboxHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", sandboxHome)
	t.Setenv("AGYMATE_HOST_HOME", altHost)
	t.Setenv("REAL_HOME", "")

	if got := config.HostHomeDir(); got != altHost {
		t.Fatalf("HostHomeDir() with AGYMATE_HOST_HOME = %q, want %q", got, altHost)
	}
	if got := config.ConfigPath(); got != filepath.Join(altHost, ".config", "agymate", "config.json") {
		t.Fatalf("ConfigPath() under sandbox = %q", got)
	}
	if got := config.StatePath(); got != filepath.Join(altHost, ".local", "share", "agymate", "state.json") {
		t.Fatalf("StatePath() under sandbox = %q", got)
	}

	// 3. Sandbox HOME without env hints derives ancestor of .antigravity-profiles.
	t.Setenv("AGYMATE_HOST_HOME", "")
	t.Setenv("REAL_HOME", "")
	if got := config.HostHomeDir(); got != fakeHost {
		t.Fatalf("HostHomeDir() derived from .antigravity-profiles ancestor = %q, want %q", got, fakeHost)
	}

	// 4. Custom profilesDir layout (<root>/<name>/home + ../profile.json) with REAL_HOME.
	customProfDir := filepath.Join(t.TempDir(), "custom-slot")
	customHome := filepath.Join(customProfDir, "home")
	if err := os.MkdirAll(customHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customProfDir, "profile.json"), []byte(`{"name":"custom-slot"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", customHome)
	t.Setenv("AGYMATE_HOST_HOME", "")
	t.Setenv("REAL_HOME", altHost)
	if got := config.HostHomeDir(); got != altHost {
		t.Fatalf("HostHomeDir() for custom profile layout = %q, want %q", got, altHost)
	}
}

func TestBuildProfileDevSyncCheck(t *testing.T) {
	// Healthy full + explicit none => ok.
	okCheck := buildProfileDevSyncCheck([]instances.Instance{
		{ID: "p1", Kind: instances.KindProfile, SymlinkPolicy: instances.SymlinkPolicyFull},
		{ID: "p2", Kind: instances.KindProfile, SymlinkPolicy: instances.SymlinkPolicyNone, MissingDevSymlinks: []string{".ssh"}},
	})
	if okCheck.Status != "ok" || okCheck.Fixable {
		t.Fatalf("expected ok non-fixable check, got %+v", okCheck)
	}

	// Legacy minimal + missing symlinks + shadowed dirs => fixable warn.
	warnCheck := buildProfileDevSyncCheck([]instances.Instance{
		{
			ID:                 "bloyere",
			Kind:               instances.KindProfile,
			SymlinkPolicy:      instances.SymlinkPolicyMinimal,
			MissingDevSymlinks: []string{".ssh", ".bun", "Code", "Library/Android"},
			ShadowedDevDirs:    []string{".config", ".local", ".cache"},
			EnvDriftCount:      7,
		},
	})
	if warnCheck.Status != "warn" || !warnCheck.Fixable || warnCheck.FixAction != "heal_profiles" {
		t.Fatalf("expected fixable warn on profile_dev_sync, got %+v", warnCheck)
	}
	for _, want := range []string{"minimal", "bloyere", ".ssh", ".config", "upgrade-links"} {
		if !strings.Contains(warnCheck.Summary+" "+warnCheck.Detail, want) {
			t.Fatalf("expected %q in check output, got summary=%q detail=%q", want, warnCheck.Summary, warnCheck.Detail)
		}
	}

	// Missing shell HOME bridge alone must also trigger a fixable warn.
	bridgeWarn := buildProfileDevSyncCheck([]instances.Instance{
		{
			ID:                 "bloyere",
			Kind:               instances.KindProfile,
			SymlinkPolicy:      instances.SymlinkPolicyFull,
			ShellBridgeMissing: true,
		},
	})
	if bridgeWarn.Status != "warn" || !bridgeWarn.Fixable || !strings.Contains(bridgeWarn.Summary+" "+bridgeWarn.Detail, "Shell HOME 桥接") {
		t.Fatalf("expected fixable warn when ShellBridgeMissing=true, got %+v", bridgeWarn)
	}
}

func TestHealProfileForFixSafeUpgradesMinimalAndMigratesShadowedDir(t *testing.T) {
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	t.Setenv("AGYMATE_HOST_HOME", "")
	t.Setenv("REAL_HOME", "")

	// Seed host dev directories that full policy should link.
	if err := os.MkdirAll(filepath.Join(hostHome, ".config", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostHome, ".config", "demo", "host.txt"), []byte("host"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(hostHome, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")

	// Create a legacy minimal profile and plant an orphaned real .config dir inside it.
	if _, err := instances.CreateProfile(cfg, instances.CreateProfileOpts{
		Name:        "legacy",
		LinksPolicy: instances.SymlinkPolicyMinimal,
	}); err != nil {
		t.Fatalf("CreateProfile minimal failed: %v", err)
	}
	shadowedCfg := filepath.Join(cfg.Paths.ProfilesDir, "legacy", "home", ".config")
	if err := os.MkdirAll(shadowedCfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadowedCfg, "local.txt"), []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Discover should report minimal policy + drift (missing .ssh + shadowed .config).
	var found *instances.Instance
	for _, inst := range instances.DiscoverAll(cfg) {
		if inst.ID == "legacy" {
			cp := inst
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatal("expected discovered legacy profile")
	}
	beforeCheck := buildProfileDevSyncCheck([]instances.Instance{*found})
	if beforeCheck.Status != "warn" || !beforeCheck.Fixable {
		t.Fatalf("expected warn+fixable before heal, got %+v", beforeCheck)
	}

	// Execute healProfileForFixSafe (the exact path used by FixSafe).
	fixedMsg, skippedMsg, err := healProfileForFixSafe(cfg, *found)
	if err != nil {
		t.Fatalf("healProfileForFixSafe failed: %v", err)
	}
	if skippedMsg != "" || fixedMsg == "" {
		t.Fatalf("expected non-empty fixedMsg and empty skippedMsg, got fixed=%q skipped=%q", fixedMsg, skippedMsg)
	}
	if !strings.Contains(fixedMsg, "策略升级") || !strings.Contains(fixedMsg, "迁移实目录") {
		t.Fatalf("expected policy upgrade and migration details in fixedMsg, got %q", fixedMsg)
	}

	// Re-discover and confirm dev sync check is now green and Keychains is NOT linked.
	var after *instances.Instance
	for _, inst := range instances.DiscoverAll(cfg) {
		if inst.ID == "legacy" {
			cp := inst
			after = &cp
			break
		}
	}
	if after == nil {
		t.Fatal("expected legacy profile after heal")
	}
	if after.SymlinkPolicy != instances.SymlinkPolicyFull {
		t.Fatalf("expected upgraded policy full, got %q", after.SymlinkPolicy)
	}
	if after.HostKeychainLinked {
		t.Fatal("HostKeychainLinked must never become true after heal")
	}
	afterCheck := buildProfileDevSyncCheck([]instances.Instance{*after})
	if afterCheck.Status != "ok" {
		t.Fatalf("expected ok after heal, got %+v (drift=%d missing=%v shadowed=%v)",
			afterCheck, after.EnvDriftCount, after.MissingDevSymlinks, after.ShadowedDevDirs)
	}
}

func TestBuildProfileVersionCheck(t *testing.T) {
	profiles := []instances.Instance{
		{ID: "stopped-stale", VersionStale: true, AppVersion: "2.41.1", RecordedAppVersion: "2.40.0"},
		{ID: "running-stale", Running: true, RuntimeStale: true, AppVersion: "2.41.1", RuntimeVersion: "2.40.0"},
		{ID: "aligned", AppVersion: "2.41.1", RecordedAppVersion: "2.41.1"},
	}
	c, ok := buildProfileVersionCheck(profiles, "2.41.1")
	if !ok {
		t.Fatal("expected version check to be supported when installed version is known")
	}
	if c.Status != "warn" || !c.Fixable {
		t.Fatalf("expected fixable warn, got %+v", c)
	}
	if !strings.Contains(c.Summary, "2.41.1") ||
		!strings.Contains(c.Detail, "stopped-stale") ||
		!strings.Contains(c.Detail, "running-stale") {
		t.Fatalf("unexpected version check detail: summary=%q detail=%q", c.Summary, c.Detail)
	}

	aligned, ok := buildProfileVersionCheck([]instances.Instance{profiles[2]}, "2.41.1")
	if !ok || aligned.Status != "ok" {
		t.Fatalf("expected aligned profiles to pass, got %+v", aligned)
	}

	if _, ok := buildProfileVersionCheck(profiles, ""); ok {
		t.Fatal("expected version check to be skipped when the bundle version is unknown")
	}
}
