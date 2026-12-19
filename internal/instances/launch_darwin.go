//go:build darwin

package instances

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	darwinOpenBin     = "/usr/bin/open"
	darwinOpenTimeout = 15 * time.Second
	darwinPIDWait     = 10 * time.Second
)

// appBundleFromBinary extracts the enclosing .app bundle path from a macOS
// bundle executable path (e.g. /Applications/Antigravity.app/Contents/MacOS/Antigravity
// -> /Applications/Antigravity.app). Returns "" if appBin is not inside an existing .app bundle.
func appBundleFromBinary(appBin string) string {
	clean := filepath.Clean(appBin)
	if clean == "" || clean == "." {
		return ""
	}
	dir := filepath.Dir(clean)
	for dir != "/" && dir != "." {
		parent := filepath.Dir(dir)
		if filepath.Base(dir) == "MacOS" && filepath.Base(parent) == "Contents" {
			bundle := filepath.Dir(parent)
			if strings.HasSuffix(bundle, ".app") && dirExists(bundle) {
				return bundle
			}
			return ""
		}
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func stderrLogPathFor(logPath string) string {
	if strings.TrimSpace(logPath) == "" {
		return ""
	}
	if strings.HasSuffix(logPath, ".log") {
		return strings.TrimSuffix(logPath, ".log") + ".err.log"
	}
	return logPath + ".err.log"
}

// buildDarwinOpenArgs builds arguments for /usr/bin/open so macOS LaunchServices
// launches the target .app as its own TCC responsible process rather than inheriting
// agymate as the responsible process for the entire child tree.
//
// When newInstance is false, non-flag path arguments (workspaces) are passed as
// positional arguments after `-a <bundle>` because macOS open(1) ignores `--args`
// for already-running applications.
func buildDarwinOpenArgs(bundlePath string, newInstance bool, args []string, envOverrides []string, logPath string) []string {
	out := make([]string, 0, len(args)+len(envOverrides)*2+10)
	if newInstance {
		out = append(out, "-n")
	}
	out = append(out, "-a", bundlePath)
	if strings.TrimSpace(logPath) != "" {
		out = append(out, "--stdout", logPath, "--stderr", stderrLogPathFor(logPath))
	}
	for _, kv := range envOverrides {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.TrimSpace(k) != "" {
			out = append(out, "--env", kv)
		}
	}
	if !newInstance {
		var flagArgs []string
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				flagArgs = append(flagArgs, a)
			} else if strings.TrimSpace(a) != "" {
				out = append(out, a)
			}
		}
		if len(flagArgs) > 0 {
			out = append(out, "--args")
			out = append(out, flagArgs...)
		}
		return out
	}
	if len(args) > 0 {
		out = append(out, "--args")
		out = append(out, args...)
	}
	return out
}

func collectProfileEnvOverrides(fullEnv []string) []string {
	want := map[string]bool{
		"HOME":                true,
		"AGYMATE_HOST_HOME":   true,
		"REAL_HOME":           true,
		"SSH_CONNECTION":      true,
		"SSH_CLIENT":          true,
		"XDG_CONFIG_HOME":     true,
		"XDG_DATA_HOME":       true,
		"XDG_CACHE_HOME":      true,
		"GOPATH":              true,
		"CARGO_HOME":          true,
		"RUSTUP_HOME":         true,
		"BUN_INSTALL":         true,
		"ANDROID_HOME":        true,
		"ANDROID_SDK_ROOT":    true,
		"HTTP_PROXY":          true,
		"HTTPS_PROXY":         true,
		"ALL_PROXY":           true,
		"NO_PROXY":            true,
		"http_proxy":          true,
		"https_proxy":         true,
		"all_proxy":           true,
		"no_proxy":            true,
		"TMPDIR":              true,
		"LANG":                true,
		"LC_ALL":              true,
		"LC_CTYPE":            true,
		"SSL_CERT_FILE":       true,
		"SSL_CERT_DIR":        true,
		"NODE_EXTRA_CA_CERTS": true,
		"PATH":                true,
	}
	// Keep the last value for each matching key so overrides win cleanly.
	idxByKey := make(map[string]int, len(want))
	out := make([]string, 0, len(want))
	for _, kv := range fullEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || !want[k] {
			continue
		}
		if prevIdx, exists := idxByKey[k]; exists {
			out[prevIdx] = kv
			continue
		}
		idxByKey[k] = len(out)
		out = append(out, kv)
	}
	return out
}

func createPrivateLogFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func removeIfEmpty(path string) {
	if path == "" {
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() == 0 {
		_ = os.Remove(path)
	}
}

func launchAppPlatform(appBin string, newInstance bool, args []string, env []string, envOverrides []string, logPath string, waitForPID func() int) (int, error) {
	if bundlePath := appBundleFromBinary(appBin); bundlePath != "" && fileExists(darwinOpenBin) {
		errLogPath := stderrLogPathFor(logPath)
		if logPath != "" {
			if err := createPrivateLogFile(logPath); err != nil {
				return 0, err
			}
			if err := createPrivateLogFile(errLogPath); err != nil {
				removeIfEmpty(logPath)
				return 0, err
			}
		}
		openArgs := buildDarwinOpenArgs(bundlePath, newInstance, args, envOverrides, logPath)
		ctx, cancel := context.WithTimeout(context.Background(), darwinOpenTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, darwinOpenBin, openArgs...)
		if env != nil {
			cmd.Env = env
		} else {
			cmd.Env = stripInheritedLauncherEnv(os.Environ())
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			removeIfEmpty(logPath)
			removeIfEmpty(errLogPath)
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return 0, fmt.Errorf("通过 LaunchServices 启动 %s 失败: %w (%s)", bundlePath, err, msg)
			}
			return 0, fmt.Errorf("通过 LaunchServices 启动 %s 失败: %w", bundlePath, err)
		}
		if waitForPID != nil {
			deadline := time.Now().Add(darwinPIDWait)
			sleepDur := 100 * time.Millisecond
			for time.Now().Before(deadline) {
				if pid := waitForPID(); pid > 0 {
					return pid, nil
				}
				rem := time.Until(deadline)
				if rem <= 0 {
					break
				}
				if sleepDur > rem {
					sleepDur = rem
				}
				time.Sleep(sleepDur)
				if sleepDur < 500*time.Millisecond {
					sleepDur += 100 * time.Millisecond
				}
			}
		}
		return 0, nil
	}

	// Fallback for non-.app binaries (e.g. unit test stubs or standalone binaries).
	pid, err := launchDetachedExec(appBin, args, env, logPath)
	if err != nil {
		return 0, err
	}
	if waitForPID != nil {
		if found := waitForPID(); found > 0 {
			return found, nil
		}
	}
	return pid, nil
}
