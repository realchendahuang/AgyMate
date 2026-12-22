// Package config manages AgyMate's user configuration (~/.config/agymate/config.json)
// and 14-day quota history state (~/.local/share/agymate/state.json).
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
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
	if len(merged.WorkspaceBindings) == 0 {
		merged.WorkspaceBindings = nil
	}
	*c = merged
	return nil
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

// DockConfig controls the built-in Pure Go Gemini.app Task mode background subagent engine.
type DockConfig struct {
	Enabled           bool     `json:"enabled"`
	StateDir          string   `json:"stateDir"`
	ParentRoots       []string `json:"parentRoots"`
	MaxIdlePerMount   int      `json:"maxIdlePerMount"`
	DefaultTimeoutMin float64  `json:"defaultTimeoutMin"`
	AutoRestart       bool     `json:"autoRestart"`
	NotifyOnDone      bool     `json:"notifyOnDone"`
	NotifyOnAttention bool     `json:"notifyOnAttention"`
	NotifyOnFailure   bool     `json:"notifyOnFailure"`
}

// CDPConfig controls DevToolsActivePort localization and Shadow-DOM HUD injection.
type CDPConfig struct {
	Enabled      bool     `json:"enabled"`
	ZhInject     bool     `json:"zhInject"`
	ZhScriptPath string   `json:"zhScriptPath"`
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
			ZhInject:     false,
			ZhScriptPath: "",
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
			Enabled:           false,
			StateDir:          "",
			ParentRoots:       []string{},
			MaxIdlePerMount:   3,
			DefaultTimeoutMin: 15.0,
			AutoRestart:       true,
			NotifyOnDone:      true,
			NotifyOnAttention: true,
			NotifyOnFailure:   true,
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
	if zh := ExpandPath("~/.antigravity-zh/inject.js"); zh != "" {
		if st, err := os.Stat(zh); err == nil && !st.IsDir() {
			cfg.CDP.ZhScriptPath = "~/.antigravity-zh/inject.js"
			cfg.CDP.ZhInject = true
		}
	}
	if !cfg.CDP.ZhInject && IsChineseSystemLocale() {
		cfg.CDP.ZhInject = true
	}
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

// QuotaPoint stores one historical quota reading for runway estimation.
type QuotaPoint struct {
	TS        int64   `json:"ts"`        // Unix seconds
	Remaining float64 `json:"remaining"` // 0.0 - 1.0
	ResetTS   int64   `json:"resetTs"`   // Unix seconds of resetTime
}

// CachedBucket persists one quota bucket snapshot for offline account display.
type CachedBucket struct {
	GroupName         string  `json:"groupName"`
	BucketID          string  `json:"bucketId"`
	DisplayName       string  `json:"displayName"`
	Description       string  `json:"description,omitempty"`
	Window            string  `json:"window"`
	Disabled          bool    `json:"disabled,omitempty"`
	RemainingFraction float64 `json:"remainingFraction"`
	RemainingPct      float64 `json:"remainingPct"`
	ResetTime         string  `json:"resetTime"`
	ResetUnix         int64   `json:"resetUnix"`
}

// CachedAccountState persists an account's latest subscription tier and quota buckets.
type CachedAccountState struct {
	Email     string         `json:"email"`
	UserName  string         `json:"userName,omitempty"`
	PlanName  string         `json:"planName,omitempty"`
	TierID    string         `json:"tierId,omitempty"`
	Buckets   []CachedBucket `json:"buckets,omitempty"`
	UpdatedAt int64          `json:"updatedAt"`
}

// PersistentState stores 14-day quota samples keyed by "<instanceId>:<bucketId>",
// alert dedup keys, last-known account quota snapshots, and Colab visibility flags.
type PersistentState struct {
	mu                  sync.Mutex
	saveMu              sync.Mutex
	dirty               bool
	path                string
	QuotaHistory        map[string][]QuotaPoint       `json:"quotaHistory"`
	LowQuotaSent        map[string]int64              `json:"lowQuotaSent"`
	QuotaLowSeen        map[string]int64              `json:"quotaLowSeen,omitempty"`
	QuotaRefillSent     map[string]int64              `json:"quotaRefillSent,omitempty"`
	AccountCache        map[string]CachedAccountState `json:"accountCache,omitempty"`
	InstanceAccounts    map[string]string             `json:"instanceAccounts,omitempty"`
	HiddenColabAccounts map[string]bool               `json:"hiddenColabAccounts,omitempty"`

	// HostAppVersion is the last installed Antigravity bundle version AgyMate observed.
	// A change between polls means the official client auto-updated, which restarts the
	// main window and kills every isolated profile window sharing the same bundle.
	HostAppVersion   string `json:"hostAppVersion,omitempty"`
	HostAppVersionAt int64  `json:"hostAppVersionAt,omitempty"`
	// ProfileSnapshot is the set of isolated profiles that were running at the last poll,
	// used to restore the user's window set after an automatic update.
	ProfileSnapshot   []string `json:"profileSnapshot,omitempty"`
	ProfileSnapshotAt int64    `json:"profileSnapshotAt,omitempty"`
	// VersionUpdate* records the most recent detected client update and the profile set
	// that was running just before it, so the dashboard can offer a one-click resume.
	VersionUpdateFrom   string   `json:"versionUpdateFrom,omitempty"`
	VersionUpdateTo     string   `json:"versionUpdateTo,omitempty"`
	VersionUpdateAt     int64    `json:"versionUpdateAt,omitempty"`
	VersionUpdateAckAt  int64    `json:"versionUpdateAckAt,omitempty"`
	VersionUpdateResume []string `json:"versionUpdateResume,omitempty"`
}

// LoadState opens or initializes the persistent state file.
func LoadState(path string) *PersistentState {
	if path == "" {
		path = StatePath()
	}
	s := &PersistentState{
		path:                path,
		QuotaHistory:        make(map[string][]QuotaPoint),
		LowQuotaSent:        make(map[string]int64),
		QuotaLowSeen:        make(map[string]int64),
		QuotaRefillSent:     make(map[string]int64),
		AccountCache:        make(map[string]CachedAccountState),
		InstanceAccounts:    make(map[string]string),
		HiddenColabAccounts: make(map[string]bool),
	}
	data, err := os.ReadFile(path)
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		if uerr := json.Unmarshal(data, s); uerr != nil {
			backupPath := fmt.Sprintf("%s.corrupt.%d", path, time.Now().Unix())
			if werr := WriteBytesAtomic(backupPath, data, 0o600); werr != nil {
				fmt.Fprintf(os.Stderr, "[agymate] warning: failed to parse state %s (%v) and failed to write backup %s: %v\n", path, uerr, backupPath, werr)
			} else {
				fmt.Fprintf(os.Stderr, "[agymate] warning: failed to parse state %s (%v); preserved corrupt copy at %s\n", path, uerr, backupPath)
			}
			s.QuotaHistory = make(map[string][]QuotaPoint)
			s.LowQuotaSent = make(map[string]int64)
			s.QuotaLowSeen = make(map[string]int64)
			s.QuotaRefillSent = make(map[string]int64)
			s.AccountCache = make(map[string]CachedAccountState)
			s.InstanceAccounts = make(map[string]string)
			s.HiddenColabAccounts = make(map[string]bool)
		}
	}
	if s.QuotaHistory == nil {
		s.QuotaHistory = make(map[string][]QuotaPoint)
	}
	if s.LowQuotaSent == nil {
		s.LowQuotaSent = make(map[string]int64)
	}
	if s.QuotaLowSeen == nil {
		s.QuotaLowSeen = make(map[string]int64)
	}
	if s.QuotaRefillSent == nil {
		s.QuotaRefillSent = make(map[string]int64)
	}
	if s.AccountCache == nil {
		s.AccountCache = make(map[string]CachedAccountState)
	}
	if s.InstanceAccounts == nil {
		s.InstanceAccounts = make(map[string]string)
	}
	if s.HiddenColabAccounts == nil {
		s.HiddenColabAccounts = make(map[string]bool)
	}
	return s
}

func sameResetWindow(a, b int64) bool {
	return a == b || (a > 0 && b > 0 && abs64(a-b) <= 60)
}

func sameQuotaState(a, b QuotaPoint) bool {
	if a.Remaining != b.Remaining {
		return false
	}
	if a.Remaining >= 0.999 {
		// Upstream servers slide resetTime = now + window while quota is idle at 100%.
		return true
	}
	return sameResetWindow(a.ResetTS, b.ResetTS)
}

func compactQuotaPoints(pts []QuotaPoint, nowUnix int64) []QuotaPoint {
	if len(pts) == 0 {
		return nil
	}
	cutoff14d := nowUnix - 14*86400
	cutoff24h := nowUnix - 86400
	cutoff2h := nowUnix - 2*3600
	pruned := make([]QuotaPoint, 0, min(len(pts), 256))
	var lastBucket int64 = -1
	var prevReset int64
	var prevRemaining float64
	for _, pt := range pts {
		if pt.TS < cutoff14d {
			continue
		}
		isReset := prevReset > 0 && pt.ResetTS > prevReset+60 && !(prevRemaining >= 0.999 && pt.Remaining >= 0.999)
		prevReset = pt.ResetTS
		prevRemaining = pt.Remaining

		if pt.TS >= cutoff2h {
			if m := len(pruned); m > 0 && !isReset {
				prev := pruned[m-1]
				if sameQuotaState(prev, pt) && pt.TS-prev.TS < 300 {
					continue
				}
			}
			pruned = append(pruned, pt)
			continue
		}

		bucketSec := int64(3600)
		if pt.TS >= cutoff24h {
			bucketSec = 900
		}
		bucket := pt.TS / bucketSec

		m := len(pruned)
		sameAsLast := m > 0 && sameQuotaState(pruned[m-1], pt)
		if !isReset && sameAsLast {
			if m >= 2 && pruned[m-2].TS < cutoff2h && sameQuotaState(pruned[m-2], pt) {
				pruned[m-1].TS = pt.TS
				pruned[m-1].ResetTS = pt.ResetTS
				lastBucket = bucket
				continue
			}
			if bucket != lastBucket {
				lastBucket = bucket
				pruned = append(pruned, pt)
			}
			continue
		}

		if isReset || !sameAsLast || bucket != lastBucket {
			lastBucket = bucket
			pruned = append(pruned, pt)
		}
	}
	if len(pruned) == 0 {
		return nil
	}
	return pruned
}

func quotaPointsEqual(a, b []QuotaPoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// CompactQuotaHistory prunes expired (>14d) and downsamples legacy bloated quota histories
// across all keys (including offline or deleted instances). Returns true if any entry changed.
func (s *PersistentState) CompactQuotaHistory(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.QuotaHistory) == 0 {
		return false
	}
	nowUnix := now.Unix()
	changed := false
	for k, pts := range s.QuotaHistory {
		pruned := compactQuotaPoints(pts, nowUnix)
		if len(pruned) == 0 {
			delete(s.QuotaHistory, k)
			changed = true
			continue
		}
		if !quotaPointsEqual(pts, pruned) {
			s.QuotaHistory[k] = pruned
			changed = true
		}
	}
	if changed {
		s.dirty = true
	}
	return changed
}

// RecordQuota appends a quota observation with 14-day retention:
// - within the past 2 hours (runway window): records all changes and 5-minute idle heartbeats
// - 2h..24h: 15-minute downsampling with flat-plateau collapsing
// - 24h..14d: 1-hour downsampling with flat-plateau collapsing and reset transition preservation
func (s *PersistentState) RecordQuota(key string, remaining float64, resetTS int64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.QuotaHistory == nil {
		s.QuotaHistory = make(map[string][]QuotaPoint)
	}
	nowUnix := now.Unix()
	pts := s.QuotaHistory[key]
	appendNeeded := true
	if n := len(pts); n > 0 {
		last := pts[n-1]
		cur := QuotaPoint{TS: nowUnix, Remaining: remaining, ResetTS: resetTS}
		sameVal := sameQuotaState(last, cur)
		if sameVal && nowUnix-last.TS < 300 {
			// Fast path: skip redundant unchanged samples unless legacy history needs compaction.
			if n <= 300 {
				return
			}
			appendNeeded = false
		} else if last.TS == nowUnix {
			pts[n-1] = QuotaPoint{
				TS:        nowUnix,
				Remaining: remaining,
				ResetTS:   resetTS,
			}
			appendNeeded = false
		}
	}
	if appendNeeded {
		pts = append(pts, QuotaPoint{
			TS:        nowUnix,
			Remaining: remaining,
			ResetTS:   resetTS,
		})
	}

	s.QuotaHistory[key] = compactQuotaPoints(pts, nowUnix)
	s.dirty = true
}

// RunwayEstimate describes burn rate, adaptive exhaustion ETA, and safe pacing budget.
type RunwayEstimate struct {
	BurnPctPerHour      float64 `json:"burnPctPerHour"`
	HoursUntilEmpty     float64 `json:"hoursUntilEmpty"` // -1 if idle/not burning
	ExhaustsBeforeReset bool    `json:"exhaustsBeforeReset"`
	MinutesUntilEmpty   int     `json:"minutesUntilEmpty,omitempty"`
	ExhaustAtUnix       int64   `json:"exhaustAtUnix,omitempty"`
	SafeBurnPctPerHour  float64 `json:"safeBurnPctPerHour,omitempty"`
	PaceRatio           float64 `json:"paceRatio,omitempty"`
}

// EstimateRunway computes an adaptive burn rate blending recent sprint (20-30m) and cycle
// history (up to 2h), plus exhaustion ETA and safe-pace budget until reset.
func (s *PersistentState) EstimateRunway(key string, currentRemaining float64, resetTS int64, now time.Time) RunwayEstimate {
	s.mu.Lock()
	defer s.mu.Unlock()

	nowUnix := now.Unix()
	var safeBurn float64
	if currentRemaining > 0 && resetTS > nowUnix {
		hoursToReset := float64(resetTS-nowUnix) / 3600.0
		if hoursToReset >= 1.0/60.0 {
			safeBurn = math.Round(((currentRemaining*100.0)/hoursToReset)*100) / 100
		}
	}

	pts := s.QuotaHistory[key]
	if len(pts) < 2 || currentRemaining <= 0 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	windowStart := nowUnix - 2*3600
	sprintStart := nowUnix - 30*60

	// Filter to points within the trailing 2h in the same reset cycle after any refill jump.
	var valid []QuotaPoint
	for i := range pts {
		pt := pts[i]
		if pt.TS < windowStart || pt.TS > nowUnix {
			continue
		}
		if resetTS > 0 && pt.ResetTS > 0 && abs64(pt.ResetTS-resetTS) > 120 {
			continue
		}
		if pt.Remaining+0.005 < currentRemaining {
			valid = valid[:0]
			continue
		}
		valid = append(valid, pt)
	}
	if len(valid) == 0 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	// Cycle burn rate: start from the last point of any leading flat plateau so prior idle
	// time does not dilute active consumption, falling back to the earliest valid sample.
	cycleIdx := 0
	for cycleIdx+1 < len(valid) && valid[cycleIdx+1].Remaining >= valid[cycleIdx].Remaining-0.0005 && nowUnix-valid[cycleIdx+1].TS >= 120 {
		cycleIdx++
	}
	var cycleRate float64
	if dt := nowUnix - valid[cycleIdx].TS; dt >= 120 {
		if drop := valid[cycleIdx].Remaining - currentRemaining; drop > 0.0005 {
			r := (drop * 100.0) / (float64(dt) / 3600.0)
			if r > 0.01 {
				cycleRate = r
			}
		}
	}
	// Fallback to absolute earliest valid sample if leading plateau trimming left too short a span.
	if cycleRate <= 0 && cycleIdx > 0 {
		if dt := nowUnix - valid[0].TS; dt >= 120 {
			if drop := valid[0].Remaining - currentRemaining; drop > 0.0005 {
				r := (drop * 100.0) / (float64(dt) / 3600.0)
				if r > 0.01 {
					cycleRate = r
				}
			}
		}
	}

	// Recent sprint rate (last 20-30 minutes).
	var sprintRate float64
	for i := range valid {
		if valid[i].TS >= sprintStart {
			if dt := nowUnix - valid[i].TS; dt >= 120 {
				if drop := valid[i].Remaining - currentRemaining; drop > 0.0005 {
					r := (drop * 100.0) / (float64(dt) / 3600.0)
					if r > 0.01 {
						sprintRate = r
					}
				}
			}
			break
		}
	}

	var burnPctPerHour float64
	switch {
	case sprintRate > 0.01 && cycleRate > 0.01:
		if sprintRate > cycleRate {
			burnPctPerHour = 0.70*sprintRate + 0.30*cycleRate
		} else {
			burnPctPerHour = 0.50*sprintRate + 0.50*cycleRate
		}
	case sprintRate > 0.01:
		burnPctPerHour = sprintRate
	default:
		burnPctPerHour = cycleRate
	}

	if burnPctPerHour <= 0.01 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	hoursUntilEmpty := (currentRemaining * 100.0) / burnPctPerHour
	minsUntilEmpty := int(math.Round(hoursUntilEmpty * 60.0))
	if minsUntilEmpty < 1 {
		minsUntilEmpty = 1
	}
	exhaustAtUnix := nowUnix + int64(minsUntilEmpty)*60
	exhausts := resetTS > nowUnix && hoursUntilEmpty < float64(resetTS-nowUnix)/3600.0
	var paceRatio float64
	if safeBurn > 0.01 {
		paceRatio = math.Round((burnPctPerHour/safeBurn)*100) / 100
	}
	return RunwayEstimate{
		BurnPctPerHour:      burnPctPerHour,
		HoursUntilEmpty:     hoursUntilEmpty,
		ExhaustsBeforeReset: exhausts,
		MinutesUntilEmpty:   minsUntilEmpty,
		ExhaustAtUnix:       exhaustAtUnix,
		SafeBurnPctPerHour:  safeBurn,
		PaceRatio:           paceRatio,
	}
}

// ShouldNotifyLowQuota marks low-quota alerts once per reset window.
func (s *PersistentState) ShouldNotifyLowQuota(key string, resetTS int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.LowQuotaSent == nil {
		s.LowQuotaSent = make(map[string]int64)
	}
	prev, ok := s.LowQuotaSent[key]
	if ok && (prev == resetTS || (resetTS == 0 && now.Unix()-prev < 3600)) {
		return false
	}
	if resetTS > 0 {
		s.LowQuotaSent[key] = resetTS
	} else {
		s.LowQuotaSent[key] = now.Unix()
	}
	s.dirty = true
	return true
}

// EvaluateQuotaRefill tracks when a bucket drops into low/exhausted territory and returns true
// once when that bucket recovers to healthy capacity (>= 80%).
func (s *PersistentState) EvaluateQuotaRefill(key string, remainingPct float64, warnPct int, resetTS int64, now time.Time) bool {
	if key == "" {
		return false
	}
	if warnPct <= 0 {
		warnPct = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.QuotaLowSeen == nil {
		s.QuotaLowSeen = make(map[string]int64)
	}
	if s.QuotaRefillSent == nil {
		s.QuotaRefillSent = make(map[string]int64)
	}

	lowThreshold := float64(warnPct)
	if remainingPct <= lowThreshold {
		prev, hasPrev := s.QuotaLowSeen[key]
		if resetTS > 0 {
			if !hasPrev || prev != resetTS {
				s.QuotaLowSeen[key] = resetTS
				s.dirty = true
			}
		} else if !hasPrev {
			s.QuotaLowSeen[key] = now.Unix()
			s.dirty = true
		}
		return false
	}

	if remainingPct < 80.0 {
		return false
	}

	if _, wasLow := s.QuotaLowSeen[key]; !wasLow {
		return false
	}
	delete(s.QuotaLowSeen, key)
	s.dirty = true

	prevSent, sentOK := s.QuotaRefillSent[key]
	if sentOK {
		if resetTS > 0 && prevSent == resetTS {
			return false
		}
		if resetTS == 0 && now.Unix()-prevSent < 3600 {
			return false
		}
	}
	if resetTS > 0 {
		s.QuotaRefillSent[key] = resetTS
	} else {
		s.QuotaRefillSent[key] = now.Unix()
	}
	return true
}

const accountSnapshotHeartbeatSec = 900 // 15m idle heartbeat to avoid 60s fsync churn

func cachedBucketsSemanticallyEqual(a, b []CachedBucket) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.GroupName != y.GroupName ||
			x.BucketID != y.BucketID ||
			x.DisplayName != y.DisplayName ||
			x.Description != y.Description ||
			x.Window != y.Window ||
			x.Disabled != y.Disabled ||
			x.RemainingFraction != y.RemainingFraction ||
			x.RemainingPct != y.RemainingPct {
			return false
		}
		if x.RemainingFraction >= 0.999 && y.RemainingFraction >= 0.999 {
			// Upstream slides resetTime every poll while idle at 100%.
			continue
		}
		if !sameResetWindow(x.ResetUnix, y.ResetUnix) {
			return false
		}
	}
	return true
}

// RecordAccountSnapshot persists an account's latest subscription tier, quota buckets,
// and its mapping from instID so offline instances retain identity and cached quotas.
// It marks state dirty only when semantic fields change or the 15m heartbeat elapses,
// avoiding idle 60-second SSD fsync churn.
func (s *PersistentState) RecordAccountSnapshot(instID string, snap CachedAccountState) {
	email := strings.TrimSpace(snap.Email)
	if email == "" {
		return
	}
	lower := strings.ToLower(email)

	cp := CachedAccountState{
		Email:     email,
		UserName:  snap.UserName,
		PlanName:  snap.PlanName,
		TierID:    snap.TierID,
		UpdatedAt: snap.UpdatedAt,
	}
	if len(snap.Buckets) > 0 {
		cp.Buckets = append([]CachedBucket(nil), snap.Buckets...)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.InstanceAccounts == nil {
		s.InstanceAccounts = make(map[string]string)
	}
	if s.AccountCache == nil {
		s.AccountCache = make(map[string]CachedAccountState)
	}
	instChanged := false
	if instID != "" && s.InstanceAccounts[instID] != email {
		s.InstanceAccounts[instID] = email
		instChanged = true
	}
	prev, hadPrev := s.AccountCache[lower]
	if hadPrev {
		if cp.UserName == "" {
			cp.UserName = prev.UserName
		}
		if cp.PlanName == "" {
			cp.PlanName = prev.PlanName
			if cp.TierID == "" {
				cp.TierID = prev.TierID
			}
		}
		if len(cp.Buckets) == 0 && len(prev.Buckets) > 0 {
			cp.Buckets = append([]CachedBucket(nil), prev.Buckets...)
		}
		sameMeta := prev.Email == cp.Email &&
			prev.UserName == cp.UserName &&
			prev.PlanName == cp.PlanName &&
			prev.TierID == cp.TierID
		if !instChanged && sameMeta && cachedBucketsSemanticallyEqual(prev.Buckets, cp.Buckets) {
			if cp.UpdatedAt-prev.UpdatedAt < accountSnapshotHeartbeatSec {
				return
			}
		}
	}
	s.AccountCache[lower] = cp
	s.dirty = true
}

// GetAccountSnapshot returns a cloned cached snapshot for email, rolling over any quota
// bucket whose ResetUnix has already passed relative to now.
func (s *PersistentState) GetAccountSnapshot(email string, now time.Time) (CachedAccountState, bool) {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return CachedAccountState{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.AccountCache[lower]
	if !ok {
		return CachedAccountState{}, false
	}
	return cloneAndRolloverCachedAccount(snap, now.Unix()), true
}

// AllAccountSnapshots returns a copy of all cached account snapshots with reset rollover applied.
func (s *PersistentState) AllAccountSnapshots(now time.Time) map[string]CachedAccountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowUnix := now.Unix()
	out := make(map[string]CachedAccountState, len(s.AccountCache))
	for k, v := range s.AccountCache {
		out[k] = cloneAndRolloverCachedAccount(v, nowUnix)
	}
	return out
}

// LastInstanceAccount returns the last known Google account email associated with instID.
func (s *PersistentState) LastInstanceAccount(instID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.InstanceAccounts[instID]
}

// LastHostAppVersion returns the last observed official Antigravity bundle version.
func (s *PersistentState) LastHostAppVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.HostAppVersion
}

// NoteHostAppVersion records the installed Antigravity version and the set of isolated
// profiles that are running right now. When the version differs from the previous poll,
// it preserves the previous running set as the post-update resume candidates and reports
// (changed=true, previousVersion). The very first observation only seeds the baseline.
func (s *PersistentState) NoteHostAppVersion(version string, runningProfiles []string, now time.Time) (changed bool, previous string) {
	version = strings.TrimSpace(version)
	if version == "" {
		return false, ""
	}
	nextSnapshot := normalizeInstanceIDs(runningProfiles)

	s.mu.Lock()
	defer s.mu.Unlock()

	previous = s.HostAppVersion
	changed = previous != "" && previous != version

	if changed {
		// The poll that observes the new version runs after the updater killed all
		// profile windows, so `nextSnapshot` is usually empty. Keep the pre-update set.
		s.VersionUpdateFrom = previous
		s.VersionUpdateTo = version
		s.VersionUpdateAt = now.Unix()
		s.VersionUpdateAckAt = 0
		s.VersionUpdateResume = append([]string(nil), s.ProfileSnapshot...)
		s.dirty = true
	}

	if previous != version {
		s.HostAppVersion = version
		s.HostAppVersionAt = now.Unix()
		s.dirty = true
	}

	if !changed && !sameInstanceIDs(s.ProfileSnapshot, nextSnapshot) {
		s.ProfileSnapshot = nextSnapshot
		s.ProfileSnapshotAt = now.Unix()
		s.dirty = true
	}
	return changed, previous
}

// VersionUpdate describes the most recent detected Antigravity auto-update.
type VersionUpdate struct {
	From             string   `json:"from,omitempty"`
	To               string   `json:"to,omitempty"`
	DetectedAt       int64    `json:"detectedAt,omitempty"`
	AckedAt          int64    `json:"ackedAt,omitempty"`
	ResumeCandidates []string `json:"resumeCandidates,omitempty"`
}

// VersionUpdate returns the last detected client update. The second return value is
// false when no update has been observed yet.
func (s *PersistentState) VersionUpdate() (VersionUpdate, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VersionUpdateAt == 0 || s.VersionUpdateTo == "" {
		return VersionUpdate{}, false
	}
	return VersionUpdate{
		From:             s.VersionUpdateFrom,
		To:               s.VersionUpdateTo,
		DetectedAt:       s.VersionUpdateAt,
		AckedAt:          s.VersionUpdateAckAt,
		ResumeCandidates: append([]string(nil), s.VersionUpdateResume...),
	}, true
}

// AckVersionUpdate marks the detected update as handled so the dashboard stops offering
// the resume/sync banner. The resume candidate list is cleared as well.
func (s *PersistentState) AckVersionUpdate(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VersionUpdateAt == 0 {
		return
	}
	s.VersionUpdateAckAt = now.Unix()
	s.VersionUpdateResume = nil
	s.dirty = true
}

func normalizeInstanceIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func isSortedUniqueIDs(ids []string) bool {
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			return false
		}
	}
	return true
}

func sameInstanceIDs(a, b []string) bool {
	if len(a) == len(b) && isSortedUniqueIDs(a) && isSortedUniqueIDs(b) {
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	na, nb := normalizeInstanceIDs(a), normalizeInstanceIDs(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

// BucketTrendPct returns a chronologically ordered slice of downsampled remaining % points (0..100) for bucketKey.
func (s *PersistentState) BucketTrendPct(bucketKey string, maxPoints int) []float64 {
	if maxPoints <= 0 {
		maxPoints = 24
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pts := s.QuotaHistory[bucketKey]
	if len(pts) == 0 {
		return nil
	}
	sampled := downsampleQuotaPoints(pts, maxPoints)
	out := make([]float64, 0, len(sampled))
	for _, pt := range sampled {
		pct := pt.Remaining * 100.0
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
		out = append(out, float64(int(pct*10+0.5))/10.0)
	}
	return out
}

// QuotaSeries returns downsampled historical quota samples grouped by bucket key (optionally filtered by prefix).
func (s *PersistentState) QuotaSeries(prefix string, maxPoints int) map[string][]QuotaPoint {
	if maxPoints <= 0 {
		maxPoints = 72
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]QuotaPoint)
	for k, pts := range s.QuotaHistory {
		if prefix != "" && !strings.HasPrefix(k, prefix) {
			continue
		}
		if len(pts) == 0 {
			continue
		}
		out[k] = downsampleQuotaPoints(pts, maxPoints)
	}
	return out
}

func downsampleQuotaPoints(pts []QuotaPoint, maxPoints int) []QuotaPoint {
	if len(pts) <= maxPoints || maxPoints < 2 {
		cp := make([]QuotaPoint, len(pts))
		copy(cp, pts)
		return cp
	}
	out := make([]QuotaPoint, 0, maxPoints)
	lastIdx := len(pts) - 1
	for i := 0; i < maxPoints; i++ {
		idx := i * lastIdx / (maxPoints - 1)
		out = append(out, pts[idx])
	}
	return out
}

// SetColabHidden records whether a non-OAuth (colab-safe) Colab account was hidden by the user.
func (s *PersistentState) SetColabHidden(email string, hidden bool) {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.HiddenColabAccounts == nil {
		s.HiddenColabAccounts = make(map[string]bool)
	}
	if hidden {
		if !s.HiddenColabAccounts[lower] {
			s.HiddenColabAccounts[lower] = true
			s.dirty = true
		}
	} else {
		if s.HiddenColabAccounts[lower] {
			delete(s.HiddenColabAccounts, lower)
			s.dirty = true
		}
	}
}

// IsColabHidden reports whether email was marked hidden from the Colab pool.
func (s *PersistentState) IsColabHidden(email string) bool {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.HiddenColabAccounts[lower]
}

func cloneAndRolloverCachedAccount(src CachedAccountState, nowUnix int64) CachedAccountState {
	dst := src
	if len(src.Buckets) > 0 {
		dst.Buckets = make([]CachedBucket, len(src.Buckets))
		for i, b := range src.Buckets {
			if b.ResetUnix > 0 && nowUnix >= b.ResetUnix {
				b.RemainingFraction = 1.0
				b.RemainingPct = 100.0
				b.ResetTime = ""
				b.ResetUnix = 0
			}
			dst.Buckets[i] = b
		}
	}
	return dst
}

// IsDirty reports whether in-memory state has unsaved changes.
func (s *PersistentState) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// SaveIfDirty persists state atomically only when in-memory state changed since the last Save.
func (s *PersistentState) SaveIfDirty() error {
	return s.save(true)
}

// Save persists state atomically using compact JSON.
// Serialization happens under s.mu while file I/O is serialized under s.saveMu,
// preventing concurrent map iteration/write panics and out-of-order file writes.
func (s *PersistentState) Save() error {
	return s.save(false)
}

func (s *PersistentState) save(onlyIfDirty bool) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	if onlyIfDirty && !s.dirty {
		s.mu.Unlock()
		return nil
	}
	raw, path, err := s.marshalLocked()
	if err == nil {
		s.dirty = false
	}
	s.mu.Unlock()
	if err != nil || path == "" {
		return err
	}
	if err := WriteBytesAtomic(path, raw, 0o600); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *PersistentState) marshalLocked() ([]byte, string, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, s.path, err
	}
	raw = append(raw, '\n')
	return raw, s.path, nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
