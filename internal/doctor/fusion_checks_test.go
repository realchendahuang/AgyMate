package doctor

import (
	"context"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

func TestBuildAgyUpdaterCheck(t *testing.T) {
	orig := updaterDiagnoseFn
	t.Cleanup(func() { updaterDiagnoseFn = orig })
	cfg := config.DefaultConfig()

	// 1. Ownership mismatch / blocked_permissions -> warn with FixCommand
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:         true,
			AppExists:         true,
			InstalledVersion:  "1.20.0",
			OwnerName:         "root",
			CurrentUser:       "alice",
			OwnershipMismatch: true,
			State:             updater.StateBlockedPermissions,
			FixCommand:        "agymate update-agy --fix-permissions",
		}
	}
	c := buildAgyUpdaterCheck(cfg)
	if c.ID != "agy-updater" || c.Status != "warn" || !strings.Contains(c.Detail, "agymate update-agy --fix-permissions") {
		t.Fatalf("expected warn with FixCommand, got %+v", c)
	}

	// 2. Corrupted pending update -> error
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:      true,
			AppExists:      true,
			State:          updater.StateCorruptedPending,
			PendingZipPath: "/tmp/pending.zip",
			Issues:         []updater.Issue{{Code: updater.IssueSHA512Mismatch, Summary: "SHA-512 mismatch"}},
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "error" || !strings.Contains(c.Detail, "SHA-512 mismatch") {
		t.Fatalf("expected error on corrupted_pending, got %+v", c)
	}

	// 3. PendingExists && UpdateAvailable -> warn with agymate update-agy --apply hint
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:        true,
			AppExists:        true,
			InstalledVersion: "1.20.0",
			PendingExists:    true,
			PendingVersion:   "1.21.0",
			UpdateAvailable:  true,
			State:            updater.StatePendingReady,
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "warn" || !strings.Contains(c.Detail, "agymate update-agy --apply") {
		t.Fatalf("expected warn with apply hint, got %+v", c)
	}

	// 4. Healthy -> ok
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:        true,
			AppExists:        true,
			InstalledVersion: "1.21.0",
			State:            updater.StateUpToDate,
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "ok" {
		t.Fatalf("expected ok when up_to_date, got %+v", c)
	}
}

func TestBuildGeminiDockFusionCheck(t *testing.T) {
	origTC := cliToolchainStatusFn
	origFleet := fleetCollectFn
	origGuardian := guardianStatusFn
	t.Cleanup(func() {
		cliToolchainStatusFn = origTC
		fleetCollectFn = origFleet
		guardianStatusFn = origGuardian
	})

	// 1. Missing toolchain -> warn
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.FleetToolchain{Installed: false, Commands: map[string]string{}}
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.FleetSnapshot{StateDir: "/tmp/state"}
	}
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{Mode: "balanced"}
	}
	c := buildGeminiDockFusionCheck()
	if c.ID != "geminidock-fusion" || c.Status != "warn" {
		t.Fatalf("expected warn when toolchain missing, got %+v", c)
	}

	// 2. Installed toolchain + LaunchAgent installed but stopped -> warn
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.FleetToolchain{
			Installed: true,
			BinDir:    "builtin",
			Commands:  map[string]string{"agymate": "native"},
		}
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.FleetSnapshot{StateDir: "/tmp/state"}
	}
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "balanced",
			LaunchAgentInstalled: true,
			Running:              false,
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "warn" || !strings.Contains(c.Summary, "未运行") {
		t.Fatalf("expected warn when guardian stopped, got %+v", c)
	}

	// 3. Installed toolchain + Guardian running -> ok
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "strict",
			LaunchAgentInstalled: true,
			Running:              true,
			ApprovedCount:        12,
			BlockedCount:         2,
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "ok" || !strings.Contains(c.Summary, "运行中") || !strings.Contains(c.Summary, "strict") {
		t.Fatalf("expected ok when toolchain & guardian running, got %+v", c)
	}
}
