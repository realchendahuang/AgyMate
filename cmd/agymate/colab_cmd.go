package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/colab"
	"github.com/realchendahuang/AgyMate/internal/config"
)

func cmdColab() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "colab",
		Short: "管理多账号 Google Colab CCU 算力池、选卡开 VM、安全端口转发与一键部署 GGUF 大模型",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			snap := fetchColabViaHubOrCLI(cfg)
			if asJSON {
				printJSON(snap)
				return
			}
			printColabSnapshot(snap)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	// ---- OAuth & Nuke subcommands ----
	var loginHint string
	var noBrowser bool
	var loginJSON bool
	loginCmd := &cobra.Command{
		Use:   "login",
		Short: "通过 Google OAuth2 绑定一个新的 Colab 算力账号",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			reqBody, _ := json.Marshal(map[string]any{
				"loginHint":   strings.TrimSpace(loginHint),
				"openBrowser": !noBrowser,
			})
			resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/accounts/login", reqBody, 8*time.Second)
			if err != nil {
				return fmt.Errorf("无法连接本地 Hub (%s)：请先启动 `agymate serve` 或检查 `agymate service status`（OAuth 回调需由 Hub 接收）", cfg.ListenAddr)
			}
			defer resp.Body.Close()
			var out struct {
				OK      bool   `json:"ok"`
				AuthURL string `json:"authUrl"`
				State   string `json:"state"`
				Opened  bool   `json:"opened"`
				Error   string `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return err
			}
			if resp.StatusCode >= 400 || !out.OK {
				return errors.New(out.Error)
			}
			if loginJSON {
				printJSON(out)
				return nil
			}
			if out.Opened {
				fmt.Println("已在默认浏览器打开 Google 授权页，完成授权后会自动回传至本地 Hub。")
			} else {
				fmt.Println("请在浏览器打开以下链接完成 Google 授权：")
			}
			fmt.Println(out.AuthURL)
			return nil
		},
	}
	loginCmd.Flags().StringVar(&loginHint, "hint", "", "预填 Google 账号邮箱 (login_hint)")
	loginCmd.Flags().BoolVar(&noBrowser, "no-browser", false, "仅输出授权 URL，不自动拉起浏览器")
	loginCmd.Flags().BoolVar(&loginJSON, "json", false, "以 JSON 格式输出")

	var removeJSON bool
	removeCmd := &cobra.Command{
		Use:   "remove <email>",
		Short: "解绑指定 Google 账号（或隐藏 colab-safe 默认账号）",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			email := strings.TrimSpace(args[0])
			cfg := loadCfg()
			removed, snap, err := removeColabViaHubOrCLI(cfg, email)
			if removeJSON {
				printJSON(map[string]any{
					"ok":      err == nil,
					"removed": removed,
					"colab":   snap,
					"error":   errString(err),
				})
				return err
			}
			if err != nil {
				return err
			}
			if removed {
				fmt.Printf("已解绑 Colab OAuth 账号: %s\n", email)
			} else {
				fmt.Printf("已隐藏 Colab 账号: %s\n", email)
			}
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&removeJSON, "json", false, "以 JSON 格式输出")

	var nukeJSON bool
	var nukeAccount string
	nukeCmd := &cobra.Command{
		Use:   "nuke",
		Short: "一键强制销毁云端活跃 Colab VM（可指定 --account 仅清场单个账号）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			res, snap, err := nukeColabViaHubOrCLI(cfg, nukeAccount)
			if nukeJSON {
				printJSON(map[string]any{
					"ok":    err == nil && res.OK,
					"nuke":  res,
					"colab": snap,
					"error": errString(err),
				})
				return err
			}
			fmt.Printf("清场完成: 销毁 %d 台 | 失败 %d 台 | 剩余活跃 %d 台\n",
				res.TerminatedCount, res.FailedCount, res.RemainingCount)
			for _, t := range res.Terminated {
				tag := t.Name
				if t.Orphan {
					tag = "? (孤儿)"
				}
				acctPart := ""
				if t.Account != "" {
					acctPart = " · " + t.Account
				}
				fmt.Printf("  - [%s] %s (%s%s)\n", tag, t.Endpoint, t.Accelerator, acctPart)
			}
			fmt.Printf("当前余额: %.2f CCU | 速率: %.2f CCU/h\n", snap.CurrentBalance, snap.ConsumptionRateHourly)
			return err
		},
	}
	nukeCmd.Flags().BoolVar(&nukeJSON, "json", false, "以 JSON 格式输出")
	nukeCmd.Flags().StringVar(&nukeAccount, "account", "", "仅清场指定 Google 账号邮箱")

	// ---- Workbench subcommands (absorbing colab-playground) ----
	var checkJSON bool
	checkCmd := &cobra.Command{
		Use:   "check",
		Short: "体检本机 google-colab-cli (>=0.8.1)、SSH 客户端与 ed25519 密钥就绪状态",
		Run: func(_ *cobra.Command, _ []string) {
			wb := colab.NewWorkbench(nil, "", nil)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			st := wb.CheckCLI(ctx)
			if checkJSON {
				printJSON(st)
				return
			}
			fmt.Printf("google-colab-cli: installed=%v version=%s (>=0.8.1=%v) path=%s\n",
				st.ColabInstalled, emptyDash(st.ColabVersion), st.VersionOK, emptyDash(st.ColabPath))
			fmt.Printf("Python 解释器:     %s\n", emptyDash(st.PythonPath))
			fmt.Printf("SSH 客户端:        installed=%v path=%s | ed25519/ecdsa 密钥就绪=%v (%s)\n",
				st.SSHInstalled, emptyDash(st.SSHPath), st.SSHKeyReady, emptyDash(st.SSHKeyPath))
			if st.Ready {
				fmt.Println("✅ 云算力工作台环境已就绪！可执行 `agymate colab up` 或 `agymate colab deploy`。")
			} else {
				fmt.Printf("⚠️ 尚未完全就绪: %s\n", st.Error)
				fmt.Printf("安装建议: %s\n", st.InstallHint)
			}
		},
	}
	checkCmd.Flags().BoolVar(&checkJSON, "json", false, "以 JSON 格式输出")

	var upOpts colab.StartSessionOptions
	var upJSON bool
	upCmd := &cobra.Command{
		Use:   "up",
		Short: "选卡启动带 VM 端看门狗与显存抽卡的 Colab GPU 会话（支持 A100 80GB 抽卡）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			body, _ := json.Marshal(upOpts)
			if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/sessions/start", body, 5*time.Minute); err == nil {
				defer resp.Body.Close()
				var res struct {
					OK      bool                 `json:"ok"`
					Error   string               `json:"error"`
					Session colab.ManagedSession `json:"session"`
				}
				if derr := json.NewDecoder(resp.Body).Decode(&res); derr != nil {
					return fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
				}
				if upJSON {
					printJSON(res)
				} else if resp.StatusCode < 400 && res.OK {
					fmt.Printf("✅ VM %s 已就绪: %s (%.1f GiB · 尝试 %d 次 · 截止 %s)\n",
						res.Session.Name, res.Session.ActualGPU, res.Session.VRAMGiB, res.Session.Attempts,
						time.Unix(res.Session.DeadlineEpoch, 0).Format("15:04:05"))
				}
				if resp.StatusCode >= 400 || !res.OK {
					if res.Error == "" {
						return fmt.Errorf("Hub 启动会话失败 (HTTP %d)", resp.StatusCode)
					}
					return errors.New(res.Error)
				}
				return nil
			}
			wb := colab.NewWorkbench(newConfiguredColabCollector(), "", nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			sess, err := wb.StartSession(ctx, upOpts)
			if upJSON {
				printJSON(map[string]any{"ok": err == nil, "session": sess, "error": errString(err)})
				return err
			}
			if err != nil {
				return err
			}
			fmt.Printf("✅ VM %s 已就绪: %s (%.1f GiB · 尝试 %d 次 · 截止 %s)\n",
				sess.Name, sess.ActualGPU, sess.VRAMGiB, sess.Attempts,
				time.Unix(sess.DeadlineEpoch, 0).Format("15:04:05"))
			return nil
		},
	}
	upCmd.Flags().StringVar(&upOpts.Name, "name", "", "会话名称（留空自动生成）")
	upCmd.Flags().StringVar(&upOpts.Account, "account", "", "隔离账号标识")
	upCmd.Flags().StringVar(&upOpts.GPU, "gpu", "L4", "加速卡规格: T4 | L4 | A100 | H100 | G4 | CPU")
	upCmd.Flags().BoolVar(&upOpts.HighMem, "high-mem", false, "申请高系统内存（G4/H100 不可用）")
	upCmd.Flags().IntVar(&upOpts.MinVRAMGiB, "min-vram", 0, "最低显存 GiB（如设 60 触发 A100-80GB 显存抽卡）")
	upCmd.Flags().IntVar(&upOpts.MaxAttempts, "max-attempts", 3, "显存抽卡最大尝试次数")
	upCmd.Flags().Float64Var(&upOpts.MaxHours, "max-hours", 4.0, "VM 看门狗最长运行小时数")
	upCmd.Flags().IntVar(&upOpts.IdleTimeoutMin, "idle-min", 30, "空闲自动释放分钟数（无心跳且 GPU<5%）")
	upCmd.Flags().Float64Var(&upOpts.SpendingCapCCU, "spending-cap", 0, "本次会话 CCU 消耗上限（0 为不限）")
	upCmd.Flags().Float64Var(&upOpts.BalanceFloorCCU, "balance-floor", 0, "账号 CCU 止损底线（0 为不限）")
	upCmd.Flags().BoolVar(&upJSON, "json", false, "以 JSON 格式输出")

	var extHours float64
	extendCmd := &cobra.Command{
		Use:   "extend <session>",
		Short: "延长指定受管 Colab VM 的看门狗截止时间（默认 +2 小时）",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if math.IsNaN(extHours) || math.IsInf(extHours, 0) || extHours <= 0 || extHours > 24 {
				return fmt.Errorf("--hours 必须在 (0, 24] 范围内")
			}
			cfg := loadCfg()
			body, _ := json.Marshal(map[string]any{"addHours": extHours})
			if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/sessions/"+url.PathEscape(name)+"/extend", body, 35*time.Second); err == nil {
				defer resp.Body.Close()
				var res struct {
					OK      bool                 `json:"ok"`
					Error   string               `json:"error"`
					Session colab.ManagedSession `json:"session"`
				}
				if derr := json.NewDecoder(resp.Body).Decode(&res); derr != nil {
					return fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
				}
				if resp.StatusCode >= 400 || !res.OK {
					if res.Error == "" {
						return fmt.Errorf("Hub 续时失败 (HTTP %d)", resp.StatusCode)
					}
					return errors.New(res.Error)
				}
				fmt.Printf("✅ 已为 %s 续时 %.1fh，新截止时间：%s\n", name, extHours, time.Unix(res.Session.DeadlineEpoch, 0).Format("2006-01-02 15:04:05"))
				return nil
			}
			wb := colab.NewWorkbench(nil, "", nil)
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			sess, err := wb.ExtendSession(ctx, name, time.Duration(extHours*float64(time.Hour)))
			if err != nil {
				return err
			}
			fmt.Printf("✅ 已为 %s 续时 %.1fh，新截止时间：%s\n", name, extHours, time.Unix(sess.DeadlineEpoch, 0).Format("2006-01-02 15:04:05"))
			return nil
		},
	}
	extendCmd.Flags().Float64Var(&extHours, "hours", 2.0, "延长小时数")

	stopCmd := &cobra.Command{
		Use:   "stop <session>",
		Short: "先安全关闭关联 SSH 隧道再释放指定 Colab VM 停止计费",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			cfg := loadCfg()
			if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/sessions/"+url.PathEscape(name)+"/stop", []byte("{}"), 50*time.Second); err == nil {
				defer resp.Body.Close()
				var res struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if derr := json.NewDecoder(resp.Body).Decode(&res); derr != nil {
					return fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
				}
				if resp.StatusCode >= 400 || !res.OK {
					if res.Error == "" {
						return fmt.Errorf("Hub 停止会话失败 (HTTP %d)", resp.StatusCode)
					}
					return errors.New(res.Error)
				}
				fmt.Printf("✅ 已关闭隧道并释放 Colab VM: %s\n", name)
				return nil
			}
			wb := colab.NewWorkbench(nil, "", nil)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
			defer cancel()
			if err := wb.StopSession(ctx, name); err != nil {
				return err
			}
			fmt.Printf("✅ 已关闭隧道并释放 Colab VM: %s\n", name)
			return nil
		},
	}

	var fwdSpec colab.TunnelSpec
	var fwdStay bool
	forwardCmd := &cobra.Command{
		Use:   "forward",
		Short: "建立带防误开护栏的 127.0.0.1 回环 SSH 端口转发（禁止 VM 8080）",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := fwdSpec.Validate(); err != nil {
				return err
			}
			cfg := loadCfg()
			if !fwdStay {
				body, _ := json.Marshal(fwdSpec)
				if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/tunnels/start", body, 15*time.Second); err == nil {
					defer resp.Body.Close()
					var res struct {
						OK     bool             `json:"ok"`
						Error  string           `json:"error"`
						Tunnel colab.TunnelView `json:"tunnel"`
					}
					if derr := json.NewDecoder(resp.Body).Decode(&res); derr != nil {
						return fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
					}
					if resp.StatusCode >= 400 || !res.OK {
						if res.Error == "" {
							return fmt.Errorf("Hub 创建隧道失败 (HTTP %d)", resp.StatusCode)
						}
						return errors.New(res.Error)
					}
					fmt.Printf("✅ 本地回环隧道已托管给 Hub: %s -> %s:%d (id=%s · state=%s)\n",
						res.Tunnel.LocalURL, res.Tunnel.Session, res.Tunnel.RemotePort, res.Tunnel.ID, res.Tunnel.State)
					return nil
				}
			}
			wb := colab.NewWorkbench(nil, "", nil)
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			tv, err := wb.Tunnels().Start(ctx, fwdSpec)
			if err != nil {
				return err
			}
			fmt.Printf("✅ 前台回环隧道已开启: %s -> %s:%d（按 Ctrl+C 关闭）\n", tv.LocalURL, tv.Session, tv.RemotePort)
			<-ctx.Done()
			wb.Tunnels().Stop(tv.ID)
			return nil
		},
	}
	forwardCmd.Flags().StringVar(&fwdSpec.Session, "session", "", "目标 Colab 会话名（必填）")
	forwardCmd.Flags().StringVar(&fwdSpec.Account, "account", "", "隔离账号标识")
	forwardCmd.Flags().IntVar(&fwdSpec.LocalPort, "local-port", 0, "本地 127.0.0.1 端口（0 自动分配）")
	forwardCmd.Flags().IntVar(&fwdSpec.RemotePort, "remote-port", 8000, "VM 端口（禁止 8080）")
	forwardCmd.Flags().StringVar(&fwdSpec.HealthPath, "health", "", "可选 HTTP 健康探针路径（如 /health）")
	forwardCmd.Flags().BoolVar(&fwdStay, "foreground", false, "在前台运行而非交由 Hub 托管")
	_ = forwardCmd.MarkFlagRequired("session")

	var depOpts colab.DeployModelOptions
	var depJSON bool
	deployCmd := &cobra.Command{
		Use:   "deploy",
		Short: "一键将 Hugging Face GGUF 大模型部署到 Colab GPU 并挂载为本地 OpenAI API",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			body, _ := json.Marshal(depOpts)
			resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/deploy", body, 15*time.Second)
			if err != nil {
				return fmt.Errorf("部署需由本地 Hub 托管后台进度与隧道，请先启动 `agymate serve` 或检查 `agymate service status`：%w", err)
			}
			defer resp.Body.Close()
			var res struct {
				OK         bool                  `json:"ok"`
				Error      string                `json:"error"`
				Deployment colab.ModelDeployment `json:"deployment"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
				return err
			}
			if resp.StatusCode >= 400 || !res.OK {
				return errors.New(res.Error)
			}
			if depJSON {
				printJSON(res)
				return nil
			}
			fmt.Printf("🚀 已提交云端模型部署任务 (%s)\n", res.Deployment.ID)
			fmt.Printf("   模型仓库:    %s (quant=%s · GPU=%s)\n", res.Deployment.Repo, res.Deployment.Quant, res.Deployment.GPU)
			fmt.Printf("   会话名称:    %s\n", res.Deployment.Session)
			fmt.Printf("   就绪后 OpenAI Base URL: %s\n", res.Deployment.OpenAIBaseURL)
			fmt.Printf("   进度查看:    `agymate colab deployments` 或打开 http://%s/#colab\n", cfg.ListenAddr)
			return nil
		},
	}
	deployCmd.Flags().StringVar(&depOpts.Repo, "repo", "", "Hugging Face GGUF 仓库（如 unsloth/Qwen3-30B-A3B-GGUF）")
	deployCmd.Flags().StringVar(&depOpts.Quant, "quant", "auto", "量化版本（默认 auto 自动匹配显存）")
	deployCmd.Flags().StringVar(&depOpts.GPU, "gpu", "L4", "加速卡类型: T4 | L4 | A100 | H100")
	deployCmd.Flags().IntVar(&depOpts.MinVRAMGiB, "min-vram", 0, "最低显存 GiB（A100-80GB 抽卡可设 60）")
	deployCmd.Flags().IntVar(&depOpts.Ctx, "ctx", 0, "上下文长度（0 自动匹配）")
	deployCmd.Flags().IntVar(&depOpts.LocalPort, "local-port", 0, "本地 127.0.0.1 端口（0 自动选择）")
	deployCmd.Flags().IntVar(&depOpts.RemotePort, "remote-port", 8000, "VM 服务端口（默认 8000）")
	deployCmd.Flags().StringVar(&depOpts.Alias, "alias", "", "OpenAI 模型别名")
	deployCmd.Flags().StringVar(&depOpts.APIKey, "api-key", "", "可选 Bearer 密钥")
	deployCmd.Flags().StringVar(&depOpts.Session, "session", "", "复用已有受管会话名（留空自动新开）")
	deployCmd.Flags().Float64Var(&depOpts.MaxHours, "max-hours", 4.0, "看门狗最长运行小时数")
	deployCmd.Flags().IntVar(&depOpts.IdleTimeoutMin, "idle-min", 30, "空闲自动释放分钟数")
	deployCmd.Flags().BoolVar(&depJSON, "json", false, "以 JSON 格式输出")
	_ = deployCmd.MarkFlagRequired("repo")

	var listJSON bool
	deploymentsCmd := &cobra.Command{
		Use:     "deployments",
		Aliases: []string{"ls", "workbench"},
		Short:   "查看受管 Colab GPU 会话、模型部署进度与本地回环隧道",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			var snap colab.WorkbenchSnapshot
			if resp, err := hubRequest(http.MethodGet, "http://"+cfg.ListenAddr+"/api/colab/workbench", nil, 8*time.Second); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= 400 {
					return fmt.Errorf("Hub 查询失败 (HTTP %d)", resp.StatusCode)
				}
				if derr := json.NewDecoder(resp.Body).Decode(&snap); derr != nil {
					return fmt.Errorf("Hub 返回异常 JSON: %w", derr)
				}
			} else {
				wb := colab.NewWorkbench(newConfiguredColabCollector(), "", nil)
				snap = wb.Snapshot(context.Background(), false)
			}
			if listJSON {
				printJSON(snap)
				return nil
			}
			if len(snap.Deployments) == 0 && len(snap.Sessions) == 0 && len(snap.Tunnels) == 0 {
				fmt.Println("当前没有受管 Colab GPU 会话或模型部署。")
				return nil
			}
			if len(snap.Deployments) > 0 {
				tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "部署ID\t类型\t状态/阶段\t进度\t模型/链接\t本地端点")
				for _, d := range snap.Deployments {
					target := d.Repo
					if target == "" {
						target = d.NotebookURL
					}
					ep := d.OpenAIBaseURL
					if ep == "" {
						ep = d.WebUIURL
					}
					fmt.Fprintf(tw, "%s\t%s\t%s/%s\t%.0f%%\t%s\t%s\n",
						d.ID, d.Kind, d.State, d.Stage, d.Progress*100, target, ep)
				}
				_ = tw.Flush()
			}
			if len(snap.Tunnels) > 0 {
				fmt.Println()
				tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "隧道ID\t会话\t本地地址\t远端端口\t状态\t健康")
				for _, t := range snap.Tunnels {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%v\n",
						t.ID, t.Session, t.LocalURL, t.RemotePort, t.State, t.Healthy)
				}
				_ = tw.Flush()
			}
			return nil
		},
	}
	deploymentsCmd.Flags().BoolVar(&listJSON, "json", false, "以 JSON 格式输出")

	var nbOpts colab.NotebookJobOptions
	notebookCmd := &cobra.Command{
		Use:   "notebook",
		Short: "在 Colab 无头后台执行 .ipynb 链接并将输出挂载到本地 127.0.0.1 下载",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			body, _ := json.Marshal(nbOpts)
			resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/notebook/run", body, 15*time.Second)
			if err != nil {
				return fmt.Errorf("离线 Notebook 作业需由本地 Hub 托管，请先启动 `agymate serve`：%w", err)
			}
			defer resp.Body.Close()
			var res struct {
				OK         bool                  `json:"ok"`
				Error      string                `json:"error"`
				Deployment colab.ModelDeployment `json:"deployment"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
				return err
			}
			if resp.StatusCode >= 400 || !res.OK {
				return errors.New(res.Error)
			}
			fmt.Printf("📓 离线 Notebook 作业已提交 (%s) -> 会话 %s\n", res.Deployment.ID, res.Deployment.Session)
			fmt.Printf("   完成后产物访问: %s\n", res.Deployment.WebUIURL)
			return nil
		},
	}
	notebookCmd.Flags().StringVar(&nbOpts.NotebookURL, "url", "", ".ipynb HTTPS 链接（支持 GitHub / HF / Open in Colab）")
	notebookCmd.Flags().StringVar(&nbOpts.ParametersJSON, "params", "", "可选 JSON 参数（覆盖 @param 表单字段）")
	notebookCmd.Flags().StringVar(&nbOpts.GPU, "gpu", "T4", "加速卡规格: T4 | L4 | A100 | CPU")
	notebookCmd.Flags().IntVar(&nbOpts.LocalPort, "local-port", 0, "本地结果服务端口（0 自动分配）")
	_ = notebookCmd.MarkFlagRequired("url")

	cmd.AddCommand(loginCmd, removeCmd, nukeCmd, checkCmd, upCmd, extendCmd, stopCmd, forwardCmd, deployCmd, deploymentsCmd, notebookCmd)
	return cmd
}

func newConfiguredColabCollector() *colab.Collector {
	st := config.LoadState("")
	c := colab.NewCollector()
	c.SetHiddenChecker(st.IsColabHidden)
	return c
}

func fetchColabViaHubOrCLI(cfg config.Config) colab.Snapshot {
	if resp, err := hubRequest(http.MethodGet, "http://"+cfg.ListenAddr+"/api/colab?refresh=1", nil, 8*time.Second); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var snap colab.Snapshot
			if json.NewDecoder(resp.Body).Decode(&snap) == nil {
				return snap
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return newConfiguredColabCollector().Probe(ctx, cfg.Colab, true)
}

func removeColabViaHubOrCLI(cfg config.Config, email string) (bool, colab.Snapshot, error) {
	reqBody, _ := json.Marshal(map[string]string{"email": email})
	if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/accounts/remove", reqBody, 10*time.Second); err == nil {
		defer resp.Body.Close()
		var out struct {
			OK      bool           `json:"ok"`
			Removed bool           `json:"removed"`
			Error   string         `json:"error"`
			Colab   colab.Snapshot `json:"colab"`
		}
		if derr := json.NewDecoder(resp.Body).Decode(&out); derr != nil {
			return false, colab.Snapshot{}, fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
		}
		if resp.StatusCode >= 400 || !out.OK {
			if out.Error == "" {
				return out.Removed, out.Colab, fmt.Errorf("Hub 解绑失败 (HTTP %d)", resp.StatusCode)
			}
			return out.Removed, out.Colab, errors.New(out.Error)
		}
		return out.Removed, out.Colab, nil
	}
	st := config.LoadState("")
	c := colab.NewCollector()
	c.SetHiddenChecker(st.IsColabHidden)
	removed, err := c.RemoveAccount(email)
	if err != nil {
		return false, colab.Snapshot{}, err
	}
	st.SetColabHidden(email, true)
	_ = st.Save()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return removed, c.Probe(ctx, cfg.Colab, true), nil
}

func nukeColabViaHubOrCLI(cfg config.Config, account string) (colab.NukeResult, colab.Snapshot, error) {
	reqBody, _ := json.Marshal(map[string]string{"account": strings.TrimSpace(account)})
	if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/colab/nuke", reqBody, 40*time.Second); err == nil {
		defer resp.Body.Close()
		var payload struct {
			OK    bool             `json:"ok"`
			Error string           `json:"error"`
			Nuke  colab.NukeResult `json:"nuke"`
			Colab colab.Snapshot   `json:"colab"`
		}
		if derr := json.NewDecoder(resp.Body).Decode(&payload); derr != nil {
			return colab.NukeResult{}, colab.Snapshot{}, fmt.Errorf("Hub 返回异常响应 (HTTP %d): %w", resp.StatusCode, derr)
		}
		if resp.StatusCode >= 400 || !payload.OK {
			if payload.Error == "" {
				return payload.Nuke, payload.Colab, fmt.Errorf("Hub 清场失败 (HTTP %d)", resp.StatusCode)
			}
			return payload.Nuke, payload.Colab, errors.New(payload.Error)
		}
		return payload.Nuke, payload.Colab, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return newConfiguredColabCollector().NukeAccount(ctx, cfg.Colab, account)
}

func printColabSnapshot(snap colab.Snapshot) {
	if !snap.Enabled {
		fmt.Println("Colab 云算力雷达已在配置中禁用。")
		return
	}
	if len(snap.Accounts) > 0 {
		fmt.Printf("算力池总计 (%d 个账号): 余额 %.2f CCU ($%.2f) | 速率 %.2f CCU/小时 ($%.2f/小时) | 活跃实例 %d 台 (孤儿 %d 台)\n",
			len(snap.Accounts), snap.CurrentBalance, snap.EstimatedValueUSD,
			snap.ConsumptionRateHourly, snap.BurnUSDPerHour, snap.AssignmentsCount, snap.OrphanCount)
		fmt.Println()
		atw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(atw, "账号\t来源\t状态\t余额(CCU)\t速率(/小时)\t活跃实例\t可用GPU")
		for _, ca := range snap.Accounts {
			acc := ca.Account
			if acc == "" {
				acc = "<未知账号>"
			}
			gpus := strings.Join(ca.EligibleGPUs, ",")
			if gpus == "" {
				gpus = "-"
			}
			fmt.Fprintf(atw, "%s\t%s\t%s\t%.2f\t%.2f\t%d\t%s\n",
				acc, ca.Source, cliColabStatus(ca.Status), ca.CurrentBalance, ca.ConsumptionRateHourly, ca.AssignmentsCount, gpus)
		}
		_ = atw.Flush()
	} else {
		if !snap.OK {
			fmt.Printf("状态: %s\n", cliColabStatus(snap.Status))
			if snap.LastError != "" {
				fmt.Printf("详情: %s\n", snap.LastError)
			}
			return
		}
		acc := snap.Account
		if acc == "" {
			acc = "<未知账号>"
		}
		fmt.Printf("账号: %s | 状态: %s | 活跃实例: %d 台 (孤儿: %d 台)\n",
			acc, cliColabStatus(snap.Status), snap.AssignmentsCount, snap.OrphanCount)
		fmt.Printf("余额: %.2f CCU (等值 $%.2f USD / 月基准 %.0f CCU) | 速率: %.2f CCU/小时 ($%.2f/小时)\n",
			snap.CurrentBalance, snap.EstimatedValueUSD, snap.MonthlyAllowance,
			snap.ConsumptionRateHourly, snap.BurnUSDPerHour)
		if snap.HoursUntilEmpty > 0 {
			fmt.Printf("预计耗尽: %.1f 小时 | 已持续运行: %d 分钟\n", snap.HoursUntilEmpty, snap.ActiveMinutes)
		}
		if len(snap.EligibleGPUs) > 0 || len(snap.EligibleTPUs) > 0 {
			fmt.Printf("加速池: GPU=[%s] | TPU=[%s]\n",
				strings.Join(snap.EligibleGPUs, ", "), strings.Join(snap.EligibleTPUs, ", "))
		}
	}
	if len(snap.Sessions) == 0 {
		return
	}
	fmt.Println()
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "账号\t实例名\t孤儿实例\t加速规格\t类型\t算力档位\t终端节点")
	for _, s := range snap.Sessions {
		acc := s.Account
		if acc == "" {
			acc = "-"
		}
		orphanTxt := "否"
		if s.Orphan {
			orphanTxt = "是"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			acc, s.Name, orphanTxt, s.Accelerator, s.Variant, s.Shape, s.Endpoint)
	}
	_ = tw.Flush()
}
