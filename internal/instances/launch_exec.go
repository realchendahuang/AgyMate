package instances

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func stripInheritedLauncherEnv(baseEnv []string) []string {
	out := make([]string, 0, len(baseEnv))
	for _, kv := range baseEnv {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "ELECTRON_RUN_AS_NODE", "SSH_CONNECTION", "SSH_CLIENT":
			continue
		default:
			out = append(out, kv)
		}
	}
	return out
}

func launchDetachedExec(appBin string, args []string, env []string, logPath string) (int, error) {
	var logFile *os.File
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		logFile = f
	}
	cmd := exec.Command(appBin, args...)
	if env != nil {
		cmd.Env = env
	} else {
		cmd.Env = stripInheritedLauncherEnv(os.Environ())
	}
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		if logPath != "" {
			_ = logFile.Close()
			if fi, serr := os.Stat(logPath); serr == nil && fi.Size() == 0 {
				_ = os.Remove(logPath)
			}
		}
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

func writeFileAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(dst)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		cleanup()
		return err
	}
	return nil
}

// stripJSONC removes // line comments, /* */ block comments, and trailing commas
// outside JSON string literals so VS Code JSONC settings.json files parse cleanly.
func stripJSONC(src []byte) []byte {
	n := len(src)
	out := make([]byte, 0, n)
	inStr := false
	escaped := false
	for i := 0; i < n; i++ {
		c := src[i]
		if inStr {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < n {
			if src[i+1] == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				if i < n {
					out = append(out, '\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < n {
					i++
				}
				continue
			}
		}
		out = append(out, c)
	}
	// Strip trailing commas immediately preceding '}' or ']' outside string literals.
	cleaned := make([]byte, 0, len(out))
	inStr = false
	escaped = false
	for i := 0; i < len(out); i++ {
		c := out[i]
		if inStr {
			cleaned = append(cleaned, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			cleaned = append(cleaned, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\r' || out[j] == '\n') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		cleaned = append(cleaned, c)
	}
	return bytes.TrimSpace(cleaned)
}
