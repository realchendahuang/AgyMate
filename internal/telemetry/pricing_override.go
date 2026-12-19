package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/realchendahuang/AgyMate/internal/config"
)

// PricingOverrideRule matches a model name/ID substring (case-insensitive) to custom per-1M USD prices.
type PricingOverrideRule struct {
	Match      string  `json:"match"`
	PromoIn    float64 `json:"promoIn,omitempty"`
	PromoCache float64 `json:"promoCache,omitempty"`
	PromoOut   float64 `json:"promoOut,omitempty"`
	StdIn      float64 `json:"stdIn"`
	StdCache   float64 `json:"stdCache"`
	StdOut     float64 `json:"stdOut"`
}

// PricingOverrides defines optional user overrides loaded from ~/.config/agymate/pricing.json.
type PricingOverrides struct {
	Enums  map[string]string     `json:"enums,omitempty"`
	Models []PricingOverrideRule `json:"models,omitempty"`
}

type pricingCacheState struct {
	mu           sync.RWMutex
	path         string
	exists       bool
	mtime        int64
	size         int64
	gen          uint64
	enums        map[uint64]string
	rules        []compiledPricingRule
	checked      bool
	lastErrMtime int64
	lastErrSize  int64
	lastErrPath  string
}

type compiledPricingRule struct {
	matchLower string
	pricing    ModelPricing
}

// pricingResolver snapshots active pricing override rules once per query and memoizes
// per-(modelName, modelID) pricing lookups so hot loops avoid repeated os.Stat, lock,
// and substring scans.
type pricingResolver struct {
	rules []compiledPricingRule
	gen   uint64
	cache map[string]ModelPricing
}

func newPricingResolver() *pricingResolver {
	_, rules, gen := loadActivePricingOverridesWithGen()
	return &pricingResolver{
		rules: rules,
		gen:   gen,
		cache: make(map[string]ModelPricing, 16),
	}
}

func (r *pricingResolver) PricingForModel(modelName, modelID string) ModelPricing {
	key := modelName + "\x00" + modelID
	if p, ok := r.cache[key]; ok {
		return p
	}
	p := pricingForModelWithRules(modelName, modelID, r.rules)
	r.cache[key] = p
	return p
}

var pricingCache pricingCacheState

func loadActivePricingOverrides() (map[uint64]string, []compiledPricingRule) {
	enums, rules, _ := loadActivePricingOverridesWithGen()
	return enums, rules
}

func loadActivePricingOverridesWithGen() (map[uint64]string, []compiledPricingRule, uint64) {
	p := config.PricingPath()
	info, err := os.Stat(p)

	if err != nil || info.IsDir() {
		pricingCache.mu.RLock()
		if pricingCache.path == p && !pricingCache.exists && pricingCache.checked {
			gen := pricingCache.gen
			pricingCache.mu.RUnlock()
			return nil, nil, gen
		}
		pricingCache.mu.RUnlock()

		pricingCache.mu.Lock()
		pricingCache.path = p
		pricingCache.exists = false
		pricingCache.mtime = 0
		pricingCache.size = 0
		pricingCache.enums = nil
		pricingCache.rules = nil
		pricingCache.checked = true
		pricingCache.gen++
		gen := pricingCache.gen
		pricingCache.mu.Unlock()
		return nil, nil, gen
	}

	mt := info.ModTime().UnixNano()
	sz := info.Size()

	pricingCache.mu.RLock()
	if pricingCache.path == p && pricingCache.exists && pricingCache.mtime == mt && pricingCache.size == sz {
		enums, rules, gen := pricingCache.enums, pricingCache.rules, pricingCache.gen
		pricingCache.mu.RUnlock()
		return enums, rules, gen
	}
	pricingCache.mu.RUnlock()

	raw, rerr := os.ReadFile(p)
	if rerr != nil {
		pricingCache.mu.RLock()
		enums, rules, gen := pricingCache.enums, pricingCache.rules, pricingCache.gen
		pricingCache.mu.RUnlock()
		return enums, rules, gen
	}
	var doc PricingOverrides
	if jerr := json.Unmarshal(raw, &doc); jerr != nil {
		pricingCache.mu.Lock()
		if pricingCache.lastErrPath != p || pricingCache.lastErrMtime != mt || pricingCache.lastErrSize != sz {
			pricingCache.lastErrPath = p
			pricingCache.lastErrMtime = mt
			pricingCache.lastErrSize = sz
			fmt.Fprintf(os.Stderr, "[agymate] warning: failed to parse pricing override %s: %v\n", p, jerr)
		}
		enums, rules, gen := pricingCache.enums, pricingCache.rules, pricingCache.gen
		pricingCache.mu.Unlock()
		return enums, rules, gen
	}

	enums := make(map[uint64]string, len(doc.Enums))
	for k, v := range doc.Enums {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if id, perr := strconv.ParseUint(strings.TrimSpace(k), 10, 64); perr == nil {
			enums[id] = v
		}
	}

	rules := make([]compiledPricingRule, 0, len(doc.Models))
	for _, r := range doc.Models {
		m := strings.ToLower(strings.TrimSpace(r.Match))
		if m == "" {
			continue
		}
		mp := ModelPricing{
			StdIn:      r.StdIn,
			StdCache:   r.StdCache,
			StdOut:     r.StdOut,
			PromoIn:    r.PromoIn,
			PromoCache: r.PromoCache,
			PromoOut:   r.PromoOut,
		}
		if mp.PromoIn == 0 && mp.StdIn > 0 {
			mp.PromoIn = mp.StdIn
		}
		if mp.PromoCache == 0 && mp.StdCache > 0 {
			mp.PromoCache = mp.StdCache
		}
		if mp.PromoOut == 0 && mp.StdOut > 0 {
			mp.PromoOut = mp.StdOut
		}
		rules = append(rules, compiledPricingRule{matchLower: m, pricing: mp})
	}

	pricingCache.mu.Lock()
	pricingCache.path = p
	pricingCache.exists = true
	pricingCache.mtime = mt
	pricingCache.size = sz
	pricingCache.enums = enums
	pricingCache.rules = rules
	pricingCache.checked = true
	pricingCache.gen++
	gen := pricingCache.gen
	pricingCache.mu.Unlock()
	return enums, rules, gen
}

func matchPricingOverride(low string, rules []compiledPricingRule) (ModelPricing, bool) {
	for _, r := range rules {
		if strings.Contains(low, r.matchLower) {
			return r.pricing, true
		}
	}
	return ModelPricing{}, false
}
