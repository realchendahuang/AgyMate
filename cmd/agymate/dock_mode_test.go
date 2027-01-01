package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func setIsolatedConfigHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	return home
}

func TestDockEngineAndManagerConfigPassthrough(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Dock.StateDir = t.TempDir()
	cfg.Dock.OffloadMode = config.DockOffloadOff
	cfg.Dock.SlotOverflowPolicy = config.DockOverflowQueue
	cfg.Dock.MaxRunning = 7

	eng := newDockEngineFromConfig(cfg)
	if eng.OffloadMode() != dock.OffloadModeOff {
		t.Fatalf("engine OffloadMode = %q, want %q", eng.OffloadMode(), dock.OffloadModeOff)
	}
	if eng.SlotOverflowPolicy("") != dock.OverflowPolicyQueue {
		t.Fatalf("engine SlotOverflowPolicy = %q, want %q", eng.SlotOverflowPolicy(""), dock.OverflowPolicyQueue)
	}
	if eng.EffectiveMaxRunning() != 7 {
		t.Fatalf("engine EffectiveMaxRunning = %d, want 7", eng.EffectiveMaxRunning())
	}

	mgr := newDockManagerFromConfig(cfg)
	if mgr.Engine().OffloadMode() != dock.OffloadModeOff {
		t.Fatalf("manager OffloadMode = %q, want %q", mgr.Engine().OffloadMode(), dock.OffloadModeOff)
	}
	if mgr.Engine().SlotOverflowPolicy("") != dock.OverflowPolicyQueue {
		t.Fatalf("manager SlotOverflowPolicy = %q, want %q", mgr.Engine().SlotOverflowPolicy(""), dock.OverflowPolicyQueue)
	}
	if mgr.Engine().EffectiveMaxRunning() != 7 {
		t.Fatalf("manager EffectiveMaxRunning = %d, want 7", mgr.Engine().EffectiveMaxRunning())
	}
}

func TestDockModeOnOffAutoConfigPersistenceAndHubSync(t *testing.T) {
	setIsolatedConfigHome(t)

	var modeCalls int32
	var configCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dock/mode":
			atomic.AddInt32(&modeCalls, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/config":
			atomic.AddInt32(&configCalls, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	cfg.Dock.StateDir = t.TempDir()
	if err := config.Save(cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	var quitCalled int32
	origQuit := quitGeminiAppFn
	quitGeminiAppFn = func(_ context.Context) error {
		atomic.AddInt32(&quitCalled, 1)
		return nil
	}
	t.Cleanup(func() { quitGeminiAppFn = origQuit })

	execCmd := func(args ...string) (string, string, error) {
		root := buildRootCmd()
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), errBuf.String(), err
	}

	// 1. Read-only `agymate dock mode --json`
	out, _, err := execCmd("dock", "mode", "--json")
	if err != nil {
		t.Fatalf("dock mode --json: %v", err)
	}
	var st dockModeStatus
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if st.OffloadMode != dock.OffloadModeAuto || st.SlotOverflowPolicy != dock.OverflowPolicyFallback || st.MaxRunning != 15 {
		t.Fatalf("unexpected initial mode status: %+v", st)
	}

	// 2. `agymate dock mode on --overflow queue --max-running 9 --json`
	out, _, err = execCmd("dock", "mode", "on", "--overflow", "queue", "--max-running", "9", "--json")
	if err != nil {
		t.Fatalf("dock mode on: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if st.OffloadMode != dock.OffloadModeOn || st.SlotOverflowPolicy != dock.OverflowPolicyQueue || st.MaxRunning != 9 || st.EffectiveTarget != "gemini_app" || !st.HubSynced {
		t.Fatalf("unexpected status after mode on: %+v", st)
	}
	if atomic.LoadInt32(&modeCalls) != 1 {
		t.Fatalf("expected 1 POST /api/dock/mode call, got %d", modeCalls)
	}
	saved, err := config.Load()
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if !saved.Dock.Enabled || saved.Dock.OffloadMode != config.DockOffloadOn || saved.Dock.SlotOverflowPolicy != config.DockOverflowQueue || saved.Dock.MaxRunning != 9 {
		t.Fatalf("unexpected saved config: %+v", saved.Dock)
	}

	// 3. `agymate dock off --quit-app --json`
	out, _, err = execCmd("dock", "off", "--quit-app", "--json")
	if err != nil {
		t.Fatalf("dock off --quit-app: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if st.OffloadMode != dock.OffloadModeOff || st.EffectiveTarget != "native" || !st.AppQuit {
		t.Fatalf("unexpected status after dock off: %+v", st)
	}
	if atomic.LoadInt32(&quitCalled) != 1 {
		t.Fatalf("expected quitGeminiAppFn to be called once, got %d", quitCalled)
	}
	saved, _ = config.Load()
	if saved.Dock.Enabled || saved.Dock.OffloadMode != config.DockOffloadOff {
		t.Fatalf("expected saved config off, got %+v", saved.Dock)
	}

	// 4. `agymate dock auto --json` and `agymate dock on --json`
	if _, _, err := execCmd("dock", "auto", "--json"); err != nil {
		t.Fatalf("dock auto: %v", err)
	}
	saved, _ = config.Load()
	if !saved.Dock.Enabled || saved.Dock.OffloadMode != config.DockOffloadAuto {
		t.Fatalf("expected auto after dock auto, got %+v", saved.Dock)
	}

	if _, _, err := execCmd("dock", "on", "--json"); err != nil {
		t.Fatalf("dock on: %v", err)
	}
	saved, _ = config.Load()
	if !saved.Dock.Enabled || saved.Dock.OffloadMode != config.DockOffloadOn {
		t.Fatalf("expected on after dock on, got %+v", saved.Dock)
	}

	// 5. Validation errors
	if _, _, err := execCmd("dock", "mode", "invalid"); err == nil {
		t.Fatalf("expected error for invalid mode")
	}
	if _, _, err := execCmd("dock", "mode", "--overflow", "bad"); err == nil {
		t.Fatalf("expected error for invalid overflow")
	}
	if _, _, err := execCmd("dock", "mode", "--max-running", "16"); err == nil {
		t.Fatalf("expected error for --max-running=16")
	}
}

func TestDockModeHubFallbackToPutConfigAndOfflineSilent(t *testing.T) {
	setIsolatedConfigHome(t)

	// Hub without /api/dock/mode (returns 404) should silently fall back to PUT /api/config.
	var putCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/config" {
			atomic.AddInt32(&putCount, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	cfg := config.DefaultConfig()
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	cfg.Dock.StateDir = t.TempDir()
	if err := config.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"dock", "off", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("dock off with fallback hub: %v", err)
	}
	if atomic.LoadInt32(&putCount) != 1 {
		t.Fatalf("expected fallback PUT /api/config count=1, got %d", putCount)
	}

	// Shut down Hub: command must still succeed with hubSynced=false.
	srv.Close()
	root2 := buildRootCmd()
	var out2 bytes.Buffer
	root2.SetOut(&out2)
	root2.SetErr(&out2)
	root2.SetArgs([]string{"dock", "auto", "--json"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("dock auto with offline hub must not fail: %v", err)
	}
	var st dockModeStatus
	if err := json.Unmarshal(out2.Bytes(), &st); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if st.HubSynced {
		t.Fatalf("expected hubSynced=false when Hub is down")
	}
}

func TestDispatchBlockedErrorExitCodeMappingAndOutput(t *testing.T) {
	// 1. renderDockRunResult exit code 20 & 21 in JSON and text modes.
	res20 := dock.RunResult{
		ExitCode:       dock.ExitOffloadDisabled,
		Status:         "fallback",
		FallbackAction: "native",
		FallbackReason: "offload_disabled",
		Error:          "[FALLBACK_TO_NATIVE] Gemini.app 下放开关已关闭（off）。",
	}
	var out, errBuf bytes.Buffer
	err := renderDockRunResult(res20, true, &out, &errBuf)
	var ec *exitCodeError
	if !errors.As(err, &ec) || ec.code != dock.ExitOffloadDisabled {
		t.Fatalf("expected exitCodeError 20, got %v", err)
	}
	if !strings.Contains(out.String(), `"fallback_action": "native"`) {
		t.Fatalf("expected fallback_action in JSON output, got:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	res21 := dock.RunResult{
		ExitCode:       dock.ExitSlotsFull,
		Status:         "fallback",
		FallbackAction: "native_swarm",
		FallbackReason: "slots_full",
		SlotsRunning:   15,
		SlotsMax:       15,
		SlotsAvailable: 0,
		Error:          "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 运行槽位已满（15/15）。",
	}
	err = renderDockRunResult(res21, false, &out, &errBuf)
	if !errors.As(err, &ec) || ec.code != dock.ExitSlotsFull {
		t.Fatalf("expected exitCodeError 21, got %v", err)
	}
	if !strings.Contains(errBuf.String(), "[FALLBACK_TO_NATIVE_SWARM]") {
		t.Fatalf("expected [FALLBACK_TO_NATIVE_SWARM] on stderr, got:\n%s", errBuf.String())
	}

	// 2. renderDispatchBlockedError for batch/swarm (20 & 21).
	be := &dock.DispatchBlockedError{
		ExitCode:       dock.ExitSlotsFull,
		FallbackAction: "native_swarm",
		FallbackReason: "slots_full",
		SlotsRunning:   5,
		SlotsMax:       5,
		SlotsAvailable: 0,
		OverflowItems:  []string{"task-a", "task-b"},
		Message:        "[FALLBACK_TO_NATIVE_SWARM] 槽位已满（5/5）",
	}
	out.Reset()
	errBuf.Reset()
	err = renderDispatchBlockedError(be, true, &out, &errBuf)
	if !errors.As(err, &ec) || ec.code != dock.ExitSlotsFull {
		t.Fatalf("expected exitCodeError 21, got %v", err)
	}
	if !strings.Contains(out.String(), `"exit_code": 21`) || !strings.Contains(out.String(), `"task-a"`) {
		t.Fatalf("expected structured DispatchBlockedError JSON, got:\n%s", out.String())
	}

	// 3. End-to-end `agymate dock batch --local` with offloadMode=off returns exit code 20.
	setIsolatedConfigHome(t)
	cfg := config.DefaultConfig()
	cfg.Dock.OffloadMode = config.DockOffloadOff
	cfg.Dock.Enabled = false
	cfg.Dock.StateDir = t.TempDir()
	if err := config.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	specPath := filepath.Join(t.TempDir(), "batch.json")
	if err := os.WriteFile(specPath, []byte(`{"tasks":[{"dir":".","brief_text":"hello"}]}`), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	root := buildRootCmd()
	out.Reset()
	errBuf.Reset()
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"dock", "batch", "--local", "--spec", specPath, "--on-full", "fallback", "--json"})
	err = root.Execute()
	if !errors.As(err, &ec) || ec.code != dock.ExitOffloadDisabled {
		t.Fatalf("expected dock batch --local exit code 20 when offloadMode=off, got err=%v", err)
	}
	if !strings.Contains(out.String(), `"fallback_action": "native"`) {
		t.Fatalf("expected fallback_action JSON from dock batch, got:\n%s", out.String())
	}

	// 4. End-to-end `agymate swarm run` with offloadMode=off returns exit code 20.
	planPath := filepath.Join(t.TempDir(), "plan.json")
	planJSON := `{"goal":"test","project_root":"` + filepath.ToSlash(t.TempDir()) + `","tasks":[{"id":"t1","title":"t1","brief_text":"do x"}]}`
	if err := os.WriteFile(planPath, []byte(planJSON), 0o600); err != nil {
		t.Fatalf("write plan: %v", err)
	}
	root2 := buildRootCmd()
	out.Reset()
	errBuf.Reset()
	root2.SetOut(&out)
	root2.SetErr(&errBuf)
	root2.SetArgs([]string{"swarm", "run", planPath, "--on-full", "fallback", "--json"})
	err = root2.Execute()
	if !errors.As(err, &ec) || ec.code != dock.ExitOffloadDisabled {
		t.Fatalf("expected swarm run exit code 20 when offloadMode=off, got err=%v", err)
	}
	if !strings.Contains(out.String(), `"exit_code": 20`) {
		t.Fatalf("expected exit_code 20 JSON from swarm run, got:\n%s", out.String())
	}

	// 5. Overflow notice helpers write clear stderr messages.
	errBuf.Reset()
	printBatchOverflowNotice(&errBuf, dock.BatchManifest{
		OverflowTasks:  []string{"job-3", "job-4"},
		OverflowNotice: "[FALLBACK_TO_NATIVE_SWARM] 2 个任务溢出",
	})
	if !strings.Contains(errBuf.String(), "[FALLBACK_TO_NATIVE_SWARM]") || !strings.Contains(errBuf.String(), "job-3, job-4") {
		t.Fatalf("unexpected batch overflow notice:\n%s", errBuf.String())
	}

	errBuf.Reset()
	printSwarmOverflowNotice(&errBuf, dock.SwarmRunState{
		OverflowNodes:  []string{"n3", "n4"},
		OverflowNotice: "[FALLBACK_TO_NATIVE_SWARM] 2 个节点溢出",
	})
	if !strings.Contains(errBuf.String(), "[FALLBACK_TO_NATIVE_SWARM]") || !strings.Contains(errBuf.String(), "n3, n4") {
		t.Fatalf("unexpected swarm overflow notice:\n%s", errBuf.String())
	}
}
