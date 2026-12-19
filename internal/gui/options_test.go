package gui

import (
	"math"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/rpc"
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
