package perks

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type agentSpec struct {
	id            string
	name          string
	command       string
	eligiblePilot bool
	category      string
	note          string
}

var knownAgents = []agentSpec{
	{
		id:            "pi",
		name:          "Pi Agent",
		command:       "pi",
		eligiblePilot: true,
		category:      "pilot",
		note:          "支持 Google AI Ultra 第三方编程代理独立月度池（试点至 2027-01-09）",
	},
	{
		id:            "opencode",
		name:          "OpenCode",
		command:       "opencode",
		eligiblePilot: true,
		category:      "pilot",
		note:          "终端开源编码代理，不挤占 Antigravity 主配额",
	},
	{
		id:            "openclaw",
		name:          "OpenClaw",
		command:       "openclaw",
		eligiblePilot: true,
		category:      "pilot",
		note:          "Ultra 试点白名单代理，适合长程自动化分流",
	},
	{
		id:            "amp",
		name:          "Amp",
		command:       "amp",
		eligiblePilot: true,
		category:      "pilot",
		note:          "Sourcegraph Amp，支持 Ultra 独立第三方代理池",
	},
	{
		id:            "fx",
		name:          "fx",
		command:       "fx",
		eligiblePilot: true,
		category:      "pilot",
		note:          "Ultra 试点名单工具",
	},
	{
		id:            "omp",
		name:          "omp",
		command:       "omp",
		eligiblePilot: true,
		category:      "pilot",
		note:          "Ultra 试点名单工具",
	},
	{
		id:            "hermes",
		name:          "Hermes Agent",
		command:       "hermes",
		eligiblePilot: true,
		category:      "pilot",
		note:          "Ultra 试点名单工具",
	},
	{
		id:            "gemini-cli",
		name:          "Gemini CLI",
		command:       "gemini",
		eligiblePilot: false,
		category:      "google_cli",
		note:          "Ultra 含最高 2,000 次/日终端请求额度，与 Antigravity 独立",
	},
	{
		id:            "gh",
		name:          "GitHub CLI (Jules 前置)",
		command:       "gh",
		eligiblePilot: false,
		category:      "jules_prereq",
		note:          "配合 Google Jules（最高 300 次/日异步任务、60 并发）直接托管 GitHub 仓库 PR",
	},
}

// ScanThirdPartyAgents detects which Ultra-eligible third-party coding agents and Google CLIs
// are installed locally on this machine.
func ScanThirdPartyAgents() []ThirdPartyAgentStatus {
	out := make([]ThirdPartyAgentStatus, 0, len(knownAgents))
	for _, sp := range knownAgents {
		p := findExecutable(sp.command)
		out = append(out, ThirdPartyAgentStatus{
			ID:            sp.id,
			Name:          sp.name,
			Command:       sp.command,
			Installed:     p != "",
			Path:          p,
			EligiblePilot: sp.eligiblePilot,
			Category:      sp.category,
			Note:          sp.note,
		})
	}
	return out
}

func findExecutable(name string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return ""
	}
	home, _ := os.UserHomeDir()
	extraDirs := []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
	if home != "" {
		extraDirs = append(extraDirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, "go", "bin"),
		)
	}
	for _, dir := range extraDirs {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand
		}
	}
	return ""
}
