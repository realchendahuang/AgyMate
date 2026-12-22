package doctor

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestSidecarProxyRejectsNonLoopbackHostAndForeignOrigin(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	handler := newSidecarProxyHandler(upstream, "", "secret-sidecar-token")

	// 1. Foreign Host header -> 403
	req := httptest.NewRequest(http.MethodGet, "http://evil.com/api/overview", nil)
	req.Host = "evil.com"
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Host, got %d", rec.Code)
	}

	// 2. Non-loopback RemoteAddr -> 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17700/api/overview", nil)
	req.Host = "127.0.0.1:17700"
	req.RemoteAddr = "192.168.1.50:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback remote, got %d", rec.Code)
	}

	// 3. Foreign Origin -> 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17700/api/overview", nil)
	req.Host = "127.0.0.1:17700"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "https://attacker.example")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin, got %d", rec.Code)
	}

	// 4. Null Origin on /api/ without sidecar token -> 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17700/api/overview", nil)
	req.Host = "127.0.0.1:17700"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "null")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated Origin: null on /api/, got %d", rec.Code)
	}

	// 5. Loopback Host + antigravity:// Origin -> 200
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17700/api/overview", nil)
	req.Host = "127.0.0.1:17700"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "antigravity://sidecar")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed loopback+webview Origin, got %d", rec.Code)
	}
}

func TestSetEmbeddedPluginFSInstallsPluginAndMarksFixable(t *testing.T) {
	home := t.TempDir()
	profilesDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGYMATE_HOST_HOME", home)
	t.Setenv("REAL_HOME", home)

	profHome := filepath.Join(profilesDir, "p1", "home")
	if err := os.MkdirAll(profHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profilesDir, "p1", "profile.json"), []byte(`{"name":"p1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	mockFS := fstest.MapFS{
		"plugin.json":        &fstest.MapFile{Data: []byte(`{"name":"agymate","version":"0.9.0"}`)},
		"mcp_config.json":    &fstest.MapFile{Data: []byte(`{"mcpServers":{"hub":{"command":"bash","args":["scripts/run-mcp.sh"]}}}`)},
		"scripts/run-mcp.sh": &fstest.MapFile{Data: []byte("#!/usr/bin/env bash\nexec agymate mcp\n")},
	}
	SetEmbeddedPluginFS(mockFS)
	t.Cleanup(func() { SetEmbeddedPluginFS(nil) })

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = profilesDir

	if ok, _ := CheckPluginIn(home); ok {
		t.Fatal("expected plugin to be missing initially")
	}
	paths, err := EnsurePluginForProfiles(cfg, "/usr/local/bin/agymate")
	if err != nil {
		t.Fatalf("EnsurePluginForProfiles failed: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("expected 2 installed plugin paths (host + p1), got %v", paths)
	}
	if ok, detail := CheckPluginIn(home); !ok {
		t.Fatalf("expected host plugin to pass CheckPluginIn, got %s", detail)
	}
	if ok, detail := CheckPluginIn(profHome); !ok {
		t.Fatalf("expected profile plugin to pass CheckPluginIn, got %s", detail)
	}
}

func TestRunChecksSurfacesBrokenSymlinkNames(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()
	insts := []instances.Instance{
		{
			ID:                 "work",
			Kind:               instances.KindProfile,
			AuthState:          "ok",
			BrokenSymlinks:     2,
			BrokenSymlinkNames: []string{".foo", "Library/bar"},
		},
	}
	rep := RunChecks(cfg, insts, nil)
	var found *CheckResult
	for i := range rep.Checks {
		if rep.Checks[i].ID == "profile_symlinks" {
			found = &rep.Checks[i]
			break
		}
	}
	if found == nil {
		t.Fatal("expected profile_symlinks check")
	}
	if !strings.Contains(found.Detail, ".foo") || !strings.Contains(found.Detail, "Library/bar") {
		t.Fatalf("expected broken symlink names in check detail, got %q", found.Detail)
	}
}
