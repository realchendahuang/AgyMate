package gui

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func TestDesktopAssetHandlerServesFreshIndexAndBridge(t *testing.T) {
	var openedView string
	var hidden bool
	backend := &hubBackend{
		addr:      "127.0.0.1:3778",
		baseURL:   "http://127.0.0.1:3778",
		authToken: "test-token-123",
		embedded:  true,
	}
	hdl := newDesktopAssetHandler(backend, desktopActions{
		openMain:  func(view string) { openedView = view },
		hidePanel: func() { hidden = true },
	})

	// 1. Fresh embedded index.html must include Tone UI tokens.css and injected auth meta tag
	req := httptest.NewRequest(http.MethodGet, "/?desktop=1", nil)
	rec := httptest.NewRecorder()
	hdl.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `/tokens.css`) {
		t.Fatalf("index.html missing /tokens.css link")
	}
	if !strings.Contains(body, `name="agymate-token" content="test-token-123"`) {
		t.Fatalf("index.html missing injected agymate-token meta tag")
	}

	// 2. /tokens.css and /fonts/tone-fonts.css serve cleanly with Tone UI Radix Sand Light/Dark tokens
	reqTok := httptest.NewRequest(http.MethodGet, "/tokens.css", nil)
	recTok := httptest.NewRecorder()
	hdl.ServeHTTP(recTok, reqTok)
	tokBody := recTok.Body.String()
	if recTok.Code != http.StatusOK || !strings.Contains(tokBody, "--tone-bg: #f7f7f5") || !strings.Contains(tokBody, "--tone-bg: #111110") {
		t.Fatalf("GET /tokens.css failed or missing Tone UI Radix Sand light/dark --tone-bg: code=%d", recTok.Code)
	}
	reqFonts := httptest.NewRequest(http.MethodGet, "/fonts/tone-fonts.css", nil)
	recFonts := httptest.NewRecorder()
	hdl.ServeHTTP(recFonts, reqFonts)
	if recFonts.Code != http.StatusOK || !strings.Contains(recFonts.Body.String(), "Tone Display") {
		t.Fatalf("GET /fonts/tone-fonts.css failed: code=%d", recFonts.Code)
	}
	reqWoff := httptest.NewRequest(http.MethodGet, "/fonts/latin/inter-variable.woff2", nil)
	recWoff := httptest.NewRecorder()
	hdl.ServeHTTP(recWoff, reqWoff)
	if recWoff.Code != http.StatusOK || recWoff.Body.Len() < 10000 {
		t.Fatalf("GET /fonts/latin/inter-variable.woff2 failed: code=%d len=%d", recWoff.Code, recWoff.Body.Len())
	}

	// 3. Desktop bridge routes invoke native callbacks
	reqOpen := httptest.NewRequest(http.MethodPost, "/_desktop/open-main", bytes.NewBufferString(`{"view":"telemetry"}`))
	recOpen := httptest.NewRecorder()
	hdl.ServeHTTP(recOpen, reqOpen)
	if recOpen.Code != http.StatusOK || openedView != "telemetry" {
		t.Fatalf("open-main failed: code=%d view=%q", recOpen.Code, openedView)
	}

	reqHide := httptest.NewRequest(http.MethodPost, "/_desktop/hide-panel", nil)
	recHide := httptest.NewRecorder()
	hdl.ServeHTTP(recHide, reqHide)
	if recHide.Code != http.StatusOK || !hidden {
		t.Fatalf("hide-panel failed: code=%d hidden=%v", recHide.Code, hidden)
	}
}

func TestFormatTraySummary(t *testing.T) {
	ov := hub.OverviewPayload{
		Pricing: config.PricingConfig{Currency: "USD", USDToCNY: 7.2},
		TodaySummary: telemetry.TelemetrySummary{
			TotalUSD: 12.345,
		},
		Instances: []hub.InstanceView{
			{LiveState: "running"},
			{LiveState: "idle"},
			{LiveState: "offline"},
		},
		Accounts: []hub.AccountView{
			{
				Buckets: []rpc.QuotaBucket{
					{RemainingPct: 82.4},
					{RemainingPct: 37.6},
					{RemainingPct: 5.0, Disabled: true},
				},
			},
		},
	}
	line, tip := formatTraySummary(ov)
	want := "今日 $12.35 · 2/3 在线 · 最低配额 38%"
	if line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
	if tip != "AgyMate · "+want {
		t.Fatalf("tip = %q", tip)
	}
}

func TestValidateDesktopViewAndExecJSInjectionDefense(t *testing.T) {
	validViews := []string{"overview", "telemetry", "sessions", "dock", "colab", "perks", "doctor", "storage", "settings"}
	for _, v := range validViews {
		got, ok := ValidateDesktopView("  " + strings.ToUpper(v) + " ")
		if !ok || got != v {
			t.Fatalf("ValidateDesktopView(%q) = (%q, %v), want (%q, true)", v, got, ok, v)
		}
		js, hasJS := buildShowMainJS(v)
		if !hasJS || !strings.Contains(js, `"`+v+`"`) {
			t.Fatalf("buildShowMainJS(%q) = (%q, %v)", v, js, hasJS)
		}
	}

	if got, ok := ValidateDesktopView("   "); !ok || got != "" {
		t.Fatalf("empty view should be valid without switching tab, got (%q, %v)", got, ok)
	}
	if js, ok := buildShowMainJS(""); ok || js != "" {
		t.Fatalf("empty view should not emit JS, got (%q, %v)", js, ok)
	}

	malicious := []string{
		`overview');alert(1);//`,
		`overview"]')?.click();alert(1);//`,
		"telemetry\nwindow.location='http://evil'",
		`<script>alert(1)</script>`,
		`../settings`,
		`unknown-view`,
	}

	var invoked bool
	backend := &hubBackend{
		addr:      "127.0.0.1:3778",
		baseURL:   "http://127.0.0.1:3778",
		authToken: "tok",
		embedded:  true,
	}
	hdl := newDesktopAssetHandler(backend, desktopActions{
		openMain: func(string) { invoked = true },
	})

	for _, bad := range malicious {
		if got, ok := ValidateDesktopView(bad); ok || got != "" {
			t.Fatalf("ValidateDesktopView(%q) unexpectedly accepted: %q", bad, got)
		}
		if js, ok := buildShowMainJS(bad); ok || js != "" {
			t.Fatalf("buildShowMainJS(%q) unexpectedly emitted JS: %q", bad, js)
		}
		body := `{"view":` + `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(bad) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/_desktop/open-main", strings.NewReader(body))
		rec := httptest.NewRecorder()
		hdl.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /_desktop/open-main with %q returned %d, want 400", bad, rec.Code)
		}
		if invoked {
			t.Fatalf("openMain callback must not be invoked for invalid view %q", bad)
		}
	}
}

func TestDesktopBridgeOpenURLValidation(t *testing.T) {
	var opened []string
	backend := &hubBackend{
		addr:      "127.0.0.1:3778",
		baseURL:   "http://127.0.0.1:3778",
		authToken: "tok",
		embedded:  true,
	}
	hdl := newDesktopAssetHandler(backend, desktopActions{
		openURL: func(u string) { opened = append(opened, u) },
	})

	reqOK := httptest.NewRequest(http.MethodPost, "/_desktop/open-url", strings.NewReader(`{"url":"https://github.com/realchendahuang/AgyMate"}`))
	recOK := httptest.NewRecorder()
	hdl.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK || len(opened) != 1 || opened[0] != "https://github.com/realchendahuang/AgyMate" {
		t.Fatalf("valid open-url failed: code=%d opened=%v", recOK.Code, opened)
	}

	for _, bad := range []string{
		`{"url":"javascript:alert(1)"}`,
		`{"url":"file:///etc/passwd"}`,
		`{"url":"http://"}`,
		`{"url":"https://example.com/\nfoo"}`,
		`{"url":""}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/_desktop/open-url", strings.NewReader(bad))
		rec := httptest.NewRecorder()
		hdl.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /_desktop/open-url with %s returned %d, want 400", bad, rec.Code)
		}
	}
	if len(opened) != 1 {
		t.Fatalf("invalid URLs must not trigger openURL callback, got %v", opened)
	}
}

func TestAttachedProxyRefreshesTokenOn401AndRetries(t *testing.T) {
	var activeHubToken atomic.Value
	activeHubToken.Store("tok-v1")

	var upstreamHits atomic.Int32
	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		wantTok := activeHubToken.Load().(string)
		if r.Header.Get("X-AgyMate-Token") != wantTok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"echo":` + string(raw) + `}`))
	}))
	defer mockHub.Close()

	addr := strings.TrimPrefix(mockHub.URL, "http://")
	backend, err := newAttachedHubBackend(addr, mockHub.URL, func() string {
		return activeHubToken.Load().(string)
	})
	if err != nil {
		t.Fatalf("newAttachedHubBackend: %v", err)
	}
	hdl := newDesktopAssetHandler(backend, desktopActions{})

	// Simulate Hub restart rotating hub.token from tok-v1 -> tok-v2 while desktop WKWebView
	// still sends the stale tok-v1 header captured when index.html originally loaded.
	activeHubToken.Store("tok-v2")

	req1 := httptest.NewRequest(http.MethodPost, "/api/cdp/sync", strings.NewReader(`{"force":true}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-AgyMate-Token", "tok-v1")
	rec1 := httptest.NewRecorder()
	hdl.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected transparent 401 retry -> 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if !strings.Contains(rec1.Body.String(), `"force":true`) {
		t.Fatalf("retried request body was lost or corrupted: %s", rec1.Body.String())
	}
	if got := upstreamHits.Load(); got != 2 {
		t.Fatalf("expected 2 upstream hits (401 + retry), got %d", got)
	}

	// Second request (still carrying stale WKWebView header tok-v1) must now succeed on first try.
	upstreamHits.Store(0)
	req2 := httptest.NewRequest(http.MethodPost, "/api/cdp/sync", strings.NewReader(`{"second":true}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-AgyMate-Token", "tok-v1")
	rec2 := httptest.NewRecorder()
	hdl.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || upstreamHits.Load() != 1 {
		t.Fatalf("expected cached rotated token to succeed in 1 hit, got code=%d hits=%d", rec2.Code, upstreamHits.Load())
	}

	// Reloaded index.html must inject the fresh tok-v2 meta tag.
	reqIdx := httptest.NewRequest(http.MethodGet, "/", nil)
	recIdx := httptest.NewRecorder()
	hdl.ServeHTTP(recIdx, reqIdx)
	if !strings.Contains(recIdx.Body.String(), `name="agymate-token" content="tok-v2"`) {
		t.Fatalf("expected refreshed index.html to contain tok-v2")
	}
}

func TestDoAuthenticatedRequestRetriesOn401(t *testing.T) {
	var diskToken atomic.Value
	diskToken.Store("old-token")

	var hits atomic.Int32
	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("X-AgyMate-Token") != "rotated-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer mockHub.Close()

	addr := strings.TrimPrefix(mockHub.URL, "http://")
	backend, err := newAttachedHubBackend(addr, mockHub.URL, func() string {
		return diskToken.Load().(string)
	})
	if err != nil {
		t.Fatal(err)
	}
	diskToken.Store("rotated-token")

	resp, err := backend.doAuthenticatedRequest(context.Background(), http.MethodPost, "/api/cdp/sync", []byte(`{}`))
	if err != nil {
		t.Fatalf("doAuthenticatedRequest error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || hits.Load() != 2 {
		t.Fatalf("got status=%d hits=%d, want 200 in 2 hits", resp.StatusCode, hits.Load())
	}
}

func TestAttachedProxyErrorHandlerReturnsJSON503(t *testing.T) {
	// Point at a closed local port to trigger ReverseProxy.ErrorHandler.
	ts := httptest.NewServer(http.NewServeMux())
	deadURL := ts.URL
	ts.Close()

	addr := strings.TrimPrefix(deadURL, "http://")
	backend, err := newAttachedHubBackend(addr, deadURL, func() string { return "tok" })
	if err != nil {
		t.Fatal(err)
	}
	hdl := newDesktopAssetHandler(backend, desktopActions{})

	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	rec := httptest.NewRecorder()
	hdl.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when hub unreachable, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("expected JSON error payload, got ct=%q body=%q", rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestValidateDesktopViewAllowsDock(t *testing.T) {
	v, ok := ValidateDesktopView("dock")
	if !ok || v != "dock" {
		t.Fatalf("expected dock view valid, got v=%q ok=%v", v, ok)
	}
	if _, ok := ValidateDesktopView("dock';alert(1)//"); ok {
		t.Fatalf("expected injection payload rejected")
	}
}

func TestToneWindowBackgroundMatchesRadixSand(t *testing.T) {
	lr, lg, lb := toneWindowBackgroundRGB(false)
	if lr != 0xf7 || lg != 0xf7 || lb != 0xf5 {
		t.Fatalf("light window bg = #%02x%02x%02x, want #f7f7f5 (--tone-bg light)", lr, lg, lb)
	}
	dr, dg, db := toneWindowBackgroundRGB(true)
	if dr != 0x11 || dg != 0x11 || db != 0x10 {
		t.Fatalf("dark window bg = #%02x%02x%02x, want #111110 (--tone-bg dark)", dr, dg, db)
	}
	if tonePanelCornerRadius != 16 {
		t.Fatalf("panel corner radius = %v, want 16 (--tone-radius-lg)", tonePanelCornerRadius)
	}
}
