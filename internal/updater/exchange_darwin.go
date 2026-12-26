package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// A writable parent permits atomic exchange even if the old bundle belongs
// to root. Never remove a foreign bundle or a backup needed for recovery.
func exchangeBundle(ctx context.Context, staged string, st Status, res *ActionResult, swap func(string, string) error, opts Options) (keep bool, err error) {
	if swap == nil {
		swap = func(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }
	}
	// Serialize the final check and commit across independent CLI and Hub processes.
	parent, err := os.Open(filepath.Dir(st.AppPath))
	if err != nil {
		return false, err
	}
	defer parent.Close()
	if err = unix.Flock(int(parent.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return false, fmt.Errorf("无法锁定应用目录，请稍后重试: %w", err)
	}
	if err = ensureNotSymlink(st.AppPath); err != nil {
		return false, err
	}
	check := func(path string) error {
		fi, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !fi.IsDir() || int(fi.Sys().(*syscall.Stat_t).Uid) != st.CurrentUID {
			return fmt.Errorf("%w: 新应用属主不正确", ErrPermissionDenied)
		}
		info, e := ParseInfoPlistFile(ctx, filepath.Join(path, "Contents", "Info.plist"), opts.RunCommandFunc)
		if e != nil || info.BundleID != "com.google.antigravity" || info.ShortVersion == "" || info.ShortVersion != res.NewVersion {
			return fmt.Errorf("%w: 应用标识或版本与目标不符", ErrInvalidBundle)
		}
		return nil
	}
	if err = check(staged); err != nil {
		return false, err
	}
	running := opts.IsRunningFunc
	if running == nil {
		running = func(ctx context.Context, path string) bool { return isAppRunning(ctx, path, opts.RunCommandFunc) }
	}
	if running(ctx, st.AppPath) {
		return false, fmt.Errorf("%w: 请先保存并退出 Antigravity 后重试", ErrAppRunning)
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if !st.AppExists {
		if err = unix.RenamexNp(staged, st.AppPath, unix.RENAME_EXCL); err != nil {
			return false, err
		}
		return false, check(st.AppPath)
	}
	old, err := os.Lstat(st.AppPath)
	if err != nil {
		return false, err
	}
	if !old.IsDir() || int(old.Sys().(*syscall.Stat_t).Uid) != st.OwnerUID {
		return false, ErrInvalidAppPath
	}
	installed, e := ParseInfoPlistFile(ctx, filepath.Join(st.AppPath, "Contents", "Info.plist"), opts.RunCommandFunc)
	if e != nil || installed.BundleID != "com.google.antigravity" || installed.ShortVersion != st.InstalledVersion {
		return false, fmt.Errorf("%w: 现有应用已变化，请重新检测", ErrInvalidBundle)
	}
	// Moving a root-owned directory between parents requires changing its
	// ".." entry. Keep both names in the same writable parent instead.
	if st.OwnershipMismatch && filepath.Dir(staged) != filepath.Dir(st.AppPath) {
		sibling := filepath.Dir(staged) + ".backup"
		before, e := os.Lstat(staged)
		if e != nil {
			return false, e
		}
		if err = unix.RenamexNp(staged, sibling, unix.RENAME_EXCL); err != nil {
			return false, err
		}
		staged = sibling
		defer func() {
			if now, e := os.Lstat(sibling); !keep && e == nil && os.SameFile(now, before) {
				_ = os.RemoveAll(sibling)
			}
		}()
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if err = swap(staged, st.AppPath); err != nil {
		return false, fmt.Errorf("应用替换失败，原版本未更改: %w", err)
	}
	if err = check(st.AppPath); err != nil {
		if rollback := swap(staged, st.AppPath); rollback != nil {
			return true, fmt.Errorf("%w，回退失败 %v，原应用保存在 %s", err, rollback, staged)
		}
		return false, fmt.Errorf("%w，已回退", err)
	}
	res.Steps = append(res.Steps, "Verified installed version, bundle ID and ownership after atomic exchange")
	if st.OwnershipMismatch {
		res.BackupPath = staged
		res.Steps = append(res.Steps, "Previous bundle retained at "+staged)
		return true, nil
	}
	return false, nil
}
