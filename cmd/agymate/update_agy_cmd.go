package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

var (
	cliUpdaterDiagnose = updater.Diagnose
	cliUpdaterFixPerms = updater.FixPermissions
	cliUpdaterApply    = updater.ApplyPendingUpdate
)

func cmdUpdateAgy() *cobra.Command {
	var (
		showStatus     bool
		fixPermissions bool
		applyUpdate    bool
		dryRun         bool
		relaunch       bool
		quitRunning    bool
		interactive    bool
		force          bool
		asJSON         bool
	)

	cmd := &cobra.Command{
		Use:   "update-agy",
		Short: "诊断 Antigravity.app 更新权限并安全应用 Squirrel 待安装更新包",
		RunE: func(_ *cobra.Command, _ []string) error {
			if dryRun && !applyUpdate {
				return fmt.Errorf("--dry-run 仅适用于 --apply")
			}
			if fixPermissions && applyUpdate {
				return fmt.Errorf("--fix-permissions 与 --apply 不能同时指定")
			}

			cfg := loadCfg()
			opts := updater.Options{}
			if p := strings.TrimSpace(config.ExpandPath(cfg.Paths.MainAppPath)); p != "" {
				opts.AppPath = p
			}

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			switch {
			case fixPermissions:
				res, err := cliUpdaterFixPerms(ctx, opts, interactive)
				if asJSON {
					payload := map[string]any{"ok": res.OK && err == nil, "result": res}
					if err != nil {
						payload["error"] = err.Error()
					}
					printJSON(payload)
					return err
				}
				printUpdaterActionResult(res)
				return err

			case applyUpdate:
				res, err := cliUpdaterApply(ctx, updater.ApplyOptions{
					Options:              opts,
					DryRun:               dryRun,
					QuitRunning:          quitRunning,
					Relaunch:             relaunch,
					AllowPrivilegePrompt: interactive,
					Force:                force,
				})
				if asJSON {
					payload := map[string]any{"ok": res.OK && err == nil, "result": res}
					if err != nil {
						payload["error"] = err.Error()
					}
					printJSON(payload)
					return err
				}
				printUpdaterActionResult(res)
				return err

			default:
				_ = showStatus
				st := cliUpdaterDiagnose(ctx, opts)
				if asJSON {
					printJSON(st)
					return nil
				}
				printUpdaterStatus(st)
				return nil
			}
		},
	}

	cmd.Flags().BoolVar(&showStatus, "status", false, "仅诊断并输出 Antigravity 更新状态（默认）")
	cmd.Flags().BoolVar(&fixPermissions, "fix-permissions", false, "修复 Antigravity.app 属主权限以解除自动更新阻塞")
	cmd.Flags().BoolVar(&applyUpdate, "apply", false, "校验并原子应用已下载的待安装更新包")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "仅预演 --apply 流程，不修改磁盘应用")
	cmd.Flags().BoolVar(&relaunch, "relaunch", true, "更新完成后自动重新启动 Antigravity")
	cmd.Flags().BoolVar(&quitRunning, "quit-running", true, "更新前优雅退出运行中的 Antigravity")
	cmd.Flags().BoolVar(&interactive, "interactive", true, "允许在属主不匹配时使用已验证的应用副本进行替换（无需后台提权）")
	cmd.Flags().BoolVar(&force, "force", false, "强制应用待安装更新包（忽略版本比较）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func printUpdaterStatus(st updater.Status) {
	fmt.Printf("Antigravity 更新诊断 / Updater Diagnostics\n")
	fmt.Printf("  应用路径 (App):      %s\n", st.AppPath)
	if !st.Supported {
		fmt.Printf("  状态 (State):        %s（仅支持 macOS）\n", st.State)
		return
	}
	if !st.AppExists {
		fmt.Printf("  状态 (State):        %s（未安装）\n", st.State)
		return
	}
	ver := st.InstalledVersion
	if ver == "" {
		ver = "unknown"
	}
	fmt.Printf("  当前版本 (Current):  %s\n", ver)
	fmt.Printf("  属主 (Owner):        %s (uid=%d) / 当前用户 %s (uid=%d)\n",
		firstStr(st.OwnerName, "-"), st.OwnerUID, firstStr(st.CurrentUser, "-"), st.CurrentUID)
	fmt.Printf("  状态 (State):        %s\n", st.State)
	if st.PendingExists {
		fmt.Printf("  待装版本 (Pending):  %s (%.1f MB, SHA-512 valid=%v)\n",
			firstStr(st.PendingVersion, "unknown"), float64(st.PendingSizeBytes)/(1024*1024), st.SHA512Valid)
	} else {
		fmt.Printf("  待装版本 (Pending):  无 (none)\n")
	}
	if len(st.Issues) > 0 {
		fmt.Printf("  发现问题 (Issues):\n")
		for _, iss := range st.Issues {
			fmt.Printf("    - [%s] %s\n", iss.Severity, iss.Summary)
			if iss.Hint != "" {
				fmt.Printf("      提示: %s\n", iss.Hint)
			}
		}
	}
	if st.FixCommand != "" {
		fmt.Printf("  修复命令 (Fix):      %s\n", st.FixCommand)
	}
	if st.PendingExists && st.UpdateAvailable && st.State == updater.StatePendingReady {
		fmt.Printf("  下一步 (Next):       agymate update-agy --apply\n")
	}
}

func printUpdaterActionResult(res updater.ActionResult) {
	statusWord := "成功 / OK"
	if !res.OK {
		statusWord = "失败 / FAILED"
	}
	modeSuffix := ""
	if res.DryRun {
		modeSuffix = " [DRY-RUN]"
	}
	fmt.Printf("[%s%s] %s: %s\n", res.Action, modeSuffix, statusWord, res.Summary)
	if res.PreviousVersion != "" || res.NewVersion != "" {
		fmt.Printf("  版本变更: %s -> %s\n", firstStr(res.PreviousVersion, "-"), firstStr(res.NewVersion, "-"))
	}
	for _, step := range res.Steps {
		fmt.Printf("  - %s\n", step)
	}
	if res.FixCommand != "" {
		fmt.Printf("  手动修复命令: %s\n", res.FixCommand)
	}
}
