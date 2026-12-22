package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

var (
	embeddedPluginMu sync.RWMutex
	embeddedPluginFS fs.FS
)

// SetEmbeddedPluginFS registers the binary's embedded Antigravity plugin tree so
// doctor checks and FixSafe can auto-install or repair missing plugins without
// importing internal/setup.
func SetEmbeddedPluginFS(fsys fs.FS) {
	embeddedPluginMu.Lock()
	embeddedPluginFS = fsys
	embeddedPluginMu.Unlock()
}

func getEmbeddedPluginFS() fs.FS {
	embeddedPluginMu.RLock()
	fsys := embeddedPluginFS
	embeddedPluginMu.RUnlock()
	return fsys
}

func hasEmbeddedPluginFS() bool {
	return getEmbeddedPluginFS() != nil
}

// EnsurePluginForProfiles installs or repairs the embedded Antigravity plugin inside
// the host home and every isolated profile home when an embedded plugin FS is registered.
// It returns installed/repaired destination directories.
func EnsurePluginForProfiles(cfg config.Config, cliBin string) ([]string, error) {
	srcFS := getEmbeddedPluginFS()
	if srcFS == nil {
		return nil, nil
	}

	var homes []string
	seen := make(map[string]bool)
	addHome := func(h string) {
		h = strings.TrimSpace(h)
		if h == "" {
			return
		}
		clean := filepath.Clean(h)
		if seen[clean] {
			return
		}
		seen[clean] = true
		homes = append(homes, clean)
	}
	if hostHome := config.HostHomeDir(); hostHome != "" {
		addHome(hostHome)
	}
	for _, inst := range instances.DiscoverAll(cfg) {
		if inst.Kind != instances.KindProfile || strings.TrimSpace(inst.ProfileDir) == "" {
			continue
		}
		profHome := filepath.Join(inst.ProfileDir, "home")
		if st, err := os.Stat(profHome); err == nil && st.IsDir() {
			addHome(profHome)
		}
	}

	var installed []string
	var errs []error
	for _, homeDir := range homes {
		dst := PluginPathIn(homeDir)
		bin := config.ResolveCLIBinary(homeDir, cliBin)
		if err := extractEmbeddedPluginTree(srcFS, dst, bin); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dst, err))
			continue
		}
		installed = append(installed, dst)
	}
	return installed, errors.Join(errs...)
}

func extractEmbeddedPluginTree(srcFS fs.FS, dst, binPath string) error {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".agymate-plugin-*.tmp")
	if err != nil {
		return err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }

	walkErr := fs.WalkDir(srcFS, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(tmp, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, rerr := fs.ReadFile(srcFS, rel)
		if rerr != nil {
			return rerr
		}
		if runtime.GOOS == "windows" && rel == "mcp_config.json" && strings.TrimSpace(binPath) != "" {
			cfgDoc := map[string]any{
				"mcpServers": map[string]any{
					"hub": map[string]any{
						"command": binPath,
						"args":    []string{"mcp"},
					},
				},
			}
			if b, merr := json.MarshalIndent(cfgDoc, "", "  "); merr == nil {
				data = append(b, '\n')
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o755
		}
		return os.WriteFile(target, data, mode)
	})
	if walkErr != nil {
		cleanup()
		return walkErr
	}

	var backup string
	if _, statErr := os.Stat(dst); statErr == nil {
		backup = fmt.Sprintf("%s.bak-%d", dst, time.Now().UnixNano())
		if err := os.Rename(dst, backup); err != nil {
			cleanup()
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dst)
		}
		cleanup()
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}
