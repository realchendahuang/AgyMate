package colab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGGUFGroupingAndQuantFit(t *testing.T) {
	const gib = int64(1024 * 1024 * 1024)
	files := []HFFileEntry{
		{Path: "Qwen3-32B-Q8_0-00001-of-00002.gguf", Size: 18 * gib},
		{Path: "Qwen3-32B-Q8_0-00002-of-00002.gguf", Size: 17 * gib},
		{Path: "Qwen3-32B-UD-Q6_K_XL.gguf", Size: 27 * gib},
		{Path: "Qwen3-32B-Q4_K_M.gguf", Size: 19 * gib},
		{Path: "mmproj-BF16.gguf", Size: 1 * gib},
		{Path: "README.md", Size: 4096},
	}

	variants, mmproj := GroupGGUFFiles(files)
	if len(mmproj) != 1 || mmproj[0].Path != "mmproj-BF16.gguf" {
		t.Fatalf("unexpected mmproj: %+v", mmproj)
	}
	if len(variants) != 3 {
		t.Fatalf("expected 3 variants, got %d: %+v", len(variants), variants)
	}
	if variants[0].Quant != "Q8_0" || len(variants[0].Files) != 2 || variants[0].SizeByte != 35*gib {
		t.Fatalf("unexpected top sharded variant: %+v", variants[0])
	}
	if variants[1].Quant != "UD-Q6_K_XL" {
		t.Fatalf("expected UD-Q6_K_XL second, got %+v", variants[1])
	}

	// On 40GB A100: Q8_0 (35 GiB) + overhead exceeds 90% of 40GB (36 GiB), so UD-Q6_K_XL (27 GiB) should be chosen.
	fit40 := FitAuto(variants, QuantFitInput{VRAMMiB: 40 * 1024, MMProjBytes: gib})
	if fit40 == nil || fit40.Quant != "UD-Q6_K_XL" {
		t.Fatalf("expected UD-Q6_K_XL on 40GB, got %+v", fit40)
	}

	// On 80GB A100: Q8_0 (35 GiB) fits cleanly at full 32K context.
	fit80 := FitAuto(variants, QuantFitInput{VRAMMiB: 80 * 1024, MMProjBytes: gib})
	if fit80 == nil || fit80.Quant != "Q8_0" || fit80.Ctx != 32768 {
		t.Fatalf("expected Q8_0@32768 on 80GB, got %+v", fit80)
	}

	// FitFixed on 16GB T4 should reject Q8_0 cleanly.
	fixed, alts := FitFixed(variants, "Q8_0", QuantFitInput{VRAMMiB: 15 * 1024})
	if fixed != nil {
		t.Fatalf("expected Q8_0 not to fit on 15GB, got %+v", fixed)
	}
	if len(alts) != 0 {
		t.Fatalf("expected no fitting 32B variants on 15GB, got %v", alts)
	}
}

func TestInspectHFRepoAndSemver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/models/unsloth/demo-GGUF/tree/main") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"type":"file","path":"demo-Q8_0.gguf","lfs":{"size":10737418240}},
			{"type":"file","path":"demo-Q4_K_M.gguf","lfs":{"size":5368709120}}
		]`))
	}))
	defer srv.Close()

	insp, err := InspectHFRepo(context.Background(), "https://huggingface.co/unsloth/demo-GGUF", "", srv.URL, srv.Client())
	if err != nil {
		t.Fatalf("InspectHFRepo failed: %v", err)
	}
	if insp.Repo != "unsloth/demo-GGUF" || len(insp.Variants) != 2 || len(insp.Previews) != 4 {
		t.Fatalf("unexpected inspection: %+v", insp)
	}
	if !insp.Previews[0].Fits || insp.Previews[0].Choice.Quant != "Q8_0" {
		t.Fatalf("expected Q8_0 to fit 15GB T4, got %+v", insp.Previews[0])
	}

	if v, ok := ParseSemverAtLeast("colab 0.8.0", 0, 8, 1); ok || v != "0.8.0" {
		t.Fatalf("expected 0.8.0 rejected, got %q ok=%v", v, ok)
	}
	if v, ok := ParseSemverAtLeast("google-colab-cli 0.8.2", 0, 8, 1); !ok || v != "0.8.2" {
		t.Fatalf("expected 0.8.2 accepted, got %q ok=%v", v, ok)
	}
}

func TestTunnelValidationAndProxyCommand(t *testing.T) {
	if err := (TunnelSpec{Session: "llm-1", RemotePort: 8080}).Validate(); err == nil {
		t.Fatal("expected remote port 8080 to be rejected")
	}
	if err := (TunnelSpec{Session: "bad name!", RemotePort: 8000}).Validate(); err == nil {
		t.Fatal("expected invalid session name to be rejected")
	}
	if err := (TunnelSpec{Session: "llm-1", LocalPort: 11435, RemotePort: 8000}).Validate(); err != nil {
		t.Fatalf("expected valid spec, got %v", err)
	}

	cmd, err := BuildProxyCommand("/opt/py/bin/python3", "/tmp/100%acct/state.json", "llm-1")
	if err != nil {
		t.Fatalf("BuildProxyCommand failed: %v", err)
	}
	if !strings.Contains(cmd, "%%") {
		t.Fatalf("expected percent escaped for OpenSSH ProxyCommand: %s", cmd)
	}
	if !strings.Contains(cmd, "ssh --proxy-mode -s 'llm-1'") {
		t.Fatalf("expected proxy-mode args in ProxyCommand: %s", cmd)
	}
	if strings.Contains(cmd, "\n") {
		t.Fatalf("ProxyCommand must be single-line: %s", cmd)
	}
}

func TestStartSessionVRAMLotteryAndCostGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell mock script test runs on Unix")
	}
	dir := t.TempDir()
	counterFile := filepath.Join(dir, "attempt.txt")
	mockColab := filepath.Join(dir, "mock-colab")
	script := `#!/bin/sh
# Skip optional --config <file>
if [ "$1" = "--config" ]; then
  shift 2
fi
cmd="$1"
shift
case "$cmd" in
  version|--version)
    echo "colab 0.8.2"
    ;;
  new)
    n=0
    if [ -f "` + counterFile + `" ]; then n=$(cat "` + counterFile + `"); fi
    n=$((n+1))
    echo "$n" > "` + counterFile + `"
    echo "created"
    ;;
  exec)
    n=$(cat "` + counterFile + `" 2>/dev/null || echo 1)
    code=$(cat)
    case "$code" in
      *nvidia-smi*)
        if [ "$n" -eq 1 ]; then
          echo 'AGYMATE_GPU:{"gpuName":"NVIDIA A100-SXM4-40GB","vramMib":40960,"usedMib":0,"utilPct":0}'
        else
          echo 'AGYMATE_GPU:{"gpuName":"NVIDIA A100-SXM4-80GB","vramMib":81920,"usedMib":0,"utilPct":0}'
        fi
        ;;
      *AGYMATE_WD:*)
        echo 'AGYMATE_WD:{"pid":1234,"deadlineEpoch":1900000000}'
        ;;
      *)
        echo "ok"
        ;;
    esac
    ;;
  stop)
    echo "stopped"
    ;;
esac
`
	if err := os.WriteFile(mockColab, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock colab: %v", err)
	}

	col := NewCollector()
	col.mu.Lock()
	col.last = Snapshot{OK: true, CurrentBalance: 500.0}
	col.mu.Unlock()

	var events []WorkbenchEvent
	wb := NewWorkbench(col, filepath.Join(dir, "wb"), func(ev WorkbenchEvent) {
		events = append(events, ev)
	})
	wb.driver.colabPathOverride = mockColab

	// HighMem on H100 must be rejected immediately.
	if _, err := wb.StartSession(context.Background(), StartSessionOptions{GPU: "H100", HighMem: true}); err == nil {
		t.Fatal("expected H100 + HighMem to fail validation")
	}

	// A100 VRAM lottery requiring >= 60 GiB: attempt 1 gets 40 GiB -> released -> attempt 2 gets 80 GiB -> ready!
	sess, err := wb.StartSession(context.Background(), StartSessionOptions{
		Name:            "a100-big",
		GPU:             "A100",
		MinVRAMGiB:      60,
		MaxAttempts:     3,
		MaxHours:        2,
		IdleTimeoutMin:  20,
		SpendingCapCCU:  50,
		BalanceFloorCCU: 100,
	})
	if err != nil {
		t.Fatalf("StartSession VRAM lottery failed: %v", err)
	}
	if sess.Status != "ready" || sess.Attempts != 2 || sess.VRAMMiB != 81920 {
		t.Fatalf("unexpected session after VRAM lottery: %+v", sess)
	}
	if sess.DeadlineEpoch != 1900000000 {
		t.Fatalf("expected watchdog deadline 1900000000, got %d", sess.DeadlineEpoch)
	}

	// Simulate CCU balance dropping by 60 CCU (breaching SpendingCapCCU = 50).
	triggered := wb.EvaluateCostGuards(context.Background(), Snapshot{OK: true, CurrentBalance: 440.0})
	if len(triggered) != 1 || triggered[0].Kind != EventCostGuardStopped || triggered[0].Session != "a100-big" {
		t.Fatalf("expected cost guard stop event, got %+v", triggered)
	}
	snap := wb.Snapshot(context.Background(), false)
	if len(snap.Sessions) != 1 || snap.Sessions[0].Status != "stopped" {
		t.Fatalf("expected session stopped after cost guard, got %+v", snap.Sessions)
	}
}
