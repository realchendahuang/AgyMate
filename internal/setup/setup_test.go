package setup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestSetupDryRunDoesNotWriteFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, ".config", "agymate", "config.json")
	tokPath := filepath.Join(home, ".config", "agymate", "hub.token")
	t.Setenv("AGYMATE_CONFIG", cfgPath)
	t.Setenv("AGYMATE_HUB_TOKEN", tokPath)
	t.Setenv("AGYMATE_STATE", filepath.Join(home, ".local", "share", "agymate", "state.json"))

	pluginFS := fstest.MapFS{
		"plugin.json":        &fstest.MapFile{Data: []byte(`{"name":"agymate"}`)},
		"mcp_config.json":    &fstest.MapFile{Data: []byte(`{"mcpServers":{"hub":{"command":"bash","args":["${PLUGIN_ROOT}/scripts/run-mcp.sh"]}}}`)},
		"scripts/run-mcp.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\nexec agymate mcp\n")},
	}

	rep := Run(context.Background(), Options{
		BinPath:             "/opt/homebrew/bin/agymate",
		DryRun:              true,
		NoMagpie:            true,
		AntigravityPluginFS: pluginFS,
		HomeDir:             home,
	})
	if !rep.OK || !rep.DryRun {
		t.Fatalf("expected OK dry-run report, got %+v", rep)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create %s", cfgPath)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "plugins", "agymate")); !os.IsNotExist(err) {
		t.Fatal("dry-run must not extract plugin files")
	}
}

func TestSetupInstallMigrateAndCleanUninstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, ".config", "agymate", "config.json")
	tokPath := filepath.Join(home, ".config", "agymate", "hub.token")
	statePath := filepath.Join(home, ".local", "share", "agymate", "state.json")
	t.Setenv("AGYMATE_CONFIG", cfgPath)
	t.Setenv("AGYMATE_HUB_TOKEN", tokPath)
	t.Setenv("AGYMATE_STATE", statePath)

	// Seed legacy config with bottom-right HUD position and custom field
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyCfg := `{"listenAddr":"127.0.0.1:4778","cdp":{"hudPosition":"bottom-right"},"pricing":{"currency":"CNY"}}`
	if err := os.WriteFile(cfgPath, []byte(legacyCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed existing third-party hook to verify non-destructive merge and uninstall
	hooksPath := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksPath, []byte(`{"third_party":{"Stop":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	pluginFS := fstest.MapFS{
		"plugin.json":        &fstest.MapFile{Data: []byte(`{"name":"agymate"}`)},
		"mcp_config.json":    &fstest.MapFile{Data: []byte(`{"mcpServers":{"hub":{"command":"bash","args":["${PLUGIN_ROOT}/scripts/run-mcp.sh"]}}}`)},
		"scripts/run-mcp.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\nexec agymate mcp\n")},
	}

	rep := Run(context.Background(), Options{
		BinPath:             "/opt/homebrew/bin/agymate",
		NoService:           true,
		NoMagpie:            true,
		NoWait:              true,
		AntigravityPluginFS: pluginFS,
		HomeDir:             home,
	})
	if !rep.OK {
		t.Fatalf("expected setup OK, got %+v", rep)
	}
	if rep.ListenAddr != "127.0.0.1:4778" {
		t.Fatalf("expected ListenAddr=127.0.0.1:4778, got %q", rep.ListenAddr)
	}

	// Verify migration preserves user's explicit bottom-right HUD position and currency.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.CDP.HUDPosition != "bottom-right" || cfg.Pricing.Currency != "CNY" {
		t.Fatalf("unexpected migrated config: cdp=%+v pricing=%+v", cfg.CDP, cfg.Pricing)
	}

	// Verify plugin, hooks, and sidecar were created
	pluginManifest := filepath.Join(home, ".gemini", "config", "plugins", "agymate", "plugin.json")
	if _, err := os.Stat(pluginManifest); err != nil {
		t.Fatalf("expected installed plugin manifest: %v", err)
	}
	sidecarManifest := filepath.Join(home, ".gemini", "config", "sidecars", "agymate", "sidecar.json")
	if _, err := os.Stat(sidecarManifest); err != nil {
		t.Fatalf("expected installed sidecar manifest: %v", err)
	}

	// Verify clean uninstall keeps third_party hooks and keeps config unless --purge
	uRep := Uninstall(context.Background(), UninstallOptions{
		NoService: true,
		PurgeData: false,
		HomeDir:   home,
	})
	if !uRep.OK {
		t.Fatalf("expected uninstall OK, got %+v", uRep)
	}
	rawHooks, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatalf("read hooks after uninstall: %v", err)
	}
	var hooksDoc map[string]any
	if err := json.Unmarshal(rawHooks, &hooksDoc); err != nil {
		t.Fatal(err)
	}
	if _, hasAgy := hooksDoc["agymate"]; hasAgy {
		t.Fatal("expected agymate hook to be removed by uninstall")
	}
	if _, hasThird := hooksDoc["third_party"]; !hasThird {
		t.Fatal("expected third_party hook to remain intact after uninstall")
	}
	if _, err := os.Stat(pluginManifest); !os.IsNotExist(err) {
		t.Fatal("expected plugin directory to be removed by uninstall")
	}
	if _, err := os.Stat(sidecarManifest); !os.IsNotExist(err) {
		t.Fatal("expected sidecar directory to be removed by uninstall")
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected config to be preserved without --purge: %v", err)
	}

	// Verify --purge removes config directory cleanly
	pRep := Uninstall(context.Background(), UninstallOptions{
		NoService: true,
		PurgeData: true,
		HomeDir:   home,
	})
	if !pRep.OK {
		t.Fatalf("expected purge uninstall OK, got %+v", pRep)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatal("expected config file to be removed with --purge")
	}
}

func TestResolveCLIBinRejectsDesktopApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")

	got := ResolveCLIBin("/Applications/AgyMate.app/Contents/MacOS/AgyMate")
	want := filepath.Join(home, ".local", "bin", "agymate")
	if got != want {
		t.Fatalf("expected ResolveCLIBin to reject desktop app and fall back to %q, got %q", want, got)
	}
}

func TestResolveHomeSandboxAndTestIsolation(t *testing.T) {
	fakeHost := t.TempDir()
	sandboxHome := filepath.Join(fakeHost, ".antigravity-profiles", "bloyere", "home")
	if err := os.MkdirAll(sandboxHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", sandboxHome)
	t.Setenv("AGYMATE_HOST_HOME", fakeHost)
	t.Setenv("REAL_HOME", "")

	got, err := resolveHome("")
	if err != nil || got != fakeHost {
		t.Fatalf("resolveHome(\"\") in sandbox = (%q, %v), want (%q, nil)", got, err, fakeHost)
	}
	override := t.TempDir()
	gotOverride, err := resolveHome(override)
	if err != nil || gotOverride != override {
		t.Fatalf("resolveHome(override) = (%q, %v), want (%q, nil)", gotOverride, err, override)
	}

	isoHome := t.TempDir()
	t.Setenv("HOME", isoHome)
	t.Setenv("AGYMATE_HOST_HOME", fakeHost)
	gotIso, err := resolveHome("")
	if err != nil || gotIso != isoHome {
		t.Fatalf("resolveHome(\"\") in isolated test = (%q, %v), want (%q, nil)", gotIso, err, isoHome)
	}
}

func TestCollectPurgeTargetsProtectsSharedParentDir(t *testing.T) {
	shared := t.TempDir()
	cfgPath := filepath.Join(shared, "custom-config.json")
	tokPath := filepath.Join(shared, "custom.token")
	stateDir := filepath.Join(shared, "agymate")
	statePath := filepath.Join(stateDir, "state.json")

	targets := collectPurgeTargets(filepath.Join(shared, "home"), cfgPath, tokPath, statePath)
	for _, tgt := range targets {
		if tgt == shared {
			t.Fatalf("purge targets must not include shared parent dir %q: %v", shared, targets)
		}
	}
	if len(targets) != 3 {
		t.Fatalf("expected [cfgFile, tokFile, agymateDir], got %v", targets)
	}
}

func TestStepConfigMigrateRejectsCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	tokPath := filepath.Join(dir, "hub.token")
	if err := os.WriteFile(cfgPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	step, _ := stepConfigMigrate(cfgPath, tokPath, false)
	if step.Status != "error" {
		t.Fatalf("expected error on corrupt config.json, got %+v", step)
	}
	raw, _ := os.ReadFile(cfgPath)
	if string(raw) != "{corrupt" {
		t.Fatalf("corrupt config.json must not be overwritten, got %q", string(raw))
	}
}

func TestUninstallSkipsHostServiceAndMagpieWhenIsolated(t *testing.T) {
	// Case 1: HOME overridden to a temp dir (without setting opts.HomeDir or --no-service).
	tmpHome := t.TempDir()
	sharedDir := t.TempDir()
	cfgPath := filepath.Join(sharedDir, "a.json")
	keepPath := filepath.Join(sharedDir, "keep.txt")
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepPath, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", tmpHome)
	t.Setenv("AGYMATE_CONFIG", cfgPath)
	t.Setenv("AGYMATE_STATE", filepath.Join(t.TempDir(), "state.json"))
	t.Setenv("AGYMATE_HUB_TOKEN", filepath.Join(t.TempDir(), "hub.token"))

	rep := Uninstall(context.Background(), UninstallOptions{PurgeData: true})
	if !rep.OK {
		t.Fatalf("expected isolated uninstall OK, got %+v", rep)
	}
	for _, st := range rep.Steps {
		if st.ID == "service" && st.Status != "skipped" {
			t.Fatalf("expected service step skipped under isolated HOME, got %+v", st)
		}
		if st.ID == "magpie" && strings.Contains(st.Summary, "plugin rm") {
			t.Fatalf("expected host magpie plugin rm skipped under isolated HOME, got %+v", st)
		}
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("expected isolated cfgPath deleted, stat err=%v", err)
	}
	if _, err := os.Stat(keepPath); err != nil {
		t.Fatalf("expected sibling keep.txt preserved, stat err=%v", err)
	}

	// Case 2: Only AGYMATE_CONFIG overridden (even if HOME matches real user home).
	realHome := realUserHome()
	if realHome != "" {
		t.Setenv("HOME", realHome)
		cfgPath2 := filepath.Join(sharedDir, "b.json")
		if err := os.WriteFile(cfgPath2, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGYMATE_CONFIG", cfgPath2)
		iso := detectEnvIsolation(realHome, "")
		if !iso.dataEnvIsolated || iso.homeIsolated {
			t.Fatalf("expected dataEnvIsolated=true homeIsolated=false, got %+v", iso)
		}
		rep2 := Uninstall(context.Background(), UninstallOptions{PurgeData: true})
		if !rep2.OK {
			t.Fatalf("expected data-isolated uninstall OK, got %+v", rep2)
		}
		for _, id := range []string{"service", "hooks", "sidecar", "plugin", "magpie"} {
			found := false
			for _, st := range rep2.Steps {
				if st.ID == id {
					found = true
					if st.Status != "skipped" {
						t.Fatalf("expected step %q skipped when only AGYMATE_CONFIG is isolated, got %+v", id, st)
					}
				}
			}
			if !found {
				t.Fatalf("expected step %q present in report", id)
			}
		}
	}
}

func TestDesktopCleanupTargets(t *testing.T) {
	home := t.TempDir()
	appsDir := filepath.Join(home, "Applications")
	agymateApp := filepath.Join(appsDir, "Antigravity (AgyMate).app")
	otherApp := filepath.Join(appsDir, "Antigravity (Other).app")
	for _, dir := range []string{
		filepath.Join(agymateApp, "Contents"),
		filepath.Join(otherApp, "Contents"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(agymateApp, "Contents", "Info.plist"), []byte(`<key>CFBundleIdentifier</key><string>io.agymate.launcher.main</string>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherApp, "Contents", "Info.plist"), []byte(`<key>CFBundleIdentifier</key><string>com.example.other</string>`), 0o644); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(home, "Library", "Logs", "agymate")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	launcherLog := filepath.Join(home, "Library", "Logs", "AgyMate-launcher.log")
	if err := os.WriteFile(launcherLog, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	targets := desktopCleanupTargets(home)
	joined := strings.Join(targets, "\n")
	if !strings.Contains(joined, agymateApp) {
		t.Fatalf("expected AgyMate launcher in targets: %v", targets)
	}
	if strings.Contains(joined, otherApp) {
		t.Fatalf("unrelated launcher must not be removed: %v", targets)
	}
	if !strings.Contains(joined, logDir) || !strings.Contains(joined, launcherLog) {
		t.Fatalf("expected logs in targets: %v", targets)
	}
}
