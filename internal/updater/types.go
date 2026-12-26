package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultAppPath is the standard macOS installation path for Antigravity.
	DefaultAppPath = "/Applications/Antigravity.app"

	// DefaultCacheSubdir is the relative path under the user's home directory
	// where Electron Squirrel.Mac / ShipIt stores pending updates.
	DefaultCacheSubdir = "Library/Caches/com.google.antigravity"
)

// Diagnostic state values for Status.State.
const (
	StateUpToDate           = "up_to_date"
	StatePendingReady       = "pending_ready"
	StateBlockedPermissions = "blocked_permissions"
	StateCorruptedPending   = "corrupted_pending"
	StateNotInstalled       = "not_installed"
	StateUnsupported        = "unsupported"
)

// Issue severity levels.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// Standard diagnostic issue codes.
const (
	IssueUnsupportedPlatform = "unsupported_platform"
	IssueAppNotInstalled     = "app_not_installed"
	IssueOwnerMismatch       = "owner_mismatch"
	IssueQuarantinePresent   = "quarantine_present"
	IssueSHA512Mismatch      = "sha512_mismatch"
	IssueSHA512Missing       = "sha512_missing"
	IssuePendingCorrupted    = "pending_corrupted"
	IssueAppRunning          = "app_running"
	IssuePlistParseError     = "plist_parse_error"
)

// Sentinel errors returned by FixPermissions and ApplyPendingUpdate.
var (
	ErrUnsupportedPlatform = errors.New("updater is only supported on macOS")
	ErrInvalidAppPath      = errors.New("invalid application bundle path")
	ErrInvalidUsername     = errors.New("invalid username")
	ErrAppNotInstalled     = errors.New("application is not installed")
	ErrPermissionDenied    = errors.New("administrator privileges required to modify application permissions")
	ErrNoPendingUpdate     = errors.New("no pending update archive found")
	ErrMissingSHA512       = errors.New("pending update SHA-512 checksum is missing or unreadable")
	ErrSHA512Mismatch      = errors.New("pending update SHA-512 checksum mismatch")
	ErrCodesignFailed      = errors.New("application bundle code signature verification failed")
	ErrAppRunning          = errors.New("application is currently running")
	ErrZipSlip             = errors.New("zip archive contains unsafe path traversal")
	ErrInvalidBundle       = errors.New("extracted archive does not contain a valid Antigravity.app bundle")
)

// Options configures paths and injectable hooks for Diagnose and FixPermissions.
type Options struct {
	// AppPath overrides the target .app bundle path (default: /Applications/Antigravity.app).
	AppPath string
	// CacheDir overrides the Squirrel/ShipIt cache directory (default: ~/Library/Caches/com.google.antigravity).
	CacheDir string
	// CurrentUID overrides os.Getuid() when > 0, enabling deterministic ownership tests.
	CurrentUID int
	// CurrentUser overrides the resolved username for the current user.
	CurrentUser string

	// Optional test/runtime hooks.
	Now                 func() time.Time
	IsRunningFunc       func(ctx context.Context, appPath string) bool
	CheckQuarantineFunc func(ctx context.Context, appPath string) bool
	RunCommandFunc      func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ApplyOptions configures ApplyPendingUpdate.
type ApplyOptions struct {
	Options
	DryRun               bool
	QuitRunning          bool
	Relaunch             bool
	AllowPrivilegePrompt bool
	Force                bool
	// SkipCodesign disables `codesign --verify --deep --strict` (useful for unit tests with mock bundles).
	SkipCodesign bool
	// PreferPureGoUnzip forces the pure-Go safe zip extractor instead of macOS ditto.
	PreferPureGoUnzip bool

	// renameFunc is an internal test seam for simulating atomic swap failure and rollback.
	renameFunc func(oldpath, newpath string) error
}

// Issue describes a single diagnostic finding and remediation hint.
type Issue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Hint     string `json:"hint,omitempty"`
}

// Status holds the complete diagnostic snapshot for Antigravity's update state.
type Status struct {
	Supported             bool    `json:"supported"`
	AppPath               string  `json:"appPath"`
	AppExists             bool    `json:"appExists"`
	InstalledVersion      string  `json:"installedVersion"`
	InstalledBuild        string  `json:"installedBuild"`
	OwnerUID              int     `json:"ownerUid"`
	OwnerName             string  `json:"ownerName"`
	CurrentUID            int     `json:"currentUid"`
	CurrentUser           string  `json:"currentUser"`
	OwnershipMismatch     bool    `json:"ownershipMismatch"`
	QuarantinePresent     bool    `json:"quarantinePresent"`
	CacheDir              string  `json:"cacheDir"`
	PendingZipPath        string  `json:"pendingZipPath"`
	PendingExists         bool    `json:"pendingExists"`
	PendingVersion        string  `json:"pendingVersion"`
	PendingSizeBytes      int64   `json:"pendingSizeBytes"`
	ExpectedSHA512        string  `json:"expectedSha512"`
	ActualSHA512          string  `json:"actualSha512"`
	SHA512Valid           bool    `json:"sha512Valid"`
	UpdateAvailable       bool    `json:"updateAvailable"`
	IsAdminRightsRequired bool    `json:"isAdminRightsRequired"`
	AppRunning            bool    `json:"appRunning"`
	State                 string  `json:"state"`
	Issues                []Issue `json:"issues"`
	FixCommand            string  `json:"fixCommand"`
	CheckedAt             int64   `json:"checkedAt"`
}

// ActionResult reports the outcome of FixPermissions or ApplyPendingUpdate.
type ActionResult struct {
	Action          string   `json:"action"`
	OK              bool     `json:"ok"`
	DryRun          bool     `json:"dryRun"`
	Changed         bool     `json:"changed"`
	PreviousVersion string   `json:"previousVersion,omitempty"`
	NewVersion      string   `json:"newVersion,omitempty"`
	AppPath         string   `json:"appPath,omitempty"`
	Summary         string   `json:"summary"`
	Steps           []string `json:"steps,omitempty"`
	FixCommand      string   `json:"fixCommand,omitempty"`
	Status          *Status  `json:"status,omitempty"`
}

func resolveAppPath(opts Options) string {
	if strings.TrimSpace(opts.AppPath) != "" {
		return filepath.Clean(opts.AppPath)
	}
	return DefaultAppPath
}

func resolveCacheDir(opts Options) string {
	if strings.TrimSpace(opts.CacheDir) != "" {
		return filepath.Clean(opts.CacheDir)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join("~", DefaultCacheSubdir)
	}
	return filepath.Join(home, DefaultCacheSubdir)
}

func resolveNow(opts Options) time.Time {
	if opts.Now != nil {
		return opts.Now()
	}
	return time.Now()
}

// validateAppPath enforces that appPath is a clean absolute path to a .app bundle
// and contains no shell metacharacters or control characters.
func validateAppPath(appPath string) error {
	if strings.TrimSpace(appPath) == "" {
		return fmt.Errorf("%w: empty path", ErrInvalidAppPath)
	}
	for _, r := range appPath {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: contains control character", ErrInvalidAppPath)
		}
		switch r {
		case ';', '|', '&', '$', '`', '\n', '\r':
			return fmt.Errorf("%w: contains disallowed character %q", ErrInvalidAppPath, r)
		}
	}
	cleaned := filepath.Clean(appPath)
	if !filepath.IsAbs(cleaned) {
		return fmt.Errorf("%w: must be an absolute path", ErrInvalidAppPath)
	}
	if cleaned == "/" || cleaned == "/Applications" {
		return fmt.Errorf("%w: refuses system root or Applications directory", ErrInvalidAppPath)
	}
	if !strings.HasSuffix(cleaned, ".app") {
		return fmt.Errorf("%w: path must end with .app", ErrInvalidAppPath)
	}
	base := filepath.Base(cleaned)
	if base == ".app" || base == "." || base == ".." {
		return fmt.Errorf("%w: invalid bundle name %q", ErrInvalidAppPath, base)
	}
	return nil
}

// validateUsername ensures a POSIX username contains only safe characters.
func validateUsername(username string) error {
	if username == "" {
		return fmt.Errorf("%w: empty username", ErrInvalidUsername)
	}
	for _, r := range username {
		isAlpha := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		isSafe := r == '_' || r == '-' || r == '.'
		if !isAlpha && !isDigit && !isSafe {
			return fmt.Errorf("%w: invalid character %q in %q", ErrInvalidUsername, r, username)
		}
	}
	if username[0] == '-' {
		return fmt.Errorf("%w: username cannot start with '-'", ErrInvalidUsername)
	}
	return nil
}

// shellSingleQuote safely wraps s in POSIX single quotes.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// appleScriptEscape escapes a string for inclusion inside AppleScript double quotes.
func appleScriptEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// buildFixCommand returns a copy-pasteable sudo chown command for fixing ownership.
func buildFixCommand(username, appPath string) string {
	if username == "" {
		username = "$USER"
	}
	if strings.ContainsAny(appPath, " \t'\"()") {
		return fmt.Sprintf("sudo chown -R %s:staff %s", username, shellSingleQuote(appPath))
	}
	return fmt.Sprintf("sudo chown -R %s:staff %s", username, appPath)
}
