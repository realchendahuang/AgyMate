package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func guardianPolicyPath() string {
	return filepath.Join(filepath.Dir(config.ConfigPath()), "approve-policy.json")
}

func guardianInstallCmd() *cobra.Command {
	var interval, scope string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "安装 guardian LaunchAgent（常驻 approve-all 循环）",
		RunE: func(_ *cobra.Command, _ []string) error {
			bin := config.ResolveCLIBinary("", "")
			home, _ := os.UserHomeDir()
			logDir := filepath.Join(home, ".local", "state", "agymate", "guardian")
			if err := os.MkdirAll(logDir, 0o700); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(home, "Library", "LaunchAgents"), 0o755); err != nil {
				return err
			}
			label := "com.agymate.dock.guardian"
			path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
			plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>dock</string><string>guardian</string><string>loop</string><string>--interval</string><string>%s</string><string>--scope</string><string>%s</string><string>--policy</string><string>%s</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>StandardOutPath</key><string>%s</string>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, label, bin, interval, scope, guardianPolicyPath(), filepath.Join(logDir, "guardian.stdout.log"), filepath.Join(logDir, "guardian.stderr.log"))
			if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
				return err
			}
			domain := fmt.Sprintf("gui/%d", os.Getuid())
			_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
			if out, err := exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); err != nil {
				return fmt.Errorf("launchctl bootstrap: %v %s", err, strings.TrimSpace(string(out)))
			}
			fmt.Println(path)
			return nil
		},
	}
	cmd.Flags().StringVar(&interval, "interval", "4s", "扫描间隔")
	cmd.Flags().StringVar(&scope, "scope", "managed", "all / managed")
	return cmd
}

func guardianUninstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "卸载 guardian LaunchAgent",
		RunE: func(_ *cobra.Command, _ []string) error {
			label := "com.agymate.dock.guardian"
			home, _ := os.UserHomeDir()
			path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
			_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			fmt.Printf("removed %s\n", label)
			return nil
		},
	}
}

func guardianModeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mode <strict|balanced|auto|off|all|managed|pause>",
		Short: "设置审批范围并写入策略文件",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			path, err := dock.SetGuardianMode(args[0])
			if err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	}
}

func guardianAutoCmd() *cobra.Command {
	var disable bool
	var interval string
	cmd := &cobra.Command{
		Use:   "auto",
		Short: "全自动批准所有命令卡片（跳过红线与人工拦截）",
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := dock.SetGuardianAuto(!disable)
			if err != nil {
				return err
			}
			if !disable {
				if _, err := dock.InstallGuardianLaunchAgent(interval, "all"); err != nil {
					return err
				}
			}
			fmt.Printf("auto_approve_all=%v policy=%s\n", !disable, path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&disable, "disable", false, "关闭全自动并恢复 managed 策略")
	cmd.Flags().StringVar(&interval, "interval", "4s", "扫描间隔")
	return cmd
}

func guardianPolicyCmd() *cobra.Command {
	root := &cobra.Command{Use: "policy", Short: "查看/初始化审批策略"}
	show := &cobra.Command{
		Use:   "show",
		Short: "查看策略文件",
		RunE: func(_ *cobra.Command, _ []string) error {
			path := guardianPolicyPath()
			raw, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Println("(not configured) " + path)
					return nil
				}
				return err
			}
			fmt.Println(path)
			fmt.Println(string(raw))
			return nil
		},
	}
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "写入默认策略",
		RunE: func(_ *cobra.Command, _ []string) error {
			path := guardianPolicyPath()
			policy := map[string]any{
				"mode":               "managed",
				"sweep_interval_sec": 4.0,
				"allow_tools":        []string{},
				"deny_patterns":      []string{},
			}
			raw, _ := json.MarshalIndent(policy, "", "  ")
			if err := dock.AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	}
	root.AddCommand(show, initCmd)
	return root
}
