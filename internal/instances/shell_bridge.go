package instances

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	shellBridgeMarker  = "# agymate-managed-shell-bridge"
	shellBridgeVersion = "v1"
)

var allShellBridgeCandidates = []string{
	".zshenv",
	".bashrc",
	".bash_profile",
	".profile",
}

func isShellBridgeCandidate(name string) bool {
	for _, cand := range allShellBridgeCandidates {
		if name == cand {
			return true
		}
	}
	return false
}

// shellBridgeItemsForHost returns the shell startup rc files inside an isolated
// profile home that AgyMate manages as HOME-restoring bridge shims on Unix.
//
// Antigravity Electron + language_server MUST keep HOME=<profile>/home so
// .gemini and macOS Keychain probes stay strictly isolated from the main account.
// However, agent run_command shells (zsh -c) and integrated terminals inherit that
// sandbox HOME, breaking macOS Keychain consumers (colab, gh, git, security,
// keyring), ~/Library/Application Support/*, and any unlinked dotfiles.
//
// Antigravity/VS Code startup shell probes always set
// ANTIGRAVITY_RESOLVING_ENVIRONMENT=1 or VSCODE_RESOLVING_ENVIRONMENT=1, whereas
// real agent commands and user terminals never do. The bridge preserves sandbox
// HOME during startup probes and restores real host HOME everywhere else.
func shellBridgeItemsForHost(realHome, goos string) []string {
	if goos == "windows" {
		return nil
	}
	items := []string{".zshenv", ".bashrc"}
	hasBashProfile := realHome != "" && pathExistsOrSymlink(filepath.Join(realHome, ".bash_profile"))
	hasProfile := realHome != "" && pathExistsOrSymlink(filepath.Join(realHome, ".profile"))
	if hasBashProfile {
		items = append(items, ".bash_profile")
	}
	if hasProfile || !hasBashProfile {
		items = append(items, ".profile")
	}
	return items
}

func sandboxHomeMatchPatterns(profileHome string) string {
	cleanProf := filepath.Clean(strings.TrimSpace(profileHome))
	if cleanProf == "" || cleanProf == "." {
		return ""
	}
	cleanProf = strings.TrimRight(cleanProf, string(filepath.Separator))
	if cleanProf == "" {
		cleanProf = string(filepath.Separator)
	}
	patterns := []string{shellSingleQuote(cleanProf)}
	if resolved, err := filepath.EvalSymlinks(cleanProf); err == nil {
		cleanResolved := strings.TrimRight(filepath.Clean(resolved), string(filepath.Separator))
		if cleanResolved != "" && cleanResolved != cleanProf {
			patterns = append(patterns, shellSingleQuote(cleanResolved))
		}
	}
	return strings.Join(patterns, "|")
}

func renderShellBridgeScript(realHome, profileHome, rcName string) string {
	cleanReal := filepath.Clean(strings.TrimSpace(realHome))
	patterns := sandboxHomeMatchPatterns(profileHome)
	if cleanReal == "" || patterns == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s %s\n", shellBridgeMarker, shellBridgeVersion))
	b.WriteString("# Keeps sandbox HOME for Antigravity/VS Code startup env probes so isolated\n")
	b.WriteString("# profiles remain account-isolated, while restoring host HOME for agent commands\n")
	b.WriteString("# and interactive terminals (macOS Keychain, ~/Library/*, host dotfiles).\n")
	b.WriteString("_agymate_src_home=\"${AGYMATE_HOST_HOME:-${REAL_HOME:-}}\"\n")
	b.WriteString(fmt.Sprintf("[ -n \"$_agymate_src_home\" ] || _agymate_src_home=%s\n", shellSingleQuote(cleanReal)))
	b.WriteString("if [ \"$_agymate_src_home\" != \"/\" ]; then\n")
	b.WriteString("  _agymate_src_home=\"${_agymate_src_home%/}\"\n")
	b.WriteString("fi\n")
	b.WriteString("if [ -z \"${ANTIGRAVITY_RESOLVING_ENVIRONMENT:-}\" ] \\\n")
	b.WriteString("  && [ -z \"${VSCODE_RESOLVING_ENVIRONMENT:-}\" ] \\\n")
	b.WriteString("  && [ -z \"${AGYMATE_KEEP_SANDBOX_HOME:-}\" ]; then\n")
	b.WriteString("  _agymate_cur_home=\"${HOME:-}\"\n")
	b.WriteString("  if [ \"$_agymate_cur_home\" != \"/\" ]; then\n")
	b.WriteString("    _agymate_cur_home=\"${_agymate_cur_home%/}\"\n")
	b.WriteString("  fi\n")
	b.WriteString("  case \"$_agymate_cur_home\" in\n")
	b.WriteString(fmt.Sprintf("    %s)\n", patterns))
	b.WriteString("      if [ -n \"$_agymate_src_home\" ] && [ -d \"$_agymate_src_home\" ] && [ \"$_agymate_cur_home\" != \"$_agymate_src_home\" ]; then\n")
	b.WriteString("        export AGYMATE_SANDBOX_HOME=\"$_agymate_cur_home\"\n")
	b.WriteString("        export HOME=\"$_agymate_src_home\"\n")
	b.WriteString("      fi\n")
	b.WriteString("      ;;\n")
	b.WriteString("  esac\n")
	b.WriteString("  unset _agymate_cur_home\n")
	b.WriteString("fi\n")
	b.WriteString(fmt.Sprintf("if [ -n \"$_agymate_src_home\" ] && [ -r \"$_agymate_src_home/%s\" ]; then\n", rcName))
	b.WriteString(fmt.Sprintf("  . \"$_agymate_src_home/%s\"\n", rcName))
	b.WriteString("fi\n")
	b.WriteString("unset _agymate_src_home\n")
	return b.String()
}

func isManagedShellBridgeFile(path string) ([]byte, bool) {
	linfo, err := os.Lstat(path)
	if err != nil || linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return raw, bytes.Contains(raw, []byte(shellBridgeMarker))
}

func writeFileAtomicNoFollow(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".agymate-bridge-*.tmp")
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

// syncShellHomeBridge installs or updates AgyMate-managed shell rc bridge shims
// inside profileHome so agent/terminal shells automatically restore host HOME while
// keeping Antigravity/VS Code startup probes isolated on sandbox HOME.
//
// It writes atomically via temp file + rename and never follows symlinks, so host
// dotfiles are never modified. When policy is "none", any previously managed bridge
// files are removed without touching user-authored files.
func syncShellHomeBridge(realHome, profileHome, policy, goos string, migrateShadowed bool, backup *backupSession) (updated []string, migrated []string) {
	if goos == "windows" || strings.TrimSpace(realHome) == "" || !dirExists(profileHome) {
		return nil, nil
	}
	if filepath.Clean(realHome) == filepath.Clean(profileHome) {
		return nil, nil
	}

	if policy == SymlinkPolicyNone {
		for _, rcName := range allShellBridgeCandidates {
			dst := filepath.Join(profileHome, rcName)
			if _, managed := isManagedShellBridgeFile(dst); managed {
				if os.Remove(dst) == nil {
					updated = append(updated, rcName)
				}
			}
		}
		return updated, nil
	}

	desired := shellBridgeItemsForHost(realHome, goos)
	desiredSet := make(map[string]bool, len(desired))
	for _, rcName := range desired {
		desiredSet[rcName] = true
		want := renderShellBridgeScript(realHome, profileHome, rcName)
		if want == "" {
			continue
		}
		dst := filepath.Join(profileHome, rcName)
		linfo, lerr := os.Lstat(dst)
		if os.IsNotExist(lerr) {
			if writeFileAtomicNoFollow(dst, []byte(want), 0o600) == nil {
				updated = append(updated, rcName)
			}
			continue
		}
		if lerr != nil {
			continue
		}
		// Replace legacy host symlink atomically without writing through the link.
		if linfo.Mode()&os.ModeSymlink != 0 {
			if writeFileAtomicNoFollow(dst, []byte(want), 0o600) == nil {
				updated = append(updated, rcName)
			}
			continue
		}
		// Existing AgyMate-managed bridge: update only if content changed.
		if raw, managed := isManagedShellBridgeFile(dst); managed {
			if string(raw) != want {
				if writeFileAtomicNoFollow(dst, []byte(want), 0o600) == nil {
					updated = append(updated, rcName)
				}
			}
			continue
		}
		// Existing user-authored real file or dir: preserve unless MigrateShadowed is requested.
		if !migrateShadowed || backup == nil {
			continue
		}
		backupDst, berr := moveToBackup(dst, rcName, backup)
		if berr != nil {
			continue
		}
		if writeFileAtomicNoFollow(dst, []byte(want), 0o600) == nil {
			updated = append(updated, rcName)
			migrated = append(migrated, rcName)
		} else {
			_ = os.Rename(backupDst, dst)
		}
	}

	// Clean up stale AgyMate-managed bridge files that are no longer desired
	// (e.g., managed .profile when host later added .bash_profile only).
	for _, rcName := range allShellBridgeCandidates {
		if desiredSet[rcName] {
			continue
		}
		dst := filepath.Join(profileHome, rcName)
		if _, managed := isManagedShellBridgeFile(dst); managed {
			_ = os.Remove(dst)
		}
	}

	return updated, migrated
}

// isShellBridgeMissing reports whether an isolated profile on Unix is missing
// an up-to-date AgyMate shell HOME bridge (e.g., legacy profiles still symlinking .zshenv).
func isShellBridgeMissing(realHome, profileHome, policy, goos string) bool {
	if goos == "windows" || policy == SymlinkPolicyNone || strings.TrimSpace(realHome) == "" || !dirExists(profileHome) {
		return false
	}
	if filepath.Clean(realHome) == filepath.Clean(profileHome) {
		return false
	}
	for _, rcName := range shellBridgeItemsForHost(realHome, goos) {
		want := renderShellBridgeScript(realHome, profileHome, rcName)
		if want == "" {
			continue
		}
		dst := filepath.Join(profileHome, rcName)
		raw, managed := isManagedShellBridgeFile(dst)
		if !managed || string(raw) != want {
			return true
		}
	}
	return false
}
