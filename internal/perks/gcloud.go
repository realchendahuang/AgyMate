package perks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	aiStudioAPIKeysURL = "https://aistudio.google.com/apikey"
	devProgramURL      = "https://developers.google.com/program"
	gcpBudgetsURL      = "https://console.cloud.google.com/billing/budgets"
	julesURL           = "https://jules.google.com/"
	flowURL            = "https://labs.google/fx/tools/flow"
)

var (
	billingIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{3,40}$`)
	projectIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{3,40}$`)
	safeShellRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

func hostHomeDir() string {
	if h := strings.TrimSpace(config.HostHomeDir()); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func posixQuoteIfNeeded(s string) string {
	if safeShellRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// FindGCloudBinary searches PATH and standard SDK locations for the `gcloud` binary.
func FindGCloudBinary() string {
	if p, err := exec.LookPath("gcloud"); err == nil && p != "" {
		return p
	}
	home := hostHomeDir()
	var candidates []string
	if runtime.GOOS == "windows" {
		if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "Google", "Cloud SDK", "google-cloud-sdk", "bin", "gcloud.cmd"))
		}
	} else {
		if home != "" {
			candidates = append(candidates,
				filepath.Join(home, "google-cloud-sdk", "bin", "gcloud"),
				filepath.Join(home, ".local", "google-cloud-sdk", "bin", "gcloud"),
			)
		}
		candidates = append(candidates,
			"/opt/homebrew/share/google-cloud-sdk/bin/gcloud",
			"/opt/homebrew/bin/gcloud",
			"/usr/local/share/google-cloud-sdk/bin/gcloud",
			"/usr/local/bin/gcloud",
			"/usr/bin/gcloud",
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// ProbeGCloud runs read-only local gcloud checks to verify auth, billing accounts, project link,
// and existing billing budgets so users can guard against accidental charges once monthly credits deplete.
func ProbeGCloud(ctx context.Context, recommendedBudgetUSD float64) GCloudAudit {
	if recommendedBudgetUSD <= 0 {
		recommendedBudgetUSD = 95.0
	}
	audit := GCloudAudit{
		RecommendedBudgetUSD: recommendedBudgetUSD,
		BudgetSetupURL:       gcpBudgetsURL,
		CheckedAt:            time.Now().Unix(),
	}
	bin := FindGCloudBinary()
	if bin == "" {
		audit.Error = "未检测到 gcloud CLI（可选安装：brew install --cask google-cloud-sdk）"
		audit.BudgetCreateCmd = BuildBudgetCreateCommand("<BILLING_ACCOUNT_ID>", "", recommendedBudgetUSD)
		return audit
	}
	audit.Installed = true
	audit.BinaryPath = bin

	// 1-3. Run independent read-only gcloud checks concurrently to keep refresh snappy.
	var (
		wg         sync.WaitGroup
		acctOut    string
		acctErr    error
		projOut    string
		projErr    error
		billingOut string
		billingErr error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		acctOut, acctErr = runGCloud(ctx, bin, 5*time.Second, "auth", "list", "--filter=status:ACTIVE", "--format=json")
	}()
	go func() {
		defer wg.Done()
		projOut, projErr = runGCloud(ctx, bin, 5*time.Second, "config", "get-value", "project")
	}()
	go func() {
		defer wg.Done()
		billingOut, billingErr = runGCloud(ctx, bin, 6*time.Second, "billing", "accounts", "list", "--format=json")
	}()
	wg.Wait()

	if acctErr == nil {
		audit.ActiveAccount = parseActiveAccountJSON(acctOut)
	}
	if projErr == nil {
		proj := strings.TrimSpace(projOut)
		if proj != "" && !strings.EqualFold(proj, "(unset)") {
			audit.ActiveProject = proj
		}
	}
	if billingErr == nil {
		audit.BillingAccounts = parseBillingAccountsJSON(billingOut)
		for _, ba := range audit.BillingAccounts {
			if ba.Open {
				audit.PrimaryBillingID = ba.ID
				break
			}
		}
		if audit.PrimaryBillingID == "" && len(audit.BillingAccounts) > 0 {
			audit.PrimaryBillingID = audit.BillingAccounts[0].ID
		}
	} else if audit.ActiveAccount == "" {
		audit.Error = "gcloud 尚未登录，请先执行 `gcloud auth login`"
	} else {
		audit.Error = fmt.Sprintf("读取结算账号失败：%s", compactErr(billingErr))
	}

	// 4. Project billing link
	if audit.ActiveProject != "" {
		if out, err := runGCloud(ctx, bin, 6*time.Second, "billing", "projects", "describe", audit.ActiveProject, "--format=json"); err == nil {
			linked, acct := parseProjectBillingJSON(out)
			audit.ProjectBillingLinked = linked
			audit.ProjectBillingAccount = acct
			if audit.PrimaryBillingID == "" && acct != "" {
				audit.PrimaryBillingID = acct
			}
		}
	}

	// 5. Budgets on primary billing account
	targetBilling := audit.ProjectBillingAccount
	if targetBilling == "" {
		targetBilling = audit.PrimaryBillingID
	}
	if targetBilling != "" {
		if out, err := runGCloud(ctx, bin, 6*time.Second, "billing", "budgets", "list", "--billing-account="+targetBilling, "--format=json"); err == nil {
			audit.Budgets = parseBillingBudgetsJSON(out)
			for _, b := range audit.Budgets {
				currOK := b.CurrencyCode == "" || strings.EqualFold(b.CurrencyCode, "USD")
				if currOK && b.AmountUSD > 0 && b.AmountUSD <= recommendedBudgetUSD*1.15 {
					audit.HasBudgetGuard = true
					break
				}
			}
		}
	}

	billingPlaceholder := targetBilling
	if billingPlaceholder == "" {
		billingPlaceholder = "<BILLING_ACCOUNT_ID>"
	}
	audit.BudgetCreateCmd = BuildBudgetCreateCommand(billingPlaceholder, audit.ActiveProject, recommendedBudgetUSD)
	return audit
}

// BuildBudgetCreateCommand renders a safe copy-ready `gcloud billing budgets create` command
// with 50%/80%/95%/100% alert thresholds so users get warned before hitting their credit card.
func BuildBudgetCreateCommand(billingAcctID, projectID string, amountUSD float64) string {
	if amountUSD <= 0 {
		amountUSD = 95
	}
	acct := strings.TrimSpace(billingAcctID)
	acctArg := acct
	if acct == "" || acct == "<BILLING_ACCOUNT_ID>" {
		acctArg = "<BILLING_ACCOUNT_ID>"
	} else {
		acctArg = posixQuoteIfNeeded(acct)
	}
	amtStr := fmt.Sprintf("%.0fUSD", amountUSD)
	parts := []string{
		"gcloud billing budgets create",
		"--billing-account=" + acctArg,
		fmt.Sprintf("--display-name=\"AgyMate-Monthly-Credit-Guard-$%.0f\"", amountUSD),
		"--budget-amount=" + amtStr,
		"--credit-types-treatment=include-all-credits",
		"--threshold-rule=percent=0.5",
		"--threshold-rule=percent=0.8",
		"--threshold-rule=percent=0.95",
		"--threshold-rule=percent=1.0",
	}
	if proj := strings.TrimSpace(projectID); proj != "" && projectIDRe.MatchString(proj) {
		parts = append(parts, "--filter-projects=projects/"+posixQuoteIfNeeded(proj))
	}
	return strings.Join(parts, " \\\n  ")
}

// CreateBudgetGuard executes `gcloud billing budgets create` directly (no shell) on explicit user request.
func CreateBudgetGuard(ctx context.Context, billingAcctID, projectID string, amountUSD float64) (string, error) {
	bin := FindGCloudBinary()
	if bin == "" {
		return "", errors.New("未检测到 gcloud CLI，请先安装 Google Cloud SDK 或在 Cloud Console 手动设置预算告警")
	}
	acct := strings.TrimPrefix(strings.TrimSpace(billingAcctID), "billingAccounts/")
	if !billingIDRe.MatchString(acct) {
		return "", fmt.Errorf("无效的结算账号 ID：%q", billingAcctID)
	}
	if amountUSD < 1 || amountUSD > 10000 {
		return "", fmt.Errorf("预算金额超出合理范围 (1~10000 USD): %.2f", amountUSD)
	}
	args := []string{
		"billing", "budgets", "create",
		"--billing-account=" + acct,
		fmt.Sprintf("--display-name=AgyMate-Monthly-Credit-Guard-$%.0f", amountUSD),
		fmt.Sprintf("--budget-amount=%.0fUSD", amountUSD),
		"--credit-types-treatment=include-all-credits",
		"--threshold-rule=percent=0.5",
		"--threshold-rule=percent=0.8",
		"--threshold-rule=percent=0.95",
		"--threshold-rule=percent=1.0",
		"--format=json",
	}
	if proj := strings.TrimSpace(projectID); proj != "" {
		if !projectIDRe.MatchString(proj) {
			return "", fmt.Errorf("无效的 GCP Project ID：%q", projectID)
		}
		args = append(args, "--filter-projects=projects/"+proj)
	}
	out, err := runGCloud(ctx, bin, 15*time.Second, args...)
	if err != nil {
		return out, fmt.Errorf("创建预算告警失败：%s", compactErr(err))
	}
	return strings.TrimSpace(out), nil
}

func runGCloud(ctx context.Context, bin string, timeout time.Duration, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, args...)
	env := make([]string, 0, len(os.Environ())+2)
	home := hostHomeDir()
	for _, kv := range os.Environ() {
		if home != "" && strings.HasPrefix(kv, "HOME=") {
			continue
		}
		env = append(env, kv)
	}
	if home != "" {
		env = append(env, "HOME="+home)
	}
	env = append(env, "CLOUDSDK_CORE_DISABLE_PROMPTS=1")
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), errors.New(msg)
	}
	return stdout.String(), nil
}

func parseActiveAccountJSON(raw string) string {
	var rows []struct {
		Account string `json:"account"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return ""
	}
	for _, r := range rows {
		if strings.EqualFold(r.Status, "ACTIVE") && strings.TrimSpace(r.Account) != "" {
			return strings.TrimSpace(r.Account)
		}
	}
	if len(rows) > 0 {
		return strings.TrimSpace(rows[0].Account)
	}
	return ""
}

func parseBillingAccountsJSON(raw string) []BillingAccount {
	var rows []struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
		Open        bool   `json:"open"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil
	}
	out := make([]BillingAccount, 0, len(rows))
	for _, r := range rows {
		id := strings.TrimPrefix(strings.TrimSpace(r.Name), "billingAccounts/")
		out = append(out, BillingAccount{
			Name:        strings.TrimSpace(r.Name),
			ID:          id,
			DisplayName: strings.TrimSpace(r.DisplayName),
			Open:        r.Open,
		})
	}
	return out
}

func parseProjectBillingJSON(raw string) (bool, string) {
	var obj struct {
		BillingAccountName string `json:"billingAccountName"`
		BillingEnabled     bool   `json:"billingEnabled"`
	}
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return false, ""
	}
	id := strings.TrimPrefix(strings.TrimSpace(obj.BillingAccountName), "billingAccounts/")
	return obj.BillingEnabled && id != "", id
}

func parseBillingBudgetsJSON(raw string) []BillingBudget {
	var rows []struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
		Amount      struct {
			SpecifiedAmount struct {
				CurrencyCode string `json:"currencyCode"`
				Units        string `json:"units"`
				Nanos        int64  `json:"nanos"`
			} `json:"specifiedAmount"`
		} `json:"amount"`
		ThresholdRules []struct {
			ThresholdPercent float64 `json:"thresholdPercent"`
		} `json:"thresholdRules"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil
	}
	out := make([]BillingBudget, 0, len(rows))
	for _, r := range rows {
		units, _ := strconv.ParseFloat(strings.TrimSpace(r.Amount.SpecifiedAmount.Units), 64)
		amt := units + float64(r.Amount.SpecifiedAmount.Nanos)/1e9
		pcts := make([]float64, 0, len(r.ThresholdRules))
		for _, tr := range r.ThresholdRules {
			pcts = append(pcts, tr.ThresholdPercent*100)
		}
		out = append(out, BillingBudget{
			Name:          strings.TrimSpace(r.Name),
			DisplayName:   strings.TrimSpace(r.DisplayName),
			AmountUSD:     amt,
			CurrencyCode:  strings.TrimSpace(r.Amount.SpecifiedAmount.CurrencyCode),
			ThresholdPcts: pcts,
		})
	}
	return out
}

func compactErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	lines := strings.Split(s, "\n")
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			if len(ln) > 180 {
				return ln[:180] + "…"
			}
			return ln
		}
	}
	return s
}
