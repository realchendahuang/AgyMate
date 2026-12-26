package main

import (
	"context"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

func TestUpdateAgyCommandFlagsAndDispatch(t *testing.T) {
	origDiag := cliUpdaterDiagnose
	origFix := cliUpdaterFixPerms
	origApply := cliUpdaterApply
	t.Cleanup(func() {
		cliUpdaterDiagnose = origDiag
		cliUpdaterFixPerms = origFix
		cliUpdaterApply = origApply
	})

	diagCalled := false
	fixCalled := false
	applyCalled := false
	var capturedApply updater.ApplyOptions

	cliUpdaterDiagnose = func(_ context.Context, _ updater.Options) updater.Status {
		diagCalled = true
		return updater.Status{
			Supported:        true,
			AppPath:          "/Applications/Antigravity.app",
			AppExists:        true,
			InstalledVersion: "1.20.0",
			State:            updater.StateUpToDate,
		}
	}
	cliUpdaterFixPerms = func(_ context.Context, _ updater.Options, _ bool) (updater.ActionResult, error) {
		fixCalled = true
		return updater.ActionResult{Action: "fix_permissions", OK: true, Summary: "fixed"}, nil
	}
	cliUpdaterApply = func(_ context.Context, opts updater.ApplyOptions) (updater.ActionResult, error) {
		applyCalled = true
		capturedApply = opts
		return updater.ActionResult{Action: "apply_update", OK: true, DryRun: opts.DryRun, Summary: "applied"}, nil
	}

	// 1. Default status mode
	root := buildRootCmd()
	root.SetArgs([]string{"update-agy", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("update-agy --json failed: %v", err)
	}
	if !diagCalled {
		t.Fatalf("expected diagnose to be called")
	}

	root = buildRootCmd()
	root.SetArgs([]string{"update-agy", "--fix-permissions", "--dry-run"})
	if err := root.Execute(); err == nil || fixCalled {
		t.Fatal("dry-run must never repair ownership")
	}

	// 2. Fix permissions mode
	root = buildRootCmd()
	root.SetArgs([]string{"update-agy", "--fix-permissions", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("update-agy --fix-permissions failed: %v", err)
	}
	if !fixCalled {
		t.Fatalf("expected fix-permissions to be called")
	}

	// 3. Apply mode with --dry-run and --relaunch=false
	root = buildRootCmd()
	root.SetArgs([]string{"update-agy", "--apply", "--dry-run", "--relaunch=false", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("update-agy --apply failed: %v", err)
	}
	if !applyCalled || !capturedApply.DryRun || capturedApply.Relaunch {
		t.Fatalf("unexpected apply call: called=%v opts=%+v", applyCalled, capturedApply)
	}

	// 4. Mutually exclusive flags rejected
	root = buildRootCmd()
	root.SetArgs([]string{"update-agy", "--fix-permissions", "--apply"})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected error when both --fix-permissions and --apply are set")
	}
}

func TestFleetCommandDispatch(t *testing.T) {
	origCol := newFleetCollectorFn
	origBr := newFleetCLIBridgeFn
	t.Cleanup(func() {
		newFleetCollectorFn = origCol
		newFleetCLIBridgeFn = origBr
	})

	stateDir := t.TempDir()
	newFleetCollectorFn = func() *dock.FleetCollector {
		return dock.NewFleetCollector(stateDir)
	}

	var calls []string
	newFleetCLIBridgeFn = func() *dock.CLIBridge {
		return &dock.CLIBridge{
			ExecFn: func(_ context.Context, _ string, args []string) (string, string, int, error) {
				calls = append(calls, strings.Join(args, " "))
				if len(args) >= 2 && args[0] == "nightshift" && args[1] == "recipes" {
					return `{"ok":true,"recipes":[]}`, "", 0, nil
				}
				return `{"ok":true}`, "", 0, nil
			},
		}
	}

	// 1. fleet status
	root := buildRootCmd()
	root.SetArgs([]string{"fleet", "status", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet status failed: %v", err)
	}

	// 2. fleet guardian
	root = buildRootCmd()
	root.SetArgs([]string{"fleet", "guardian", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet guardian failed: %v", err)
	}

	// 3. fleet gc --dry-run
	root = buildRootCmd()
	root.SetArgs([]string{"fleet", "gc", "--dry-run", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet gc failed: %v", err)
	}

	// 4. fleet nightshift (recipes) and nightshift run
	root = buildRootCmd()
	root.SetArgs([]string{"fleet", "nightshift", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet nightshift recipes failed: %v", err)
	}

	root = buildRootCmd()
	root.SetArgs([]string{"fleet", "nightshift", "sidebar-gc", "--dry-run", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet nightshift run failed: %v", err)
	}

	want := []string{
		"guardian status --json",
		"gc --max-age-hours 6 --keep 15 --dry-run --json",
		"nightshift recipes --json",
		"nightshift run --recipe sidebar-gc --dry-run --json",
	}
	if strings.Join(calls, " | ") != strings.Join(want, " | ") {
		t.Fatalf("unexpected CLI calls:\ngot:  %v\nwant: %v", calls, want)
	}
}
