package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

// newFleetCollectorFn is kept overridable for tests and legacy read-model merges.
var newFleetCollectorFn = func() *dock.FleetCollector {
	return dock.NewFleetCollector("")
}

func cmdFleet() *cobra.Command {
	var asJSON bool
	var dryRun bool

	root := &cobra.Command{
		Use:   "fleet",
		Short: "原生 Dock Fleet 遥测、Guardian、GC 与 Nightshift 维护控制面",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runFleetStatus(asJSON)
		},
	}
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	root.PersistentFlags().BoolVar(&dryRun, "dry-run", false, "仅预演维护操作，不实际修改")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "输出合并后的原生 + legacy Fleet 指标",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runFleetStatus(asJSON)
		},
	}

	guardianCmd := &cobra.Command{
		Use:   "guardian [status|install|uninstall|mode|approve-all]",
		Short: "查看或管理原生 guardian 审批守护",
		RunE: func(_ *cobra.Command, args []string) error {
			return runFleetGuardian(args, dryRun, asJSON)
		},
	}

	var maxAgeHours, keep int
	gcCmd := &cobra.Command{
		Use:   "gc",
		Short: "清理原生 Dock 旧任务/batch/日志",
		RunE: func(_ *cobra.Command, _ []string) error {
			mgr := newDockManagerFromConfig(loadCfg())
			res, err := mgr.Engine().GC(dock.GCOptions{MaxAgeHours: maxAgeHours, Keep: keep, DryRun: dryRun})
			if asJSON {
				printJSON(map[string]any{"ok": err == nil, "result": res, "error": errString(err)})
			} else if err == nil {
				fmt.Println(res.String())
			}
			return err
		},
	}
	gcCmd.Flags().IntVar(&maxAgeHours, "max-age-hours", 6, "清理早于多少小时的记录")
	gcCmd.Flags().IntVar(&keep, "keep", 15, "最少保留最近多少条")

	var recipe string
	nightshiftCmd := &cobra.Command{
		Use:   "nightshift [recipe]",
		Short: "查看原生 Nightshift 配方，或运行指定配方",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			targetRecipe := strings.TrimSpace(recipe)
			if targetRecipe == "" && len(args) > 0 {
				targetRecipe = strings.TrimSpace(args[0])
			}
			if targetRecipe == "" || strings.EqualFold(targetRecipe, "recipes") {
				if asJSON {
					printJSON(map[string]any{"ok": true, "recipes": dock.NightshiftRecipes})
				} else {
					for _, r := range dock.NightshiftRecipes {
						fmt.Printf("- %-18s %-28s %s\n", r.Name, r.Title, r.Description)
					}
				}
				return nil
			}
			mgr := newDockManagerFromConfig(loadCfg())
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
			defer cancel()
			res, err := mgr.RunNightshift(ctx, dock.NightshiftOptions{Recipe: targetRecipe, DryRun: dryRun})
			if asJSON {
				printJSON(map[string]any{"ok": err == nil, "result": res, "error": errString(err)})
			} else if err == nil {
				fmt.Printf("[%s] %s · %s\n", res.Recipe, res.Status, firstStr(res.ReportPath, res.Output))
			}
			return err
		},
	}
	nightshiftCmd.Flags().StringVar(&recipe, "recipe", "", "要运行的 Nightshift 配方名（留空则列出配方）")

	root.AddCommand(statusCmd, guardianCmd, gcCmd, nightshiftCmd)
	return root
}

func runFleetStatus(asJSON bool) error {
	mgr := newDockManagerFromConfig(loadCfg())
	native := dock.NativeSnapshotToFleet(mgr.Snapshot(context.Background(), false), time.Now())
	legacy := newFleetCollectorFn().Collect(true, 15)
	snap := dock.MergeFleetSnapshots(native, legacy)
	if asJSON {
		printJSON(snap)
		return nil
	}
	fmt.Printf("AgyMate Dock Fleet · native=%s · legacy=%s (available=%v)\n", firstStr(snap.NativeStateDir, "-"), firstStr(snap.LegacyStateDir, "-"), snap.Available)
	fmt.Printf("  活跃任务: %d | 24h 运行: %d (成功率 %.1f%% · 平均耗时 %.1fs · 回退 %d) | 7d 运行: %d\n",
		snap.ActiveCount, snap.TotalRuns24h, snap.SuccessRate, snap.AvgLatencySec, snap.FallbackCount, snap.TotalRuns7d)
	fmt.Printf("  模型分布 (24h): Helium=%d Neon=%d Carbon=%d\n",
		snap.ModelDistribution["Helium"], snap.ModelDistribution["Neon"], snap.ModelDistribution["Carbon"])
	if snap.Guardian != nil {
		fmt.Printf("  Guardian: running=%v mode=%s launchAgent=%v (24h 审批 %d / 拦截 %d)\n",
			snap.Guardian.Running, firstStr(snap.Guardian.Mode, "-"),
			snap.Guardian.LaunchAgentInstalled, snap.Guardian.ApprovedCount, snap.Guardian.BlockedCount)
	}
	return nil
}

func runFleetGuardian(args []string, dryRun, asJSON bool) error {
	action := "status"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		action = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch action {
	case "status":
		g := dock.GuardianStatusSnapshot()
		if asJSON {
			printJSON(map[string]any{"ok": true, "guardian": g})
			return nil
		}
		fmt.Printf("Guardian 状态: running=%v mode=%s launchAgent=%v (24h 审批 %d / 拦截 %d)\n",
			g.Running, firstStr(g.Mode, "-"), g.LaunchAgentInstalled, g.ApprovedCount, g.BlockedCount)
		return nil
	case "install":
		if dryRun {
			if asJSON {
				printJSON(map[string]any{"ok": true, "path": dock.GuardianPolicyPath(), "dryRun": true})
			} else {
				fmt.Println("[dry-run] would install guardian LaunchAgent")
			}
			return nil
		}
		path, err := dock.InstallGuardianLaunchAgent("4s", "managed")
		if asJSON {
			printJSON(map[string]any{"ok": err == nil, "path": path, "error": errString(err)})
		} else if err == nil {
			fmt.Println(path)
		}
		return err
	case "uninstall":
		if dryRun {
			fmt.Println("[dry-run] would uninstall guardian LaunchAgent")
			return nil
		}
		err := dock.UninstallGuardianLaunchAgent()
		if asJSON {
			printJSON(map[string]any{"ok": err == nil, "error": errString(err)})
		} else if err == nil {
			fmt.Println("guardian uninstalled")
		}
		return err
	case "approve-all":
		mgr := newDockManagerFromConfig(loadCfg())
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		data, err := mgr.Engine().ApproveAll(ctx, "managed", "", dryRun)
		if asJSON {
			printJSON(map[string]any{"ok": err == nil, "result": data, "error": errString(err)})
		} else if err == nil {
			fmt.Println(firstStr(strMapStr(data, "message"), "approve-all done"))
		}
		return err
	case "mode":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("请指定 guardian 模式：all 或 managed")
		}
		path, err := dock.SetGuardianMode(strings.TrimSpace(args[1]))
		if asJSON {
			printJSON(map[string]any{"ok": err == nil, "path": path, "error": errString(err)})
		} else if err == nil {
			fmt.Println(path)
		}
		return err
	default:
		return fmt.Errorf("未知 guardian 子命令 %q（可选: status|install|uninstall|mode|approve-all）", action)
	}
}
