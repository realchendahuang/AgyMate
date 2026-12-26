package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func newDockEngineFromConfig(cfg config.Config) *dock.Engine {
	autoRestart := cfg.Dock.AutoRestart
	return dock.NewEngine(dock.EngineConfig{
		StateDir:        cfg.Dock.StateDir,
		ParentRoots:     cfg.Dock.ParentRoots,
		MaxIdlePerMount: cfg.Dock.MaxIdlePerMount,
		AutoRestart:     &autoRestart,
	})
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
		cmdDockRun(),
		cmdDockFollowup(),
		cmdDockStatus(),
		cmdDockCheck(),
		cmdDockBuildHelper(),
		cmdDockPreparePool(),
		cmdDockPoolStatus(),
		cmdDockPoolFree(),
		cmdDockResolveMount(),
		cmdDockConnectFolder(),
		cmdDockSetupRoots(),
		cmdDockStop(),
		cmdDockSteer(),
		cmdDockResume(),
		cmdDockConvHealth(),
		cmdDockConvActivity(),
		cmdDockRenameConv(),
		cmdDockReadModel(),
		cmdDockBatch(),
		cmdDockWatch(),
		cmdDockCancel(),
		cmdDockBatches(),
		cmdDockDismissBackup(),
		cmdDockDump(),
		cmdDockMCP(),
		cmdDockPrintMCPConfig(),
		cmdDockInstallShim(),
		cmdDockMigrateLegacy(),
		cmdDockChat(),
		cmdDockMedia(),
		cmdDockResearch(),
		cmdDockList(),
		cmdDockGC(),
		cmdDockGuardian(),
		cmdDockPeek(),
	)
	return root
}

func cmdDockRun() *cobra.Command {
	var (
		dir              string
		briefPath        string
		briefText        string
		prompt           string
		outPath          string
		outDir           string
		convID           string
		convTitle        string
		appTag           string
		line             string
		steerFile        string
		qualityGate      bool
		timeoutMin       float64
		pollSec          float64
		allowFolderMenu  bool
		allowOpenPanel   bool
		compatTier       string
		compatProfile    string
		model            string
		mode             string
		tool             string
		notebook         string
		gem              string
		attachments      []string
		chatMode         bool
		newConv          bool
		asJSON           bool
		compact          bool
		reuseConv        bool
		compatLockNeon   bool
		compatNoFallback bool
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "派发任务/对话/媒体给 Gemini.app（或传 --conv-id 追问），默认等待 result.md 末行 DONE",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			eng := newDockEngineFromConfig(cfg)
			if timeoutMin == 0 {
				if cfg.Dock.DefaultTimeoutMin > 0 {
					timeoutMin = cfg.Dock.DefaultTimeoutMin
				} else {
					timeoutMin = dock.DefaultTimeoutMin
				}
			}
			if compatTier != "" || compatProfile != "" || compatLockNeon || compatNoFallback {
				fmt.Fprintln(os.Stderr, "提示：--tier/--profile/--lock-neon/--no-fallback 仅记录；模型选择请用 --model。")
			}
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			mode = strings.ToLower(strings.TrimSpace(mode))
			_ = compact
			_ = reuseConv
			if chatMode || mode == "chat" {
				res := eng.RunChat(ctx, dock.ChatOptions{
					Dir: dir, BriefPath: briefPath, BriefText: firstStr(briefText, prompt), OutPath: outPath,
					ConvID: convID, Model: model, Tool: tool, Notebook: notebook, Gem: gem,
					Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
				})
				if asJSON {
					printJSON(res)
					if res.ExitCode != dock.ExitOK {
						os.Exit(res.ExitCode)
					}
					return
				}
				if res.ExitCode == dock.ExitOK {
					if res.OutPath != "" {
						fmt.Println(res.OutPath)
					} else {
						fmt.Println(res.ReplyText)
					}
					return
				}
				if res.Error != "" {
					fmt.Fprintf(os.Stderr, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
				}
				os.Exit(res.ExitCode)
			}
			if mode == "image" || mode == "video" || mode == "music" {
				res := eng.RunMedia(ctx, dock.MediaOptions{
					Kind: mode, Prompt: firstStr(briefText, prompt), OutDir: outDir, Dir: dir,
					Model: model, Tool: tool, Notebook: notebook, Gem: gem,
					Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
				})
				if asJSON {
					printJSON(res)
					if res.ExitCode != dock.ExitOK {
						os.Exit(res.ExitCode)
					}
					return
				}
				if res.ExitCode == dock.ExitOK {
					fmt.Printf("media %s -> %s\n", mode, res.OutDir)
					for _, f := range res.Files {
						fmt.Printf("  - %s\n", f)
					}
					return
				}
				if res.Error != "" {
					fmt.Fprintf(os.Stderr, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
				}
				os.Exit(res.ExitCode)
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
				RequestedTier:   compatTier,
				Profile:         compatProfile,
				Mode:            mode,
				Tool:            tool,
				Notebook:        notebook,
				Gem:             gem,
				Model:           model,
				Attachments:     attachments,
				NewConv:         newConv,
			})
			if asJSON {
				printJSON(res)
				if res.ExitCode != dock.ExitOK {
					os.Exit(res.ExitCode)
				}
				return
			}
			if res.ExitCode == dock.ExitOK {
				fmt.Println(res.ResultPath)
				return
			}
			if res.Error != "" {
				fmt.Fprintf(os.Stderr, "错误（退出码 %d）：%s\n", res.ExitCode, res.Error)
			}
			os.Exit(res.ExitCode)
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
	cmd.Flags().StringVar(&compatTier, "tier", "", "兼容 GeminiDock：请求档位（记录，不自动切换）")
	cmd.Flags().StringVar(&compatProfile, "profile", "", "兼容 GeminiDock：能力 Profile（记录）")
	cmd.Flags().StringVar(&model, "model", "", "模型名（透传 helper --model）")
	cmd.Flags().StringVar(&mode, "mode", "", "task / chat / research / image / video / music")
	cmd.Flags().StringVar(&tool, "tool", "", "工具名（deep_research / canvas / image / video / music 等）")
	cmd.Flags().StringVar(&notebook, "notebook", "", "Gemini Notebook 名称")
	cmd.Flags().StringVar(&gem, "gem", "", "Gem 名称")
	cmd.Flags().StringArrayVar(&attachments, "attach", nil, "附件路径（可重复）")
	cmd.Flags().BoolVar(&chatMode, "chat", false, "轻量对话模式（等价于 --mode chat）")
	cmd.Flags().BoolVar(&newConv, "new-conv", false, "强制新建对话")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().BoolVar(&compact, "compact", false, "紧凑输出（兼容 GeminiDock，当前忽略）")
	cmd.Flags().BoolVar(&reuseConv, "reuse-conv", false, "兼容 GeminiDock：优先复用会话池（当前默认行为）")
	cmd.Flags().BoolVar(&compatLockNeon, "lock-neon", false, "兼容 GeminiDock：锁定 Neon（记录）")
	cmd.Flags().BoolVar(&compatNoFallback, "no-fallback", false, "兼容 GeminiDock：禁用降级（记录）")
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
	mgr := dock.NewManager(dock.EngineConfig{
		StateDir:        cfg.Dock.StateDir,
		ParentRoots:     cfg.Dock.ParentRoots,
		MaxIdlePerMount: cfg.Dock.MaxIdlePerMount,
	})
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
	cmd.Flags().BoolVar(&fleetMode, "fleet", false, "合并显示原生与遗留 GeminiDock 任务（迁移期）")
	cmd.Flags().Int("hours", 24, "兼容 GeminiDock fleet-status：时间窗口（当前固定 24h/7d）")
	cmd.Flags().Bool("live", false, "兼容 GeminiDock fleet-status：持续刷新（当前忽略）")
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

func cmdDockCheck() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "自检 macOS 辅助功能权限、Gemini.app 状态、激活账号与已连目录（首次自动编译内置 Swift 助手）",
		Run: func(_ *cobra.Command, _ []string) {
			eng := newDockEngineFromConfig(loadCfg())
			code, resp := eng.Check(context.Background())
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
				fmt.Printf("  已连接目录数: %d\n", len(resp.ConnectedFolders))
				for _, f := range resp.ConnectedFolders {
					fmt.Printf("    - %s\n", f)
				}
				return
			}
			fmt.Fprintf(os.Stderr, "检查未通过（退出码 %d）：%s\n", code, firstStr(resp.Error, "未知错误"))
			os.Exit(maxExit(code, 1))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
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
		Use:   "dismiss-backup-prompt",
		Short: "后台检查并点击 Gemini.app 备份上限提示卡片的「继续」",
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
