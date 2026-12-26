package doctor

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

var (
	updaterDiagnoseFn = func(ctx context.Context, opts updater.Options) updater.Status {
		return updater.Diagnose(ctx, opts)
	}
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.NewCLIBridge("").ToolchainStatus()
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.NewFleetCollector("").Collect(false, 5)
	}
)

func buildAgyUpdaterCheck(cfg config.Config) CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	opts := updater.Options{}
	if p := strings.TrimSpace(config.ExpandPath(cfg.Paths.MainAppPath)); p != "" {
		opts.AppPath = p
	}
	st := updaterDiagnoseFn(ctx, opts)

	c := CheckResult{
		ID:    "agy-updater",
		Title: "Antigravity 更新助手",
	}

	switch {
	case st.State == updater.StateCorruptedPending:
		c.Status = "error"
		c.Summary = "检测到损坏的待安装更新包（校验失败或归档异常）"
		var parts []string
		if st.PendingZipPath != "" {
			parts = append(parts, "缓存包: "+st.PendingZipPath)
		}
		if st.FixCommand != "" {
			parts = append(parts, "修复命令: "+st.FixCommand)
		}
		for _, iss := range st.Issues {
			if iss.Summary != "" {
				parts = append(parts, iss.Summary)
			}
		}
		c.Detail = strings.Join(parts, " · ")

	case st.OwnershipMismatch || st.State == updater.StateBlockedPermissions:
		c.Status = "warn"
		if st.OwnerName != "" && st.CurrentUser != "" {
			c.Summary = fmt.Sprintf("Antigravity.app 属主不匹配（当前属主 %s，运行用户 %s），可能影响自动更新", st.OwnerName, st.CurrentUser)
		} else {
			c.Summary = "Antigravity.app 权限/属主异常，可能影响自动更新"
		}
		var parts []string
		if st.FixCommand != "" {
			parts = append(parts, "修复命令: "+st.FixCommand)
		}
		if st.UpdateAvailable && st.SHA512Valid {
			parts = append(parts, "可直接运行 agymate update-agy --apply")
		}
		c.Detail = strings.Join(parts, " · ")

	case st.PendingExists && st.UpdateAvailable:
		c.Status = "warn"
		if st.InstalledVersion != "" && st.PendingVersion != "" {
			c.Summary = fmt.Sprintf("发现已下载待安装更新 %s → %s", st.InstalledVersion, st.PendingVersion)
		} else if st.PendingVersion != "" {
			c.Summary = fmt.Sprintf("发现已下载待安装更新 %s", st.PendingVersion)
		} else {
			c.Summary = "发现已下载待安装的 Antigravity 更新包"
		}
		c.Detail = "可运行 agymate update-agy --apply 立即执行安全原子更新"

	case !st.Supported:
		c.Status = "ok"
		c.Summary = "当前平台无需 macOS .app 更新诊断"

	case !st.AppExists:
		c.Status = "ok"
		c.Summary = "未安装 Antigravity.app，跳过更新包检查"
		if st.AppPath != "" {
			c.Detail = "检查路径: " + st.AppPath
		}

	default:
		c.Status = "ok"
		if st.InstalledVersion != "" {
			c.Summary = fmt.Sprintf("Antigravity %s 权限与更新状态正常", st.InstalledVersion)
		} else {
			c.Summary = "Antigravity 权限与更新状态正常"
		}
		if st.AppPath != "" {
			c.Detail = st.AppPath
		}
	}
	return c
}

func buildGeminiDockFusionCheck() CheckResult {
	tc := cliToolchainStatusFn()
	snap := fleetCollectFn()

	c := CheckResult{
		ID:    "geminidock-fusion",
		Title: "GeminiDock 工具链与 Guardian 融合",
	}

	g := snap.Guardian
	guardianMode := "unknown"
	guardianRunning := false
	guardianInstalled := false
	approvedCount := 0
	blockedCount := 0
	if g != nil {
		if strings.TrimSpace(g.Mode) != "" {
			guardianMode = strings.TrimSpace(g.Mode)
		}
		guardianRunning = g.Running
		guardianInstalled = g.LaunchAgentInstalled
		approvedCount = g.ApprovedCount
		blockedCount = g.BlockedCount
	}

	if !tc.Installed {
		c.Status = "warn"
		c.Summary = "未检测到 geminidock CLI 工具链"
		c.Detail = fmt.Sprintf("未在 PATH 或 ~/.local/bin 发现 geminidock 命令 · Guardian 运行=%v (模式: %s)", guardianRunning, guardianMode)
		return c
	}

	cmdNames := make([]string, 0, len(tc.Commands))
	for name := range tc.Commands {
		cmdNames = append(cmdNames, name)
	}
	sort.Strings(cmdNames)

	guardianLabel := "未运行"
	if guardianRunning {
		guardianLabel = "运行中"
	} else if !guardianInstalled {
		guardianLabel = "未安装"
	}

	if guardianInstalled && !guardianRunning {
		c.Status = "warn"
		c.Summary = fmt.Sprintf("工具链已就绪 (%d 项) · Guardian 已安装但未运行（模式: %s）", len(cmdNames), guardianMode)
		c.Detail = fmt.Sprintf("目录: %s · 命令: %s · 可运行 agymate fleet guardian 检查或重启", tc.BinDir, strings.Join(cmdNames, ", "))
		return c
	}

	c.Status = "ok"
	c.Summary = fmt.Sprintf("工具链已就绪 (%d 项) · Guardian %s（模式: %s · 24h 审批 %d / 拦截 %d）",
		len(cmdNames), guardianLabel, guardianMode, approvedCount, blockedCount)
	c.Detail = fmt.Sprintf("目录: %s · 命令: %s · 状态目录: %s", tc.BinDir, strings.Join(cmdNames, ", "), snap.StateDir)
	return c
}
