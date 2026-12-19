package service

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRenderLaunchdPlist(t *testing.T) {
	home := "/Users/example"
	bin := "/Users/example/.local/bin/agymate"
	logDir := "/Users/example/Library/Logs/agymate"

	plist := RenderLaunchdPlist(bin, home, logDir)
	for _, want := range []string{
		"<string>io.agymate.hub</string>",
		"<string>/Users/example/.local/bin/agymate</string>",
		"<string>serve</string>",
		"<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:/Users/example/.local/bin</string>",
		"<string>/Users/example/Library/Logs/agymate/agymate-hub.out.log</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("plist missing %q:\n%s", want, plist)
		}
	}
	if strings.Contains(plist, "chendahuang") {
		t.Fatalf("plist leaked personal identifier:\n%s", plist)
	}
}

func TestRenderSystemdUnitAndPaths(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-cfg")
	if got := SystemdUnitPath("/home/tester"); got != filepath.Join("/tmp/xdg-cfg", "systemd", "user", "agymate.service") {
		t.Fatalf("unexpected SystemdUnitPath: %q", got)
	}
	if got := LaunchdPlistPath("/Users/example"); got != filepath.Join("/Users/example", "Library", "LaunchAgents", "io.agymate.hub.plist") {
		t.Fatalf("unexpected LaunchdPlistPath: %q", got)
	}

	unit := RenderSystemdUnit("/home/tester/.local/bin/agymate")
	for _, want := range []string{
		`Environment="PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin"`,
		`ExecStart="/home/tester/.local/bin/agymate" serve`,
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("systemd unit missing %q:\n%s", want, unit)
		}
	}

	special := RenderSystemdUnit(`/opt/100% "odd"\$bin/agymate`)
	wantEsc := `ExecStart="/opt/100%% \"odd\"\\$$bin/agymate" serve`
	if !strings.Contains(special, wantEsc) {
		t.Fatalf("systemd unit failed escaping:\nwant: %s\ngot:\n%s", wantEsc, special)
	}
}

func TestExtractLaunchdSummary(t *testing.T) {
	sample := "gui/501/io.agymate.hub = {\n\tstate = running\n\tpid = 4210\n}\n"
	if got := extractLaunchdSummary(sample); got != "state=running pid=4210" {
		t.Fatalf("unexpected summary: %q", got)
	}
}

func TestResolveHostHomeSandboxAndTestIsolation(t *testing.T) {
	fakeHost := t.TempDir()
	sandboxHome := filepath.Join(fakeHost, ".antigravity-profiles", "p1", "home")
	if err := os.MkdirAll(sandboxHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", sandboxHome)
	t.Setenv("AGYMATE_HOST_HOME", fakeHost)
	t.Setenv("REAL_HOME", "")

	got, err := resolveHostHome()
	if err != nil {
		t.Fatalf("resolveHostHome error: %v", err)
	}
	if got != fakeHost {
		t.Fatalf("resolveHostHome() in sandbox = %q, want %q", got, fakeHost)
	}

	resolvedBin, err := ResolveExecutable("~/.local/bin/agymate")
	if err != nil {
		t.Fatalf("ResolveExecutable error: %v", err)
	}
	wantBin := filepath.Join(fakeHost, ".local", "bin", "agymate")
	if resolvedBin != wantBin {
		t.Fatalf("ResolveExecutable(~/.local/bin/agymate) in sandbox = %q, want %q", resolvedBin, wantBin)
	}

	// Standard temp HOME must remain isolated even when AGYMATE_HOST_HOME is set.
	isoHome := t.TempDir()
	t.Setenv("HOME", isoHome)
	t.Setenv("AGYMATE_HOST_HOME", fakeHost)
	gotIso, err := resolveHostHome()
	if err != nil {
		t.Fatalf("resolveHostHome iso error: %v", err)
	}
	if gotIso != isoHome {
		t.Fatalf("resolveHostHome() in isolated test = %q, want %q", gotIso, isoHome)
	}
}

func TestLaunchdRefusesIsolatedHome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd guard is darwin-specific")
	}
	t.Setenv("HOME", t.TempDir())
	if _, err := Uninstall(); err == nil || !strings.Contains(err.Error(), "隔离环境") {
		t.Fatalf("expected Uninstall to refuse isolated HOME, got err=%v", err)
	}
	if _, err := Install("/nonexistent/agymate"); err == nil || !strings.Contains(err.Error(), "隔离环境") {
		t.Fatalf("expected Install to refuse isolated HOME, got err=%v", err)
	}
	if _, err := Restart(); err == nil || !strings.Contains(err.Error(), "隔离环境") {
		t.Fatalf("expected Restart to refuse isolated HOME, got err=%v", err)
	}
	st, err := Status()
	if err != nil || st.Running || !strings.Contains(st.Detail, "隔离环境") {
		t.Fatalf("expected Status to skip host launchd probe under isolated HOME, got st=%+v err=%v", st, err)
	}
}
