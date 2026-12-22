//go:build darwin

package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

const (
	mainBundleID       = "com.google.antigravity"
	canonicalCLICodeID = "io.agymate.cli"
	lsregister         = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Support/lsregister"
	doctorCmdTimeout   = 5 * time.Second
	lsregisterTimeout  = 10 * time.Second
)

var (
	mdatRe             = regexp.MustCompile(`"mdat"<timedate>=0x[0-9A-Fa-f]+\s+"([^"]+)"`)
	safeSchemeOrBundle = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	mainKeychainQuery  = queryMainKeychainMetadata
	cliCodesignInspect = inspectCLICodesign
	cliCodesignVerify  = verifyCLICodesign
)

type codesignInfo struct {
	Identifier     string
	Signature      string
	TeamIdentifier string
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func inspectCLICodesign(binPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codesign", "-dv", binPath).CombinedOutput()
	return string(out), err
}

func verifyCLICodesign(binPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codesign", "--verify", "--strict", binPath).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func parseCodesignInfo(raw string) codesignInfo {
	var info codesignInfo
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Identifier":
			info.Identifier = v
		case "Signature":
			info.Signature = v
		case "TeamIdentifier":
			info.TeamIdentifier = v
		}
	}
	return info
}

func buildCLICodesignCheck(binPath string) (CheckResult, bool) {
	if _, err := os.Stat(binPath); err != nil {
		return CheckResult{}, false
	}
	out, err := cliCodesignInspect(binPath)
	c := CheckResult{
		ID:    "cli_codesign",
		Title: "CLI 签名标识与 TCC 稳定性",
	}
	if err != nil {
		c.Status = "warn"
		c.Summary = "未检测到有效的 macOS 代码签名"
		c.Detail = fmt.Sprintf("%s（建议重装或执行 codesign --force --identifier %s --sign - %s）", strings.TrimSpace(out), canonicalCLICodeID, shellSingleQuote(binPath))
		return c, true
	}
	if verr := cliCodesignVerify(binPath); verr != nil {
		c.Status = "warn"
		c.Summary = "macOS 代码签名完整性校验未通过"
		c.Detail = fmt.Sprintf("%v（建议重装或执行 codesign --force --identifier %s --sign - %s）", verr, canonicalCLICodeID, shellSingleQuote(binPath))
		return c, true
	}
	info := parseCodesignInfo(out)
	switch {
	case strings.HasPrefix(info.Identifier, ".agymate"):
		c.Status = "warn"
		c.Summary = fmt.Sprintf("检测到临时签名标识 %q（易导致 macOS TCC 授权失配）", info.Identifier)
		c.Detail = fmt.Sprintf("路径: %s · 请重新执行 make install-app 或 scripts/install.sh 以固定 Identifier 为 %s", binPath, canonicalCLICodeID)
	case info.Identifier == "":
		c.Status = "warn"
		c.Summary = "未读取到签名 Identifier"
		c.Detail = fmt.Sprintf("路径: %s", binPath)
	case info.Identifier != canonicalCLICodeID:
		c.Status = "warn"
		c.Summary = fmt.Sprintf("检测到非标准签名标识 %q（期望 %s，可能影响 macOS TCC 授权稳定性）", info.Identifier, canonicalCLICodeID)
		c.Detail = fmt.Sprintf("路径: %s · 建议重新安装或执行 codesign --force --identifier %s --sign - %s", binPath, canonicalCLICodeID, shellSingleQuote(binPath))
	case strings.EqualFold(info.Signature, "adhoc"):
		c.Status = "ok"
		c.Summary = fmt.Sprintf("Identifier %s · ad-hoc 签名", info.Identifier)
		c.Detail = "重新编译会变更 CDHash，如需跨更新保留 TCC 授权，可通过 AGYMATE_CODESIGN_IDENTITY 指定固定签名证书"
	default:
		c.Status = "ok"
		team := info.TeamIdentifier
		if team == "" || team == "not set" {
			team = "local-cert"
		}
		c.Summary = fmt.Sprintf("Identifier %s · 证书签名 (%s)", info.Identifier, team)
		c.Detail = fmt.Sprintf("路径: %s · macOS TCC 授权可跨重编保持稳定", binPath)
	}
	return c, true
}

func envWithHome(base []string, home string) []string {
	home = strings.TrimSpace(home)
	if home == "" {
		return base
	}
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		if strings.HasPrefix(kv, "HOME=") {
			if !replaced {
				out = append(out, "HOME="+home)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, "HOME="+home)
	}
	return out
}

// queryMainKeychainMetadata queries read-only macOS Keychain metadata for the
// official Antigravity client under the real host home (NEVER passes -w).
func queryMainKeychainMetadata(hostHome string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "security", "find-generic-password", "-s", "gemini", "-a", "antigravity")
	if hostHome != "" {
		cmd.Env = envWithHome(os.Environ(), hostHome)
	}
	return cmd.CombinedOutput()
}

func parseLaunchServicesHandlerJSON(raw []byte, scheme string) string {
	var doc struct {
		LSHandlers []struct {
			Scheme  string `json:"LSHandlerURLScheme"`
			RoleAll string `json:"LSHandlerRoleAll"`
			Viewer  string `json:"LSHandlerRoleViewer"`
		} `json:"LSHandlers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	var matched string
	for _, h := range doc.LSHandlers {
		if strings.EqualFold(strings.TrimSpace(h.Scheme), scheme) {
			if id := strings.TrimSpace(h.RoleAll); id != "" {
				matched = id
			} else if id := strings.TrimSpace(h.Viewer); id != "" {
				matched = id
			}
		}
	}
	return matched
}

func getURLHandler(scheme string) string {
	scheme = strings.TrimSpace(scheme)
	if !safeSchemeOrBundle.MatchString(scheme) {
		return ""
	}

	// Fast path: read user-level LaunchServices override via plutil (no CGO required).
	if home := config.HostHomeDir(); home != "" {
		plistPath := filepath.Join(home, "Library", "Preferences", "com.apple.LaunchServices", "com.apple.launchservices.secure.plist")
		pctx, pcancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
		out, err := exec.CommandContext(pctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
		pcancel()
		if err == nil {
			if id := parseLaunchServicesHandlerJSON(out, scheme); id != "" {
				return id
			}
		}
	}

	// Fallback: query modern AppKit NSWorkspace via built-in macOS JXA (zero CGO / Xcode CLT).
	schemeJSON, _ := json.Marshal(scheme + "://agymate-probe")
	script := fmt.Sprintf(
		`ObjC.import("AppKit"); var u = $.NSWorkspace.sharedWorkspace.URLForApplicationToOpenURL($.NSURL.URLWithString(%s)); u ? $.NSBundle.bundleWithURL(u).bundleIdentifier.js : "";`,
		string(schemeJSON),
	)
	octx, ocancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
	defer ocancel()
	if out, err := exec.CommandContext(octx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

func setURLHandler(scheme, bundleID string) error {
	scheme = strings.TrimSpace(scheme)
	bundleID = strings.TrimSpace(bundleID)
	if !safeSchemeOrBundle.MatchString(scheme) || !safeSchemeOrBundle.MatchString(bundleID) {
		return fmt.Errorf("invalid scheme %q or bundleID %q", scheme, bundleID)
	}
	schemeJSON, _ := json.Marshal(scheme)
	bundleJSON, _ := json.Marshal(bundleID)
	script := fmt.Sprintf(
		`ObjC.import("CoreServices"); String($.LSSetDefaultHandlerForURLScheme($(%s), $(%s)));`,
		string(schemeJSON),
		string(bundleJSON),
	)
	ctx, cancel := context.WithTimeout(context.Background(), doctorCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("LSSetDefaultHandlerForURLScheme(%s -> %s) failed: %w (%s)", scheme, bundleID, err, strings.TrimSpace(string(out)))
	}
	codeStr := strings.TrimSpace(string(out))
	if code, perr := strconv.Atoi(codeStr); perr == nil && code != 0 {
		return fmt.Errorf("LSSetDefaultHandlerForURLScheme(%s -> %s) status=%d", scheme, bundleID, code)
	}
	return nil
}

func parseKeychainMdat(output string) string {
	m := mdatRe.FindStringSubmatch(output)
	if len(m) < 2 {
		return ""
	}
	raw := strings.TrimRight(m[1], "\\0")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ts, err := time.Parse("20060102150405Z", raw); err == nil {
		return ts.Local().Format("2006-01-02 15:04:05")
	}
	return raw
}

// RunChecks executes the multi-point local health audit across official Antigravity clients, profiles, and integrations.
func RunChecks(cfg config.Config, instList []instances.Instance, cdpTargets []cdp.TargetStatus) Report {
	mainPath := config.ExpandPath(cfg.Paths.MainAppPath)
	idePath := config.ExpandPath(cfg.Paths.IDEAppPath)
	mainVer := instances.ReadAppBundleVersion(mainPath)
	ideVer := instances.ReadAppBundleVersion(idePath)

	rep := Report{
		CheckedAt:   time.Now().Unix(),
		MainVersion: mainVer,
		IDEVersion:  ideVer,
	}

	var checks []CheckResult
	var profiles []instances.Instance
	for _, inst := range instList {
		if inst.Kind == instances.KindProfile {
			profiles = append(profiles, inst)
		}
	}

	// Execute independent slow probes (LaunchServices, Keychain metadata, Dock platform,
	// CLI codesign, Agent config scan) concurrently to reduce total doctor latency.
	hostHome := config.HostHomeDir()
	var (
		agyScheme     string
		keychainOut   []byte
		keychainErr   error
		dockPlat      dock.PlatformInfo
		cliCodeCheck  CheckResult
		cliCodeOK     bool
		agentCfgCheck CheckResult
		wg            sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		agyScheme = getURLHandler("antigravity")
	}()
	go func() {
		defer wg.Done()
		keychainOut, keychainErr = mainKeychainQuery(hostHome)
	}()
	go func() {
		defer wg.Done()
		dockPlat = dock.ProbePlatform("")
	}()
	go func() {
		defer wg.Done()
		agentCfgCheck = buildAgentConfigCheck(cfg, instList)
	}()
	if hostHome != "" {
		cliPath := config.ResolveCLIBinary(hostHome, "")
		wg.Add(1)
		go func() {
			defer wg.Done()
			cliCodeCheck, cliCodeOK = buildCLICodesignCheck(cliPath)
		}()
	}
	wg.Wait()

	// 1. Official Antigravity app detection
	c1 := CheckResult{
		ID:      "app_version",
		Title:   "Antigravity 官方客户端",
		Fixable: false,
	}
	switch {
	case mainVer == "" && ideVer == "":
		c1.Status = "error"
		c1.Summary = "未检测到官方 Antigravity 客户端"
		c1.Detail = fmt.Sprintf("配置路径: %s", mainPath)
	case mainVer != "":
		c1.Status = "ok"
		c1.Summary = fmt.Sprintf("Antigravity %s", mainVer)
		if ideVer != "" {
			c1.Detail = "Antigravity IDE: " + ideVer
		} else {
			c1.Detail = mainPath
		}
	default:
		c1.Status = "ok"
		c1.Summary = fmt.Sprintf("Antigravity IDE %s", ideVer)
		c1.Detail = idePath
	}
	checks = append(checks, c1)

	// 2. macOS URL Scheme routing (official antigravity:// only)
	c2 := CheckResult{
		ID:        "url_scheme",
		Title:     "URL Scheme OAuth 回调路由",
		FixAction: "fix_url_scheme",
	}
	if strings.EqualFold(agyScheme, mainBundleID) {
		c2.Status = "ok"
		c2.Summary = "antigravity:// 路由正常"
		c2.Detail = fmt.Sprintf("antigravity → %s", agyScheme)
	} else {
		c2.Status = "warn"
		c2.Fixable = true
		c2.Summary = "antigravity:// 协议处理器偏移，可能影响 OAuth 登录回跳"
		shownScheme := agyScheme
		if shownScheme == "" {
			shownScheme = "未绑定"
		}
		c2.Detail = fmt.Sprintf("当前绑定: %s（期望: %s）", shownScheme, mainBundleID)
	}
	checks = append(checks, c2)

	// 3. Read-only macOS Keychain metadata check (NEVER passes -w!)
	// Always query with the real host HOME so running inside an isolated sandbox
	// terminal (HOME=~/.antigravity-profiles/<name>/home) does not produce a false warn.
	c3 := CheckResult{
		ID:      "keychain_main",
		Title:   "默认客户端 Keychain 凭证（只读元数据）",
		Fixable: false,
	}
	if keychainErr == nil {
		mdat := parseKeychainMdat(string(keychainOut))
		c3.Status = "ok"
		if mdat != "" {
			c3.Summary = "Keychain 凭证完好（最近更新: " + mdat + "）"
		} else {
			c3.Summary = "Keychain 凭证项存在（gemini / antigravity）"
		}
		c3.Detail = "仅校验只读元数据（绝不使用 -w 导出密钥），不触碰默认客户端登录态"
	} else {
		c3.Status = "warn"
		c3.Summary = "未在 Keychain 找到 gemini / antigravity 元数据条目"
		c3.Detail = strings.TrimSpace(string(keychainOut))
	}
	checks = append(checks, c3)

	// 4. Isolated profile broken symlinks & sandbox isolation checks
	// (We intentionally do NOT check or rewrite ~/Applications/Antigravity (<name>).app
	//  launcher stubs, since launching from AgyMate directly needs no .app wrapper and
	//  writing into .app bundles triggers macOS App Management TCC blocks.)
	var brokenProfiles []string
	var leakedKeychains []string
	var accountMismatches []string
	for _, inst := range profiles {
		if inst.BrokenSymlinks > 0 {
			if len(inst.BrokenSymlinkNames) > 0 {
				brokenProfiles = append(brokenProfiles, fmt.Sprintf("%s(%d:%s)", inst.ID, inst.BrokenSymlinks, formatBriefList(inst.BrokenSymlinkNames, 5)))
			} else {
				brokenProfiles = append(brokenProfiles, fmt.Sprintf("%s(%d)", inst.ID, inst.BrokenSymlinks))
			}
		}
		if inst.HostKeychainLinked {
			leakedKeychains = append(leakedKeychains, inst.ID)
		}
		if inst.AccountMismatch != "" {
			accountMismatches = append(accountMismatches, fmt.Sprintf("%s(实时:%s / 沙盒:%s)", inst.ID, inst.AccountMismatch, inst.SandboxAccount))
		}
	}
	c4 := CheckResult{
		ID:        "profile_symlinks",
		Title:     "隔离实例符号链接与沙盒隔离",
		FixAction: "heal_profiles",
	}
	switch {
	case len(profiles) == 0:
		c4.Status = "ok"
		c4.Summary = "暂无隔离实例（单实例模式无需沙盒）"
	case len(brokenProfiles) == 0 && len(leakedKeychains) == 0:
		c4.Status = "ok"
		c4.Summary = fmt.Sprintf("已扫描 %d 个隔离实例，0 个损坏符号链接 / 宿主钥匙串软链", len(profiles))
	default:
		c4.Status = "warn"
		c4.Fixable = true
		c4.Summary = fmt.Sprintf("发现异常（损坏链接: %d，共享宿主钥匙串: %d）", len(brokenProfiles), len(leakedKeychains))
		var detailParts []string
		if len(brokenProfiles) > 0 {
			detailParts = append(detailParts, fmt.Sprintf("损坏链接: [%s]", strings.Join(brokenProfiles, ", ")))
		}
		if len(leakedKeychains) > 0 {
			detailParts = append(detailParts, fmt.Sprintf("共享宿主钥匙串（Antigravity >= 2.36 会导致串号）: [%s]", strings.Join(leakedKeychains, ", ")))
		}
		c4.Detail = strings.Join(detailParts, " · ")
	}
	checks = append(checks, c4)
	checks = append(checks, buildProfileDevSyncCheck(profiles))
	if vc, ok := buildProfileVersionCheck(profiles, mainVer); ok {
		checks = append(checks, vc)
	}

	// 5. Isolated profile OAuth refresh_token health & sandbox identity isolation
	var okAuth, badAuth []string
	for _, inst := range profiles {
		if inst.AuthState == "ok" {
			okAuth = append(okAuth, inst.ID)
		} else {
			badAuth = append(badAuth, fmt.Sprintf("%s(%s)", inst.ID, localizeAuthState(inst.AuthState)))
		}
	}
	c5 := CheckResult{
		ID:      "profile_oauth",
		Title:   "隔离实例 OAuth 刷新令牌状态",
		Fixable: false,
	}
	switch {
	case len(profiles) == 0:
		c5.Status = "ok"
		c5.Summary = "暂无隔离实例"
	case len(accountMismatches) > 0:
		c5.Status = "warn"
		if len(leakedKeychains) > 0 {
			c5.Fixable = true
			c5.FixAction = "heal_profiles"
		}
		if len(badAuth) > 0 {
			c5.Summary = fmt.Sprintf("检测到 %d 个隔离实例账号串号，%d 个待登录/缺刷新令牌（请勿在串号窗口内登出）", len(accountMismatches), len(badAuth))
			c5.Detail = fmt.Sprintf("账号串号: %s · 令牌异常: %s · 请先执行安全修复并重启对应隔离实例以切回独立账号",
				strings.Join(accountMismatches, "，"), strings.Join(badAuth, "，"))
		} else {
			c5.Summary = fmt.Sprintf("检测到 %d 个隔离实例账号串号（请勿在串号窗口内登出）", len(accountMismatches))
			c5.Detail = fmt.Sprintf("账号串号: %s · 请先执行安全修复并重启对应隔离实例以切回独立账号",
				strings.Join(accountMismatches, "，"))
		}
	case len(badAuth) == 0:
		c5.Status = "ok"
		c5.Summary = fmt.Sprintf("全部 %d 个隔离实例均持有有效刷新令牌", len(okAuth))
		c5.Detail = "兼容 JSON OAuth 与旧版 JWT 凭据格式"
	default:
		c5.Status = "warn"
		c5.Summary = fmt.Sprintf("%d/%d 个隔离实例待登录授权或缺少刷新令牌", len(badAuth), len(profiles))
		c5.Detail = strings.Join(badAuth, "，")
	}
	checks = append(checks, c5)

	// 6. Hooks + Plugin MCP App + Sidecar (+ built-in Antigravity Chinese localization engine)
	installedHooks, totalHooks, missingHooks := hooks.CheckInstalled(cfg)
	pluginOK, pluginDetail := CheckPlugin()
	sidecarOK, sidecarDetail := CheckSidecar("")
	zhSource, _ := cdp.ResolveZhSource(cfg.CDP.ZhScriptPath)
	zhNeeded := cfg.CDP.Enabled && cfg.CDP.ZhInject
	zhOK := !zhNeeded || cdp.HasBuiltinZhScript() || zhSource != ""

	c6 := CheckResult{
		ID:        "companion_hooks_sidecar",
		Title:     "Hooks · 插件 MCP App · Sidecar",
		FixAction: "install_integrations",
	}
	zhInjectedCount := 0
	hudCount := 0
	for _, t := range cdpTargets {
		if t.ZhInjected {
			zhInjectedCount++
		}
		if t.HUDActive {
			hudCount++
		}
	}
	pluginStatus := "未安装"
	if pluginOK {
		pluginStatus = "已就绪"
	}
	missingCDP, cdpNote := describeMissingCDP(cfg, instList, cdpTargets, mainVer != "" || ideVer != "", true)
	missingSuffix := ""
	if len(missingCDP) > 0 {
		missingSuffix = fmt.Sprintf(" · 未开 CDP: %s", strings.Join(missingCDP, ", "))
	}
	if installedHooks == totalHooks && pluginOK && sidecarOK && zhOK {
		if len(missingCDP) > 0 {
			c6.Status = "warn"
		} else {
			c6.Status = "ok"
		}
		if zhNeeded {
			c6.Summary = fmt.Sprintf("Hooks %d/%d · 插件 MCP App %s · Sidecar 已注册 · CDP 窗口 %d 个（汉化 %d / 浮窗 %d）%s",
				installedHooks, totalHooks, pluginStatus, len(cdpTargets), zhInjectedCount, hudCount, missingSuffix)
			c6.Detail = fmt.Sprintf("插件: %s | Sidecar: %s | 汉化引擎: %s%s", pluginDetail, sidecarDetail, zhSource, cdpNote)
		} else {
			c6.Summary = fmt.Sprintf("Hooks %d/%d · 插件 MCP App %s · Sidecar 已注册 · CDP 窗口 %d 个（浮窗 %d）%s",
				installedHooks, totalHooks, pluginStatus, len(cdpTargets), hudCount, missingSuffix)
			c6.Detail = fmt.Sprintf("插件: %s | Sidecar: %s%s", pluginDetail, sidecarDetail, cdpNote)
		}
	} else {
		c6.Status = "warn"
		c6.Fixable = installedHooks != totalHooks || !sidecarOK || (!pluginOK && hasEmbeddedPluginFS())
		scStatus := "未注册"
		if sidecarOK {
			scStatus = "已注册"
		}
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
		hintSuffix := ""
		if len(hintParts) > 0 {
			hintSuffix = " · " + strings.Join(hintParts, "，")
		}
		if zhNeeded {
			zhStatus := "缺失"
			if zhOK {
				zhStatus = "已就绪"
			}
			c6.Summary = fmt.Sprintf("Hooks %d/%d · 插件 MCP App %s · Sidecar %s · 汉化引擎%s%s",
				installedHooks, totalHooks, pluginStatus, scStatus, zhStatus, missingSuffix)
			c6.Detail = fmt.Sprintf("待补齐 Hooks: %d 处 | 插件: %s | Sidecar: %s | 汉化引擎: %s%s%s", len(missingHooks), pluginDetail, sidecarDetail, zhSource, hintSuffix, cdpNote)
		} else {
			c6.Summary = fmt.Sprintf("Hooks %d/%d · 插件 MCP App %s · Sidecar %s%s",
				installedHooks, totalHooks, pluginStatus, scStatus, missingSuffix)
			c6.Detail = fmt.Sprintf("待补齐 Hooks: %d 处 | 插件: %s | Sidecar: %s%s%s", len(missingHooks), pluginDetail, sidecarDetail, hintSuffix, cdpNote)
		}
	}
	checks = append(checks, c6)

	// 7. Optional native GeminiDock background subagent engine check (when Gemini.app installed or enabled)
	if dockPlat.AppInstalled || cfg.Dock.Enabled {
		eng := dock.NewEngine(dock.EngineConfig{StateDir: cfg.Dock.StateDir})
		poolSum := eng.BuildPoolSummary(time.Now())
		healthSum := eng.HealthSummary()
		alias := dock.ResolveActiveUserAlias()
		c7 := CheckResult{
			ID:    "gemini_dock",
			Title: "Gemini.app 后台子代理 (Pure Go Dock)",
		}
		switch {
		case !dockPlat.Supported:
			c7.Status = "warn"
			c7.Summary = dockPlat.UnsupportedMsg
			c7.Detail = fmt.Sprintf("平台: %s/%s macOS %s", dockPlat.GOOS, dockPlat.GOARCH, dockPlat.MacOSVersion)
		case !dockPlat.AppInstalled:
			c7.Status = "warn"
			c7.Summary = "未安装 /Applications/Gemini.app"
			c7.Detail = "请安装 Google 官方 macOS Gemini 客户端后启用后台任务派发"
		case healthSum.Paused:
			c7.Status = "warn"
			reason := ""
			if healthSum.Pause != nil {
				reason = healthSum.Pause.Reason
			}
			c7.Summary = fmt.Sprintf("已触发连续失败停工熔断（%s）", reason)
			c7.Detail = "排查修复后可在「子代理」页点击恢复派发，或执行 agymate dock resume"
		case !dockPlat.HelperBuilt:
			c7.Status = "warn"
			c7.Summary = "Gemini.app 已就绪，内置辅助功能助手尚未编译"
			if dockPlat.SwiftcPath == "" {
				c7.Detail = "缺少 swiftc，请先运行 xcode-select --install 后执行 agymate dock check"
			} else {
				c7.Detail = "首次执行 agymate dock check 或在面板点击「编译助手」将自动原子编译"
			}
		default:
			c7.Status = "ok"
			runTag := "待唤醒"
			if dockPlat.AppRunning {
				runTag = "运行中"
			}
			acctPart := ""
			if alias != "" {
				acctPart = " · 账号 " + alias
			}
			c7.Summary = fmt.Sprintf("Gemini.app %s%s · 槽位池 %d（空闲 %d / 运行 %d / 保留 %d）",
				runTag, acctPart, poolSum.Total, poolSum.Idle, poolSum.Busy, poolSum.Reserved)
			c7.Detail = fmt.Sprintf("内置助手已就绪: %s · 状态目录: %s", dockPlat.HelperPath, eng.StateDir())
		}
		checks = append(checks, c7)
	}

	// 8. Lightweight read-only CLI codesign stability check
	if cliCodeOK {
		checks = append(checks, cliCodeCheck)
	}

	// 9. Read-only Agent config integrity check (MCP / Hooks / Skills / Rules)
	checks = append(checks, agentCfgCheck)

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
	rep.Checks = checks
	return rep
}

// FixSafe applies non-destructive automated fixes (URL scheme, stopped profile healing, hooks, Sidecar).
// It never touches Main or IDE lifecycles.
func FixSafe(cfg config.Config, cliBin string) FixReport {
	var rep FixReport

	// 1. Repair LaunchServices & official antigravity:// URL Scheme handler only when drifted
	if !strings.EqualFold(getURLHandler("antigravity"), mainBundleID) {
		if _, err := os.Stat(lsregister); err == nil {
			mainPath := config.ExpandPath(cfg.Paths.MainAppPath)
			if mainPath != "" {
				if _, err := os.Stat(mainPath); err == nil {
					lctx, lcancel := context.WithTimeout(context.Background(), lsregisterTimeout)
					_ = exec.CommandContext(lctx, lsregister, "-f", mainPath).Run()
					lcancel()
				}
			}
		}
		if err := setURLHandler("antigravity", mainBundleID); err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		} else {
			rep.Fixed = append(rep.Fixed, "URL Scheme antigravity:// -> "+mainBundleID)
		}
	}

	// 2. Heal isolated profiles safely (never main or ide)
	instList := instances.DiscoverAll(cfg)
	for _, inst := range instList {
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

	// 3. Install non-destructive hooks, embedded plugin (when registered), & Sidecar registration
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
	if scPaths, err := EnsureSidecarForProfiles(cfg, cliBin); err != nil {
		rep.Errors = append(rep.Errors, "注册 Sidecar 失败: "+err.Error())
	} else if len(scPaths) > 0 {
		rep.Fixed = append(rep.Fixed, fmt.Sprintf("已注册 Sidecar（%d 个目标）: %s", len(scPaths), scPaths[0]))
	}
	return rep
}
