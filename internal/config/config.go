// Package config manages AgyMate's user configuration (~/.config/agymate/config.json)
// and 14-day quota history state (~/.local/share/agymate/state.json).
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// ConfigUpdate defines partial AgyMate settings updates.
type ConfigUpdate struct {
	ListenAddr        *string           `json:"listenAddr"`
	Language          *string           `json:"language"`
	PollIntervalSec   *int              `json:"pollIntervalSec"`
	ContextWarnPct    *int              `json:"contextWarnPct"`
	QuotaWarnPct      *int              `json:"quotaWarnPct"`
	CDP               *CDPConfig        `json:"cdp"`
	Telegram          *TelegramConfig   `json:"telegram"`
	Webhook           *WebhookConfig    `json:"webhook"`
	Pricing           *PricingConfig    `json:"pricing"`
	Paths             *PathsConfig      `json:"paths"`
	Colab             *ColabConfig      `json:"colab"`
	Dock              *DockConfig       `json:"dock"`
	Desktop           *DesktopConfig    `json:"desktop"`
	WorkspaceBindings map[string]string `json:"workspaceBindings,omitempty"`
	rawJSON           []byte
}

// UnmarshalJSON captures the raw JSON payload so ApplyUpdate can deep-merge
// only the explicitly provided fields without wiping omitted sibling settings.
func (u *ConfigUpdate) UnmarshalJSON(data []byte) error {
	type alias ConfigUpdate
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*u = ConfigUpdate(decoded)
	u.rawJSON = append([]byte(nil), data...)
	return nil
}

// ApplyJSONUpdate deep-merges a partial JSON object onto c, preserving omitted
// sibling fields inside nested sub-structs and ignoring explicit null values.
func (c *Config) ApplyJSONUpdate(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	patchVal, err := decodeJSONWithNumbers(trimmed)
	if err != nil {
		return err
	}
	patchMap, ok := patchVal.(map[string]any)
	if !ok {
		return fmt.Errorf("config update must be a JSON object")
	}

	baseBytes, err := json.Marshal(*c)
	if err != nil {
		return err
	}
	baseVal, err := decodeJSONWithNumbers(baseBytes)
	if err != nil {
		return err
	}
	baseMap, ok := baseVal.(map[string]any)
	if !ok {
		return fmt.Errorf("internal error: base config did not marshal to object")
	}
	deepMergeConfigMap(baseMap, patchMap)

	mergedBytes, err := json.Marshal(baseMap)
	if err != nil {
		return err
	}
	var merged Config
	if err := json.Unmarshal(mergedBytes, &merged); err != nil {
		return err
	}
	if dockPatch := findMapCaseInsensitive(patchMap, "dock"); dockPatch != nil {
		hasOffloadMode := hasNonNilKeyCaseInsensitive(dockPatch, "offloadMode")
		hasEnabled := hasNonNilKeyCaseInsensitive(dockPatch, "enabled")
		switch {
		case hasOffloadMode:
			merged.Dock.OffloadMode = NormalizeDockOffloadMode(merged.Dock.OffloadMode, merged.Dock.Enabled)
			merged.Dock.Enabled = merged.Dock.OffloadMode != DockOffloadOff
		case hasEnabled:
			if !merged.Dock.Enabled {
				merged.Dock.OffloadMode = DockOffloadOff
			} else if strings.EqualFold(strings.TrimSpace(merged.Dock.OffloadMode), DockOffloadOff) || strings.TrimSpace(merged.Dock.OffloadMode) == "" {
				merged.Dock.OffloadMode = DockOffloadAuto
			}
			merged.Dock.OffloadMode = NormalizeDockOffloadMode(merged.Dock.OffloadMode, merged.Dock.Enabled)
			merged.Dock.Enabled = merged.Dock.OffloadMode != DockOffloadOff
		default:
			merged.Dock.OffloadMode = NormalizeDockOffloadMode(merged.Dock.OffloadMode, merged.Dock.Enabled)
			merged.Dock.Enabled = merged.Dock.OffloadMode != DockOffloadOff
		}
		merged.Dock.SlotOverflowPolicy = NormalizeDockOverflowPolicy(merged.Dock.SlotOverflowPolicy)
		merged.Dock.MaxRunning = NormalizeDockMaxRunning(merged.Dock.MaxRunning)
	}
	if len(merged.WorkspaceBindings) == 0 {
		merged.WorkspaceBindings = nil
	}
	*c = merged
	return nil
}

func findMapCaseInsensitive(m map[string]any, key string) map[string]any {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if sub, ok := v.(map[string]any); ok {
				return sub
			}
		}
	}
	return nil
}

func hasNonNilKeyCaseInsensitive(m map[string]any, key string) bool {
	for k, v := range m {
		if strings.EqualFold(k, key) && v != nil {
			return true
		}
	}
	return false
}

func decodeJSONWithNumbers(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func deepMergeConfigMap(dst, patch map[string]any) {
	for k, v := range patch {
		if v == nil {
			continue
		}
		targetKey := k
		if _, exists := dst[targetKey]; !exists {
			for dk := range dst {
				if strings.EqualFold(dk, k) {
					targetKey = dk
					break
				}
			}
		}
		if vMap, vIsMap := v.(map[string]any); vIsMap {
			if strings.EqualFold(targetKey, "workspaceBindings") {
				dMap, dIsMap := dst[targetKey].(map[string]any)
				if !dIsMap {
					dMap = make(map[string]any, len(vMap))
				}
				mergeWorkspaceBindingsMap(dMap, vMap)
				if len(dMap) == 0 {
					delete(dst, targetKey)
				} else {
					dst[targetKey] = dMap
				}
				continue
			}
			if dMap, dIsMap := dst[targetKey].(map[string]any); dIsMap {
				deepMergeConfigMap(dMap, vMap)
				continue
			}
			// Handle omitempty/nil nested objects cleanly.
			clean := make(map[string]any, len(vMap))
			deepMergeConfigMap(clean, vMap)
			dst[targetKey] = clean
			continue
		}
		dst[targetKey] = v
	}
}

func mergeWorkspaceBindingsMap(dst, patch map[string]any) {
	for k, v := range patch {
		if v == nil {
			delete(dst, k)
			continue
		}
		if sv, ok := v.(string); ok {
			sv = strings.TrimSpace(sv)
			if sv == "" {
				delete(dst, k)
			} else {
				dst[k] = sv
			}
			continue
		}
		dst[k] = v
	}
}

// ApplyUpdate applies non-nil fields from update to the config.
// When update was decoded from JSON, only explicitly present nested keys are merged.
func (c *Config) ApplyUpdate(upd ConfigUpdate) {
	if len(upd.rawJSON) > 0 {
		if err := c.ApplyJSONUpdate(upd.rawJSON); err == nil {
			return
		}
	}
	if upd.ListenAddr != nil {
		c.ListenAddr = *upd.ListenAddr
	}
	if upd.Language != nil {
		c.Language = *upd.Language
	}
	if upd.PollIntervalSec != nil {
		c.PollIntervalSec = *upd.PollIntervalSec
	}
	if upd.ContextWarnPct != nil {
		c.ContextWarnPct = *upd.ContextWarnPct
	}
	if upd.QuotaWarnPct != nil {
		c.QuotaWarnPct = *upd.QuotaWarnPct
	}
	if upd.CDP != nil {
		c.CDP = *upd.CDP
	}
	if upd.Telegram != nil {
		c.Telegram = *upd.Telegram
	}
	if upd.Webhook != nil {
		c.Webhook = *upd.Webhook
	}
	if upd.Pricing != nil {
		c.Pricing = *upd.Pricing
	}
	if upd.Paths != nil {
		c.Paths = *upd.Paths
	}
	if upd.Colab != nil {
		c.Colab = *upd.Colab
	}
	if upd.Dock != nil {
		c.Dock = *upd.Dock
		c.Dock.OffloadMode = NormalizeDockOffloadMode(c.Dock.OffloadMode, c.Dock.Enabled)
		c.Dock.Enabled = c.Dock.OffloadMode != DockOffloadOff
		c.Dock.SlotOverflowPolicy = NormalizeDockOverflowPolicy(c.Dock.SlotOverflowPolicy)
		c.Dock.MaxRunning = NormalizeDockMaxRunning(c.Dock.MaxRunning)
	}
	if upd.Desktop != nil {
		c.Desktop = *upd.Desktop
	}
	if upd.WorkspaceBindings != nil {
		if c.WorkspaceBindings == nil {
			c.WorkspaceBindings = make(map[string]string, len(upd.WorkspaceBindings))
		}
		for k, v := range upd.WorkspaceBindings {
			v = strings.TrimSpace(v)
			if v == "" {
				delete(c.WorkspaceBindings, k)
			} else {
				c.WorkspaceBindings[k] = v
			}
		}
		if len(c.WorkspaceBindings) == 0 {
			c.WorkspaceBindings = nil
		}
	}
}

// Config defines all persistent AgyMate settings.
type Config struct {
	ListenAddr        string            `json:"listenAddr"`
	Language          string            `json:"language"` // auto | zh | en
	PollIntervalSec   int               `json:"pollIntervalSec"`
	ContextWarnPct    int               `json:"contextWarnPct"`
	QuotaWarnPct      int               `json:"quotaWarnPct"`
	CDP               CDPConfig         `json:"cdp"`
	Telegram          TelegramConfig    `json:"telegram"`
	Webhook           WebhookConfig     `json:"webhook"`
	Pricing           PricingConfig     `json:"pricing"`
	Paths             PathsConfig       `json:"paths"`
	Colab             ColabConfig       `json:"colab"`
	Dock              DockConfig        `json:"dock"`
	Desktop           DesktopConfig     `json:"desktop"`
	WorkspaceBindings map[string]string `json:"workspaceBindings,omitempty"`
}

// ResolveWorkspaceBinding finds the longest path-boundary-safe prefix binding
// in WorkspaceBindings that matches workspace. Both paths are ~-expanded, cleaned,
// and resolved through existing symlink ancestors (e.g. /tmp vs /private/tmp).
func (c Config) ResolveWorkspaceBinding(workspace string) (instanceID, matchedPrefix string, ok bool) {
	if len(c.WorkspaceBindings) == 0 {
		return "", "", false
	}
	normWS := normalizeBindingPath(workspace)
	if normWS == "" {
		return "", "", false
	}
	bestLen := -1
	bestRaw := ""
	bestInst := ""
	for rawPrefix, rawInst := range c.WorkspaceBindings {
		inst := strings.TrimSpace(rawInst)
		if inst == "" {
			continue
		}
		normPrefix := normalizeBindingPath(rawPrefix)
		if normPrefix == "" {
			continue
		}
		if !bindingPathHasPrefix(normWS, normPrefix) {
			continue
		}
		if len(normPrefix) > bestLen || (len(normPrefix) == bestLen && rawPrefix < bestRaw) {
			bestLen = len(normPrefix)
			bestRaw = rawPrefix
			bestInst = inst
		}
	}
	if bestInst == "" {
		return "", "", false
	}
	return bestInst, bestRaw, true
}

func normalizeBindingPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = ExpandPath(p)
	p = filepath.Clean(p)
	if abs, err := filepath.Abs(p); err == nil {
		p = filepath.Clean(abs)
	}
	return resolveExistingSymlinkAncestors(p)
}

func resolveExistingSymlinkAncestors(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	var tail []string
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			out := filepath.Clean(resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				out = filepath.Join(out, tail[i])
			}
			return filepath.Clean(out)
		}
	}
}

func bindingPathHasPrefix(cand, prefix string) bool {
	sep := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		cand = strings.ToLower(cand)
		prefix = strings.ToLower(prefix)
	}
	if cand == prefix {
		return true
	}
	if strings.HasSuffix(prefix, sep) {
		return strings.HasPrefix(cand, prefix)
	}
	return strings.HasPrefix(cand, prefix+sep)
}

// WebhookConfig defines optional generic/platform webhook notifications
// (auto-detects Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or generic JSON).
type WebhookConfig struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Format  string `json:"format"` // auto | generic | slack | discord | feishu | dingtalk | wecom | bark
	Secret  string `json:"secret,omitempty"`
}

// ColabConfig controls Google Colab CCU and cloud VM monitoring via colab-safe.
type ColabConfig struct {
	Enabled           bool    `json:"enabled"`
	CLIPath           string  `json:"cliPath"`
	PollIntervalSec   int     `json:"pollIntervalSec"`
	MonthlyAllowance  float64 `json:"monthlyAllowance"`
	WarnActiveMinutes int     `json:"warnActiveMinutes"`
	LowBalanceCCU     float64 `json:"lowBalanceCcu"`
}

// DesktopConfig controls macOS Desktop Companion (AgyMate.app) menu bar preferences.
type DesktopConfig struct {
	MenuBarMode string `json:"menuBarMode"` // quota | quota_eta | cost | off
}

const (
	DockOffloadAuto = "auto"
	DockOffloadOn   = "on"
	DockOffloadOff  = "off"

	DockOverflowFallback = "fallback"
	DockOverflowQueue    = "queue"

	DefaultDockMaxRunning = 15
)

// DockConfig controls the built-in Pure Go Gemini.app Task mode background subagent engine.
type DockConfig struct {
	Enabled            bool     `json:"enabled"`
	OffloadMode        string   `json:"offloadMode"`        // auto | on | off
	SlotOverflowPolicy string   `json:"slotOverflowPolicy"` // fallback | queue
	MaxRunning         int      `json:"maxRunning"`         // 1..15, default 15
	StateDir           string   `json:"stateDir"`
	ParentRoots        []string `json:"parentRoots"`
	MaxIdlePerMount    int      `json:"maxIdlePerMount"`
	DefaultTimeoutMin  float64  `json:"defaultTimeoutMin"`
	AutoRestart        bool     `json:"autoRestart"`
	NotifyOnDone       bool     `json:"notifyOnDone"`
	NotifyOnAttention  bool     `json:"notifyOnAttention"`
	NotifyOnFailure    bool     `json:"notifyOnFailure"`
}

// CDPConfig controls DevToolsActivePort discovery and Shadow-DOM HUD injection.
type CDPConfig struct {
	Enabled      bool     `json:"enabled"`
	WindowHUD    bool     `json:"windowHud"`
	HUDPosition  string   `json:"hudPosition"`
	HUDInstances []string `json:"hudInstances"`
}

// TelegramConfig defines dedicated Telegram Bot notifications.
type TelegramConfig struct {
	Enabled              bool   `json:"enabled"`
	BotToken             string `json:"botToken"`
	ChatID               string `json:"chatId"`
	NotifyOnStop         bool   `json:"notifyOnStop"`
	NotifyOnError        bool   `json:"notifyOnError"`
	NotifyMinDurationSec int    `json:"notifyMinDurationSec"`
	NotifyOnStuckSec     int    `json:"notifyOnStuckSec"`
	NotifyLowQuota       bool   `json:"notifyLowQuota"`
	NotifyQuotaRefill    bool   `json:"notifyQuotaRefill"`
}

// PricingConfig controls API value estimation and display currency.
type PricingConfig struct {
	Mode            string  `json:"mode"` // promo, std, nc_promo, nc_std
	USDToCNY        float64 `json:"usdToCny"`
	Currency        string  `json:"currency"` // USD, CNY
	UltraMonthlyUSD float64 `json:"ultraMonthlyUsd"`
}

// PathsConfig defines paths to official Antigravity clients and the isolated profiles directory.
type PathsConfig struct {
	MainAppPath string `json:"mainAppPath"`
	IDEAppPath  string `json:"ideAppPath"`
	ProfilesDir string `json:"profilesDir"`
}

// DefaultConfig returns portable, deterministic defaults that work for single-instance
// and multi-profile setups alike without requiring optional third-party tools.
func DefaultConfig() Config {
	return Config{
		ListenAddr:      "127.0.0.1:3778",
		Language:        "auto",
		PollIntervalSec: 15,
		ContextWarnPct:  80,
		QuotaWarnPct:    20,
		CDP: CDPConfig{
			Enabled:      true,
			WindowHUD:    true,
			HUDPosition:  "top-right",
			HUDInstances: []string{},
		},
		Telegram: TelegramConfig{
			Enabled:              false,
			BotToken:             "",
			ChatID:               "",
			NotifyOnStop:         true,
			NotifyOnError:        true,
			NotifyMinDurationSec: 60,
			NotifyOnStuckSec:     45,
			NotifyLowQuota:       true,
			NotifyQuotaRefill:    true,
		},
		Webhook: WebhookConfig{
			Enabled: false,
			URL:     "",
			Format:  "auto",
			Secret:  "",
		},
		Pricing: PricingConfig{
			Mode:            "std",
			USDToCNY:        7.20,
			Currency:        "USD",
			UltraMonthlyUSD: 0,
		},
		Paths: defaultPathsConfig(runtime.GOOS),
		Colab: ColabConfig{
			Enabled:           false,
			CLIPath:           "",
			PollIntervalSec:   60,
			MonthlyAllowance:  2000.0,
			WarnActiveMinutes: 30,
			LowBalanceCCU:     200.0,
		},
		Dock: DockConfig{
			Enabled:            true,
			OffloadMode:        DockOffloadAuto,
			SlotOverflowPolicy: DockOverflowFallback,
			MaxRunning:         DefaultDockMaxRunning,
			StateDir:           "",
			ParentRoots:        []string{},
			MaxIdlePerMount:    3,
			DefaultTimeoutMin:  15.0,
			AutoRestart:        true,
			NotifyOnDone:       true,
			NotifyOnAttention:  true,
			NotifyOnFailure:    true,
		},
		Desktop: DesktopConfig{
			MenuBarMode: "quota_eta",
		},
	}
}

func defaultPathsConfig(goos string) PathsConfig {
	switch goos {
	case "linux":
		return PathsConfig{
			MainAppPath: "/usr/bin/antigravity",
			ProfilesDir: "~/.antigravity-profiles",
		}
	case "windows":
		return PathsConfig{
			MainAppPath: "~/AppData/Local/Programs/Antigravity/Antigravity.exe",
			ProfilesDir: "~/.antigravity-profiles",
		}
	default:
		return PathsConfig{
			MainAppPath: "/Applications/Antigravity.app",
			IDEAppPath:  "/Applications/Antigravity IDE.app",
			ProfilesDir: "~/.antigravity-profiles",
		}
	}
}

func isSandboxHomeDir(dir string) bool {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." || clean == string(filepath.Separator) {
		return false
	}
	if !strings.EqualFold(filepath.Base(clean), "home") {
		return false
	}
	profileDir := filepath.Dir(clean)
	if profileDir == clean {
		return false
	}
	profilesDir := filepath.Dir(profileDir)
	if strings.EqualFold(filepath.Base(profilesDir), ".antigravity-profiles") {
		return true
	}
	// Custom profilesDir layout: <profilesDir>/<name>/home alongside profile.json.
	if st, err := os.Stat(filepath.Join(profileDir, "profile.json")); err == nil && !st.IsDir() {
		if strings.TrimSpace(os.Getenv("AGYMATE_HOST_HOME")) != "" || strings.TrimSpace(os.Getenv("REAL_HOME")) != "" {
			return true
		}
		if dst, derr := os.Stat(filepath.Join(profileDir, "data")); derr == nil && dst.IsDir() {
			return true
		}
	}
	return false
}

func validHostHomeCandidate(cand, sandboxHome string) string {
	c := strings.TrimSpace(cand)
	if c == "" {
		return ""
	}
	c = filepath.Clean(c)
	if !filepath.IsAbs(c) || c == sandboxHome || isSandboxHomeDir(c) {
		return ""
	}
	return c
}

// HostHomeDir returns the host user's real home directory.
// When AgyMate runs inside an isolated profile sandbox (where HOME points to
// .../.antigravity-profiles/<name>/home or a profile's home/ directory), it
// resolves the real host home via AGYMATE_HOST_HOME, REAL_HOME, the
// .antigravity-profiles ancestor path, or os/user.Current().
// Outside a sandbox (including unit tests using t.Setenv("HOME", t.TempDir())),
// it returns os.UserHomeDir() directly to preserve test isolation.
func HostHomeDir() string {
	envHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(envHome) == "" {
		if u, uerr := user.Current(); uerr == nil && strings.TrimSpace(u.HomeDir) != "" {
			return filepath.Clean(u.HomeDir)
		}
		return ""
	}
	cleanEnv := filepath.Clean(envHome)
	if !isSandboxHomeDir(cleanEnv) {
		return cleanEnv
	}
	for _, key := range []string{"AGYMATE_HOST_HOME", "REAL_HOME"} {
		if cand := validHostHomeCandidate(os.Getenv(key), cleanEnv); cand != "" {
			return cand
		}
	}
	profileDir := filepath.Dir(cleanEnv)
	profilesDir := filepath.Dir(profileDir)
	if strings.EqualFold(filepath.Base(profilesDir), ".antigravity-profiles") {
		if cand := validHostHomeCandidate(filepath.Dir(profilesDir), cleanEnv); cand != "" {
			return cand
		}
	}
	if u, uerr := user.Current(); uerr == nil {
		if cand := validHostHomeCandidate(u.HomeDir, cleanEnv); cand != "" {
			return cand
		}
	}
	return cleanEnv
}

// ExpandPath replaces a leading "~/" with the user's real home directory.
func ExpandPath(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" {
		return HostHomeDir()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(HostHomeDir(), p[2:])
	}
	return p
}

// ConfigPath returns ~/.config/agymate/config.json (or AGYMATE_CONFIG override).
func ConfigPath() string {
	if env := os.Getenv("AGYMATE_CONFIG"); env != "" {
		return env
	}
	return filepath.Join(HostHomeDir(), ".config", "agymate", "config.json")
}

// StatePath returns ~/.local/share/agymate/state.json (or AGYMATE_STATE override).
func StatePath() string {
	if env := os.Getenv("AGYMATE_STATE"); env != "" {
		return env
	}
	return filepath.Join(HostHomeDir(), ".local", "share", "agymate", "state.json")
}

// ColabAccountsPath returns ~/.config/agymate/colab_accounts.json (or AGYMATE_COLAB_ACCOUNTS override).
func ColabAccountsPath() string {
	if env := strings.TrimSpace(os.Getenv("AGYMATE_COLAB_ACCOUNTS")); env != "" {
		return env
	}
	return filepath.Join(filepath.Dir(ConfigPath()), "colab_accounts.json")
}

// PricingPath returns ~/.config/agymate/pricing.json (or AGYMATE_PRICING override).
func PricingPath() string {
	if env := strings.TrimSpace(os.Getenv("AGYMATE_PRICING")); env != "" {
		return env
	}
	return filepath.Join(filepath.Dir(ConfigPath()), "pricing.json")
}

// MaskSecret redacts a token or secret while keeping short head/tail hints for UI recognition.
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) > 8 {
		return s[:4] + "..." + s[len(s)-4:]
	}
	return "..."
}

// MaskedCopy returns a shallow copy of Config with sensitive credentials redacted.
func (c Config) MaskedCopy() Config {
	cp := c
	cp.Telegram.BotToken = MaskSecret(cp.Telegram.BotToken)
	cp.Webhook.Secret = MaskSecret(cp.Webhook.Secret)
	return cp
}

// HasAnyNotificationChannel reports whether Telegram or Webhook delivery is configured and enabled.
func (c Config) HasAnyNotificationChannel() bool {
	tgOK := c.Telegram.Enabled && strings.TrimSpace(c.Telegram.BotToken) != "" && strings.TrimSpace(c.Telegram.ChatID) != ""
	whOK := c.Webhook.Enabled && strings.TrimSpace(c.Webhook.URL) != ""
	return tgOK || whOK
}

// HubTokenPath returns ~/.config/agymate/hub.token (or AGYMATE_HUB_TOKEN override).
func HubTokenPath() string {
	if env := strings.TrimSpace(os.Getenv("AGYMATE_HUB_TOKEN")); env != "" {
		return env
	}
	return filepath.Join(filepath.Dir(ConfigPath()), "hub.token")
}

// LoadHubToken reads the local Hub auth token from disk, returning "" if absent.
func LoadHubToken() string {
	raw, err := os.ReadFile(HubTokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func tightenSecretFilePerm(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(path, 0o600)
	}
}

// LoadOrCreateHubToken returns the persisted local Hub auth token, creating one atomically with mode 0600 if absent.
func LoadOrCreateHubToken() (string, error) {
	p := HubTokenPath()
	if raw, err := os.ReadFile(p); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			tightenSecretFilePerm(p)
			return tok, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)

	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, werr := f.WriteString(tok + "\n")
		serr := f.Sync()
		cerr := f.Close()
		if werr != nil {
			_ = os.Remove(p)
			return "", werr
		}
		if serr != nil {
			_ = os.Remove(p)
			return "", serr
		}
		if cerr != nil {
			return "", cerr
		}
		return tok, nil
	}
	if os.IsExist(err) {
		if raw, rerr := os.ReadFile(p); rerr == nil {
			if existing := strings.TrimSpace(string(raw)); existing != "" {
				tightenSecretFilePerm(p)
				return existing, nil
			}
		}
		// Existing file was empty; replace atomically.
		if werr := WriteBytesAtomic(p, []byte(tok+"\n"), 0o600); werr != nil {
			return "", werr
		}
		return tok, nil
	}
	return "", err
}

// Load reads config from disk, filling missing fields from DefaultConfig.
// When no config file exists yet on disk, optional local integrations
// (such as zh-inject or colab-safe) are auto-enabled only if already present.
func Load() (Config, error) {
	cfg := DefaultConfig()
	p := ConfigPath()
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			applyEnvironmentDefaults(&cfg)
			return cfg, nil
		}
		return cfg, err
	}
	// Clear OffloadMode before unmarshaling so legacy configs specifying only
	// {"dock":{"enabled":false}} normalize via NormalizeDockOffloadMode("", false) -> "off".
	cfg.Dock.OffloadMode = ""
	wrapper := struct {
		*Config
		Box   *PathsConfig `json:"box"`
		Paths *PathsConfig `json:"paths"`
	}{
		Config: &cfg,
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return cfg, err
	}
	if wrapper.Paths != nil {
		cfg.Paths = *wrapper.Paths
	} else {
		cfg.Paths = PathsConfig{}
	}
	if wrapper.Box != nil {
		if cfg.Paths.MainAppPath == "" && wrapper.Box.MainAppPath != "" {
			cfg.Paths.MainAppPath = wrapper.Box.MainAppPath
		}
		if cfg.Paths.IDEAppPath == "" && wrapper.Box.IDEAppPath != "" {
			cfg.Paths.IDEAppPath = wrapper.Box.IDEAppPath
		}
		if cfg.Paths.ProfilesDir == "" && wrapper.Box.ProfilesDir != "" {
			cfg.Paths.ProfilesDir = wrapper.Box.ProfilesDir
		}
	}
	applyDefaults(&cfg)
	return cfg, nil
}

// IsChineseSystemLocale reports whether the current process locale prefers Chinese.
func IsChineseSystemLocale() bool {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
		if v == "" {
			continue
		}
		// LANGUAGE may contain colon-separated fallbacks like "zh_CN:en_US".
		if idx := strings.IndexByte(v, ':'); idx > 0 {
			v = v[:idx]
		}
		if strings.HasPrefix(v, "zh") {
			return true
		}
		// If an explicit non-C/POSIX locale is configured first, respect it.
		if v != "c" && v != "posix" && !strings.HasPrefix(v, "c.") {
			return false
		}
	}
	return false
}

// EffectiveLanguage resolves "auto" to "zh" or "en" based on the process locale.
func EffectiveLanguage(lang string) string {
	switch NormalizeLanguage(lang) {
	case "zh":
		return "zh"
	case "en":
		return "en"
	default:
		if IsChineseSystemLocale() {
			return "zh"
		}
		return "en"
	}
}

func applyEnvironmentDefaults(cfg *Config) {
	if hasExecutable(ExpandPath("~/.local/bin/colab-safe")) {
		cfg.Colab.CLIPath = "~/.local/bin/colab-safe"
		cfg.Colab.Enabled = true
	} else if found, err := exec.LookPath("colab-safe"); err == nil && hasExecutable(found) {
		cfg.Colab.CLIPath = found
		cfg.Colab.Enabled = true
	} else if ca := ColabAccountsPath(); ca != "" {
		if st, err := os.Stat(ca); err == nil && !st.IsDir() && st.Size() > 0 {
			cfg.Colab.Enabled = true
		}
	}
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		if st, err := os.Stat("/Applications/Gemini.app"); err == nil && st.IsDir() {
			cfg.Dock.Enabled = true
		}
	}
}

func hasExecutable(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode().Perm()&0o111 != 0
}

// NormalizeHUDPosition validates and normalizes a window HUD corner position,
// falling back to "top-right" whenever empty or unrecognized.
func NormalizeHUDPosition(pos string) string {
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case "top-right", "top-left", "bottom-right", "bottom-left":
		return strings.ToLower(strings.TrimSpace(pos))
	default:
		return "top-right"
	}
}

// NormalizePricingMode validates pricing valuation mode, falling back to "std".
func NormalizePricingMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "std", "promo", "nc_std", "nc_promo":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "std"
	}
}

// NormalizeCurrency validates display currency ("USD" or "CNY"), falling back to "USD".
func NormalizeCurrency(cur string) string {
	if strings.EqualFold(strings.TrimSpace(cur), "CNY") {
		return "CNY"
	}
	return "USD"
}

// NormalizeLanguage validates UI language ("auto", "zh", "en"), falling back to "auto".
func NormalizeLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh_cn", "zh-tw":
		return "zh"
	case "en", "en-us", "en_us", "en-gb":
		return "en"
	default:
		return "auto"
	}
}

// NormalizeMenuBarMode validates desktop menu bar display mode, falling back to "quota_eta".
func NormalizeMenuBarMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "quota", "quota_eta", "cost", "off":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "quota_eta"
	}
}

// NormalizeWebhookFormat validates webhook payload format, falling back to "auto".
func NormalizeWebhookFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "auto", "generic", "slack", "discord", "feishu", "dingtalk", "wecom", "bark":
		return strings.ToLower(strings.TrimSpace(format))
	default:
		return "auto"
	}
}

// NormalizeDockOffloadMode validates dock offloadMode ("auto", "on", "off").
// When mode is empty, legacyEnabled=false maps to "off" and legacyEnabled=true maps to "auto".
func NormalizeDockOffloadMode(mode string, legacyEnabled bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		if !legacyEnabled {
			return DockOffloadOff
		}
		return DockOffloadAuto
	case DockOffloadAuto:
		return DockOffloadAuto
	case DockOffloadOn:
		return DockOffloadOn
	case DockOffloadOff:
		return DockOffloadOff
	default:
		return DockOffloadAuto
	}
}

// NormalizeDockOverflowPolicy validates dock slotOverflowPolicy ("fallback" or "queue"),
// falling back to "fallback".
func NormalizeDockOverflowPolicy(policy string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case DockOverflowQueue:
		return DockOverflowQueue
	case DockOverflowFallback:
		return DockOverflowFallback
	default:
		return DockOverflowFallback
	}
}

// NormalizeDockMaxRunning clamps dock maxRunning into [1, 15], defaulting to 15.
func NormalizeDockMaxRunning(n int) int {
	if n <= 0 || n > DefaultDockMaxRunning {
		return DefaultDockMaxRunning
	}
	return n
}

func applyDefaults(cfg *Config) {
	def := DefaultConfig()
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = def.ListenAddr
	}
	cfg.Language = NormalizeLanguage(cfg.Language)
	if cfg.PollIntervalSec < 5 {
		cfg.PollIntervalSec = def.PollIntervalSec
	} else if cfg.PollIntervalSec > 120 {
		cfg.PollIntervalSec = 120
	}
	if cfg.ContextWarnPct <= 0 || cfg.ContextWarnPct > 100 {
		cfg.ContextWarnPct = def.ContextWarnPct
	}
	if cfg.QuotaWarnPct <= 0 || cfg.QuotaWarnPct > 100 {
		cfg.QuotaWarnPct = def.QuotaWarnPct
	}
	cfg.CDP.HUDPosition = NormalizeHUDPosition(cfg.CDP.HUDPosition)
	cfg.Webhook.Format = NormalizeWebhookFormat(cfg.Webhook.Format)
	cfg.Pricing.Mode = NormalizePricingMode(cfg.Pricing.Mode)
	if cfg.Pricing.USDToCNY <= 0 {
		cfg.Pricing.USDToCNY = def.Pricing.USDToCNY
	}
	cfg.Pricing.Currency = NormalizeCurrency(cfg.Pricing.Currency)
	if cfg.Pricing.UltraMonthlyUSD < 0 {
		cfg.Pricing.UltraMonthlyUSD = 0
	}
	if cfg.Paths.MainAppPath == "" {
		cfg.Paths.MainAppPath = def.Paths.MainAppPath
	}
	if cfg.Paths.IDEAppPath == "" {
		cfg.Paths.IDEAppPath = def.Paths.IDEAppPath
	}
	if cfg.Paths.ProfilesDir == "" {
		cfg.Paths.ProfilesDir = def.Paths.ProfilesDir
	}
	if cfg.Colab.CLIPath == "" {
		cfg.Colab.CLIPath = def.Colab.CLIPath
	}
	if cfg.Colab.PollIntervalSec < 15 {
		cfg.Colab.PollIntervalSec = def.Colab.PollIntervalSec
	}
	if cfg.Colab.MonthlyAllowance <= 0 {
		cfg.Colab.MonthlyAllowance = def.Colab.MonthlyAllowance
	}
	if cfg.Colab.WarnActiveMinutes <= 0 {
		cfg.Colab.WarnActiveMinutes = def.Colab.WarnActiveMinutes
	}
	if cfg.Colab.LowBalanceCCU < 0 {
		cfg.Colab.LowBalanceCCU = def.Colab.LowBalanceCCU
	}
	cfg.Dock.OffloadMode = NormalizeDockOffloadMode(cfg.Dock.OffloadMode, cfg.Dock.Enabled)
	cfg.Dock.Enabled = cfg.Dock.OffloadMode != DockOffloadOff
	cfg.Dock.SlotOverflowPolicy = NormalizeDockOverflowPolicy(cfg.Dock.SlotOverflowPolicy)
	cfg.Dock.MaxRunning = NormalizeDockMaxRunning(cfg.Dock.MaxRunning)
	if cfg.Dock.MaxIdlePerMount < 1 {
		cfg.Dock.MaxIdlePerMount = def.Dock.MaxIdlePerMount
	}
	if cfg.Dock.DefaultTimeoutMin <= 0 {
		cfg.Dock.DefaultTimeoutMin = def.Dock.DefaultTimeoutMin
	}
	if cfg.Dock.ParentRoots == nil {
		cfg.Dock.ParentRoots = []string{}
	}
	cfg.Desktop.MenuBarMode = NormalizeMenuBarMode(cfg.Desktop.MenuBarMode)
}

// Save atomically writes cfg to disk with mode 0600 (never leaving backup files).
func Save(cfg Config) error {
	applyDefaults(&cfg)
	p := ConfigPath()
	return writeJSONAtomic(p, cfg, 0o600)
}

func writeJSONAtomic(path string, v any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return WriteBytesAtomic(path, raw, perm)
}

// WriteBytesAtomic atomically writes raw bytes to path with perm via temp file, fsync, and rename.
func WriteBytesAtomic(path string, raw []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
	}
	if _, err := tmpFile.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeBytesAtomic(path string, raw []byte, perm os.FileMode) error {
	return WriteBytesAtomic(path, raw, perm)
}
