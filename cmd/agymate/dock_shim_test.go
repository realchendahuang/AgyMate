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

	if err := installDockShims(binDir, native, legacy, false, false); err != nil {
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

	if err := installDockShims(binDir, native, legacy, false, true); err != nil {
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

	if err := installDockShims(binDir, native, legacy, true, false); err != nil {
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
	legacy := filepath.Join(dir, "gemini-app-run")
	if err := os.WriteFile(native, []byte("#!/bin/sh\necho \"native:$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("#!/bin/sh\necho \"legacy:$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	legacySwarm := filepath.Join(dir, "geminidock_swarm.py")
	if err := os.WriteFile(legacySwarm, []byte("#!/bin/sh\necho \"legacy:$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	if err := installDockShims(binDir, native, legacy, false, false); err != nil {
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
	if got := run("run", "--dir", ".", "--brief", "b.md", "--tier", "balanced"); got != "native:dock run --dir . --brief b.md --tier balanced" {
		t.Fatalf("simple run routing = %q", got)
	}
	if got := run("--dir", ".", "--brief", "b.md", "--tier", "balanced"); got != "native:dock run --dir . --brief b.md --tier balanced" {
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
