//go:build !darwin

package dock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// ProbePlatform reports that native Gemini.app automation requires macOS 15+ Apple Silicon.
func ProbePlatform(helperBinOverride string) PlatformInfo {
	hp := strings.TrimSpace(helperBinOverride)
	if hp == "" {
		hp = DefaultHelperCachePath()
	}
	return PlatformInfo{
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		Supported:      false,
		UnsupportedMsg: fmt.Sprintf("Gemini.app 原生任务模式仅支持 Apple Silicon macOS 15+（当前平台：%s/%s）", runtime.GOOS, runtime.GOARCH),
		AppPath:        defaultGeminiAppPath,
		HelperPath:     hp,
	}
}

// GetGeminiAppUptimeSec always reports false on non-macOS platforms.
func GetGeminiAppUptimeSec() (float64, bool) {
	return 0, false
}

// EnsureHelperBinary returns an explicit override (for tests) or an unsupported error on non-macOS.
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
	return "", errors.New("内置 macOS 辅助功能助手 gemini-ax-helper 仅支持 Apple Silicon macOS 15+")
}

// RestartGeminiAppProcess is unsupported on non-macOS hosts.
func (e *Engine) RestartGeminiAppProcess(_ context.Context, _ string) (bool, string, float64) {
	return false, "当前平台不支持重启 macOS Gemini.app", 0
}
