package colab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GGUF VRAM/KV estimation constants mirroring scarletkc/colab-playground/crates/core/src/quant.rs
// and assets/llama_worker.py so preflight estimates match the VM worker identically.
const (
	quantBudgetFraction     = 0.90
	quantReserveMiB         = 1024.0
	quantComputeMiB         = 512.0
	quantComputeFraction    = 0.08
	quantFallbackCtx        = 32768
	quantMinAutoCtx         = 4096
	quantFallbackKVBytesTok = 32768.0
	hfDefaultAPIBase        = "https://huggingface.co"
)

var quantKVFactor = map[string]float64{
	"f16":  1.0,
	"q8_0": 0.5,
	"q4_0": 0.25,
}

var quantLowBitPrefixes = []string{"IQ1", "IQ2", "Q2", "TQ1", "TQ2"}

// ModelPreset is a curated one-click Hugging Face GGUF preset suited to Colab GPUs.
type ModelPreset struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Repo           string `json:"repo"`
	RecommendedGPU string `json:"recommendedGpu"`
	MinVRAMGiB     int    `json:"minVramGib"`
	DefaultQuant   string `json:"defaultQuant"`
	DefaultCtx     int    `json:"defaultCtx"`
	Tag            string `json:"tag"`
	Description    string `json:"description"`
}

// CuratedModelPresets returns vetted one-click GGUF presets covering T4/L4/A100-40/A100-80.
func CuratedModelPresets() []ModelPreset {
	return []ModelPreset{
		{
			ID:             "qwen3-30b-a3b",
			Name:           "Qwen3 30B-A3B (MoE)",
			Repo:           "unsloth/Qwen3-30B-A3B-GGUF",
			RecommendedGPU: "L4",
			MinVRAMGiB:     20,
			DefaultQuant:   "auto",
			DefaultCtx:     32768,
			Tag:            "主力性价比",
			Description:    "MoE 3B 激活速度极快，L4 24GB 可跑 Q4_K_M / A100 40GB 可跑 Q8_0，适合代码与推理主力",
		},
		{
			ID:             "qwen3-32b",
			Name:           "Qwen3 32B Dense",
			Repo:           "unsloth/Qwen3-32B-GGUF",
			RecommendedGPU: "A100",
			MinVRAMGiB:     36,
			DefaultQuant:   "auto",
			DefaultCtx:     32768,
			Tag:            "强推理",
			Description:    "全参数 32B 模型，A100 40GB 自动选 Q6_K/Q4_K_M，A100 80GB 满血 Q8_0",
		},
		{
			ID:             "deepseek-r1-32b",
			Name:           "DeepSeek-R1 Distill Qwen 32B",
			Repo:           "unsloth/DeepSeek-R1-Distill-Qwen-32B-GGUF",
			RecommendedGPU: "A100",
			MinVRAMGiB:     36,
			DefaultQuant:   "auto",
			DefaultCtx:     32768,
			Tag:            "深度思考",
			Description:    "擅长复杂逻辑推理与数学推导，A100 40G/80G 流畅托管",
		},
		{
			ID:             "gemma-3-27b",
			Name:           "Gemma 3 27B IT (多模态)",
			Repo:           "unsloth/gemma-3-27b-it-GGUF",
			RecommendedGPU: "A100",
			MinVRAMGiB:     36,
			DefaultQuant:   "auto",
			DefaultCtx:     32768,
			Tag:            "Google 系",
			Description:    "Google 开源旗舰多模态模型，自动挂载 mmproj 视觉编码器",
		},
		{
			ID:             "qwen3-14b",
			Name:           "Qwen3 14B",
			Repo:           "unsloth/Qwen3-14B-GGUF",
			RecommendedGPU: "L4",
			MinVRAMGiB:     16,
			DefaultQuant:   "auto",
			DefaultCtx:     32768,
			Tag:            "低燃速",
			Description:    "L4 24GB 满载高量化，CCU 消耗仅为 A100 的约 1/3",
		},
		{
			ID:             "qwen3-0.6b-smoke",
			Name:           "Qwen3 0.6B (极速连通测试)",
			Repo:           "unsloth/Qwen3-0.6B-GGUF",
			RecommendedGPU: "T4",
			MinVRAMGiB:     0,
			DefaultQuant:   "auto",
			DefaultCtx:     8192,
			Tag:            "冒烟验证",
			Description:    "仅 ~600MB，30 秒内完成下载启动与本地 OpenAI API 端到端验证",
		},
	}
}

// HFFileEntry is a minimal file entry returned by Hugging Face tree API.
type HFFileEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// GGUFVariant aggregates one quantization variant (including multi-shard GGUF files).
type GGUFVariant struct {
	Quant    string   `json:"quant"`
	Files    []string `json:"files"`
	SizeByte int64    `json:"sizeBytes"`
	SizeGiB  float64  `json:"sizeGib"`
}

// QuantFitInput configures VRAM and context constraints for FitAuto / FitFixed.
type QuantFitInput struct {
	VRAMMiB         float64
	Ctx             int
	ModelCtx        int
	KV              string
	MMProjBytes     int64
	KVBytesPerToken float64
}

// QuantChoice is the fitted quantization + KV cache + context window plan for a GPU.
type QuantChoice struct {
	Quant       string   `json:"quant"`
	KV          string   `json:"kv"`
	Ctx         int      `json:"ctx"`
	EstimateMiB int      `json:"estimateMib"`
	BudgetMiB   int      `json:"budgetMib"`
	CtxReduced  bool     `json:"ctxReduced"`
	KVReduced   bool     `json:"kvReduced"`
	Files       []string `json:"files"`
}

// GPUFitPreview summarizes what FitAuto selects on a specific GPU memory profile.
type GPUFitPreview struct {
	Profile string       `json:"profile"` // e.g. "T4 16GB"
	VRAMGiB int          `json:"vramGib"`
	Fits    bool         `json:"fits"`
	Choice  *QuantChoice `json:"choice,omitempty"`
}

// HFRepoInspection is returned by InspectHFRepo / GET /api/colab/hf/inspect.
type HFRepoInspection struct {
	Repo      string          `json:"repo"`
	Variants  []GGUFVariant   `json:"variants"`
	MMProj    []HFFileEntry   `json:"mmproj,omitempty"`
	Previews  []GPUFitPreview `json:"previews"`
	CheckedAt int64           `json:"checkedAt"`
}

// IsQuantToken reports whether token is a standard GGUF quantization label (e.g. Q4_K_M, IQ3_XS, F16, MXFP4).
func IsQuantToken(token string) bool {
	u := strings.ToUpper(strings.TrimSpace(token))
	if u == "" {
		return false
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	if u == "F16" || u == "F32" || u == "BF16" || strings.HasPrefix(u, "MXFP4") {
		return true
	}
	for _, pref := range []string{"IQ", "TQ", "Q"} {
		if strings.HasPrefix(u, pref) {
			rest := u[len(pref):]
			return len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9'
		}
	}
	return false
}

// QuantLabel extracts a canonical quantization label (including UD-* dynamic quant prefix)
// from a GGUF file path, stripping shard suffixes like `-00001-of-00003`.
func QuantLabel(path string) string {
	base := path
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	if !strings.HasSuffix(strings.ToLower(base), ".gguf") {
		return ""
	}
	stem := base[:len(base)-5]
	if len(stem) >= 15 {
		tail := stem[len(stem)-15:]
		if tail[0] == '-' && isAllDigits(tail[1:6]) && tail[6:10] == "-of-" && isAllDigits(tail[10:15]) {
			stem = stem[:len(stem)-15]
		}
	}
	tokens := strings.FieldsFunc(stem, func(r rune) bool { return r == '-' || r == '.' })
	for i := len(tokens) - 1; i >= 0; i-- {
		if IsQuantToken(tokens[i]) {
			label := strings.ToUpper(tokens[i])
			if i > 0 && strings.EqualFold(tokens[i-1], "ud") {
				return "UD-" + label
			}
			return label
		}
	}
	return ""
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// GroupGGUFFiles groups raw Hugging Face repo file listings into sorted GGUF variants and mmproj files.
func GroupGGUFFiles(files []HFFileEntry) ([]GGUFVariant, []HFFileEntry) {
	byLabel := make(map[string]*GGUFVariant)
	var mmproj []HFFileEntry
	for _, f := range files {
		low := strings.ToLower(f.Path)
		if !strings.HasSuffix(low, ".gguf") {
			continue
		}
		base := low
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		if strings.Contains(base, "mmproj") {
			mmproj = append(mmproj, f)
			continue
		}
		label := QuantLabel(f.Path)
		if label == "" {
			continue
		}
		v, ok := byLabel[label]
		if !ok {
			v = &GGUFVariant{Quant: label}
			byLabel[label] = v
		}
		v.Files = append(v.Files, f.Path)
		v.SizeByte += f.Size
	}
	variants := make([]GGUFVariant, 0, len(byLabel))
	for _, v := range byLabel {
		sort.Strings(v.Files)
		v.SizeGiB = math.Round((float64(v.SizeByte)/(1024*1024*1024))*100) / 100
		variants = append(variants, *v)
	}
	sort.Slice(variants, func(i, j int) bool {
		if variants[i].SizeByte != variants[j].SizeByte {
			return variants[i].SizeByte > variants[j].SizeByte
		}
		return variants[i].Quant < variants[j].Quant
	})
	sort.Slice(mmproj, func(i, j int) bool {
		return mmproj[i].Size > mmproj[j].Size
	})
	return variants, mmproj
}

func isLowBitQuant(q string) bool {
	u := strings.ToUpper(strings.TrimPrefix(q, "UD-"))
	for _, p := range quantLowBitPrefixes {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func isFullPrecisionQuant(q string) bool {
	u := strings.ToUpper(q)
	return u == "F16" || u == "BF16" || u == "F32"
}

func buildCtxLadder(inp QuantFitInput) ([]int, int) {
	if inp.Ctx > 0 {
		return []int{inp.Ctx}, inp.Ctx
	}
	mx := inp.ModelCtx
	if mx <= 0 {
		mx = quantFallbackCtx
	}
	ladder := []int{mx}
	c := mx
	for c/2 >= quantMinAutoCtx {
		c /= 2
		ladder = append(ladder, c)
	}
	return ladder, mx
}

func tryFitQuant(v GGUFVariant, inp QuantFitInput, ctx, maxCtx int) *QuantChoice {
	kvb := inp.KVBytesPerToken
	if kvb <= 0 {
		kvb = quantFallbackKVBytesTok
	}
	budget := inp.VRAMMiB * quantBudgetFraction
	const mib = 1024.0 * 1024.0
	w := float64(v.SizeByte) / mib
	mm := float64(inp.MMProjBytes) / mib
	kvs := []string{"f16", "q8_0"}
	if strings.TrimSpace(inp.KV) != "" && !strings.EqualFold(inp.KV, "auto") {
		kvs = []string{strings.ToLower(strings.TrimSpace(inp.KV))}
	}
	for _, kv := range kvs {
		fac, ok := quantKVFactor[kv]
		if !ok {
			fac = 1.0
		}
		est := w + mm + kvb*fac*float64(ctx)/mib + quantReserveMiB + quantComputeMiB + quantComputeFraction*w
		if est <= budget {
			return &QuantChoice{
				Quant:       v.Quant,
				KV:          kv,
				Ctx:         ctx,
				EstimateMiB: int(math.Ceil(est)),
				BudgetMiB:   int(budget),
				CtxReduced:  ctx < maxCtx,
				KVReduced:   (strings.TrimSpace(inp.KV) == "" || strings.EqualFold(inp.KV, "auto")) && kv != "f16",
				Files:       append([]string(nil), v.Files...),
			}
		}
	}
	return nil
}

// FitAuto selects the highest-quality quantization fitting VRAMMiB while preferring non-low-bit quants and full context.
func FitAuto(variants []GGUFVariant, inp QuantFitInput) *QuantChoice {
	pool := make([]GGUFVariant, 0, len(variants))
	for _, v := range variants {
		if !isFullPrecisionQuant(v.Quant) {
			pool = append(pool, v)
		}
	}
	if len(pool) == 0 {
		pool = append(pool, variants...)
	}
	normal := make([]GGUFVariant, 0, len(pool))
	for _, v := range pool {
		if !isLowBitQuant(v.Quant) {
			normal = append(normal, v)
		}
	}
	ladder, maxCtx := buildCtxLadder(inp)
	for _, tier := range [][]GGUFVariant{normal, pool} {
		for _, ctx := range ladder {
			for _, v := range tier {
				if choice := tryFitQuant(v, inp, ctx, maxCtx); choice != nil {
					return choice
				}
			}
		}
	}
	return nil
}

// FitFixed attempts to fit a specific user-selected quant label, returning alternative fitting quant names if it does not fit.
func FitFixed(variants []GGUFVariant, quant string, inp QuantFitInput) (*QuantChoice, []string) {
	var target *GGUFVariant
	for i := range variants {
		if strings.EqualFold(variants[i].Quant, strings.TrimSpace(quant)) {
			target = &variants[i]
			break
		}
	}
	if target == nil {
		return nil, nil
	}
	ladder, maxCtx := buildCtxLadder(inp)
	for _, ctx := range ladder {
		if choice := tryFitQuant(*target, inp, ctx, maxCtx); choice != nil {
			return choice, nil
		}
	}
	var fitting []string
	for _, w := range variants {
		for _, ctx := range ladder {
			if tryFitQuant(w, inp, ctx, maxCtx) != nil {
				fitting = append(fitting, w.Quant)
				break
			}
		}
	}
	return nil, fitting
}

var hfRepoSegmentRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func normalizeHFRepo(raw string) (string, error) {
	repo := strings.TrimSpace(raw)
	repo = strings.TrimPrefix(repo, "https://huggingface.co/")
	repo = strings.TrimPrefix(repo, "http://huggingface.co/")
	repo = strings.Trim(repo, "/")
	if strings.ContainsAny(repo, "?# \t\r\n") || strings.Contains(repo, "..") {
		return "", fmt.Errorf("无效的 Hugging Face 仓库格式 %q（不允许包含 ../?/#/空白）", raw)
	}
	parts := strings.Split(repo, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("无效的 Hugging Face 仓库格式 %q（应为 owner/repo，例如 unsloth/Qwen3-30B-A3B-GGUF）", raw)
	}
	owner, name := parts[0], parts[1]
	if !hfRepoSegmentRe.MatchString(owner) || !hfRepoSegmentRe.MatchString(name) {
		return "", fmt.Errorf("无效的 Hugging Face 仓库格式 %q（仅允许字母/数字/._-）", raw)
	}
	return owner + "/" + name, nil
}

var defaultHFHTTPClient = &http.Client{Timeout: 15 * time.Second}

// InspectHFRepo queries the Hugging Face tree API for GGUF files and computes fit previews
// across Colab's standard GPU VRAM tiers (T4 16GB, L4 24GB, A100 40GB, A100/H100 80GB).
func InspectHFRepo(ctx context.Context, repo, hfToken, apiBase string, hc *http.Client) (*HFRepoInspection, error) {
	repo, err := normalizeHFRepo(repo)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(apiBase) == "" {
		apiBase = hfDefaultAPIBase
	}
	if hc == nil {
		hc = defaultHFHTTPClient
	}

	base := strings.TrimRight(apiBase, "/")
	body, status, err := fetchHFJSON(ctx, hc, base+"/api/models/"+repo+"/tree/main?recursive=true", hfToken)
	if err != nil {
		return nil, fmt.Errorf("请求 Hugging Face 失败：%w", err)
	}
	if status == http.StatusNotFound {
		// Fallback to master or repo metadata's sha/defaultBranch.
		body, status, err = fetchHFJSON(ctx, hc, base+"/api/models/"+repo+"/tree/master?recursive=true", hfToken)
		if err != nil {
			return nil, fmt.Errorf("请求 Hugging Face 失败：%w", err)
		}
		if status == http.StatusNotFound {
			if metaBody, mStatus, mErr := fetchHFJSON(ctx, hc, base+"/api/models/"+repo, hfToken); mErr == nil && mStatus == http.StatusOK {
				var meta struct {
					DefaultBranch string `json:"defaultBranch"`
					SHA           string `json:"sha"`
				}
				if json.Unmarshal(metaBody, &meta) == nil {
					ref := strings.TrimSpace(meta.DefaultBranch)
					if ref == "" {
						ref = strings.TrimSpace(meta.SHA)
					}
					if ref != "" && ref != "main" && ref != "master" {
						body, status, err = fetchHFJSON(ctx, hc, base+"/api/models/"+repo+"/tree/"+url.PathEscape(ref)+"?recursive=true", hfToken)
						if err != nil {
							return nil, fmt.Errorf("请求 Hugging Face 失败：%w", err)
						}
					}
				}
			}
		}
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("Hugging Face 返回 HTTP %d（若为受限仓库请提供 HF_TOKEN）", status)
	}

	var rawEntries []struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		LFS  *struct {
			Size int64 `json:"size"`
		} `json:"lfs"`
	}
	if err := json.Unmarshal(body, &rawEntries); err != nil {
		return nil, fmt.Errorf("解析 Hugging Face 文件树失败：%w", err)
	}

	files := make([]HFFileEntry, 0, len(rawEntries))
	for _, e := range rawEntries {
		if e.Type != "" && e.Type != "file" {
			continue
		}
		sz := e.Size
		if e.LFS != nil && e.LFS.Size > 0 {
			sz = e.LFS.Size
		}
		files = append(files, HFFileEntry{Path: e.Path, Size: sz})
	}
	variants, mmproj := GroupGGUFFiles(files)
	if len(variants) == 0 {
		return nil, errors.New("该仓库中未发现可识别的 .gguf 量化文件")
	}

	var mmBytes int64
	if len(mmproj) > 0 {
		mmBytes = mmproj[0].Size
	}
	profiles := []struct {
		name string
		gib  int
	}{
		{"T4 15GB", 15},
		{"L4 22GB", 22},
		{"A100 40GB", 40},
		{"A100/H100 80GB", 80},
	}
	previews := make([]GPUFitPreview, 0, len(profiles))
	for _, p := range profiles {
		choice := FitAuto(variants, QuantFitInput{
			VRAMMiB:     float64(p.gib) * 1024.0,
			MMProjBytes: mmBytes,
		})
		previews = append(previews, GPUFitPreview{
			Profile: p.name,
			VRAMGiB: p.gib,
			Fits:    choice != nil,
			Choice:  choice,
		})
	}

	return &HFRepoInspection{
		Repo:      repo,
		Variants:  variants,
		MMProj:    mmproj,
		Previews:  previews,
		CheckedAt: time.Now().Unix(),
	}, nil
}

// ParseSemverAtLeast checks whether raw version string (e.g. "colab 0.8.2") is >= (maj, min, patch).
func ParseSemverAtLeast(raw string, wantMaj, wantMin, wantPatch int) (string, bool) {
	fields := strings.Fields(raw)
	for _, f := range fields {
		clean := strings.TrimPrefix(strings.TrimSpace(f), "v")
		parts := strings.Split(clean, ".")
		if len(parts) < 2 {
			continue
		}
		maj, err1 := strconv.Atoi(digitsPrefix(parts[0]))
		min, err2 := strconv.Atoi(digitsPrefix(parts[1]))
		if err1 != nil || err2 != nil {
			continue
		}
		patch := 0
		if len(parts) >= 3 {
			patch, _ = strconv.Atoi(digitsPrefix(parts[2]))
		}
		ver := fmt.Sprintf("%d.%d.%d", maj, min, patch)
		if maj != wantMaj {
			return ver, maj > wantMaj
		}
		if min != wantMin {
			return ver, min > wantMin
		}
		return ver, patch >= wantPatch
	}
	return strings.TrimSpace(raw), false
}

func fetchHFJSON(ctx context.Context, hc *http.Client, targetURL, hfToken string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if tok := strings.TrimSpace(hfToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if rerr != nil {
		return nil, resp.StatusCode, rerr
	}
	return body, resp.StatusCode, nil
}

func digitsPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}
