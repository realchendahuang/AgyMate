package colab

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	proxyGuardRefusedMarker     = "[colab-playground] refused to create a runtime"
	proxyGuardUnsupportedMarker = "[colab-playground] unsupported colab CLI"
	proxyGuardLoader            = "import base64,sys;b=sys.argv.pop(1);exec(compile(base64.b64decode(b),'proxy_guard.py','exec'),{'__name__':'__main__'})"
)

// TunnelSpec configures one strictly-loopback SSH port forward into a Colab runtime.
type TunnelSpec struct {
	Session      string `json:"session"`
	Account      string `json:"account,omitempty"`
	StateFile    string `json:"stateFile,omitempty"`
	LocalPort    int    `json:"localPort"`
	RemotePort   int    `json:"remotePort"`
	Label        string `json:"label,omitempty"`
	HealthPath   string `json:"healthPath,omitempty"` // optional HTTP health path on local loopback, e.g. "/health"
	DeploymentID string `json:"deploymentId,omitempty"`
}

// Validate enforces Colab safety invariants: loopback-only, valid session name, non-8080 remote port.
func (s TunnelSpec) Validate() error {
	if err := ValidateSessionName(s.Session); err != nil {
		return err
	}
	if s.RemotePort < 1 || s.RemotePort > 65535 {
		return fmt.Errorf("无效的远端端口：%d", s.RemotePort)
	}
	if s.RemotePort == 8080 {
		return errors.New("禁止转发 VM 的 8080 端口（Colab 内置 node 守护进程已占用 8080，请使用 8000/8001 等端口）")
	}
	if s.LocalPort < 0 || s.LocalPort > 65535 {
		return fmt.Errorf("无效的本地端口：%d", s.LocalPort)
	}
	return nil
}

// TunnelView is the JSON representation of an active or reconnecting loopback tunnel.
type TunnelView struct {
	ID           string `json:"id"`
	Session      string `json:"session"`
	Account      string `json:"account,omitempty"`
	Label        string `json:"label,omitempty"`
	LocalPort    int    `json:"localPort"`
	RemotePort   int    `json:"remotePort"`
	LocalURL     string `json:"localUrl"`
	State        string `json:"state"` // starting | open | reconnecting | stopped | failed
	Healthy      bool   `json:"healthy"`
	Reconnects   int    `json:"reconnects"`
	LastError    string `json:"lastError,omitempty"`
	DeploymentID string `json:"deploymentId,omitempty"`
	StartedAt    int64  `json:"startedAt"`
}

type managedTunnel struct {
	mu      sync.RWMutex
	view    TunnelView
	spec    TunnelSpec
	cancel  context.CancelFunc
	done    chan struct{}
	stateCh chan struct{}
}

// TunnelManager supervises strictly-loopback (127.0.0.1) SSH port forwards wrapped with proxy_guard.py.
type TunnelManager struct {
	driver   *CLIDriver
	onChange func()
	mu       sync.RWMutex
	tunnels  map[string]*managedTunnel
}

// NewTunnelManager constructs a loopback SSH TunnelManager.
func NewTunnelManager(driver *CLIDriver, onChange func()) *TunnelManager {
	return &TunnelManager{
		driver:   driver,
		onChange: onChange,
		tunnels:  make(map[string]*managedTunnel),
	}
}

// BuildProxyCommand constructs the OpenSSH ProxyCommand string that runs proxy_guard.py under
// google-colab-cli's Python interpreter so reconnects can NEVER silently allocate a new billed VM.
func BuildProxyCommand(pythonPath, stateFile, session string) (string, error) {
	if strings.TrimSpace(pythonPath) == "" {
		return "", errors.New("未找到 google-colab-cli 对应的 Python 解释器")
	}
	if err := ValidateSessionName(session); err != nil {
		return "", err
	}
	guardB64 := base64.StdEncoding.EncodeToString([]byte(proxyGuardScript))
	args := []string{
		sshShellQuote(pythonPath),
		"-P",
		"-c",
		sshShellQuote(proxyGuardLoader),
		guardB64,
	}
	if strings.TrimSpace(stateFile) != "" {
		args = append(args, "--config", sshShellQuote(stateFile))
	}
	args = append(args, "ssh", "--proxy-mode", "-s", sshShellQuote(session))
	return escapeOpenSSHPercent(strings.Join(args, " ")), nil
}

// Start launches a supervised loopback SSH tunnel (127.0.0.1:<local> -> 127.0.0.1:<remote>) and returns its view.
func (tm *TunnelManager) Start(parentCtx context.Context, spec TunnelSpec) (TunnelView, error) {
	if err := spec.Validate(); err != nil {
		return TunnelView{}, err
	}
	sshBin := tm.driver.FindSSHBinary()
	if sshBin == "" {
		return TunnelView{}, errors.New("未找到系统 ssh 客户端")
	}
	colabBin := tm.driver.FindColabBinary()
	pythonPath := tm.driver.FindColabPython(colabBin)
	if pythonPath == "" {
		return TunnelView{}, errors.New("未找到 google-colab-cli Python 环境，请先安装 google-colab-cli>=0.8.1")
	}
	keyPath, err := EnsureSupportedSSHKey(parentCtx)
	if err != nil {
		return TunnelView{}, err
	}

	if spec.StateFile == "" {
		spec.StateFile = tm.driver.AccountStatePath(spec.Account)
	}
	if spec.LocalPort == 0 {
		p, err := PickFreeLoopbackPort(spec.RemotePort)
		if err != nil {
			return TunnelView{}, err
		}
		spec.LocalPort = p
	}
	proxyCmd, err := BuildProxyCommand(pythonPath, spec.StateFile, spec.Session)
	if err != nil {
		return TunnelView{}, err
	}

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	tctx, cancel := context.WithCancel(parentCtx)
	id := randomShortID("tun")
	mt := &managedTunnel{
		spec:    spec,
		cancel:  cancel,
		done:    make(chan struct{}),
		stateCh: make(chan struct{}, 1),
		view: TunnelView{
			ID:           id,
			Session:      spec.Session,
			Account:      spec.Account,
			Label:        spec.Label,
			LocalPort:    spec.LocalPort,
			RemotePort:   spec.RemotePort,
			LocalURL:     fmt.Sprintf("http://127.0.0.1:%d", spec.LocalPort),
			State:        "starting",
			DeploymentID: spec.DeploymentID,
			StartedAt:    time.Now().Unix(),
		},
	}

	tm.mu.Lock()
	tm.tunnels[id] = mt
	tm.mu.Unlock()
	tm.notify()

	go tm.supervise(tctx, mt, sshBin, keyPath, proxyCmd)

	// Wait briefly (up to 4s) for initial open or fast refusal so CLI/API callers get crisp feedback.
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		v := mt.snapshot()
		if v.State == "open" {
			return v, nil
		}
		if v.State == "failed" {
			return v, errors.New(v.LastError)
		}
		select {
		case <-deadline.C:
			return mt.snapshot(), nil
		case <-mt.done:
			v := mt.snapshot()
			if v.State == "failed" && v.LastError != "" {
				return v, errors.New(v.LastError)
			}
			return v, nil
		case <-mt.stateCh:
		}
	}
}

func (tm *TunnelManager) supervise(ctx context.Context, mt *managedTunnel, sshBin, keyPath, proxyCmd string) {
	defer close(mt.done)
	backoff := 2 * time.Second
	const maxBackoff = 20 * time.Second

	for {
		if ctx.Err() != nil {
			mt.setState("stopped", false, "")
			tm.notify()
			return
		}

		// Before spawning ssh, verify the session still exists in the state file.
		// On reconnect attempts, also fail cleanly if the state file vanished or is empty.
		if mt.spec.StateFile == "" {
			if mt.snapshot().Reconnects > 0 {
				mt.setState("failed", false, "缺少 state 文件，proxy_guard 拒绝自动重连建机")
				tm.notify()
				return
			}
		} else {
			if _, statErr := os.Stat(mt.spec.StateFile); statErr == nil {
				if _, ok := ReadStateFileSession(mt.spec.StateFile, mt.spec.Session); !ok {
					mt.setState("failed", false, "会话已不在 state 文件中，proxy_guard 阻止新建计费 VM")
					tm.notify()
					return
				}
			} else if mt.snapshot().Reconnects > 0 {
				mt.setState("failed", false, "state 文件已丢失，proxy_guard 拒绝自动重连建机")
				tm.notify()
				return
			}
		}

		args := []string{
			"-N", "-T",
			"-F", "/dev/null",
			"-i", keyPath,
			"-o", "IdentitiesOnly=yes",
			"-o", "BatchMode=yes",
			"-o", "ExitOnForwardFailure=yes",
			"-o", "StrictHostKeyChecking=no",
			"-o", "UserKnownHostsFile=/dev/null",
			"-o", "ServerAliveInterval=30",
			"-o", "ServerAliveCountMax=3",
			"-o", "ConnectTimeout=25",
			"-o", "ProxyCommand=" + proxyCmd,
			"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", mt.spec.LocalPort, mt.spec.RemotePort),
			"root@colab-runtime",
		}

		cmd := exec.CommandContext(ctx, sshBin, args...)
		configureTunnelProc(cmd)
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			mt.setState("failed", false, err.Error())
			tm.notify()
			return
		}
		if err := cmd.Start(); err != nil {
			mt.setState("failed", false, "启动 ssh 失败："+err.Error())
			tm.notify()
			return
		}

		var stderrMu sync.Mutex
		var stderrLines []string
		refused := false
		unsupported := false
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			sc := bufio.NewScanner(stderrPipe)
			for sc.Scan() {
				ln := strings.TrimSpace(sc.Text())
				if ln == "" {
					continue
				}
				stderrMu.Lock()
				if strings.Contains(ln, proxyGuardRefusedMarker) {
					refused = true
				}
				if strings.Contains(ln, proxyGuardUnsupportedMarker) {
					unsupported = true
				}
				if len(stderrLines) < 20 {
					stderrLines = append(stderrLines, ln)
				}
				stderrMu.Unlock()
			}
		}()

		probeCtx, probeCancel := context.WithCancel(ctx)
		go tm.pollLocalPort(probeCtx, mt)

		waitErr := cmd.Wait()
		probeCancel()
		<-readDone

		if ctx.Err() != nil {
			mt.setState("stopped", false, "")
			tm.notify()
			return
		}

		stderrMu.Lock()
		isRefused := refused
		isUnsupported := unsupported
		lastErrText := strings.Join(stderrLines, " | ")
		stderrMu.Unlock()

		if isRefused {
			mt.setState("failed", false, "Colab 运行时已释放，防误开护栏已拒绝重连建机")
			tm.notify()
			return
		}
		if isUnsupported {
			mt.setState("failed", false, "google-colab-cli 版本与防误开护栏不兼容，请升级至 >= 0.8.1")
			tm.notify()
			return
		}
		if lastErrText == "" && waitErr != nil {
			lastErrText = waitErr.Error()
		}
		if len(lastErrText) > 220 {
			lastErrText = lastErrText[:220] + "…"
		}

		mt.mu.Lock()
		mt.view.State = "reconnecting"
		mt.view.Healthy = false
		mt.view.Reconnects++
		mt.view.LastError = lastErrText
		mt.mu.Unlock()
		tm.notify()

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			mt.setState("stopped", false, "")
			tm.notify()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (tm *TunnelManager) pollLocalPort(ctx context.Context, mt *managedTunnel) {
	hc := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			Proxy:               nil, // Loopback tunnel health checks must bypass HTTP_PROXY/ALL_PROXY
			MaxIdleConns:        4,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		},
	}
	addr := fmt.Sprintf("127.0.0.1:%d", mt.spec.LocalPort)
	interval := 1 * time.Second

	for {
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err != nil {
			interval = 1 * time.Second
			continue
		}
		_ = conn.Close()

		healthy := true
		if mt.spec.HealthPath != "" {
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+mt.spec.HealthPath, nil)
			if reqErr == nil {
				resp, hErr := hc.Do(req)
				if hErr != nil {
					healthy = false
				} else {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					resp.Body.Close()
					healthy = resp.StatusCode >= 200 && resp.StatusCode < 500
				}
			}
		}

		mt.mu.Lock()
		changed := mt.view.State != "open" || mt.view.Healthy != healthy
		mt.view.State = "open"
		mt.view.Healthy = healthy
		if healthy {
			mt.view.LastError = ""
		}
		mt.mu.Unlock()
		if changed {
			mt.signalState()
			tm.notify()
		}
		if healthy {
			if mt.spec.HealthPath == "" {
				// Without an HTTP health path, ssh exit already triggers reconnect in supervise().
				return
			}
			interval = 10 * time.Second
		} else {
			interval = 2 * time.Second
		}
	}
}

// Stop terminates one tunnel by ID and waits briefly for cleanup.
func (tm *TunnelManager) Stop(id string) bool {
	tm.mu.Lock()
	mt, ok := tm.tunnels[id]
	if ok {
		delete(tm.tunnels, id)
	}
	tm.mu.Unlock()
	if !ok {
		return false
	}
	mt.cancel()
	select {
	case <-mt.done:
	case <-time.After(3 * time.Second):
	}
	tm.notify()
	return true
}

// CloseForSession stops all tunnels bound to a given Colab session (MUST be called before StopSession).
func (tm *TunnelManager) CloseForSession(session string) int {
	tm.mu.Lock()
	var toClose []*managedTunnel
	for id, mt := range tm.tunnels {
		if strings.EqualFold(mt.spec.Session, session) {
			toClose = append(toClose, mt)
			delete(tm.tunnels, id)
		}
	}
	tm.mu.Unlock()
	for _, mt := range toClose {
		mt.cancel()
		select {
		case <-mt.done:
		case <-time.After(2 * time.Second):
		}
	}
	if len(toClose) > 0 {
		tm.notify()
	}
	return len(toClose)
}

// CloseAll stops every active tunnel on shutdown.
func (tm *TunnelManager) CloseAll() {
	tm.mu.Lock()
	all := make([]*managedTunnel, 0, len(tm.tunnels))
	for id, mt := range tm.tunnels {
		all = append(all, mt)
		delete(tm.tunnels, id)
	}
	tm.mu.Unlock()
	for _, mt := range all {
		mt.cancel()
		select {
		case <-mt.done:
		case <-time.After(2 * time.Second):
		}
	}
}

// List returns snapshots of all currently managed tunnels.
func (tm *TunnelManager) List() []TunnelView {
	tm.mu.RLock()
	out := make([]TunnelView, 0, len(tm.tunnels))
	for _, mt := range tm.tunnels {
		out = append(out, mt.snapshot())
	}
	tm.mu.RUnlock()
	return out
}

func (mt *managedTunnel) snapshot() TunnelView {
	mt.mu.RLock()
	defer mt.mu.RUnlock()
	return mt.view
}

func (mt *managedTunnel) setState(state string, healthy bool, errText string) {
	mt.mu.Lock()
	mt.view.State = state
	mt.view.Healthy = healthy
	mt.view.LastError = errText
	mt.mu.Unlock()
	mt.signalState()
}

func (mt *managedTunnel) signalState() {
	if mt.stateCh == nil {
		return
	}
	select {
	case mt.stateCh <- struct{}{}:
	default:
	}
}

func (tm *TunnelManager) notify() {
	if tm.onChange != nil {
		tm.onChange()
	}
}

// PickFreeLoopbackPort tries preferredPort first on 127.0.0.1, then falls back to an OS-assigned free port.
func PickFreeLoopbackPort(preferred int) (int, error) {
	if preferred >= 1024 && preferred <= 65535 && preferred != 8080 {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferred)); err == nil {
			_ = ln.Close()
			return preferred, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("分配本地回环端口失败：%w", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func sshShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func escapeOpenSSHPercent(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

func randomShortID(prefix string) string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()%100000)
	}
	return prefix + "-" + hex.EncodeToString(buf)
}
