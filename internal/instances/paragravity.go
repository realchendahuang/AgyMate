package instances

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/realchendahuang/AgyMate/internal/config"
)

var (
	// ErrReadOnlyLifecycle prevents lifecycle mutations on main or ide.
	ErrReadOnlyLifecycle = errors.New("默认客户端 (main) 与 IDE 客户端受保护，禁止执行启停、修复或删除操作")
	validProfileNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	secretKeyRe          = regexp.MustCompile(`(?i)key|token|secret|password|credential|auth|signature|private`)
	secretArgFlagRe      = regexp.MustCompile(`(?i)(--?(?:api[-_]?key|token|secret|password|auth(?:[-_]?token)?)=)([^\s]+)`)
	secretURLParamRe     = regexp.MustCompile(`(?i)([?&](?:api[-_]?key|key|token|access_token|secret|password|auth)=)([^&\s]+)`)

	profileLocksMu sync.Mutex
	profileLocks   = make(map[string]*sync.Mutex)
)

func lockProfile(name string) func() {
	profileLocksMu.Lock()
	mu, ok := profileLocks[name]
	if !ok {
		mu = &sync.Mutex{}
		profileLocks[name] = mu
	}
	profileLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// ProfileMeta mirrors ~/.antigravity-profiles/<name>/profile.json.
type ProfileMeta struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	SymlinkPolicy  string `json:"symlink_policy"`
	InheritedFrom  string `json:"inherited_from,omitempty"`
	CreatedAt      string `json:"created_at"`
	Version        int    `json:"version"`
	LastAppVersion string `json:"last_app_version,omitempty"`
}

// AccountInfo describes extracted Google OAuth metadata inside an isolated profile.
type AccountInfo struct {
	Email           string `json:"email"`
	TokenExp        string `json:"tokenExp"`
	HasToken        bool   `json:"hasToken"`
	HasRefreshToken bool   `json:"hasRefreshToken"`
}

const (
	// SymlinkPolicyFull links shell configs, workspaces, dev toolchains, CLI configs,
	// and safe macOS Library SDK subdirs (never .gemini root or Library/Keychains).
	SymlinkPolicyFull = "full"
	// SymlinkPolicyMinimal links only shell rc files, git configs, and basic user folders.
	SymlinkPolicyMinimal = "minimal"
	// SymlinkPolicyNone creates no host home symlinks.
	SymlinkPolicyNone = "none"
)

// HealOptions configures sandbox profile healing and link synchronization.
type HealOptions struct {
	// Force purges ephemeral rendering caches even if the app version did not change (stopped profiles only).
	Force bool `json:"force,omitempty"`
	// UpgradePolicy, when non-empty ("full" | "minimal" | "none"), updates profile.json's
	// symlink_policy to this value before syncing home symlinks.
	UpgradePolicy string `json:"upgradePolicy,omitempty"`
	// MigrateShadowed replaces isolated real directories/files that shadow expected host
	// symlinks: empty dirs are replaced directly; non-empty dirs/files are atomically
	// moved to <profileDir>/migrated-backup/<timestamp>/ before linking to host.
	// Never touches .gemini root or Library/Keychains.
	MigrateShadowed bool `json:"migrateShadowed,omitempty"`
	// SkipGeminiSync skips synchronizing shared .gemini/config assets (GEMINI.md, AGENTS.md, skills).
	SkipGeminiSync bool `json:"skipGeminiSync,omitempty"`
}

// HealReport summarizes repairs performed on a profile.
type HealReport struct {
	Profile            string   `json:"profile"`
	SkippedRunning     bool     `json:"skippedRunning"`
	LocksCleaned       []string `json:"locksCleaned,omitempty"`
	VersionChanged     bool     `json:"versionChanged"`
	OldVersion         string   `json:"oldVersion,omitempty"`
	NewVersion         string   `json:"newVersion,omitempty"`
	CachesPurged       []string `json:"cachesPurged,omitempty"`
	SymlinksRepaired   []string `json:"symlinksRepaired,omitempty"`
	SymlinksRemoved    []string `json:"symlinksRemoved,omitempty"`
	SymlinksMigrated   []string `json:"symlinksMigrated,omitempty"`
	ShellBridgeUpdated []string `json:"shellBridgeUpdated,omitempty"`
	BackupDir          string   `json:"backupDir,omitempty"`
	PolicyBefore       string   `json:"policyBefore,omitempty"`
	PolicyAfter        string   `json:"policyAfter,omitempty"`
	PolicyUpgraded     bool     `json:"policyUpgraded,omitempty"`
	GeminiSynced       []string `json:"geminiSynced,omitempty"`
	UpdaterSuppressed  bool     `json:"updaterSuppressed"`
	AppVersion         string   `json:"appVersion,omitempty"`
	NeedsRestart       bool     `json:"needsRestart,omitempty"`
}

// CreateProfileOpts configures creation of a new isolated Antigravity profile.
type CreateProfileOpts struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	LinksPolicy   string `json:"linksPolicy"` // full | minimal | none
	InheritFrom   string `json:"inheritFrom"` // "" | "host" | <profile>
	InheritMCP    bool   `json:"inheritMcp"`
	Launch        bool   `json:"launch"`
	WorkspacePath string `json:"workspacePath"`
}

var (
	linkItemsMinimal = []string{
		".zshrc", ".zprofile",
		".gitconfig", ".gitignore_global",
		"Desktop", "Documents", "Downloads", "Projects", "Developer",
	}
	linkItemsFull = []string{
		// Shell & Git (.zshenv/.bashrc/.bash_profile/.profile are managed as HOME-restoring bridges on Unix)
		".zshrc", ".zprofile",
		".gitconfig", ".gitignore_global",
		// Common user folders & code workspaces
		"Desktop", "Documents", "Downloads", "Projects", "Developer",
		"Code", "Workspace", "Workspaces",
		// Core credentials, XDG & tooling dirs
		".ssh", ".gnupg", ".netrc",
		".config", ".local", ".cache",
		// Node / JS / Bun / Package managers
		".npmrc", ".yarnrc", ".npm", ".npm-global", ".yarn",
		".bun", ".nvm", ".fnm", ".pnpm-store",
		// Languages & SDKs (Go / Rust / Python / Ruby / Java / Android / .NET)
		"go",
		".cargo", ".rustup",
		".pyenv", ".uv", ".pip", ".rye",
		".rbenv", ".bundle",
		".gradle", ".m2", ".android",
		".dotnet", ".nuget",
		".sdkman", ".asdf", ".mise",
		// Cloud / Containers / Local VMs
		".docker", ".kube", ".aws",
		".orbstack", ".lima", ".colima",
		// Local AI & CLI companion tools (linked only when present on host)
		".agents", ".pi", ".cua-driver", ".ego-browser", ".magpie",
		".claude", ".claude.json", ".codex", ".copilot",
		".dsh", ".grok", ".lark-cli", ".opencli",
		".minimax", ".mavis", ".factory",
	}
	// Safe macOS Library SDK subdirectories (never Library root, Keychains,
	// Application Support, Caches, Logs, or Preferences).
	linkDarwinLibrarySubdirs = []string{
		"Library/Android",
		"Library/Python",
		"Library/Java",
		"Library/pnpm",
	}
	geminiSharedConfigFiles = []string{
		"GEMINI.md",
		"AGENTS.md",
	}
	ephemeralCacheDirs = []string{
		"Code Cache",
		"GPUCache",
		"DawnGraphiteCache",
		"DawnWebGPUCache",
		"GraphiteDawnCache",
		"Cache",
	}
)

// ValidateProfileName checks name safety and rejects reserved slots (main, ide, all, custom).
func ValidateProfileName(name string) error {
	if name == "main" || name == "ide" {
		return ErrReadOnlyLifecycle
	}
	if name == "all" || name == "custom" {
		return fmt.Errorf("保留实例名称 %q 不可用于隔离沙盒", name)
	}
	if !validProfileNameRe.MatchString(name) {
		return fmt.Errorf("实例名称 %q 格式无效（需以字母或数字开头，仅允许字母、数字、点、下划线或连字符，长度不超过 64）", name)
	}
	return nil
}

// ExtractAccountInfo reads google_accounts.json and Antigravity standalone OAuth token
// files (jetski-standalone-oauth-token-unified on v2.41+ and legacy
// jetski-standalone-oauth-token), supporting both JSON (with persistent refresh_token)
// and legacy JWT formats.
func ExtractAccountInfo(profileDir string) AccountInfo {
	return extractAccountFromGeminiRoot(filepath.Join(profileDir, "home", ".gemini"))
}

func selectStandaloneOAuthTokenPath(geminiDir string) string {
	unifiedPath := filepath.Join(geminiDir, "jetski-standalone-oauth-token-unified")
	legacyPath := filepath.Join(geminiDir, "jetski-standalone-oauth-token")

	uInfo, uErr := os.Stat(unifiedPath)
	lInfo, lErr := os.Stat(legacyPath)
	uOK := uErr == nil && !uInfo.IsDir() && uInfo.Size() > 0
	lOK := lErr == nil && !lInfo.IsDir() && lInfo.Size() > 0

	switch {
	case uOK && lOK:
		// When Antigravity v2.41+ unified session marker exists, always prefer the unified token.
		if _, err := os.Stat(filepath.Join(geminiDir, "antigravity-unified-session")); err == nil {
			return unifiedPath
		}
		if lInfo.ModTime().After(uInfo.ModTime()) {
			return legacyPath
		}
		return unifiedPath
	case uOK:
		return unifiedPath
	case lOK:
		return legacyPath
	default:
		return legacyPath
	}
}

func extractAccountFromGeminiRoot(geminiDir string) AccountInfo {
	var info AccountInfo
	if !dirExists(geminiDir) {
		return info
	}

	if raw, err := os.ReadFile(filepath.Join(geminiDir, "google_accounts.json")); err == nil {
		var acc struct {
			Active string `json:"active"`
		}
		if json.Unmarshal(raw, &acc) == nil && acc.Active != "" {
			info.Email = acc.Active
		}
	}

	tokPath := selectStandaloneOAuthTokenPath(geminiDir)
	rawBytes, err := os.ReadFile(tokPath)
	if err != nil {
		return info
	}
	tokRaw := strings.TrimSpace(string(rawBytes))
	if tokRaw == "" {
		return info
	}
	info.HasToken = true

	var tokJSON struct {
		IDTokenEmail string `json:"id_token_email"`
		Token        struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			Expiry       string `json:"expiry"`
			ExpiresAt    string `json:"expires_at"`
		} `json:"token"`
	}
	if json.Unmarshal([]byte(tokRaw), &tokJSON) == nil && (tokJSON.IDTokenEmail != "" || tokJSON.Token.RefreshToken != "" || tokJSON.Token.AccessToken != "") {
		if tokJSON.IDTokenEmail != "" {
			info.Email = tokJSON.IDTokenEmail
		}
		if tokJSON.Token.RefreshToken != "" {
			info.HasRefreshToken = true
		}
		if tokJSON.Token.Expiry != "" {
			info.TokenExp = tokJSON.Token.Expiry
		} else if tokJSON.Token.ExpiresAt != "" {
			info.TokenExp = tokJSON.Token.ExpiresAt
		}
		return info
	}

	// Legacy pure JWT fallback
	if claims := decodeJWTPayload(tokRaw); len(claims) > 0 {
		if info.Email == "" {
			if em, ok := claims["email"].(string); ok {
				info.Email = em
			}
		}
		if exp, ok := claims["exp"].(float64); ok && exp > 0 {
			info.TokenExp = time.Unix(int64(exp), 0).Format(time.RFC3339)
		}
	}
	return info
}

type fileSig struct {
	exists    bool
	mtimeNano int64
	size      int64
}

func statFileSig(path string) fileSig {
	if strings.TrimSpace(path) == "" {
		return fileSig{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:    true,
		mtimeNano: info.ModTime().UnixNano(),
		size:      info.Size(),
	}
}

type emailCacheKey struct {
	appStorage fileSig
	vscdb      fileSig
	vscdbWAL   fileSig
}

type emailCacheEntry struct {
	key   emailCacheKey
	email string
}

type appVersionCacheEntry struct {
	sig     fileSig
	version string
}

var (
	emailCacheMu  sync.Mutex
	emailCache    = make(map[string]emailCacheEntry)
	appVerCacheMu sync.Mutex
	appVerCache   = make(map[string]appVersionCacheEntry)
)

// extractEmailFromUserDataDir inspects an Antigravity user-data-dir for cached login email
// via app_storage.json or read-only User/globalStorage/state.vscdb.
func extractEmailFromUserDataDir(userDataDir string) string {
	if strings.TrimSpace(userDataDir) == "" {
		return ""
	}
	cleanDir := filepath.Clean(userDataDir)
	appStoragePath := filepath.Join(cleanDir, "app_storage.json")
	vscdbPath := filepath.Join(cleanDir, "User", "globalStorage", "state.vscdb")
	cacheKey := emailCacheKey{
		appStorage: statFileSig(appStoragePath),
		vscdb:      statFileSig(vscdbPath),
		vscdbWAL:   statFileSig(vscdbPath + "-wal"),
	}
	emailCacheMu.Lock()
	if ent, ok := emailCache[cleanDir]; ok && ent.key == cacheKey {
		emailCacheMu.Unlock()
		return ent.email
	}
	emailCacheMu.Unlock()

	email := extractEmailFromUserDataDirUncached(appStoragePath, vscdbPath, cacheKey)
	emailCacheMu.Lock()
	emailCache[cleanDir] = emailCacheEntry{key: cacheKey, email: email}
	emailCacheMu.Unlock()
	return email
}

func extractEmailFromUserDataDirUncached(appStoragePath, vscdbPath string, sigs emailCacheKey) string {
	if sigs.appStorage.exists {
		if raw, err := os.ReadFile(appStoragePath); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				if email := pickLoginEmailFromMap(m); email != "" {
					return email
				}
			}
		}
	}

	if !sigs.vscdb.exists {
		return ""
	}
	uriPath := filepath.ToSlash(vscdbPath)
	if len(uriPath) >= 2 && uriPath[1] == ':' {
		uriPath = "/" + uriPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)",
	}
	con, err := sql.Open("sqlite", u.String())
	if err != nil {
		return ""
	}
	defer con.Close()

	rows, err := con.Query(`SELECT value FROM ItemTable WHERE key = 'google.google-antigravity' LIMIT 1`)
	if err != nil {
		return ""
	}
	defer rows.Close()

	if rows.Next() {
		var val string
		if rows.Scan(&val) == nil && val != "" {
			var outer map[string]any
			if json.Unmarshal([]byte(val), &outer) == nil {
				if sub, ok := outer["antigravity-storage"].(map[string]any); ok {
					if email := pickLoginEmailFromMap(sub); email != "" {
						return email
					}
				} else if subStr, ok := outer["antigravity-storage"].(string); ok && subStr != "" {
					var subMap map[string]any
					if json.Unmarshal([]byte(subStr), &subMap) == nil {
						if email := pickLoginEmailFromMap(subMap); email != "" {
							return email
						}
					}
				}
				if email := pickLoginEmailFromMap(outer); email != "" {
					return email
				}
			}
		}
	}
	return ""
}

func pickLoginEmailFromMap(m map[string]any) string {
	if m == nil {
		return ""
	}
	for _, key := range []string{"agy.onboarding.lastLoginUsername", "jetski.onboarding.lastLoginUsername"} {
		if v, ok := m[key].(string); ok {
			trimmed := strings.TrimSpace(v)
			if strings.Contains(trimmed, "@") {
				return trimmed
			}
		}
	}
	return ""
}

func decodeJWTPayload(jwtStr string) map[string]any {
	parts := strings.Split(strings.TrimSpace(jwtStr), ".")
	if len(parts) < 2 {
		return nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil
		}
	}
	var out map[string]any
	if json.Unmarshal(decoded, &out) != nil {
		return nil
	}
	return out
}

func readProfileMeta(profileDir string) ProfileMeta {
	var meta ProfileMeta
	raw, err := os.ReadFile(filepath.Join(profileDir, "profile.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	if meta.SymlinkPolicy == "" {
		meta.SymlinkPolicy = "full"
	}
	return meta
}

func writeProfileMeta(profileDir string, meta ProfileMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(profileDir, "profile.json"), raw, 0o600)
}

// ReadAppBundleVersion reads CFBundleShortVersionString from an app's Info.plist via PlistBuddy on macOS.
func ReadAppBundleVersion(appPath string) string {
	if runtime.GOOS != "darwin" || appPath == "" {
		return ""
	}
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	sig := statFileSig(plist)
	if !sig.exists {
		return ""
	}
	appVerCacheMu.Lock()
	if ent, ok := appVerCache[plist]; ok && ent.sig == sig {
		appVerCacheMu.Unlock()
		return ent.version
	}
	appVerCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Print :CFBundleShortVersionString", plist).Output()
	if err != nil {
		return ""
	}
	ver := strings.TrimSpace(string(out))
	appVerCacheMu.Lock()
	appVerCache[plist] = appVersionCacheEntry{sig: sig, version: ver}
	appVerCacheMu.Unlock()
	return ver
}

// ResolveHostHome returns the host user's real home directory.
// When running inside an AgyMate isolated sandbox shell (HOME=<host>/.antigravity-profiles/<name>/home),
// it resolves back to the host home via AGYMATE_HOST_HOME, REAL_HOME, or the parent profile layout.
// When HOME points to a normal home directory or an unrelated temp dir (such as unit tests using
// t.Setenv("HOME", t.TempDir())), it returns os.UserHomeDir() untouched.
func ResolveHostHome() string {
	home, _ := os.UserHomeDir()
	return resolveHostHomeFrom(home, os.Getenv("AGYMATE_HOST_HOME"), os.Getenv("REAL_HOME"))
}

func resolveHostHomeFrom(curHome, agyHostHome, realHomeEnv string) string {
	curHome = strings.TrimSpace(curHome)
	if curHome == "" {
		for _, cand := range []string{agyHostHome, realHomeEnv} {
			cand = strings.TrimSpace(cand)
			if cand != "" && !isSandboxProfileHome(cand) {
				return filepath.Clean(cand)
			}
		}
		return ""
	}
	cleanCur := filepath.Clean(curHome)
	if !isSandboxProfileHome(cleanCur) {
		return cleanCur
	}
	for _, cand := range []string{agyHostHome, realHomeEnv} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		cleanCand := filepath.Clean(cand)
		if cleanCand != cleanCur && !isSandboxProfileHome(cleanCand) && dirExists(cleanCand) {
			return cleanCand
		}
	}
	// Layout: <hostHome>/.antigravity-profiles/<name>/home -> walk up 3 levels.
	return filepath.Dir(filepath.Dir(filepath.Dir(cleanCur)))
}

func isSandboxProfileHome(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	clean := filepath.Clean(p)
	if !strings.EqualFold(filepath.Base(clean), "home") {
		return false
	}
	profileDir := filepath.Dir(clean)
	profilesRoot := filepath.Dir(profileDir)
	return strings.EqualFold(filepath.Base(profilesRoot), ".antigravity-profiles") &&
		filepath.Base(profileDir) != "" &&
		filepath.Base(profileDir) != "." &&
		filepath.Base(profileDir) != string(filepath.Separator)
}

func isValidSymlinkPolicy(policy string) bool {
	switch policy {
	case SymlinkPolicyFull, SymlinkPolicyMinimal, SymlinkPolicyNone:
		return true
	default:
		return false
	}
}

// isForbiddenSyncItem enforces hard isolation boundaries:
// .gemini root, .antigravity-profiles, data, Library root, Library/Keychains,
// and stateful macOS Library app directories must never be symlinked to host.
func isForbiddenSyncItem(rel string) bool {
	norm := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	if norm == "" || norm == "." || norm == ".." || strings.HasPrefix(norm, "/") || strings.HasPrefix(norm, "../") {
		return true
	}
	low := strings.ToLower(norm)
	switch low {
	case ".gemini", ".antigravity-profiles", "data", "library":
		return true
	}
	for _, prefix := range []string{
		".gemini/",
		".antigravity-profiles/",
		"data/",
		"library/keychains",
		"library/application support",
		"library/caches",
		"library/logs",
		"library/preferences",
		"library/cookies",
		"library/httpstorages",
		"library/containers",
		"library/group containers",
	} {
		if low == prefix || strings.HasPrefix(low, strings.TrimSuffix(prefix, "/")+"/") {
			return true
		}
	}
	return false
}

func linkItemsForPolicy(policy, goos string) []string {
	switch policy {
	case SymlinkPolicyNone:
		return nil
	case SymlinkPolicyMinimal:
		out := make([]string, len(linkItemsMinimal))
		copy(out, linkItemsMinimal)
		return out
	default:
		n := len(linkItemsFull)
		if goos == "darwin" {
			n += len(linkDarwinLibrarySubdirs)
		}
		out := make([]string, 0, n)
		out = append(out, linkItemsFull...)
		if goos == "darwin" {
			out = append(out, linkDarwinLibrarySubdirs...)
		}
		return out
	}
}

type backupSession struct {
	profileDir string
	timestamp  string
	root       string
}

func newBackupSession(profileDir string) *backupSession {
	if strings.TrimSpace(profileDir) == "" {
		return nil
	}
	return &backupSession{
		profileDir: profileDir,
		timestamp:  time.Now().Format("20060102-150405"),
	}
}

func (b *backupSession) ensureRoot() (string, error) {
	if b == nil {
		return "", errors.New("backup session not initialized")
	}
	if b.root != "" {
		return b.root, nil
	}
	base := filepath.Join(b.profileDir, "migrated-backup", b.timestamp)
	cand := base
	for i := 2; pathExistsOrSymlink(cand); i++ {
		cand = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.MkdirAll(cand, 0o700); err != nil {
		return "", err
	}
	b.root = cand
	return b.root, nil
}

func pathExistsOrSymlink(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// moveToBackup atomically moves dst into backupRoot/<relPath> (same filesystem rename,
// preserving inodes/open file descriptors on running profiles), falling back to a safe
// non-following recursive copy+remove only on cross-device moves.
func moveToBackup(dst, relPath string, backup *backupSession) (string, error) {
	root, err := backup.ensureRoot()
	if err != nil {
		return "", err
	}
	backupDst := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(backupDst), 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(dst, backupDst); err == nil {
		return backupDst, nil
	}
	if err := copyPathPreserveLinks(dst, backupDst); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dst); err != nil {
		return backupDst, err
	}
	return backupDst, nil
}

func copyPathPreserveLinks(src, dst string) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if linfo.IsDir() {
		if err := os.MkdirAll(dst, linfo.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, ent := range entries {
			if err := copyPathPreserveLinks(filepath.Join(src, ent.Name()), filepath.Join(dst, ent.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, linfo.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// HealProfile repairs stale locks, broken home symlinks, obsolete caches, and auto-update flags.
func HealProfile(cfg config.Config, name string, force bool) (HealReport, error) {
	return HealProfileWithOptions(cfg, name, HealOptions{Force: force})
}

// UpgradeProfileLinks upgrades an isolated profile's symlink_policy to "full",
// safely migrating shadowed real directories (with backup) and syncing shared
// .gemini/config assets without interrupting running instances.
func UpgradeProfileLinks(cfg config.Config, name string) (HealReport, error) {
	return HealProfileWithOptions(cfg, name, HealOptions{
		UpgradePolicy:   SymlinkPolicyFull,
		MigrateShadowed: true,
	})
}

// HealProfileWithOptions repairs an isolated profile with fine-grained control over
// symlink policy upgrade, safe shadowed directory migration, and cache purging.
func HealProfileWithOptions(cfg config.Config, name string, opts HealOptions) (HealReport, error) {
	if err := ValidateProfileName(name); err != nil {
		return HealReport{}, err
	}
	unlock := lockProfile(name)
	defer unlock()
	return healProfileUnlocked(cfg, name, opts, processLister())
}

func healProfileUnlocked(cfg config.Config, name string, opts HealOptions, procs []procEntry) (HealReport, error) {
	profileDir := filepath.Join(config.ExpandPath(cfg.Paths.ProfilesDir), name)
	if !dirExists(profileDir) {
		return HealReport{}, fmt.Errorf("未找到隔离实例 %q (%s)", name, profileDir)
	}
	defer invalidateProfileInspectCache(profileDir)
	if opts.UpgradePolicy != "" && !isValidSymlinkPolicy(opts.UpgradePolicy) {
		return HealReport{}, fmt.Errorf("无效的符号链接策略 %q（可选: full / minimal / none）", opts.UpgradePolicy)
	}

	report := HealReport{Profile: name}
	homeDir := filepath.Join(profileDir, "home")
	dataDir := filepath.Join(profileDir, "data")
	running := findProfilePID(profileDir, dataDir, procs) > 0

	// Always safe to repair/upgrade home symlinks and sync shared .gemini/config assets
	// without touching data/ locks or killing running processes.
	realHome := ResolveHostHome()
	meta := readProfileMeta(profileDir)
	metaDirty := false
	if meta.Name == "" {
		meta.Name = name
		metaDirty = true
	}
	if meta.Version == 0 {
		meta.Version = 1
		metaDirty = true
	}
	if !running && strings.TrimSpace(meta.CreatedAt) == "" {
		meta.CreatedAt = time.Now().Format(time.RFC3339)
		metaDirty = true
	}
	report.PolicyBefore = meta.SymlinkPolicy
	report.PolicyAfter = meta.SymlinkPolicy

	if opts.UpgradePolicy != "" && opts.UpgradePolicy != meta.SymlinkPolicy {
		meta.SymlinkPolicy = opts.UpgradePolicy
		metaDirty = true
		report.PolicyAfter = meta.SymlinkPolicy
		report.PolicyUpgraded = true
	}
	if metaDirty {
		if err := writeProfileMeta(profileDir, meta); err != nil {
			return HealReport{}, fmt.Errorf("更新实例元数据失败: %w", err)
		}
	}

	backup := newBackupSession(profileDir)
	repaired, removed, migrated := healHomeSymlinksWithOptions(
		realHome, homeDir, meta.SymlinkPolicy, runtime.GOOS, opts.MigrateShadowed, backup,
	)
	bridgeUpdated, bridgeMigrated := syncShellHomeBridge(
		realHome, homeDir, meta.SymlinkPolicy, runtime.GOOS, opts.MigrateShadowed, backup,
	)
	if len(bridgeMigrated) > 0 {
		migrated = append(migrated, bridgeMigrated...)
	}
	report.SymlinksRepaired = repaired
	report.SymlinksRemoved = removed
	report.SymlinksMigrated = migrated
	report.ShellBridgeUpdated = bridgeUpdated

	if !opts.SkipGeminiSync && meta.SymlinkPolicy != SymlinkPolicyNone {
		report.GeminiSynced = syncSharedGeminiConfig(realHome, homeDir, opts.MigrateShadowed, backup)
	}
	if backup != nil && backup.root != "" {
		report.BackupDir = backup.root
	}

	if running {
		report.SkippedRunning = true
		curVer := ReadAppBundleVersion(config.ExpandPath(cfg.Paths.MainAppPath))
		report.AppVersion = curVer
		// LastAppVersion only advances on a clean stopped heal. If it lags the installed
		// bundle, the window is still executing the pre-update binary and must be
		// gracefully restarted before old caches can be purged.
		report.NeedsRestart = curVer != "" && !sameAppVersion(meta.LastAppVersion, curVer)
		return report, nil
	}

	// Clean stale locks
	for _, lockName := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie", "DevToolsActivePort"} {
		lp := filepath.Join(dataDir, lockName)
		if _, err := os.Lstat(lp); err == nil {
			if os.Remove(lp) == nil {
				report.LocksCleaned = append(report.LocksCleaned, lockName)
			}
		}
	}
	runPID := filepath.Join(profileDir, "run.pid")
	if _, err := os.Lstat(runPID); err == nil {
		if os.Remove(runPID) == nil {
			report.LocksCleaned = append(report.LocksCleaned, "run.pid")
		}
	}

	curVer := ReadAppBundleVersion(config.ExpandPath(cfg.Paths.MainAppPath))
	report.AppVersion = curVer
	report.OldVersion = meta.LastAppVersion
	report.NewVersion = curVer
	report.VersionChanged = curVer != "" && !sameAppVersion(meta.LastAppVersion, curVer)

	if (report.VersionChanged || opts.Force) && dirExists(dataDir) {
		for _, cdir := range ephemeralCacheDirs {
			full := filepath.Join(dataDir, cdir)
			if dirExists(full) {
				if os.RemoveAll(full) == nil {
					report.CachesPurged = append(report.CachesPurged, cdir)
				}
			}
		}
	}
	if curVer != "" && !sameAppVersion(meta.LastAppVersion, curVer) {
		meta.LastAppVersion = curVer
		metaDirty = true
	}
	if metaDirty {
		if err := writeProfileMeta(profileDir, meta); err != nil {
			return report, fmt.Errorf("记录实例版本失败: %w", err)
		}
	}

	report.UpdaterSuppressed = suppressSandboxAutoupdate(dataDir)
	hardenProfilePerms(profileDir)
	return report, nil
}

func healHomeSymlinks(realHome, profileHome, policy string) (repaired []string, removed []string) {
	rep, rem, _ := healHomeSymlinksWithOptions(realHome, profileHome, policy, runtime.GOOS, false, nil)
	return rep, rem
}

func healHomeSymlinksWithOptions(realHome, profileHome, policy, goos string, migrateShadowed bool, backup *backupSession) (repaired []string, removed []string, migrated []string) {
	if realHome == "" || !dirExists(profileHome) {
		return nil, nil, nil
	}
	desiredBridge := make(map[string]bool)
	if policy != SymlinkPolicyNone {
		for _, b := range shellBridgeItemsForHost(realHome, goos) {
			desiredBridge[b] = true
		}
	}
	// 1. Repair or remove broken symlinks in profileHome root.
	entries, err := os.ReadDir(profileHome)
	if err == nil {
		for _, ent := range entries {
			if isForbiddenSyncItem(ent.Name()) || desiredBridge[ent.Name()] {
				continue
			}
			dst := filepath.Join(profileHome, ent.Name())
			linfo, err := os.Lstat(dst)
			if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if target, rerr := os.Readlink(dst); rerr == nil && isTCCProtectedSymlink(ent.Name(), target) {
				continue
			}
			if _, err := os.Stat(dst); err == nil {
				continue
			}
			// Broken symlink! Remove it, and recreate if realHome has the item.
			_ = os.Remove(dst)
			src := filepath.Join(realHome, ent.Name())
			if isTCCProtectedSymlink(ent.Name(), src) {
				if createLink(src, dst) {
					repaired = append(repaired, ent.Name())
					continue
				}
			} else if _, err := os.Stat(src); err == nil {
				if createLink(src, dst) {
					repaired = append(repaired, ent.Name())
					continue
				}
			}
			removed = append(removed, ent.Name())
		}
	}

	// 2. Repair broken symlinks inside profileHome/Library on darwin (never touching Keychains or TCC folders).
	if goos == "darwin" {
		profLib := filepath.Join(profileHome, "Library")
		if libInfo, lerr := os.Lstat(profLib); lerr == nil && libInfo.IsDir() && libInfo.Mode()&os.ModeSymlink == 0 {
			if libEntries, rerr := os.ReadDir(profLib); rerr == nil {
				for _, ent := range libEntries {
					rel := "Library/" + ent.Name()
					if isForbiddenSyncItem(rel) {
						continue
					}
					dst := filepath.Join(profLib, ent.Name())
					fi, ferr := os.Lstat(dst)
					if ferr != nil || fi.Mode()&os.ModeSymlink == 0 {
						continue
					}
					if target, rerr := os.Readlink(dst); rerr == nil && isTCCProtectedSymlink(rel, target) {
						continue
					}
					if _, serr := os.Stat(dst); serr == nil {
						continue
					}
					_ = os.Remove(dst)
					src := filepath.Join(realHome, "Library", ent.Name())
					if _, serr := os.Stat(src); serr == nil && createLink(src, dst) {
						repaired = append(repaired, rel)
						continue
					}
					removed = append(removed, rel)
				}
			}
		}
	}

	// 3. Ensure configured policy items exist (and optionally migrate shadowed real dirs/files).
	for _, item := range linkItemsForPolicy(policy, goos) {
		if isForbiddenSyncItem(item) {
			continue
		}
		repItem, migItem := syncOneLinkItem(realHome, profileHome, item, migrateShadowed, backup)
		if repItem {
			repaired = append(repaired, item)
		}
		if migItem {
			migrated = append(migrated, item)
		}
	}

	// 4. Hard isolation guard: Antigravity >= 2.36 probes the login keychain
	// (authstore.keychainAvailable) and prefers it over the sandboxed
	// jetski-standalone-oauth-token. Linking the host ~/Library/Keychains into the
	// sandbox leaks the main account into isolated instances, so we must never create
	// that link and actively remove it if present.
	if goos == "darwin" {
		profKC := filepath.Join(profileHome, "Library", "Keychains")
		if linfo, err := os.Lstat(profKC); err == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				if os.Remove(profKC) == nil {
					removed = append(removed, "Library/Keychains")
				}
			}
		}
	}
	return repaired, removed, migrated
}

func syncOneLinkItem(realHome, profileHome, item string, migrateShadowed bool, backup *backupSession) (repaired bool, migrated bool) {
	if isForbiddenSyncItem(item) {
		return false, false
	}
	src := filepath.Join(realHome, filepath.FromSlash(item))
	dst := filepath.Join(profileHome, filepath.FromSlash(item))
	if filepath.Clean(src) == filepath.Clean(dst) {
		return false, false
	}

	// Never stat TCC-protected folders on darwin (Desktop, Documents, Downloads, etc.).
	if isTCCProtectedSymlink(item, src) {
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			if createLink(src, dst) {
				return true, false
			}
		}
		return false, false
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, false
	}

	linfo, lerr := os.Lstat(dst)
	if os.IsNotExist(lerr) {
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return false, false
		}
		if createLink(src, dst) {
			return true, false
		}
		return false, false
	}
	if lerr != nil {
		return false, false
	}

	// Existing symlink: verify it resolves to the current host target.
	if linfo.Mode()&os.ModeSymlink != 0 {
		dstInfo, serr := os.Stat(dst)
		if serr == nil && os.SameFile(dstInfo, srcInfo) {
			return false, false
		}
		// Broken or pointing to a stale/different host path -> replace cleanly.
		_ = os.Remove(dst)
		if createLink(src, dst) {
			return true, false
		}
		return false, false
	}

	// Existing real dir or file shadowing the host symlink.
	if !migrateShadowed {
		return false, false
	}

	if linfo.IsDir() {
		if ents, rerr := os.ReadDir(dst); rerr == nil && len(ents) == 0 {
			// Empty isolated directory: remove directly and replace with host symlink.
			if os.Remove(dst) == nil {
				if createLink(src, dst) {
					return false, true
				}
				_ = os.MkdirAll(dst, linfo.Mode().Perm())
			}
			return false, false
		}
	}

	// Non-empty real directory or file: safely move into migrated-backup/<timestamp>/ first.
	if backup == nil {
		return false, false
	}
	backupDst, berr := moveToBackup(dst, item, backup)
	if berr != nil {
		return false, false
	}
	if createLink(src, dst) {
		return false, true
	}
	// Roll back atomically if symlink creation failed.
	_ = os.Rename(backupDst, dst)
	return false, false
}

// syncSharedGeminiConfig synchronizes shared prompt/skill assets under .gemini/config/
// (GEMINI.md, AGENTS.md, skills) while keeping .gemini root and per-profile files
// (config.json, hooks.json, mcp_config.json, projects, plugins, sidecars, oauth tokens) isolated.
func syncSharedGeminiConfig(realHome, profileHome string, migrateShadowed bool, backup *backupSession) []string {
	if realHome == "" || !dirExists(profileHome) {
		return nil
	}
	srcCfgDir := filepath.Join(realHome, ".gemini", "config")
	if !dirExists(srcCfgDir) {
		return nil
	}
	// Never write through a symlinked .gemini root.
	profGemini := filepath.Join(profileHome, ".gemini")
	if gi, err := os.Lstat(profGemini); err == nil && gi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	tgtCfgDir := filepath.Join(profGemini, "config")
	if err := os.MkdirAll(tgtCfgDir, 0o700); err != nil {
		return nil
	}

	var synced []string

	// 1. Shared instruction files: GEMINI.md, AGENTS.md
	for _, fn := range geminiSharedConfigFiles {
		src := filepath.Join(srcCfgDir, fn)
		srcInfo, err := os.Stat(src)
		if err != nil {
			continue
		}
		dst := filepath.Join(tgtCfgDir, fn)
		relLabel := ".gemini/config/" + fn
		linfo, lerr := os.Lstat(dst)
		if os.IsNotExist(lerr) {
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			}
			continue
		}
		if lerr != nil {
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			if dstInfo, serr := os.Stat(dst); serr == nil && os.SameFile(dstInfo, srcInfo) {
				continue
			}
			_ = os.Remove(dst)
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			}
			continue
		}
		if migrateShadowed && backup != nil {
			backupDst, berr := moveToBackup(dst, relLabel, backup)
			if berr != nil {
				continue
			}
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			} else {
				_ = os.Rename(backupDst, dst)
			}
		}
	}

	// 2. Shared skills directory: symlink whole dir when absent/broken;
	// if profile already owns a real skills dir (may contain profile-local skills),
	// merge missing host skill entries as per-skill symlinks without overwriting local ones.
	srcSkills := filepath.Join(srcCfgDir, "skills")
	if srcSkillsInfo, err := os.Stat(srcSkills); err == nil && srcSkillsInfo.IsDir() {
		dstSkills := filepath.Join(tgtCfgDir, "skills")
		linfo, lerr := os.Lstat(dstSkills)
		switch {
		case os.IsNotExist(lerr):
			if createLink(srcSkills, dstSkills) {
				synced = append(synced, ".gemini/config/skills")
			}
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			if dstInfo, serr := os.Stat(dstSkills); serr != nil || !os.SameFile(dstInfo, srcSkillsInfo) {
				_ = os.Remove(dstSkills)
				if createLink(srcSkills, dstSkills) {
					synced = append(synced, ".gemini/config/skills")
				}
			}
		case lerr == nil && linfo.IsDir():
			if entries, rerr := os.ReadDir(srcSkills); rerr == nil {
				for _, ent := range entries {
					if ent.Name() == ".DS_Store" {
						continue
					}
					subSrc := filepath.Join(srcSkills, ent.Name())
					if _, serr := os.Stat(subSrc); serr != nil {
						continue
					}
					subDst := filepath.Join(dstSkills, ent.Name())
					subLabel := ".gemini/config/skills/" + ent.Name()
					subInfo, subErr := os.Lstat(subDst)
					if os.IsNotExist(subErr) {
						if createLink(subSrc, subDst) {
							synced = append(synced, subLabel)
						}
						continue
					}
					if subErr == nil && subInfo.Mode()&os.ModeSymlink != 0 {
						if _, serr := os.Stat(subDst); serr != nil {
							_ = os.Remove(subDst)
							if createLink(subSrc, subDst) {
								synced = append(synced, subLabel)
							}
						}
					}
				}
			}
		}
	}

	return synced
}

func createLink(src, dst string) bool {
	if err := os.Symlink(src, dst); err == nil {
		return true
	}
	if runtime.GOOS == "windows" {
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			return createWindowsJunction(src, dst)
		}
	}
	return false
}

func updateJSONFlagAtomic(path, key, val string) bool {
	data := make(map[string]any)
	if raw, err := os.ReadFile(path); err == nil && len(bytesTrimSpace(raw)) > 0 {
		cleaned := stripJSONC(raw)
		if len(cleaned) > 0 {
			if err := json.Unmarshal(cleaned, &data); err != nil {
				// Never wipe an existing user config file when it cannot be parsed cleanly.
				return false
			}
		}
	} else if err != nil && !os.IsNotExist(err) {
		return false
	}
	if data[key] == val {
		return false
	}
	data[key] = val
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return false
	}
	b = append(b, '\n')
	return writeFileAtomic(path, b, 0o600) == nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func suppressSandboxAutoupdate(dataDir string) bool {
	modified := updateJSONFlagAtomic(filepath.Join(dataDir, "app_storage.json"), "autoCheckForUpdates", "false")
	if updateJSONFlagAtomic(filepath.Join(dataDir, "User", "settings.json"), "update.mode", "none") {
		modified = true
	}
	return modified
}

func hardenProfilePerms(profileDir string) {
	dirs := []string{
		profileDir,
		filepath.Join(profileDir, "data"),
		filepath.Join(profileDir, "home"),
		filepath.Join(profileDir, "home", ".gemini"),
		filepath.Join(profileDir, "home", ".gemini", "config"),
		filepath.Join(profileDir, "data", "User"),
	}
	for _, d := range dirs {
		if dirExists(d) {
			_ = os.Chmod(d, 0o700)
		}
	}
}

// LaunchProfile starts an isolated profile using the official Antigravity client.
func LaunchProfile(cfg config.Config, name, workspace string, forceHeal bool) (int, error) {
	if err := ValidateProfileName(name); err != nil {
		return 0, err
	}
	unlock := lockProfile(name)
	defer unlock()

	profileDir := filepath.Join(config.ExpandPath(cfg.Paths.ProfilesDir), name)
	if !dirExists(profileDir) {
		return 0, fmt.Errorf("隔离实例 %q 不存在", name)
	}
	dataDir := filepath.Join(profileDir, "data")
	homeDir := filepath.Join(profileDir, "home")

	procs := processLister()
	if existing := findProfilePID(profileDir, dataDir, procs); existing > 0 {
		return existing, nil
	}

	if _, err := healProfileUnlocked(cfg, name, HealOptions{Force: forceHeal}, procs); err != nil {
		return 0, err
	}

	appBin := resolveAppBinary(cfg)
	if !fileExists(appBin) {
		return 0, fmt.Errorf("未找到 Antigravity 可执行文件: %s", appBin)
	}

	resolvedData, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		resolvedData = filepath.Clean(dataDir)
	}
	resolvedHome, err := filepath.EvalSymlinks(homeDir)
	if err != nil {
		resolvedHome = filepath.Clean(homeDir)
	}

	args, err := buildProfileLaunchArgs(cfg, resolvedData, workspace)
	if err != nil {
		return 0, err
	}

	logDir := filepath.Join(profileDir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return 0, fmt.Errorf("创建日志目录失败: %w", err)
	}
	logPath := filepath.Join(logDir, fmt.Sprintf("launch-%s-%d.log", time.Now().Format("20060102-150405"), os.Getpid()))

	realHome := ResolveHostHome()
	appVer := ReadAppBundleVersion(config.ExpandPath(cfg.Paths.MainAppPath))
	fullEnv := buildProfileEnv(resolvedHome, realHome, appVer)
	envOverrides := collectProfileEnvOverrides(fullEnv)

	pid, err := launchAppPlatform(appBin, true, args, fullEnv, envOverrides, logPath, func() int {
		return findProfilePID(profileDir, dataDir, processLister())
	})
	if err != nil {
		return 0, err
	}
	if pid > 0 {
		_ = writeFileAtomic(filepath.Join(profileDir, "run.pid"), []byte(strconv.Itoa(pid)), 0o600)
	}
	pruneLaunchLogs(logDir, 10)
	return pid, nil
}

func buildProfileEnv(resolvedHome, realHome, appVersion string) []string {
	return buildProfileEnvForOS(resolvedHome, realHome, appVersion, runtime.GOOS, os.Environ())
}

// shouldInjectLegacySSHEnv returns true only when appVersion is explicitly known
// to be older than Antigravity 2.36. Versions >= 2.36 or unknown versions must NOT
// spoof SSH_CONNECTION / SSH_CLIENT because doing so misleads gh/git/starship and OAuth callbacks.
func shouldInjectLegacySSHEnv(appVersion string) bool {
	v := strings.TrimSpace(appVersion)
	if v == "" {
		return false
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if idx := strings.IndexAny(v, "-+ "); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || major < 0 || minor < 0 {
		return false
	}
	return major < 2 || (major == 2 && minor < 36)
}

func buildProfileEnvForOS(resolvedHome, realHome, appVersion, goos string, baseEnv []string) []string {
	out := make([]string, 0, len(baseEnv)+16)
	present := make(map[string]bool, len(baseEnv))
	for _, kv := range baseEnv {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
			"SSH_CONNECTION", "SSH_CLIENT",
			"ELECTRON_RUN_AS_NODE",
			"AGYMATE_HOST_HOME", "REAL_HOME":
			continue
		default:
			out = append(out, kv)
			if strings.TrimSpace(v) != "" {
				present[k] = true
			}
		}
	}
	out = append(out, "HOME="+resolvedHome)
	if strings.TrimSpace(realHome) != "" {
		cleanReal := filepath.Clean(realHome)
		out = append(out,
			"AGYMATE_HOST_HOME="+cleanReal,
			"REAL_HOME="+cleanReal,
		)
	}
	if shouldInjectLegacySSHEnv(appVersion) {
		out = append(out,
			"SSH_CONNECTION=127.0.0.1 50000 127.0.0.1 22",
			"SSH_CLIENT=127.0.0.1 50000 22",
		)
	}
	// On macOS only (NEVER on Linux, where XDG_CONFIG_HOME affects defaultUserDataDirs
	// and Electron config resolution), bridge common host dev toolchain directories when
	// not explicitly set in the inherited environment.
	if goos == "darwin" && strings.TrimSpace(realHome) != "" {
		cleanReal := filepath.Clean(realHome)
		darwinToolEnvs := []struct {
			key  string
			path string
		}{
			{"XDG_CONFIG_HOME", filepath.Join(cleanReal, ".config")},
			{"XDG_DATA_HOME", filepath.Join(cleanReal, ".local", "share")},
			{"XDG_CACHE_HOME", filepath.Join(cleanReal, ".cache")},
			{"GOPATH", filepath.Join(cleanReal, "go")},
			{"CARGO_HOME", filepath.Join(cleanReal, ".cargo")},
			{"RUSTUP_HOME", filepath.Join(cleanReal, ".rustup")},
			{"BUN_INSTALL", filepath.Join(cleanReal, ".bun")},
			{"ANDROID_HOME", filepath.Join(cleanReal, "Library", "Android", "sdk")},
			{"ANDROID_SDK_ROOT", filepath.Join(cleanReal, "Library", "Android", "sdk")},
		}
		for _, item := range darwinToolEnvs {
			if present[item.key] {
				continue
			}
			if dirExists(item.path) {
				out = append(out, item.key+"="+item.path)
			}
		}
	}
	if goos == "windows" {
		roaming := filepath.Join(resolvedHome, "AppData", "Roaming")
		local := filepath.Join(resolvedHome, "AppData", "Local")
		_ = os.MkdirAll(roaming, 0o700)
		_ = os.MkdirAll(local, 0o700)
		out = append(out,
			"USERPROFILE="+resolvedHome,
			"APPDATA="+roaming,
			"LOCALAPPDATA="+local,
		)
	}
	return out
}

func pruneLaunchLogs(logDir string, keep int) {
	matches, err := filepath.Glob(filepath.Join(logDir, "launch-*.log"))
	if err != nil || len(matches) == 0 {
		return
	}
	type pair struct {
		stem  string
		mt    time.Time
		files []string
	}
	byStem := make(map[string]*pair, len(matches))
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		stem := strings.TrimSuffix(strings.TrimSuffix(m, ".err.log"), ".log")
		p, ok := byStem[stem]
		if !ok {
			p = &pair{stem: stem, mt: info.ModTime()}
			byStem[stem] = p
		} else if info.ModTime().After(p.mt) {
			p.mt = info.ModTime()
		}
		p.files = append(p.files, m)
	}
	if len(byStem) <= keep {
		return
	}
	items := make([]*pair, 0, len(byStem))
	for _, p := range byStem {
		items = append(items, p)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].mt.After(items[j].mt)
	})
	for i := keep; i < len(items); i++ {
		for _, f := range items[i].files {
			_ = os.Remove(f)
		}
	}
}

// StopProfile gracefully stops a running isolated profile (never main/ide).
func StopProfile(cfg config.Config, name string, force bool) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	unlock := lockProfile(name)
	defer unlock()
	return stopProfileUnlocked(cfg, name, force)
}

func stopProfileUnlocked(cfg config.Config, name string, force bool) error {
	profileDir := filepath.Join(config.ExpandPath(cfg.Paths.ProfilesDir), name)
	if !dirExists(profileDir) {
		return fmt.Errorf("隔离实例 %q 不存在", name)
	}
	dataDir := filepath.Join(profileDir, "data")
	procs := processLister()
	pid := findProfilePID(profileDir, dataDir, procs)
	if pid == 0 {
		_ = os.Remove(filepath.Join(profileDir, "run.pid"))
		return nil
	}

	if err := stopProcessTree(pid, force); err != nil {
		return fmt.Errorf("实例 %q (PID %d) 仍在运行，可尝试强制停止: %w", name, pid, err)
	}
	_ = os.Remove(filepath.Join(profileDir, "run.pid"))
	return nil
}

// DeleteProfile deletes an isolated sandbox profile directory and its macOS launcher bundle.
func DeleteProfile(cfg config.Config, name string, forceStop bool) error {
	name = strings.TrimSpace(name)
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	unlock := lockProfile(name)
	defer unlock()

	profilesDir := filepath.Clean(config.ExpandPath(cfg.Paths.ProfilesDir))
	profileDir := filepath.Join(profilesDir, name)
	if filepath.Dir(profileDir) != profilesDir {
		return fmt.Errorf("不安全的实例目录路径 %q", name)
	}
	if !dirExists(profileDir) {
		return fmt.Errorf("隔离实例 %q 不存在", name)
	}

	procs := processLister()
	if pid := findProfilePID(profileDir, filepath.Join(profileDir, "data"), procs); pid > 0 {
		if !forceStop {
			return fmt.Errorf("实例 %q 正在运行 (PID %d)，请先停止后再删除", name, pid)
		}
		if err := stopProfileUnlocked(cfg, name, true); err != nil {
			return err
		}
	}

	if err := os.RemoveAll(profileDir); err != nil {
		return err
	}
	invalidateProfileInspectCache(profileDir)
	if runtime.GOOS == "darwin" {
		realHome := ResolveHostHome()
		appsDir := filepath.Join(realHome, "Applications")
		stubPath := filepath.Join(appsDir, fmt.Sprintf("Antigravity (%s).app", name))
		if filepath.Dir(stubPath) == appsDir {
			if _, lerr := os.Lstat(stubPath); lerr == nil {
				_ = os.RemoveAll(stubPath)
			}
		}
	}
	return nil
}

// CreateProfile provisions a new isolated profile with sanitized host config inheritance
// and a macOS ~/Applications/Antigravity (<name>).app launcher bundle.
func CreateProfile(cfg config.Config, opts CreateProfileOpts) (ProfileMeta, error) {
	name := strings.TrimSpace(opts.Name)
	if err := ValidateProfileName(name); err != nil {
		return ProfileMeta{}, err
	}
	profilesDir := config.ExpandPath(cfg.Paths.ProfilesDir)
	profileDir := filepath.Join(profilesDir, name)
	if dirExists(profileDir) {
		return ProfileMeta{}, fmt.Errorf("隔离实例 %q 已存在", name)
	}
	policy := opts.LinksPolicy
	if policy == "" {
		policy = SymlinkPolicyFull
	}
	if !isValidSymlinkPolicy(policy) {
		return ProfileMeta{}, fmt.Errorf("无效的符号链接策略 %q（可选: full / minimal / none）", policy)
	}

	homeDir := filepath.Join(profileDir, "home")
	dataDir := filepath.Join(profileDir, "data")
	if err := os.MkdirAll(filepath.Join(homeDir, ".gemini", "config"), 0o700); err != nil {
		return ProfileMeta{}, err
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "User"), 0o700); err != nil {
		return ProfileMeta{}, err
	}

	realHome := ResolveHostHome()
	healHomeSymlinks(realHome, homeDir, policy)
	_, _ = syncShellHomeBridge(realHome, homeDir, policy, runtime.GOOS, false, nil)

	if opts.InheritFrom == "host" {
		inheritSanitizedHostConfig(realHome, homeDir, dataDir, opts.InheritMCP)
	}
	if policy != SymlinkPolicyNone {
		syncSharedGeminiConfig(realHome, homeDir, false, nil)
	}

	_ = suppressSandboxAutoupdate(dataDir)
	mainVer := ReadAppBundleVersion(config.ExpandPath(cfg.Paths.MainAppPath))
	meta := ProfileMeta{
		Name:           name,
		Description:    strings.TrimSpace(opts.Description),
		SymlinkPolicy:  policy,
		InheritedFrom:  opts.InheritFrom,
		CreatedAt:      time.Now().Format(time.RFC3339),
		Version:        1,
		LastAppVersion: mainVer,
	}
	if err := writeProfileMeta(profileDir, meta); err != nil {
		return ProfileMeta{}, err
	}
	hardenProfilePerms(profileDir)
	invalidateProfileInspectCache(profileDir)
	return meta, nil
}

func inheritSanitizedHostConfig(realHome, tgtHome, tgtData string, inheritMCP bool) {
	mainDataDir, _ := defaultUserDataDirs(realHome)
	srcAppSupport := filepath.Join(mainDataDir, "User")
	tgtUser := filepath.Join(tgtData, "User")
	for _, fn := range []string{"settings.json", "keybindings.json"} {
		src := filepath.Join(srcAppSupport, fn)
		if b, err := os.ReadFile(src); err == nil {
			_ = os.WriteFile(filepath.Join(tgtUser, fn), b, 0o600)
		}
	}

	// Sanitize ~/.gemini/config/config.json & mcp_config.json (never copy tokens/secrets)
	srcGemini := filepath.Join(realHome, ".gemini")
	tgtGemini := filepath.Join(tgtHome, ".gemini")
	tgtCfgDir := filepath.Join(tgtGemini, "config")
	if b, err := os.ReadFile(filepath.Join(srcGemini, "config", "config.json")); err == nil {
		var raw map[string]any
		if json.Unmarshal(b, &raw) == nil {
			if us, ok := raw["userSettings"].(map[string]any); ok {
				delete(us, "remoteControlHostname")
				if out, err := json.MarshalIndent(map[string]any{"userSettings": us}, "", "  "); err == nil {
					_ = writeFileAtomic(filepath.Join(tgtCfgDir, "config.json"), out, 0o600)
				}
			}
		}
	}
	if inheritMCP {
		if b, err := os.ReadFile(filepath.Join(srcGemini, "config", "mcp_config.json")); err == nil {
			var raw map[string]any
			if json.Unmarshal(b, &raw) == nil {
				if srvs, ok := raw["mcpServers"].(map[string]any); ok {
					for _, sv := range srvs {
						if m, ok := sv.(map[string]any); ok {
							for _, field := range []string{"env", "headers"} {
								if sub, ok := m[field].(map[string]any); ok {
									for k := range sub {
										if secretKeyRe.MatchString(k) {
											sub[k] = ""
										}
									}
								}
							}
							if u, ok := m["url"].(string); ok && u != "" {
								m["url"] = secretURLParamRe.ReplaceAllString(u, "${1}")
							}
							if args, ok := m["args"].([]any); ok {
								for i, a := range args {
									if s, ok := a.(string); ok {
										s = secretArgFlagRe.ReplaceAllString(s, "${1}")
										s = secretURLParamRe.ReplaceAllString(s, "${1}")
										args[i] = s
									}
								}
							}
						}
					}
					if out, err := json.MarshalIndent(raw, "", "  "); err == nil {
						_ = writeFileAtomic(filepath.Join(tgtCfgDir, "mcp_config.json"), out, 0o600)
					}
				}
			}
		}
	}
}

// EnsureMacOSLauncherStub creates or repairs ~/Applications/Antigravity (<name>).app as a native shell bundle.
func EnsureMacOSLauncherStub(name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	return createMacOSLauncherStub(name)
}

func resolveCLIBin(realHome string) string {
	if exe, err := os.Executable(); err == nil && config.IsCLIBinaryPath(exe) && fileExists(exe) {
		if realPath, rerr := filepath.EvalSymlinks(exe); rerr == nil && config.IsCLIBinaryPath(realPath) {
			return realPath
		}
		return exe
	}
	localBin := filepath.Join(realHome, ".local", "bin", "agymate")
	if fileExists(localBin) {
		return localBin
	}
	if p, err := exec.LookPath("agymate"); err == nil && p != "" && !config.IsDesktopAppExecutable(p) {
		return p
	}
	return localBin
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func writeMacOSLauncherBundle(appPath, bundleID, bundleName, iconSrc, execScript string) error {
	if err := os.RemoveAll(appPath); err != nil {
		return err
	}
	contentsDir := filepath.Join(appPath, "Contents")
	macosDir := filepath.Join(contentsDir, "MacOS")
	resDir := filepath.Join(contentsDir, "Resources")
	if err := os.MkdirAll(macosDir, 0o755); err != nil {
		return err
	}

	iconBlock := ""
	if iconSrc != "" {
		if rawIcon, rerr := os.ReadFile(iconSrc); rerr == nil && len(rawIcon) > 0 {
			if os.MkdirAll(resDir, 0o755) == nil && os.WriteFile(filepath.Join(resDir, "icon.icns"), rawIcon, 0o644) == nil {
				iconBlock = "\t<key>CFBundleIconFile</key>\n\t<string>icon</string>\n"
			}
		}
	}

	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>launcher</string>
%s	<key>CFBundleIdentifier</key>
	<string>%s</string>
	<key>CFBundleName</key>
	<string>%s</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>LSUIElement</key>
	<true/>
</dict>
</plist>
`, iconBlock, bundleID, bundleName)
	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), []byte(plist), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(macosDir, "launcher"), []byte(execScript), 0o755); err != nil {
		return err
	}
	return nil
}

func resolveAntigravityIcon(mainAppDir, realHome string) string {
	candidates := []string{}
	if strings.TrimSpace(mainAppDir) != "" {
		candidates = append(candidates, filepath.Join(mainAppDir, "Contents", "Resources", "icon.icns"))
	}
	candidates = append(candidates, "/Applications/Antigravity.app/Contents/Resources/icon.icns")
	if realHome != "" {
		candidates = append(candidates, filepath.Join(realHome, "Applications", "Antigravity.app", "Contents", "Resources", "icon.icns"))
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
	}
	return ""
}

func createMacOSLauncherStub(name string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	realHome := ResolveHostHome()
	appsDir := filepath.Join(realHome, "Applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}
	appPath := filepath.Join(appsDir, fmt.Sprintf("Antigravity (%s).app", name))
	if filepath.Dir(appPath) != appsDir {
		return fmt.Errorf("unsafe launcher bundle path for %q", name)
	}
	cliBin := resolveCLIBin(realHome)
	slug := strings.Trim(nonIDCharsRe.ReplaceAllString(strings.ToLower(name), "-"), "-.")
	if slug == "" {
		slug = "profile"
	}
	logFile := filepath.Join(realHome, "Library", "Logs", "AgyMate-launcher.log")
	script := fmt.Sprintf("#!/bin/sh\nmkdir -p %s\nexec %s profile launch %s >>%s 2>&1 &\n",
		shellSingleQuote(filepath.Dir(logFile)), shellSingleQuote(cliBin), shellSingleQuote(name), shellSingleQuote(logFile))
	return writeMacOSLauncherBundle(
		appPath,
		"io.agymate.profile."+slug,
		fmt.Sprintf("Antigravity (%s)", name),
		resolveAntigravityIcon("", realHome),
		script,
	)
}

func resolveAppBinary(cfg config.Config) string {
	mainPath := config.ExpandPath(cfg.Paths.MainAppPath)
	if runtime.GOOS == "darwin" {
		if mainPath != "" {
			bin := filepath.Join(mainPath, "Contents", "MacOS", "Antigravity")
			if fileExists(bin) {
				return bin
			}
		}
		realHome := ResolveHostHome()
		userApp := filepath.Join(realHome, "Applications", "Antigravity.app", "Contents", "MacOS", "Antigravity")
		if fileExists(userApp) {
			return userApp
		}
		return filepath.Join(mainPath, "Contents", "MacOS", "Antigravity")
	}
	if mainPath != "" && fileExists(mainPath) {
		return mainPath
	}
	for _, cand := range []string{"antigravity", "Antigravity.exe", "Antigravity"} {
		if p, err := exec.LookPath(cand); err == nil && p != "" {
			return p
		}
	}
	return mainPath
}

func buildProfileLaunchArgs(cfg config.Config, resolvedData, workspace string) ([]string, error) {
	return buildProfileLaunchArgsForOS(cfg, resolvedData, workspace, runtime.GOOS)
}

func buildProfileLaunchArgsForOS(cfg config.Config, resolvedData, workspace, goos string) ([]string, error) {
	args := []string{"--user-data-dir=" + resolvedData}
	if goos == "darwin" {
		// Isolated sandboxes intentionally omit ~/Library/Keychains so Antigravity >= 2.36
		// falls back to jetski-standalone-oauth-token instead of reading the host keychain.
		// Passing --use-mock-keychain keeps Chromium/Electron os_crypt off the missing
		// sandbox keychain so macOS never pops up "找不到用于储存“Chrome”的钥匙串".
		args = append(args, "--use-mock-keychain")
	}
	if cfg.CDP.Enabled && (cfg.CDP.WindowHUD || cfg.CDP.ZhInject) {
		// Antigravity 2.33+ disables default DevToolsActivePort; port=0 binds an ephemeral localhost CDP port.
		args = append(args, "--remote-debugging-port=0")
	}
	if workspace != "" {
		absWS, err := filepath.Abs(config.ExpandPath(workspace))
		if err != nil || !dirExists(absWS) {
			return nil, fmt.Errorf("工作区目录不存在: %s", workspace)
		}
		args = append(args, absWS)
	}
	return args, nil
}

func resolveIDEBinary(cfg config.Config) string {
	idePath := config.ExpandPath(cfg.Paths.IDEAppPath)
	if runtime.GOOS == "darwin" {
		if idePath != "" {
			for _, name := range []string{"Antigravity IDE", "Antigravity"} {
				bin := filepath.Join(idePath, "Contents", "MacOS", name)
				if fileExists(bin) {
					return bin
				}
			}
		}
	}
	return idePath
}

// LaunchMainApp launches the official Antigravity (or Antigravity IDE) client with an optional
// ephemeral localhost CDP port (--remote-debugging-port=0) to enable the floating HUD and
// built-in Chinese UI localization without modifying the official app bundle.
func LaunchMainApp(cfg config.Config, useIDE bool, workspace string, enableCDP bool) (pid int, alreadyCDP bool, err error) {
	targetKind := KindMain
	targetLabel := "Antigravity"
	appBin := resolveAppBinary(cfg)
	if useIDE {
		targetKind = KindIDE
		targetLabel = "Antigravity IDE"
		appBin = resolveIDEBinary(cfg)
	}
	if appBin == "" || !fileExists(appBin) {
		return 0, false, fmt.Errorf("未找到 %s 可执行文件: %s", targetLabel, appBin)
	}

	var args []string
	if enableCDP {
		args = append(args, "--remote-debugging-port=0")
	}
	var absWS string
	if strings.TrimSpace(workspace) != "" {
		var aerr error
		absWS, aerr = filepath.Abs(config.ExpandPath(workspace))
		if aerr != nil || !dirExists(absWS) {
			return 0, false, fmt.Errorf("工作区目录不存在: %s", workspace)
		}
		args = append(args, absWS)
	}

	// Respect read-only lifecycle guard: never kill an existing official main/ide window unless explicitly asked via RestartMainAppWithCDP.
	for _, inst := range DiscoverAll(cfg) {
		if inst.ID != targetKind || !inst.Running {
			continue
		}
		if enableCDP && inst.CDPPort == 0 {
			return inst.MainPID, false, fmt.Errorf(
				"%s 当前已在无 CDP 调试口模式下运行 (PID %d)。请点击「开启浮窗」优雅重启，或退出客户端 (⌘Q) 后运行 `agymate launch`",
				targetLabel, inst.MainPID,
			)
		}
		if absWS == "" {
			_ = FocusWindow(inst)
			return inst.MainPID, inst.CDPPort > 0, nil
		}
		// Existing CDP-enabled instance can open an additional workspace window via positional path arg.
		if _, serr := launchAppPlatform(appBin, false, []string{absWS}, nil, nil, "", nil); serr != nil {
			return inst.MainPID, inst.CDPPort > 0, serr
		}
		return inst.MainPID, inst.CDPPort > 0, nil
	}

	mainAppPath := config.ExpandPath(cfg.Paths.MainAppPath)
	ideAppPath := config.ExpandPath(cfg.Paths.IDEAppPath)
	realHome := ResolveHostHome()
	mainDataDir, ideDataDir := defaultUserDataDirs(realHome)

	launchedPID, serr := launchAppPlatform(appBin, true, args, nil, nil, "", func() int {
		procs := processLister()
		if useIDE {
			return findIDEAppPID(procs, ideAppPath, ideDataDir)
		}
		return findMainAppPID(procs, mainAppPath, mainDataDir)
	})
	if serr != nil {
		return 0, false, serr
	}
	return launchedPID, enableCDP, nil
}

// RestartMainAppWithCDP launches the official Antigravity (or Antigravity IDE) client with
// --remote-debugging-port=0. If it is already running without CDP, it sends a graceful
// termination signal strictly to that instance's own PID (never touching other isolated
// profile windows and never using SIGKILL), waits briefly for clean exit, then relaunches.
func RestartMainAppWithCDP(cfg config.Config, useIDE bool, workspace string) (pid int, restarted bool, err error) {
	targetKind := KindMain
	targetLabel := "Antigravity"
	if useIDE {
		targetKind = KindIDE
		targetLabel = "Antigravity IDE"
	}

	var runningInst *Instance
	for _, inst := range DiscoverAll(cfg) {
		if inst.ID == targetKind && inst.Running {
			cp := inst
			runningInst = &cp
			break
		}
	}

	if runningInst == nil {
		p, _, lerr := LaunchMainApp(cfg, useIDE, workspace, true)
		return p, false, lerr
	}
	if runningInst.CDPPort > 0 {
		if strings.TrimSpace(workspace) == "" {
			_ = FocusWindow(*runningInst)
			return runningInst.MainPID, false, nil
		}
		p, _, lerr := LaunchMainApp(cfg, useIDE, workspace, true)
		return p, false, lerr
	}
	if runningInst.MainPID <= 0 {
		return 0, false, fmt.Errorf("检测到 %s 后台仍在运行但未找到主窗口进程，请先完全退出 (⌘Q) 后重试", targetLabel)
	}

	// Graceful exit strictly targeting this PID (force=false -> never SIGKILL).
	if err := stopProcessTree(runningInst.MainPID, false); err != nil {
		return runningInst.MainPID, false, fmt.Errorf("等待 %s (PID %d) 优雅退出超时，请先手动退出 (⌘Q) 后再试: %w", targetLabel, runningInst.MainPID, err)
	}
	// Give Electron a brief moment to release SingletonLock before relaunching.
	time.Sleep(350 * time.Millisecond)

	p, _, lerr := LaunchMainApp(cfg, useIDE, workspace, true)
	if lerr != nil {
		return 0, true, lerr
	}
	return p, true, nil
}

// EnsureMainAppLauncherStub creates ~/Applications/Antigravity (AgyMate).app on macOS
// so users can open the official Antigravity client with HUD + Chinese localization via Spotlight/Dock
// without modifying /Applications/Antigravity.app.
func EnsureMainAppLauncherStub(cfg config.Config) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("快捷启动器 .app 仅支持 macOS（其他平台请直接运行 `agymate launch`）")
	}
	realHome := ResolveHostHome()
	if realHome == "" {
		return "", fmt.Errorf("无法解析宿主用户主目录")
	}
	appsDir := filepath.Join(realHome, "Applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return "", err
	}
	appPath := filepath.Join(appsDir, "Antigravity (AgyMate).app")
	cliBin := resolveCLIBin(realHome)
	logFile := filepath.Join(realHome, "Library", "Logs", "AgyMate-launcher.log")
	script := fmt.Sprintf("#!/bin/sh\nmkdir -p %s\nexec %s launch >>%s 2>&1 &\n",
		shellSingleQuote(filepath.Dir(logFile)), shellSingleQuote(cliBin), shellSingleQuote(logFile))
	if err := writeMacOSLauncherBundle(
		appPath,
		"io.agymate.launcher.main",
		"Antigravity (AgyMate)",
		resolveAntigravityIcon(config.ExpandPath(cfg.Paths.MainAppPath), realHome),
		script,
	); err != nil {
		return "", err
	}
	return appPath, nil
}
