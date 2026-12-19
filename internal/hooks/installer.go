// Package hooks manages Antigravity lifecycle hooks registration and live session tracking.
package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

// EventPayload matches Antigravity's stdin JSON contract (plus optional instanceId).
type EventPayload struct {
	InstanceID        string   `json:"instanceId,omitempty"`
	ConversationID    string   `json:"conversationId"`
	WorkspacePaths    []string `json:"workspacePaths"`
	TranscriptPath    string   `json:"transcriptPath"`
	ModelName         string   `json:"modelName"`
	LastUserInput     string   `json:"lastUserInput"`
	HookEventName     string   `json:"hookEventName"`
	CWD               string   `json:"cwd"`
	StepIdx           int      `json:"stepIdx,omitempty"`
	Error             string   `json:"error,omitempty"`
	TerminationReason string   `json:"terminationReason,omitempty"`
	FullyIdle         bool     `json:"fullyIdle,omitempty"`
	ToolCall          *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"toolCall,omitempty"`
}

// hookHTTPClient is reused for non-blocking loopback hook ingestion without system proxy interference.
var hookHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
	},
	Timeout: 100 * time.Millisecond,
}

// InstallTargets returns all hooks.json paths (global + each isolated profile).
func InstallTargets(cfg config.Config) []string {
	realHome := strings.TrimSpace(config.HostHomeDir())
	if realHome == "" {
		realHome, _ = os.UserHomeDir()
	}
	seen := make(map[string]struct{})
	var targets []string
	addTarget := func(p string) {
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			return
		}
		seen[clean] = struct{}{}
		targets = append(targets, clean)
	}
	if realHome != "" {
		addTarget(filepath.Join(realHome, ".gemini", "config", "hooks.json"))
	}
	profilesDir := config.ExpandPath(cfg.Paths.ProfilesDir)
	if ents, err := os.ReadDir(profilesDir); err == nil {
		for _, ent := range ents {
			if !ent.IsDir() {
				continue
			}
			pdir := filepath.Join(profilesDir, ent.Name())
			if hasProfileDirLayout(pdir) {
				addTarget(filepath.Join(pdir, "home", ".gemini", "config", "hooks.json"))
			}
		}
	}
	return targets
}

func hasProfileDirLayout(pdir string) bool {
	if st, err := os.Stat(filepath.Join(pdir, "profile.json")); err == nil && !st.IsDir() {
		return true
	}
	for _, sub := range []string{"data", "home"} {
		if st, err := os.Stat(filepath.Join(pdir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func resolveHookCLIBin(cliBin string) string {
	return config.ResolveCLIBinary("", cliBin)
}

// InstallHooks merges the "agymate" hook spec into global and profile hooks.json files
// without disturbing existing third-party keys and without leaving .bak files.
func InstallHooks(cfg config.Config, cliBin string) ([]string, error) {
	cliBin = resolveHookCLIBin(cliBin)
	spec := buildHookSpec(cliBin)
	targets := InstallTargets(cfg)
	var updated []string
	for _, p := range targets {
		if err := mergeHooksFile(p, spec); err != nil {
			return updated, fmt.Errorf("update %s: %w", p, err)
		}
		updated = append(updated, p)
	}
	return updated, nil
}

// UninstallHooks removes only the "agymate" key from global and profile hooks.json files,
// preserving all other user-configured hooks intact.
func UninstallHooks(cfg config.Config) ([]string, error) {
	targets := InstallTargets(cfg)
	var modified []string
	for _, p := range targets {
		raw, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return modified, fmt.Errorf("read %s: %w", p, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return modified, fmt.Errorf("parse %s: %w", p, err)
		}
		if _, exists := doc["agymate"]; !exists {
			continue
		}
		delete(doc, "agymate")
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return modified, err
		}
		out = append(out, '\n')
		if err := writeHooksAtomic(p, out); err != nil {
			return modified, err
		}
		modified = append(modified, p)
	}
	return modified, nil
}

// CheckInstalled reports how many target hooks.json files currently contain "agymate".
func CheckInstalled(cfg config.Config) (installed int, total int, missing []string) {
	targets := InstallTargets(cfg)
	total = len(targets)
	for _, p := range targets {
		raw, err := os.ReadFile(p)
		if err != nil {
			missing = append(missing, p)
			continue
		}
		var doc map[string]any
		if json.Unmarshal(raw, &doc) != nil {
			missing = append(missing, p)
			continue
		}
		if val, ok := doc["agymate"]; ok && !hookSpecUsesDesktopApp(val) {
			installed++
		} else {
			missing = append(missing, p)
		}
	}
	return installed, total, missing
}

func hookSpecUsesDesktopApp(spec any) bool {
	switch v := spec.(type) {
	case string:
		low := strings.ToLower(filepath.ToSlash(v))
		return strings.Contains(low, ".app/contents/macos/") ||
			strings.Contains(low, "agymate-desktop")
	case []any:
		for _, item := range v {
			if hookSpecUsesDesktopApp(item) {
				return true
			}
		}
	case map[string]any:
		for _, item := range v {
			if hookSpecUsesDesktopApp(item) {
				return true
			}
		}
	}
	return false
}

func buildHookSpec(cliBin string) map[string]any {
	cmdFor := func(ev string) string {
		return fmt.Sprintf("%s hook --event %s", shellQuote(cliBin), ev)
	}
	// Do NOT register PreToolUse so permission dialogs are never touched.
	return map[string]any{
		"SessionStart": []any{
			map[string]any{"type": "command", "command": cmdFor("SessionStart"), "timeout": 5},
		},
		"PreInvocation": []any{
			map[string]any{"type": "command", "command": cmdFor("PreInvocation"), "timeout": 5},
		},
		"PostToolUse": []any{
			map[string]any{
				"matcher": "",
				"hooks": []any{
					map[string]any{"type": "command", "command": cmdFor("PostToolUse"), "timeout": 5},
				},
			},
		},
		"Stop": []any{
			map[string]any{"type": "command", "command": cmdFor("Stop"), "timeout": 5},
		},
	}
}

func mergeHooksFile(path string, spec map[string]any) error {
	doc := make(map[string]any)
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read %s: %w", path, err)
		}
	} else if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("invalid existing JSON in %s: %w", path, err)
		}
	}
	doc["agymate"] = spec
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return writeHooksAtomic(path, out)
}

func writeHooksAtomic(path string, data []byte) error {
	return config.WriteBytesAtomic(path, data, 0o600)
}

func shellQuote(s string) string {
	return shellQuoteForGOOS(s, runtime.GOOS)
}

func shellQuoteForGOOS(s, goos string) string {
	if goos == "windows" {
		if s == "" {
			return `""`
		}
		if !strings.ContainsAny(s, " \t\"&|^<>()") {
			return s
		}
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	if !strings.ContainsAny(s, " \t'\"\\$`") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func matchProfileAfterMarker(p, marker string) (string, bool) {
	if marker == "" {
		return "", false
	}
	rest := ""
	switch {
	case strings.HasPrefix(p, marker):
		rest = p[len(marker):]
	case strings.Contains(p, "/"+marker):
		idx := strings.Index(p, "/"+marker)
		rest = p[idx+1+len(marker):]
	default:
		return "", false
	}
	if slash := strings.IndexByte(rest, '/'); slash > 0 {
		return rest[:slash], true
	}
	if rest != "" {
		return rest, true
	}
	return "", false
}

// InferInstanceID determines whether a hook event originated from main, ide, or an isolated profile.
func InferInstanceID(ev EventPayload) string {
	return InferInstanceIDForDir("~/.antigravity-profiles", ev)
}

// InferInstanceIDForDir determines instance ownership using the configured profilesDir.
func InferInstanceIDForDir(profilesDir string, ev EventPayload) string {
	var customMarker string
	if strings.TrimSpace(profilesDir) != "" {
		expanded := filepath.ToSlash(filepath.Clean(config.ExpandPath(profilesDir)))
		if expanded != "" && expanded != "." && expanded != "/" {
			customMarker = strings.TrimRight(expanded, "/") + "/"
		}
	}

	paths := []string{
		ev.TranscriptPath,
		os.Getenv("AGYMATE_SANDBOX_HOME"),
		os.Getenv("ANTIGRAVITY_GEMINI_DIR"),
		os.Getenv("HOME"),
	}
	for _, rawPath := range paths {
		p := filepath.ToSlash(strings.TrimSpace(rawPath))
		if p == "" {
			continue
		}
		if customMarker != "" {
			if id, ok := matchProfileAfterMarker(p, customMarker); ok {
				return id
			}
		}
		if id, ok := matchProfileAfterMarker(p, ".antigravity-profiles/"); ok {
			return id
		}
		if strings.Contains(p, "antigravity-ide/") {
			return "ide"
		}
	}
	return "main"
}

// IngestFromStdin reads stdin JSON, forwards it to the local AgyMate hub with a 100ms timeout,
// and always succeeds non-blockingly (returning `{}`).
func IngestFromStdin(listenAddr, eventOverride string) []byte {
	raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 256*1024))
	var ev EventPayload
	_ = json.Unmarshal(raw, &ev)
	if eventOverride != "" {
		ev.HookEventName = eventOverride
	}
	var cfg config.Config
	var cfgLoaded bool
	loadCfg := func() config.Config {
		if !cfgLoaded {
			cfg, _ = config.Load()
			cfgLoaded = true
		}
		return cfg
	}
	if ev.InstanceID == "" {
		ev.InstanceID = InferInstanceIDForDir(loadCfg().Paths.ProfilesDir, ev)
	}
	addr := normalizeHookAddr(listenAddr, loadCfg().ListenAddr)
	if ev.ConversationID != "" || ev.HookEventName != "" {
		body, err := json.Marshal(ev)
		if err == nil {
			req, rerr := http.NewRequest(http.MethodPost, "http://"+addr+"/api/hooks/ingest", bytes.NewReader(body))
			if rerr == nil {
				req.Header.Set("Content-Type", "application/json")
				if tok := config.LoadHubToken(); tok != "" {
					req.Header.Set("X-AgyMate-Token", tok)
				}
				resp, perr := hookHTTPClient.Do(req)
				if perr == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
				}
			}
		}
	}
	return []byte("{}\n")
}

func normalizeHookAddr(explicit, fallback string) string {
	addr := strings.TrimSpace(explicit)
	if addr == "" {
		addr = strings.TrimSpace(fallback)
	}
	if addr == "" {
		return "127.0.0.1:3778"
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	return addr
}
