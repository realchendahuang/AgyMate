package telemetry

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestGeminiCLIScanDedupCacheAndSourceFilter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tmpDir := filepath.Join(home, ".gemini", "tmp")
	chatsA := filepath.Join(tmpDir, "proj-a", "chats")
	chatsB := filepath.Join(tmpDir, "proj-b", "chats")
	if err := os.MkdirAll(chatsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(chatsB, 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(time.Second)
	ts1 := now.Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	ts2 := now.Add(-5 * time.Minute).UTC().Format(time.RFC3339)

	// Session 1: input includes cached because total == input + output + thoughts + tool.
	sess1 := map[string]any{
		"sessionId":   "sess-1",
		"projectHash": "proj-a",
		"messages": []map[string]any{
			{
				"id":        "u1",
				"timestamp": ts1,
				"type":      "user",
				"tokens":    map[string]any{"input": 999, "total": 999},
			},
			{
				"id":        "m1",
				"timestamp": ts1,
				"type":      "gemini",
				"model":     "gemini-2.5-flash",
				"tokens": map[string]any{
					"input":    1000,
					"cached":   400,
					"output":   200,
					"thoughts": 50,
					"tool":     30,
					"total":    1280,
				},
			},
		},
	}
	raw1, _ := json.Marshal(sess1)
	file1 := filepath.Join(chatsA, "session-001.json")
	if err := os.WriteFile(file1, raw1, 0o600); err != nil {
		t.Fatal(err)
	}

	// Session 2: duplicates sess-1:m1 and adds a distinct record whose input is already non-cached.
	sess2 := map[string]any{
		"sessionId":   "sess-1",
		"projectHash": "proj-b",
		"messages": []map[string]any{
			{
				"id":        "m1",
				"timestamp": ts1,
				"type":      "gemini",
				"model":     "gemini-2.5-flash",
				"tokens":    map[string]any{"input": 1000, "cached": 400, "output": 200, "thoughts": 50, "tool": 30, "total": 1280},
			},
			{
				"id":        "m2",
				"timestamp": ts2,
				"type":      "gemini",
				"model":     "gemini-2.5-pro",
				"tokens":    map[string]any{"input": 500, "cached": 200, "output": 100, "thoughts": 20, "tool": 0, "total": 820},
			},
		},
	}
	raw2, _ := json.Marshal(sess2)
	if err := os.WriteFile(filepath.Join(chatsB, "session-002.json"), raw2, 0o600); err != nil {
		t.Fatal(err)
	}

	// Malformed JSON and oversized file must be skipped gracefully.
	if err := os.WriteFile(filepath.Join(chatsA, "session-bad.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	oversized := bytes.Repeat([]byte(" "), maxGeminiCLISessionBytes+10)
	if err := os.WriteFile(filepath.Join(chatsA, "session-big.json"), oversized, 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed one antigravity record via parseDBHook.
	agyDir := filepath.Join(home, "agy-gdir")
	convDir := filepath.Join(agyDir, "conversations")
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(convDir, "agy-1.db"), []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	instList := []instances.Instance{{ID: "main", GeminiDirs: []string{agyDir}}}

	store := NewStore(nil)
	store.SetGeminiCLITmpDir(tmpDir)
	store.parseDBHook = func(instID, dbPath string) ([]CallRecord, []ImageEvent) {
		return []CallRecord{{
			Timestamp:   now.Add(-2 * time.Minute).Unix(),
			InstanceID:  instID,
			CascadeID:   "agy-1",
			ModelName:   "Claude Sonnet 4.6 (Thinking)",
			Input:       100,
			CacheRead:   50,
			Output:      40,
			ResponseOut: 40,
		}}, []ImageEvent{{Timestamp: now.Add(-2 * time.Minute).Unix(), InstanceID: instID, CascadeID: "agy-1"}}
	}

	// First query: all sources.
	repAll := store.QueryTelemetryBySource(instList, "all", "std", "all", "all", "all", 0)
	wantAvail := []string{"antigravity", "gemini-cli"}
	if !reflect.DeepEqual(repAll.AvailableSources, wantAvail) {
		t.Fatalf("AvailableSources = %v, want %v", repAll.AvailableSources, wantAvail)
	}
	if repAll.Source != "all" {
		t.Fatalf("repAll.Source = %q, want all", repAll.Source)
	}
	if repAll.Summary.Calls != 3 {
		t.Fatalf("expected 3 deduplicated calls (1 agy + 2 gemini-cli), got %d", repAll.Summary.Calls)
	}
	if repAll.Summary.ImageCalls != 1 {
		t.Fatalf("expected 1 image call in all view, got %d", repAll.Summary.ImageCalls)
	}
	// Check non-double-counted cached input: m1=(1000-400)=600, m2=500, agy=100 => 1200.
	if repAll.Summary.InputTokens != 1200 {
		t.Fatalf("InputTokens = %d, want 1200", repAll.Summary.InputTokens)
	}
	if repAll.Summary.CacheTokens != 650 {
		t.Fatalf("CacheTokens = %d, want 650", repAll.Summary.CacheTokens)
	}

	// Unchanged second snapshot must reuse exact pointer (cache hit).
	snap1 := store.Snapshot(instList)
	snap2 := store.Snapshot(instList)
	if snap1 != snap2 {
		t.Fatalf("expected unchanged snapshot pointer reused on cache hit")
	}

	// Filter gemini-cli only: excludes antigravity calls and images.
	repGem := store.QueryTelemetryBySource(instList, "all", "std", "all", "all", "gemini-cli", 0)
	if repGem.Source != "gemini-cli" || repGem.Summary.Calls != 2 || repGem.Summary.ImageCalls != 0 {
		t.Fatalf("unexpected gemini-cli report: source=%q calls=%d imgs=%d", repGem.Source, repGem.Summary.Calls, repGem.Summary.ImageCalls)
	}
	for _, rc := range repGem.RecentCalls {
		if rc.Source != "gemini-cli" {
			t.Fatalf("expected gemini-cli RecentCall source, got %q", rc.Source)
		}
	}

	// Filter antigravity only: excludes gemini-cli records.
	repAgy := store.QueryTelemetryBySource(instList, "all", "std", "all", "all", "antigravity", 0)
	if repAgy.Source != "antigravity" || repAgy.Summary.Calls != 1 || repAgy.Summary.ImageCalls != 1 {
		t.Fatalf("unexpected antigravity report: source=%q calls=%d imgs=%d", repAgy.Source, repAgy.Summary.Calls, repAgy.Summary.ImageCalls)
	}

	// Invalid source normalizes to all ("").
	if got := NormalizeSource("bogus"); got != "" {
		t.Fatalf("NormalizeSource(bogus) = %q, want empty", got)
	}

	// Switching to an empty tmpDir removes gemini-cli from AvailableSources.
	emptyTmp := filepath.Join(home, "empty-tmp")
	store.SetGeminiCLITmpDir(emptyTmp)
	repEmptyGem := store.QueryTelemetryFiltered(instList, "all", "std", "all", "all", 0)
	if !reflect.DeepEqual(repEmptyGem.AvailableSources, []string{"antigravity"}) {
		t.Fatalf("expected only antigravity when gemini-cli absent, got %v", repEmptyGem.AvailableSources)
	}
	if repEmptyGem.Summary.Calls != 1 {
		t.Fatalf("expected 1 antigravity call after clearing gemini-cli dir, got %d", repEmptyGem.Summary.Calls)
	}
}
