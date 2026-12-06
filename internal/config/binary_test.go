package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIsDesktopAppExecutableAndCLIBinaryPath(t *testing.T) {
	desktopPaths := []string{
		"/Applications/AgyMate.app/Contents/MacOS/AgyMate",
		"/Users/example/code/AgyMate/bin/AgyMate.app/Contents/MacOS/AgyMate",
		"/Applications/AgyMate.app/Contents/MacOS/agymate",
		"/usr/local/bin/agymate-desktop",
		"C:\\Program Files\\AgyMate\\agymate-desktop.exe",
	}
	for _, p := range desktopPaths {
		if !IsDesktopAppExecutable(p) {
			t.Errorf("expected IsDesktopAppExecutable(%q) = true", p)
		}
		if IsCLIBinaryPath(p) {
			t.Errorf("expected IsCLIBinaryPath(%q) = false", p)
		}
	}

	cliPaths := []string{
		"/Users/example/.local/bin/agymate",
		"/opt/homebrew/bin/agymate",
		"/usr/local/bin/agymate",
		"agymate.exe",
	}
	for _, p := range cliPaths {
		if IsDesktopAppExecutable(p) {
			t.Errorf("expected IsDesktopAppExecutable(%q) = false", p)
		}
		if !IsCLIBinaryPath(p) {
			t.Errorf("expected IsCLIBinaryPath(%q) = true", p)
		}
	}
}

func TestResolveCLIBinaryRejectsDesktopApp(t *testing.T) {
	home := t.TempDir()
	desktopExe := "/Applications/AgyMate.app/Contents/MacOS/AgyMate"

	// When current executable is the macOS .app bundle and LookPath finds the CLI,
	// ResolveCLIBinary must return the CLI from PATH rather than the .app binary.
	got := resolveCLIBinaryWith(
		home,
		"",
		func() (string, error) { return desktopExe, nil },
		func(string) (string, error) { return "/opt/homebrew/bin/agymate", nil },
	)
	if got != "/opt/homebrew/bin/agymate" {
		t.Fatalf("expected PATH CLI binary, got %q", got)
	}

	// When both explicit and current executable point to the desktop app and PATH misses,
	// ResolveCLIBinary must fall back to <home>/.local/bin/agymate.
	gotFallback := resolveCLIBinaryWith(
		home,
		desktopExe,
		func() (string, error) { return desktopExe, nil },
		func(string) (string, error) { return "", errors.New("not found") },
	)
	wantFallback := filepath.Join(home, ".local", "bin", "agymate")
	if gotFallback != wantFallback {
		t.Fatalf("expected fallback %q, got %q", wantFallback, gotFallback)
	}

	// A symlink pointing into AgyMate.app/Contents/MacOS must also be rejected.
	appBinDir := filepath.Join(home, "AgyMate.app", "Contents", "MacOS")
	if err := os.MkdirAll(appBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeAppBin := filepath.Join(appBinDir, "AgyMate")
	if err := os.WriteFile(fakeAppBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkCLI := filepath.Join(home, "agymate")
	if err := os.Symlink(fakeAppBin, symlinkCLI); err != nil {
		t.Fatal(err)
	}
	gotSymlink := resolveCLIBinaryWith(
		home,
		symlinkCLI,
		func() (string, error) { return symlinkCLI, nil },
		func(string) (string, error) { return symlinkCLI, nil },
	)
	if gotSymlink != wantFallback {
		t.Fatalf("expected symlink to .app bundle to fall back to %q, got %q", wantFallback, gotSymlink)
	}
}
