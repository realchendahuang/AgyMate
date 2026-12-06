//go:build darwin

package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestParseLaunchServicesHandlerJSON(t *testing.T) {
	sample := []byte(`{
  "LSHandlers": [
    {"LSHandlerURLScheme": "https", "LSHandlerRoleAll": "com.apple.Safari"},
    {"LSHandlerURLScheme": "antigravity", "LSHandlerRoleAll": "com.other.app"},
    {"LSHandlerURLScheme": "antigravity", "LSHandlerRoleAll": "com.google.antigravity"}
  ]
}`)
	got := parseLaunchServicesHandlerJSON(sample, "antigravity")
	if got != "com.google.antigravity" {
		t.Fatalf("expected com.google.antigravity, got %q", got)
	}
	if empty := parseLaunchServicesHandlerJSON(sample, "nonexistent"); empty != "" {
		t.Fatalf("expected empty for unknown scheme, got %q", empty)
	}
}

func TestParseKeychainMdat(t *testing.T) {
	sample := `keychain: "/Users/example/Library/Keychains/login.keychain-db"
class: "genp"
attributes:
    "acct"<blob>="antigravity"
    "mdat"<timedate>=0x32303236313131343032343932335A00  "20261114024923Z\000"
    "svce"<blob>="gemini"`

	got := parseKeychainMdat(sample)
	if got == "" {
		t.Fatal("expected non-empty parsed timestamp from mdat sample")
	}
}

func TestRunChecksDarwinFlagsHostKeychainLink(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()

	insts := []instances.Instance{
		{
			ID:                 "cdh",
			Kind:               instances.KindProfile,
			Account:            "sandbox@gmail.com",
			SandboxAccount:     "sandbox@gmail.com",
			AccountMismatch:    "owner@gmail.com",
			AuthState:          "ok",
			Running:            true,
			HostKeychainLinked: true,
		},
	}

	rep := RunChecks(cfg, insts, nil)
	var c4, c5 *CheckResult
	for i := range rep.Checks {
		switch rep.Checks[i].ID {
		case "profile_symlinks":
			c4 = &rep.Checks[i]
		case "profile_oauth":
			c5 = &rep.Checks[i]
		}
	}
	if c4 == nil || c4.Status != "warn" || !c4.Fixable {
		t.Fatalf("expected fixable warn on profile_symlinks for host keychain link, got %+v", c4)
	}
	if !strings.Contains(c4.Detail, "共享宿主钥匙串") || strings.Contains(c4.Detail, "损坏链接: []") {
		t.Fatalf("unexpected profile_symlinks detail: %q", c4.Detail)
	}
	if c5 == nil || c5.Status != "warn" || !c5.Fixable || !strings.Contains(c5.Detail, "owner@gmail.com") {
		t.Fatalf("expected fixable warn on profile_oauth for mismatch + keychain link, got %+v", c5)
	}
}

func TestRunChecksDarwinUsesHostHomeForKeychainInSandbox(t *testing.T) {
	fakeHost := t.TempDir()
	sandboxHome := filepath.Join(fakeHost, ".antigravity-profiles", "bloyere", "home")
	if err := os.MkdirAll(sandboxHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", sandboxHome)
	t.Setenv("AGYMATE_HOST_HOME", fakeHost)
	t.Setenv("REAL_HOME", "")

	var capturedHome string
	orig := mainKeychainQuery
	mainKeychainQuery = func(hostHome string) ([]byte, error) {
		capturedHome = hostHome
		return []byte(`"mdat"<timedate>=0x32303236313131343032343932335A00  "20261114024923Z\000"`), nil
	}
	t.Cleanup(func() { mainKeychainQuery = orig })

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()
	rep := RunChecks(cfg, nil, nil)

	if capturedHome != fakeHost {
		t.Fatalf("expected mainKeychainQuery to receive host home %q, got %q", fakeHost, capturedHome)
	}
	var c3 *CheckResult
	for i := range rep.Checks {
		if rep.Checks[i].ID == "keychain_main" {
			c3 = &rep.Checks[i]
		}
	}
	if c3 == nil || c3.Status != "ok" {
		t.Fatalf("expected keychain_main=ok under sandbox HOME, got %+v", c3)
	}
}

func TestRunChecksDarwinRespectsTestHomeIsolation(t *testing.T) {
	isolatedTmp := t.TempDir()
	t.Setenv("HOME", isolatedTmp)
	t.Setenv("AGYMATE_HOST_HOME", "/should/not/override/unit-test-home")
	t.Setenv("REAL_HOME", "/should/not/override/unit-test-home")

	var capturedHome string
	orig := mainKeychainQuery
	mainKeychainQuery = func(hostHome string) ([]byte, error) {
		capturedHome = hostHome
		return []byte(`"mdat"<timedate>=0x32303236313131343032343932335A00  "20261114024923Z\000"`), nil
	}
	t.Cleanup(func() { mainKeychainQuery = orig })

	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()
	_ = RunChecks(cfg, nil, nil)

	if capturedHome != isolatedTmp {
		t.Fatalf("expected unit-test HOME isolation %q, got %q", isolatedTmp, capturedHome)
	}
}

func TestEnvWithHome(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HOME=/old/sandbox", "USER=alice", "HOME=/dup"}
	got := envWithHome(base, "/Users/alice")
	homeCount := 0
	for _, kv := range got {
		if strings.HasPrefix(kv, "HOME=") {
			homeCount++
			if kv != "HOME=/Users/alice" {
				t.Fatalf("unexpected HOME entry %q", kv)
			}
		}
	}
	if homeCount != 1 {
		t.Fatalf("expected exactly 1 HOME entry, got %d (%v)", homeCount, got)
	}

	appended := envWithHome([]string{"PATH=/usr/bin"}, "/Users/alice")
	if len(appended) != 2 || appended[1] != "HOME=/Users/alice" {
		t.Fatalf("expected appended HOME, got %v", appended)
	}
}
