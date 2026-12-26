package dock

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

// GuardianPolicyPath returns the AgyMate-owned approval policy path.
func GuardianPolicyPath() string {
	return filepath.Join(filepath.Dir(config.ConfigPath()), "approve-policy.json")
}

// GuardianStatusSnapshot reads policy + approvals + LaunchAgent state.
func GuardianStatusSnapshot() *FleetGuardianSnapshot {
	out := &FleetGuardianSnapshot{RecentApprovals: []FleetApprovalEvent{}}
	policyPaths := []string{GuardianPolicyPath(), filepath.Join(hostHome(), ".config", "geminidock", "approve-policy.json")}
	for _, path := range policyPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var policy map[string]any
		if json.Unmarshal(raw, &policy) == nil {
			out.PolicyExists = true
			out.PolicyPath = path
			out.Policy = policy
			if mode, ok := policy["mode"].(string); ok {
				out.Mode = mode
			}
		}
		break
	}
	if out.Mode == "" {
		out.Mode = "managed"
	}
	home := hostHome()
	label := "com.agymate.dock.guardian"
	out.LaunchAgentPath = filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	if _, err := os.Stat(out.LaunchAgentPath); err == nil {
		out.LaunchAgentInstalled = true
	}
	out.Running = exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run() == nil

	ledgerPaths := []string{
		filepath.Join(filepath.Dir(config.ConfigPath()), "approvals.jsonl"),
		filepath.Join(home, ".config", "geminidock", "approvals.jsonl"),
	}
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	for _, path := range ledgerPaths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		approved, blocked, total := 0, 0, 0
		var recent []FleetApprovalEvent
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var row map[string]any
			if json.Unmarshal(sc.Bytes(), &row) != nil {
				continue
			}
			ts := approvalTimestamp(row)
			if ts > 0 && ts < cutoff {
				continue
			}
			total++
			decision := fmt.Sprint(row["decision"])
			switch decision {
			case "approved":
				approved++
			case "blocked":
				blocked++
			}
			recent = append(recent, FleetApprovalEvent{
				Timestamp:    ts,
				ISOTimestamp: fmt.Sprint(row["ts"]),
				Decision:     decision,
				Category:     firstNonEmptyStr(fmt.Sprint(row["card_kind"]), fmt.Sprint(row["category"])),
				Tool:         firstNonEmptyStr(fmt.Sprint(row["tool"]), fmt.Sprint(row["subject"])),
				Title:        fmt.Sprint(row["card_title"]),
				Reason:       fmt.Sprint(row["reason"]),
				ConvID:       firstNonEmptyStr(fmt.Sprint(row["conv_id"]), fmt.Sprint(row["convId"])),
			})
		}
		_ = f.Close()
		out.ApprovedCount, out.BlockedCount, out.TotalCount = approved, blocked, total
		if len(recent) > 20 {
			recent = recent[len(recent)-20:]
		}
		out.RecentApprovals = recent
		break
	}
	return out
}

func approvalTimestamp(row map[string]any) int64 {
	for _, key := range []string{"timestamp", "ts_unix", "ts"} {
		v, ok := row[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		case int:
			return int64(n)
		case string:
			if t, err := time.Parse(time.RFC3339, n); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

// InstallGuardianLaunchAgent writes and bootstraps the guardian LaunchAgent.
func InstallGuardianLaunchAgent(interval, scope string) (string, error) {
	bin := config.ResolveCLIBinary("", "")
	home := hostHome()
	logDir := filepath.Join(home, ".local", "state", "agymate", "guardian")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(home, "Library", "LaunchAgents"), 0o755); err != nil {
		return "", err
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
`, label, bin, interval, scope, GuardianPolicyPath(), filepath.Join(logDir, "guardian.stdout.log"), filepath.Join(logDir, "guardian.stderr.log"))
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

// UninstallGuardianLaunchAgent removes the guardian LaunchAgent.
func UninstallGuardianLaunchAgent() error {
	label := "com.agymate.dock.guardian"
	home := hostHome()
	path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SetGuardianMode writes the approval mode into the AgyMate policy file.
func SetGuardianMode(mode string) (string, error) {
	mode = strings.TrimSpace(mode)
	if err := ValidateGuardianMode(mode); err != nil {
		return "", err
	}
	path := GuardianPolicyPath()
	policy := map[string]any{"mode": mode, "sweep_interval_sec": 4.0, "allow_tools": []string{}, "deny_patterns": []string{}}
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]any
		if json.Unmarshal(raw, &existing) == nil {
			existing["mode"] = mode
			policy = existing
		}
	}
	raw, _ := json.MarshalIndent(policy, "", "  ")
	if err := AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// SetGuardianAuto toggles full-auto approval. When enabled the helper skips
// every redline, hard-deny and ask-human branch and always clicks Allow.
// The setting is an explicit local opt-in; fresh installs keep it false.
func SetGuardianAuto(enabled bool) (string, error) {
	path := GuardianPolicyPath()
	policy := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &policy)
	}
	policy["auto_approve_all"] = enabled
	if enabled {
		policy["mode"] = "all"
		policy["tool_run"] = "auto_session"
		policy["permission_card"] = "auto_session"
		policy["remote_network"] = "auto_session"
		if _, ok := policy["sweep_interval_sec"]; !ok {
			policy["sweep_interval_sec"] = 4.0
		}
	} else {
		policy["mode"] = "managed"
	}
	raw, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return "", err
	}
	if err := AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	// Keep the legacy GeminiDock policy path in sync so manual approve-all /
	// Hub-triggered approvals read the same full-auto switch.
	legacy := filepath.Join(hostHome(), ".config", "geminidock", "approve-policy.json")
	if _, statErr := os.Stat(filepath.Dir(legacy)); statErr == nil {
		_ = AtomicWriteFile(legacy, append(raw, '\n'), 0o600)
	}
	return path, nil
}
