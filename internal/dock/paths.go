package dock

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	defaultGeminiAppPath        = "/Applications/Gemini.app"
	defaultAccountConfigRelPath = "Library/Application Support/com.google.GeminiMacOS/account_config"
)

// DefaultStateDir resolves the persistent state directory for AgyMate Dock.
// Priority: explicit override -> AGYMATE_DOCK_STATE_DIR -> GEMINI_APP_RUN_STATE_DIR
// -> ~/.local/share/agymate/dock/state (persists pool across reboots).
func DefaultStateDir(override string) string {
	if s := strings.TrimSpace(override); s != "" {
		return config.ExpandPath(s)
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_STATE_DIR")); env != "" {
		return config.ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_STATE_DIR")); env != "" {
		return config.ExpandPath(env)
	}
	return filepath.Join(filepath.Dir(config.StatePath()), "dock", "state")
}

// DefaultHelperCachePath returns where the compiled native Swift helper is cached.
func DefaultHelperCachePath() string {
	if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")); env != "" {
		return config.ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")); env != "" {
		return config.ExpandPath(env)
	}
	return filepath.Join(filepath.Dir(config.StatePath()), "dock", "gemini-ax-helper")
}

// DefaultParentRoots returns recommended parent project directories to pre-connect.
func DefaultParentRoots(override []string) []string {
	if len(override) > 0 {
		out := make([]string, 0, len(override))
		for _, r := range override {
			if s := strings.TrimSpace(r); s != "" {
				out = append(out, config.ExpandPath(s))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if raw := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_PARENT_ROOTS")); raw != "" {
		fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ':' || r == ',' })
		out := make([]string, 0, len(fields))
		for _, f := range fields {
			if s := strings.TrimSpace(f); s != "" {
				out = append(out, config.ExpandPath(s))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	home := hostHome()
	return []string{
		filepath.Join(home, "work"),
		filepath.Join(home, "Projects"),
	}
}

func hostHome() string {
	if h := strings.TrimSpace(config.HostHomeDir()); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// CanonicalPath expands ~, resolves absolute path, and follows symlinks when possible.
func CanonicalPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = config.ExpandPath(s)
	if abs, err := filepath.Abs(s); err == nil {
		s = abs
	}
	if resolved, err := filepath.EvalSymlinks(s); err == nil {
		return resolved
	}
	return filepath.Clean(s)
}

// AtomicWriteFile writes data to path via a temp file in the same directory and atomic rename.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// WriteJSONAtomic marshals v with indentation and writes it atomically.
func WriteJSONAtomic(path string, v any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return AtomicWriteFile(path, raw, perm)
}

func trimJSONLLines(path string, keep int) {
	all, err := os.ReadFile(path)
	if err != nil {
		return
	}
	trimmed := strings.TrimRight(string(all), "\n")
	if trimmed == "" {
		return
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) <= keep {
		return
	}
	kept := strings.Join(lines[len(lines)-keep:], "\n") + "\n"
	_ = AtomicWriteFile(path, []byte(kept), 0o600)
}

// ReadJSONFile reads JSON from path into dst. Returns false if file doesn't exist or fails to parse.
func ReadJSONFile(path string, dst any) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

// AccountConfigPath returns the path to Gemini.app's protobuf account_config file.
func AccountConfigPath() string {
	if custom, ok := os.LookupEnv("GEMINI_APP_RUN_ACCOUNT_CONFIG"); ok {
		trimmed := strings.TrimSpace(custom)
		if trimmed == "" {
			return ""
		}
		return CanonicalPath(trimmed)
	}
	if customPlist := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_PLIST")); customPlist != "" {
		return ""
	}
	return filepath.Join(hostHome(), defaultAccountConfigRelPath)
}

// ResolveActiveUserAlias resolves Gemini.app's active account alias (e.g. "user1", "user2")
// without spawning external processes.
func ResolveActiveUserAlias() string {
	for _, k := range []string{"AGYMATE_DOCK_USER_ALIAS", "GEMINI_APP_RUN_USER_ALIAS"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	p := AccountConfigPath()
	if p == "" {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return ParseActiveUserAliasFromProtobuf(raw)
}

// ParseActiveUserAliasFromProtobuf extracts field 4 (active_user_alias) from
// Gemini.app's protobuf argo.auth.AccountManagerConfig binary without external deps.
func ParseActiveUserAliasFromProtobuf(data []byte) string {
	offset := 0
	var activeAlias string
	for offset < len(data) {
		tag, next, ok := readProtobufVarint(data, offset)
		if !ok {
			return ""
		}
		offset = next
		fieldNum := tag >> 3
		wireType := tag & 0x7
		if fieldNum == 0 {
			return ""
		}
		switch wireType {
		case 0: // varint
			_, next, ok = readProtobufVarint(data, offset)
			if !ok {
				return ""
			}
			offset = next
		case 1: // 64-bit
			if len(data)-offset < 8 {
				return ""
			}
			offset += 8
		case 2: // length-delimited
			length, next, ok := readProtobufVarint(data, offset)
			if !ok || length > uint64(len(data)-next) {
				return ""
			}
			start := next
			end := next + int(length)
			offset = end
			if fieldNum == 4 {
				if length == 0 {
					activeAlias = ""
				} else {
					raw := data[start:end]
					if !utf8.Valid(raw) {
						return ""
					}
					s := string(raw)
					trimmed := strings.TrimSpace(s)
					if trimmed == "" || trimmed != s || !isPrintableASCII(trimmed) {
						return ""
					}
					activeAlias = trimmed
				}
			}
		case 5: // 32-bit
			if len(data)-offset < 4 {
				return ""
			}
			offset += 4
		default:
			return ""
		}
	}
	return activeAlias
}

func readProtobufVarint(data []byte, offset int) (uint64, int, bool) {
	var result uint64
	var shift uint
	for offset < len(data) {
		b := data[offset]
		offset++
		if shift == 63 && b > 1 {
			return 0, offset, false
		}
		result |= uint64(b&0x7F) << shift
		if (b & 0x80) == 0 {
			return result, offset, true
		}
		shift += 7
		if shift > 63 {
			return 0, offset, false
		}
	}
	return 0, offset, false
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

// FormatDuration formats seconds concisely as 1h02m03s / 2m05s / 12s.
func FormatDuration(sec float64) string {
	s := int64(sec)
	if s < 0 {
		s = 0
	}
	m, remS := s/60, s%60
	h, remM := m/60, m%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, remM, remS)
	}
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, remS)
	}
	return fmt.Sprintf("%ds", remS)
}

// ParsePSEtimeSec parses macOS/POSIX `ps -o etime=` output ([[dd-]hh:]mm:ss) into seconds.
func ParsePSEtimeSec(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	days := 0
	if dPart, rest, ok := strings.Cut(s, "-"); ok {
		d, err := strconv.Atoi(strings.TrimSpace(dPart))
		if err != nil || d < 0 {
			return 0
		}
		days = d
		s = rest
	}
	parts := strings.Split(s, ":")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return 0
		}
		nums = append(nums, n)
	}
	var hours, mins, secs int
	switch len(nums) {
	case 2:
		mins, secs = nums[0], nums[1]
	case 3:
		hours, mins, secs = nums[0], nums[1], nums[2]
	default:
		return 0
	}
	return float64(days*86400 + hours*3600 + mins*60 + secs)
}

func envFloat(key string, defVal, minVal float64) float64 {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v < minVal {
				return minVal
			}
			return v
		}
	}
	return defVal
}

func envInt(key string, defVal, minVal int) int {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			if v < minVal {
				return minVal
			}
			return v
		}
	}
	return defVal
}
