//go:build darwin && cgo

package gui

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	trayRefreshActiveEvery   = 20 * time.Second
	trayRefreshHiddenEvery   = 60 * time.Second
	trayOfflineThreshold     = 2
	trayOfflineStatusSummary = "本地 Hub 重连中…"
	trayOfflineTooltip       = "AgyMate · 本地 Hub 重连中…"
)

type traySnapshotState struct {
	summary          string
	tooltip          string
	menuLabel        string
	menuBarMod       string
	accounts         []TrayAccountAction
	recommend        *TrayRecommendAction
	doctorLbl        string
	offline          bool
	dockOffloadMode  string
	dockAppRunning   bool
	dockSlotsRunning int
	dockMaxRunning   int
}

func (s traySnapshotState) menuFingerprint() string {
	var b strings.Builder
	b.WriteString(s.summary)
	b.WriteByte('|')
	b.WriteString(s.menuBarMod)
	b.WriteByte('|')
	b.WriteString(s.doctorLbl)
	b.WriteByte('|')
	fmt.Fprintf(&b, "%s:%t:%d:%d|", s.dockOffloadMode, s.dockAppRunning, s.dockSlotsRunning, s.dockMaxRunning)
	if s.offline {
		b.WriteString("offline|")
	}
	if s.recommend != nil {
		b.WriteString(s.recommend.Label)
		b.WriteByte(':')
		b.WriteString(s.recommend.InstanceID)
		b.WriteByte(':')
		b.WriteString(s.recommend.Action)
	}
	b.WriteByte('|')
	for _, a := range s.accounts {
		b.WriteString(a.Label)
		b.WriteByte(':')
		b.WriteString(a.InstanceID)
		b.WriteByte(':')
		b.WriteString(a.Action)
		b.WriteByte(';')
	}
	return b.String()
}

type desktopHost struct {
	app      *application.App
	mainWin  *application.WebviewWindow
	panelWin *application.WebviewWindow
	tray     *application.SystemTray
	trayMenu *application.Menu
	backend  *hubBackend

	menuBarModeMu sync.RWMutex
	menuBarMode   string

	quitting  atomic.Bool
	ready     chan struct{}
	readyMu   sync.Once
	refreshCh chan struct{}
	wg        sync.WaitGroup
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
		backend:     backend,
		menuBarMode: loadInitialMenuBarMode(cfg),
		ready:       make(chan struct{}),
		refreshCh:   make(chan struct{}, 1),
	}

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

	// Menu Bar Quick Panel (non-activating translucent NSPanel)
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
	h.rebuildTrayMenu(ctx, cancel, traySnapshotState{
		summary:         "正在连接本地遥测…",
		menuBarMod:      h.currentMenuBarMode(),
		dockOffloadMode: config.NormalizeDockOffloadMode(cfg.Dock.OffloadMode, cfg.Dock.Enabled),
		dockMaxRunning:  config.NormalizeDockMaxRunning(cfg.Dock.MaxRunning),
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

	h.wg.Add(2)
	go func() {
		defer h.wg.Done()
		h.watchTrayStatus(ctx, cancel)
	}()
	go func() {
		defer h.wg.Done()
		h.watchTraySSE(ctx)
	}()

	runErr := h.app.Run()
	h.quitting.Store(true)
	cancel()
	h.wg.Wait()
	return runErr
}

func loadInitialMenuBarMode(cfg config.Config) string {
	return NormalizeMenuBarMode(cfg.Desktop.MenuBarMode)
}

func (h *desktopHost) currentMenuBarMode() string {
	h.menuBarModeMu.RLock()
	defer h.menuBarModeMu.RUnlock()
	return NormalizeMenuBarMode(h.menuBarMode)
}

func (h *desktopHost) setMenuBarMode(ctx context.Context, mode string) {
	norm := NormalizeMenuBarMode(mode)
	h.menuBarModeMu.Lock()
	h.menuBarMode = norm
	h.menuBarModeMu.Unlock()

	if norm == MenuBarModeOff && h.tray != nil {
		application.InvokeAsync(func() {
			if !h.quitting.Load() && h.tray != nil {
				h.tray.SetLabel("")
			}
		})
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.persistMenuBarMode(ctx, norm)
	}()
	h.requestTrayRefresh()
}

func (h *desktopHost) persistMenuBarMode(ctx context.Context, mode string) {
	body, err := json.Marshal(map[string]any{
		"desktop": map[string]any{
			"menuBarMode": mode,
		},
	})
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPut, "/api/config", body)
	if err != nil {
		return
	}
	drainAndClose(resp.Body)
}

func (h *desktopHost) setDockOffloadMode(ctx context.Context, mode string, quitApp bool) {
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		payload := map[string]any{
			"offloadMode": mode,
		}
		if quitApp {
			payload["quitApp"] = true
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}
		timeout := 4 * time.Second
		if quitApp {
			timeout = 12 * time.Second
		}
		rctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPost, "/api/dock/mode", body)
		if err != nil {
			return
		}
		drainAndClose(resp.Body)
		h.requestTrayRefresh()
	}()
}

func (h *desktopHost) rebuildTrayMenu(ctx context.Context, cancel context.CancelFunc, st traySnapshotState) {
	if h.trayMenu == nil || h.quitting.Load() {
		return
	}
	m := h.trayMenu
	m.Clear()

	summary := st.summary
	if summary == "" {
		summary = "正在连接本地遥测…"
	}
	m.Add(summary).SetEnabled(false)

	if st.recommend != nil {
		rec := *st.recommend
		m.Add(rec.Label).OnClick(func(*application.Context) {
			h.triggerInstanceAction(ctx, rec.InstanceID, rec.Action)
		})
	}

	if len(st.accounts) > 0 {
		m.AddSeparator()
		m.AddSectionHeader("账号与配额（点击置前 / 启动）")
		for _, act := range st.accounts {
			a := act
			m.Add(a.Label).OnClick(func(*application.Context) {
				h.triggerInstanceAction(ctx, a.InstanceID, a.Action)
			})
		}
	}

	m.AddSeparator()
	m.Add("复制最新会话交接 (Handoff)").OnClick(func(*application.Context) {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.copyLatestHandoff(ctx)
		}()
	})
	if st.doctorLbl != "" {
		m.Add(st.doctorLbl).OnClick(func(*application.Context) {
			h.wg.Add(1)
			go func() {
				defer h.wg.Done()
				h.triggerDoctorFix(ctx)
			}()
		})
	}
	m.Add("同步客户端浮窗").OnClick(func(*application.Context) {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.triggerCDPSync(ctx)
		}()
	})

	m.AddSeparator()
	m.Add("打开完整看板").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("")
	})
	m.Add("快速状态面板").OnClick(func(*application.Context) {
		h.togglePanel()
	})
	m.Add("子代理").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("dock")
	})
	dockSub := m.AddSubmenu(FormatTrayDockSubmenuTitle(st.dockOffloadMode, st.dockAppRunning, st.dockSlotsRunning, st.dockMaxRunning))
	curDockMode := config.NormalizeDockOffloadMode(st.dockOffloadMode, true)
	dockChoices := []struct {
		mode  string
		label string
	}{
		{config.DockOffloadAuto, "自动跟随 App（关掉 App 即切原生）"},
		{config.DockOffloadOn, "强制开启（始终下放 Gemini.app）"},
		{config.DockOffloadOff, "关闭（原生 Swarm 优先）"},
	}
	for _, dc := range dockChoices {
		choice := dc
		dockSub.AddRadio(choice.label, curDockMode == choice.mode).OnClick(func(*application.Context) {
			h.setDockOffloadMode(ctx, choice.mode, false)
		})
	}
	dockSub.AddSeparator()
	dockSub.Add("关闭并退出 Gemini.app").OnClick(func(*application.Context) {
		h.setDockOffloadMode(ctx, config.DockOffloadOff, true)
	})
	m.Add("新建隔离实例").OnClick(func(*application.Context) {
		h.hidePanel()
		h.showMain("overview")
		if h.mainWin != nil {
			h.mainWin.ExecJS(buildOpenCreateProfileJS())
		}
	})

	m.AddSeparator()
	modeSub := m.AddSubmenu("菜单栏显示")
	curMode := NormalizeMenuBarMode(st.menuBarMod)
	modeChoices := []struct {
		mode  string
		label string
	}{
		{MenuBarModeQuotaETA, "配额 + 预计耗尽 (默认)"},
		{MenuBarModeQuota, "仅配额余量"},
		{MenuBarModeCost, "今日账单"},
		{MenuBarModeOff, "仅图标"},
	}
	for _, mc := range modeChoices {
		choice := mc
		modeSub.AddRadio(choice.label, curMode == choice.mode).OnClick(func(*application.Context) {
			h.setMenuBarMode(ctx, choice.mode)
		})
	}

	m.Add("在浏览器中打开").OnClick(func(*application.Context) {
		h.openExternalURL(h.backend.baseURL)
	})
	m.Add("重新加载界面").OnClick(func(*application.Context) {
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
	m.Add(verLabel).SetEnabled(false)
	m.AddSeparator()
	m.Add("退出 AgyMate").OnClick(func(*application.Context) {
		h.quitting.Store(true)
		cancel()
		h.app.Quit()
	})

	m.Update()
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
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPost, "/api/cdp/sync", []byte("{}"))
	if err != nil {
		return
	}
	drainAndClose(resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		h.requestTrayRefresh()
	}
}

func (h *desktopHost) triggerInstanceAction(ctx context.Context, instID, action string) {
	instID = strings.TrimSpace(instID)
	if instID == "" {
		return
	}
	endpoint := "focus"
	if action == "launch" {
		endpoint = "launch"
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		path := "/api/instances/" + url.PathEscape(instID) + "/" + endpoint
		resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPost, path, []byte("{}"))
		if err != nil {
			return
		}
		drainAndClose(resp.Body)
		h.requestTrayRefresh()
	}()
}

func (h *desktopHost) triggerDoctorFix(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodPost, "/api/doctor/fix", []byte("{}"))
	if err != nil {
		return
	}
	drainAndClose(resp.Body)
	h.requestTrayRefresh()
}

func (h *desktopHost) copyLatestHandoff(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	// Find latest conversation cascadeId via /api/sessions?limit=1
	sResp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodGet, "/api/sessions?limit=1", nil)
	if err != nil {
		return
	}
	var sess struct {
		Hits []struct {
			InstanceID string `json:"instanceId"`
			CascadeID  string `json:"cascadeId"`
		} `json:"hits"`
	}
	if sResp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(io.LimitReader(sResp.Body, 1<<20)).Decode(&sess)
	}
	drainAndClose(sResp.Body)

	q := url.Values{}
	q.Set("mode", "handoff")
	q.Set("redact", "1")
	if len(sess.Hits) > 0 && sess.Hits[0].CascadeID != "" {
		q.Set("cascadeId", sess.Hits[0].CascadeID)
		if sess.Hits[0].InstanceID != "" {
			q.Set("instance", sess.Hits[0].InstanceID)
		}
	}

	eResp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodGet, "/api/conversation/export?"+q.Encode(), nil)
	if err != nil {
		return
	}
	var exp struct {
		OK     bool `json:"ok"`
		Export struct {
			Markdown string `json:"markdown"`
		} `json:"export"`
	}
	if eResp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(io.LimitReader(eResp.Body, 2<<20)).Decode(&exp)
	}
	drainAndClose(eResp.Body)
	if strings.TrimSpace(exp.Export.Markdown) == "" {
		return
	}
	text := exp.Export.Markdown
	if h.app != nil && h.app.Clipboard != nil {
		application.InvokeAsync(func() {
			if !h.quitting.Load() && h.app != nil && h.app.Clipboard != nil {
				h.app.Clipboard.SetText(text)
			}
		})
		return
	}
	cmd := exec.CommandContext(rctx, "pbcopy")
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}

func (h *desktopHost) watchTraySSE(ctx context.Context) {
	select {
	case <-h.ready:
	case <-ctx.Done():
		return
	}

	sseClient := &http.Client{
		Transport: newLoopbackTransport(), // dedicated loopback transport with no global Client.Timeout
	}
	backoff := 1 * time.Second
	const maxBackoff = 15 * time.Second
	var lastTrigger time.Time

	for {
		if ctx.Err() != nil || h.quitting.Load() {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.backend.baseURL+"/api/events", nil)
		if err != nil {
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		resp, err := sseClient.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			backoff = 1 * time.Second
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 0, 8192), 256*1024)
			for scanner.Scan() {
				if ctx.Err() != nil || h.quitting.Load() {
					break
				}
				line := strings.TrimSpace(scanner.Text())
				if !strings.HasPrefix(line, "data:") {
					continue
				}
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if strings.Contains(data, "overview") || strings.Contains(data, "doctor") || strings.Contains(data, "cdp") || strings.Contains(data, "dock") || strings.Contains(data, "config") {
					if time.Since(lastTrigger) >= 1500*time.Millisecond {
						lastTrigger = time.Now()
						h.requestTrayRefresh()
					}
				}
			}
			drainAndClose(resp.Body)
		} else if resp != nil {
			drainAndClose(resp.Body)
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (h *desktopHost) watchTrayStatus(ctx context.Context, cancel context.CancelFunc) {
	select {
	case <-h.ready:
	case <-ctx.Done():
		return
	}

	var lastMenuFP string
	var lastTip string
	var lastMenuLabel string
	var consecutiveFailures int

	applyTrayState := func(st traySnapshotState) {
		fp := st.menuFingerprint()
		menuChanged := fp != lastMenuFP
		tipChanged := st.tooltip != lastTip
		menuLabelChanged := st.menuLabel != lastMenuLabel
		if !menuChanged && !tipChanged && !menuLabelChanged {
			return
		}
		lastMenuFP = fp
		lastTip = st.tooltip
		lastMenuLabel = st.menuLabel
		if h.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			if h.quitting.Load() {
				return
			}
			if menuChanged && h.trayMenu != nil {
				h.rebuildTrayMenu(ctx, cancel, st)
			}
			if tipChanged && h.tray != nil {
				h.tray.SetTooltip(st.tooltip)
			}
			if menuLabelChanged && h.tray != nil {
				h.tray.SetLabel(st.menuLabel)
			}
		})
	}

	update := func() {
		if h.quitting.Load() {
			return
		}
		mode := h.currentMenuBarMode()
		ov, ok := h.fetchOverview(ctx)
		if !ok {
			consecutiveFailures++
			if consecutiveFailures >= trayOfflineThreshold {
				h.backend.markTokenStale()
				applyTrayState(traySnapshotState{
					summary:    trayOfflineStatusSummary,
					tooltip:    trayOfflineTooltip,
					menuLabel:  "",
					menuBarMod: mode,
					offline:    true,
				})
			}
			return
		}
		if consecutiveFailures > 0 {
			// Hub recovered after an outage; refresh disk token proactively.
			h.backend.refreshToken()
			consecutiveFailures = 0
		}
		summary, tip := formatTraySummary(ov)
		menuLabel := FormatMenuBarLabel(ov, mode)
		acctActions := BuildTrayAccountActions(ov)
		docLbl, _ := FormatTrayDoctorLabel(ov.DoctorCounts)
		dockState := ExtractTrayDockState(ov)

		var recPtr *TrayRecommendAction
		if len(ov.Accounts) > 1 {
			if rec, rok := h.fetchRecommend(ctx); rok {
				if act, aok := BuildTrayRecommendAction(rec); aok {
					recPtr = &act
				}
			}
		}

		applyTrayState(traySnapshotState{
			summary:          summary,
			tooltip:          tip,
			menuLabel:        menuLabel,
			menuBarMod:       mode,
			accounts:         acctActions,
			recommend:        recPtr,
			doctorLbl:        docLbl,
			dockOffloadMode:  dockState.OffloadMode,
			dockAppRunning:   dockState.AppRunning,
			dockSlotsRunning: dockState.SlotsRunning,
			dockMaxRunning:   dockState.MaxRunning,
		})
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

func (h *desktopHost) fetchRecommend(ctx context.Context) (hub.QuotaRecommendation, bool) {
	var rec hub.QuotaRecommendation
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := h.backend.doAuthenticatedRequest(rctx, http.MethodGet, "/api/quota/recommend?pool=auto", nil)
	if err != nil {
		return rec, false
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return rec, false
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rec); err != nil {
		return rec, false
	}
	return rec, rec.OK || len(rec.StandbyCandidates) > 0
}
