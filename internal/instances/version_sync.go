package instances

import (
	"fmt"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

// ProfileSyncResult describes one isolated profile's convergence to the installed client.
type ProfileSyncResult struct {
	Profile      string   `json:"profile"`
	Status       string   `json:"status"` // synced | up-to-date | running | restarted | error
	OldVersion   string   `json:"oldVersion,omitempty"`
	NewVersion   string   `json:"newVersion,omitempty"`
	CachesPurged []string `json:"cachesPurged,omitempty"`
	NeedsRestart bool     `json:"needsRestart,omitempty"`
	Error        string   `json:"error,omitempty"`
}

// SyncReport aggregates one convergence pass across isolated profiles.
type SyncReport struct {
	InstalledVersion string              `json:"installedVersion,omitempty"`
	Checked          int                 `json:"checked"`
	Synced           int                 `json:"synced"`
	UpToDate         int                 `json:"upToDate"`
	Restarted        int                 `json:"restarted"`
	Results          []ProfileSyncResult `json:"results"`
	Errors           []string            `json:"errors,omitempty"`
}

// SyncOptions configures a profile convergence pass.
type SyncOptions struct {
	// Profiles limits the pass to specific profile IDs. Empty means every discovered profile.
	Profiles []string `json:"profiles,omitempty"`
	// RestartRunning gracefully stops and relaunches running windows so they pick up the
	// newly installed bundle, then purges their stale Chromium caches during relaunch.
	RestartRunning bool `json:"restartRunning,omitempty"`
}

// SyncProfiles converges isolated profiles to the installed Antigravity bundle.
//
// Antigravity's Squirrel auto-updater replaces /Applications/Antigravity.app in place
// and relaunches only the main window. Every sandbox shares that same bundle, so after an
// update a stopped profile still owns Chromium caches from the previous Electron build and
// profile.json records the old version. For stopped profiles this pass is always safe:
// it purges ephemeral caches, repairs home symlinks/shell bridges, refreshes shared
// .gemini assets, records the new version and re-suppresses the sandbox updater. Running
// windows are never touched unless RestartRunning is set, because they still execute the
// old binary and need a graceful restart to load the new one.
func SyncProfiles(cfg config.Config, opts SyncOptions) SyncReport {
	report := SyncReport{
		InstalledVersion: CurrentAppVersion(cfg),
		Results:          make([]ProfileSyncResult, 0, 8),
	}

	wanted := make(map[string]bool, len(opts.Profiles))
	for _, id := range opts.Profiles {
		if id = strings.TrimSpace(id); id != "" {
			wanted[id] = true
		}
	}
	seen := make(map[string]bool, len(wanted))

	for _, inst := range DiscoverAll(cfg) {
		if inst.Kind != KindProfile {
			continue
		}
		if len(wanted) > 0 && !wanted[inst.ID] {
			continue
		}
		seen[inst.ID] = true
		report.Checked++

		res := ProfileSyncResult{
			Profile:    inst.ID,
			OldVersion: inst.RecordedAppVersion,
			NewVersion: inst.AppVersion,
		}

		switch {
		case inst.Running && opts.RestartRunning:
			if err := StopProfile(cfg, inst.ID, false); err != nil {
				res.Status = "error"
				res.Error = err.Error()
				report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", inst.ID, err))
				break
			}
			// Give Electron a moment to release SingletonLock before relaunching.
			time.Sleep(300 * time.Millisecond)
			if _, err := LaunchProfile(cfg, inst.ID, "", false); err != nil {
				res.Status = "error"
				res.Error = err.Error()
				report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", inst.ID, err))
				break
			}
			res.Status = "restarted"
			report.Restarted++

		case inst.Running:
			res.Status = "running"
			res.NeedsRestart = inst.RuntimeStale ||
				(inst.RecordedAppVersion != "" && !sameAppVersion(inst.RecordedAppVersion, inst.AppVersion))

		default:
			hrep, err := HealProfileWithOptions(cfg, inst.ID, HealOptions{})
			if err != nil {
				res.Status = "error"
				res.Error = err.Error()
				report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", inst.ID, err))
				break
			}
			if hrep.NewVersion != "" {
				res.NewVersion = hrep.NewVersion
			}
			res.CachesPurged = hrep.CachesPurged
			res.NeedsRestart = hrep.NeedsRestart
			if hrep.VersionChanged || len(hrep.CachesPurged) > 0 || hrep.PolicyUpgraded ||
				len(hrep.SymlinksRepaired) > 0 || len(hrep.SymlinksMigrated) > 0 ||
				len(hrep.ShellBridgeUpdated) > 0 || len(hrep.GeminiSynced) > 0 || hrep.UpdaterSuppressed {
				res.Status = "synced"
				report.Synced++
			} else {
				res.Status = "up-to-date"
				report.UpToDate++
			}
		}

		report.Results = append(report.Results, res)
	}

	for id := range wanted {
		if seen[id] {
			continue
		}
		if id == KindMain || id == KindIDE {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", id, ErrReadOnlyLifecycle))
			continue
		}
		report.Errors = append(report.Errors, fmt.Sprintf("%s: 未找到该隔离实例", id))
	}
	return report
}

// ResumeProfiles relaunches the given stopped isolated profiles, spacing launches so a
// post-update restore does not spike CPU by starting every Electron window at once.
// Running, missing, and reserved (main/ide) slots are skipped.
func ResumeProfiles(cfg config.Config, ids []string) (started []string, skipped []string, errors []string) {
	running := make(map[string]bool)
	known := make(map[string]Instance)
	for _, inst := range DiscoverAll(cfg) {
		if inst.Kind != KindProfile {
			continue
		}
		known[inst.ID] = inst
		if inst.Running {
			running[inst.ID] = true
		}
	}

	first := true
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if err := ValidateProfileName(id); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		if _, ok := known[id]; !ok {
			skipped = append(skipped, id)
			continue
		}
		if running[id] {
			skipped = append(skipped, id)
			continue
		}
		if !first {
			time.Sleep(600 * time.Millisecond)
		}
		first = false
		if _, err := LaunchProfile(cfg, id, "", false); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		started = append(started, id)
	}
	return started, skipped, errors
}
