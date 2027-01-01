//go:build windows

package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

func init() {
	builtinHelperRunner = runWindowsUIAHelper
}

type winGeminiProc struct {
	PID       int     `json:"pid"`
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	UptimeSec float64 `json:"uptime_sec"`
}

var (
	winGeminiPIDCacheMu sync.Mutex
	winGeminiPIDVal     []winGeminiProc
	winGeminiPIDAt      time.Time
)

const winGeminiPIDCacheTTL = 3 * time.Second

func invalidateWinGeminiPIDCache() {
	winGeminiPIDCacheMu.Lock()
	winGeminiPIDAt = time.Time{}
	winGeminiPIDVal = nil
	winGeminiPIDCacheMu.Unlock()
}

func defaultWindowsGeminiCandidates() []string {
	var out []string
	if custom := strings.TrimSpace(os.Getenv("AGYMATE_GEMINI_APP_PATH")); custom != "" {
		out = append(out, custom)
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		out = append(out,
			filepath.Join(localAppData, "Google", "Gemini", "Gemini.exe"),
			filepath.Join(localAppData, "Programs", "Gemini", "Gemini.exe"),
		)
	}
	if progFiles := strings.TrimSpace(os.Getenv("PROGRAMFILES")); progFiles != "" {
		out = append(out, filepath.Join(progFiles, "Google", "Gemini", "Gemini.exe"))
	}
	return out
}

func detectWindowsGeminiAppPath(procs []winGeminiProc) (string, bool) {
	for _, p := range procs {
		if pp := strings.TrimSpace(p.Path); pp != "" {
			if st, err := os.Stat(pp); err == nil && !st.IsDir() {
				return pp, true
			}
		}
	}
	candidates := defaultWindowsGeminiCandidates()
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, true
		}
	}
	if len(candidates) > 0 {
		return candidates[0], false
	}
	return `C:\Program Files\Google\Gemini\Gemini.exe`, false
}

func getWindowsGeminiProcs() []winGeminiProc {
	now := time.Now()
	winGeminiPIDCacheMu.Lock()
	if !winGeminiPIDAt.IsZero() && now.Sub(winGeminiPIDAt) < winGeminiPIDCacheTTL {
		out := make([]winGeminiProc, len(winGeminiPIDVal))
		copy(out, winGeminiPIDVal)
		winGeminiPIDCacheMu.Unlock()
		return out
	}
	winGeminiPIDCacheMu.Unlock()
	return getWindowsGeminiProcsFresh()
}

func getWindowsGeminiProcsFresh() []winGeminiProc {
	sel := LoadWindowsUIASelectors()
	baseNames := make([]string, 0, len(sel.ProcessNames))
	for _, pn := range sel.ProcessNames {
		n := strings.TrimSuffix(strings.TrimSpace(pn), ".exe")
		n = strings.TrimSuffix(n, ".EXE")
		if n != "" {
			baseNames = append(baseNames, n)
		}
	}
	if len(baseNames) == 0 {
		baseNames = []string{"Gemini", "GoogleGemini", "gemini-desktop"}
	}
	reqBytes, _ := json.Marshal(map[string]any{"names": baseNames})
	script := `
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
$now = Get-Date
$res = @()
foreach ($n in $req.names) {
  $ps = Get-Process -Name $n -ErrorAction SilentlyContinue
  foreach ($p in $ps) {
    $up = 0.0
    $exePath = ""
    try { $up = [Math]::Max(0.0, ($now - $p.StartTime).TotalSeconds) } catch {}
    try { $exePath = [string]$p.Path } catch {}
    $res += [PSCustomObject]@{
      pid = [int]$p.Id
      name = [string]$p.ProcessName
      path = $exePath
      uptime_sec = [Math]::Round($up, 2)
    }
  }
}
ConvertTo-Json -InputObject @($res) -Compress
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := runHiddenPowerShell(ctx, script, string(reqBytes))
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(out)
	if raw == "" || raw == "null" {
		return nil
	}
	var procs []winGeminiProc
	if strings.HasPrefix(raw, "{") {
		var single winGeminiProc
		if json.Unmarshal([]byte(raw), &single) == nil && single.PID > 0 {
			procs = append(procs, single)
		}
	} else {
		_ = json.Unmarshal([]byte(raw), &procs)
	}
	cached := make([]winGeminiProc, len(procs))
	copy(cached, procs)
	winGeminiPIDCacheMu.Lock()
	winGeminiPIDVal = cached
	winGeminiPIDAt = time.Now()
	winGeminiPIDCacheMu.Unlock()
	return procs
}

// ProbePlatform reports Windows 10/11 native UIA readiness, Gemini desktop app install/run state,
// and builtin helper status.
func ProbePlatform(helperBinOverride string) PlatformInfo {
	info := PlatformInfo{
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		Supported:   true,
		HelperBuilt: true,
	}

	procs := getWindowsGeminiProcs()
	appPath, installed := detectWindowsGeminiAppPath(procs)
	info.AppPath = appPath
	info.AppInstalled = installed
	if len(procs) > 0 {
		info.AppRunning = true
		var maxUp float64
		for _, p := range procs {
			if p.UptimeSec > maxUp {
				maxUp = p.UptimeSec
			}
		}
		info.AppUptimeSec = maxUp
	}

	hp := strings.TrimSpace(helperBinOverride)
	if hp == "" {
		if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")); env != "" {
			hp = env
		} else if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")); env != "" {
			hp = env
		} else {
			hp = BuiltinWindowsUIAHelper
		}
	}
	info.HelperPath = hp
	return info
}

// GetGeminiAppUptimeSec returns the longest uptime in seconds among running Windows Gemini processes.
func GetGeminiAppUptimeSec() (float64, bool) {
	procs := getWindowsGeminiProcs()
	if len(procs) == 0 {
		return 0, false
	}
	var maxUp float64
	for _, p := range procs {
		if p.UptimeSec > maxUp {
			maxUp = p.UptimeSec
		}
	}
	return maxUp, true
}

// EnsureHelperBinary returns an explicit override if configured, or BuiltinWindowsUIAHelper.
func (e *Engine) EnsureHelperBinary() (string, error) {
	if override := strings.TrimSpace(e.cfg.HelperBin); override != "" {
		return override, nil
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")); env != "" {
		return env, nil
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")); env != "" {
		return env, nil
	}
	return BuiltinWindowsUIAHelper, nil
}

// QuitGeminiApp gracefully requests running Windows Gemini desktop processes to close.
func QuitGeminiApp(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	invalidateWinGeminiPIDCache()
	defer invalidateWinGeminiPIDCache()
	procs := getWindowsGeminiProcsFresh()
	if len(procs) == 0 {
		return nil
	}
	pids := make([]int, 0, len(procs))
	for _, p := range procs {
		if p.PID > 0 {
			pids = append(pids, p.PID)
		}
	}
	if len(pids) == 0 {
		return nil
	}
	reqBytes, _ := json.Marshal(map[string]any{"pids": pids})
	qctx, qcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	defer qcancel()
	_, err := runHiddenPowerShell(qctx, `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
foreach ($id in $req.pids) {
  $p = Get-Process -Id $id -ErrorAction SilentlyContinue
  if ($p) { $null = $p.CloseMainWindow() }
}
`, string(reqBytes))
	return err
}

// RestartGeminiAppProcess gracefully closes Windows Gemini desktop processes, falls back to
// forceful termination, relaunches minimized in the background, and waits for the UIA window.
func (e *Engine) RestartGeminiAppProcess(ctx context.Context, probeConvID string) (bool, string, float64) {
	t0 := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	invalidateWinGeminiPIDCache()
	defer invalidateWinGeminiPIDCache()

	procs := getWindowsGeminiProcsFresh()
	appPath, installed := detectWindowsGeminiAppPath(procs)

	if len(procs) > 0 {
		pids := make([]int, 0, len(procs))
		for _, p := range procs {
			if p.PID > 0 {
				pids = append(pids, p.PID)
			}
		}
		reqBytes, _ := json.Marshal(map[string]any{"pids": pids})
		qctx, qcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
		_, _ = runHiddenPowerShell(qctx, `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
foreach ($id in $req.pids) {
  $p = Get-Process -Id $id -ErrorAction SilentlyContinue
  if ($p) { $null = $p.CloseMainWindow() }
}
`, string(reqBytes))
		qcancel()
	}

	quitDeadline := time.Now().Add(time.Duration(AppQuitWaitSec * float64(time.Second)))
	pollDur := time.Duration(AppRestartPollSec * float64(time.Second))
	for time.Now().Before(quitDeadline) {
		if len(getWindowsGeminiProcsFresh()) == 0 {
			break
		}
		if !sleepCtx(ctx, pollDur) {
			return false, "已取消", time.Since(t0).Seconds()
		}
	}

	if remaining := getWindowsGeminiProcsFresh(); len(remaining) > 0 {
		pids := make([]int, 0, len(remaining))
		for _, p := range remaining {
			if p.PID > 0 {
				pids = append(pids, p.PID)
			}
		}
		reqBytes, _ := json.Marshal(map[string]any{"pids": pids})
		kctx, kcancel := context.WithTimeout(ctx, time.Duration(AppKillWaitSec*float64(time.Second)))
		_, _ = runHiddenPowerShell(kctx, `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
foreach ($id in $req.pids) {
  Stop-Process -Id $id -Force -ErrorAction SilentlyContinue
}
`, string(reqBytes))
		kcancel()
	}

	if !installed || strings.TrimSpace(appPath) == "" {
		return false, fmt.Sprintf("未找到 Windows Gemini 可执行文件：%s", appPath), time.Since(t0).Seconds()
	}

	lctx, lcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	cmd := exec.CommandContext(lctx, appPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	launchErr := cmd.Start()
	lcancel()
	if launchErr != nil {
		return false, fmt.Sprintf("启动失败(%v)", launchErr), time.Since(t0).Seconds()
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}

	launchDeadline := time.Now().Add(time.Duration(AppLaunchWaitSec * float64(time.Second)))
	windowReady := false
	probeSec := 0.0
	probeName := "dump"
	probeTimeout := time.Duration(AppPostRestartProbeTimeoutSec * float64(time.Second))

	for time.Now().Before(launchDeadline) {
		if len(getWindowsGeminiProcsFresh()) > 0 {
			p0 := time.Now()
			code, resp, _ := runWindowsUIAHelper(ctx, []string{"dump"}, probeTimeout)
			probeSec = time.Since(p0).Seconds()
			if code == 0 && resp.OK {
				windowReady = true
				break
			}
		}
		if !sleepCtx(ctx, pollDur) {
			return false, "已取消", time.Since(t0).Seconds()
		}
	}

	if windowReady && strings.TrimSpace(probeConvID) != "" {
		p0 := time.Now()
		code, resp, _ := runWindowsUIAHelper(ctx, []string{"conv-status", "--conv-id", probeConvID}, probeTimeout)
		csSec := time.Since(p0).Seconds()
		if code == 0 && resp.OK {
			probeName = "conv-status"
			probeSec = csSec
		}
	}

	elapsed := time.Since(t0).Seconds()
	if !windowReady {
		return false, fmt.Sprintf("主窗口未就绪(重启耗时 %.1fs)", elapsed), elapsed
	}
	return true, fmt.Sprintf("重启后 %s %.1fs（总重启耗时 %.1fs）", probeName, probeSec, elapsed), elapsed
}
