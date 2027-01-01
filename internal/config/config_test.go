package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDefaultConfigDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.CDP.Enabled || !cfg.CDP.WindowHUD {
		t.Fatalf("expected DefaultConfig CDP.Enabled and CDP.WindowHUD true, got %+v", cfg.CDP)
	}
	if cfg.Colab.Enabled {
		t.Fatalf("expected DefaultConfig Colab.Enabled false, got true")
	}
	if cfg.Colab.CLIPath != "" {
		t.Fatalf("expected DefaultConfig Colab.CLIPath empty, got %q", cfg.Colab.CLIPath)
	}
	if !cfg.Telegram.NotifyQuotaRefill {
		t.Fatalf("expected DefaultConfig Telegram.NotifyQuotaRefill true, got false")
	}
	if cfg.Pricing.UltraMonthlyUSD != 0 {
		t.Fatalf("expected DefaultConfig UltraMonthlyUSD 0 (auto), got %v", cfg.Pricing.UltraMonthlyUSD)
	}
	if len(cfg.CDP.HUDInstances) != 0 {
		t.Fatalf("expected empty HUDInstances (all instances), got %v", cfg.CDP.HUDInstances)
	}
	if cfg.CDP.HUDPosition != "top-right" {
		t.Fatalf("expected DefaultConfig CDP.HUDPosition=top-right, got %q", cfg.CDP.HUDPosition)
	}
	if cfg.Paths.MainAppPath == "" {
		t.Fatalf("expected non-empty MainAppPath for %s", runtime.GOOS)
	}
	if cfg.Paths.ProfilesDir == "" {
		t.Fatalf("expected non-empty ProfilesDir")
	}
}

func TestHUDPositionValidationFallbackToTopRight(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, ".config", "agymate", "config.json")
	t.Setenv("AGYMATE_CONFIG", cfgPath)

	for _, invalid := range []string{"", "center", "middle-top", "unknown"} {
		if got := NormalizeHUDPosition(invalid); got != "top-right" {
			t.Fatalf("NormalizeHUDPosition(%q) = %q, want top-right", invalid, got)
		}
	}
	for _, valid := range []string{"top-right", "top-left", "bottom-right", "bottom-left"} {
		if got := NormalizeHUDPosition("  " + strings.ToUpper(valid) + " "); got != valid {
			t.Fatalf("NormalizeHUDPosition(%q) = %q, want %q", valid, got, valid)
		}
	}

	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"cdp":{"hudPosition":"invalid-corner"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load invalid hudPosition failed: %v", err)
	}
	if loaded.CDP.HUDPosition != "top-right" {
		t.Fatalf("expected invalid hudPosition to fall back to top-right, got %q", loaded.CDP.HUDPosition)
	}
}

func TestLoadAutoDetectsFirstRunOptionalFeatures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGYMATE_CONFIG", filepath.Join(home, ".config", "agymate", "config.json"))
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANGUAGE", "")
	t.Setenv("LANG", "en_US.UTF-8")

	// Case 1: clean environment disables optional colab integration by default.
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load clean EN failed: %v", err)
	}
	if cfg.Colab.Enabled {
		t.Fatalf("expected Colab.Enabled false when colab-safe absent")
	}

	// Case 2: optional colab-safe installed, no config.json yet.
	colabPath := filepath.Join(home, ".local", "bin", "colab-safe")
	if err := os.MkdirAll(filepath.Dir(colabPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(colabPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with optional integrations failed: %v", err)
	}
	if !cfg.Colab.Enabled {
		t.Fatalf("expected Colab.Enabled true when colab-safe detected")
	}

	// Case 3: explicit config.json overrides environment detection and preserves 0/false values.
	cfg.CDP.WindowHUD = false
	cfg.Colab.Enabled = false
	cfg.Pricing.UltraMonthlyUSD = 0
	if err := Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load saved failed: %v", err)
	}
	if loaded.CDP.WindowHUD || loaded.Colab.Enabled {
		t.Fatalf("expected explicit disabled flags preserved, got hud=%v colab=%v", loaded.CDP.WindowHUD, loaded.Colab.Enabled)
	}
	if loaded.Pricing.UltraMonthlyUSD != 0 {
		t.Fatalf("expected explicit 0 subscription baseline preserved, got %v", loaded.Pricing.UltraMonthlyUSD)
	}

	// Case 4: Existing saved config.json with legacy unknown zhInject/zhScriptPath keys loads cleanly.
	cfgPath := ConfigPath()
	if err := os.WriteFile(cfgPath, []byte(`{"cdp":{"enabled":true,"zhInject":true,"zhScriptPath":"/tmp/legacy.js","windowHud":true}}`), 0o600); err != nil {
		t.Fatalf("write legacy config failed: %v", err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatalf("Load legacy config failed: %v", err)
	}
	if !reloaded.CDP.Enabled || !reloaded.CDP.WindowHUD {
		t.Fatalf("expected legacy config to load cleanly with WindowHUD=true, got %+v", reloaded.CDP)
	}
}

func TestEvaluateQuotaRefillStateMachine(t *testing.T) {
	st := LoadState(filepath.Join(t.TempDir(), "state.json"))
	now := time.Unix(1_700_000_000, 0)
	key := "alice@example.com:claude_weekly"

	// Healthy from the start -> must never emit a false refill alert.
	if st.EvaluateQuotaRefill(key, 100, 20, now.Unix()+3600, now) {
		t.Fatalf("unexpected refill alert when bucket was never low")
	}

	// Drops to 0% -> records low seen, no refill yet.
	if st.EvaluateQuotaRefill(key, 0, 20, now.Unix()+3600, now) {
		t.Fatalf("unexpected refill alert while exhausted")
	}

	// Partial recovery (50%) -> still below 80% threshold.
	if st.EvaluateQuotaRefill(key, 50, 20, now.Unix()+7200, now.Add(time.Hour)) {
		t.Fatalf("unexpected refill alert at 50%%")
	}

	// Full refill (100%) on new reset window -> fires once!
	nextReset := now.Unix() + 7*86400
	if !st.EvaluateQuotaRefill(key, 100, 20, nextReset, now.Add(2*time.Hour)) {
		t.Fatalf("expected refill alert on recovery to 100%%")
	}

	// Repeated poll at 100% -> deduplicated!
	if st.EvaluateQuotaRefill(key, 100, 20, nextReset, now.Add(2*time.Hour+time.Minute)) {
		t.Fatalf("expected duplicate refill alert to be suppressed")
	}

	// Next cycle: drops again, then refills on a later reset window -> fires again!
	if st.EvaluateQuotaRefill(key, 10, 20, nextReset, now.Add(24*time.Hour)) {
		t.Fatalf("unexpected refill alert while low in cycle 2")
	}
	if !st.EvaluateQuotaRefill(key, 95, 20, nextReset+7*86400, now.Add(8*24*time.Hour)) {
		t.Fatalf("expected refill alert in cycle 2")
	}
}

func TestLegacyBoxConfigMigration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, ".config", "agymate", "config.json")
	t.Setenv("AGYMATE_CONFIG", cfgPath)

	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyJSON := `{
  "box": {
    "mainAppPath": "/custom/Antigravity.app",
    "ideAppPath": "/custom/Antigravity IDE.app",
    "boxAppPath": "/Applications/Antigravity-Box.app",
    "updateScriptPath": "~/legacy/update-box.sh",
    "profilesDir": "~/custom-profiles"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load legacy failed: %v", err)
	}
	if loaded.Paths.MainAppPath != "/custom/Antigravity.app" ||
		loaded.Paths.IDEAppPath != "/custom/Antigravity IDE.app" ||
		loaded.Paths.ProfilesDir != "~/custom-profiles" {
		t.Fatalf("expected legacy box paths migrated to Paths, got %+v", loaded.Paths)
	}

	if err := Save(loaded); err != nil {
		t.Fatalf("Save migrated config failed: %v", err)
	}
	savedRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedRaw), `"box"`) || strings.Contains(string(savedRaw), "boxAppPath") {
		t.Fatalf("expected Save() to emit only paths without box keys, got:\n%s", string(savedRaw))
	}
}

func TestPersistentStateAccountCacheAndRollover(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := LoadState(statePath)

	futureReset := time.Unix(2000000000, 0)
	pastReset := time.Unix(1700000000, 0)
	st.RecordAccountSnapshot("main", CachedAccountState{
		Email:     "User@Example.com",
		UserName:  "User",
		PlanName:  "Google AI Ultra",
		TierID:    "g1-ultra-tier",
		UpdatedAt: 1750000000,
		Buckets: []CachedBucket{
			{
				GroupName:         "Gemini Models",
				BucketID:          "gemini-5h",
				DisplayName:       "Five Hour Limit Remaining",
				Window:            "5h",
				RemainingFraction: 0.42,
				RemainingPct:      42.0,
				ResetTime:         pastReset.UTC().Format(time.RFC3339),
				ResetUnix:         pastReset.Unix(),
			},
			{
				GroupName:         "Gemini Models",
				BucketID:          "gemini-weekly",
				DisplayName:       "Weekly Limit Remaining",
				Window:            "weekly",
				RemainingFraction: 0.75,
				RemainingPct:      75.0,
				ResetTime:         futureReset.UTC().Format(time.RFC3339),
				ResetUnix:         futureReset.Unix(),
			},
		},
	})
	st.SetColabHidden("Old@Example.com", true)
	if err := st.Save(); err != nil {
		t.Fatalf("Save state failed: %v", err)
	}

	reloaded := LoadState(statePath)
	if got := reloaded.LastInstanceAccount("main"); got != "User@Example.com" {
		t.Fatalf("expected LastInstanceAccount=User@Example.com, got %q", got)
	}
	if !reloaded.IsColabHidden("old@example.com") {
		t.Fatalf("expected IsColabHidden case-insensitive match")
	}

	now := time.Unix(1790000000, 0)
	snap, ok := reloaded.GetAccountSnapshot("user@example.com", now)
	if !ok {
		t.Fatalf("expected cached snapshot for user@example.com")
	}
	if snap.PlanName != "Google AI Ultra" || len(snap.Buckets) != 2 {
		t.Fatalf("unexpected cached snapshot: %+v", snap)
	}
	if snap.Buckets[0].RemainingPct != 100.0 || snap.Buckets[0].RemainingFraction != 1.0 || snap.Buckets[0].ResetUnix != 0 {
		t.Fatalf("expected expired 5h bucket rolled over to 100%%, got %+v", snap.Buckets[0])
	}
	if snap.Buckets[1].RemainingPct != 75.0 || snap.Buckets[1].ResetUnix != futureReset.Unix() {
		t.Fatalf("expected future weekly bucket untouched, got %+v", snap.Buckets[1])
	}
}

func TestLoadOrCreateHubToken(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, "hub.token")
	t.Setenv("AGYMATE_HUB_TOKEN", tokPath)

	if got := LoadHubToken(); got != "" {
		t.Fatalf("expected empty token before creation, got %q", got)
	}
	tok1, err := LoadOrCreateHubToken()
	if err != nil {
		t.Fatalf("LoadOrCreateHubToken failed: %v", err)
	}
	if len(tok1) < 32 {
		t.Fatalf("expected strong hex token, got len=%d", len(tok1))
	}
	st, err := os.Stat(tokPath)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 mode on hub.token, got %o", st.Mode().Perm())
	}
	tok2, err := LoadOrCreateHubToken()
	if err != nil || tok2 != tok1 {
		t.Fatalf("expected idempotent token %q, got %q (%v)", tok1, tok2, err)
	}
	if got := LoadHubToken(); got != tok1 {
		t.Fatalf("LoadHubToken mismatch: got %q want %q", got, tok1)
	}
}

func TestPersistentStateConcurrentSaveAndMutate(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st := LoadState(statePath)

	var wg sync.WaitGroup
	base := time.Now()

	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				now := base.Add(time.Duration(i*15) * time.Second)
				key := fmt.Sprintf("inst%d:gemini-5h", worker)
				st.RecordQuota(key, 1.0-float64(i%10)*0.05, now.Add(4*time.Hour).Unix(), now)
				_ = st.EstimateRunway(key, 0.85, now.Add(4*time.Hour).Unix(), now)
				st.RecordAccountSnapshot(fmt.Sprintf("inst%d", worker), CachedAccountState{
					Email:     fmt.Sprintf("user%d@example.com", worker),
					PlanName:  "Google AI Ultra",
					UpdatedAt: now.Unix(),
					Buckets: []CachedBucket{
						{BucketID: "gemini-5h", RemainingFraction: 0.85, RemainingPct: 85.0},
					},
				})
				st.SetColabHidden(fmt.Sprintf("hidden%d@example.com", worker), i%2 == 0)
				_ = st.ShouldNotifyLowQuota(key, int64(i/10+1), now)
			}
		}(g)
	}

	for s := 0; s < 4; s++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if err := st.Save(); err != nil {
					t.Errorf("concurrent Save failed: %v", err)
				}
				_ = st.SaveIfDirty()
			}
		}()
	}

	wg.Wait()
	if err := st.Save(); err != nil {
		t.Fatalf("final Save failed: %v", err)
	}

	reloaded := LoadState(statePath)
	if len(reloaded.QuotaHistory) != 6 || len(reloaded.AccountCache) != 6 {
		t.Fatalf("unexpected reloaded counts: quota=%d accounts=%d", len(reloaded.QuotaHistory), len(reloaded.AccountCache))
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("found leftover temp file %s", ent.Name())
		}
	}
}

func TestRecordQuotaDownsamplingCompactionAndRunway(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st := LoadState(statePath)

	now := time.Unix(1790000000, 0)
	resetTS := now.Add(5 * time.Hour).Unix()

	// Seed legacy bloated 14-day idle history (2500 points) + an expired >14d point.
	bloated := make([]QuotaPoint, 0, 2505)
	bloated = append(bloated, QuotaPoint{TS: now.Unix() - 15*86400, Remaining: 0.5, ResetTS: resetTS - 100000})
	for i := 0; i < 2500; i++ {
		ts := now.Unix() - 13*86400 + int64(i)*300
		if ts >= now.Unix()-3*3600 {
			break
		}
		bloated = append(bloated, QuotaPoint{TS: ts, Remaining: 1.0, ResetTS: resetTS + int64(i%3)})
	}
	st.QuotaHistory["main:gemini-5h"] = bloated

	// Trigger compaction even on an unchanged observation when history is bloated.
	st.RecordQuota("main:gemini-5h", 1.0, resetTS, now.Add(-2*time.Hour+60*time.Second))
	if got := len(st.QuotaHistory["main:gemini-5h"]); got > 20 {
		t.Fatalf("expected bloated flat 14d history to compact below 20 pts, got %d", got)
	}
	if st.QuotaHistory["main:gemini-5h"][0].TS < now.Unix()-14*86400 {
		t.Fatalf("expected >14d point to be pruned")
	}

	// Simulate active burn over past 90 minutes and verify EstimateRunway remains accurate.
	st.RecordQuota("main:gemini-5h", 1.0, resetTS, now.Add(-90*time.Minute))
	st.RecordQuota("main:gemini-5h", 0.90, resetTS, now.Add(-60*time.Minute))
	st.RecordQuota("main:gemini-5h", 0.80, resetTS, now.Add(-30*time.Minute))
	st.RecordQuota("main:gemini-5h", 0.70, resetTS, now)

	runway := st.EstimateRunway("main:gemini-5h", 0.70, resetTS, now)
	if runway.HoursUntilEmpty <= 0 || runway.BurnPctPerHour < 10.0 || !runway.ExhaustsBeforeReset {
		t.Fatalf("unexpected runway estimate: %+v", runway)
	}

	// Save compacts JSON and clears dirty flag; SaveIfDirty becomes a no-op.
	if err := st.SaveIfDirty(); err != nil {
		t.Fatalf("SaveIfDirty failed: %v", err)
	}
	if st.IsDirty() {
		t.Fatal("expected IsDirty=false after SaveIfDirty")
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "\n  ") {
		t.Fatalf("expected compact JSON in state.json, got indented output")
	}
}

func TestCompactQuotaHistoryPrunesOfflineAndExpiredKeys(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := LoadState(statePath)

	now := time.Unix(1790000000, 0)
	resetTS := now.Add(4 * time.Hour).Unix()

	// Offline instance with legacy 14d bloat (including sliding resetTS while idle at 100%)
	offlinePts := make([]QuotaPoint, 0, 500)
	for i := 0; i < 500; i++ {
		ts := now.Unix() - 10*86400 + int64(i)*600
		offlinePts = append(offlinePts, QuotaPoint{
			TS:        ts,
			Remaining: 1.0,
			ResetTS:   ts + 5*3600,
		})
	}
	st.QuotaHistory["offline:gemini-5h"] = offlinePts

	// Deleted instance with only expired (>14d) points
	st.QuotaHistory["deleted:gemini-5h"] = []QuotaPoint{
		{TS: now.Unix() - 15*86400, Remaining: 0.5, ResetTS: resetTS},
		{TS: now.Unix() - 14*86400 - 10, Remaining: 0.4, ResetTS: resetTS},
	}

	if !st.CompactQuotaHistory(now) {
		t.Fatal("expected CompactQuotaHistory to report changes")
	}
	if _, exists := st.QuotaHistory["deleted:gemini-5h"]; exists {
		t.Fatal("expected expired >14d key deleted:gemini-5h to be removed")
	}
	if got := len(st.QuotaHistory["offline:gemini-5h"]); got > 10 {
		t.Fatalf("expected offline flat plateau to compact <= 10 pts, got %d", got)
	}
	if !st.IsDirty() {
		t.Fatal("expected IsDirty=true after CompactQuotaHistory")
	}
	if st.CompactQuotaHistory(now) {
		t.Fatal("expected second CompactQuotaHistory pass to be a no-op")
	}
}

func TestNoteHostAppVersionDetectsBumpAndPreservesResumeSnapshot(t *testing.T) {
	dir := t.TempDir()
	st := LoadState(filepath.Join(dir, "state.json"))
	now := time.Now()

	// First observation only seeds the baseline; it must not be reported as an update.
	changed, prev := st.NoteHostAppVersion("2.40.0", []string{"alt1", "work"}, now)
	if changed || prev != "" {
		t.Fatalf("first observation must seed baseline, got changed=%v prev=%q", changed, prev)
	}
	if st.LastHostAppVersion() != "2.40.0" {
		t.Fatalf("expected baseline 2.40.0, got %q", st.LastHostAppVersion())
	}

	// Same version, running set shrinks: snapshot updates but no update event fires.
	changed, _ = st.NoteHostAppVersion("2.40.0", []string{"alt1"}, now.Add(time.Minute))
	if changed {
		t.Fatal("same version must not report an update")
	}

	// Updater replaces the bundle and kills every sandbox window before the next poll.
	// The pre-update running set must be preserved as resume candidates.
	changed, prev = st.NoteHostAppVersion("2.41.1", nil, now.Add(2*time.Minute))
	if !changed || prev != "2.40.0" {
		t.Fatalf("expected update 2.40.0 -> 2.41.1, got changed=%v prev=%q", changed, prev)
	}
	vu, ok := st.VersionUpdate()
	if !ok || vu.From != "2.40.0" || vu.To != "2.41.1" {
		t.Fatalf("unexpected version update record: %+v", vu)
	}
	if len(vu.ResumeCandidates) != 1 || vu.ResumeCandidates[0] != "alt1" {
		t.Fatalf("expected pre-update resume candidates [cdh], got %v", vu.ResumeCandidates)
	}

	// Persisted state must round-trip the update record and resume set.
	if err := st.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded := LoadState(filepath.Join(dir, "state.json"))
	if got := reloaded.LastHostAppVersion(); got != "2.41.1" {
		t.Fatalf("expected reloaded version 2.41.1, got %q", got)
	}
	vu2, ok := reloaded.VersionUpdate()
	if !ok || len(vu2.ResumeCandidates) != 1 || vu2.ResumeCandidates[0] != "alt1" {
		t.Fatalf("expected resume candidates to survive reload, got %+v", vu2)
	}

	// Acknowledging clears the banner payload and resume candidates.
	reloaded.AckVersionUpdate(now.Add(3 * time.Minute))
	vu3, _ := reloaded.VersionUpdate()
	if vu3.AckedAt == 0 || len(vu3.ResumeCandidates) != 0 {
		t.Fatalf("expected acknowledged update with cleared candidates, got %+v", vu3)
	}
}

func TestConfigUpdateDeepMergeAndBounds(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Pricing.Mode = "promo"
	cfg.Pricing.USDToCNY = 7.35
	cfg.Pricing.UltraMonthlyUSD = 200
	cfg.Colab.Enabled = true
	cfg.Colab.CLIPath = "/custom/colab-safe"
	cfg.Colab.PollIntervalSec = 45
	cfg.CDP.HUDPosition = "bottom-left"
	cfg.CDP.HUDInstances = []string{"main", "p1"}

	var upd ConfigUpdate
	if err := json.Unmarshal([]byte(`{
		"pricing": {"currency": "CNY"},
		"colab": {"enabled": false},
		"cdp": {"windowHud": false, "hudInstances": null}
	}`), &upd); err != nil {
		t.Fatalf("unmarshal partial ConfigUpdate: %v", err)
	}
	cfg.ApplyUpdate(upd)

	if cfg.Pricing.Currency != "CNY" || cfg.Pricing.Mode != "promo" || cfg.Pricing.USDToCNY != 7.35 || cfg.Pricing.UltraMonthlyUSD != 200 {
		t.Fatalf("pricing partial update clobbered siblings: %+v", cfg.Pricing)
	}
	if cfg.Colab.Enabled || cfg.Colab.CLIPath != "/custom/colab-safe" || cfg.Colab.PollIntervalSec != 45 {
		t.Fatalf("colab partial disable failed or clobbered siblings: %+v", cfg.Colab)
	}
	if cfg.CDP.WindowHUD || cfg.CDP.HUDPosition != "bottom-left" || len(cfg.CDP.HUDInstances) != 2 {
		t.Fatalf("cdp partial update clobbered siblings or null: %+v", cfg.CDP)
	}

	// Verify PollIntervalSec unified clamp [5, 120].
	cfg.PollIntervalSec = 2
	applyDefaults(&cfg)
	if cfg.PollIntervalSec != 15 {
		t.Fatalf("expected PollIntervalSec < 5 defaulted to 15, got %d", cfg.PollIntervalSec)
	}
	cfg.PollIntervalSec = 500
	applyDefaults(&cfg)
	if cfg.PollIntervalSec != 120 {
		t.Fatalf("expected PollIntervalSec > 120 clamped to 120, got %d", cfg.PollIntervalSec)
	}
}

func TestLoadStatePreservesCorruptBackupAndHubTokenTightensPerms(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	if err := os.WriteFile(statePath, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := LoadState(statePath)
	if st == nil || st.QuotaHistory == nil {
		t.Fatal("expected initialized state after corrupt load")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, ent := range ents {
		if strings.HasPrefix(ent.Name(), "state.json.corrupt.") {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Fatalf("expected corrupt backup file created in %s, entries=%v", dir, ents)
	}

	// EvaluateQuotaRefill with resetTS==0 must not churn dirty on repeated low polls.
	now := time.Unix(1_700_000_000, 0)
	st.EvaluateQuotaRefill("k:5h", 10, 20, 0, now)
	if err := st.SaveIfDirty(); err != nil {
		t.Fatal(err)
	}
	st.EvaluateQuotaRefill("k:5h", 10, 20, 0, now.Add(30*time.Second))
	if st.IsDirty() {
		t.Fatal("expected repeated low poll with resetTS==0 not to re-dirty state")
	}

	if runtime.GOOS != "windows" {
		tokPath := filepath.Join(dir, "hub.token")
		t.Setenv("AGYMATE_HUB_TOKEN", tokPath)
		if err := os.WriteFile(tokPath, []byte("abcdef123456\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateHubToken(); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(tokPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected hub.token tightened to 0600, got %o", info.Mode().Perm())
		}
	}
}

func TestWorkspaceBindingsMergeAndResolve(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	realRoot := filepath.Join(home, "code", "app")
	subDir := filepath.Join(realRoot, "services", "api")
	siblingDir := filepath.Join(home, "code", "app2")
	for _, dir := range []string{subDir, siblingDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkRoot := filepath.Join(home, "app-link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	if err := cfg.ApplyJSONUpdate([]byte(`{"workspaceBindings":{"~/code":"main","~/code/app":"p2","~/code/app/services":"p3"}}`)); err != nil {
		t.Fatalf("initial workspaceBindings update failed: %v", err)
	}
	if len(cfg.WorkspaceBindings) != 3 {
		t.Fatalf("expected 3 bindings, got %+v", cfg.WorkspaceBindings)
	}

	// Empty object must preserve all existing bindings.
	if err := cfg.ApplyJSONUpdate([]byte(`{"workspaceBindings":{}}`)); err != nil {
		t.Fatalf("empty workspaceBindings update failed: %v", err)
	}
	if len(cfg.WorkspaceBindings) != 3 {
		t.Fatalf("empty object should not delete bindings, got %+v", cfg.WorkspaceBindings)
	}

	// Exact, nested, symlink, non-existent child, and sibling boundary checks.
	if inst, pfx, ok := cfg.ResolveWorkspaceBinding(realRoot); !ok || inst != "p2" || pfx != "~/code/app" {
		t.Fatalf("exact match failed: inst=%q pfx=%q ok=%v", inst, pfx, ok)
	}
	if inst, pfx, ok := cfg.ResolveWorkspaceBinding(filepath.Join(subDir, "nonexistent-child")); !ok || inst != "p3" || pfx != "~/code/app/services" {
		t.Fatalf("longest nested match failed: inst=%q pfx=%q ok=%v", inst, pfx, ok)
	}
	if inst, pfx, ok := cfg.ResolveWorkspaceBinding(filepath.Join(linkRoot, "pkg")); !ok || inst != "p2" || pfx != "~/code/app" {
		t.Fatalf("symlink match failed: inst=%q pfx=%q ok=%v", inst, pfx, ok)
	}
	if inst, pfx, ok := cfg.ResolveWorkspaceBinding(siblingDir); !ok || inst != "main" || pfx != "~/code" {
		t.Fatalf("sibling /code/app2 must not match /code/app (want main via ~/code): inst=%q pfx=%q ok=%v", inst, pfx, ok)
	}
	if _, _, ok := cfg.ResolveWorkspaceBinding(filepath.Join(home, "other")); ok {
		t.Fatalf("expected unrelated path not to match")
	}

	// Partial delete via null and empty string keeps untouched keys.
	if err := cfg.ApplyJSONUpdate([]byte(`{"workspaceBindings":{"~/code/app":null,"~/code/app/services":""}}`)); err != nil {
		t.Fatalf("delete workspaceBindings update failed: %v", err)
	}
	if len(cfg.WorkspaceBindings) != 1 || cfg.WorkspaceBindings["~/code"] != "main" {
		t.Fatalf("expected only ~/code -> main remaining, got %+v", cfg.WorkspaceBindings)
	}

	// Non-JSON ApplyUpdate handles add/delete and cleans empty map to nil.
	cfg.ApplyUpdate(ConfigUpdate{WorkspaceBindings: map[string]string{"~/code": ""}})
	if cfg.WorkspaceBindings != nil {
		t.Fatalf("expected empty WorkspaceBindings normalized to nil, got %+v", cfg.WorkspaceBindings)
	}
}

func TestDockOffloadModeAndOverflowConfigNormalization(t *testing.T) {
	def := DefaultConfig()
	if !def.Dock.Enabled || def.Dock.OffloadMode != DockOffloadAuto || def.Dock.SlotOverflowPolicy != DockOverflowFallback || def.Dock.MaxRunning != 15 {
		t.Fatalf("unexpected DefaultConfig().Dock: %+v", def.Dock)
	}

	if got := NormalizeDockOffloadMode("", false); got != DockOffloadOff {
		t.Fatalf("NormalizeDockOffloadMode(\"\", false) = %q, want off", got)
	}
	if got := NormalizeDockOffloadMode("", true); got != DockOffloadAuto {
		t.Fatalf("NormalizeDockOffloadMode(\"\", true) = %q, want auto", got)
	}
	if got := NormalizeDockOffloadMode("ON", false); got != DockOffloadOn {
		t.Fatalf("NormalizeDockOffloadMode(\"ON\", false) = %q, want on", got)
	}
	if got := NormalizeDockOffloadMode("bogus", false); got != DockOffloadAuto {
		t.Fatalf("NormalizeDockOffloadMode(\"bogus\", false) = %q, want auto", got)
	}

	if got := NormalizeDockOverflowPolicy("queue"); got != DockOverflowQueue {
		t.Fatalf("NormalizeDockOverflowPolicy(\"queue\") = %q, want queue", got)
	}
	if got := NormalizeDockOverflowPolicy("unknown"); got != DockOverflowFallback {
		t.Fatalf("NormalizeDockOverflowPolicy(\"unknown\") = %q, want fallback", got)
	}

	if got := NormalizeDockMaxRunning(0); got != 15 {
		t.Fatalf("NormalizeDockMaxRunning(0) = %d, want 15", got)
	}
	if got := NormalizeDockMaxRunning(-3); got != 15 {
		t.Fatalf("NormalizeDockMaxRunning(-3) = %d, want 15", got)
	}
	if got := NormalizeDockMaxRunning(25); got != 15 {
		t.Fatalf("NormalizeDockMaxRunning(25) = %d, want 15", got)
	}
	if got := NormalizeDockMaxRunning(8); got != 8 {
		t.Fatalf("NormalizeDockMaxRunning(8) = %d, want 8", got)
	}

	// Legacy config file with only dock.enabled=false must normalize to offloadMode=off.
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, ".config", "agymate", "config.json")
	t.Setenv("AGYMATE_CONFIG", cfgPath)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"dock":{"enabled":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load legacy dock config: %v", err)
	}
	if loaded.Dock.Enabled || loaded.Dock.OffloadMode != DockOffloadOff {
		t.Fatalf("expected legacy enabled=false -> offloadMode=off, got %+v", loaded.Dock)
	}
	if loaded.Dock.SlotOverflowPolicy != DockOverflowFallback || loaded.Dock.MaxRunning != 15 {
		t.Fatalf("expected default overflow policy and maxRunning, got %+v", loaded.Dock)
	}

	// ApplyJSONUpdate linkage between offloadMode and enabled.
	cfg := DefaultConfig()
	if err := cfg.ApplyJSONUpdate([]byte(`{"dock":{"offloadMode":"off"}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate offloadMode=off: %v", err)
	}
	if cfg.Dock.Enabled || cfg.Dock.OffloadMode != DockOffloadOff {
		t.Fatalf("expected offloadMode=off -> Enabled=false, got %+v", cfg.Dock)
	}

	// Only enabled=true passed while previously off -> switches back to auto.
	if err := cfg.ApplyJSONUpdate([]byte(`{"dock":{"enabled":true}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate enabled=true: %v", err)
	}
	if !cfg.Dock.Enabled || cfg.Dock.OffloadMode != DockOffloadAuto {
		t.Fatalf("expected enabled=true from off -> offloadMode=auto, got %+v", cfg.Dock)
	}

	// Explicit offloadMode=on -> Enabled=true; then only enabled=false -> offloadMode=off.
	if err := cfg.ApplyJSONUpdate([]byte(`{"dock":{"offloadMode":"on","slotOverflowPolicy":"queue","maxRunning":10}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate offloadMode=on: %v", err)
	}
	if !cfg.Dock.Enabled || cfg.Dock.OffloadMode != DockOffloadOn || cfg.Dock.SlotOverflowPolicy != DockOverflowQueue || cfg.Dock.MaxRunning != 10 {
		t.Fatalf("unexpected Dock config after on update: %+v", cfg.Dock)
	}
	if err := cfg.ApplyJSONUpdate([]byte(`{"dock":{"enabled":false}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate enabled=false: %v", err)
	}
	if cfg.Dock.Enabled || cfg.Dock.OffloadMode != DockOffloadOff {
		t.Fatalf("expected enabled=false -> offloadMode=off, got %+v", cfg.Dock)
	}
	// Out-of-bounds maxRunning and invalid policy clamp cleanly.
	if err := cfg.ApplyJSONUpdate([]byte(`{"dock":{"maxRunning":99,"slotOverflowPolicy":"bad"}}`)); err != nil {
		t.Fatalf("ApplyJSONUpdate invalid bounds: %v", err)
	}
	if cfg.Dock.MaxRunning != 15 || cfg.Dock.SlotOverflowPolicy != DockOverflowFallback {
		t.Fatalf("expected clamped maxRunning=15 & fallback policy, got %+v", cfg.Dock)
	}
}
