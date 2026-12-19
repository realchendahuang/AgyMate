package instances

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestValidateProfileNameReserved(t *testing.T) {
	for _, ro := range []string{"main", "ide"} {
		if err := ValidateProfileName(ro); !errors.Is(err, ErrReadOnlyLifecycle) {
			t.Fatalf("expected ErrReadOnlyLifecycle for %q, got %v", ro, err)
		}
	}
	for _, reserved := range []string{"all", "custom", "", "../escape", ".hidden"} {
		if err := ValidateProfileName(reserved); err == nil {
			t.Fatalf("expected error for reserved/invalid profile name %q", reserved)
		}
	}
	for _, okName := range []string{"work-1", "client.alpha", "p5"} {
		if err := ValidateProfileName(okName); err != nil {
			t.Fatalf("expected %q to be valid, got %v", okName, err)
		}
	}
}

func TestDiscoverAllSingleAndProfilesWithoutMeta(t *testing.T) {
	origLister := processLister
	processLister = func() []procEntry { return nil }
	t.Cleanup(func() { processLister = origLister })

	home := t.TempDir()
	t.Setenv("HOME", home)
	profilesDir := filepath.Join(home, "profiles")

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = profilesDir
	cfg.Paths.IDEAppPath = filepath.Join(home, "nonexistent-ide")

	// Empty setup should discover only main cleanly with neutral "Antigravity" label.
	got := DiscoverAll(cfg)
	if len(got) != 1 || got[0].ID != KindMain || got[0].Label != "Antigravity" {
		t.Fatalf("unexpected empty discovery result: %+v", got)
	}

	// Ensure MainAppPath exists in headless environments when verifying multi-slot profile discovery.
	if _, err := os.Stat(cfg.Paths.MainAppPath); err != nil {
		fakeApp := filepath.Join(home, "Antigravity")
		if err := os.WriteFile(fakeApp, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg.Paths.MainAppPath = fakeApp
	}

	// Profile directory containing only data/ (no profile.json) should still be discovered.
	if err := os.MkdirAll(filepath.Join(profilesDir, "team-b", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	got = DiscoverAll(cfg)
	if len(got) != 2 || got[1].ID != "team-b" || got[1].Kind != KindProfile {
		t.Fatalf("expected team-b profile discovered, got %+v", got)
	}
}

func TestExtractUserDataDirAndAdhocDiscovery(t *testing.T) {
	cases := map[string]string{
		`/Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir=/tmp/box1`:       `/tmp/box1`,
		`/usr/bin/antigravity --user-data-dir="/tmp/my box/data" --no-sandbox`:                     `/tmp/my box/data`,
		`/usr/bin/antigravity --user-data-dir='/tmp/single box'`:                                   `/tmp/single box`,
		`/Applications/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir=/tmp/chrome`: `/tmp/chrome`,
		`/Applications/Antigravity.app/Contents/MacOS/Antigravity`:                                 ``,
	}
	for cmd, want := range cases {
		if got := extractUserDataDir(cmd); got != want {
			t.Fatalf("extractUserDataDir(%q) = %q, want %q", cmd, got, want)
		}
	}

	knownData := t.TempDir()
	adhocData := filepath.Join(t.TempDir(), "Work Box")
	if err := os.MkdirAll(adhocData, 0o700); err != nil {
		t.Fatal(err)
	}
	procs := []procEntry{
		{PID: 101, Command: `/Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir=` + knownData},
		{PID: 102, Command: `/Applications/Antigravity.app/Contents/MacOS/Antigravity --type=renderer --user-data-dir=` + adhocData},
		{PID: 103, Command: `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir=` + adhocData},
		{PID: 104, Command: `/Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir="` + adhocData + `"`},
	}
	known := []Instance{{ID: "p1", Kind: KindProfile, UserDataDir: knownData}}
	extra := discoverAdhocInstances(procs, known, "/Applications/Antigravity.app")
	if len(extra) != 1 {
		t.Fatalf("expected 1 adhoc instance, got %+v", extra)
	}
	if extra[0].Kind != KindCustom || extra[0].ID != "custom-work-box" || extra[0].MainPID != 104 || !extra[0].ReadOnlyLifecycle {
		t.Fatalf("unexpected adhoc instance: %+v", extra[0])
	}
}

func TestAssignHubsByAncestryIDEAndAdhoc(t *testing.T) {
	procs := []procEntry{
		{PID: 71158, PPID: 1, Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity"},
		{PID: 71192, PPID: 71158, Command: "/Applications/Antigravity.app/Contents/Resources/bin/language_server --subclient_type hub"},
		{PID: 85134, PPID: 1, Command: "/Applications/Antigravity IDE.app/Contents/MacOS/Electron"},
		{PID: 85198, PPID: 85134, Command: "/Applications/Antigravity IDE.app/Contents/Frameworks/Antigravity IDE Helper (Plugin).app/Contents/MacOS/Antigravity IDE Helper (Plugin)"},
		{PID: 85255, PPID: 85198, Command: "/Users/example/.gemini/bin/agy --hub --hub-port=49656 --app_data_dir=antigravity"},
		{PID: 9000, PPID: 1, Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir=/tmp/work"},
		{PID: 9005, PPID: 9000, Command: "/Applications/Antigravity.app/Contents/Resources/bin/language_server --subclient_type hub"},
	}

	sharedHubs := []HubInfo{
		{PID: 85255, HTTPPort: 49656},
		{PID: 9005, HTTPPort: 50001},
		{PID: 71192, HTTPPort: 58606},
	}

	adhoc := []Instance{
		{ID: "custom-work", Kind: KindCustom, MainPID: 9000},
	}
	adhocPtrs := []*Instance{&adhoc[0]}

	mainHub, ideHub := assignHubsByAncestry(procs, sharedHubs, 71158, 85134, adhocPtrs)
	if ideHub == nil || ideHub.PID != 85255 || ideHub.HTTPPort != 49656 {
		t.Fatalf("expected IDE hub PID 85255, got %+v", ideHub)
	}
	if adhoc[0].Hub == nil || adhoc[0].Hub.PID != 9005 || adhoc[0].Hub.HTTPPort != 50001 {
		t.Fatalf("expected adhoc custom-work hub PID 9005, got %+v", adhoc[0].Hub)
	}
	if mainHub == nil || mainHub.PID != 71192 || mainHub.HTTPPort != 58606 {
		t.Fatalf("expected main hub PID 71192, got %+v", mainHub)
	}
}

func TestExtractEmailFromUserDataDirAppStorageAndVSCDB(t *testing.T) {
	// 1. app_storage.json priority
	dirApp := t.TempDir()
	appStorage := filepath.Join(dirApp, "app_storage.json")
	if err := os.WriteFile(appStorage, []byte(`{"agy.onboarding.lastLoginUsername":"alice@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := extractEmailFromUserDataDir(dirApp); got != "alice@example.com" {
		t.Fatalf("expected alice@example.com from app_storage.json, got %q", got)
	}

	// 2. state.vscdb fallback (ItemTable -> google.google-antigravity)
	dirDB := t.TempDir()
	dbDir := filepath.Join(dirDB, "User", "globalStorage")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "state.vscdb")
	con, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := con.Exec(`CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value TEXT)`); err != nil {
		con.Close()
		t.Fatal(err)
	}
	payload := `{"antigravity-storage":{"agy.onboarding.lastLoginUsername":"ide-user@example.com"}}`
	if _, err := con.Exec(`INSERT INTO ItemTable(key, value) VALUES ('google.google-antigravity', ?)`, payload); err != nil {
		con.Close()
		t.Fatal(err)
	}
	con.Close()

	if got := extractEmailFromUserDataDir(dirDB); got != "ide-user@example.com" {
		t.Fatalf("expected ide-user@example.com from state.vscdb, got %q", got)
	}
}

func TestDiscoverProfileSandboxAccountIgnoresAppStorageFallback(t *testing.T) {
	// Case 1: No sandbox token file, only app_storage.json (e.g. brand-new profile
	// whose UI wrote the leaked host account before local OAuth completed).
	pNoTok := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pNoTok, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pNoTok, "home", ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pNoTok, "data", "app_storage.json"),
		[]byte(`{"agy.onboarding.lastLoginUsername":"owner@gmail.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	instNoTok := discoverProfile(pNoTok, "fresh", "", nil)
	if instNoTok.Account != "owner@gmail.com" {
		t.Fatalf("expected fallback Account owner@gmail.com, got %q", instNoTok.Account)
	}
	if instNoTok.SandboxAccount != "" {
		t.Fatalf("SandboxAccount must stay empty when no sandbox token exists, got %q", instNoTok.SandboxAccount)
	}

	// Case 2: Sandbox token file exists alongside a poisoned app_storage.json.
	pWithTok := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pWithTok, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pWithTok, "home", ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pWithTok, "data", "app_storage.json"),
		[]byte(`{"agy.onboarding.lastLoginUsername":"owner@gmail.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pWithTok, "home", ".gemini", "jetski-standalone-oauth-token"),
		[]byte(`{"id_token_email":"sandbox@gmail.com","token":{"access_token":"at","refresh_token":"rt"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	instWithTok := discoverProfile(pWithTok, "box1", "", nil)
	if instWithTok.Account != "sandbox@gmail.com" || instWithTok.SandboxAccount != "sandbox@gmail.com" {
		t.Fatalf("expected both Account and SandboxAccount to be sandbox@gmail.com, got Account=%q SandboxAccount=%q",
			instWithTok.Account, instWithTok.SandboxAccount)
	}
}

func TestCountBrokenSymlinksSkipsTCCFolders(t *testing.T) {
	dir := t.TempDir()
	// Symlinks to non-existent TCC-protected folder names must not be stat'd or counted as broken on darwin.
	for _, name := range []string{"Desktop", "Documents", "Downloads"} {
		if err := os.Symlink(filepath.Join(dir, "missing-"+name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	// A regular broken symlink should still be counted.
	if err := os.Symlink(filepath.Join(dir, "missing-regular"), filepath.Join(dir, ".gitconfig")); err != nil {
		t.Fatal(err)
	}
	got := countBrokenSymlinks(dir)
	want := 1
	if runtime.GOOS != "darwin" {
		want = 4
	}
	if got != want {
		t.Fatalf("countBrokenSymlinks() = %d, want %d", got, want)
	}
}

func TestDiscoverProfileDevSyncDriftDiagnostics(t *testing.T) {
	origLister := processLister
	processLister = func() []procEntry { return nil }
	t.Cleanup(func() { processLister = origLister })

	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	for _, d := range []string{".ssh", ".config", "Code", "go"} {
		if err := os.MkdirAll(filepath.Join(hostHome, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")
	cfg.Paths.IDEAppPath = filepath.Join(hostHome, "no-ide")

	// Minimal profile with shadowed .config and missing .ssh / Code / go
	if _, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "minbox",
		LinksPolicy: SymlinkPolicyMinimal,
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(cfg.Paths.ProfilesDir, "minbox", "home", ".config"), 0o700)

	// None profile must report zero drift
	if _, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "nonebox",
		LinksPolicy: SymlinkPolicyNone,
	}); err != nil {
		t.Fatal(err)
	}

	findInst := func(id string) Instance {
		for _, iv := range DiscoverAll(cfg) {
			if iv.ID == id {
				return iv
			}
		}
		t.Fatalf("instance %q not discovered", id)
		return Instance{}
	}

	minInst := findInst("minbox")
	if minInst.SymlinkPolicy != SymlinkPolicyMinimal {
		t.Fatalf("expected SymlinkPolicy=minimal, got %q", minInst.SymlinkPolicy)
	}
	if !slices.Contains(minInst.ShadowedDevDirs, ".config") {
		t.Fatalf("expected .config in ShadowedDevDirs, got %v", minInst.ShadowedDevDirs)
	}
	for _, wantMissing := range []string{".ssh", "Code", "go"} {
		if !slices.Contains(minInst.MissingDevSymlinks, wantMissing) {
			t.Fatalf("expected %s in MissingDevSymlinks, got %v", wantMissing, minInst.MissingDevSymlinks)
		}
	}
	if minInst.EnvDriftCount != len(minInst.MissingDevSymlinks)+len(minInst.ShadowedDevDirs) || minInst.EnvDriftCount < 4 {
		t.Fatalf("unexpected EnvDriftCount=%d (missing=%v shadowed=%v)", minInst.EnvDriftCount, minInst.MissingDevSymlinks, minInst.ShadowedDevDirs)
	}

	noneInst := findInst("nonebox")
	if noneInst.SymlinkPolicy != SymlinkPolicyNone || noneInst.EnvDriftCount != 0 {
		t.Fatalf("none-policy profile should report 0 drift, got policy=%q drift=%d", noneInst.SymlinkPolicy, noneInst.EnvDriftCount)
	}

	// Upgrading minbox must eliminate all drift
	if _, err := UpgradeProfileLinks(cfg, "minbox"); err != nil {
		t.Fatalf("UpgradeProfileLinks(minbox) failed: %v", err)
	}
	minAfter := findInst("minbox")
	if minAfter.SymlinkPolicy != SymlinkPolicyFull || minAfter.EnvDriftCount != 0 || len(minAfter.MissingDevSymlinks) != 0 || len(minAfter.ShadowedDevDirs) != 0 {
		t.Fatalf("expected zero drift after upgrade, got policy=%q drift=%d missing=%v shadowed=%v",
			minAfter.SymlinkPolicy, minAfter.EnvDriftCount, minAfter.MissingDevSymlinks, minAfter.ShadowedDevDirs)
	}
}

func TestCountBrokenSymlinksIncludesLibrarySubdirsAndSkipsKeychains(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only Library subdirectory check")
	}
	dir := t.TempDir()
	libDir := filepath.Join(dir, "Library")
	if err := os.MkdirAll(libDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Broken Library/Android symlink should be counted.
	if err := os.Symlink(filepath.Join(dir, "missing-android"), filepath.Join(libDir, "Android")); err != nil {
		t.Fatal(err)
	}
	// Broken Library/Keychains symlink is tracked by HostKeychainLinked, not counted twice here.
	if err := os.Symlink(filepath.Join(dir, "missing-keychains"), filepath.Join(libDir, "Keychains")); err != nil {
		t.Fatal(err)
	}
	if got := countBrokenSymlinks(dir); got != 1 {
		t.Fatalf("countBrokenSymlinks() = %d, want 1", got)
	}
}

func TestFindProfilePIDSkipsRecycledRunPID(t *testing.T) {
	profileDir := t.TempDir()
	dataDir := filepath.Join(profileDir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "run.pid"), []byte("4242"), 0o600); err != nil {
		t.Fatal(err)
	}

	marker := "--user-data-dir=" + dataDir
	procs := []procEntry{
		// The auto-updater relaunched the main window and the OS recycled the stale PID.
		{PID: 4242, PPID: 1, Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity"},
		// The real sandbox window carries this profile's user-data-dir.
		{PID: 5151, PPID: 1, Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity " + marker},
	}
	if got := findProfilePID(profileDir, dataDir, procs); got != 5151 {
		t.Fatalf("expected real sandbox PID 5151, got %d", got)
	}

	// Without a matching user-data-dir process the stale run.pid must not be trusted.
	onlyStale := []procEntry{{PID: 4242, PPID: 1, Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity"}}
	if got := findProfilePID(profileDir, dataDir, onlyStale); got != 0 {
		t.Fatalf("expected stale run.pid to be ignored, got %d", got)
	}
}

func TestDiscoverProfileVersionStaleness(t *testing.T) {
	profileDir := t.TempDir()
	homeDir := filepath.Join(profileDir, "home")
	if err := os.MkdirAll(filepath.Join(homeDir, ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(profileDir, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "profile.json"),
		[]byte(`{"name":"box","symlink_policy":"none","last_app_version":"2.40.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Stopped profile recorded an older version -> pending sync.
	stopped := discoverProfileWithAppVersion(profileDir, "box", "", "2.41.1", nil)
	if !stopped.VersionStale || stopped.RuntimeStale {
		t.Fatalf("expected stopped VersionStale=true, got %+v", stopped)
	}
	if stopped.RecordedAppVersion != "2.40.0" || stopped.AppVersion != "2.41.1" {
		t.Fatalf("unexpected versions: recorded=%q app=%q", stopped.RecordedAppVersion, stopped.AppVersion)
	}

	// Running window still reports the old kernel through its live hub -> needs restart.
	daemonDir := filepath.Join(homeDir, ".gemini", "antigravity", "daemon")
	if err := os.MkdirAll(daemonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hubJSON := fmt.Sprintf(`{"pid":%d,"httpsPort":4443,"httpPort":4444,"lsVersion":"2.40.0","csrfToken":"tok"}`, os.Getpid())
	if err := os.WriteFile(filepath.Join(daemonDir, "hub_4444.json"), []byte(hubJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	running := discoverProfileWithAppVersion(profileDir, "box", "", "2.41.1", nil)
	if !running.Running || !running.RuntimeStale || running.VersionStale {
		t.Fatalf("expected running RuntimeStale=true, got %+v", running)
	}
	if running.RuntimeVersion != "2.40.0" {
		t.Fatalf("expected runtime version 2.40.0, got %q", running.RuntimeVersion)
	}

	// Same version on both sides is not stale.
	upToDate := discoverProfileWithAppVersion(profileDir, "box", "", "2.40.0", nil)
	if upToDate.VersionStale || upToDate.RuntimeStale {
		t.Fatalf("expected no staleness for matching versions, got %+v", upToDate)
	}
}
