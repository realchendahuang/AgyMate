package gui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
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

	// 2. /tokens.css serves cleanly
	reqTok := httptest.NewRequest(http.MethodGet, "/tokens.css", nil)
	recTok := httptest.NewRecorder()
	hdl.ServeHTTP(recTok, reqTok)
	if recTok.Code != http.StatusOK || !strings.Contains(recTok.Body.String(), "--tone-bg:") {
		t.Fatalf("GET /tokens.css failed: code=%d", recTok.Code)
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
