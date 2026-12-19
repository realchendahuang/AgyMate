package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

const (
	maxAgentConfigJSONBytes = 4 << 20   // 4 MiB
	maxRuleFileBytes        = 128 << 10 // 128 KiB
	maxSkillFrontmatterRead = 4 << 10   // 4 KiB
	maxReportedAgentIssues  = 12
)

type agentConfigTarget struct {
	label     string
	geminiDir string
}

type agentConfigStats struct {
	jsonChecked  int
	hooksChecked int
	skillsCount  int
	rulesChecked int
	issues       []string
}

func (st *agentConfigStats) addIssue(msg string) {
	st.issues = append(st.issues, msg)
}

func buildAgentConfigCheck(cfg config.Config, instList []instances.Instance) CheckResult {
	_ = cfg
	targets := collectAgentConfigTargets(instList)
	var stats agentConfigStats
	seenFiles := make(map[string]bool)

	for _, tgt := range targets {
		// Antigravity stores hooks/mcp/skills under ~/.gemini/config (and legacy/CLI directly under ~/.gemini).
		roots := []string{tgt.geminiDir, filepath.Join(tgt.geminiDir, "config")}
		for _, root := range roots {
			for _, name := range []string{"mcp_config.json", "settings.json"} {
				p := filepath.Join(root, name)
				if markUniqueFile(seenFiles, p) {
					checkAgentJSONAndMCP(tgt.label, name, p, &stats)
				}
			}
			hp := filepath.Join(root, "hooks.json")
			if markUniqueFile(seenFiles, hp) {
				checkAgentHooksFile(tgt.label, hp, &stats)
			}
			checkAgentSkillsDir(tgt.label, filepath.Join(root, "skills"), seenFiles, &stats)
			for _, ruleName := range []string{"GEMINI.md", "AGENTS.md"} {
				rp := filepath.Join(root, ruleName)
				if markUniqueFile(seenFiles, rp) {
					checkAgentRuleFile(tgt.label, ruleName, rp, &stats)
				}
			}
		}
	}

	c := CheckResult{
		ID:    "agent_config",
		Title: "Agent 配置完整性 (MCP / Hooks / Skills / Rules)",
	}
	totalChecked := stats.jsonChecked + stats.hooksChecked + stats.skillsCount + stats.rulesChecked
	if len(stats.issues) == 0 {
		c.Status = "ok"
		if totalChecked == 0 {
			c.Summary = "未检测到 Agent 配置文件（跳过校验）"
		} else {
			c.Summary = fmt.Sprintf("已检查 %d 个 MCP/Settings、%d 个 Hooks、%d 个 Skill、%d 个规则文件，未见异常",
				stats.jsonChecked, stats.hooksChecked, stats.skillsCount, stats.rulesChecked)
		}
		return c
	}

	c.Status = "warn"
	c.Summary = fmt.Sprintf("发现 %d 项 Agent 配置异常（可能导致静默失效）", len(stats.issues))
	shown := stats.issues
	if len(shown) > maxReportedAgentIssues {
		extra := len(shown) - maxReportedAgentIssues
		shown = append(append([]string(nil), shown[:maxReportedAgentIssues]...), fmt.Sprintf("其余 %d 项已省略", extra))
	}
	c.Detail = strings.Join(shown, "；")
	return c
}

func collectAgentConfigTargets(instList []instances.Instance) []agentConfigTarget {
	var out []agentConfigTarget
	seen := make(map[string]bool)
	add := func(label, geminiDir string) {
		geminiDir = strings.TrimSpace(geminiDir)
		if geminiDir == "" {
			return
		}
		if st, err := os.Stat(geminiDir); err != nil || !st.IsDir() {
			return
		}
		key := filepath.Clean(geminiDir)
		if realDir, err := filepath.EvalSymlinks(key); err == nil {
			key = realDir
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, agentConfigTarget{label: label, geminiDir: geminiDir})
	}

	if hostHome := strings.TrimSpace(config.HostHomeDir()); hostHome != "" {
		add("host", filepath.Join(hostHome, ".gemini"))
	}
	for _, inst := range instList {
		if inst.Kind != instances.KindProfile {
			continue
		}
		label := "profile:" + inst.ID
		for _, gd := range inst.GeminiDirs {
			add(label, gd)
		}
		if inst.HomeDir != "" {
			add(label, filepath.Join(inst.HomeDir, ".gemini"))
		}
	}
	return out
}

func markUniqueFile(seen map[string]bool, path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	key := filepath.Clean(path)
	if realPath, err := filepath.EvalSymlinks(key); err == nil {
		key = realPath
	}
	if seen[key] {
		return false
	}
	seen[key] = true
	return true
}

func readBoundedFile(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxBytes {
		return data[:maxBytes], true, nil
	}
	return data, false, nil
}

func checkAgentJSONAndMCP(label, fileName, path string, stats *agentConfigStats) {
	stats.jsonChecked++
	raw, truncated, err := readBoundedFile(path, maxAgentConfigJSONBytes)
	if err != nil {
		stats.addIssue(fmt.Sprintf("%s/%s: 无法读取", label, fileName))
		return
	}
	if truncated {
		stats.addIssue(fmt.Sprintf("%s/%s: 文件过大（>4MB）已跳过解析", label, fileName))
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		stats.addIssue(fmt.Sprintf("%s/%s: JSON 语法无效", label, fileName))
		return
	}
	rawServers, ok := root["mcpServers"]
	if !ok {
		return
	}
	servers, ok := rawServers.(map[string]any)
	if !ok {
		stats.addIssue(fmt.Sprintf("%s/%s: mcpServers 字段不是对象", label, fileName))
		return
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry, ok := servers[name].(map[string]any)
		if !ok {
			stats.addIssue(fmt.Sprintf("%s/%s:%s 配置不是对象", label, fileName, sanitizeConfigLabel(name)))
			continue
		}
		if disabled, _ := entry["disabled"].(bool); disabled {
			continue
		}
		cmd, _ := entry["command"].(string)
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			// Skip URL-based remote MCP definitions; never inspect headers/env/tokens.
			continue
		}
		if !isCommandRunnable(cmd) {
			stats.addIssue(fmt.Sprintf("%s/%s:%s command 不存在或不可执行", label, fileName, sanitizeConfigLabel(name)))
		}
	}
}

func checkAgentHooksFile(label, path string, stats *agentConfigStats) {
	stats.hooksChecked++
	raw, truncated, err := readBoundedFile(path, maxAgentConfigJSONBytes)
	if err != nil {
		stats.addIssue(fmt.Sprintf("%s/hooks.json: 无法读取", label))
		return
	}
	if truncated {
		stats.addIssue(fmt.Sprintf("%s/hooks.json: 文件过大（>4MB）已跳过解析", label))
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		stats.addIssue(fmt.Sprintf("%s/hooks.json: JSON 语法无效", label))
		return
	}
	var walk func(ctxLabel string, node any)
	walk = func(ctxLabel string, node any) {
		switch v := node.(type) {
		case map[string]any:
			if cmd, ok := v["command"].(string); ok {
				if tok := firstShellToken(cmd); tok != "" && !isCommandRunnable(tok) {
					name := ctxLabel
					if name == "" {
						name = "hook"
					}
					stats.addIssue(fmt.Sprintf("%s/hooks.json:%s command 不存在或不可执行", label, sanitizeConfigLabel(name)))
				}
			}
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if k == "command" || k == "env" || k == "headers" || k == "args" {
					continue
				}
				walk(k, v[k])
			}
		case []any:
			for _, item := range v {
				walk(ctxLabel, item)
			}
		}
	}
	walk("", doc)
}

func checkAgentSkillsDir(label, skillsDir string, seenFiles map[string]bool, stats *agentConfigStats) {
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		skillMD := filepath.Join(skillsDir, entry.Name(), "SKILL.md")
		if !markUniqueFile(seenFiles, skillMD) {
			continue
		}
		stats.skillsCount++
		raw, _, rerr := readBoundedFile(skillMD, maxSkillFrontmatterRead)
		if rerr != nil {
			stats.addIssue(fmt.Sprintf("%s/skills/%s/SKILL.md: 无法读取", label, sanitizeConfigLabel(entry.Name())))
			continue
		}
		if errMsg := validateSkillFrontmatter(raw); errMsg != "" {
			stats.addIssue(fmt.Sprintf("%s/skills/%s/SKILL.md: %s", label, sanitizeConfigLabel(entry.Name()), errMsg))
		}
	}
}

func validateSkillFrontmatter(raw []byte) string {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return "缺少 YAML frontmatter 起始 ---"
	}
	rest := text[len("---\n"):]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - len("\n---")
		} else {
			return "YAML frontmatter 未闭合"
		}
	}
	block := rest[:endIdx]
	hasName := false
	hasDesc := false
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Only inspect top-level YAML keys (not indented sub-keys).
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		v := strings.Trim(strings.TrimSpace(val), `"'`)
		if k == "name" && v != "" {
			hasName = true
		}
		if k == "description" && v != "" {
			hasDesc = true
		}
	}
	switch {
	case !hasName && !hasDesc:
		return "frontmatter 缺少 name 与 description"
	case !hasName:
		return "frontmatter 缺少 name"
	case !hasDesc:
		return "frontmatter 缺少 description"
	default:
		return ""
	}
}

func checkAgentRuleFile(label, ruleName, path string, stats *agentConfigStats) {
	stats.rulesChecked++
	st, err := os.Stat(path)
	if err != nil {
		stats.addIssue(fmt.Sprintf("%s/%s: 无法读取元信息", label, ruleName))
		return
	}
	switch {
	case st.Size() == 0:
		stats.addIssue(fmt.Sprintf("%s/%s: 文件为空", label, ruleName))
	case st.Size() > maxRuleFileBytes:
		stats.addIssue(fmt.Sprintf("%s/%s: 文件过大（%dKB > 128KB）", label, ruleName, st.Size()/1024))
	}
}

func firstShellToken(cmd string) string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return ""
	}
	var b strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			break
		}
		b.WriteByte(ch)
	}
	return strings.TrimSpace(b.String())
}

func isCommandRunnable(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return false
	}
	// Skip pure shell control keywords / env prefixes.
	switch cmd {
	case "env", "exec", "command", "true", "false":
		return true
	}
	if strings.Contains(cmd, "/") || (runtime.GOOS == "windows" && strings.Contains(cmd, `\`)) || strings.HasPrefix(cmd, "~") {
		p := config.ExpandPath(cmd)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return false
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
			return false
		}
		return true
	}
	_, err := exec.LookPath(cmd)
	return err == nil
}

func sanitizeConfigLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 48 {
		return s[:48] + "…"
	}
	return s
}
