// Package perks tracks Google AI Ultra / Pro full-suite entitlements, combined monthly ROI,
// local gcloud billing/budget safety audits, GEMINI_API_KEY verification & export snippets,
// and third-party coding agent pilot readiness.
package perks

import (
	"strings"

	"github.com/realchendahuang/AgyMate/internal/colab"
)

// PlanTier selects or overrides the active Google AI subscription tier.
type PlanTier string

const (
	TierAuto     PlanTier = "auto"
	TierUltra20x PlanTier = "ultra_20x"
	TierUltra5x  PlanTier = "ultra_5x"
	TierPro      PlanTier = "pro"
)

// PlanSpec defines the published monthly allowance parameters for a Google AI tier.
type PlanSpec struct {
	Tier                PlanTier `json:"tier"`
	Label               string   `json:"label"`
	MonthlyUSD          float64  `json:"monthlyUsd"`
	GCPCreditMonthlyUSD float64  `json:"gcpCreditMonthlyUsd"`
	RecommendedGuardUSD float64  `json:"recommendedGuardUsd"`
	ColabMonthlyCCU     float64  `json:"colabMonthlyCcu"`
	ColabMonthlyUSD     float64  `json:"colabMonthlyUsd"`
	JulesDailyTasks     int      `json:"julesDailyTasks"`
	JulesConcurrent     int      `json:"julesConcurrent"`
	FlowMonthlyCredits  int      `json:"flowMonthlyCredits"`
	StorageTB           int      `json:"storageTb"`
	GeminiCLIDailyReq   int      `json:"geminiCliDailyReq"`
	ThirdPartyPilot     bool     `json:"thirdPartyPilot"`
	YouTubePremium      bool     `json:"youtubePremium"`
}

// SpecForTier returns the canonical PlanSpec for a resolved tier (defaulting to Ultra 20x).
func SpecForTier(tier PlanTier) PlanSpec {
	switch NormalizeTier(string(tier)) {
	case TierPro:
		return PlanSpec{
			Tier:                TierPro,
			Label:               "Google AI Pro ($20/月)",
			MonthlyUSD:          20.0,
			GCPCreditMonthlyUSD: 10.0,
			RecommendedGuardUSD: 9.0,
			ColabMonthlyCCU:     100.0,
			ColabMonthlyUSD:     10.0,
			JulesDailyTasks:     100,
			JulesConcurrent:     15,
			FlowMonthlyCredits:  1000,
			StorageTB:           2,
			GeminiCLIDailyReq:   1500,
			ThirdPartyPilot:     false,
			YouTubePremium:      false,
		}
	case TierUltra5x:
		return PlanSpec{
			Tier:                TierUltra5x,
			Label:               "Google AI Ultra 5x ($100/月)",
			MonthlyUSD:          100.0,
			GCPCreditMonthlyUSD: 40.0,
			RecommendedGuardUSD: 38.0,
			ColabMonthlyCCU:     1000.0,
			ColabMonthlyUSD:     100.0,
			JulesDailyTasks:     200,
			JulesConcurrent:     30,
			FlowMonthlyCredits:  12500,
			StorageTB:           10,
			GeminiCLIDailyReq:   2000,
			ThirdPartyPilot:     true,
			YouTubePremium:      true,
		}
	default:
		return PlanSpec{
			Tier:                TierUltra20x,
			Label:               "Google AI Ultra 20x ($200/月)",
			MonthlyUSD:          200.0,
			GCPCreditMonthlyUSD: 100.0,
			RecommendedGuardUSD: 95.0,
			ColabMonthlyCCU:     2000.0,
			ColabMonthlyUSD:     200.0,
			JulesDailyTasks:     300,
			JulesConcurrent:     60,
			FlowMonthlyCredits:  25000,
			StorageTB:           30,
			GeminiCLIDailyReq:   2000,
			ThirdPartyPilot:     true,
			YouTubePremium:      true,
		}
	}
}

// NormalizeTier normalizes user input into a supported PlanTier.
func NormalizeTier(raw string) PlanTier {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ultra_20x", "ultra20x", "ultra", "200":
		return TierUltra20x
	case "ultra_5x", "ultra5x", "100":
		return TierUltra5x
	case "pro", "20":
		return TierPro
	case "", "auto":
		return TierAuto
	default:
		return TierAuto
	}
}

// ResolveTier resolves TierAuto using detected Antigravity account plans and optional monthly override.
func ResolveTier(configured PlanTier, accountPlans []string, subOverrideUSD float64) PlanTier {
	if configured != "" && configured != TierAuto {
		return NormalizeTier(string(configured))
	}
	if subOverrideUSD > 0 {
		switch {
		case subOverrideUSD >= 150:
			return TierUltra20x
		case subOverrideUSD >= 60:
			return TierUltra5x
		case subOverrideUSD >= 10:
			return TierPro
		}
	}
	hasPro := false
	for _, p := range accountPlans {
		lp := strings.ToLower(strings.TrimSpace(p))
		if strings.Contains(lp, "ultra") {
			if strings.Contains(lp, "5x") {
				return TierUltra5x
			}
			return TierUltra20x
		}
		if strings.Contains(lp, "pro") {
			hasPro = true
		}
	}
	if hasPro {
		return TierPro
	}
	return TierUltra20x
}

// ClaimStep describes one actionable step in the AI Studio / GCP monthly credit claim workflow.
type ClaimStep struct {
	Step        int    `json:"step"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ActionLabel string `json:"actionLabel,omitempty"`
	ActionURL   string `json:"actionUrl,omitempty"`
	CheckKey    string `json:"checkKey,omitempty"`
	Done        bool   `json:"done"`
}

// PerkItem represents one independent quota/credit pool in the Google AI Ultra mental model.
type PerkItem struct {
	ID                string  `json:"id"`
	Title             string  `json:"title"`
	Subtitle          string  `json:"subtitle"`
	Category          string  `json:"category"`  // compute | api | agent | ecosystem
	PoolBadge         string  `json:"poolBadge"` // e.g. "独立额度池"
	Status            string  `json:"status"`    // active | action_needed | available | partial
	MonthlyValueUSD   float64 `json:"monthlyValueUsd"`
	ExtractedValueUSD float64 `json:"extractedValueUsd"`
	MetricText        string  `json:"metricText"`
	Summary           string  `json:"summary"`
	Detail            string  `json:"detail"`
	ActionLabel       string  `json:"actionLabel,omitempty"`
	ActionURL         string  `json:"actionUrl,omitempty"`
	ActionView        string  `json:"actionView,omitempty"` // internal AgyMate view: colab | dock | overview
	CheckKey          string  `json:"checkKey,omitempty"`
	Checked           bool    `json:"checked,omitempty"`
	ExpiresNote       string  `json:"expiresNote,omitempty"`
}

// BillingAccount holds parsed output from `gcloud billing accounts list --format=json`.
type BillingAccount struct {
	Name        string `json:"name"`
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Open        bool   `json:"open"`
}

// BillingBudget holds parsed output from `gcloud billing budgets list --format=json`.
type BillingBudget struct {
	Name          string    `json:"name"`
	DisplayName   string    `json:"displayName"`
	AmountUSD     float64   `json:"amountUsd"`
	CurrencyCode  string    `json:"currencyCode"`
	ThresholdPcts []float64 `json:"thresholdPcts,omitempty"`
}

// GCloudAudit represents a read-only local gcloud / GCP billing / budget guard audit.
type GCloudAudit struct {
	Installed             bool             `json:"installed"`
	BinaryPath            string           `json:"binaryPath,omitempty"`
	ActiveAccount         string           `json:"activeAccount,omitempty"`
	ActiveProject         string           `json:"activeProject,omitempty"`
	BillingAccounts       []BillingAccount `json:"billingAccounts,omitempty"`
	PrimaryBillingID      string           `json:"primaryBillingId,omitempty"`
	ProjectBillingLinked  bool             `json:"projectBillingLinked"`
	ProjectBillingAccount string           `json:"projectBillingAccount,omitempty"`
	Budgets               []BillingBudget  `json:"budgets,omitempty"`
	HasBudgetGuard        bool             `json:"hasBudgetGuard"`
	RecommendedBudgetUSD  float64          `json:"recommendedBudgetUsd"`
	BudgetCreateCmd       string           `json:"budgetCreateCmd,omitempty"`
	BudgetSetupURL        string           `json:"budgetSetupUrl"`
	CheckedAt             int64            `json:"checkedAt"`
	Error                 string           `json:"error,omitempty"`
}

// APIKeyStatus captures masked local GEMINI_API_KEY configuration and live probe status.
type APIKeyStatus struct {
	Configured       bool     `json:"configured"`
	Source           string   `json:"source"` // env | file | none
	EnvVarName       string   `json:"envVarName,omitempty"`
	Masked           string   `json:"masked,omitempty"`
	Verified         bool     `json:"verified"`
	VerifiedAt       int64    `json:"verifiedAt,omitempty"`
	LatencyMs        int64    `json:"latencyMs,omitempty"`
	ModelCount       int      `json:"modelCount,omitempty"`
	SampleModels     []string `json:"sampleModels,omitempty"`
	HasFrontierModel bool     `json:"hasFrontierModel"`
	Error            string   `json:"error,omitempty"`
}

// ExportSnippet is a copy-ready configuration snippet for a developer tool.
type ExportSnippet struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Language    string `json:"language"`
	Content     string `json:"content"`
}

// ThirdPartyAgentStatus reports local availability of tools eligible for Google AI Ultra's
// independent third-party coding agent pilot pool (valid through 2027-01-09).
type ThirdPartyAgentStatus struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Command       string `json:"command"`
	Installed     bool   `json:"installed"`
	Path          string `json:"path,omitempty"`
	EligiblePilot bool   `json:"eligiblePilot"`
	Category      string `json:"category"` // pilot | google_cli | jules_prereq
	Note          string `json:"note"`
}

// PerksState is persisted locally in ~/.local/share/agymate/perks_state.json (mode 0600).
type PerksState struct {
	PlanTier          PlanTier        `json:"planTier"`
	MonthlyGCPClaimed map[string]bool `json:"monthlyGcpClaimed,omitempty"`
	AutoApplyEnabled  bool            `json:"autoApplyEnabled"`
	PrepayActivated   bool            `json:"prepayActivated"`
	ManualChecks      map[string]bool `json:"manualChecks,omitempty"`
	LastKeyVerify     *APIKeyStatus   `json:"lastKeyVerify,omitempty"`
	LastGCloudAudit   *GCloudAudit    `json:"lastGCloudAudit,omitempty"`
	UpdatedAt         int64           `json:"updatedAt"`
}

// LiveInputs supplies live telemetry from other AgyMate subsystems when assembling Snapshot.
type LiveInputs struct {
	AccountPlans        []string
	AntigravityMonthUSD float64
	SubMonthlyOverride  float64
	Colab               colab.Snapshot
	DockCompletedTasks  int
	DockRunningTasks    int
	DockReady           bool
}

// CombinedROI rolls up all quantifiable monthly value extracted across the Google AI Ultra suite.
type CombinedROI struct {
	MonthKey               string   `json:"monthKey"`
	ConfiguredTier         PlanTier `json:"configuredTier"`
	EffectiveTier          PlanTier `json:"effectiveTier"`
	PlanLabel              string   `json:"planLabel"`
	PlanMonthlyUSD         float64  `json:"planMonthlyUsd"`
	AntigravityMonthUSD    float64  `json:"antigravityMonthUsd"`
	ColabAllowanceCCU      float64  `json:"colabAllowanceCcu"`
	ColabBalanceCCU        float64  `json:"colabBalanceCcu"`
	ColabUsedCCU           float64  `json:"colabUsedCcu"`
	ColabUsedValueUSD      float64  `json:"colabUsedValueUsd"`
	ColabRemainingValueUSD float64  `json:"colabRemainingValueUsd"`
	ColabMonthlyValueUSD   float64  `json:"colabMonthlyValueUsd"`
	ColabSuggestedDailyCCU float64  `json:"colabSuggestedDailyCcu"`
	GCPCreditPotentialUSD  float64  `json:"gcpCreditPotentialUsd"`
	GCPCreditClaimedUSD    float64  `json:"gcpCreditClaimedUsd"`
	GCPClaimedThisMonth    bool     `json:"gcpClaimedThisMonth"`
	DockCompletedTasks     int      `json:"dockCompletedTasks"`
	DockEstimatedValueUSD  float64  `json:"dockEstimatedValueUsd"`
	TotalExtractedUSD      float64  `json:"totalExtractedUsd"`
	TotalAvailableValueUSD float64  `json:"totalAvailableValueUsd"`
	NetSurplusUSD          float64  `json:"netSurplusUsd"`
	ROIMultiple            float64  `json:"roiMultiple"`
	UtilizationPct         float64  `json:"utilizationPct"`
	MonthDaysLeft          int      `json:"monthDaysLeft"`
}

// Snapshot is the complete JSON payload returned by GET /api/perks and `agymate perks --json`.
type Snapshot struct {
	UpdatedAt        int64                   `json:"updatedAt"`
	Plan             PlanSpec                `json:"plan"`
	ROI              CombinedROI             `json:"roi"`
	Perks            []PerkItem              `json:"perks"`
	ClaimSteps       []ClaimStep             `json:"claimSteps"`
	GCloud           GCloudAudit             `json:"gcloud"`
	APIKey           APIKeyStatus            `json:"apiKey"`
	ExportSnippets   []ExportSnippet         `json:"exportSnippets"`
	ThirdPartyAgents []ThirdPartyAgentStatus `json:"thirdPartyAgents"`
	PilotEndsDate    string                  `json:"pilotEndsDate"`
	State            PerksState              `json:"state"`
}

// CheckinUpdate carries user-toggled perks checklist and plan preference changes.
type CheckinUpdate struct {
	PlanTier          *string         `json:"planTier,omitempty"`
	ClaimCurrentMonth *bool           `json:"claimCurrentMonth,omitempty"`
	MonthKey          string          `json:"monthKey,omitempty"`
	AutoApplyEnabled  *bool           `json:"autoApplyEnabled,omitempty"`
	PrepayActivated   *bool           `json:"prepayActivated,omitempty"`
	ManualChecks      map[string]bool `json:"manualChecks,omitempty"`
}
