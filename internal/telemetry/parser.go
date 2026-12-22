// Package telemetry parses Antigravity's local SQLite WAL conversation databases
// in strictly read-only mode to compute token consumption, API valuation, trends,
// cross-instance FTS5 search, and Brain/Conversation cache cleanup.
package telemetry

import (
	"fmt"
	"strings"
)

// ModelEnumNames maps known Antigravity protobuf model enum IDs to display names.
var ModelEnumNames = map[uint64]string{
	326:  "Gemini 3.8 Flash",
	1026: "Claude Opus 4.6 (Thinking)",
	1035: "Claude Sonnet 4.6 (Thinking)",
	1037: "Gemini 3.1 Pro (High)",
	1318: "Gemini 3.8 Flash (High)",
	1319: "Gemini 3.8 Flash (Medium)",
	1320: "Gemini 3.8 Flash (Low)",
	1322: "Gemini 3.8 Flash Tiered",
	1400: "Claude Opus 5.5 (Low)",
	1401: "Claude Opus 5.5 (Medium)",
	1402: "Claude Opus 5.5 (High)",
	1403: "Claude Sonnet 5.5 (Low)",
	1404: "Claude Sonnet 5.5 (Medium)",
	1405: "Claude Sonnet 5.5 (High)",
	1417: "Gemini 4 Argon (High)",
	1418: "Gemini 4 Argon (Medium)",
	1419: "Gemini 4 Argon (Low)",
	1427: "Gemini 4 Carbon (High)",
	1428: "Gemini 4 Carbon (Medium)", // alternate/legacy enum ID
	1437: "Gemini 4 Carbon (Medium)",
	1438: "Gemini 4 Carbon (Low)",
	1525: "Gemini 4 Hydrogen (High)",
	1526: "Gemini 4 Hydrogen (Medium)",
	1527: "Gemini 4 Hydrogen (Low)",
	1528: "Gemini 4 Hydrogen (XHigh)",
	1530: "Gemini 4 Hydrogen (High)", // alternate/legacy enum ID
	1532: "Gemini 4 Neon (High)",
	1533: "Gemini 4 Neon (Medium)",
	1534: "Gemini 4 Neon (Low)",
	1535: "Gemini 4 Neon (XHigh)",
	1537: "Orchestrator (Neon)",
	1667: "Orchestrator (Carbon)",
	1669: "Gemini Flash",
	1681: "Orchestrator (Argon)",
}

// ModelPricing stores per-1M-token prices in USD.
type ModelPricing struct {
	PromoIn    float64
	PromoCache float64
	PromoOut   float64
	StdIn      float64
	StdCache   float64
	StdOut     float64
}

// PricingForModel returns promo and standard rates per 1M tokens.
// Custom rules in ~/.config/agymate/pricing.json take precedence when present.
func PricingForModel(modelName, modelID string) ModelPricing {
	_, rules := loadActivePricingOverrides()
	return pricingForModelWithRules(modelName, modelID, rules)
}

func pricingForModelWithRules(modelName, modelID string, rules []compiledPricingRule) ModelPricing {
	low := strings.ToLower(modelName + " " + modelID)
	if custom, ok := matchPricingOverride(low, rules); ok {
		return custom
	}
	switch {
	case strings.Contains(low, "opus"):
		return ModelPricing{4.00, 0.20, 20.00, 4.00, 0.20, 20.00}
	case strings.Contains(low, "sonnet"):
		return ModelPricing{3.00, 0.30, 15.00, 3.00, 0.30, 15.00}
	case strings.Contains(low, "flash"):
		return ModelPricing{0.75, 0.075, 3.75, 1.50, 0.15, 7.50}
	case strings.Contains(low, "gpt-oss"):
		return ModelPricing{0.50, 0.05, 2.00, 1.00, 0.10, 4.00}
	default:
		// Gemini 4 Neon / Argon / Carbon / Hydrogen / Orchestrator
		return ModelPricing{2.00, 0.10, 10.00, 4.00, 0.20, 20.00}
	}
}

// CostComponents holds the 4 USD breakdown parts for one call or aggregate.
type CostComponents struct {
	InputUSD    float64 `json:"inputUsd"`
	CacheUSD    float64 `json:"cacheUsd"`
	OutputUSD   float64 `json:"outputUsd"`
	ThinkingUSD float64 `json:"thinkingUsd"`
	TotalUSD    float64 `json:"totalUsd"`
}

// ComputeCallCost calculates USD cost under mode: "promo", "std", "nc_promo", "nc_std".
func ComputeCallCost(modelName, modelID string, inp, cache, out, think, resp int64, mode string) CostComponents {
	return computeCallCostWithPricing(PricingForModel(modelName, modelID), inp, cache, out, think, resp, mode)
}

func ratesForMode(p ModelPricing, mode string) (rIn, rCache, rOut float64) {
	switch mode {
	case "promo":
		return p.PromoIn, p.PromoCache, p.PromoOut
	case "nc_promo":
		return p.PromoIn, p.PromoIn, p.PromoOut
	case "nc_std":
		return p.StdIn, p.StdIn, p.StdOut
	default: // "std"
		return p.StdIn, p.StdCache, p.StdOut
	}
}

func computeCallCostWithPricing(p ModelPricing, inp, cache, out, think, resp int64, mode string) CostComponents {
	rIn, rCache, rOut := ratesForMode(p, mode)

	cIn := float64(inp) * rIn / 1_000_000.0
	cCache := float64(cache) * rCache / 1_000_000.0

	// If thinking/resp subfields are both zero while out > 0, attribute output to cOut.
	var cThink, cResp float64
	if think > 0 || resp > 0 {
		cThink = float64(think) * rOut / 1_000_000.0
		if resp > 0 {
			cResp = float64(resp) * rOut / 1_000_000.0
		} else if out > think {
			cResp = float64(out-think) * rOut / 1_000_000.0
		}
	} else {
		cResp = float64(out) * rOut / 1_000_000.0
	}

	return CostComponents{
		InputUSD:    cIn,
		CacheUSD:    cCache,
		OutputUSD:   cResp,
		ThinkingUSD: cThink,
		TotalUSD:    cIn + cCache + cResp + cThink,
	}
}

// computeCallCostAndSavings calculates both the call's CostComponents and the USD saved
// by prompt caching in a single pass, eliminating redundant ComputeCallCost invocations.
func computeCallCostAndSavings(p ModelPricing, inp, cache, out, think, resp int64, mode string) (CostComponents, float64) {
	cc := computeCallCostWithPricing(p, inp, cache, out, think, resp, mode)
	if cache <= 0 || mode == "nc_std" || mode == "nc_promo" {
		return cc, 0
	}
	rIn, rCache, _ := ratesForMode(p, mode)
	saved := float64(cache) * (rIn - rCache) / 1_000_000.0
	if saved < 0 {
		saved = 0
	}
	return cc, saved
}

// CallRecord represents one parsed LLM call from conversations/*.db or read-only Gemini CLI sessions.
type CallRecord struct {
	Source      string `json:"source,omitempty"`
	GenIndex    int
	Timestamp   int64
	InstanceID  string
	CascadeID   string
	ModelEnum   uint64
	ModelID     string
	ModelName   string
	Input       int64
	CacheRead   int64
	Output      int64
	Thinking    int64
	ResponseOut int64
	TTFTMs      int64
	StreamMs    int64
}

func parseProtoDurationMs(data []byte) int64 {
	if len(data) == 0 {
		return 0
	}
	var sec, nanos int64
	var gotSec, gotNanos bool
	walkProtoFields(data, func(fn, wt, v uint64, _ []byte) bool {
		if wt != 0 {
			return true
		}
		if fn == 1 && !gotSec {
			sec = int64(v)
			gotSec = true
		} else if fn == 2 && !gotNanos {
			nanos = int64(v)
			gotNanos = true
		}
		return !(gotSec && gotNanos)
	})
	if sec < 0 || nanos < 0 || nanos >= 1_000_000_000 || sec > 86400 {
		return 0
	}
	ms := sec*1000 + (nanos+500_000)/1_000_000
	if ms < 0 {
		return 0
	}
	return ms
}

// ImageEvent records one generate_image tool invocation ($0.04 unit cost).
type ImageEvent struct {
	Timestamp  int64
	InstanceID string
	CascadeID  string
}

type protoField struct {
	varint uint64
	bytes  []byte
	isVar  bool
}

type protoDict map[uint64][]protoField

func parseVarint(data []byte, i int) (uint64, int, bool) {
	var val uint64
	var shift uint
	n := len(data)
	for i < n {
		b := data[i]
		i++
		val |= uint64(b&0x7F) << shift
		if b&0x80 == 0 {
			return val, i, true
		}
		shift += 7
		if shift >= 64 {
			return 0, i, false
		}
	}
	return val, i, false
}

// walkProtoFields iterates protobuf wire fields without allocating maps or slices.
// Returning false from fn stops scanning early.
func walkProtoFields(data []byte, fn func(fieldNum, wireType, varint uint64, raw []byte) bool) {
	i := 0
	n := len(data)
	for i < n {
		tag, next, ok := parseVarint(data, i)
		if !ok || tag == 0 {
			return
		}
		i = next
		fnum := tag >> 3
		wt := tag & 7
		switch wt {
		case 0:
			val, nextV, okV := parseVarint(data, i)
			if !okV {
				return
			}
			i = nextV
			if !fn(fnum, wt, val, nil) {
				return
			}
		case 1:
			if i+8 > n {
				return
			}
			raw := data[i : i+8]
			i += 8
			if !fn(fnum, wt, 0, raw) {
				return
			}
		case 2:
			ln, nextL, okL := parseVarint(data, i)
			if !okL {
				return
			}
			i = nextL
			if ln > uint64(n-i) {
				return
			}
			end := i + int(ln)
			raw := data[i:end]
			i = end
			if !fn(fnum, wt, 0, raw) {
				return
			}
		case 5:
			if i+4 > n {
				return
			}
			raw := data[i : i+4]
			i += 4
			if !fn(fnum, wt, 0, raw) {
				return
			}
		default:
			return
		}
	}
}

func protoFirstVarint(data []byte, target uint64) uint64 {
	var out uint64
	walkProtoFields(data, func(fn, wt, v uint64, _ []byte) bool {
		if fn == target {
			if wt == 0 {
				out = v
			}
			return false
		}
		return true
	})
	return out
}

func protoFirstBytes(data []byte, target uint64) []byte {
	var out []byte
	walkProtoFields(data, func(fn, wt, _ uint64, raw []byte) bool {
		if fn == target {
			if wt == 2 || wt == 1 || wt == 5 {
				out = raw
			}
			return false
		}
		return true
	})
	return out
}

func protoFirstString(data []byte, target uint64) string {
	b := protoFirstBytes(data, target)
	if len(b) == 0 {
		return ""
	}
	return string(b)
}

type protoUsageFields struct {
	modelEnum uint64
	input     int64
	output    int64
	cache     int64
	botID     string
	ts        int64
	thinking  int64
	resp      int64
}

func parseUsageProto(data []byte) protoUsageFields {
	var u protoUsageFields
	var seen uint16
	const (
		bitEnum  = 1 << 0
		bitIn    = 1 << 1
		bitOut   = 1 << 2
		bitCache = 1 << 3
		bitBot   = 1 << 4
		bitTS    = 1 << 5
		bitThink = 1 << 6
		bitResp  = 1 << 7
		allBits  = bitEnum | bitIn | bitOut | bitCache | bitBot | bitTS | bitThink | bitResp
	)
	walkProtoFields(data, func(fn, wt, v uint64, raw []byte) bool {
		switch fn {
		case 1:
			if seen&bitEnum == 0 {
				seen |= bitEnum
				if wt == 0 {
					u.modelEnum = v
				}
			}
		case 2:
			if seen&bitIn == 0 {
				seen |= bitIn
				if wt == 0 {
					u.input = int64(v)
				}
			}
		case 3:
			if seen&bitOut == 0 {
				seen |= bitOut
				if wt == 0 {
					u.output = int64(v)
				}
			}
		case 5:
			if seen&bitCache == 0 {
				seen |= bitCache
				if wt == 0 {
					u.cache = int64(v)
				}
			}
		case 7:
			if seen&bitBot == 0 {
				seen |= bitBot
				if len(raw) > 0 {
					u.botID = string(raw)
				}
			}
		case 8:
			if seen&bitTS == 0 {
				seen |= bitTS
				if wt == 0 {
					u.ts = int64(v)
				}
			}
		case 9:
			if seen&bitThink == 0 {
				seen |= bitThink
				if wt == 0 {
					u.thinking = int64(v)
				}
			}
		case 10:
			if seen&bitResp == 0 {
				seen |= bitResp
				if wt == 0 {
					u.resp = int64(v)
				}
			}
		}
		return seen != allBits
	})
	return u
}

func parseProtoDict(data []byte) protoDict {
	res := make(protoDict)
	i := 0
	n := len(data)
	for i < n {
		tag, next, ok := parseVarint(data, i)
		if !ok || tag == 0 {
			break
		}
		i = next
		fn := tag >> 3
		wt := tag & 7
		switch wt {
		case 0:
			val, nextV, okV := parseVarint(data, i)
			if !okV {
				return res
			}
			i = nextV
			res[fn] = append(res[fn], protoField{varint: val, isVar: true})
		case 1:
			if i+8 > n {
				return res
			}
			res[fn] = append(res[fn], protoField{bytes: data[i : i+8]})
			i += 8
		case 2:
			ln, nextL, okL := parseVarint(data, i)
			if !okL {
				return res
			}
			i = nextL
			if ln > uint64(n-i) {
				return res
			}
			end := i + int(ln)
			res[fn] = append(res[fn], protoField{bytes: data[i:end]})
			i = end
		case 5:
			if i+4 > n {
				return res
			}
			res[fn] = append(res[fn], protoField{bytes: data[i : i+4]})
			i += 4
		default:
			return res
		}
	}
	return res
}

func (d protoDict) firstVarint(fn uint64) uint64 {
	fs := d[fn]
	if len(fs) == 0 {
		return 0
	}
	return fs[0].varint
}

func (d protoDict) firstBytes(fn uint64) []byte {
	fs := d[fn]
	if len(fs) == 0 {
		return nil
	}
	return fs[0].bytes
}

func (d protoDict) firstString(fn uint64) string {
	b := d.firstBytes(fn)
	if len(b) == 0 {
		return ""
	}
	return string(b)
}

func resolveModelName(me uint64, mid, mn string, labelFn func(string) string) string {
	enums, _ := loadActivePricingOverrides()
	return resolveModelNameWithEnums(me, mid, mn, labelFn, enums)
}

func resolveModelNameWithEnums(me uint64, mid, mn string, labelFn func(string) string, enums map[uint64]string) string {
	if mn != "" {
		return mn
	}
	if labelFn != nil {
		if mid != "" {
			if l := labelFn(mid); l != "" {
				return l
			}
		}
		if me >= 1000 && me < 2000 {
			if l := labelFn(fmt.Sprintf("MODEL_PLACEHOLDER_M%d", me-1000)); l != "" {
				return l
			}
		}
	}
	if len(enums) > 0 {
		if n, ok := enums[me]; ok {
			return n
		}
	}
	if n, ok := ModelEnumNames[me]; ok {
		return n
	}
	if mid != "" {
		return mid
	}
	return fmt.Sprintf("Model(%d)", me)
}
