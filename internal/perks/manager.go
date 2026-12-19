package perks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	ccuRetailUSD        = 0.10
	dockTaskEstimateUSD = 0.50 // Conservative local offload estimate per completed Gemini.app Task run
	pilotEndsDate       = "2027-01-09"
)

// Manager manages Ultra perks state, cached gcloud/API-key/agent probes, and ROI computation.
type Manager struct {
	mu           sync.RWMutex
	statePath    string
	keyFilePath  string
	apiBaseURL   string
	httpClient   *http.Client
	nowFn        func() time.Time
	state        PerksState
	gcloudCache  *GCloudAudit
	keyCache     *APIKeyStatus
	agentsCache  []ThirdPartyAgentStatus
	probeGCloud  func(ctx context.Context, recommendedUSD float64) GCloudAudit
	scanAgentsFn func() []ThirdPartyAgentStatus
}

// DefaultStatePath returns ~/.local/share/agymate/perks_state.json.
func DefaultStatePath() string {
	return filepath.Join(filepath.Dir(config.StatePath()), "perks_state.json")
}

// NewManager constructs a thread-safe perks Manager using default local paths.
func NewManager() *Manager {
	return NewManagerWithPaths(DefaultStatePath(), DefaultKeyFilePath())
}

// NewManagerWithPaths constructs a Manager with custom persistence paths (ideal for tests).
func NewManagerWithPaths(statePath, keyFilePath string) *Manager {
	m := &Manager{
		statePath:    statePath,
		keyFilePath:  keyFilePath,
		apiBaseURL:   defaultGeminiAPIBase,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		nowFn:        time.Now,
		probeGCloud:  ProbeGCloud,
		scanAgentsFn: ScanThirdPartyAgents,
	}
	m.loadStateLocked()
	return m
}

func (m *Manager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *Manager) loadStateLocked() {
	m.state = PerksState{
		PlanTier:          TierAuto,
		MonthlyGCPClaimed: make(map[string]bool),
		ManualChecks:      make(map[string]bool),
	}
	if m.statePath == "" {
		return
	}
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var loaded PerksState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return
	}
	loaded.PlanTier = NormalizeTier(string(loaded.PlanTier))
	if loaded.MonthlyGCPClaimed == nil {
		loaded.MonthlyGCPClaimed = make(map[string]bool)
	}
	if loaded.ManualChecks == nil {
		loaded.ManualChecks = make(map[string]bool)
	}
	m.state = loaded
	if loaded.LastGCloudAudit != nil {
		cp := *loaded.LastGCloudAudit
		m.gcloudCache = &cp
	}
	if loaded.LastKeyVerify != nil {
		cp := *loaded.LastKeyVerify
		m.keyCache = &cp
	}
}

func (m *Manager) saveStateLocked() error {
	if m.statePath == "" {
		return nil
	}
	m.state.UpdatedAt = m.now().Unix()
	if err := os.MkdirAll(filepath.Dir(m.statePath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.statePath)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(m.statePath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, m.statePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ProbeAll runs read-only gcloud audit, local third-party agent scan, and live API key verification (if configured).
func (m *Manager) ProbeAll(ctx context.Context, inputs LiveInputs) Snapshot {
	m.mu.RLock()
	cfgTier := m.state.PlanTier
	probeFn := m.probeGCloud
	scanFn := m.scanAgentsFn
	keyPath := m.keyFilePath
	baseURL := m.apiBaseURL
	hc := m.httpClient
	m.mu.RUnlock()

	effTier := ResolveTier(cfgTier, inputs.AccountPlans, inputs.SubMonthlyOverride)
	spec := SpecForTier(effTier)

	var (
		wg         sync.WaitGroup
		gcAudit    GCloudAudit
		keyStatus  APIKeyStatus
		agentsList []ThirdPartyAgentStatus
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		gcAudit = probeFn(ctx, spec.RecommendedGuardUSD)
	}()
	go func() {
		defer wg.Done()
		agentsList = scanFn()
	}()
	go func() {
		defer wg.Done()
		key, src, envVar := ResolveAPIKey(keyPath)
		if key != "" {
			keyStatus = VerifyAPIKey(ctx, key, src, envVar, baseURL, hc)
		} else {
			keyStatus = APIKeyStatus{
				Configured: false,
				Source:     "none",
				Error:      "尚未配置 GEMINI_API_KEY",
			}
		}
	}()
	wg.Wait()

	m.mu.Lock()
	m.gcloudCache = &gcAudit
	m.keyCache = &keyStatus
	m.agentsCache = agentsList
	gcCopy := gcAudit
	keyCopy := keyStatus
	m.state.LastGCloudAudit = &gcCopy
	m.state.LastKeyVerify = &keyCopy
	_ = m.saveStateLocked()
	m.mu.Unlock()

	return m.Snapshot(inputs)
}

// VerifyCurrentKey tests the currently resolved GEMINI_API_KEY (or an override rawKey if non-empty).
func (m *Manager) VerifyCurrentKey(ctx context.Context, overrideKey string) APIKeyStatus {
	m.mu.RLock()
	keyPath := m.keyFilePath
	baseURL := m.apiBaseURL
	hc := m.httpClient
	m.mu.RUnlock()

	var key, src, envVar string
	if strings.TrimSpace(overrideKey) != "" {
		key = strings.TrimSpace(overrideKey)
		src = "input"
	} else {
		key, src, envVar = ResolveAPIKey(keyPath)
	}
	st := VerifyAPIKey(ctx, key, src, envVar, baseURL, hc)

	if strings.TrimSpace(overrideKey) == "" {
		m.mu.Lock()
		cp := st
		m.keyCache = &cp
		m.state.LastKeyVerify = &cp
		_ = m.saveStateLocked()
		m.mu.Unlock()
	}
	return st
}

// SaveAndVerifyKey persists rawKey to the local 0600 file and optionally verifies it immediately.
func (m *Manager) SaveAndVerifyKey(ctx context.Context, rawKey string, verifyNow bool) (APIKeyStatus, error) {
	m.mu.RLock()
	keyPath := m.keyFilePath
	baseURL := m.apiBaseURL
	hc := m.httpClient
	m.mu.RUnlock()

	if err := SaveAPIKey(keyPath, rawKey); err != nil {
		return APIKeyStatus{}, err
	}
	key := strings.TrimSpace(rawKey)
	var st APIKeyStatus
	if verifyNow {
		st = VerifyAPIKey(ctx, key, "file", "", baseURL, hc)
	} else {
		st = APIKeyStatus{
			Configured: true,
			Source:     "file",
			Masked:     MaskAPIKey(key),
		}
	}
	m.mu.Lock()
	cp := st
	m.keyCache = &cp
	m.state.LastKeyVerify = &cp
	_ = m.saveStateLocked()
	m.mu.Unlock()
	return st, nil
}

// ClearSavedKey removes the locally persisted Gemini API key file and clears verification cache.
func (m *Manager) ClearSavedKey() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ClearAPIKey(m.keyFilePath); err != nil {
		return err
	}
	m.keyCache = nil
	m.state.LastKeyVerify = nil
	return m.saveStateLocked()
}

// UpdateCheckin mutates plan selection, monthly GCP claim toggle, and checklist flags.
func (m *Manager) UpdateCheckin(upd CheckinUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if upd.PlanTier != nil {
		m.state.PlanTier = NormalizeTier(*upd.PlanTier)
	}
	if upd.ClaimCurrentMonth != nil {
		mk := strings.TrimSpace(upd.MonthKey)
		if mk == "" {
			mk = m.now().Format("2006-01")
		}
		if m.state.MonthlyGCPClaimed == nil {
			m.state.MonthlyGCPClaimed = make(map[string]bool)
		}
		m.state.MonthlyGCPClaimed[mk] = *upd.ClaimCurrentMonth
	}
	if upd.AutoApplyEnabled != nil {
		m.state.AutoApplyEnabled = *upd.AutoApplyEnabled
	}
	if upd.PrepayActivated != nil {
		m.state.PrepayActivated = *upd.PrepayActivated
	}
	if len(upd.ManualChecks) > 0 {
		if m.state.ManualChecks == nil {
			m.state.ManualChecks = make(map[string]bool)
		}
		for k, v := range upd.ManualChecks {
			key := strings.TrimSpace(k)
			if key != "" {
				m.state.ManualChecks[key] = v
			}
		}
	}
	return m.saveStateLocked()
}

// CreateBudgetGuard triggers explicit gcloud billing budget creation and refreshes cached audit.
func (m *Manager) CreateBudgetGuard(ctx context.Context, billingAcctID, projectID string, amountUSD float64) (string, GCloudAudit, error) {
	if amountUSD <= 0 {
		return "", GCloudAudit{}, errors.New("预算金额必须大于 0")
	}
	out, err := CreateBudgetGuard(ctx, billingAcctID, projectID, amountUSD)
	if err != nil {
		return out, GCloudAudit{}, err
	}
	m.mu.RLock()
	probeFn := m.probeGCloud
	m.mu.RUnlock()
	audit := probeFn(ctx, amountUSD)
	m.mu.Lock()
	cp := audit
	m.gcloudCache = &cp
	m.state.LastGCloudAudit = &cp
	_ = m.saveStateLocked()
	m.mu.Unlock()
	return out, audit, nil
}

// Snapshot builds a fast, non-blocking Snapshot combining persisted state, cached probes, and live telemetry.
func (m *Manager) Snapshot(inputs LiveInputs) Snapshot {
	now := m.now()
	monthKey := now.Format("2006-01")
	daysLeft := remainingDaysInMonth(now)

	m.mu.RLock()
	st := cloneState(m.state)
	var gcAudit GCloudAudit
	if m.gcloudCache != nil {
		gcAudit = *m.gcloudCache
	}
	var cachedKey *APIKeyStatus
	if m.keyCache != nil {
		cp := *m.keyCache
		cachedKey = &cp
	}
	agents := make([]ThirdPartyAgentStatus, len(m.agentsCache))
	copy(agents, m.agentsCache)
	keyPath := m.keyFilePath
	scanFn := m.scanAgentsFn
	m.mu.RUnlock()

	if len(agents) == 0 && scanFn != nil {
		agents = scanFn()
		m.mu.Lock()
		if len(m.agentsCache) == 0 {
			m.agentsCache = append([]ThirdPartyAgentStatus(nil), agents...)
		}
		m.mu.Unlock()
	}

	effTier := ResolveTier(st.PlanTier, inputs.AccountPlans, inputs.SubMonthlyOverride)
	spec := SpecForTier(effTier)

	if gcAudit.RecommendedBudgetUSD <= 0 {
		gcAudit.RecommendedBudgetUSD = spec.RecommendedGuardUSD
	}
	if gcAudit.BudgetSetupURL == "" {
		gcAudit.BudgetSetupURL = gcpBudgetsURL
	}
	if gcAudit.BudgetCreateCmd == "" {
		targetBilling := gcAudit.ProjectBillingAccount
		if targetBilling == "" {
			targetBilling = gcAudit.PrimaryBillingID
		}
		gcAudit.BudgetCreateCmd = BuildBudgetCreateCommand(targetBilling, gcAudit.ActiveProject, spec.RecommendedGuardUSD)
	}

	// Build API key status reflecting live env/file presence + cached verification result.
	rawKey, src, envVar := ResolveAPIKey(keyPath)
	masked := MaskAPIKey(rawKey)
	keyStatus := APIKeyStatus{
		Configured: rawKey != "",
		Source:     src,
		EnvVarName: envVar,
		Masked:     masked,
	}
	if cachedKey != nil && cachedKey.Masked == masked && rawKey != "" {
		keyStatus.Verified = cachedKey.Verified
		keyStatus.VerifiedAt = cachedKey.VerifiedAt
		keyStatus.LatencyMs = cachedKey.LatencyMs
		keyStatus.ModelCount = cachedKey.ModelCount
		keyStatus.SampleModels = append([]string(nil), cachedKey.SampleModels...)
		keyStatus.HasFrontierModel = cachedKey.HasFrontierModel
		keyStatus.Error = cachedKey.Error
	}

	// Compute Colab utilization value for the current month.
	colabAllowance := spec.ColabMonthlyCCU
	if inputs.Colab.MonthlyAllowance > 0 {
		colabAllowance = inputs.Colab.MonthlyAllowance
	}
	colabBal := inputs.Colab.CurrentBalance
	if colabBal < 0 {
		colabBal = 0
	}
	colabUsed := 0.0
	if inputs.Colab.OK && colabAllowance > colabBal {
		colabUsed = colabAllowance - colabBal
	}
	colabUsedUSD := round2(colabUsed * ccuRetailUSD)
	colabRemUSD := round2(colabBal * ccuRetailUSD)
	colabMonthlyValUSD := round2(colabAllowance * ccuRetailUSD)
	suggestedDailyCCU := 0.0
	if daysLeft > 0 && colabBal > 0 {
		suggestedDailyCCU = round2(colabBal / float64(daysLeft))
	}

	gcpClaimed := st.MonthlyGCPClaimed[monthKey]
	gcpClaimedUSD := 0.0
	if gcpClaimed {
		gcpClaimedUSD = spec.GCPCreditMonthlyUSD
	}
	dockEstUSD := round2(float64(inputs.DockCompletedTasks) * dockTaskEstimateUSD)

	totalExtracted := round2(inputs.AntigravityMonthUSD + colabUsedUSD + gcpClaimedUSD + dockEstUSD)
	totalAvailable := round2(spec.MonthlyUSD + colabMonthlyValUSD + spec.GCPCreditMonthlyUSD)
	netSurplus := round2(totalExtracted - spec.MonthlyUSD)
	roiMult := 0.0
	utilPct := 0.0
	if spec.MonthlyUSD > 0 {
		roiMult = round2(totalExtracted / spec.MonthlyUSD)
		utilPct = round2(math.Min(999, (totalExtracted/spec.MonthlyUSD)*100))
	}

	roi := CombinedROI{
		MonthKey:               monthKey,
		ConfiguredTier:         st.PlanTier,
		EffectiveTier:          effTier,
		PlanLabel:              spec.Label,
		PlanMonthlyUSD:         spec.MonthlyUSD,
		AntigravityMonthUSD:    round2(inputs.AntigravityMonthUSD),
		ColabAllowanceCCU:      colabAllowance,
		ColabBalanceCCU:        round2(colabBal),
		ColabUsedCCU:           round2(colabUsed),
		ColabUsedValueUSD:      colabUsedUSD,
		ColabRemainingValueUSD: colabRemUSD,
		ColabMonthlyValueUSD:   colabMonthlyValUSD,
		ColabSuggestedDailyCCU: suggestedDailyCCU,
		GCPCreditPotentialUSD:  spec.GCPCreditMonthlyUSD,
		GCPCreditClaimedUSD:    gcpClaimedUSD,
		GCPClaimedThisMonth:    gcpClaimed,
		DockCompletedTasks:     inputs.DockCompletedTasks,
		DockEstimatedValueUSD:  dockEstUSD,
		TotalExtractedUSD:      totalExtracted,
		TotalAvailableValueUSD: totalAvailable,
		NetSurplusUSD:          netSurplus,
		ROIMultiple:            roiMult,
		UtilizationPct:         utilPct,
		MonthDaysLeft:          daysLeft,
	}

	// Build 7 independent pool cards.
	installedPilotCount := 0
	installedPilotNames := make([]string, 0, 4)
	geminiCLIInstalled := false
	for _, ag := range agents {
		if ag.EligiblePilot && ag.Installed {
			installedPilotCount++
			installedPilotNames = append(installedPilotNames, ag.Name)
		}
		if ag.ID == "gemini-cli" && ag.Installed {
			geminiCLIInstalled = true
		}
	}

	agStatus := "available"
	if inputs.AntigravityMonthUSD > 0 {
		agStatus = "active"
	}

	dockStatus := "available"
	if inputs.DockCompletedTasks > 0 || inputs.DockRunningTasks > 0 {
		dockStatus = "active"
	} else if !inputs.DockReady {
		dockStatus = "action_needed"
	}

	colabStatus := "action_needed"
	colabMetric := fmt.Sprintf("月基准 %.0f CCU ($%.0f)", colabAllowance, colabMonthlyValUSD)
	if inputs.Colab.OK {
		colabStatus = "active"
		colabMetric = fmt.Sprintf("余 %.0f / %.0f CCU · 建议日耗 %.0f CCU", colabBal, colabAllowance, suggestedDailyCCU)
	}

	gcpStatus := "action_needed"
	gcpMetric := fmt.Sprintf("本月 $%.0f 待领取", spec.GCPCreditMonthlyUSD)
	if gcpClaimed && keyStatus.Verified && gcAudit.HasBudgetGuard {
		gcpStatus = "active"
		gcpMetric = fmt.Sprintf("本月 $%.0f 已入账 · 预算护栏就绪", spec.GCPCreditMonthlyUSD)
	} else if gcpClaimed {
		gcpStatus = "partial"
		gcpMetric = fmt.Sprintf("本月 $%.0f 已打卡 · 建议补预算护栏", spec.GCPCreditMonthlyUSD)
	}

	pilotStatus := "available"
	pilotMetric := "未检测到试点代理 CLI"
	if !spec.ThirdPartyPilot {
		pilotMetric = "需 Ultra 套餐解锁"
	} else if installedPilotCount > 0 {
		pilotStatus = "active"
		pilotMetric = fmt.Sprintf("已装 %d 个：%s", installedPilotCount, strings.Join(installedPilotNames, ", "))
	}

	julesChecked := st.ManualChecks["jules"]
	julesStatus := "available"
	if julesChecked {
		julesStatus = "active"
	}

	ecoChecked := st.ManualChecks["ecosystem"]
	ecoStatus := "available"
	if ecoChecked || geminiCLIInstalled {
		ecoStatus = "active"
	}
	ecoMetric := fmt.Sprintf("Flow %d 积分 · %dTB 云盘", spec.FlowMonthlyCredits, spec.StorageTB)
	if geminiCLIInstalled {
		ecoMetric = fmt.Sprintf("Gemini CLI 就绪 · %s", ecoMetric)
	}

	perksList := []PerkItem{
		{
			ID:                "antigravity",
			Title:             "1. Antigravity 主力编程配额",
			Subtitle:          "桌面端 Agent / Cascade 核心主力池",
			Category:          "agent",
			PoolBadge:         "核心主力池",
			Status:            agStatus,
			MonthlyValueUSD:   spec.MonthlyUSD,
			ExtractedValueUSD: roi.AntigravityMonthUSD,
			MetricText:        fmt.Sprintf("本月等效 API $%s", formatCommaFloat2(roi.AntigravityMonthUSD)),
			Summary:           "由 AgyMate 本地 SQLite 精确核算输入/缓存/输出等值 API 账单，监控 5h 与周配额重置。",
			Detail:            "建议复杂架构设计与核心实现留给 Antigravity，重型调研与机械批量活分流至下方独立池。",
			ActionLabel:       "查看配额总览",
			ActionView:        "overview",
		},
		{
			ID:                "dock",
			Title:             "2. Gemini.app 桌面 Task 后台代理",
			Subtitle:          "独立网页/桌面端额度，零消耗 Antigravity",
			Category:          "agent",
			PoolBadge:         "独立额度池",
			Status:            dockStatus,
			MonthlyValueUSD:   0,
			ExtractedValueUSD: dockEstUSD,
			MetricText:        fmt.Sprintf("已完成 %d 次分流 · 运行中 %d", inputs.DockCompletedTasks, inputs.DockRunningTasks),
			Summary:           "通过 AgyMate 内置 Pure Go GeminiDock 后台派单，把文档/调研/独立脚本交给 Gemini 桌面端 Task 模式。",
			Detail:            "每个挂载目录独立维护对话池与熔断守护，与 Antigravity / API 计费完全隔离。",
			ActionLabel:       "打开派单工作台",
			ActionView:        "dock",
		},
		{
			ID:                "colab",
			Title:             "3. Google Colab 免费云端 GPU 算力",
			Subtitle:          "A100 80G / H100 / L4 / T4 弹性加速",
			Category:          "compute",
			PoolBadge:         "独立算力池",
			Status:            colabStatus,
			MonthlyValueUSD:   colabMonthlyValUSD,
			ExtractedValueUSD: colabUsedUSD,
			MetricText:        colabMetric,
			Summary:           fmt.Sprintf("每月 %.0f CCU（按 PayG 零售价约值 $%.0f），一键部署开源 GGUF 大模型挂载为本地 127.0.0.1 OpenAI API。", colabAllowance, colabMonthlyValUSD),
			Detail:            "内置 VM 端看门狗与防误开护栏，空闲或超时自动释放，防止 CCU 偷跑。",
			ActionLabel:       "进入云算力工作台",
			ActionView:        "colab",
			ExpiresNote:       "月末余量策略因订阅周期而异，建议保持高频使用",
		},
		{
			ID:                "gcp_credits",
			Title:             "4. GCP 与 API 月度赠金",
			Subtitle:          "Google Developer Program 专属月度云赠金",
			Category:          "api",
			PoolBadge:         "独立现金券",
			Status:            gcpStatus,
			MonthlyValueUSD:   spec.GCPCreditMonthlyUSD,
			ExtractedValueUSD: gcpClaimedUSD,
			MetricText:        gcpMetric,
			Summary:           fmt.Sprintf("每月领 $%.0f 云赠金（单月赠金 12 个月内有效），开启自动续领后可直接覆盖 Gemini API / Vertex AI / Cloud Run 费用。", spec.GCPCreditMonthlyUSD),
			Detail:            fmt.Sprintf("切记勾选「Auto-apply future Google Developer Program credits」并设置 $%.0f 预算告警，绝不让信用卡被反薅。", spec.RecommendedGuardUSD),
			ActionLabel:       "打开 AI Studio 领券",
			ActionURL:         aiStudioAPIKeysURL,
			CheckKey:          "gcp_current_month",
			Checked:           gcpClaimed,
			ExpiresNote:       "单笔月度赠金有效期 12 个月，逾期清零",
		},
		{
			ID:                "third_party_pilot",
			Title:             "5. 第三方编程代理独立额度池",
			Subtitle:          "Pi / OpenCode / OpenClaw / Amp / fx / omp / Hermes",
			Category:          "agent",
			PoolBadge:         "试点独立池",
			Status:            pilotStatus,
			MonthlyValueUSD:   0,
			ExtractedValueUSD: 0,
			MetricText:        pilotMetric,
			Summary:           "Google AI Ultra 专属第三方代理月度独立额度池（试点期至 2027-01-09），与 Antigravity / Gemini CLI 额度互不挤占。",
			Detail:            "适合在主力配额吃紧或需要多路终端并发时无缝切换，零额外花销。",
			ActionLabel:       "查看开发者计划",
			ActionURL:         devProgramURL,
			CheckKey:          "third_party",
			Checked:           st.ManualChecks["third_party"],
			ExpiresNote:       "官方试点周期截至 " + pilotEndsDate,
		},
		{
			ID:                "jules",
			Title:             "6. Google Jules 异步云端编程代理",
			Subtitle:          fmt.Sprintf("最高 %d 任务/日 · %d 并发 GitHub PR", spec.JulesDailyTasks, spec.JulesConcurrent),
			Category:          "agent",
			PoolBadge:         "独立异步池",
			Status:            julesStatus,
			MonthlyValueUSD:   0,
			ExtractedValueUSD: 0,
			MetricText:        fmt.Sprintf("%d 任务/日 · %d 并发沙盒", spec.JulesDailyTasks, spec.JulesConcurrent),
			Summary:           "在 Google 云端沙盒里直接克隆仓库、跑测试并提交 PR，把补单测/依赖升级/重构批量丢给云端异步消化。",
			Detail:            "无需占用本机 CPU 与 Antigravity 对话额度，睡前派单醒来审 PR。",
			ActionLabel:       "打开 Jules 控制台",
			ActionURL:         julesURL,
			CheckKey:          "jules",
			Checked:           julesChecked,
		},
		{
			ID:                "ecosystem",
			Title:             "7. 生态权益",
			Subtitle:          fmt.Sprintf("Gemini CLI %d 次/日 · Flow %d 积分 · %dTB 云盘", spec.GeminiCLIDailyReq, spec.FlowMonthlyCredits, spec.StorageTB),
			Category:          "ecosystem",
			PoolBadge:         "生态附赠",
			Status:            ecoStatus,
			MonthlyValueUSD:   0,
			ExtractedValueUSD: 0,
			MetricText:        ecoMetric,
			Summary:           "包含终端 Gemini CLI 独立日额、Flow 视频/创意月度积分、Whisk、Google One 大容量云存储与 YouTube Premium。",
			Detail:            "将音视频素材、长上下文总结与轻量命令行脚本分散到这些独立入口，全面放大订阅回报。",
			ActionLabel:       "打开 Flow 创意工坊",
			ActionURL:         flowURL,
			CheckKey:          "ecosystem",
			Checked:           ecoChecked,
		},
	}

	claimSteps := []ClaimStep{
		{
			Step:        1,
			Title:       "绑定 Google Developer Program 并在 AI Studio 领券",
			Description: fmt.Sprintf("用同一 Google Ultra 账号打开 AI Studio → API Keys → Billing，激活每月 $%.0f GCP/API 赠金；务必勾选「Auto-apply future Google Developer Program credits」实现次月自动入账。", spec.GCPCreditMonthlyUSD),
			ActionLabel: "前往 AI Studio",
			ActionURL:   aiStudioAPIKeysURL,
			CheckKey:    "auto_apply",
			Done:        st.AutoApplyEnabled,
		},
		{
			Step:        2,
			Title:       "理解 $5 预付激活机制（赠金优先扣款）",
			Description: "首次开通 Pay-as-you-go 结算账号时 Google 可能要求 $5 预付验证金；系统扣费顺序为「月度开发者赠金优先消耗」，耗尽前不会动用预付余额或信用卡。",
			ActionLabel: "确认已激活",
			CheckKey:    "prepay_activated",
			Done:        st.PrepayActivated,
		},
		{
			Step:        3,
			Title:       fmt.Sprintf("配置 $%.0f 预算告警护栏（防反薅核心）", spec.RecommendedGuardUSD),
			Description: fmt.Sprintf("通过下方 gcloud 体检或一键创建 $%.0f（月赠金 95%%）预算告警，在 50%%/80%%/95%%/100%% 水位发邮件提醒，防止超额触发真实扣款。", spec.RecommendedGuardUSD),
			ActionLabel: "打开 GCP 预算页",
			ActionURL:   gcpBudgetsURL,
			CheckKey:    "budget_guard",
			Done:        gcAudit.HasBudgetGuard,
		},
		{
			Step:        4,
			Title:       "录入 GEMINI_API_KEY 本地验活并分发给全工具",
			Description: "将 AI Studio 生成的 Key 保存至本地 0600 文件，点击「本地验活」确认模型清单与延迟，再一键复制配置喂给 Gemini CLI / Pi / OpenCode / OpenAI SDK。",
			CheckKey:    "api_key_verified",
			Done:        keyStatus.Verified,
		},
	}

	return Snapshot{
		UpdatedAt:        now.Unix(),
		Plan:             spec,
		ROI:              roi,
		Perks:            perksList,
		ClaimSteps:       claimSteps,
		GCloud:           gcAudit,
		APIKey:           keyStatus,
		ExportSnippets:   BuildExportSnippets(keyPath, keyStatus),
		ThirdPartyAgents: agents,
		PilotEndsDate:    pilotEndsDate,
		State:            st,
	}
}

func cloneState(s PerksState) PerksState {
	out := s
	out.MonthlyGCPClaimed = make(map[string]bool, len(s.MonthlyGCPClaimed))
	for k, v := range s.MonthlyGCPClaimed {
		out.MonthlyGCPClaimed[k] = v
	}
	out.ManualChecks = make(map[string]bool, len(s.ManualChecks))
	for k, v := range s.ManualChecks {
		out.ManualChecks[k] = v
	}
	if s.LastGCloudAudit != nil {
		cp := *s.LastGCloudAudit
		if len(cp.BillingAccounts) > 0 {
			cp.BillingAccounts = append([]BillingAccount(nil), cp.BillingAccounts...)
		}
		if len(cp.Budgets) > 0 {
			budgetsCopy := make([]BillingBudget, len(cp.Budgets))
			for i, b := range cp.Budgets {
				budgetsCopy[i] = b
				if len(b.ThresholdPcts) > 0 {
					budgetsCopy[i].ThresholdPcts = append([]float64(nil), b.ThresholdPcts...)
				}
			}
			cp.Budgets = budgetsCopy
		}
		out.LastGCloudAudit = &cp
	}
	if s.LastKeyVerify != nil {
		cp := *s.LastKeyVerify
		if len(cp.SampleModels) > 0 {
			cp.SampleModels = append([]string(nil), cp.SampleModels...)
		}
		out.LastKeyVerify = &cp
	}
	return out
}

func remainingDaysInMonth(now time.Time) int {
	loc := now.Location()
	firstNext := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, loc)
	lastDay := firstNext.AddDate(0, 0, -1).Day()
	rem := lastDay - now.Day() + 1
	if rem < 1 {
		return 1
	}
	return rem
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func formatCommaFloat2(v float64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	raw := fmt.Sprintf("%.2f", v)
	intPart, fracPart, _ := strings.Cut(raw, ".")
	n := len(intPart)
	if n <= 3 {
		if neg {
			return "-" + raw
		}
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw) + (n-1)/3 + 1)
	if neg {
		b.WriteByte('-')
	}
	rem := n % 3
	if rem > 0 {
		b.WriteString(intPart[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < n; i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	b.WriteByte('.')
	b.WriteString(fracPart)
	return b.String()
}
