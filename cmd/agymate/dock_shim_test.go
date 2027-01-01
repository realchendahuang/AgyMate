package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockInstallShimBackupAndUninstall(t *testing.T) {
	dir := t.TempDir()
	native := filepath.Join(dir, "agymate")
	legacy := filepath.Join(dir, "gemini-app-run")
	if err := os.WriteFile(native, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate the existing Python symlinks.
	legacySwarm := filepath.Join(dir, "geminidock_swarm.py")
	if err := os.WriteFile(legacySwarm, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"geminidock": legacy, "grun": legacy, "gswarm": legacySwarm} {
		if err := os.Symlink(target, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := installDockShimsForGOOS("darwin", binDir, native, false, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, name := range []string{"geminidock", "grun", "gswarm"} {
		path := filepath.Join(binDir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read shim %s: %v", name, err)
		}
		if !strings.Contains(string(raw), dockShimMarker) {
			t.Fatalf("shim %s missing marker", name)
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("shim %s should be a regular executable, info=%v err=%v", name, info, err)
		}
		if _, err := os.Lstat(path + "-legacy"); err != nil {
			t.Fatalf("expected backup %s-legacy: %v", name, err)
		}
	}

	if err := installDockShimsForGOOS("darwin", binDir, native, false, true); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	for _, name := range []string{"geminidock", "grun", "gswarm"} {
		info, err := os.Lstat(filepath.Join(binDir, name))
		if err != nil {
			t.Fatalf("expected restored %s: %v", name, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be restored as symlink", name)
		}
	}
}

func TestDockInstallShimDryRunDoesNotTouchFiles(t *testing.T) {
	dir := t.TempDir()
	native := filepath.Join(dir, "agymate")
	legacy := filepath.Join(dir, "gemini-app-run")
	_ = os.WriteFile(native, []byte("x"), 0o755)
	_ = os.WriteFile(legacy, []byte("x"), 0o755)
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	target := filepath.Join(binDir, "geminidock")
	_ = os.Symlink(legacy, target)

	if err := installDockShimsForGOOS("darwin", binDir, native, true, false); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("dry-run should leave the original symlink untouched")
	}
}

func TestDockShimRouting(t *testing.T) {
	dir := t.TempDir()
	native := filepath.Join(dir, "agymate")
	if err := os.WriteFile(native, []byte("#!/bin/sh\necho \"native:$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	if err := installDockShimsForGOOS("darwin", binDir, native, false, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	shim := filepath.Join(binDir, "geminidock")

	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("sh", append([]string{shim}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("shim %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	if got := run("status", "--json"); got != "native:dock status --fleet --json" {
		t.Fatalf("status routing = %q", got)
	}
	if got := run("cancel", "task-1"); got != "native:dock cancel --task task-1" {
		t.Fatalf("cancel routing = %q", got)
	}

	simpleSpec := filepath.Join(dir, "simple.json")
	_ = os.WriteFile(simpleSpec, []byte(`{"tasks":[{"dir":".","brief_text":"x"}]}`), 0o600)
	if got := run("batch", "--spec", simpleSpec); got != "native:dock batch --spec "+simpleSpec {
		t.Fatalf("simple batch routing = %q", got)
	}
	advancedSpec := filepath.Join(dir, "advanced.json")
	_ = os.WriteFile(advancedSpec, []byte(`{"tasks":[{"dir":".","brief_text":"x","worktree":true}]}`), 0o600)
	if got := run("batch", "--spec", advancedSpec); got != "native:dock batch --spec "+advancedSpec {
		t.Fatalf("worktree batch routing = %q", got)
	}
	if got := run("run", "--dir", ".", "--brief", "b.md", "--model", "neon"); got != "native:dock run --dir . --brief b.md --model neon" {
		t.Fatalf("simple run routing = %q", got)
	}
	if got := run("--dir", ".", "--brief", "b.md", "--model", "neon"); got != "native:dock run --dir . --brief b.md --model neon" {
		t.Fatalf("implicit run routing = %q", got)
	}
	if got := run("run", "--dir", ".", "--brief", "b.md", "--attach", "x.png"); got != "native:dock run --dir . --brief b.md --attach x.png" {
		t.Fatalf("attach run routing = %q", got)
	}
	if got := run("--dir", ".", "--brief", "b.md", "--attach", "x.png"); got != "native:dock run --dir . --brief b.md --attach x.png" {
		t.Fatalf("implicit attach run routing = %q", got)
	}
	if got := run("run", "--dir", ".", "--brief", "b.md", "--json"); got != "native:dock run --dir . --brief b.md --json" {
		t.Fatalf("json run routing = %q", got)
	}
	if got := run("chat", "--prompt", "hi"); got != "native:dock chat --prompt hi" {
		t.Fatalf("chat routing = %q", got)
	}
	if got := run("media", "--kind", "image", "--prompt", "cat"); got != "native:dock media --kind image --prompt cat" {
		t.Fatalf("media routing = %q", got)
	}
	if got := run("media", "--batch", "x.json"); got != "native:dock media --batch x.json" {
		t.Fatalf("media batch routing = %q", got)
	}
	if got := run("list-models"); got != "native:dock list models" {
		t.Fatalf("list-models routing = %q", got)
	}
	if got := run("approve-all"); got != "native:dock guardian approve-all" {
		t.Fatalf("approve-all routing = %q", got)
	}
	if got := run("mode", "--json"); got != "native:dock mode --json" {
		t.Fatalf("mode routing = %q", got)
	}
	if got := run("mode", "off", "--quit-app"); got != "native:dock mode off --quit-app" {
		t.Fatalf("mode off routing = %q", got)
	}
	if got := run("on"); got != "native:dock on" {
		t.Fatalf("on routing = %q", got)
	}
	if got := run("off", "--quit-app"); got != "native:dock off --quit-app" {
		t.Fatalf("off routing = %q", got)
	}
	if got := run("auto", "--json"); got != "native:dock auto --json" {
		t.Fatalf("auto routing = %q", got)
	}
	runSwarm := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("sh", append([]string{filepath.Join(binDir, "gswarm")}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("gswarm %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := runSwarm("run", "plan.json"); got != "native:swarm run plan.json" {
		t.Fatalf("gswarm run routing = %q", got)
	}
	if got := runSwarm("--help"); got != "native:swarm --help" {
		t.Fatalf("gswarm help routing = %q", got)
	}
}

func TestDockInstallShimWindowsInstallReinstallAndUninstall(t *testing.T) {
	dir := t.TempDir()
	nativeDir := filepath.Join(dir, "Program Files", "AgyMate")
	if err := os.MkdirAll(nativeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(nativeDir, "agymate.exe")
	if err := os.WriteFile(native, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed pre-existing non-shim .cmd scripts to verify backup & restore.
	const origBody = "@echo off\r\necho legacy\r\n"
	for _, name := range []string{"geminidock.cmd", "grun.cmd", "gswarm.cmd"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(origBody), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := installDockShimsForGOOS("windows", binDir, native, false, false); err != nil {
		t.Fatalf("windows install: %v", err)
	}

	// Verify generated .cmd scripts and backups.
	for _, name := range []string{"geminidock.cmd", "grun.cmd", "gswarm.cmd"} {
		p := filepath.Join(binDir, name)
		rawBytes, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		raw := string(rawBytes)
		if !strings.HasPrefix(raw, "@echo off\r\nsetlocal\r\n") {
			t.Fatalf("%s missing @echo off + setlocal CRLF header: %q", name, raw[:min(len(raw), 40)])
		}
		if !strings.Contains(raw, dockShimMarker) {
			t.Fatalf("%s missing marker", name)
		}
		if !strings.Contains(raw, `set "NATIVE=`+native+`"`) {
			t.Fatalf("%s missing quoted native path %q", name, native)
		}
		bakBytes, err := os.ReadFile(p + "-legacy")
		if err != nil {
			t.Fatalf("expected backup %s-legacy: %v", name, err)
		}
		if string(bakBytes) != origBody {
			t.Fatalf("backup %s-legacy content mismatch", name)
		}
	}

	// Verify 1:1 routing coverage in geminidock.cmd.
	dockCmdRaw, err := os.ReadFile(filepath.Join(binDir, "geminidock.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	dockCmd := string(dockCmdRaw)
	for _, want := range []string{
		`"%NATIVE%" dock status`,
		`"%NATIVE%" dock --help`,
		`"%NATIVE%" --version`,
		`"%NATIVE%" dock run %*`,
		`if /i "%SUB%"=="status" (set "TARGET=dock status --fleet" & goto :shift_exec)`,
		`if /i "%SUB%"=="fleet-status" (set "TARGET=dock status --fleet" & goto :shift_exec)`,
		`if /i "%SUB%"=="mode" (set "TARGET=dock mode" & goto :shift_exec)`,
		`if /i "%SUB%"=="on" (set "TARGET=dock on" & goto :shift_exec)`,
		`if /i "%SUB%"=="off" (set "TARGET=dock off" & goto :shift_exec)`,
		`if /i "%SUB%"=="auto" (set "TARGET=dock auto" & goto :shift_exec)`,
		`if /i "%SUB%"=="swarm" (set "TARGET=swarm" & goto :shift_exec)`,
		`if /i "%SUB%"=="list-tools" (set "TARGET=dock list tools" & goto :shift_exec)`,
		`if /i "%SUB%"=="list-models" (set "TARGET=dock list models" & goto :shift_exec)`,
		`if /i "%SUB%"=="notebooks" (set "TARGET=dock list notebooks" & goto :shift_exec)`,
		`if /i "%SUB%"=="gems" (set "TARGET=dock list gems" & goto :shift_exec)`,
		`if /i "%SUB%"=="library" (set "TARGET=dock list library" & goto :shift_exec)`,
		`if /i "%SUB%"=="scheduled" (set "TARGET=dock list scheduled" & goto :shift_exec)`,
		`if /i "%SUB%"=="approve-all" (set "TARGET=dock guardian approve-all" & goto :shift_exec)`,
		`if /i "%SUB%"=="cancel" (set "TARGET=dock cancel --task" & goto :shift_exec)`,
		`if /i "%SUB%"=="dismiss-backup-prompt" (set "TARGET=dock dismiss-backup" & goto :shift_exec)`,
		`"%NATIVE%" dock %*`,
	} {
		if !strings.Contains(dockCmd, want) {
			t.Fatalf("geminidock.cmd missing routing clause %q", want)
		}
	}

	// Verify gswarm.cmd routing.
	swarmCmdRaw, err := os.ReadFile(filepath.Join(binDir, "gswarm.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	swarmCmd := string(swarmCmdRaw)
	for _, want := range []string{
		`"%NATIVE%" swarm %*`,
		`"%NATIVE%" swarm --help`,
	} {
		if !strings.Contains(swarmCmd, want) {
			t.Fatalf("gswarm.cmd missing routing clause %q", want)
		}
	}

	// Reinstall idempotency: must overwrite in place without clobbering -legacy backup or creating timestamped copies.
	if err := installDockShimsForGOOS("windows", binDir, native, false, false); err != nil {
		t.Fatalf("windows reinstall: %v", err)
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 {
		t.Fatalf("expected exactly 6 files (3 shims + 3 -legacy backups) after reinstall, got %d", len(entries))
	}
	bakAfterReinstall, err := os.ReadFile(filepath.Join(binDir, "geminidock.cmd-legacy"))
	if err != nil || string(bakAfterReinstall) != origBody {
		t.Fatalf("reinstall should preserve original -legacy backup, err=%v", err)
	}

	// Uninstall restores original .cmd backups and removes -legacy files.
	if err := installDockShimsForGOOS("windows", binDir, native, false, true); err != nil {
		t.Fatalf("windows uninstall: %v", err)
	}
	for _, name := range []string{"geminidock.cmd", "grun.cmd", "gswarm.cmd"} {
		p := filepath.Join(binDir, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected restored %s: %v", name, err)
		}
		if string(raw) != origBody {
			t.Fatalf("restored %s content = %q, want %q", name, string(raw), origBody)
		}
		if _, err := os.Lstat(p + "-legacy"); !os.IsNotExist(err) {
			t.Fatalf("expected %s-legacy to be moved back, err=%v", name, err)
		}
	}

	// Second uninstall on restored non-shim files is a safe no-op.
	if err := installDockShimsForGOOS("windows", binDir, native, false, true); err != nil {
		t.Fatalf("second windows uninstall: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(binDir, "geminidock.cmd")); err != nil || string(raw) != origBody {
		t.Fatalf("non-shim file should stay untouched on uninstall")
	}
}
