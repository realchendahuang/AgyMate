// Package gui implements AgyMate's standalone macOS desktop companion using Wails v3,
// adopting the proven architecture of yetone/magpie:
//   - Embedded Go Hub (or seamless attachment to an existing local Hub) with fresh
//     Wails Assets.Handler serving this binary's embedded Tone UI frontend
//   - Dual-window experience: left-click menu bar icon opens a non-activating Quick Panel
//     (NSPanel); full dashboard opens in a standalone MacTitleBarHiddenInset window
//   - Native macOS Application Menu (preserving Cmd+C/V/X/A/Z), SingleInstance lock,
//     monochrome template tray icon, and live background quota/cost status updates
package gui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/version"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	repoURL       = "https://github.com/realchendahuang/AgyMate"
	panelWidth    = 404
	panelHeight   = 580
	mainDefWidth  = 1240
	mainDefHeight = 820
)

// Options configures the desktop companion startup.
type Options struct {
	ListenAddr string
	StartTray  bool // start minimized to the menu bar without immediately showing the main window
}

type desktopHost struct {
	app        *application.App
	mainWin    *application.WebviewWindow
	panelWin   *application.WebviewWindow
	tray       *application.SystemTray
	trayMenu   *application.Menu
	statusItem *application.MenuItem
	backend    *hubBackend

	quitting atomic.Bool
	ready    chan struct{}
	readyMu  sync.Once
}

// Run starts the AgyMate desktop companion and blocks until the user quits.
func Run(opts Options) error {
	cfg, err := config.Load()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if strings.TrimSpace(opts.ListenAddr) != "" {
		cfg.ListenAddr = strings.TrimSpace(opts.ListenAddr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	backend, err := startOrAttachHub(ctx, cfg)
	if err != nil {
		return err
	}
	defer backend.stopFn()

	h := &desktopHost{
		backend: backend,
		ready:   make(chan struct{}),
	}

	assetHandler := newDesktopAssetHandler(backend, desktopActions{
		openMain: func(view string) {
			application.InvokeAsync(func() {
				h.hidePanel()
				h.showMain(view)
			})
		},
		hidePanel: func() {
			application.InvokeAsync(h.hidePanel)
		},
		openURL: func(rawURL string) {
			h.openExternalURL(rawURL)
		},
	})

	h.app = application.New(application.Options{
		Name:        "AgyMate",
		Description: "Antigravity macOS Companion — Multi-account quota, isolated sandboxes & telemetry",
		Icon:        appIconLarge,
		Assets: application.AssetOptions{
			Handler: assetHandler,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "cc.agymate.desktop",
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				application.InvokeAsync(func() {
					h.showMain("")
				})
			},
		},
		Mac: application.MacOptions{
			ActivationPolicy:                                application.ActivationPolicyAccessory,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: func() {
			h.quitting.Store(true)
			cancel()
			backend.stopFn()
		},
	})

	// Native macOS Application Menu: keeps Edit (Cmd+C/V/X/A/Z) and Window shortcuts working in WKWebView.
	if runtime.GOOS == "darwin" {
		appMenu := application.DefaultApplicationMenu()
		if helpItem := appMenu.FindByRole(application.HelpMenu); helpItem != nil {
			if helpSub := helpItem.GetSubmenu(); helpSub != nil {
				helpSub.Clear()
				helpSub.Add("AgyMate 文档与源码").OnClick(func(*application.Context) {
					h.openExternalURL(repoURL)
				})
			}
		}
		h.app.Menu.Set(appMenu)
	}

	// Standalone Main Dashboard Window (MacTitleBarHiddenInset + Tone UI Shell)
	h.mainWin = h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "AgyMate",
		Width:     mainDefWidth,
		Height:    mainDefHeight,
		MinWidth:  880,
		MinHeight: 600,
		Hidden:    opts.StartTray,
		URL:       "/?desktop=1",
		Mac: application.MacWindow{
			TitleBar:                     application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight:      44,
			Backdrop:                     application.MacBackdropNormal,
			DisableEscapeExitsFullscreen: true,
		},
	})

	// Closing the main window hides it to the menu bar instead of terminating AgyMate.
	h.mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !h.quitting.Load() {
			e.Cancel()
			h.mainWin.Hide()
		}
	})

	// Menu Bar Quick Panel (Magpie-style non-activating translucent NSPanel)
	h.panelWin = h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "panel",
		Title:           "AgyMate",
		Width:           panelWidth,
		Height:          panelHeight,
		Hidden:          true,
		Frameless:       true,
		AlwaysOnTop:     true,
		DisableResize:   true,
		HideOnEscape:    true,
		HideOnFocusLost: true,
		URL:             "/?mode=sidecar&desktop=1&panel=1",
		BackgroundType:  application.BackgroundTypeTranslucent,
		Mac: application.MacWindow{
			Backdrop:     application.MacBackdropTranslucent,
			CornerRadius: 12,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{NonActivating: true},
		},
	})

	// Intercept Dock icon click so macOS opens ONLY the main window (never the hidden panel).
	h.app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
		e.Cancel()
		application.InvokeAsync(func() {
			h.showMain("")
		})
	})

	// Native macOS Menu Bar SystemTray (monochrome template spark icon)
	h.tray = h.app.SystemTray.New()
	h.tray.SetTemplateIcon(trayIcon)
	h.tray.SetTooltip("AgyMate — Antigravity Companion")

	h.trayMenu = h.app.NewMenu()
	h.statusItem = h.trayMenu.Add("正在连接本地遥测…").SetEnabled(false)
	h.trayMenu.AddSeparator()
	h.trayMenu.Add("打开完整看板").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("")
	})
	h.trayMenu.Add("快速状态面板").OnClick(func(*application.Context) {
		h.togglePanel()
	})
	h.trayMenu.Add("新建隔离实例").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("overview")
		if h.mainWin != nil {
			h.mainWin.ExecJS(`document.querySelector('[data-open-create="1"]')?.click()`)
		}
	})
	h.trayMenu.Add("同步客户端浮窗").OnClick(func(*application.Context) {
		go h.triggerCDPSync()
	})
	h.trayMenu.AddSeparator()
	h.trayMenu.Add("在浏览器中打开").OnClick(func(*application.Context) {
		h.openExternalURL(h.backend.baseURL)
	})
	h.trayMenu.Add("重新加载界面").OnClick(func(*application.Context) {
		if h.mainWin != nil {
			h.mainWin.Reload()
		}
		if h.panelWin != nil {
			h.panelWin.Reload()
		}
	})
	verLabel := fmt.Sprintf("AgyMate v%s", version.Version)
	h.trayMenu.Add(verLabel).SetEnabled(false)
	h.trayMenu.AddSeparator()
	h.trayMenu.Add("退出 AgyMate").OnClick(func(*application.Context) {
		h.quitting.Store(true)
		h.app.Quit()
	})

	// Attach right-click context menu & left-click Quick Panel toggle (just like yetone/magpie)
	h.tray.SetMenu(h.trayMenu)
	h.tray.AttachWindow(h.panelWin).WindowOffset(6)
	h.tray.OnClick(func() {
		h.togglePanel()
	})
	h.tray.OnRightClick(func() {
		h.tray.OpenMenu()
	})

	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.readyMu.Do(func() { close(h.ready) })
	})

	go h.watchTrayStatus(ctx)

	return h.app.Run()
}

func (h *desktopHost) showMain(view string) {
	if h.mainWin == nil {
		return
	}
	h.mainWin.Show()
	h.mainWin.Focus()
	if view != "" {
		js := fmt.Sprintf(`document.querySelector('#main-nav .opt[data-view=%q]')?.click()`, view)
		h.mainWin.ExecJS(js)
	}
}

func (h *desktopHost) hidePanel() {
	if h.panelWin != nil && h.panelWin.IsVisible() {
		h.panelWin.Hide()
	}
}

func (h *desktopHost) togglePanel() {
	if h.panelWin == nil {
		return
	}
	if h.panelWin.IsVisible() {
		h.panelWin.Hide()
		return
	}
	_ = h.tray.PositionWindow(h.panelWin, 6)
	h.panelWin.Show()
	h.panelWin.Focus()
}

func (h *desktopHost) openExternalURL(rawURL string) {
	if h.app != nil && h.app.Browser != nil {
		if err := h.app.Browser.OpenURL(rawURL); err == nil {
			return
		}
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", rawURL).Start()
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	default:
		_ = exec.Command("xdg-open", rawURL).Start()
	}
}

func (h *desktopHost) triggerCDPSync() {
	req, err := http.NewRequest(http.MethodPost, h.backend.baseURL+"/api/cdp/sync", nil)
	if err != nil {
		return
	}
	if tok := h.backend.currentToken(); tok != "" {
		req.Header.Set("X-AgyMate-Token", tok)
	}
	hc := &http.Client{Timeout: 4 * time.Second}
	resp, err := hc.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

func (h *desktopHost) watchTrayStatus(ctx context.Context) {
	select {
	case <-h.ready:
	case <-ctx.Done():
		return
	}

	var lastSummary string
	var lastTip string
	update := func() {
		ov, ok := h.fetchOverview(ctx)
		if !ok {
			return
		}
		summary, tip := formatTraySummary(ov)
		if summary == lastSummary && tip == lastTip {
			return
		}
		lastSummary = summary
		lastTip = tip
		application.InvokeAsync(func() {
			if h.statusItem != nil {
				h.statusItem.SetLabel(summary)
				h.trayMenu.Update()
			}
			if h.tray != nil {
				h.tray.SetTooltip(tip)
			}
		})
	}

	// Quick initial fetch, then periodic updates every 15s.
	select {
	case <-time.After(1200 * time.Millisecond):
		update()
	case <-ctx.Done():
		return
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			update()
		}
	}
}

func (h *desktopHost) fetchOverview(ctx context.Context) (hub.OverviewPayload, bool) {
	var ov hub.OverviewPayload
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, h.backend.baseURL+"/api/overview", nil)
	if err != nil {
		return ov, false
	}
	hc := &http.Client{Timeout: 3 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return ov, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ov, false
	}
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		return ov, false
	}
	return ov, true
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
