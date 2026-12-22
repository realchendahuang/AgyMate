package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func TestRecommendBestInstanceRunwayAndStandby(t *testing.T) {
	ov := OverviewPayload{
		Instances: []InstanceView{
			{
				Instance: instances.Instance{ID: "fast-burn", Account: "a@example.com", Running: true},
				Snapshot: &rpc.InstanceSnapshot{
					Email: "a@example.com",
					Buckets: []rpc.QuotaBucket{
						{
							BucketID:            "5h_gemini",
							GroupName:           "Gemini",
							Window:              "5h",
							RemainingPct:        64,
							MinutesUntilEmpty:   35,
							ExhaustsBeforeReset: true,
						},
					},
				},
			},
			{
				Instance: instances.Instance{ID: "steady", Account: "b@example.com", Running: true},
				Snapshot: &rpc.InstanceSnapshot{
					Email: "b@example.com",
					Buckets: []rpc.QuotaBucket{
						{
							BucketID:            "5h_gemini",
							GroupName:           "Gemini",
							Window:              "5h",
							RemainingPct:        60,
							MinutesUntilEmpty:   240,
							ExhaustsBeforeReset: false,
						},
					},
				},
			},
		},
		Accounts: []AccountView{
			{
				Key:         "acct:standby@example.com",
				Email:       "standby@example.com",
				PlanName:    "Ultra",
				OnlineCount: 0,
				CachedQuota: true,
				Buckets: []rpc.QuotaBucket{
					{
						BucketID:     "5h_gemini",
						GroupName:    "Gemini",
						Window:       "5h",
						RemainingPct: 100,
					},
				},
				Instances: []InstanceView{
					{
						Instance: instances.Instance{ID: "p-standby", Kind: instances.KindProfile, Account: "standby@example.com", Running: false},
					},
				},
			},
		},
	}

	var rec RecommendResponse = RecommendBestInstance(ov, "gemini")
	if !rec.OK || rec.InstanceID != "steady" {
		t.Fatalf("expected non-exhausting 'steady' to beat 'fast-burn' within 10%% headroom, got %+v", rec)
	}
	if len(rec.StandbyCandidates) != 1 || rec.StandbyCandidates[0].InstanceID != "p-standby" || !rec.StandbyCandidates[0].StandbyReady {
		t.Fatalf("expected 1 standby ready candidate p-standby, got %+v", rec.StandbyCandidates)
	}
}

func TestOverviewWorkspaceBindingsConfigDesktopAndTelemetryJoin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WorkspaceBindings = map[string]string{
		"/work/project-x": "p1",
	}
	srv := NewServer(cfg, nil)

	var ov OverviewResponse = srv.BuildOverview()
	if ov.WorkspaceBindings["/work/project-x"] != "p1" {
		t.Fatalf("expected OverviewPayload.WorkspaceBindings to include /work/project-x -> p1, got %+v", ov.WorkspaceBindings)
	}

	rep := telemetry.TelemetryReport{
		ByWorkspace: []telemetry.WorkspaceAggregate{
			{Workspace: "/work/project-x/subdir", Name: "subdir"},
		},
	}
	attachWorkspaceBindings(&rep, cfg)
	if rep.ByWorkspace[0].BoundInstance != "p1" {
		t.Fatalf("expected BoundInstance=p1, got %q", rep.ByWorkspace[0].BoundInstance)
	}

	// Test PUT /api/config desktop.menuBarMode normalization
	body := bytes.NewBufferString(`{"desktop":{"menuBarMode":"COST"}}`)
	req := httptest.NewRequest(http.MethodPut, "/api/config", body)
	req.Header.Set("X-AgyMate-Token", srv.AuthToken())
	rec := httptest.NewRecorder()
	srv.handlePutConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from handlePutConfig, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated config.Config
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Desktop.MenuBarMode != "cost" {
		t.Fatalf("expected normalized desktop.menuBarMode=cost, got %q", updated.Desktop.MenuBarMode)
	}
}
