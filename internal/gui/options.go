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

// Tone UI v12.0 (TN-BRAND-111) Radix Sand window canvas RGB values (--tone-bg)
// used by native desktop window backing to prevent startup white/black flash.
const (
	toneWindowBgLightR uint8 = 0xf7 // #f7f7f5
	toneWindowBgLightG uint8 = 0xf7
	toneWindowBgLightB uint8 = 0xf5

	toneWindowBgDarkR uint8 = 0x11 // #111110
	toneWindowBgDarkG uint8 = 0x11
	toneWindowBgDarkB uint8 = 0x10

	tonePanelCornerRadius float64 = 16 // --tone-radius-lg (16px)
)

// toneWindowBackgroundRGB returns the Tone UI Radix Sand --tone-bg RGB triplet
// matching the active light (#f7f7f5) or dark (#111110) OS appearance.
func toneWindowBackgroundRGB(dark bool) (r, g, b uint8) {
	if dark {
		return toneWindowBgDarkR, toneWindowBgDarkG, toneWindowBgDarkB
	}
	return toneWindowBgLightR, toneWindowBgLightG, toneWindowBgLightB
}

// allowedDesktopViews enumerates every valid frontend navigation view name accepted
// by /_desktop/open-main and showMain(view). Any value outside this strict whitelist
// is rejected to prevent ExecJS / CSS selector injection.
var allowedDesktopViews = map[string]struct{}{
	"overview":  {},
	"telemetry": {},
	"sessions":  {},
	"dock":      {},
	"colab":     {},
	"perks":     {},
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
		`(function(v){function go(){var el=document.querySelector('#main-nav [data-view="'+v+'"], #mobile-nav [data-view="'+v+'"]');if(el)el.click();}if(document.readyState==='loading'){document.addEventListener('DOMContentLoaded',go,{once:true});}else{go();}})(%s)`,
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
	if ov.Dock != nil {
		if ov.Dock.Health.Paused {
			parts = append(parts, "子代理熔断")
		} else if len(ov.Dock.RunningTasks) > 0 {
			parts = append(parts, fmt.Sprintf("子代理 %d 运行", len(ov.Dock.RunningTasks)))
		}
	}
	line := strings.Join(parts, " · ")
	return line, "AgyMate · " + line
}

// FormatMenuBarQuotaLabel returns a compact glanceable quota label (e.g. "G5h 62%", "C5h 40%", "Gw 18%")
// for the macOS menu bar item, picking the lowest active quota bucket across accounts.
// Returns "" when no valid active bucket is available.
func FormatMenuBarQuotaLabel(ov hub.OverviewPayload) string {
	bestPct := -1.0
	bestRank := 99
	bestGroup := 99
	bestLabel := ""

	for _, acct := range ov.Accounts {
		for _, b := range acct.Buckets {
			if b.Disabled || math.IsNaN(b.RemainingPct) || math.IsInf(b.RemainingPct, 0) || b.RemainingPct < 0 {
				continue
			}
			pct := b.RemainingPct
			if pct > 100 {
				pct = 100
			}
			poolChar, poolRank := menuBarPoolToken(b.GroupName, b.DisplayName, b.BucketID)
			winTok, winRank := menuBarWindowToken(b.Window, b.DisplayName, b.BucketID)

			isBetter := bestPct < 0 || pct < bestPct-1e-9 ||
				(math.Abs(pct-bestPct) <= 1e-9 && (winRank < bestRank || (winRank == bestRank && poolRank < bestGroup)))
			if isBetter {
				bestPct = pct
				bestRank = winRank
				bestGroup = poolRank
				bestLabel = fmt.Sprintf("%s%s %d%%", poolChar, winTok, int(math.Round(pct)))
			}
		}
	}
	return bestLabel
}

func menuBarPoolToken(group, display, bucketID string) (string, int) {
	combined := strings.ToLower(group + " " + display + " " + bucketID)
	switch {
	case strings.Contains(combined, "gemini"):
		return "G", 0
	case strings.Contains(combined, "claude"):
		return "C", 1
	default:
		for _, s := range []string{strings.TrimSpace(group), strings.TrimSpace(display)} {
			for _, r := range s {
				if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
					return strings.ToUpper(string(r)), 2
				}
			}
		}
		return "Q", 3
	}
}

func menuBarWindowToken(window, display, bucketID string) (string, int) {
	w := strings.ToLower(strings.TrimSpace(window))
	if w == "" {
		w = strings.ToLower(display + " " + bucketID)
	}
	switch {
	case strings.Contains(w, "5h"):
		return "5h", 0
	case strings.Contains(w, "day"), strings.Contains(w, "daily"), strings.Contains(w, "24h"):
		return "d", 1
	case strings.Contains(w, "week"), strings.Contains(w, "7d"):
		return "w", 2
	case strings.Contains(w, "month"):
		return "m", 3
	default:
		return "", 4
	}
}
