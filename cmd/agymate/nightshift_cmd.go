package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func cmdNightshift() *cobra.Command {
	root := &cobra.Command{
		Use:   "nightshift",
		Short: "原生 Nightshift 无人值守配方与 LaunchAgent 调度",
	}
	root.AddCommand(cmdNightshiftRecipes(), cmdNightshiftRun(), cmdNightshiftSchedule(), cmdNightshiftHistory())
	return root
}

func cmdNightshiftRecipes() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "recipes",
		Short: "列出原生配方",
		RunE: func(_ *cobra.Command, _ []string) error {
			if asJSON {
				printJSON(dock.NightshiftRecipes)
				return nil
			}
			for _, r := range dock.NightshiftRecipes {
				fmt.Printf("- %-18s %-28s %s\n", r.Name, r.Title, r.Description)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdNightshiftRun() *cobra.Command {
	var dir, outDir string
	var dryRun, asJSON bool
	cmd := &cobra.Command{
		Use:   "run <recipe>",
		Short: "执行一个原生配方",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			mgr := newDockManagerFromConfig(loadCfg())
			ctx, stop := signalContext()
			defer stop()
			res, err := mgr.RunNightshift(ctx, dock.NightshiftOptions{Recipe: args[0], Dir: dir, OutDir: outDir, DryRun: dryRun})
			if asJSON {
				printJSON(res)
			} else if err == nil {
				fmt.Printf("[%s] %s · %s\n", res.Recipe, res.Status, firstStr(res.ReportPath, res.Output))
			}
			return err
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "repo-night-review 的目标仓库")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "报告输出目录")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只预览不执行")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdNightshiftSchedule() *cobra.Command {
	root := &cobra.Command{Use: "schedule", Short: "管理 macOS LaunchAgent"}
	var recipe string
	var hour, minute, interval int
	var dryRun bool

	install := &cobra.Command{
		Use:   "install",
		Short: "安装 LaunchAgent",
		RunE: func(_ *cobra.Command, _ []string) error {
			recipes := nightshiftTargets(recipe)
			for _, r := range recipes {
				path, err := installNightshiftPlist(r, hour, minute, interval, dryRun)
				if err != nil {
					return err
				}
				fmt.Println(path)
			}
			return nil
		},
	}
	install.Flags().StringVar(&recipe, "recipe", "all", "recipe 名或 all")
	install.Flags().IntVar(&hour, "hour", 3, "每日执行小时")
	install.Flags().IntVar(&minute, "minute", 30, "每日执行分钟")
	install.Flags().IntVar(&interval, "interval", 0, "按秒间隔执行（>0 时优先于每日时间）")
	install.Flags().BoolVar(&dryRun, "dry-run", false, "只打印 plist")

	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "卸载 LaunchAgent",
		RunE: func(_ *cobra.Command, _ []string) error {
			for _, r := range nightshiftTargets(recipe) {
				label := nightshiftLabel(r)
				_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
				path := nightshiftPlistPath(label)
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return err
				}
				fmt.Printf("removed %s\n", label)
			}
			return nil
		},
	}
	uninstall.Flags().StringVar(&recipe, "recipe", "all", "recipe 名或 all")

	status := &cobra.Command{
		Use:   "status",
		Short: "查看 LaunchAgent 状态",
		RunE: func(_ *cobra.Command, _ []string) error {
			for _, r := range nightshiftTargets(recipe) {
				label := nightshiftLabel(r)
				path := nightshiftPlistPath(label)
				_, statErr := os.Stat(path)
				loaded := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run() == nil
				fmt.Printf("%-38s plist=%-5v loaded=%v %s\n", label, statErr == nil, loaded, path)
			}
			return nil
		},
	}
	status.Flags().StringVar(&recipe, "recipe", "all", "recipe 名或 all")

	root.AddCommand(install, uninstall, status)
	return root
}

func cmdNightshiftHistory() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "history",
		Short: "查看最近执行记录",
		RunE: func(_ *cobra.Command, _ []string) error {
			home, _ := os.UserHomeDir()
			path := filepath.Join(home, ".local", "state", "agymate", "nightshift", "history.jsonl")
			f, err := os.Open(path)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			defer f.Close()
			var rows []map[string]any
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var row map[string]any
				if json.Unmarshal(sc.Bytes(), &row) == nil {
					rows = append(rows, row)
				}
			}
			if asJSON {
				printJSON(rows)
				return nil
			}
			for _, row := range rows {
				fmt.Printf("%v %-18v %v\n", row["startedAt"], row["recipe"], row["status"])
			}
			return sc.Err()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func nightshiftTargets(recipe string) []string {
	if strings.TrimSpace(recipe) == "" || recipe == "all" {
		out := make([]string, 0, len(dock.NightshiftRecipes))
		for _, r := range dock.NightshiftRecipes {
			if r.Name == "colab-batch" {
				continue
			}
			out = append(out, r.Name)
		}
		return out
	}
	return []string{strings.TrimSpace(recipe)}
}

func nightshiftLabel(recipe string) string {
	return "com.agymate.nightshift." + recipe
}

func nightshiftPlistPath(label string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func installNightshiftPlist(recipe string, hour, minute, interval int, dryRun bool) (string, error) {
	label := nightshiftLabel(recipe)
	bin := config.ResolveCLIBinary("", "")
	home, _ := os.UserHomeDir()
	logDir := filepath.Join(home, ".local", "state", "agymate", "nightshift", "logs")
	if !dryRun {
		if err := os.MkdirAll(logDir, 0o700); err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(nightshiftPlistPath(label)), 0o755); err != nil {
			return "", err
		}
	}
	var schedule string
	if interval > 0 {
		schedule = fmt.Sprintf("<key>StartInterval</key><integer>%d</integer>", interval)
	} else {
		schedule = fmt.Sprintf("<key>StartCalendarInterval</key><dict><key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer></dict>", hour, minute)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>nightshift</string><string>run</string><string>%s</string></array>
%s
<key>StandardOutPath</key><string>%s</string>
<key>StandardErrorPath</key><string>%s</string>
<key>RunAtLoad</key><false/>
</dict></plist>
`, label, bin, recipe, schedule, filepath.Join(logDir, recipe+".stdout.log"), filepath.Join(logDir, recipe+".stderr.log"))
	path := nightshiftPlistPath(label)
	if dryRun {
		fmt.Println(plist)
		return path, nil
	}
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return "", err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
	if out, err := exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); err != nil {
		return "", fmt.Errorf("launchctl bootstrap: %v %s", err, strings.TrimSpace(string(out)))
	}
	return path, nil
}

func signalContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 2*time.Hour)
}
