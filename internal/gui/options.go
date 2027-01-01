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

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/rpc"
)

// MenuBarMode controls what glance text is displayed beside the macOS menu bar icon.
const (
	MenuBarModeQuota    = "quota"
	MenuBarModeQuotaETA = "quota_eta"
	MenuBarModeCost     = "cost"
	MenuBarModeOff      = "off"
)

// NormalizeMenuBarMode normalizes a configured menu bar mode, defaulting to "quota_eta".
func NormalizeMenuBarMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case MenuBarModeQuota:
		return MenuBarModeQuota
	case MenuBarModeQuotaETA:
		return MenuBarModeQuotaETA
	case MenuBarModeCost:
		return MenuBarModeCost
	case MenuBarModeOff:
		return MenuBarModeOff
	default:
		return MenuBarModeQuotaETA
	}
}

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

// buildOpenCreateProfileJS returns a race-free JS snippet that invokes the frontend's
// __agymateOpenCreateModal hook (or falls back to #profiles?action=create before hydration).
func buildOpenCreateProfileJS() string {
	return `(function(){if(typeof window.__agymateOpenCreateModal==='function'){window.__agymateOpenCreateModal();return;}window.location.hash='#profiles?action=create';var btn=document.querySelector('[data-open-create="1"]');if(btn){btn.click();}})()`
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
	b, ok := pickTightestMenuBarBucket(ov)
	if !ok {
		return ""
	}
	return formatCompactBucketToken(b, false)
}

// FormatMenuBarLabel renders the macOS menu bar status text according to mode:
// "quota", "quota_eta", "cost", or "off".
func FormatMenuBarLabel(ov hub.OverviewPayload, mode string) string {
	switch NormalizeMenuBarMode(mode) {
	case MenuBarModeOff:
		return ""
	case MenuBarModeCost:
		return formatCompactMoney(ov.TodaySummary.TotalUSD, ov.Pricing)
	case MenuBarModeQuota:
		return FormatMenuBarQuotaLabel(ov)
	default: // quota_eta
		b, ok := pickTightestMenuBarBucket(ov)
		if !ok {
			return ""
		}
		return formatCompactBucketToken(b, true)
	}
}

func formatCompactMoney(usd float64, pricing config.PricingConfig) string {
	if math.IsNaN(usd) || math.IsInf(usd, 0) || usd < 0 {
		usd = 0
	}
	if strings.EqualFold(pricing.Currency, "CNY") && pricing.USDToCNY > 0 {
		val := usd * pricing.USDToCNY
		if val >= 100 {
			return fmt.Sprintf("¥%.0f", val)
		}
		return fmt.Sprintf("¥%.2f", val)
	}
	if usd >= 100 {
		return fmt.Sprintf("$%.0f", usd)
	}
	return fmt.Sprintf("$%.2f", usd)
}

func pickTightestMenuBarBucket(ov hub.OverviewPayload) (rpc.QuotaBucket, bool) {
	var best rpc.QuotaBucket
	bestPct := -1.0
	bestRank := 99
	bestGroup := 99
	found := false

	for _, acct := range ov.Accounts {
		for _, b := range acct.Buckets {
			if b.Disabled || math.IsNaN(b.RemainingPct) || math.IsInf(b.RemainingPct, 0) || b.RemainingPct < 0 {
				continue
			}
			pct := b.RemainingPct
			if pct > 100 {
				pct = 100
			}
			_, poolRank := menuBarPoolToken(b.GroupName, b.DisplayName, b.BucketID)
			_, winRank := menuBarWindowToken(b.Window, b.DisplayName, b.BucketID)

			isBetter := !found || pct < bestPct-1e-9 ||
				(math.Abs(pct-bestPct) <= 1e-9 && (winRank < bestRank || (winRank == bestRank && poolRank < bestGroup)))
			if isBetter {
				best = b
				best.RemainingPct = pct
				bestPct = pct
				bestRank = winRank
				bestGroup = poolRank
				found = true
			}
		}
	}
	return best, found
}

func formatCompactBucketToken(b rpc.QuotaBucket, includeETA bool) string {
	pct := b.RemainingPct
	if pct > 100 {
		pct = 100
	}
	if pct < 0 {
		pct = 0
	}
	poolChar, _ := menuBarPoolToken(b.GroupName, b.DisplayName, b.BucketID)
	winTok, _ := menuBarWindowToken(b.Window, b.DisplayName, b.BucketID)
	base := fmt.Sprintf("%s%s %d%%", poolChar, winTok, int(math.Round(pct)))
	if !includeETA {
		return base
	}
	if eta := formatBucketCompactETA(b); eta != "" {
		return base + " · " + eta
	}
	return base
}

func formatBucketCompactETA(b rpc.QuotaBucket) string {
	if !b.ExhaustsBeforeReset {
		return ""
	}
	mins := b.MinutesUntilEmpty
	if mins <= 0 {
		if b.HoursUntilEmpty <= 0 || math.IsNaN(b.HoursUntilEmpty) || math.IsInf(b.HoursUntilEmpty, 0) {
			return ""
		}
		mins = int(math.Round(b.HoursUntilEmpty * 60.0))
	}
	if mins <= 0 {
		return ""
	}
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hrs := float64(mins) / 60.0
	if hrs < 10 {
		return fmt.Sprintf("%.1fh", hrs)
	}
	return fmt.Sprintf("%dh", int(math.Round(hrs)))
}

// TrayAccountAction describes one dynamic per-account row in the native macOS tray menu.
type TrayAccountAction struct {
	Label      string
	InstanceID string
	Action     string // "focus" | "launch"
	Running    bool
}

// BuildTrayAccountActions constructs compact per-account quota menu items with click-to-focus/launch targets.
func BuildTrayAccountActions(ov hub.OverviewPayload) []TrayAccountAction {
	if len(ov.Accounts) == 0 {
		return nil
	}
	out := make([]TrayAccountAction, 0, len(ov.Accounts))
	for _, acct := range ov.Accounts {
		targetID := ""
		running := false
		for _, iv := range acct.Instances {
			if iv.Running {
				targetID = iv.ID
				running = true
				break
			}
			if targetID == "" {
				targetID = iv.ID
			}
		}
		if targetID == "" {
			continue
		}
		alias := shortAccountAlias(acct.DisplayName, targetID)
		var best rpc.QuotaBucket
		bestPct := -1.0
		for _, b := range acct.Buckets {
			if b.Disabled || math.IsNaN(b.RemainingPct) || math.IsInf(b.RemainingPct, 0) || b.RemainingPct < 0 {
				continue
			}
			if bestPct < 0 || b.RemainingPct < bestPct {
				best = b
				bestPct = b.RemainingPct
			}
		}
		statusDot := "○"
		action := "launch"
		if running {
			statusDot = "●"
			action = "focus"
		}
		quotaPart := "离线"
		if bestPct >= 0 {
			quotaPart = formatCompactBucketToken(best, true)
			if acct.CachedQuota && !running {
				quotaPart += " (缓存)"
			}
		} else if running {
			quotaPart = "在线"
		}
		out = append(out, TrayAccountAction{
			Label:      fmt.Sprintf("%s %s · %s", statusDot, alias, quotaPart),
			InstanceID: targetID,
			Action:     action,
			Running:    running,
		})
	}
	return out
}

func shortAccountAlias(displayName, fallbackID string) string {
	s := strings.TrimSpace(displayName)
	if s == "" {
		return fallbackID
	}
	if at := strings.IndexByte(s, '@'); at > 0 {
		s = s[:at]
	}
	if len([]rune(s)) > 18 {
		r := []rune(s)
		return string(r[:17]) + "…"
	}
	return s
}

// TrayRecommendAction describes an optional "Recommended Switch" tray menu item.
type TrayRecommendAction struct {
	Label      string
	InstanceID string
	Action     string // "focus" | "launch"
}

// BuildTrayRecommendAction builds a native tray switch suggestion when a healthy recommendation
// or a refilled standby profile exists.
func BuildTrayRecommendAction(rec hub.QuotaRecommendation) (TrayRecommendAction, bool) {
	if !rec.OK || strings.TrimSpace(rec.InstanceID) == "" {
		if len(rec.StandbyCandidates) > 0 && strings.TrimSpace(rec.StandbyCandidates[0].InstanceID) != "" {
			st := rec.StandbyCandidates[0]
			pct := int(math.Round(st.RemainingPct))
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			return TrayRecommendAction{
				Label:      fmt.Sprintf("待命满血: %s (%d%% · 启动)", st.InstanceID, pct),
				InstanceID: st.InstanceID,
				Action:     "launch",
			}, true
		}
		return TrayRecommendAction{}, false
	}
	pct := int(math.Round(rec.RemainingPct))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	label := fmt.Sprintf("推荐切换: %s (%d%%)", rec.InstanceID, pct)
	if rec.ResetIn != "" && pct < 100 {
		label = fmt.Sprintf("推荐切换: %s (%d%% · %s↻)", rec.InstanceID, pct, rec.ResetIn)
	}
	return TrayRecommendAction{
		Label:      label,
		InstanceID: rec.InstanceID,
		Action:     "focus",
	}, true
}

// FormatTrayDoctorLabel returns a conditional "Doctor Fix" menu label when warnings or errors exist.
func FormatTrayDoctorLabel(counts map[string]int) (string, bool) {
	if len(counts) == 0 {
		return "", false
	}
	issues := counts["warn"] + counts["error"]
	if issues <= 0 {
		return "", false
	}
	return fmt.Sprintf("体检异常 (%d) · 一键自愈", issues), true
}

// TrayDockState holds the normalized Gemini.app offload state extracted from an overview snapshot.
type TrayDockState struct {
	OffloadMode  string
	AppRunning   bool
	SlotsRunning int
	MaxRunning   int
}

// ExtractTrayDockState parses Gemini.app offload mode, runtime state, and slot occupancy
// from an OverviewPayload snapshot.
func ExtractTrayDockState(ov hub.OverviewPayload) TrayDockState {
	if ov.Dock == nil {
		return TrayDockState{
			OffloadMode: config.DockOffloadAuto,
			MaxRunning:  config.DefaultDockMaxRunning,
		}
	}
	mode := config.NormalizeDockOffloadMode(ov.Dock.OffloadMode, ov.Dock.Enabled)
	maxR := ov.Dock.MaxRunning
	if maxR <= 0 {
		maxR = config.DefaultDockMaxRunning
	}
	running := ov.Dock.SlotsRunning
	if running < 0 {
		running = 0
	}
	return TrayDockState{
		OffloadMode:  mode,
		AppRunning:   ov.Dock.Platform.AppRunning,
		SlotsRunning: running,
		MaxRunning:   maxR,
	}
}

// FormatTrayDockSubmenuTitle formats the macOS tray submenu title for Gemini.app offload controls.
func FormatTrayDockSubmenuTitle(offloadMode string, appRunning bool, slotsRunning, maxRunning int) string {
	mode := config.NormalizeDockOffloadMode(offloadMode, true)
	if maxRunning <= 0 {
		maxRunning = config.DefaultDockMaxRunning
	}
	if slotsRunning < 0 {
		slotsRunning = 0
	}
	switch mode {
	case config.DockOffloadOff:
		return "Gemini.app 下放：已关闭（原生优先）"
	case config.DockOffloadOn:
		return fmt.Sprintf("Gemini.app 下放：强制开启（%d/%d）", slotsRunning, maxRunning)
	default:
		if appRunning {
			return fmt.Sprintf("Gemini.app 下放：自动（%d/%d）", slotsRunning, maxRunning)
		}
		return "Gemini.app 下放：自动（App 未运行 · 原生）"
	}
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
