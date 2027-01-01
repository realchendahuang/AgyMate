//go:build !darwin && !windows

package dock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// ProbePlatform reports that native Gemini desktop automation requires macOS 15+ (Apple Silicon) or Windows 10/11.
func ProbePlatform(helperBinOverride string) PlatformInfo {
	hp := strings.TrimSpace(helperBinOverride)
	if hp == "" {
		hp = DefaultHelperCachePath()
	}
	return PlatformInfo{
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		Supported:      false,
		UnsupportedMsg: fmt.Sprintf("原生 Gemini 桌面 App 任务模式仅支持 Apple Silicon macOS 15+ 与 Windows 10/11（当前平台：%s/%s）；Linux 及无头环境请使用 --backend gemini-cli|claude|codex|api 无头后端", runtime.GOOS, runtime.GOARCH),
		AppPath:        defaultGeminiAppPath,
		HelperPath:     hp,
	}
}

// GetGeminiAppUptimeSec always reports false on unsupported platforms.
func GetGeminiAppUptimeSec() (float64, bool) {
	return 0, false
}

// EnsureHelperBinary returns an explicit override (for tests) or an unsupported error on Linux/other platforms.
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
	return "", errors.New("当前平台不支持原生桌面辅助功能助手；Linux 及无头环境请使用 --backend gemini-cli|claude|codex|api 无头后端")
}

// QuitGeminiApp is a safe no-op on Linux/other hosts where native Gemini desktop App is unavailable.
func QuitGeminiApp(_ context.Context) error {
	return nil
}

// RestartGeminiAppProcess is unsupported on Linux/other hosts.
func (e *Engine) RestartGeminiAppProcess(_ context.Context, _ string) (bool, string, float64) {
	return false, "当前平台不支持重启原生 Gemini 桌面 App（Linux 请使用 --backend gemini-cli|claude|codex|api 无头后端）", 0
}
