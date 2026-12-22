package config

import (
	"math"
	"testing"
	"time"
)

func TestDesktopMenuBarModeNormalizationAndUpdate(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Desktop.MenuBarMode != "quota_eta" {
		t.Fatalf("expected default desktop.menuBarMode=quota_eta, got %q", cfg.Desktop.MenuBarMode)
	}

	for _, tc := range []struct {
		in   string
		want string
	}{
		{"quota", "quota"},
		{"QUOTA_ETA", "quota_eta"},
		{"cost", "cost"},
		{"off", "off"},
		{"", "quota_eta"},
		{"unknown", "quota_eta"},
	} {
		if got := NormalizeMenuBarMode(tc.in); got != tc.want {
			t.Errorf("NormalizeMenuBarMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if err := cfg.ApplyJSONUpdate([]byte(`{"desktop":{"menuBarMode":"cost"}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate failed: %v", err)
	}
	if cfg.Desktop.MenuBarMode != "cost" {
		t.Fatalf("expected desktop.menuBarMode=cost after update, got %q", cfg.Desktop.MenuBarMode)
	}
}

func TestEstimateRunwayAdaptiveSprintAndPace(t *testing.T) {
	st := &PersistentState{
		QuotaHistory: make(map[string][]QuotaPoint),
	}
	now := time.Unix(1_760_000_000, 0)
	resetUnix := now.Add(3 * time.Hour).Unix()
	key := "main:5h_gemini"

	// 90 minutes idle plateau at 100%, followed by a 25-minute coding sprint burning 25% (60%/hr).
	st.QuotaHistory[key] = []QuotaPoint{
		{TS: now.Add(-115 * time.Minute).Unix(), Remaining: 1.00, ResetTS: resetUnix},
		{TS: now.Add(-60 * time.Minute).Unix(), Remaining: 1.00, ResetTS: resetUnix},
		{TS: now.Add(-25 * time.Minute).Unix(), Remaining: 1.00, ResetTS: resetUnix},
		{TS: now.Add(-15 * time.Minute).Unix(), Remaining: 0.90, ResetTS: resetUnix},
		{TS: now.Add(-5 * time.Minute).Unix(), Remaining: 0.80, ResetTS: resetUnix},
		{TS: now.Unix(), Remaining: 0.75, ResetTS: resetUnix},
	}

	est := st.EstimateRunway(key, 0.75, resetUnix, now)
	if est.BurnPctPerHour < 50 || est.BurnPctPerHour > 70 {
		t.Fatalf("expected sprint-sensitive burn rate ~60%%/hr, got %.2f", est.BurnPctPerHour)
	}
	if est.MinutesUntilEmpty < 65 || est.MinutesUntilEmpty > 90 {
		t.Fatalf("expected MinutesUntilEmpty ~75m, got %d", est.MinutesUntilEmpty)
	}
	if est.ExhaustAtUnix <= now.Unix() {
		t.Fatalf("expected ExhaustAtUnix in the future, got %d", est.ExhaustAtUnix)
	}
	if !est.ExhaustsBeforeReset {
		t.Fatalf("expected ExhaustsBeforeReset=true (75m < 3h reset)")
	}
	if math.Abs(est.SafeBurnPctPerHour-25.0) > 0.2 {
		t.Fatalf("expected SafeBurnPctPerHour ~25.0%%/hr (75%%/3h), got %.2f", est.SafeBurnPctPerHour)
	}
	if est.PaceRatio < 2.0 {
		t.Fatalf("expected PaceRatio >= 2.0, got %.2f", est.PaceRatio)
	}
}

func TestRecordAccountSnapshotSemanticDiffAndHeartbeat(t *testing.T) {
	st := &PersistentState{
		AccountCache:     make(map[string]CachedAccountState),
		InstanceAccounts: make(map[string]string),
	}
	t0 := time.Unix(1_760_000_000, 0)
	buckets := []CachedBucket{
		{
			BucketID:          "5h_gemini",
			GroupName:         "Gemini",
			RemainingFraction: 0.80,
			RemainingPct:      80.0,
			ResetUnix:         t0.Add(4 * time.Hour).Unix(),
		},
	}

	st.RecordAccountSnapshot("main", CachedAccountState{
		Email:     "user@example.com",
		PlanName:  "Ultra",
		TierID:    "ultra",
		Buckets:   buckets,
		UpdatedAt: t0.Unix(),
	})
	if !st.dirty {
		t.Fatal("first snapshot must mark dirty=true")
	}

	st.dirty = false
	st.RecordAccountSnapshot("main", CachedAccountState{
		Email:     "user@example.com",
		PlanName:  "Ultra",
		TierID:    "ultra",
		Buckets:   buckets,
		UpdatedAt: t0.Add(60 * time.Second).Unix(),
	})
	if st.dirty {
		t.Fatal("identical snapshot within 15m heartbeat window must keep dirty=false")
	}

	// Small quota drop must mark dirty immediately.
	bucketsChanged := append([]CachedBucket(nil), buckets...)
	bucketsChanged[0].RemainingFraction = 0.78
	bucketsChanged[0].RemainingPct = 78.0
	st.RecordAccountSnapshot("main", CachedAccountState{
		Email:     "user@example.com",
		PlanName:  "Ultra",
		TierID:    "ultra",
		Buckets:   bucketsChanged,
		UpdatedAt: t0.Add(120 * time.Second).Unix(),
	})
	if !st.dirty {
		t.Fatal("changed quota pct must mark dirty=true")
	}

	// Identical after >= 15m heartbeat must persist once.
	st.dirty = false
	st.RecordAccountSnapshot("main", CachedAccountState{
		Email:     "user@example.com",
		PlanName:  "Ultra",
		TierID:    "ultra",
		Buckets:   bucketsChanged,
		UpdatedAt: t0.Add(20 * time.Minute).Unix(),
	})
	if !st.dirty {
		t.Fatal("snapshot past 15m heartbeat interval must mark dirty=true")
	}
}
