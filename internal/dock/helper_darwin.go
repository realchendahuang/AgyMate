//go:build darwin

package dock

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed axhelper/*.swift
var embeddedAXHelperFS embed.FS

type embeddedSwiftSource struct {
	name string
	data []byte
}

func readEmbeddedAXHelperSources() ([]embeddedSwiftSource, error) {
	entries, err := fs.ReadDir(embeddedAXHelperFS, "axhelper")
	if err != nil {
		return nil, fmt.Errorf("读取内置 axhelper 源码目录失败：%w", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".swift") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, errors.New("内置 axhelper 源码目录为空")
	}
	sources := make([]embeddedSwiftSource, 0, len(names))
	for _, name := range names {
		data, err := fs.ReadFile(embeddedAXHelperFS, "axhelper/"+name)
		if err != nil {
			return nil, fmt.Errorf("读取内置 Swift 源码 %s 失败：%w", name, err)
		}
		sources = append(sources, embeddedSwiftSource{name: name, data: data})
	}
	return sources, nil
}

type verifiedHelperCache struct {
	path    string
	sum     string
	modTime time.Time
	size    int64
}

var (
	helperBuildMu     sync.Mutex
	embeddedHelperSum string
	helperCache       verifiedHelperCache

	macOSVerOnce   sync.Once
	macOSVerCached string

	swiftcCacheMu sync.Mutex
	swiftcPathVal string
	swiftcAt      time.Time

	geminiPIDCacheMu sync.Mutex
	geminiPIDVal     []geminiProc
	geminiPIDAt      time.Time
)

const (
	swiftcCacheTTL    = 5 * time.Minute
	geminiPIDCacheTTL = 3 * time.Second
)

func cachedMacOSVersion() string {
	macOSVerOnce.Do(func() {
		swCtx, swCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer swCancel()
		if out, err := exec.CommandContext(swCtx, "/usr/bin/sw_vers", "-productVersion").Output(); err == nil {
			macOSVerCached = strings.TrimSpace(string(out))
		}
	})
	return macOSVerCached
}

func cachedSwiftcPath() string {
	now := time.Now()
	swiftcCacheMu.Lock()
	if !swiftcAt.IsZero() && now.Sub(swiftcAt) < swiftcCacheTTL {
		v := swiftcPathVal
		swiftcCacheMu.Unlock()
		return v
	}
	swiftcCacheMu.Unlock()

	p, _ := exec.LookPath("swiftc")
	swiftcCacheMu.Lock()
	swiftcPathVal = p
	swiftcAt = time.Now()
	swiftcCacheMu.Unlock()
	return p
}

func invalidateGeminiPIDCache() {
	geminiPIDCacheMu.Lock()
	geminiPIDAt = time.Time{}
	geminiPIDVal = nil
	geminiPIDCacheMu.Unlock()
}

func init() {
	sources, err := readEmbeddedAXHelperSources()
	if err != nil {
		panic(err)
	}
	h := sha256.New()
	for _, src := range sources {
		h.Write([]byte(src.name))
		h.Write([]byte{0})
		h.Write(src.data)
		h.Write([]byte{0})
	}
	embeddedHelperSum = hex.EncodeToString(h.Sum(nil))
}

// ProbePlatform reports macOS 15+ Apple Silicon compatibility, Gemini.app install/run state,
// and Swift helper readiness.
func ProbePlatform(helperBinOverride string) PlatformInfo {
	info := PlatformInfo{
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		AppPath: defaultGeminiAppPath,
	}
	info.MacOSVersion = cachedMacOSVersion()
	major := parseMajorVersion(info.MacOSVersion)
	switch {
	case runtime.GOARCH != "arm64":
		info.Supported = false
		info.UnsupportedMsg = "官方 /Applications/Gemini.app 仅支持 Apple Silicon (arm64)，当前架构为 " + runtime.GOARCH
	case major > 0 && major < 15:
		info.Supported = false
		info.UnsupportedMsg = fmt.Sprintf("官方 /Applications/Gemini.app 需要 macOS 15 (Sequoia) 及以上，当前为 macOS %s", info.MacOSVersion)
	default:
		info.Supported = true
	}

	if st, err := os.Stat(defaultGeminiAppPath); err == nil && st.IsDir() {
		info.AppInstalled = true
	}
	if info.AppInstalled {
		if pids := GetGeminiAppPIDs(); len(pids) > 0 {
			info.AppRunning = true
			var maxUp float64
			for _, p := range pids {
				if p.UptimeSec > maxUp {
					maxUp = p.UptimeSec
				}
			}
			info.AppUptimeSec = maxUp
		}
	}
	info.SwiftcPath = cachedSwiftcPath()
	hp := strings.TrimSpace(helperBinOverride)
	isExplicit := hp != ""
	if !isExplicit {
		if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")); env != "" {
			hp = env
			isExplicit = true
		} else if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")); env != "" {
			hp = env
			isExplicit = true
		} else {
			hp = DefaultHelperCachePath()
		}
	}
	info.HelperPath = hp
	if st, err := os.Stat(hp); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
		if isExplicit {
			info.HelperBuilt = true
		} else if curSum, rerr := os.ReadFile(hp + ".sha256"); rerr == nil && strings.TrimSpace(string(curSum)) == embeddedHelperSum {
			info.HelperBuilt = true
		}
	}
	return info
}

func parseMajorVersion(ver string) int {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return 0
	}
	first, _, _ := strings.Cut(ver, ".")
	n, err := strconv.Atoi(first)
	if err != nil {
		return 0
	}
	return n
}

// GetGeminiAppPIDs returns running /Applications/Gemini.app/Contents/MacOS/Gemini processes
// using a short TTL cache so repeated overview/UI reads avoid spawning `ps`.
func GetGeminiAppPIDs() []geminiProc {
	now := time.Now()
	geminiPIDCacheMu.Lock()
	if !geminiPIDAt.IsZero() && now.Sub(geminiPIDAt) < geminiPIDCacheTTL {
		out := make([]geminiProc, len(geminiPIDVal))
		copy(out, geminiPIDVal)
		geminiPIDCacheMu.Unlock()
		return out
	}
	geminiPIDCacheMu.Unlock()

	return getGeminiAppPIDsFresh()
}

func getGeminiAppPIDsFresh() []geminiProc {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-eo", "pid=,etime=,comm=").Output()
	if err != nil {
		return nil
	}
	procs := parseDarwinGeminiPSOutput(string(out))
	cached := make([]geminiProc, len(procs))
	copy(cached, procs)
	geminiPIDCacheMu.Lock()
	geminiPIDVal = cached
	geminiPIDAt = time.Now()
	geminiPIDCacheMu.Unlock()
	return procs
}

// GetGeminiAppUptimeSec returns the longest uptime in seconds among running Gemini.app instances.
func GetGeminiAppUptimeSec() (float64, bool) {
	procs := GetGeminiAppPIDs()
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

func helperMatchesHostArch(binPath string) bool {
	lipo, err := exec.LookPath("lipo")
	if err != nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, lipo, "-archs", binPath).Output()
	if err != nil {
		return false
	}
	want := runtime.GOARCH
	if want == "amd64" {
		want = "x86_64"
	}
	for _, arch := range strings.Fields(string(out)) {
		if arch == want {
			return true
		}
	}
	return false
}

func helperIsQuarantined(binPath string) bool {
	xattr, err := exec.LookPath("xattr")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = exec.CommandContext(ctx, xattr, "-p", "com.apple.quarantine", binPath).Run()
	return err == nil
}

// EnsureHelperBinary guarantees a fresh, architecture-matched, non-quarantined native Swift
// accessibility helper compiled directly from the embedded axhelper/*.swift sources.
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

	helperPath := DefaultHelperCachePath()
	shaPath := helperPath + ".sha256"

	helperBuildMu.Lock()
	defer helperBuildMu.Unlock()

	needBuild := false
	st, serr := os.Stat(helperPath)
	if serr != nil || st.IsDir() {
		needBuild = true
	} else if helperCache.path == helperPath &&
		helperCache.sum == embeddedHelperSum &&
		helperCache.modTime.Equal(st.ModTime()) &&
		helperCache.size == st.Size() {
		return helperPath, nil
	} else {
		curSum, rerr := os.ReadFile(shaPath)
		if rerr != nil || strings.TrimSpace(string(curSum)) != embeddedHelperSum {
			needBuild = true
		} else if !helperMatchesHostArch(helperPath) {
			needBuild = true
		} else if helperIsQuarantined(helperPath) {
			needBuild = true
		} else {
			helperCache = verifiedHelperCache{
				path:    helperPath,
				sum:     embeddedHelperSum,
				modTime: st.ModTime(),
				size:    st.Size(),
			}
		}
	}
	if !needBuild {
		return helperPath, nil
	}

	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		return "", errors.New("未检测到 swiftc，无法编译内置 macOS 辅助功能助手 gemini-ax-helper。请先安装 Xcode Command Line Tools：xcode-select --install")
	}

	dir := filepath.Dir(helperPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("创建辅助程序缓存目录失败：%w", err)
	}
	cleanupStaleHelperTempFiles(dir)

	e.logf("正在为 %s 编译内置 macOS 辅助功能助手 gemini-ax-helper ...", runtime.GOARCH)
	sources, err := readEmbeddedAXHelperSources()
	if err != nil {
		return "", err
	}
	tmpSrcDir, err := os.MkdirTemp(dir, ".ax_helper_src.*")
	if err != nil {
		return "", fmt.Errorf("创建临时 Swift 源码目录失败：%w", err)
	}
	defer os.RemoveAll(tmpSrcDir)

	srcPaths := make([]string, 0, len(sources))
	for _, src := range sources {
		dstPath := filepath.Join(tmpSrcDir, src.name)
		if err := os.WriteFile(dstPath, src.data, 0o600); err != nil {
			return "", fmt.Errorf("写入临时 Swift 源码 %s 失败：%w", src.name, err)
		}
		srcPaths = append(srcPaths, dstPath)
	}

	tmpBinPath := filepath.Join(dir, fmt.Sprintf(".gemini-ax-helper.tmp.%d.%d", os.Getpid(), time.Now().UnixNano()))
	defer os.Remove(tmpBinPath)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	swiftcArgs := make([]string, 0, 7+len(srcPaths))
	swiftcArgs = append(swiftcArgs, "-O", "-framework", "Cocoa", "-framework", "ApplicationServices")
	swiftcArgs = append(swiftcArgs, srcPaths...)
	swiftcArgs = append(swiftcArgs, "-o", tmpBinPath)
	cmd := exec.CommandContext(ctx, swiftc, swiftcArgs...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("编译内置 gemini-ax-helper 失败：%v (%s)", err, strings.TrimSpace(stderr.String()))
	}
	if err := os.Chmod(tmpBinPath, 0o755); err != nil {
		return "", err
	}
	// Best-effort clear quarantine & ad-hoc sign for smooth TCC authorization.
	if xattr, err := exec.LookPath("xattr"); err == nil && helperIsQuarantined(tmpBinPath) {
		xctx, xcancel := context.WithTimeout(context.Background(), 5*time.Second)
		if out, xerr := exec.CommandContext(xctx, xattr, "-d", "com.apple.quarantine", tmpBinPath).CombinedOutput(); xerr != nil {
			e.logf("警告：清除 gemini-ax-helper quarantine 失败：%v (%s)", xerr, strings.TrimSpace(string(out)))
		}
		xcancel()
	}
	if codesign, err := exec.LookPath("codesign"); err == nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		signID := strings.TrimSpace(os.Getenv("AGYMATE_CODESIGN_IDENTITY"))
		signArgs := []string{"--force", "--identifier", "io.agymate.dock.ax-helper"}
		if signID == "" || signID == "-" {
			signArgs = append(signArgs, "--sign", "-", tmpBinPath)
		} else {
			signArgs = append(signArgs, "--options", "runtime", "--timestamp", "--sign", signID, tmpBinPath)
		}
		if out, cerr := exec.CommandContext(cctx, codesign, signArgs...).CombinedOutput(); cerr != nil {
			e.logf("警告：对 gemini-ax-helper 执行签名失败：%v (%s)", cerr, strings.TrimSpace(string(out)))
		}
		ccancel()
	}
	if err := os.Rename(tmpBinPath, helperPath); err != nil {
		return "", fmt.Errorf("原子替换 gemini-ax-helper 失败：%w", err)
	}
	if err := AtomicWriteFile(shaPath, []byte(embeddedHelperSum+"\n"), 0o600); err != nil {
		e.logf("警告：写入 gemini-ax-helper 校验文件失败：%v", err)
	}
	if st, serr := os.Stat(helperPath); serr == nil {
		helperCache = verifiedHelperCache{
			path:    helperPath,
			sum:     embeddedHelperSum,
			modTime: st.ModTime(),
			size:    st.Size(),
		}
	}
	return helperPath, nil
}

func cleanupStaleHelperTempFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-5 * time.Minute)
	for _, entry := range entries {
		name := entry.Name()
		isSrcDir := strings.HasPrefix(name, ".ax_helper_src.")
		isTmpFile := strings.HasPrefix(name, ".ax_helper.") || strings.HasPrefix(name, ".gemini-ax-helper.tmp.")
		if !isSrcDir && !isTmpFile {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if isSrcDir && info.IsDir() {
			_ = os.RemoveAll(filepath.Join(dir, name))
		} else if isTmpFile && !info.IsDir() {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// QuitGeminiApp gracefully asks macOS Gemini.app to quit via AppleScript without launching it if already closed.
func QuitGeminiApp(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	invalidateGeminiPIDCache()
	defer invalidateGeminiPIDCache()
	if len(getGeminiAppPIDsFresh()) == 0 {
		return nil
	}
	qctx, qcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	defer qcancel()
	if err := exec.CommandContext(qctx, "osascript", "-e", `tell application id "com.google.GeminiMacOS" to quit`).Run(); err == nil {
		return nil
	}
	fctx, fcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	defer fcancel()
	return exec.CommandContext(fctx, "osascript", "-e", `tell application "Gemini" to quit`).Run()
}

// RestartGeminiAppProcess gracefully quits Gemini.app, waits for exit (SIGKILL fallback),
// relaunches it strictly in the background via `open -g -j`, and waits until its main window responds.
func (e *Engine) RestartGeminiAppProcess(ctx context.Context, probeConvID string) (bool, string, float64) {
	t0 := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	invalidateGeminiPIDCache()
	defer invalidateGeminiPIDCache()

	qctx, qcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	_ = exec.CommandContext(qctx, "osascript", "-e", `tell application "Gemini" to quit`).Run()
	qcancel()

	quitDeadline := time.Now().Add(time.Duration(AppQuitWaitSec * float64(time.Second)))
	pollDur := time.Duration(AppRestartPollSec * float64(time.Second))
	for time.Now().Before(quitDeadline) {
		if len(getGeminiAppPIDsFresh()) == 0 {
			break
		}
		if !sleepCtx(ctx, pollDur) {
			return false, "已取消", time.Since(t0).Seconds()
		}
	}

	if remaining := getGeminiAppPIDsFresh(); len(remaining) > 0 {
		for _, p := range remaining {
			_ = syscall.Kill(p.PID, syscall.SIGKILL)
		}
		killDeadline := time.Now().Add(time.Duration(AppKillWaitSec * float64(time.Second)))
		for time.Now().Before(killDeadline) {
			if len(getGeminiAppPIDsFresh()) == 0 {
				break
			}
			if !sleepCtx(ctx, pollDur) {
				return false, "已取消", time.Since(t0).Seconds()
			}
		}
	}

	lctx, lcancel := context.WithTimeout(ctx, time.Duration(AppQuitCmdTimeoutSec*float64(time.Second)))
	openErr := exec.CommandContext(lctx, "open", "-g", "-j", "-a", defaultGeminiAppPath).Run()
	lcancel()
	if openErr != nil {
		return false, fmt.Sprintf("启动失败(%v)", openErr), time.Since(t0).Seconds()
	}

	launchDeadline := time.Now().Add(time.Duration(AppLaunchWaitSec * float64(time.Second)))
	windowReady := false
	probeSec := 0.0
	probeName := "dump"
	probeTimeout := time.Duration(AppPostRestartProbeTimeoutSec * float64(time.Second))

	for time.Now().Before(launchDeadline) {
		if len(getGeminiAppPIDsFresh()) > 0 {
			p0 := time.Now()
			code, resp := e.RunHelperJSON(ctx, []string{"dump"}, probeTimeout)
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
		code, resp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", probeConvID}, probeTimeout)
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
