package telemetry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

// ExportOptions controls conversation Markdown / Handoff export formatting and privacy redaction.
type ExportOptions struct {
	Mode     string // digest | full | handoff
	Redact   bool
	Lang     string // en | zh
	MaxTurns int    // handoff recent turn cap (default 6)
}

// ConversationExport is the rendered Markdown export bundle for Web UI and CLI.
type ConversationExport struct {
	CascadeID  string `json:"cascadeId"`
	InstanceID string `json:"instanceId,omitempty"`
	Title      string `json:"title"`
	Workspace  string `json:"workspace,omitempty"`
	Mode       string `json:"mode"`
	Redacted   bool   `json:"redacted"`
	Restored   bool   `json:"restored,omitempty"`
	Filename   string `json:"filename"`
	Markdown   string `json:"markdown"`
}

var (
	exportEmailRe      = regexp.MustCompile(`([A-Za-z0-9._%+-])([A-Za-z0-9._%+-]*)(@[A-Za-z0-9.-]+\.[A-Za-z]{2,})`)
	exportBearerRe     = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._\-/+=]{16,}`)
	exportSecretPrefRe = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_\-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AIza[0-9A-Za-z_\-]{30,}|xox[baprs]-[A-Za-z0-9\-]{16,}|AKIA[0-9A-Z]{16})\b`)
	exportTGTokenRe    = regexp.MustCompile(`\b\d{8,12}:[A-Za-z0-9_\-]{30,}\b`)
	exportPEMBlockRe   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	exportUnixUserRe   = regexp.MustCompile(`(/(?:Users|home)/)([^/\s"'` + "`" + `]+)`)
	exportWinUserRe    = regexp.MustCompile(`(?i)([A-Z]:\\Users\\)([^\\\s"'` + "`" + `]+)`)
)

// RedactText masks local user home directories, email addresses, and common API keys/tokens.
func RedactText(s, homeDir string) string {
	if s == "" {
		return s
	}
	out := exportPEMBlockRe.ReplaceAllString(s, "[REDACTED_PRIVATE_KEY]")
	if homeDir = strings.TrimSpace(homeDir); homeDir != "" {
		cleanHome := strings.TrimRight(homeDir, "/\\")
		if cleanHome != "" {
			out = strings.ReplaceAll(out, cleanHome, "~")
			slashHome := strings.ReplaceAll(cleanHome, `\`, `/`)
			if slashHome != cleanHome {
				out = strings.ReplaceAll(out, slashHome, "~")
			}
		}
	}
	out = exportUnixUserRe.ReplaceAllString(out, `${1}<user>`)
	out = exportWinUserRe.ReplaceAllString(out, `${1}<user>`)
	out = exportEmailRe.ReplaceAllString(out, `${1}***${3}`)
	out = exportBearerRe.ReplaceAllString(out, `${1}[REDACTED]`)
	out = exportSecretPrefRe.ReplaceAllString(out, `[REDACTED_SECRET]`)
	out = exportTGTokenRe.ReplaceAllString(out, `[REDACTED_TOKEN]`)
	return out
}

// NormalizeExportMode validates export mode, defaulting to "digest".
func NormalizeExportMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "full":
		return "full"
	case "handoff":
		return "handoff"
	default:
		return "digest"
	}
}

type exportTurnRecord struct {
	Turn       int
	GenIndex   int
	Timestamp  int64
	TimeStr    string
	ModelName  string
	UserText   string
	AgentText  string
	Tools      []TurnTool
	Prompt     int64
	Output     int64
	CachePct   float64
	CostUSD    float64
	Compacted  bool
	Spike      bool
	CacheBust  bool
	BustReason string
}

// ExportConversation renders a local conversation transcript as clean Markdown (digest/full)
// or a structured session handoff prompt, with optional privacy redaction.
func (s *Store) ExportConversation(
	ctx context.Context,
	instList []instances.Instance,
	instFilter, cascadeID, pricingMode string,
	opts ExportOptions,
) (ConversationExport, error) {
	cascadeID = strings.TrimSpace(cascadeID)
	if cascadeID == "" {
		return ConversationExport{}, fmt.Errorf("missing cascadeId")
	}
	mode := NormalizeExportMode(opts.Mode)
	lang := strings.ToLower(strings.TrimSpace(opts.Lang))
	if lang != "zh" {
		lang = "en"
	}
	if pricingMode == "" {
		pricingMode = "std"
	}
	maxHandoffTurns := opts.MaxTurns
	if maxHandoffTurns <= 0 {
		maxHandoffTurns = 6
	}

	detail := s.QueryConversationDetail(ctx, instList, instFilter, cascadeID, pricingMode)

	// Locate the underlying <cascadeId>.db so we can read untruncated user/agent steps.
	var targetDB string
	for _, inst := range instList {
		if instFilter != "" && instFilter != "all" && inst.ID != instFilter {
			continue
		}
		for _, gdir := range inst.GeminiDirs {
			cand := filepath.Join(gdir, "conversations", cascadeID+".db")
			if _, err := os.Stat(cand); err == nil {
				targetDB = cand
				if detail.InstanceID == "" {
					detail.InstanceID = inst.ID
				}
				break
			}
		}
		if targetDB != "" {
			break
		}
	}

	var records []exportTurnRecord
	var checkpoints []CheckpointDetail
	restored := detail.Restored

	if targetDB != "" {
		records, checkpoints = s.readFullExportTurns(targetDB, detail, pricingMode)
	}
	if len(records) == 0 && len(detail.RestoredChunks) > 0 {
		restored = true
		for i, ch := range detail.RestoredChunks {
			records = append(records, exportTurnRecord{
				Turn:      i + 1,
				UserText:  cleanExportBody(ch.User),
				AgentText: cleanExportBody(ch.Agent),
			})
		}
	}
	if len(records) == 0 && len(detail.Turns) > 0 {
		for _, td := range detail.Turns {
			records = append(records, exportTurnRecord{
				Turn:       td.Turn,
				GenIndex:   td.GenIndex,
				Timestamp:  td.Timestamp,
				TimeStr:    td.TimeStr,
				ModelName:  td.ModelName,
				UserText:   td.UserSnippet,
				AgentText:  td.AgentSnippet,
				Tools:      td.Tools,
				Prompt:     td.PromptTokens,
				Output:     td.OutputTokens,
				CachePct:   td.CacheHitPct,
				CostUSD:    td.CostUSD,
				Compacted:  td.Compacted,
				Spike:      td.Spike,
				CacheBust:  td.CacheBust,
				BustReason: td.CacheBustReason,
			})
		}
	}
	if len(checkpoints) == 0 {
		checkpoints = detail.Checkpoints
	}

	if len(records) == 0 && detail.Title == "" {
		return ConversationExport{}, fmt.Errorf("conversation %s not found", cascadeID)
	}

	title := strings.TrimSpace(detail.Title)
	if title == "" {
		if len(cascadeID) > 12 {
			title = cascadeID[:12]
		} else {
			title = cascadeID
		}
	}

	var md string
	switch mode {
	case "handoff":
		md = renderHandoffMarkdown(detail, title, records, checkpoints, maxHandoffTurns, lang, restored)
	case "full":
		md = renderTranscriptMarkdown(detail, title, records, checkpoints, true, lang, restored)
	default:
		md = renderTranscriptMarkdown(detail, title, records, checkpoints, false, lang, restored)
	}

	outTitle := title
	outWS := detail.Workspace
	if opts.Redact {
		home, _ := os.UserHomeDir()
		md = RedactText(md, home)
		outTitle = RedactText(outTitle, home)
		outWS = RedactText(outWS, home)
	}

	slug := slugifyFilename(outTitle)
	if slug == "" {
		slug = slugifyFilename(cascadeID)
	}
	filename := fmt.Sprintf("agymate-%s-%s.md", mode, slug)

	return ConversationExport{
		CascadeID:  cascadeID,
		InstanceID: detail.InstanceID,
		Title:      outTitle,
		Workspace:  outWS,
		Mode:       mode,
		Redacted:   opts.Redact,
		Restored:   restored,
		Filename:   filename,
		Markdown:   md,
	}, nil
}

func (s *Store) readFullExportTurns(dbPath string, detail ConversationDetail, pricingMode string) ([]exportTurnRecord, []CheckpointDetail) {
	enumOverrides, rules, pricingGen := loadActivePricingOverridesWithGen()
	pr := &pricingResolver{rules: rules, gen: pricingGen, cache: make(map[string]ModelPricing, 8)}

	con, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return nil, nil
	}
	defer con.Close()

	userByGen := make(map[int]string)
	agentByGen := make(map[int]string)
	toolsByGen := make(map[int][]TurnTool)
	tsByStep := make(map[int]int64)
	var checkpoints []CheckpointDetail
	var pendingUser string

	stepRows, err := con.Query(`SELECT idx, step_type, metadata, step_payload FROM steps ORDER BY idx ASC`)
	if err == nil {
		for stepRows.Next() {
			var idx, stype int
			var meta, pay []byte
			if stepRows.Scan(&idx, &stype, &meta, &pay) != nil {
				continue
			}
			md := parseProtoDict(meta)
			if b1 := md.firstBytes(1); len(b1) > 0 {
				tsByStep[idx] = int64(parseProtoDict(b1).firstVarint(1))
			}
			payDict := parseProtoDict(pay)
			if stype == 14 { // USER_INPUT
				if uBytes := payDict.firstBytes(19); len(uBytes) > 0 {
					if txt := cleanExportBody(parseProtoDict(uBytes).firstString(2)); txt != "" {
						pendingUser = txt
					}
				}
			}
			if stype == 23 { // CHECKPOINT
				if cBytes := payDict.firstBytes(30); len(cBytes) > 0 {
					ck := parseProtoDict(cBytes)
					checkpoints = append(checkpoints, CheckpointDetail{
						Index:     int(ck.firstVarint(1)),
						StartStep: int(ck.firstVarint(11)),
						EndStep:   int(ck.firstVarint(12)),
						Intent:    cleanExportBody(ck.firstString(4)),
					})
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
				if _, exists := userByGen[gIdx]; !exists {
					userByGen[gIdx] = pendingUser
					pendingUser = ""
				}
			}
			if stype == 15 { // PLANNER_RESPONSE
				if pBytes := payDict.firstBytes(20); len(pBytes) > 0 {
					if txt := cleanExportBody(parseProtoDict(pBytes).firstString(1)); txt != "" {
						agentByGen[gIdx] = txt
					}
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
					toolsByGen[gIdx] = append(toolsByGen[gIdx], TurnTool{
						Name:    name,
						Summary: summarizeToolArgs(argsJSON),
						Tokens:  tok,
					})
				}
			}
		}
		stepRows.Close()
	}

	turnMetaByGen := make(map[int]TurnDetail, len(detail.Turns))
	for _, td := range detail.Turns {
		turnMetaByGen[td.GenIndex] = td
	}

	grows, err := con.Query(`SELECT idx, data FROM gen_metadata ORDER BY idx ASC`)
	if err != nil {
		return nil, checkpoints
	}
	defer grows.Close()

	var records []exportTurnRecord
	var prevPrompt int64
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
		u4 := parseProtoDict(m1.firstBytes(4))
		inp := int64(u4.firstVarint(2))
		out := int64(u4.firstVarint(3))
		cache := int64(u4.firstVarint(5))
		think := int64(u4.firstVarint(9))
		resp := int64(u4.firstVarint(10))
		if resp <= 0 && out > think {
			resp = out - think
		}
		if inp == 0 && cache == 0 && out == 0 {
			continue
		}
		me := m1.firstVarint(3)
		if me == 0 {
			me = u4.firstVarint(1)
		}
		mid := m1.firstString(19)
		mn := m1.firstString(21)
		modelName := resolveModelNameWithEnums(me, mid, mn, s.labelFn, enumOverrides)

		var ts int64
		for _, f := range m1[20] {
			kvd := parseProtoDict(f.bytes)
			if kvd.firstString(1) == "last_step_index" {
				if stepNo, ok := parsePositiveInt(kvd.firstString(2)); ok {
					if t, found := tsByStep[stepNo]; found {
						ts = t
					}
				}
			}
		}
		if ts == 0 {
			if u4Ts := int64(u4.firstVarint(8)); u4Ts > 1_000_000_000 {
				ts = u4Ts
			}
		}

		prompt := inp + cache
		compacted := prevPrompt > 0 && prevPrompt-prompt > 5000 && float64(prompt) <= float64(prevPrompt)*0.75
		prevPrompt = prompt
		sm := computeSpeedMetrics(inp, cache, out, resp, 0, 0)
		cc := computeCallCostWithPricing(pr.PricingForModel(modelName, mid), inp, cache, out, think, resp, pricingMode)

		timeStr := ""
		if ts > 0 {
			timeStr = time.Unix(ts, 0).Format("2006-01-02 15:04:05")
		}
		rec := exportTurnRecord{
			Turn:      len(records) + 1,
			GenIndex:  gidx,
			Timestamp: ts,
			TimeStr:   timeStr,
			ModelName: modelName,
			UserText:  userByGen[gidx],
			AgentText: agentByGen[gidx],
			Tools:     toolsByGen[gidx],
			Prompt:    prompt,
			Output:    out,
			CachePct:  sm.CachePct,
			CostUSD:   cc.TotalUSD,
			Compacted: compacted,
		}
		if td, ok := turnMetaByGen[gidx]; ok {
			rec.Spike = td.Spike
			rec.CacheBust = td.CacheBust
			rec.BustReason = td.CacheBustReason
		}
		records = append(records, rec)
	}
	return records, checkpoints
}

func renderTranscriptMarkdown(
	detail ConversationDetail,
	title string,
	records []exportTurnRecord,
	checkpoints []CheckpointDetail,
	full bool,
	lang string,
	restored bool,
) string {
	zh := lang == "zh"
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\n", title)
	if zh {
		fmt.Fprintf(&b, "- **会话 ID**：`%s`\n", detail.CascadeID)
		if detail.Workspace != "" {
			fmt.Fprintf(&b, "- **工作区**：`%s`\n", detail.Workspace)
		}
		if detail.ModelName != "" {
			fmt.Fprintf(&b, "- **主力模型**：`%s`\n", detail.ModelName)
		}
		if detail.TotalInput+detail.TotalCache+detail.TotalOutput > 0 {
			fmt.Fprintf(&b, "- **Token 与成本**：输入 %s · 缓存 %s (命中 %.1f%%) · 输出 %s · 等效费用 $%.4f\n",
				formatCompactInt(detail.TotalInput),
				formatCompactInt(detail.TotalCache),
				detail.CacheHitPct,
				formatCompactInt(detail.TotalOutput),
				detail.TotalUSD,
			)
		}
		if detail.Forensics != nil {
			fmt.Fprintf(&b, "- **上下文健康**：`%s`（膨胀拐点 %d 次 · 缓存断崖 %d 次 · 估算浪费 $%.4f）\n",
				detail.Forensics.HealthGrade,
				detail.Forensics.SpikeCount,
				detail.Forensics.CacheBustCount,
				detail.Forensics.EstimatedWastedUSD,
			)
		}
		if restored {
			fmt.Fprintf(&b, "- **说明**：原始对话库已清理，以下内容由本地 FTS 索引只读还原。\n")
		}
	} else {
		fmt.Fprintf(&b, "- **Session ID**: `%s`\n", detail.CascadeID)
		if detail.Workspace != "" {
			fmt.Fprintf(&b, "- **Workspace**: `%s`\n", detail.Workspace)
		}
		if detail.ModelName != "" {
			fmt.Fprintf(&b, "- **Primary Model**: `%s`\n", detail.ModelName)
		}
		if detail.TotalInput+detail.TotalCache+detail.TotalOutput > 0 {
			fmt.Fprintf(&b, "- **Usage & Cost**: Input %s · Cache %s (%.1f%% hit) · Output %s · Est. $%.4f\n",
				formatCompactInt(detail.TotalInput),
				formatCompactInt(detail.TotalCache),
				detail.CacheHitPct,
				formatCompactInt(detail.TotalOutput),
				detail.TotalUSD,
			)
		}
		if detail.Forensics != nil {
			fmt.Fprintf(&b, "- **Context Health**: `%s` (%d spikes · %d cache busts · est. $%.4f wasted)\n",
				detail.Forensics.HealthGrade,
				detail.Forensics.SpikeCount,
				detail.Forensics.CacheBustCount,
				detail.Forensics.EstimatedWastedUSD,
			)
		}
		if restored {
			fmt.Fprintf(&b, "- **Note**: Original transcript DB was pruned; restored read-only from local FTS index.\n")
		}
	}
	b.WriteString("\n")

	validCheckpoints := make([]CheckpointDetail, 0, len(checkpoints))
	for _, ck := range checkpoints {
		if strings.TrimSpace(ck.Intent) != "" {
			validCheckpoints = append(validCheckpoints, ck)
		}
	}
	if len(validCheckpoints) > 0 {
		if zh {
			b.WriteString("## 关键检查点\n\n")
		} else {
			b.WriteString("## Checkpoints\n\n")
		}
		for _, ck := range validCheckpoints {
			fmt.Fprintf(&b, "- **#%d**: %s\n", ck.Index, truncateRunes(strings.TrimSpace(ck.Intent), 240))
		}
		b.WriteString("\n")
	}

	if zh {
		if full {
			b.WriteString("## 完整对话记录\n\n")
		} else {
			b.WriteString("## 精简决策记录\n\n")
		}
	} else {
		if full {
			b.WriteString("## Full Transcript\n\n")
		} else {
			b.WriteString("## Decision Digest\n\n")
		}
	}

	for _, r := range records {
		userTxt := strings.TrimSpace(r.UserText)
		agentTxt := strings.TrimSpace(r.AgentText)
		if !full && userTxt == "" && agentTxt == "" && len(r.Tools) == 0 {
			continue
		}
		if !full && userTxt == "" && agentTxt == "" && !r.Compacted && !r.Spike && !r.CacheBust {
			continue
		}

		headerMeta := make([]string, 0, 5)
		if r.TimeStr != "" {
			headerMeta = append(headerMeta, r.TimeStr)
		}
		if r.ModelName != "" {
			headerMeta = append(headerMeta, r.ModelName)
		}
		if full && r.Prompt > 0 {
			headerMeta = append(headerMeta, fmt.Sprintf("ctx %s · cache %.0f%% · $%.4f", formatCompactInt(r.Prompt), r.CachePct, r.CostUSD))
		}
		if r.Compacted {
			headerMeta = append(headerMeta, "compacted")
		}
		if r.Spike {
			headerMeta = append(headerMeta, "spike")
		}
		if r.CacheBust && r.BustReason != "compaction" {
			headerMeta = append(headerMeta, "cache-bust:"+r.BustReason)
		}

		if len(headerMeta) > 0 {
			fmt.Fprintf(&b, "### Turn %d (%s)\n\n", r.Turn, strings.Join(headerMeta, " · "))
		} else {
			fmt.Fprintf(&b, "### Turn %d\n\n", r.Turn)
		}

		if userTxt != "" {
			body := userTxt
			if !full {
				body = truncateRunes(body, 600)
			}
			if zh {
				fmt.Fprintf(&b, "**用户**：\n\n%s\n\n", body)
			} else {
				fmt.Fprintf(&b, "**User**:\n\n%s\n\n", body)
			}
		}

		if len(r.Tools) > 0 {
			if full {
				if zh {
					b.WriteString("**工具调用**：\n")
				} else {
					b.WriteString("**Tool Calls**:\n")
				}
				for _, tl := range r.Tools {
					if tl.Summary != "" {
						fmt.Fprintf(&b, "- `%s` — %s (%s tok)\n", tl.Name, tl.Summary, formatCompactInt(tl.Tokens))
					} else {
						fmt.Fprintf(&b, "- `%s` (%s tok)\n", tl.Name, formatCompactInt(tl.Tokens))
					}
				}
				b.WriteString("\n")
			} else {
				summaryTools := summarizeTurnToolList(r.Tools, 4)
				if summaryTools != "" {
					if zh {
						fmt.Fprintf(&b, "_操作：%s_\n\n", summaryTools)
					} else {
						fmt.Fprintf(&b, "_Actions: %s_\n\n", summaryTools)
					}
				}
			}
		}

		if agentTxt != "" {
			body := agentTxt
			if !full {
				body = truncateRunes(body, 900)
			}
			if zh {
				fmt.Fprintf(&b, "**助手**：\n\n%s\n\n", body)
			} else {
				fmt.Fprintf(&b, "**Assistant**:\n\n%s\n\n", body)
			}
		}
	}

	b.WriteString("---\n_Exported locally by AgyMate (read-only SQLite)._\n")
	return b.String()
}

func renderHandoffMarkdown(
	detail ConversationDetail,
	title string,
	records []exportTurnRecord,
	checkpoints []CheckpointDetail,
	maxRecent int,
	lang string,
	restored bool,
) string {
	zh := lang == "zh"
	var b strings.Builder

	if zh {
		fmt.Fprintf(&b, "# 会话交接简报：%s\n\n", title)
		b.WriteString("请先阅读以下前序会话上下文，然后继续未完成的工作。\n\n")
		if detail.Workspace != "" {
			fmt.Fprintf(&b, "- **工作区**：`%s`\n", detail.Workspace)
		}
		fmt.Fprintf(&b, "- **原会话 ID**：`%s`\n", detail.CascadeID)
		if detail.ModelName != "" {
			fmt.Fprintf(&b, "- **前序模型**：`%s`\n", detail.ModelName)
		}
		if restored {
			b.WriteString("- **数据来源**：由本地 FTS 索引还原\n")
		}
	} else {
		fmt.Fprintf(&b, "# Session Handoff: %s\n\n", title)
		b.WriteString("Please read the prior session context below and continue from where the previous session left off.\n\n")
		if detail.Workspace != "" {
			fmt.Fprintf(&b, "- **Workspace**: `%s`\n", detail.Workspace)
		}
		fmt.Fprintf(&b, "- **Original Session**: `%s`\n", detail.CascadeID)
		if detail.ModelName != "" {
			fmt.Fprintf(&b, "- **Previous Model**: `%s`\n", detail.ModelName)
		}
		if restored {
			b.WriteString("- **Source**: Restored from local FTS index\n")
		}
	}
	b.WriteString("\n")

	// Extract initial user goal
	firstGoal := ""
	for _, r := range records {
		if strings.TrimSpace(r.UserText) != "" {
			firstGoal = truncateRunes(strings.TrimSpace(r.UserText), 600)
			break
		}
	}
	if firstGoal != "" {
		if zh {
			b.WriteString("## 原始目标\n\n")
		} else {
			b.WriteString("## Original Goal\n\n")
		}
		b.WriteString(firstGoal + "\n\n")
	}

	// Checkpoints / completed milestones
	validCheckpoints := make([]CheckpointDetail, 0, len(checkpoints))
	for _, ck := range checkpoints {
		if strings.TrimSpace(ck.Intent) != "" {
			validCheckpoints = append(validCheckpoints, ck)
		}
	}
	if len(validCheckpoints) > 0 {
		if zh {
			b.WriteString("## 已完成里程碑（Checkpoints）\n\n")
		} else {
			b.WriteString("## Completed Milestones (Checkpoints)\n\n")
		}
		start := 0
		if len(validCheckpoints) > 6 {
			start = len(validCheckpoints) - 6
		}
		for _, ck := range validCheckpoints[start:] {
			fmt.Fprintf(&b, "- %s\n", truncateRunes(strings.TrimSpace(ck.Intent), 220))
		}
		b.WriteString("\n")
	}

	// Touched files / key tool targets
	fileSet := make(map[string]bool)
	var touched []string
	for _, r := range records {
		for _, tl := range r.Tools {
			sum := strings.TrimSpace(tl.Summary)
			if sum == "" {
				continue
			}
			key := tl.Name + ":" + sum
			if !fileSet[key] {
				fileSet[key] = true
				touched = append(touched, fmt.Sprintf("`%s` (%s)", sum, tl.Name))
			}
		}
	}
	if len(touched) > 0 {
		if len(touched) > 12 {
			touched = touched[len(touched)-12:]
		}
		if zh {
			b.WriteString("## 最近涉及文件与操作\n\n")
		} else {
			b.WriteString("## Recent Files & Tool Actions\n\n")
		}
		for _, item := range touched {
			fmt.Fprintf(&b, "- %s\n", item)
		}
		b.WriteString("\n")
	}

	// Recent meaningful turns
	meaningful := make([]exportTurnRecord, 0, len(records))
	for _, r := range records {
		if strings.TrimSpace(r.UserText) != "" || strings.TrimSpace(r.AgentText) != "" {
			meaningful = append(meaningful, r)
		}
	}
	if len(meaningful) > maxRecent {
		meaningful = meaningful[len(meaningful)-maxRecent:]
	}
	if len(meaningful) > 0 {
		if zh {
			b.WriteString("## 最近进展摘要\n\n")
		} else {
			b.WriteString("## Recent Progress\n\n")
		}
		for _, r := range meaningful {
			if u := strings.TrimSpace(r.UserText); u != "" {
				if zh {
					fmt.Fprintf(&b, "- **用户 (Turn %d)**：%s\n", r.Turn, truncateRunes(strings.Join(strings.Fields(u), " "), 320))
				} else {
					fmt.Fprintf(&b, "- **User (Turn %d)**: %s\n", r.Turn, truncateRunes(strings.Join(strings.Fields(u), " "), 320))
				}
			}
			if a := strings.TrimSpace(r.AgentText); a != "" {
				if zh {
					fmt.Fprintf(&b, "- **助手 (Turn %d)**：%s\n", r.Turn, truncateRunes(strings.Join(strings.Fields(a), " "), 420))
				} else {
					fmt.Fprintf(&b, "- **Assistant (Turn %d)**: %s\n", r.Turn, truncateRunes(strings.Join(strings.Fields(a), " "), 420))
				}
			}
		}
		b.WriteString("\n")
	}

	if zh {
		b.WriteString("## 交接指令\n\n请先确认当前工作区文件状态与上述进展，接着直接推进下一步，无需重复已完成的工作。\n")
	} else {
		b.WriteString("## Next Step\n\nVerify the current workspace state against the progress above and continue directly without redoing completed work.\n")
	}
	return b.String()
}

func summarizeTurnToolList(tools []TurnTool, limit int) string {
	counts := make(map[string]int)
	var names []string
	for _, tl := range tools {
		if counts[tl.Name] == 0 {
			names = append(names, tl.Name)
		}
		counts[tl.Name]++
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] == counts[names[j]] {
			return names[i] < names[j]
		}
		return counts[names[i]] > counts[names[j]]
	})
	if len(names) > limit {
		names = names[:limit]
	}
	parts := make([]string, 0, len(names))
	for _, n := range names {
		if counts[n] > 1 {
			parts = append(parts, fmt.Sprintf("%s ×%d", n, counts[n]))
		} else {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, ", ")
}

func cleanExportBody(raw string) string {
	s := xmlTagStripRe.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSpace(s)
	// Collapse excessive consecutive blank lines to keep exported Markdown tidy.
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

func formatCompactInt(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000.0)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000.0)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func slugifyFilename(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 36 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
