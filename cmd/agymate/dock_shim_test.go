package main

import (
	"os"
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
	// Simulate the existing Python symlink and a grun symlink.
	for _, name := range []string{"geminidock", "grun"} {
		if err := os.Symlink(legacy, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := installDockShims(binDir, native, legacy, false, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, name := range []string{"geminidock", "grun"} {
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
	for _, name := range []string{"geminidock", "grun"} {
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
