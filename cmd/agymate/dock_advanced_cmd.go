package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func cmdDockChat() *cobra.Command {
	var (
		dir, briefPath, briefText, prompt, outPath string
		model, tool, notebook, gem                 string
		attachments                                []string
		timeoutMin                                 float64
		newConv, asJSON                            bool
	)
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "轻量 Gemini.app 对话（不建任务目录），完成后读回助手回复",
		RunE: func(_ *cobra.Command, _ []string) error {
			text := firstStr(briefText, prompt)
			eng := newDockEngineFromConfig(loadCfg())
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			res := eng.RunChat(ctx, dock.ChatOptions{
				Dir: dir, BriefPath: briefPath, BriefText: text, OutPath: outPath,
				Model: model, Tool: tool, Notebook: notebook, Gem: gem,
				Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
			})
			if asJSON {
				printJSON(res)
			} else if res.ExitCode == 0 {
				if res.OutPath != "" {
					fmt.Println(res.OutPath)
				} else {
					fmt.Println(res.ReplyText)
				}
			} else {
				return fmt.Errorf("%s", firstStr(res.Error, "chat 失败"))
			}
			if res.ExitCode != 0 {
				os.Exit(res.ExitCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "可选项目目录")
	cmd.Flags().StringVar(&briefPath, "brief", "", "任务书文件路径")
	cmd.Flags().StringVar(&briefText, "brief-text", "", "任务书正文")
	cmd.Flags().StringVar(&prompt, "prompt", "", "提示词（--brief-text 的别名）")
	cmd.Flags().StringVar(&outPath, "out", "", "把回复写入指定文件")
	cmd.Flags().StringVar(&model, "model", "", "模型名（透传 helper）")
	cmd.Flags().StringVar(&tool, "tool", "", "工具名（deep_research / canvas / image / video / music 等）")
	cmd.Flags().StringVar(&notebook, "notebook", "", "Gemini Notebook 名称")
	cmd.Flags().StringVar(&gem, "gem", "", "Gem 名称")
	cmd.Flags().StringArrayVar(&attachments, "attach", nil, "附件路径（可重复）")
	cmd.Flags().Float64Var(&timeoutMin, "timeout", 15, "等待超时（分钟）")
	cmd.Flags().BoolVar(&newConv, "new-conv", false, "强制新建对话")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockMedia() *cobra.Command {
	var (
		kind, prompt, outDir, dir, aspect string
		model, tool, notebook, gem        string
		attachments                       []string
		timeoutMin                        float64
		newConv, asJSON                   bool
		batchSpec                         string
		maxConcurrent                     int
	)
	cmd := &cobra.Command{
		Use:   "media",
		Short: "原生 Gemini.app 媒体生成（image / video / music）并回收产物",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			if strings.TrimSpace(batchSpec) != "" {
				return runMediaBatch(ctx, eng, batchSpec, maxConcurrent, kind, outDir, asJSON)
			}
			res := eng.RunMedia(ctx, dock.MediaOptions{
				Kind: kind, Prompt: prompt, OutDir: outDir, Dir: dir, Aspect: aspect,
				Model: model, Tool: tool, Notebook: notebook, Gem: gem,
				Attachments: attachments, TimeoutMin: timeoutMin, NewConv: newConv,
			})
			if asJSON {
				printJSON(res)
			} else if res.ExitCode == 0 {
				fmt.Printf("media %s -> %s\n", kind, res.OutDir)
				for _, f := range res.Files {
					fmt.Printf("  - %s\n", f)
				}
			} else {
				return fmt.Errorf("%s", firstStr(res.Error, "media 失败"))
			}
			if res.ExitCode != 0 {
				os.Exit(res.ExitCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "image", "image / video / music")
	cmd.Flags().StringVar(&prompt, "prompt", "", "生成提示词")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "产物输出目录（默认 ./media-output）")
	cmd.Flags().StringVar(&dir, "dir", "", "可选项目目录")
	cmd.Flags().StringVar(&aspect, "aspect", "", "画幅比例（如 16:9）")
	cmd.Flags().StringVar(&model, "model", "", "模型名（透传 helper）")
	cmd.Flags().StringVar(&tool, "tool", "", "工具名")
	cmd.Flags().StringVar(&notebook, "notebook", "", "Gemini Notebook 名称")
	cmd.Flags().StringVar(&gem, "gem", "", "Gem 名称")
	cmd.Flags().StringArrayVar(&attachments, "attach", nil, "参考图/参考文件（可重复）")
	cmd.Flags().Float64Var(&timeoutMin, "timeout", 15, "等待超时（分钟）")
	cmd.Flags().BoolVar(&newConv, "new-conv", false, "强制新建对话")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().StringVar(&batchSpec, "batch", "", "媒体批量规格 JSON 文件或 '-'（数组或 {items:[...]}）")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 4, "批量并发数")
	return cmd
}

type mediaBatchItem struct {
	Kind        string   `json:"kind,omitempty"`
	Prompt      string   `json:"prompt"`
	OutDir      string   `json:"out_dir,omitempty"`
	Dir         string   `json:"dir,omitempty"`
	Aspect      string   `json:"aspect,omitempty"`
	Model       string   `json:"model,omitempty"`
	Tool        string   `json:"tool,omitempty"`
	Notebook    string   `json:"notebook,omitempty"`
	Gem         string   `json:"gem,omitempty"`
	Attachments []string `json:"attach,omitempty"`
	Timeout     float64  `json:"timeout,omitempty"`
	NewConv     bool     `json:"new_conv,omitempty"`
}

func runMediaBatch(ctx context.Context, eng *dock.Engine, specPath string, maxConcurrent int, defaultKind, defaultOutDir string, asJSON bool) error {
	raw, baseDir, err := readBatchSpec(specPath)
	if err != nil {
		return err
	}
	var items []mediaBatchItem
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("解析媒体 batch 失败：%w", err)
		}
	} else {
		var doc struct {
			Items []mediaBatchItem `json:"items"`
			Tasks []mediaBatchItem `json:"tasks"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("解析媒体 batch 失败：%w", err)
		}
		items = doc.Items
		if len(items) == 0 {
			items = doc.Tasks
		}
	}
	if len(items) == 0 {
		return fmt.Errorf("媒体 batch 列表不能为空")
	}
	if maxConcurrent <= 0 {
		maxConcurrent = 4
	}
	results := make([]dock.MediaResult, len(items))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			it := items[idx]
			if strings.TrimSpace(it.Kind) == "" {
				it.Kind = defaultKind
			}
			if strings.TrimSpace(it.OutDir) == "" {
				it.OutDir = defaultOutDir
			} else if !filepath.IsAbs(it.OutDir) {
				it.OutDir = filepath.Join(baseDir, it.OutDir)
			}
			for ai, ap := range it.Attachments {
				if !filepath.IsAbs(ap) {
					it.Attachments[ai] = filepath.Join(baseDir, ap)
				}
			}
			timeout := it.Timeout
			if timeout <= 0 {
				timeout = 15
			}
			results[idx] = eng.RunMedia(ctx, dock.MediaOptions{
				Kind: it.Kind, Prompt: it.Prompt, OutDir: it.OutDir, Dir: it.Dir,
				Aspect: it.Aspect, Model: it.Model, Tool: it.Tool, Notebook: it.Notebook,
				Gem: it.Gem, Attachments: it.Attachments, TimeoutMin: timeout, NewConv: it.NewConv,
			})
		}(i)
	}
	wg.Wait()
	succeeded := 0
	for _, r := range results {
		if r.ExitCode == 0 {
			succeeded++
		}
	}
	payload := map[string]any{"ok": succeeded == len(results), "total": len(results), "succeeded": succeeded, "failed": len(results) - succeeded, "items": results}
	if asJSON {
		printJSON(payload)
	} else {
		for i, r := range results {
			fmt.Printf("[%d] exit=%d out=%s files=%d %s\n", i+1, r.ExitCode, r.OutDir, len(r.Files), r.Error)
		}
	}
	if succeeded != len(results) {
		return fmt.Errorf("media batch 有 %d 项失败", len(results)-succeeded)
	}
	return nil
}

func cmdDockResearch() *cobra.Command {
	var (
		topicFlags                        []string
		topicsFile, outDir, dir           string
		model, tool, notebook, gem        string
		concurrency                       int
		timeoutMin                        float64
		allowLegacy, watch, local, asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "research",
		Short: "原生多主题 Deep Research（并发 batch + 报告/INDEX 落盘）",
		RunE: func(_ *cobra.Command, _ []string) error {
			allTopics := append([]string(nil), topicFlags...)
			if strings.TrimSpace(topicsFile) != "" {
				f, err := os.Open(topicsFile)
				if err != nil {
					return err
				}
				sc := bufio.NewScanner(f)
				for sc.Scan() {
					line := strings.TrimSpace(sc.Text())
					if line != "" && !strings.HasPrefix(line, "#") {
						allTopics = append(allTopics, line)
					}
				}
				_ = f.Close()
				if err := sc.Err(); err != nil {
					return err
				}
			}
			opts := dock.ResearchOptions{
				Topics: allTopics, OutDir: outDir, Dir: dir, Concurrency: concurrency,
				Model: model, Tool: tool, Notebook: notebook, Gem: gem,
				TimeoutMin: timeoutMin, AllowLegacy: allowLegacy,
			}
			spec, items, err := dock.BuildResearchBatch(opts)
			if err != nil {
				return err
			}
			mgr := newDockManagerFromConfig(loadCfg())
			var batchID string
			if local {
				manifest, err := mgr.StartBatch(context.Background(), spec)
				if err != nil {
					return err
				}
				batchID = manifest.BatchID
			} else {
				manifest, _, err := startBatchViaHub(loadCfg(), spec)
				if err != nil {
					return err
				}
				batchID = manifest.BatchID
			}
			if !watch {
				if asJSON {
					printJSON(map[string]any{"batchId": batchID, "items": items})
				} else {
					fmt.Printf("research batch %s 已启动（%d 个主题）\n", batchID, len(items))
				}
				return nil
			}
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			result, err := mgr.WatchResearch(ctx, batchID, time.Duration(timeoutMin*float64(time.Minute)))
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(result)
			} else {
				fmt.Printf("research %s · %s\n", result.BatchID, result.Status)
				for _, it := range result.Items {
					fmt.Printf("  - [%s] %s -> %s\n", it.Status, it.Topic, it.ReportPath)
				}
				if result.IndexPath != "" {
					fmt.Printf("index: %s\n", result.IndexPath)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&topicFlags, "topic", nil, "调研主题（可重复）")
	cmd.Flags().StringVar(&topicsFile, "topics-file", "", "每行一个主题的文件")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "报告输出目录（默认 ./research-output）")
	cmd.Flags().StringVar(&dir, "dir", "", "工作目录（默认 out-dir）")
	cmd.Flags().IntVar(&concurrency, "concurrency", 4, "并发数")
	cmd.Flags().StringVar(&model, "model", "", "模型名")
	cmd.Flags().StringVar(&tool, "tool", "", "工具名")
	cmd.Flags().StringVar(&notebook, "notebook", "", "Notebook 名称")
	cmd.Flags().StringVar(&gem, "gem", "", "Gem 名称")
	cmd.Flags().Float64Var(&timeoutMin, "timeout", 30, "等待/单任务超时（分钟）")
	cmd.Flags().BoolVar(&allowLegacy, "allow-legacy", false, "即使 legacy Python 任务在跑也启动")
	cmd.Flags().BoolVar(&watch, "watch", true, "等待完成并写 INDEX.md（--watch=false 可异步）")
	cmd.Flags().BoolVar(&local, "local", false, "在本进程运行（不经 Hub）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockList() *cobra.Command {
	root := &cobra.Command{Use: "list", Short: "列出 Gemini.app 工具/模型/Notebook/Gems/素材库/定时任务"}
	add := func(use, helper string, short string) {
		var asJSON bool
		c := &cobra.Command{
			Use:   use,
			Short: short,
			RunE: func(_ *cobra.Command, _ []string) error {
				eng := newDockEngineFromConfig(loadCfg())
				data, err := eng.ListHelper(context.Background(), helper)
				if asJSON {
					if data != nil {
						printJSON(data)
					}
					if err != nil {
						return err
					}
					return nil
				}
				if err != nil {
					return err
				}
				raw, _ := json.MarshalIndent(data, "", "  ")
				fmt.Println(string(raw))
				return nil
			},
		}
		c.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
		root.AddCommand(c)
	}
	add("tools", "list-tools", "列出当前 Gemini.app 可用工具")
	add("models", "list-models", "列出当前可切换模型")
	add("notebooks", "list-notebooks", "列出 Notebook")
	add("gems", "list-gems", "列出 Gems")
	add("library", "list-library", "列出素材库")
	add("scheduled", "list-scheduled", "列出已排定任务")
	return root
}

func cmdDockGC() *cobra.Command {
	var (
		maxAgeHours int
		keep        int
		dryRun      bool
		asJSON      bool
	)
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "清理原生 Dock 状态目录的旧任务/batch/日志",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			res, err := eng.GC(dock.GCOptions{MaxAgeHours: maxAgeHours, Keep: keep, DryRun: dryRun})
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(res)
			} else {
				fmt.Println(res.String())
				for _, f := range res.RemovedFiles {
					fmt.Printf("  - %s\n", f)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&maxAgeHours, "max-age-hours", 72, "超过多少小时的历史记录可清理")
	cmd.Flags().IntVar(&keep, "keep", 50, "至少保留最近多少条")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只预览不删除")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockGuardian() *cobra.Command {
	root := &cobra.Command{Use: "guardian", Short: "原生 Gemini.app 审批守护（approve-all / loop / status）"}

	var scope, policy string
	var dryRun, asJSON bool
	approve := &cobra.Command{
		Use:   "approve-all",
		Short: "立即清扫当前窗口与侧栏待确认卡片",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			data, err := eng.ApproveAll(context.Background(), scope, policy, dryRun)
			if asJSON {
				printJSON(data)
			} else if err == nil {
				fmt.Println(firstStr(strMapStr(data, "message"), "approve-all 完成"))
			}
			return err
		},
	}
	approve.Flags().StringVar(&scope, "scope", "managed", "all / managed")
	approve.Flags().StringVar(&policy, "policy", "", "策略文件（默认 ~/.config/geminidock/approve-policy.json）")
	approve.Flags().BoolVar(&dryRun, "dry-run", false, "只预览不点击")
	approve.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")

	var interval time.Duration
	var loopScope, loopPolicy string
	loop := &cobra.Command{
		Use:   "loop",
		Short: "常驻守护循环（建议由 LaunchAgent 托管）",
		RunE: func(_ *cobra.Command, _ []string) error {
			eng := newDockEngineFromConfig(loadCfg())
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			for {
				data, err := eng.ApproveAll(ctx, loopScope, loopPolicy, false)
				if err != nil {
					fmt.Fprintf(os.Stderr, "[guardian] %v\n", err)
				} else if n := intMapInt(data, "approved_count"); n > 0 {
					fmt.Printf("[guardian] approved=%d\n", n)
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(interval):
				}
			}
		},
	}
	loop.Flags().DurationVar(&interval, "interval", 4*time.Second, "扫描间隔")
	loop.Flags().StringVar(&loopScope, "scope", "managed", "all / managed")
	loop.Flags().StringVar(&loopPolicy, "policy", "", "策略文件")

	status := &cobra.Command{
		Use:   "status",
		Short: "查看守护策略与最近审批记录",
		RunE: func(_ *cobra.Command, _ []string) error {
			data := guardianStatus()
			printJSON(data)
			return nil
		},
	}

	root.AddCommand(approve, loop, status, guardianInstallCmd(), guardianUninstallCmd(), guardianModeCmd(), guardianPolicyCmd(), guardianAutoCmd())
	return root
}

func guardianStatus() map[string]any {
	cfgDir := filepath.Dir(config.ConfigPath())
	policyPaths := []string{filepath.Join(cfgDir, "approve-policy.json"), filepath.Join(config.HostHomeDir(), ".config", "geminidock", "approve-policy.json")}
	out := map[string]any{"ok": true, "policy": nil, "policyPath": "", "approvals": map[string]any{}}
	for _, p := range policyPaths {
		if raw, err := os.ReadFile(p); err == nil {
			var pol map[string]any
			if json.Unmarshal(raw, &pol) == nil {
				out["policy"] = pol
				out["policyPath"] = p
			}
			break
		}
	}
	ledgerPaths := []string{filepath.Join(cfgDir, "approvals.jsonl"), filepath.Join(config.HostHomeDir(), ".config", "geminidock", "approvals.jsonl")}
	for _, p := range ledgerPaths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		approved, blocked, total := 0, 0, 0
		cutoff := time.Now().Add(-24 * time.Hour).Unix()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var row map[string]any
			if json.Unmarshal(sc.Bytes(), &row) != nil {
				continue
			}
			ts := int64(floatInt(row["timestamp"]))
			if ts > 0 && ts < cutoff {
				continue
			}
			total++
			switch fmt.Sprint(row["decision"]) {
			case "approved":
				approved++
			case "blocked":
				blocked++
			}
		}
		_ = f.Close()
		out["approvals"] = map[string]any{"path": p, "total": total, "approved": approved, "blocked": blocked}
		break
	}
	return out
}

func strMapStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func intMapInt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func floatInt(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}
