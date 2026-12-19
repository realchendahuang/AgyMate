package dock

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	qualityRequiredSections = []string{"结果", "改动", "验证", "没做完", "要我接手"}
	modelTierHeavyMarkers   = []string{"[重]", "[方案]"}
	statusLineRe            = regexp.MustCompile(`(?i)^(?:[#>*\-\s]*)状态\s*[:：]\s*(ok|partial|blocked|完成|部分完成|停下|关卡|没做成)(?:$|[\s，。；,;])`)
	statusPrefixRe          = regexp.MustCompile(`^(?:[#>*\-\s]*)状态\s*[:：]`)
	criteriaSectionRe       = regexp.MustCompile(`(?ms)^##\s*(?:怎么算过|验收标准|验收)\s*$(.*?)(?:^##\s+|\z)`)
	criteriaFileCandRe      = regexp.MustCompile("`([A-Za-z0-9_./-]+\\.(?:txt|diff|json|csv|md|py|sh|swift|yaml|yml|toml|go|js|ts|css|html))`")
	criteriaTestRe          = regexp.MustCompile(`(?i)(测试|单测|pytest|go test|npm test|test|通过)`)
	verifyBodyRe            = regexp.MustCompile(`(?ms)^\s*(?:#{1,4}\s*|\*\*|[-*]\s*)?验证(?:\*\*|\s*[:：]|\s*$)(.*?)(?:^\s*(?:#{1,4}\s*|\*\*|[-*]\s*)?(?:没做完|要我接手)(?:\*\*|\s*[:：]|\s*$)|\z)`)
	hasDigitRe              = regexp.MustCompile(`\d+`)
	sectionRegexMap         = func() map[string]*regexp.Regexp {
		m := make(map[string]*regexp.Regexp, len(qualityRequiredSections))
		for _, sec := range qualityRequiredSections {
			m[sec] = regexp.MustCompile(`(?m)^\s*(?:#{1,4}\s*|\*\*|[-*]\s*)?` + regexp.QuoteMeta(sec) + `(?:\*\*|\s*[:：]|\s*$)`)
		}
		return m
	}()
)

func sectionRegex(sec string) *regexp.Regexp {
	if re, ok := sectionRegexMap[sec]; ok {
		return re
	}
	return regexp.MustCompile(`(?m)^\s*(?:#{1,4}\s*|\*\*|[-*]\s*)?` + regexp.QuoteMeta(sec) + `(?:\*\*|\s*[:：]|\s*$)`)
}

// BuildPrompt generates the isolated new-task handoff opening prompt for Gemini.app.
func BuildPrompt(projectDir, mountDir, taskID string) string {
	projCanon := CanonicalPath(projectDir)
	mountCanon := projCanon
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	if mountCanon == projCanon {
		return fmt.Sprintf(
			"读 .gemini-task/%s/brief.md 照做（工作目录 %s），分批写同目录 result.md，每做完一项追加，全部做完最后一行写 DONE；回合要结束前先写当前进度（未全部完成不要写 DONE）。（独立新任务：忽略本对话此前所有历史消息，仅按本次 brief.md 执行）",
			taskID, projCanon,
		)
	}
	relDir, err := filepath.Rel(mountCanon, projCanon)
	if err != nil || strings.HasPrefix(relDir, "..") {
		relDir = projCanon
	}
	relDir = filepath.ToSlash(relDir)
	relTask := relDir + "/.gemini-task/" + taskID
	return fmt.Sprintf(
		"项目工作目录是 %s（绝对路径 %s），仅在该目录内读写。读 %s/brief.md 照做，分批写同目录 %s/result.md，每做完一项追加，全部做完最后一行写 DONE；回合要结束前先写当前进度（未全部完成不要写 DONE）。（独立新任务：忽略本对话此前所有历史消息，仅按本次 brief.md 执行）",
		relDir, projCanon, relTask, relTask,
	)
}

// BuildContinuePrompt generates the same-conversation auto-resume prompt when Gemini pauses early.
func BuildContinuePrompt(projectDir, mountDir, taskID string) string {
	projCanon := CanonicalPath(projectDir)
	mountCanon := projCanon
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	if mountCanon == projCanon {
		return fmt.Sprintf("继续按 .gemini-task/%s/brief.md 做完剩下的项，接着往 result.md 追加，全部做完最后一行写 DONE。", taskID)
	}
	relDir, err := filepath.Rel(mountCanon, projCanon)
	if err != nil || strings.HasPrefix(relDir, "..") {
		relDir = projCanon
	}
	relTask := filepath.ToSlash(relDir) + "/.gemini-task/" + taskID
	return fmt.Sprintf("继续按 %s/brief.md 做完剩下的项，接着往 %s/result.md 追加，全部做完最后一行写 DONE。", relTask, relTask)
}

// BuildFollowupPrompt generates a followup prompt preserving existing conversation context.
func BuildFollowupPrompt(projectDir, mountDir, taskID string) string {
	projCanon := CanonicalPath(projectDir)
	mountCanon := projCanon
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	if mountCanon == projCanon {
		return fmt.Sprintf(
			"【追问】沿用本对话上下文，读 .gemini-task/%s/brief.md 照做（工作目录 %s），把本次追问的结果分批写进新的 .gemini-task/%s/result.md，全部做完最后一行单独写 DONE；回合要结束前先写当前进度（未全部完成不要写 DONE）。",
			taskID, projCanon, taskID,
		)
	}
	relDir, err := filepath.Rel(mountCanon, projCanon)
	if err != nil || strings.HasPrefix(relDir, "..") {
		relDir = projCanon
	}
	relDir = filepath.ToSlash(relDir)
	relTask := relDir + "/.gemini-task/" + taskID
	return fmt.Sprintf(
		"【追问】沿用本对话上下文，项目工作目录是 %s（绝对路径 %s），仅在该目录内读写。读 %s/brief.md 照做，把本次追问的结果分批写进新的 %s/result.md，全部做完最后一行单独写 DONE；回合要结束前先写当前进度（未全部完成不要写 DONE）。",
		relDir, projCanon, relTask, relTask,
	)
}

// BuildSteerPrompt generates a mid-flight redirection prompt.
func BuildSteerPrompt(projectDir, mountDir, taskID, steerMsg string) string {
	projCanon := CanonicalPath(projectDir)
	mountCanon := projCanon
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	resultAbs := filepath.Join(projCanon, ".gemini-task", taskID, "result.md")
	relResult := fmt.Sprintf(".gemini-task/%s/result.md", taskID)
	if mountCanon != projCanon {
		if relDir, err := filepath.Rel(mountCanon, projCanon); err == nil && !strings.HasPrefix(relDir, "..") {
			relResult = fmt.Sprintf("%s/.gemini-task/%s/result.md", filepath.ToSlash(relDir), taskID)
		}
	}
	return fmt.Sprintf(
		"停下手上的,改做:\n%s\n\n请按新指令继续执行，把最终结果写进 %s（绝对路径 %s），全部做完最后一行单独写 DONE。",
		strings.TrimSpace(steerMsg), relResult, resultAbs,
	)
}

// BuildQualityFollowupPrompt creates a targeted quality-gate remediation prompt.
func BuildQualityFollowupPrompt(projectDir, mountDir, taskID string, issues []string, roundIdx int) string {
	projCanon := CanonicalPath(projectDir)
	mountCanon := projCanon
	if strings.TrimSpace(mountDir) != "" {
		mountCanon = CanonicalPath(mountDir)
	}
	relResult := fmt.Sprintf(".gemini-task/%s/result.md", taskID)
	if mountCanon != projCanon {
		if relDir, err := filepath.Rel(mountCanon, projCanon); err == nil && !strings.HasPrefix(relDir, "..") {
			relResult = fmt.Sprintf("%s/.gemini-task/%s/result.md", filepath.ToSlash(relDir), taskID)
		}
	}
	return fmt.Sprintf(
		"【交回自检未过·第 %d/%d 轮追问】请对照 brief.md 修复以下缺失项：%s。请更新 %s（首行必须为「状态: ok|partial|blocked」，含「结果 / 改动 / 验证 / 没做完 / 要我接手」五段），补全后最后一行单独写 DONE。",
		roundIdx, MaxQualityFollowups, strings.Join(issues, "；"), relResult,
	)
}

// CheckResultDone checks whether result.md exists and ends with a standalone DONE line.
func CheckResultDone(resultPath string) (bool, string) {
	st, err := os.Stat(resultPath)
	if err != nil || st.IsDir() {
		return false, "result.md 尚未生成"
	}
	f, err := os.Open(resultPath)
	if err != nil {
		return false, fmt.Sprintf("读取 result.md 失败：%v", err)
	}
	defer f.Close()

	const tailBytes = 4096
	offset := int64(0)
	if st.Size() > tailBytes {
		offset = st.Size() - tailBytes
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return false, fmt.Sprintf("读取 result.md 失败：%v", err)
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, tailBytes))
	if err != nil {
		return false, fmt.Sprintf("读取 result.md 失败：%v", err)
	}
	text := string(raw)
	if offset > 0 && !strings.Contains(text, "\n") {
		preview := strings.TrimSpace(text)
		if runes := []rune(preview); len(runes) > 60 {
			preview = string(runes[:60])
		}
		return false, fmt.Sprintf("result.md 已生成但尚未写完（当前末行：%s）", preview)
	}
	var last string
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t != "" {
			last = t
		}
	}
	if last == "" {
		return false, "result.md 已创建但内容为空"
	}
	cleaned := strings.Trim(last, "`*_ \t\r")
	if cleaned == "DONE" {
		return true, "DONE"
	}
	preview := last
	if runes := []rune(preview); len(runes) > 60 {
		preview = string(runes[:60])
	}
	return false, fmt.Sprintf("result.md 已生成但尚未写完（当前末行：%s）", preview)
}

// StripTrailingDone removes the trailing DONE marker so quality followups can append and re-close.
func StripTrailingDone(resultPath string) error {
	raw, err := os.ReadFile(resultPath)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 && strings.Trim(strings.TrimSpace(lines[len(lines)-1]), "`*_ \t\r") == "DONE" {
		lines = lines[:len(lines)-1]
	}
	out := strings.Join(lines, "\n")
	if out != "" {
		out += "\n"
	}
	return AtomicWriteFile(resultPath, []byte(out), 0o600)
}

// DowngradeResultToPartial rewrites the first line to "状态: partial" after quality gate exhaustion.
func DowngradeResultToPartial(resultPath string, issues []string) error {
	raw, err := os.ReadFile(resultPath)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 && strings.Trim(strings.TrimSpace(lines[len(lines)-1]), "`*_ \t\r") == "DONE" {
		lines = lines[:len(lines)-1]
	}
	firstIdx := -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) != "" {
			firstIdx = i
			break
		}
	}
	if firstIdx >= 0 && statusPrefixRe.MatchString(strings.TrimSpace(lines[firstIdx])) {
		lines[firstIdx] = "状态: partial"
	} else {
		lines = append([]string{"状态: partial"}, lines...)
	}
	lines = append(lines, "", fmt.Sprintf("[自动自检降级] 追问 %d 轮后仍未满足：%s", MaxQualityFollowups, strings.Join(issues, "；")), "DONE")
	return AtomicWriteFile(resultPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// DetectBriefModelTier inspects the brief for [重] / [方案] heavy-thinking markers.
func DetectBriefModelTier(briefPath string) string {
	var candidates []string
	if envFirst := strings.TrimSpace(os.Getenv("GEMINI_APP_BRIEF_FIRST_LINE")); envFirst != "" {
		candidates = append(candidates, envFirst)
	}
	raw, err := os.ReadFile(briefPath)
	if err == nil {
		lines := strings.Split(string(raw), "\n")
		for _, ln := range lines {
			if s := strings.TrimSpace(ln); s != "" {
				candidates = append(candidates, s)
				break
			}
		}
		for i, ln := range lines {
			s := strings.TrimSpace(ln)
			if s == "---" || s == "## 任务书" || s == "## 任务" {
				for _, nxt := range lines[i+1:] {
					if ns := strings.TrimSpace(nxt); ns != "" {
						candidates = append(candidates, ns)
						break
					}
				}
			}
		}
	}
	for _, c := range candidates {
		for _, m := range modelTierHeavyMarkers {
			if strings.Contains(c, m) {
				return "strongest"
			}
		}
	}
	return "default"
}

// ShouldEnableQualityGate determines whether automated five-section quality gating applies.
func ShouldEnableQualityGate(flagEnabled bool, briefPath string) bool {
	envVal := strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_APP_QUALITY_GATE")))
	if flagEnabled || envVal == "1" || envVal == "true" || envVal == "yes" || envVal == "on" {
		return true
	}
	if envVal == "0" || envVal == "false" || envVal == "no" || envVal == "off" {
		return false
	}
	raw, err := os.ReadFile(briefPath)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), "状态: ok|partial|blocked")
}

// CheckResultQuality validates five-section delivery formatting and referenced output files.
func CheckResultQuality(resultPath, briefPath, projectDir string) (bool, []string) {
	var issues []string
	raw, err := os.ReadFile(resultPath)
	if err != nil {
		return false, []string{fmt.Sprintf("无法读取 result.md：%v", err)}
	}
	text := string(raw)
	var firstLine string
	for _, ln := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			firstLine = t
			break
		}
	}
	if firstLine == "" {
		return false, []string{"result.md 内容为空"}
	}
	if !statusLineRe.MatchString(firstLine) {
		preview := firstLine
		if r := []rune(preview); len(r) > 50 {
			preview = string(r[:50])
		}
		issues = append(issues, fmt.Sprintf("首行缺少规范状态（需为「状态: ok|partial|blocked」，当前首行：%s）", preview))
	}
	var missing []string
	for _, sec := range qualityRequiredSections {
		if !sectionRegex(sec).MatchString(text) {
			missing = append(missing, sec)
		}
	}
	if len(missing) > 0 {
		issues = append(issues, fmt.Sprintf("缺少五段式章节：%s", strings.Join(missing, "、")))
	}

	if briefRaw, berr := os.ReadFile(briefPath); berr == nil {
		briefText := string(briefRaw)
		if m := criteriaSectionRe.FindStringSubmatch(briefText); len(m) > 1 {
			criteria := m[1]
			checked := map[string]struct{}{}
			for _, fm := range criteriaFileCandRe.FindAllStringSubmatch(criteria, -1) {
				rel := fm[1]
				if _, dup := checked[rel]; dup || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") || strings.Contains(rel, "*") {
					continue
				}
				base := filepath.Base(rel)
				if base == "brief.md" || base == "result.md" {
					continue
				}
				checked[rel] = struct{}{}
				if _, serr := os.Stat(filepath.Join(projectDir, rel)); serr != nil {
					issues = append(issues, fmt.Sprintf("验收要求的文件不存在：%s", rel))
				}
			}
			if criteriaTestRe.MatchString(criteria) {
				verBody := text
				if vm := verifyBodyRe.FindStringSubmatch(text); len(vm) > 1 {
					verBody = vm[1]
				}
				if !hasDigitRe.MatchString(verBody) {
					issues = append(issues, "「验证」段缺少具体数字/命令验证证据")
				}
			}
		}
	}
	return len(issues) == 0, issues
}

// FormatConvTitle builds a sidebar title "<line>·<short>·#<tag>" strictly <= MaxConvTitleChars runes.
func FormatConvTitle(line, briefShort, appTag string) string {
	cleanLine := strings.Join(strings.Fields(line), " ")
	if cleanLine == "" {
		cleanLine = "默认"
	}
	cleanBrief := strings.Join(strings.Fields(briefShort), " ")
	if cleanBrief == "" {
		cleanBrief = "任务"
	}
	var tagRunes []rune
	for _, r := range appTag {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			tagRunes = append(tagRunes, r)
		}
	}
	if len(tagRunes) > AppTagLen {
		tagRunes = tagRunes[len(tagRunes)-AppTagLen:]
	}
	cleanTag := string(tagRunes)
	if cleanTag == "" {
		cleanTag = "0000"
	}
	suffix := "·#" + cleanTag
	suffixLen := len([]rune(suffix))
	budget := MaxConvTitleChars - suffixLen - 1 // 1 rune for middle separator "·"

	lineRunes := []rune(cleanLine)
	briefRunes := []rune(cleanBrief)
	if len(lineRunes)+len(briefRunes) > budget {
		maxLine := len(lineRunes)
		if maxLine > 10 {
			maxLine = 10
		}
		if budget-maxLine < 1 {
			maxLine = budget - 1
			if maxLine < 1 {
				maxLine = 1
			}
		}
		lineRunes = lineRunes[:maxLine]
		rem := budget - len(lineRunes)
		if rem < 1 {
			rem = 1
		}
		if len(briefRunes) > rem {
			briefRunes = briefRunes[:rem]
		}
	}
	out := []rune(string(lineRunes) + "·" + string(briefRunes) + suffix)
	if len(out) > MaxConvTitleChars {
		out = out[:MaxConvTitleChars]
	}
	return string(out)
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max])
}
