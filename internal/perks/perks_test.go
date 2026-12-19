package perks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/colab"
)

func TestResolveTierAndCombinedROI(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManagerWithPaths(filepath.Join(dir, "perks.json"), filepath.Join(dir, "key"))
	mgr.nowFn = func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) }
	mgr.scanAgentsFn = func() []ThirdPartyAgentStatus {
		return []ThirdPartyAgentStatus{{ID: "pi", Name: "Pi Agent", Installed: true, EligiblePilot: true}}
	}

	// Mark current month GCP credit claimed.
	claimed := true
	if err := mgr.UpdateCheckin(CheckinUpdate{ClaimCurrentMonth: &claimed}); err != nil {
		t.Fatalf("UpdateCheckin failed: %v", err)
	}

	snap := mgr.Snapshot(LiveInputs{
		AccountPlans:        []string{"Google AI Ultra"},
		AntigravityMonthUSD: 260.0,
		Colab: colab.Snapshot{
			OK:               true,
			CurrentBalance:   1200.0,
			MonthlyAllowance: 2000.0,
		},
		DockCompletedTasks: 10,
		DockReady:          true,
	})

	if snap.ROI.EffectiveTier != TierUltra20x {
		t.Fatalf("expected TierUltra20x, got %q", snap.ROI.EffectiveTier)
	}
	if snap.ROI.MonthKey != "2026-12" {
		t.Fatalf("expected month 2026-12, got %q", snap.ROI.MonthKey)
	}
	if snap.ROI.MonthDaysLeft != 16 {
		t.Fatalf("expected 16 days left in Dec from Dec 16, got %d", snap.ROI.MonthDaysLeft)
	}
	// Colab used: 800 CCU -> $80; GCP claimed: $100; Dock: 10 * $0.50 = $5; Antigravity: $260 => $445
	if snap.ROI.ColabUsedValueUSD != 80.0 {
		t.Fatalf("expected ColabUsedValueUSD=80, got %.2f", snap.ROI.ColabUsedValueUSD)
	}
	if snap.ROI.TotalExtractedUSD != 445.0 {
		t.Fatalf("expected TotalExtractedUSD=445, got %.2f", snap.ROI.TotalExtractedUSD)
	}
	if snap.ROI.ROIMultiple != 2.23 {
		t.Fatalf("expected ROIMultiple=2.23, got %.2f", snap.ROI.ROIMultiple)
	}
	if len(snap.Perks) != 7 {
		t.Fatalf("expected 7 independent perks, got %d", len(snap.Perks))
	}
	if snap.Perks[3].Title != "4. GCP 与 API 月度赠金" || snap.Perks[6].Title != "7. 生态权益" {
		t.Fatalf("unexpected compact perk titles: %q, %q", snap.Perks[3].Title, snap.Perks[6].Title)
	}
	if got := formatCommaFloat2(6412.42); got != "6,412.42" {
		t.Fatalf("formatCommaFloat2(6412.42) = %q, want 6,412.42", got)
	}
	if len(snap.ClaimSteps) != 4 {
		t.Fatalf("expected 4 claim steps, got %d", len(snap.ClaimSteps))
	}

	// Switching tier to Pro recalculates baseline to $20 and GCP credit to $10.
	proTier := "pro"
	if err := mgr.UpdateCheckin(CheckinUpdate{PlanTier: &proTier}); err != nil {
		t.Fatalf("UpdateCheckin tier failed: %v", err)
	}
	proSnap := mgr.Snapshot(LiveInputs{AntigravityMonthUSD: 30.0})
	if proSnap.ROI.EffectiveTier != TierPro || proSnap.ROI.PlanMonthlyUSD != 20.0 || proSnap.ROI.GCPCreditClaimedUSD != 10.0 {
		t.Fatalf("unexpected pro ROI: %+v", proSnap.ROI)
	}
}

func TestAPIKeySaveMaskAndVerify(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")

	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-goog-api-key")
		if gotHeader == "AIzaSyBadKey1234567890" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"status":"INVALID_ARGUMENT","message":"API key not valid."}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro"},{"name":"models/gemini-2.5-flash"},{"name":"models/veo-3.0"}]}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "gemini_api_key")
	mgr := NewManagerWithPaths(filepath.Join(dir, "perks.json"), keyPath)
	mgr.apiBaseURL = srv.URL
	mgr.httpClient = srv.Client()

	st, err := mgr.SaveAndVerifyKey(context.Background(), "AIzaSyGoodKey_1234567890ABCD", true)
	if err != nil {
		t.Fatalf("SaveAndVerifyKey failed: %v", err)
	}
	if gotHeader != "AIzaSyGoodKey_1234567890ABCD" {
		t.Fatalf("expected x-goog-api-key header, got %q", gotHeader)
	}
	if !st.Verified || st.ModelCount != 3 || !st.HasFrontierModel {
		t.Fatalf("unexpected verified status: %+v", st)
	}
	if st.Masked != "AIzaSy...ABCD" {
		t.Fatalf("unexpected mask: %q", st.Masked)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("expected key file on disk: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("expected 0600 key file mode, got %o", info.Mode().Perm())
	}

	// Verify bad key returns structured error without leaking raw key.
	bad := mgr.VerifyCurrentKey(context.Background(), "AIzaSyBadKey1234567890")
	if bad.Verified || !strings.Contains(bad.Error, "API key not valid") {
		t.Fatalf("expected invalid key error, got %+v", bad)
	}

	// Clear saved key removes file cleanly.
	if err := mgr.ClearSavedKey(); err != nil {
		t.Fatalf("ClearSavedKey failed: %v", err)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("expected key file removed")
	}
}

func TestGCloudJSONParsersAndBudgetCommand(t *testing.T) {
	acct := parseActiveAccountJSON(`[{"account":"dev@example.com","status":"ACTIVE"}]`)
	if acct != "dev@example.com" {
		t.Fatalf("unexpected active account: %q", acct)
	}
	bas := parseBillingAccountsJSON(`[{"name":"billingAccounts/01A2B3-C4D5E6-F78901","displayName":"My Ultra Billing","open":true}]`)
	if len(bas) != 1 || bas[0].ID != "01A2B3-C4D5E6-F78901" || !bas[0].Open {
		t.Fatalf("unexpected billing accounts: %+v", bas)
	}
	linked, id := parseProjectBillingJSON(`{"billingAccountName":"billingAccounts/01A2B3-C4D5E6-F78901","billingEnabled":true}`)
	if !linked || id != "01A2B3-C4D5E6-F78901" {
		t.Fatalf("unexpected project billing: linked=%v id=%q", linked, id)
	}
	budgets := parseBillingBudgetsJSON(`[{"name":"billingAccounts/x/budgets/1","displayName":"Guard","amount":{"specifiedAmount":{"currencyCode":"USD","units":"95","nanos":0}},"thresholdRules":[{"thresholdPercent":0.8},{"thresholdPercent":0.95}]}]`)
	if len(budgets) != 1 || budgets[0].AmountUSD != 95 || len(budgets[0].ThresholdPcts) != 2 {
		t.Fatalf("unexpected budgets: %+v", budgets)
	}
	cmd := BuildBudgetCreateCommand("01A2B3-C4D5E6-F78901", "my-ai-proj", 95)
	if !strings.Contains(cmd, "--billing-account=01A2B3-C4D5E6-F78901") ||
		!strings.Contains(cmd, "--budget-amount=95USD") ||
		!strings.Contains(cmd, "--filter-projects=projects/my-ai-proj") {
		t.Fatalf("unexpected budget command:\n%s", cmd)
	}
}
