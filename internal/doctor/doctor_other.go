//go:build !darwin

package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

// RunChecks executes cross-platform health checks on non-macOS hosts.
func RunChecks(cfg config.Config, instList []instances.Instance, cdpTargets []cdp.TargetStatus) Report {
	var checks []CheckResult

	// 1. Official Antigravity executable check
	mainPath := config.ExpandPath(cfg.Paths.MainAppPath)
	foundApp := ""
	if mainPath != "" {
		if st, err := os.Stat(mainPath); err == nil && !st.IsDir() {
			foundApp = mainPath
		}
	}
	if foundApp == "" {
		for _, cand := range []string{"antigravity", "Antigravity.exe", "Antigravity"} {
			if p, err := exec.LookPath(cand); err == nil && p != "" {
				foundApp = p
				break
			}
		}
	}
	c1 := CheckResult{
		ID:    "app_version",
		Title: "Antigravity 官方客户端",
	}
	if foundApp != "" {
		c1.Status = "ok"
		c1.Summary = "已检测到官方客户端"
		c1.Detail = foundApp
	} else {
		c1.Status = "warn"
		c1.Summary = "未在配置路径或 PATH 中找到 Antigravity"
		c1.Detail = mainPath
	}
	checks = append(checks, c1)

	// 2. Profile health checks (when isolated profiles exist)
	var profiles []instances.Instance
	for _, inst := range instList {
		if inst.Kind == instances.KindProfile {
			profiles = append(profiles, inst)
		}
	}
	if len(profiles) > 0 {
		var broken []string
		var badAuth []string
		var accountMismatches []string
		for _, inst := range profiles {
			if inst.BrokenSymlinks > 0 {
				if len(inst.BrokenSymlinkNames) > 0 {
					broken = append(broken, fmt.Sprintf("%s(%d:%s)", inst.ID, inst.BrokenSymlinks, formatBriefList(inst.BrokenSymlinkNames, 5)))
				} else {
					broken = append(broken, fmt.Sprintf("%s(%d)", inst.ID, inst.BrokenSymlinks))
				}
			}
			if inst.AuthState != "ok" {
				badAuth = append(badAuth, fmt.Sprintf("%s(%s)", inst.ID, localizeAuthState(inst.AuthState)))
			}
			if inst.AccountMismatch != "" {
				accountMismatches = append(accountMismatches, fmt.Sprintf("%s(实时:%s / 沙盒:%s)", inst.ID, inst.AccountMismatch, inst.SandboxAccount))
			}
		}

		cLinks := CheckResult{
			ID:        "profile_symlinks",
			Title:     "隔离实例符号链接",
			FixAction: "heal_profiles",
		}
		if len(broken) == 0 {
			cLinks.Status = "ok"
			cLinks.Summary = fmt.Sprintf("已扫描 %d 个隔离实例，0 个损坏符号链接", len(profiles))
		} else {
			cLinks.Status = "warn"
			cLinks.Fixable = true
			cLinks.Summary = fmt.Sprintf("发现 %d 个实例存在损坏链接", len(broken))
			cLinks.Detail = strings.Join(broken, "，")
		}
		checks = append(checks, cLinks)
		checks = append(checks, buildProfileDevSyncCheck(profiles))
		// Cross-platform builds have no bundle version reader; this check is a no-op there.
		if vc, ok := buildProfileVersionCheck(profiles, instances.CurrentAppVersion(cfg)); ok {
			checks = append(checks, vc)
		}

		cAuth := CheckResult{
			ID:    "profile_oauth",
			Title: "隔离实例 OAuth 刷新令牌状态",
		}
		switch {
		case len(accountMismatches) > 0:
			cAuth.Status = "warn"
			if len(badAuth) > 0 {
				cAuth.Summary = fmt.Sprintf("检测到 %d 个隔离实例账号串号，%d 个待登录/缺刷新令牌（请勿在串号窗口内登出）", len(accountMismatches), len(badAuth))
				cAuth.Detail = fmt.Sprintf("账号串号: %s · 令牌异常: %s · 请先执行安全修复并重启对应隔离实例以切回独立账号",
					strings.Join(accountMismatches, "，"), strings.Join(badAuth, "，"))
			} else {
				cAuth.Summary = fmt.Sprintf("检测到 %d 个隔离实例账号串号（请勿在串号窗口内登出）", len(accountMismatches))
				cAuth.Detail = fmt.Sprintf("账号串号: %s · 请先执行安全修复并重启对应隔离实例以切回独立账号",
					strings.Join(accountMismatches, "，"))
			}
		case len(badAuth) == 0:
			cAuth.Status = "ok"
			cAuth.Summary = fmt.Sprintf("全部 %d 个隔离实例均持有有效刷新令牌", len(profiles))
		default:
			cAuth.Status = "warn"
			cAuth.Summary = fmt.Sprintf("%d/%d 个隔离实例待登录授权或缺少刷新令牌", len(badAuth), len(profiles))
			cAuth.Detail = strings.Join(badAuth, "，")
		}
		checks = append(checks, cAuth)
	}

	// 3. Hooks + Plugin MCP App + Sidecar (+ built-in Antigravity Chinese localization engine)
	installed, total, _ := hooks.CheckInstalled(cfg)
	pluginOK, pluginDetail := CheckPlugin()
	sidecarOK, detail := CheckSidecar("")
	zhSource, _ := cdp.ResolveZhSource(cfg.CDP.ZhScriptPath)
	zhNeeded := cfg.CDP.Enabled && cfg.CDP.ZhInject
	zhOK := !zhNeeded || cdp.HasBuiltinZhScript() || zhSource != ""
	pluginLabel := "未安装"
	if pluginOK {
		pluginLabel = "已就绪"
	}
	scLabel := "未注册"
	if sidecarOK {
		scLabel = "已注册"
	}
	missingCDP, cdpNote := describeMissingCDP(cfg, instList, cdpTargets, foundApp != "", false)
	missingSuffix := ""
	if len(missingCDP) > 0 {
		missingSuffix = fmt.Sprintf(" · 未开 CDP: %s", strings.Join(missingCDP, ", "))
	}
	extraDetail := fmt.Sprintf("插件: %s | Sidecar: %s", pluginDetail, detail)
	if zhNeeded {
		extraDetail += fmt.Sprintf(" | 汉化引擎: %s", zhSource)
	}
	extraDetail += cdpNote

	fixable := installed != total || !sidecarOK || (!pluginOK && hasEmbeddedPluginFS())
	var hintParts []string
	if !pluginOK {
		if hasEmbeddedPluginFS() {
			hintParts = append(hintParts, "插件可通过安全修复自动安装")
		} else {
			hintParts = append(hintParts, "插件请运行 `agymate setup` 安装")
		}
	}
	if zhNeeded && !zhOK {
		hintParts = append(hintParts, "汉化引擎请运行 `agymate zh on --builtin` 恢复")
	}
	if len(hintParts) > 0 {
		extraDetail += " · " + strings.Join(hintParts, "，")
	}
	cHooks := CheckResult{
		ID:        "companion_hooks_sidecar",
		Title:     "Hooks · 插件 MCP App · Sidecar",
		Status:    "ok",
		Summary:   fmt.Sprintf("Hooks %d/%d · 插件 MCP App %s · Sidecar %s · CDP 窗口 %d 个%s", installed, total, pluginLabel, scLabel, len(cdpTargets), missingSuffix),
		Detail:    extraDetail,
		Fixable:   fixable,
		FixAction: "install_integrations",
	}
	if fixable || !pluginOK || !zhOK || len(missingCDP) > 0 {
		cHooks.Status = "warn"
	}
	checks = append(checks, cHooks)

	// Read-only Agent config integrity check (MCP / Hooks / Skills / Rules)
	checks = append(checks, buildAgentConfigCheck(cfg, instList))

	rep := Report{
		CheckedAt: time.Now().Unix(),
		Checks:    checks,
	}
	for _, c := range checks {
		switch c.Status {
		case "ok":
			rep.OKCount++
		case "warn":
			rep.WarnCount++
		case "error":
			rep.ErrorCount++
		}
	}
	return rep
}

// FixSafe applies cross-platform repairs (profile healing, hooks & sidecar).
func FixSafe(cfg config.Config, cliBin string) FixReport {
	var rep FixReport
	for _, inst := range instances.DiscoverAll(cfg) {
		if inst.Kind != instances.KindProfile {
			continue
		}
		fixedMsg, skippedMsg, err := healProfileForFixSafe(cfg, inst)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("修复实例 %s 失败: %v", inst.ID, err))
			continue
		}
		if fixedMsg != "" {
			rep.Fixed = append(rep.Fixed, fixedMsg)
		}
		if skippedMsg != "" {
			rep.Skipped = append(rep.Skipped, skippedMsg)
		}
	}
	if updated, err := hooks.InstallHooks(cfg, cliBin); err != nil {
		rep.Errors = append(rep.Errors, "安装 Hooks 失败: "+err.Error())
	} else {
		rep.Fixed = append(rep.Fixed, fmt.Sprintf("无损更新 Hooks（%d 个目标）", len(updated)))
	}
	if hasEmbeddedPluginFS() {
		if pPaths, err := EnsurePluginForProfiles(cfg, cliBin); err != nil {
			rep.Errors = append(rep.Errors, "同步原生插件 MCP App 失败: "+err.Error())
		} else if len(pPaths) > 0 {
			rep.Fixed = append(rep.Fixed, fmt.Sprintf("已同步原生插件 MCP App（%d 个目标）: %s", len(pPaths), pPaths[0]))
		}
	}
	if paths, err := EnsureSidecarForProfiles(cfg, cliBin); err != nil {
		rep.Errors = append(rep.Errors, "注册 Sidecar 失败: "+err.Error())
	} else if len(paths) > 0 {
		rep.Fixed = append(rep.Fixed, fmt.Sprintf("已注册 Sidecar（%d 个目标）: %s", len(paths), paths[0]))
	}
	return rep
}
