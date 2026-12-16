package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/perks"
)

func cmdPerks() *cobra.Command {
	var asJSON bool
	root := &cobra.Command{
		Use:   "perks",
		Short: "Google AI Ultra 全家桶权益总账、每月 GCP 领券防反薅体检与 GEMINI_API_KEY 验活",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			snap := fetchPerksViaHubOrLocal(cfg, false)
			if asJSON {
				printJSON(snap)
				return
			}
			printPerksSnapshot(snap)
		},
	}
	root.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	var probeJSON bool
	probeCmd := &cobra.Command{
		Use:   "probe",
		Short: "执行本机 gcloud 结算/预算体检、GEMINI_API_KEY 验活与第三方代理扫描",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			snap := fetchPerksViaHubOrLocal(cfg, true)
			if probeJSON {
				printJSON(snap)
				return
			}
			printPerksSnapshot(snap)
		},
	}
	probeCmd.Flags().BoolVar(&probeJSON, "json", false, "以 JSON 格式输出")

	var claimUndo bool
	var claimTier string
	claimCmd := &cobra.Command{
		Use:   "claim",
		Short: "记录本月 GCP/API 开发者赠金已领取（或通过 --tier 切换 Ultra 20x / Ultra 5x / Pro）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			claimed := !claimUndo
			upd := perks.CheckinUpdate{
				ClaimCurrentMonth: &claimed,
			}
			if strings.TrimSpace(claimTier) != "" {
				t := strings.TrimSpace(claimTier)
				upd.PlanTier = &t
			}
			if err := updatePerksCheckin(cfg, upd); err != nil {
				return err
			}
			if claimed {
				fmt.Printf("已打卡本月 (%s) GCP/API 开发者赠金领取记录。\n", time.Now().Format("2006-01"))
			} else {
				fmt.Printf("已撤销本月 (%s) GCP/API 赠金领取标记。\n", time.Now().Format("2006-01"))
			}
			return nil
		},
	}
	claimCmd.Flags().BoolVar(&claimUndo, "undo", false, "撤销本月领取打卡")
	claimCmd.Flags().StringVar(&claimTier, "tier", "", "套餐档位 (auto | ultra_20x | ultra_5x | pro)")

	var verifyKey string
	var saveKey bool
	var keyJSON bool
	verifyCmd := &cobra.Command{
		Use:   "verify-key",
		Short: "本地直连验证 GEMINI_API_KEY 可用模型与延迟（支持 --save 安全落盘至 0600 文件）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			mgr := perks.NewManager()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			var st perks.APIKeyStatus
			if saveKey {
				if strings.TrimSpace(verifyKey) == "" {
					return errors.New("使用 --save 时请通过 --key 传入 API Key")
				}
				var err error
				st, err = mgr.SaveAndVerifyKey(ctx, verifyKey, true)
				if err != nil {
					return err
				}
				// Notify running Hub so UI refreshes immediately.
				_, _ = hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/perks/probe", []byte("{}"), 5*time.Second)
			} else {
				st = mgr.VerifyCurrentKey(ctx, verifyKey)
			}
			if keyJSON {
				printJSON(st)
				return nil
			}
			if st.Verified {
				fmt.Printf("✅ GEMINI_API_KEY 验活通过 (%s · 来源=%s · %dms)\n", st.Masked, st.Source, st.LatencyMs)
				fmt.Printf("   可见模型数: %d | 代表模型: %s\n", st.ModelCount, strings.Join(st.SampleModels, ", "))
			} else {
				fmt.Printf("❌ GEMINI_API_KEY 验活未通过 (%s): %s\n", st.Masked, st.Error)
			}
			return nil
		},
	}
	verifyCmd.Flags().StringVar(&verifyKey, "key", "", "待测试/保存的 GEMINI_API_KEY（留空则读取环境变量或本地 0600 文件）")
	verifyCmd.Flags().BoolVar(&saveKey, "save", false, "保存到 ~/.config/agymate/gemini_api_key (0600)")
	verifyCmd.Flags().BoolVar(&keyJSON, "json", false, "以 JSON 格式输出")

	var budgetBilling string
	var budgetProject string
	var budgetAmount float64
	var budgetApply bool
	budgetCmd := &cobra.Command{
		Use:   "budget-guard",
		Short: "输出或直接执行防反薅 GCP 预算告警创建命令（默认月赠金的 95%）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			snap := fetchPerksViaHubOrLocal(cfg, true)
			amt := budgetAmount
			if amt <= 0 {
				amt = snap.Plan.RecommendedGuardUSD
			}
			acct := strings.TrimSpace(budgetBilling)
			if acct == "" {
				acct = snap.GCloud.ProjectBillingAccount
				if acct == "" {
					acct = snap.GCloud.PrimaryBillingID
				}
			}
			proj := strings.TrimSpace(budgetProject)
			if proj == "" {
				proj = snap.GCloud.ActiveProject
			}
			if !budgetApply {
				fmt.Println("# 防反薅 GCP 预算告警命令（触发 50%/80%/95%/100% 预警）：")
				fmt.Println(perks.BuildBudgetCreateCommand(acct, proj, amt))
				fmt.Println("\n提示：确认账号无误后可追加 `--apply` 直接执行，或在 GCP Console 手动配置。")
				return nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			out, err := perks.CreateBudgetGuard(ctx, acct, proj, amt)
			if err != nil {
				return err
			}
			fmt.Println("✅ 预算告警已创建：")
			fmt.Println(out)
			return nil
		},
	}
	budgetCmd.Flags().StringVar(&budgetBilling, "billing-account", "", "GCP Billing Account ID")
	budgetCmd.Flags().StringVar(&budgetProject, "project", "", "限定 GCP Project ID（可选）")
	budgetCmd.Flags().Float64Var(&budgetAmount, "amount", 0, "预算金额 USD（默认按套餐自动设 95%）")
	budgetCmd.Flags().BoolVar(&budgetApply, "apply", false, "立即调用本地 gcloud 创建预算告警")

	root.AddCommand(probeCmd, claimCmd, verifyCmd, budgetCmd)
	return root
}

func fetchPerksViaHubOrLocal(cfg config.Config, refresh bool) perks.Snapshot {
	url := "http://" + cfg.ListenAddr + "/api/perks"
	timeout := 5 * time.Second
	if refresh {
		url += "?refresh=1"
		timeout = 20 * time.Second
	}
	if resp, err := hubRequest(http.MethodGet, url, nil, timeout); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var snap perks.Snapshot
			if json.NewDecoder(resp.Body).Decode(&snap) == nil && snap.Plan.MonthlyUSD > 0 {
				return snap
			}
		}
	}
	mgr := perks.NewManager()
	inputs := perks.LiveInputs{
		SubMonthlyOverride: cfg.Pricing.UltraMonthlyUSD,
	}
	if refresh {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return mgr.ProbeAll(ctx, inputs)
	}
	return mgr.Snapshot(inputs)
}

func updatePerksCheckin(cfg config.Config, upd perks.CheckinUpdate) error {
	body, _ := json.Marshal(upd)
	if resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/perks/checkin", body, 6*time.Second); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
	}
	return perks.NewManager().UpdateCheckin(upd)
}

func printPerksSnapshot(snap perks.Snapshot) {
	fmt.Printf("Google AI 全家桶权益总账 [%s] · %s\n", snap.ROI.MonthKey, snap.ROI.PlanLabel)
	fmt.Printf("综合已榨取价值: $%.2f / 订阅费 $%.0f (%.2fx 回本 · 本月剩余 %d 天)\n",
		snap.ROI.TotalExtractedUSD, snap.ROI.PlanMonthlyUSD, snap.ROI.ROIMultiple, snap.ROI.MonthDaysLeft)
	fmt.Printf("  · Antigravity 主力等效: $%.2f\n", snap.ROI.AntigravityMonthUSD)
	fmt.Printf("  · Colab 云算力消耗:     $%.2f (余 %.0f / %.0f CCU，建议日耗 %.0f CCU)\n",
		snap.ROI.ColabUsedValueUSD, snap.ROI.ColabBalanceCCU, snap.ROI.ColabAllowanceCCU, snap.ROI.ColabSuggestedDailyCCU)
	fmt.Printf("  · GCP/API 月度赠金:     $%.2f / $%.0f (本月打卡: %v)\n",
		snap.ROI.GCPCreditClaimedUSD, snap.ROI.GCPCreditPotentialUSD, snap.ROI.GCPClaimedThisMonth)
	fmt.Printf("  · GeminiDock 后台分流:  $%.2f (%d 次已完成)\n",
		snap.ROI.DockEstimatedValueUSD, snap.ROI.DockCompletedTasks)
	fmt.Println()

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "独立权益池\t状态\t核心指标")
	for _, p := range snap.Perks {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Title, p.Status, p.MetricText)
	}
	_ = tw.Flush()

	fmt.Println()
	if snap.GCloud.Installed {
		fmt.Printf("GCP 防反薅体检: gcloud=%s | 账号=%s | 项目=%s | 预算护栏=%v\n",
			snap.GCloud.BinaryPath, emptyDash(snap.GCloud.ActiveAccount), emptyDash(snap.GCloud.ActiveProject), snap.GCloud.HasBudgetGuard)
	} else {
		fmt.Printf("GCP 防反薅体检: 未检测到 gcloud CLI（可访问 %s 手动配置 $%.0f 预算告警）\n",
			snap.GCloud.BudgetSetupURL, snap.GCloud.RecommendedBudgetUSD)
	}

	if snap.APIKey.Configured {
		fmt.Printf("GEMINI_API_KEY: %s (来源=%s | 验活=%v | 可见模型=%d)\n",
			snap.APIKey.Masked, snap.APIKey.Source, snap.APIKey.Verified, snap.APIKey.ModelCount)
	} else {
		fmt.Println("GEMINI_API_KEY: 未配置（运行 `agymate perks verify-key --key <KEY> --save` 安全保存并验活）")
	}

	var installed []string
	for _, ag := range snap.ThirdPartyAgents {
		if ag.Installed {
			installed = append(installed, ag.Name)
		}
	}
	if len(installed) > 0 {
		fmt.Printf("本机已装独立池代理: %s\n", strings.Join(installed, ", "))
	}
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
