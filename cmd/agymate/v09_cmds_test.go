package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/rpc"
)

func TestResolveCWDWorkspace(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	got, err := resolveCWDWorkspace("", true)
	if err != nil || got != filepath.Clean(wd) {
		t.Fatalf("resolveCWDWorkspace('', true) = (%q, %v), want %q", got, err, filepath.Clean(wd))
	}
	gotAll, err := resolveCWDWorkspace("", false)
	if err != nil || gotAll != "all" {
		t.Fatalf("resolveCWDWorkspace('', false) = (%q, %v), want all", gotAll, err)
	}
	gotDot, err := resolveCWDWorkspace(".", false)
	if err != nil || gotDot != filepath.Clean(wd) {
		t.Fatalf("resolveCWDWorkspace('.', false) = (%q, %v), want %q", gotDot, err, filepath.Clean(wd))
	}
}

func TestFormatQuotaRunwayCLI(t *testing.T) {
	bMin := rpc.QuotaBucket{
		ExhaustsBeforeReset: true,
		HoursUntilEmpty:     0.7,
		BurnPctPerHour:      25.5,
	}
	if got := formatQuotaRunwayCLI(bMin); !strings.Contains(got, "42 分钟") {
		t.Fatalf("formatQuotaRunwayCLI(<1h) = %q, want minutes", got)
	}

	bHour := rpc.QuotaBucket{
		ExhaustsBeforeReset: true,
		HoursUntilEmpty:     2.4,
		BurnPctPerHour:      12.0,
	}
	if got := formatQuotaRunwayCLI(bHour); !strings.Contains(got, "2.4 小时") {
		t.Fatalf("formatQuotaRunwayCLI(>=1h) = %q, want hours", got)
	}

	bDis := rpc.QuotaBucket{Disabled: true}
	if got := formatQuotaRunwayCLI(bDis); got != "受上级窗口限制" {
		t.Fatalf("formatQuotaRunwayCLI(disabled) = %q", got)
	}
}

func TestApplyConfigDesktopMenuBarMode(t *testing.T) {
	cfg := config.DefaultConfig()
	for _, valid := range []string{"quota", "quota_eta", "cost", "off"} {
		if err := applyConfigKeyValue(&cfg, "desktop.menuBarMode", valid); err != nil {
			t.Fatalf("applyConfigKeyValue(desktop.menuBarMode=%q) error: %v", valid, err)
		}
		if cfg.Desktop.MenuBarMode != valid {
			t.Fatalf("cfg.Desktop.MenuBarMode = %q, want %q", cfg.Desktop.MenuBarMode, valid)
		}
	}
	if err := applyConfigKeyValue(&cfg, "desktop.menuBarMode", "invalid_mode"); err == nil {
		t.Fatalf("expected error for invalid desktop.menuBarMode")
	}
}
