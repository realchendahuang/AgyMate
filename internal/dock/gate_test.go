package dock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeGateTestHelper(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "mock-helper.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write mock helper: %v", err)
	}
	return p
}

func writeQuickSuccessHelper(t *testing.T, dir, markerFile string) string {
	t.Helper()
	script := fmt.Sprintf(`
echo "called:$1" >> %q
subcmd="$1"
case "$subcmd" in
  resolve-mount)
    proj=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--dir" ]; then proj="$2"; shift; fi
      shift
    done
    printf '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"%%s","target_dir":"%%s"}\n' "$proj" "$proj"
    ;;
  dispatch)
    proj=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--dir" ]; then proj="$2"; shift; fi
      shift
    done
    # Write DONE to the latest task dir under proj/.gemini-task
    for d in "$proj"/.gemini-task/*; do
      if [ -d "$d" ] && [ ! -f "$d/result.md" ]; then
        printf 'ok\nDONE\n' > "$d/result.md"
      fi
    done
    cid="conv-$$-$(date +%%s)"
    printf '{"ok":true,"code":0,"conv_id":"%%s","dispatch_mode":"new_menu","mount_dir":"%%s"}\n' "$cid" "$proj"
    ;;
  conv-status)
    printf '{"ok":true,"code":0,"conv_found":true,"in_progress":false}\n'
    ;;
  *)
    printf '{"ok":true,"code":0}\n'
    ;;
esac
`, markerFile)
	return writeGateTestHelper(t, dir, script)
}

func seedBusySlots(t *testing.T, eng *Engine, count int) {
	t.Helper()
	if err := eng.ensureStateDirs(); err != nil {
		t.Fatalf("ensureStateDirs: %v", err)
	}
	pool := &PoolState{Conversations: map[string]*PoolEntry{}}
	pid := os.Getpid()
	for i := 1; i <= count; i++ {
		cid := fmt.Sprintf("busy-conv-%02d", i)
		pool.Conversations[cid] = &PoolEntry{
			MountDir: "/tmp/busy",
			Status:   "busy",
			BusyPID:  pid,
			TaskID:   fmt.Sprintf("busy-task-%02d", i),
		}
	}
	if err := eng.SavePool(pool); err != nil {
		t.Fatalf("SavePool: %v", err)
	}
}

func TestOffloadGateModes(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")

	t.Run("off mode 0ms short-circuits without helper or task dir", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		eng := NewEngine(EngineConfig{
			StateDir:        stateDir,
			HelperBin:       helper,
			OffloadMode:     OffloadModeOff,
			AppRunningCheck: func() bool { return true },
		})

		t0 := time.Now()
		res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "test off"})
		if elapsed := time.Since(t0); elapsed > 500*time.Millisecond {
			t.Fatalf("expected fast 0ms short-circuit, took %v", elapsed)
		}
		if res.ExitCode != ExitOffloadDisabled {
			t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitOffloadDisabled)
		}
		if res.Status != "fallback" || res.FallbackAction != "native" || res.FallbackReason != "offload_disabled" {
			t.Fatalf("unexpected RunResult: %+v", res)
		}
		if !strings.Contains(res.Error, "[FALLBACK_TO_NATIVE]") {
			t.Fatalf("expected [FALLBACK_TO_NATIVE] in error, got %q", res.Error)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("helper must not be invoked when offload is off")
		}
		if _, err := os.Stat(filepath.Join(proj, ".gemini-task")); !os.IsNotExist(err) {
			t.Fatalf(".gemini-task must not be created when offload is off")
		}
	})

	t.Run("auto mode blocks when app is not running and allows when running", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		var appRunning atomic.Bool
		eng := NewEngine(EngineConfig{
			StateDir:        stateDir,
			HelperBin:       helper,
			OffloadMode:     OffloadModeAuto,
			AppRunningCheck: func() bool { return appRunning.Load() },
		})

		// App not running -> 0ms short-circuit without launching
		res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "test auto closed"})
		if res.ExitCode != ExitOffloadDisabled || res.FallbackAction != "native" || res.FallbackReason != "app_not_running" {
			t.Fatalf("expected auto blocked when app not running, got %+v", res)
		}
		if !strings.Contains(res.Error, "[FALLBACK_TO_NATIVE]") {
			t.Fatalf("expected [FALLBACK_TO_NATIVE], got %q", res.Error)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("helper must not be invoked when app is not running in auto mode")
		}

		// App running -> proceeds normally
		appRunning.Store(true)
		resOK := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "test auto open", PollSec: 0.1})
		if resOK.ExitCode != ExitOK || resOK.Status != "done" {
			t.Fatalf("expected auto mode to succeed when app running, got %+v", resOK)
		}
	})

	t.Run("on mode does not block even when app is not running", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		eng := NewEngine(EngineConfig{
			StateDir:        stateDir,
			HelperBin:       helper,
			OffloadMode:     OffloadModeOn,
			AppRunningCheck: func() bool { return false },
		})
		res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "test on", PollSec: 0.1})
		if res.ExitCode != ExitOK || res.Status != "done" {
			t.Fatalf("expected on mode to proceed without blocking, got %+v", res)
		}
	})
}

func TestSlotOverflowFallbackAndQueue(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")

	t.Run("fallback policy returns ExitSlotsFull immediately at 3/3 and 15/15", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			maxR int
		}{
			{name: "custom maxRunning=3", maxR: 3},
			{name: "default maxRunning=15", maxR: 15},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stateDir := t.TempDir()
				proj := t.TempDir()
				marker := filepath.Join(t.TempDir(), "helper.log")
				helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

				eng := NewEngine(EngineConfig{
					StateDir:           stateDir,
					HelperBin:          helper,
					OffloadMode:        OffloadModeOn,
					SlotOverflowPolicy: OverflowPolicyFallback,
					MaxRunning:         tc.maxR,
				})
				seedBusySlots(t, eng, tc.maxR)

				t0 := time.Now()
				res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "overflow task"})
				if time.Since(t0) > 500*time.Millisecond {
					t.Fatalf("expected 0ms slot fallback, took %v", time.Since(t0))
				}
				if res.ExitCode != ExitSlotsFull {
					t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitSlotsFull)
				}
				if res.Status != "fallback" || res.FallbackAction != "native_swarm" || res.FallbackReason != "slots_full" {
					t.Fatalf("unexpected RunResult: %+v", res)
				}
				if res.SlotsRunning != tc.maxR || res.SlotsMax != tc.maxR || res.SlotsAvailable != 0 {
					t.Fatalf("unexpected slot counts: running=%d max=%d avail=%d", res.SlotsRunning, res.SlotsMax, res.SlotsAvailable)
				}
				if !strings.Contains(res.Error, "[FALLBACK_TO_NATIVE_SWARM]") {
					t.Fatalf("expected [FALLBACK_TO_NATIVE_SWARM] in error, got %q", res.Error)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("helper should not be called when pre-check slots are full")
				}
			})
		}
	})

	t.Run("runtime TaskLimitReached returns ExitSlotsFull without backoff in fallback policy", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		helper := writeGateTestHelper(t, t.TempDir(), `
case "$1" in
  resolve-mount)
    printf '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"%s","target_dir":"%s"}\n' "$3" "$3"
    ;;
  dispatch)
    printf '{"ok":false,"code":14,"task_limit_reached":true,"error":"当前正在运行的任务过多（上限：15 个）"}\n'
    exit 14
    ;;
  *)
    printf '{"ok":true,"code":0}\n'
    ;;
esac
`)
		eng := NewEngine(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helper,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyFallback,
		})
		t0 := time.Now()
		res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "runtime limit"})
		if time.Since(t0) > 2*time.Second {
			t.Fatalf("expected immediate return on runtime TaskLimitReached, took %v", time.Since(t0))
		}
		if res.ExitCode != ExitSlotsFull || res.FallbackAction != "native_swarm" || !strings.Contains(res.Error, "[FALLBACK_TO_NATIVE_SWARM]") {
			t.Fatalf("unexpected RunResult on runtime TaskLimitReached: %+v", res)
		}
	})

	t.Run("queue policy waits for slot release instead of failing", func(t *testing.T) {
		origPoll := globalGatePollInterval
		globalGatePollInterval = 20 * time.Millisecond
		defer func() { globalGatePollInterval = origPoll }()

		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		eng := NewEngine(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helper,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyQueue,
			MaxRunning:         2,
		})
		seedBusySlots(t, eng, 2)

		go func() {
			time.Sleep(80 * time.Millisecond)
			p := eng.LoadPool()
			p.Conversations["busy-conv-02"].Status = "idle"
			p.Conversations["busy-conv-02"].BusyPID = 0
			p.Conversations["busy-conv-02"].TaskID = ""
			_ = eng.SavePool(p)
		}()

		res := eng.Run(context.Background(), RunOptions{Dir: proj, BriefText: "queue wait", PollSec: 0.1})
		if res.ExitCode != ExitOK || res.Status != "done" {
			t.Fatalf("expected queue policy to wait and succeed, got %+v", res)
		}
	})
}

func TestStartBatchOverflowAndOffloadGate(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")

	t.Run("offload gate blocks StartBatch with DispatchBlockedError", func(t *testing.T) {
		proj := t.TempDir()
		mgr := NewManager(EngineConfig{
			StateDir:        t.TempDir(),
			OffloadMode:     OffloadModeAuto,
			AppRunningCheck: func() bool { return false },
		})
		_, err := mgr.StartBatch(context.Background(), BatchSpec{
			Tasks: []BatchTaskSpec{{Dir: proj, Name: "t1", BriefText: "hello"}},
		})
		var blocked *DispatchBlockedError
		if !errors.As(err, &blocked) || blocked.ExitCode != ExitOffloadDisabled {
			t.Fatalf("expected DispatchBlockedError ExitOffloadDisabled, got err=%v", err)
		}
	})

	t.Run("partial slots available starts first 2 and overflows remaining 3", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		mgr := NewManager(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helper,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyFallback,
			MaxRunning:         5,
		})
		seedBusySlots(t, mgr.Engine(), 3) // avail = 2

		tasks := make([]BatchTaskSpec, 5)
		for i := 0; i < 5; i++ {
			tasks[i] = BatchTaskSpec{
				Dir:       proj,
				Name:      fmt.Sprintf("job-%d", i+1),
				BriefText: fmt.Sprintf("brief %d", i+1),
				Poll:      0.1,
			}
		}
		manifest, err := mgr.StartBatch(context.Background(), BatchSpec{
			BatchID: "batch-partial",
			Tasks:   tasks,
		})
		if err != nil {
			t.Fatalf("StartBatch partial overflow failed: %v", err)
		}
		defer mgr.CancelBatch(context.Background(), manifest.BatchID)

		if manifest.FallbackAction != "native_swarm" || manifest.FallbackReason != "slots_full" {
			t.Fatalf("unexpected fallback metadata: %+v", manifest)
		}
		if manifest.SlotsRunning != 3 || manifest.SlotsMax != 5 || manifest.SlotsAvailable != 2 {
			t.Fatalf("unexpected slot counts in manifest: %d/%d avail=%d", manifest.SlotsRunning, manifest.SlotsMax, manifest.SlotsAvailable)
		}
		if len(manifest.OverflowTasks) != 3 || manifest.OverflowTasks[0] != "job-3" || manifest.OverflowTasks[2] != "job-5" {
			t.Fatalf("OverflowTasks = %v, want [job-3 job-4 job-5]", manifest.OverflowTasks)
		}
		if !strings.Contains(manifest.OverflowNotice, "[FALLBACK_TO_NATIVE_SWARM]") {
			t.Fatalf("expected [FALLBACK_TO_NATIVE_SWARM] in OverflowNotice, got %q", manifest.OverflowNotice)
		}
		for i := 0; i < 2; i++ {
			if manifest.Tasks[i].Status == "overflow" {
				t.Fatalf("task %d should not be overflow", i)
			}
		}
		for i := 2; i < 5; i++ {
			if manifest.Tasks[i].Status != "overflow" {
				t.Fatalf("task %d status = %q, want overflow", i, manifest.Tasks[i].Status)
			}
		}

		// Wait for batch to finish cleanly so background goroutines exit before t.TempDir cleanup.
		status, werr := mgr.WatchBatch(context.Background(), manifest.BatchID, 15*time.Second)
		if werr != nil {
			t.Fatalf("WatchBatch failed: %v", werr)
		}
		if status.Done != 2 {
			t.Fatalf("expected 2 done tasks, got %+v", status)
		}
	})

	t.Run("full slots returns ExitSlotsFull and all tasks in OverflowTasks", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		mgr := NewManager(EngineConfig{
			StateDir:           stateDir,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyFallback,
			MaxRunning:         2,
		})
		seedBusySlots(t, mgr.Engine(), 2) // avail = 0

		manifest, err := mgr.StartBatch(context.Background(), BatchSpec{
			BatchID: "batch-full",
			Tasks: []BatchTaskSpec{
				{Dir: proj, Name: "a", BriefText: "a"},
				{Dir: proj, Name: "b", BriefText: "b"},
			},
		})
		var blocked *DispatchBlockedError
		if !errors.As(err, &blocked) || blocked.ExitCode != ExitSlotsFull {
			t.Fatalf("expected DispatchBlockedError ExitSlotsFull, got err=%v", err)
		}
		if len(manifest.OverflowTasks) != 2 || !strings.Contains(manifest.OverflowNotice, "[FALLBACK_TO_NATIVE_SWARM]") {
			t.Fatalf("unexpected full-overflow manifest: %+v", manifest)
		}
	})
}

func TestRunSwarmOverflowAndOffloadGate(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")

	t.Run("offload gate blocks RunSwarm without creating worktrees", func(t *testing.T) {
		proj := t.TempDir()
		mgr := NewManager(EngineConfig{
			StateDir:        t.TempDir(),
			OffloadMode:     OffloadModeOff,
			AppRunningCheck: func() bool { return true },
		})
		st, err := mgr.RunSwarm(context.Background(), SwarmPlan{
			Goal:        "blocked",
			ProjectRoot: proj,
			Tasks:       []SwarmTask{{ID: "n1", Title: "n1", BriefText: "hi"}},
		}, "run-offload-off", false, false)
		var blocked *DispatchBlockedError
		if !errors.As(err, &blocked) || blocked.ExitCode != ExitOffloadDisabled {
			t.Fatalf("expected ExitOffloadDisabled, got err=%v", err)
		}
		if st.Status != "fallback" || st.FallbackAction != "native" {
			t.Fatalf("unexpected SwarmRunState: %+v", st)
		}
		if _, statErr := os.Stat(filepath.Join(proj, ".gemini-swarm")); !os.IsNotExist(statErr) {
			t.Fatalf(".gemini-swarm should not be created when blocked by offload gate")
		}
	})

	t.Run("partial slots available runs first 2 nodes and overflows remaining 2 with partial_overflow", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		marker := filepath.Join(t.TempDir(), "helper.log")
		helper := writeQuickSuccessHelper(t, t.TempDir(), marker)

		mgr := NewManager(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helper,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyFallback,
			MaxRunning:         4,
		})
		seedBusySlots(t, mgr.Engine(), 2) // avail = 2

		st, err := mgr.RunSwarm(context.Background(), SwarmPlan{
			Goal:          "partial-swarm",
			ProjectRoot:   proj,
			MaxConcurrent: 4,
			Tasks: []SwarmTask{
				{ID: "n1", Title: "n1", BriefText: "1"},
				{ID: "n2", Title: "n2", BriefText: "2"},
				{ID: "n3", Title: "n3", BriefText: "3"},
				{ID: "n4", Title: "n4", BriefText: "4"},
			},
		}, "run-partial-overflow", false, false)
		if err != nil {
			t.Fatalf("RunSwarm partial overflow returned unexpected error: %v", err)
		}
		if st.Status != "partial_overflow" {
			t.Fatalf("Status = %q, want partial_overflow", st.Status)
		}
		if st.Nodes["n1"].Status != "done" || st.Nodes["n2"].Status != "done" {
			t.Fatalf("expected n1,n2 done, got n1=%s n2=%s", st.Nodes["n1"].Status, st.Nodes["n2"].Status)
		}
		if st.Nodes["n3"].Status != "overflow" || st.Nodes["n4"].Status != "overflow" {
			t.Fatalf("expected n3,n4 overflow, got n3=%s n4=%s", st.Nodes["n3"].Status, st.Nodes["n4"].Status)
		}
		if len(st.OverflowNodes) != 2 || st.OverflowNodes[0] != "n3" || st.OverflowNodes[1] != "n4" {
			t.Fatalf("OverflowNodes = %v, want [n3 n4]", st.OverflowNodes)
		}
		if !strings.Contains(st.OverflowNotice, "[FALLBACK_TO_NATIVE_SWARM]") {
			t.Fatalf("expected [FALLBACK_TO_NATIVE_SWARM] in OverflowNotice, got %q", st.OverflowNotice)
		}
		board, berr := ReadSwarmBoard(proj, "run-partial-overflow", 20)
		if berr != nil {
			t.Fatalf("ReadSwarmBoard: %v", berr)
		}
		foundBoard := false
		for _, entry := range board {
			if entry.Kind == "overflow_native_swarm" {
				foundBoard = true
				break
			}
		}
		if !foundBoard {
			t.Fatalf("expected overflow_native_swarm entry in board.jsonl, got %+v", board)
		}
	})

	t.Run("full slots marks all nodes overflow and returns ExitSlotsFull", func(t *testing.T) {
		stateDir := t.TempDir()
		proj := t.TempDir()
		mgr := NewManager(EngineConfig{
			StateDir:           stateDir,
			OffloadMode:        OffloadModeOn,
			SlotOverflowPolicy: OverflowPolicyFallback,
			MaxRunning:         2,
		})
		seedBusySlots(t, mgr.Engine(), 2) // avail = 0

		st, err := mgr.RunSwarm(context.Background(), SwarmPlan{
			Goal:        "full-swarm",
			ProjectRoot: proj,
			Tasks: []SwarmTask{
				{ID: "a", Title: "a", BriefText: "a"},
				{ID: "b", Title: "b", BriefText: "b"},
			},
		}, "run-full-overflow", false, false)
		var blocked *DispatchBlockedError
		if !errors.As(err, &blocked) || blocked.ExitCode != ExitSlotsFull {
			t.Fatalf("expected ExitSlotsFull, got err=%v", err)
		}
		if st.Status != "overflow" || len(st.OverflowNodes) != 2 {
			t.Fatalf("unexpected SwarmRunState: %+v", st)
		}
		if st.Nodes["a"].Status != "overflow" || st.Nodes["b"].Status != "overflow" {
			t.Fatalf("expected all nodes overflow, got a=%s b=%s", st.Nodes["a"].Status, st.Nodes["b"].Status)
		}
	})
}

func TestParseDarwinGeminiPSOutputIgnoresExtensions(t *testing.T) {
	psOnlyHelpers := `
  412 02:15:30 /Applications/Gemini.app/Contents/PlugIns/FinderSyncExtension.appex/Contents/MacOS/FinderSyncExtension
  518 01:05:12 /Applications/Gemini.app/Contents/Library/LoginItems/GeminiAppLauncher.app/Contents/MacOS/GeminiAppLauncher
  619 00:45:00 /Applications/Gemini.app/Contents/MacOS/GeminiAppLauncher
  720 00:10:00 /usr/bin/gemini
`
	if got := parseDarwinGeminiPSOutput(psOnlyHelpers); len(got) != 0 {
		t.Fatalf("expected 0 main Gemini processes when only extensions/launchers run, got %+v", got)
	}

	psWithMain := psOnlyHelpers + `
 9876 00:12:34 /Applications/Gemini.app/Contents/MacOS/Gemini
`
	got := parseDarwinGeminiPSOutput(psWithMain)
	if len(got) != 1 || got[0].PID != 9876 || got[0].UptimeSec != 12*60+34 {
		t.Fatalf("expected strictly main Gemini process PID 9876, got %+v", got)
	}
}
