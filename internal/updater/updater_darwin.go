//go:build darwin

package updater

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type updateInfoJSON struct {
	FileName              string `json:"fileName"`
	SHA512                string `json:"sha512"`
	IsAdminRightsRequired bool   `json:"isAdminRightsRequired"`
	Version               string `json:"version"`
}

// Diagnose inspects the macOS Antigravity.app installation, ownership, quarantine
// attributes, running state, and Squirrel/ShipIt pending update cache.
func Diagnose(ctx context.Context, opts Options) Status {
	appPath := resolveAppPath(opts)
	cacheDir := resolveCacheDir(opts)
	currentUID := os.Getuid()
	if opts.CurrentUID > 0 {
		currentUID = opts.CurrentUID
	}
	currentUser := strings.TrimSpace(opts.CurrentUser)
	if currentUser == "" {
		currentUser = lookupUsername(currentUID)
	}

	st := Status{
		Supported:   true,
		AppPath:     appPath,
		CacheDir:    cacheDir,
		CurrentUID:  currentUID,
		CurrentUser: currentUser,
		Issues:      []Issue{},
		CheckedAt:   resolveNow(opts).Unix(),
	}

	// 1. Inspect installed .app bundle.
	if fi, err := os.Stat(appPath); err == nil && fi.IsDir() {
		st.AppExists = true
		if stat, ok := fi.Sys().(*syscall.Stat_t); ok {
			st.OwnerUID = int(stat.Uid)
			st.OwnerName = lookupUsername(st.OwnerUID)
			if st.OwnerUID != st.CurrentUID {
				st.OwnershipMismatch = true
				st.FixCommand = buildFixCommand(st.CurrentUser, st.AppPath)
				st.Issues = append(st.Issues, Issue{
					Code:     IssueOwnerMismatch,
					Severity: SeverityError,
					Summary:  fmt.Sprintf("%s is owned by %s (uid %d) instead of %s (uid %d)", st.AppPath, st.OwnerName, st.OwnerUID, st.CurrentUser, st.CurrentUID),
					Hint:     fmt.Sprintf("Fix ownership with: %s", st.FixCommand),
				})
			}
		}

		// Check com.apple.quarantine extended attribute.
		if opts.CheckQuarantineFunc != nil {
			st.QuarantinePresent = opts.CheckQuarantineFunc(ctx, appPath)
		} else {
			st.QuarantinePresent = hasQuarantineAttr(ctx, appPath, opts.RunCommandFunc)
		}
		if st.QuarantinePresent {
			st.Issues = append(st.Issues, Issue{
				Code:     IssueQuarantinePresent,
				Severity: SeverityWarning,
				Summary:  fmt.Sprintf("%s has com.apple.quarantine attribute set", st.AppPath),
				Hint:     fmt.Sprintf("Clear quarantine if updates or launches fail: xattr -dr com.apple.quarantine %s", shellSingleQuote(st.AppPath)),
			})
		}

		// Parse installed Info.plist.
		plistPath := filepath.Join(appPath, "Contents", "Info.plist")
		info, err := ParseInfoPlistFile(ctx, plistPath, opts.RunCommandFunc)
		if err != nil {
			st.Issues = append(st.Issues, Issue{
				Code:     IssuePlistParseError,
				Severity: SeverityWarning,
				Summary:  fmt.Sprintf("Failed to parse %s: %v", plistPath, err),
				Hint:     "Verify the Antigravity.app bundle is intact.",
			})
		} else {
			st.InstalledVersion = info.ShortVersion
			st.InstalledBuild = info.BuildVersion
		}
	} else {
		st.Issues = append(st.Issues, Issue{
			Code:     IssueAppNotInstalled,
			Severity: SeverityError,
			Summary:  fmt.Sprintf("%s was not found", st.AppPath),
			Hint:     "Install Antigravity.app into /Applications or specify a custom AppPath.",
		})
	}

	// 2. Check if Antigravity is currently running from AppPath.
	if opts.IsRunningFunc != nil {
		st.AppRunning = opts.IsRunningFunc(ctx, appPath)
	} else if st.AppExists {
		st.AppRunning = isAppRunning(ctx, appPath, opts.RunCommandFunc)
	}
	if st.AppRunning {
		st.Issues = append(st.Issues, Issue{
			Code:     IssueAppRunning,
			Severity: SeverityInfo,
			Summary:  "Antigravity is currently running",
			Hint:     "Quit Antigravity (or enable QuitRunning) before replacing the bundle.",
		})
	}

	// 3. Inspect Squirrel.Mac / ShipIt pending update cache.
	pendingDir := filepath.Join(cacheDir, "pending")
	metaPath := filepath.Join(pendingDir, "update-info.json")
	var meta updateInfoJSON
	metaCorrupted := false

	raw, readErr := os.ReadFile(metaPath)
	if readErr != nil {
		if !errors.Is(readErr, os.ErrNotExist) {
			metaCorrupted = true
			st.Issues = append(st.Issues, Issue{
				Code:     IssuePendingCorrupted,
				Severity: SeverityError,
				Summary:  fmt.Sprintf("Failed to read pending/update-info.json: %v", readErr),
				Hint:     "Check permissions on the update cache or remove the pending directory to re-download.",
			})
		}
	} else {
		if err := json.Unmarshal(raw, &meta); err != nil {
			metaCorrupted = true
			st.Issues = append(st.Issues, Issue{
				Code:     IssuePendingCorrupted,
				Severity: SeverityError,
				Summary:  fmt.Sprintf("Malformed pending/update-info.json: %v", err),
				Hint:     "Remove the corrupted pending cache and let Antigravity re-download the update.",
			})
		} else {
			st.ExpectedSHA512 = strings.TrimSpace(meta.SHA512)
			st.IsAdminRightsRequired = meta.IsAdminRightsRequired
			if st.ExpectedSHA512 == "" {
				metaCorrupted = true
				st.Issues = append(st.Issues, Issue{
					Code:     IssueSHA512Missing,
					Severity: SeverityError,
					Summary:  "pending/update-info.json is missing a non-empty sha512 digest",
					Hint:     "Remove the incomplete pending cache and let Antigravity re-download the update.",
				})
			}
		}
	}

	zipCandidates := []string{}
	if fn := strings.TrimSpace(meta.FileName); fn != "" && filepath.Base(fn) == fn && !strings.Contains(fn, "/") && !strings.Contains(fn, `\`) {
		zipCandidates = append(zipCandidates, filepath.Join(pendingDir, fn))
	}
	zipCandidates = append(zipCandidates,
		filepath.Join(pendingDir, "Antigravity.zip"),
		filepath.Join(cacheDir, "update.zip"),
	)

	var foundZip string
	var foundSize int64
	for _, cand := range zipCandidates {
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			foundZip = cand
			foundSize = fi.Size()
			break
		}
	}

	pendingCorrupted := metaCorrupted
	if foundZip != "" {
		st.PendingExists = true
		st.PendingZipPath = foundZip
		st.PendingSizeBytes = foundSize

		if actual, err := ComputeFileSHA512Base64(foundZip); err == nil {
			st.ActualSHA512 = actual
			if st.ExpectedSHA512 != "" {
				st.SHA512Valid = subtle.ConstantTimeCompare([]byte(actual), []byte(st.ExpectedSHA512)) == 1
				if !st.SHA512Valid {
					st.Issues = append(st.Issues, Issue{
						Code:     IssueSHA512Mismatch,
						Severity: SeverityError,
						Summary:  "Pending update archive SHA-512 checksum does not match update-info.json",
						Hint:     "Delete the corrupted pending cache and let Antigravity re-download the update.",
					})
				}
			} else if !metaCorrupted {
				// update-info.json is missing entirely (e.g. deleted or fallback update.zip):
				// fail closed and report missing checksum rather than claiming pending_ready.
				st.SHA512Valid = false
				st.Issues = append(st.Issues, Issue{
					Code:     IssueSHA512Missing,
					Severity: SeverityError,
					Summary:  "Pending update archive has no accompanying update-info.json SHA-512 checksum",
					Hint:     "Re-download the update via Antigravity so update-info.json is present for integrity verification.",
				})
			}
		} else {
			pendingCorrupted = true
			st.Issues = append(st.Issues, Issue{
				Code:     IssuePendingCorrupted,
				Severity: SeverityError,
				Summary:  fmt.Sprintf("Failed to hash pending archive: %v", err),
			})
		}

		zipInfo, err := ReadInfoPlistFromZip(ctx, foundZip, opts.RunCommandFunc)
		if err != nil {
			pendingCorrupted = true
			st.Issues = append(st.Issues, Issue{
				Code:     IssuePendingCorrupted,
				Severity: SeverityError,
				Summary:  fmt.Sprintf("Pending update archive is invalid or unreadable: %v", err),
				Hint:     "Remove the pending zip file and trigger a fresh update download.",
			})
		} else {
			st.PendingVersion = zipInfo.ShortVersion
			if st.PendingVersion == "" && meta.Version != "" {
				st.PendingVersion = strings.TrimSpace(meta.Version)
			}
		}
	}

	// 4. Determine whether an update is available.
	if st.PendingExists && st.PendingVersion != "" {
		if !st.AppExists || st.InstalledVersion == "" {
			st.UpdateAvailable = true
		} else {
			st.UpdateAvailable = CompareSemver(st.PendingVersion, st.InstalledVersion) > 0
		}
	}

	// 5. Compute overall state (fail-closed when pending checksum/metadata is missing or invalid).
	switch {
	case !st.AppExists:
		st.State = StateNotInstalled
	case (st.PendingExists && (!st.SHA512Valid || pendingCorrupted)) || metaCorrupted:
		st.State = StateCorruptedPending
	case st.OwnershipMismatch:
		st.State = StateBlockedPermissions
	case st.PendingExists && st.UpdateAvailable:
		st.State = StatePendingReady
	default:
		st.State = StateUpToDate
	}

	return st
}

// FixPermissions repairs ownership of AppPath so Squirrel.Mac / ShipIt and
// user-level updates can replace the bundle cleanly.
func FixPermissions(ctx context.Context, opts Options, interactive bool) (ActionResult, error) {
	appPath := resolveAppPath(opts)
	res := ActionResult{
		Action:  "fix_permissions",
		AppPath: appPath,
	}

	if err := validateAppPath(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}
	if err := ensureNotSymlink(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}

	st := Diagnose(ctx, opts)
	res.Status = &st

	if !st.AppExists {
		res.Summary = fmt.Sprintf("%s is not installed", appPath)
		return res, fmt.Errorf("%w: %s", ErrAppNotInstalled, appPath)
	}
	if !st.OwnershipMismatch {
		res.OK = true
		res.Changed = false
		res.Summary = fmt.Sprintf("%s is already owned by %s", appPath, st.CurrentUser)
		return res, nil
	}

	if err := validateUsername(st.CurrentUser); err != nil {
		res.Summary = err.Error()
		return res, err
	}

	fixCmd := buildFixCommand(st.CurrentUser, appPath)
	res.FixCommand = fixCmd

	if !interactive {
		res.Summary = "Administrator authorization is required to change ownership"
		return res, fmt.Errorf("%w: run %s", ErrPermissionDenied, fixCmd)
	}

	// Build strictly escaped shell command and execute via macOS native admin prompt.
	shellCmd := fmt.Sprintf("chown -R %s %s",
		shellSingleQuote(st.CurrentUser+":staff"),
		shellSingleQuote(appPath),
	)
	script := fmt.Sprintf(`do shell script "%s" with administrator privileges`, appleScriptEscape(shellCmd))
	res.Steps = append(res.Steps, "Requested macOS administrator authorization via osascript")

	out, err := runCommand(ctx, opts.RunCommandFunc, "osascript", "-e", script)
	if err != nil {
		res.Summary = fmt.Sprintf("Failed to fix permissions via osascript: %v", err)
		return res, fmt.Errorf("osascript chown failed: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}

	after := Diagnose(ctx, opts)
	res.Status = &after
	res.Changed = true
	res.OK = !after.OwnershipMismatch
	if res.OK {
		res.Steps = append(res.Steps, fmt.Sprintf("Changed ownership of %s to %s:staff", appPath, st.CurrentUser))
		res.Summary = fmt.Sprintf("Fixed ownership of %s to %s:staff", appPath, st.CurrentUser)
		return res, nil
	}
	res.Summary = "Ownership command completed but ownership mismatch persists"
	return res, fmt.Errorf("%w: ownership of %s is still %s", ErrPermissionDenied, appPath, after.OwnerName)
}

// LaunchTerminalUpdater opens macOS Terminal.app in the foreground to run the
// sudo chown / agymate update-agy command interactively so background LaunchAgents
// never hang on hidden authtrampoline dialogs or time out HTTP requests.
func LaunchTerminalUpdater(ctx context.Context, opts Options, apply bool) (ActionResult, error) {
	appPath := resolveAppPath(opts)
	action := "fix_permissions"
	if apply {
		action = "apply_update"
	}
	res := ActionResult{
		Action:  action,
		AppPath: appPath,
	}
	if err := validateAppPath(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}
	if err := ensureNotSymlink(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}

	st := Diagnose(ctx, opts)
	res.Status = &st
	res.PreviousVersion = st.InstalledVersion
	res.NewVersion = st.PendingVersion
	res.FixCommand = st.FixCommand

	if !st.AppExists {
		res.Summary = fmt.Sprintf("%s is not installed", appPath)
		return res, fmt.Errorf("%w: %s", ErrAppNotInstalled, appPath)
	}
	if apply {
		if !st.PendingExists {
			res.Summary = "No pending update archive found"
			return res, ErrNoPendingUpdate
		}
		if st.ExpectedSHA512 == "" {
			res.Summary = "Refusing to apply update: missing or unreadable SHA-512 checksum"
			return res, ErrMissingSHA512
		}
		if !st.SHA512Valid {
			res.Summary = "Refusing to apply update: SHA-512 checksum mismatch"
			return res, ErrSHA512Mismatch
		}
	}
	if err := validateUsername(st.CurrentUser); err != nil {
		res.Summary = err.Error()
		return res, err
	}

	agymateBin := "agymate"
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "agymate")
		if _, serr := os.Stat(cand); serr == nil {
			agymateBin = cand
		}
	}

	var cmds []string
	if st.OwnershipMismatch {
		cmds = append(cmds, fmt.Sprintf("sudo chown -R %s %s",
			shellSingleQuote(st.CurrentUser+":staff"),
			shellSingleQuote(appPath),
		))
	}
	if apply {
		cmds = append(cmds, fmt.Sprintf("%s update-agy --apply --interactive=false", shellSingleQuote(agymateBin)))
	} else {
		cmds = append(cmds, fmt.Sprintf("%s update-agy", shellSingleQuote(agymateBin)))
	}
	shellLine := strings.Join(cmds, " && ")
	script := fmt.Sprintf(
		`tell application "Terminal"
activate
do script "%s"
end tell`,
		appleScriptEscape(shellLine),
	)
	out, err := runCommand(ctx, opts.RunCommandFunc, "osascript", "-e", script)
	if err != nil {
		res.Summary = fmt.Sprintf("Failed to open Terminal: %v", err)
		return res, fmt.Errorf("open Terminal failed: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}
	res.OK = true
	res.Changed = false
	res.Steps = append(res.Steps, "Opened Terminal.app in foreground to complete privileged update")
	if apply {
		res.Summary = "已打开终端执行一键安全更新，请在终端中输入密码或使用触控 ID 确认"
	} else {
		res.Summary = "已打开终端修复目录权限，请在终端中输入密码或使用触控 ID 确认"
	}
	return res, nil
}

// ApplyPendingUpdate validates and applies a downloaded Antigravity pending zip
// archive with fail-closed SHA-512 verification, zip-slip protection, fail-closed
// codesign verification, DryRun planning, and atomic backup/rollback replacement.
func ApplyPendingUpdate(ctx context.Context, opts ApplyOptions) (ActionResult, error) {
	appPath := resolveAppPath(opts.Options)
	cacheDir := resolveCacheDir(opts.Options)
	res := ActionResult{
		Action:  "apply_update",
		DryRun:  opts.DryRun,
		AppPath: appPath,
	}

	if err := validateAppPath(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}
	if err := ensureNotSymlink(appPath); err != nil {
		res.Summary = err.Error()
		return res, err
	}

	// a) Diagnose first and enforce fail-closed gates.
	st := Diagnose(ctx, opts.Options)
	res.Status = &st
	res.PreviousVersion = st.InstalledVersion
	res.NewVersion = st.PendingVersion
	res.FixCommand = st.FixCommand

	if !st.PendingExists {
		res.Summary = "No pending update archive found"
		return res, ErrNoPendingUpdate
	}

	// Hard fail-closed checksum gates: NEVER bypassed even when Force is true.
	if st.ExpectedSHA512 == "" {
		res.Summary = "Refusing to apply update: missing or unreadable SHA-512 checksum in update-info.json"
		return res, ErrMissingSHA512
	}
	if !st.SHA512Valid {
		res.Summary = "Refusing to apply update: SHA-512 checksum mismatch"
		return res, fmt.Errorf("%w: expected %s, got %s", ErrSHA512Mismatch, st.ExpectedSHA512, st.ActualSHA512)
	}
	res.Steps = append(res.Steps, "Verified pending archive SHA-512 checksum against update-info.json")

	if !opts.Force && st.AppExists && st.InstalledVersion != "" && st.PendingVersion != "" &&
		CompareSemver(st.PendingVersion, st.InstalledVersion) <= 0 {
		res.OK = true
		res.Changed = false
		res.Summary = fmt.Sprintf("Installed version %s is already up to date (pending: %s)", st.InstalledVersion, st.PendingVersion)
		return res, nil
	}

	// Check ownership gate for non-DryRun execution.
	if st.OwnershipMismatch && !opts.DryRun {
		if opts.AllowPrivilegePrompt {
			fixRes, err := FixPermissions(ctx, opts.Options, true)
			res.Steps = append(res.Steps, fixRes.Steps...)
			if err != nil {
				res.Summary = "Failed to repair application permissions before applying update"
				return res, err
			}
			st = Diagnose(ctx, opts.Options)
			res.Status = &st
		} else {
			res.Summary = "Application ownership mismatch blocks replacement"
			return res, fmt.Errorf("%w: run %s", ErrPermissionDenied, st.FixCommand)
		}
	}

	// b) Pre-validate zip archive for zip-slip before extraction.
	parentDir := filepath.Dir(appPath)
	tmpDir, err := os.MkdirTemp(parentDir, ".agymate-updater-*")
	if err != nil {
		if opts.DryRun {
			tmpDir, err = os.MkdirTemp("", "agymate-updater-dryrun-*")
		}
		if err != nil {
			res.Summary = fmt.Sprintf("Failed to create staging directory: %v", err)
			return res, fmt.Errorf("create staging dir: %w", err)
		}
	}
	defer os.RemoveAll(tmpDir)

	if err := ValidateZipSafe(st.PendingZipPath, tmpDir); err != nil {
		res.Summary = fmt.Sprintf("Pending archive failed safety validation: %v", err)
		return res, err
	}
	res.Steps = append(res.Steps, "Validated pending zip archive against path traversal (zip-slip)")

	// Extract into same-volume temporary directory.
	if err := extractArchive(ctx, st.PendingZipPath, tmpDir, opts); err != nil {
		res.Summary = fmt.Sprintf("Failed to extract pending archive: %v", err)
		return res, err
	}
	res.Steps = append(res.Steps, "Extracted pending archive into staging directory")

	// c) Verify extracted Antigravity.app/Contents/Info.plist and fail-closed codesign.
	extractedApp, err := locateExtractedApp(tmpDir)
	if err != nil {
		res.Summary = err.Error()
		return res, err
	}
	extractedPlist := filepath.Join(extractedApp, "Contents", "Info.plist")
	extractedInfo, err := ParseInfoPlistFile(ctx, extractedPlist, opts.RunCommandFunc)
	if err != nil {
		res.Summary = fmt.Sprintf("Extracted bundle Info.plist is invalid: %v", err)
		return res, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
	}
	if extractedInfo.ShortVersion != "" {
		res.NewVersion = extractedInfo.ShortVersion
	}
	res.Steps = append(res.Steps, fmt.Sprintf("Verified extracted bundle Info.plist (version %s)", res.NewVersion))

	if !opts.SkipCodesign {
		if err := verifyCodesign(ctx, extractedApp, opts.RunCommandFunc); err != nil {
			res.Summary = fmt.Sprintf("Code signature verification failed: %v", err)
			return res, err
		}
		res.Steps = append(res.Steps, "Verified bundle code signature with codesign --verify --deep --strict")
	}

	// d) DryRun stops here without modifying AppPath or CacheDir.
	if opts.DryRun {
		if st.OwnershipMismatch {
			res.Steps = append(res.Steps, fmt.Sprintf("[dry-run] Would fix ownership: %s", st.FixCommand))
		}
		if st.AppRunning {
			res.Steps = append(res.Steps, "[dry-run] Would quit running Antigravity process")
		}
		res.Steps = append(res.Steps,
			fmt.Sprintf("[dry-run] Would back up %s and atomically move extracted %s into place", appPath, filepath.Base(extractedApp)),
			fmt.Sprintf("[dry-run] Would clean up pending cache in %s", cacheDir),
		)
		if opts.Relaunch {
			res.Steps = append(res.Steps, fmt.Sprintf("[dry-run] Would relaunch %s", appPath))
		}
		res.OK = true
		res.Changed = false
		res.Summary = fmt.Sprintf("Dry-run succeeded: ready to update %s (%s -> %s)", appPath, st.InstalledVersion, res.NewVersion)
		return res, nil
	}

	// Handle running application before swap.
	if st.AppRunning {
		if opts.QuitRunning {
			if err := quitRunningApp(ctx, appPath, opts.Options); err != nil {
				res.Summary = fmt.Sprintf("Failed to quit running Antigravity: %v", err)
				return res, err
			}
			res.Steps = append(res.Steps, "Closed running Antigravity instance")
		} else if !opts.Force {
			res.Summary = "Antigravity is currently running; quit it or pass QuitRunning=true"
			return res, ErrAppRunning
		}
	}

	// e) Atomic swap with backup & automatic rollback.
	rename := opts.renameFunc
	if rename == nil {
		rename = os.Rename
	}

	backupPath := filepath.Join(parentDir, fmt.Sprintf(".%s.bak.%d", filepath.Base(appPath), resolveNow(opts.Options).UnixNano()))
	hadOldApp := st.AppExists

	if hadOldApp {
		if err := rename(appPath, backupPath); err != nil {
			res.Summary = fmt.Sprintf("Failed to move existing bundle to backup: %v", err)
			return res, fmt.Errorf("backup existing app: %w", err)
		}
		res.Steps = append(res.Steps, "Moved existing bundle to temporary backup")
	}

	if err := rename(extractedApp, appPath); err != nil {
		if hadOldApp {
			if restoreErr := rename(backupPath, appPath); restoreErr != nil {
				res.Summary = fmt.Sprintf("Replacement failed (%v) and rollback also failed (%v); backup remains at %s", err, restoreErr, backupPath)
				return res, fmt.Errorf("replace app failed (%w); rollback failed (%v)", err, restoreErr)
			}
			res.Steps = append(res.Steps, "Replacement failed; automatically restored previous bundle from backup")
		}
		res.Summary = fmt.Sprintf("Failed to move new bundle into place (previous bundle restored): %v", err)
		return res, fmt.Errorf("move new app into place (rolled back): %w", err)
	}
	res.Steps = append(res.Steps, fmt.Sprintf("Atomically replaced %s with version %s", appPath, res.NewVersion))

	// Cleanup temporary backup and applied pending cache files.
	if hadOldApp {
		_ = os.RemoveAll(backupPath)
		res.Steps = append(res.Steps, "Removed temporary backup bundle")
	}
	cleanupPendingCache(cacheDir, st.PendingZipPath)
	res.Steps = append(res.Steps, "Cleaned up applied pending update cache")

	// Optionally relaunch the updated application.
	if opts.Relaunch {
		if _, err := runCommand(ctx, opts.RunCommandFunc, "open", appPath); err != nil {
			res.Steps = append(res.Steps, fmt.Sprintf("Warning: failed to relaunch %s: %v", appPath, err))
		} else {
			res.Steps = append(res.Steps, fmt.Sprintf("Relaunched %s", appPath))
		}
	}

	after := Diagnose(ctx, opts.Options)
	res.Status = &after
	res.OK = true
	res.Changed = true
	res.Summary = fmt.Sprintf("Successfully updated %s (%s -> %s)", appPath, st.InstalledVersion, res.NewVersion)
	return res, nil
}

func ensureNotSymlink(appPath string) error {
	fi, err := os.Lstat(appPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("lstat %s: %w", appPath, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: refuses symlink at %s", ErrInvalidAppPath, appPath)
	}
	return nil
}

func extractArchive(ctx context.Context, zipPath, destDir string, opts ApplyOptions) error {
	if !opts.PreferPureGoUnzip && opts.RunCommandFunc == nil {
		if dittoPath, err := exec.LookPath("ditto"); err == nil {
			cmd := exec.CommandContext(ctx, dittoPath, "-x", "-k", zipPath, destDir)
			if out, err := cmd.CombinedOutput(); err == nil {
				return nil
			} else {
				// Fall back to pure-Go safe extractor if ditto fails in a restricted env.
				if goErr := ExtractZipSafe(zipPath, destDir); goErr == nil {
					return nil
				}
				return fmt.Errorf("ditto extract failed: %w (%s)", err, strings.TrimSpace(string(out)))
			}
		}
	}
	return ExtractZipSafe(zipPath, destDir)
}

func locateExtractedApp(tmpDir string) (string, error) {
	preferred := filepath.Join(tmpDir, "Antigravity.app")
	if fi, err := os.Lstat(preferred); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
		if pfi, err := os.Stat(filepath.Join(preferred, "Contents", "Info.plist")); err == nil && !pfi.IsDir() {
			return preferred, nil
		}
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return "", fmt.Errorf("%w: cannot read staging dir: %v", ErrInvalidBundle, err)
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 && strings.HasSuffix(entry.Name(), ".app") {
			cand := filepath.Join(tmpDir, entry.Name())
			if pfi, err := os.Stat(filepath.Join(cand, "Contents", "Info.plist")); err == nil && !pfi.IsDir() {
				return cand, nil
			}
		}
	}
	return "", fmt.Errorf("%w: Antigravity.app/Contents/Info.plist missing after extraction", ErrInvalidBundle)
}

func verifyCodesign(ctx context.Context, appPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) error {
	codesignBin := "codesign"
	if runCmd == nil {
		resolved, err := exec.LookPath("codesign")
		if err != nil {
			if fi, statErr := os.Stat("/usr/bin/codesign"); statErr == nil && !fi.IsDir() {
				resolved = "/usr/bin/codesign"
			} else {
				return fmt.Errorf("%w: codesign tool not found in PATH: %v", ErrCodesignFailed, err)
			}
		}
		codesignBin = resolved
	}
	out, err := runCommand(ctx, runCmd, codesignBin, "--verify", "--deep", "--strict", appPath)
	if err != nil {
		return fmt.Errorf("%w: %v (%s)", ErrCodesignFailed, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func cleanupPendingCache(cacheDir, pendingZipPath string) {
	targets := []string{
		filepath.Join(cacheDir, "pending", "Antigravity.zip"),
		filepath.Join(cacheDir, "pending", "update-info.json"),
		filepath.Join(cacheDir, "update.zip"),
	}
	if pendingZipPath != "" {
		targets = append(targets, pendingZipPath)
	}
	seen := make(map[string]struct{}, len(targets))
	for _, p := range targets {
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		_ = os.Remove(clean)
	}
}

func quitRunningApp(ctx context.Context, appPath string, opts Options) error {
	checkRunning := func() bool {
		if opts.IsRunningFunc != nil {
			return opts.IsRunningFunc(ctx, appPath)
		}
		return isAppRunning(ctx, appPath, opts.RunCommandFunc)
	}

	_, _ = runCommand(ctx, opts.RunCommandFunc, "osascript", "-e", `tell application "Antigravity" to quit`)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !checkRunning() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Fallback: pkill scoped specifically to this AppPath binary.
	pattern := filepath.Join(appPath, "Contents", "MacOS") + "/"
	_, _ = runCommand(ctx, opts.RunCommandFunc, "pkill", "-f", pattern)
	killDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(killDeadline) {
		if !checkRunning() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return fmt.Errorf("%w: process did not exit after quit request", ErrAppRunning)
}

func isAppRunning(ctx context.Context, appPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) bool {
	pattern := filepath.Join(appPath, "Contents", "MacOS") + "/"
	out, err := runCommand(ctx, runCmd, "pgrep", "-f", pattern)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func hasQuarantineAttr(ctx context.Context, appPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) bool {
	out, err := runCommand(ctx, runCmd, "xattr", "-p", "com.apple.quarantine", appPath)
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func lookupUsername(uid int) string {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil && u.Username != "" {
		return u.Username
	}
	if uid == 0 {
		return "root"
	}
	if u, err := user.Current(); err == nil && u.Uid == strconv.Itoa(uid) && u.Username != "" {
		return u.Username
	}
	return strconv.Itoa(uid)
}

func runCommand(ctx context.Context, custom func(context.Context, string, ...string) ([]byte, error), name string, args ...string) ([]byte, error) {
	if custom != nil {
		return custom(ctx, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}
