package telemetry

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	antigravitySource        = "antigravity"
	geminiCLISource          = "gemini-cli"
	maxGeminiCLISessionBytes = 16 << 20
)

type cachedGeminiRecord struct {
	dedupKey string
	rec      CallRecord
}

type cachedGeminiFile struct {
	mtimeNano int64
	size      int64
	records   []cachedGeminiRecord
}

type geminiCLISession struct {
	SessionID   string             `json:"sessionId"`
	ProjectHash string             `json:"projectHash"`
	StartTime   json.RawMessage    `json:"startTime"`
	LastUpdated json.RawMessage    `json:"lastUpdated"`
	Messages    []geminiCLIMessage `json:"messages"`
}

type geminiCLIMessage struct {
	ID        string           `json:"id"`
	Timestamp json.RawMessage  `json:"timestamp"`
	Type      string           `json:"type"`
	Model     string           `json:"model"`
	Tokens    *geminiCLITokens `json:"tokens"`
}

type geminiCLITokens struct {
	Input    int64 `json:"input"`
	Output   int64 `json:"output"`
	Cached   int64 `json:"cached"`
	Thoughts int64 `json:"thoughts"`
	Tool     int64 `json:"tool"`
	Total    int64 `json:"total"`
}

// NormalizeSource canonicalizes telemetry source filters.
// Empty, "all", and unrecognized values normalize to "" (all sources).
func NormalizeSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return ""
	case antigravitySource:
		return antigravitySource
	case geminiCLISource:
		return geminiCLISource
	default:
		return ""
	}
}

func recordSource(src string) string {
	if src == "" {
		return antigravitySource
	}
	return src
}

func matchesSource(recSource, normFilter string) bool {
	if normFilter == "" {
		return true
	}
	return recordSource(recSource) == normFilter
}

// SetGeminiCLITmpDir overrides the root directory scanned for Gemini CLI session files
// (<dir>/**/chats/session-*.json). Passing "" restores the default
// filepath.Join(config.HostHomeDir(), ".gemini", "tmp").
func (s *Store) SetGeminiCLITmpDir(dir string) {
	s.snapMu.Lock()
	s.geminiCLITmpDir = strings.TrimSpace(dir)
	s.snapMu.Unlock()
}

func (s *Store) effectiveGeminiCLITmpDir() string {
	s.snapMu.RLock()
	dir := s.geminiCLITmpDir
	s.snapMu.RUnlock()
	if dir != "" {
		return dir
	}
	home := config.HostHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "tmp")
}

func isSkippedGeminiCLIDir(name string) bool {
	switch name {
	case "node_modules", ".git", ".cache", "dist", "build", "__pycache__", "vendor", ".venv", "venv":
		return true
	default:
		return false
	}
}

// collectGeminiCLIRecords scans <tmpDir>/**/chats/session-*.json in strictly read-only mode,
// caching parsed results by (mtimeNano, size). Caller must hold s.collectMu.
func (s *Store) collectGeminiCLIRecords(tmpDir string) ([]CallRecord, bool) {
	if s.geminiCLICache == nil {
		s.geminiCLICache = make(map[string]cachedGeminiFile)
	}
	if tmpDir == "" {
		if len(s.geminiCLICache) == 0 && len(s.geminiCLIRecords) == 0 {
			return nil, false
		}
		clear(s.geminiCLICache)
		s.geminiCLIRecords = nil
		return nil, true
	}
	st, err := os.Stat(tmpDir)
	if err != nil || !st.IsDir() {
		if len(s.geminiCLICache) == 0 && len(s.geminiCLIRecords) == 0 {
			return nil, false
		}
		clear(s.geminiCLICache)
		s.geminiCLIRecords = nil
		return nil, true
	}

	type fileTarget struct {
		path      string
		mtimeNano int64
		size      int64
	}
	var targets []fileTarget
	seenPaths := make(map[string]bool)
	cleanRoot := filepath.Clean(tmpDir)

	_ = filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if path == cleanRoot {
				return nil
			}
			if isSkippedGeminiCLIDir(d.Name()) {
				return filepath.SkipDir
			}
			if filepath.Base(filepath.Dir(path)) == "chats" {
				return filepath.SkipDir
			}
			if rel, rerr := filepath.Rel(cleanRoot, path); rerr == nil {
				if strings.Count(filepath.ToSlash(rel), "/") >= 3 {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "session-") || !strings.HasSuffix(name, ".json") {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "chats" {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		sz := info.Size()
		if sz <= 0 || sz > maxGeminiCLISessionBytes {
			return nil
		}
		seenPaths[path] = true
		targets = append(targets, fileTarget{
			path:      path,
			mtimeNano: info.ModTime().UnixNano(),
			size:      sz,
		})
		return nil
	})

	changed := false
	for stale := range s.geminiCLICache {
		if !seenPaths[stale] {
			delete(s.geminiCLICache, stale)
			changed = true
		}
	}
	if len(targets) == 0 {
		if len(s.geminiCLIRecords) > 0 {
			s.geminiCLIRecords = nil
			changed = true
		}
		return nil, changed
	}

	sort.Slice(targets, func(i, j int) bool { return targets[i].path < targets[j].path })

	total := 0
	for _, tgt := range targets {
		c, ok := s.geminiCLICache[tgt.path]
		if !ok || c.mtimeNano != tgt.mtimeNano || c.size != tgt.size {
			parsed := parseGeminiCLISessionFile(tgt.path, tgt.mtimeNano)
			c = cachedGeminiFile{
				mtimeNano: tgt.mtimeNano,
				size:      tgt.size,
				records:   parsed,
			}
			s.geminiCLICache[tgt.path] = c
			changed = true
		}
		total += len(c.records)
	}
	if total == 0 {
		if len(s.geminiCLIRecords) > 0 {
			s.geminiCLIRecords = nil
			changed = true
		}
		return nil, changed
	}
	if !changed && len(s.geminiCLIRecords) > 0 {
		return s.geminiCLIRecords, false
	}

	out := make([]CallRecord, 0, total)
	seenKeys := make(map[string]bool, total)
	for _, tgt := range targets {
		for _, item := range s.geminiCLICache[tgt.path].records {
			if seenKeys[item.dedupKey] {
				continue
			}
			seenKeys[item.dedupKey] = true
			out = append(out, item.rec)
		}
	}
	s.geminiCLIRecords = out
	return out, changed
}

func parseGeminiCLISessionFile(path string, mtimeNano int64) []cachedGeminiRecord {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxGeminiCLISessionBytes+1))
	if err != nil || len(data) == 0 || int64(len(data)) > maxGeminiCLISessionBytes {
		return nil
	}

	var sess geminiCLISession
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil
	}
	if len(sess.Messages) == 0 {
		return nil
	}

	sessionID := strings.TrimSpace(sess.SessionID)
	if sessionID == "" {
		sessionID = strings.TrimSuffix(filepath.Base(path), ".json")
	}

	fallbackTS := parseGeminiTimestamp(sess.LastUpdated)
	if fallbackTS <= 0 {
		fallbackTS = parseGeminiTimestamp(sess.StartTime)
	}
	if fallbackTS <= 0 && mtimeNano > 0 {
		fallbackTS = mtimeNano / int64(time.Second)
	}

	out := make([]cachedGeminiRecord, 0, len(sess.Messages))
	for i, msg := range sess.Messages {
		if !strings.EqualFold(strings.TrimSpace(msg.Type), "gemini") || msg.Tokens == nil {
			continue
		}
		inp := nonNegInt64(msg.Tokens.Input)
		outTok := nonNegInt64(msg.Tokens.Output)
		cached := nonNegInt64(msg.Tokens.Cached)
		thoughts := nonNegInt64(msg.Tokens.Thoughts)
		tool := nonNegInt64(msg.Tokens.Tool)
		total := nonNegInt64(msg.Tokens.Total)

		// Some Gemini CLI versions report input including cached tokens while
		// computing total = input + output + thoughts + tool. Avoid double-counting.
		if cached > 0 && inp >= cached && total > 0 && total == inp+outTok+thoughts+tool {
			inp -= cached
		}
		if inp == 0 && cached == 0 && outTok == 0 && thoughts == 0 && tool == 0 {
			continue
		}

		ts := parseGeminiTimestamp(msg.Timestamp)
		if ts <= 0 {
			ts = fallbackTS
		}

		model := strings.TrimSpace(msg.Model)
		modelName := model
		if modelName == "" {
			modelName = "Gemini CLI"
		}

		msgID := strings.TrimSpace(msg.ID)
		dedupKey := sessionID + ":" + msgID
		if msgID == "" {
			dedupKey = fmt.Sprintf("%s:idx:%d:%d", sessionID, i, ts)
		}

		out = append(out, cachedGeminiRecord{
			dedupKey: dedupKey,
			rec: CallRecord{
				Source:      geminiCLISource,
				GenIndex:    i,
				Timestamp:   ts,
				InstanceID:  geminiCLISource,
				CascadeID:   sessionID,
				ModelID:     model,
				ModelName:   modelName,
				Input:       inp,
				CacheRead:   cached,
				Output:      outTok + thoughts + tool,
				Thinking:    thoughts,
				ResponseOut: outTok + tool,
			},
		})
	}
	return out
}

func nonNegInt64(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func parseGeminiTimestamp(raw json.RawMessage) int64 {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal([]byte(trimmed), &s); err != nil {
			return 0
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.Unix()
			}
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return normalizeEpochSec(n)
		}
		return 0
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && f > 0 {
		return normalizeEpochSec(int64(f))
	}
	return 0
}

func normalizeEpochSec(n int64) int64 {
	if n <= 0 {
		return 0
	}
	// Treat millisecond/microsecond/nanosecond timestamps sensibly.
	switch {
	case n > 1e17:
		return n / 1e9
	case n > 1e14:
		return n / 1e6
	case n > 1e11:
		return n / 1e3
	default:
		return n
	}
}
