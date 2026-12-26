package dock

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSwarmValidateAndWaves(t *testing.T) {
	plan := SwarmPlan{
		Goal:        "test",
		ProjectRoot: t.TempDir(),
		Tasks: []SwarmTask{
			{ID: "a", BriefText: "a"},
			{ID: "b", BriefText: "b", DependsOn: []string{"a"}},
			{ID: "c", BriefText: "c", DependsOn: []string{"a", "b"}},
		},
	}
	if err := ValidateSwarmPlan(plan); err != nil {
		t.Fatalf("validate: %v", err)
	}
	waves, err := SwarmWaves(plan)
	if err != nil {
		t.Fatalf("waves: %v", err)
	}
	if len(waves) != 3 || waves[0][0] != "a" || waves[1][0] != "b" || waves[2][0] != "c" {
		t.Fatalf("unexpected waves: %+v", waves)
	}

	// Duplicate ID.
	dup := plan
	dup.Tasks = append(dup.Tasks, SwarmTask{ID: "a", BriefText: "dup"})
	if err := ValidateSwarmPlan(dup); err == nil {
		t.Fatalf("expected duplicate ID error")
	}
	// Cycle.
	cyc := SwarmPlan{ProjectRoot: plan.ProjectRoot, Tasks: []SwarmTask{
		{ID: "a", BriefText: "a", DependsOn: []string{"b"}},
		{ID: "b", BriefText: "b", DependsOn: []string{"a"}},
	}}
	if err := ValidateSwarmPlan(cyc); err == nil {
		t.Fatalf("expected cycle error")
	}
	// Owned path overlap.
	overlap := SwarmPlan{ProjectRoot: plan.ProjectRoot, Tasks: []SwarmTask{
		{ID: "a", BriefText: "a", OwnedPaths: []string{"src/"}},
		{ID: "b", BriefText: "b", OwnedPaths: []string{"src/handler/"}},
	}}
	if err := ValidateSwarmPlan(overlap); err == nil {
		t.Fatalf("expected owned_paths overlap error")
	}
}

func TestSwarmRunAndMergeE2E(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")

	helper := filepath.Join(t.TempDir(), "fake-helper")
	script := `#!/bin/sh
cmd="$1"; shift
dir=""; prev=""
for a in "$@"; do
  if [ "$prev" = "--dir" ]; then dir="$a"; fi
  prev="$a"
done
case "$cmd" in
  check) echo '{"ok":true,"code":0,"trusted":true,"gemini_running":true,"gemini_installed":true}' ;;
  resolve-mount) echo "{\"ok\":true,\"code\":0,\"folder_mode\":\"exact\",\"mount_dir\":\"$dir\"}" ;;
  dispatch)
    task=$(ls -td "$dir"/.gemini-task/* 2>/dev/null | head -1)
    mkdir -p "$dir/src"
    echo generated > "$dir/src/out.txt"
    if [ -n "$task" ]; then printf 'DONE\n' > "$task/result.md"; fi
    echo "{\"ok\":true,\"code\":0,\"conv_id\":\"conv-fake\",\"mount_dir\":\"$dir\",\"folder_mode\":\"exact\",\"dispatch_mode\":\"reuse\"}" ;;
  conv-status) echo '{"ok":true,"code":0,"conv_found":true,"in_progress":false,"needs_attention":false}' ;;
  rename-conv|stop-conv|continue-conv) echo '{"ok":true,"code":0}' ;;
  *) echo '{"ok":true,"code":0}' ;;
esac
`
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMINI_APP_RUN_STATE_DIR", t.TempDir())
	mgr := NewManager(EngineConfig{StateDir: t.TempDir(), HelperBin: helper})
	plan := SwarmPlan{
		Goal:        "e2e",
		ProjectRoot: repo,
		Tasks: []SwarmTask{{
			ID: "task-1", BriefText: "do it", Worktree: true, OwnedPaths: []string{"src/"},
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, err := mgr.RunSwarm(ctx, plan, "", false, false)
	if err != nil {
		t.Fatalf("RunSwarm: %v\nstate=%+v", err, state)
	}
	if state.Nodes["task-1"].Status != "done" {
		t.Fatalf("node status = %s", state.Nodes["task-1"].Status)
	}
	merged, err := MergeSwarmRun(ctx, state, false, "test -f src/out.txt", true)
	if err != nil {
		t.Fatalf("MergeSwarmRun: %v", err)
	}
	if merged.Status != "merged" {
		t.Fatalf("merge status = %s", merged.Status)
	}
	raw, err := os.ReadFile(filepath.Join(repo, "src", "out.txt"))
	if err != nil || !strings.Contains(string(raw), "generated") {
		t.Fatalf("merged file missing: %v %q", err, raw)
	}
}

func TestGCAndNightshiftDryRun(t *testing.T) {
	stateDir := t.TempDir()
	mgr := NewManager(EngineConfig{StateDir: stateDir})
	old := time.Now().Add(-100 * time.Hour)
	for _, name := range []string{"tasks/old-1.json", "batches/old-1.json"} {
		path := filepath.Join(stateDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"task_id":"old-1","status":"done"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	res, err := mgr.Engine().GC(GCOptions{MaxAgeHours: 24, Keep: 1, DryRun: true})
	if err != nil {
		t.Fatalf("GC dry-run: %v", err)
	}
	if res.RemovedTasks != 0 || res.RemovedBatches != 0 {
		t.Fatalf("dry-run should not count removes: %+v", res)
	}
	res, err = mgr.Engine().GC(GCOptions{MaxAgeHours: 24, Keep: 0})
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if res.RemovedTasks != 1 || res.RemovedBatches != 1 {
		t.Fatalf("GC removed = %+v", res)
	}

	nres, err := mgr.RunNightshift(context.Background(), NightshiftOptions{Recipe: "sidebar-gc", DryRun: true})
	if err != nil {
		t.Fatalf("nightshift dry-run: %v", err)
	}
	if nres.Status != "done" {
		t.Fatalf("nightshift status = %s", nres.Status)
	}
}

func TestBuildResearchBatch(t *testing.T) {
	outDir := t.TempDir()
	spec, items, err := BuildResearchBatch(ResearchOptions{
		Topics: []string{"AI Agents", "AI Agents", "本地推理"},
		OutDir: outDir,
		Dir:    outDir,
	})
	if err != nil {
		t.Fatalf("BuildResearchBatch: %v", err)
	}
	if len(spec.Tasks) != 3 || len(items) != 3 {
		t.Fatalf("tasks/items = %d/%d", len(spec.Tasks), len(items))
	}
	if spec.Tasks[0].Mode != "research" || spec.Tasks[0].Profile != "research" {
		t.Fatalf("unexpected task mode: %+v", spec.Tasks[0])
	}
	if items[0].ReportPath == items[1].ReportPath {
		t.Fatalf("duplicate report path: %s", items[0].ReportPath)
	}
	if !strings.HasSuffix(items[0].ReportPath, ".md") {
		t.Fatalf("report path = %s", items[0].ReportPath)
	}
}
