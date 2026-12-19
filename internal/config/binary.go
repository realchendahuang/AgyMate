package config

import (
	"os"
	"os/exec"
	stdpath "path"
	"path/filepath"
	"runtime"
	"strings"
)

// IsDesktopAppExecutable reports whether path points to the macOS GUI .app bundle
// executable (e.g. /Applications/AgyMate.app/Contents/MacOS/AgyMate) or the
// agymate-desktop GUI binary, which must never be registered for CLI hooks,
// Sidecar proxies, or background services.
func IsDesktopAppExecutable(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	normalized := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(p), "\\", "/"))
	if strings.Contains(normalized, ".app/contents/macos/") {
		return true
	}
	base := stdpath.Base(normalized)
	return base == "agymate-desktop" || base == "agymate-desktop.exe"
}

// IsCLIBinaryPath reports whether path is an agymate CLI executable rather than
// the desktop GUI companion binary.
func IsCLIBinaryPath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" || IsDesktopAppExecutable(p) {
		return false
	}
	normalized := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(p), "\\", "/"))
	base := stdpath.Base(normalized)
	return base == "agymate" || base == "agymate.exe"
}

// ResolveCLIBinary determines the canonical path of the agymate CLI binary to
// register in hooks, Sidecar manifests, and background services. It always
// rejects desktop GUI executables (such as AgyMate.app/Contents/MacOS/AgyMate).
func ResolveCLIBinary(homeDir, explicit string) string {
	return resolveCLIBinaryWith(homeDir, explicit, os.Executable, exec.LookPath)
}

func resolveCLIBinaryWith(
	homeDir, explicit string,
	currentExe func() (string, error),
	lookPath func(string) (string, error),
) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		expanded := ExpandPath(trimmed)
		if !IsDesktopAppExecutable(expanded) {
			if realPath, err := filepath.EvalSymlinks(expanded); err == nil {
				if !IsDesktopAppExecutable(realPath) {
					return realPath
				}
			} else {
				return expanded
			}
		}
	}
	if currentExe != nil {
		if exe, err := currentExe(); err == nil && IsCLIBinaryPath(exe) {
			if realPath, rerr := filepath.EvalSymlinks(exe); rerr == nil {
				if IsCLIBinaryPath(realPath) {
					return realPath
				}
			} else {
				return exe
			}
		}
	}
	if lookPath != nil {
		if found, err := lookPath("agymate"); err == nil && strings.TrimSpace(found) != "" {
			if !IsDesktopAppExecutable(found) {
				if realPath, rerr := filepath.EvalSymlinks(found); rerr == nil {
					if !IsDesktopAppExecutable(realPath) {
						return realPath
					}
				} else {
					return found
				}
			}
		}
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = HostHomeDir()
		if homeDir == "" {
			homeDir, _ = os.UserHomeDir()
		}
	}
	name := "agymate"
	if runtime.GOOS == "windows" {
		name = "agymate.exe"
	}
	return filepath.Join(homeDir, ".local", "bin", name)
}
