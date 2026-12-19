package telemetry

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestQueryTelemetryWorkspaceSubagentRollupAndFilter(t *testing.T) {
	tmp := t.TempDir()
	gdir := filepath.Join(tmp, "gemini")
	now := time.Now()
	nowTS := now.Unix()

	parentCID := "aaaaaaaa-1111-1111-1111-111111111111"
	childCID := "aaaaaaaa-2222-2222-2222-222222222222"
	otherCID := "bbbbbbbb-3333-3333-3333-333333333333"

	createTestConvDB(t, filepath.Join(gdir, "conversations", parentCID+".db"), makeStepMetadataBlob(nowTS-120, 2000, 18000, 400, "bot-parent"))
	createTestConvDB(t, filepath.Join(gdir, "conversations", childCID+".db"), makeStepMetadataBlob(nowTS-90, 1000, 9000, 200, "bot-child"))
	createTestConvDB(t, filepath.Join(gdir, "conversations", otherCID+".db"), makeStepMetadataBlob(nowTS-60, 500, 4500, 100, "bot-other"))

	sumDB := filepath.Join(gdir, "conversation_summaries.db")
	con, err := sql.Open("sqlite", sumDB)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	if _, err := con.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			parent_conversation_id TEXT,
			title TEXT,
			workspace_uris TEXT,
			status TEXT,
			step_count INTEGER,
			last_modified_time TEXT
		);
	`); err != nil {
		t.Fatal(err)
	}
	mod := now.Format(time.RFC3339)
	if _, err := con.Exec(`INSERT INTO conversation_summaries VALUES(?, '', 'Main Refactor', '["file:///Users/dev/code/AgyMate"]', 'IDLE', 5, ?)`, parentCID, mod); err != nil {
		t.Fatal(err)
	}
	// Subagent has empty workspace_uris and points to parentCID -> must roll up into AgyMate!
	if _, err := con.Exec(`INSERT INTO conversation_summaries VALUES(?, ?, 'Subagent Scan', '', 'IDLE', 2, ?)`, childCID, parentCID, mod); err != nil {
		t.Fatal(err)
	}
	if _, err := con.Exec(`INSERT INTO conversation_summaries VALUES(?, '', 'Docs Site', '["file:///Users/dev/code/Docs"]', 'IDLE', 3, ?)`, otherCID, mod); err != nil {
		t.Fatal(err)
	}

	instList := []instances.Instance{{ID: "main", Label: "Main", GeminiDirs: []string{gdir}}}
	store := NewStore(nil)

	allRep := store.QueryTelemetryFiltered(instList, "today", "std", "all", "all", 0)
	if len(allRep.ByWorkspace) != 2 {
		t.Fatalf("expected 2 workspaces, got %d: %+v", len(allRep.ByWorkspace), allRep.ByWorkspace)
	}
	wsAgy := allRep.ByWorkspace[0]
	if wsAgy.Name != "AgyMate" || wsAgy.Calls != 2 || wsAgy.SubagentCalls != 1 || wsAgy.Sessions != 1 {
		t.Fatalf("expected AgyMate rollup with 2 calls (1 subagent) & 1 top-level session, got %+v", wsAgy)
	}

	// Filter to Docs only: Summary should narrow to 1 call, while ByWorkspace stays populated for switching.
	docsRep := store.QueryTelemetryFiltered(instList, "today", "std", "all", "/Users/dev/code/Docs", 0)
	if docsRep.Summary.Calls != 1 || len(docsRep.RecentCalls) != 1 || docsRep.RecentCalls[0].WorkspaceName != "Docs" {
		t.Fatalf("expected Docs filtered report to have 1 call, got summary=%+v recent=%+v", docsRep.Summary, docsRep.RecentCalls)
	}
	if len(docsRep.ByWorkspace) != 2 {
		t.Fatalf("expected ByWorkspace to remain populated during drill-down, got %d", len(docsRep.ByWorkspace))
	}

	// SearchConversationsFiltered by workspace
	hits := store.SearchConversationsFiltered(context.Background(), instList, "", "all", "/Users/dev/code/Docs", 10)
	if len(hits) != 1 || hits[0].CascadeID != otherCID {
		t.Fatalf("expected 1 Docs session hit, got %+v", hits)
	}
}

func TestConversationForensicsAndExportWithRedaction(t *testing.T) {
	tmp := t.TempDir()
	gdir := filepath.Join(tmp, "gemini")
	cid := "cccccccc-4444-4444-4444-444444444444"
	dbPath := filepath.Join(gdir, "conversations", cid+".db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	createTestSummaryDB(t, filepath.Join(gdir, "conversation_summaries.db"), cid, "Investigate Auth Token", "file:///Users/alice/code/secret-app", time.Now().Format(time.RFC3339))

	con, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	if _, err := con.Exec(`
		CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, metadata BLOB, step_payload BLOB);
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
	`); err != nil {
		t.Fatal(err)
	}

	nowTS := time.Now().Unix()
	stepMeta := func(ts int64, genIdx int, toolName, argsJSON string, outTok uint64) []byte {
		var md []byte
		md = append(md, encodeBytesField(1, encodeVarintField(1, uint64(ts)))...)
		md = append(md, encodeBytesField(20, encodeVarintField(3, uint64(genIdx)))...)
		if toolName != "" {
			var tc []byte
			tc = append(tc, encodeBytesField(2, []byte(toolName))...)
			tc = append(tc, encodeBytesField(3, []byte(argsJSON))...)
			md = append(md, encodeBytesField(4, tc)...)
			if outTok > 0 {
				md = append(md, encodeVarintField(23, outTok)...)
			}
		}
		return md
	}

	// Steps with sensitive email, home path, and API key to test redaction toggle.
	u0 := encodeBytesField(19, encodeBytesField(2, []byte("Fix login bug for alice@example.com in /Users/alice/code/secret-app using sk-proj-supersecretkey1234567890")))
	a0 := encodeBytesField(20, encodeBytesField(1, []byte("Updated middleware and rotated token Bearer abcdefghijklmnopqrstuvwxyz123456.")))
	ck0 := encodeBytesField(30, append(encodeVarintField(1, 1), encodeBytesField(4, []byte("Completed token validation fix"))...))

	_, _ = con.Exec(`INSERT INTO steps VALUES(0, 14, ?, ?)`, stepMeta(nowTS-600, 0, "", "", 0), u0)
	_, _ = con.Exec(`INSERT INTO steps VALUES(1, 15, ?, ?)`, stepMeta(nowTS-590, 0, "", "", 0), a0)
	_, _ = con.Exec(`INSERT INTO steps VALUES(2, 132, ?, NULL)`, stepMeta(nowTS-580, 1, "read_file", `{"Path":"/Users/alice/code/secret-app/big.json"}`, 28000))
	_, _ = con.Exec(`INSERT INTO steps VALUES(3, 23, ?, ?)`, stepMeta(nowTS-500, 1, "", "", 0), ck0)
	_, _ = con.Exec(`INSERT INTO steps VALUES(4, 15, ?, ?)`, stepMeta(nowTS-100, 2, "", "", 0), encodeBytesField(20, encodeBytesField(1, []byte("Switched to Claude for final review."))))

	// Gen 0: baseline 20k prompt (90% cache hit)
	// Gen 1: Spike +35k prompt (55k total, 85% cache hit, attributed to read_file)
	// Gen 2: Model switch -> cache bust (56k prompt, 10% cache hit -> wasted USD > 0)
	_, _ = con.Exec(`INSERT INTO gen_metadata VALUES(0, ?)`, makeGenMetadataBlob("b0", "Gemini 4 Pro", 1, 2000, 18000, 200, 50, 150, 1, 0, 1, 0))
	_, _ = con.Exec(`INSERT INTO gen_metadata VALUES(1, ?)`, makeGenMetadataBlob("b1", "Gemini 4 Pro", 2, 8000, 47000, 300, 100, 200, 1, 0, 2, 0))
	_, _ = con.Exec(`INSERT INTO gen_metadata VALUES(2, ?)`, makeGenMetadataBlob("b2", "Claude Sonnet 4.6", 4, 50000, 6000, 250, 50, 200, 1, 0, 2, 0))

	instList := []instances.Instance{{ID: "main", Label: "Main", GeminiDirs: []string{gdir}}}
	store := NewStore(nil)

	det := store.QueryConversationDetail(context.Background(), instList, "main", cid, "std")
	if det.Forensics == nil {
		t.Fatalf("expected Forensics summary to be populated")
	}
	if det.Forensics.SpikeCount != 1 {
		t.Fatalf("expected 1 spike turn, got %+v", det.Forensics)
	}
	if det.Forensics.CacheBustCount != 1 || len(det.Forensics.CacheBusts) != 1 || det.Forensics.CacheBusts[0].Reason != "model_switch" {
		t.Fatalf("expected 1 model_switch cache bust, got %+v", det.Forensics)
	}
	if det.Forensics.EstimatedWastedUSD <= 0 {
		t.Fatalf("expected positive EstimatedWastedUSD, got %+v", det.Forensics)
	}
	if len(det.Forensics.TopTools) != 1 || det.Forensics.TopTools[0].Name != "read_file" {
		t.Fatalf("expected read_file as top tool, got %+v", det.Forensics.TopTools)
	}
	if !det.Forensics.CompactRecommended || det.Forensics.CompactReason != "cache_drop" {
		t.Fatalf("expected CompactRecommended=true (cache_drop), got %+v", det.Forensics)
	}

	// Export raw (Redact=false): preserves original paths & email.
	rawExp, err := store.ExportConversation(context.Background(), instList, "main", cid, "std", ExportOptions{
		Mode:   "full",
		Redact: false,
		Lang:   "en",
	})
	if err != nil {
		t.Fatalf("ExportConversation raw failed: %v", err)
	}
	if !strings.Contains(rawExp.Markdown, "alice@example.com") || !strings.Contains(rawExp.Markdown, "/Users/alice/code/secret-app") {
		t.Fatalf("expected raw export to retain original text:\n%s", rawExp.Markdown)
	}

	// Export redacted (Redact=true): masks user path, email, sk- secret, Bearer token.
	redExp, err := store.ExportConversation(context.Background(), instList, "main", cid, "std", ExportOptions{
		Mode:   "digest",
		Redact: true,
		Lang:   "zh",
	})
	if err != nil {
		t.Fatalf("ExportConversation redacted failed: %v", err)
	}
	for _, leak := range []string{"alice@example.com", "/Users/alice/", "sk-proj-supersecretkey1234567890", "abcdefghijklmnopqrstuvwxyz123456"} {
		if strings.Contains(redExp.Markdown, leak) {
			t.Fatalf("redacted export leaked %q:\n%s", leak, redExp.Markdown)
		}
	}
	if !strings.Contains(redExp.Markdown, "a***@example.com") || !strings.Contains(redExp.Markdown, "[REDACTED_SECRET]") {
		t.Fatalf("expected redaction markers in output:\n%s", redExp.Markdown)
	}

	// Export handoff mode: includes goal, checkpoints, touched files, and next-step instruction.
	handoff, err := store.ExportConversation(context.Background(), instList, "main", cid, "std", ExportOptions{
		Mode:   "handoff",
		Redact: false,
		Lang:   "en",
	})
	if err != nil {
		t.Fatalf("ExportConversation handoff failed: %v", err)
	}
	for _, want := range []string{"# Session Handoff:", "## Original Goal", "## Completed Milestones", "## Recent Files & Tool Actions", "big.json", "## Next Step"} {
		if !strings.Contains(handoff.Markdown, want) {
			t.Fatalf("expected handoff markdown to contain %q:\n%s", want, handoff.Markdown)
		}
	}
}

func TestRedactTextPatterns(t *testing.T) {
	in := strings.Join([]string{
		"home=/Users/chendahuang/code/AgyMate",
		"win=C:\\Users\\Alice\\project",
		"mail=test.user@gmail.com",
		"gh=ghp_1234567890abcdefghij123456",
		"google=AIzaSyA1234567890abcdefghijklmnop1234",
		"tg=123456789:AAH1234567890abcdefghijklmnopqrstuv",
		"-----BEGIN RSA PRIVATE KEY-----\nPRIVATE_KEY_BODY_XYZ\n-----END RSA PRIVATE KEY-----",
	}, "\n")
	out := RedactText(in, "/Users/chendahuang")
	for _, forbidden := range []string{"chendahuang", "Alice", "test.user@gmail.com", "ghp_", "AIzaSy", "AAH1234", "PRIVATE_KEY_BODY_XYZ"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("RedactText leaked %q in:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "home=~/code/AgyMate") {
		t.Fatalf("expected homeDir replaced with ~, got:\n%s", out)
	}

	extra := "X-AgyMate-Token: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n" +
		"access=ya29.a0AfH6SMC_abcdefghijklmnop1234567890\n" +
		"refresh=1//0g_abcdefghijklmnopqrstuvwxyz1234567890"
	redExtra := RedactText(extra, "")
	for _, leak := range []string{"0123456789abcdef", "ya29.a0AfH6SMC", "1//0g_abcdef"} {
		if strings.Contains(redExtra, leak) {
			t.Fatalf("RedactText leaked %q in:\n%s", leak, redExtra)
		}
	}
}

func TestExportConversationRejectsPathTraversalAndCSVSafe(t *testing.T) {
	store := NewStore(nil)
	instList := []instances.Instance{{ID: "main", GeminiDirs: []string{t.TempDir()}}}
	for _, bad := range []string{"../../etc/passwd", "../secret", "not-a-uuid"} {
		if _, err := store.ExportConversation(context.Background(), instList, "main", bad, "std", ExportOptions{}); err == nil {
			t.Errorf("expected ExportConversation to reject %q", bad)
		}
	}

	csvBytes := store.ExportCSV(TelemetryReport{
		Instance: "main",
		ByModel: []ModelAggregate{
			{ModelName: "=CMD|'/C calc'!A0", Calls: 1, TotalUSD: 0.5},
		},
		RecentCalls: []RecentCall{
			{Title: "@SUM(1+1)", InstanceID: "main", USD: 0.1},
		},
	})
	csvStr := string(csvBytes)
	if strings.Contains(csvStr, ",=CMD") || strings.Contains(csvStr, ",@SUM") {
		t.Fatalf("ExportCSV did not neutralize formula injection:\n%s", csvStr)
	}
	if !strings.Contains(csvStr, "'=CMD") || !strings.Contains(csvStr, "'@SUM") {
		t.Fatalf("expected leading quote neutralization in ExportCSV:\n%s", csvStr)
	}
}

func TestScanCacheDeduplicatesSharedGeminiDir(t *testing.T) {
	gdir := filepath.Join(t.TempDir(), "shared")
	cid := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	convDir := filepath.Join(gdir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(convDir, cid+".db"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(nil)
	sum := store.ScanCache([]instances.Instance{
		{ID: "main", Account: "a@example.com", GeminiDirs: []string{gdir}},
		{ID: "ide", Account: "a@example.com", GeminiDirs: []string{gdir}},
	}, 1, nil)
	if len(sum.Items) != 1 || sum.TotalBytes != 4096 {
		t.Fatalf("expected shared GeminiDir deduplicated to 1 item / 4096 bytes, got len=%d bytes=%d", len(sum.Items), sum.TotalBytes)
	}
}

func TestCheckStepWaitingApprovalIgnoresWaitingTextInPayload(t *testing.T) {
	gdir := t.TempDir()
	convDir := filepath.Join(gdir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cid := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	dbPath := filepath.Join(convDir, cid+".db")
	con, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := con.Exec(`CREATE TABLE steps (idx integer PRIMARY KEY, status integer, permissions blob, metadata blob, step_payload blob)`); err != nil {
		t.Fatal(err)
	}
	if _, err := con.Exec(`INSERT INTO steps (idx, status, permissions, metadata, step_payload) VALUES (1, 0, NULL, NULL, ?)`, []byte("just discussing waiting state in code")); err != nil {
		t.Fatal(err)
	}
	con.Close()

	if CheckStepWaitingApproval([]string{gdir}, cid) {
		t.Fatal("CheckStepWaitingApproval falsely matched literal 'waiting' inside step_payload")
	}
}
