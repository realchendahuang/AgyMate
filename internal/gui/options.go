// Package gui implements AgyMate's standalone macOS desktop companion using Wails v3,
// adopting a clean separation between platform-independent assets/proxy/bridge logic
// and the darwin/cgo Wails v3 runtime:
//   - Embedded Go Hub (or seamless attachment to an existing local Hub) with fresh
//     Wails Assets.Handler serving this binary's embedded Tone UI frontend
//   - Dual-window experience: left-click menu bar icon opens a non-activating Quick Panel
//     (NSPanel); full dashboard opens in a standalone MacTitleBarHiddenInset window
//   - Native macOS Application Menu (preserving Cmd+C/V/X/A/Z), SingleInstance lock,
//     monochrome template tray icon, and live background quota/cost status updates
package gui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/hub"
)

// ErrDesktopUnsupported is returned by Run on platforms without macOS CGO Wails support.
var ErrDesktopUnsupported = errors.New("agymate-desktop requires macOS with CGO enabled (darwin/cgo); use the 'agymate' CLI binary on this platform")

// Options configures the desktop companion startup.
type Options struct {
	ListenAddr string
	StartTray  bool // start minimized to the menu bar without immediately showing the main window
}

// allowedDesktopViews enumerates every valid frontend navigation view name accepted
// by /_desktop/open-main and showMain(view). Any value outside this strict whitelist
// is rejected to prevent ExecJS / CSS selector injection.
var allowedDesktopViews = map[string]struct{}{
	"overview":  {},
	"telemetry": {},
	"sessions":  {},
	"doctor":    {},
	"storage":   {},
	"settings":  {},
}

// ValidateDesktopView normalizes and validates a requested desktop main-window view name.
// Empty string is valid and means "focus main window without switching tabs".
func ValidateDesktopView(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", true
	}
	v = strings.ToLower(v)
	if _, ok := allowedDesktopViews[v]; !ok {
		return "", false
	}
	return v, true
}

// buildShowMainJS returns a safe, injection-proof JavaScript snippet that clicks the
// navigation tab for view, or ("", false) if view is empty or not in the whitelist.
func buildShowMainJS(view string) (string, bool) {
	v, ok := ValidateDesktopView(view)
	if !ok || v == "" {
		return "", false
	}
	viewJSON, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf(
		`(function(v){var el=document.querySelector('#main-nav [data-view="'+v+'"], #mobile-nav [data-view="'+v+'"]');if(el)el.click();})(%s)`,
		string(viewJSON),
	), true
}

// validateExternalURL ensures only well-formed http/https URLs without control characters
// can be handed to the OS browser opener.
func validateExternalURL(raw string) (string, bool) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", false
	}
	for _, r := range u {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return "", false
	}
	return parsed.String(), true
}

func formatTraySummary(ov hub.OverviewPayload) (menuLine string, tooltip string) {
	online := 0
	for _, inst := range ov.Instances {
		if inst.LiveState != "" && inst.LiveState != "offline" {
			online++
		}
	}
	total := len(ov.Instances)

	minQuota := -1.0
	for _, acct := range ov.Accounts {
		for _, b := range acct.Buckets {
			if b.Disabled {
				continue
			}
			if minQuota < 0 || b.RemainingPct < minQuota {
				minQuota = b.RemainingPct
			}
		}
	}

	costStr := fmt.Sprintf("$%.2f", ov.TodaySummary.TotalUSD)
	if strings.EqualFold(ov.Pricing.Currency, "CNY") && ov.Pricing.USDToCNY > 0 {
		costStr = fmt.Sprintf("¥%.2f", ov.TodaySummary.TotalUSD*ov.Pricing.USDToCNY)
	}

	parts := []string{
		fmt.Sprintf("今日 %s", costStr),
		fmt.Sprintf("%d/%d 在线", online, total),
	}
	if minQuota >= 0 {
		parts = append(parts, fmt.Sprintf("最低配额 %d%%", int(math.Round(minQuota))))
	}
	line := strings.Join(parts, " · ")
	return line, "AgyMate · " + line
}
