package mcpapp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func isolateMCPEnv(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGYMATE_STATE", filepath.Join(dir, "state.json"))
	t.Setenv("AGYMATE_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("AGYMATE_HUB_TOKEN", filepath.Join(dir, "hub.token"))
	t.Setenv("AGYMATE_COLAB_ACCOUNTS", filepath.Join(dir, "colab.json"))

	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/overview" {
			_, _ = w.Write([]byte(`{"version":"0.9.0","accounts":[],"instances":[],"todaySummary":{},"burnRate15m":{},"monthRoi":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(mockHub.Close)

	cfg := config.DefaultConfig()
	cfg.ListenAddr = strings.TrimPrefix(mockHub.URL, "http://")
	cfg.Paths.ProfilesDir = filepath.Join(dir, "profiles")
	cfg.Colab.Enabled = false
	return cfg
}

func TestMCPInitializeToolsResourcesAndGuardrails(t *testing.T) {
	cfg := isolateMCPEnv(t)
	srv := NewServer(cfg)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"ui://agymate/app.html"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"open_dashboard","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"app_action","arguments":{"action":"profile_stop","instance":"main"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"app_action","arguments":{"action":"profile_stop","instance":"ide"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 8 {
		t.Fatalf("expected 8 JSON-RPC responses (notification skipped), got %d:\n%s", len(lines), out.String())
	}

	resps := make(map[int]map[string]any)
	for _, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid JSON response %q: %v", line, err)
		}
		id := int(obj["id"].(float64))
		resps[id] = obj
	}

	// 1. initialize advertises ui extension
	initRes := resps[1]["result"].(map[string]any)
	caps := initRes["capabilities"].(map[string]any)
	exts := caps["extensions"].(map[string]any)
	if _, ok := exts["io.modelcontextprotocol/ui"]; !ok {
		t.Fatalf("missing io.modelcontextprotocol/ui extension in initialize capabilities: %+v", caps)
	}

	// 2. tools/list has open_dashboard with aux_pane + global entrypoints and app_action with visibility=["app"]
	toolsRes := resps[2]["result"].(map[string]any)
	tools := toolsRes["tools"].([]any)
	var sawOpenDash, sawGetStatus, sawAppAction bool
	for _, rawT := range tools {
		tool := rawT.(map[string]any)
		switch tool["name"] {
		case "open_dashboard":
			sawOpenDash = true
			meta := tool["_meta"].(map[string]any)
			uiMeta := meta["ui"].(map[string]any)
			if uiMeta["resourceUri"] != AppResourceURI {
				t.Fatalf("open_dashboard resourceUri = %v, want %s", uiMeta["resourceUri"], AppResourceURI)
			}
			agyUI := meta["com.google.antigravity/ui"].(map[string]any)
			eps := agyUI["entrypoints"].([]any)
			if len(eps) != 2 {
				t.Fatalf("expected 2 entrypoints (aux_pane, global), got %+v", eps)
			}
		case "get_status":
			sawGetStatus = true
			meta := tool["_meta"].(map[string]any)
			uiMeta := meta["ui"].(map[string]any)
			if uiMeta["resourceUri"] != AppResourceURI {
				t.Fatalf("get_status resourceUri = %v, want %s", uiMeta["resourceUri"], AppResourceURI)
			}
		case "app_action":
			sawAppAction = true
			meta := tool["_meta"].(map[string]any)
			uiMeta := meta["ui"].(map[string]any)
			vis := uiMeta["visibility"].([]any)
			if len(vis) != 1 || vis[0] != "app" {
				t.Fatalf("expected app_action visibility=[\"app\"], got %+v", vis)
			}
		}
	}
	if !sawOpenDash || !sawGetStatus || !sawAppAction {
		t.Fatalf("missing expected tools: open_dashboard=%v get_status=%v app_action=%v", sawOpenDash, sawGetStatus, sawAppAction)
	}

	// 4. resources/read returns valid single-file MCP App HTML
	readRes := resps[4]["result"].(map[string]any)
	contents := readRes["contents"].([]any)
	doc := contents[0].(map[string]any)
	if doc["mimeType"] != AppResourceMimeType {
		t.Fatalf("mimeType = %v, want %s", doc["mimeType"], AppResourceMimeType)
	}
	htmlText, _ := doc["text"].(string)
	if !strings.Contains(htmlText, "<!DOCTYPE html>") || !strings.Contains(htmlText, "AgyMate") {
		t.Fatalf("unexpected HTML document returned (len=%d)", len(htmlText))
	}

	// 5. open_dashboard returns view=dashboard
	openRes := resps[5]["result"].(map[string]any)
	openSC := openRes["structuredContent"].(map[string]any)
	if openSC["view"] != "dashboard" {
		t.Fatalf("open_dashboard structuredContent.view = %v, want dashboard", openSC["view"])
	}

	// 6. get_status returns view=inline
	statusRes := resps[6]["result"].(map[string]any)
	statusSC := statusRes["structuredContent"].(map[string]any)
	if statusSC["view"] != "inline" {
		t.Fatalf("get_status structuredContent.view = %v, want inline", statusSC["view"])
	}

	// 7 & 8. main and ide are strictly protected from lifecycle mutations
	for _, id := range []int{7, 8} {
		r := resps[id]["result"].(map[string]any)
		if isErr, _ := r["isError"].(bool); !isErr {
			t.Fatalf("expected isError=true when attempting to stop protected slot (id=%d), got %+v", id, r)
		}
	}
}

func TestMCPLoopbackIgnoresHTTPProxyAndSupportsNewTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGYMATE_STATE", filepath.Join(dir, "state.json"))
	t.Setenv("AGYMATE_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("AGYMATE_HUB_TOKEN", filepath.Join(dir, "hub.token"))
	t.Setenv("AGYMATE_COLAB_ACCOUNTS", filepath.Join(dir, "colab.json"))
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")

	var gotTelemetrySource, gotTelemetryWS, gotSessionsWS, gotExportRedact, gotExportMode string
	var gotSyncHit bool

	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/overview":
			_, _ = w.Write([]byte(`{"version":"0.9.0","accounts":[],"instances":[],"todaySummary":{},"burnRate15m":{},"monthRoi":{}}`))
		case "/api/telemetry":
			gotTelemetrySource = r.URL.Query().Get("source")
			gotTelemetryWS = r.URL.Query().Get("workspace")
			_, _ = w.Write([]byte(`{"report":{"presetLabel":"最近7天","source":"gemini-cli","summary":{"calls":3,"totalTokens":1200,"totalUsd":0.5}}}`))
		case "/api/sessions":
			if r.URL.Query().Get("q") == "auth" {
				gotSessionsWS = r.URL.Query().Get("workspace")
			}
			_, _ = w.Write([]byte(`{"live":[],"hits":[{"instanceId":"main","cascadeId":"11111111-1111-1111-1111-111111111111","title":"Test Session","workspace":"/repo/a","stepCount":4,"modifiedAt":"2026-12-22"}]}`))
		case "/api/quota/recommend":
			_, _ = w.Write([]byte(`{"ok":true,"pool":"gemini","instanceId":"work","email":"work@example.com","remainingPct":91.5,"windowName":"Gemini · 5小时限额","reason":"在线健康且余量最高"}`))
		case "/api/conversation/export":
			gotExportRedact = r.URL.Query().Get("redact")
			gotExportMode = r.URL.Query().Get("mode")
			_, _ = w.Write([]byte(`{"ok":true,"export":{"cascadeId":"11111111-1111-1111-1111-111111111111","mode":"handoff","redacted":true,"markdown":"# Handoff\nSafe summary"}}`))
		case "/api/instances/sync":
			gotSyncHit = true
			_, _ = w.Write([]byte(`{"ok":true,"report":{"checked":2,"synced":1}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer mockHub.Close()

	cfg := config.DefaultConfig()
	cfg.ListenAddr = strings.TrimPrefix(mockHub.URL, "http://")
	cfg.Paths.ProfilesDir = filepath.Join(dir, "profiles")
	srv := NewServer(cfg)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_tokens","arguments":{"preset":"last_7d","source":"gemini-cli","workspace":"/repo/a"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_sessions","arguments":{"query":"auth","workspace":"/repo/a","limit":5}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"recommend_quota","arguments":{"pool":"gemini"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"export_session","arguments":{"cascadeId":"latest"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"app_action","arguments":{"action":"profile_sync","restart":false}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d:\n%s", len(lines), out.String())
	}
	if gotTelemetrySource != "gemini-cli" || gotTelemetryWS != "/repo/a" {
		t.Fatalf("get_tokens did not forward source/workspace: source=%q ws=%q", gotTelemetrySource, gotTelemetryWS)
	}
	if gotSessionsWS != "/repo/a" {
		t.Fatalf("search_sessions did not forward workspace: %q", gotSessionsWS)
	}
	if gotExportRedact != "1" || gotExportMode != "handoff" {
		t.Fatalf("export_session defaults wrong: redact=%q mode=%q", gotExportRedact, gotExportMode)
	}
	if !gotSyncHit {
		t.Fatalf("app_action profile_sync did not call /api/instances/sync")
	}

	// Verify recommend_quota and export_session responses came from hubOnline=true despite broken HTTP_PROXY
	var r3, r4 map[string]any
	_ = json.Unmarshal([]byte(lines[2]), &r3)
	_ = json.Unmarshal([]byte(lines[3]), &r4)
	sc3 := r3["result"].(map[string]any)["structuredContent"].(map[string]any)
	if online, _ := sc3["hubOnline"].(bool); !online {
		t.Fatalf("expected hubOnline=true despite HTTP_PROXY, got %+v", sc3)
	}
	sc4 := r4["result"].(map[string]any)["structuredContent"].(map[string]any)
	if online, _ := sc4["hubOnline"].(bool); !online {
		t.Fatalf("expected export_session hubOnline=true despite HTTP_PROXY, got %+v", sc4)
	}
}

func TestMCPGeminiDockFleetTool(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGYMATE_STATE", filepath.Join(dir, "state.json"))
	t.Setenv("AGYMATE_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("AGYMATE_HUB_TOKEN", filepath.Join(dir, "hub.token"))
	t.Setenv("AGYMATE_COLAB_ACCOUNTS", filepath.Join(dir, "colab.json"))

	fleetDir := t.TempDir()
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", fleetDir)
	now := time.Now().Unix()
	metrics := `{"ts":` + strconv.FormatInt(now-30, 10) + `,"task_id":"mcp-t1","status":"done","actual_model":"Carbon","elapsed_sec":18.5,"dir":"/repo/x"}` + "\n"
	if err := os.WriteFile(filepath.Join(fleetDir, "metrics.jsonl"), []byte(metrics), 0o644); err != nil {
		t.Fatal(err)
	}

	// Point at an unreachable loopback address to test direct read-only fallback as well.
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:1"
	cfg.Paths.ProfilesDir = filepath.Join(dir, "profiles")
	srv := NewServer(cfg)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_geminidock_fleet","arguments":{"limit":5}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"app_query","arguments":{"section":"geminidock_fleet","limit":5}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %d:\n%s", len(lines), out.String())
	}

	var listResp, callResp, queryResp map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &listResp)
	_ = json.Unmarshal([]byte(lines[1]), &callResp)
	_ = json.Unmarshal([]byte(lines[2]), &queryResp)

	tools := listResp["result"].(map[string]any)["tools"].([]any)
	found := false
	for _, rawT := range tools {
		if rawT.(map[string]any)["name"] == "get_geminidock_fleet" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("get_geminidock_fleet missing from tools/list")
	}

	callRes := callResp["result"].(map[string]any)
	sc := callRes["structuredContent"].(map[string]any)
	fl := sc["fleet"].(map[string]any)
	if avail, _ := fl["available"].(bool); !avail {
		t.Fatalf("expected fleet available=true, got %+v", fl)
	}
	if int(fl["totalRuns24h"].(float64)) != 1 {
		t.Fatalf("expected totalRuns24h=1, got %+v", fl)
	}
	content := callRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "Carbon 1") {
		t.Fatalf("expected Carbon 1 in formatted fleet text, got %q", content)
	}

	qSC := queryResp["result"].(map[string]any)["structuredContent"].(map[string]any)
	qFl := qSC["fleet"].(map[string]any)
	if int(qFl["totalRuns24h"].(float64)) != 1 {
		t.Fatalf("expected app_query geminidock_fleet totalRuns24h=1, got %+v", qFl)
	}
}
