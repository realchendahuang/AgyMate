package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/realchendahuang/AgyMate/frontend"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/version"
)

const (
	// maxRetryBodyBytes caps in-memory request body buffering for transparent 401 token-refresh retries.
	maxRetryBodyBytes = 2 << 20 // 2 MiB
)

// sharedLoopbackClient is reused for short loopback REST calls (health probe, overview, CDP sync)
// to avoid allocating new http.Client instances on every tick.
var sharedLoopbackClient = &http.Client{
	Transport: newLoopbackTransport(),
	Timeout:   5 * time.Second,
}

func newLoopbackTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil, // local loopback must never route through system HTTP proxies
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

type hubBackend struct {
	addr       string
	baseURL    string
	embedded   bool
	inProc     *hub.Server
	inProcHdl  http.Handler
	proxy      *httputil.ReverseProxy
	httpClient *http.Client
	stopFn     func()

	tokenMu     sync.RWMutex
	authToken   string
	tokenStale  atomic.Bool
	loadTokenFn func() string // defaults to config.LoadHubToken; injectable in tests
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
		return newAttachedHubBackend(addr, baseURL, config.LoadHubToken)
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
		addr:       addr,
		baseURL:    baseURL,
		authToken:  srv.AuthToken(),
		embedded:   true,
		inProc:     srv,
		inProcHdl:  hdl,
		httpClient: sharedLoopbackClient,
		stopFn:     stopFn,
	}, nil
}

func newAttachedHubBackend(addr, baseURL string, loadTokenFn func() string) (*hubBackend, error) {
	target, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	if loadTokenFn == nil {
		loadTokenFn = config.LoadHubToken
	}

	b := &hubBackend{
		addr:        addr,
		baseURL:     baseURL,
		authToken:   strings.TrimSpace(loadTokenFn()),
		embedded:    false,
		httpClient:  sharedLoopbackClient,
		loadTokenFn: loadTokenFn,
		stopFn:      func() {},
	}

	rp := httputil.NewSingleHostReverseProxy(target)
	rp.FlushInterval = -1 // immediate flush for SSE /api/events
	rp.Transport = &tokenRefreshingTransport{
		backend: b,
		base:    newLoopbackTransport(), // dedicated transport without Client.Timeout so SSE streams never expire
	}
	origDirector := rp.Director
	rp.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = target.Host
		req.Header.Del("Origin")
	}
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, _ error) {
		b.markTokenStale()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"ok":false,"error":"AgyMate Hub 正在重连或未启动"}`))
	}
	b.proxy = rp
	return b, nil
}

func (b *hubBackend) client() *http.Client {
	if b != nil && b.httpClient != nil {
		return b.httpClient
	}
	return sharedLoopbackClient
}

func (b *hubBackend) markTokenStale() {
	if b != nil && !b.embedded {
		b.tokenStale.Store(true)
	}
}

func (b *hubBackend) cachedToken() string {
	if b == nil {
		return ""
	}
	if b.embedded {
		if b.inProc != nil {
			return b.inProc.AuthToken()
		}
		b.tokenMu.RLock()
		tok := b.authToken
		b.tokenMu.RUnlock()
		return tok
	}
	b.tokenMu.RLock()
	tok := b.authToken
	b.tokenMu.RUnlock()
	return tok
}

// refreshToken reloads the active Hub auth token from disk (in attached mode) and updates
// the in-memory cache so subsequent proxy/REST requests immediately use the rotated token.
func (b *hubBackend) refreshToken() string {
	if b == nil {
		return ""
	}
	if b.embedded {
		return b.cachedToken()
	}
	fn := b.loadTokenFn
	if fn == nil {
		fn = config.LoadHubToken
	}
	if tok := strings.TrimSpace(fn()); tok != "" {
		b.tokenMu.Lock()
		b.authToken = tok
		b.tokenMu.Unlock()
		b.tokenStale.Store(false)
		return tok
	}
	b.tokenStale.Store(false)
	return b.cachedToken()
}

// activeToken returns the cached token, reloading from disk if empty or marked stale.
func (b *hubBackend) activeToken() string {
	if b == nil {
		return ""
	}
	if b.embedded {
		return b.cachedToken()
	}
	if b.tokenStale.Load() {
		return b.refreshToken()
	}
	if tok := b.cachedToken(); tok != "" {
		return tok
	}
	return b.refreshToken()
}

// currentToken always returns the freshest available token (reloading from disk in attached mode),
// suitable for index.html injection and explicit reloads.
func (b *hubBackend) currentToken() string {
	if b == nil {
		return ""
	}
	if b.embedded {
		return b.cachedToken()
	}
	return b.refreshToken()
}

// doAuthenticatedRequest performs a short REST request against the local Hub using the shared
// loopback client. On HTTP 401 in attached mode, it reloads the rotated hub.token and retries once.
func (b *hubBackend) doAuthenticatedRequest(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	doOnce := func(tok string) (*http.Response, error) {
		var rdr io.Reader
		if len(body) > 0 {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, rdr)
		if err != nil {
			return nil, err
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("X-AgyMate-Token", tok)
		}
		return b.client().Do(req)
	}

	tok := b.activeToken()
	resp, err := doOnce(tok)
	if err != nil {
		b.markTokenStale()
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && !b.embedded {
		newTok := b.refreshToken()
		if newTok != "" && newTok != tok {
			drainAndClose(resp.Body)
			return doOnce(newTok)
		}
	}
	return resp, nil
}

// tokenRefreshingTransport wraps the reverse-proxy RoundTripper in attached mode so that:
//   - Mutating requests, /api/config, and requests carrying a stale WKWebView HUB_TOKEN
//     receive the backend's current valid X-AgyMate-Token.
//   - On SSE /api/events reconnect or /api/config reads, the cached token is refreshed from disk.
//   - On HTTP 401 (e.g. Hub restarted and rotated hub.token), the transport reloads hub.token
//     and transparently retries the request once with the buffered body.
type tokenRefreshingTransport struct {
	backend *hubBackend
	base    http.RoundTripper
}

func (t *tokenRefreshingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}

	// SSE stream: refresh token on reconnect so subsequent UI mutations immediately hold the new token,
	// and pass straight through without body buffering.
	if req.URL != nil && req.URL.Path == "/api/events" {
		t.backend.refreshToken()
		resp, err := base.RoundTrip(req)
		if err != nil {
			t.backend.markTokenStale()
		}
		return resp, err
	}

	isMutating := req.Method != http.MethodGet && req.Method != http.MethodHead
	isConfigRead := req.URL != nil && req.URL.Path == "/api/config"

	var tok string
	if isConfigRead {
		tok = t.backend.refreshToken()
	} else {
		tok = t.backend.activeToken()
	}

	shouldInject := isMutating || isConfigRead || req.Header.Get("X-AgyMate-Token") != ""

	var (
		bodyBytes    []byte
		hasBuffered  bool
		canRetryBody = true
		restoreBody  io.ReadCloser
	)
	if isMutating && req.Body != nil && req.Body != http.NoBody {
		if req.ContentLength > maxRetryBodyBytes {
			canRetryBody = false
		} else {
			buf, err := io.ReadAll(io.LimitReader(req.Body, maxRetryBodyBytes+1))
			if err != nil {
				_ = req.Body.Close()
				return nil, err
			}
			if int64(len(buf)) <= maxRetryBodyBytes {
				_ = req.Body.Close()
				bodyBytes = buf
				hasBuffered = true
			} else {
				canRetryBody = false
				restoreBody = &multiReadCloser{
					Reader: io.MultiReader(bytes.NewReader(buf), req.Body),
					Closer: req.Body,
				}
			}
		}
	}

	buildAttempt := func(token string) *http.Request {
		cloned := req.Clone(req.Context())
		if hasBuffered {
			if len(bodyBytes) == 0 {
				cloned.Body = http.NoBody
				cloned.ContentLength = 0
			} else {
				cloned.Body = io.NopCloser(bytes.NewReader(bodyBytes))
				cloned.ContentLength = int64(len(bodyBytes))
			}
			cloned.TransferEncoding = nil
		} else if restoreBody != nil {
			cloned.Body = restoreBody
		}
		if shouldInject && token != "" {
			cloned.Header.Set("X-AgyMate-Token", token)
		}
		return cloned
	}

	resp, err := base.RoundTrip(buildAttempt(tok))
	if err != nil {
		t.backend.markTokenStale()
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized && canRetryBody {
		newTok := t.backend.refreshToken()
		if newTok != "" && newTok != tok {
			drainAndClose(resp.Body)
			shouldInject = true
			return base.RoundTrip(buildAttempt(newTok))
		}
	}
	return resp, nil
}

type multiReadCloser struct {
	io.Reader
	io.Closer
}

func drainAndClose(rc io.ReadCloser) {
	if rc == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 4096))
	_ = rc.Close()
}

func (b *hubBackend) serveAPI(w http.ResponseWriter, r *http.Request) {
	if b.embedded && b.inProcHdl != nil {
		req := r.Clone(r.Context())
		req.Host = b.addr
		req.RemoteAddr = "127.0.0.1:0"
		isMutating := req.Method != http.MethodGet && req.Method != http.MethodHead
		if isMutating || req.URL.Path == "/api/config" || req.Header.Get("X-AgyMate-Token") != "" {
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
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"ok":false,"error":"hub backend unavailable"}`))
}

type desktopActions struct {
	openMain  func(view string)
	hidePanel func()
	openURL   func(rawURL string)
}

// newDesktopAssetHandler builds the Wails v3 Assets.Handler:
//   - Serves THIS binary's fresh embedded frontend assets (reusing hub.ServeIndexHTML for CSRF token injection)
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

		// Embedded fresh index.html with injected CSRF/auth token (shared helper from internal/hub)
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (path == "/" || path == "/index.html") {
			if hub.ServeIndexHTML(w, r, assetsFS, backend.currentToken()) {
				return
			}
		}

		if strings.HasPrefix(path, "/fonts/") {
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		} else if strings.HasSuffix(path, ".svg") || strings.HasSuffix(path, ".png") {
			w.Header().Set("Cache-Control", "private, max-age=3600")
		} else {
			w.Header().Set("Cache-Control", "private, max-age=60")
		}
		fileSrv.ServeHTTP(w, r)
	})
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
			if len(bytes.TrimSpace(raw)) > 0 {
				if err := json.Unmarshal(raw, &body); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"ok":false,"error":"invalid json body"}`))
					return
				}
			}
		}
		view, ok := ValidateDesktopView(body.View)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid view"}`))
			return
		}
		if actions.openMain != nil {
			actions.openMain(view)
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
			if len(bytes.TrimSpace(raw)) > 0 {
				if err := json.Unmarshal(raw, &body); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"ok":false,"error":"invalid json body"}`))
					return
				}
			}
		}
		safeURL, ok := validateExternalURL(body.URL)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid url"}`))
			return
		}
		if actions.openURL != nil {
			actions.openURL(safeURL)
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
		if hubHealthy(ctx, baseURL) {
			return true
		}
		if i+1 >= attempts {
			return false
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	return false
}

func hubHealthy(ctx context.Context, baseURL string) bool {
	rctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, baseURL+"/api/health", nil)
	if err != nil {
		return false
	}
	resp, err := sharedLoopbackClient.Do(req)
	if err != nil {
		return false
	}
	drainAndClose(resp.Body)
	return resp.StatusCode == http.StatusOK
}
