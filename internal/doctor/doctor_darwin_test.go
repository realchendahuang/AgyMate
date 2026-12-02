//go:build darwin

package doctor

import (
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
