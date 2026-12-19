package instances

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestExtractAccountInfoV229JSON(t *testing.T) {
	dir := t.TempDir()
	gemDir := filepath.Join(dir, "home", ".gemini")
	if err := os.MkdirAll(gemDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tok := map[string]any{
		"auth_method":    "oauth",
		"id_token_email": "box1@example.com",
		"token": map[string]any{
			"access_token":  "ya29.short",
			"refresh_token": "1//persistent",
			"expiry":        time.Now().Add(-48 * time.Hour).Format(time.RFC3339), // short-lived access token already expired
		},
	}
	b, _ := json.Marshal(tok)
	if err := os.WriteFile(filepath.Join(gemDir, "jetski-standalone-oauth-token"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	info := ExtractAccountInfo(dir)
	if info.Email != "box1@example.com" {
		t.Fatalf("expected email box1@example.com, got %q", info.Email)
	}
	if !info.HasToken || !info.HasRefreshToken {
		t.Fatalf("expected HasToken=true and HasRefreshToken=true, got %+v", info)
	}
}

func TestExtractAccountInfoLegacyJWT(t *testing.T) {
	dir := t.TempDir()
	gemDir := filepath.Join(dir, "home", ".gemini")
	_ = os.MkdirAll(gemDir, 0o700)

	claims, _ := json.Marshal(map[string]any{
		"email": "legacy@example.com",
		"exp":   time.Now().Add(2 * time.Hour).Unix(),
	})
	jwt := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(claims) + ".sig"
	_ = os.WriteFile(filepath.Join(gemDir, "jetski-standalone-oauth-token"), []byte(jwt), 0o600)

	info := ExtractAccountInfo(dir)
	if info.Email != "legacy@example.com" || !info.HasToken || info.HasRefreshToken {
		t.Fatalf("unexpected legacy info: %+v", info)
	}
}

func TestExtractAccountInfoUnifiedV241PreferredOverLegacy(t *testing.T) {
	dir := t.TempDir()
	gemDir := filepath.Join(dir, "home", ".gemini")
	if err := os.MkdirAll(gemDir, 0o700); err != nil {
		t.Fatal(err)
	}

	legacyTok, _ := json.Marshal(map[string]any{
		"auth_method":    "oauth",
		"id_token_email": "old-sandbox@example.com",
		"token": map[string]any{
			"access_token":  "ya29.old",
			"refresh_token": "1//old",
			"expiry":        time.Now().Add(-72 * time.Hour).Format(time.RFC3339),
		},
	})
	unifiedTok, _ := json.Marshal(map[string]any{
		"auth_method":    "oauth",
		"unified":        true,
		"id_token_email": "new-unified@example.com",
		"token": map[string]any{
			"access_token":  "ya29.new",
			"refresh_token": "1//new",
			"expiry":        time.Now().Add(time.Hour).Format(time.RFC3339),
		},
	})
	legacyPath := filepath.Join(gemDir, "jetski-standalone-oauth-token")
	unifiedPath := filepath.Join(gemDir, "jetski-standalone-oauth-token-unified")
	if err := os.WriteFile(legacyPath, legacyTok, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unifiedPath, unifiedTok, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemDir, "antigravity-unified-session"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Even if the legacy file has a newer mtime, the unified session marker wins.
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(legacyPath, future, future)

	info := ExtractAccountInfo(dir)
	if info.Email != "new-unified@example.com" || !info.HasToken || !info.HasRefreshToken {
		t.Fatalf("expected unified account info, got %+v", info)
	}
}

func TestValidateProfileNameBlocksMainAndIDE(t *testing.T) {
	for _, bad := range []string{"main", "ide", "../escape", "a b", ""} {
		if err := ValidateProfileName(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	for _, good := range []string{"p1", "p2", "work-01", "dev.box"} {
		if err := ValidateProfileName(good); err != nil {
			t.Fatalf("expected valid for %q: %v", good, err)
		}
	}
}

func TestHealHomeSymlinksRepairsBrokenTarget(t *testing.T) {
	realHome := t.TempDir()
	profHome := t.TempDir()

	// Create real target file and broken symlink pointing elsewhere
	realZsh := filepath.Join(realHome, ".zshrc")
	_ = os.WriteFile(realZsh, []byte("# zsh\n"), 0o600)
	brokenDst := filepath.Join(profHome, ".zshrc")
	_ = os.Symlink("/Users/deleted-user/.zshrc", brokenDst)

	danglingDst := filepath.Join(profHome, ".nonexistent")
	_ = os.Symlink("/Users/deleted-user/.nonexistent", danglingDst)

	repaired, removed := healHomeSymlinks(realHome, profHome, "none")
	if len(repaired) != 1 || repaired[0] != ".zshrc" {
		t.Fatalf("expected [.zshrc] repaired, got %v", repaired)
	}
	if len(removed) != 1 || removed[0] != ".nonexistent" {
		t.Fatalf("expected [.nonexistent] removed, got %v", removed)
	}
	target, err := os.Readlink(brokenDst)
	if err != nil || target != realZsh {
		t.Fatalf("expected repaired symlink -> %s, got %s (%v)", realZsh, target, err)
	}
}

func TestHealHomeSymlinksRemovesHostKeychainLink(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS keychain isolation only applies on darwin")
	}
	realHome := t.TempDir()
	profHome := t.TempDir()

	hostKC := filepath.Join(realHome, "Library", "Keychains")
	if err := os.MkdirAll(hostKC, 0o700); err != nil {
		t.Fatal(err)
	}
	profLib := filepath.Join(profHome, "Library")
	if err := os.MkdirAll(profLib, 0o700); err != nil {
		t.Fatal(err)
	}
	profKC := filepath.Join(profLib, "Keychains")
	if err := os.Symlink(hostKC, profKC); err != nil {
		t.Fatal(err)
	}
	if !hostKeychainLinked(profHome) {
		t.Fatal("expected hostKeychainLinked to be true before heal")
	}

	repaired, removed := healHomeSymlinks(realHome, profHome, "none")
	if len(repaired) != 0 {
		t.Fatalf("expected no repairs, got %v", repaired)
	}
	if len(removed) != 1 || removed[0] != "Library/Keychains" {
		t.Fatalf("expected [Library/Keychains] removed, got %v", removed)
	}
	if _, err := os.Lstat(profKC); !os.IsNotExist(err) {
		t.Fatalf("expected keychain link removed, lstat err=%v", err)
	}
	if hostKeychainLinked(profHome) {
		t.Fatal("hostKeychainLinked must be false after heal")
	}
}

func TestHealHomeSymlinksDoesNotCreateKeychainLink(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS keychain isolation only applies on darwin")
	}
	realHome := t.TempDir()
	profHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(realHome, "Library", "Keychains"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(profHome, 0o700); err != nil {
		t.Fatal(err)
	}

	healHomeSymlinks(realHome, profHome, "full")
	if _, err := os.Lstat(filepath.Join(profHome, "Library", "Keychains")); !os.IsNotExist(err) {
		t.Fatalf("heal must never link the host keychain into the sandbox, lstat err=%v", err)
	}
}

func TestCreateAndDeleteProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(home, "profiles")

	// Protected & unsafe names must fail DeleteProfile
	for _, blocked := range []string{"main", "ide", "../escape", "nonexistent"} {
		if err := DeleteProfile(cfg, blocked, false); err == nil {
			t.Fatalf("expected DeleteProfile(%q) error, got nil", blocked)
		}
	}

	meta, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "work",
		Description: "Work Account",
		LinksPolicy: "none",
	})
	if err != nil {
		t.Fatalf("CreateProfile error: %v", err)
	}
	if meta.Name != "work" {
		t.Fatalf("expected meta.Name=work, got %q", meta.Name)
	}

	profileDir := filepath.Join(cfg.Paths.ProfilesDir, "work")
	if !dirExists(profileDir) {
		t.Fatalf("expected %s to exist after CreateProfile", profileDir)
	}

	got := DiscoverAll(cfg)
	found := false
	for _, inst := range got {
		if inst.ID == "work" {
			found = true
			if inst.Label != "Work Account" {
				t.Fatalf("expected label 'Work Account' from meta.Description, got %q", inst.Label)
			}
			if inst.PrimaryGeminiDir != filepath.Join(profileDir, "home", ".gemini", "antigravity") {
				t.Fatalf("unexpected PrimaryGeminiDir: %s", inst.PrimaryGeminiDir)
			}
		}
	}
	if !found {
		t.Fatalf("expected created profile work to be discovered: %+v", got)
	}

	if err := DeleteProfile(cfg, "work", false); err != nil {
		t.Fatalf("DeleteProfile(work) failed: %v", err)
	}
	if dirExists(profileDir) {
		t.Fatalf("expected %s removed after DeleteProfile", profileDir)
	}
}

func TestBuildProfileLaunchArgs(t *testing.T) {
	ws := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")

	cfg := config.DefaultConfig()
	cfg.CDP.Enabled = true
	cfg.CDP.WindowHUD = true
	cfg.CDP.ZhInject = true

	// On darwin, isolated profiles must pass --use-mock-keychain so Chromium/Electron
	// os_crypt never triggers macOS "找不到用于储存“Chrome”的钥匙串" prompts when
	// ~/Library/Keychains is omitted for Antigravity >= 2.36 sandbox isolation.
	darwinArgs, err := buildProfileLaunchArgsForOS(cfg, dataDir, ws, "darwin")
	if err != nil {
		t.Fatalf("buildProfileLaunchArgsForOS(darwin) failed: %v", err)
	}
	wantDarwin := []string{"--user-data-dir=" + dataDir, "--use-mock-keychain", "--remote-debugging-port=0", ws}
	if len(darwinArgs) != len(wantDarwin) {
		t.Fatalf("darwin: expected %d args %v, got %v", len(wantDarwin), wantDarwin, darwinArgs)
	}
	for i := range wantDarwin {
		if darwinArgs[i] != wantDarwin[i] {
			t.Fatalf("darwin arg[%d]: want %q, got %q", i, wantDarwin[i], darwinArgs[i])
		}
	}

	// Non-darwin platforms must not pass --use-mock-keychain
	linuxArgs, err := buildProfileLaunchArgsForOS(cfg, dataDir, ws, "linux")
	if err != nil {
		t.Fatalf("buildProfileLaunchArgsForOS(linux) failed: %v", err)
	}
	wantLinux := []string{"--user-data-dir=" + dataDir, "--remote-debugging-port=0", ws}
	if len(linuxArgs) != len(wantLinux) {
		t.Fatalf("linux: expected %d args %v, got %v", len(wantLinux), wantLinux, linuxArgs)
	}
	for i := range wantLinux {
		if linuxArgs[i] != wantLinux[i] {
			t.Fatalf("linux arg[%d]: want %q, got %q", i, wantLinux[i], linuxArgs[i])
		}
	}

	// Only ZhInject enabled should still append CDP ephemeral port
	cfg.CDP.WindowHUD = false
	cfg.CDP.ZhInject = true
	args, err := buildProfileLaunchArgs(cfg, dataDir, "")
	if err != nil {
		t.Fatalf("buildProfileLaunchArgs(zh-only) failed: %v", err)
	}
	wantZh := []string{"--user-data-dir=" + dataDir, "--remote-debugging-port=0"}
	if runtime.GOOS == "darwin" {
		wantZh = []string{"--user-data-dir=" + dataDir, "--use-mock-keychain", "--remote-debugging-port=0"}
	}
	if len(args) != len(wantZh) || args[len(args)-1] != "--remote-debugging-port=0" {
		t.Fatalf("expected %v when ZhInject=true, got %v", wantZh, args)
	}

	// CDP disabled should omit --remote-debugging-port=0 (keeping --use-mock-keychain on darwin)
	cfg.CDP.Enabled = false
	args, err = buildProfileLaunchArgs(cfg, dataDir, "")
	if err != nil {
		t.Fatalf("buildProfileLaunchArgs(cdp-off) failed: %v", err)
	}
	wantOff := []string{"--user-data-dir=" + dataDir}
	if runtime.GOOS == "darwin" {
		wantOff = []string{"--user-data-dir=" + dataDir, "--use-mock-keychain"}
	}
	if len(args) != len(wantOff) || args[0] != "--user-data-dir="+dataDir {
		t.Fatalf("expected %v when CDP disabled, got %v", wantOff, args)
	}

	// Non-existent workspace must return error
	if _, err := buildProfileLaunchArgs(cfg, dataDir, filepath.Join(ws, "does-not-exist")); err == nil {
		t.Fatalf("expected error for missing workspace directory")
	}
}

func TestIsForbiddenSyncItemGuardsIsolationBoundaries(t *testing.T) {
	forbidden := []string{
		"", ".", "..", "../escape", "/etc/passwd",
		".gemini", ".gemini/antigravity", ".gemini/config/config.json",
		".antigravity-profiles", ".antigravity-profiles/foo",
		"data", "data/SingletonLock",
		"Library", "library",
		"Library/Keychains", "library/keychains", "Library/Keychains/login.keychain-db",
		"Library/Application Support", "Library/Application Support/Antigravity",
		"Library/Caches", "Library/Logs", "Library/Preferences",
		"Library/Cookies", "Library/HTTPStorages", "Library/Containers", "Library/Group Containers",
	}
	for _, item := range forbidden {
		if !isForbiddenSyncItem(item) {
			t.Fatalf("expected isForbiddenSyncItem(%q) == true", item)
		}
	}

	allowed := []string{
		".ssh", ".config", ".local", ".cache", "Code", "go", ".bun", ".cargo",
		".pi", ".cua-driver", ".claude", ".codex",
		"Library/Android", "Library/Python", "Library/Java", "Library/pnpm",
	}
	for _, item := range allowed {
		if isForbiddenSyncItem(item) {
			t.Fatalf("expected isForbiddenSyncItem(%q) == false", item)
		}
	}
}

func TestResolveHostHomeSafety(t *testing.T) {
	hostDir := t.TempDir()
	otherHost := t.TempDir()
	unrelatedTmp := t.TempDir()

	// Normal home or unit test t.TempDir() must NEVER be overridden by AGYMATE_HOST_HOME / REAL_HOME.
	if got := resolveHostHomeFrom(unrelatedTmp, otherHost, hostDir); got != filepath.Clean(unrelatedTmp) {
		t.Fatalf("unrelated temp HOME must stay untouched: got %q, want %q", got, unrelatedTmp)
	}

	// Inside a sandbox profile home, AGYMATE_HOST_HOME / REAL_HOME resolves back to host home.
	sandboxHome := filepath.Join(hostDir, ".antigravity-profiles", "bloyere", "home")
	if got := resolveHostHomeFrom(sandboxHome, hostDir, otherHost); got != filepath.Clean(hostDir) {
		t.Fatalf("expected AGYMATE_HOST_HOME %q, got %q", hostDir, got)
	}
	if got := resolveHostHomeFrom(sandboxHome, "", otherHost); got != filepath.Clean(otherHost) {
		t.Fatalf("expected REAL_HOME fallback %q, got %q", otherHost, got)
	}
	// Without env vars, derive parent host dir from <host>/.antigravity-profiles/<name>/home.
	if got := resolveHostHomeFrom(sandboxHome, "", ""); got != filepath.Clean(hostDir) {
		t.Fatalf("expected derived host home %q, got %q", hostDir, got)
	}
}

func TestCreateProfileDefaultsToFullPolicyAndSyncsDevToolchains(t *testing.T) {
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)

	// Populate host dev toolchains & isolation-sensitive dirs
	for _, d := range []string{
		".ssh", ".config", ".local", ".cache", "Code", "go", ".bun", ".cargo",
		".pi", ".cua-driver",
		filepath.Join(".gemini", "config", "skills", "host-skill"),
		filepath.Join("Library", "Keychains"),
		filepath.Join("Library", "Application Support", "Antigravity"),
		filepath.Join("Library", "Android", "sdk"),
		filepath.Join("Library", "Python"),
		filepath.Join("Library", "pnpm"),
	} {
		if err := os.MkdirAll(filepath.Join(hostHome, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostHome, ".zshrc"), []byte("# zsh\n"), 0o600)
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "GEMINI.md"), []byte("# rules\n"), 0o600)
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "AGENTS.md"), []byte("# agents\n"), 0o600)
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "config.json"), []byte(`{"userSettings":{"theme":"dark","remoteControlHostname":"host"}}`), 0o600)

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")

	meta, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "devbox",
		Description: "Dev Box",
		InheritFrom: "host",
	})
	if err != nil {
		t.Fatalf("CreateProfile failed: %v", err)
	}
	if meta.SymlinkPolicy != SymlinkPolicyFull {
		t.Fatalf("expected default SymlinkPolicy=%q, got %q", SymlinkPolicyFull, meta.SymlinkPolicy)
	}

	profHome := filepath.Join(cfg.Paths.ProfilesDir, "devbox", "home")

	// Core dev dirs must be symlinked to host
	for _, rel := range []string{".zshrc", ".ssh", ".config", ".local", ".cache", "Code", "go", ".bun", ".cargo", ".pi", ".cua-driver"} {
		dst := filepath.Join(profHome, rel)
		fi, err := os.Lstat(dst)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be symlinked, err=%v", rel, err)
		}
		target, _ := os.Readlink(dst)
		if target != filepath.Join(hostHome, rel) {
			t.Fatalf("expected %s -> %s, got %s", rel, filepath.Join(hostHome, rel), target)
		}
	}

	// Host-absent items must NOT become dangling symlinks
	if _, err := os.Lstat(filepath.Join(profHome, ".orbstack")); !os.IsNotExist(err) {
		t.Fatalf("expected absent host item .orbstack not to be linked, err=%v", err)
	}

	// Hard isolation: .gemini must be a real dir, never a symlink
	gemInfo, err := os.Lstat(filepath.Join(profHome, ".gemini"))
	if err != nil || !gemInfo.IsDir() || gemInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf(".gemini must stay an isolated real directory, info=%v err=%v", gemInfo, err)
	}

	// Shared .gemini/config assets must be linked while config.json remains isolated
	for _, item := range []string{"GEMINI.md", "AGENTS.md", "skills"} {
		fi, err := os.Lstat(filepath.Join(profHome, ".gemini", "config", item))
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected .gemini/config/%s to be symlinked, err=%v", item, err)
		}
	}
	cfgInfo, err := os.Lstat(filepath.Join(profHome, ".gemini", "config", "config.json"))
	if err != nil || cfgInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected .gemini/config/config.json to be an isolated real file, err=%v", err)
	}

	if runtime.GOOS == "darwin" {
		// Safe macOS Library SDK subdirs must be symlinked
		for _, rel := range []string{"Library/Android", "Library/Python", "Library/pnpm"} {
			dst := filepath.Join(profHome, filepath.FromSlash(rel))
			fi, err := os.Lstat(dst)
			if err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("expected %s symlink on darwin, err=%v", rel, err)
			}
		}
		// Library root and Keychains / Application Support must NEVER be linked
		libInfo, err := os.Lstat(filepath.Join(profHome, "Library"))
		if err != nil || libInfo.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("Library root must remain a real dir, err=%v", err)
		}
		for _, blocked := range []string{"Library/Keychains", "Library/Application Support"} {
			if _, err := os.Lstat(filepath.Join(profHome, filepath.FromSlash(blocked))); !os.IsNotExist(err) {
				t.Fatalf("%s must never be linked into sandbox, err=%v", blocked, err)
			}
		}
	}
}

func TestUpgradeProfileLinksMigratesShadowedDirsSafely(t *testing.T) {
	origLister := processLister
	processLister = func() []procEntry { return nil }
	t.Cleanup(func() { processLister = origLister })

	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)

	// Host setup
	for _, d := range []string{
		".ssh", ".config", ".cache", "Code", "go", ".pi",
		filepath.Join(".gemini", "config", "skills", "host-skill"),
		filepath.Join("Library", "Keychains"),
		filepath.Join("Library", "Android", "sdk"),
		filepath.Join("Library", "pnpm"),
	} {
		if err := os.MkdirAll(filepath.Join(hostHome, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "GEMINI.md"), []byte("host-gemini"), 0o600)
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "AGENTS.md"), []byte("host-agents"), 0o600)
	_ = os.WriteFile(filepath.Join(hostHome, ".gemini", "config", "skills", "host-skill", "SKILL.md"), []byte("host"), 0o600)

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")

	// Create legacy minimal profile
	if _, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "legacy",
		LinksPolicy: SymlinkPolicyMinimal,
	}); err != nil {
		t.Fatal(err)
	}

	profDir := filepath.Join(cfg.Paths.ProfilesDir, "legacy")
	profHome := filepath.Join(profDir, "home")

	// 1. Empty shadowed dir (.cache)
	_ = os.MkdirAll(filepath.Join(profHome, ".cache"), 0o700)
	// 2. Non-empty shadowed dirs (.config, go, and Library/pnpm on darwin)
	_ = os.MkdirAll(filepath.Join(profHome, ".config", "tool"), 0o700)
	_ = os.WriteFile(filepath.Join(profHome, ".config", "tool", "custom.toml"), []byte("secret-local=1\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(profHome, "go", "bin"), 0o700)
	_ = os.WriteFile(filepath.Join(profHome, "go", "bin", "mytool"), []byte("bin"), 0o700)
	if runtime.GOOS == "darwin" {
		_ = os.MkdirAll(filepath.Join(profHome, "Library", "pnpm"), 0o700)
		_ = os.WriteFile(filepath.Join(profHome, "Library", "pnpm", "store.txt"), []byte("pnpm-local"), 0o600)
		// Poisoned host keychain symlink that must be removed
		_ = os.Symlink(filepath.Join(hostHome, "Library", "Keychains"), filepath.Join(profHome, "Library", "Keychains"))
	}

	// 3. Profile-specific .gemini state and real skills dir with a local-only skill
	_ = os.WriteFile(filepath.Join(profHome, ".gemini", "jetski-standalone-oauth-token"), []byte(`{"id_token_email":"sandbox@example.com"}`), 0o600)
	_ = os.WriteFile(filepath.Join(profHome, ".gemini", "config", "config.json"), []byte(`{"profileOnly":true}`), 0o600)
	_ = os.WriteFile(filepath.Join(profHome, ".gemini", "config", "hooks.json"), []byte(`{"hooks":[]}`), 0o600)
	// Replace symlinked skills from CreateProfile with a real dir containing a local-only skill
	_ = os.Remove(filepath.Join(profHome, ".gemini", "config", "skills"))
	_ = os.MkdirAll(filepath.Join(profHome, ".gemini", "config", "skills", "local-only-skill"), 0o700)
	_ = os.WriteFile(filepath.Join(profHome, ".gemini", "config", "skills", "local-only-skill", "SKILL.md"), []byte("local"), 0o600)

	rep, err := UpgradeProfileLinks(cfg, "legacy")
	if err != nil {
		t.Fatalf("UpgradeProfileLinks failed: %v", err)
	}
	if rep.PolicyBefore != SymlinkPolicyMinimal || rep.PolicyAfter != SymlinkPolicyFull || !rep.PolicyUpgraded {
		t.Fatalf("expected minimal -> full upgrade, got before=%q after=%q upgraded=%v", rep.PolicyBefore, rep.PolicyAfter, rep.PolicyUpgraded)
	}
	if rep.BackupDir == "" || !dirExists(rep.BackupDir) {
		t.Fatalf("expected non-empty BackupDir to exist, got %q", rep.BackupDir)
	}

	// Empty .cache should be migrated directly without leaving a backup copy
	for _, migratedItem := range []string{".cache", ".config", "go"} {
		if !slices.Contains(rep.SymlinksMigrated, migratedItem) {
			t.Fatalf("expected %s in SymlinksMigrated, got %v", migratedItem, rep.SymlinksMigrated)
		}
		fi, err := os.Lstat(filepath.Join(profHome, migratedItem))
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to become a symlink, err=%v", migratedItem, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(rep.BackupDir, ".cache")); !os.IsNotExist(err) {
		t.Fatalf("empty dir .cache should not need a backup entry, err=%v", err)
	}

	// Non-empty files must be preserved byte-for-byte in BackupDir
	if raw, err := os.ReadFile(filepath.Join(rep.BackupDir, ".config", "tool", "custom.toml")); err != nil || string(raw) != "secret-local=1\n" {
		t.Fatalf("backup .config file missing or altered: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(rep.BackupDir, "go", "bin", "mytool")); err != nil || string(raw) != "bin" {
		t.Fatalf("backup go/bin/mytool missing or altered: %q err=%v", string(raw), err)
	}

	// Missing dev items (.ssh, Code, .pi) must now be symlinked
	for _, added := range []string{".ssh", "Code", ".pi"} {
		fi, err := os.Lstat(filepath.Join(profHome, added))
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s symlinked after upgrade, err=%v", added, err)
		}
	}

	// .gemini isolation & skills merge
	if raw, err := os.ReadFile(filepath.Join(profHome, ".gemini", "jetski-standalone-oauth-token")); err != nil || !strings.Contains(string(raw), "sandbox@example.com") {
		t.Fatalf("sandbox oauth token must stay untouched: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(profHome, ".gemini", "config", "config.json")); err != nil || string(raw) != `{"profileOnly":true}` {
		t.Fatalf("profile config.json must stay untouched: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(profHome, ".gemini", "config", "skills", "local-only-skill", "SKILL.md")); err != nil || string(raw) != "local" {
		t.Fatalf("profile local-only skill must be preserved: %q err=%v", string(raw), err)
	}
	hostSkillDst := filepath.Join(profHome, ".gemini", "config", "skills", "host-skill")
	if fi, err := os.Lstat(hostSkillDst); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("host-skill should be merged as symlink inside real skills dir, err=%v", err)
	}

	if runtime.GOOS == "darwin" {
		if !slices.Contains(rep.SymlinksRemoved, "Library/Keychains") {
			t.Fatalf("expected Library/Keychains removed, got %v", rep.SymlinksRemoved)
		}
		if hostKeychainLinked(profHome) {
			t.Fatal("hostKeychainLinked must be false after upgrade")
		}
		if raw, err := os.ReadFile(filepath.Join(rep.BackupDir, "Library", "pnpm", "store.txt")); err != nil || string(raw) != "pnpm-local" {
			t.Fatalf("backup Library/pnpm file missing: %q err=%v", string(raw), err)
		}
		if fi, err := os.Lstat(filepath.Join(profHome, "Library", "Android")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected Library/Android symlinked on darwin, err=%v", err)
		}
	}

	// Second call must be idempotent: no further migrations or new backups
	rep2, err := UpgradeProfileLinks(cfg, "legacy")
	if err != nil {
		t.Fatalf("second UpgradeProfileLinks failed: %v", err)
	}
	if rep2.PolicyUpgraded || len(rep2.SymlinksMigrated) != 0 || rep2.BackupDir != "" {
		t.Fatalf("expected idempotent second upgrade, got %+v", rep2)
	}
}

func TestUpgradeProfileLinksRunningInstancePreservesLocks(t *testing.T) {
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	_ = os.MkdirAll(filepath.Join(hostHome, ".ssh"), 0o700)
	_ = os.MkdirAll(filepath.Join(hostHome, ".config"), 0o700)

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")
	if _, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "active",
		LinksPolicy: SymlinkPolicyMinimal,
	}); err != nil {
		t.Fatal(err)
	}

	profDir := filepath.Join(cfg.Paths.ProfilesDir, "active")
	dataDir := filepath.Join(profDir, "data")
	profHome := filepath.Join(profDir, "home")
	_ = os.MkdirAll(filepath.Join(profHome, ".config"), 0o700)
	_ = os.WriteFile(filepath.Join(profHome, ".config", "state.txt"), []byte("ok"), 0o600)
	lockPath := filepath.Join(dataDir, "SingletonLock")
	_ = os.WriteFile(lockPath, []byte("lock"), 0o600)
	cacheDir := filepath.Join(dataDir, "GPUCache")
	_ = os.MkdirAll(cacheDir, 0o700)

	resolvedData, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		resolvedData = dataDir
	}
	origLister := processLister
	processLister = func() []procEntry {
		return []procEntry{{
			PID:     42424,
			PPID:    1,
			Command: "/Applications/Antigravity.app/Contents/MacOS/Antigravity --user-data-dir=" + resolvedData,
		}}
	}
	t.Cleanup(func() { processLister = origLister })

	rep, err := UpgradeProfileLinks(cfg, "active")
	if err != nil {
		t.Fatalf("UpgradeProfileLinks(running) failed: %v", err)
	}
	if !rep.SkippedRunning {
		t.Fatal("expected SkippedRunning=true for running profile")
	}
	if !fileExists(lockPath) || !dirExists(cacheDir) {
		t.Fatal("running profile locks and caches must NOT be removed")
	}
	if !rep.PolicyUpgraded || rep.PolicyAfter != SymlinkPolicyFull {
		t.Fatalf("expected policy upgraded to full even while running, got %+v", rep)
	}
	if fi, err := os.Lstat(filepath.Join(profHome, ".ssh")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected .ssh linked on running profile, err=%v", err)
	}
	if fi, err := os.Lstat(filepath.Join(profHome, ".config")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected .config atomically migrated on running profile, err=%v", err)
	}
}

func TestBuildProfileEnvVersionGatingAndOSBoundaries(t *testing.T) {
	// Version gate matrix
	for ver, want := range map[string]bool{
		"1.99.0":       true,
		"2.33.0":       true,
		"2.35.9":       true,
		"v2.35.0-beta": true,
		"2.36.0":       false,
		"2.38.0":       false,
		"3.0.0":        false,
		"":             false,
		"unknown":      false,
	} {
		if got := shouldInjectLegacySSHEnv(ver); got != want {
			t.Fatalf("shouldInjectLegacySSHEnv(%q) = %v, want %v", ver, got, want)
		}
	}

	realHome := t.TempDir()
	sandboxHome := t.TempDir()
	for _, d := range []string{
		".config", filepath.Join(".local", "share"), ".cache",
		"go", ".cargo", ".rustup", ".bun",
		filepath.Join("Library", "Android", "sdk"),
	} {
		if err := os.MkdirAll(filepath.Join(realHome, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	baseEnv := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/stale/home",
		"ELECTRON_RUN_AS_NODE=1",
		"SSH_CONNECTION=1.2.3.4 1 2 3",
		"SSH_CLIENT=1.2.3.4 1 2",
		"GOPATH=/custom/gopath",
	}

	envToMap := func(env []string) map[string]string {
		m := make(map[string]string, len(env))
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			m[k] = v
		}
		return m
	}

	// 1. Darwin >= 2.36: NO fake SSH_CONNECTION/SSH_CLIENT, YES AGYMATE_HOST_HOME/REAL_HOME + darwin XDG/SDK envs
	darwinNew := envToMap(buildProfileEnvForOS(sandboxHome, realHome, "2.38.0", "darwin", baseEnv))
	if darwinNew["HOME"] != sandboxHome {
		t.Fatalf("HOME = %q, want %q", darwinNew["HOME"], sandboxHome)
	}
	if darwinNew["AGYMATE_HOST_HOME"] != realHome || darwinNew["REAL_HOME"] != realHome {
		t.Fatalf("expected host home envs=%q, got AGYMATE_HOST_HOME=%q REAL_HOME=%q", realHome, darwinNew["AGYMATE_HOST_HOME"], darwinNew["REAL_HOME"])
	}
	if _, ok := darwinNew["SSH_CONNECTION"]; ok {
		t.Fatalf("Antigravity >= 2.36 must NOT spoof SSH_CONNECTION, got %q", darwinNew["SSH_CONNECTION"])
	}
	if _, ok := darwinNew["SSH_CLIENT"]; ok {
		t.Fatalf("Antigravity >= 2.36 must NOT spoof SSH_CLIENT, got %q", darwinNew["SSH_CLIENT"])
	}
	if _, ok := darwinNew["ELECTRON_RUN_AS_NODE"]; ok {
		t.Fatal("ELECTRON_RUN_AS_NODE must be stripped")
	}
	if darwinNew["GOPATH"] != "/custom/gopath" {
		t.Fatalf("explicit GOPATH must be preserved, got %q", darwinNew["GOPATH"])
	}
	if darwinNew["XDG_CONFIG_HOME"] != filepath.Join(realHome, ".config") ||
		darwinNew["XDG_DATA_HOME"] != filepath.Join(realHome, ".local", "share") ||
		darwinNew["XDG_CACHE_HOME"] != filepath.Join(realHome, ".cache") ||
		darwinNew["ANDROID_HOME"] != filepath.Join(realHome, "Library", "Android", "sdk") ||
		darwinNew["BUN_INSTALL"] != filepath.Join(realHome, ".bun") {
		t.Fatalf("missing expected darwin toolchain envs: %+v", darwinNew)
	}

	// 2. Darwin < 2.36: legacy SSH env injected
	darwinOld := envToMap(buildProfileEnvForOS(sandboxHome, realHome, "2.35.0", "darwin", baseEnv))
	if darwinOld["SSH_CONNECTION"] == "" || darwinOld["SSH_CLIENT"] == "" {
		t.Fatalf("Antigravity < 2.36 should inject legacy SSH vars, got %+v", darwinOld)
	}

	// 3. Darwin unknown version: NO fake SSH env
	darwinUnknown := envToMap(buildProfileEnvForOS(sandboxHome, realHome, "", "darwin", baseEnv))
	if _, ok := darwinUnknown["SSH_CONNECTION"]; ok {
		t.Fatal("unknown version must NOT spoof SSH_CONNECTION")
	}

	// 4. Linux >= 2.36: NEVER set XDG_CONFIG_HOME / XDG_DATA_HOME / XDG_CACHE_HOME (keeps defaultUserDataDirs isolated)
	linuxEnv := envToMap(buildProfileEnvForOS(sandboxHome, realHome, "2.38.0", "linux", baseEnv))
	if linuxEnv["HOME"] != sandboxHome || linuxEnv["AGYMATE_HOST_HOME"] != realHome || linuxEnv["REAL_HOME"] != realHome {
		t.Fatalf("unexpected linux base envs: %+v", linuxEnv)
	}
	for _, forbidden := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "SSH_CONNECTION", "SSH_CLIENT"} {
		if _, ok := linuxEnv[forbidden]; ok {
			t.Fatalf("linux profile env must NOT inject %s", forbidden)
		}
	}

	// 5. Windows: isolated USERPROFILE/APPDATA/LOCALAPPDATA, no XDG/SSH
	winEnv := envToMap(buildProfileEnvForOS(sandboxHome, realHome, "2.38.0", "windows", baseEnv))
	if winEnv["USERPROFILE"] != sandboxHome ||
		winEnv["APPDATA"] != filepath.Join(sandboxHome, "AppData", "Roaming") ||
		winEnv["LOCALAPPDATA"] != filepath.Join(sandboxHome, "AppData", "Local") {
		t.Fatalf("unexpected windows sandbox envs: %+v", winEnv)
	}
	if _, ok := winEnv["XDG_CONFIG_HOME"]; ok {
		t.Fatal("windows profile env must NOT inject XDG_CONFIG_HOME")
	}
}
