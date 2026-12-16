package instances

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func writeFakeAppBundle(t *testing.T, version string) string {
	t.Helper()
	appPath := filepath.Join(t.TempDir(), "Antigravity.app")
	infoDir := filepath.Join(appPath, "Contents")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleShortVersionString</key><string>%s</string>
</dict></plist>
`, version)
	if err := os.WriteFile(filepath.Join(infoDir, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return appPath
}

func TestSyncProfilesHealsStoppedAndUpdatesRecordedVersion(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("bundle version reads rely on PlistBuddy")
	}

	origLister := processLister
	processLister = func() []procEntry { return nil }
	t.Cleanup(func() { processLister = origLister })

	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(home, ".antigravity-profiles")
	cfg.Paths.MainAppPath = writeFakeAppBundle(t, "2.41.1")

	meta, err := CreateProfile(cfg, CreateProfileOpts{Name: "box", LinksPolicy: SymlinkPolicyNone})
	if err != nil {
		t.Fatalf("CreateProfile failed: %v", err)
	}
	_ = meta

	profileDir := filepath.Join(cfg.Paths.ProfilesDir, "box")
	// Simulate a profile last synced by the previous Electron build.
	if err := os.WriteFile(filepath.Join(profileDir, "profile.json"),
		[]byte(`{"name":"box","symlink_policy":"none","version":1,"last_app_version":"2.40.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(profileDir, "data", "Cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "stale.bin"), []byte("old-electron"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep := SyncProfiles(cfg, SyncOptions{})
	if rep.InstalledVersion != "2.41.1" {
		t.Fatalf("expected installed version 2.41.1, got %q", rep.InstalledVersion)
	}
	if rep.Checked != 1 || rep.Synced != 1 || len(rep.Errors) != 0 {
		t.Fatalf("unexpected sync report: %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Status != "synced" {
		t.Fatalf("expected one synced result, got %+v", rep.Results)
	}
	if dirExists(cacheDir) {
		t.Fatal("expected stale Cache directory to be purged")
	}
	updated := readProfileMeta(profileDir)
	if updated.LastAppVersion != "2.41.1" {
		t.Fatalf("expected profile version stamped 2.41.1, got %q", updated.LastAppVersion)
	}
	if updated.Name != "box" || updated.Version == 0 || updated.SymlinkPolicy != SymlinkPolicyNone {
		t.Fatalf("expected profile metadata preserved, got %+v", updated)
	}

	// Second pass is a no-op and must not purge anything again.
	rep2 := SyncProfiles(cfg, SyncOptions{})
	if rep2.UpToDate != 1 || rep2.Synced != 0 {
		t.Fatalf("expected idempotent second pass, got %+v", rep2)
	}
}

func TestSyncProfilesReportsRunningWindowNeedingRestart(t *testing.T) {
	origLister := processLister
	processLister = func() []procEntry { return nil }
	t.Cleanup(func() { processLister = origLister })

	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(home, ".antigravity-profiles")
	if runtime.GOOS == "darwin" {
		cfg.Paths.MainAppPath = writeFakeAppBundle(t, "2.41.1")
	}

	if _, err := CreateProfile(cfg, CreateProfileOpts{Name: "live", LinksPolicy: SymlinkPolicyNone}); err != nil {
		t.Fatalf("CreateProfile failed: %v", err)
	}
	profileDir := filepath.Join(cfg.Paths.ProfilesDir, "live")
	if err := os.WriteFile(filepath.Join(profileDir, "profile.json"),
		[]byte(`{"name":"live","symlink_policy":"none","version":1,"last_app_version":"2.40.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// A live hub owned by this test process makes discovery treat the profile as running.
	daemonDir := filepath.Join(profileDir, "home", ".gemini", "antigravity", "daemon")
	if err := os.MkdirAll(daemonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hubJSON := fmt.Sprintf(`{"pid":%d,"httpsPort":4443,"httpPort":4444,"lsVersion":"2.40.0","csrfToken":"tok"}`, os.Getpid())
	if err := os.WriteFile(filepath.Join(daemonDir, "hub_4444.json"), []byte(hubJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	rep := SyncProfiles(cfg, SyncOptions{})
	if len(rep.Results) != 1 {
		t.Fatalf("expected one result, got %+v", rep)
	}
	res := rep.Results[0]
	if res.Status != "running" || !res.NeedsRestart {
		t.Fatalf("expected running result with NeedsRestart=true, got %+v", res)
	}
	if len(rep.Errors) != 0 {
		t.Fatalf("running profile must not be reported as error: %v", rep.Errors)
	}
}
