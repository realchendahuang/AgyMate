package instances

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
