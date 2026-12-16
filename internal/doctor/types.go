// Package doctor inspects and repairs environment health across official Antigravity clients,
// isolated profiles, Hooks, CDP integration, and Sidecar.
package doctor

import (
	"fmt"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

// CheckResult describes one diagnostic item produced by the local health doctor.
type CheckResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"` // ok | warn | error
	Summary   string `json:"summary"`
	Detail    string `json:"detail,omitempty"`
	Fixable   bool   `json:"fixable"`
	FixAction string `json:"fixAction,omitempty"`
}

// Report aggregates all health checks plus installed Antigravity client versions.
type Report struct {
	CheckedAt   int64         `json:"checkedAt"`
	MainVersion string        `json:"mainVersion,omitempty"`
	IDEVersion  string        `json:"ideVersion,omitempty"`
	OKCount     int           `json:"okCount"`
	WarnCount   int           `json:"warnCount"`
	ErrorCount  int           `json:"errorCount"`
	Checks      []CheckResult `json:"checks"`
}

// FixReport summarizes automated repairs executed by FixSafe.
type FixReport struct {
	Fixed   []string `json:"fixed,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	Errors  []string `json:"errors,omitempty"`
}

func localizeAuthState(state string) string {
	switch state {
	case "ok":
		return "正常"
	case "missing":
		return "未登录"
	case "expired":
		return "已过期"
	case "no_refresh_token":
		return "缺少刷新令牌"
	case "keychain_managed":
		return "系统钥匙串托管"
	default:
		if state == "" {
			return "未知"
		}
		return state
	}
}

// describeMissingCDP detects running Antigravity instances that lack an active DevToolsActivePort
// when CDP features (window HUD or Chinese localization) are enabled.
func describeMissingCDP(cfg config.Config, instList []instances.Instance, cdpTargets []cdp.TargetStatus, hasApp bool, isDarwin bool) (missingIDs []string, note string) {
	if !cfg.CDP.Enabled || (!cfg.CDP.WindowHUD && !cfg.CDP.ZhInject) {
		return nil, ""
	}
	var mainMissing []string
	var profileMissing []string
	for _, inst := range instList {
		if !inst.Running || inst.CDPPort > 0 {
			continue
		}
		missingIDs = append(missingIDs, inst.ID)
		if inst.Kind == instances.KindMain || inst.Kind == instances.KindIDE {
			mainMissing = append(mainMissing, inst.ID)
		} else {
			profileMissing = append(profileMissing, inst.ID)
		}
	}
	if len(missingIDs) > 0 {
		var hints []string
		if len(mainMissing) > 0 {
			if isDarwin {
				hints = append(hints, "官方客户端请退出 (⌘Q) 后通过 `agymate launch` 或 ~/Applications/Antigravity (AgyMate).app 启动")
			} else {
				hints = append(hints, "官方客户端请退出后通过 `agymate launch` 启动")
			}
		}
		if len(profileMissing) > 0 {
			hints = append(hints, fmt.Sprintf("隔离实例 (%s) 重启后将自动附加 --remote-debugging-port=0", strings.Join(profileMissing, ", ")))
		}
		return missingIDs, fmt.Sprintf(" | 未开 CDP 端口的运行中实例: %s（%s）", strings.Join(missingIDs, ", "), strings.Join(hints, "；"))
	}
	if len(cdpTargets) == 0 && hasApp {
		if isDarwin {
			return nil, " | Antigravity 2.33+ 已关闭默认 CDP 端口，需通过 `agymate launch`（或 ~/Applications/Antigravity (AgyMate).app）启动官方客户端以启用右上角悬浮窗与中文汉化，亦可直接使用原生插件 MCP App"
		}
		return nil, " | Antigravity 2.33+ 需通过 `agymate launch` 启动以开启浮窗与中文汉化"
	}
	return nil, ""
}

func formatBriefList(items []string, limit int) string {
	if len(items) == 0 {
		return ""
	}
	if limit <= 0 || len(items) <= limit {
		return strings.Join(items, ",")
	}
	return fmt.Sprintf("%s等%d项", strings.Join(items[:limit], ","), len(items))
}

func needsDevSyncUpgrade(inst instances.Instance) bool {
	policy := strings.ToLower(strings.TrimSpace(inst.SymlinkPolicy))
	if policy == instances.SymlinkPolicyNone {
		return false
	}
	if policy == instances.SymlinkPolicyMinimal {
		return true
	}
	return inst.EnvDriftCount > 0 || len(inst.MissingDevSymlinks) > 0 || len(inst.ShadowedDevDirs) > 0 || inst.ShellBridgeMissing
}

func buildProfileDevSyncCheck(profiles []instances.Instance) CheckResult {
	c := CheckResult{
		ID:        "profile_dev_sync",
		Title:     "隔离实例开发环境同步",
		FixAction: "heal_profiles",
	}
	if len(profiles) == 0 {
		c.Status = "ok"
		c.Summary = "暂无隔离实例"
		return c
	}

	var legacyMinimal []string
	var missingProfiles []string
	var shadowedProfiles []string
	var missingShellBridge []string
	var genericDrift []string
	affected := 0
	totalMissing := 0
	totalShadowed := 0

	for _, inst := range profiles {
		policy := strings.ToLower(strings.TrimSpace(inst.SymlinkPolicy))
		if policy == instances.SymlinkPolicyNone {
			continue
		}
		isAffected := false
		if policy == instances.SymlinkPolicyMinimal {
			legacyMinimal = append(legacyMinimal, inst.ID)
			isAffected = true
		}
		if len(inst.MissingDevSymlinks) > 0 {
			totalMissing += len(inst.MissingDevSymlinks)
			missingProfiles = append(missingProfiles, fmt.Sprintf("%s(%d:%s)", inst.ID, len(inst.MissingDevSymlinks), formatBriefList(inst.MissingDevSymlinks, 3)))
			isAffected = true
		}
		if len(inst.ShadowedDevDirs) > 0 {
			totalShadowed += len(inst.ShadowedDevDirs)
			shadowedProfiles = append(shadowedProfiles, fmt.Sprintf("%s(%d:%s)", inst.ID, len(inst.ShadowedDevDirs), formatBriefList(inst.ShadowedDevDirs, 3)))
			isAffected = true
		}
		if inst.ShellBridgeMissing {
			missingShellBridge = append(missingShellBridge, inst.ID)
			isAffected = true
		}
		if !isAffected && inst.EnvDriftCount > 0 {
			genericDrift = append(genericDrift, fmt.Sprintf("%s(%d)", inst.ID, inst.EnvDriftCount))
			isAffected = true
		}
		if isAffected {
			affected++
		}
	}

	if affected == 0 {
		c.Status = "ok"
		c.Summary = fmt.Sprintf("全部 %d 个隔离实例开发工具链、Shell HOME 桥接与环境变量同步完好", len(profiles))
		c.Detail = "已核验开发目录软链、Shell HOME 宿主桥接与隔离边界（严守 Library/Keychains 与 .gemini 隔离）"
		return c
	}

	c.Status = "warn"
	c.Fixable = true
	var summaryParts []string
	if len(legacyMinimal) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("旧 minimal 策略 %d 个", len(legacyMinimal)))
	}
	if totalMissing > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("缺失开发软链 %d 项", totalMissing))
	}
	if totalShadowed > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("孤立实目录 %d 项", totalShadowed))
	}
	if len(missingShellBridge) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("缺少 Shell HOME 桥接 %d 个", len(missingShellBridge)))
	}
	if len(summaryParts) == 0 && len(genericDrift) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("环境偏移 %d 个实例", len(genericDrift)))
	}
	c.Summary = fmt.Sprintf("%d/%d 个隔离实例开发环境待同步（%s）", affected, len(profiles), strings.Join(summaryParts, "，"))

	var detailParts []string
	if len(legacyMinimal) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("旧策略(minimal): [%s]", strings.Join(legacyMinimal, ", ")))
	}
	if len(missingProfiles) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("缺失软链: [%s]", strings.Join(missingProfiles, ", ")))
	}
	if len(shadowedProfiles) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("孤立实目录: [%s]", strings.Join(shadowedProfiles, ", ")))
	}
	if len(missingShellBridge) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("缺少 Shell HOME 桥接（终端与命令无法访问宿主钥匙串与 ~/Library）: [%s]", strings.Join(missingShellBridge, ", ")))
	}
	if len(genericDrift) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("环境偏移: [%s]", strings.Join(genericDrift, ", ")))
	}
	detailParts = append(detailParts, "运行 `agymate doctor --fix` 或 `agymate profile heal --all --upgrade-links` 一键安全升级并原子备份迁移")
	c.Detail = strings.Join(detailParts, " · ")
	return c
}

// buildProfileVersionCheck reports isolated sandboxes whose recorded client version lags the
// installed Antigravity bundle (stopped profiles need a cache-purge sync before relaunch), and
// running windows that still execute the pre-update binary (they need a graceful restart).
// It returns ok=false on platforms where the bundle version cannot be read.
func buildProfileVersionCheck(profiles []instances.Instance, installed string) (CheckResult, bool) {
	c := CheckResult{
		ID:        "profile_app_version",
		Title:     "隔离实例客户端版本",
		FixAction: "heal_profiles",
	}
	installed = strings.TrimSpace(installed)
	if installed == "" {
		return c, false
	}

	var stale, running []string
	for _, inst := range profiles {
		switch {
		case inst.RuntimeStale:
			running = append(running, inst.ID)
		case inst.VersionStale:
			stale = append(stale, inst.ID)
		}
	}
	if len(stale) == 0 && len(running) == 0 {
		c.Status = "ok"
		c.Summary = fmt.Sprintf("全部 %d 个隔离实例已对齐 Antigravity %s", len(profiles), installed)
		c.Detail = "已停实例会在启动前自动清理旧版本 Chromium 缓存并记录新版本；运行中窗口与官方客户端同版本"
		return c, true
	}

	c.Status = "warn"
	c.Fixable = len(stale) > 0
	var summaryParts []string
	if len(stale) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 个已停止实例待同步", len(stale)))
	}
	if len(running) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 个运行中窗口仍使用旧版本", len(running)))
	}
	c.Summary = fmt.Sprintf("Antigravity %s · %s", installed, strings.Join(summaryParts, "，"))

	var detailParts []string
	if len(stale) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("待同步（清理旧版本缓存并写入版本号）: [%s]", strings.Join(stale, ", ")))
	}
	if len(running) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("待优雅重启（窗口仍在运行更新前的二进制）: [%s]", strings.Join(running, ", ")))
	}
	detailParts = append(detailParts, "运行 `agymate profile sync` 一键收敛；加 `--restart` 会依次优雅重启运行中窗口")
	c.Detail = strings.Join(detailParts, " · ")
	return c, true
}

func healProfileForFixSafe(cfg config.Config, inst instances.Instance) (fixedMsg string, skippedMsg string, err error) {
	var hrep instances.HealReport
	if needsDevSyncUpgrade(inst) {
		hrep, err = instances.HealProfileWithOptions(cfg, inst.ID, instances.HealOptions{
			Force:           false,
			UpgradePolicy:   instances.SymlinkPolicyFull,
			MigrateShadowed: true,
		})
	} else {
		hrep, err = instances.HealProfile(cfg, inst.ID, false)
	}
	if err != nil {
		return "", "", err
	}

	var parts []string
	if hrep.PolicyUpgraded {
		parts = append(parts, fmt.Sprintf("策略升级 %s→%s", hrep.PolicyBefore, hrep.PolicyAfter))
	}
	if len(hrep.LocksCleaned) > 0 {
		parts = append(parts, fmt.Sprintf("清理锁 %d 项", len(hrep.LocksCleaned)))
	}
	if len(hrep.SymlinksRemoved) > 0 {
		parts = append(parts, fmt.Sprintf("移除软链 %d 项(%s)", len(hrep.SymlinksRemoved), strings.Join(hrep.SymlinksRemoved, ",")))
	}
	if len(hrep.SymlinksRepaired) > 0 {
		parts = append(parts, fmt.Sprintf("补齐/修复软链 %d 项", len(hrep.SymlinksRepaired)))
	}
	if len(hrep.SymlinksMigrated) > 0 {
		m := fmt.Sprintf("迁移实目录 %d 项(%s)", len(hrep.SymlinksMigrated), formatBriefList(hrep.SymlinksMigrated, 4))
		if hrep.BackupDir != "" {
			m += fmt.Sprintf(" [备份:%s]", hrep.BackupDir)
		}
		parts = append(parts, m)
	}
	if len(hrep.ShellBridgeUpdated) > 0 {
		parts = append(parts, fmt.Sprintf("更新 Shell HOME 桥接 %d 项(%s)", len(hrep.ShellBridgeUpdated), strings.Join(hrep.ShellBridgeUpdated, ",")))
	}
	if len(hrep.GeminiSynced) > 0 {
		parts = append(parts, fmt.Sprintf("同步 .gemini 共享配置 %d 项", len(hrep.GeminiSynced)))
	}
	if len(hrep.CachesPurged) > 0 {
		parts = append(parts, fmt.Sprintf("清理缓存 %d 项", len(hrep.CachesPurged)))
	}
	if hrep.VersionChanged {
		parts = append(parts, fmt.Sprintf("版本 %s→%s", hrep.OldVersion, hrep.NewVersion))
	}
	if hrep.UpdaterSuppressed {
		parts = append(parts, "抑制自动更新")
	}

	if hrep.SkippedRunning {
		if len(parts) > 0 || hrep.NeedsRestart {
			suffix := "（运行中已跳过锁与缓存清理"
			if len(hrep.SymlinksRemoved) > 0 {
				suffix += "，若此前串号请重启该实例生效"
			}
			if hrep.NeedsRestart {
				suffix += fmt.Sprintf("，客户端已更新到 %s，请优雅重启该窗口以加载新版本", hrep.AppVersion)
			}
			suffix += "）"
			return fmt.Sprintf("%s: %s%s", inst.ID, strings.Join(parts, " / "), suffix), "", nil
		}
		return "", inst.ID + "（运行中）", nil
	}
	if len(parts) > 0 {
		return fmt.Sprintf("%s: %s", inst.ID, strings.Join(parts, " / ")), "", nil
	}
	return "", "", nil
}
