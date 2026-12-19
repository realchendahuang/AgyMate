package hub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
)

func TestRecommendBestInstance(t *testing.T) {
	resetUnix := time.Now().Add(2 * time.Hour).Unix()
	ov := OverviewPayload{
		Instances: []InstanceView{
			{
				Instance: instances.Instance{ID: "offline-slot", Running: false, Account: "off@example.com"},
				Snapshot: &rpc.InstanceSnapshot{Buckets: []rpc.QuotaBucket{{BucketID: "g5", GroupName: "Gemini", Window: "5h", RemainingPct: 100}}},
			},
			{
				Instance: instances.Instance{ID: "mismatch-slot", Running: true, Account: "a@example.com", AccountMismatch: "leak@example.com"},
				Snapshot: &rpc.InstanceSnapshot{Buckets: []rpc.QuotaBucket{{BucketID: "g5", GroupName: "Gemini", Window: "5h", RemainingPct: 99}}},
			},
			{
				Instance: instances.Instance{ID: "err-slot", Running: true, Account: "err@example.com"},
				Snapshot: &rpc.InstanceSnapshot{Error: "timeout", Buckets: []rpc.QuotaBucket{{BucketID: "g5", GroupName: "Gemini", Window: "5h", RemainingPct: 98}}},
			},
			{
				Instance: instances.Instance{ID: "main", Running: true, Account: "main@example.com"},
				Snapshot: &rpc.InstanceSnapshot{
					PlanName: "Ultra",
					Buckets: []rpc.QuotaBucket{
						{BucketID: "g5", GroupName: "Gemini Models", DisplayName: "Gemini 5h", Window: "5h", RemainingPct: 40, ResetUnix: resetUnix},
						{BucketID: "c5", GroupName: "Claude Models", DisplayName: "Claude 5h", Window: "5h", RemainingPct: 85, ResetUnix: resetUnix},
					},
				},
			},
			{
				Instance: instances.Instance{ID: "p1", Running: true, Account: "p1@example.com"},
				Snapshot: &rpc.InstanceSnapshot{
					PlanName: "Pro",
					Buckets: []rpc.QuotaBucket{
						{BucketID: "g5", GroupName: "Gemini Models", DisplayName: "Gemini 5h", Window: "5h", RemainingPct: 72, ResetUnix: resetUnix},
						{BucketID: "c5", GroupName: "Claude Models", DisplayName: "Claude 5h", Window: "5h", RemainingPct: 20, ResetUnix: resetUnix},
					},
				},
			},
		},
	}

	gRec := RecommendBestInstance(ov, "gemini")
	if !gRec.OK || gRec.InstanceID != "p1" || gRec.RemainingPct != 72 {
		t.Fatalf("gemini recommend expected p1 (72%%), got %+v", gRec)
	}
	cRec := RecommendBestInstance(ov, "claude")
	if !cRec.OK || cRec.InstanceID != "main" || cRec.RemainingPct != 85 {
		t.Fatalf("claude recommend expected main (85%%), got %+v", cRec)
	}
	autoRec := RecommendBestInstance(ov, "auto")
	if !autoRec.OK || autoRec.InstanceID != "main" || autoRec.RemainingPct != 40 {
		t.Fatalf("auto recommend expected main (tightest 40%% > 20%%), got %+v", autoRec)
	}
	badRec := RecommendBestInstance(ov, "unknown")
	if badRec.OK {
		t.Fatalf("expected invalid pool to fail, got %+v", badRec)
	}
}

func TestHandleQuotaRecommendValidation(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()
	srv := NewServer(cfg, fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/quota/recommend?pool=bogus")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid pool, got %d", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/quota/recommend?pool=gemini")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid pool, got %d", resp.StatusCode)
	}
}
