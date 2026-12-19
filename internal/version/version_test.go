package version

import (
	"strings"
	"testing"
)

func TestFullFormatting(t *testing.T) {
	origVer, origCommit, origBT := Version, Commit, BuildTime
	t.Cleanup(func() {
		Version, Commit, BuildTime = origVer, origCommit, origBT
	})

	Version = "1.2.3"
	Commit = "abc1234"
	BuildTime = "2026-12-20T00:00:00Z"
	if got := EffectiveCommit(); got != "abc1234" {
		t.Fatalf("EffectiveCommit() = %q, want abc1234", got)
	}
	if got := Full(); got != "1.2.3 (abc1234, 2026-12-20T00:00:00Z)" {
		t.Fatalf("Full() = %q", got)
	}

	BuildTime = ""
	if got := Full(); got != "1.2.3+abc1234" {
		t.Fatalf("Full() without buildTime = %q", got)
	}

	Commit = ""
	BuildTime = "2026-12-20T00:00:00Z"
	if got := Full(); !strings.HasPrefix(got, "1.2.3 ") {
		t.Fatalf("Full() without commit = %q", got)
	}
}
