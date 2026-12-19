//go:build darwin && cgo

package gui

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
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

//go:embed tray.png
var trayIcon []byte // 44x44 (@2x) monochrome black template A-wing icon tinted by macOS menu bar

//go:embed icon-1024.png
var appIconLarge []byte // 1024x1024 Tone UI Radix Sand obsidian G2 squircle icon

const (
	repoURL                  = "https://github.com/realchendahuang/AgyMate"
	panelWidth               = 404
	panelHeight              = 580
	mainDefWidth             = 1240
	mainDefHeight            = 820
	trayRefreshActiveEvery   = 15 * time.Second
	trayRefreshHiddenEvery   = 30 * time.Second
	trayOfflineThreshold     = 2
	trayOfflineStatusSummary = "本地 Hub 重连中…"
	trayOfflineTooltip       = "AgyMate · 本地 Hub 重连中…"
)

type desktopHost struct {
	app              *application.App
	mainWin          *application.WebviewWindow
	panelWin         *application.WebviewWindow
	tray             *application.SystemTray
	trayMenu         *application.Menu
	statusItem       *application.MenuItem
	menuBarLabelItem *application.MenuItem
	backend          *hubBackend

	showMenuBarQuota atomic.Bool
	quitting         atomic.Bool
	ready            chan struct{}
	readyMu          sync.Once
	refreshCh        chan struct{}
	wg               sync.WaitGroup
}

// Run starts the AgyMate macOS desktop companion and blocks until the user quits.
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
		backend:   backend,
		ready:     make(chan struct{}),
		refreshCh: make(chan struct{}, 1),
	}
	h.showMenuBarQuota.Store(true)

	assetHandler := newDesktopAssetHandler(backend, desktopActions{
		openMain: func(view string) {
			if h.quitting.Load() {
				return
			}
			application.InvokeAsync(func() {
				if h.quitting.Load() {
					return
				}
				h.hidePanel()
				h.showMain(view)
			})
		},
		hidePanel: func() {
			if h.quitting.Load() {
				return
			}
			application.InvokeAsync(func() {
				if !h.quitting.Load() {
					h.hidePanel()
				}
			})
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
				if h.quitting.Load() {
					return
				}
				application.InvokeAsync(func() {
					if !h.quitting.Load() {
						h.showMain("")
					}
				})
			},
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: func() {
			h.quitting.Store(true)
			cancel()
			backend.stopFn()
		},
	})

	// Native macOS Application Menu: keeps Edit (Cmd+C/V/X/A/Z) and Window shortcuts working in WKWebView.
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

	// Standalone Main Dashboard Window (MacTitleBarHiddenInset + Tone UI Radix Sand canvas)
	h.mainWin = h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "AgyMate",
		Width:            mainDefWidth,
		Height:           mainDefHeight,
		MinWidth:         880,
		MinHeight:        600,
		Hidden:           opts.StartTray,
		URL:              "/?desktop=1",
		BackgroundType:   application.BackgroundTypeSolid,
		BackgroundColour: toneWindowBackgroundRGBA(detectInitialMacOSDarkMode()),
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
			CornerRadius: tonePanelCornerRadius,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{NonActivating: true},
		},
	})

	// Intercept Dock icon click so macOS opens ONLY the main window (never the hidden panel).
	h.app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
		e.Cancel()
		if h.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			if !h.quitting.Load() {
				h.showMain("")
			}
		})
	})

	// Native macOS Menu Bar SystemTray (monochrome template A-wing icon)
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
	h.trayMenu.Add("子代理").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("dock")
	})
	h.trayMenu.Add("云算力").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("colab")
	})
	h.trayMenu.Add("权益").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("perks")
	})
	h.trayMenu.Add("新建隔离实例").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("overview")
		if h.mainWin != nil {
			h.mainWin.ExecJS(`(function run(){var btn=document.querySelector('[data-open-create="1"]');if(btn){btn.click();return;}if(document.readyState==='loading'){document.addEventListener('DOMContentLoaded',function(){document.querySelector('[data-open-create="1"]')?.click();},{once:true});}})()`)
		}
	})
	h.trayMenu.Add("同步客户端浮窗").OnClick(func(*application.Context) {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.triggerCDPSync(ctx)
		}()
	})
	h.menuBarLabelItem = h.trayMenu.AddCheckbox("菜单栏显示余量", true)
	h.menuBarLabelItem.OnClick(func(*application.Context) {
		enabled := h.menuBarLabelItem.Checked()
		h.showMenuBarQuota.Store(enabled)
		if !enabled && h.tray != nil {
			application.InvokeAsync(func() {
				if !h.quitting.Load() && h.tray != nil {
					h.tray.SetLabel("")
				}
			})
		}
		h.requestTrayRefresh()
	})
	h.trayMenu.AddSeparator()
	h.trayMenu.Add("在浏览器中打开").OnClick(func(*application.Context) {
		h.openExternalURL(h.backend.baseURL)
	})
	h.trayMenu.Add("重新加载界面").OnClick(func(*application.Context) {
		h.backend.refreshToken()
		if h.mainWin != nil {
			h.mainWin.Reload()
		}
		if h.panelWin != nil {
			h.panelWin.Reload()
		}
		h.requestTrayRefresh()
	})
	verLabel := fmt.Sprintf("AgyMate v%s", version.Version)
	h.trayMenu.Add(verLabel).SetEnabled(false)
	h.trayMenu.AddSeparator()
	h.trayMenu.Add("退出 AgyMate").OnClick(func(*application.Context) {
		h.quitting.Store(true)
		cancel()
		h.app.Quit()
	})

	// Attach right-click context menu & left-click Quick Panel toggle
	h.tray.SetMenu(h.trayMenu)
	h.tray.AttachWindow(h.panelWin).WindowOffset(6)
	h.tray.OnClick(func() {
		h.togglePanel()
	})
	h.tray.OnRightClick(func() {
		h.requestTrayRefresh()
		h.tray.OpenMenu()
	})

	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.syncMainWindowBackground(h.app.Env.IsDarkMode())
		h.readyMu.Do(func() { close(h.ready) })
	})
	h.app.Event.OnApplicationEvent(events.Common.ThemeChanged, func(e *application.ApplicationEvent) {
		h.syncMainWindowBackground(e.Context().IsDarkMode())
	})
	h.app.Event.OnApplicationEvent(events.Mac.ApplicationDidChangeEffectiveAppearance, func(*application.ApplicationEvent) {
		h.syncMainWindowBackground(h.app.Env.IsDarkMode())
	})

	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.watchTrayStatus(ctx)
	}()

	runErr := h.app.Run()
	h.quitting.Store(true)
	cancel()
	h.wg.Wait()
	return runErr
}

func toneWindowBackgroundRGBA(dark bool) application.RGBA {
	r, g, b := toneWindowBackgroundRGB(dark)
	return application.NewRGB(r, g, b)
}

func detectInitialMacOSDarkMode() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "defaults", "read", "-g", "AppleInterfaceStyle").Output()
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(string(out)), "dark")
}

func (h *desktopHost) syncMainWindowBackground(dark bool) {
	if h == nil || h.mainWin == nil || h.quitting.Load() {
		return
	}
	h.mainWin.SetBackgroundColour(toneWindowBackgroundRGBA(dark))
}

func (h *desktopHost) showMain(view string) {
	if h.mainWin == nil {
		return
	}
	if h.app != nil {
		h.app.Show()
	}
	if h.mainWin.IsMinimised() {
		h.mainWin.UnMinimise()
	}
	h.mainWin.Show()
	h.mainWin.Focus()
	if js, ok := buildShowMainJS(view); ok {
		h.mainWin.ExecJS(js)
	}
	h.requestTrayRefresh()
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
	h.requestTrayRefresh()
}

func (h *desktopHost) anyWindowVisible() bool {
	if h.mainWin != nil && h.mainWin.IsVisible() {
		return true
	}
	if h.panelWin != nil && h.panelWin.IsVisible() {
		return true
	}
	return false
}

func (h *desktopHost) requestTrayRefresh() {
	if h.quitting.Load() || h.refreshCh == nil {
		return
	}
	select {
	case h.refreshCh <- struct{}{}:
	default:
	}
}

func (h *desktopHost) openExternalURL(rawURL string) {
	safeURL, ok := validateExternalURL(rawURL)
	if !ok {
		return
	}
	if h.app != nil && h.app.Browser != nil {
		if err := h.app.Browser.OpenURL(safeURL); err == nil {
			return
		}
	}
	_ = exec.Command("open", safeURL).Start()
}

func (h *desktopHost) triggerCDPSync(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPost, "/api/cdp/sync", nil)
	if err != nil {
		return
	}
	drainAndClose(resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		h.requestTrayRefresh()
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
	var lastMenuLabel string
	var consecutiveFailures int

	applyTrayLabels := func(summary, tip, menuLabel string) {
		if summary == lastSummary && tip == lastTip && menuLabel == lastMenuLabel {
			return
		}
		summaryChanged := summary != lastSummary
		tipChanged := tip != lastTip
		menuLabelChanged := menuLabel != lastMenuLabel
		lastSummary = summary
		lastTip = tip
		lastMenuLabel = menuLabel
		if h.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			if h.quitting.Load() {
				return
			}
			if summaryChanged && h.statusItem != nil && h.trayMenu != nil {
				h.statusItem.SetLabel(summary)
				h.trayMenu.Update()
			}
			if tipChanged && h.tray != nil {
				h.tray.SetTooltip(tip)
			}
			if menuLabelChanged && h.tray != nil {
				h.tray.SetLabel(menuLabel)
			}
		})
	}

	update := func() {
		if h.quitting.Load() {
			return
		}
		ov, ok := h.fetchOverview(ctx)
		if !ok {
			consecutiveFailures++
			if consecutiveFailures >= trayOfflineThreshold {
				h.backend.markTokenStale()
				applyTrayLabels(trayOfflineStatusSummary, trayOfflineTooltip, "")
			}
			return
		}
		if consecutiveFailures > 0 {
			// Hub recovered after an outage; refresh disk token proactively.
			h.backend.refreshToken()
			consecutiveFailures = 0
		}
		summary, tip := formatTraySummary(ov)
		menuLabel := ""
		if h.showMenuBarQuota.Load() {
			menuLabel = FormatMenuBarQuotaLabel(ov)
		}
		applyTrayLabels(summary, tip, menuLabel)
	}

	// Quick initial fetch once the app finishes booting.
	initTimer := time.NewTimer(1200 * time.Millisecond)
	select {
	case <-initTimer.C:
		update()
	case <-h.refreshCh:
		if !initTimer.Stop() {
			select {
			case <-initTimer.C:
			default:
			}
		}
		update()
	case <-ctx.Done():
		initTimer.Stop()
		return
	}

	nextInterval := func() time.Duration {
		if h.anyWindowVisible() {
			return trayRefreshActiveEvery
		}
		return trayRefreshHiddenEvery
	}

	timer := time.NewTimer(nextInterval())
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			update()
			timer.Reset(nextInterval())
		case <-h.refreshCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			update()
			timer.Reset(nextInterval())
		}
	}
}

func (h *desktopHost) fetchOverview(ctx context.Context) (hub.OverviewPayload, bool) {
	var ov hub.OverviewPayload
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodGet, "/api/overview", nil)
	if err != nil {
		return ov, false
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return ov, false
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&ov); err != nil {
		return ov, false
	}
	return ov, true
}
