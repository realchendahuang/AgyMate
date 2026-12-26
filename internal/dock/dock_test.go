package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseActiveUserAliasFromProtobuf(t *testing.T) {
	// Field 1 (varint=1), Field 2 (len=3 "abc"), Field 4 (len=5 "user2"), Field 5 (32-bit=0x01020304)
	var data []byte
	data = append(data, (1<<3)|0, 1)
	data = append(data, (2<<3)|2, 3, 'a', 'b', 'c')
	data = append(data, (4<<3)|2, 5, 'u', 's', 'e', 'r', '2')
	data = append(data, (5<<3)|5, 1, 2, 3, 4)

	if got := ParseActiveUserAliasFromProtobuf(data); got != "user2" {
		t.Fatalf("expected user2, got %q", got)
	}

	// Non-printable bytes in field 4 must be rejected
	bad := []byte{(4 << 3) | 2, 4, 'u', 's', '\n', '1'}
	if got := ParseActiveUserAliasFromProtobuf(bad); got != "" {
		t.Fatalf("expected empty for invalid alias, got %q", got)
	}

	// Truncated wire should safely return empty
	if got := ParseActiveUserAliasFromProtobuf([]byte{(4 << 3) | 2, 10, 'u'}); got != "" {
		t.Fatalf("expected empty on truncated protobuf, got %q", got)
	}
}

func TestParsePSEtimeSecAndFormatConvTitle(t *testing.T) {
	cases := map[string]float64{
		"00:45":      45,
		"12:34":      754,
		"01:02:03":   3723,
		"2-03:04:05": 2*86400 + 3*3600 + 4*60 + 5,
		"invalid":    0,
		"":           0,
	}
	for in, want := range cases {
		if got := ParsePSEtimeSec(in); got != want {
			t.Errorf("ParsePSEtimeSec(%q) = %v, want %v", in, got, want)
		}
	}

	title := FormatConvTitle("非常长的一条产品研发线名字超十个字", "把整个登录鉴权与单测补全并且生成详细验收报告", "ab12cd34")
	runes := []rune(title)
	if len(runes) > MaxConvTitleChars {
		t.Fatalf("title rune length %d > %d: %q", len(runes), MaxConvTitleChars, title)
	}
	if !strings.HasSuffix(title, "·#cd34") {
		t.Fatalf("expected suffix ·#cd34, got %q", title)
	}
}

func TestPromptQualityGateAndDone(t *testing.T) {
	tmp := t.TempDir()
	proj := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(proj, "brief.md")
	result := filepath.Join(proj, "result.md")

	briefBody := "[重] 重构登录\n状态: ok|partial|blocked\n## 怎么算过\n- 生成 `out.txt`\n- 跑通 `go test`\n"
	if err := os.WriteFile(brief, []byte(briefBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if tier := DetectBriefModelTier(brief); tier != "strongest" {
		t.Fatalf("expected strongest tier, got %q", tier)
	}
	if !ShouldEnableQualityGate(false, brief) {
		t.Fatalf("expected quality gate auto-enabled from brief marker")
	}

	badRes := "随便写了点东西\nDONE\n"
	if err := os.WriteFile(result, []byte(badRes), 0o644); err != nil {
		t.Fatal(err)
	}
	if done, _ := CheckResultDone(result); !done {
		t.Fatalf("expected DONE detected")
	}
	ok, issues := CheckResultQuality(result, brief, proj)
	if ok || len(issues) < 3 {
		t.Fatalf("expected multiple quality issues, got ok=%v issues=%v", ok, issues)
	}

	DowngradeResultToPartial(result, issues)
	after, _ := os.ReadFile(result)
	if !strings.HasPrefix(string(after), "状态: partial\n") {
		t.Fatalf("expected downgraded partial header, got:\n%s", string(after))
	}
	if done, _ := CheckResultDone(result); !done {
		t.Fatalf("expected trailing DONE preserved after downgrade")
	}

	// Satisfy all criteria
	_ = os.WriteFile(filepath.Join(proj, "out.txt"), []byte("ok"), 0o644)
	goodRes := "状态: ok\n## 结果\n完成\n## 改动\nout.txt\n## 验证\n运行 go test 通过 12 项\n## 没做完\n无\n## 要我接手\n无\nDONE\n"
	_ = os.WriteFile(result, []byte(goodRes), 0o644)
	if ok2, issues2 := CheckResultQuality(result, brief, proj); !ok2 {
		t.Fatalf("expected quality pass, got issues: %v", issues2)
	}
	StripTrailingDone(result)
	if done, _ := CheckResultDone(result); done {
		t.Fatalf("expected DONE stripped")
	}
}

func TestPoolPruningCandidatesAndReaping(t *testing.T) {
	stateDir := t.TempDir()
	mountA := t.TempDir()
	mountB := t.TempDir()
	eng := NewEngine(EngineConfig{StateDir: stateDir, MaxIdlePerMount: 2})

	now := time.Now()
	nowTS := float64(now.UnixNano()) / 1e9
	trueVal := true
	falseVal := false

	pool := &PoolState{
		Conversations: map[string]*PoolEntry{
			"c_busy":     {MountDir: mountA, Status: "busy", BusyPID: os.Getpid(), Turns: 1, LastUsedTS: nowTS},
			"c_dead":     {MountDir: mountA, Status: "busy", BusyPID: 999999, Turns: 1, LastUsedTS: nowTS - 100},
			"c_reserved": {MountDir: mountA, Status: "idle", Turns: 1, LastUsedTS: nowTS - 10, LastDone: &trueVal, LastOutcome: "done", ReservedUntil: nowTS + 3600},
			"c_idle_1":   {MountDir: mountA, Status: "idle", Turns: 1, LastUsedTS: nowTS - 50, LastDone: &trueVal, LastOutcome: "done"},
			"c_idle_2":   {MountDir: mountA, Status: "idle", Turns: 3, LastUsedTS: nowTS - 20, LastDone: &trueVal, LastOutcome: "done"},
			"c_idle_3":   {MountDir: mountA, Status: "idle", Turns: 5, LastUsedTS: nowTS - 500, LastDone: &trueVal, LastOutcome: "done"},
			"c_bad":      {MountDir: mountA, Status: "idle", Turns: 1, LastUsedTS: nowTS - 5, LastDone: &falseVal, LastOutcome: "needs_attention"},
			"c_other":    {MountDir: mountB, Status: "idle", Turns: 1, LastUsedTS: nowTS - 10, LastDone: &trueVal, LastOutcome: "done"},
		},
	}

	if !ReapDeadPoolLeases(pool) {
		t.Fatalf("expected dead PID lease to be reaped")
	}
	if pool.Conversations["c_dead"].Status != "idle" {
		t.Fatalf("c_dead should become idle")
	}

	// After reaping c_dead, mountA has 5 non-busy/non-reserved entries (c_dead, c_idle_1, c_idle_2, c_idle_3, c_bad).
	// Retaining limit=2 should prune 3 excess entries (c_bad + 2 oldest).
	pruned := PruneIdlePoolEntries(pool, 2, now)
	if pruned != 3 {
		t.Fatalf("expected 3 excess idle/unhealthy entries pruned under mountA, got %d", pruned)
	}
	if _, ok := pool.Conversations["c_busy"]; !ok {
		t.Fatalf("busy slot must never be pruned")
	}
	if _, ok := pool.Conversations["c_reserved"]; !ok {
		t.Fatalf("reserved slot must never be pruned")
	}
	if _, ok := pool.Conversations["c_bad"]; ok {
		t.Fatalf("unhealthy slot should be pruned first")
	}

	pref, excl := eng.PoolCandidatesForMount(pool, mountA, now)
	if len(pref) < 2 {
		t.Fatalf("expected >=2 preferred slots for mountA, got %v", pref)
	}
	// Verify turns ascending order
	if pool.Conversations[pref[0]].Turns > pool.Conversations[pref[1]].Turns {
		t.Fatalf("expected preferred sorted by turns asc, got %v", pref)
	}
	exclSet := map[string]bool{}
	for _, c := range excl {
		exclSet[c] = true
	}
	for _, mustExcl := range []string{"c_busy", "c_reserved", "c_other"} {
		if !exclSet[mustExcl] {
			t.Fatalf("expected %s in excluded set %v", mustExcl, excl)
		}
	}
}

func TestFairLockConcurrency(t *testing.T) {
	stateDir := t.TempDir()
	var counter int
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		prio := LockPriorityLow
		if i%2 == 0 {
			prio = LockPriorityHigh
		}
		go func(p int) {
			defer wg.Done()
			lease, ok, err := AcquireFairLock(context.Background(), stateDir, "test", p, 5*time.Second)
			if err != nil || !ok {
				t.Errorf("AcquireFairLock failed: ok=%v err=%v", ok, err)
				return
			}
			c := counter
			time.Sleep(10 * time.Millisecond)
			counter = c + 1
			lease.Release()
		}(prio)
	}
	wg.Wait()
	if counter != 6 {
		t.Fatalf("expected mutual exclusion counter=6, got %d", counter)
	}
}

func TestHealthSlowAndCircuitBreaker(t *testing.T) {
	stateDir := t.TempDir()
	eng := NewEngine(EngineConfig{StateDir: stateDir})

	for i := 0; i < SlowConvStatusWindow; i++ {
		eng.RecordHelperMetric("conv-status", 20.5, true, false, 0)
	}
	slow, reason, det := eng.EvaluateAppSlow(nil, 0)
	if !slow || det.ReasonType != "conv_status_slow" || reason == "" {
		t.Fatalf("expected conv_status_slow, got slow=%v det=%+v", slow, det)
	}

	// Circuit breaker: 3 identical failures trip pause
	if eng.RegisterOutcome("r1", "dispatch-14") {
		t.Fatalf("should not trip on 1st failure")
	}
	if eng.RegisterOutcome("r2", "dispatch-14") {
		t.Fatalf("should not trip on 2nd failure")
	}
	if !eng.RegisterOutcome("r3", "dispatch-14") {
		t.Fatalf("expected circuit breaker trip on 3rd identical failure")
	}
	if paused, receipt := eng.IsPaused(); !paused || receipt == nil || receipt.Reason != "dispatch-14" {
		t.Fatalf("expected paused with dispatch-14, got paused=%v receipt=%+v", paused, receipt)
	}
	if err := eng.ClearPause(); err != nil {
		t.Fatalf("ClearPause failed: %v", err)
	}
	if paused, _ := eng.IsPaused(); paused {
		t.Fatalf("expected pause cleared")
	}
}

func writeFakeHelper(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake helper runs on unix")
	}
	p := filepath.Join(t.TempDir(), "fake-helper.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEngineRunEndToEndAndMCP(t *testing.T) {
	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	// Fake helper handles check, resolve-mount, dispatch (writes DONE to latest result.md asynchronously), conv-status
	helperScript := `
cmd="$1"
shift
case "$cmd" in
  check)
    echo '{"ok":true,"code":0,"trusted":true,"gemini_running":true,"gemini_installed":true,"active_user_alias":"user1","connected_folders":["` + canonProj + `"]}'
    exit 0
    ;;
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"` + canonProj + `","target_dir":"` + canonProj + `","active_user_alias":"user1","connected_folders":["` + canonProj + `"]}'
    exit 0
    ;;
  dispatch)
    # Find newest task dir and write result.md with DONE
    latest=$(ls -1dt "` + canonProj + `/.gemini-task/"* 2>/dev/null | head -n 1)
    if [ -n "$latest" ]; then
      printf "已完成任务\nDONE\n" > "$latest/result.md"
    fi
    echo '{"ok":true,"code":0,"conv_id":"conv-test-001","mount_dir":"` + canonProj + `","folder_mode":"exact","dispatch_mode":"reuse","foreground_sec":0.0}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_id":"conv-test-001","conv_found":true,"in_progress":false,"needs_attention":false}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"code":2,"error":"unknown"}'
    exit 2
    ;;
esac
`
	helperBin := writeFakeHelper(t, helperScript)

	var events []EventKind
	var evMu sync.Mutex
	eng := NewEngine(EngineConfig{
		StateDir:           stateDir,
		HelperBin:          helperBin,
		DisableAutoRestart: true,
		ReserveSec:         3600,
		LogFunc:            func(string, ...any) {},
		OnEvent: func(ev Event) {
			evMu.Lock()
			events = append(events, ev.Kind)
			evMu.Unlock()
		},
	})

	res := eng.Run(context.Background(), RunOptions{
		Dir:        projDir,
		BriefText:  "请生成一个测试结果",
		TimeoutMin: 1,
		PollSec:    0.5,
	})
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got code=%d err=%s", res.ExitCode, res.Error)
	}
	if res.ConvID != "conv-test-001" {
		t.Fatalf("expected conv-test-001, got %q", res.ConvID)
	}
	if !strings.Contains(res.ResultText, "已完成任务") {
		t.Fatalf("unexpected result text: %q", res.ResultText)
	}

	// Verify pool slot transitioned to reserved
	poolSum := eng.BuildPoolSummary(time.Now())
	if poolSum.Total != 1 || poolSum.Reserved != 1 {
		t.Fatalf("expected 1 reserved pool slot, got %+v", poolSum)
	}

	// Verify events emitted
	evMu.Lock()
	gotEv := append([]EventKind(nil), events...)
	evMu.Unlock()
	if len(gotEv) < 3 {
		t.Fatalf("expected queued/started/done events, got %v", gotEv)
	}

	// Verify Pure Go MCP Server end-to-end
	mcpSrv := NewMCPServer(eng)
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"resolve_mount","arguments":{"dir":` + mustJSONStr(projDir) + `}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"pool_status","arguments":{}}}`,
	}, "\n") + "\n"

	var outBuf bytes.Buffer
	if err := mcpSrv.ServeStream(context.Background(), strings.NewReader(reqs), &outBuf); err != nil {
		t.Fatalf("ServeStream error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses, got %d:\n%s", len(lines), outBuf.String())
	}
	var resp2 struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &resp2); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	if len(resp2.Result.Tools) != 19 {
		t.Fatalf("expected 19 MCP tools, got %d: %s", len(resp2.Result.Tools), lines[1])
	}
	names := map[string]bool{}
	for _, tool := range resp2.Result.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{
		"dispatch", "followup", "status", "pool_status", "resolve_mount",
		"batch", "watch", "cancel", "batches",
		"chat", "media", "research", "gc",
		"swarm_run", "swarm_status", "swarm_merge",
		"guardian_approve", "nightshift_run", "list",
	} {
		if !names[want] {
			t.Fatalf("missing MCP tool %q: %s", want, lines[1])
		}
	}
}

func TestEngineRunNeedsAttentionTimeout(t *testing.T) {
	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "0.2")
	t.Setenv("GEMINI_APP_RUN_NEEDS_ATTENTION_SEC", "0.4")

	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  dispatch)
    echo '{"ok":true,"code":0,"conv_id":"conv-attn","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_id":"conv-attn","conv_found":true,"in_progress":false,"needs_attention":true}'
    exit 0
    ;;
  click-stop|stop-conv)
    echo '{"ok":true,"code":0,"stopped":true}'
    exit 0
    ;;
  *)
    echo '{"ok":true,"code":0}'
    exit 0
    ;;
esac
`)

	var sawAttn bool
	eng := NewEngine(EngineConfig{
		StateDir:           stateDir,
		HelperBin:          helperBin,
		DisableAutoRestart: true,
		LogFunc:            func(string, ...any) {},
		OnEvent: func(ev Event) {
			if ev.Kind == EventTaskNeedsAttention {
				sawAttn = true
			}
		},
	})

	res := eng.Run(context.Background(), RunOptions{
		Dir:        projDir,
		BriefText:  "触发人工确认超时测试",
		TimeoutMin: 1,
		PollSec:    0.5,
	})
	if res.ExitCode != ExitNeedsAttention {
		t.Fatalf("expected ExitNeedsAttention(17), got %d (err=%s)", res.ExitCode, res.Error)
	}
	if !sawAttn {
		t.Fatalf("expected EventTaskNeedsAttention emitted")
	}
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
