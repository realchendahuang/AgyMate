package instances

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInspectBrokenSymlinksCountAndTop5Names(t *testing.T) {
	dir := t.TempDir()
	// Create 7 broken symlinks
	for i := 7; i >= 1; i-- {
		name := fmt.Sprintf(".broken-%d", i)
		if err := os.Symlink(filepath.Join(dir, "missing-target-"+name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	// Plus 1 valid symlink
	validTarget := filepath.Join(dir, "real-file")
	if err := os.WriteFile(validTarget, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(validTarget, filepath.Join(dir, ".good")); err != nil {
		t.Fatal(err)
	}

	count, names := inspectBrokenSymlinks(dir)
	if count != 7 {
		t.Fatalf("expected 7 broken symlinks, got %d", count)
	}
	if len(names) != 5 {
		t.Fatalf("expected top 5 names, got %v", names)
	}
	if names[0] != ".broken-1" || names[4] != ".broken-5" {
		t.Fatalf("expected sorted top 5 names [.broken-1..5], got %v", names)
	}
}

func TestExtractEmailFromUserDataDirCacheInvalidatesOnChange(t *testing.T) {
	dir := t.TempDir()
	appStorage := filepath.Join(dir, "app_storage.json")
	if err := os.WriteFile(appStorage, []byte(`{"agy.onboarding.lastLoginUsername":"first@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := extractEmailFromUserDataDir(dir); got != "first@example.com" {
		t.Fatalf("expected first@example.com, got %q", got)
	}
	// Repeated read hits cache
	if got := extractEmailFromUserDataDir(dir); got != "first@example.com" {
		t.Fatalf("expected cached first@example.com, got %q", got)
	}
	// Update file content + mtime -> cache invalidates automatically
	if err := os.WriteFile(appStorage, []byte(`{"agy.onboarding.lastLoginUsername":"second-user@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(appStorage, future, future)
	if got := extractEmailFromUserDataDir(dir); got != "second-user@example.com" {
		t.Fatalf("expected invalidated cache to read second-user@example.com, got %q", got)
	}
}
