//go:build darwin

package instances

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAppBundleFromBinary(t *testing.T) {
	tmp := t.TempDir()
	mainBundle := filepath.Join(tmp, "Antigravity.app")
	mainBin := filepath.Join(mainBundle, "Contents", "MacOS", "Antigravity")
	if err := os.MkdirAll(filepath.Dir(mainBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := appBundleFromBinary(mainBin); got != mainBundle {
		t.Fatalf("expected %q, got %q", mainBundle, got)
	}

	ideBundle := filepath.Join(tmp, "Antigravity IDE.app")
	ideBin := filepath.Join(ideBundle, "Contents", "MacOS", "Antigravity IDE")
	if err := os.MkdirAll(filepath.Dir(ideBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := appBundleFromBinary(ideBin); got != ideBundle {
		t.Fatalf("expected %q, got %q", ideBundle, got)
	}

	plainBin := filepath.Join(tmp, "antigravity")
	if got := appBundleFromBinary(plainBin); got != "" {
		t.Fatalf("expected empty for non-bundle binary, got %q", got)
	}
}

func TestBuildDarwinOpenArgs(t *testing.T) {
	got := buildDarwinOpenArgs(
		"/Applications/Antigravity.app",
		true,
		[]string{"--user-data-dir=/tmp/data", "--use-mock-keychain"},
		[]string{"HOME=/tmp/home", "AGYMATE_HOST_HOME=/Users/me", "INVALID_NO_EQ"},
		"/tmp/launch.log",
	)
	want := []string{
		"-n",
		"-a", "/Applications/Antigravity.app",
		"--stdout", "/tmp/launch.log",
		"--stderr", "/tmp/launch.err.log",
		"--env", "HOME=/tmp/home",
		"--env", "AGYMATE_HOST_HOME=/Users/me",
		"--args", "--user-data-dir=/tmp/data", "--use-mock-keychain",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}

	// Forwarding workspace to an existing instance omits -n and passes path positionally without --args.
	fwd := buildDarwinOpenArgs("/Applications/Antigravity.app", false, []string{"/ws"}, nil, "")
	wantFwd := []string{"-a", "/Applications/Antigravity.app", "/ws"}
	if !reflect.DeepEqual(fwd, wantFwd) {
		t.Fatalf("forward args mismatch:\ngot:  %#v\nwant: %#v", fwd, wantFwd)
	}
}

func TestCollectProfileEnvOverrides(t *testing.T) {
	fullEnv := []string{
		"PATH=/usr/bin",
		"HOME=/tmp/sandbox",
		"AGYMATE_HOST_HOME=/Users/me",
		"XDG_CONFIG_HOME=/Users/me/.config",
		"HTTPS_PROXY=http://127.0.0.1:7890",
		"TMPDIR=/tmp/t1",
		"LANG=zh_CN.UTF-8",
		"SSL_CERT_FILE=/etc/ssl/cert.pem",
		"HOME=/tmp/sandbox-override",
		"UNRELATED=1",
	}
	got := collectProfileEnvOverrides(fullEnv)
	want := []string{
		"PATH=/usr/bin",
		"HOME=/tmp/sandbox-override",
		"AGYMATE_HOST_HOME=/Users/me",
		"XDG_CONFIG_HOME=/Users/me/.config",
		"HTTPS_PROXY=http://127.0.0.1:7890",
		"TMPDIR=/tmp/t1",
		"LANG=zh_CN.UTF-8",
		"SSL_CERT_FILE=/etc/ssl/cert.pem",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestStripInheritedLauncherEnv(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"ELECTRON_RUN_AS_NODE=1",
		"SSH_CONNECTION=1.2.3.4 22 5.6.7.8 22",
		"SSH_CLIENT=1.2.3.4 22 22",
		"HOME=/Users/me",
	}
	got := stripInheritedLauncherEnv(in)
	want := []string{
		"PATH=/usr/bin",
		"HOME=/Users/me",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stripped env mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestLaunchAppPlatformFallbackEnvAndLogPerms(t *testing.T) {
	tmp := t.TempDir()
	stub := filepath.Join(tmp, "stub.sh")
	marker := filepath.Join(tmp, "done")
	logPath := filepath.Join(tmp, "launch.log")
	script := "#!/bin/sh\necho \"NODE=${ELECTRON_RUN_AS_NODE:-empty}\"\necho \"SSH=${SSH_CONNECTION:-empty}\"\necho ok > " + shellSingleQuote(marker) + "\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ELECTRON_RUN_AS_NODE", "1")
	t.Setenv("SSH_CONNECTION", "1.2.3.4 22 5.6.7.8 22")

	pid, err := launchAppPlatform(stub, true, nil, nil, nil, logPath, func() int { return 424242 })
	if err != nil {
		t.Fatalf("launchAppPlatform failed: %v", err)
	}
	if pid != 424242 {
		t.Fatalf("expected waitForPID override 424242, got %d", pid)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, serr := os.Stat(marker); serr == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("log file missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected log perm 0600, got %o", perm)
	}
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "NODE=empty") || !strings.Contains(string(body), "SSH=empty") {
		t.Fatalf("expected launcher env stripped, got log:\n%s", string(body))
	}
}

func TestSuppressSandboxAutoupdateJSONCAndCorruptPreservation(t *testing.T) {
	dataDir := t.TempDir()
	userDir := filepath.Join(dataDir, "User")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(userDir, "settings.json")
	jsonc := "{\n  // user comment\n  \"editor.fontSize\": 14,\n  \"urls\": [\"https://example.com\",],\n}\n"
	if err := os.WriteFile(settingsPath, []byte(jsonc), 0o600); err != nil {
		t.Fatal(err)
	}
	if !suppressSandboxAutoupdate(dataDir) {
		t.Fatal("expected suppressSandboxAutoupdate to update JSONC settings.json")
	}
	out, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"editor.fontSize": 14`) || !strings.Contains(string(out), `"update.mode": "none"`) {
		t.Fatalf("expected preserved settings + update.mode=none, got:\n%s", string(out))
	}

	corruptDir := t.TempDir()
	corruptUser := filepath.Join(corruptDir, "User")
	if err := os.MkdirAll(corruptUser, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptSettings := filepath.Join(corruptUser, "settings.json")
	orig := "{ invalid json"
	if err := os.WriteFile(corruptSettings, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = suppressSandboxAutoupdate(corruptDir)
	after, err := os.ReadFile(corruptSettings)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != orig {
		t.Fatalf("corrupt settings.json must not be overwritten, got %q", string(after))
	}
}

func TestHasExactArgTokenAndExtractUserDataDirSpaces(t *testing.T) {
	cmd := `app --foo--user-data-dir=/bad --user-data-dir=/Users/me/My\ Profile/data --flag`
	if got := extractUserDataDir(cmd); got != "/Users/me/My Profile/data" {
		t.Fatalf("extractUserDataDir got %q", got)
	}
	if hasExactArgToken(cmd, "--user-data-dir=/bad") {
		t.Fatal("expected leading-boundary rejection for --foo--user-data-dir=/bad")
	}
	if !hasExactArgToken("app\t--user-data-dir=/ok\t--x", "--user-data-dir=/ok") {
		t.Fatal("expected tab-delimited token match")
	}
}
