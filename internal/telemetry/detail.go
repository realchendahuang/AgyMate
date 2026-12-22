package telemetry

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

var xmlTagStripRe = regexp.MustCompile(`</?(?:USER_REQUEST|ADDITIONAL_METADATA|CONTEXT_SUMMARY|SYSTEM_MESSAGE)[^>]*>`)

type speedMetrics struct {
	TotalMs    int64
	TPS        float64
	StreamTPS  float64
	PrefillTPS float64
	CachePct   float64
}

func computeSpeedMetrics(inp, cache, out, resp, ttftMs, streamMs int64) speedMetrics {
	totalMs := ttftMs + streamMs
	var tps, streamTPS, prefillTPS, cachePct float64
	if totalMs > 0 && out > 0 {
		tps = round1(float64(out) / (float64(totalMs) / 1000.0))
	}
	effResp := resp
	if effResp <= 0 {
		effResp = out
	}
	if streamMs >= 100 && effResp > 0 {
		streamTPS = round1(float64(effResp) / (float64(streamMs) / 1000.0))
	} else {
		streamTPS = tps
	}
	promptTok := inp + cache
	if ttftMs > 0 && promptTok > 0 {
		prefillTPS = math.Round(float64(promptTok) / (float64(ttftMs) / 1000.0))
	}
	if promptTok > 0 {
		cachePct = round1(float64(cache) * 100.0 / float64(promptTok))
	}
	return speedMetrics{
		TotalMs:    totalMs,
		TPS:        tps,
		StreamTPS:  streamTPS,
		PrefillTPS: prefillTPS,
		CachePct:   cachePct,
	}
}

func round1(v float64) float64 {
	return math.Round(v*10.0) / 10.0
}

// CascadeSpeedSummary holds lightweight generation speed & latest turn metadata per conversation.
type CascadeSpeedSummary struct {
	CascadeID      string  `json:"cascadeId"`
	ModelName      string  `json:"modelName,omitempty"`
	LastTPS        float64 `json:"lastTps,omitempty"`
	PeakTPS        float64 `json:"peakTps,omitempty"`
	AvgTPS         float64 `json:"avgTps,omitempty"`
	LastTTFTMs     int64   `json:"lastTtftMs,omitempty"`
	LastStreamMs   int64   `json:"lastStreamMs,omitempty"`
	LastPrefillTPS float64 `json:"lastPrefillTps,omitempty"`
	LastOutput     int64   `json:"lastOutputTokens,omitempty"`
	LastPrompt     int64   `json:"lastPromptTokens,omitempty"`
	LastCachePct   float64 `json:"lastCacheHitPct,omitempty"`
	Calls          int     `json:"calls"`
	CompactedTurns int     `json:"compactedTurns,omitempty"`
}

// HeatmapDay summarizes one calendar day of activity for the GitHub-style heatmap.
type HeatmapDay struct {
	Date    string  `json:"date"`
	Calls   int     `json:"calls"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
	Level   int     `json:"level"` // 0..4
}

// TurnTool records one tool invocation linked to a generation turn.
type TurnTool struct {
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	Tokens  int64  `json:"tokens,omitempty"`
}

// TurnDetail represents one LLM turn for the interactive growth curve and per-turn inspector.
type TurnDetail struct {
	Turn            int        `json:"turn"`
	GenIndex        int        `json:"genIndex"`
	Timestamp       int64      `json:"timestamp"`
	TimeStr         string     `json:"timeStr,omitempty"`
	ModelName       string     `json:"modelName,omitempty"`
	PromptTokens    int64      `json:"promptTokens"`
	InputTokens     int64      `json:"inputTokens"`
	CacheTokens     int64      `json:"cacheTokens"`
	ContextDelta    int64      `json:"contextDelta"`
	OutputTokens    int64      `json:"outputTokens"`
	ThinkingTokens  int64      `json:"thinkingTokens"`
	ResponseTokens  int64      `json:"responseTokens"`
	TTFTMs          int64      `json:"ttftMs"`
	StreamMs        int64      `json:"streamMs"`
	TotalMs         int64      `json:"totalMs"`
	TPS             float64    `json:"tps"`
	StreamTPS       float64    `json:"streamTps"`
	PrefillTPS      float64    `json:"prefillTps"`
	CacheHitPct     float64    `json:"cacheHitPct"`
	CostUSD         float64    `json:"costUsd"`
	Compacted       bool       `json:"compacted,omitempty"`
	Spike           bool       `json:"spike,omitempty"`
	CacheBust       bool       `json:"cacheBust,omitempty"`
	CacheBustReason string     `json:"cacheBustReason,omitempty"`
	WastedUSD       float64    `json:"wastedUsd,omitempty"`
	UserSnippet     string     `json:"userSnippet,omitempty"`
	AgentSnippet    string     `json:"agentSnippet,omitempty"`
	Tools           []TurnTool `json:"tools,omitempty"`
}

// ForensicsEvent pinpoints one context spike or prompt-cache bust turn inside a session.
type ForensicsEvent struct {
	Turn         int     `json:"turn"`
	TimeStr      string  `json:"timeStr,omitempty"`
	Kind         string  `json:"kind"`             // spike | cache_bust
	Reason       string  `json:"reason,omitempty"` // tool_payload | model_switch | idle_ttl | compaction | prefix_change
	DeltaTokens  int64   `json:"deltaTokens,omitempty"`
	PromptTokens int64   `json:"promptTokens,omitempty"`
	CacheHitPct  float64 `json:"cacheHitPct,omitempty"`
	WastedUSD    float64 `json:"wastedUsd,omitempty"`
	ModelName    string  `json:"modelName,omitempty"`
	TopTool      string  `json:"topTool,omitempty"`
	TopToolNote  string  `json:"topToolNote,omitempty"`
}

// ToolTokenStat ranks tools by cumulative token footprint inside one conversation.
type ToolTokenStat struct {
	Name        string `json:"name"`
	Calls       int    `json:"calls"`
	TotalTokens int64  `json:"totalTokens"`
	MaxTokens   int64  `json:"maxTokens"`
	Sample      string `json:"sample,omitempty"`
}

// ForensicsSummary synthesizes deterministic context-health diagnostics for one conversation.
type ForensicsSummary struct {
	HealthGrade        string           `json:"healthGrade"` // healthy | watch | critical
	TotalTurns         int              `json:"totalTurns"`
	PeakPromptTokens   int64            `json:"peakPromptTokens"`
	SpikeCount         int              `json:"spikeCount"`
	CacheBustCount     int              `json:"cacheBustCount"`
	EstimatedWastedUSD float64          `json:"estimatedWastedUsd"`
	CompactRecommended bool             `json:"compactRecommended"`
	CompactReason      string           `json:"compactReason,omitempty"` // high_usage | cache_drop | long_uncompacted
	Spikes             []ForensicsEvent `json:"spikes,omitempty"`
	CacheBusts         []ForensicsEvent `json:"cacheBusts,omitempty"`
	TopTools           []ToolTokenStat  `json:"topTools,omitempty"`
}

// CheckpointDetail describes a recorded conversation checkpoint step.
type CheckpointDetail struct {
	Index     int    `json:"index"`
	StartStep int    `json:"startStep,omitempty"`
	EndStep   int    `json:"endStep,omitempty"`
	Intent    string `json:"intent,omitempty"`
}

// ConversationDetail provides per-turn telemetry, growth curve, checkpoints, and step categories for one cascade.
type ConversationDetail struct {
	InstanceID     string             `json:"instanceId,omitempty"`
	CascadeID      string             `json:"cascadeId"`
	Title          string             `json:"title,omitempty"`
	Workspace      string             `json:"workspace,omitempty"`
	ModelName      string             `json:"modelName,omitempty"`
	LastTPS        float64            `json:"lastTps"`
	AvgTPS         float64            `json:"avgTps"`
	PeakTPS        float64            `json:"peakTps"`
	LastTTFTMs     int64              `json:"lastTtftMs"`
	LastPrefillTPS float64            `json:"lastPrefillTps"`
	LastOutput     int64              `json:"lastOutputTokens"`
	TotalInput     int64              `json:"totalInputTokens"`
	TotalCache     int64              `json:"totalCacheTokens"`
	TotalOutput    int64              `json:"totalOutputTokens"`
	TotalThinking  int64              `json:"totalThinkingTokens"`
	TotalResponse  int64              `json:"totalResponseTokens"`
	TotalUSD       float64            `json:"totalUsd"`
	CacheHitPct    float64            `json:"cacheHitPct"`
	CompactedCount int                `json:"compactedCount"`
	Turns          []TurnDetail       `json:"turns"`
	Checkpoints    []CheckpointDetail `json:"checkpoints,omitempty"`
	Forensics      *ForensicsSummary  `json:"forensics,omitempty"`
	// Restored is set when the conversation's transcript DB is gone and the
	// content was rebuilt from the conversations_fts full-text index.
	Restored       bool            `json:"restored,omitempty"`
	RestoredChunks []RestoredChunk `json:"restoredChunks,omitempty"`
}

// RestoredChunk is one full-text index slice of a conversation whose
// <cascadeId>.db transcript no longer exists on disk.
type RestoredChunk struct {
	Index int    `json:"index"`
	User  string `json:"user,omitempty"`
	Agent string `json:"agent,omitempty"`
}

// SummarizeLatestByCascade computes fast speed/compaction summaries per conversation from cached telemetry.
func (s *Store) SummarizeLatestByCascade(instList []instances.Instance, instFilter string) map[string]CascadeSpeedSummary {
	return s.Snapshot(instList).SummarizeLatestByCascade(instList, instFilter)
}

// SummarizeLatestByCascade computes speed/compaction summaries per conversation from an immutable Snapshot.
func (snap *Snapshot) SummarizeLatestByCascade(instList []instances.Instance, instFilter string) map[string]CascadeSpeedSummary {
	if snap == nil || len(snap.records) == 0 {
		return make(map[string]CascadeSpeedSummary)
	}
	cacheKey := buildAccountFilterCacheKey(instList, instFilter)
	snap.memoMu.Lock()
	if cached, ok := snap.speedCache[cacheKey]; ok {
		out := make(map[string]CascadeSpeedSummary, len(cached))
		for k, v := range cached {
			out[k] = v
		}
		snap.memoMu.Unlock()
		return out
	}
	snap.memoMu.Unlock()

	records := snap.records
	acctByInst, _ := buildAccountLookup(instList)

	type accum struct {
		sum      CascadeSpeedSummary
		lastTS   int64
		lastGIdx int
		tpsSum   float64
		tpsCount int
		prevPrm  int64
	}
	byCID := make(map[string]*accum)

	// Sort chronologically by InstanceID, CascadeID, Timestamp, then GenIndex
	// so context drops & latest turns match QueryTelemetryBySource deterministically.
	filtered := make([]CallRecord, 0, len(records))
	for _, r := range records {
		if matchesFilter(r.InstanceID, acctByInst[r.InstanceID], instFilter) {
			filtered = append(filtered, r)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.InstanceID != b.InstanceID {
			return a.InstanceID < b.InstanceID
		}
		if a.CascadeID != b.CascadeID {
			return a.CascadeID < b.CascadeID
		}
		if a.Timestamp != b.Timestamp {
			return a.Timestamp < b.Timestamp
		}
		return a.GenIndex < b.GenIndex
	})

	for _, r := range filtered {
		key := r.InstanceID + ":" + r.CascadeID
		a := byCID[key]
		if a == nil {
			a = &accum{sum: CascadeSpeedSummary{CascadeID: r.CascadeID}}
			byCID[key] = a
		}
		a.sum.Calls++
		prompt := r.Input + r.CacheRead
		if a.prevPrm > 0 && a.prevPrm-prompt > 5000 && float64(prompt) <= float64(a.prevPrm)*0.75 {
			a.sum.CompactedTurns++
		}
		a.prevPrm = prompt

		sm := computeSpeedMetrics(r.Input, r.CacheRead, r.Output, r.ResponseOut, r.TTFTMs, r.StreamMs)
		if sm.TPS > 0 {
			a.tpsSum += sm.TPS
			a.tpsCount++
			if sm.TPS > a.sum.PeakTPS {
				a.sum.PeakTPS = sm.TPS
			}
		}
		isNewer := r.Timestamp > a.lastTS || (r.Timestamp == a.lastTS && r.GenIndex >= a.lastGIdx)
		if isNewer {
			a.lastTS = r.Timestamp
			a.lastGIdx = r.GenIndex
			a.sum.ModelName = r.ModelName
			a.sum.LastTTFTMs = r.TTFTMs
			a.sum.LastStreamMs = r.StreamMs
			a.sum.LastOutput = r.Output
			a.sum.LastPrompt = prompt
			a.sum.LastCachePct = sm.CachePct
			if sm.TPS > 0 {
				a.sum.LastTPS = sm.TPS
			}
			if sm.PrefillTPS > 0 {
				a.sum.LastPrefillTPS = sm.PrefillTPS
			}
		}
	}

	out := make(map[string]CascadeSpeedSummary, len(byCID))
	outTS := make(map[string]int64, len(byCID))
	for _, a := range byCID {
		if a.tpsCount > 0 {
			a.sum.AvgTPS = round1(a.tpsSum / float64(a.tpsCount))
		}
		cid := a.sum.CascadeID
		if prevTS, exists := outTS[cid]; !exists || a.lastTS > prevTS || (a.lastTS == prevTS && a.sum.Calls > out[cid].Calls) {
			out[cid] = a.sum
			outTS[cid] = a.lastTS
		}
	}
	snap.memoMu.Lock()
	if snap.speedCache == nil {
		snap.speedCache = make(map[string]map[string]CascadeSpeedSummary)
	}
	cachedCopy := make(map[string]CascadeSpeedSummary, len(out))
	for k, v := range out {
		cachedCopy[k] = v
	}
	snap.speedCache[cacheKey] = cachedCopy
	snap.memoMu.Unlock()
	return out
}

// BuildHeatmap returns chronologically ordered daily token/cost activity over the trailing N weeks.
func (s *Store) BuildHeatmap(instList []instances.Instance, instFilter, mode string, weeks int) []HeatmapDay {
	return s.Snapshot(instList).BuildHeatmap(instList, instFilter, mode, weeks)
}

// BuildHeatmap computes daily token/cost heatmap cells directly from an immutable Snapshot.
func (snap *Snapshot) BuildHeatmap(instList []instances.Instance, instFilter, mode string, weeks int) []HeatmapDay {
	if weeks <= 0 {
		weeks = 12
	}
	if weeks > 53 {
		weeks = 53
	}
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "std"
	}

	pr := newPricingResolver()
	loc := time.Now().Location()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	totalDays := weeks * 7
	startDay := today.AddDate(0, 0, -(totalDays - 1))
	startTS := startDay.Unix()

	var cacheKey string
	if snap != nil {
		_, tzOff := now.Zone()
		cacheKey = mode + "\x1d" + buildAccountFilterCacheKey(instList, instFilter) + "\x1d" +
			strconv.Itoa(weeks) + "\x1d" + strconv.FormatInt(startTS, 10) + ":" + strconv.Itoa(tzOff) + "\x1d" +
			strconv.FormatUint(pr.gen, 10)
		snap.memoMu.Lock()
		if cached, ok := snap.heatCache[cacheKey]; ok {
			out := make([]HeatmapDay, len(cached))
			copy(out, cached)
			snap.memoMu.Unlock()
			return out
		}
		snap.memoMu.Unlock()
	}

	var records []CallRecord
	var imgs []ImageEvent
	if snap != nil {
		records = snap.records
		imgs = snap.images
	}
	acctByInst, _ := buildAccountLookup(instList)

	// Precompute local-midnight boundaries once so record bucketing uses O(log N)
	// binary search instead of formatting a timestamp string per record.
	dayStarts := make([]int64, totalDays+1)
	days := make([]HeatmapDay, totalDays)
	for i := 0; i < totalDays; i++ {
		d := startDay.AddDate(0, 0, i)
		dayStarts[i] = d.Unix()
		days[i].Date = d.Format("2006-01-02")
	}
	dayStarts[totalDays] = today.AddDate(0, 0, 1).Unix()

	dayIndex := func(ts int64) int {
		if ts < dayStarts[0] || ts >= dayStarts[totalDays] {
			return -1
		}
		// Fast O(1) guess with exact boundary verification (handles DST transitions accurately).
		guess := int((ts - dayStarts[0]) / 86400)
		if guess >= 0 && guess < totalDays && ts >= dayStarts[guess] && ts < dayStarts[guess+1] {
			return guess
		}
		idx := sort.Search(totalDays, func(i int) bool { return dayStarts[i+1] > ts })
		if idx < 0 || idx >= totalDays {
			return -1
		}
		return idx
	}

	for _, r := range records {
		if r.Timestamp < startTS {
			continue
		}
		if !matchesFilter(r.InstanceID, acctByInst[r.InstanceID], instFilter) {
			continue
		}
		idx := dayIndex(r.Timestamp)
		if idx < 0 {
			continue
		}
		cc := computeCallCostWithPricing(pr.PricingForModel(r.ModelName, r.ModelID), r.Input, r.CacheRead, r.Output, r.Thinking, r.ResponseOut, mode)
		days[idx].Calls++
		days[idx].Tokens += r.Input + r.CacheRead + r.Output
		days[idx].CostUSD += cc.TotalUSD
	}
	for _, img := range imgs {
		if img.Timestamp < startTS {
			continue
		}
		if !matchesFilter(img.InstanceID, acctByInst[img.InstanceID], instFilter) {
			continue
		}
		idx := dayIndex(img.Timestamp)
		if idx < 0 {
			continue
		}
		days[idx].Calls++
		days[idx].CostUSD += imageGenUnitCost
	}

	var maxTokens int64
	for i := range days {
		if days[i].Tokens > maxTokens {
			maxTokens = days[i].Tokens
		}
	}

	for i := range days {
		if days[i].Tokens > 0 && maxTokens > 0 {
			ratio := float64(days[i].Tokens) / float64(maxTokens)
			switch {
			case ratio >= 0.75:
				days[i].Level = 4
			case ratio >= 0.45:
				days[i].Level = 3
			case ratio >= 0.18:
				days[i].Level = 2
			default:
				days[i].Level = 1
			}
		} else if days[i].Calls > 0 {
			days[i].Level = 1
		}
	}

	if snap != nil && cacheKey != "" {
		snap.memoMu.Lock()
		if snap.heatCache == nil {
			snap.heatCache = make(map[string][]HeatmapDay)
		}
		cachedCopy := make([]HeatmapDay, len(days))
		copy(cachedCopy, days)
		snap.heatCache[cacheKey] = cachedCopy
		snap.memoMu.Unlock()
	}
	return days
}

func isContainedInDir(baseDir, candidate string) bool {
	absBase, err1 := filepath.Abs(baseDir)
	absCand, err2 := filepath.Abs(candidate)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absBase, absCand)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func findConversationDB(instList []instances.Instance, instFilter, cascadeID string) (dbPath, resolvedInst string, ok bool) {
	if !uuidRe.MatchString(cascadeID) {
		return "", "", false
	}
	search := func(matchFilter bool) (string, string, bool) {
		for _, inst := range instList {
			if matchFilter && instFilter != "" && instFilter != "all" && inst.ID != instFilter {
				continue
			}
			for _, gdir := range inst.GeminiDirs {
				convDir := filepath.Join(gdir, "conversations")
				cand := filepath.Join(convDir, cascadeID+".db")
				if !isContainedInDir(convDir, cand) {
					continue
				}
				if _, err := os.Stat(cand); err == nil {
					return cand, inst.ID, true
				}
			}
		}
		return "", "", false
	}
	if p, id, found := search(true); found {
		return p, id, true
	}
	if instFilter != "" && instFilter != "all" {
		return search(false)
	}
	return "", "", false
}

type parsedConversationSteps struct {
	userByGen   map[int]string
	agentByGen  map[int]string
	toolsByGen  map[int][]TurnTool
	tsByStep    map[int]int64
	checkpoints []CheckpointDetail
}

func parseConversationSteps(ctx context.Context, con *sql.DB, fullBody bool) (parsedConversationSteps, bool) {
	out := parsedConversationSteps{
		userByGen:  make(map[int]string),
		agentByGen: make(map[int]string),
		toolsByGen: make(map[int][]TurnTool),
		tsByStep:   make(map[int]int64),
	}
	stepRows, err := con.QueryContext(ctx, `SELECT idx, step_type, metadata, CASE WHEN step_type IN (14, 15, 23) THEN step_payload ELSE NULL END FROM steps ORDER BY idx ASC`)
	if err != nil {
		return out, false
	}
	defer stepRows.Close()

	pendingUser := ""
	for stepRows.Next() {
		var idx, stype int
		var meta, pay []byte
		if stepRows.Scan(&idx, &stype, &meta, &pay) != nil {
			continue
		}
		md := parseProtoDict(meta)
		if b1 := md.firstBytes(1); len(b1) > 0 {
			out.tsByStep[idx] = int64(parseProtoDict(b1).firstVarint(1))
		}
		if stype == 14 || stype == 23 || stype == 15 {
			payDict := parseProtoDict(pay)
			if stype == 14 { // USER_INPUT
				if uBytes := payDict.firstBytes(19); len(uBytes) > 0 {
					rawUser := parseProtoDict(uBytes).firstString(2)
					txt := ""
					if fullBody {
						txt = cleanExportBody(rawUser)
					} else {
						txt = cleanSnippet(rawUser, 180)
					}
					if txt != "" {
						pendingUser = txt
					}
				}
			}
			if stype == 23 { // CHECKPOINT
				if cBytes := payDict.firstBytes(30); len(cBytes) > 0 {
					ck := parseProtoDict(cBytes)
					rawIntent := ck.firstString(4)
					intent := ""
					if fullBody {
						intent = cleanExportBody(rawIntent)
					} else {
						intent = cleanSnippet(rawIntent, 100)
					}
					out.checkpoints = append(out.checkpoints, CheckpointDetail{
						Index:     int(ck.firstVarint(1)),
						StartStep: int(ck.firstVarint(11)),
						EndStep:   int(ck.firstVarint(12)),
						Intent:    intent,
					})
				}
			}
			if stype == 15 { // PLANNER_RESPONSE
				if b20 := md.firstBytes(20); len(b20) > 0 {
					link := parseProtoDict(b20)
					if _, ok := link[3]; ok {
						gIdx := int(link.firstVarint(3))
						if pBytes := payDict.firstBytes(20); len(pBytes) > 0 {
							rawAgent := parseProtoDict(pBytes).firstString(1)
							txt := ""
							if fullBody {
								txt = cleanExportBody(rawAgent)
							} else {
								txt = cleanSnippet(rawAgent, 200)
							}
							if txt != "" {
								out.agentByGen[gIdx] = txt
							}
						}
					}
				}
			}
		}

		gIdx := -1
		if b20 := md.firstBytes(20); len(b20) > 0 {
			link := parseProtoDict(b20)
			if _, ok := link[3]; ok {
				gIdx = int(link.firstVarint(3))
			}
		}
		if gIdx < 0 {
			continue
		}
		if pendingUser != "" {
			if _, exists := out.userByGen[gIdx]; !exists {
				out.userByGen[gIdx] = pendingUser
				pendingUser = ""
			}
		}
		if b4 := md.firstBytes(4); len(b4) > 0 { // tool_call
			tc := parseProtoDict(b4)
			name := strings.TrimSpace(tc.firstString(2))
			if name != "" {
				argsJSON := tc.firstString(3)
				tok := int64(md.firstVarint(23))
				if tok <= 0 && len(argsJSON) > 0 {
					tok = int64(maxInt(1, len(argsJSON)/4))
				}
				out.toolsByGen[gIdx] = append(out.toolsByGen[gIdx], TurnTool{
					Name:    name,
					Summary: summarizeToolArgs(argsJSON),
					Tokens:  tok,
				})
			}
		}
	}
	return out, stepRows.Err() == nil
}

type parsedGenRow struct {
	gidx      int
	ts        int64
	mid       string
	modelName string
	inp       int64
	out       int64
	cache     int64
	think     int64
	resp      int64
	ttftMs    int64
	streamMs  int64
}

func parseGenMetadataRows(
	ctx context.Context,
	con *sql.DB,
	tsByStep map[int]int64,
	labelFn func(string) string,
	enumOverrides map[uint64]string,
) ([]parsedGenRow, bool) {
	grows, err := con.QueryContext(ctx, `SELECT idx, data FROM gen_metadata ORDER BY idx ASC`)
	if err != nil {
		return nil, false
	}
	defer grows.Close()

	var rows []parsedGenRow
	for grows.Next() {
		var gidx int
		var blob []byte
		if grows.Scan(&gidx, &blob) != nil {
			continue
		}
		b1 := protoFirstBytes(blob, 1)
		if len(b1) == 0 {
			continue
		}
		var me uint64
		var b4, b11, b12 []byte
		var mid, mn string
		var ts int64
		var gotMe, gotB4, gotB11, gotB12, gotMid, gotMn bool
		walkProtoFields(b1, func(fn, wt, v uint64, raw []byte) bool {
			switch fn {
			case 3:
				if !gotMe {
					gotMe = true
					if wt == 0 {
						me = v
					}
				}
			case 4:
				if !gotB4 {
					gotB4 = true
					if wt == 2 {
						b4 = raw
					}
				}
			case 11:
				if !gotB11 {
					gotB11 = true
					if wt == 2 {
						b11 = raw
					}
				}
			case 12:
				if !gotB12 {
					gotB12 = true
					if wt == 2 {
						b12 = raw
					}
				}
			case 19:
				if !gotMid {
					gotMid = true
					if wt == 2 && len(raw) > 0 {
						mid = string(raw)
					}
				}
			case 20:
				if wt == 2 && len(raw) > 0 {
					var k, val []byte
					var gotK, gotV bool
					walkProtoFields(raw, func(kfn, kwt, _ uint64, kraw []byte) bool {
						if kwt != 2 {
							return true
						}
						if kfn == 1 && !gotK {
							k = kraw
							gotK = true
						} else if kfn == 2 && !gotV {
							val = kraw
							gotV = true
						}
						return !(gotK && gotV)
					})
					if string(k) == "last_step_index" {
						if stepNo, ok := parsePositiveInt(string(val)); ok {
							if t, found := tsByStep[stepNo]; found {
								ts = t
							} else if t, found := tsByStep[stepNo+1]; found {
								ts = t
							}
						}
					}
				}
			case 21:
				if !gotMn {
					gotMn = true
					if wt == 2 && len(raw) > 0 {
						mn = string(raw)
					}
				}
			}
			return true
		})

		u4 := parseUsageProto(b4)
		inp := u4.input
		out := u4.output
		cache := u4.cache
		think := u4.thinking
		resp := u4.resp
		if resp <= 0 && out > think {
			resp = out - think
		}
		if inp == 0 && cache == 0 && out == 0 {
			continue
		}
		if me == 0 {
			me = u4.modelEnum
		}
		modelName := resolveModelNameWithEnums(me, mid, mn, labelFn, enumOverrides)
		if ts == 0 && u4.ts > 1_000_000_000 {
			ts = u4.ts
		}
		rows = append(rows, parsedGenRow{
			gidx:      gidx,
			ts:        ts,
			mid:       mid,
			modelName: modelName,
			inp:       inp,
			out:       out,
			cache:     cache,
			think:     think,
			resp:      resp,
			ttftMs:    parseProtoDurationMs(b11),
			streamMs:  parseProtoDurationMs(b12),
		})
	}
	return rows, grows.Err() == nil
}

// QueryConversationDetail parses per-turn timing, snippets, tool token bills, and checkpoints for one cascade.
// restoreTranscriptFromFTS rebuilds a readable transcript from conversations_fts
// when the per-conversation SQLite transcript has been pruned. Returns nil when
// the index holds no body text for the cascade.
func (s *Store) restoreTranscriptFromFTS(ctx context.Context, instList []instances.Instance, instFilter, cascadeID string) *ConversationDetail {
	if !uuidRe.MatchString(cascadeID) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tryInstance := func(inst instances.Instance) (*ConversationDetail, bool) {
		for _, gdir := range inst.GeminiDirs {
			if ctx.Err() != nil {
				return nil, false
			}
			sumDB := filepath.Join(gdir, "conversation_summaries.db")
			if _, err := os.Stat(sumDB); err != nil {
				continue
			}
			con, err := openReadOnlySQLite(sumDB)
			if err != nil {
				continue
			}
			var title, ws string
			_ = con.QueryRowContext(ctx, `SELECT title, workspace_uris FROM conversation_summaries WHERE conversation_id = ?`, cascadeID).Scan(&title, &ws)
			rows, err := con.QueryContext(ctx, `SELECT chunk_index, user_body, agent_body FROM conversations_fts WHERE conversation_id = ? AND chunk_index >= 0 ORDER BY chunk_index ASC`, cascadeID)
			if err != nil {
				con.Close()
				continue
			}
			detail := ConversationDetail{
				CascadeID:  cascadeID,
				InstanceID: inst.ID,
				Title:      title,
				Workspace:  cleanWorkspaceURI(ws),
				Restored:   true,
			}
			for rows.Next() {
				var idx int
				var user, agent string
				if rows.Scan(&idx, &user, &agent) == nil && (strings.TrimSpace(user) != "" || strings.TrimSpace(agent) != "") {
					detail.RestoredChunks = append(detail.RestoredChunks, RestoredChunk{Index: idx, User: user, Agent: agent})
				}
			}
			rows.Close()
			con.Close()
			if len(detail.RestoredChunks) > 0 {
				return &detail, true
			}
		}
		return nil, false
	}

	for _, inst := range instList {
		if instFilter != "" && instFilter != "all" && inst.ID != instFilter {
			continue
		}
		if d, ok := tryInstance(inst); ok {
			return d
		}
	}
	// Fallback: the cascade may belong to a companion slot of the same account.
	if instFilter != "" && instFilter != "all" {
		for _, inst := range instList {
			if inst.ID == instFilter {
				continue
			}
			if d, ok := tryInstance(inst); ok {
				return d
			}
		}
	}
	return nil
}

func (s *Store) QueryConversationDetail(ctx context.Context, instList []instances.Instance, instFilter, cascadeID, mode string) ConversationDetail {
	if ctx == nil {
		ctx = context.Background()
	}
	detail := ConversationDetail{
		CascadeID: cascadeID,
	}
	if !uuidRe.MatchString(cascadeID) {
		return detail
	}
	if mode == "" {
		mode = "std"
	}

	// Refresh summaries via independent lock & immutable map (zero deep copy, never blocks on dbCache scans).
	metas, _ := s.getSummaries(instList)

	dbPath, resolvedInst, _ := findConversationDB(instList, instFilter, cascadeID)

	if sm, ok := metas[resolvedInst+":"+cascadeID]; ok {
		detail.Title = sm.Title
		detail.Workspace = sm.Workspace
	}
	detail.InstanceID = resolvedInst
	if dbPath == "" {
		if restored := s.restoreTranscriptFromFTS(ctx, instList, instFilter, cascadeID); restored != nil {
			if detail.Title != "" {
				restored.Title = detail.Title
			}
			if detail.Workspace != "" {
				restored.Workspace = detail.Workspace
			}
			return *restored
		}
		// Transcript gone and nothing indexed: still resolve metadata by cascade
		// across instances so the history title is not lost.
		if detail.Title == "" {
			for _, inst := range instList {
				if instFilter != "" && instFilter != "all" && inst.ID != instFilter {
					continue
				}
				if sm, ok := metas[inst.ID+":"+cascadeID]; ok {
					detail.InstanceID = inst.ID
					detail.Title = sm.Title
					detail.Workspace = sm.Workspace
					break
				}
			}
		}
		return detail
	}

	enumOverrides, rules, pricingGen := loadActivePricingOverridesWithGen()
	pr := &pricingResolver{rules: rules, gen: pricingGen, cache: make(map[string]ModelPricing, 8)}

	sig := statSig(dbPath)
	cacheKey := dbPath + "\x00" + mode
	s.detailMu.RLock()
	if cached, ok := s.detailCache[cacheKey]; ok &&
		cached.sig == sig &&
		cached.pricingGen == pricingGen &&
		cached.title == detail.Title &&
		cached.workspace == detail.Workspace &&
		cached.detail.InstanceID == resolvedInst {
		out := cached.detail
		s.detailMu.RUnlock()
		return out
	}
	s.detailMu.RUnlock()

	con, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return detail
	}
	defer con.Close()

	parsedSteps, stepsOK := parseConversationSteps(ctx, con, false)
	detail.Checkpoints = parsedSteps.checkpoints

	genRows, genOK := parseGenMetadataRows(ctx, con, parsedSteps.tsByStep, s.labelFn, enumOverrides)
	if !genOK && len(genRows) == 0 {
		return detail
	}

	var turns []TurnDetail
	var prevPrompt int64
	var prevCachePct float64
	var prevTS int64
	var prevModel string
	var tpsSum float64
	var tpsCount int

	for _, gr := range genRows {
		prompt := gr.inp + gr.cache
		delta := prompt
		compacted := false
		if prevPrompt > 0 {
			delta = prompt - prevPrompt
			if prevPrompt-prompt > 5000 && float64(prompt) <= float64(prevPrompt)*0.75 {
				compacted = true
				detail.CompactedCount++
			}
		}

		sm := computeSpeedMetrics(gr.inp, gr.cache, gr.out, gr.resp, gr.ttftMs, gr.streamMs)
		p := pr.PricingForModel(gr.modelName, gr.mid)
		cc := computeCallCostWithPricing(p, gr.inp, gr.cache, gr.out, gr.think, gr.resp, mode)

		isSpike := false
		if len(turns) > 0 && !compacted && (delta >= 25_000 || (prevPrompt > 0 && delta >= 15_000 && float64(delta) >= float64(prevPrompt)*0.25)) {
			isSpike = true
		}

		isCacheBust := false
		bustReason := ""
		var wastedUSD float64
		if len(turns) > 0 && prompt >= 15_000 && sm.CachePct < 40.0 {
			if compacted {
				isCacheBust = true
				bustReason = "compaction"
			} else if prevPrompt >= 15_000 && (prevCachePct >= 70.0 || (prevModel != "" && prevModel != gr.modelName)) {
				isCacheBust = true
				switch {
				case prevModel != "" && prevModel != gr.modelName:
					bustReason = "model_switch"
				case prevTS > 0 && gr.ts > 0 && gr.ts-prevTS >= 300:
					bustReason = "idle_ttl"
				default:
					bustReason = "prefix_change"
				}
				wastedUSD = estimateCacheBustWasteUSDWithPricing(p, gr.inp, gr.cache, mode)
			}
		}

		prevPrompt = prompt
		prevCachePct = sm.CachePct
		if gr.ts > 0 {
			prevTS = gr.ts
		}
		prevModel = gr.modelName

		detail.TotalInput += gr.inp
		detail.TotalCache += gr.cache
		detail.TotalOutput += gr.out
		detail.TotalThinking += gr.think
		detail.TotalResponse += gr.resp
		detail.TotalUSD += cc.TotalUSD
		detail.ModelName = gr.modelName
		if gr.out > 0 {
			detail.LastOutput = gr.out
		}
		if sm.TPS > 0 {
			tpsSum += sm.TPS
			tpsCount++
			detail.LastTPS = sm.TPS
			if sm.TPS > detail.PeakTPS {
				detail.PeakTPS = sm.TPS
			}
		}
		if gr.ttftMs > 0 {
			detail.LastTTFTMs = gr.ttftMs
		}
		if sm.PrefillTPS > 0 {
			detail.LastPrefillTPS = sm.PrefillTPS
		}

		timeStr := ""
		if gr.ts > 0 {
			timeStr = time.Unix(gr.ts, 0).Format("15:04:05")
		}

		turns = append(turns, TurnDetail{
			Turn:            len(turns) + 1,
			GenIndex:        gr.gidx,
			Timestamp:       gr.ts,
			TimeStr:         timeStr,
			ModelName:       gr.modelName,
			PromptTokens:    prompt,
			InputTokens:     gr.inp,
			CacheTokens:     gr.cache,
			ContextDelta:    delta,
			OutputTokens:    gr.out,
			ThinkingTokens:  gr.think,
			ResponseTokens:  gr.resp,
			TTFTMs:          gr.ttftMs,
			StreamMs:        gr.streamMs,
			TotalMs:         sm.TotalMs,
			TPS:             sm.TPS,
			StreamTPS:       sm.StreamTPS,
			PrefillTPS:      sm.PrefillTPS,
			CacheHitPct:     sm.CachePct,
			CostUSD:         cc.TotalUSD,
			Compacted:       compacted,
			Spike:           isSpike,
			CacheBust:       isCacheBust,
			CacheBustReason: bustReason,
			WastedUSD:       wastedUSD,
			UserSnippet:     parsedSteps.userByGen[gr.gidx],
			AgentSnippet:    parsedSteps.agentByGen[gr.gidx],
			Tools:           parsedSteps.toolsByGen[gr.gidx],
		})
	}

	if tpsCount > 0 {
		detail.AvgTPS = round1(tpsSum / float64(tpsCount))
	}
	if promptDen := detail.TotalInput + detail.TotalCache; promptDen > 0 {
		detail.CacheHitPct = round1(float64(detail.TotalCache) * 100.0 / float64(promptDen))
	}
	if len(turns) > 0 {
		detail.Forensics = buildForensicsSummary(turns, detail.CacheHitPct)
	}
	if len(turns) > 60 {
		turns = turns[len(turns)-60:]
	}
	detail.Turns = turns

	if ctx.Err() == nil && stepsOK && genOK {
		s.detailMu.Lock()
		s.detailSeq++
		if len(s.detailCache) >= maxDetailCacheEntries {
			if _, exists := s.detailCache[cacheKey]; !exists {
				var oldestKey string
				var oldestSeq int64
				first := true
				for k, v := range s.detailCache {
					if first || v.usedAt < oldestSeq {
						oldestKey = k
						oldestSeq = v.usedAt
						first = false
					}
				}
				if oldestKey != "" {
					delete(s.detailCache, oldestKey)
				}
			}
		}
		s.detailCache[cacheKey] = cachedDetail{
			sig:        sig,
			mode:       mode,
			pricingGen: pricingGen,
			title:      detail.Title,
			workspace:  detail.Workspace,
			detail:     detail,
			usedAt:     s.detailSeq,
		}
		s.detailMu.Unlock()
	}

	return detail
}

func buildForensicsSummary(turns []TurnDetail, overallCachePct float64) *ForensicsSummary {
	if len(turns) == 0 {
		return nil
	}
	fs := &ForensicsSummary{
		HealthGrade: "healthy",
		TotalTurns:  len(turns),
	}
	toolAgg := make(map[string]*ToolTokenStat)
	turnsSinceCompact := 0
	var nonCompactBusts int

	for _, t := range turns {
		if t.PromptTokens > fs.PeakPromptTokens {
			fs.PeakPromptTokens = t.PromptTokens
		}
		if t.Compacted {
			turnsSinceCompact = 0
		} else {
			turnsSinceCompact++
		}

		var topToolName, topToolNote string
		var topToolTok int64
		for _, tl := range t.Tools {
			if tl.Tokens >= topToolTok {
				topToolTok = tl.Tokens
				topToolName = tl.Name
				topToolNote = tl.Summary
			}
			st := toolAgg[tl.Name]
			if st == nil {
				st = &ToolTokenStat{Name: tl.Name}
				toolAgg[tl.Name] = st
			}
			st.Calls++
			st.TotalTokens += tl.Tokens
			if tl.Tokens > st.MaxTokens {
				st.MaxTokens = tl.Tokens
				if tl.Summary != "" {
					st.Sample = tl.Summary
				}
			} else if st.Sample == "" && tl.Summary != "" {
				st.Sample = tl.Summary
			}
		}

		if t.Spike {
			fs.SpikeCount++
			reason := "context_growth"
			if topToolName != "" {
				reason = "tool_payload"
			}
			fs.Spikes = append(fs.Spikes, ForensicsEvent{
				Turn:         t.Turn,
				TimeStr:      t.TimeStr,
				Kind:         "spike",
				Reason:       reason,
				DeltaTokens:  t.ContextDelta,
				PromptTokens: t.PromptTokens,
				ModelName:    t.ModelName,
				TopTool:      topToolName,
				TopToolNote:  topToolNote,
			})
		}

		if t.CacheBust {
			if t.CacheBustReason != "compaction" {
				nonCompactBusts++
				fs.CacheBustCount++
				fs.EstimatedWastedUSD += t.WastedUSD
			}
			fs.CacheBusts = append(fs.CacheBusts, ForensicsEvent{
				Turn:         t.Turn,
				TimeStr:      t.TimeStr,
				Kind:         "cache_bust",
				Reason:       t.CacheBustReason,
				PromptTokens: t.PromptTokens,
				CacheHitPct:  t.CacheHitPct,
				WastedUSD:    t.WastedUSD,
				ModelName:    t.ModelName,
			})
		}
	}

	tools := make([]ToolTokenStat, 0, len(toolAgg))
	for _, st := range toolAgg {
		tools = append(tools, *st)
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].TotalTokens == tools[j].TotalTokens {
			return tools[i].Calls > tools[j].Calls
		}
		return tools[i].TotalTokens > tools[j].TotalTokens
	})
	if len(tools) > 8 {
		tools = tools[:8]
	}
	fs.TopTools = tools

	last := turns[len(turns)-1]
	recentBust := false
	for i := maxInt(0, len(turns)-2); i < len(turns); i++ {
		if turns[i].CacheBust && turns[i].CacheBustReason != "compaction" && turns[i].PromptTokens >= 40_000 {
			recentBust = true
			break
		}
	}
	switch {
	case last.PromptTokens >= 120_000 && !last.Compacted:
		fs.CompactRecommended = true
		fs.CompactReason = "high_usage"
	case recentBust:
		fs.CompactRecommended = true
		fs.CompactReason = "cache_drop"
	case turnsSinceCompact >= 20 && last.PromptTokens >= 80_000:
		fs.CompactRecommended = true
		fs.CompactReason = "long_uncompacted"
	}

	switch {
	case nonCompactBusts >= 2 || fs.EstimatedWastedUSD >= 0.50 || (len(turns) >= 12 && overallCachePct < 55.0 && fs.PeakPromptTokens >= 40_000):
		fs.HealthGrade = "critical"
	case nonCompactBusts >= 1 || fs.SpikeCount >= 2 || fs.PeakPromptTokens >= 120_000:
		fs.HealthGrade = "watch"
	default:
		fs.HealthGrade = "healthy"
	}

	return fs
}

func parsePositiveInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}

func cleanSnippet(raw string, maxRunes int) string {
	s := xmlTagStripRe.ReplaceAllString(raw, " ")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	return truncateRunes(s, maxRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	out := make([]rune, 0, maxRunes)
	for _, r := range s {
		if len(out) >= maxRunes-1 {
			break
		}
		out = append(out, r)
	}
	return string(out) + "…"
}

func summarizeToolArgs(argsJSON string) string {
	if strings.TrimSpace(argsJSON) == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return ""
	}
	for _, k := range []string{"Path", "AbsolutePath", "FilePath", "TargetFile", "DirectoryPath"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return truncateRunes(strings.TrimSpace(v), 64)
		}
	}
	if s, ok := m["toolSummary"].(string); ok && strings.TrimSpace(s) != "" {
		return truncateRunes(strings.TrimSpace(s), 64)
	}
	if c, ok := m["CommandLine"].(string); ok && strings.TrimSpace(c) != "" {
		line := strings.SplitN(strings.TrimSpace(c), "\n", 2)[0]
		return truncateRunes(line, 64)
	}
	for _, k := range []string{"query", "Query", "SearchTerm", "Pattern", "Url", "Uri", "Role"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return truncateRunes(strings.TrimSpace(v), 64)
		}
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
