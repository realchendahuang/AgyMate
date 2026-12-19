package telemetry

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

const imageGenUnitCost = 0.04

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type fileSig struct {
	dbMtime  int64
	dbSize   int64
	walMtime int64
	walSize  int64
}

type cachedDB struct {
	sig     fileSig
	records []CallRecord
	images  []ImageEvent
}

type summaryMeta struct {
	InstanceID string
	CascadeID  string
	Title      string
	ParentID   string
	Workspace  string
	Status     string
	StepCount  int
	ModifiedAt string
}

const maxDetailCacheEntries = 64

// Snapshot holds an immutable point-in-time view of parsed telemetry records,
// image events, and conversation summaries. Callers must treat all slices and maps
// inside Snapshot as strictly read-only.
type Snapshot struct {
	instKey     string
	sumGen      uint64
	records     []CallRecord
	images      []ImageEvent
	summaryMeta map[string]summaryMeta
}

type cachedDetail struct {
	sig        fileSig
	mode       string
	pricingGen uint64
	title      string
	workspace  string
	detail     ConversationDetail
	usedAt     int64
}

type inflightCollect struct {
	done   chan struct{}
	snap   *Snapshot
	scanMs float64
}

// Store maintains an incremental read-only SQLite WAL cache across all instances.
// All disk scanning and SQLite IO occur outside snapMu so concurrent readers are
// never blocked behind slow I/O, and unchanged hot-path reads reuse immutable
// Snapshot pointers without copying cached slices or maps.
type Store struct {
	// snapMu protects only atomic pointer swaps (nanosecond critical sections; never I/O).
	snapMu          sync.RWMutex
	latestSnap      *Snapshot
	latestSumKey    string
	latestSumGen    uint64
	latestSumMap    map[string]summaryMeta
	geminiCLITmpDir string

	// sumCollectMu serializes conversation_summaries.db refreshes independently of dbCache.
	sumCollectMu sync.Mutex
	summarySigs  map[string]fileSig
	summaryByDB  map[string][]summaryMeta

	// collectMu serializes conversations/*.db and Gemini CLI session cache updates (outside snapMu).
	collectMu      sync.Mutex
	dbCache        map[string]cachedDB
	geminiCLICache map[string]cachedGeminiFile

	// sfMu coalesces concurrent Snapshot/collect requests for the same instance set.
	sfMu       sync.Mutex
	sfInflight map[string]*inflightCollect

	// detailMu guards the bounded LRU cache for QueryConversationDetail.
	detailMu    sync.RWMutex
	detailCache map[string]cachedDetail
	detailSeq   int64

	labelFn func(string) string
	// parseDBHook allows tests to intercept/observe DB parses deterministically.
	parseDBHook func(instID, dbPath string) ([]CallRecord, []ImageEvent)
}

// NewStore constructs a read-only SQLite telemetry store.
func NewStore(labelFn func(string) string) *Store {
	return &Store{
		dbCache:        make(map[string]cachedDB),
		geminiCLICache: make(map[string]cachedGeminiFile),
		summarySigs:    make(map[string]fileSig),
		summaryByDB:    make(map[string][]summaryMeta),
		sfInflight:     make(map[string]*inflightCollect),
		detailCache:    make(map[string]cachedDetail),
		labelFn:        labelFn,
	}
}

func statSig(dbPath string) fileSig {
	var s fileSig
	if info, err := os.Stat(dbPath); err == nil {
		s.dbMtime = info.ModTime().UnixNano()
		s.dbSize = info.Size()
	}
	if info, err := os.Stat(dbPath + "-wal"); err == nil {
		s.walMtime = info.ModTime().UnixNano()
		s.walSize = info.Size()
	}
	return s
}

func escapeSQLiteURIPath(p string) string {
	s := strings.ReplaceAll(p, "%", "%25")
	s = strings.ReplaceAll(s, "?", "%3F")
	s = strings.ReplaceAll(s, "#", "%23")
	return s
}

func openReadOnlySQLite(dbPath string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1500)", escapeSQLiteURIPath(dbPath))
	con, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	con.SetMaxOpenConns(1)
	con.SetMaxIdleConns(0)
	return con, nil
}

func buildInstListKey(instList []instances.Instance) string {
	var b strings.Builder
	for i, inst := range instList {
		if i > 0 {
			b.WriteByte('\x1e')
		}
		b.WriteString(inst.ID)
		b.WriteByte('=')
		for j, d := range inst.GeminiDirs {
			if j > 0 {
				b.WriteByte('\x1f')
			}
			b.WriteString(d)
		}
	}
	return b.String()
}

// getSummaries incrementally refreshes conversation_summaries.db files outside snapMu
// and returns an immutable read-only map[instID:cascadeID]summaryMeta plus its generation.
func (s *Store) getSummaries(instList []instances.Instance) (map[string]summaryMeta, uint64) {
	type sumTarget struct {
		instID string
		dbPath string
	}
	var targets []sumTarget
	activeDBs := make(map[string]bool)
	var keyBuilder strings.Builder
	for _, inst := range instList {
		for _, gdir := range inst.GeminiDirs {
			sumDB := filepath.Join(gdir, "conversation_summaries.db")
			if _, err := os.Stat(sumDB); err != nil {
				continue
			}
			targets = append(targets, sumTarget{instID: inst.ID, dbPath: sumDB})
			activeDBs[sumDB] = true
			keyBuilder.WriteString(inst.ID)
			keyBuilder.WriteByte('=')
			keyBuilder.WriteString(sumDB)
			keyBuilder.WriteByte('\x1e')
		}
	}
	sumKey := keyBuilder.String()

	s.sumCollectMu.Lock()
	defer s.sumCollectMu.Unlock()

	changed := false
	seenRefreshed := make(map[string]bool, len(activeDBs))
	for _, tgt := range targets {
		if seenRefreshed[tgt.dbPath] {
			continue
		}
		seenRefreshed[tgt.dbPath] = true
		sig := statSig(tgt.dbPath)
		if prev, ok := s.summarySigs[tgt.dbPath]; ok && prev == sig {
			continue
		}
		con, err := openReadOnlySQLite(tgt.dbPath)
		if err != nil {
			continue
		}
		rows, err := con.Query(`SELECT conversation_id, COALESCE(title, ''), COALESCE(parent_conversation_id, ''), COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, '') FROM conversation_summaries`)
		if err == nil {
			var parsed []summaryMeta
			for rows.Next() {
				var cid, title, pid, ws, status, mod string
				var steps int
				if rows.Scan(&cid, &title, &pid, &ws, &status, &steps, &mod) == nil {
					parsed = append(parsed, summaryMeta{
						CascadeID:  cid,
						Title:      title,
						ParentID:   pid,
						Workspace:  cleanWorkspaceURI(ws),
						Status:     status,
						StepCount:  steps,
						ModifiedAt: mod,
					})
				}
			}
			rows.Close()
			s.summaryByDB[tgt.dbPath] = parsed
			s.summarySigs[tgt.dbPath] = sig
			changed = true
		}
		con.Close()
	}

	for staleDB := range s.summarySigs {
		if !activeDBs[staleDB] {
			delete(s.summarySigs, staleDB)
			delete(s.summaryByDB, staleDB)
			changed = true
		}
	}

	s.snapMu.RLock()
	if !changed && s.latestSumKey == sumKey && s.latestSumMap != nil {
		resMap, resGen := s.latestSumMap, s.latestSumGen
		s.snapMu.RUnlock()
		return resMap, resGen
	}
	s.snapMu.RUnlock()

	total := 0
	for _, tgt := range targets {
		total += len(s.summaryByDB[tgt.dbPath])
	}
	nextMap := make(map[string]summaryMeta, total)
	for _, tgt := range targets {
		for _, m := range s.summaryByDB[tgt.dbPath] {
			m.InstanceID = tgt.instID
			nextMap[tgt.instID+":"+m.CascadeID] = m
		}
	}

	s.snapMu.Lock()
	s.latestSumKey = sumKey
	s.latestSumGen++
	gen := s.latestSumGen
	s.latestSumMap = nextMap
	s.snapMu.Unlock()
	return nextMap, gen
}

func cleanWorkspaceURI(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return ""
	}
	if strings.HasPrefix(raw, "[") {
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil && len(arr) > 0 {
			raw = arr[0]
		}
	}
	raw = strings.TrimPrefix(raw, "file://")
	return raw
}

func (s *Store) parseSingleDB(instID, dbPath string) ([]CallRecord, []ImageEvent, bool) {
	base := filepath.Base(dbPath)
	cid := strings.TrimSuffix(base, ".db")
	enumOverrides, _ := loadActivePricingOverrides()

	con, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return nil, nil, false
	}
	defer con.Close()

	type stepEntry struct {
		ts    int64
		sidx  int
		stype int
		u9    protoDict
	}
	stepMap := make(map[string]stepEntry)
	stepIdxTS := make(map[int]int64)
	var imgEvents []ImageEvent
	ok := true

	rows, err := con.Query(`SELECT idx, step_type, metadata FROM steps WHERE metadata IS NOT NULL`)
	if err != nil {
		ok = false
	} else {
		for rows.Next() {
			var idx, stype int
			var meta []byte
			if rows.Scan(&idx, &stype, &meta) != nil {
				continue
			}
			d := parseProtoDict(meta)
			var ts int64
			if b := d.firstBytes(1); len(b) > 0 {
				ts = int64(parseProtoDict(b).firstVarint(1))
			}
			stepIdxTS[idx] = ts
			if b4 := d.firstBytes(4); len(b4) > 0 {
				t4 := parseProtoDict(b4)
				if t4.firstString(2) == "generate_image" {
					imgEvents = append(imgEvents, ImageEvent{
						Timestamp:  ts,
						InstanceID: instID,
						CascadeID:  cid,
					})
				}
			}
			if b9 := d.firstBytes(9); len(b9) > 0 {
				u9 := parseProtoDict(b9)
				botID := u9.firstString(7)
				if botID == "" {
					botID = fmt.Sprintf("step_%d", idx)
				}
				stepMap[botID] = stepEntry{ts: ts, sidx: idx, stype: stype, u9: u9}
			}
		}
		if rows.Err() != nil {
			ok = false
		}
		rows.Close()
	}

	var records []CallRecord
	seenBots := make(map[string]bool)

	grows, err := con.Query(`SELECT idx, data FROM gen_metadata`)
	if err != nil {
		ok = false
	} else {
		for grows.Next() {
			var gidx int
			var blob []byte
			if grows.Scan(&gidx, &blob) != nil {
				continue
			}
			d := parseProtoDict(blob)
			b1 := d.firstBytes(1)
			if len(b1) == 0 {
				continue
			}
			m1 := parseProtoDict(b1)
			var u4 protoDict
			if b4 := m1.firstBytes(4); len(b4) > 0 {
				u4 = parseProtoDict(b4)
			} else {
				u4 = make(protoDict)
			}
			botID := u4.firstString(7)
			if botID == "" {
				botID = fmt.Sprintf("gen_%d", gidx)
			}
			seenBots[botID] = true

			me := m1.firstVarint(3)
			if me == 0 {
				me = u4.firstVarint(1)
			}
			mid := m1.firstString(19)
			mn := m1.firstString(21)

			kv := make(map[string]string)
			for _, f := range m1[20] {
				kvd := parseProtoDict(f.bytes)
				k := kvd.firstString(1)
				v := kvd.firstString(2)
				if k != "" {
					kv[k] = v
				}
			}

			var ts int64
			if se, ok := stepMap[botID]; ok {
				ts = se.ts
			} else if lsiStr, ok := kv["last_step_index"]; ok {
				if lsi, err := strconv.Atoi(lsiStr); err == nil {
					if t, ok := stepIdxTS[lsi]; ok {
						ts = t
					} else if t, ok := stepIdxTS[lsi+1]; ok {
						ts = t
					}
				}
			}

			inp := int64(u4.firstVarint(2))
			out := int64(u4.firstVarint(3))
			cache := int64(u4.firstVarint(5))
			think := int64(u4.firstVarint(9))
			resp := int64(u4.firstVarint(10))
			if inp == 0 && cache == 0 && out == 0 {
				continue
			}

			ttftMs := parseProtoDurationMs(m1.firstBytes(11))
			streamMs := parseProtoDurationMs(m1.firstBytes(12))

			records = append(records, CallRecord{
				Source:      antigravitySource,
				GenIndex:    gidx,
				Timestamp:   ts,
				InstanceID:  instID,
				CascadeID:   cid,
				ModelEnum:   me,
				ModelID:     mid,
				ModelName:   resolveModelNameWithEnums(me, mid, mn, s.labelFn, enumOverrides),
				Input:       inp,
				CacheRead:   cache,
				Output:      out,
				Thinking:    think,
				ResponseOut: resp,
				TTFTMs:      ttftMs,
				StreamMs:    streamMs,
			})
		}
		if grows.Err() != nil {
			ok = false
		}
		grows.Close()
	}

	for botID, se := range stepMap {
		if seenBots[botID] {
			continue
		}
		me := se.u9.firstVarint(1)
		inp := int64(se.u9.firstVarint(2))
		out := int64(se.u9.firstVarint(3))
		cache := int64(se.u9.firstVarint(5))
		think := int64(se.u9.firstVarint(9))
		resp := int64(se.u9.firstVarint(10))
		if inp == 0 && cache == 0 && out == 0 {
			continue
		}
		records = append(records, CallRecord{
			Source:      antigravitySource,
			Timestamp:   se.ts,
			InstanceID:  instID,
			CascadeID:   cid,
			ModelEnum:   me,
			ModelName:   resolveModelNameWithEnums(me, "", "", s.labelFn, enumOverrides),
			Input:       inp,
			CacheRead:   cache,
			Output:      out,
			Thinking:    think,
			ResponseOut: resp,
		})
	}

	return records, imgEvents, ok
}

// LatestSnapshot returns the most recently published immutable snapshot without
// blocking on ongoing disk or SQLite scans. It returns nil before the first collection.
func (s *Store) LatestSnapshot() *Snapshot {
	s.snapMu.RLock()
	snap := s.latestSnap
	s.snapMu.RUnlock()
	return snap
}

// Snapshot returns an up-to-date immutable telemetry snapshot for instList,
// coalescing concurrent callers for the same instance set via singleflight.
func (s *Store) Snapshot(instList []instances.Instance) *Snapshot {
	snap, _ := s.collectSnapshot(instList)
	return snap
}

func (s *Store) collectSnapshot(instList []instances.Instance) (*Snapshot, float64) {
	geminiTmpDir := s.effectiveGeminiCLITmpDir()
	instKey := buildInstListKey(instList) + "\x1d" + geminiTmpDir

	s.sfMu.Lock()
	if in, ok := s.sfInflight[instKey]; ok {
		s.sfMu.Unlock()
		<-in.done
		return in.snap, in.scanMs
	}
	call := &inflightCollect{done: make(chan struct{})}
	s.sfInflight[instKey] = call
	s.sfMu.Unlock()

	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[agymate] error: telemetry collect panicked: %v\n", r)
			if call.snap == nil {
				s.snapMu.RLock()
				fallback := s.latestSnap
				s.snapMu.RUnlock()
				if fallback == nil {
					fallback = &Snapshot{}
				}
				call.snap = fallback
			}
		}
		s.sfMu.Lock()
		delete(s.sfInflight, instKey)
		s.sfMu.Unlock()
		close(call.done)
	}()

	snap, elapsedMs := s.collectLocked(instList, instKey, geminiTmpDir)
	if snap == nil {
		snap = &Snapshot{}
	}
	call.snap = snap
	call.scanMs = elapsedMs
	return snap, elapsedMs
}

func (s *Store) collectLocked(instList []instances.Instance, instKey, geminiTmpDir string) (*Snapshot, float64) {
	t0 := time.Now()
	sumMeta, sumGen := s.getSummaries(instList)

	type dbTarget struct {
		instID string
		path   string
		sig    fileSig
	}
	var targets []dbTarget
	seenPaths := make(map[string]bool)
	seenCIDs := make(map[string]bool)

	for _, inst := range instList {
		for _, gdir := range inst.GeminiDirs {
			matches, err := filepath.Glob(filepath.Join(gdir, "conversations", "*.db"))
			if err != nil {
				continue
			}
			for _, p := range matches {
				cid := strings.TrimSuffix(filepath.Base(p), ".db")
				dedupKey := inst.ID + ":" + cid
				if seenPaths[p] || seenCIDs[dedupKey] {
					continue
				}
				seenPaths[p] = true
				seenCIDs[dedupKey] = true
				targets = append(targets, dbTarget{instID: inst.ID, path: p, sig: statSig(p)})
			}
		}
	}

	s.collectMu.Lock()
	defer s.collectMu.Unlock()

	staleRemoved := false
	for stale := range s.dbCache {
		if !seenPaths[stale] {
			delete(s.dbCache, stale)
			staleRemoved = true
		}
	}

	var dirty []dbTarget
	for _, tgt := range targets {
		if c, ok := s.dbCache[tgt.path]; ok && c.sig == tgt.sig {
			continue
		}
		dirty = append(dirty, tgt)
	}

	geminiRecs, geminiChanged := s.collectGeminiCLIRecords(geminiTmpDir)

	s.snapMu.RLock()
	prev := s.latestSnap
	s.snapMu.RUnlock()

	// Fast unchanged path: zero slice/map allocations or deep copies!
	if prev != nil && prev.instKey == instKey && prev.sumGen == sumGen && !staleRemoved && len(dirty) == 0 && !geminiChanged {
		elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
		return prev, elapsedMs
	}

	if len(dirty) > 0 {
		parseFn := s.parseSingleDB
		if s.parseDBHook != nil {
			hook := s.parseDBHook
			parseFn = func(instID, dbPath string) ([]CallRecord, []ImageEvent, bool) {
				r, im := hook(instID, dbPath)
				return r, im, true
			}
		}
		if len(dirty) == 1 {
			recs, imgs, ok := parseFn(dirty[0].instID, dirty[0].path)
			if ok {
				s.dbCache[dirty[0].path] = cachedDB{sig: dirty[0].sig, records: recs, images: imgs}
			}
		} else {
			type parsedEntry struct {
				path string
				sig  fileSig
				recs []CallRecord
				imgs []ImageEvent
				ok   bool
			}
			results := make([]parsedEntry, len(dirty))
			workers := len(dirty)
			if workers > 4 {
				workers = 4
			}
			jobs := make(chan int, len(dirty))
			for i := range dirty {
				jobs <- i
			}
			close(jobs)
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for idx := range jobs {
						d := dirty[idx]
						recs, imgs, ok := parseFn(d.instID, d.path)
						results[idx] = parsedEntry{path: d.path, sig: d.sig, recs: recs, imgs: imgs, ok: ok}
					}
				}()
			}
			wg.Wait()
			for _, res := range results {
				if res.ok {
					s.dbCache[res.path] = cachedDB{sig: res.sig, records: res.recs, images: res.imgs}
				}
			}
		}
	}

	totalRecs := len(geminiRecs)
	totalImgs := 0
	for _, tgt := range targets {
		if c, ok := s.dbCache[tgt.path]; ok {
			totalRecs += len(c.records)
			totalImgs += len(c.images)
		}
	}
	allRecords := make([]CallRecord, 0, totalRecs)
	allImages := make([]ImageEvent, 0, totalImgs)
	for _, tgt := range targets {
		if c, ok := s.dbCache[tgt.path]; ok {
			allRecords = append(allRecords, c.records...)
			allImages = append(allImages, c.images...)
		}
	}
	if len(geminiRecs) > 0 {
		allRecords = append(allRecords, geminiRecs...)
	}

	nextSnap := &Snapshot{
		instKey:     instKey,
		sumGen:      sumGen,
		records:     allRecords,
		images:      allImages,
		summaryMeta: sumMeta,
	}

	s.snapMu.Lock()
	s.latestSnap = nextSnap
	s.snapMu.Unlock()

	elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
	return nextSnap, elapsedMs
}

func (s *Store) collect(instList []instances.Instance) ([]CallRecord, []ImageEvent, map[string]summaryMeta, float64) {
	snap, elapsedMs := s.collectSnapshot(instList)
	return snap.records, snap.images, snap.summaryMeta, elapsedMs
}

// TelemetryReport is the JSON/CLI payload returned by QueryTelemetry.
type TelemetryReport struct {
	Preset           string               `json:"preset"`
	PresetLabel      string               `json:"presetLabel"`
	Mode             string               `json:"mode"`
	Instance         string               `json:"instance"`
	Workspace        string               `json:"workspace,omitempty"`
	Source           string               `json:"source,omitempty"`
	AvailableSources []string             `json:"availableSources,omitempty"`
	Granularity      string               `json:"granularity"`
	ScanMs           float64              `json:"scanMs"`
	Summary          TelemetrySummary     `json:"summary"`
	BurnRate15m      BurnRate             `json:"burnRate15m"`
	ByModel          []ModelAggregate     `json:"byModel"`
	ByInstance       []InstAggregate      `json:"byInstance"`
	ByAccount        []AccountAggregate   `json:"byAccount"`
	ByWorkspace      []WorkspaceAggregate `json:"byWorkspace"`
	Trend            []TrendBucket        `json:"trend"`
	RecentCalls      []RecentCall         `json:"recentCalls"`
	MonthROI         MonthlyROI           `json:"monthRoi"`
}

// TelemetrySummary totals for the selected time window.
type TelemetrySummary struct {
	Calls              int            `json:"calls"`
	InputTokens        int64          `json:"inputTokens"`
	CacheTokens        int64          `json:"cacheTokens"`
	OutputTokens       int64          `json:"outputTokens"`
	TotalTokens        int64          `json:"totalTokens"`
	CacheHitRate       float64        `json:"cacheHitRate"`
	TotalUSD           float64        `json:"totalUsd"`
	SavedByCacheUSD    float64        `json:"savedByCacheUsd"`
	ImageCalls         int            `json:"imageCalls"`
	ImageUSD           float64        `json:"imageUsd"`
	CacheBustCount     int            `json:"cacheBustCount,omitempty"`
	CompactedTurns     int            `json:"compactedTurns,omitempty"`
	EstimatedWastedUSD float64        `json:"estimatedWastedUsd,omitempty"`
	CostBreakdown      CostComponents `json:"costBreakdown"`
}

// BurnRate estimates live consumption speed over the past 15 minutes.
type BurnRate struct {
	TokensPerMin float64 `json:"tokensPerMin"`
	USDPerHour   float64 `json:"usdPerHour"`
	Calls15m     int     `json:"calls15m"`
}

// MonthlyROI tracks monthly API value equivalent against an optional subscription baseline.
type MonthlyROI struct {
	MainMonthUSD float64 `json:"mainMonthUsd"`
	AllMonthUSD  float64 `json:"allMonthUsd"`
	SubUSD       float64 `json:"subUsd"`
	ROIMultiple  float64 `json:"roiMultiple"`
}

// ModelAggregate aggregates token & cost per model.
type ModelAggregate struct {
	ModelName string  `json:"modelName"`
	Calls     int     `json:"calls"`
	Input     int64   `json:"inputTokens"`
	Cache     int64   `json:"cacheTokens"`
	Output    int64   `json:"outputTokens"`
	Total     int64   `json:"totalTokens"`
	TotalUSD  float64 `json:"totalUsd"`
	SharePct  float64 `json:"sharePct"`
}

// InstAggregate aggregates token & cost per instance.
type InstAggregate struct {
	InstanceID string  `json:"instanceId"`
	Account    string  `json:"account,omitempty"`
	Calls      int     `json:"calls"`
	Input      int64   `json:"inputTokens"`
	Cache      int64   `json:"cacheTokens"`
	Total      int64   `json:"totalTokens"`
	CacheRate  float64 `json:"cacheRate"`
	TotalUSD   float64 `json:"totalUsd"`
}

// AccountAggregate aggregates token & cost per Google account across its client slots.
type AccountAggregate struct {
	Account     string   `json:"account"`
	InstanceIDs []string `json:"instanceIds,omitempty"`
	Calls       int      `json:"calls"`
	Input       int64    `json:"inputTokens"`
	Cache       int64    `json:"cacheTokens"`
	Output      int64    `json:"outputTokens"`
	Total       int64    `json:"totalTokens"`
	CacheRate   float64  `json:"cacheRate"`
	TotalUSD    float64  `json:"totalUsd"`
}

// WorkspaceAggregate aggregates token, cost, cache efficiency, and subagent rollup per project workspace.
type WorkspaceAggregate struct {
	Workspace     string  `json:"workspace"`
	Name          string  `json:"name"`
	Calls         int     `json:"calls"`
	Sessions      int     `json:"sessions"`
	SubagentCalls int     `json:"subagentCalls,omitempty"`
	Input         int64   `json:"inputTokens"`
	Cache         int64   `json:"cacheTokens"`
	Output        int64   `json:"outputTokens"`
	Total         int64   `json:"totalTokens"`
	CacheRate     float64 `json:"cacheRate"`
	TotalUSD      float64 `json:"totalUsd"`
	SavedUSD      float64 `json:"savedUsd"`
	SharePct      float64 `json:"sharePct"`
	TopModel      string  `json:"topModel,omitempty"`
	LastActiveAt  int64   `json:"lastActiveAt,omitempty"`
}

// TrendBucket represents one chart bar in the selected time preset.
type TrendBucket struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Input    int64   `json:"inputTokens"`
	Cache    int64   `json:"cacheTokens"`
	Output   int64   `json:"outputTokens"`
	TotalUSD float64 `json:"totalUsd"`
	Calls    int     `json:"calls"`
}

// RecentCall describes one recent LLM call for the live feed table.
type RecentCall struct {
	Source        string  `json:"source,omitempty"`
	Timestamp     int64   `json:"timestamp"`
	TimeStr       string  `json:"timeStr"`
	InstanceID    string  `json:"instanceId"`
	Account       string  `json:"account,omitempty"`
	CascadeID     string  `json:"cascadeId"`
	Title         string  `json:"title"`
	Workspace     string  `json:"workspace,omitempty"`
	WorkspaceName string  `json:"workspaceName,omitempty"`
	ModelName     string  `json:"modelName"`
	Input         int64   `json:"inputTokens"`
	Cache         int64   `json:"cacheTokens"`
	Output        int64   `json:"outputTokens"`
	Thinking      int64   `json:"thinkingTokens,omitempty"`
	Response      int64   `json:"responseTokens,omitempty"`
	TTFTMs        int64   `json:"ttftMs,omitempty"`
	StreamMs      int64   `json:"streamMs,omitempty"`
	TotalMs       int64   `json:"totalMs,omitempty"`
	TPS           float64 `json:"tps,omitempty"`
	PrefillTPS    float64 `json:"prefillTps,omitempty"`
	USD           float64 `json:"usd"`
}

func buildAccountLookup(instList []instances.Instance) (map[string]string, map[string]string) {
	acctByInst := make(map[string]string, len(instList))
	labelByInst := make(map[string]string, len(instList))
	for _, inst := range instList {
		acctByInst[inst.ID] = strings.TrimSpace(inst.Account)
		labelByInst[inst.ID] = strings.TrimSpace(inst.Label)
	}
	return acctByInst, labelByInst
}

func matchesFilter(instID, account, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == "all" {
		return true
	}
	if strings.HasPrefix(filter, "acct:") {
		target := strings.TrimSpace(strings.TrimPrefix(filter, "acct:"))
		if target == "" {
			return true
		}
		return account != "" && strings.EqualFold(strings.TrimSpace(account), target)
	}
	return instID == filter
}

func normalizeWorkspacePath(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return ""
	}
	if len(ws) > 1 {
		ws = strings.TrimRight(ws, "/\\")
	}
	return ws
}

func workspaceDisplayName(ws string) string {
	ws = normalizeWorkspacePath(ws)
	if ws == "" {
		return "Unassigned"
	}
	base := filepath.Base(ws)
	if base == "" || base == "." || base == "/" {
		return ws
	}
	return base
}

func resolveEffectiveWorkspace(metas map[string]summaryMeta, instID, cascadeID string) (string, bool) {
	m, ok := metas[instID+":"+cascadeID]
	if !ok {
		return "", false
	}
	isSubagent := strings.TrimSpace(m.ParentID) != ""
	cur := m
	visited := make(map[string]bool, 4)
	for hop := 0; hop < 8; hop++ {
		if ws := normalizeWorkspacePath(cur.Workspace); ws != "" {
			return ws, isSubagent
		}
		pid := strings.TrimSpace(cur.ParentID)
		if pid == "" || visited[pid] {
			break
		}
		visited[pid] = true
		next, exists := metas[instID+":"+pid]
		if !exists {
			break
		}
		cur = next
	}
	return "", isSubagent
}

func matchesWorkspaceFilter(ws, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == "all" {
		return true
	}
	normWS := normalizeWorkspacePath(ws)
	if filter == "__unassigned__" {
		return normWS == ""
	}
	return strings.EqualFold(normWS, normalizeWorkspacePath(filter))
}

func estimateCacheBustWasteUSD(modelName, modelID string, inp, cache int64, mode string) float64 {
	return estimateCacheBustWasteUSDWithPricing(PricingForModel(modelName, modelID), inp, cache, mode)
}

func estimateCacheBustWasteUSDWithPricing(p ModelPricing, inp, cache int64, mode string) float64 {
	prompt := inp + cache
	if prompt <= 0 {
		return 0
	}
	actual := computeCallCostWithPricing(p, inp, cache, 0, 0, 0, mode)
	targetCache := int64(float64(prompt) * 0.85)
	targetInp := prompt - targetCache
	baseline := computeCallCostWithPricing(p, targetInp, targetCache, 0, 0, 0, mode)
	waste := (actual.InputUSD + actual.CacheUSD) - (baseline.InputUSD + baseline.CacheUSD)
	if waste < 0 {
		return 0
	}
	return waste
}

// TodaySavedByCacheUSD computes today's cache savings for instFilter directly from
// an immutable Snapshot without building a full TelemetryReport.
func (snap *Snapshot) TodaySavedByCacheUSD(instList []instances.Instance, mode, instFilter string, now time.Time) float64 {
	if snap == nil || len(snap.records) == 0 {
		return 0
	}
	if mode == "" {
		mode = "std"
	}
	if mode == "nc_std" || mode == "nc_promo" {
		return 0
	}
	startTS, endTS, _, _ := resolveBounds("today", now)
	acctByInst, _ := buildAccountLookup(instList)
	pr := newPricingResolver()

	var totalSaved float64
	for _, r := range snap.records {
		if r.CacheRead <= 0 || r.Timestamp < startTS || r.Timestamp > endTS {
			continue
		}
		if !matchesFilter(r.InstanceID, acctByInst[r.InstanceID], instFilter) {
			continue
		}
		p := pr.PricingForModel(r.ModelName, r.ModelID)
		rIn, rCache, _ := ratesForMode(p, mode)
		saved := float64(r.CacheRead) * (rIn - rCache) / 1_000_000.0
		if saved > 0 {
			totalSaved += saved
		}
	}
	return totalSaved
}

// QueryTelemetry computes aggregated token telemetry and API valuation.
func (s *Store) QueryTelemetry(instList []instances.Instance, preset, mode, instanceFilter string, ultraSubUSD float64) TelemetryReport {
	return s.QueryTelemetryFiltered(instList, preset, mode, instanceFilter, "all", ultraSubUSD)
}

// QueryTelemetryFiltered computes aggregated token telemetry, per-workspace rollup, and cache health
// with optional account/instance and project workspace filtering.
func (s *Store) QueryTelemetryFiltered(instList []instances.Instance, preset, mode, instanceFilter, workspaceFilter string, ultraSubUSD float64) TelemetryReport {
	return s.QueryTelemetryBySource(instList, preset, mode, instanceFilter, workspaceFilter, "", ultraSubUSD)
}

// QueryTelemetryBySource computes aggregated token telemetry filtered by source
// ("", "all", "antigravity", or "gemini-cli") in addition to account/instance and workspace filters.
func (s *Store) QueryTelemetryBySource(instList []instances.Instance, preset, mode, instanceFilter, workspaceFilter, sourceFilter string, ultraSubUSD float64) TelemetryReport {
	if preset == "" {
		preset = "today"
	}
	if mode == "" {
		mode = "std"
	}
	workspaceFilter = strings.TrimSpace(workspaceFilter)
	if workspaceFilter == "" {
		workspaceFilter = "all"
	}
	normSource := NormalizeSource(sourceFilter)
	if ultraSubUSD < 0 {
		ultraSubUSD = 0
	}

	snap, scanMs := s.collectSnapshot(instList)
	records, imgs, metas := snap.records, snap.images, snap.summaryMeta

	var hasAgy, hasGemini bool
	if len(imgs) > 0 {
		hasAgy = true
	}
	for _, r := range records {
		if recordSource(r.Source) == geminiCLISource {
			hasGemini = true
		} else {
			hasAgy = true
		}
		if hasAgy && hasGemini {
			break
		}
	}
	var availableSources []string
	if hasAgy {
		availableSources = append(availableSources, antigravitySource)
	}
	if hasGemini {
		availableSources = append(availableSources, geminiCLISource)
	}
	pr := newPricingResolver()
	now := time.Now()
	nowUnix := now.Unix()
	startTS, endTS, presetLabel, gran := resolveBounds(preset, now)

	// Month ROI calculation across current calendar month
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Unix()
	var mainMonthUSD, allMonthUSD float64
	// 15m burn rate
	cut15m := nowUnix - 900
	var tokens15m int64
	var usd15m float64
	var calls15m int

	type modelBucket struct {
		calls int
		in    int64
		cache int64
		out   int64
		usd   float64
	}
	type wsBucket struct {
		agg        WorkspaceAggregate
		sessionSet map[string]bool
		modelCost  map[string]float64
	}
	type recentCandidate struct {
		rec   CallRecord
		acct  string
		effWS string
		usd   float64
	}
	modelMap := make(map[string]*modelBucket)
	instMap := make(map[string]*InstAggregate)
	acctMap := make(map[string]*AccountAggregate)
	acctInstSet := make(map[string]map[string]bool)
	wsMap := make(map[string]*wsBucket)
	trendMap := make(map[string]*TrendBucket)
	acctByInst, labelByInst := buildAccountLookup(instList)

	var summary TelemetrySummary
	var recentCands []recentCandidate
	var windowFilteredRecords []CallRecord
	var totalWorkspaceUSD float64

	for _, r := range records {
		if !matchesSource(r.Source, normSource) {
			continue
		}
		acct := acctByInst[r.InstanceID]
		inMonth := r.Timestamp >= monthStart && r.Timestamp <= nowUnix
		instMatch := matchesFilter(r.InstanceID, acct, instanceFilter)
		if !inMonth && !instMatch {
			continue
		}

		var effWS string
		var isSubagent, wsMatch, in15m, inWindow bool
		if instMatch {
			inWindow = r.Timestamp >= startTS && r.Timestamp <= endTS
			is15mTS := r.Timestamp >= cut15m && r.Timestamp <= nowUnix
			if inWindow || is15mTS {
				effWS, isSubagent = resolveEffectiveWorkspace(metas, r.InstanceID, r.CascadeID)
				wsMatch = matchesWorkspaceFilter(effWS, workspaceFilter)
				in15m = wsMatch && is15mTS
			}
		}

		if !inMonth && !in15m && !inWindow {
			continue
		}

		// Compute cost and cache savings at most ONCE per record, using cached pricing lookup.
		p := pr.PricingForModel(r.ModelName, r.ModelID)
		cc, savedUSD := computeCallCostAndSavings(p, r.Input, r.CacheRead, r.Output, r.Thinking, r.ResponseOut, mode)

		if inMonth {
			allMonthUSD += cc.TotalUSD
			if r.InstanceID == "main" {
				mainMonthUSD += cc.TotalUSD
			}
		}

		if !instMatch {
			continue
		}

		if in15m {
			tokens15m += r.Input + r.CacheRead + r.Output
			usd15m += cc.TotalUSD
			calls15m++
		}

		if !inWindow {
			continue
		}

		// Always aggregate ByWorkspace across the preset (after instanceFilter) so users
		// can switch between projects cleanly even while drilled into one workspace.
		wsKey := effWS
		wb := wsMap[wsKey]
		if wb == nil {
			wb = &wsBucket{
				agg: WorkspaceAggregate{
					Workspace: effWS,
					Name:      workspaceDisplayName(effWS),
				},
				sessionSet: make(map[string]bool),
				modelCost:  make(map[string]float64),
			}
			wsMap[wsKey] = wb
		}
		wb.agg.Calls++
		if isSubagent {
			wb.agg.SubagentCalls++
		}
		wb.agg.Input += r.Input
		wb.agg.Cache += r.CacheRead
		wb.agg.Output += r.Output
		wb.agg.Total += r.Input + r.CacheRead + r.Output
		wb.agg.TotalUSD += cc.TotalUSD
		wb.agg.SavedUSD += savedUSD
		if r.Timestamp > wb.agg.LastActiveAt {
			wb.agg.LastActiveAt = r.Timestamp
		}
		// Count top-level session IDs when available; fall back to cascade ID.
		sessKey := r.InstanceID + ":" + r.CascadeID
		if m, ok := metas[sessKey]; ok && strings.TrimSpace(m.ParentID) != "" {
			sessKey = r.InstanceID + ":" + strings.TrimSpace(m.ParentID)
		}
		wb.sessionSet[sessKey] = true
		wb.modelCost[r.ModelName] += cc.TotalUSD
		totalWorkspaceUSD += cc.TotalUSD

		if !wsMatch {
			continue
		}

		windowFilteredRecords = append(windowFilteredRecords, r)

		summary.Calls++
		summary.InputTokens += r.Input
		summary.CacheTokens += r.CacheRead
		summary.OutputTokens += r.Output
		summary.TotalTokens += r.Input + r.CacheRead + r.Output
		summary.TotalUSD += cc.TotalUSD
		summary.SavedByCacheUSD += savedUSD
		summary.CostBreakdown.InputUSD += cc.InputUSD
		summary.CostBreakdown.CacheUSD += cc.CacheUSD
		summary.CostBreakdown.OutputUSD += cc.OutputUSD
		summary.CostBreakdown.ThinkingUSD += cc.ThinkingUSD
		summary.CostBreakdown.TotalUSD += cc.TotalUSD

		mb := modelMap[r.ModelName]
		if mb == nil {
			mb = &modelBucket{}
			modelMap[r.ModelName] = mb
		}
		mb.calls++
		mb.in += r.Input
		mb.cache += r.CacheRead
		mb.out += r.Output
		mb.usd += cc.TotalUSD

		ia := instMap[r.InstanceID]
		if ia == nil {
			ia = &InstAggregate{
				InstanceID: r.InstanceID,
				Account:    acct,
			}
			instMap[r.InstanceID] = ia
		}
		ia.Calls++
		ia.Input += r.Input
		ia.Cache += r.CacheRead
		ia.Total += r.Input + r.CacheRead + r.Output
		ia.TotalUSD += cc.TotalUSD

		acctDisplay := acct
		if acctDisplay == "" {
			if lbl := labelByInst[r.InstanceID]; lbl != "" {
				acctDisplay = lbl
			} else {
				acctDisplay = r.InstanceID
			}
		}
		acctKey := strings.ToLower(acct)
		if acctKey == "" {
			acctKey = "slot:" + r.InstanceID
		}
		aa := acctMap[acctKey]
		if aa == nil {
			aa = &AccountAggregate{Account: acctDisplay}
			acctMap[acctKey] = aa
			acctInstSet[acctKey] = make(map[string]bool)
		}
		aa.Calls++
		aa.Input += r.Input
		aa.Cache += r.CacheRead
		aa.Output += r.Output
		aa.Total += r.Input + r.CacheRead + r.Output
		aa.TotalUSD += cc.TotalUSD
		acctInstSet[acctKey][r.InstanceID] = true

		bKey, bLabel := bucketForTimestamp(r.Timestamp, gran, now.Location())
		tb := trendMap[bKey]
		if tb == nil {
			tb = &TrendBucket{Key: bKey, Label: bLabel}
			trendMap[bKey] = tb
		}
		tb.Input += r.Input
		tb.Cache += r.CacheRead
		tb.Output += r.Output
		tb.TotalUSD += cc.TotalUSD
		tb.Calls++

		recentCands = append(recentCands, recentCandidate{
			rec:   r,
			acct:  acct,
			effWS: effWS,
			usd:   cc.TotalUSD,
		})
	}

	// Compute window-level compaction & cache-bust health metrics from chronological per-cascade turns.
	if len(windowFilteredRecords) > 0 {
		sort.Slice(windowFilteredRecords, func(i, j int) bool {
			a, b := windowFilteredRecords[i], windowFilteredRecords[j]
			if a.InstanceID != b.InstanceID {
				return a.InstanceID < b.InstanceID
			}
			if a.CascadeID != b.CascadeID {
				return a.CascadeID < b.CascadeID
			}
			if a.Timestamp == b.Timestamp {
				return a.GenIndex < b.GenIndex
			}
			return a.Timestamp < b.Timestamp
		})
		var prevKey, prevModel string
		var prevPrompt int64
		var prevCachePct float64
		for _, r := range windowFilteredRecords {
			ckey := r.InstanceID + ":" + r.CascadeID
			if ckey != prevKey {
				prevKey = ckey
				prevModel = ""
				prevPrompt = 0
				prevCachePct = 0
			}
			prompt := r.Input + r.CacheRead
			cachePct := 0.0
			if prompt > 0 {
				cachePct = float64(r.CacheRead) * 100.0 / float64(prompt)
			}
			compacted := prevPrompt > 0 && prevPrompt-prompt > 5000 && float64(prompt) <= float64(prevPrompt)*0.75
			if compacted {
				summary.CompactedTurns++
			}
			if !compacted && prevPrompt >= 15000 && prompt >= 15000 && cachePct < 40.0 && (prevCachePct >= 70.0 || (prevModel != "" && prevModel != r.ModelName)) {
				summary.CacheBustCount++
				summary.EstimatedWastedUSD += estimateCacheBustWasteUSDWithPricing(pr.PricingForModel(r.ModelName, r.ModelID), r.Input, r.CacheRead, mode)
			}
			prevPrompt = prompt
			prevCachePct = cachePct
			prevModel = r.ModelName
		}
	}

	for _, img := range imgs {
		if !matchesSource(antigravitySource, normSource) {
			break
		}
		if !matchesFilter(img.InstanceID, acctByInst[img.InstanceID], instanceFilter) {
			continue
		}
		if img.Timestamp >= monthStart && img.Timestamp <= now.Unix() {
			allMonthUSD += imageGenUnitCost
			if img.InstanceID == "main" {
				mainMonthUSD += imageGenUnitCost
			}
		}
		if workspaceFilter != "all" {
			continue
		}
		if img.Timestamp >= startTS && img.Timestamp <= endTS {
			summary.ImageCalls++
			summary.ImageUSD += imageGenUnitCost
			summary.TotalUSD += imageGenUnitCost
			summary.CostBreakdown.TotalUSD += imageGenUnitCost
		}
	}

	if promptDenom := summary.InputTokens + summary.CacheTokens; promptDenom > 0 {
		summary.CacheHitRate = float64(summary.CacheTokens) * 100.0 / float64(promptDenom)
	}
	if summary.SavedByCacheUSD < 0 {
		summary.SavedByCacheUSD = 0
	}

	byModel := make([]ModelAggregate, 0, len(modelMap))
	for name, mb := range modelMap {
		tot := mb.in + mb.cache + mb.out
		var share float64
		if summary.TotalUSD > 0 {
			share = mb.usd * 100.0 / summary.TotalUSD
		}
		byModel = append(byModel, ModelAggregate{
			ModelName: name,
			Calls:     mb.calls,
			Input:     mb.in,
			Cache:     mb.cache,
			Output:    mb.out,
			Total:     tot,
			TotalUSD:  mb.usd,
			SharePct:  share,
		})
	}
	sort.Slice(byModel, func(i, j int) bool { return byModel[i].TotalUSD > byModel[j].TotalUSD })

	byInst := make([]InstAggregate, 0, len(instMap))
	for _, ia := range instMap {
		if den := ia.Input + ia.Cache; den > 0 {
			ia.CacheRate = float64(ia.Cache) * 100.0 / float64(den)
		}
		byInst = append(byInst, *ia)
	}
	sort.Slice(byInst, func(i, j int) bool { return byInst[i].TotalUSD > byInst[j].TotalUSD })

	byAcct := make([]AccountAggregate, 0, len(acctMap))
	for key, aa := range acctMap {
		if den := aa.Input + aa.Cache; den > 0 {
			aa.CacheRate = float64(aa.Cache) * 100.0 / float64(den)
		}
		for instID := range acctInstSet[key] {
			aa.InstanceIDs = append(aa.InstanceIDs, instID)
		}
		sort.Strings(aa.InstanceIDs)
		byAcct = append(byAcct, *aa)
	}
	sort.Slice(byAcct, func(i, j int) bool { return byAcct[i].TotalUSD > byAcct[j].TotalUSD })

	byWS := make([]WorkspaceAggregate, 0, len(wsMap))
	for _, wb := range wsMap {
		wb.agg.Sessions = len(wb.sessionSet)
		if den := wb.agg.Input + wb.agg.Cache; den > 0 {
			wb.agg.CacheRate = float64(wb.agg.Cache) * 100.0 / float64(den)
		}
		if totalWorkspaceUSD > 0 {
			wb.agg.SharePct = wb.agg.TotalUSD * 100.0 / totalWorkspaceUSD
		}
		var topModel string
		var topCost float64
		for mn, mc := range wb.modelCost {
			if mc > topCost || (mc == topCost && mn < topModel) {
				topCost = mc
				topModel = mn
			}
		}
		wb.agg.TopModel = topModel
		byWS = append(byWS, wb.agg)
	}
	sort.Slice(byWS, func(i, j int) bool {
		if byWS[i].TotalUSD == byWS[j].TotalUSD {
			return byWS[i].Calls > byWS[j].Calls
		}
		return byWS[i].TotalUSD > byWS[j].TotalUSD
	})

	trend := make([]TrendBucket, 0, len(trendMap))
	for _, tb := range trendMap {
		trend = append(trend, *tb)
	}
	sort.Slice(trend, func(i, j int) bool { return trend[i].Key < trend[j].Key })

	sort.Slice(recentCands, func(i, j int) bool { return recentCands[i].rec.Timestamp > recentCands[j].rec.Timestamp })
	if len(recentCands) > 30 {
		recentCands = recentCands[:30]
	}
	recent := make([]RecentCall, 0, len(recentCands))
	for _, cand := range recentCands {
		r := cand.rec
		title := metas[r.InstanceID+":"+r.CascadeID].Title
		if title == "" {
			title = r.CascadeID
			if len(title) > 8 {
				title = title[:8]
			}
		}
		sm := computeSpeedMetrics(r.Input, r.CacheRead, r.Output, r.ResponseOut, r.TTFTMs, r.StreamMs)
		timeStr := ""
		if r.Timestamp > 0 {
			timeStr = time.Unix(r.Timestamp, 0).Format("01-02 15:04:05")
		}
		recent = append(recent, RecentCall{
			Source:        recordSource(r.Source),
			Timestamp:     r.Timestamp,
			TimeStr:       timeStr,
			InstanceID:    r.InstanceID,
			Account:       cand.acct,
			CascadeID:     r.CascadeID,
			Title:         title,
			Workspace:     cand.effWS,
			WorkspaceName: workspaceDisplayName(cand.effWS),
			ModelName:     r.ModelName,
			Input:         r.Input,
			Cache:         r.CacheRead,
			Output:        r.Output,
			Thinking:      r.Thinking,
			Response:      r.ResponseOut,
			TTFTMs:        r.TTFTMs,
			StreamMs:      r.StreamMs,
			TotalMs:       sm.TotalMs,
			TPS:           sm.TPS,
			PrefillTPS:    sm.PrefillTPS,
			USD:           cand.usd,
		})
	}

	wsOut := ""
	if workspaceFilter != "all" {
		wsOut = workspaceFilter
	}
	srcOut := "all"
	if normSource != "" {
		srcOut = normSource
	}

	return TelemetryReport{
		Preset:           preset,
		PresetLabel:      presetLabel,
		Mode:             mode,
		Instance:         instanceFilter,
		Workspace:        wsOut,
		Source:           srcOut,
		AvailableSources: availableSources,
		Granularity:      gran,
		ScanMs:           scanMs,
		Summary:          summary,
		BurnRate15m: BurnRate{
			TokensPerMin: float64(tokens15m) / 15.0,
			USDPerHour:   usd15m * 4.0,
			Calls15m:     calls15m,
		},
		ByModel:     byModel,
		ByInstance:  byInst,
		ByAccount:   byAcct,
		ByWorkspace: byWS,
		Trend:       trend,
		RecentCalls: recent,
		MonthROI: func() MonthlyROI {
			roiMult := 0.0
			if ultraSubUSD > 0 {
				roiMult = allMonthUSD / ultraSubUSD
			}
			return MonthlyROI{
				MainMonthUSD: mainMonthUSD,
				AllMonthUSD:  allMonthUSD,
				SubUSD:       ultraSubUSD,
				ROIMultiple:  roiMult,
			}
		}(),
	}
}

func csvSafeCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

// ExportCSV renders the telemetry project/model breakdown & recent calls as a UTF-8 BOM CSV.
func (s *Store) ExportCSV(rep TelemetryReport) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Type", "Name/Time", "Instance", "Calls", "InputTokens", "CacheTokens", "OutputTokens", "TotalUSD"})
	for _, ws := range rep.ByWorkspace {
		_ = w.Write([]string{
			"Workspace",
			csvSafeCell(ws.Name),
			csvSafeCell(rep.Instance),
			strconv.Itoa(ws.Calls),
			strconv.FormatInt(ws.Input, 10),
			strconv.FormatInt(ws.Cache, 10),
			strconv.FormatInt(ws.Output, 10),
			fmt.Sprintf("%.4f", ws.TotalUSD),
		})
	}
	for _, m := range rep.ByModel {
		_ = w.Write([]string{
			"Model",
			csvSafeCell(m.ModelName),
			csvSafeCell(rep.Instance),
			strconv.Itoa(m.Calls),
			strconv.FormatInt(m.Input, 10),
			strconv.FormatInt(m.Cache, 10),
			strconv.FormatInt(m.Output, 10),
			fmt.Sprintf("%.4f", m.TotalUSD),
		})
	}
	for _, rc := range rep.RecentCalls {
		_ = w.Write([]string{
			"Call",
			csvSafeCell(strings.TrimSpace(rc.TimeStr + " " + rc.Title)),
			csvSafeCell(rc.InstanceID),
			"1",
			strconv.FormatInt(rc.Input, 10),
			strconv.FormatInt(rc.Cache, 10),
			strconv.FormatInt(rc.Output, 10),
			fmt.Sprintf("%.4f", rc.USD),
		})
	}
	w.Flush()
	return buf.Bytes()
}

func resolveBounds(preset string, now time.Time) (startTS, endTS int64, label, gran string) {
	loc := now.Location()
	endTS = now.Unix()
	switch preset {
	case "last_1h":
		return endTS - 3600, endTS, "最近 1 小时", "5m"
	case "last_5h":
		return endTS - 5*3600, endTS, "最近 5 小时", "15m"
	case "last_24h":
		return endTS - 86400, endTS, "最近 24 小时", "1h"
	case "since_monday":
		wd := (int(now.Weekday()) + 6) % 7
		mon := time.Date(now.Year(), now.Month(), now.Day()-wd, 0, 0, 0, 0, loc)
		return mon.Unix(), endTS, fmt.Sprintf("本周 (%s 起)", mon.Format("01-02")), "1d"
	case "last_7d":
		return endTS - 7*86400, endTS, "最近 7 天", "1d"
	case "last_30d":
		return endTS - 30*86400, endTS, "最近 30 天", "1d"
	case "yesterday":
		day := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, loc)
		dayEnd := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		return day.Unix(), dayEnd.Unix() - 1, fmt.Sprintf("昨日 (%s)", day.Format("01-02")), "1h"
	case "this_month":
		mStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		return mStart.Unix(), endTS, fmt.Sprintf("本月 (%s 起)", mStart.Format("01-02")), "1d"
	case "all", "all_time":
		return 0, endTS, "全部历史", "1d"
	default: // "today"
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		return day.Unix(), endTS, fmt.Sprintf("今日 (%s)", day.Format("01-02")), "1h"
	}
}

func bucketForTimestamp(ts int64, gran string, loc *time.Location) (string, string) {
	t := time.Unix(ts, 0).In(loc)
	switch gran {
	case "5m":
		m := (t.Minute() / 5) * 5
		b := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), m, 0, 0, loc)
		return b.Format("2006-01-02 15:04"), b.Format("15:04")
	case "15m":
		m := (t.Minute() / 15) * 15
		b := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), m, 0, 0, loc)
		return b.Format("2006-01-02 15:04"), b.Format("15:04")
	case "1h":
		return t.Format("2006-01-02 15"), t.Format("15:00")
	default:
		return t.Format("2006-01-02"), t.Format("01-02")
	}
}

// SearchHit represents one matched conversation across instances.
type SearchHit struct {
	InstanceID string `json:"instanceId"`
	Account    string `json:"account,omitempty"`
	CascadeID  string `json:"cascadeId"`
	Title      string `json:"title"`
	Workspace  string `json:"workspace"`
	Status     string `json:"status"`
	StepCount  int    `json:"stepCount"`
	ModifiedAt string `json:"modifiedAt"`
	Snippet    string `json:"snippet,omitempty"`
}

// SearchConversations queries FTS5 (and falls back to LIKE) across all instances'
// conversation_summaries.db in strictly read-only mode.
func (s *Store) SearchConversations(ctx context.Context, instList []instances.Instance, query, instFilter string, limit int) []SearchHit {
	return s.SearchConversationsFiltered(ctx, instList, query, instFilter, "all", limit)
}

// SearchConversationsFiltered queries conversations with optional instance/account and project workspace filtering.
func (s *Store) SearchConversationsFiltered(ctx context.Context, instList []instances.Instance, query, instFilter, workspaceFilter string, limit int) []SearchHit {
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	query = strings.TrimSpace(query)
	workspaceFilter = strings.TrimSpace(workspaceFilter)

	// Fast path for empty query: serve directly from mtime-cached immutable summaryMeta
	// instead of reopening every instance's conversation_summaries.db on each request.
	if query == "" {
		metas, _ := s.getSummaries(instList)
		acctByInst, _ := buildAccountLookup(instList)
		allowedInst := make(map[string]bool, len(instList))
		for _, inst := range instList {
			if matchesFilter(inst.ID, acctByInst[inst.ID], instFilter) {
				allowedInst[inst.ID] = true
			}
		}
		var hits []SearchHit
		for _, m := range metas {
			if !allowedInst[m.InstanceID] || strings.TrimSpace(m.ParentID) != "" {
				continue
			}
			if !matchesWorkspaceFilter(m.Workspace, workspaceFilter) {
				continue
			}
			hits = append(hits, SearchHit{
				InstanceID: m.InstanceID,
				Account:    acctByInst[m.InstanceID],
				CascadeID:  m.CascadeID,
				Title:      m.Title,
				Workspace:  m.Workspace,
				Status:     m.Status,
				StepCount:  m.StepCount,
				ModifiedAt: m.ModifiedAt,
			})
		}
		sort.Slice(hits, func(i, j int) bool {
			return hits[i].ModifiedAt > hits[j].ModifiedAt
		})
		if len(hits) > limit {
			hits = hits[:limit]
		}
		return hits
	}

	fetchLimit := limit
	if workspaceFilter != "" && workspaceFilter != "all" {
		fetchLimit = limit * 5
		if fetchLimit < 200 {
			fetchLimit = 200
		}
	}
	var hits []SearchHit
	seen := make(map[string]bool)

	for _, inst := range instList {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		acct := strings.TrimSpace(inst.Account)
		if !matchesFilter(inst.ID, acct, instFilter) {
			continue
		}
		for _, gdir := range inst.GeminiDirs {
			if ctx != nil && ctx.Err() != nil {
				break
			}
			sumDB := filepath.Join(gdir, "conversation_summaries.db")
			if _, err := os.Stat(sumDB); err != nil {
				continue
			}
			con, err := openReadOnlySQLite(sumDB)
			if err != nil {
				continue
			}

			ftsQuery := sanitizeFTS5Query(query)
			snipMap := make(map[string]string)
			var matchedIDs []string
			if ftsQuery != "" {
				rows, err := con.QueryContext(ctx,
					`SELECT conversation_id, snippet(conversations_fts, 13, '', '', '...', 18)
					 FROM conversations_fts
					 WHERE conversations_fts MATCH ?
					 ORDER BY last_modified_time DESC LIMIT ?`, ftsQuery, fetchLimit*2)
				if err == nil {
					for rows.Next() {
						var cid, snip string
						if rows.Scan(&cid, &snip) == nil {
							if _, exists := snipMap[cid]; !exists {
								snipMap[cid] = strings.TrimSpace(snip)
								matchedIDs = append(matchedIDs, cid)
							}
						}
					}
					rows.Close()
				}
			}

			// Fallback LIKE search on title / workspace_uris (matching top-level conversations only)
			escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
			likePattern := "%" + escaped + "%"
			lrows, err := con.QueryContext(ctx,
				`SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, '')
				 FROM conversation_summaries
				 WHERE COALESCE(parent_conversation_id, '') = '' AND (title LIKE ? ESCAPE '\' OR workspace_uris LIKE ? ESCAPE '\')
				 ORDER BY last_modified_time DESC LIMIT ?`, likePattern, likePattern, fetchLimit)
			if err == nil {
				for lrows.Next() {
					var h SearchHit
					var ws string
					if lrows.Scan(&h.CascadeID, &h.Title, &ws, &h.Status, &h.StepCount, &h.ModifiedAt) == nil {
						cleanWS := cleanWorkspaceURI(ws)
						if !matchesWorkspaceFilter(cleanWS, workspaceFilter) {
							continue
						}
						key := inst.ID + ":" + h.CascadeID
						if seen[key] {
							continue
						}
						seen[key] = true
						h.InstanceID = inst.ID
						h.Account = acct
						h.Workspace = cleanWS
						h.Snippet = snipMap[h.CascadeID]
						hits = append(hits, h)
					}
				}
				lrows.Close()
			}

			// Batch-fetch FTS-matched summaries via IN (...) instead of N+1 per-row queries.
			unseenIDs := make([]string, 0, len(matchedIDs))
			for _, cid := range matchedIDs {
				if !seen[inst.ID+":"+cid] {
					unseenIDs = append(unseenIDs, cid)
				}
			}
			const batchSize = 200
			for start := 0; start < len(unseenIDs); start += batchSize {
				end := start + batchSize
				if end > len(unseenIDs) {
					end = len(unseenIDs)
				}
				batch := unseenIDs[start:end]
				placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
				args := make([]any, len(batch))
				for i, cid := range batch {
					args[i] = cid
				}
				brows, berr := con.QueryContext(ctx,
					`SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, ''), COALESCE(parent_conversation_id, '')
					 FROM conversation_summaries WHERE conversation_id IN (`+placeholders+`)`, args...)
				if berr != nil {
					continue
				}
				for brows.Next() {
					var h SearchHit
					var ws, pid string
					if brows.Scan(&h.CascadeID, &h.Title, &ws, &h.Status, &h.StepCount, &h.ModifiedAt, &pid) == nil && pid == "" {
						cleanWS := cleanWorkspaceURI(ws)
						if !matchesWorkspaceFilter(cleanWS, workspaceFilter) {
							continue
						}
						key := inst.ID + ":" + h.CascadeID
						if seen[key] {
							continue
						}
						seen[key] = true
						h.InstanceID = inst.ID
						h.Account = acct
						h.Workspace = cleanWS
						h.Snippet = snipMap[h.CascadeID]
						hits = append(hits, h)
					}
				}
				brows.Close()
			}
			con.Close()
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].ModifiedAt > hits[j].ModifiedAt
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func sanitizeFTS5Query(q string) string {
	terms := strings.Fields(q)
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.ReplaceAll(t, `"`, ``)
		if t != "" {
			quoted = append(quoted, `"`+t+`"`)
		}
	}
	return strings.Join(quoted, " ")
}

// CheckStepWaitingApproval inspects the newest step row of a conversation DB (read-only)
// to tell whether the agent is paused waiting for user permission / question answer.
func CheckStepWaitingApproval(geminiDirs []string, cascadeID string) bool {
	if !uuidRe.MatchString(cascadeID) {
		return false
	}
	for _, gdir := range geminiDirs {
		dbPath := filepath.Join(gdir, "conversations", cascadeID+".db")
		if _, err := os.Stat(dbPath); err != nil {
			continue
		}
		con, err := openReadOnlySQLite(dbPath)
		if err != nil {
			continue
		}
		var perms, meta []byte
		err = con.QueryRow(`SELECT permissions, metadata FROM steps ORDER BY idx DESC LIMIT 1`).Scan(&perms, &meta)
		con.Close()
		if err == nil {
			if len(perms) > 0 {
				return true
			}
			if len(meta) > 0 {
				md := parseProtoDict(meta)
				if b4 := md.firstBytes(4); len(b4) > 0 {
					tc := parseProtoDict(b4)
					if strings.EqualFold(strings.TrimSpace(tc.firstString(2)), "ask_question") {
						return true
					}
				}
			}
		}
	}
	return false
}

// CacheItem describes one cleanable conversation/brain UUID entry.
type CacheItem struct {
	InstanceID string    `json:"instanceId"`
	Account    string    `json:"account,omitempty"`
	UUID       string    `json:"uuid"`
	Title      string    `json:"title,omitempty"`
	BrainBytes int64     `json:"brainBytes"`
	ConvBytes  int64     `json:"convBytes"`
	TotalBytes int64     `json:"totalBytes"`
	ModTime    time.Time `json:"modTime"`
	Protected  bool      `json:"protected"` // kept by keepCount or active
	GeminiDir  string    `json:"geminiDir"`
}

// CacheSummary summarizes Brain + Conversations disk footprint per instance.
type CacheSummary struct {
	KeepCount   int              `json:"keepCount"`
	TotalBytes  int64            `json:"totalBytes"`
	Reclaimable int64            `json:"reclaimableBytes"`
	Items       []CacheItem      `json:"items"`
	ByInstance  map[string]int64 `json:"byInstance"`
	ByAccount   map[string]int64 `json:"byAccount,omitempty"`
}

// CleanResult reports what was removed during CleanCache.
type CleanResult struct {
	DeletedCount int   `json:"deletedCount"`
	FreedBytes   int64 `json:"freedBytes"`
}

// ScanCache inventories UUID-named brain/ and conversations/ entries across instances.
func (s *Store) ScanCache(instList []instances.Instance, keepCount int, activeIDs map[string]bool) CacheSummary {
	if keepCount < 1 {
		keepCount = 20
	}
	metas, _ := s.getSummaries(instList)

	summary := CacheSummary{
		KeepCount:  keepCount,
		ByInstance: make(map[string]int64),
		ByAccount:  make(map[string]int64),
	}

	seenGDirs := make(map[string]bool)
	for _, inst := range instList {
		acct := strings.TrimSpace(inst.Account)
		for _, gdir := range inst.GeminiDirs {
			cleanGDir := filepath.Clean(gdir)
			if seenGDirs[cleanGDir] {
				continue
			}
			seenGDirs[cleanGDir] = true
			itemMap := make(map[string]*CacheItem)
			ensureItem := func(id string) *CacheItem {
				it := itemMap[id]
				if it == nil {
					title := metas[inst.ID+":"+id].Title
					it = &CacheItem{
						InstanceID: inst.ID,
						Account:    acct,
						UUID:       id,
						Title:      title,
						GeminiDir:  gdir,
					}
					itemMap[id] = it
				}
				return it
			}

			brainDir := filepath.Join(gdir, "brain")
			if ents, err := os.ReadDir(brainDir); err == nil {
				for _, ent := range ents {
					if !ent.IsDir() || !uuidRe.MatchString(ent.Name()) {
						continue
					}
					p := filepath.Join(brainDir, ent.Name())
					sz, mt := dirSizeAndMod(p)
					it := ensureItem(ent.Name())
					it.BrainBytes += sz
					it.TotalBytes += sz
					if mt.After(it.ModTime) {
						it.ModTime = mt
					}
				}
			}

			convDir := filepath.Join(gdir, "conversations")
			if ents, err := os.ReadDir(convDir); err == nil {
				for _, ent := range ents {
					if ent.IsDir() {
						continue
					}
					name := ent.Name()
					id := stripConvExt(name)
					if !uuidRe.MatchString(id) {
						continue
					}
					info, err := ent.Info()
					if err != nil {
						continue
					}
					it := ensureItem(id)
					it.ConvBytes += info.Size()
					it.TotalBytes += info.Size()
					if info.ModTime().After(it.ModTime) {
						it.ModTime = info.ModTime()
					}
				}
			}

			var instItems []CacheItem
			for _, it := range itemMap {
				instItems = append(instItems, *it)
			}
			sort.Slice(instItems, func(i, j int) bool {
				return instItems[i].ModTime.After(instItems[j].ModTime)
			})
			for i := range instItems {
				if i < keepCount || activeIDs[instItems[i].UUID] {
					instItems[i].Protected = true
				} else {
					summary.Reclaimable += instItems[i].TotalBytes
				}
				summary.TotalBytes += instItems[i].TotalBytes
				summary.ByInstance[inst.ID] += instItems[i].TotalBytes
				if acct != "" {
					summary.ByAccount[strings.ToLower(acct)] += instItems[i].TotalBytes
				}
				summary.Items = append(summary.Items, instItems[i])
			}
		}
	}

	sort.Slice(summary.Items, func(i, j int) bool {
		if summary.Items[i].Protected != summary.Items[j].Protected {
			return !summary.Items[i].Protected
		}
		return summary.Items[i].TotalBytes > summary.Items[j].TotalBytes
	})
	return summary
}

// CleanCache directly deletes non-protected UUID caches (no backup files).
func (s *Store) CleanCache(instList []instances.Instance, keepCount int, instFilter string, activeIDs map[string]bool) CleanResult {
	scan := s.ScanCache(instList, keepCount, activeIDs)
	acctByInst, _ := buildAccountLookup(instList)
	var res CleanResult
	var removedDBPaths []string
	for _, it := range scan.Items {
		if it.Protected {
			continue
		}
		if !matchesFilter(it.InstanceID, acctByInst[it.InstanceID], instFilter) {
			continue
		}
		if !uuidRe.MatchString(it.UUID) {
			continue
		}
		var freed int64
		brainTarget := filepath.Join(it.GeminiDir, "brain", it.UUID)
		if info, err := os.Stat(brainTarget); err == nil && info.IsDir() {
			if os.RemoveAll(brainTarget) == nil {
				freed += it.BrainBytes
			}
		}
		convDir := filepath.Join(it.GeminiDir, "conversations")
		dbPath := filepath.Join(convDir, it.UUID+".db")
		dbRemoved := true
		var dbSize int64
		if info, err := os.Stat(dbPath); err == nil {
			dbSize = info.Size()
			if err := os.Remove(dbPath); err != nil {
				dbRemoved = false
			} else {
				freed += dbSize
				removedDBPaths = append(removedDBPaths, dbPath)
			}
		}
		if dbRemoved {
			for _, ext := range []string{".db-wal", ".db-shm", ".pb"} {
				p := filepath.Join(convDir, it.UUID+ext)
				if info, err := os.Stat(p); err == nil {
					if os.Remove(p) == nil {
						freed += info.Size()
					}
				}
			}
		}
		if freed > 0 {
			res.DeletedCount++
			res.FreedBytes += freed
		}
	}
	if len(removedDBPaths) > 0 {
		s.evictDeletedDBs(removedDBPaths)
	}
	return res
}

func (s *Store) evictDeletedDBs(dbPaths []string) {
	s.collectMu.Lock()
	for _, p := range dbPaths {
		delete(s.dbCache, p)
	}
	s.collectMu.Unlock()

	s.detailMu.Lock()
	for k := range s.detailCache {
		for _, p := range dbPaths {
			if strings.HasPrefix(k, p+"\x00") {
				delete(s.detailCache, k)
				break
			}
		}
	}
	s.detailMu.Unlock()

	s.snapMu.Lock()
	s.latestSnap = nil
	s.snapMu.Unlock()
}

func stripConvExt(name string) string {
	for _, ext := range []string{".db-wal", ".db-shm", ".db", ".pb"} {
		if strings.HasSuffix(name, ext) {
			return strings.TrimSuffix(name, ext)
		}
	}
	return ""
}

func dirSizeAndMod(dir string) (int64, time.Time) {
	var total int64
	var latest time.Time
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
		return nil
	})
	return total, latest
}
