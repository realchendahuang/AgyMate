package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestSyncShellHomeBridgeReplacesLegacySymlinksWithoutMutatingHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell HOME bridge only applies on Unix")
	}
	hostHome := t.TempDir()
	profDir := filepath.Join(hostHome, ".antigravity-profiles", "bloyere")
	profHome := filepath.Join(profDir, "home")
	if err := os.MkdirAll(profHome, 0o700); err != nil {
		t.Fatal(err)
	}

	hostZshenv := filepath.Join(hostHome, ".zshenv")
	hostBashrc := filepath.Join(hostHome, ".bashrc")
	hostBashProfile := filepath.Join(hostHome, ".bash_profile")
	const zshenvBody = "export HOST_ZSHENV_MARK=from_host_zshenv\n"
	const bashrcBody = "export HOST_BASHRC_MARK=from_host_bashrc\n"
	const bashProfileBody = "export HOST_BASH_PROFILE_MARK=from_host_bash_profile\n"
	_ = os.WriteFile(hostZshenv, []byte(zshenvBody), 0o600)
	_ = os.WriteFile(hostBashrc, []byte(bashrcBody), 0o600)
	_ = os.WriteFile(hostBashProfile, []byte(bashProfileBody), 0o600)

	// Legacy profile setup: raw symlinks pointing directly to host rc files.
	_ = os.Symlink(hostZshenv, filepath.Join(profHome, ".zshenv"))
	_ = os.Symlink(hostBashrc, filepath.Join(profHome, ".bashrc"))
	_ = os.Symlink(hostBashProfile, filepath.Join(profHome, ".bash_profile"))

	if !isShellBridgeMissing(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS) {
		t.Fatal("expected isShellBridgeMissing=true for legacy symlinked .zshenv")
	}

	updated, migrated := syncShellHomeBridge(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS, false, nil)
	if len(updated) != 3 || len(migrated) != 0 {
		t.Fatalf("expected 3 bridge updates and 0 migrations, got updated=%v migrated=%v", updated, migrated)
	}
	if isShellBridgeMissing(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS) {
		t.Fatal("expected isShellBridgeMissing=false after syncShellHomeBridge")
	}

	// Host rc files must be completely untouched byte-for-byte.
	if got, _ := os.ReadFile(hostZshenv); string(got) != zshenvBody {
		t.Fatalf("host .zshenv was modified: %q", string(got))
	}
	if got, _ := os.ReadFile(hostBashrc); string(got) != bashrcBody {
		t.Fatalf("host .bashrc was modified: %q", string(got))
	}
	if got, _ := os.ReadFile(hostBashProfile); string(got) != bashProfileBody {
		t.Fatalf("host .bash_profile was modified: %q", string(got))
	}

	// Second sync must be idempotent.
	updated2, migrated2 := syncShellHomeBridge(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS, false, nil)
	if len(updated2) != 0 || len(migrated2) != 0 {
		t.Fatalf("expected idempotent second sync, got updated=%v migrated=%v", updated2, migrated2)
	}

	// Downgrading policy to none must remove managed bridges without touching host.
	removed, _ := syncShellHomeBridge(hostHome, profHome, SymlinkPolicyNone, runtime.GOOS, false, nil)
	if len(removed) != 3 {
		t.Fatalf("expected 3 managed bridges cleaned on policy=none, got %v", removed)
	}
	for _, rc := range []string{".zshenv", ".bashrc", ".bash_profile"} {
		if _, err := os.Lstat(filepath.Join(profHome, rc)); !os.IsNotExist(err) {
			t.Fatalf("expected managed %s removed under policy=none, err=%v", rc, err)
		}
	}
}

func TestSyncShellHomeBridgePreservesOrBacksUpUserAuthoredRC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell HOME bridge only applies on Unix")
	}
	hostHome := t.TempDir()
	profDir := filepath.Join(hostHome, ".antigravity-profiles", "custom")
	profHome := filepath.Join(profDir, "home")
	if err := os.MkdirAll(profHome, 0o700); err != nil {
		t.Fatal(err)
	}

	customZshenv := filepath.Join(profHome, ".zshenv")
	const customContent = "# hand-edited local zshenv\nexport CUSTOM_LOCAL=1\n"
	if err := os.WriteFile(customZshenv, []byte(customContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without migrateShadowed, hand-edited .zshenv must stay untouched.
	_, migrated := syncShellHomeBridge(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS, false, nil)
	if len(migrated) != 0 {
		t.Fatalf("expected no migration when migrateShadowed=false, got %v", migrated)
	}
	if raw, _ := os.ReadFile(customZshenv); string(raw) != customContent {
		t.Fatalf("hand-edited .zshenv was overwritten without migrateShadowed: %q", string(raw))
	}

	// With migrateShadowed + backup, original file is moved to backup and replaced with bridge.
	backup := newBackupSession(profDir)
	_, migrated = syncShellHomeBridge(hostHome, profHome, SymlinkPolicyFull, runtime.GOOS, true, backup)
	if len(migrated) != 1 || migrated[0] != ".zshenv" {
		t.Fatalf("expected [.zshenv] migrated, got %v", migrated)
	}
	if backup.root == "" {
		t.Fatal("expected non-empty backup root")
	}
	if raw, err := os.ReadFile(filepath.Join(backup.root, ".zshenv")); err != nil || string(raw) != customContent {
		t.Fatalf("backed up .zshenv missing or altered: %q err=%v", string(raw), err)
	}
	if _, managed := isManagedShellBridgeFile(customZshenv); !managed {
		t.Fatal("expected .zshenv to become managed bridge after migration")
	}
}

func TestShellHomeBridgeExecutionZshAndBash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell HOME bridge only applies on Unix")
	}
	zshBin, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not available in test environment")
	}

	hostHome := t.TempDir()
	// Use a path with spaces as well to exercise quoting safety.
	t.Setenv("HOME", hostHome)

	if err := os.WriteFile(filepath.Join(hostHome, ".zshenv"), []byte("export FROM_HOST_ZSHENV=\"seen:$HOME\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostHome, ".zshrc"), []byte("export FROM_HOST_ZSHRC=\"seen:$HOME\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostHome, ".bash_profile"), []byte("export FROM_HOST_BP=\"seen:$HOME\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostHome, ".bashrc"), []byte("export FROM_HOST_BR=\"seen:$HOME\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = filepath.Join(hostHome, ".antigravity-profiles")
	if _, err := CreateProfile(cfg, CreateProfileOpts{
		Name:        "bloyere",
		LinksPolicy: SymlinkPolicyFull,
	}); err != nil {
		t.Fatalf("CreateProfile failed: %v", err)
	}

	profHome := filepath.Join(cfg.Paths.ProfilesDir, "bloyere", "home")
	resolvedProfHome, err := filepath.EvalSymlinks(profHome)
	if err != nil {
		resolvedProfHome = profHome
	}

	cleanEnv := func(extra ...string) []string {
		base := []string{
			"PATH=/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin",
			"HOME=" + resolvedProfHome,
			"AGYMATE_HOST_HOME=" + hostHome,
			"REAL_HOME=" + hostHome,
			"TERM=dumb",
		}
		return append(base, extra...)
	}

	runShell := func(bin string, args []string, env []string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v failed: %v\noutput: %s", bin, args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	// 1. Non-interactive agent run_command (zsh -c): restores host HOME & exports AGYMATE_SANDBOX_HOME.
	out1 := runShell(zshBin, []string{"-c", `printf "HOME=%s|SANDBOX=%s|ENV=%s" "$HOME" "$AGYMATE_SANDBOX_HOME" "$FROM_HOST_ZSHENV"`}, cleanEnv())
	want1 := "HOME=" + hostHome + "|SANDBOX=" + resolvedProfHome + "|ENV=seen:" + hostHome
	if out1 != want1 {
		t.Fatalf("zsh -c mismatch:\n got: %s\nwant: %s", out1, want1)
	}

	// 2. Works even if AGYMATE_HOST_HOME / REAL_HOME are absent (already-running legacy process).
	outLegacy := runShell(zshBin, []string{"-c", `printf "HOME=%s|SANDBOX=%s" "$HOME" "$AGYMATE_SANDBOX_HOME"`}, []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + resolvedProfHome,
	})
	wantLegacy := "HOME=" + hostHome + "|SANDBOX=" + resolvedProfHome
	if outLegacy != wantLegacy {
		t.Fatalf("zsh -c without host env mismatch:\n got: %s\nwant: %s", outLegacy, wantLegacy)
	}

	// 3. Antigravity Electron LoginShellEnvReads probe (ANTIGRAVITY_RESOLVING_ENVIRONMENT=1 zsh -ilc):
	// MUST keep sandbox HOME so language_server never leaks the main account!
	outProbe := runShell(zshBin, []string{"-ilc", `printf "HOME=%s|SANDBOX=%s|ENV=%s|RC=%s" "$HOME" "${AGYMATE_SANDBOX_HOME:-}" "$FROM_HOST_ZSHENV" "$FROM_HOST_ZSHRC"`},
		cleanEnv("ANTIGRAVITY_RESOLVING_ENVIRONMENT=1"))
	wantProbe := "HOME=" + resolvedProfHome + "|SANDBOX=|ENV=seen:" + resolvedProfHome + "|RC=seen:" + resolvedProfHome
	if outProbe != wantProbe {
		t.Fatalf("ANTIGRAVITY_RESOLVING_ENVIRONMENT probe MUST stay on sandbox HOME:\n got: %s\nwant: %s", outProbe, wantProbe)
	}

	// 4. VS Code / Antigravity IDE probe (VSCODE_RESOLVING_ENVIRONMENT=1): also stays on sandbox HOME.
	outVSProbe := runShell(zshBin, []string{"-ilc", `printf "HOME=%s" "$HOME"`},
		cleanEnv("VSCODE_RESOLVING_ENVIRONMENT=1"))
	if outVSProbe != "HOME="+resolvedProfHome {
		t.Fatalf("VSCODE_RESOLVING_ENVIRONMENT probe MUST stay on sandbox HOME, got %s", outVSProbe)
	}

	// 5. Explicit opt-out (AGYMATE_KEEP_SANDBOX_HOME=1): stays on sandbox HOME.
	outOptOut := runShell(zshBin, []string{"-c", `printf "HOME=%s" "$HOME"`},
		cleanEnv("AGYMATE_KEEP_SANDBOX_HOME=1"))
	if outOptOut != "HOME="+resolvedProfHome {
		t.Fatalf("AGYMATE_KEEP_SANDBOX_HOME=1 must keep sandbox HOME, got %s", outOptOut)
	}

	// 6. Interactive login terminal (zsh -ilc without RESOLVING flag): restores host HOME BEFORE .zshrc runs.
	outTerm := runShell(zshBin, []string{"-ilc", `printf "HOME=%s|RC=%s" "$HOME" "$FROM_HOST_ZSHRC"`}, cleanEnv())
	wantTerm := "HOME=" + hostHome + "|RC=seen:" + hostHome
	if outTerm != wantTerm {
		t.Fatalf("interactive terminal zsh -ilc mismatch:\n got: %s\nwant: %s", outTerm, wantTerm)
	}

	// 7. Custom user HOME inside test/script is never clobbered even if bridged via ZDOTDIR.
	customHome := t.TempDir()
	outCustom := runShell(zshBin, []string{"-c", `printf "HOME=%s" "$HOME"`}, []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + customHome,
		"ZDOTDIR=" + resolvedProfHome,
		"AGYMATE_HOST_HOME=" + hostHome,
	})
	if outCustom != "HOME="+customHome {
		t.Fatalf("custom HOME must never be overwritten, got %s", outCustom)
	}

	// 8. Bash login shell restores host HOME normally and stays isolated under ANTIGRAVITY_RESOLVING_ENVIRONMENT=1.
	if bashBin, berr := exec.LookPath("bash"); berr == nil {
		outBash := runShell(bashBin, []string{"-lc", `printf "HOME=%s|BP=%s" "$HOME" "$FROM_HOST_BP"`}, cleanEnv())
		wantBash := "HOME=" + hostHome + "|BP=seen:" + hostHome
		if outBash != wantBash {
			t.Fatalf("bash -lc mismatch:\n got: %s\nwant: %s", outBash, wantBash)
		}
		outBashProbe := runShell(bashBin, []string{"-lc", `printf "HOME=%s|BP=%s" "$HOME" "$FROM_HOST_BP"`},
			cleanEnv("ANTIGRAVITY_RESOLVING_ENVIRONMENT=1"))
		wantBashProbe := "HOME=" + resolvedProfHome + "|BP=seen:" + resolvedProfHome
		if outBashProbe != wantBashProbe {
			t.Fatalf("bash -lc probe MUST stay on sandbox HOME:\n got: %s\nwant: %s", outBashProbe, wantBashProbe)
		}
	}
}
