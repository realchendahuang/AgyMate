package dock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func makeExecFile(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCLIBridgeToolchainStatusPriority(t *testing.T) {
	home := t.TempDir()
	customBin := filepath.Join(t.TempDir(), "custom-bin")
	localBin := filepath.Join(home, ".local", "bin")
	shareDir := filepath.Join(home, ".local", "share", "geminidock")

	customGD := makeExecFile(t, customBin, "geminidock")
	localGuardian := makeExecFile(t, localBin, "geminidock-guardian")
	shareNightshift := makeExecFile(t, shareDir, "geminidock-nightshift")
	// Non-executable file should be ignored on unix.
	if err := os.WriteFile(filepath.Join(localBin, "geminidock-nightshift"), []byte("not-exec"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := NewCLIBridge(customBin)
	b.HomeDirFn = func() string { return home }
	b.LookPathFn = func(name string) (string, error) {
		if name == "geminidock-swarm" {
			return "/usr/local/bin/geminidock-swarm", nil
		}
		return "", errors.New("not found")
	}

	tc := b.ToolchainStatus()
	if !tc.Installed {
		t.Fatalf("expected Installed=true")
	}
	if tc.BinDir != customBin {
		t.Fatalf("BinDir = %q, want %q", tc.BinDir, customBin)
	}
	if tc.Commands["geminidock"] != customGD {
		t.Fatalf("geminidock = %q, want %q", tc.Commands["geminidock"], customGD)
	}
	if tc.Commands["geminidock-swarm"] != "/usr/local/bin/geminidock-swarm" {
		t.Fatalf("geminidock-swarm = %q, want PATH resolution", tc.Commands["geminidock-swarm"])
	}
	if tc.Commands["geminidock-guardian"] != localGuardian {
		t.Fatalf("geminidock-guardian = %q, want %q", tc.Commands["geminidock-guardian"], localGuardian)
	}
	if tc.Commands["geminidock-nightshift"] != shareNightshift {
		t.Fatalf("geminidock-nightshift = %q, want %q", tc.Commands["geminidock-nightshift"], shareNightshift)
	}
}

func TestCLIBridgeCommandArgs(t *testing.T) {
	type callRecord struct {
		bin  string
		args []string
	}
	var last callRecord

	b := NewCLIBridge("")
	b.HomeDirFn = func() string { return t.TempDir() }
	b.LookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		last = callRecord{bin: bin, args: append([]string(nil), args...)}
		return `{"ok":true,"echo":"ok"}`, "", 0, nil
	}

	ctx := context.Background()

	// GuardianStatus
	m, err := b.GuardianStatus(ctx)
	if err != nil {
		t.Fatalf("GuardianStatus error: %v", err)
	}
	if m["ok"] != true {
		t.Fatalf("GuardianStatus parsed = %+v", m)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "status", "--json"})

	// GuardianInstall (live & dryRun)
	res, err := b.GuardianInstall(ctx, false)
	if err != nil || !res.OK {
		t.Fatalf("GuardianInstall(false) failed: res=%+v err=%v", res, err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "install", "--json"})

	res, err = b.GuardianInstall(ctx, true)
	if err != nil || !res.OK {
		t.Fatalf("GuardianInstall(true) failed: res=%+v err=%v", res, err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "install", "--dry-run", "--json"})

	// GuardianUninstall (live & dryRun)
	_, err = b.GuardianUninstall(ctx, false)
	if err != nil {
		t.Fatalf("GuardianUninstall(false) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "uninstall", "--json"})

	_, err = b.GuardianUninstall(ctx, true)
	if err != nil {
		t.Fatalf("GuardianUninstall(true) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "uninstall", "--dry-run", "--json"})

	// GuardianSetMode
	for _, mode := range []string{"strict", "balanced", "auto", "off", "all", "managed", "pause"} {
		res, err = b.GuardianSetMode(ctx, mode)
		if err != nil || !res.OK {
			t.Fatalf("GuardianSetMode(%q) failed: res=%+v err=%v", mode, res, err)
		}
		assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "mode", mode, "--json"})
	}

	// GuardianApproveAll
	_, err = b.GuardianApproveAll(ctx, false)
	if err != nil {
		t.Fatalf("GuardianApproveAll(false) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "approve-all", "--json"})

	_, err = b.GuardianApproveAll(ctx, true)
	if err != nil {
		t.Fatalf("GuardianApproveAll(true) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"guardian", "approve-all", "--dry-run", "--json"})

	// RunGC
	_, err = b.RunGC(ctx, 24, 10, false)
	if err != nil {
		t.Fatalf("RunGC(false) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"gc", "--max-age-hours", "24", "--keep", "10", "--json"})

	_, err = b.RunGC(ctx, 72, 5, true)
	if err != nil {
		t.Fatalf("RunGC(true) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"gc", "--max-age-hours", "72", "--keep", "5", "--dry-run", "--json"})

	// NightshiftRecipes
	_, err = b.NightshiftRecipes(ctx)
	if err != nil {
		t.Fatalf("NightshiftRecipes err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"nightshift", "recipes", "--json"})

	// NightshiftRun
	_, err = b.NightshiftRun(ctx, "nightly-audit-1", false)
	if err != nil {
		t.Fatalf("NightshiftRun(false) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"nightshift", "run", "--recipe", "nightly-audit-1", "--json"})

	_, err = b.NightshiftRun(ctx, "nightly-audit-1", true)
	if err != nil {
		t.Fatalf("NightshiftRun(true) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"nightshift", "run", "--recipe", "nightly-audit-1", "--dry-run", "--json"})

	// CancelTask
	_, err = b.CancelTask(ctx, "20261226-160049-01")
	if err != nil {
		t.Fatalf("CancelTask err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"cancel", "20261226-160049-01"})

	// SteerTask (shell metacharacters in msg are safely passed as a single argv element)
	msg := "please check $(uname) && echo 'safe'"
	_, err = b.SteerTask(ctx, "task_1.v2", msg)
	if err != nil {
		t.Fatalf("SteerTask err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock", []string{"steer", "--task", "task_1.v2", "--msg", msg})

	// SwarmStatus (empty -> latest, explicit runID)
	_, err = b.SwarmStatus(ctx, "")
	if err != nil {
		t.Fatalf("SwarmStatus('') err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock-swarm", []string{"status", "latest", "--json"})

	_, err = b.SwarmStatus(ctx, "swarm-20261226-57622d")
	if err != nil {
		t.Fatalf("SwarmStatus(runID) err=%v", err)
	}
	assertCall(t, last.bin, last.args, "geminidock-swarm", []string{"status", "swarm-20261226-57622d", "--json"})
}

func TestCLIBridgeRejectsInjectionAndInvalidInputs(t *testing.T) {
	called := false
	b := NewCLIBridge("")
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		called = true
		return `{"ok":true}`, "", 0, nil
	}
	ctx := context.Background()

	badTaskIDs := []string{
		"",
		"..",
		".",
		"--help",
		"-rf",
		"t1; rm -rf /",
		"t1 && id",
		"t1\nid",
		"../secret",
		"task with space",
		strings.Repeat("a", 129),
	}
	for _, id := range badTaskIDs {
		if _, err := b.CancelTask(ctx, id); err == nil {
			t.Fatalf("CancelTask(%q) expected validation error", id)
		}
		if _, err := b.SteerTask(ctx, id, "valid msg"); err == nil {
			t.Fatalf("SteerTask(%q) expected validation error", id)
		}
		if id != "" {
			if _, err := b.SwarmStatus(ctx, id); err == nil {
				t.Fatalf("SwarmStatus(%q) expected validation error", id)
			}
		}
	}

	badModes := []string{"", "strict;id", "AUTO", "invalid", "--dry-run", "all && ls"}
	for _, mode := range badModes {
		if _, err := b.GuardianSetMode(ctx, mode); err == nil {
			t.Fatalf("GuardianSetMode(%q) expected validation error", mode)
		}
	}

	badRecipes := []string{"", "UpperCase", "bad_underscore", "a;id", "-flag", "../x", strings.Repeat("a", 65)}
	for _, r := range badRecipes {
		if _, err := b.NightshiftRun(ctx, r, false); err == nil {
			t.Fatalf("NightshiftRun(%q) expected validation error", r)
		}
	}

	badMsgs := []string{
		"",
		"   \t\n  ",
		"bad\x00byte",
		strings.Repeat("中", 4001),
	}
	for _, msg := range badMsgs {
		if _, err := b.SteerTask(ctx, "task-1", msg); err == nil {
			t.Fatalf("SteerTask with invalid msg (len=%d) expected error", len(msg))
		}
	}

	if _, err := b.RunGC(ctx, -1, 5, false); err == nil {
		t.Fatalf("RunGC negative maxAgeHours expected error")
	}
	if _, err := b.RunGC(ctx, 10, -2, false); err == nil {
		t.Fatalf("RunGC negative keep expected error")
	}

	if called {
		t.Fatalf("ExecFn must never be invoked when input validation fails")
	}
}

func TestCLIBridgeJSONParsingExitCodesAndTruncation(t *testing.T) {
	ctx := context.Background()

	// 1. Non-zero exit code
	b := NewCLIBridge("")
	b.HomeDirFn = func() string { return t.TempDir() }
	b.LookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		return `{"ok":false,"error":"permission denied"}`, "tcc denied", 2, nil
	}
	res, err := b.GuardianApproveAll(ctx, false)
	if err == nil {
		t.Fatalf("expected error on non-zero exit code")
	}
	if res.OK || res.ExitCode != 2 || res.Stderr != "tcc denied" {
		t.Fatalf("unexpected result on non-zero exit: %+v", res)
	}
	if res.Parsed == nil {
		t.Fatalf("expected Parsed JSON to be populated even on non-zero exit")
	}

	// 2. Exit 0 with {"ok": false}
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		return `{"ok":false,"reason":"already stopped"}`, "", 0, nil
	}
	res, err = b.GuardianUninstall(ctx, false)
	if err != nil {
		t.Fatalf("unexpected err on exit 0: %v", err)
	}
	if res.OK {
		t.Fatalf("expected OK=false when JSON payload has ok=false")
	}

	// 3. Invalid JSON on map-returning method
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		return "not-json", "", 0, nil
	}
	if _, err := b.GuardianStatus(ctx); err == nil {
		t.Fatalf("expected JSON parse error for GuardianStatus")
	}
	if _, err := b.NightshiftRecipes(ctx); err == nil {
		t.Fatalf("expected JSON parse error for NightshiftRecipes")
	}
	if _, err := b.SwarmStatus(ctx, "latest"); err == nil {
		t.Fatalf("expected JSON parse error for SwarmStatus")
	}

	// 4. Output truncation
	b.MaxOutputBytes = 16
	b.ExecFn = func(ctx context.Context, bin string, args []string) (string, string, int, error) {
		return strings.Repeat("x", 100), strings.Repeat("e", 100), 0, nil
	}
	res, err = b.CancelTask(ctx, "task-1")
	if err != nil {
		t.Fatalf("CancelTask unexpected err: %v", err)
	}
	if len(res.Stdout) != 16 || len(res.Stderr) != 16 {
		t.Fatalf("expected output truncated to 16 bytes, got stdout=%d stderr=%d", len(res.Stdout), len(res.Stderr))
	}

	// 5. Missing binary without ExecFn
	bReal := NewCLIBridge("")
	bReal.HomeDirFn = func() string { return t.TempDir() }
	bReal.LookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	if _, err := bReal.CancelTask(ctx, "task-1"); err == nil {
		t.Fatalf("expected error when binary is missing and ExecFn is nil")
	}
}

func assertCall(t *testing.T, gotBin string, gotArgs []string, wantBin string, wantArgs []string) {
	t.Helper()
	if gotBin != wantBin {
		t.Fatalf("bin = %q, want %q", gotBin, wantBin)
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("args = %#v, want %#v", gotArgs, wantArgs)
	}
}
