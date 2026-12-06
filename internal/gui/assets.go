package gui

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/frontend"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/version"
)

//go:embed tray.png
var trayIcon []byte // 44x44 (@2x) monochrome black template icon tinted by macOS menu bar

//go:embed icon-1024.png
var appIconLarge []byte // 1024x1024 Tone UI obsidian squircle icon

type hubBackend struct {
	addr       string
	baseURL    string
	authToken  string
	embedded   bool
	inProc     *hub.Server
	inProcHdl  http.Handler
	proxy      *httputil.ReverseProxy
	stopFn     func()
}

func startOrAttachHub(ctx context.Context, cfg config.Config) (*hubBackend, error) {
	addr := strings.TrimSpace(cfg.ListenAddr)
	if addr == "" {
		addr = "127.0.0.1:3778"
	}
	baseURL := "http://" + addr

	// Attach to an already-running healthy local AgyMate Hub (e.g., launchd io.agymate.hub).
	// Retry briefly so launchd restarts finish binding :3778 before we fall back to an embedded Hub.
	// Even when attached, Wails serves THIS binary's embedded frontend.FS() so the desktop UI
	// is never stuck on an older daemon's embedded HTML/CSS.
	if waitHubHealthy(ctx, baseURL, 6, 250*time.Millisecond) {
		target, err := url.Parse(baseURL)
		if err != nil {
			return nil, err
		}
		rp := httputil.NewSingleHostReverseProxy(target)
		rp.FlushInterval = -1 // immediate flush for SSE /api/events
		origDirector := rp.Director
		rp.Director = func(req *http.Request) {
			origDirector(req)
			req.Host = target.Host
			req.Header.Del("Origin")
		}
		return &hubBackend{
			addr:      addr,
			baseURL:   baseURL,
			authToken: strings.TrimSpace(config.LoadHubToken()),
			embedded:  false,
			proxy:     rp,
			stopFn:    func() {},
		}, nil
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("listen local hub: %w", err)
		}
		addr = ln.Addr().String()
		cfg.ListenAddr = addr
		baseURL = "http://" + addr
	}

	srv := hub.NewServer(cfg, frontend.FS())
	srv.Start(ctx)
	hdl := srv.Handler()

	httpSrv := &http.Server{
		Handler:           hdl,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(_ net.Listener) context.Context { return ctx },
	}

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Printf("AgyMate embedded hub error: %v\n", err)
		}
	}()

	var stopOnce sync.Once
	stopFn := func() {
		stopOnce.Do(func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutCtx)
		})
	}

	return &hubBackend{
		addr:      addr,
		baseURL:   baseURL,
		authToken: srv.AuthToken(),
		embedded:  true,
		inProc:    srv,
		inProcHdl: hdl,
		stopFn:    stopFn,
	}, nil
}

func (b *hubBackend) currentToken() string {
	if b.embedded {
		if b.inProc != nil {
			return b.inProc.AuthToken()
		}
		return b.authToken
	}
	if tok := strings.TrimSpace(config.LoadHubToken()); tok != "" {
		return tok
	}
	return b.authToken
}

func (b *hubBackend) serveAPI(w http.ResponseWriter, r *http.Request) {
	if b.embedded && b.inProcHdl != nil {
		req := r.Clone(r.Context())
		req.Host = b.addr
		req.RemoteAddr = "127.0.0.1:0"
		if req.Header.Get("X-AgyMate-Token") == "" && req.Method != http.MethodGet && req.Method != http.MethodHead {
			if tok := b.currentToken(); tok != "" {
				req.Header.Set("X-AgyMate-Token", tok)
			}
		}
		b.inProcHdl.ServeHTTP(w, req)
		return
	}
	if b.proxy != nil {
		b.proxy.ServeHTTP(w, r)
		return
	}
	http.Error(w, "hub backend unavailable", http.StatusServiceUnavailable)
}

type desktopActions struct {
	openMain  func(view string)
	hidePanel func()
	openURL   func(rawURL string)
}

// newDesktopAssetHandler builds the Wails v3 Assets.Handler:
//   - Serves THIS binary's fresh embedded frontend assets (injecting the active hub auth token)
//   - Bridges /api/* (including SSE /api/events) to the in-process or attached local Hub
//   - Exposes /_desktop/* endpoints for JS-to-native window transitions (e.g. Quick Panel -> Main Window)
func newDesktopAssetHandler(backend *hubBackend, actions desktopActions) http.Handler {
	assetsFS := frontend.FS()
	fileSrv := http.FileServerFS(assetsFS)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		// Desktop native bridge routes
		if strings.HasPrefix(path, "/_desktop/") {
			handleDesktopBridge(w, r, backend, actions)
			return
		}

		// Hub REST & SSE routes
		if strings.HasPrefix(path, "/api/") {
			backend.serveAPI(w, r)
			return
		}

		// Embedded fresh index.html with injected CSRF/auth token
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (path == "/" || path == "/index.html") {
			if serveDesktopIndex(w, r, assetsFS, backend.currentToken()) {
				return
			}
		}

		w.Header().Set("Cache-Control", "no-store")
		fileSrv.ServeHTTP(w, r)
	})
}

func serveDesktopIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS, token string) bool {
	raw, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return false
	}
	if token != "" {
		metaTag := []byte(`<meta name="agymate-token" content="` + html.EscapeString(token) + `">` + "\n")
		if idx := bytes.Index(bytes.ToLower(raw), []byte("</head>")); idx >= 0 {
			out := make([]byte, 0, len(raw)+len(metaTag))
			out = append(out, raw[:idx]...)
			out = append(out, metaTag...)
			out = append(out, raw[idx:]...)
			raw = out
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(raw)
	}
	return true
}

func handleDesktopBridge(w http.ResponseWriter, r *http.Request, backend *hubBackend, actions desktopActions) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	switch r.URL.Path {
	case "/_desktop/status":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":       true,
			"desktop":  true,
			"version":  version.Version,
			"hubUrl":   backend.baseURL,
			"embedded": backend.embedded,
		})
	case "/_desktop/open-main":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			View string `json:"view"`
		}
		if r.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			_ = json.Unmarshal(raw, &body)
		}
		if actions.openMain != nil {
			actions.openMain(strings.TrimSpace(body.View))
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	case "/_desktop/hide-panel":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if actions.hidePanel != nil {
			actions.hidePanel()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	case "/_desktop/open-url":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			URL string `json:"url"`
		}
		if r.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			_ = json.Unmarshal(raw, &body)
		}
		u := strings.TrimSpace(body.URL)
		if (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) && actions.openURL != nil {
			actions.openURL(u)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"unknown desktop route"}`))
	}
}

func waitHubHealthy(ctx context.Context, baseURL string, attempts int, interval time.Duration) bool {
	if attempts < 1 {
		attempts = 1
	}
	for i := 0; i < attempts; i++ {
		if hubHealthy(baseURL) {
			return true
		}
		if i+1 >= attempts {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}
	}
	return false
}

func hubHealthy(baseURL string) bool {
	hc := &http.Client{Timeout: 600 * time.Millisecond}
	resp, err := hc.Get(baseURL + "/api/health")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
