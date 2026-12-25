package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func cmdLaunch() *cobra.Command {
	var useIDE bool
	var noCDP bool
	var restart bool
	var installApp bool
	var explicitInstance string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "launch [workspace]",
		Short: "以 CDP 增强模式启动官方 Antigravity 客户端（开启右上角悬浮窗 HUD）",
		Long: "启动官方 Antigravity（或 Antigravity IDE）客户端并附加 --remote-debugging-port=0，" +
			"在不修改官方安装包或破坏签名的前提下启用右上角悬浮窗（HUD）。" +
			"\n\nmacOS 用户也可运行 `agymate launch --install-app` 在 ~/Applications/ 创建 `Antigravity (AgyMate).app` 快捷启动器。",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg := loadCfg()
			if installApp {
				appPath, err := instances.EnsureMainAppLauncherStub(cfg)
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(map[string]any{
						"ok":      true,
						"appPath": appPath,
					})
					return nil
				}
				fmt.Printf("已创建 macOS 快捷启动器: %s\n", appPath)
				fmt.Println("提示：以后退出原客户端 (⌘Q) 后，直接从聚焦搜索/访达打开「Antigravity (AgyMate)」即可自动启用右上角悬浮窗。")
				return nil
			}

			ws := ""
			if len(args) > 0 {
				ws = strings.TrimSpace(args[0])
			}
			targetInst := strings.TrimSpace(explicitInstance)
			matchedBinding := ""
			if targetInst == "" && !useIDE && ws != "" {
				if boundID, matched, ok := cfg.ResolveWorkspaceBinding(ws); ok {
					targetInst = boundID
					matchedBinding = matched
					if !asJSON {
						fmt.Printf("工作区命中绑定（%s → %s），自动切换实例\n", matched, boundID)
					}
				}
			}
			enableCDP := !noCDP
			if targetInst != "" && targetInst != instances.KindMain && targetInst != instances.KindIDE {
				pid, err := instances.LaunchProfile(cfg, targetInst, ws, false)
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(map[string]any{
						"ok":             true,
						"target":         targetInst,
						"instanceId":     targetInst,
						"matchedBinding": matchedBinding,
						"pid":            pid,
					})
					return nil
				}
				fmt.Printf("已启动绑定实例 %s (PID %d)\n", targetInst, pid)
				return nil
			}
			if targetInst == instances.KindIDE {
				useIDE = true
			}
			var pid int
			var cdpReady bool
			var restarted bool
			var err error
			if restart && enableCDP {
				pid, restarted, err = instances.RestartMainAppWithCDP(cfg, useIDE, ws)
				cdpReady = err == nil
			} else {
				pid, cdpReady, err = instances.LaunchMainApp(cfg, useIDE, ws, enableCDP)
			}
			if err != nil {
				return err
			}

			// Check whether the local Hub is already running so the user knows automatic HUD sync will trigger.
			hubNotified := false
			if enableCDP {
				if resp, rerr := hubRequest(http.MethodGet, "http://"+cfg.ListenAddr+"/api/health", nil, 800*time.Millisecond); rerr == nil {
					hubNotified = resp.StatusCode == http.StatusOK
					resp.Body.Close()
				}
			}

			target := "Antigravity"
			if useIDE {
				target = "Antigravity IDE"
			}

			if asJSON {
				printJSON(map[string]any{
					"ok":          true,
					"target":      target,
					"pid":         pid,
					"restarted":   restarted,
					"cdpEnabled":  cdpReady,
					"windowHud":   cfg.CDP.Enabled && cfg.CDP.WindowHUD,
					"hubNotified": hubNotified,
				})
				return nil
			}

			if restarted {
				fmt.Printf("已优雅重启并启用 CDP：%s (PID %d)\n", target, pid)
			} else {
				fmt.Printf("已启动 %s (PID %d)\n", target, pid)
			}
			if cdpReady {
				if cfg.CDP.Enabled && cfg.CDP.WindowHUD {
					fmt.Printf("CDP 增强模式已开启：AgyMate Hub 将在窗口就绪后自动挂载悬浮窗(%s)。\n", cfg.CDP.HUDPosition)
				} else {
					fmt.Println("CDP 增强模式已开启（当前配置未启用窗口悬浮窗，可通过 `agymate config set cdp.windowHud true` 开启）。")
				}
				if !hubNotified {
					fmt.Println("提示：未检测到运行中的本地 Hub，请先运行 `agymate service install` 或 `agymate serve` 以便自动挂载悬浮窗。")
				}
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&useIDE, "ide", false, "启动 Antigravity IDE 客户端而非系统默认客户端")
	cmd.Flags().StringVar(&explicitInstance, "instance", "", "显式指定启动实例（main|ide|<profile>），跳过工作区自动绑定")
	cmd.Flags().BoolVar(&noCDP, "no-cdp", false, "不附加 --remote-debugging-port=0（以原版无 CDP 模式启动）")
	cmd.Flags().BoolVar(&restart, "restart", false, "若当前已在无 CDP 模式下运行，精准优雅退出该窗口并重新拉起以开启悬浮窗")
	cmd.Flags().BoolVar(&installApp, "install-app", false, "在 ~/Applications/ 创建 macOS 快捷启动器 `Antigravity (AgyMate).app`")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}
