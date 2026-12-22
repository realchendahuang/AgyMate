package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func copyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("clip")
	default:
		if p, err := exec.LookPath("wl-copy"); err == nil && p != "" {
			cmd = exec.Command(p)
		} else if p, err := exec.LookPath("xclip"); err == nil && p != "" {
			cmd = exec.Command(p, "-selection", "clipboard")
		} else if p, err := exec.LookPath("xsel"); err == nil && p != "" {
			cmd = exec.Command(p, "--clipboard", "--input")
		} else {
			return errors.New("未找到系统剪贴板工具（macOS pbcopy / Linux wl-copy, xclip, xsel / Windows clip）")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("写入剪贴板失败: %w (%s)", err, msg)
		}
		return fmt.Errorf("写入剪贴板失败: %w", err)
	}
	return nil
}

func resolveCWDWorkspace(explicit string, useCWD bool) (string, error) {
	if useCWD {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("获取当前工作目录失败: %w", err)
		}
		return filepath.Clean(wd), nil
	}
	ws := strings.TrimSpace(explicit)
	if ws == "" || ws == "all" {
		return "all", nil
	}
	if ws == "." || strings.HasPrefix(ws, "./") || strings.HasPrefix(ws, "../") || strings.HasPrefix(ws, "~/") || ws == "~" {
		exp := config.ExpandPath(ws)
		if abs, err := filepath.Abs(exp); err == nil {
			return filepath.Clean(abs), nil
		}
		return filepath.Clean(exp), nil
	}
	return ws, nil
}

var allowedOpenViews = map[string]bool{
	"overview":  true,
	"telemetry": true,
	"sessions":  true,
	"dock":      true,
	"colab":     true,
	"perks":     true,
	"doctor":    true,
	"storage":   true,
	"settings":  true,
}

func cmdOpen() *cobra.Command {
	var forceWeb bool
	cmd := &cobra.Command{
		Use:   "open [view]",
		Short: "在 macOS 桌面伴侣 (AgyMate.app) 或默认浏览器中打开控制台（可选视图名）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			view := ""
			if len(args) > 0 {
				view = strings.ToLower(strings.TrimSpace(args[0]))
				if view != "" && !allowedOpenViews[view] {
					return fmt.Errorf("不支持的视图 %q（可选: overview|telemetry|sessions|dock|colab|perks|doctor|storage|settings）", view)
				}
			}
			cfg := loadCfg()
			addr := strings.TrimSpace(cfg.ListenAddr)
			if addr == "" {
				addr = "127.0.0.1:3778"
			}
			targetURL := "http://" + addr
			if view != "" {
				targetURL += "/#" + view
			}

			if runtime.GOOS == "darwin" && !forceWeb && view == "" {
				if st, err := os.Stat("/Applications/AgyMate.app"); err == nil && st.IsDir() {
					if err := exec.Command("open", "/Applications/AgyMate.app").Start(); err == nil {
						fmt.Println("已打开 /Applications/AgyMate.app")
						return nil
					}
				}
			}
			if err := openURLCrossPlatform(targetURL); err != nil {
				return err
			}
			fmt.Printf("已打开 %s\n", targetURL)
			return nil
		},
	}
	cmd.Flags().BoolVar(&forceWeb, "web", false, "强制在默认浏览器打开（跳过 AgyMate.app）")
	return cmd
}

func openURLCrossPlatform(rawURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", rawURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	default:
		return exec.Command("xdg-open", rawURL).Start()
	}
}

func cmdHandoff() *cobra.Command {
	var (
		pool       string
		instFilter string
		cascadeID  string
		copyClip   bool
		focusBest  bool
		launchBest bool
		noRedact   bool
		outPath    string
		lang       string
		asJSON     bool
	)
	cmd := &cobra.Command{
		Use:   "handoff",
		Short: "一键生成脱敏会话交接简报（Handoff）并推荐/切换至最健康实例（可选 --copy / --focus / --launch）",
		RunE: func(_ *cobra.Command, _ []string) error {
			normPool, err := hub.NormalizeRecommendPool(pool)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			rpcCli := rpc.NewClient()
			store := telemetry.NewStore(rpcCli.ModelLabel)

			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()

			cid := strings.TrimSpace(cascadeID)
			resolvedInst := instFilter
			if cid == "" || strings.EqualFold(cid, "latest") {
				hits := store.SearchConversations(ctx, instList, "", resolvedInst, 1)
				if len(hits) == 0 {
					return errors.New("未找到可交接的本地会话")
				}
				cid = hits[0].CascadeID
				if resolvedInst == "" || resolvedInst == "all" {
					resolvedInst = hits[0].InstanceID
				}
			}

			effLang := strings.TrimSpace(lang)
			if effLang == "" {
				effLang = config.EffectiveLanguage(cfg.Language)
			}
			redact := !noRedact
			exp, err := store.ExportConversation(ctx, instList, resolvedInst, cid, cfg.Pricing.Mode, telemetry.ExportOptions{
				Mode:   "handoff",
				Redact: redact,
				Lang:   effLang,
			})
			if err != nil {
				return err
			}

			var rec hub.QuotaRecommendation
			if r, ok, rerr := fetchRecommendViaHub(cfg, normPool); rerr == nil && ok {
				rec = r
			} else if ov, ok := fetchOverviewViaHub(cfg); ok {
				rec = hub.RecommendBestInstance(ov, normPool)
			} else {
				srv := hub.NewServer(cfg, nil)
				srv.PollOnce(ctx)
				rec = hub.RecommendBestInstance(srv.BuildOverview(), normPool)
			}

			copied := false
			if copyClip {
				if cerr := copyToClipboard(exp.Markdown); cerr != nil {
					return cerr
				}
				copied = true
			}
			if strings.TrimSpace(outPath) != "" {
				if werr := os.WriteFile(outPath, []byte(exp.Markdown), 0o600); werr != nil {
					return werr
				}
			}

			switched := ""
			targetID := rec.InstanceID
			targetAction := "focus"
			if launchBest {
				targetAction = "launch"
			}
			if (!rec.OK || targetID == "") && launchBest && len(rec.StandbyCandidates) > 0 {
				targetID = rec.StandbyCandidates[0].InstanceID
			}
			if (focusBest || launchBest) && targetID != "" {
				resp, rerr := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/instances/"+url.PathEscape(targetID)+"/"+targetAction, []byte("{}"), 5*time.Second)
				if rerr == nil {
					resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						switched = targetAction + ":" + targetID
					}
				}
				if switched == "" {
					for _, inst := range instList {
						if inst.ID != targetID {
							continue
						}
						if focusBest && inst.Running {
							if ferr := instances.FocusWindow(inst); ferr == nil {
								switched = "focus:" + inst.ID
							}
						} else if launchBest {
							if inst.Kind == instances.KindMain || inst.Kind == instances.KindIDE {
								if _, _, lerr := instances.LaunchMainApp(cfg, inst.Kind == instances.KindIDE, "", true); lerr == nil {
									switched = "launch:" + inst.ID
								}
							} else if _, lerr := instances.LaunchProfile(cfg, inst.ID, "", false); lerr == nil {
								switched = "launch:" + inst.ID
							}
						}
						break
					}
				}
			}

			if asJSON {
				printJSON(map[string]any{
					"ok":             true,
					"copied":         copied,
					"outPath":        outPath,
					"switched":       switched,
					"recommendation": rec,
					"export":         exp,
				})
				return nil
			}

			if rec.OK {
				fmt.Fprintf(os.Stderr, "推荐切换: %s (%s) · %s %.1f%%", rec.InstanceID, rec.Email, rec.WindowName, rec.RemainingPct)
				if rec.ResetIn != "" {
					fmt.Fprintf(os.Stderr, " · 重置 %s", rec.ResetIn)
				}
				fmt.Fprintln(os.Stderr)
			} else if len(rec.StandbyCandidates) > 0 {
				st := rec.StandbyCandidates[0]
				fmt.Fprintf(os.Stderr, "待命满血实例: %s (%s) · %s %.0f%%（可用 --launch 启动）\n",
					st.InstanceID, st.Email, st.WindowName, st.RemainingPct)
			}
			if switched != "" {
				fmt.Fprintf(os.Stderr, "已执行实例切换: %s\n", switched)
			}
			if copied {
				fmt.Fprintf(os.Stderr, "已复制脱敏交接简报到剪贴板（%d 字节，redact=%v）。\n", len(exp.Markdown), exp.Redacted)
				return nil
			}
			if strings.TrimSpace(outPath) != "" {
				fmt.Fprintf(os.Stderr, "已写入交接简报 → %s (redact=%v)\n", outPath, exp.Redacted)
				return nil
			}
			fmt.Print(exp.Markdown)
			return nil
		},
	}
	cmd.Flags().StringVar(&pool, "pool", "auto", "推荐目标池: auto|gemini|claude")
	cmd.Flags().StringVar(&instFilter, "instance", "all", "源会话实例过滤: all|main|ide|<profile>")
	cmd.Flags().StringVar(&cascadeID, "cascade", "latest", "会话 Cascade UUID（默认 latest）")
	cmd.Flags().BoolVar(&copyClip, "copy", false, "直接复制交接简报到系统剪贴板")
	cmd.Flags().BoolVar(&focusBest, "focus", false, "置前推荐的在线最佳实例窗口")
	cmd.Flags().BoolVar(&launchBest, "launch", false, "启动/拉起推荐的最佳实例")
	cmd.Flags().BoolVar(&noRedact, "no-redact", false, "关闭默认隐私脱敏（谨慎使用）")
	cmd.Flags().StringVar(&outPath, "out", "", "写入到指定 Markdown 文件")
	cmd.Flags().StringVar(&lang, "lang", "", "导出语言: en|zh（留空跟随配置/系统语言）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func formatQuotaRunwayCLI(b rpc.QuotaBucket) string {
	if b.Disabled {
		return "受上级窗口限制"
	}
	if b.ExhaustsBeforeReset && (b.MinutesUntilEmpty > 0 || b.HoursUntilEmpty > 0) {
		mins := b.MinutesUntilEmpty
		if mins <= 0 {
			mins = int(math.Round(b.HoursUntilEmpty * 60.0))
		}
		etaTxt := fmt.Sprintf("%.1f 小时", float64(mins)/60.0)
		if mins > 0 && mins < 60 {
			etaTxt = fmt.Sprintf("%d 分钟", mins)
		}
		clockPart := ""
		if b.ExhaustAtUnix > 0 {
			clockPart = " " + time.Unix(b.ExhaustAtUnix, 0).Format("15:04")
		}
		pacePart := fmt.Sprintf("%.1f%%/h", b.BurnPctPerHour)
		if b.SafeBurnPctPerHour > 0 {
			pacePart += fmt.Sprintf(" / 安全 %.1f%%/h", b.SafeBurnPctPerHour)
		}
		return fmt.Sprintf("⚠ 约 %s%s 耗尽 (%s)", etaTxt, clockPart, pacePart)
	}
	if b.BurnPctPerHour > 0 {
		if b.SafeBurnPctPerHour > 0 {
			return fmt.Sprintf("%.1f%%/h (安全 %.1f%%/h)", b.BurnPctPerHour, b.SafeBurnPctPerHour)
		}
		return fmt.Sprintf("%.1f%%/h", b.BurnPctPerHour)
	}
	return "-"
}

func printWorkspaceTelemetryTable(rep telemetry.TelemetryReport, pricing config.PricingConfig) {
	if len(rep.ByWorkspace) == 0 {
		fmt.Println("当前时间区间内暂无项目工作区数据。")
		return
	}
	fmt.Println("\n分项目（Workspace）消耗与效率分析：")
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "项目\t会话\t调用\t缓存命中\t浪费估算\t效率分\t绑定实例\t等值账单")
	limit := len(rep.ByWorkspace)
	if limit > 20 {
		limit = 20
	}
	for _, ws := range rep.ByWorkspace[:limit] {
		name := ws.Name
		if name == "" {
			name = "(未归属工作区)"
		}
		bound := ws.BoundInstance
		if bound == "" {
			bound = "-"
		}
		score := "-"
		if ws.EfficiencyScore > 0 {
			score = fmt.Sprintf("%d", ws.EfficiencyScore)
		}
		waste := "-"
		if ws.WastedUSD > 0.005 {
			waste = cliMoney(ws.WastedUSD, pricing)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f%%\t%s\t%s\t%s\t%s\n",
			name, ws.Sessions, ws.Calls, ws.CacheRate,
			waste, score, bound, cliMoney(ws.TotalUSD, pricing))
	}
	_ = tw.Flush()
	if len(rep.Insights) > 0 {
		fmt.Println("\n效率洞察:")
		for _, ins := range rep.Insights {
			fmt.Printf("  - [%s] %s: %s\n", ins.Severity, ins.Title, ins.Detail)
		}
	}
}

func runStatusWatch(cfg config.Config, interval time.Duration) error {
	if interval < 2*time.Second {
		interval = 2 * time.Second
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	render := func() {
		ov, ok := fetchOverviewViaHub(cfg)
		if !ok {
			srv := hub.NewServer(cfg, nil)
			pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			srv.PollOnce(pctx)
			cancel()
			ov = srv.BuildOverview()
		}
		// Clear screen & move cursor home
		fmt.Print("\033[H\033[2J")
		fmt.Printf("AgyMate Live Cockpit · %s · 刷新间隔 %s（Ctrl+C 退出）\n",
			time.Now().Format("15:04:05"), interval)
		fmt.Printf("今日等值: %s | 缓存命中: %.1f%% | 缓存节省: %s\n\n",
			cliMoney(ov.TodaySummary.TotalUSD, ov.Pricing),
			ov.TodaySummary.CacheHitRate,
			cliMoney(ov.TodaySummary.SavedByCacheUSD, ov.Pricing))
		printStatusOverview(ov)
		if len(ov.LiveSessions) > 0 {
			fmt.Printf("\n活跃会话 (%d):\n", len(ov.LiveSessions))
			for _, ls := range ov.LiveSessions {
				title := ls.Title
				if title == "" {
					title = ls.ConversationID
				}
				fmt.Printf("  - [%s] %s · %s (%s)\n", ls.InstanceID, cliLiveState(ls.State), title, ls.Model)
			}
		}
		// Highlight any urgent quota burn
		var urgent []string
		for _, acct := range ov.Accounts {
			for _, b := range acct.Buckets {
				if !b.Disabled && b.ExhaustsBeforeReset && b.HoursUntilEmpty > 0 {
					urgent = append(urgent, fmt.Sprintf("%s %s %s (重置 %s)",
						acct.DisplayName, b.DisplayName, formatQuotaRunwayCLI(b), cdp.FormatResetCountdown(b.ResetUnix)))
				}
			}
		}
		if len(urgent) > 0 {
			fmt.Println("\n耗尽预警:")
			for _, u := range urgent {
				fmt.Println("  -", u)
			}
		}
	}

	render()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			render()
		}
	}
}
