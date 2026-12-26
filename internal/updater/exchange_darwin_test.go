package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestExchangeVerificationRollback(t *testing.T) {
	for _, failRollback := range []bool{false, true} {
		root := t.TempDir()
		app, staged := filepath.Join(root, "Antigravity.app"), filepath.Join(root, "New.app")
		createMockAppBundle(t, app, "1.0", "1")
		createMockAppBundle(t, staged, "2.0", "2")
		st := Status{InstalledVersion: "1.0", AppExists: true, AppPath: app, OwnerUID: os.Getuid(), CurrentUID: os.Getuid()}
		calls := 0
		swap := func(a, b string) error {
			calls++
			if calls == 2 && failRollback {
				return os.ErrPermission
			}
			if err := unix.RenamexNp(a, b, unix.RENAME_SWAP); err != nil {
				return err
			}
			if calls == 1 {
				createMockAppBundle(t, app, "3.0", "3")
			}
			return nil
		}
		keep, err := exchangeBundle(context.Background(), staged, st, &ActionResult{NewVersion: "2.0"}, swap, Options{IsRunningFunc: func(context.Context, string) bool { return false }})
		if calls != 2 || !errors.Is(err, ErrInvalidBundle) || keep != failRollback {
			t.Fatalf("calls=%d err=%v keep=%v", calls, err, keep)
		}
		original := app
		if failRollback {
			original = staged
		}
		info, e := ParseInfoPlistFile(context.Background(), filepath.Join(original, "Contents", "Info.plist"), nil)
		if e != nil || info.ShortVersion != "1.0" {
			t.Fatal("lost original bundle", e)
		}
	}
}

func TestSiblingExchangePreservesOriginal(t *testing.T) {
	root := t.TempDir()
	app, staged := filepath.Join(root, "Antigravity.app"), filepath.Join(root, "stage", "New.app")
	createMockAppBundle(t, app, "1.0", "1")
	createMockAppBundle(t, staged, "2.0", "2")
	st := Status{AppExists: true, AppPath: app, OwnerUID: os.Getuid(), CurrentUID: os.Getuid(), InstalledVersion: "1.0", OwnershipMismatch: true}
	res := ActionResult{NewVersion: "2.0"}
	opts := Options{IsRunningFunc: func(context.Context, string) bool { return false }}
	keep, err := exchangeBundle(context.Background(), staged, st, &res, nil, opts)
	if err != nil || !keep || filepath.Dir(res.BackupPath) != root {
		t.Fatal(keep, res, err)
	}
	for path, want := range map[string]string{app: "2.0", res.BackupPath: "1.0"} {
		info, e := ParseInfoPlistFile(context.Background(), filepath.Join(path, "Contents", "Info.plist"), nil)
		if e != nil || info.ShortVersion != want {
			t.Fatal(info, e)
		}
	}
}
