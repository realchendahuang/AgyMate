package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// NightshiftRecipe describes one unattended recipe.
type NightshiftRecipe struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Schedule    string `json:"schedule"`
}

// NightshiftRecipes is the native recipe catalog.
var NightshiftRecipes = []NightshiftRecipe{
	{Name: "sidebar-gc", Title: "Sidebar / State GC", Description: "清理原生 Dock 旧任务、batch 与日志", Schedule: "每 4 小时"},
	{Name: "dotbox-audit", Title: "DotBox Tidy Audit", Description: "执行 dotbox tidy 并输出仓库卫生日报", Schedule: "每日 03:30"},
	{Name: "vault-digest", Title: "Vault Digest", Description: "汇总 voice/feishu/wechat vault 近期变更", Schedule: "每日 07:00"},
	{Name: "repo-night-review", Title: "Repo Night Review", Description: "跑 git 状态 + Chat 对抗审阅近期提交", Schedule: "每日 02:30"},
	{Name: "colab-batch", Title: "Colab Batch", Description: "夜间 Colab GPU 批处理（由 agymate colab 提供）", Schedule: "手动/自定义"},
}

// NightshiftResult is one recipe run result.
type NightshiftResult struct {
	Recipe      string  `json:"recipe"`
	Status      string  `json:"status"`
	StartedAt   string  `json:"startedAt"`
	FinishedAt  string  `json:"finishedAt,omitempty"`
	DurationSec float64 `json:"durationSec,omitempty"`
	ReportPath  string  `json:"reportPath,omitempty"`
	Output      string  `json:"output,omitempty"`
	Error       string  `json:"error,omitempty"`
}

// NightshiftOptions configures one recipe run.
type NightshiftOptions struct {
	Recipe string
	Dir    string
	OutDir string
	DryRun bool
}

// NightshiftReportDir returns ~/.local/state/agymate/nightshift/reports.
func NightshiftReportDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "agymate", "nightshift", "reports")
}

// RunNightshift executes one native recipe.
func (m *Manager) RunNightshift(ctx context.Context, opts NightshiftOptions) (NightshiftResult, error) {
	recipe := strings.TrimSpace(opts.Recipe)
	res := NightshiftResult{Recipe: recipe, Status: "running", StartedAt: time.Now().Format("2006-01-02T15:04:05")}
	start := time.Now()
	reportDir := opts.OutDir
	if strings.TrimSpace(reportDir) == "" {
		reportDir = NightshiftReportDir()
	}
	_ = os.MkdirAll(reportDir, 0o700)
	reportPath := filepath.Join(reportDir, time.Now().Format("2006-01-02")+"-"+recipe+".md")
	eng := m.Engine()

	switch recipe {
	case "sidebar-gc":
		gc, err := eng.GC(GCOptions{MaxAgeHours: 6, Keep: 15, DryRun: opts.DryRun})
		if err != nil {
			return finishNightshift(res, start, "", "", err)
		}
		out, _ := json.MarshalIndent(gc, "", "  ")
		report := "# Nightshift sidebar-gc\n\n```json\n" + string(out) + "\n```\n"
		if !opts.DryRun {
			_ = AtomicWriteFile(reportPath, []byte(report), 0o600)
		}
		return finishNightshift(res, start, reportPath, string(out), nil)
	case "dotbox-audit":
		if opts.DryRun {
			return finishNightshift(res, start, "", "would run: dotbox tidy", nil)
		}
		cmd := exec.CommandContext(ctx, "dotbox", "tidy")
		out, err := cmd.CombinedOutput()
		report := "# Nightshift DotBox Audit\n\n```\n" + strings.TrimSpace(string(out)) + "\n```\n"
		_ = AtomicWriteFile(reportPath, []byte(report), 0o600)
		return finishNightshift(res, start, reportPath, strings.TrimSpace(string(out)), err)
	case "repo-night-review":
		dir := strings.TrimSpace(opts.Dir)
		if dir == "" {
			dir = mustGetwd()
		}
		dir = CanonicalPath(dir)
		gitLog, _ := exec.CommandContext(ctx, "git", "-C", dir, "log", "--oneline", "-20").CombinedOutput()
		gitStatus, _ := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain").CombinedOutput()
		if opts.DryRun {
			return finishNightshift(res, start, "", "would review "+dir, nil)
		}
		prompt := fmt.Sprintf(`你是独立代码审查员。请只读审查仓库 %s 的近期提交与当前改动，输出：
1. 主要风险与 bug（按严重度）
2. 与验收标准不符之处
3. 3 条最值得先修的
禁止修改任何文件。仓库近期提交：
%s

当前未提交改动：
%s
`, dir, strings.TrimSpace(string(gitLog)), strings.TrimSpace(string(gitStatus)))
		chat := eng.RunChat(ctx, ChatOptions{Dir: dir, BriefText: prompt, OutPath: reportPath, TimeoutMin: 20})
		if chat.ExitCode != 0 {
			return finishNightshift(res, start, "", "", fmt.Errorf("%s", chat.Error))
		}
		return finishNightshift(res, start, reportPath, "review written", nil)
	case "vault-digest":
		home, _ := os.UserHomeDir()
		vaults := []string{filepath.Join(home, "code", "voice-vault"), filepath.Join(home, "code", "feishu-vault"), filepath.Join(home, "code", "wechat-vault")}
		if opts.DryRun {
			return finishNightshift(res, start, "", "would digest "+strings.Join(vaults, ", "), nil)
		}
		prompt := "请只读汇总以下 vault 目录的近期新增/变更，生成一份中文晨报（每库 3-5 条，带文件路径）：\n" + strings.Join(vaults, "\n")
		chat := eng.RunChat(ctx, ChatOptions{Dir: home, BriefText: prompt, OutPath: reportPath, TimeoutMin: 20})
		if chat.ExitCode != 0 {
			return finishNightshift(res, start, "", "", fmt.Errorf("%s", chat.Error))
		}
		return finishNightshift(res, start, reportPath, "digest written", nil)
	case "colab-batch":
		return finishNightshift(res, start, "", "", fmt.Errorf("colab-batch 请使用 agymate colab 命令；原生 nightshift 暂未封装 GPU 批处理"))
	default:
		return finishNightshift(res, start, "", "", fmt.Errorf("未知 recipe：%s", recipe))
	}
}

func finishNightshift(res NightshiftResult, start time.Time, reportPath, output string, err error) (NightshiftResult, error) {
	res.FinishedAt = time.Now().Format("2006-01-02T15:04:05")
	res.DurationSec = round2(time.Since(start).Seconds())
	res.ReportPath = reportPath
	res.Output = output
	if err != nil {
		res.Status = "failed"
		res.Error = err.Error()
	} else {
		res.Status = "done"
	}
	_ = appendNightshiftHistory(res)
	return res, err
}

func appendNightshiftHistory(res NightshiftResult) error {
	dir := NightshiftReportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, _ := json.Marshal(res)
	path := filepath.Join(filepath.Dir(dir), "history.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(raw, '\n'))
	return err
}
