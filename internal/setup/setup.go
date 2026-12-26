// Package setup implements self-contained, idempotent installation, migration,
// and clean uninstallation of AgyMate across macOS, Linux, and Windows.
package setup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/service"
)

// Options controls `agymate setup` behavior.
type Options struct {
	BinPath             string
	DryRun              bool
	Minimal             bool
	NoService           bool
	NoHooks             bool
	NoSidecar           bool
	NoPlugin            bool
	WithMagpie          bool
	NoMagpie            bool
	MagpieDevDir        string
	NoWait              bool
	AntigravityPluginFS fs.FS
	MagpiePluginFS      fs.FS
	HomeDir             string // optional override for testing
}

// UninstallOptions controls `agymate uninstall` behavior.
type UninstallOptions struct {
	DryRun    bool
	PurgeData bool
	NoService bool
	KeepApp   bool
	HomeDir   string // optional override for testing
}

// StepResult records the outcome of one setup or uninstall step.
type StepResult struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Status  string   `json:"status"` // ok | skipped | dry_run | warn | error
	Summary string   `json:"summary"`
	Paths   []string `json:"paths,omitempty"`
}

// Report aggregates all step results from Run or Uninstall.
type Report struct {
	OK         bool         `json:"ok"`
	DryRun     bool         `json:"dryRun,omitempty"`
	BinPath    string       `json:"binPath,omitempty"`
	ListenAddr string       `json:"listenAddr,omitempty"`
	Steps      []StepResult `json:"steps"`
}

func resolveHome(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override), nil
	}
	if home := strings.TrimSpace(config.HostHomeDir()); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

type envIsolation struct {
	homeIsolated    bool
	dataEnvIsolated bool
	reason          string
}

func (e envIsolation) any() bool {
	return e.homeIsolated || e.dataEnvIsolated
}

func realUserHome() string {
	u, err := user.Current()
	if err != nil || strings.TrimSpace(u.HomeDir) == "" {
		return ""
	}
	return filepath.Clean(u.HomeDir)
}

func sameResolvedPath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, ea := filepath.EvalSymlinks(ca)
	rb, eb := filepath.EvalSymlinks(cb)
	return ea == nil && eb == nil && ra == rb
}

func isPathWithin(cand, base string) bool {
	if strings.TrimSpace(cand) == "" || strings.TrimSpace(base) == "" {
		return false
	}
	c, b := filepath.Clean(cand), filepath.Clean(base)
	if rc, err := filepath.EvalSymlinks(c); err == nil {
		c = rc
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	rel, err := filepath.Rel(b, c)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func detectEnvIsolation(home, explicitHomeDir string) envIsolation {
	var iso envIsolation
	var reasons []string
	realHome := realUserHome()
	if realHome != "" {
		if strings.TrimSpace(explicitHomeDir) != "" && !sameResolvedPath(explicitHomeDir, realHome) {
			iso.homeIsolated = true
			reasons = append(reasons, "指定自定义 HomeDir")
		} else if envHome := strings.TrimSpace(os.Getenv("HOME")); envHome != "" && !sameResolvedPath(envHome, realHome) {
			iso.homeIsolated = true
			reasons = append(reasons, "HOME 与系统用户主目录不一致")
		} else if strings.TrimSpace(home) != "" && !sameResolvedPath(home, realHome) {
			iso.homeIsolated = true
			reasons = append(reasons, "目标目录与系统用户主目录不一致")
		}
		cfgRoot := filepath.Join(realHome, ".config", "agymate")
		dataRoot := filepath.Join(realHome, ".local", "share", "agymate")
		for _, envKey := range []string{"AGYMATE_CONFIG", "AGYMATE_STATE", "AGYMATE_HUB_TOKEN"} {
			val := strings.TrimSpace(os.Getenv(envKey))
			if val == "" {
				continue
			}
			expanded := config.ExpandPath(val)
			if !isPathWithin(expanded, cfgRoot) && !isPathWithin(expanded, dataRoot) {
				iso.dataEnvIsolated = true
				reasons = append(reasons, envKey+" 指向非默认宿主路径")
				break
			}
		}
	} else if strings.TrimSpace(explicitHomeDir) != "" {
		iso.homeIsolated = true
		reasons = append(reasons, "指定自定义 HomeDir")
	}
	iso.reason = strings.Join(reasons, "，")
	return iso
}

// ResolveCLIBin determines the canonical path of the agymate binary to register
// in background services, hooks, and Sidecar manifests.
func ResolveCLIBin(explicit string) string {
	if p := strings.TrimSpace(explicit); p != "" && !config.IsDesktopAppExecutable(p) {
		if resolved, err := service.ResolveExecutable(p); err == nil && resolved != "" && !config.IsDesktopAppExecutable(resolved) {
			return resolved
		}
		expanded := config.ExpandPath(p)
		if !config.IsDesktopAppExecutable(expanded) {
			return expanded
		}
	}
	return config.ResolveCLIBinary("", "")
}

// Run executes idempotent self-contained setup for AgyMate.
func Run(ctx context.Context, opts Options) Report {
	binPath := ResolveCLIBin(opts.BinPath)
	rep := Report{
		OK:         true,
		DryRun:     opts.DryRun,
		BinPath:    binPath,
		ListenAddr: "127.0.0.1:3778",
	}

	home, err := resolveHome(opts.HomeDir)
	if err != nil {
		rep.OK = false
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "home",
			Title:   "定位用户目录",
			Status:  "error",
			Summary: err.Error(),
		})
		return rep
	}

	// Step 1: Config initialization & smooth migration + hub.token
	iso := detectEnvIsolation(home, opts.HomeDir)
	skipHostComponents := iso.dataEnvIsolated && !iso.homeIsolated
	cfgPath, tokPath, statePath := resolveSetupDataPaths(home, opts.HomeDir)
	cfgStep, listenAddr := stepConfigMigrate(cfgPath, tokPath, opts.DryRun)
	rep.ListenAddr = listenAddr
	rep.Steps = append(rep.Steps, cfgStep)
	if cfgStep.Status == "error" {
		rep.OK = false
		return rep
	}

	cfg, cfgErr := loadConfigFromPath(cfgPath)
	if cfgErr != nil {
		rep.OK = false
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "config_load",
			Title:   "读取配置",
			Status:  "error",
			Summary: fmt.Sprintf("解析 %s 失败: %v", cfgPath, cfgErr),
		})
		return rep
	}
	_ = statePath
	if strings.TrimSpace(cfg.ListenAddr) != "" {
		rep.ListenAddr = normalizeLoopbackAddr(cfg.ListenAddr)
	}

	// Step 2: Background service
	if opts.NoService {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "后台守护服务",
			Status:  "skipped",
			Summary: "已通过 --no-service 跳过",
		})
	} else if iso.any() {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "后台守护服务",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机服务管理器注册", iso.reason),
		})
	} else if opts.DryRun {
		unit := previewServiceUnitPath(home)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "后台守护服务",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将安装并启动后台服务 (%s)", unit),
			Paths:   []string{unit},
		})
	} else {
		msg, serr := service.Install(binPath)
		if serr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "service",
				Title:   "后台守护服务",
				Status:  "warn",
				Summary: fmt.Sprintf("跳过自动托管（可前台运行 `%s serve`）: %v", binPath, serr),
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "service",
				Title:   "后台守护服务",
				Status:  "ok",
				Summary: msg,
			})
		}
	}

	// Step 3: Antigravity lifecycle hooks
	if opts.Minimal || opts.NoHooks {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "hooks",
			Title:   "Antigravity 生命周期 Hooks",
			Status:  "skipped",
			Summary: skipReason(opts.Minimal, "--no-hooks"),
		})
	} else if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "hooks",
			Title:   "Antigravity 生命周期 Hooks",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Hooks 更新", iso.reason),
		})
	} else if opts.DryRun {
		targets := hooks.InstallTargets(cfg)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "hooks",
			Title:   "Antigravity 生命周期 Hooks",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将无损合并写入 %d 个 hooks.json（仅更新 agymate 键）", len(targets)),
			Paths:   targets,
		})
	} else {
		updated, herr := hooks.InstallHooks(cfg, binPath)
		if herr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "hooks",
				Title:   "Antigravity 生命周期 Hooks",
				Status:  "warn",
				Summary: herr.Error(),
				Paths:   updated,
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "hooks",
				Title:   "Antigravity 生命周期 Hooks",
				Status:  "ok",
				Summary: fmt.Sprintf("已无损更新 %d 个 hooks.json", len(updated)),
				Paths:   updated,
			})
		}
	}

	// Step 4: Antigravity Sidecar
	if opts.Minimal || opts.NoSidecar {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "sidecar",
			Title:   "Antigravity 原生 Sidecar",
			Status:  "skipped",
			Summary: skipReason(opts.Minimal, "--no-sidecar"),
		})
	} else if opts.DryRun {
		scTargets := collectSidecarTargets(home, cfg)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "sidecar",
			Title:   "Antigravity 原生 Sidecar",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将注册 %d 个 Sidecar 清单", len(scTargets)),
			Paths:   scTargets,
		})
	} else if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "sidecar",
			Title:   "Antigravity 原生 Sidecar",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Sidecar 注册", iso.reason),
		})
	} else {
		var scPaths []string
		var serr error
		if iso.homeIsolated {
			var errs []string
			for _, h := range collectTargetHomes(home, cfg, false) {
				if p, pErr := doctor.EnsureSidecarIn(h, binPath); pErr != nil {
					errs = append(errs, fmt.Sprintf("%s: %v", h, pErr))
				} else {
					scPaths = append(scPaths, p)
				}
			}
			if len(errs) > 0 {
				serr = fmt.Errorf("%s", strings.Join(errs, "; "))
			}
		} else {
			scPaths, serr = doctor.EnsureSidecarForProfiles(cfg, binPath)
		}
		if serr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "sidecar",
				Title:   "Antigravity 原生 Sidecar",
				Status:  "warn",
				Summary: serr.Error(),
				Paths:   scPaths,
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "sidecar",
				Title:   "Antigravity 原生 Sidecar",
				Status:  "ok",
				Summary: fmt.Sprintf("已注册 %d 个 Sidecar 目标", len(scPaths)),
				Paths:   scPaths,
			})
		}
	}

	// Step 5: Antigravity Native Plugin & MCP App
	if opts.Minimal || opts.NoPlugin {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "Antigravity 原生插件 & MCP App",
			Status:  "skipped",
			Summary: skipReason(opts.Minimal, "--no-plugin"),
		})
	} else if opts.AntigravityPluginFS == nil {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "Antigravity 原生插件 & MCP App",
			Status:  "skipped",
			Summary: "未提供内置插件资源",
		})
	} else if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "Antigravity 原生插件 & MCP App",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机插件安装", iso.reason),
		})
	} else {
		pStep := stepInstallAntigravityPlugin(ctx, home, cfg, binPath, opts.AntigravityPluginFS, opts.DryRun)
		rep.Steps = append(rep.Steps, pStep)
		if pStep.Status == "error" {
			rep.OK = false
		}
	}

	// Step 6: Optional Magpie Page Plugin
	if opts.Minimal || opts.NoMagpie {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "magpie",
			Title:   "Magpie 页面插件（可选）",
			Status:  "skipped",
			Summary: skipReason(opts.Minimal, "--no-magpie"),
		})
	} else if iso.any() {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "magpie",
			Title:   "Magpie 页面插件（可选）",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Magpie 插件操作", iso.reason),
		})
	} else {
		mStep := stepInstallMagpiePlugin(ctx, home, opts.MagpiePluginFS, opts.WithMagpie, opts.MagpieDevDir, opts.DryRun)
		rep.Steps = append(rep.Steps, mStep)
	}

	// Step 7: Refresh running Language Servers + wait for Hub readiness + sync HUD
	if opts.DryRun || opts.NoWait || iso.any() {
		reason := "预览模式不触发运行时刷新"
		if !opts.DryRun && opts.NoWait {
			reason = "已通过 --no-wait 跳过运行时刷新"
		} else if !opts.DryRun && iso.any() {
			reason = fmt.Sprintf("检测到隔离环境（%s），跳过宿主机运行时刷新", iso.reason)
		}
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "runtime",
			Title:   "刷新运行态 MCP App 与本地 Hub",
			Status:  "skipped",
			Summary: reason,
		})
	} else {
		rStep := stepRefreshRuntime(ctx, home, cfg, rep.ListenAddr)
		rep.Steps = append(rep.Steps, rStep)
	}

	return rep
}

// Uninstall cleanly removes background services, Hooks, Sidecars, and plugins installed by AgyMate.
func Uninstall(ctx context.Context, opts UninstallOptions) Report {
	if ctx == nil {
		ctx = context.Background()
	}
	rep := Report{
		OK:     true,
		DryRun: opts.DryRun,
	}

	home, err := resolveHome(opts.HomeDir)
	if err != nil {
		rep.OK = false
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "home",
			Title:   "定位用户目录",
			Status:  "error",
			Summary: err.Error(),
		})
		return rep
	}

	iso := detectEnvIsolation(home, opts.HomeDir)
	skipHostComponents := iso.dataEnvIsolated && !iso.homeIsolated
	cfgPath, tokPath, statePath := resolveSetupDataPaths(home, opts.HomeDir)
	cfg, cfgErr := loadConfigFromPath(cfgPath)
	if cfgErr != nil {
		cfg = config.DefaultConfig()
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "config_load",
			Title:   "读取配置",
			Status:  "warn",
			Summary: fmt.Sprintf("解析 %s 失败（按默认路径继续卸载）: %v", cfgPath, cfgErr),
		})
	}

	// 1. Background service
	if opts.NoService {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "停止并移除后台守护服务",
			Status:  "skipped",
			Summary: "已通过 --no-service 跳过",
		})
	} else if iso.any() {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "停止并移除后台守护服务",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机服务管理器卸载", iso.reason),
		})
	} else if opts.DryRun {
		unit := previewServiceUnitPath(home)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "service",
			Title:   "停止并移除后台守护服务",
			Status:  "dry_run",
			Summary: "将卸载后台服务: " + unit,
			Paths:   []string{unit},
		})
	} else {
		msg, serr := service.Uninstall()
		if serr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "service",
				Title:   "停止并移除后台守护服务",
				Status:  "warn",
				Summary: serr.Error(),
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "service",
				Title:   "停止并移除后台守护服务",
				Status:  "ok",
				Summary: msg,
			})
		}
	}

	// 1b. Desktop app, launchers and logs
	if opts.KeepApp {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "desktop",
			Title:   "移除 AgyMate 桌面应用、启动器与日志",
			Status:  "skipped",
			Summary: "已通过 --keep-app 保留桌面应用与启动器",
		})
	} else {
		targets := desktopCleanupTargets(home)
		if len(targets) == 0 {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "desktop",
				Title:   "移除 AgyMate 桌面应用、启动器与日志",
				Status:  "skipped",
				Summary: "未发现 AgyMate 桌面应用、启动器或日志",
			})
		} else if opts.DryRun {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "desktop",
				Title:   "移除 AgyMate 桌面应用、启动器与日志",
				Status:  "dry_run",
				Summary: fmt.Sprintf("将安全移除 %d 处桌面应用/启动器/日志", len(targets)),
				Paths:   targets,
			})
		} else {
			var removed, failed []string
			for _, target := range targets {
				if err := os.RemoveAll(target); err != nil {
					failed = append(failed, fmt.Sprintf("%s: %v", target, err))
					continue
				}
				removed = append(removed, target)
			}
			status := "ok"
			summary := fmt.Sprintf("已移除 %d 处桌面应用/启动器/日志", len(removed))
			if len(failed) > 0 {
				status = "warn"
				summary = fmt.Sprintf("已移除 %d 处，%d 处失败: %s", len(removed), len(failed), strings.Join(failed, "; "))
			}
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "desktop",
				Title:   "移除 AgyMate 桌面应用、启动器与日志",
				Status:  status,
				Summary: summary,
				Paths:   removed,
			})
		}
	}

	// 2. Non-destructive Hooks cleanup
	if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "hooks",
			Title:   "无损清理 Antigravity Hooks",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Hooks 清理", iso.reason),
		})
	} else if opts.DryRun {
		targets := hooks.InstallTargets(cfg)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "hooks",
			Title:   "无损清理 Antigravity Hooks",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将从 %d 个 hooks.json 中仅移除 agymate 键", len(targets)),
			Paths:   targets,
		})
	} else {
		cleaned, herr := hooks.UninstallHooks(cfg)
		if herr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "hooks",
				Title:   "无损清理 Antigravity Hooks",
				Status:  "warn",
				Summary: herr.Error(),
				Paths:   cleaned,
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "hooks",
				Title:   "无损清理 Antigravity Hooks",
				Status:  "ok",
				Summary: fmt.Sprintf("已无损清理 %d 个 hooks.json（保留其余 Hooks）", len(cleaned)),
				Paths:   cleaned,
			})
		}
	}

	// 3. Remove Sidecar registrations
	if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "sidecar",
			Title:   "移除 Antigravity Sidecar",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Sidecar 移除", iso.reason),
		})
	} else if opts.DryRun {
		targets := collectSidecarTargets(home, cfg)
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "sidecar",
			Title:   "移除 Antigravity Sidecar",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将移除 %d 处 Sidecar 注册", len(targets)),
			Paths:   targets,
		})
	} else {
		var removed []string
		var serr error
		if iso.homeIsolated {
			var errs []string
			for _, scFile := range collectSidecarTargets(home, cfg) {
				scDir := filepath.Dir(scFile)
				if _, statErr := os.Stat(scDir); statErr != nil {
					if os.IsNotExist(statErr) {
						continue
					}
					errs = append(errs, fmt.Sprintf("%s: %v", scDir, statErr))
					continue
				}
				if rmErr := os.RemoveAll(scDir); rmErr != nil {
					errs = append(errs, fmt.Sprintf("%s: %v", scDir, rmErr))
					continue
				}
				removed = append(removed, scDir)
			}
			if len(errs) > 0 {
				serr = fmt.Errorf("%s", strings.Join(errs, "; "))
			}
		} else {
			removed, serr = doctor.RemoveSidecarForProfiles(cfg)
		}
		if serr != nil {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "sidecar",
				Title:   "移除 Antigravity Sidecar",
				Status:  "warn",
				Summary: serr.Error(),
				Paths:   removed,
			})
		} else {
			rep.Steps = append(rep.Steps, StepResult{
				ID:      "sidecar",
				Title:   "移除 Antigravity Sidecar",
				Status:  "ok",
				Summary: fmt.Sprintf("已移除 %d 处 Sidecar 目录", len(removed)),
				Paths:   removed,
			})
		}
	}

	// 4. Remove Antigravity Plugin directories
	pluginDirs := collectPluginTargets(home, cfg)
	if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "移除 Antigravity 原生插件",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机插件目录移除", iso.reason),
		})
	} else if opts.DryRun {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "移除 Antigravity 原生插件",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将检查并移除 %d 处插件目录", len(pluginDirs)),
			Paths:   pluginDirs,
		})
	} else {
		var removed []string
		var rmErrs []string
		for _, dir := range pluginDirs {
			if _, err := os.Stat(dir); err == nil {
				if rerr := os.RemoveAll(dir); rerr == nil {
					removed = append(removed, dir)
				} else {
					rmErrs = append(rmErrs, fmt.Sprintf("%s: %v", dir, rerr))
				}
			}
		}
		status := "ok"
		summary := fmt.Sprintf("已移除 %d 处插件目录", len(removed))
		if len(rmErrs) > 0 {
			status = "warn"
			summary = fmt.Sprintf("已移除 %d 处插件目录，%d 处失败: %s", len(removed), len(rmErrs), strings.Join(rmErrs, "; "))
		}
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "plugin",
			Title:   "移除 Antigravity 原生插件",
			Status:  status,
			Summary: summary,
			Paths:   removed,
		})
	}

	// 5. Remove Magpie Page Plugin registration & directory
	magpieDir := filepath.Join(home, ".local", "share", "agymate", "magpie-plugin")
	if skipHostComponents {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "magpie",
			Title:   "移除 Magpie 页面插件",
			Status:  "skipped",
			Summary: fmt.Sprintf("检测到隔离环境（%s），跳过宿主机 Magpie 插件移除", iso.reason),
		})
	} else if opts.DryRun {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "magpie",
			Title:   "移除 Magpie 页面插件",
			Status:  "dry_run",
			Summary: "将尝试反注册并清理 " + magpieDir,
			Paths:   []string{magpieDir},
		})
	} else {
		var magpieErrs []string
		if !iso.any() {
			if magpieBin := findMagpieBinary(); magpieBin != "" {
				if err := runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "rm", magpieDir); err != nil {
					magpieErrs = append(magpieErrs, err.Error())
				}
				if err := runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "rm", "agymate"); err != nil {
					magpieErrs = append(magpieErrs, err.Error())
				}
			}
		}
		if err := os.RemoveAll(magpieDir); err != nil && !os.IsNotExist(err) {
			magpieErrs = append(magpieErrs, fmt.Sprintf("移除 %s 失败: %v", magpieDir, err))
		}
		status := "ok"
		summary := "已清理 Magpie 插件目录与注册项"
		if len(magpieErrs) > 0 {
			status = "warn"
			summary = fmt.Sprintf("已清理 Magpie 插件目录，部分步骤提示: %s", strings.Join(magpieErrs, "; "))
		}
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "magpie",
			Title:   "移除 Magpie 页面插件",
			Status:  status,
			Summary: summary,
			Paths:   []string{magpieDir},
		})
	}

	// 6. Optional data purge (--purge)
	cfgDir := filepath.Dir(cfgPath)
	stateDir := filepath.Dir(statePath)
	purgeTargets := collectPurgeTargets(home, cfgPath, tokPath, statePath)
	if !opts.PurgeData {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "data",
			Title:   "用户配置与历史快照",
			Status:  "skipped",
			Summary: "默认保留用户配置与 14 天配额快照（如需彻底删除请附加 --purge）",
			Paths:   []string{cfgDir, stateDir},
		})
	} else if opts.DryRun {
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "data",
			Title:   "彻底清理配置与数据目录 (--purge)",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将安全删除 %d 处配置/数据目标（仅对名为 agymate 的专用目录递归删除）", len(purgeTargets)),
			Paths:   purgeTargets,
		})
	} else {
		var purged []string
		var purgeErrs []string
		for _, target := range purgeTargets {
			if _, statErr := os.Stat(target); statErr != nil && os.IsNotExist(statErr) {
				continue
			}
			if err := os.RemoveAll(target); err == nil {
				purged = append(purged, target)
			} else {
				purgeErrs = append(purgeErrs, fmt.Sprintf("%s: %v", target, err))
			}
		}
		status := "ok"
		summary := fmt.Sprintf("已清理 %d 个数据目标", len(purged))
		if len(purgeErrs) > 0 {
			status = "warn"
			summary = fmt.Sprintf("已清理 %d 个数据目标，%d 处失败: %s", len(purged), len(purgeErrs), strings.Join(purgeErrs, "; "))
		}
		rep.Steps = append(rep.Steps, StepResult{
			ID:      "data",
			Title:   "彻底清理配置与数据目录 (--purge)",
			Status:  status,
			Summary: summary,
			Paths:   purged,
		})
	}

	return rep
}

func resolveSetupDataPaths(home, overrideHome string) (cfgPath, tokPath, statePath string) {
	customHome := strings.TrimSpace(overrideHome) != "" && filepath.Clean(overrideHome) != filepath.Clean(config.HostHomeDir())
	if env := strings.TrimSpace(os.Getenv("AGYMATE_CONFIG")); env != "" {
		cfgPath = env
	} else if customHome {
		cfgPath = filepath.Join(home, ".config", "agymate", "config.json")
	} else {
		cfgPath = config.ConfigPath()
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_HUB_TOKEN")); env != "" {
		tokPath = env
	} else if customHome {
		tokPath = filepath.Join(filepath.Dir(cfgPath), "hub.token")
	} else {
		tokPath = config.HubTokenPath()
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_STATE")); env != "" {
		statePath = env
	} else if customHome {
		statePath = filepath.Join(home, ".local", "share", "agymate", "state.json")
	} else {
		statePath = config.StatePath()
	}
	return cfgPath, tokPath, statePath
}

func loadConfigFromPath(cfgPath string) (config.Config, error) {
	if filepath.Clean(cfgPath) == filepath.Clean(config.ConfigPath()) {
		return config.Load()
	}
	cfg := config.DefaultConfig()
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// collectPurgeTargets returns dedicated `agymate` parent directories to RemoveAll,
// or individual files when an env override points inside a shared directory like /tmp or ~/.config.
// desktopCleanupTargets returns only fixed AgyMate-owned desktop app, launcher
// and log paths. Launcher bundles are accepted only when their Info.plist carries
// an io.agymate.* bundle id, so unrelated apps are never removed.
func desktopCleanupTargets(home string) []string {
	var out []string
	mainApp := "/Applications/AgyMate.app"
	if _, err := os.Stat(mainApp); err == nil {
		out = append(out, mainApp)
	}
	appsDir := filepath.Join(home, "Applications")
	entries, _ := os.ReadDir(appsDir)
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "Antigravity (") || !strings.HasSuffix(name, ".app") {
			continue
		}
		p := filepath.Join(appsDir, name)
		info, err := os.ReadFile(filepath.Join(p, "Contents", "Info.plist"))
		if err != nil || !strings.Contains(string(info), "io.agymate.") {
			continue
		}
		out = append(out, p)
	}
	logDir := filepath.Join(home, "Library", "Logs", "agymate")
	if _, err := os.Stat(logDir); err == nil {
		out = append(out, logDir)
	}
	launcherLog := filepath.Join(home, "Library", "Logs", "AgyMate-launcher.log")
	if _, err := os.Stat(launcherLog); err == nil {
		out = append(out, launcherLog)
	}
	return out
}

func collectPurgeTargets(home, cfgPath, tokPath, statePath string) []string {
	cleanHome := filepath.Clean(home)
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		c := filepath.Clean(strings.TrimSpace(p))
		if c == "" || c == "." || c == "/" || c == cleanHome || seen[c] {
			return
		}
		seen[c] = true
		out = append(out, c)
	}
	handleFile := func(filePath string, siblingFiles ...string) {
		if strings.TrimSpace(filePath) == "" {
			return
		}
		dir := filepath.Clean(filepath.Dir(filePath))
		if dir != cleanHome && dir != "/" && dir != "." && strings.EqualFold(filepath.Base(dir), "agymate") {
			add(dir)
			return
		}
		add(filePath)
		for _, sib := range siblingFiles {
			if strings.TrimSpace(sib) != "" && filepath.Clean(filepath.Dir(sib)) == dir {
				add(sib)
			}
		}
	}
	handleFile(cfgPath, tokPath, config.PricingPath(), config.ColabAccountsPath())
	handleFile(statePath)
	return out
}

func runCmdWithTimeout(parent context.Context, timeout time.Duration, name string, args ...string) error {
	if parent == nil {
		parent = context.Background()
	}
	cctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, name, args...).CombinedOutput()
	if err != nil {
		if msg := firstLine(string(out)); msg != "" {
			return fmt.Errorf("%s %s: %w (%s)", filepath.Base(name), strings.Join(args, " "), err, msg)
		}
		return fmt.Errorf("%s %s: %w", filepath.Base(name), strings.Join(args, " "), err)
	}
	return nil
}

func stepConfigMigrate(cfgPath, tokPath string, dryRun bool) (StepResult, string) {
	addr := "127.0.0.1:3778"

	if dryRun {
		return StepResult{
			ID:      "config",
			Title:   "配置文件初始化与迁移",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将确保 %s 与 %s 就绪（权限 0600）", cfgPath, tokPath),
			Paths:   []string{cfgPath, tokPath},
		}, addr
	}

	raw, err := os.ReadFile(cfgPath)
	migrated := false
	created := false
	if err != nil {
		if !os.IsNotExist(err) {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "error",
				Summary: err.Error(),
			}, addr
		}
		cfg := config.DefaultConfig()
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "error",
				Summary: err.Error(),
			}, addr
		}
		data, merr := json.MarshalIndent(cfg, "", "  ")
		if merr != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "error",
				Summary: merr.Error(),
			}, addr
		}
		if serr := writeConfigAtomic(cfgPath, append(data, '\n')); serr != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "error",
				Summary: serr.Error(),
			}, addr
		}
		created = true
		addr = normalizeLoopbackAddr(cfg.ListenAddr)
	} else {
		_ = os.Chmod(cfgPath, 0o600)
		var doc map[string]any
		if len(bytes.TrimSpace(raw)) == 0 {
			doc = map[string]any{}
		} else if jerr := json.Unmarshal(raw, &doc); jerr != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "error",
				Summary: fmt.Sprintf("配置文件 %s JSON 解析失败（已拒绝覆盖以保护原数据）: %v", cfgPath, jerr),
				Paths:   []string{cfgPath},
			}, addr
		}
		if doc == nil {
			doc = map[string]any{}
		}
		if rawAddr, ok := doc["listenAddr"].(string); ok && strings.TrimSpace(rawAddr) != "" {
			addr = normalizeLoopbackAddr(rawAddr)
		}
		cdpRaw, hasCDP := doc["cdp"]
		if !hasCDP || cdpRaw == nil {
			doc["cdp"] = map[string]any{"hudPosition": "top-right"}
			migrated = true
		} else if cdpMap, ok := cdpRaw.(map[string]any); ok {
			pos, _ := cdpMap["hudPosition"].(string)
			if strings.TrimSpace(pos) == "" {
				cdpMap["hudPosition"] = "top-right"
				migrated = true
			}
		}
		if migrated {
			out, merr := json.MarshalIndent(doc, "", "  ")
			if merr != nil {
				return StepResult{
					ID:      "config",
					Title:   "配置文件初始化与迁移",
					Status:  "error",
					Summary: fmt.Sprintf("序列化迁移配置失败: %v", merr),
				}, addr
			}
			out = append(out, '\n')
			if werr := writeConfigAtomic(cfgPath, out); werr != nil {
				return StepResult{
					ID:      "config",
					Title:   "配置文件初始化与迁移",
					Status:  "error",
					Summary: fmt.Sprintf("写入迁移配置 %s 失败: %v", cfgPath, werr),
				}, addr
			}
		}
	}

	if filepath.Clean(tokPath) == filepath.Clean(config.HubTokenPath()) {
		if _, terr := config.LoadOrCreateHubToken(); terr != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "warn",
				Summary: fmt.Sprintf("配置已就绪，但生成 hub.token 失败: %v", terr),
				Paths:   []string{cfgPath},
			}, addr
		}
	} else if _, statErr := os.Stat(tokPath); os.IsNotExist(statErr) {
		if err := os.MkdirAll(filepath.Dir(tokPath), 0o700); err != nil {
			return StepResult{
				ID:      "config",
				Title:   "配置文件初始化与迁移",
				Status:  "warn",
				Summary: fmt.Sprintf("配置已就绪，但创建 token 目录失败: %v", err),
				Paths:   []string{cfgPath},
			}, addr
		}
		buf := make([]byte, 32)
		if _, rerr := rand.Read(buf); rerr == nil {
			_ = writeConfigAtomic(tokPath, []byte(hex.EncodeToString(buf)+"\n"))
		}
	}

	summary := "配置无需迁移: " + cfgPath
	if created {
		summary = "已初始化默认配置: " + cfgPath
	} else if migrated {
		summary = fmt.Sprintf("已平滑迁移 %s（补全默认 cdp.hudPosition，其余字段保留）", cfgPath)
	}
	return StepResult{
		ID:      "config",
		Title:   "配置文件初始化与迁移",
		Status:  "ok",
		Summary: summary,
		Paths:   []string{cfgPath, tokPath},
	}, addr
}

func stepInstallAntigravityPlugin(ctx context.Context, home string, cfg config.Config, binPath string, pluginFS fs.FS, dryRun bool) StepResult {
	targets := collectPluginTargets(home, cfg)
	if dryRun {
		return StepResult{
			ID:      "plugin",
			Title:   "Antigravity 原生插件 & MCP App",
			Status:  "dry_run",
			Summary: fmt.Sprintf("将同步安装原生插件至 %d 处目录", len(targets)),
			Paths:   targets,
		}
	}

	var installed []string
	for _, dst := range targets {
		if err := extractPluginTree(pluginFS, dst, binPath, true); err != nil {
			return StepResult{
				ID:      "plugin",
				Title:   "Antigravity 原生插件 & MCP App",
				Status:  "error",
				Summary: fmt.Sprintf("安装插件至 %s 失败: %v", dst, err),
				Paths:   installed,
			}
		}
		installed = append(installed, dst)
	}

	validateNote := ""
	if len(installed) > 0 {
		if agyBin := findAgyBinary(home); agyBin != "" {
			vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			out, err := exec.CommandContext(vctx, agyBin, "plugin", "validate", "--strict", installed[0]).CombinedOutput()
			cancel()
			if err == nil {
				validateNote = " · 已通过 agy plugin validate --strict"
			} else {
				validateNote = fmt.Sprintf(" · agy 校验提示: %s", firstLine(string(out)))
			}
		}
	}

	return StepResult{
		ID:      "plugin",
		Title:   "Antigravity 原生插件 & MCP App",
		Status:  "ok",
		Summary: fmt.Sprintf("已同步安装 %d 处插件目录%s", len(installed), validateNote),
		Paths:   installed,
	}
}

func stepInstallMagpiePlugin(ctx context.Context, home string, magpieFS fs.FS, force bool, devDir string, dryRun bool) StepResult {
	magpieBin := findMagpieBinary()
	if magpieBin == "" && !force && strings.TrimSpace(devDir) == "" {
		return StepResult{
			ID:      "magpie",
			Title:   "Magpie 页面插件（可选）",
			Status:  "skipped",
			Summary: "未检测到 Magpie 客户端（可随时通过 `agymate setup --with-magpie` 单独启用）",
		}
	}

	dst := filepath.Join(home, ".local", "share", "agymate", "magpie-plugin")
	target := dst
	if strings.TrimSpace(devDir) != "" {
		target = config.ExpandPath(strings.TrimSpace(devDir))
	}

	if dryRun {
		return StepResult{
			ID:      "magpie",
			Title:   "Magpie 页面插件（可选）",
			Status:  "dry_run",
			Summary: "将同步并注册 Magpie 页面插件: " + target,
			Paths:   []string{target},
		}
	}

	if strings.TrimSpace(devDir) == "" {
		if magpieFS == nil {
			return StepResult{
				ID:      "magpie",
				Title:   "Magpie 页面插件（可选）",
				Status:  "skipped",
				Summary: "未提供内置 Magpie 插件资源",
			}
		}
		if err := extractPluginTree(magpieFS, dst, "", false); err != nil {
			return StepResult{
				ID:      "magpie",
				Title:   "Magpie 页面插件（可选）",
				Status:  "warn",
				Summary: fmt.Sprintf("释放 Magpie 插件失败: %v", err),
			}
		}
	}

	if magpieBin != "" {
		var errs []string
		if strings.TrimSpace(devDir) != "" {
			_ = runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "rm", dst)
		}
		if err := runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "add", target); err != nil {
			errs = append(errs, err.Error())
		}
		if err := runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "on", target); err != nil {
			if err2 := runCmdWithTimeout(ctx, 10*time.Second, magpieBin, "plugin", "on", "agymate"); err2 != nil {
				errs = append(errs, err.Error())
			}
		}
		if len(errs) > 0 {
			return StepResult{
				ID:      "magpie",
				Title:   "Magpie 页面插件（可选）",
				Status:  "warn",
				Summary: fmt.Sprintf("Magpie 插件注册存在异常: %s", strings.Join(errs, "; ")),
				Paths:   []string{target},
			}
		}
		return StepResult{
			ID:      "magpie",
			Title:   "Magpie 页面插件（可选）",
			Status:  "ok",
			Summary: "已注册并启用 Magpie 页面插件: " + target,
			Paths:   []string{target},
		}
	}
	return StepResult{
		ID:      "magpie",
		Title:   "Magpie 页面插件（可选）",
		Status:  "ok",
		Summary: "已释放插件文件（未检测到 Magpie 可执行文件，跳过自动注册）: " + target,
		Paths:   []string{target},
	}
}

func newSetupLoopbackClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
		},
		Timeout: timeout,
	}
}

func writeConfigAtomic(path string, data []byte) error {
	return config.WriteBytesAtomic(path, data, 0o600)
}

func stepRefreshRuntime(ctx context.Context, home string, cfg config.Config, listenAddr string) StepResult {
	refreshedLS := refreshRunningLanguageServers(ctx, home, cfg)

	hc := newSetupLoopbackClient(1200 * time.Millisecond)
	ready := false
	healthURL := "http://" + listenAddr + "/api/health"
	for i := 0; i < 40 && ctx.Err() == nil; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err == nil {
			resp, rerr := hc.Do(req)
			if rerr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					ready = true
					break
				}
			}
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}

	if !ready {
		return StepResult{
			ID:      "runtime",
			Title:   "刷新运行态 MCP App 与本地 Hub",
			Status:  "warn",
			Summary: fmt.Sprintf("Hub 尚未在 http://%s 响应（已刷新 %d 个 LS）；请运行 `agymate service status` 检查", listenAddr, refreshedLS),
		}
	}

	syncOK := false
	tok := config.LoadHubToken()
	syncClient := newSetupLoopbackClient(5 * time.Second)
	if req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+listenAddr+"/api/cdp/sync", bytes.NewReader([]byte("{}"))); err == nil {
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("X-AgyMate-Token", tok)
		}
		if resp, rerr := syncClient.Do(req); rerr == nil {
			_ = resp.Body.Close()
			syncOK = resp.StatusCode >= 200 && resp.StatusCode < 300
		}
	}

	parts := []string{fmt.Sprintf("Hub 在线 (http://%s)", listenAddr)}
	if refreshedLS > 0 {
		parts = append(parts, fmt.Sprintf("已向 %d 个运行中的 Language Server 刷新 MCP App", refreshedLS))
	}
	if syncOK {
		parts = append(parts, "已触发窗口 HUD 同步")
	}
	return StepResult{
		ID:      "runtime",
		Title:   "刷新运行态 MCP App 与本地 Hub",
		Status:  "ok",
		Summary: strings.Join(parts, " · "),
	}
}

func refreshRunningLanguageServers(ctx context.Context, home string, cfg config.Config) int {
	hc := newSetupLoopbackClient(3 * time.Second)
	seen := make(map[string]bool)
	count := 0

	tryRefresh := func(addr, csrf string) {
		addr = strings.TrimSpace(addr)
		csrf = strings.TrimSpace(csrf)
		if addr == "" || csrf == "" || seen[addr] {
			return
		}
		seen[addr] = true
		u := fmt.Sprintf("http://%s/exa.language_server_pb.LanguageServerService/RefreshMcpServers", addr)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader([]byte(`{"serverName":"agymate_hub"}`)))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-codeium-csrf-token", csrf)
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				count++
			}
		}
	}

	if envAddr, envCSRF := os.Getenv("ANTIGRAVITY_LS_ADDRESS"), os.Getenv("ANTIGRAVITY_CSRF_TOKEN"); envAddr != "" && envCSRF != "" {
		tryRefresh(envAddr, envCSRF)
	}

	patterns := []string{
		filepath.Join(home, ".gemini", "antigravity", "daemon", "hub_*.json"),
		filepath.Join(home, ".gemini", "antigravity-ide", "daemon", "hub_*.json"),
		filepath.Join(home, ".antigravity-profiles", "*", "home", ".gemini", "antigravity", "daemon", "hub_*.json"),
	}
	if customProfiles := strings.TrimSpace(config.ExpandPath(cfg.Paths.ProfilesDir)); customProfiles != "" {
		customPat := filepath.Join(customProfiles, "*", "home", ".gemini", "antigravity", "daemon", "hub_*.json")
		if customPat != patterns[2] {
			patterns = append(patterns, customPat)
		}
	}
	for _, pat := range patterns {
		matches, _ := filepath.Glob(pat)
		for _, path := range matches {
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var d struct {
				PID       int    `json:"pid"`
				HTTPPort  int    `json:"httpPort"`
				CSRFToken string `json:"csrfToken"`
			}
			if json.Unmarshal(raw, &d) != nil || d.PID <= 0 || d.HTTPPort <= 0 || d.CSRFToken == "" {
				continue
			}
			if !instances.IsPIDAlive(d.PID) {
				continue
			}
			tryRefresh(fmt.Sprintf("127.0.0.1:%d", d.HTTPPort), d.CSRFToken)
		}
	}
	return count
}

func extractPluginTree(srcFS fs.FS, dst, binPath string, isAntigravityPlugin bool) error {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".agymate-plugin-*.tmp")
	if err != nil {
		return err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }

	walkErr := fs.WalkDir(srcFS, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(tmp, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, rerr := fs.ReadFile(srcFS, rel)
		if rerr != nil {
			return rerr
		}
		// On Windows, rewrite mcp_config.json to invoke the native agymate binary directly (no bash required).
		if isAntigravityPlugin && runtime.GOOS == "windows" && rel == "mcp_config.json" && strings.TrimSpace(binPath) != "" {
			cfgDoc := map[string]any{
				"mcpServers": map[string]any{
					"hub": map[string]any{
						"command": binPath,
						"args":    []string{"mcp"},
					},
				},
			}
			if b, merr := json.MarshalIndent(cfgDoc, "", "  "); merr == nil {
				data = append(b, '\n')
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o755
		}
		return os.WriteFile(target, data, mode)
	})
	if walkErr != nil {
		cleanup()
		return walkErr
	}

	// Atomic swap with rollback so an interrupted rename never leaves dst missing.
	var backup string
	if _, statErr := os.Stat(dst); statErr == nil {
		backup = fmt.Sprintf("%s.bak-%d", dst, time.Now().UnixNano())
		if err := os.Rename(dst, backup); err != nil {
			cleanup()
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dst)
		}
		cleanup()
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func collectTargetHomes(home string, cfg config.Config, requireGeminiConfig bool) []string {
	homes := []string{home}
	profilesDir := config.ExpandPath(cfg.Paths.ProfilesDir)
	if entries, err := os.ReadDir(profilesDir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			profHome := filepath.Join(profilesDir, ent.Name(), "home")
			checkPath := profHome
			if requireGeminiConfig {
				checkPath = filepath.Join(profHome, ".gemini", "config")
			}
			if st, err := os.Stat(checkPath); err == nil && st.IsDir() {
				homes = append(homes, profHome)
			}
		}
	}
	return homes
}

func collectPluginTargets(home string, cfg config.Config) []string {
	homes := collectTargetHomes(home, cfg, true)
	targets := make([]string, 0, len(homes))
	for _, h := range homes {
		targets = append(targets, doctor.PluginPathIn(h))
	}
	return targets
}

func collectSidecarTargets(home string, cfg config.Config) []string {
	homes := collectTargetHomes(home, cfg, false)
	targets := make([]string, 0, len(homes))
	for _, h := range homes {
		targets = append(targets, doctor.SidecarPathIn(h))
	}
	return targets
}

func previewServiceUnitPath(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return service.LaunchdPlistPath(home)
	case "linux":
		return service.SystemdUnitPath(home)
	default:
		return "manual (`agymate serve`)"
	}
}

func findAgyBinary(home string) string {
	if p, err := exec.LookPath("agy"); err == nil && p != "" {
		return p
	}
	cand := filepath.Join(home, ".local", "bin", "agy")
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	return ""
}

func findMagpieBinary() string {
	if runtime.GOOS == "darwin" {
		const appBin = "/Applications/magpie.app/Contents/MacOS/magpie"
		if st, err := os.Stat(appBin); err == nil && !st.IsDir() {
			return appBin
		}
	}
	if p, err := exec.LookPath("magpie"); err == nil && p != "" {
		return p
	}
	return ""
}

func normalizeLoopbackAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "127.0.0.1:3778"
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	return addr
}

func skipReason(minimal bool, flag string) string {
	if minimal {
		return "精简模式 (--minimal) 已跳过"
	}
	return "已通过 " + flag + " 跳过"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if line, _, ok := strings.Cut(s, "\n"); ok {
		return strings.TrimSpace(line)
	}
	return s
}
