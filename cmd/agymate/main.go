// Command agymate is the unified CLI and headless local HTTP Hub for AgyMate.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	agymate "github.com/realchendahuang/AgyMate"
	"github.com/realchendahuang/AgyMate/frontend"
	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/mcpapp"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/service"
	"github.com/realchendahuang/AgyMate/internal/setup"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
	"github.com/realchendahuang/AgyMate/internal/version"
)

func buildRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "agymate",
		Short:         "AgyMate — Antigravity 实例配额、Token 账单、上下文水位与多开管理",
		Version:       version.Full(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		cmdSetup(),
		cmdUninstall(),
		cmdConfig(),
		cmdServe(),
		cmdService(),
		cmdOpen(),
		cmdLaunch(),
		cmdStatus(),
		cmdQuota(),
		cmdHandoff(),
		cmdColab(),
		cmdPerks(),
		cmdDock(),
		cmdTokens(),
		cmdSearch(),
		cmdExport(),
		cmdProfile(),
		cmdDoctor(),
		cmdZh(),
		cmdCache(),
		cmdInstallHooks(),
		cmdHook(),
		cmdSidecarProxy(),
		cmdMCP(),
		cmdVersion(),
	)
	return root
}

func main() {
	doctor.SetEmbeddedPluginFS(agymate.AntigravityPluginFS())
	root := buildRootCmd()

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var sharedHubHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy:               nil, // loopback Hub requests must bypass system HTTP_PROXY
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     30 * time.Second,
	},
}

func loadCfg() config.Config {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "警告: 解析配置文件 %s 失败（已回退默认配置）: %v\n", config.ConfigPath(), err)
	}
	return cfg
}

func loadCfgStrict() (config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, fmt.Errorf("解析配置文件 %s 失败（已中止写入以保护原数据）: %w", config.ConfigPath(), err)
	}
	return cfg, nil
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func hubRequest(method, rawURL string, body []byte, timeout time.Duration) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, rawURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok := config.LoadHubToken(); tok != "" {
		req.Header.Set("X-AgyMate-Token", tok)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	req = req.WithContext(ctx)
	resp, err := sharedHubHTTPClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnCloseBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseBody) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func fetchOverviewViaHub(cfg config.Config) (hub.OverviewPayload, bool) {
	resp, err := hubRequest(http.MethodGet, "http://"+cfg.ListenAddr+"/api/overview", nil, 2*time.Second)
	if err != nil {
		return hub.OverviewPayload{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return hub.OverviewPayload{}, false
	}
	var ov hub.OverviewPayload
	if json.NewDecoder(resp.Body).Decode(&ov) != nil {
		return hub.OverviewPayload{}, false
	}
	return ov, true
}

func cmdServe() *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动本地 Loopback HTTP Hub 与后台遥测/CDP守护",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			if strings.TrimSpace(addr) != "" {
				cfg.ListenAddr = strings.TrimSpace(addr)
			}
			srv := hub.NewServer(cfg, frontend.FS())
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			srv.Start(ctx)

			httpSrv := &http.Server{
				Addr:              cfg.ListenAddr,
				Handler:           srv.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				BaseContext:       func(_ net.Listener) context.Context { return ctx },
			}

			errCh := make(chan error, 1)
			go func() {
				fmt.Printf("AgyMate Hub listening on http://%s\n", cfg.ListenAddr)
				if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				}
				close(errCh)
			}()

			waitBG := func() {
				done := make(chan struct{})
				go func() {
					srv.Wait()
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
				}
			}

			select {
			case <-ctx.Done():
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				serr := httpSrv.Shutdown(shutCtx)
				waitBG()
				return serr
			case err := <-errCh:
				stop()
				waitBG()
				return err
			}
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "", "监听地址 (默认读取 config.json 的 127.0.0.1:3778)")
	return cmd
}

func cmdStatus() *cobra.Command {
	var asJSON bool
	var watch bool
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "status",
		Short: "显示所有账号与客户端状态、配额、上下文与今日账单（支持 --watch 实时刷新）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			if watch {
				return runStatusWatch(cfg, interval)
			}
			ov, ok := fetchOverviewViaHub(cfg)
			if !ok {
				srv := hub.NewServer(cfg, nil)
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				srv.PollOnce(ctx)
				ov = srv.BuildOverview()
			}
			if asJSON {
				printJSON(ov)
				return nil
			}
			printStatusOverview(ov)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	cmd.Flags().BoolVar(&watch, "watch", false, "持续刷新终端驾驶舱视图")
	cmd.Flags().DurationVar(&interval, "interval", 5*time.Second, "--watch 刷新间隔（最小 2s）")
	return cmd
}

func printStatusOverview(ov hub.OverviewPayload) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "账号\t实例槽位\t状态\t套餐\t配额\t上下文\t今日账单")
	for _, acct := range ov.Accounts {
		slotNames := make([]string, 0, len(acct.Instances))
		for _, iv := range acct.Instances {
			slotNames = append(slotNames, iv.ID)
		}
		slotsStr := strings.Join(slotNames, "+")
		if slotsStr == "" {
			slotsStr = "-"
		}
		stateStr := cliLiveState(acct.LiveState)
		if acct.CachedQuota {
			stateStr += " (缓存)"
		}
		plan := acct.PlanName
		if plan == "" {
			plan = "-"
		}
		quotaStr := "-"
		if len(acct.Buckets) > 0 {
			picked := acct.Buckets[0]
			for _, b := range acct.Buckets {
				if !b.Disabled {
					picked = b
					break
				}
			}
			if picked.Disabled {
				quotaStr = "不适用"
			} else {
				q := fmt.Sprintf("%.0f%%", picked.RemainingPct)
				if acct.CachedQuota {
					q += "*"
				}
				quotaStr = q
			}
		}
		ctxPct := "-"
		if acct.Context != nil {
			ctxPct = fmt.Sprintf("%.0f%%", acct.Context.UsagePct)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			acct.DisplayName, slotsStr, stateStr, plan, quotaStr, ctxPct, cliMoney(acct.TodayUSD, ov.Pricing))
	}
	_ = tw.Flush()
	var leakWarns []string
	var driftProfiles []string
	var versionStaleProfiles []string
	var versionRestartProfiles []string
	for _, iv := range ov.Instances {
		if iv.AccountMismatch != "" {
			expected := iv.SandboxAccount
			if expected == "" {
				expected = iv.Account
			}
			leakWarns = append(leakWarns, fmt.Sprintf("  - %s: 实时读到 %s（期望沙盒账号 %s），请勿在该窗口内退出登录！", iv.ID, iv.AccountMismatch, expected))
		} else if iv.HostKeychainLinked {
			leakWarns = append(leakWarns, fmt.Sprintf("  - %s: 仍软链宿主机 Library/Keychains（Antigravity >= 2.36 启动后会串号）", iv.ID))
		}
		if iv.Kind == instances.KindProfile && iv.SymlinkPolicy != instances.SymlinkPolicyNone &&
			(iv.SymlinkPolicy == instances.SymlinkPolicyMinimal || iv.EnvDriftCount > 0 || iv.ShellBridgeMissing) {
			driftProfiles = append(driftProfiles, iv.ID)
		}
		if iv.Kind == instances.KindProfile && iv.VersionStale {
			versionStaleProfiles = append(versionStaleProfiles, iv.ID)
		}
		if iv.Kind == instances.KindProfile && iv.RuntimeStale {
			versionRestartProfiles = append(versionRestartProfiles, iv.ID)
		}
	}
	if len(leakWarns) > 0 {
		fmt.Println()
		fmt.Println("警告: 检测到隔离实例账号隔离异常:")
		for _, line := range leakWarns {
			fmt.Println(line)
		}
		fmt.Println("修复建议: 先运行 `agymate doctor --fix` 移除宿主机钥匙串软链，再重启对应隔离实例。")
	}
	if len(driftProfiles) > 0 {
		fmt.Println()
		fmt.Printf("提示: %d 个隔离实例开发环境待同步 (%s)，可运行 `agymate profile heal --all --upgrade-links` 或 `agymate doctor --fix` 一键安全升级。\n",
			len(driftProfiles), strings.Join(driftProfiles, ", "))
	}
	if len(versionStaleProfiles) > 0 || len(versionRestartProfiles) > 0 {
		fmt.Println()
		if len(versionStaleProfiles) > 0 {
			fmt.Printf("提示: 客户端已更新到 Antigravity %s，%d 个已停止实例将在下次启动前自动清理旧版本缓存（%s）。\n",
				ov.AppVersion, len(versionStaleProfiles), strings.Join(versionStaleProfiles, ", "))
		}
		if len(versionRestartProfiles) > 0 {
			fmt.Printf("提示: %d 个运行中窗口仍在使用更新前的版本（%s），需优雅重启才能加载新版本；可运行 `agymate profile sync --restart` 一键收敛。\n",
				len(versionRestartProfiles), strings.Join(versionRestartProfiles, ", "))
		}
	}
	if ov.Colab.Enabled {
		fmt.Println()
		if len(ov.Colab.Accounts) > 0 {
			fmt.Printf("Colab 云算力池: %.2f CCU ($%.2f) | 消耗: %.2f CCU/小时 | 活跃实例: %d 台 (%d 个账号)\n",
				ov.Colab.CurrentBalance, ov.Colab.EstimatedValueUSD,
				ov.Colab.ConsumptionRateHourly, ov.Colab.AssignmentsCount, len(ov.Colab.Accounts))
			for _, ca := range ov.Colab.Accounts {
				name := ca.Account
				if name == "" {
					name = "<未知账号>"
				}
				if ca.OK {
					fmt.Printf("  - %-28s [%s] %.2f CCU | %.2f/小时 | %d 台\n",
						name, ca.Source, ca.CurrentBalance, ca.ConsumptionRateHourly, ca.AssignmentsCount)
				} else {
					fmt.Printf("  - %-28s [%s] %s (%s)\n",
						name, ca.Source, cliColabStatus(ca.Status), ca.LastError)
				}
			}
		} else if ov.Colab.OK {
			hw := strings.Join(ov.Colab.EligibleGPUs, ",")
			if hw == "" {
				hw = "-"
			}
			fmt.Printf("Colab 云算力: %.2f CCU ($%.2f) | 消耗: %.2f CCU/小时 | 活跃实例: %d 台 | 加速规格: %s\n",
				ov.Colab.CurrentBalance, ov.Colab.EstimatedValueUSD,
				ov.Colab.ConsumptionRateHourly, ov.Colab.AssignmentsCount, hw)
		} else {
			fmt.Printf("Colab 云算力: %s (%s)\n", cliColabStatus(ov.Colab.Status), ov.Colab.LastError)
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func cmdQuota() *cobra.Command {
	var asJSON bool
	var best bool
	var pool string
	cmd := &cobra.Command{
		Use:   "quota",
		Short: "查询各在线实例的分桶配额、重置倒计时与速率耗尽预警（支持 --best 只读推荐）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			if best {
				normPool, err := hub.NormalizeRecommendPool(pool)
				if err != nil {
					return err
				}
				var rec hub.QuotaRecommendation
				if r, ok, rerr := fetchRecommendViaHub(cfg, normPool); rerr != nil {
					return rerr
				} else if ok {
					rec = r
				} else {
					state := config.LoadState("")
					rpcCli := rpc.NewClient()
					instList := instances.DiscoverAll(cfg)
					ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
					defer cancel()
					views := make([]hub.InstanceView, 0, len(instList))
					for _, inst := range instList {
						iv := hub.InstanceView{Instance: inst}
						if inst.Hub != nil {
							expectedSandbox := ""
							if inst.Kind == instances.KindProfile {
								expectedSandbox = inst.SandboxAccount
							}
							snap := rpcCli.FetchInstanceForSandbox(ctx, inst.ID, inst.Hub, state, expectedSandbox)
							iv.Snapshot = &snap
							if inst.Kind == instances.KindProfile && inst.SandboxAccount != "" &&
								strings.TrimSpace(snap.Email) != "" && !strings.EqualFold(strings.TrimSpace(snap.Email), inst.SandboxAccount) {
								iv.AccountMismatch = strings.TrimSpace(snap.Email)
							}
						}
						views = append(views, iv)
					}
					_ = state.SaveIfDirty()
					rec = hub.RecommendBestInstance(hub.OverviewPayload{Instances: views}, normPool)
				}
				if asJSON {
					printJSON(rec)
					return nil
				}
				if !rec.OK {
					if len(rec.StandbyCandidates) > 0 {
						st := rec.StandbyCandidates[0]
						fmt.Printf("暂无在线推荐；待命满血实例: %s (%s) · %s %.0f%%（可运行 `agymate profile launch %s` 启动）\n",
							st.InstanceID, st.Email, st.WindowName, st.RemainingPct, st.InstanceID)
						return nil
					}
					return errors.New(rec.Reason)
				}
				fmt.Printf("推荐实例: %s (%s) | 目标池: %s | 窗口: %s | 剩余: %.1f%%",
					rec.InstanceID, rec.Email, rec.Pool, rec.WindowName, rec.RemainingPct)
				if rec.ResetIn != "" {
					fmt.Printf(" | 重置: %s", rec.ResetIn)
				}
				fmt.Printf("\n原因: %s\n", rec.Reason)
				if len(rec.StandbyCandidates) > 0 {
					var sb []string
					for _, st := range rec.StandbyCandidates {
						sb = append(sb, fmt.Sprintf("%s(%.0f%%)", st.InstanceID, st.RemainingPct))
					}
					fmt.Printf("待命满血候选: %s\n", strings.Join(sb, ", "))
				}
				return nil
			}
			type quotaEntry struct {
				Instance string            `json:"instance"`
				Account  string            `json:"account"`
				Plan     string            `json:"plan"`
				Buckets  []rpc.QuotaBucket `json:"buckets"`
				Models   []rpc.ModelQuota  `json:"models"`
			}
			var out []quotaEntry
			// Prefer live Hub snapshot so CLI never races with the daemon writing state.json.
			if ov, ok := fetchOverviewViaHub(cfg); ok {
				for _, iv := range ov.Instances {
					if iv.Snapshot == nil {
						continue
					}
					acc := iv.Account
					if acc == "" {
						acc = iv.Snapshot.Email
					}
					out = append(out, quotaEntry{
						Instance: iv.ID,
						Account:  acc,
						Plan:     iv.Snapshot.PlanName,
						Buckets:  iv.Snapshot.Buckets,
						Models:   iv.Snapshot.Models,
					})
				}
			} else {
				state := config.LoadState("")
				rpcCli := rpc.NewClient()
				instList := instances.DiscoverAll(cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
				defer cancel()
				for _, inst := range instList {
					if inst.Hub == nil {
						continue
					}
					expectedSandbox := ""
					if inst.Kind == instances.KindProfile {
						expectedSandbox = inst.SandboxAccount
					}
					snap := rpcCli.FetchInstanceForSandbox(ctx, inst.ID, inst.Hub, state, expectedSandbox)
					acc := inst.Account
					if acc == "" {
						acc = snap.Email
					}
					out = append(out, quotaEntry{
						Instance: inst.ID,
						Account:  acc,
						Plan:     snap.PlanName,
						Buckets:  snap.Buckets,
						Models:   snap.Models,
					})
				}
				_ = state.SaveIfDirty()
			}
			if asJSON {
				printJSON(out)
				return nil
			}
			if len(out) == 0 {
				fmt.Println("当前没有正在运行且暴露 daemon/hub 的 Antigravity 实例。")
				return nil
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "实例\t套餐\t配额项\t剩余\t重置倒计时\t预计耗尽")
			for _, e := range out {
				for _, b := range e.Buckets {
					if b.Disabled {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
							e.Instance, e.Plan, b.DisplayName, "不适用", "-", "受上级窗口限制")
						continue
					}
					runway := formatQuotaRunwayCLI(b)
					resetTxt := cdp.FormatResetCountdown(b.ResetUnix)
					if resetTxt == "" {
						resetTxt = "-"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%.1f%%\t%s\t%s\n",
						e.Instance, e.Plan, b.DisplayName, b.RemainingPct, resetTxt, runway)
				}
			}
			_ = tw.Flush()
			return nil
		},
	}
	cmd.Flags().BoolVar(&best, "best", false, "合规只读推荐当前健康且目标池余量最高的在线实例")
	cmd.Flags().StringVar(&pool, "pool", "auto", "推荐目标池: auto|gemini|claude")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func fetchRecommendViaHub(cfg config.Config, pool string) (hub.QuotaRecommendation, bool, error) {
	u := "http://" + cfg.ListenAddr + "/api/quota/recommend?pool=" + pool
	resp, err := hubRequest(http.MethodGet, u, nil, 1500*time.Millisecond)
	if err != nil {
		return hub.QuotaRecommendation{}, false, nil
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if rerr != nil {
		return hub.QuotaRecommendation{}, true, fmt.Errorf("读取 Hub 推荐响应失败: %w", rerr)
	}
	if resp.StatusCode >= 400 {
		return hub.QuotaRecommendation{}, true, fmt.Errorf("Hub 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var rec hub.QuotaRecommendation
	if jerr := json.Unmarshal(body, &rec); jerr != nil {
		return hub.QuotaRecommendation{}, true, fmt.Errorf("解析 Hub 推荐响应失败: %w", jerr)
	}
	return rec, true, nil
}

func cmdTokens() *cobra.Command {
	var preset, mode, instFilter, wsFilter, sourceFilter string
	var useCWD, byWorkspace, asCSV, asJSON bool
	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "从本地 SQLite WAL 与 Gemini CLI 日志只读统计 Token 消耗、缓存节省与等值 API 账单",
		RunE: func(_ *cobra.Command, _ []string) error {
			srcTrim := strings.ToLower(strings.TrimSpace(sourceFilter))
			normSource := ""
			if srcTrim != "" && srcTrim != "all" {
				normSource = telemetry.NormalizeSource(srcTrim)
				if normSource == "" {
					return fmt.Errorf("无效的 --source 值 %q（可选: all|antigravity|gemini-cli）", sourceFilter)
				}
			}
			effWS, err := resolveCWDWorkspace(wsFilter, useCWD)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			if mode == "" {
				mode = cfg.Pricing.Mode
			}
			rpcCli := rpc.NewClient()
			store := telemetry.NewStore(rpcCli.ModelLabel)
			instList := instances.DiscoverAll(cfg)
			subUSD := cfg.Pricing.UltraMonthlyUSD
			if subUSD <= 0 {
				byAcct := make(map[string]float64)
				st := config.LoadState("")
				for k, snap := range st.AllAccountSnapshots(time.Now()) {
					low := strings.ToLower(snap.PlanName + " " + snap.TierID)
					acctKey := strings.ToLower(strings.TrimSpace(snap.Email))
					if acctKey == "" {
						acctKey = strings.ToLower(strings.TrimSpace(k))
					}
					var usd float64
					if strings.Contains(low, "ultra") {
						usd = 200
					} else if strings.Contains(low, "pro") {
						usd = 20
					}
					if usd > byAcct[acctKey] {
						byAcct[acctKey] = usd
					}
				}
				for _, u := range byAcct {
					subUSD += u
				}
			}
			rep := store.QueryTelemetryBySource(instList, preset, mode, instFilter, effWS, normSource, subUSD)
			if asCSV {
				os.Stdout.Write(store.ExportCSV(rep))
				return nil
			}
			if asJSON {
				printJSON(rep)
				return nil
			}
			srcLabel := rep.Source
			if srcLabel == "" {
				srcLabel = "all"
			}
			wsHint := ""
			if effWS != "" && effWS != "all" {
				wsHint = " | 工作区: " + effWS
			}
			fmt.Printf("区间: %s | 数据源: %s%s | 计价口径: %s | 调用次数: %d | 扫描耗时: %.1fms\n",
				rep.PresetLabel, srcLabel, wsHint, cliPricingMode(rep.Mode), rep.Summary.Calls, rep.ScanMs)
			fmt.Printf("Token 总计: %d（输入: %d | 缓存读取: %d [命中率 %.1f%%] | 输出: %d）\n",
				rep.Summary.TotalTokens, rep.Summary.InputTokens, rep.Summary.CacheTokens,
				rep.Summary.CacheHitRate, rep.Summary.OutputTokens)
			roiText := fmt.Sprintf("本月累计: $%.2f", rep.MonthROI.AllMonthUSD)
			if rep.MonthROI.SubUSD > 0 {
				roiText = fmt.Sprintf("本月回本: $%.2f / $%.0f (%.1fx)",
					rep.MonthROI.AllMonthUSD, rep.MonthROI.SubUSD, rep.MonthROI.ROIMultiple)
			}
			fmt.Printf("等值账单: $%.2f USD (¥%.2f CNY) | 缓存节省: $%.2f | %s\n\n",
				rep.Summary.TotalUSD, rep.Summary.TotalUSD*cfg.Pricing.USDToCNY,
				rep.Summary.SavedByCacheUSD, roiText)

			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "模型\t调用次数\t输入\t缓存读取\t输出\t等值账单")
			for _, m := range rep.ByModel {
				fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n",
					m.ModelName, m.Calls, m.Input, m.Cache, m.Output, cliMoney(m.TotalUSD, cfg.Pricing))
			}
			_ = tw.Flush()
			if byWorkspace {
				printWorkspaceTelemetryTable(rep, cfg.Pricing)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&preset, "preset", "today", "today|yesterday|last_5h|last_24h|since_monday|last_7d|last_30d|this_month|all")
	cmd.Flags().StringVar(&mode, "mode", "", "std|promo|nc_std|nc_promo")
	cmd.Flags().StringVar(&instFilter, "instance", "all", "all|main|ide|<profile>")
	cmd.Flags().StringVar(&wsFilter, "workspace", "all", "按项目工作区路径过滤（默认 all）")
	cmd.Flags().BoolVar(&useCWD, "cwd", false, "自动按当前工作目录过滤项目账单")
	cmd.Flags().BoolVar(&byWorkspace, "by-workspace", false, "附带输出分项目消耗与缓存效率排行")
	cmd.Flags().StringVar(&sourceFilter, "source", "all", "all|antigravity|gemini-cli")
	cmd.Flags().BoolVar(&asCSV, "csv", false, "输出 CSV")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return cmd
}

func cmdSearch() *cobra.Command {
	var instFilter string
	var wsFilter string
	var useCWD bool
	var limit int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "跨全部实例只读全文检索 (FTS5) 历史会话与摘要（支持 --cwd 按当前目录过滤）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			effWS, err := resolveCWDWorkspace(wsFilter, useCWD)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			q := strings.Join(args, " ")
			store := telemetry.NewStore(nil)
			instList := instances.DiscoverAll(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			hits := store.SearchConversationsFiltered(ctx, instList, q, instFilter, effWS, limit)
			if asJSON {
				printJSON(hits)
				return nil
			}
			if len(hits) == 0 {
				fmt.Println("未找到匹配的会话记录。")
				return nil
			}
			for _, h := range hits {
				fmt.Printf("[%s] %s (%s · %d 步 · %s · %s)\n", h.InstanceID, h.Title, h.Workspace, h.StepCount, h.ModifiedAt, h.CascadeID)
				if h.Snippet != "" {
					fmt.Printf("  %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&instFilter, "instance", "all", "过滤实例")
	cmd.Flags().StringVar(&wsFilter, "workspace", "all", "按项目工作区过滤")
	cmd.Flags().BoolVar(&useCWD, "cwd", false, "自动按当前工作目录过滤")
	cmd.Flags().IntVar(&limit, "limit", 25, "最大结果数")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON 输出")
	return cmd
}

func cmdExport() *cobra.Command {
	var instFilter string
	var mode string
	var lang string
	var outPath string
	var redact bool
	var copyClip bool
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "export [cascade-id|latest]",
		Short: "只读导出本地会话为 Markdown（digest / full / handoff，支持 --redact 脱敏与 --copy 复制）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			rpcCli := rpc.NewClient()
			store := telemetry.NewStore(rpcCli.ModelLabel)

			cascadeID := ""
			if len(args) > 0 {
				cascadeID = strings.TrimSpace(args[0])
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if cascadeID == "" || strings.EqualFold(cascadeID, "latest") {
				hits := store.SearchConversations(ctx, instList, "", instFilter, 1)
				if len(hits) == 0 {
					return fmt.Errorf("未找到可导出的本地会话")
				}
				cascadeID = hits[0].CascadeID
				if instFilter == "" || instFilter == "all" {
					instFilter = hits[0].InstanceID
				}
			}

			effLang := lang
			if strings.TrimSpace(effLang) == "" {
				effLang = config.EffectiveLanguage(cfg.Language)
			}
			exp, err := store.ExportConversation(ctx, instList, instFilter, cascadeID, cfg.Pricing.Mode, telemetry.ExportOptions{
				Mode:   mode,
				Redact: redact,
				Lang:   effLang,
			})
			if err != nil {
				return err
			}
			if copyClip {
				if cerr := copyToClipboard(exp.Markdown); cerr != nil {
					return cerr
				}
			}
			if asJSON {
				printJSON(exp)
				return nil
			}
			if strings.TrimSpace(outPath) != "" {
				if err := os.WriteFile(outPath, []byte(exp.Markdown), 0o600); err != nil {
					return err
				}
				fmt.Printf("已导出 (%s, redact=%v) → %s\n", exp.Mode, exp.Redacted, outPath)
				return nil
			}
			if copyClip {
				fmt.Printf("已复制 (%s, redact=%v, %d 字节) 到系统剪贴板。\n", exp.Mode, exp.Redacted, len(exp.Markdown))
				return nil
			}
			fmt.Print(exp.Markdown)
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "digest", "导出模式: digest|full|handoff")
	cmd.Flags().BoolVar(&redact, "redact", false, "脱敏本机路径、邮箱与常见密钥/Token")
	cmd.Flags().BoolVar(&copyClip, "copy", false, "直接复制到系统剪贴板")
	cmd.Flags().StringVar(&outPath, "out", "", "写入到指定 Markdown 文件（留空输出到 stdout）")
	cmd.Flags().StringVar(&instFilter, "instance", "all", "all|main|ide|<profile>")
	cmd.Flags().StringVar(&lang, "lang", "", "导出语言: en|zh（留空跟随配置/系统语言）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON 元信息与正文")
	return cmd
}

func sanitizeInstancesForJSON(src []instances.Instance) []instances.Instance {
	out := make([]instances.Instance, len(src))
	copy(out, src)
	for i := range out {
		if out[i].Hub != nil {
			h := *out[i].Hub
			h.CSRFToken = ""
			out[i].Hub = &h
		}
	}
	return out
}

func cmdProfile() *cobra.Command {
	root := &cobra.Command{
		Use:   "profile",
		Short: "隔离实例沙盒生命周期管理 (拒绝操作 main 与 ide)",
	}

	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出全部实例与沙盒状态",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			if listJSON {
				printJSON(sanitizeInstancesForJSON(instList))
				return
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "实例ID\t类型\t运行状态\tPID\t绑定账号\t凭证状态\t损坏链接\t隔离状态\t环境同步\t客户端版本")
			for _, inst := range instList {
				runTxt := "已停止"
				if inst.Running {
					runTxt = "运行中"
				}
				acct := inst.Account
				if acct == "" {
					acct = "-"
				}
				isoTxt := "-"
				syncTxt := "-"
				if inst.Kind == instances.KindProfile {
					if inst.HostKeychainLinked {
						isoTxt = "共享宿主钥匙串!"
					} else {
						isoTxt = "正常"
					}
					syncTxt = cliProfileSyncStatus(inst)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%d\t%s\t%s\t%s\n",
					inst.ID, cliInstKind(inst.Kind), runTxt, inst.MainPID, acct, cliAuthState(inst.AuthState), inst.BrokenSymlinks, isoTxt, syncTxt, cliProfileVersionStatus(inst))
			}
			_ = tw.Flush()
		},
	}
	listCmd.Flags().BoolVar(&listJSON, "json", false, "以 JSON 格式输出")
	root.AddCommand(listCmd)

	var syncRestart, syncJSON bool
	syncCmd := &cobra.Command{
		Use:   "sync [profile...]",
		Short: "将隔离实例收敛到当前 Antigravity 版本（停止实例自动清理旧缓存，--restart 优雅重启运行中窗口）",
		RunE: func(_ *cobra.Command, args []string) error {
			rep := instances.SyncProfiles(loadCfg(), instances.SyncOptions{
				Profiles:       args,
				RestartRunning: syncRestart,
			})
			if syncJSON {
				printJSON(rep)
				return nil
			}
			version := rep.InstalledVersion
			if version == "" {
				version = "未知"
			}
			fmt.Printf("当前 Antigravity: %s · 检查 %d 个隔离实例\n", version, rep.Checked)
			for _, r := range rep.Results {
				fmt.Printf("  - %-20s %s\n", r.Profile, cliProfileSyncResult(r))
			}
			if len(rep.Errors) > 0 {
				return fmt.Errorf("部分实例同步失败 (%d)", len(rep.Errors))
			}
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&syncRestart, "restart", false, "依次优雅重启运行中的实例以加载新版本")
	syncCmd.Flags().BoolVar(&syncJSON, "json", false, "以 JSON 格式输出同步报告")

	var ws string
	var forceHeal bool
	launchCmd := &cobra.Command{
		Use:   "launch <profile>",
		Short: "启动指定隔离实例",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pid, err := instances.LaunchProfile(loadCfg(), args[0], ws, forceHeal)
			if err != nil {
				return err
			}
			fmt.Printf("已启动 %s (PID %d)\n", args[0], pid)
			return nil
		},
	}
	launchCmd.Flags().StringVar(&ws, "workspace", "", "可选打开的工作区目录")
	launchCmd.Flags().BoolVar(&forceHeal, "heal", false, "启动前强制重建缓存")

	var forceStop bool
	stopCmd := &cobra.Command{
		Use:   "stop <profile>",
		Short: "安全停止指定隔离实例 (严格禁止 main / ide)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := instances.StopProfile(loadCfg(), args[0], forceStop); err != nil {
				return err
			}
			fmt.Printf("已停止 %s\n", args[0])
			return nil
		},
	}
	stopCmd.Flags().BoolVar(&forceStop, "force", false, "使用 SIGKILL 强制终止")

	var healAll, healForce, healUpgradeLinks, healSyncEnv, healMigrateShadowed, healSkipGemini, healJSON bool
	var healPolicy string
	healCmd := &cobra.Command{
		Use:   "heal [profile]",
		Short: "清理过期锁、修复/升级开发环境软链并安全迁移孤立实目录",
		RunE: func(_ *cobra.Command, args []string) error {
			opts, err := buildProfileHealOptions(healForce, healUpgradeLinks, healSyncEnv, healMigrateShadowed, healSkipGemini, healPolicy)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			if healAll || len(args) == 0 {
				var reports []instances.HealReport
				var errs []string
				for _, inst := range instances.DiscoverAll(cfg) {
					if inst.Kind != instances.KindProfile {
						continue
					}
					rep, herr := instances.HealProfileWithOptions(cfg, inst.ID, opts)
					if herr != nil {
						errs = append(errs, fmt.Sprintf("%s: %v", inst.ID, herr))
						fmt.Fprintf(os.Stderr, "%s: %v\n", inst.ID, herr)
						continue
					}
					reports = append(reports, rep)
					if !healJSON {
						fmt.Print(formatHealReport(rep))
					}
				}
				if healJSON {
					if reports == nil {
						reports = []instances.HealReport{}
					}
					printJSON(reports)
				} else if len(reports) == 0 && len(errs) == 0 {
					fmt.Println("暂无隔离实例。")
				}
				if len(errs) > 0 {
					return fmt.Errorf("部分实例修复失败 (%d)", len(errs))
				}
				return nil
			}
			rep, err := instances.HealProfileWithOptions(cfg, args[0], opts)
			if err != nil {
				return err
			}
			if healJSON {
				printJSON(rep)
				return nil
			}
			fmt.Print(formatHealReport(rep))
			return nil
		},
	}
	healCmd.Flags().BoolVar(&healAll, "all", false, "修复全部隔离实例")
	healCmd.Flags().BoolVar(&healForce, "force", false, "强制清理已停止实例的临时渲染缓存")
	healCmd.Flags().BoolVar(&healUpgradeLinks, "upgrade-links", false, "将策略安全升级为 full 并原子备份迁移孤立实目录")
	healCmd.Flags().BoolVar(&healSyncEnv, "sync-env", false, "同步开发工具链软链与 .gemini 共享配置（默认升级为 full 并迁移孤立实目录）")
	healCmd.Flags().StringVar(&healPolicy, "policy", "", "显式指定目标符号链接策略: full|minimal|none")
	healCmd.Flags().BoolVar(&healMigrateShadowed, "migrate-shadowed", false, "将阻塞软链的孤立实目录原子备份迁移后重建软链")
	healCmd.Flags().BoolVar(&healSkipGemini, "skip-gemini-sync", false, "跳过 .gemini/config 共享配置同步")
	healCmd.Flags().BoolVar(&healJSON, "json", false, "以 JSON 格式输出修复详情")

	var opts instances.CreateProfileOpts
	var noMCP bool
	createCmd := &cobra.Command{
		Use:   "create <profile>",
		Short: "创建新的隔离实例沙盒",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.InheritMCP = !noMCP
			cfg := loadCfg()
			meta, err := instances.CreateProfile(cfg, opts)
			if err != nil {
				return err
			}
			_, _ = hooks.InstallHooks(cfg, "")
			printJSON(meta)
			if opts.Launch {
				pid, err := instances.LaunchProfile(cfg, opts.Name, opts.WorkspacePath, false)
				if err != nil {
					return err
				}
				fmt.Printf("已启动新实例 %s (PID %d)\n", opts.Name, pid)
			}
			return nil
		},
	}
	createCmd.Flags().StringVar(&opts.Description, "desc", "", "实例备注描述")
	createCmd.Flags().StringVar(&opts.LinksPolicy, "links", instances.SymlinkPolicyFull, "符号链接策略: full|minimal|none")
	createCmd.Flags().StringVar(&opts.InheritFrom, "inherit", "host", "配置继承源: host 或空")
	createCmd.Flags().BoolVar(&noMCP, "no-mcp", false, "跳过脱敏继承 mcp_config.json")
	createCmd.Flags().BoolVar(&opts.Launch, "launch", false, "创建后立即启动")
	createCmd.Flags().StringVar(&opts.WorkspacePath, "workspace", "", "启动时打开的工作区路径")

	var forceDelete bool
	deleteCmd := &cobra.Command{
		Use:   "delete <profile>",
		Short: "删除隔离实例目录及启动器 (严格禁止 main / ide)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := instances.DeleteProfile(loadCfg(), args[0], forceDelete); err != nil {
				return err
			}
			fmt.Printf("已删除隔离实例 %s\n", args[0])
			return nil
		},
	}
	deleteCmd.Flags().BoolVar(&forceDelete, "force", false, "若实例仍在运行先停止再删除")

	bindCmd := &cobra.Command{
		Use:   "bind <path> <instance>",
		Short: "将工作区目录绑定到指定实例（`agymate launch <ws>` 自动路由）",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			key, err := normalizeWorkspaceBindingKey(args[0])
			if err != nil {
				return err
			}
			instID := strings.TrimSpace(args[1])
			if instID == "" {
				return errors.New("实例 ID 不能为空")
			}
			valid := instID == instances.KindMain || instID == instances.KindIDE
			if !valid {
				for _, it := range instances.DiscoverAll(cfg) {
					if it.ID == instID {
						valid = true
						break
					}
				}
			}
			if !valid {
				return fmt.Errorf("未找到实例 %q（可选: main|ide|已创建的 profile ID）", instID)
			}
			if cfg.WorkspaceBindings == nil {
				cfg.WorkspaceBindings = make(map[string]string)
			}
			cfg.WorkspaceBindings[key] = instID
			if err := config.Save(cfg); err != nil {
				return err
			}
			hubSynced := notifyWorkspaceBindingPatch(cfg, key, instID)
			suffix := ""
			if hubSynced {
				suffix = "（已同步运行中 Hub）"
			}
			fmt.Printf("已绑定工作区: %s -> %s%s\n", key, instID, suffix)
			return nil
		},
	}

	unbindCmd := &cobra.Command{
		Use:   "unbind <path>",
		Short: "解除指定工作区目录的实例绑定",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			key, err := normalizeWorkspaceBindingKey(args[0])
			if err != nil {
				return err
			}
			removedKey := ""
			if cfg.WorkspaceBindings != nil {
				if _, ok := cfg.WorkspaceBindings[key]; ok {
					removedKey = key
				} else {
					rawClean := filepath.Clean(strings.TrimSpace(args[0]))
					if _, ok := cfg.WorkspaceBindings[rawClean]; ok {
						removedKey = rawClean
					}
				}
			}
			if removedKey == "" {
				return fmt.Errorf("未找到工作区绑定: %s", key)
			}
			delete(cfg.WorkspaceBindings, removedKey)
			if err := config.Save(cfg); err != nil {
				return err
			}
			hubSynced := notifyWorkspaceBindingPatch(cfg, removedKey, nil)
			suffix := ""
			if hubSynced {
				suffix = "（已同步运行中 Hub）"
			}
			fmt.Printf("已解除工作区绑定: %s%s\n", removedKey, suffix)
			return nil
		},
	}

	var bindingsJSON bool
	bindingsCmd := &cobra.Command{
		Use:   "bindings",
		Short: "列出全部工作区与实例绑定规则",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			bindings := cfg.WorkspaceBindings
			if bindings == nil {
				bindings = map[string]string{}
			}
			if bindingsJSON {
				printJSON(bindings)
				return
			}
			if len(bindings) == 0 {
				fmt.Println("暂无工作区绑定（使用 `agymate profile bind <path> <instance>` 添加）。")
				return
			}
			keys := make([]string, 0, len(bindings))
			for k := range bindings {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "工作区路径\t绑定实例")
			for _, k := range keys {
				fmt.Fprintf(tw, "%s\t%s\n", k, bindings[k])
			}
			_ = tw.Flush()
		},
	}
	bindingsCmd.Flags().BoolVar(&bindingsJSON, "json", false, "以 JSON 格式输出")

	root.AddCommand(launchCmd, stopCmd, healCmd, syncCmd, createCmd, deleteCmd, bindCmd, unbindCmd, bindingsCmd)
	return root
}

func normalizeWorkspaceBindingKey(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("工作区路径不能为空")
	}
	expanded := config.ExpandPath(s)
	if abs, err := filepath.Abs(expanded); err == nil {
		expanded = abs
	}
	return filepath.Clean(expanded), nil
}

func notifyWorkspaceBindingPatch(cfg config.Config, key string, val any) bool {
	body, err := json.Marshal(map[string]any{
		"workspaceBindings": map[string]any{key: val},
	})
	if err != nil {
		return false
	}
	resp, rerr := hubRequest(http.MethodPut, "http://"+cfg.ListenAddr+"/api/config", body, 1500*time.Millisecond)
	if rerr != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func cmdDoctor() *cobra.Command {
	var fix, asJSON, redact bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "执行健康体检 (客户端版本/URL Scheme/Keychain只读元数据/断链与隔离/开发环境同步/OAuth/Hooks+Sidecar)",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()

			if fix {
				frep := doctor.FixSafe(cfg, setup.ResolveCLIBin(""))
				instList = instances.DiscoverAll(cfg)
				targets := cdp.NewWatcher().ProbeTargetStatus(ctx, instList)
				rep := doctor.RunChecks(cfg, instList, targets)
				if redact {
					rep = redactDoctorReport(rep)
				}
				if asJSON {
					printJSON(map[string]any{"fix": frep, "doctor": rep})
					if len(frep.Errors) > 0 {
						return fmt.Errorf("部分修复失败 (%d)", len(frep.Errors))
					}
					return nil
				}
				if len(frep.Fixed) > 0 {
					fmt.Printf("安全修复完成: %s\n", strings.Join(frep.Fixed, "; "))
				} else {
					fmt.Println("安全修复完成: 无需变更")
				}
				if len(frep.Skipped) > 0 {
					fmt.Printf("已安全跳过: %s\n", strings.Join(frep.Skipped, ", "))
				}
				fmt.Println()
				printDoctorReport(rep)
				if len(frep.Errors) > 0 {
					return fmt.Errorf("部分修复失败: %s", strings.Join(frep.Errors, "; "))
				}
				return nil
			}
			targets := cdp.NewWatcher().ProbeTargetStatus(ctx, instList)
			rep := doctor.RunChecks(cfg, instList, targets)
			if redact {
				if asJSON {
					printJSON(doctorDiagnosticBundle(rep))
					return nil
				}
				printDoctorReport(redactDoctorReport(rep))
				return nil
			}
			if asJSON {
				printJSON(rep)
				return nil
			}
			printDoctorReport(rep)
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "执行一键安全修复")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	cmd.Flags().BoolVar(&redact, "redact", false, "脱敏路径与邮箱（便于直接附在 GitHub Issue 中排障）")
	return cmd
}

func printDoctorReport(rep doctor.Report) {
	if rep.IDEVersion != "" {
		fmt.Printf("Antigravity: %s | IDE: %s\n", rep.MainVersion, rep.IDEVersion)
	} else {
		fmt.Printf("Antigravity: %s\n", rep.MainVersion)
	}
	for _, c := range rep.Checks {
		icon := "✓"
		if c.Status == "warn" {
			icon = "!"
		} else if c.Status == "error" {
			icon = "✗"
		}
		fmt.Printf("[%s] %-26s %s\n", icon, c.Title, c.Summary)
		if c.Detail != "" {
			fmt.Printf("    %s\n", c.Detail)
		}
	}
}

func cmdZh() *cobra.Command {
	root := &cobra.Command{
		Use:   "zh",
		Short: "Antigravity 客户端中文汉化与 Shadow-DOM 右上角悬浮窗管理",
	}

	root.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "探测全部 Antigravity 窗口的 CDP 汉化与悬浮窗状态",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			targets := cdp.NewWatcher().ProbeTargetStatus(ctx, instList)
			if targets == nil {
				targets = []cdp.TargetStatus{}
			}
			zhSource, ext := cdp.ResolveZhSource(cfg.CDP.ZhScriptPath)
			printJSON(map[string]any{
				"cdpEnabled":       cfg.CDP.Enabled,
				"zhEnabled":        cfg.CDP.ZhInject,
				"windowHud":        cfg.CDP.WindowHUD,
				"hudPosition":      cfg.CDP.HUDPosition,
				"zhSource":         zhSource,
				"externalOverride": ext,
				"targets":          targets,
			})
		},
	})

	var onScript string
	var useBuiltin bool
	onCmd := &cobra.Command{
		Use:   "on",
		Short: "启用 Antigravity 客户端动态中文汉化（默认使用内置引擎）",
		RunE: func(_ *cobra.Command, _ []string) error {
			var scriptPtr *string
			if useBuiltin {
				empty := ""
				scriptPtr = &empty
			} else if strings.TrimSpace(onScript) != "" {
				s := strings.TrimSpace(onScript)
				scriptPtr = &s
			}
			synced, src, err := updateZhViaHubOrConfig(true, scriptPtr)
			if err != nil {
				return err
			}
			fmt.Printf("已启用 Antigravity 客户端中文汉化（来源: %s）\n", src)
			if synced {
				fmt.Println("已通知本地 Hub 立即向全部 CDP 窗口同步汉化。")
			} else {
				fmt.Printf("已写入配置 %s（未检测到运行中的 Hub，重启服务后自动生效）。\n", config.ConfigPath())
			}
			fmt.Println("提示：Antigravity 2.33+ 官方客户端请通过 `agymate launch`（或「Antigravity (AgyMate).app」）启动，隔离多开实例则会自动附加 CDP 端口。")
			return nil
		},
	}
	onCmd.Flags().StringVar(&onScript, "script", "", "指定外部自定义 inject.js 路径覆盖内置汉化引擎")
	onCmd.Flags().BoolVar(&useBuiltin, "builtin", false, "清除外部脚本覆盖，切回 AgyMate 内置汉化引擎")

	offCmd := &cobra.Command{
		Use:   "off",
		Short: "关闭 Antigravity 客户端中文汉化（已汉化窗口重启后恢复原版英文）",
		RunE: func(_ *cobra.Command, _ []string) error {
			synced, _, err := updateZhViaHubOrConfig(false, nil)
			if err != nil {
				return err
			}
			fmt.Println("已关闭 Antigravity 客户端中文汉化。")
			if synced {
				fmt.Println("已同步至本地 Hub（当前已注入窗口重启或刷新后将恢复原版英文）。")
			}
			return nil
		},
	}

	root.AddCommand(onCmd, offCmd)

	root.AddCommand(&cobra.Command{
		Use:     "inject",
		Aliases: []string{"sync"},
		Short:   "立即向所有运行中的 Antigravity CDP 窗口同步中文汉化与右上角悬浮窗",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			// If local Hub is running, ask Hub to execute SyncCDP so HUD carries fresh telemetry.
			resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/cdp/sync", []byte("{}"), 4*time.Second)
			if err == nil {
				var res map[string]any
				ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&res) == nil
				resp.Body.Close()
				if ok {
					printJSON(res)
					return
				}
			}
			srv := hub.NewServer(cfg, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			srv.PollOnce(ctx)
			targets := srv.SyncCDPOnce(ctx, true)
			printJSON(targets)
		},
	})

	return root
}

func cmdCache() *cobra.Command {
	root := &cobra.Command{
		Use:   "cache",
		Short: "安全扫描并清理超龄 Brain 与 Conversations UUID 缓存",
	}

	var keep int
	var asJSON bool
	scanCmd := &cobra.Command{
		Use:   "scan",
		Short: "只读统计可回收的旧对话目录",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			var sum telemetry.CacheSummary
			if resp, err := hubRequest(http.MethodGet, fmt.Sprintf("http://%s/api/cache?keep=%d", cfg.ListenAddr, keep), nil, 8*time.Second); err == nil {
				ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&sum) == nil
				resp.Body.Close()
				if !ok {
					store := telemetry.NewStore(nil)
					sum = store.ScanCache(instances.DiscoverAll(cfg), keep, nil)
				}
			} else {
				store := telemetry.NewStore(nil)
				sum = store.ScanCache(instances.DiscoverAll(cfg), keep, nil)
			}
			if asJSON {
				printJSON(sum)
				return
			}
			fmt.Printf("总占用: %.1f MB | 安全可回收 (保留最近 %d 条): %.1f MB | 总条目: %d\n",
				float64(sum.TotalBytes)/(1024*1024), sum.KeepCount,
				float64(sum.Reclaimable)/(1024*1024), len(sum.Items))
		},
	}
	scanCmd.Flags().IntVar(&keep, "keep", 20, "每个实例保留最近多少条会话")
	scanCmd.Flags().BoolVar(&asJSON, "json", false, "JSON 输出")

	var cleanKeep int
	var cleanInst string
	var cleanDryRun, cleanYes, cleanJSON bool
	cleanCmd := &cobra.Command{
		Use:   "clean",
		Short: "清理非活跃且超出保留数的 UUID 会话目录（默认保护活跃会话，需 --yes 或 --dry-run）",
		RunE: func(_ *cobra.Command, _ []string) error {
			if cleanKeep < 1 {
				return fmt.Errorf("--keep 必须为 >= 1 的整数")
			}
			cfg := loadCfg()
			if cleanDryRun {
				var sum telemetry.CacheSummary
				if resp, err := hubRequest(http.MethodGet, fmt.Sprintf("http://%s/api/cache?keep=%d", cfg.ListenAddr, cleanKeep), nil, 8*time.Second); err == nil {
					ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&sum) == nil
					resp.Body.Close()
					if !ok {
						sum = telemetry.NewStore(nil).ScanCache(instances.DiscoverAll(cfg), cleanKeep, nil)
					}
				} else {
					sum = telemetry.NewStore(nil).ScanCache(instances.DiscoverAll(cfg), cleanKeep, nil)
				}
				if cleanJSON {
					printJSON(sum)
					return nil
				}
				fmt.Printf("[预览] 总占用: %.1f MB | 可回收 (保留最近 %d 条): %.1f MB | 确认清理请加 --yes\n",
					float64(sum.TotalBytes)/(1024*1024), sum.KeepCount, float64(sum.Reclaimable)/(1024*1024))
				return nil
			}
			if !cleanYes {
				return fmt.Errorf("此操作将永久删除旧对话记录（影响对应历史遥测），请先用 --dry-run 预览，确认后附加 --yes 执行")
			}

			var res telemetry.CleanResult
			usedHub := false
			body, _ := json.Marshal(map[string]any{"keepCount": cleanKeep, "instance": cleanInst})
			if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/cache/clean", body, 15*time.Second); err == nil {
				defer resp.Body.Close()
				var out struct {
					Cleaned telemetry.CleanResult `json:"cleaned"`
					Error   string                `json:"error"`
				}
				if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
					return fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, err)
				}
				if resp.StatusCode >= 400 {
					return fmt.Errorf("Hub 清理失败 (HTTP %d): %s", resp.StatusCode, out.Error)
				}
				res = out.Cleaned
				usedHub = true
			}
			if !usedHub {
				// Fallback when Hub is offline: collect active cascade IDs from RPC to avoid deleting live conversations.
				activeIDs := make(map[string]bool)
				instList := instances.DiscoverAll(cfg)
				rpcCli := rpc.NewClient()
				rctx, rcancel := context.WithTimeout(context.Background(), 4*time.Second)
				for _, inst := range instList {
					if inst.Hub == nil {
						continue
					}
					snap := rpcCli.FetchInstance(rctx, inst.ID, inst.Hub, nil)
					for _, tr := range snap.Trajectories {
						if tr.Running {
							activeIDs[tr.CascadeID] = true
						}
					}
					if snap.Context != nil && snap.Context.CascadeID != "" {
						activeIDs[snap.Context.CascadeID] = true
					}
				}
				rcancel()
				res = telemetry.NewStore(nil).CleanCache(instList, cleanKeep, cleanInst, activeIDs)
			}
			if cleanJSON {
				printJSON(res)
				return nil
			}
			fmt.Printf("已清理 %d 个过期会话，释放 %.2f MB\n", res.DeletedCount, float64(res.FreedBytes)/(1024*1024))
			return nil
		},
	}
	cleanCmd.Flags().IntVar(&cleanKeep, "keep", 20, "每个实例保留最近多少条会话")
	cleanCmd.Flags().StringVar(&cleanInst, "instance", "all", "目标实例过滤")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "仅预览可回收体积，不执行删除")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "确认永久删除超出保留数的历史会话")
	cleanCmd.Flags().BoolVar(&cleanJSON, "json", false, "JSON 输出")

	root.AddCommand(scanCmd, cleanCmd)
	return root
}

func cmdInstallHooks() *cobra.Command {
	return &cobra.Command{
		Use:   "install-hooks",
		Short: "无损合并安装 Antigravity Hooks（保留已有第三方 Hooks）并注册原生 Sidecar",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			cliBin := setup.ResolveCLIBin("")
			updated, err := hooks.InstallHooks(cfg, cliBin)
			if err != nil {
				return err
			}
			scPaths, err := doctor.EnsureSidecarForProfiles(cfg, cliBin)
			if err != nil {
				return err
			}
			fmt.Printf("Hooks 已无损更新 (%d 个目标):\n", len(updated))
			for _, p := range updated {
				fmt.Println("  -", p)
			}
			fmt.Printf("原生 Sidecar 已注册 (%d 个目标):\n", len(scPaths))
			for _, p := range scPaths {
				fmt.Println("  -", p)
			}
			return nil
		},
	}
}

func cmdHook() *cobra.Command {
	var event string
	cmd := &cobra.Command{
		Use:    "hook",
		Short:  "接收 Antigravity stdin Hook JSON 并于 <100ms 转发至 Hub",
		Hidden: true,
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			out := hooks.IngestFromStdin(cfg.ListenAddr, event)
			_, _ = os.Stdout.Write(out)
		},
	}
	cmd.Flags().StringVar(&event, "event", "", "Hook event override")
	return cmd
}

func cmdSidecarProxy() *cobra.Command {
	return &cobra.Command{
		Use:    "sidecar-proxy",
		Short:  "以 Antigravity Sidecar AUX_PANE 运行本地代理",
		Hidden: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return doctor.RunSidecarProxy(ctx, cfg.ListenAddr)
		},
	}
}

func cmdMCP() *cobra.Command {
	return &cobra.Command{
		Use:    "mcp",
		Short:  "以 Antigravity 原生 stdio MCP Server & MCP App 模式运行",
		Hidden: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return mcpapp.NewServer(cfg).ServeStdio(ctx)
		},
	}
}

func cmdVersion() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "输出 AgyMate 版本号",
		Run: func(_ *cobra.Command, _ []string) {
			if asJSON {
				printJSON(map[string]any{
					"version":     version.Version,
					"fullVersion": version.Full(),
					"commit":      version.EffectiveCommit(),
					"buildTime":   version.BuildTime,
				})
				return
			}
			fmt.Printf("agymate %s\n", version.Full())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func cmdService() *cobra.Command {
	root := &cobra.Command{
		Use:   "service",
		Short: "管理 AgyMate Hub 后台常驻服务 (macOS LaunchAgent / Linux systemd)",
	}

	var binPath string
	installCmd := &cobra.Command{
		Use:   "install",
		Short: "安装并启动 AgyMate Hub 后台服务（自动迁移旧服务配置）",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Install(binPath)
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}
	installCmd.Flags().StringVar(&binPath, "bin", "", "agymate 可执行文件路径（默认当前二进制）")

	uninstallCmd := &cobra.Command{
		Use:   "uninstall",
		Short: "停止并移除 AgyMate Hub 后台服务",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Uninstall()
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}

	restartCmd := &cobra.Command{
		Use:   "restart",
		Short: "重启 AgyMate Hub 后台服务",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Restart()
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}

	var asJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "查看 AgyMate Hub 后台服务运行状态",
		RunE: func(_ *cobra.Command, _ []string) error {
			info, err := service.Status()
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(info)
				return nil
			}
			instTxt := "未安装"
			if info.Installed {
				instTxt = "已安装"
			}
			runTxt := "未运行"
			if info.Running {
				runTxt = "运行中"
			}
			fmt.Printf("服务管理: %s (%s)\n安装状态: %s\n运行状态: %s\n",
				info.Manager, info.Label, instTxt, runTxt)
			if info.UnitPath != "" {
				fmt.Printf("服务文件: %s\n", info.UnitPath)
			}
			if info.Detail != "" {
				fmt.Printf("运行详情: %s\n", info.Detail)
			}
			return nil
		},
	}
	statusCmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	root.AddCommand(installCmd, uninstallCmd, restartCmd, statusCmd)
	return root
}

func cliLiveState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "waiting_approval", "waiting":
		return "待确认"
	case "running":
		return "运行中"
	case "offline":
		return "离线"
	default:
		return "空闲"
	}
}

func cliColabStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "authenticated":
		return "已授权"
	case "unauthenticated":
		return "未授权"
	case "missing_cli":
		return "缺少CLI"
	case "disabled":
		return "已禁用"
	case "empty":
		return "未绑定"
	case "error":
		return "连接异常"
	default:
		if status == "" {
			return "-"
		}
		return status
	}
}

func cliPricingMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "promo":
		return "优惠价+缓存折扣"
	case "nc_std":
		return "标准价无缓存"
	case "nc_promo":
		return "优惠价无缓存"
	default:
		return "标准价+缓存折扣"
	}
}

func cliInstKind(kind string) string {
	switch kind {
	case instances.KindMain:
		return "主客户端"
	case instances.KindIDE:
		return "IDE客户端"
	case instances.KindProfile:
		return "隔离沙盒"
	case instances.KindCustom:
		return "外部目录"
	default:
		return kind
	}
}

func cliAuthState(auth string) string {
	switch auth {
	case "ok":
		return "有效"
	case "missing":
		return "未登录"
	case "expired":
		return "已过期"
	case "no_refresh_token":
		return "无刷新令牌"
	case "keychain_managed":
		return "钥匙串托管"
	default:
		return auth
	}
}

func cliMoney(usd float64, pricing config.PricingConfig) string {
	if strings.EqualFold(pricing.Currency, "CNY") {
		rate := pricing.USDToCNY
		if rate <= 0 {
			rate = 7.20
		}
		return fmt.Sprintf("¥%.2f", usd*rate)
	}
	return fmt.Sprintf("$%.2f", usd)
}

func cliProfileSyncStatus(inst instances.Instance) string {
	policy := strings.ToLower(strings.TrimSpace(inst.SymlinkPolicy))
	if policy == "" {
		policy = "-"
	}
	if policy == instances.SymlinkPolicyNone {
		return "none"
	}
	if inst.EnvDriftCount > 0 {
		return fmt.Sprintf("%s(待同步 %d 项)", policy, inst.EnvDriftCount)
	}
	if inst.ShellBridgeMissing {
		return policy + "(待补齐Shell桥接)"
	}
	if policy == instances.SymlinkPolicyMinimal {
		return "minimal(建议升级)"
	}
	return policy + "(完好)"
}

// cliProfileVersionStatus renders the isolated profile's client-version alignment.
func cliProfileVersionStatus(inst instances.Instance) string {
	app := strings.TrimSpace(inst.AppVersion)
	if app == "" {
		return "-"
	}
	switch {
	case inst.RuntimeStale:
		live := strings.TrimSpace(inst.RuntimeVersion)
		if live == "" {
			live = strings.TrimSpace(inst.RecordedAppVersion)
		}
		if live == "" {
			live = "旧版"
		}
		return fmt.Sprintf("%s→%s(待重启)", live, app)
	case inst.VersionStale:
		old := strings.TrimSpace(inst.RecordedAppVersion)
		if old == "" {
			old = "未记录"
		}
		return fmt.Sprintf("%s→%s(待同步)", old, app)
	case strings.TrimSpace(inst.RecordedAppVersion) != "":
		return inst.RecordedAppVersion + "(已对齐)"
	default:
		return app
	}
}

// cliProfileSyncResult renders one SyncReport entry for `agymate profile sync`.
func cliProfileSyncResult(r instances.ProfileSyncResult) string {
	version := ""
	if r.NewVersion != "" {
		version = " · Antigravity " + r.NewVersion
	}
	switch r.Status {
	case "synced":
		extra := version
		if len(r.CachesPurged) > 0 {
			extra += fmt.Sprintf(" · 清理旧缓存 %d 项", len(r.CachesPurged))
		}
		return "已同步" + extra
	case "restarted":
		return "已优雅重启并加载新版本" + version
	case "running":
		if r.NeedsRestart {
			old := r.OldVersion
			if old == "" {
				old = "旧版"
			}
			return fmt.Sprintf("运行中（%s→%s，需 --restart 优雅重启）", old, r.NewVersion)
		}
		return "运行中（已是最新）" + version
	case "up-to-date":
		return "已是最新" + version
	case "error":
		return "失败: " + r.Error
	default:
		return r.Status
	}
}

func buildProfileHealOptions(force, upgradeLinks, syncEnv, migrateShadowed, skipGeminiSync bool, policy string) (instances.HealOptions, error) {
	p := strings.ToLower(strings.TrimSpace(policy))
	if p != "" && p != instances.SymlinkPolicyFull && p != instances.SymlinkPolicyMinimal && p != instances.SymlinkPolicyNone {
		return instances.HealOptions{}, fmt.Errorf("无效的 --policy %q（可选: full|minimal|none）", policy)
	}
	opts := instances.HealOptions{
		Force:           force,
		UpgradePolicy:   p,
		MigrateShadowed: migrateShadowed,
		SkipGeminiSync:  skipGeminiSync,
	}
	if upgradeLinks || syncEnv {
		if opts.UpgradePolicy == "" {
			opts.UpgradePolicy = instances.SymlinkPolicyFull
		}
		opts.MigrateShadowed = true
	}
	return opts, nil
}

func formatHealReport(rep instances.HealReport) string {
	var b strings.Builder
	header := fmt.Sprintf("[%s]", rep.Profile)
	if rep.SkippedRunning {
		header += " (运行中：已跳过锁与缓存清理，仅执行安全软链/同步修复)"
	}
	b.WriteString(header + "\n")

	changed := false
	if rep.PolicyUpgraded {
		changed = true
		b.WriteString(fmt.Sprintf("  - 策略升级: %s -> %s\n", rep.PolicyBefore, rep.PolicyAfter))
	}
	if rep.VersionChanged {
		changed = true
		b.WriteString(fmt.Sprintf("  - 版本变更: %s -> %s\n", rep.OldVersion, rep.NewVersion))
	}
	if len(rep.SymlinksRemoved) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 移除不安全软链 (%d): %s\n", len(rep.SymlinksRemoved), strings.Join(rep.SymlinksRemoved, ", ")))
	}
	if len(rep.SymlinksRepaired) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 补齐/修复软链 (%d): %s\n", len(rep.SymlinksRepaired), strings.Join(rep.SymlinksRepaired, ", ")))
	}
	if len(rep.SymlinksMigrated) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 迁移孤立实目录 (%d): %s\n", len(rep.SymlinksMigrated), strings.Join(rep.SymlinksMigrated, ", ")))
	}
	if len(rep.ShellBridgeUpdated) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 更新 Shell HOME 桥接 (%d): %s\n", len(rep.ShellBridgeUpdated), strings.Join(rep.ShellBridgeUpdated, ", ")))
	}
	if rep.BackupDir != "" {
		changed = true
		b.WriteString(fmt.Sprintf("  - 原子备份目录: %s\n", rep.BackupDir))
	}
	if len(rep.GeminiSynced) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 同步 .gemini 共享配置 (%d): %s\n", len(rep.GeminiSynced), strings.Join(rep.GeminiSynced, ", ")))
	}
	if len(rep.LocksCleaned) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 清理过期锁 (%d): %s\n", len(rep.LocksCleaned), strings.Join(rep.LocksCleaned, ", ")))
	}
	if len(rep.CachesPurged) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 清理临时缓存 (%d): %s\n", len(rep.CachesPurged), strings.Join(rep.CachesPurged, ", ")))
	}
	if rep.UpdaterSuppressed {
		changed = true
		b.WriteString("  - 已抑制自动更新器\n")
	}
	if !changed {
		b.WriteString("  - 状态正常，无需变更\n")
	}
	return b.String()
}
