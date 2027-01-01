package gui

import (
	"math"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func TestFormatMenuBarQuotaLabel(t *testing.T) {
	cases := []struct {
		name string
		ov   hub.OverviewPayload
		want string
	}{
		{
			name: "empty overview",
			ov:   hub.OverviewPayload{},
			want: "",
		},
		{
			name: "only disabled and invalid buckets",
			ov: hub.OverviewPayload{
				Accounts: []hub.AccountView{{
					Buckets: []rpc.QuotaBucket{
						{GroupName: "Gemini", Window: "5h", RemainingPct: 12, Disabled: true},
						{GroupName: "Claude", Window: "5h", RemainingPct: math.NaN()},
						{GroupName: "Claude", Window: "weekly", RemainingPct: -1},
					},
				}},
			},
			want: "",
		},
		{
			name: "picks lowest active bucket across accounts",
			ov: hub.OverviewPayload{
				Accounts: []hub.AccountView{
					{
						Buckets: []rpc.QuotaBucket{
							{GroupName: "Gemini", Window: "5h", RemainingPct: 62.4},
							{GroupName: "Claude", Window: "5h", RemainingPct: 40.2},
						},
					},
					{
						Buckets: []rpc.QuotaBucket{
							{GroupName: "Gemini", Window: "weekly", RemainingPct: 18.1},
							{GroupName: "Claude", Window: "5h", RemainingPct: 5, Disabled: true},
						},
					},
				},
			},
			want: "Gw 18%",
		},
		{
			name: "tie breaks shorter window then gemini",
			ov: hub.OverviewPayload{
				Accounts: []hub.AccountView{{
					Buckets: []rpc.QuotaBucket{
						{GroupName: "Claude", Window: "weekly", RemainingPct: 50},
						{GroupName: "Claude", Window: "5h", RemainingPct: 50},
						{GroupName: "Gemini", Window: "5h", RemainingPct: 50},
					},
				}},
			},
			want: "G5h 50%",
		},
		{
			name: "clamps over 100 and falls back cleanly",
			ov: hub.OverviewPayload{
				Accounts: []hub.AccountView{{
					Buckets: []rpc.QuotaBucket{
						{RemainingPct: 103.8},
					},
				}},
			},
			want: "Q 100%",
		},
		{
			name: "empty title fallback uses first alpha",
			ov: hub.OverviewPayload{
				Accounts: []hub.AccountView{{
					Buckets: []rpc.QuotaBucket{
						{DisplayName: "OpenAI daily", RemainingPct: 33.7},
					},
				}},
			},
			want: "Od 34%",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatMenuBarQuotaLabel(tc.ov); got != tc.want {
				t.Fatalf("FormatMenuBarQuotaLabel() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFormatMenuBarLabelModes(t *testing.T) {
	ov := hub.OverviewPayload{
		Pricing: config.PricingConfig{Currency: "USD", USDToCNY: 7.2},
		TodaySummary: telemetry.TelemetrySummary{
			TotalUSD: 14.25,
		},
		Accounts: []hub.AccountView{{
			DisplayName: "alice@example.com",
			Instances:   []hub.InstanceView{{Instance: instances.Instance{ID: "main", Running: true}}},
			Buckets: []rpc.QuotaBucket{{
				GroupName:           "Gemini",
				Window:              "5h",
				RemainingPct:        18.2,
				HoursUntilEmpty:     0.7, // 42m
				ExhaustsBeforeReset: true,
			}},
		}},
	}

	if got := FormatMenuBarLabel(ov, MenuBarModeQuotaETA); got != "G5h 18% · 42m" {
		t.Fatalf("quota_eta = %q, want %q", got, "G5h 18% · 42m")
	}
	if got := FormatMenuBarLabel(ov, MenuBarModeQuota); got != "G5h 18%" {
		t.Fatalf("quota = %q, want %q", got, "G5h 18%")
	}
	if got := FormatMenuBarLabel(ov, MenuBarModeCost); got != "$14.25" {
		t.Fatalf("cost = %q, want %q", got, "$14.25")
	}
	if got := FormatMenuBarLabel(ov, MenuBarModeOff); got != "" {
		t.Fatalf("off = %q, want empty", got)
	}
}

func TestBuildTrayAccountRecommendAndDoctorActions(t *testing.T) {
	ov := hub.OverviewPayload{
		Accounts: []hub.AccountView{
			{
				DisplayName: "alice@example.com",
				Instances:   []hub.InstanceView{{Instance: instances.Instance{ID: "main", Running: true}}},
				Buckets: []rpc.QuotaBucket{{
					GroupName: "Gemini", Window: "5h", RemainingPct: 62,
				}},
			},
			{
				DisplayName: "bob@example.com",
				CachedQuota: true,
				Instances:   []hub.InstanceView{{Instance: instances.Instance{ID: "work", Running: false}}},
				Buckets: []rpc.QuotaBucket{{
					GroupName: "Gemini", Window: "5h", RemainingPct: 100,
				}},
			},
		},
	}

	acts := BuildTrayAccountActions(ov)
	if len(acts) != 2 {
		t.Fatalf("len(acts) = %d, want 2", len(acts))
	}
	if acts[0].Action != "focus" || acts[0].InstanceID != "main" || !strings.Contains(acts[0].Label, "G5h 62%") {
		t.Fatalf("acts[0] unexpected: %+v", acts[0])
	}
	if acts[1].Action != "launch" || acts[1].InstanceID != "work" || !strings.Contains(acts[1].Label, "G5h 100%") {
		t.Fatalf("acts[1] unexpected: %+v", acts[1])
	}

	recAct, ok := BuildTrayRecommendAction(hub.QuotaRecommendation{
		OK: true, InstanceID: "work", RemainingPct: 92.4, ResetIn: "2h",
	})
	if !ok || recAct.InstanceID != "work" || recAct.Action != "focus" || !strings.Contains(recAct.Label, "92%") {
		t.Fatalf("BuildTrayRecommendAction unexpected: %+v ok=%v", recAct, ok)
	}

	standbyAct, ok := BuildTrayRecommendAction(hub.QuotaRecommendation{
		OK: false,
		StandbyCandidates: []hub.QuotaCandidate{{
			InstanceID:   "p4",
			RemainingPct: 100,
		}},
	})
	if !ok || standbyAct.InstanceID != "p4" || standbyAct.Action != "launch" || !strings.Contains(standbyAct.Label, "待命满血") {
		t.Fatalf("BuildTrayRecommendAction(standby) unexpected: %+v ok=%v", standbyAct, ok)
	}

	if lbl, ok := FormatTrayDoctorLabel(map[string]int{"ok": 8, "warn": 0, "error": 0}); ok || lbl != "" {
		t.Fatalf("healthy doctor should not show action: %q %v", lbl, ok)
	}
	if lbl, ok := FormatTrayDoctorLabel(map[string]int{"ok": 6, "warn": 2, "error": 1}); !ok || !strings.Contains(lbl, "(3)") {
		t.Fatalf("unhealthy doctor label unexpected: %q %v", lbl, ok)
	}
	if js := buildOpenCreateProfileJS(); !strings.Contains(js, "__agymateOpenCreateModal") || !strings.Contains(js, "#profiles?action=create") {
		t.Fatalf("buildOpenCreateProfileJS missing contract hooks: %s", js)
	}
}

func TestExtractTrayDockStateAndSubmenuTitle(t *testing.T) {
	// 1. Nil dock snapshot falls back safely to auto / 15
	empty := ExtractTrayDockState(hub.OverviewPayload{})
	if empty.OffloadMode != config.DockOffloadAuto || empty.AppRunning || empty.SlotsRunning != 0 || empty.MaxRunning != config.DefaultDockMaxRunning {
		t.Fatalf("ExtractTrayDockState(empty) = %+v", empty)
	}

	// 2. Populated dock snapshot extracts all four fields
	ov := hub.OverviewPayload{
		Dock: &dock.Snapshot{
			Enabled:      true,
			OffloadMode:  dock.OffloadModeAuto,
			SlotsRunning: 3,
			MaxRunning:   15,
			Platform: dock.PlatformInfo{
				AppRunning: true,
			},
		},
	}
	st := ExtractTrayDockState(ov)
	if st.OffloadMode != config.DockOffloadAuto || !st.AppRunning || st.SlotsRunning != 3 || st.MaxRunning != 15 {
		t.Fatalf("ExtractTrayDockState(populated) = %+v", st)
	}

	// 3. Submenu title formatting across all modes and edge cases
	cases := []struct {
		name         string
		mode         string
		appRunning   bool
		slotsRunning int
		maxRunning   int
		want         string
	}{
		{
			name:         "off mode",
			mode:         config.DockOffloadOff,
			appRunning:   true,
			slotsRunning: 2,
			maxRunning:   15,
			want:         "Gemini.app 下放：已关闭（原生优先）",
		},
		{
			name:         "auto mode app running",
			mode:         config.DockOffloadAuto,
			appRunning:   true,
			slotsRunning: 3,
			maxRunning:   15,
			want:         "Gemini.app 下放：自动（3/15）",
		},
		{
			name:         "auto mode app stopped",
			mode:         config.DockOffloadAuto,
			appRunning:   false,
			slotsRunning: 0,
			maxRunning:   15,
			want:         "Gemini.app 下放：自动（App 未运行 · 原生）",
		},
		{
			name:         "on mode forced",
			mode:         config.DockOffloadOn,
			appRunning:   false,
			slotsRunning: 3,
			maxRunning:   15,
			want:         "Gemini.app 下放：强制开启（3/15）",
		},
		{
			name:         "negative slots and zero max clamp safely",
			mode:         config.DockOffloadOn,
			appRunning:   true,
			slotsRunning: -2,
			maxRunning:   0,
			want:         "Gemini.app 下放：强制开启（0/15）",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatTrayDockSubmenuTitle(tc.mode, tc.appRunning, tc.slotsRunning, tc.maxRunning)
			if got != tc.want {
				t.Fatalf("FormatTrayDockSubmenuTitle(%q, %v, %d, %d) = %q, want %q", tc.mode, tc.appRunning, tc.slotsRunning, tc.maxRunning, got, tc.want)
			}
		})
	}
}
