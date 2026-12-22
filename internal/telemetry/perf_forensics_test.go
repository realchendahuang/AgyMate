package telemetry

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func encodeTestVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	out = append(out, byte(v))
	return out
}

func encodeTestTag(fn, wt uint64) []byte {
	return encodeTestVarint((fn << 3) | wt)
}

func encodeTestFieldVarint(fn, v uint64) []byte {
	return append(encodeTestTag(fn, 0), encodeTestVarint(v)...)
}

func encodeTestFieldBytes(fn uint64, b []byte) []byte {
	out := append(encodeTestTag(fn, 2), encodeTestVarint(uint64(len(b)))...)
	return append(out, b...)
}

func TestWalkProtoFieldsAndUsageParity(t *testing.T) {
	u4 := append(encodeTestFieldVarint(1, 1532), encodeTestFieldVarint(2, 12000)...)
	u4 = append(u4, encodeTestFieldVarint(3, 850)...)
	u4 = append(u4, encodeTestFieldVarint(5, 48000)...)
	u4 = append(u4, encodeTestFieldBytes(7, []byte("bot-42"))...)
	u4 = append(u4, encodeTestFieldVarint(8, 1760000123)...)
	u4 = append(u4, encodeTestFieldVarint(9, 250)...)
	u4 = append(u4, encodeTestFieldVarint(10, 600)...)

	got := parseUsageProto(u4)
	dict := parseProtoDict(u4)
	if got.modelEnum != dict.firstVarint(1) ||
		got.input != int64(dict.firstVarint(2)) ||
		got.output != int64(dict.firstVarint(3)) ||
		got.cache != int64(dict.firstVarint(5)) ||
		got.botID != dict.firstString(7) ||
		got.ts != int64(dict.firstVarint(8)) ||
		got.thinking != int64(dict.firstVarint(9)) ||
		got.resp != int64(dict.firstVarint(10)) {
		t.Fatalf("parseUsageProto parity mismatch: got %+v", got)
	}

	dur := append(encodeTestFieldVarint(1, 2), encodeTestFieldVarint(2, 345_000_000)...)
	if ms := parseProtoDurationMs(dur); ms != 2345 {
		t.Fatalf("expected 2345ms, got %d", ms)
	}
}

func TestSnapshotMemoizationAndSortOrder(t *testing.T) {
	now := time.Now()
	ts1 := now.Add(-10 * time.Minute).Unix()
	ts2 := now.Add(-5 * time.Minute).Unix()
	snap := &Snapshot{
		records: []CallRecord{
			// Intentionally out of order: later Timestamp with smaller GenIndex
			{
				InstanceID: "main",
				CascadeID:  "c1",
				GenIndex:   0,
				Timestamp:  ts2,
				ModelName:  "Claude Sonnet 4.6",
				Input:      4000,
				CacheRead:  4000, // 8k prompt -> >5k & <=75% drop from 40k!
				Output:     500,
				TTFTMs:     400,
				StreamMs:   2000,
			},
			{
				InstanceID: "main",
				CascadeID:  "c1",
				GenIndex:   1,
				Timestamp:  ts1,
				ModelName:  "Claude Sonnet 4.6",
				Input:      4000,
				CacheRead:  36000, // 40k prompt chronologically first
				Output:     600,
				TTFTMs:     300,
				StreamMs:   1500,
			},
		},
		maxRecTS: ts2,
	}
	insts := []instances.Instance{{ID: "main", Account: "a@example.com"}}

	s1 := snap.SummarizeLatestByCascade(insts, "all")
	if s1["c1"].CompactedTurns != 1 {
		t.Fatalf("expected 1 compacted turn in chronological Timestamp order, got %+v", s1["c1"])
	}
	if s1["c1"].LastPrompt != 8000 {
		t.Fatalf("expected latest turn prompt=8000, got %d", s1["c1"].LastPrompt)
	}
	// Mutating returned map must not corrupt memoized cache.
	delete(s1, "c1")
	s2 := snap.SummarizeLatestByCascade(insts, "all")
	if _, ok := s2["c1"]; !ok {
		t.Fatal("memoized SummarizeLatestByCascade cache was mutated by caller")
	}

	h1 := snap.BuildHeatmap(insts, "all", "std", 4)
	if len(h1) != 28 {
		t.Fatalf("expected 28 heatmap days, got %d", len(h1))
	}
	h1[len(h1)-1].Calls = 9999
	h2 := snap.BuildHeatmap(insts, "all", "std", 4)
	if h2[len(h2)-1].Calls != 2 {
		t.Fatalf("expected memoized heatmap today calls=2, got %d", h2[len(h2)-1].Calls)
	}

	saved1 := snap.TodaySavedByCacheUSD(insts, "std", "all", now)
	saved2 := snap.TodaySavedByCacheUSD(insts, "std", "all", now)
	if saved1 <= 0 || saved1 != saved2 {
		t.Fatalf("expected stable positive TodaySavedByCacheUSD, got %.6f vs %.6f", saved1, saved2)
	}
}

func TestGeminiCLICollectPrunesNodeModulesAndCaches(t *testing.T) {
	tmp := t.TempDir()
	goodDir := filepath.Join(tmp, "proj-a", "chats")
	badDir := filepath.Join(tmp, "proj-a", "node_modules", "pkg", "chats")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sess := `{"sessionId":"s1","messages":[{"id":"m1","type":"gemini","model":"gemini-2.5-pro","timestamp":"2026-04-01T10:00:00Z","tokens":{"input":1000,"cached":2000,"output":300}}]}`
	if err := os.WriteFile(filepath.Join(goodDir, "session-1.json"), []byte(sess), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "session-2.json"), []byte(sess), 0o600); err != nil {
		t.Fatal(err)
	}

	st := NewStore(nil)
	st.collectMu.Lock()
	recs1, changed1 := st.collectGeminiCLIRecords(tmp)
	recs2, changed2 := st.collectGeminiCLIRecords(tmp)
	st.collectMu.Unlock()

	if !changed1 || len(recs1) != 1 {
		t.Fatalf("expected 1 record and changed=true (node_modules skipped), got len=%d changed=%v", len(recs1), changed1)
	}
	if changed2 || len(recs2) != 1 {
		t.Fatalf("expected unchanged second collect returning cached slice, got len=%d changed=%v", len(recs2), changed2)
	}
}

func TestQueryTelemetryWorkspaceImagesForensicsAndInsights(t *testing.T) {
	now := time.Now()
	st := NewStore(nil)
	tmpDir := t.TempDir()
	st.SetGeminiCLITmpDir(tmpDir)
	insts := []instances.Instance{{ID: "main", Account: "dev@example.com"}}
	metas := map[string]summaryMeta{
		"main:c-root": {InstanceID: "main", CascadeID: "c-root", Workspace: "/work/alpha", Title: "Alpha"},
		"main:c-sub":  {InstanceID: "main", CascadeID: "c-sub", ParentID: "c-root", Title: "Sub"},
	}
	st.snapMu.Lock()
	st.latestSumGen = 1
	st.latestSumKey = ""
	st.latestSumMap = metas
	st.latestSnap = &Snapshot{
		instKey:     buildInstListKey(insts) + "\x1d" + tmpDir,
		sumGen:      1,
		summaryMeta: metas,
		records: []CallRecord{
			{InstanceID: "main", CascadeID: "c-root", GenIndex: 0, Timestamp: now.Add(-6 * time.Minute).Unix(), ModelName: "Claude Opus 4.6", Input: 5000, CacheRead: 45000, Output: 500},
			// Cache bust: model switch on large prompt -> cache drops < 40%
			{InstanceID: "main", CascadeID: "c-root", GenIndex: 1, Timestamp: now.Add(-5 * time.Minute).Unix(), ModelName: "Gemini 4 Neon", Input: 48000, CacheRead: 2000, Output: 500},
			// Second bust to cross insight threshold
			{InstanceID: "main", CascadeID: "c-root", GenIndex: 2, Timestamp: now.Add(-4 * time.Minute).Unix(), ModelName: "Claude Opus 4.6", Input: 49000, CacheRead: 1000, Output: 500},
			// Subagent call attributed via parent workspace
			{InstanceID: "main", CascadeID: "c-sub", GenIndex: 0, Timestamp: now.Add(-3 * time.Minute).Unix(), ModelName: "Claude Opus 4.6", Input: 20000, CacheRead: 0, Output: 1000},
		},
		images: []ImageEvent{
			{Timestamp: now.Add(-2 * time.Minute).Unix(), InstanceID: "main", CascadeID: "c-root"},
		},
		maxRecTS: now.Unix(),
	}
	st.snapMu.Unlock()

	rep := st.QueryTelemetryBySource(insts, "today", "std", "all", "/work/alpha", "", 0)
	if rep.Summary.ImageCalls != 1 || rep.Summary.ImageUSD != imageGenUnitCost {
		t.Fatalf("expected workspace-filtered image call to be attributed, got calls=%d usd=%.2f", rep.Summary.ImageCalls, rep.Summary.ImageUSD)
	}
	if len(rep.ByWorkspace) != 1 {
		t.Fatalf("expected 1 workspace aggregate, got %d", len(rep.ByWorkspace))
	}
	ws := rep.ByWorkspace[0]
	if ws.CacheBusts < 2 || ws.WastedUSD <= 0 {
		t.Fatalf("expected workspace cache busts >= 2 and wastedUsd > 0, got %+v", ws)
	}
	if ws.SubagentCostUSD <= 0 {
		t.Fatalf("expected positive subagentCostUsd, got %+v", ws)
	}
	if ws.EfficiencyScore < 1 || ws.EfficiencyScore > 100 {
		t.Fatalf("expected EfficiencyScore in [1,100], got %d", ws.EfficiencyScore)
	}
	if len(rep.Insights) == 0 {
		t.Fatalf("expected deterministic Insights to be generated for cache busts")
	}
}

func BenchmarkParseSingleDB(b *testing.B) {
	dir := b.TempDir()
	dbPath := filepath.Join(dir, "11111111-1111-4111-8111-111111111111.db")
	con, err := sql.Open("sqlite", dbPath)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := con.Exec(`CREATE TABLE steps (idx INTEGER, step_type INTEGER, metadata BLOB); CREATE TABLE gen_metadata (idx INTEGER, data BLOB);`); err != nil {
		b.Fatal(err)
	}
	dur := append(encodeTestFieldVarint(1, 1), encodeTestFieldVarint(2, 250_000_000)...)
	for i := 0; i < 200; i++ {
		bot := fmt.Sprintf("bot-%d", i)
		tsMsg := encodeTestFieldVarint(1, uint64(1760000000+i))
		u9 := append(encodeTestFieldVarint(1, 1532), encodeTestFieldBytes(7, []byte(bot))...)
		meta := append(encodeTestFieldBytes(1, tsMsg), encodeTestFieldBytes(9, u9)...)
		if _, err := con.Exec(`INSERT INTO steps VALUES (?, 1, ?)`, i, meta); err != nil {
			b.Fatal(err)
		}

		u4 := append(encodeTestFieldVarint(1, 1532), encodeTestFieldVarint(2, 3000)...)
		u4 = append(u4, encodeTestFieldVarint(3, 600)...)
		u4 = append(u4, encodeTestFieldVarint(5, 42000)...)
		u4 = append(u4, encodeTestFieldBytes(7, []byte(bot))...)
		u4 = append(u4, encodeTestFieldVarint(9, 150)...)
		u4 = append(u4, encodeTestFieldVarint(10, 450)...)
		kv := append(encodeTestFieldBytes(1, []byte("last_step_index")), encodeTestFieldBytes(2, []byte(fmt.Sprintf("%d", i)))...)
		m1 := append(encodeTestFieldVarint(3, 1532), encodeTestFieldBytes(4, u4)...)
		m1 = append(m1, encodeTestFieldBytes(11, dur)...)
		m1 = append(m1, encodeTestFieldBytes(12, dur)...)
		m1 = append(m1, encodeTestFieldBytes(20, kv)...)
		blob := encodeTestFieldBytes(1, m1)
		if _, err := con.Exec(`INSERT INTO gen_metadata VALUES (?, ?)`, i, blob); err != nil {
			b.Fatal(err)
		}
	}
	_ = con.Close()

	st := NewStore(nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recs, _, ok := st.parseSingleDB("main", dbPath)
		if !ok || len(recs) != 200 {
			b.Fatalf("unexpected parse result ok=%v len=%d", ok, len(recs))
		}
	}
}
