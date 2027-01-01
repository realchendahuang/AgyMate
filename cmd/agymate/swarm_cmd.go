package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

func cmdSwarm() *cobra.Command {
	root := &cobra.Command{
		Use:   "swarm",
		Short: "原生 Gemini.app DAG Swarm（worktree 隔离 + 依赖波次 + 原生 batch + 原子合并）",
	}
	root.AddCommand(
		cmdSwarmInit(),
		cmdSwarmValidate(),
		cmdSwarmRun(),
		cmdSwarmStatus(),
		cmdSwarmBoard(),
		cmdSwarmMerge(),
		cmdSwarmClean(),
		cmdSwarmResume(),
	)
	return root
}

func cmdSwarmInit() *cobra.Command {
	var out, template, goal, projectRoot string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "生成原生 swarm plan.json",
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(out) == "" {
				out = "plan.json"
			}
			if strings.TrimSpace(projectRoot) == "" {
				projectRoot = dock.CanonicalPath(".")
			}
			plan := dock.SwarmPlan{
				Goal:          firstStr(goal, "Native swarm plan"),
				ProjectRoot:   dock.CanonicalPath(projectRoot),
				BaseBranch:    "",
				MaxConcurrent: 4,
				Tasks: []dock.SwarmTask{{
					ID:          "task-1",
					Title:       "Replace with your task",
					BriefText:   "Describe the task, acceptance criteria, and verification command here.\n",
					Worktree:    true,
					OwnedPaths:  []string{"internal/"},
					Profile:     "code",
					QualityGate: false,
				}},
			}
			if template == "research" {
				plan.Tasks[0].Mode = "research"
				plan.Tasks[0].Profile = "research"
				plan.Tasks[0].Worktree = false
				plan.Tasks[0].OwnedPaths = nil
			}
			raw, err := json.MarshalIndent(plan, "", "  ")
			if err != nil {
				return err
			}
			if err := dock.AtomicWriteFile(out, append(raw, '\n'), 0o600); err != nil {
				return err
			}
			fmt.Println(out)
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "plan.json", "输出路径")
	cmd.Flags().StringVar(&template, "template", "code", "code / research / ui-audit / colab-ml / content-media")
	cmd.Flags().StringVar(&goal, "goal", "", "总目标")
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	return cmd
}

func cmdSwarmValidate() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "validate <plan.json>",
		Short: "校验 plan 的依赖、环与 owned_paths 冲突",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			plan, err := dock.LoadSwarmPlan(args[0])
			if err != nil {
				return err
			}
			if err := dock.ValidateSwarmPlan(plan); err != nil {
				return err
			}
			waves, _ := dock.SwarmWaves(plan)
			if asJSON {
				printJSON(map[string]any{"ok": true, "tasks": len(plan.Tasks), "waves": waves})
			} else {
				fmt.Printf("plan OK: %d tasks, %d waves\n", len(plan.Tasks), len(waves))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func printSwarmOverflowNotice(w io.Writer, state dock.SwarmRunState) {
	if len(state.OverflowNodes) == 0 {
		return
	}
	notice := strings.TrimSpace(state.OverflowNotice)
	if notice == "" {
		notice = fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 槽位不足，%d 个溢出节点请立即使用原生 /swarm 或 invoke_subagent 并行接管。", len(state.OverflowNodes))
	}
	fmt.Fprintln(w, notice)
	fmt.Fprintf(w, "overflow_nodes (%d): %s\n", len(state.OverflowNodes), strings.Join(state.OverflowNodes, ", "))
}

func cmdSwarmRun() *cobra.Command {
	var runID, projectRoot, backend, onFull string
	var maxConcurrent int
	var dryRun, resume, asJSON bool
	cmd := &cobra.Command{
		Use:   "run <plan.json>",
		Short: "按 DAG 波次执行 plan",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan, err := dock.LoadSwarmPlan(args[0])
			if err != nil {
				return err
			}
			if strings.TrimSpace(projectRoot) != "" {
				plan.ProjectRoot = projectRoot
			}
			if strings.TrimSpace(backend) != "" {
				plan.Backend = backend
			}
			if maxConcurrent > 0 {
				plan.MaxConcurrent = maxConcurrent
			}
			if strings.TrimSpace(onFull) != "" {
				plan.OnFull = strings.TrimSpace(onFull)
			}
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			mgr := newDockManagerFromConfig(loadCfg())
			state, err := mgr.RunSwarm(context.Background(), plan, runID, resume, dryRun)
			if err != nil {
				var be *dock.DispatchBlockedError
				if errors.As(err, &be) {
					return renderDispatchBlockedError(be, asJSON, out, errOut)
				}
			}
			printSwarmOverflowNotice(errOut, state)
			if asJSON {
				writeJSON(out, state)
			} else if err == nil {
				printSwarmState(state)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&runID, "run-id", "", "指定 run ID（默认时间戳）")
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "覆盖 plan.project_root")
	cmd.Flags().StringVar(&backend, "backend", "", "覆盖默认执行后端（auto|gemini-app|windows-uia|gemini-cli|claude|codex|api）")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 0, "覆盖并发上限（上限 15）")
	cmd.Flags().StringVar(&onFull, "on-full", "", "槽位满载策略覆盖（fallback=溢出节点回退原生 / queue=排队等待）")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只生成状态，不派发")
	cmd.Flags().BoolVar(&resume, "resume", false, "跳过已完成节点")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdSwarmStatus() *cobra.Command {
	var projectRoot string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status [run_id|latest]",
		Short: "查看 swarm 运行状态",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			state, err := loadSwarmStateArg(args, projectRoot)
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(state)
			} else {
				printSwarmState(state)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdSwarmBoard() *cobra.Command {
	var projectRoot string
	var tail int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "board [run_id|latest]",
		Short: "查看 swarm 留言板",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			state, err := loadSwarmStateArg(args, projectRoot)
			if err != nil {
				return err
			}
			entries, err := dock.ReadSwarmBoard(state.ProjectRoot, state.RunID, tail)
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(entries)
				return nil
			}
			for _, e := range entries {
				fmt.Printf("[%s] %s %s %s\n", e.TS, e.Author, e.Kind, e.Message)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	cmd.Flags().IntVar(&tail, "tail", 30, "显示最后 N 条")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdSwarmMerge() *cobra.Command {
	var projectRoot, verifyCmd string
	var dryRun, cleanup, asJSON bool
	cmd := &cobra.Command{
		Use:   "merge [run_id|latest]",
		Short: "按拓扑顺序 squash 合并 worktree 分支（失败自动回滚）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			state, err := loadSwarmStateArg(args, projectRoot)
			if err != nil {
				return err
			}
			merged, err := dock.MergeSwarmRun(context.Background(), state, dryRun, verifyCmd, cleanup)
			if asJSON {
				printJSON(merged)
			} else if err == nil {
				printSwarmState(merged)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	cmd.Flags().StringVar(&verifyCmd, "verify-cmd", "", "合并后验收命令（失败自动回滚）")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只预检不合并")
	cmd.Flags().BoolVar(&cleanup, "cleanup", false, "成功后清理 worktree/分支")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdSwarmClean() *cobra.Command {
	var projectRoot string
	cmd := &cobra.Command{
		Use:   "clean [run_id|latest]",
		Short: "清理 swarm worktree 与分支",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			state, err := loadSwarmStateArg(args, projectRoot)
			if err != nil {
				return err
			}
			dock.CleanSwarmRun(context.Background(), state)
			fmt.Printf("cleaned %s\n", state.RunID)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	return cmd
}

func cmdSwarmResume() *cobra.Command {
	var projectRoot, backend string
	var maxConcurrent int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "resume [run_id|latest]",
		Short: "续跑未完成节点",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			state, err := loadSwarmStateArg(args, projectRoot)
			if err != nil {
				return err
			}
			plan := state.Plan
			if strings.TrimSpace(backend) != "" {
				plan.Backend = backend
			}
			if maxConcurrent > 0 {
				plan.MaxConcurrent = maxConcurrent
			}
			mgr := newDockManagerFromConfig(loadCfg())
			resumed, err := mgr.RunSwarm(context.Background(), plan, state.RunID, true, false)
			if asJSON {
				printJSON(resumed)
			} else if err == nil {
				printSwarmState(resumed)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&projectRoot, "project-root", "", "目标仓库根目录")
	cmd.Flags().StringVar(&backend, "backend", "", "覆盖默认执行后端（auto|gemini-app|windows-uia|gemini-cli|claude|codex|api）")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 0, "覆盖并发上限（上限 15）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func loadSwarmStateArg(args []string, projectRoot string) (dock.SwarmRunState, error) {
	if strings.TrimSpace(projectRoot) == "" {
		projectRoot = dock.CanonicalPath(".")
	}
	root := dock.CanonicalPath(projectRoot)
	runID := ""
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" && args[0] != "latest" {
		runID = strings.TrimSpace(args[0])
	}
	if runID == "" {
		latest, err := latestSwarmRun(root)
		if err != nil {
			return dock.SwarmRunState{}, err
		}
		runID = latest
	} else if err := dock.ValidateSwarmRunID(runID); err != nil {
		return dock.SwarmRunState{}, err
	}
	return dock.LoadSwarmRun(root, runID)
}

func latestSwarmRun(root string) (string, error) {
	dir := filepath.Join(root, ".gemini-swarm")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("未找到 .gemini-swarm：%w", err)
	}
	type run struct {
		id    string
		mtime time.Time
	}
	var runs []run
	for _, ent := range entries {
		if !ent.IsDir() || dock.ValidateSwarmRunID(ent.Name()) != nil {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		runs = append(runs, run{id: ent.Name(), mtime: info.ModTime()})
	}
	if len(runs) == 0 {
		return "", fmt.Errorf("没有 swarm run")
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].mtime.After(runs[j].mtime) })
	return runs[0].id, nil
}

func printSwarmState(state dock.SwarmRunState) {
	fmt.Printf("swarm %s · %s · %s\n", state.RunID, state.Status, state.Goal)
	ids := make([]string, 0, len(state.Nodes))
	for id := range state.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := state.Nodes[id]
		errPart := ""
		if n.Error != "" {
			errPart = " 原因=" + n.Error
		}
		fmt.Printf("  - %s: %s%s\n", id, n.Status, errPart)
	}
}
