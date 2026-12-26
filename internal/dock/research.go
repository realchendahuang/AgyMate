package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ResearchOptions configures a native multi-topic research batch.
type ResearchOptions struct {
	Topics      []string
	OutDir      string
	Dir         string
	Concurrency int
	Model       string
	Tool        string
	Notebook    string
	Gem         string
	TimeoutMin  float64
	AllowLegacy bool
}

// ResearchItem tracks one topic's task and report.
type ResearchItem struct {
	Topic      string `json:"topic"`
	Slug       string `json:"slug"`
	ReportPath string `json:"reportPath"`
	TaskID     string `json:"taskId,omitempty"`
	Status     string `json:"status"`
	Dir        string `json:"dir,omitempty"`
	Error      string `json:"error,omitempty"`
	ReportDone bool   `json:"reportDone"`
}

// ResearchResult is the outcome of a research batch.
type ResearchResult struct {
	BatchID   string         `json:"batchId"`
	OutDir    string         `json:"outDir"`
	IndexPath string         `json:"indexPath,omitempty"`
	Items     []ResearchItem `json:"items"`
	Status    string         `json:"status"`
}

// BuildResearchBatch validates topics and builds a native batch spec plus the
// matching topic/report list. It is exported so the CLI can hand the spec to the
// Hub and still post-process reports locally.
func BuildResearchBatch(opts ResearchOptions) (BatchSpec, []ResearchItem, error) {
	topics := make([]string, 0, len(opts.Topics))
	for _, t := range opts.Topics {
		if v := strings.TrimSpace(t); v != "" {
			topics = append(topics, v)
		}
	}
	if len(topics) == 0 {
		return BatchSpec{}, nil, fmt.Errorf("research 至少需要一个 --topic 或 --topics-file")
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		outDir = filepath.Join(mustGetwd(), "research-output")
	}
	outDir = configExpandPath(outDir)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return BatchSpec{}, nil, fmt.Errorf("创建 research 输出目录失败：%w", err)
	}
	workDir := strings.TrimSpace(opts.Dir)
	if workDir == "" {
		workDir = outDir
	}
	workDir = CanonicalPath(workDir)
	if st, err := os.Stat(workDir); err != nil || !st.IsDir() {
		return BatchSpec{}, nil, fmt.Errorf("research 工作目录不存在：%s", workDir)
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	timeoutMin := opts.TimeoutMin
	if timeoutMin <= 0 {
		timeoutMin = 20
	}
	today := time.Now().Format("2006-01-02")
	used := map[string]bool{}
	spec := BatchSpec{
		BatchID:       "research-" + time.Now().Format("20060102-150405"),
		MaxConcurrent: concurrency,
		AllowLegacy:   opts.AllowLegacy,
	}
	items := make([]ResearchItem, 0, len(topics))
	for i, topic := range topics {
		slug := researchSlug(topic, i+1, used)
		reportPath := filepath.Join(outDir, slug+".md")
		brief := researchBrief(topic, reportPath, today)
		spec.Tasks = append(spec.Tasks, BatchTaskSpec{
			Dir:       workDir,
			BriefText: brief,
			Name:      slug,
			Timeout:   timeoutMin,
			Mode:      "research",
			Profile:   "research",
			Model:     opts.Model,
			Tool:      opts.Tool,
			Notebook:  opts.Notebook,
			Gem:       opts.Gem,
		})
		items = append(items, ResearchItem{Topic: topic, Slug: slug, ReportPath: reportPath, Status: "pending"})
	}
	return spec, items, nil
}

// StartResearch builds a research batch and starts it in the native scheduler.
func (m *Manager) StartResearch(ctx context.Context, opts ResearchOptions) (ResearchResult, error) {
	spec, items, err := BuildResearchBatch(opts)
	if err != nil {
		return ResearchResult{}, err
	}
	manifest, err := m.StartBatch(ctx, spec)
	if err != nil {
		return ResearchResult{}, err
	}
	return ResearchResult{BatchID: manifest.BatchID, OutDir: filepath.Dir(items[0].ReportPath), Items: items, Status: "running"}, nil
}

// WatchResearch waits for a research batch and writes missing reports + INDEX.md.
func (m *Manager) WatchResearch(ctx context.Context, batchID string, timeout time.Duration) (ResearchResult, error) {
	status, err := m.WatchBatch(ctx, batchID, timeout)
	if err != nil {
		return ResearchResult{}, err
	}
	// Reconstruct topic/report mapping from the batch manifest order.
	manifest, merr := readBatchManifest(m.batchesDir(), batchID)
	if merr != nil {
		return ResearchResult{}, merr
	}
	outDir := ""
	result := ResearchResult{BatchID: batchID, Status: status.Status}
	for i, rec := range manifest.Tasks {
		item := ResearchItem{TaskID: rec.TaskID, Status: "unknown"}
		if i < len(status.Tasks) {
			item.Status = status.Tasks[i].Status
			item.Error = status.Tasks[i].Error
		}
		// The spec name is the slug; report path is recovered from the task brief.
		if st, ok := m.FindTask(rec.TaskID); ok {
			item.Dir = st.Dir
			item.Topic = extractResearchTopic(st.BriefCopy)
			item.ReportPath = extractResearchReportPath(st.BriefCopy)
		}
		if item.ReportPath == "" {
			// Fallback: task dir/result.md sibling report name is not known; skip.
			item.ReportPath = ""
		}
		if item.ReportPath != "" {
			if outDir == "" {
				outDir = filepath.Dir(item.ReportPath)
			}
			if _, statErr := os.Stat(item.ReportPath); statErr == nil {
				item.ReportDone = true
			} else if st, ok := m.FindTask(rec.TaskID); ok && st.ResultPath != "" {
				if raw, rerr := os.ReadFile(st.ResultPath); rerr == nil {
					header := fmt.Sprintf("---\ntopic: %q\ndate: %s\nstatus: %s\n---\n\n", item.Topic, time.Now().Format("2006-01-02"), item.Status)
					if werr := AtomicWriteFile(item.ReportPath, []byte(header+strings.TrimSpace(string(raw))+"\n"), 0o600); werr == nil {
						item.ReportDone = true
					}
				}
			}
		}
		result.Items = append(result.Items, item)
	}
	result.OutDir = outDir
	if outDir != "" {
		indexPath := filepath.Join(outDir, "INDEX.md")
		if werr := writeResearchIndex(indexPath, result.Items); werr == nil {
			result.IndexPath = indexPath
		}
	}
	return result, nil
}

func researchBrief(topic, reportPath, today string) string {
	return fmt.Sprintf(`# 深度调研任务：%s

请使用 Gemini.app 原生网页搜索与浏览能力，针对以下主题做系统、详实、带出处的深度调研：

- 调研主题：%s
- 报告输出路径（绝对路径）：%s

## 交付要求
1. 将完整 Markdown 调研报告写入 %s，开头包含 YAML frontmatter（topic、date: %s、status）。
2. 包含：核心结论摘要、关键事实与数据对比、多源参考链接（附真实 URL）、行动建议与风险。
3. 写完报告后，在任务目录 result.md 写入 3-5 行精华摘要与报告路径，并在最后一行单独写 DONE。
`, topic, topic, reportPath, reportPath, today)
}

func researchSlug(topic string, index int, used map[string]bool) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(topic) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '/' || r == ':' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = fmt.Sprintf("research-%02d", index)
	}
	base := slug
	for n := 1; used[slug]; n++ {
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	used[slug] = true
	return slug
}

func extractResearchReportPath(briefPath string) string {
	if strings.TrimSpace(briefPath) == "" {
		return ""
	}
	raw, err := os.ReadFile(briefPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "报告输出路径") {
			if i := strings.Index(line, "`"); i >= 0 {
				rest := line[i+1:]
				if j := strings.Index(rest, "`"); j > 0 {
					return strings.TrimSpace(rest[:j])
				}
			}
		}
	}
	return ""
}

func extractResearchTopic(briefPath string) string {
	if strings.TrimSpace(briefPath) == "" {
		return ""
	}
	raw, err := os.ReadFile(briefPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# 深度调研任务：") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# 深度调研任务："))
		}
	}
	return ""
}

func writeResearchIndex(path string, items []ResearchItem) error {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("date: " + time.Now().Format("2006-01-02") + "\n")
	b.WriteString(fmt.Sprintf("total_topics: %d\n", len(items)))
	b.WriteString("---\n\n")
	b.WriteString("# Research Index (" + time.Now().Format("2006-01-02") + ")\n\n")
	b.WriteString("| # | Topic | Status | Report |\n| :---: | :--- | :---: | :--- |\n")
	for i, item := range items {
		rel := item.ReportPath
		if rel != "" {
			rel = "[" + filepath.Base(rel) + "](./" + filepath.Base(rel) + ")"
		}
		b.WriteString(fmt.Sprintf("| %d | %s | %s | %s |\n", i+1, strings.ReplaceAll(item.Topic, "|", " "), item.Status, rel))
	}
	return AtomicWriteFile(path, []byte(b.String()), 0o600)
}
