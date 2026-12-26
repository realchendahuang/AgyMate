package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

var (
	newFleetCollectorFn = func() *dock.FleetCollector {
		return dock.NewFleetCollector("")
	}
	newFleetCLIBridgeFn = func() *dock.CLIBridge {
		return dock.NewCLIBridge("")
	}
)

func cmdFleet() *cobra.Command {
	var asJSON bool
	var dryRun bool

	root := &cobra.Command{
		Use:   "fleet",
		Short: "GeminiDock Fleet 遥测、Guardian 守护、侧栏 GC 与 Nightshift 维护控制面",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runFleetStatus(asJSON)
		},
	}
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	root.PersistentFlags().BoolVar(&dryRun, "dry-run", false, "仅预演维护操作，不实际修改")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "输出 GeminiDock Fleet 运行指标、活跃任务、工具链与 Guardian 状态",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runFleetStatus(asJSON)
		},
	}

	guardianCmd := &cobra.Command{
		Use:   "guardian [status|install|uninstall|mode|approve-all]",
		Short: "查看或管理 geminidock-guardian 自动审批守护",
		RunE: func(_ *cobra.Command, args []string) error {
			return runFleetGuardian(args, dryRun, asJSON)
		},
	}

	var maxAgeHours, keep int
	gcCmd := &cobra.Command{
		Use:   "gc",
		Short: "执行 GeminiDock 侧栏与状态垃圾回收 (geminidock gc)",
		RunE: func(_ *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			res, err := newFleetCLIBridgeFn().RunGC(ctx, maxAgeHours, keep, dryRun)
			return emitFleetCLIResult("gc", res, err, asJSON)
		},
	}
	gcCmd.Flags().IntVar(&maxAgeHours, "max-age-hours", 6, "清理早于多少小时的会话")
	gcCmd.Flags().IntVar(&keep, "keep", 15, "最少保留最近多少条会话")

	var recipe string
	nightshiftCmd := &cobra.Command{
		Use:   "nightshift [recipe]",
		Short: "查看 Nightshift 维护配方列表，或运行指定配方",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			targetRecipe := strings.TrimSpace(recipe)
			if targetRecipe == "" && len(args) > 0 {
				targetRecipe = strings.TrimSpace(args[0])
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			br := newFleetCLIBridgeFn()
			if targetRecipe == "" || strings.EqualFold(targetRecipe, "recipes") {
				recipes, err := br.NightshiftRecipes(ctx)
				if err != nil {
					if asJSON {
						printJSON(map[string]any{"ok": false, "error": err.Error()})
					}
					return err
				}
				if asJSON {
					printJSON(map[string]any{"ok": true, "recipes": recipes})
					return nil
				}
				fmt.Println("GeminiDock Nightshift 配方:")
				printJSON(recipes)
				return nil
			}
			res, err := br.NightshiftRun(ctx, targetRecipe, dryRun)
			return emitFleetCLIResult("nightshift:"+targetRecipe, res, err, asJSON)
		},
	}
	nightshiftCmd.Flags().StringVar(&recipe, "recipe", "", "要运行的 Nightshift 配方名（留空则列出配方）")

	root.AddCommand(statusCmd, guardianCmd, gcCmd, nightshiftCmd)
	return root
}

func runFleetStatus(asJSON bool) error {
	snap := newFleetCollectorFn().Collect(true, 15)
	if asJSON {
		printJSON(snap)
		return nil
	}
	fmt.Printf("GeminiDock Fleet · 状态目录: %s (可用=%v)\n", snap.StateDir, snap.Available)
	fmt.Printf("  活跃任务: %d | 24h 运行: %d (成功率 %.1f%% · 平均耗时 %.1fs · 回退 %d) | 7d 运行: %d\n",
		snap.ActiveCount, snap.TotalRuns24h, snap.SuccessRate, snap.AvgLatencySec, snap.FallbackCount, snap.TotalRuns7d)
	fmt.Printf("  模型分布 (24h): Helium=%d Neon=%d Carbon=%d\n",
		snap.ModelDistribution["Helium"], snap.ModelDistribution["Neon"], snap.ModelDistribution["Carbon"])
	if snap.Toolchain != nil {
		fmt.Printf("  CLI 工具链: installed=%v binDir=%s commands=%d\n",
			snap.Toolchain.Installed, firstStr(snap.Toolchain.BinDir, "-"), len(snap.Toolchain.Commands))
	}
	if snap.Guardian != nil {
		fmt.Printf("  Guardian: running=%v mode=%s launchAgent=%v (24h 审批 %d / 拦截 %d)\n",
			snap.Guardian.Running, firstStr(snap.Guardian.Mode, "-"),
			snap.Guardian.LaunchAgentInstalled, snap.Guardian.ApprovedCount, snap.Guardian.BlockedCount)
	}
	return nil
}

func runFleetGuardian(args []string, dryRun, asJSON bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	br := newFleetCLIBridgeFn()

	action := "status"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		action = strings.ToLower(strings.TrimSpace(args[0]))
	}

	switch action {
	case "status":
		snap := newFleetCollectorFn().Collect(true, 20)
		cliOut, cliErr := br.GuardianStatus(ctx)
		if asJSON {
			payload := map[string]any{
				"ok":       true,
				"guardian": snap.Guardian,
				"cli":      cliOut,
			}
			if cliErr != nil {
				payload["cli"] = nil
				payload["cliError"] = cliErr.Error()
			}
			printJSON(payload)
			return nil
		}
		g := snap.Guardian
		if g != nil {
			fmt.Printf("Guardian 状态: running=%v pid=%d mode=%s launchAgent=%v (24h 审批 %d / 拦截 %d)\n",
				g.Running, g.PID, firstStr(g.Mode, "-"), g.LaunchAgentInstalled, g.ApprovedCount, g.BlockedCount)
		} else {
			fmt.Println("Guardian 状态: 无本地文件快照")
		}
		if cliErr != nil {
			fmt.Printf("  CLI 实时探针降级: %v\n", cliErr)
		}
		return nil

	case "install":
		res, err := br.GuardianInstall(ctx, dryRun)
		return emitFleetCLIResult("guardian:install", res, err, asJSON)

	case "uninstall":
		res, err := br.GuardianUninstall(ctx, dryRun)
		return emitFleetCLIResult("guardian:uninstall", res, err, asJSON)

	case "approve-all":
		res, err := br.GuardianApproveAll(ctx, dryRun)
		return emitFleetCLIResult("guardian:approve-all", res, err, asJSON)

	case "mode":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("请指定 guardian 模式，例如: agymate fleet guardian mode balanced")
		}
		res, err := br.GuardianSetMode(ctx, strings.TrimSpace(args[1]))
		return emitFleetCLIResult("guardian:mode", res, err, asJSON)

	default:
		return fmt.Errorf("未知 guardian 子命令 %q（可选: status|install|uninstall|mode|approve-all）", action)
	}
}

func emitFleetCLIResult(label string, res dock.CLIActionResult, err error, asJSON bool) error {
	if asJSON {
		payload := map[string]any{
			"ok":     res.OK && err == nil,
			"result": res,
		}
		if err != nil {
			payload["error"] = err.Error()
		}
		printJSON(payload)
		return err
	}
	if err != nil {
		fmt.Printf("[%s] 失败 (exit=%d): %v\n", label, res.ExitCode, err)
		return err
	}
	fmt.Printf("[%s] 完成 (%dms): %s\n", label, res.DurationMs, res.Command)
	if out := strings.TrimSpace(res.Stdout); out != "" {
		fmt.Println(out)
	}
	return nil
}
