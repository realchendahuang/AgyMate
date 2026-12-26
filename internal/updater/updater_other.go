//go:build !darwin

package updater

import "context"

// Diagnose returns a graceful unsupported status on non-macOS platforms.
func Diagnose(ctx context.Context, opts Options) Status {
	_ = ctx
	return Status{
		Supported: false,
		AppPath:   resolveAppPath(opts),
		CacheDir:  resolveCacheDir(opts),
		State:     StateUnsupported,
		Issues: []Issue{
			{
				Code:     IssueUnsupportedPlatform,
				Severity: SeverityInfo,
				Summary:  "Antigravity.app updater diagnostics are only supported on macOS",
				Hint:     "Use your operating system's native updater or package manager on this platform.",
			},
		},
		CheckedAt: resolveNow(opts).Unix(),
	}
}

// FixPermissions is unsupported on non-macOS platforms.
func FixPermissions(ctx context.Context, opts Options, interactive bool) (ActionResult, error) {
	_ = interactive
	st := Diagnose(ctx, opts)
	return ActionResult{
		Action:  "fix_permissions",
		OK:      false,
		AppPath: st.AppPath,
		Summary: "Fixing macOS .app bundle ownership is only supported on macOS",
		Status:  &st,
	}, ErrUnsupportedPlatform
}

// ApplyPendingUpdate is unsupported on non-macOS platforms.
func ApplyPendingUpdate(ctx context.Context, opts ApplyOptions) (ActionResult, error) {
	st := Diagnose(ctx, opts.Options)
	return ActionResult{
		Action:  "apply_update",
		OK:      false,
		DryRun:  opts.DryRun,
		AppPath: st.AppPath,
		Summary: "Applying macOS .app pending updates is only supported on macOS",
		Status:  &st,
	}, ErrUnsupportedPlatform
}

// LaunchTerminalUpdater is unsupported on non-macOS platforms.
func LaunchTerminalUpdater(ctx context.Context, opts Options, apply bool) (ActionResult, error) {
	st := Diagnose(ctx, opts)
	action := "fix_permissions"
	if apply {
		action = "apply_update"
	}
	return ActionResult{
		Action:  action,
		OK:      false,
		AppPath: st.AppPath,
		Summary: "Antigravity.app updater is only supported on macOS",
		Status:  &st,
	}, ErrUnsupportedPlatform
}
