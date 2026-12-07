package main

import (
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestBuildProfileHealOptions(t *testing.T) {
	opts, err := buildProfileHealOptions(false, false, false, false, false, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.UpgradePolicy != "" || opts.MigrateShadowed || opts.Force || opts.SkipGeminiSync {
		t.Fatalf("unexpected default opts: %+v", opts)
	}

	opts, err = buildProfileHealOptions(false, true, false, false, false, "")
	if err != nil {
		t.Fatalf("unexpected error for --upgrade-links: %v", err)
	}
	if opts.UpgradePolicy != instances.SymlinkPolicyFull || !opts.MigrateShadowed {
		t.Fatalf("expected --upgrade-links to enable full + migrateShadowed, got %+v", opts)
	}

	opts, err = buildProfileHealOptions(true, false, true, false, true, "minimal")
	if err != nil {
		t.Fatalf("unexpected error for --sync-env --policy minimal: %v", err)
	}
	if opts.UpgradePolicy != instances.SymlinkPolicyMinimal || !opts.MigrateShadowed || !opts.Force || !opts.SkipGeminiSync {
		t.Fatalf("unexpected explicit policy opts: %+v", opts)
	}

	if _, err := buildProfileHealOptions(false, false, false, false, false, "invalid"); err == nil {
		t.Fatal("expected error for invalid --policy")
	}
}

func TestFormatHealReport(t *testing.T) {
	rep := instances.HealReport{
		Profile:            "bloyere",
		SkippedRunning:     true,
		PolicyBefore:       instances.SymlinkPolicyMinimal,
		PolicyAfter:        instances.SymlinkPolicyFull,
		PolicyUpgraded:     true,
		SymlinksRemoved:    []string{"Library/Keychains"},
		SymlinksRepaired:   []string{".ssh", "Code"},
		SymlinksMigrated:   []string{".config", ".local"},
		ShellBridgeUpdated: []string{".zshenv", ".bashrc"},
		BackupDir:          "/tmp/bloyere/migrated-backup/20261206",
		GeminiSynced:       []string{"GEMINI.md", "skills"},
	}
	out := formatHealReport(rep)
	for _, want := range []string{
		"[bloyere]",
		"运行中",
		"minimal -> full",
		"Library/Keychains",
		".ssh, Code",
		".config, .local",
		"Shell HOME 桥接",
		".zshenv, .bashrc",
		"migrated-backup/20261206",
		"GEMINI.md, skills",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in formatHealReport output:\n%s", want, out)
		}
	}

	noop := formatHealReport(instances.HealReport{Profile: "clean"})
	if !strings.Contains(noop, "无需变更") {
		t.Fatalf("expected no-op message, got:\n%s", noop)
	}
}

func TestCliProfileSyncStatus(t *testing.T) {
	cases := []struct {
		inst instances.Instance
		want string
	}{
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyNone}, "none"},
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyMinimal}, "minimal(建议升级)"},
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyMinimal, EnvDriftCount: 4}, "minimal(待同步 4 项)"},
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyFull, EnvDriftCount: 2}, "full(待同步 2 项)"},
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyFull, ShellBridgeMissing: true}, "full(待补齐Shell桥接)"},
		{instances.Instance{SymlinkPolicy: instances.SymlinkPolicyFull}, "full(完好)"},
	}
	for _, tc := range cases {
		if got := cliProfileSyncStatus(tc.inst); got != tc.want {
			t.Fatalf("cliProfileSyncStatus(%+v) = %q, want %q", tc.inst, got, tc.want)
		}
	}
}

func TestProfileCreateDefaultLinksPolicyIsFull(t *testing.T) {
	cmd := cmdProfile()
	createCmd, _, err := cmd.Find([]string{"create"})
	if err != nil || createCmd == nil {
		t.Fatalf("failed to find profile create subcommand: %v", err)
	}
	f := createCmd.Flags().Lookup("links")
	if f == nil {
		t.Fatal("expected --links flag on profile create")
	}
	if f.DefValue != instances.SymlinkPolicyFull {
		t.Fatalf("profile create --links default = %q, want %q", f.DefValue, instances.SymlinkPolicyFull)
	}
}
