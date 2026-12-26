package updater

import (
	"archive/zip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func sampleInfoPlist(shortVer, buildVer string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>com.google.antigravity</string>
	<key>CFBundleName</key>
	<string>Antigravity</string>
	<key>CFBundleShortVersionString</key>
	<string>%s</string>
	<key>CFBundleVersion</key>
	<string>%s</string>
	<key>NestedDict</key>
	<dict>
		<key>CFBundleShortVersionString</key>
		<string>9.9.9</string>
	</dict>
</dict>
</plist>
`, shortVer, buildVer)
}

type zipEntrySpec struct {
	Name    string
	Content string
	Mode    os.FileMode
}

func createTestZip(t *testing.T, zipPath string, entries []zipEntrySpec) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
		t.Fatalf("mkdir zip parent: %v", err)
	}
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:   e.Name,
			Method: zip.Deflate,
		}
		if e.Mode != 0 {
			hdr.SetMode(e.Mode)
		} else if strings.HasSuffix(e.Name, "/") {
			hdr.SetMode(os.ModeDir | 0o755)
		} else {
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", e.Name, err)
		}
		if !strings.HasSuffix(e.Name, "/") {
			if _, err := w.Write([]byte(e.Content)); err != nil {
				t.Fatalf("write zip entry %s: %v", e.Name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip for sha512: %v", err)
	}
	sum := sha512.Sum512(raw)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func createMockAppBundle(t *testing.T, appPath, shortVer, buildVer string) {
	t.Helper()
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatalf("mkdir Contents: %v", err)
	}
	if err := os.WriteFile(plistPath, []byte(sampleInfoPlist(shortVer, buildVer)), 0o644); err != nil {
		t.Fatalf("write Info.plist: %v", err)
	}
	binPath := filepath.Join(appPath, "Contents", "MacOS", "Antigravity")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatalf("mkdir MacOS: %v", err)
	}
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho "+shortVer+"\n"), 0o755); err != nil {
		t.Fatalf("write mock binary: %v", err)
	}
}

func standardAppZipEntries(shortVer, buildVer string) []zipEntrySpec {
	return []zipEntrySpec{
		{Name: "Antigravity.app/", Mode: os.ModeDir | 0o755},
		{Name: "Antigravity.app/Contents/", Mode: os.ModeDir | 0o755},
		{Name: "Antigravity.app/Contents/Info.plist", Content: sampleInfoPlist(shortVer, buildVer), Mode: 0o644},
		{Name: "Antigravity.app/Contents/MacOS/", Mode: os.ModeDir | 0o755},
		{Name: "Antigravity.app/Contents/MacOS/Antigravity", Content: "#!/bin/sh\necho " + shortVer + "\n", Mode: 0o755},
		{Name: "Antigravity.app/Contents/MacOS/AntigravityLink", Content: "Antigravity", Mode: os.ModeSymlink | 0o777},
	}
}

func TestParseInfoPlist(t *testing.T) {
	info, err := ParseInfoPlist([]byte(sampleInfoPlist("2.41.3", "24103")))
	if err != nil {
		t.Fatalf("ParseInfoPlist failed: %v", err)
	}
	if info.ShortVersion != "2.41.3" {
		t.Errorf("ShortVersion = %q, want 2.41.3 (nested dict must not override)", info.ShortVersion)
	}
	if info.BuildVersion != "24103" {
		t.Errorf("BuildVersion = %q, want 24103", info.BuildVersion)
	}
	if info.BundleID != "com.google.antigravity" {
		t.Errorf("BundleID = %q, want com.google.antigravity", info.BundleID)
	}

	if _, err := ParseInfoPlist([]byte("")); err == nil {
		t.Error("expected error for empty plist")
	}
	if _, err := ParseInfoPlist([]byte("<plist></plist>")); err == nil {
		t.Error("expected error for plist without root <dict>")
	}
}

func TestParseInfoPlistBinaryFallback(t *testing.T) {
	dir := t.TempDir()
	plistPath := filepath.Join(dir, "Info.plist")
	if err := os.WriteFile(plistPath, []byte("bplist00fakebinarydata"), 0o644); err != nil {
		t.Fatalf("write binary plist: %v", err)
	}

	var calledCmd string
	info, err := ParseInfoPlistFile(context.Background(), plistPath, func(_ context.Context, name string, args ...string) ([]byte, error) {
		calledCmd = name + " " + strings.Join(args, " ")
		return []byte(sampleInfoPlist("2.44.0", "24400")), nil
	})
	if err != nil {
		t.Fatalf("ParseInfoPlistFile binary fallback failed: %v", err)
	}
	if !strings.HasPrefix(calledCmd, "plutil -convert xml1 -o - ") {
		t.Errorf("unexpected fallback cmd: %q", calledCmd)
	}
	if info.ShortVersion != "2.44.0" || info.BuildVersion != "24400" {
		t.Errorf("got (%q, %q), want (2.44.0, 24400)", info.ShortVersion, info.BuildVersion)
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.41.3", "2.43.1", -1},
		{"2.43.1", "2.41.3", 1},
		{"2.43.1", "2.43.1", 0},
		{"v2.43.1", "2.43.1", 0},
		{"2.43", "2.43.0", 0},
		{"2.43.10", "2.43.2", 1},
		{"2.43.1-beta.1", "2.43.1", -1},
		{"2.43.1-beta.2", "2.43.1-beta.1", 1},
		{"2.43.1+build.1", "2.43.1+build.999", 0},
		{"3.0.0", "2.99.99", 1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestReadInfoPlistFromZip(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "Antigravity.zip")
	createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))

	info, err := ReadInfoPlistFromZip(context.Background(), zipPath, nil)
	if err != nil {
		t.Fatalf("ReadInfoPlistFromZip failed: %v", err)
	}
	if info.ShortVersion != "2.43.1" || info.BuildVersion != "24301" {
		t.Errorf("got (%q, %q), want (2.43.1, 24301)", info.ShortVersion, info.BuildVersion)
	}

	badZip := filepath.Join(t.TempDir(), "bad.zip")
	createTestZip(t, badZip, []zipEntrySpec{{Name: "README.txt", Content: "hi"}})
	if _, err := ReadInfoPlistFromZip(context.Background(), badZip, nil); !errors.Is(err, ErrInvalidBundle) {
		t.Errorf("expected ErrInvalidBundle, got %v", err)
	}
}

func TestZipSlipProtectionAndSafeExtract(t *testing.T) {
	evilCases := []struct {
		name  string
		entry zipEntrySpec
	}{
		{"parent_traversal", zipEntrySpec{Name: "../../evil.txt", Content: "pwn"}},
		{"nested_traversal", zipEntrySpec{Name: "Antigravity.app/../../../evil.txt", Content: "pwn"}},
		{"absolute_path", zipEntrySpec{Name: "/etc/evil.txt", Content: "pwn"}},
		{"windows_drive", zipEntrySpec{Name: "C:/Windows/evil.txt", Content: "pwn"}},
		{"backslash_traversal", zipEntrySpec{Name: `..\evil.txt`, Content: "pwn"}},
		{"escaping_symlink", zipEntrySpec{Name: "Antigravity.app/Contents/escape", Content: "../../../../etc/passwd", Mode: os.ModeSymlink | 0o777}},
		{"absolute_symlink", zipEntrySpec{Name: "Antigravity.app/Contents/abs", Content: "/etc/passwd", Mode: os.ModeSymlink | 0o777}},
	}

	for _, tc := range evilCases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			zp := filepath.Join(tmp, "evil.zip")
			createTestZip(t, zp, []zipEntrySpec{tc.entry})
			dest := filepath.Join(tmp, "out")
			if err := ExtractZipSafe(zp, dest); !errors.Is(err, ErrZipSlip) {
				t.Errorf("case %s: expected ErrZipSlip, got %v", tc.name, err)
			}
		})
	}

	// Verify valid extraction preserves executable bit and relative symlink.
	tmp := t.TempDir()
	zp := filepath.Join(tmp, "good.zip")
	createTestZip(t, zp, standardAppZipEntries("2.43.1", "24301"))
	dest := filepath.Join(tmp, "out")
	if err := ExtractZipSafe(zp, dest); err != nil {
		t.Fatalf("ExtractZipSafe failed on valid archive: %v", err)
	}

	binPath := filepath.Join(dest, "Antigravity.app", "Contents", "MacOS", "Antigravity")
	fi, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat extracted binary: %v", err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("expected executable permission preserved, got mode %v", fi.Mode())
	}

	linkPath := filepath.Join(dest, "Antigravity.app", "Contents", "MacOS", "AntigravityLink")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink extracted symlink: %v", err)
	}
	if target != "Antigravity" {
		t.Errorf("symlink target = %q, want Antigravity", target)
	}
}

func TestValidateAppPathAndEscaping(t *testing.T) {
	badPaths := []string{
		"",
		"relative/Antigravity.app",
		"/",
		"/Applications",
		"/Applications/NotAnApp",
		"/Applications/.app",
		"/Applications/Antigravity.app; rm -rf /",
		"/Applications/$(whoami).app",
		"/Applications/`id`.app",
	}
	for _, p := range badPaths {
		if err := validateAppPath(p); !errors.Is(err, ErrInvalidAppPath) {
			t.Errorf("validateAppPath(%q) = %v, want ErrInvalidAppPath", p, err)
		}
	}

	if err := validateAppPath("/Applications/Antigravity.app"); err != nil {
		t.Errorf("validateAppPath valid path failed: %v", err)
	}

	quoted := shellSingleQuote("/Applications/O'Brien Antigravity.app")
	if quoted != `'/Applications/O'\''Brien Antigravity.app'` {
		t.Errorf("unexpected shellSingleQuote: %s", quoted)
	}
}

func TestDiagnoseAndWorkflows(t *testing.T) {
	if runtime.GOOS != "darwin" {
		st := Diagnose(context.Background(), Options{})
		if st.Supported || st.State != StateUnsupported {
			t.Fatalf("non-darwin Diagnose = (%v, %q), want (false, %q)", st.Supported, st.State, StateUnsupported)
		}
		return
	}

	t.Run("pending_ready_and_json_shape", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		fixedNow := time.Unix(1700000000, 0)
		st := Diagnose(context.Background(), Options{
			AppPath:             appPath,
			CacheDir:            cacheDir,
			Now:                 func() time.Time { return fixedNow },
			IsRunningFunc:       func(context.Context, string) bool { return false },
			CheckQuarantineFunc: func(context.Context, string) bool { return false },
		})

		if !st.Supported || !st.AppExists || !st.PendingExists {
			t.Fatalf("unexpected flags: %+v", st)
		}
		if st.InstalledVersion != "2.41.3" || st.PendingVersion != "2.43.1" {
			t.Errorf("versions = (%q, %q), want (2.41.3, 2.43.1)", st.InstalledVersion, st.PendingVersion)
		}
		if !st.SHA512Valid || st.ActualSHA512 != expectedSHA {
			t.Errorf("SHA512Valid = %v, ActualSHA512 = %q", st.SHA512Valid, st.ActualSHA512)
		}
		if !st.UpdateAvailable || st.State != StatePendingReady {
			t.Errorf("UpdateAvailable=%v State=%q, want true / %q", st.UpdateAvailable, st.State, StatePendingReady)
		}
		if st.CheckedAt != 1700000000 {
			t.Errorf("CheckedAt = %d, want 1700000000", st.CheckedAt)
		}

		rawJSON, err := json.Marshal(st)
		if err != nil {
			t.Fatalf("json marshal Status: %v", err)
		}
		for _, key := range []string{`"appPath"`, `"installedVersion"`, `"ownershipMismatch"`, `"sha512Valid"`, `"updateAvailable"`, `"isAdminRightsRequired"`, `"fixCommand"`, `"checkedAt"`} {
			if !strings.Contains(string(rawJSON), key) {
				t.Errorf("JSON missing camelCase key %s: %s", key, string(rawJSON))
			}
		}
	})

	t.Run("ownership_mismatch_and_fix_permissions", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		simulatedUID := os.Getuid() + 100
		opts := Options{
			AppPath:             appPath,
			CacheDir:            cacheDir,
			CurrentUID:          simulatedUID,
			CurrentUser:         "alice",
			IsRunningFunc:       func(context.Context, string) bool { return false },
			CheckQuarantineFunc: func(context.Context, string) bool { return false },
		}

		st := Diagnose(context.Background(), opts)
		if !st.OwnershipMismatch || st.State != StateBlockedPermissions {
			t.Fatalf("expected blocked_permissions, got mismatch=%v state=%q", st.OwnershipMismatch, st.State)
		}
		if !strings.Contains(st.FixCommand, "sudo chown -R alice:staff ") {
			t.Errorf("unexpected FixCommand: %q", st.FixCommand)
		}

		// Non-interactive must fail with ErrPermissionDenied and FixCommand.
		res, err := FixPermissions(context.Background(), opts, false)
		if !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("non-interactive FixPermissions err = %v, want ErrPermissionDenied", err)
		}
		if res.FixCommand == "" {
			t.Error("expected FixCommand in ActionResult")
		}

		// Interactive calls osascript with strictly quoted chown command.
		var gotName string
		var gotArgs []string
		opts.RunCommandFunc = func(_ context.Context, name string, args ...string) ([]byte, error) {
			gotName = name
			gotArgs = args
			return []byte(""), nil
		}
		_, _ = FixPermissions(context.Background(), opts, true)
		if gotName != "osascript" || len(gotArgs) != 2 || gotArgs[0] != "-e" {
			t.Fatalf("unexpected osascript invocation: %s %v", gotName, gotArgs)
		}
		if !strings.Contains(gotArgs[1], "chown -R 'alice:staff'") || !strings.Contains(gotArgs[1], "with administrator privileges") {
			t.Errorf("unexpected AppleScript payload: %s", gotArgs[1])
		}
	})

	t.Run("sha512_tampered_fail_closed", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		meta := `{"fileName":"Antigravity.zip","sha512":"TAMPERED_INVALID_HASH==","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		opts := Options{
			AppPath:             appPath,
			CacheDir:            cacheDir,
			IsRunningFunc:       func(context.Context, string) bool { return false },
			CheckQuarantineFunc: func(context.Context, string) bool { return false },
		}
		st := Diagnose(context.Background(), opts)
		if st.SHA512Valid || st.State != StateCorruptedPending {
			t.Fatalf("expected corrupted_pending, got valid=%v state=%q", st.SHA512Valid, st.State)
		}

		// Even Force=true MUST NOT bypass SHA-512 verification.
		_, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options:      opts,
			Force:        true,
			SkipCodesign: true,
		})
		if !errors.Is(err, ErrSHA512Mismatch) {
			t.Fatalf("expected ErrSHA512Mismatch, got %v", err)
		}
	})

	t.Run("dry_run_does_not_mutate", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		res, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options: Options{
				AppPath:             appPath,
				CacheDir:            cacheDir,
				IsRunningFunc:       func(context.Context, string) bool { return false },
				CheckQuarantineFunc: func(context.Context, string) bool { return false },
			},
			DryRun:       true,
			SkipCodesign: true,
		})
		if err != nil {
			t.Fatalf("DryRun failed: %v", err)
		}
		if !res.OK || !res.DryRun || res.Changed {
			t.Errorf("unexpected DryRun result: %+v", res)
		}
		if res.PreviousVersion != "2.41.3" || res.NewVersion != "2.43.1" {
			t.Errorf("DryRun versions = (%q, %q), want (2.41.3, 2.43.1)", res.PreviousVersion, res.NewVersion)
		}

		// Verify installed app is still 2.41.3 and pending zip still exists.
		info, err := ParseInfoPlistFile(context.Background(), filepath.Join(appPath, "Contents", "Info.plist"), nil)
		if err != nil || info.ShortVersion != "2.41.3" {
			t.Errorf("DryRun mutated installed app: ver=%q err=%v", info.ShortVersion, err)
		}
		if _, err := os.Stat(zipPath); err != nil {
			t.Errorf("DryRun deleted pending zip: %v", err)
		}
	})

	t.Run("atomic_replace_success_and_cleanup", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		metaPath := filepath.Join(cacheDir, "pending", "update-info.json")
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(metaPath, []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}
		// Also create fallback update.zip to ensure it gets cleaned up.
		fallbackZip := filepath.Join(cacheDir, "update.zip")
		if err := os.WriteFile(fallbackZip, []byte("stale"), 0o644); err != nil {
			t.Fatalf("write update.zip: %v", err)
		}

		res, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options: Options{
				AppPath:             appPath,
				CacheDir:            cacheDir,
				IsRunningFunc:       func(context.Context, string) bool { return false },
				CheckQuarantineFunc: func(context.Context, string) bool { return false },
			},
			SkipCodesign:      true,
			PreferPureGoUnzip: true,
		})
		if err != nil {
			t.Fatalf("ApplyPendingUpdate failed: %v", err)
		}
		if !res.OK || !res.Changed || res.PreviousVersion != "2.41.3" || res.NewVersion != "2.43.1" {
			t.Fatalf("unexpected ApplyPendingUpdate result: %+v", res)
		}

		info, err := ParseInfoPlistFile(context.Background(), filepath.Join(appPath, "Contents", "Info.plist"), nil)
		if err != nil || info.ShortVersion != "2.43.1" {
			t.Errorf("installed version after update = %q (err=%v), want 2.43.1", info.ShortVersion, err)
		}
		for _, removed := range []string{zipPath, metaPath, fallbackZip} {
			if _, err := os.Stat(removed); !os.IsNotExist(err) {
				t.Errorf("expected %s to be cleaned up, stat err=%v", removed, err)
			}
		}
	})

	t.Run("atomic_replace_failure_auto_rollback", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		renameCalls := 0
		injectedErr := errors.New("simulated disk failure during swap")
		_, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options: Options{
				AppPath:             appPath,
				CacheDir:            cacheDir,
				IsRunningFunc:       func(context.Context, string) bool { return false },
				CheckQuarantineFunc: func(context.Context, string) bool { return false },
			},
			SkipCodesign:      true,
			PreferPureGoUnzip: true,
			renameFunc: func(oldpath, newpath string) error {
				renameCalls++
				// Call 1: appPath -> backupPath (succeed)
				// Call 2: extractedApp -> appPath (fail!)
				// Call 3: backupPath -> appPath (rollback succeeds!)
				if renameCalls == 2 {
					return injectedErr
				}
				return os.Rename(oldpath, newpath)
			},
		})
		if !errors.Is(err, injectedErr) {
			t.Fatalf("expected wrapped injectedErr, got %v", err)
		}
		if renameCalls != 3 {
			t.Errorf("expected 3 rename calls (backup, failed swap, rollback), got %d", renameCalls)
		}

		// Original 2.41.3 bundle must be fully restored.
		info, err := ParseInfoPlistFile(context.Background(), filepath.Join(appPath, "Contents", "Info.plist"), nil)
		if err != nil || info.ShortVersion != "2.41.3" {
			t.Fatalf("rollback failed: installed version = %q (err=%v), want 2.41.3", info.ShortVersion, err)
		}
	})

	t.Run("zip_slip_blocked_during_apply", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		entries := append(standardAppZipEntries("2.43.1", "24301"), zipEntrySpec{
			Name:    "../../escaped.txt",
			Content: "malicious",
		})
		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, entries)
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		_, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options: Options{
				AppPath:             appPath,
				CacheDir:            cacheDir,
				IsRunningFunc:       func(context.Context, string) bool { return false },
				CheckQuarantineFunc: func(context.Context, string) bool { return false },
			},
			SkipCodesign: true,
		})
		if !errors.Is(err, ErrZipSlip) {
			t.Fatalf("expected ErrZipSlip during ApplyPendingUpdate, got %v", err)
		}
	})

	t.Run("fallback_update_zip_without_metadata_fails_closed", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		fallbackZip := filepath.Join(cacheDir, "update.zip")
		createTestZip(t, fallbackZip, standardAppZipEntries("2.43.1", "24301"))

		opts := Options{
			AppPath:             appPath,
			CacheDir:            cacheDir,
			IsRunningFunc:       func(context.Context, string) bool { return false },
			CheckQuarantineFunc: func(context.Context, string) bool { return false },
		}
		st := Diagnose(context.Background(), opts)
		if !st.PendingExists || st.PendingZipPath != fallbackZip || st.PendingVersion != "2.43.1" {
			t.Fatalf("unexpected fallback Diagnose fields: %+v", st)
		}
		if st.SHA512Valid || st.State != StateCorruptedPending {
			t.Fatalf("expected fail-closed corrupted_pending when update-info.json is missing, got shaValid=%v state=%q", st.SHA512Valid, st.State)
		}
		hasMissingIssue := false
		for _, iss := range st.Issues {
			if iss.Code == IssueSHA512Missing {
				hasMissingIssue = true
			}
		}
		if !hasMissingIssue {
			t.Errorf("expected IssueSHA512Missing in issues, got %+v", st.Issues)
		}

		// ApplyPendingUpdate must fail closed even with Force=true.
		_, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options:      opts,
			Force:        true,
			SkipCodesign: true,
		})
		if !errors.Is(err, ErrMissingSHA512) {
			t.Fatalf("expected ErrMissingSHA512 for unverified fallback update.zip, got %v", err)
		}
	})

	t.Run("metadata_malformed_empty_or_unreadable_fails_closed", func(t *testing.T) {
		cases := []struct {
			name      string
			setupMeta func(t *testing.T, metaPath string)
			wantCode  string
		}{
			{
				name: "malformed_json",
				setupMeta: func(t *testing.T, metaPath string) {
					if err := os.WriteFile(metaPath, []byte(`{not valid json`), 0o644); err != nil {
						t.Fatalf("write malformed meta: %v", err)
					}
				},
				wantCode: IssuePendingCorrupted,
			},
			{
				name: "empty_sha512",
				setupMeta: func(t *testing.T, metaPath string) {
					if err := os.WriteFile(metaPath, []byte(`{"fileName":"Antigravity.zip","sha512":"","isAdminRightsRequired":false}`), 0o644); err != nil {
						t.Fatalf("write empty sha512 meta: %v", err)
					}
				},
				wantCode: IssueSHA512Missing,
			},
			{
				name: "unreadable_meta_directory",
				setupMeta: func(t *testing.T, metaPath string) {
					if err := os.MkdirAll(metaPath, 0o755); err != nil {
						t.Fatalf("mkdir unreadable meta: %v", err)
					}
				},
				wantCode: IssuePendingCorrupted,
			},
			{
				name:      "missing_meta_file",
				setupMeta: func(_ *testing.T, _ string) {},
				wantCode:  IssueSHA512Missing,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				appPath := filepath.Join(root, "Antigravity.app")
				cacheDir := filepath.Join(root, "cache")
				createMockAppBundle(t, appPath, "2.41.3", "24103")

				zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
				createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
				metaPath := filepath.Join(cacheDir, "pending", "update-info.json")
				tc.setupMeta(t, metaPath)

				opts := Options{
					AppPath:             appPath,
					CacheDir:            cacheDir,
					IsRunningFunc:       func(context.Context, string) bool { return false },
					CheckQuarantineFunc: func(context.Context, string) bool { return false },
				}
				st := Diagnose(context.Background(), opts)
				if st.State != StateCorruptedPending || st.SHA512Valid {
					t.Fatalf("%s: expected StateCorruptedPending & SHA512Valid=false, got state=%q shaValid=%v", tc.name, st.State, st.SHA512Valid)
				}
				foundCode := false
				for _, iss := range st.Issues {
					if iss.Code == tc.wantCode {
						foundCode = true
					}
				}
				if !foundCode {
					t.Errorf("%s: expected issue code %q in %+v", tc.name, tc.wantCode, st.Issues)
				}

				_, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
					Options:      opts,
					Force:        true,
					SkipCodesign: true,
				})
				if !errors.Is(err, ErrMissingSHA512) {
					t.Fatalf("%s: expected ErrMissingSHA512, got %v", tc.name, err)
				}
			})
		}
	})

	t.Run("codesign_fails_closed_when_not_skipped", func(t *testing.T) {
		root := t.TempDir()
		appPath := filepath.Join(root, "Antigravity.app")
		cacheDir := filepath.Join(root, "cache")
		createMockAppBundle(t, appPath, "2.41.3", "24103")

		zipPath := filepath.Join(cacheDir, "pending", "Antigravity.zip")
		expectedSHA := createTestZip(t, zipPath, standardAppZipEntries("2.43.1", "24301"))
		meta := `{"fileName":"Antigravity.zip","sha512":"` + expectedSHA + `","isAdminRightsRequired":false}`
		if err := os.WriteFile(filepath.Join(cacheDir, "pending", "update-info.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write update-info.json: %v", err)
		}

		res, err := ApplyPendingUpdate(context.Background(), ApplyOptions{
			Options: Options{
				AppPath:             appPath,
				CacheDir:            cacheDir,
				IsRunningFunc:       func(context.Context, string) bool { return false },
				CheckQuarantineFunc: func(context.Context, string) bool { return false },
				RunCommandFunc: func(_ context.Context, name string, args ...string) ([]byte, error) {
					if name == "codesign" {
						return []byte("code object is not signed at all"), errors.New("exit status 1")
					}
					return nil, nil
				},
			},
			DryRun:            true,
			SkipCodesign:      false,
			PreferPureGoUnzip: true,
		})
		if !errors.Is(err, ErrCodesignFailed) {
			t.Fatalf("expected ErrCodesignFailed, got %v", err)
		}
		for _, step := range res.Steps {
			if strings.Contains(step, "Verified bundle code signature") {
				t.Errorf("must not log verified signature when codesign failed: %v", res.Steps)
			}
		}
	})

	t.Run("symlink_app_path_rejected", func(t *testing.T) {
		root := t.TempDir()
		realApp := filepath.Join(root, "Real.app")
		createMockAppBundle(t, realApp, "2.41.3", "24103")
		linkApp := filepath.Join(root, "Antigravity.app")
		if err := os.Symlink(realApp, linkApp); err != nil {
			t.Fatalf("create symlink: %v", err)
		}

		opts := Options{
			AppPath:             linkApp,
			CacheDir:            filepath.Join(root, "cache"),
			IsRunningFunc:       func(context.Context, string) bool { return false },
			CheckQuarantineFunc: func(context.Context, string) bool { return false },
		}
		if _, err := FixPermissions(context.Background(), opts, false); !errors.Is(err, ErrInvalidAppPath) {
			t.Errorf("FixPermissions on symlink appPath = %v, want ErrInvalidAppPath", err)
		}
		if _, err := ApplyPendingUpdate(context.Background(), ApplyOptions{Options: opts, SkipCodesign: true}); !errors.Is(err, ErrInvalidAppPath) {
			t.Errorf("ApplyPendingUpdate on symlink appPath = %v, want ErrInvalidAppPath", err)
		}
	})
}
