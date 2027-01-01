package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/hubclient"
)

func dockEngineConfigFromConfig(cfg config.Config) dock.EngineConfig {
	autoRestart := cfg.Dock.AutoRestart
	return dock.EngineConfig{
		StateDir:           cfg.Dock.StateDir,
		ParentRoots:        cfg.Dock.ParentRoots,
		MaxIdlePerMount:    cfg.Dock.MaxIdlePerMount,
		AutoRestart:        &autoRestart,
		OffloadMode:        cfg.Dock.OffloadMode,
		SlotOverflowPolicy: cfg.Dock.SlotOverflowPolicy,
		MaxRunning:         cfg.Dock.MaxRunning,
	}
}

func newDockEngineFromConfig(cfg config.Config) *dock.Engine {
	return dock.NewEngine(dockEngineConfigFromConfig(cfg))
}

func cmdDock() *cobra.Command {
	root := &cobra.Command{
		Use:   "dock",
		Short: "Gemini.app 后台子代理中枢（纯 Go 零 Python 原生调度 + 内嵌 Swift 辅助功能助手）",
		Long: "把 macOS 本机 /Applications/Gemini.app（任务模式）封装为纯后台、零弹窗的原生 CLI 与 stdio MCP 子代理。\n" +
			"支持复用会话池、两级公平派发锁、自动续跑、五段式质量门禁、草稿防丢重启与跨端通知。",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDockStatus(false, false, false)
		},
	}

	root.AddCommand(
		// 核心高频命令（agymate dock --help 首屏可见）
		cmdDockRun(),
		cmdDockMode(),
		cmdDockOn(),
		cmdDockOff(),
		cmdDockAuto(),
		cmdDockStatus(),
		cmdDockCheck(),
		cmdDockBatch(),
		cmdDockWatch(),
		cmdDockPeek(),
		cmdDockSteer(),
		cmdDockCancel(),
		cmdDockGC(),
		cmdDockPerf(),
		cmdDockChat(),
		cmdDockMedia(),
		cmdDockInstallShim(),
		cmdDockInstallShellMCP(),
		cmdDockGuardian(),
		cmdDockMCP(),
		cmdDockShellMCP(),
		cmdDockDebug(),

		// 底层调试与运维命令（默认隐藏，保持 100% 向后兼容，可通过 agymate dock debug 查阅）
		hideDockCmd(cmdDockDump()),
		hideDockCmd(cmdDockDismissBackup()),
		hideDockCmd(cmdDockConvActivity()),
		hideDockCmd(cmdDockConvHealth()),
		hideDockCmd(cmdDockPreparePool()),
		hideDockCmd(cmdDockPoolFree()),
		hideDockCmd(cmdDockPoolStatus()),
		hideDockCmd(cmdDockSetupRoots()),
		hideDockCmd(cmdDockConnectFolder()),
		hideDockCmd(cmdDockBuildHelper()),
		hideDockCmd(cmdDockRenameConv()),
		hideDockCmd(cmdDockReadModel()),
		hideDockCmd(cmdDockPrintMCPConfig()),
		hideDockCmd(cmdDockFollowup()),
		hideDockCmd(cmdDockStop()),
		hideDockCmd(cmdDockResume()),
		hideDockCmd(cmdDockBatches()),
		hideDockCmd(cmdDockList()),
		hideDockCmd(cmdDockResolveMount()),
	)
	return root
}

func hideDockCmd(cmd *cobra.Command) *cobra.Command {
	cmd.Hidden = true
	return cmd
}

func cmdDockDebug() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "debug",
		Short: "只读展示所有已隐藏的底层调试与运维子命令",
		RunE: func(cmd *cobra.Command, _ []string) error {
			parent := cmd.Parent()
			if parent == nil {
				return nil
			}
			type hiddenEntry struct {
				Name    string   `json:"name"`
				Aliases []string `json:"aliases,omitempty"`
				Short   string   `json:"short"`
			}
			var items []hiddenEntry
			for _, sub := range parent.Commands() {
				if !sub.Hidden {
					continue
				}
				items = append(items, hiddenEntry{
					Name:    sub.Name(),
					Aliases: sub.Aliases,
					Short:   sub.Short,
				})
			}
			sort.Slice(items, func(i, j int) bool {
				return items[i].Name < items[j].Name
			})
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(items)
			}
			fmt.Fprintf(out, "底层调试与运维命令（共 %d 条，均可直接运行）：\n\n", len(items))
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			for _, it := range items {
				name := it.Name
				if len(it.Aliases) > 0 {
					name += " (" + strings.Join(it.Aliases, ", ") + ")"
				}
				fmt.Fprintf(tw, "  agymate dock %s\t%s\n", name, it.Short)
			}
			_ = tw.Flush()
			fmt.Fprintln(out, "\n提示：上述命令在 `agymate dock --help` 中默认折叠以保持首屏精简，全部脚本与自动化调用 100% 向后兼容。")
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出隐藏命令列表")
	return cmd
}

func cmdDockRun() *cobra.Command {
	var (
		dir             string
		briefPath       string
		briefText       string
		prompt          string
		outPath         string
		outDir          string
		convID          string
		convTitle       string
		appTag          string
		line            string
		steerFile       string
		qualityGate     bool
		timeoutMin      float64
		pollSec         float64
		allowFolderMenu bool
		allowOpenPanel  bool
		compatProfile   string
		backend         string
		model           string
		mode            string
		tool            string
		notebook        string
		gem             string
		attachments     []string
		chatMode        bool
		newConv         bool
		onFull          string
		forceOffload    bool
		asJSON          bool
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "派发任务/对话/媒体给 Gemini.app（或传 --conv-id 追问），默认等待 result.md 末行 DONE",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := loadCfg()
			eng := newDockEngineFromConfig(cfg)
			if timeoutMin == 0 {
				if cfg.Dock.DefaultTimeoutMin > 0 {
					timeoutMin = cfg.Dock.DefaultTimeoutMin
				} else {
					timeoutMin = dock.DefaultTimeoutMin
				}
			}
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()

			mode = strings.ToLower(strings.TrimSpace(mode))
			if chatMode || mode == "chat" {
				res := eng.RunChat(ctx, dock.ChatOptions{
					Dir: dir, BriefPath: briefPath, BriefText: firstStr(briefText, prompt), OutPath: outPath,
					ConvID: convID, Model: model, Tool: tool, Notebook: notebook, Gem: gem,
					Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
				})
				if asJSON {
					writeJSON(out, res)
					if res.ExitCode != dock.ExitOK {
						return &exitCodeError{code: res.ExitCode, printed: true}
					}
					return nil
				}
				if res.ExitCode == dock.ExitOK {
					if res.OutPath != "" {
						fmt.Fprintln(out, res.OutPath)
					} else {
						fmt.Fprintln(out, res.ReplyText)
					}
					return nil
				}
				if res.Error != "" {
					fmt.Fprintf(errOut, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
				}
				return &exitCodeError{code: res.ExitCode, printed: true}
			}
			if mode == "image" || mode == "video" || mode == "music" {
				res := eng.RunMedia(ctx, dock.MediaOptions{
					Kind: mode, Prompt: firstStr(briefText, prompt), OutDir: outDir, Dir: dir,
					Model: model, Tool: tool, Notebook: notebook, Gem: gem,
					Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
				})
				if asJSON {
					writeJSON(out, res)
					if res.ExitCode != dock.ExitOK {
						return &exitCodeError{code: res.ExitCode, printed: true}
					}
					return nil
				}
				if res.ExitCode == dock.ExitOK {
					fmt.Fprintf(out, "media %s -> %s\n", mode, res.OutDir)
					for _, f := range res.Files {
						fmt.Fprintf(out, "  - %s\n", f)
					}
					return nil
				}
				if res.Error != "" {
					fmt.Fprintf(errOut, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
				}
				return &exitCodeError{code: res.ExitCode, printed: true}
			}

			res := eng.Run(ctx, dock.RunOptions{
				Dir:             dir,
				BriefPath:       briefPath,
				BriefText:       firstStr(briefText, prompt),
				ConvID:          convID,
				ConvTitle:       convTitle,
				AppTag:          appTag,
				Line:            line,
				SteerFile:       steerFile,
				QualityGate:     qualityGate,
				TimeoutMin:      timeoutMin,
				PollSec:         pollSec,
				AllowFolderMenu: allowFolderMenu,
				AllowOpenPanel:  allowOpenPanel,
				Backend:         backend,
				Profile:         compatProfile,
				Mode:            mode,
				Tool:            tool,
				Notebook:        notebook,
				Gem:             gem,
				Model:           model,
				Attachments:     attachments,
				NewConv:         newConv,
				OnFull:          onFull,
				ForceOffload:    forceOffload,
			})
			return renderDockRunResult(res, asJSON, out, errOut)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "目标项目文件夹绝对路径")
	cmd.Flags().StringVar(&briefPath, "brief", "", "任务书文件路径")
	cmd.Flags().StringVar(&briefText, "brief-text", "", "直接传入任务书正文内容（替代 --brief）")
	cmd.Flags().StringVar(&prompt, "prompt", "", "提示词（--brief-text 的别名）")
	cmd.Flags().StringVar(&outPath, "out", "", "chat 模式回复输出文件")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "media 模式输出目录")
	cmd.Flags().StringVar(&convID, "conv-id", "", "指定已有会话 ID（同一对话追问）")
	cmd.Flags().StringVar(&convTitle, "conv-title", "", "派发后将侧栏会话重命名为指定标题（≤28 字）")
	cmd.Flags().StringVar(&appTag, "app-tag", "", "运行目录对应的 4 位短编号")
	cmd.Flags().StringVar(&line, "line", "", "派活所属线名（未传 --conv-title 时自动拼标题）")
	cmd.Flags().StringVar(&steerFile, "steer-file", "", "中途插话信号文件路径")
	cmd.Flags().BoolVar(&qualityGate, "quality-gate", false, "启用五段式交回自检与最多 2 轮自动追问")
	cmd.Flags().Float64Var(&timeoutMin, "timeout", 0, "等待超时时间（分钟，默认 15）")
	cmd.Flags().Float64Var(&pollSec, "poll", dock.DefaultPollSec, "轮询 result.md 间隔秒数")
	cmd.Flags().BoolVar(&allowFolderMenu, "allow-folder-menu", false, "无空闲槽位时允许短暂弹文件夹菜单建槽")
	cmd.Flags().BoolVar(&allowOpenPanel, "allow-open-panel", false, "未连目录时允许回退系统文件选择框")
	cmd.Flags().StringVar(&compatProfile, "profile", "", "能力 Profile（code|research|ops|colab|creative|cloud-vm，控制工具路由与引导）")
	cmd.Flags().StringVar(&backend, "backend", "", "执行后端（auto|gemini-app|windows-uia|gemini-cli|claude|codex|api）")
	cmd.Flags().StringVar(&model, "model", "", "模型名（透传 helper --model）")
	cmd.Flags().StringVar(&mode, "mode", "", "task / chat / research / image / video / music")
	cmd.Flags().StringVar(&tool, "tool", "", "工具名（deep_research / canvas / image / video / music 等）")
	cmd.Flags().StringVar(&notebook, "notebook", "", "Gemini Notebook 名称")
	cmd.Flags().StringVar(&gem, "gem", "", "Gem 名称")
	cmd.Flags().StringArrayVar(&attachments, "attach", nil, "附件路径（可重复）")
	cmd.Flags().BoolVar(&chatMode, "chat", false, "轻量对话模式（等价于 --mode chat）")
	cmd.Flags().BoolVar(&newConv, "new-conv", false, "强制新建对话")
	cmd.Flags().StringVar(&onFull, "on-full", "", "槽位满载策略覆盖（fallback=立即回退原生 / queue=排队等待）")
	cmd.Flags().BoolVar(&forceOffload, "force-offload", false, "忽略 auto/off 下放开关强制下放给 Gemini.app")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockFollowup() *cobra.Command {
	var (
		dir        string
		convID     string
		briefPath  string
		text       string
		timeoutMin float64
	)
	cmd := &cobra.Command{
		Use:   "followup",
		Short: "在已有 Gemini.app 对话（--conv-id）中沿用上下文继续追问",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(convID) == "" || strings.TrimSpace(dir) == "" {
				fmt.Fprintln(os.Stderr, "错误：followup 必须指定 --conv-id 与 --dir")
				os.Exit(dock.ExitBadArgs)
			}
			cfg := loadCfg()
			eng := newDockEngineFromConfig(cfg)
			if timeoutMin <= 0 {
				timeoutMin = dock.DefaultTimeoutMin
			}
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			res := eng.Run(ctx, dock.RunOptions{
				Dir:        dir,
				ConvID:     convID,
				BriefPath:  briefPath,
				BriefText:  text,
				TimeoutMin: timeoutMin,
			})
			if res.ExitCode == dock.ExitOK {
				fmt.Println(res.ResultPath)
				return
			}
			fmt.Fprintf(os.Stderr, "追问失败（退出码 %d）：%s\n", res.ExitCode, res.Error)
			os.Exit(res.ExitCode)
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	cmd.Flags().StringVar(&dir, "dir", "", "项目文件夹路径")
	cmd.Flags().StringVar(&briefPath, "brief", "", "追问任务书文件")
	cmd.Flags().StringVar(&text, "text", "", "追问正文内容")
	cmd.Flags().Float64Var(&timeoutMin, "timeout", dock.DefaultTimeoutMin, "超时时间（分钟）")
	return cmd
}

func runDockStatus(showAll, asJSON, fleetMode bool) error {
	if fleetMode {
		return runDockFleetStatus(asJSON)
	}
	cfg := loadCfg()
	mgr := newDockManagerFromConfig(cfg)
	snap := mgr.Snapshot(context.Background(), false)
	if asJSON {
		printJSON(snap)
		return nil
	}
	fmt.Printf("AgyMate Dock · 状态目录: %s\n", snap.StateDir)
	if !snap.Platform.Supported {
		fmt.Printf("平台限制: %s\n", snap.Platform.UnsupportedMsg)
	} else {
		runText := "未运行"
		if snap.Platform.AppRunning {
			runText = fmt.Sprintf("运行中 (%s)", dock.FormatDuration(snap.Platform.AppUptimeSec))
		}
		fmt.Printf("Gemini.app: %s · 激活账号: %s · 内置助手: %s\n",
			runText,
			firstStr(snap.ActiveUserAlias, "(默认)"),
			boolWord(snap.Platform.HelperBuilt, "已编译", "未编译"))
	}
	fmt.Printf("槽位池: 总计 %d（空闲 %d / 运行 %d / 2h保留 %d / 异常 %d）\n",
		snap.Pool.Total, snap.Pool.Idle, snap.Pool.Busy, snap.Pool.Reserved, snap.Pool.Unhealthy)
	if snap.Health.Paused {
		reason := ""
		if snap.Health.Pause != nil {
			reason = snap.Health.Pause.Reason
		}
		fmt.Printf("⚠️  停工熔断生效中（原因：%s），运行 `agymate dock resume` 恢复。\n", reason)
	}
	if hints := formatDockStatusHints(snap, dock.LocalMCPBridgeAvailable(), dock.GuardianStatusSnapshot()); len(hints) > 0 {
		fmt.Println("\n建议与一键自愈：")
		for _, h := range hints {
			fmt.Printf("  → %s\n", h)
		}
	}
	if len(snap.QueuedTasks) > 0 {
		fmt.Printf("\n排队任务（%d）：\n", len(snap.QueuedTasks))
		for i, st := range snap.QueuedTasks {
			tLabel := time.Unix(int64(st.QueuedAt), 0).Format("15:04:05")
			fmt.Printf("  #%d · %s · [%s] %s\n", i+1, tLabel, st.TaskID, st.Dir)
		}
	}
	if len(snap.RunningTasks) > 0 {
		fmt.Printf("\n正在运行的任务（%d）：\n", len(snap.RunningTasks))
		now := float64(time.Now().Unix())
		for _, st := range snap.RunningTasks {
			startTS := st.DispatchedAt
			if startTS <= 0 {
				startTS = st.StartedTS
			}
			el := dock.FormatDuration(now - startTS)
			done, detail := dock.CheckResultDone(st.ResultPath)
			stateNote := detail
			if done {
				stateNote = "已完成"
			}
			fmt.Printf("  - [%s] PID=%d 状态=%s(%s) 会话=%s 已跑=%s 超时=%.0fm\n",
				st.TaskID, st.PID, st.Status, st.AppState, st.ConvID, el, st.TimeoutMin)
			fmt.Printf("    目录: %s | 结果: %s (%s)\n", st.Dir, st.ResultPath, stateNote)
		}
	} else {
		fmt.Println("\n当前没有正在运行的任务。")
	}

	recent := snap.RecentTasks
	if !showAll && len(recent) > 8 {
		recent = recent[:8]
	}
	if len(recent) > 0 {
		fmt.Printf("\n最近任务记录（显示 %d / %d 条）：\n", len(recent), len(snap.RecentTasks))
		for _, st := range recent {
			dur := "-"
			if st.ElapsedSec != nil {
				dur = dock.FormatDuration(*st.ElapsedSec)
			}
			errPart := ""
			if st.Error != "" {
				errPart = " 原因=" + st.Error
			}
			fmt.Printf("  - [%s] 状态=%s 耗时=%s 会话=%s 目录=%s%s\n",
				st.TaskID, st.Status, dur, firstStr(st.ConvID, "-"), st.Dir, errPart)
		}
	}
	return nil
}

func cmdDockStatus() *cobra.Command {
	var showAll, asJSON, fleetMode bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "查看当前排队、运行中及最近任务与槽位池状态",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runDockStatus(showAll, asJSON, fleetMode)
		},
	}
	cmd.Flags().BoolVar(&showAll, "all", false, "显示全部历史任务记录")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	cmd.Flags().BoolVar(&fleetMode, "fleet", false, "以 Fleet 遥测格式显示原生 Dock 任务与统计")
	cmd.Flags().Int("hours", 24, "时间窗口（当前固定 24h/7d）")
	return cmd
}

func cmdDockPeek() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "peek <task_id>",
		Short: "查看单个任务的 state 与 result.md 预览",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			mgr := newDockManagerFromConfig(loadCfg())
			taskID := strings.TrimSpace(args[0])
			if err := dock.ValidateTaskID(taskID); err != nil {
				return err
			}
			art, err := mgr.ReadTaskArtifacts(taskID)
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(art)
				return nil
			}
			fmt.Printf("[%s] %s · %s\n", art.Task.TaskID, art.Task.Status, art.Task.Dir)
			if art.Task.Error != "" {
				fmt.Printf("error: %s\n", art.Task.Error)
			}
			if art.ResultText != "" {
				fmt.Println("--- result.md ---")
				fmt.Println(art.ResultText)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockPerf() *cobra.Command {
	var (
		hours  float64
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "perf",
		Short: "一键聚合诊断任务耗时分位、锁竞争、守护审批、MCP 工具占比与 Top-3 调优建议",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			rep := eng.PerfReport(dock.PerfOptions{Hours: hours})
			if asJSON {
				printJSON(rep)
				return nil
			}
			fmt.Print(dock.FormatPerfReport(rep))
			return nil
		},
	}
	cmd.Flags().Float64Var(&hours, "hours", 24, "统计时间窗口（小时；0 表示全部历史）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出完整性能诊断报告")
	return cmd
}

func cmdDockCheck() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "自检 macOS 辅助功能权限、Gemini.app 状态、激活账号与已连目录（首次自动编译内置 Swift 助手）",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			plat := dock.ProbePlatform("")
			code, resp := eng.Check(context.Background())
			shellMCPReady := dock.LocalMCPBridgeAvailable()
			guardianSnap := dock.GuardianStatusSnapshot()
			if asJSON {
				printJSON(resp)
				if code != 0 || !resp.OK {
					os.Exit(maxExit(code, 1))
				}
				return
			}
			if code == 0 && resp.OK {
				fmt.Println(firstStr(resp.Message, "状态正常"))
				fmt.Println("  辅助功能权限: 已授权")
				runStr := "已安装（未运行，派活时将纯后台启动）"
				if resp.GeminiRunning != nil && *resp.GeminiRunning {
					runStr = "运行中"
				}
				fmt.Printf("  Gemini.app: %s\n", runStr)
				if resp.ActiveUserAlias != "" {
					fmt.Printf("  当前账号: %s\n", resp.ActiveUserAlias)
				}
				if det, ok := dock.DetectRegisteredLocalShellMCP(); ok {
					fmt.Printf("  本地终端 MCP: 已绑定 %s (%s)\n", det.ServerName, det.ToolName)
				} else if shellMCPReady {
					fmt.Println("  本地终端 MCP: 入口脚本已生成（请在 Gemini.app 本地 MCP 确认启用）")
				} else {
					fmt.Println("  本地终端 MCP: 未安装/未绑定")
				}
				fmt.Printf("  已连接目录数: %d\n", len(resp.ConnectedFolders))
				for _, f := range resp.ConnectedFolders {
					fmt.Printf("    - %s\n", f)
				}
				printAvailableBackends(eng)
				if hints := formatDockCheckRemediation(plat, code, resp, shellMCPReady, guardianSnap); len(hints) > 0 {
					fmt.Println("\n建议与一键自愈：")
					for _, h := range hints {
						fmt.Printf("  → %s\n", h)
					}
				}
				return
			}
			fmt.Fprintf(os.Stderr, "检查未通过（退出码 %d）：%s\n", code, firstStr(resp.Error, "未知错误"))
			printAvailableBackends(eng)
			if hints := formatDockCheckRemediation(plat, code, resp, shellMCPReady, guardianSnap); len(hints) > 0 {
				fmt.Fprintln(os.Stderr, "\n一键修复指引：")
				for _, h := range hints {
					fmt.Fprintf(os.Stderr, "  → %s\n", h)
				}
			}
			os.Exit(maxExit(code, 1))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func printAvailableBackends(eng *dock.Engine) {
	backends := dock.ProbeBackends(eng)
	if len(backends) == 0 {
		return
	}
	fmt.Println("\n本机可用执行后端（--backend）：")
	for _, b := range backends {
		mark := "✗"
		if b.Available {
			mark = "✓"
		}
		fmt.Printf("  %s %-12s [%s] %s\n", mark, b.Name, b.Kind, b.Detail)
	}
}

func formatDockCheckRemediation(plat dock.PlatformInfo, code int, resp dock.HelperResponse, shellMCPReady bool, guardian *dock.FleetGuardianSnapshot) []string {
	var hints []string
	errLower := strings.ToLower(resp.Error + " " + resp.Message)

	if !plat.Supported {
		if plat.UnsupportedMsg != "" {
			hints = append(hints, plat.UnsupportedMsg)
		}
		hints = append(hints, "跨平台无头执行可直接指定 --backend gemini-cli / claude / codex / api（无需桌面 App）")
		return hints
	}

	if plat.GOOS == "windows" {
		if code != 0 || !resp.OK {
			if !plat.AppInstalled {
				hints = append(hints, "未检测到 Windows 官方 Gemini 桌面 App：安装后重跑 agymate dock check，或直接用 --backend gemini-cli|claude|codex|api 无头运行")
			}
			hints = append(hints, "若 Gemini 已打开但控件匹配异常，执行 agymate dock dump --json 导出 UIA 控件树，并写入 ~/.config/agymate/win_uia_selectors.json 热校准选择器")
			return hints
		}
	}

	if code != 0 || !resp.OK {
		if plat.SwiftcPath == "" || strings.Contains(errLower, "swiftc") || strings.Contains(errLower, "xcode-select") {
			hints = append(hints, "缺少 Xcode Command Line Tools，一键安装并重试：xcode-select --install && agymate dock check")
		}
		if !plat.AppInstalled || strings.Contains(errLower, "gemini.app") && strings.Contains(errLower, "未安装") {
			hints = append(hints, "未检测到 /Applications/Gemini.app，请先安装 macOS 官方 Gemini 客户端（Apple Silicon macOS 15+）后再运行：agymate dock check")
		}
		if (resp.Trusted != nil && !*resp.Trusted) || strings.Contains(errLower, "辅助功能") || strings.Contains(errLower, "accessibility") || strings.Contains(errLower, "tcc") {
			hints = append(hints, "缺少 macOS 辅助功能权限：执行 open \"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility\"，勾选当前终端及 ~/.local/share/agymate/dock/gemini-ax-helper 后重跑：agymate dock check")
		}
		if len(hints) == 0 {
			hints = append(hints, "可先重建内置助手并复查：agymate dock build-helper && agymate dock check")
		}
		return hints
	}

	if len(resp.ConnectedFolders) == 0 {
		hints = append(hints, "尚未连接任何父目录（派活可能触发选框），一键预连常用目录：agymate dock setup-roots（或 agymate dock connect-folder --dir ~/Projects）")
	}
	if !shellMCPReady {
		hints = append(hints, "未启用 gemini-shell-mcp 零弹窗高速终端通道，一键生成入口：agymate dock install-shell-mcp")
	}
	if guardian != nil && guardian.FailClosed {
		hints = append(hints, fmt.Sprintf("Guardian 审批策略异常（已安全降级为 pause：%s），一键重建：agymate dock guardian policy init", firstStr(guardian.PolicyError, "策略无效")))
	}
	return hints
}

func formatDockStatusHints(snap dock.Snapshot, shellMCPReady bool, guardian *dock.FleetGuardianSnapshot) []string {
	var hints []string
	if !snap.Platform.Supported {
		return hints
	}
	if !snap.Platform.AppInstalled {
		hints = append(hints, "未检测到 /Applications/Gemini.app，安装后运行：agymate dock check")
		return hints
	}
	if !snap.Platform.HelperBuilt {
		if snap.Platform.SwiftcPath == "" {
			hints = append(hints, "缺少 swiftc（Xcode CLT），一键安装并编译助手：xcode-select --install && agymate dock check")
		} else {
			hints = append(hints, "内置助手尚未编译，一键初始化与自检：agymate dock build-helper && agymate dock check")
		}
	}
	if !shellMCPReady {
		hints = append(hints, "未配置 gemini-shell-mcp 本地终端通道，一键安装：agymate dock install-shell-mcp")
	}
	if snap.Platform.HelperBuilt && snap.Pool.Total == 0 {
		hints = append(hints, "会话复用池为空，可一键预连目录并预热槽位：agymate dock setup-roots && agymate dock prepare-pool --dir ~/Projects --count 2")
	}
	if guardian != nil && guardian.FailClosed {
		hints = append(hints, "Guardian 审批策略异常（已降级 pause），一键修复：agymate dock guardian policy init")
	}
	return hints
}

func cmdDockBuildHelper() *cobra.Command {
	return &cobra.Command{
		Use:   "build-helper",
		Short: "手动编译/校验内嵌的 macOS 原生 Swift 辅助功能助手 gemini-ax-helper",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			p, err := eng.EnsureHelperBinary()
			if err != nil {
				return err
			}
			fmt.Printf("内置 gemini-ax-helper 已就绪：%s\n", p)
			return nil
		},
	}
}

func cmdDockPreparePool() *cobra.Command {
	var dir string
	var count int
	cmd := &cobra.Command{
		Use:   "prepare-pool",
		Short: "为已连接父目录预建可复用的零弹窗任务会话槽位",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(dir) == "" {
				fmt.Fprintln(os.Stderr, "错误：prepare-pool 必须指定 --dir <父目录>")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			code, created, err := eng.PreparePool(context.Background(), dir, count)
			for i, item := range created {
				suffix := ""
				if !item.SlotIdleReady {
					suffix = "（提示：初始化回复稍慢，建议稍等几秒再派活）"
				}
				fmt.Printf("[agymate-dock] 槽位 %d/%d 就绪：conv=%s mount=%s%s\n", i+1, count, item.ConvID, item.MountDir, suffix)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "预建槽位失败（退出码 %d）：%v\n", code, err)
				os.Exit(maxExit(code, dock.ExitMountOrPoolFailed))
			}
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "已连接的父目录路径")
	cmd.Flags().IntVar(&count, "count", 2, "预建槽位数（推荐 2-3）")
	return cmd
}

func cmdDockPoolStatus() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "pool-status",
		Short: "查看复用会话池中所有槽位详情",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			pool := eng.LoadPool()
			if dock.ReapDeadPoolLeases(pool) {
				_ = eng.SavePool(pool)
			}
			sum := eng.BuildPoolSummary(time.Now())
			if asJSON {
				printJSON(sum)
				return nil
			}
			if sum.Total == 0 {
				fmt.Println("当前会话复用池为空（首次派活会自动发现已挂载会话，或运行 `agymate dock prepare-pool --dir <父目录> --count 2` 预建）。")
				return nil
			}
			fmt.Printf("会话复用池（共 %d 个槽位：空闲 %d / 运行 %d / 保留 %d / 异常 %d）：\n",
				sum.Total, sum.Idle, sum.Busy, sum.Reserved, sum.Unhealthy)
			for _, s := range sum.Slots {
				extra := ""
				if s.ReservedLeftS > 0 {
					extra = fmt.Sprintf(" | 保留剩余=%s", dock.FormatDuration(float64(s.ReservedLeftS)))
				}
				fmt.Printf("  - %s | 挂载=%s | 状态=%s | PID=%d | 轮数=%d%s\n",
					s.ConvID, s.MountDir, s.Status, s.BusyPID, s.Turns, extra)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockPoolFree() *cobra.Command {
	var dir string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "pool-free",
		Short: "只读检查目标目录所在挂载父目录是否有空闲可复用槽位",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(dir) == "" {
				fmt.Fprintln(os.Stderr, "错误：pool-free 必须指定 --dir <项目目录>")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			code, rep := eng.PoolFree(context.Background(), dir)
			if asJSON {
				printJSON(rep)
			} else {
				mountStr := rep.MountDir
				if mountStr == "" {
					mountStr = "(未连接)"
				}
				fmt.Printf("idle=%d busy=%d total=%d mount=%s target=%s\n",
					rep.FreeCount, rep.BusyCount, rep.TotalForMount, mountStr, rep.TargetDir)
			}
			if code != 0 {
				os.Exit(code)
			}
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "目标项目目录")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockResolveMount() *cobra.Command {
	var dir string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "resolve-mount",
		Short: "只读解析目标目录命中的最深 Gemini.app 已连接父目录",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(dir) == "" {
				fmt.Fprintln(os.Stderr, "错误：resolve-mount 必须指定 --dir <项目目录>")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			code, resp := eng.ResolveMount(context.Background(), dir)
			if asJSON {
				printJSON(resp)
				if code != 0 {
					os.Exit(code)
				}
				return
			}
			if !resp.OK {
				fmt.Fprintf(os.Stderr, "解析失败（退出码 %d）：%s\n", code, firstStr(resp.Error, "未知错误"))
				os.Exit(maxExit(code, 1))
			}
			if resp.ActiveUserAlias != "" {
				fmt.Printf("当前账号: %s\n", resp.ActiveUserAlias)
			}
			fmt.Printf("目标目录: %s\n", firstStr(resp.TargetDir, dock.CanonicalPath(dir)))
			fmt.Printf("匹配方式: %s\n", firstStr(resp.FolderMode, "unconnected"))
			fmt.Printf("挂载目录: %s\n", firstStr(resp.MountDir, "（无，需先预连父目录）"))
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "目标项目目录")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockConnectFolder() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "connect-folder",
		Short: "在 Gemini.app 中连接一个父目录",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(dir) == "" {
				fmt.Fprintln(os.Stderr, "错误：connect-folder 必须指定 --dir <父目录>")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			code, resp := eng.ConnectFolder(context.Background(), dir)
			if code == 0 && resp.OK {
				fmt.Printf("[agymate-dock] %s (mode=%s, 前台=%.2fs)\n",
					firstStr(resp.Message, "连接完成"), resp.FolderMode, resp.ForegroundSec)
				return
			}
			fmt.Fprintf(os.Stderr, "连接失败（退出码 %d）：%s\n", code, firstStr(resp.Error, "未知错误"))
			os.Exit(maxExit(code, dock.ExitMountOrPoolFailed))
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "父目录路径")
	return cmd
}

func cmdDockSetupRoots() *cobra.Command {
	return &cobra.Command{
		Use:   "setup-roots [父目录 ...]",
		Short: "批量预连推荐父目录（默认 ~/work 与 ~/Projects）",
		Run: func(_ *cobra.Command, args []string) {
			eng := newDockEngineFromConfig(loadCfg())
			code, results := eng.SetupRoots(context.Background(), args)
			for _, r := range results {
				if r.OK {
					fmt.Printf("[agymate-dock] 父目录就绪：%s (mode=%s, 前台=%.2fs)\n", r.MountDir, r.FolderMode, r.ForegroundSec)
				} else {
					fmt.Fprintf(os.Stderr, "[agymate-dock] 连接失败：%s\n", r.Error)
				}
			}
			if code != 0 {
				os.Exit(code)
			}
		},
	}
}

func cmdDockStop() *cobra.Command {
	var convID string
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "停止正在运行的 Gemini.app 任务会话",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(convID) == "" {
				fmt.Fprintln(os.Stderr, "错误：stop 必须指定 --conv-id <会话ID>")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			if eng.StopActiveConversation(context.Background(), convID) {
				fmt.Printf("已停止会话：%s\n", convID)
				return
			}
			os.Exit(1)
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	return cmd
}

func cmdDockSteer() *cobra.Command {
	var convID, dir, text, task, msg string
	cmd := &cobra.Command{
		Use:   "steer",
		Short: "中途打断运行中的会话/任务并发送新指令",
		Run: func(_ *cobra.Command, _ []string) {
			ctx := context.Background()
			if strings.TrimSpace(task) != "" {
				message := firstStr(msg, text)
				if strings.TrimSpace(message) == "" {
					fmt.Fprintln(os.Stderr, "错误：steer --task 需要 --msg 或 --text")
					os.Exit(dock.ExitBadArgs)
				}
				mgr := newDockManagerFromConfig(loadCfg())
				if err := mgr.SteerTask(ctx, task, convID, message); err != nil {
					fmt.Fprintf(os.Stderr, "中途插话失败：%v\n", err)
					os.Exit(dock.ExitSendFailed)
				}
				fmt.Printf("已向任务 %s 发送插话指令。\n", task)
				return
			}
			if strings.TrimSpace(convID) == "" || strings.TrimSpace(text) == "" {
				fmt.Fprintln(os.Stderr, "错误：steer 需要 --conv-id 与 --text（或 --task 与 --msg）")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			mount := dock.CanonicalPath(dir)
			ok, errMsg, _ := eng.SteerConvLocked(ctx, convID, mount, text)
			if !ok {
				fmt.Fprintf(os.Stderr, "中途插话失败：%s\n", errMsg)
				os.Exit(dock.ExitSendFailed)
			}
			fmt.Printf("已向会话 %s 发送插话指令。\n", convID)
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	cmd.Flags().StringVar(&dir, "dir", ".", "项目或挂载目录")
	cmd.Flags().StringVar(&text, "text", "", "插话指令正文")
	cmd.Flags().StringVar(&task, "task", "", "目标任务 ID（兼容 GeminiDock steer）")
	cmd.Flags().StringVar(&msg, "msg", "", "插话指令正文（--text 的别名）")
	return cmd
}

func cmdDockResume() *cobra.Command {
	return &cobra.Command{
		Use:   "resume",
		Short: "解除连续失败触发的停工熔断开关并重置失败计数",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			if err := eng.ClearPause(); err != nil {
				return err
			}
			fmt.Println("已解除 GeminiDock 停工熔断，恢复正常派发。")
			return nil
		},
	}
}

func cmdDockConvHealth() *cobra.Command {
	var convID string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "conv-health",
		Short: "检查指定 conv-id 是否空闲健康可用于追问",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			healthy, code, msg, data := eng.ConvHealth(context.Background(), convID)
			if asJSON {
				printJSON(map[string]any{
					"ok":      healthy,
					"code":    code,
					"conv_id": convID,
					"message": msg,
					"status":  data,
				})
			} else if !healthy {
				fmt.Fprintf(os.Stderr, "错误：%s\n", msg)
			} else {
				fmt.Printf("会话 %s 健康空闲，可用于追问。\n", convID)
			}
			if !healthy {
				os.Exit(maxExit(code, dock.ExitConvUnhealthy))
			}
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockConvActivity() *cobra.Command {
	var convID string
	cmd := &cobra.Command{
		Use:   "conv-activity",
		Short: "轻量查询会话当前在侧边栏的活动状态",
		Run: func(_ *cobra.Command, _ []string) {
			if strings.TrimSpace(convID) == "" {
				fmt.Fprintln(os.Stderr, "错误：conv-activity 需要 --conv-id")
				os.Exit(dock.ExitBadArgs)
			}
			eng := newDockEngineFromConfig(loadCfg())
			ok, data := eng.TryCheckConvStatus(context.Background(), convID, false)
			printJSON(data)
			if !ok {
				os.Exit(1)
			}
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	return cmd
}

func cmdDockRenameConv() *cobra.Command {
	var convID, title string
	cmd := &cobra.Command{
		Use:   "rename-conv",
		Short: "重命名 Gemini.app 侧栏会话标题（≤28 字）",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			code, resp := eng.RenameConv(context.Background(), convID, title)
			printJSON(resp)
			if code != 0 || !resp.OK {
				os.Exit(maxExit(code, dock.ExitSendFailed))
			}
		},
	}
	cmd.Flags().StringVar(&convID, "conv-id", "", "目标会话 ID")
	cmd.Flags().StringVar(&title, "title", "", "新标题（≤28 字）")
	return cmd
}

func cmdDockReadModel() *cobra.Command {
	return &cobra.Command{
		Use:   "read-model",
		Short: "只读探测 Gemini.app 当前模型/思考档位控件",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			readable, tier, msg := eng.ProbeModelTier(context.Background())
			printJSON(map[string]any{
				"model_readable": readable,
				"model_tier":     tier,
				"message":        msg,
			})
			if !readable {
				os.Exit(1)
			}
		},
	}
}

func cmdDockDismissBackup() *cobra.Command {
	return &cobra.Command{
		Use:     "dismiss-backup-prompt",
		Aliases: []string{"dismiss-backup"},
		Short:   "后台检查并点击 Gemini.app 备份上限提示卡片的「继续」",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			_, resp := eng.DismissBackupPrompt(context.Background(), false)
			printJSON(resp)
			if !resp.OK {
				os.Exit(maxExit(resp.Code, 1))
			}
		},
	}
}

func cmdDockDump() *cobra.Command {
	return &cobra.Command{
		Use:   "dump",
		Short: "输出 Gemini.app 主窗口辅助功能树诊断快照",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			code, out, err := eng.Dump(context.Background())
			if out != "" {
				fmt.Print(out)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			if code != 0 {
				os.Exit(code)
			}
		},
	}
}

func cmdDockMCP() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "启动纯 Go 零依赖 stdio MCP Server（dispatch / followup / status / pool_status / resolve_mount / batch / watch / cancel / batches）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			eng := newDockEngineFromConfig(cfg)
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			srv := dock.NewMCPServer(eng)
			return srv.ServeStdio(ctx)
		},
	}
}

func cmdDockPrintMCPConfig() *cobra.Command {
	return &cobra.Command{
		Use:   "print-mcp-config",
		Short: "打印各宿主 Agent（Antigravity / Codex / Claude Code / Cursor）接入纯 Go MCP 的配置片段",
		Run: func(_ *cobra.Command, _ []string) {
			binPath := config.ResolveCLIBinary("", "")
			snippet := map[string]any{
				"mcpServers": map[string]any{
					"gemini-app": map[string]any{
						"command": binPath,
						"args":    []string{"dock", "mcp"},
					},
				},
			}
			raw, _ := json.MarshalIndent(snippet, "", "  ")
			fmt.Println("# Antigravity (~/.gemini/config/mcp_config.json) / Cursor (~/.cursor/mcp.json):")
			fmt.Println(string(raw))
			fmt.Println()
			fmt.Println("# Codex (~/.codex/config.toml):")
			fmt.Printf("[mcp_servers.gemini-app]\ncommand = %q\nargs = [\"dock\", \"mcp\"]\n", binPath)
			fmt.Println()
			fmt.Println("# Claude Code:")
			fmt.Printf("claude mcp add -s user gemini-app -- %s dock mcp\n", binPath)
			fmt.Println()
			fmt.Println("提示：切勿把派活 Skill 放到 ~/.gemini/config/skills/（与 Gemini.app 共用会触发套娃），应放到 ~/.agents/skills/。")
		},
	}
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func boolWord(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func maxExit(code, fallback int) int {
	if code != 0 {
		return code
	}
	return fallback
}

var quitGeminiAppFn = dock.QuitGeminiApp

type dockModeStatus struct {
	OffloadMode        string `json:"offloadMode"`
	AppRunning         bool   `json:"appRunning"`
	SlotOverflowPolicy string `json:"slotOverflowPolicy"`
	MaxRunning         int    `json:"maxRunning"`
	SlotsRunning       int    `json:"slotsRunning"`
	SlotsAvailable     int    `json:"slotsAvailable"`
	EffectiveTarget    string `json:"effectiveTarget"`
	HubSynced          bool   `json:"hubSynced,omitempty"`
	AppQuit            bool   `json:"appQuit,omitempty"`
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func buildDockModeStatus(eng *dock.Engine) dockModeStatus {
	offloadMode := eng.OffloadMode()
	appRunning := eng.IsAppRunning()
	overflowPolicy := eng.SlotOverflowPolicy("")
	running, maxR, avail := eng.SlotCapacity()
	effectiveTarget := "native"
	if offloadMode == dock.OffloadModeOn || (offloadMode == dock.OffloadModeAuto && appRunning) {
		effectiveTarget = "gemini_app"
	}
	return dockModeStatus{
		OffloadMode:        offloadMode,
		AppRunning:         appRunning,
		SlotOverflowPolicy: overflowPolicy,
		MaxRunning:         maxR,
		SlotsRunning:       running,
		SlotsAvailable:     avail,
		EffectiveTarget:    effectiveTarget,
	}
}

func syncDockModeToHub(ctx context.Context, cfg config.Config) bool {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		return false
	}
	c := hubclient.NewWithOptions(hubclient.Options{
		ListenAddr: cfg.ListenAddr,
		Timeout:    1500 * time.Millisecond,
	})
	modePayload := map[string]any{
		"offloadMode":        cfg.Dock.OffloadMode,
		"slotOverflowPolicy": cfg.Dock.SlotOverflowPolicy,
		"maxRunning":         cfg.Dock.MaxRunning,
	}
	if err := c.PostJSON(ctx, "/api/dock/mode", modePayload, nil); err == nil {
		return true
	} else if _, isStatus := hubclient.IsStatusError(err); !isStatus {
		return false
	}
	cfgPayload := map[string]any{
		"dock": map[string]any{
			"enabled":            cfg.Dock.Enabled,
			"offloadMode":        cfg.Dock.OffloadMode,
			"slotOverflowPolicy": cfg.Dock.SlotOverflowPolicy,
			"maxRunning":         cfg.Dock.MaxRunning,
		},
	}
	return c.PutJSON(ctx, "/api/config", cfgPayload, nil) == nil
}

func runDockMode(cmd *cobra.Command, modeArg, overflowArg string, overflowSet bool, maxRunningArg int, maxRunningSet, quitApp, asJSON bool) error {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()

	normMode := ""
	if strings.TrimSpace(modeArg) != "" {
		switch strings.ToLower(strings.TrimSpace(modeArg)) {
		case dock.OffloadModeAuto, dock.OffloadModeOn, dock.OffloadModeOff:
			normMode = strings.ToLower(strings.TrimSpace(modeArg))
		default:
			return fmt.Errorf("无效的下放模式 %q，仅支持 auto | on | off", modeArg)
		}
	}

	normOverflow := ""
	if overflowSet {
		switch strings.ToLower(strings.TrimSpace(overflowArg)) {
		case dock.OverflowPolicyFallback, dock.OverflowPolicyQueue:
			normOverflow = strings.ToLower(strings.TrimSpace(overflowArg))
		default:
			return fmt.Errorf("无效的溢出策略 %q，仅支持 fallback | queue", overflowArg)
		}
	}

	if maxRunningSet {
		if maxRunningArg < 1 || maxRunningArg > dock.GeminiAppMaxRunningTasks {
			return fmt.Errorf("无效的 --max-running=%d，有效范围为 1..%d", maxRunningArg, dock.GeminiAppMaxRunningTasks)
		}
	}

	mutating := normMode != "" || overflowSet || maxRunningSet || quitApp
	var cfg config.Config
	var err error
	hubSynced := false
	appQuit := false

	if mutating {
		cfg, err = loadCfgStrict()
		if err != nil {
			return err
		}
		if normMode != "" {
			cfg.Dock.OffloadMode = normMode
			cfg.Dock.Enabled = normMode != config.DockOffloadOff
		}
		if overflowSet {
			cfg.Dock.SlotOverflowPolicy = normOverflow
		}
		if maxRunningSet {
			cfg.Dock.MaxRunning = maxRunningArg
		}
		if err := config.Save(cfg); err != nil {
			return fmt.Errorf("保存配置失败：%w", err)
		}
		if quitApp && cfg.Dock.OffloadMode == dock.OffloadModeOff {
			qctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			qerr := quitGeminiAppFn(qctx)
			cancel()
			if qerr != nil {
				fmt.Fprintf(errOut, "警告：温和退出 Gemini.app 失败：%v\n", qerr)
			} else {
				appQuit = true
			}
		}
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		hubSynced = syncDockModeToHub(sctx, cfg)
		cancel()
	} else {
		cfg = loadCfg()
	}

	eng := newDockEngineFromConfig(cfg)
	status := buildDockModeStatus(eng)
	status.HubSynced = hubSynced
	status.AppQuit = appQuit

	if asJSON {
		writeJSON(out, status)
		return nil
	}
	fmt.Fprintf(out, "offloadMode:        %s (effectiveTarget: %s)\n", status.OffloadMode, status.EffectiveTarget)
	fmt.Fprintf(out, "appRunning:         %v\n", status.AppRunning)
	fmt.Fprintf(out, "slotOverflowPolicy: %s\n", status.SlotOverflowPolicy)
	fmt.Fprintf(out, "slots:              %d/%d running (%d available)\n", status.SlotsRunning, status.MaxRunning, status.SlotsAvailable)
	if status.AppQuit {
		fmt.Fprintln(out, "appQuit:            已请求温和退出 Gemini.app")
	}
	if status.HubSynced {
		fmt.Fprintln(out, "hubSynced:          已热更新本地 Hub")
	}
	return nil
}

func cmdDockMode() *cobra.Command {
	var (
		overflow   string
		maxRunning int
		quitApp    bool
		asJSON     bool
	)
	cmd := &cobra.Command{
		Use:   "mode [auto|on|off]",
		Short: "查看或切换 Gemini.app 三态下放开关（auto|on|off）与满载溢出策略",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			modeArg := ""
			if len(args) == 1 {
				modeArg = args[0]
			}
			return runDockMode(
				cmd,
				modeArg,
				overflow,
				cmd.Flags().Changed("overflow"),
				maxRunning,
				cmd.Flags().Changed("max-running"),
				quitApp,
				asJSON,
			)
		},
	}
	cmd.Flags().StringVar(&overflow, "overflow", "", "槽位满载策略（fallback|queue）")
	cmd.Flags().IntVar(&maxRunning, "max-running", 0, "最大并行任务槽位数（1..15）")
	cmd.Flags().BoolVar(&quitApp, "quit-app", false, "设为 off 时温和退出运行中的 Gemini.app")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockOn() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "on",
		Short: "强制开启 Gemini.app 下放（等价于 dock mode on）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDockMode(cmd, dock.OffloadModeOn, "", false, 0, false, false, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockOff() *cobra.Command {
	var quitApp, asJSON bool
	cmd := &cobra.Command{
		Use:   "off",
		Short: "关闭 Gemini.app 下放并全部回退原生执行（等价于 dock mode off）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDockMode(cmd, dock.OffloadModeOff, "", false, 0, false, quitApp, asJSON)
		},
	}
	cmd.Flags().BoolVar(&quitApp, "quit-app", false, "同时温和退出运行中的 Gemini.app")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdDockAuto() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "auto",
		Short: "自动跟随 Gemini.app 运行状态决定是否下放（等价于 dock mode auto）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDockMode(cmd, dock.OffloadModeAuto, "", false, 0, false, false, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func renderDockRunResult(res dock.RunResult, asJSON bool, stdout, stderr io.Writer) error {
	if asJSON {
		writeJSON(stdout, res)
		if res.ExitCode != dock.ExitOK {
			return &exitCodeError{code: res.ExitCode, printed: true}
		}
		return nil
	}
	if res.ExitCode == dock.ExitOK {
		fmt.Fprintln(stdout, res.ResultPath)
		return nil
	}
	if res.ExitCode == dock.ExitOffloadDisabled || res.ExitCode == dock.ExitSlotsFull {
		if strings.TrimSpace(res.Error) != "" {
			fmt.Fprintln(stderr, res.Error)
		} else if res.ExitCode == dock.ExitOffloadDisabled {
			fmt.Fprintln(stderr, "[FALLBACK_TO_NATIVE] Gemini.app 下放未启用，请改用原生模式执行。")
		} else {
			fmt.Fprintf(stderr, "[FALLBACK_TO_NATIVE_SWARM] Gemini.app 槽位已满（%d/%d），请改用原生 /swarm 或 invoke_subagent。\n", res.SlotsRunning, res.SlotsMax)
		}
		return &exitCodeError{code: res.ExitCode, printed: true}
	}
	if res.Error != "" {
		fmt.Fprintf(stderr, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
	}
	return &exitCodeError{code: res.ExitCode, printed: true}
}

func renderDispatchBlockedError(be *dock.DispatchBlockedError, asJSON bool, stdout, stderr io.Writer) error {
	if be == nil {
		return nil
	}
	code := be.ExitCode
	if code == 0 {
		code = dock.ExitOffloadDisabled
	}
	if asJSON {
		writeJSON(stdout, be)
		return &exitCodeError{code: code, printed: true, err: be}
	}
	msg := strings.TrimSpace(be.Message)
	if msg == "" {
		msg = be.Error()
	}
	if msg != "" {
		fmt.Fprintln(stderr, msg)
	}
	if len(be.OverflowItems) > 0 {
		fmt.Fprintf(stderr, "overflow_items (%d): %s\n", len(be.OverflowItems), strings.Join(be.OverflowItems, ", "))
	}
	return &exitCodeError{code: code, printed: true, err: be}
}

func parseDispatchBlockedJSON(raw []byte) *dock.DispatchBlockedError {
	var direct dock.DispatchBlockedError
	if err := json.Unmarshal(raw, &direct); err == nil && (direct.ExitCode == dock.ExitOffloadDisabled || direct.ExitCode == dock.ExitSlotsFull) {
		return &direct
	}
	var wrapped struct {
		Blocked *dock.DispatchBlockedError `json:"blocked"`
		Error   *dock.DispatchBlockedError `json:"error"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil {
		if wrapped.Blocked != nil && (wrapped.Blocked.ExitCode == dock.ExitOffloadDisabled || wrapped.Blocked.ExitCode == dock.ExitSlotsFull) {
			return wrapped.Blocked
		}
		if wrapped.Error != nil && (wrapped.Error.ExitCode == dock.ExitOffloadDisabled || wrapped.Error.ExitCode == dock.ExitSlotsFull) {
			return wrapped.Error
		}
	}
	return nil
}
