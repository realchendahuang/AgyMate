package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func TestFormatDockCheckRemediationGuidance(t *testing.T) {
	bFalse := false
	bTrue := true
	// 1. Missing Xcode CLT + missing TCC -> actionable one-liners.
	platNoSwift := dock.PlatformInfo{Supported: true, AppInstalled: true, SwiftcPath: ""}
	hints := formatDockCheckRemediation(platNoSwift, 1, dock.HelperResponse{OK: false, Trusted: &bFalse, Error: "未检测到 swiftc"}, false, nil)
	joined := strings.Join(hints, "\n")
	if !strings.Contains(joined, "xcode-select --install") {
		t.Fatalf("expected xcode-select hint, got:\n%s", joined)
	}
	if !strings.Contains(joined, "Privacy_Accessibility") {
		t.Fatalf("expected accessibility hint, got:\n%s", joined)
	}

	// 2. Check OK but missing connected folders, missing shell-mcp, and guardian fail-closed.
	platOK := dock.PlatformInfo{Supported: true, AppInstalled: true, SwiftcPath: "/usr/bin/swiftc", HelperBuilt: true}
	hintsOK := formatDockCheckRemediation(
		platOK,
		0,
		dock.HelperResponse{OK: true, Trusted: &bTrue, ConnectedFolders: nil},
		false,
		&dock.FleetGuardianSnapshot{Mode: "pause", FailClosed: true, PolicyError: "策略损坏"},
	)
	joinedOK := strings.Join(hintsOK, "\n")
	for _, want := range []string{
		"agymate dock setup-roots",
		"agymate dock install-shell-mcp",
		"agymate dock guardian policy init",
	} {
		if !strings.Contains(joinedOK, want) {
			t.Fatalf("expected %q in hints, got:\n%s", want, joinedOK)
		}
	}
}

func TestFormatDockStatusHints(t *testing.T) {
	snap := dock.Snapshot{
		Platform: dock.PlatformInfo{
			Supported:    true,
			AppInstalled: true,
			HelperBuilt:  false,
			SwiftcPath:   "",
		},
	}
	hints := formatDockStatusHints(snap, false, &dock.FleetGuardianSnapshot{FailClosed: true})
	joined := strings.Join(hints, "\n")
	for _, want := range []string{
		"xcode-select --install",
		"agymate dock install-shell-mcp",
		"agymate dock guardian policy init",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in status hints, got:\n%s", want, joined)
		}
	}
}

func TestApplyConfigKeyValueRejectsUnsafeProfilesDir(t *testing.T) {
	cfg := config.DefaultConfig()
	for _, bad := range []string{"/", "~", "/etc"} {
		if err := applyConfigKeyValue(&cfg, "paths.profilesDir", bad); err == nil {
			t.Fatalf("expected applyConfigKeyValue to reject profilesDir=%q", bad)
		}
	}
}

func TestDockOccamLayeringAndHiddenCommands(t *testing.T) {
	root := buildRootCmd()
	dockCmd, _, err := root.Find([]string{"dock"})
	if err != nil || dockCmd == nil || dockCmd.Name() != "dock" {
		t.Fatalf("expected dock subcommand, got cmd=%v err=%v", dockCmd, err)
	}

	visible := 0
	visibleSet := map[string]bool{}
	for _, sub := range dockCmd.Commands() {
		if !sub.Hidden {
			visible++
			visibleSet[sub.Name()] = true
		}
	}
	if visible > 24 {
		t.Fatalf("expected <= 24 visible dock subcommands after Occam layering, got %d (%v)", visible, visibleSet)
	}
	coreVisible := []string{
		"run", "mode", "on", "off", "auto", "status", "check", "batch", "watch", "peek", "steer", "cancel",
		"gc", "perf", "chat", "media", "install-shim",
		"install-shell-mcp", "guardian", "mcp", "shell-mcp", "debug",
	}
	for _, name := range coreVisible {
		if !visibleSet[name] {
			t.Errorf("expected core command %q to remain visible in `agymate dock --help`", name)
		}
	}

	hiddenCommands := []string{
		"dump",
		"dismiss-backup",
		"dismiss-backup-prompt",
		"conv-activity",
		"conv-health",
		"prepare-pool",
		"pool-free",
		"pool-status",
		"setup-roots",
		"connect-folder",
		"build-helper",
		"rename-conv",
		"read-model",
		"print-mcp-config",
		"followup",
		"stop",
		"resume",
		"batches",
		"list",
		"resolve-mount",
	}
	for _, name := range hiddenCommands {
		cmd, rest, ferr := root.Find([]string{"dock", name})
		if ferr != nil || cmd == nil || cmd == dockCmd || len(rest) > 0 {
			t.Errorf("expected hidden command `agymate dock %s` to resolve cleanly via root.Find, got cmd=%v rest=%v err=%v", name, cmd, rest, ferr)
			continue
		}
		if !cmd.Hidden {
			t.Errorf("expected debug/ops command `agymate dock %s` to have Hidden=true", name)
		}
	}

	// Verify `agymate dock debug` lists hidden commands.
	var dbgBuf bytes.Buffer
	root.SetOut(&dbgBuf)
	root.SetErr(&dbgBuf)
	root.SetArgs([]string{"dock", "debug"})
	if err := root.Execute(); err != nil {
		t.Fatalf("agymate dock debug failed: %v", err)
	}
	dbgOut := dbgBuf.String()
	for _, want := range []string{"agymate dock dump", "agymate dock prepare-pool", "agymate dock conv-health"} {
		if !strings.Contains(dbgOut, want) {
			t.Fatalf("expected %q in `agymate dock debug` output, got:\n%s", want, dbgOut)
		}
	}
}

func TestInitCommandDryRunJSON(t *testing.T) {
	root := buildRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{"init", "--dry-run", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("agymate init --dry-run --json failed: %v\noutput: %s", err, buf.String())
	}

	var rep initReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("agymate init --dry-run --json emitted invalid JSON: %v\nraw:\n%s", err, buf.String())
	}
	if !rep.DryRun {
		t.Fatalf("expected dry_run=true in report")
	}
	if rep.OS == "" || rep.OSLabel == "" || rep.Arch == "" {
		t.Fatalf("expected populated OS metadata, got %+v", rep)
	}
	if len(rep.Backends) == 0 {
		t.Fatalf("expected probed backends in report, got empty")
	}
	if !rep.Shim.DryRun || !rep.ShellMCP.DryRun {
		t.Fatalf("expected shim/shell_mcp dry_run=true, got shim=%+v mcp=%+v", rep.Shim, rep.ShellMCP)
	}
	if len(rep.NextSteps) == 0 {
		t.Fatalf("expected next_steps guidance in report")
	}

	// Verify OS-specific guidance for macOS / Windows / Linux.
	macSteps := strings.Join(buildInitNextSteps("darwin", dock.PlatformInfo{Supported: true, AppInstalled: true}, true, true, "/tmp/gemini-shell-mcp", false), "\n")
	if !strings.Contains(macSteps, "Privacy_Accessibility") || !strings.Contains(macSteps, "/tmp/gemini-shell-mcp") {
		t.Fatalf("expected macOS accessibility + MCP bind path in next steps, got:\n%s", macSteps)
	}
	winSteps := strings.Join(buildInitNextSteps("windows", dock.PlatformInfo{Supported: true, AppInstalled: true}, true, true, "", false), "\n")
	if !strings.Contains(winSteps, "agymate dock dump --json") {
		t.Fatalf("expected Windows dump hint in next steps, got:\n%s", winSteps)
	}
	linuxSteps := strings.Join(buildInitNextSteps("linux", dock.PlatformInfo{Supported: false}, true, true, "", false), "\n")
	if !strings.Contains(linuxSteps, "--backend gemini-cli|claude|codex|api") || !strings.Contains(linuxSteps, "gswarm") {
		t.Fatalf("expected Linux headless gswarm hint in next steps, got:\n%s", linuxSteps)
	}
}
