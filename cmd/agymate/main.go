// Command agymate is the unified CLI and headless local HTTP Hub for AgyMate.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	agymate "github.com/realchendahuang/AgyMate"
	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/hubclient"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/mcpapp"
	"github.com/realchendahuang/AgyMate/internal/setup"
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
		cmdInit(),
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
		cmdDock(),
		cmdSwarm(),
		cmdFleet(),
		cmdUpdateAgy(),
		cmdTokens(),
		cmdSearch(),
		cmdExport(),
		cmdProfile(),
		cmdDoctor(),
		cmdCache(),
		cmdInstallHooks(),
		cmdHook(),
		cmdSidecarProxy(),
		cmdMCP(),
		cmdVersion(),
	)
	return root
}

type exitCodeError struct {
	code    int
	printed bool
	err     error
}

func (e *exitCodeError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *exitCodeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func main() {
	doctor.SetEmbeddedPluginFS(agymate.AntigravityPluginFS())
	root := buildRootCmd()

	if err := root.Execute(); err != nil {
		var ec *exitCodeError
		if errors.As(err, &ec) {
			if !ec.printed && ec.Error() != "" {
				fmt.Fprintln(os.Stderr, ec.Error())
			}
			os.Exit(ec.code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var sharedHubClient = hubclient.New("")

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

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func hubRequest(method, rawURL string, body []byte, timeout time.Duration) (*http.Response, error) {
	if timeout <= 0 {
		timeout = hubclient.DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	resp, err := sharedHubClient.DoRaw(ctx, method, rawURL, body)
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
