# Changelog

All notable changes to AgyMate are documented in this file.

## [Unreleased]

## [0.18.1] - 2027-01-01

### CDP 悬浮窗 HUD 满血修复 & 彻底消除插件/Skill 冲突
- **彻底修复 Antigravity 窗口右上角 CDP HUD 胶囊与 4-Tab 浮窗**：新增 `crates/agymate-hub/src/hud_builder.rs`，按每个 Antigravity 实例完整组装 `HUDData`（含主窗口/Profile 徽章、真实配额环与燃尽预测、上下文进度环与法医诊断、`t/s` 吐字速度与 TTFT、今日花费/缓存命中/节省金额、多账号切换条、12 周活动热力图以及 `hubUrl` / `hubToken`），并引入启动即推 + 3 秒增量快同步循环。
- **彻底清除冗余的 Antigravity 插件与 Sidecar 冲突**：
  - 删除 `antigravity-plugin/skills/{gemini-app,gswarm}` 重复副本，根治与全局 `~/.agents/skills/` 的重名冲突；
  - `agymate setup` 与 `agymate init` 默认不再安装多余的 Antigravity 插件和老版 Web Sidecar（改由纯 Rust + NSH 原生桌面端 + 窗口内 CDP HUD + Hooks + CLI 承担，仅在显式传 `--with-plugin` / `--with-sidecar` 时启用），并自动清理宿主机及隔离 Profile 下的旧冲突目录；
  - `agymate doctor` / `--fix` 升级为冲突体检：不再催装多余插件/Sidecar，改为检测并一键清理旧冲突目录。

## [0.18.0] - 2027-01-01

### 全栈纯 Rust + Native Shell（`nsh 0.12.0`）彻底重构
- **11 个高内聚 Rust 2024 Workspace Crate**：彻底替换原 Go + Wails v3 + WebView 架构（旧 Go 代码已归档至保护 Tag `archive/go-v0.17.0`），涵盖 `agymate-core`、`agymate-rpc`、`agymate-instances`、`agymate-telemetry`、`agymate-cdp`、`agymate-ops`、`agymate-dock`、`agymate-hub`、`agymate-mcpapp`、`agymate-cli` 与 `agymate-app`。
- **零 QuickJS / 零 WebView 原生桌面端（`agymate-app`）**：基于 Native Shell `0.12.0` 纯 Rust 模式与 AppKit 原生渲染，内置 Tone UI v1.3 Radix Sand 明暗主题、系统托盘（实时彩色菜单栏配额/ETA/费用 + 托盘菜单）、原生应用菜单、7 大完整视图（总览 / 账单 / 会话 / 子代理 / 体检 / 缓存 / 设置）、`⌘K` 命令面板、中英双语实时切换与 `nsh-testing` 无头 UI 集成测试。
- **全量后端与协议契约 100% 兼容**：
  - 严格只读 SQLite（`query_only = ON`）WAL 缓存、零拷贝 Protobuf 线协议解码、FTS5 检索、上下文法医与 `cache_gc`；
  - 默认拒绝读鉴权 + 纯回环 Axum Hub（64 路 SSE 上限 + 全量 `/api/*` 路由 + 内嵌 Sidecar/Web 回退资产）；
  - 三套统一 4 MiB NDJSON MCP Server（`agymate_hub` 10 工具、`agymate-dock` 17 工具、`gemini-shell-mcp` 5 工具）；
  - 跨平台 Dock & Ready-Queue DAG Swarm 引擎（三态下放开关 `auto`/`on`/`off`、15 槽位溢出分流、公平锁、内嵌 8 模块 Swift AX / Windows UIA / CLI / API 后端、失败关闭 Guardian）。
- **构建与发布流水线升级**：更新 [Makefile](Makefile)、[scripts/install.sh](scripts/install.sh)、`.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 为纯 Rust + `nsh package` 交付流水线。

## [0.17.0] - 2026-12-29

### 奥卡姆大瘦身（净减超 12,000 行冗余模块）
- **彻底移除「Colab 云算力工作台」**：删除 `internal/colab/`（7,411 行含嵌入式 Python）、`cmd/agymate/colab_cmd.go`、`internal/hub/handlers_colab.go`、前端算力视图及全部过时配置/通知模板，告别上游脆弱依赖。
- **彻底移除「Ultra 权益与手动打卡页」**：删除 `internal/perks/`（2,115 行）、`cmd/agymate/perks_cmd.go`、`internal/hub/handlers_perks.go`、`frontend/js/colab-perks.js` 及前端权益视图。
- **彻底移除 Dock 低频外围命令**：删除 `internal/dock/nightshift.go`、`internal/dock/research.go`、`cmd/agymate/nightshift_cmd.go` 及对应 MCP/CLI 入口，聚焦核心 `run` / `batch` / `swarm` / `guardian` / `shell-mcp` / `pool` / `fleet` / `gc`（MCP 工具精简至 17 个，前端导航收敛为 4 核心主视图 + 2 运维工具 + 设置，移动端精简为 7 个舒展 Tab）。
- **消除内部重复实现**：`internal/setup/setup.go` 复用 `internal/doctor.ExtractEmbeddedPluginTree`（删除 72 行重复插件树解压代码）。

### 核心体验与跨平台稳定性精雕细琢
- **前端体验降噪**：`子代理` 页在 CLI/Swarm 通道活跃运行时将刺眼红色 TCC 报错横幅降级为克制提示条；`会话` 页在无活跃上下文时自动隐藏空白占位区，让历史检索直达首屏。
- **Windows UIA 真实批检与会话级自动审批**：重写 `winUIAConvStatusBatch` 基于单次 UIA 快照逐会话真实校验 `ConvFound` 与激活态；解除 `StartSessionGuardian` 的 `darwin` 硬编码限制，原生支持 Windows 内置 UIA 会话级自动审批。
- **消除核心状态写盘静默吞错**：`internal/dock` 全部 `SavePool`、`AppendConvLedger`、`writeSwarmState` 统一收口为带操作名与错误详情的告警日志 helper。
- **Hub / MCPApp / CDP / Notify / Hooks 底座加固**：
  - Hub 新增 `maxSSESubscribers = 64` 并发上限（超限 503）、移除 `getFleetCollector` 全局写锁、统一双轨 `steer` 校验；
  - `internal/mcpapp` 复用 `internal/hubclient` 自动获得 401 Token 轮换重试；
  - CDP `ProbeTargetStatus` 升级为 6 并发探活，`hud.js` `convCache` 新增 20 条上限 LRU 淘汰；
  - `internal/notify` 修复自定义 `http.Transport` 连接池泄露并为网络错误 / HTTP 5xx 增加短退避重试；
  - `internal/hooks` 为告警派发引入有界并发信号量与脱敏错误输出，并补全 `UninstallHooks` 离线回归单测。

### 文档与技能全量同步
- 全面同步更新 [README.md](README.md)、[CODEBASE_MAP.md](CODEBASE_MAP.md)、[docs/](docs/README.md) 及 `antigravity-plugin/` 技能文档与 `TestSkillDocCLICommandsMatchCobra` 门禁。

## [0.16.1] - 2026-12-28

### Tone UI v1.3 全面对齐
- **消除 `TONE-MOT-012 (tabs-no-motion)` 切页动效告警**：为侧栏主导航、次导航与移动端 Tab 补齐平滑语义过渡，并为 `.view-panel:not([hidden])` 增加无空间位移的 140ms 纯透明度淡入，同时在 `prefers-reduced-motion: reduce` 与 `[data-tone-motion="instant"]` 模式下严格归零。
- **全端补齐 Tone UI P1-11 双环键盘焦点态**：为全部主/次/移动端导航 Tab 与交互控件补齐 `.tone-focus` 与 `:focus-visible` 双环焦点样式（保留 `forced-colors` 高对比度兜底）。
- **MCP App UI 全面对齐 Tone UI v1.3 G² 超椭圆规范**：为 `mcpapp-ui/src/styles.css` 全部卡片、按钮、Tab、输入框补齐 `corner-shape: superellipse(1.75)`，胶囊徽章补齐 `superellipse(1.06)`，并完善 `:focus-visible` 双环焦点与 `prefers-reduced-motion: reduce` 完整降级（零硬编码色值、`audit --align` 100/100）。
- **移动端总览雷达条对齐打磨**：修复 390px 窄屏下「子代理」卡片内 `进入子代理` 按钮居中悬浮问题，统一与上方推荐切换卡片保持左对齐紧凑排布。

## [0.16.0] - 2026-12-28

### 架构重构与高内聚模块抽离
- **抽出公共 MCP 协议底座 `internal/mcpproto/`**：统一 `agymate_hub`（`internal/mcpapp`）、`agymate dock mcp` 与 `agymate dock shell-mcp` 三套 MCP Server 的 JSON-RPC 2.0 传输层，全量具备 **4 MiB 有界行读取**、线程安全写锁、异步 `tools/call` 与 `notifications/cancelled` 精准取消能力，不再阻塞心跳 `ping`。
- **抽出公共 Hub 客户端 `internal/hubclient/`**：统一本地回环 Transport（绕过系统代理）、`X-AgyMate-Token` 注入与 **401 自动重载轮换 Token 重试**。
- **消除双平台公平锁 162 行重复代码**：将 `internal/dock/lock_unix.go` 与 `lock_windows.go` 公共调度核心抽至 `internal/dock/lock_fair.go`，双平台文件收缩为 33 行 / 50 行极薄系统调用适配层，并清理冗余占位代码。
- **全面拆解全仓 6 大巨型文件（零对外 API 破坏）**：
  - `frontend/app.js`（5,867 行 → 3,402 行，−42%）：新增高内聚模块 `frontend/js/dock-panel.js`、`colab-perks.js`、`settings-views.js`（全前端拆为 8 个零打包子模块），同步扩展 `TestFrontendCrossIIFEScopeAndLoadOrder` 全覆盖门禁；
  - `cmd/agymate/main.go`（1,865 行 → 407 行，−78%）：按命令域拆出 `status_cmd.go`、`profile_cmd.go`、`telemetry_cmd.go`、`cache_cmd.go`；
  - `internal/config/config.go`（1,970 行 → 1,020 行）：独立迁出 `state.go`（`PersistentState` 运行时状态机）；
  - `internal/telemetry/store.go`（2,487 行 → 1,825 行）：独立迁出 `search.go`（会话检索与 CSV 导出）与 `cache_gc.go`（写盘清理与只读热路径隔离）；
  - `internal/instances/paragravity.go`（2,204 行 → 1,327 行）：独立迁出 `account.go`（`state.vscdb`/OAuth 解析）与 `symlinks.go`（沙盒符号链接策略与安全迁移）。

### 中文文档体系全面升级
- 全面升级 [README.md](README.md)、[CODEBASE_MAP.md](CODEBASE_MAP.md)、[docs/architecture.md](docs/architecture.md)（4 幅 Mermaid 架构/安全/MCP/Swarm 图与安全设计专章）、[docs/README.md](docs/README.md) 与 [docs/faq.md](docs/faq.md)。
- 新增简体中文开发者与贡献指南 [docs/development.md](docs/development.md)，覆盖目录规范、新增 CLI/API/前端模块约定、Tone UI 门禁、6 平台交叉编译与发版 SOP。

## [0.15.3] - 2026-12-28

### 体验与 Tone UI 设计系统打磨
- **移动端零溢出修复**：修复 390px 窄屏下 `子代理`（`dock`）视图 `+228px` 横向溢出，补齐控制面头部/工具栏/长批次徽章的响应式换行与单行省略；为移动端顶部导航栏增加边缘渐隐滚动提示并保留在线数指示。
- **单一主 CTA 与关注点分离（Tone UI P0-02 / P0-05）**：侧边栏 `+ 新建实例` 降级为克制次级描边按钮不再抢夺页面焦点；`体检` 页错放的 `+ 实例` 主按钮替换为 `重新体检`；`权益` 与 `算力` 视图卡片内操作按钮统一降级为次级，确保每屏仅 1 个主 CTA。
- **信息层次与卡片减重（Tone UI P0-04）**：消除 `体检` 页 3 层边框套娃；`账单` 洞察条收口为单外框细分隔列表，首屏露出更多趋势图；全面柔化告警/推荐条的左侧粗竖条为 1px 柔和语义边框；双列账号卡片底部基线严格对齐；`权益` 网格去除硬编码数字前缀与第 7 张孤卡拉满整行问题；`子代理` 模型分布条升级明暗高对比配色、双 KPI 墙降重、超长 `swarm-*` 批次 ID 优雅缩写并保留完整 tooltip。
- **缓存页自动扫描与规范空态**：首次切入 `缓存` 视图自动触发轻量扫描，无数据时展示规范空态引导，彻底消灭整屏空白孤表头。
- **英文模式全量补齐**：补齐 `更多模块`、`进入子代理`、`重新体检`、`Gemini · 周配额 · ...`、`槽位空闲 X/Y · 24h N 次 (P%) · 均值 ...` 等动态/静态词条并打通 `recap.js` Canvas 复盘图双语导出，新增 `TestFrontendI18nEnglishCoverage` 零中文残留门禁。

## [0.15.2] - 2026-12-28

### 安全加固
- **Hub 读鉴权改为默认拒绝并收紧跨源 CORS**：`requiresReadAuth` 由白名单式保护改为反向白名单（保护全部 `/api/*`，仅豁免 `/api/health`、`/api/events`、`/api/colab/oauth/callback`），未带有效 `X-AgyMate-Token` / `Bearer` 的跨域 GET 拒绝回写 `Access-Control-Allow-Origin` 并返回 `401`；同步打通受信任 CDP HUD 的 `hubToken` 透传。
- **消除 `APIBackend` 明文 `GEMINI_API_KEY` 落盘风险**：Gemini REST API 改用官方 `x-goog-api-key` 请求头传递密钥，移除 URL `?key=` 参数，并对网络异常错误统一脱敏。
- **修复 Updater 链式相对符号链接 Zip-Slip 绕过**：`ValidateZipSafe` 阻断后续条目穿透已声明符号链接目录，`ExtractZipSafe` 基于 `EvalSymlinks` 实时复检，`extractArchive` 默认统一走 `ExtractZipSafe`。
- **修复隔离环境破坏宿主机边界**：`setup.Uninstall` 在隔离或自定义 `HomeDir` 下不再删除宿主机 `/Applications/AgyMate.app`；Linux `systemd` 四处服务入口补齐 `isHostHomeIsolated` 守卫，`SystemdUnitPath` 在自定义 `HomeDir` 下不再被宿主机 `XDG_CONFIG_HOME` 污染。

### 修复
- **修复 `agymate dock mcp` 的 `batch` 工具假报错**：修正 `case "batch":` 成功分支误返回 `unknown=true` 导致客户端恒收 `-32601 Unknown tool` 的严重 Bug。
- **修复 Windows Guardian Daemon 与子进程树清理**：`RunGuardianDaemon` 检测 `builtin:windows-uia` 时直通 `builtinHelperRunner` 执行 `guardian-loop`（告别无限退避崩溃）；`LaunchAgent` 增补 `darwin` 守卫与 `launchctl` 10s 超时；Windows `shell_mcp` 改用 `taskkill /T /F /PID` 杀整棵进程树，`backend_cli` 统一复用进程组回收与 10MB 有界输出缓冲。
- **修复并发租约覆盖与 Git 锁竞争**：`selectSidebarGCCandidates` 改为纯只读，消除未持 `dispatch.lock` 写盘导致的 Lost Update；`runBatch` 为并发 `createSwarmWorktree` 加互斥锁并新增 `CleanBatchWorktrees`。
- **修正插件技能文档并补齐全量门禁**：清除 `gemini-app` / `gswarm` / `references` 中 6 处不存在的 CLI 参数/子命令，在 `agymate/SKILL.md` 补列 `get_geminidock_fleet`，并将 `TestSkillDocCLICommandsMatchCobra` 扩展覆盖全部 skill 与 `grun`/`gswarm` shim 展开校验。

### 构建与发布
- **根治 `release.yml` macOS runner 排队超时**：收敛 macOS 验证与 `arm64 + amd64` 桌面包构建至单台 `macos-latest` runner 顺序执行并一次性上传，移除未使用的 Bun 安装，新增 `workflow_dispatch` 手动补传入口与 Git Tag 版本对齐校验；`Makefile` 的 `cross-check` 补齐 `windows/arm64` 6 平台全覆盖。

## [0.15.1] - 2026-12-28

### 修复
- **彻底修复前端模块化后的跨 IIFE 作用域缺陷**：统一通过 `window.__agymate`（`NS`）共享 `syncDockNavBadge` 与 `telReqSeq`，并修复全量静态扫描发现的 `workbench.js` 漏解构 `shellQuote` 与 `app.js` 误调 `openColabLoginPicker`（实为 `openColabBindPop`），新增跨模块加载顺序与作用域回归测试 `TestFrontendCrossIIFEScopeAndLoadOrder`。
- **修复 Tone UI `TONE-MOT-004` 无障碍降级动效违规**：在 `prefers-reduced-motion: reduce` 模式下彻底禁用 `.nav-more-chev`、`.status.lift` 及相关交互控件的空间 `transform`/旋转过渡，仅保留瞬切或纯透明度淡入。

### 优化
- **`GET /api/overview` 响应负载大幅瘦身（~175 KB → ~25 KB）**：在 `BuildOverview()` 中对概览内嵌的 `dock` 与 `geminiDockFleet` 快照剥离大体积 `recentTasks`、`pool.slots` 与运行中任务 `prompt` 正文，完整明细继续由 `/api/dock` 与 `/api/geminidock/fleet` 按需提供。
- **合并重复 Dock 体检项并清理历史文案**：将 macOS 上重复的 `gemini_dock` 与 `geminidock-fusion` 检查项统一融合为一条 `AgyMate Dock 子代理与 Guardian`，并清除残留的 `legacy 状态目录` 字样。
- **优化 Dock 槽位池保留窗口与陈旧槽位自动回收**：将默认槽位保留期由 2 小时收敛至 15 分钟（仍支持 `GEMINI_APP_RUN_RESERVE_SEC` 覆盖），新增单挂载目录 `MaxReservedPerMount = 8` 上限并在 `PruneIdlePoolEntries` 中自动释放超限陈旧 `reserved` 槽位。

## [0.15.0] - 2026-12-28

### 新增
- **一条命令开箱向导 `agymate init`**：自动识别操作系统与全机可用执行后端，支持 `--dry-run` / `--json`，一步引导完成 `setup`、`install-shim`、`install-shell-mcp` 与权限校验。
- **Swarm Ready-Queue 动态就绪队列**：拆掉 `RunSwarm` 的 Wave 同步栅栏，前置节点完成即刻拉起后继节点，彻底消灭长尾木桶效应与无关分支连带阻塞。
- **早期失联快检自愈**：派发后超过 60s（`AGYMATE_DOCK_EARLY_LOST_SEC` 可配）无产出且连续失联立即触发自愈重派，不再干等 10 分钟。
- **仓库代码地图 `CODEBASE_MAP.md`**：精炼标注全仓模块边界与入口，加速人类与 AI Agent 首回合一步定位。

### 优化与重构
- **三大巨无霸单文件模块化拆分**：
  - `internal/dock/ax_helper.swift`（10,176 行）→ 拆分为 `internal/dock/axhelper/*.swift` 8 个独立 Swift 模块，`helper_darwin.go` 改为多文件内嵌编译；
  - `frontend/app.js`（8,381 行）→ 瘦身 31% 并抽离 `frontend/js/{utils,charts,recap,modals,workbench}.js` 5 个子模块；
  - `internal/dock/runner.go`（2,609 行）→ 拆分为 `runner.go`、`runner_ops.go`、`runner_precheck.go`、`runner_helpers.go`。
- **奥卡姆剃刀界面与命令分层**：Web 左侧栏由 9 个平级大 Tab 收敛为 4 个核心主视图（总览/账单/会话/子代理）+ 按需折叠扩展组（Tone UI 审计 0 MUST / 0 SHOULD）；`agymate dock --help` 分层隐藏 18 个底层调试子命令（100% 保持兼容，可用 `agymate dock debug` 查看）。
- **发版流水线解耦（`.github/workflows/release.yml`）**：拆分 `verify-linux` 与 `verify-macos`，6 平台纯 Go CLI Release 仅依赖 `verify-linux` 快速出货，不再被 macOS 托管 runner 排队阻塞。
- **彻底清理历史包袱（净删 2,086 行）**：完全移除 `magpie-plugin/` 整套残留、旧 Python GeminiDock 迁移/兼容层、6 个空壳 CLI 兼容参数、`nightshift.go` 私人配方及字节重复的 `README_ZH.md`，并补全 `.gitignore`。

### 修复
- **修复 `autoCommitSwarmWorktree` 在 `.gitignore` 忽略 `.gemini-task` 时的吞错丢代码 P0 Bug**：改为 `git add -A` + `git reset -q HEAD -- .gemini-task .gemini-swarm`，并在 `MergeSwarmRun` 中严格传播快照与提交错误，绝不误删未合入 Worktree。

## [0.14.0] - 2026-12-28

### 新增
- **Windows 原生 UI Automation (UIA) 无障碍驱动**：内置纯 Go Windows UIA 驱动（零外部编译依赖、免 TCC 授权、单二进制进程内直调），支持 `agymate dock check`、`dump --json`（一键导出控件树）、`dispatch`/`followup`/`stop-conv`/`approve-all`/`guardian-loop`，并支持 `~/.config/agymate/win_uia_selectors.json` 免编译热覆盖选择器。
- **Windows 跨进程公平锁、`.cmd` Shim 与本地 MCP 探测**：`lock_windows.go` 升级为基于 `LockFileEx`/`UnlockFileEx` 的跨进程两级优先公平锁与真实 `PIDAlive`；Windows 下 `install-shim` / `install-shell-mcp` 自动生成 `grun.cmd` / `geminidock.cmd` / `gswarm.cmd` / `gemini-shell-mcp.cmd`，自动探测 `%LOCALAPPDATA%\Google\Gemini` 本地 MCP 配置。
- **全平台无头执行后端（`--backend`）**：新增统一 `WorkerBackend` 抽象，支持 `--backend auto|gemini-app|windows-uia|gemini-cli|claude|codex|api`（纯 Go `api` 后端直接复用内置 `shell-mcp` 五大工具闭环，兼容 Gemini REST API 与 OpenAI / Colab GGUF 端点），Linux 与 Windows 无头环境开箱直跑 `gswarm` DAG + Worktree + 原子合码。
- **`shell-mcp` 终端噪音折叠器**：`host_exec` 输出自动剥离 ANSI 控制码、折叠 `\r` 进度条与连续重复日志（完整原文照常落盘 `read_log`、关键报错行完整保护），大幅压缩无效工具 Token。
- **Windows 与全平台中文指南**：新增 `docs/windows-guide.md`，同步更新 `README.md`、`README_ZH.md` 与 `docs/README.md` 三端支持矩阵。

### 修复
- **根治跨 Worktree 同秒并发 `task_id` 碰撞**：为 `createTaskDir` 引入进程内原子序号 + 随机十六进制后缀，消除 `gswarm` 多路同秒并发派发时 `tasks/<id>.json` 互相覆盖导致的误判已完成问题（补齐 16 协程并发唯一性单测）。

## [0.13.0] - 2026-12-28

### 新增
- **全中文顶级开源文档体系与实机截图**：全面重写主 `README.md`（并同步 `README_ZH.md`）为简体中文项目首页，归档保留英文文档 `README_EN.md`，新增中文参考资料导航 `docs/README.md`、系统架构与安全原理文档 `docs/architecture.md`、常见问题与排障速查 `docs/faq.md`，并随仓提供 4 张 1440×900 脱敏真实界面截图（`docs/assets/*.png`）。

### 优化
- **Tone UI v1.3 100/100 全面交互与视觉打磨**：
  - Web 控制台与原生 MCP App 默认语言收敛为简体中文，清除粉彩状态框与字重失衡，浅/深双主题及 4 视口（含 390px 移动端与 404px 侧栏）均达 `100/100`（`0 Error / 0 Warning`、动效 `≤250ms`、`0px` 溢出）。
  - 优化首屏信息密度：合并总览冗余子代理状态条使账号配额环首屏直出，单账号场景直达「复制交接」，健康态更新助手在总览静默隐藏。
  - 修复并强化子代理中枢 `Guardian` 控制面、4 档中文策略切换、`AXObserver` 事件驱动徽章与毫秒级 AX 性能可视化，并为会话/技能检索补齐中文 IME `isComposing` 防误提交。
- **后端热路径与一步自愈体验升级**：升级 `agymate dock check/status/perf/install-shell-mcp/setup` 中文排障提示，缺 Xcode CLT、辅助功能权限、`gemini-shell-mcp` 或父目录授权时直接给出一条命令修复指引；引入任务列表 `mtime+size` 缓存、批次单次索引扫描与有界环形台账读取。

### 修复
- **5 项 P1 安全与健壮性闭环**：
  - **batch / swarm 路径穿越防护**：新增严格 ID 与路径/符号链接包含校验（`ValidateSafeID` / `ResolveContainedPath`），覆盖 `StartBatch`/`ReadBatch`/`WatchBatch`/`CancelBatch`、Swarm 状态/工作树/分支操作与 HTTP/CLI 入口。
  - **ProfilesDir 与实例删除边界校验**：禁止危险目录作为 `profilesDir`，校验实例目录及 `home`/`data` 非符号链接逃逸，强化 `DeleteProfile` 布局标记与 launcher 软链检查。
  - **research 输出与主题文件边界防护**：限制主题文件大小/行数并阻断篡改 `brief.md` 越界写盘。
  - **Guardian fail-closed 闭环**：策略文件损坏、缺省、符号链接或权限过宽时默认降级为 `pause`（禁止自动审批），堵住 `ax_helper` 默认 `managed` 越权路径。
  - **GET 路由只读边界与鉴权收敛**：禁止只读快照刷新时编译 `swiftc` 助手，对 `GET /api/dock|perks|colab/workbench?refresh=1` 强制校验 `X-AgyMate-Token`，收敛批量等待上限与 `launchctl` 超时。

## [0.12.0] - 2026-12-28

### Added
- **Built-in Pure Go `agymate dock shell-mcp` & `install-shell-mcp`**: embedded the complete local host MCP server (`host_exec`, `read_log`, `read_files`, `edit_file`, `rg_search`) directly inside the `agymate` binary with process-group timeout cleanup, smart head/tail output truncation, log containment, atomic multi-edit checks, and `mcp_tool_metrics.jsonl` telemetry. `agymate dock install-shell-mcp` generates a zero-argument wrapper for Gemini.app's Local MCP connector and runs a live stdio handshake smoke test.
- **Bundled `gemini-app` & `gswarm` skills + Bridge Docs**: packaged sanitized, general-purpose `gemini-app` (with full `capabilities.md`, `swarm-playbook.md`, and `troubleshooting.md` references) and `gswarm` skills inside `antigravity-plugin/skills/`, plus `docs/gemini-app-bridge.md` (5-minute setup guide) and `docs/agent-routing-template.md` (drop-in `AGENTS.md` / `CLAUDE.md` compute-routing template).

### Changed
- **Open-source productization & sanitization**: removed machine-specific tool references from `internal/dock/local_mcp.go` profile guidance blocks, enabled auto-detection of `agymate dock shell-mcp` wrappers, replaced personal sandbox names in unit test fixtures with neutral placeholders, and refreshed both English and Chinese READMEs.

## [0.11.0] - 2026-12-28

### Added
- **Cross-instance session library**: paginated `GET /api/sessions` (`offset` / `hasMore`) and token-protected `POST /api/sessions/export` that bundles selected conversations into a redacted ZIP of Markdown files. The Sessions view now supports page selection, batch Markdown/handoff export, per-row handoff copy and incremental "load more".
- **Native Dock concurrency guard & sidebar conversation GC**: enforced the 15-running-task Gemini.app hard concurrency cap across pool/runner/batch/swarm/research, wired sidebar conversation lifecycle GC with ledger tracking and ephemeral mode, and added chunked deletion, single-pass missing scans, partial-failure continuation and stagnant-scroll early-stop.
- **Native Dock performance ledger & diagnostics**: added `task_perf.jsonl` telemetry logging and the `agymate dock perf` diagnostics CLI.
- **Guardian full-auto & event-driven AXObserver daemon**: added explicit full-auto approval mode alongside an event-driven AXObserver daemon, TCC fallback and fast AX scan.

### Changed
- **Dock 100x Gemini.app speed overhaul**: prioritized lock acquisition, capped backup overhead at 45s, added batch prechecks, AXObserver guardian integration and prompt batching.

### Fixed
- **Hub API security hardening**: required local token authentication on `/api/overview` and stopped exposing `HubInfo.CSRFToken` in JSON responses.
- **Automatic `@gemini-shell-mcp` routing**: automatically injected `@gemini-shell-mcp` routing directives into Dock prompts and staged briefs.

## [0.10.0] - 2026-12-26

### Changed
- **0.10.0 hardening & polish**:
  - `listenAddr` now rejects non-loopback bindings at startup and on config PUT.
  - `agymate uninstall` removes `/Applications/AgyMate.app`, `~/Applications` launchers and logs; `--keep-app` preserves them.
  - Hardened MCP App rendering (single-quote escaping, loopback-only hub links) and aligned `open_dashboard` tabs with the shipped UI.
  - Unified Dock naming across the Web UI, MCP tool titles and docs; refreshed README platform matrix, uninstall and first-run notes.
  - CI now verifies `mcpapp-ui` source/dist sync with Bun, cancels superseded PR runs and enforces job timeouts; release verification runs the cross-compile matrix.
  - macOS desktop releases are built for both `arm64` and `amd64`, with optional Developer ID signing and notarization when repository secrets are configured.
- **Native Dock P1 fusion — zero Python control plane**:
  - Embedded the full GeminiDock AX helper and added native `chat` / `media` / `research` / `list` / `gc` / `guardian` / `nightshift` commands.
  - Added `agymate swarm` native DAG scheduler with worktree isolation, dependency waves, state/board, squash merge and rollback.
  - Added `agymate nightshift` native recipes + LaunchAgent scheduler, and `agymate dock guardian` native approve-all/loop/install/mode/policy.
  - `geminidock` / `grun` / `gswarm` shims now route 100% to native AgyMate; Python fallback removed.
  - MCP server grew to 19 tools (chat/media/research/gc/swarm/guardian/nightshift/list).
- **Native Dock P0 fusion (GeminiDock → AgyMate)**:
  - Added native `agymate dock batch/watch/cancel/batches` backed by the in-process Go engine, exposed via Hub `/api/dock/batch*` (with `/api/geminidock/batch*` aliases) and MCP tools `batch` / `watch` / `cancel` / `batches`.
  - `GET /api/geminidock/fleet` now merges native and legacy GeminiDock tasks/batches into one read model with `source: native|legacy` markers.
  - Added `agymate dock migrate-legacy` to import GeminiDock pool/ledger/terminal history into the persistent native state directory.
  - Added `agymate dock install-shim` to route `geminidock`/`grun` to native Dock.

## [0.9.0] - 2026-12-23

### Added
- **Quota Flight-Computer & 1-Click Switch + Handoff (`agymate handoff`)**:
  - Upgraded `EstimateRunway` with adaptive recent-sprint + cycle burn estimation, exposing `minutesUntilEmpty`, `exhaustAtUnix`, `safeBurnPctPerHour`, and `paceRatio` alongside `hoursUntilEmpty`.
  - Enhanced `GET /api/quota/recommend` with burn-runway scoring and `standbyCandidates` (offline profiles whose cached reset window has rolled over to 100%, ready to launch).
  - Added `agymate handoff [--pool auto|gemini|claude] [--copy] [--focus|--launch]` to generate a redacted session handoff prompt, copy it to the clipboard, and focus/launch the healthiest account in one command.
- **Native macOS Menu Bar Superpower Upgrade (`AgyMate.app`)**:
  - Upgraded `AgyMate.app` tray menu with live per-account quota rows (click-to-focus online / click-to-launch offline), dynamic recommended-switch shortcut, 1-click **Copy Latest Handoff**, conditional **Doctor Fix** item when issues exist, and SSE-driven near-real-time tray updates via `/api/events`.
  - Persisted `desktop.menuBarMode` (`quota_eta` | `quota` | `cost` | `off`) in `config.json` with urgent minute-level ETA glance (`G5h 18% · 42m`) and today-cost display.
- **Per-Workspace Efficiency Forensics & Actionable Insights**:
  - Extended `TelemetryReport.ByWorkspace` with `cacheBusts`, `wastedUsd`, `compactedTurns`, `subagentCostUsd`, `efficiencyScore`, and joined `boundInstance`, plus deterministic `TelemetryReport.Insights` and `OverviewPayload.WorkspaceBindings`.
- **Zero-Friction Daily CLI & Native MCP App Parity**:
  - Added `agymate open [view]`, `agymate status --watch [--interval 5s]`, `agymate tokens --workspace / --cwd / --by-workspace`, `agymate search --cwd`, and `agymate export --copy`.
  - Upgraded `agymate_hub` MCP Server (`internal/mcpapp`) with `recommend_quota` and `export_session` (default `redact: true`), `source`/`workspace` filters on `get_tokens`/`search_sessions`, `profile_sync` in `app_action`, `dock`/`colab`/`perks` tabs in `open_dashboard`, and loopback `Proxy: nil` transport.
  - Added `release-macos-app` job in `.github/workflows/release.yml` to build and attach `AgyMate_<ver>_darwin_<arch>.zip` + `.sha256` to GitHub Releases.

### Changed
- **Backend Performance, Concurrency & Security Hardening**:
  - Eliminated subprocess spawning and redundant task-dir scans on `GET /api/overview` (caching `sw_vers`, `swiftc`, `GetGeminiAppPIDs`, single-pass pool summary, and short TTL Dock snapshots).
  - Eliminated 3-second full-history telemetry rescans & `WalkDir` churn in `SyncCDPOnce` (cached deduplicated Gemini CLI records, immutable `*Snapshot` memoization, zero-alloc protobuf wire scanner on cold SQLite scans).
  - Parallelized Connect-RPC sub-calls and independent `doctor.RunChecks` probes; added semantic dirty-checking to `RecordAccountSnapshot` and mtime/TTL caches to instance discovery; enforced loopback `Proxy: nil` on CDP/Colab tunnels, strict loopback/Host/Origin checks on Sidecar proxy, and dial-time SSRF guard on Webhooks.
  - Wired embedded `antigravity-plugin` FS into `doctor.FixSafe` so `agymate doctor --fix` auto-installs/updates missing plugins, synced embedded plugin/hooks/sidecar during `make install-app`, and surfaced `brokenSymlinkNames` in `doctor`.
- **True 100/100 Tone UI v1.3, Zero-Flicker Rendering & Asset Slimming**:
  - Fixed 390px/404px header collision, balanced font weights for `100/100` live Tone inspector, and resolved `TONE-MOT-010` modal Escape timing; moved Accounts above collapsed idle Colab bar, surfaced 15m burn rate & Recommended Switch pill, added keyed DOM patching on SSE ticks, bilingual `⌘K` actions + keyboard shortcuts, streaming-safe `hud.js` + shared Shadow CSS, hidden-tab pause in `zh_inject.js`, and tree-shook `magpie-plugin/page/tone.css`.

### Fixed
- Fixed 4 invalid `agymate dock` CLI examples in `antigravity-plugin/skills/agymate/SKILL.md` (guarded by `TestSkillDocCLICommandsMatchCobra`), removed dead `MenuBarSummary()` in `internal/hub/overview.go`, fixed `SummarizeLatestByCascade` sort key and workspace-filtered `ImageEvent` attribution, and fixed racy "New Profile" tray action in `AgyMate.app`.

## [0.8.0] - 2026-12-20

### Added
- **Unified Ecosystem Capabilities (Strictly ToS-Safe & Read-Only)**:
  - **Gemini CLI Read-Only Billing Aggregation**: Scans `~/.gemini/tmp/**/chats/session-*.json` strictly read-only with mtime/size caching and deduplication, merging `gemini-cli` usage into `agymate tokens --source all|antigravity|gemini-cli` and `/api/telemetry?source=...` (the dashboard source toggle stays hidden when no Gemini CLI logs exist).
  - **Workspace → Instance Bindings**: Added optional `workspaceBindings` in `config.json` with longest path-boundary prefix matching (`agymate profile bind|unbind|bindings`), allowing `agymate launch <workspace>` to route straight to the bound sandbox without touching OS Keychain secrets.
  - **Agent Config Silent-Failure Diagnostics (`agent_config`)**: New read-only `agymate doctor` check validating `mcp_config.json` / `settings.json`, `hooks.json` command executability, `skills/*/SKILL.md` frontmatter, and empty/oversized `GEMINI.md` / `AGENTS.md` without exposing secrets or file contents.
  - **macOS Menu Bar Quota Glance**: `AgyMate.app` tray displays the tightest active quota bucket (e.g. `G5h 62%`) reusing the existing refresh cycle with a toggleable menu item.
  - **Compliant Read-Only Quota Recommendation (`agymate quota --best`)**: Pure read-only recommendation (`GET /api/quota/recommend?pool=auto|gemini|claude`) selecting the healthiest non-mismatched instance with the highest remaining quota. **Explicitly excludes** OAuth reverse-proxy gateways, token pooling, device-fingerprint spoofing, and synthetic wake-up crons to stay fully compliant with Google ToS.

### Changed
- **Extreme Minimalist UI & Tone UI v1.3 Alignment (100/100)**:
  - Slimmed `frontend/tokens.css` (`243.6 KB → 89.3 KB`, **−63.4%**, synced to `magpie-plugin/page/tone.css`) and `internal/cdp/zh_inject.js` (`431.4 KB → 388.6 KB`, **−42.8 KB**).
  - Unified A-wing brand mark across Web UI, SVG/PNG recap export cards, MCP App, Magpie, and Antigravity plugin; collapsed Quick Panel (`404px`) to 4 core tabs; locked font weights to `400/500/600` (`data-tone-font="system"` on Magpie host).
  - Achieved `100/100` (`0E/0W`) across all 4 `tone.mjs verify` viewports, `verify --motion` (`errors=0`, `loaf=0`), and lossless `ZH → EN → ZH` roundtrip switching without mutating user-generated text.
- **Build, CI/Release & Packaging Hardening**:
  - Single-source `VERSION` read from `internal/version/version.go`, new `make version-check`, file-dependency rebuild rules for `internal/mcpapp/dist/app.html`, `ditto` atomic `.app` swap in `make install-app`, POSIX positional-arg safety + CRLF/`*` checksum handling + rate-limit guidance in `scripts/get.sh`, read-only `go mod tidy -diff` and OFL font licenses in `.goreleaser.yaml`, and aligned `ci.yml` / `release.yml` checks (including Darwin `SDK_VER` `CGO_LDFLAGS`).
  - Updated `NOTICE` (`github.com/wailsapp/wails/v3`, MIT), `SECURITY.md` (`gemini_api_key` and `dock` `0600` artifacts), and `CONTRIBUTING.md`.

### Fixed
- **Security, Isolation & Billing Reliability**:
  - Enforced `uuidRe` validation on `ExportConversation` to block path traversal (`400 Bad Request`).
  - Prevented cross-account quota contamination into sandbox `QuotaHistory` when `accountMismatch` is detected.
  - Switched `PUT /api/config` to nested deep merge (enabling partial updates and disabling Colab cleanly), rejected malformed JSON/enum fallbacks, and masked secret output in `agymate config set`.
  - Guarded `uninstall --purge` against deleting shared parent directories and skipped host `launchctl bootout` / `magpie plugin rm` when running with isolated `HOME` / `AGYMATE_CONFIG` / `AGYMATE_STATE`.
  - Hardened Colab `nuke` error reporting, watchdog/cost-guard failure handling, `dock` fair locking & `0700`/`0600` permissions, explicit errors on non-`-` `AGYMATE_CODESIGN_IDENTITY` signing failures (removing `--deep` for real certs), and fixed the midnight boundary bug in `internal/telemetry/store_test.go`.

## [0.7.2] - 2026-12-19

### Changed
- **Single-Source Tone CSS & MCP App Slimming**: Removed duplicate `mcpapp-ui/src/tone.css` (238 KB); `mcpapp-ui/build.mjs` now reads `frontend/tokens.css` directly with brace-aware tree-shaking and minification (CSS **226 KB → 67 KB**, `internal/mcpapp/dist/app.html` **560 KB → 404 KB**, −27.8%).
- **Colab OAuth Callback Brand Refresh**: Replaced the legacy ray SVG and warm-parchment/Newsreader styles in `writeOAuthResultHTML` with the A-wing brand mark and Tone UI Radix Sand light/dark palette.
- **Stable Wails v3 Dependency**: Pinned `github.com/wailsapp/wails/v3` from `v3.2.0-nightly.20261123` to the stable `v3.1.0` release.
- **Much Faster Isolated Tests & Cleaner Darwin Test Output**: Prevented `internal/hub` and `internal/mcpapp` tests from probing host Antigravity processes/SQLite DBs (with `-race`: `internal/hub` **96.4s → 4.0s**, `internal/mcpapp` **49.5s → 1.2s**), and passed `-mmacosx-version-min=<sdk>` via `CGO_LDFLAGS` in Darwin `make test`/`test-race` to eliminate `ld: warning` noise without altering the `13.0` app build target.

## [0.7.1] - 2026-12-19

### Fixed
- **Colab Session Extend & Browser URL Validation**: Bounded `POST /api/colab/sessions/{name}/extend` `addHours` to `(0, 24]` (rejecting `NaN`/`Inf`/oversized values that could overflow `time.Duration`), and validated `http`/`https` schemes in `openURLInBrowser`.
- **IPv6 Loopback `Host` Guard**: Updated `isAllowedHost` to accept `[::1]` and `[::1]:<port>` alongside `127.0.0.1`/`localhost`, matching `isLoopbackOrigin` (with unit tests).
- **Tighter Local File Permissions**: Changed `internal/dock` runtime task briefs, alive markers, results, lock tickets, and lock files from `0644` to `0600`.
- **Minor Reuse & Hygiene**: Reused `defaultNotifyHTTPClient` in `notify.NewClient()`, constructed `dockEngineConfigFromApp` once in `hub.NewServer()`, dynamically read `listenAddr` during `make install-app` health polling, set `MACOSX_DEPLOYMENT_TARGET=13.0` for Darwin `make test`/`test-race`, ignored local `AGENTS.md`, and ran `gofmt`.

### Changed
- **CI Checks**: Added `gofmt -l cmd internal` enforcement on `ubuntu-latest` and a `cmd/agymate-desktop` compile check on `macos-latest`.
- **Documentation**: Documented the `AgyMate.app` macOS desktop companion (`make build-app` / `make install-app`), added `agymate dock` to the English README highlights, and aligned read-only SQLite URI wording (`mode=ro&_pragma=query_only(1)`).

## [0.7.0] - 2026-12-19

### Added
- **macOS Desktop Companion App (`AgyMate.app`)**: Added Wails v3 native macOS desktop companion (`cmd/agymate-desktop`, `internal/gui`) with Regular activation policy (Dock icon, window focus/unminimise), menu bar system tray, and updated A-wing brand mark & icons across Web UI, MCP App, Magpie, and Antigravity plugin.
- **Smooth Antigravity Auto-Update Convergence**: AgyMate now records the installed bundle version and the set of running sandbox windows on every poll. When Antigravity's Squirrel updater replaces `/Applications/Antigravity.app` (which kills every isolated window sharing that bundle), the Hub detects the version bump, automatically heals every stopped sandbox in the background (purges stale Chromium/Electron caches, repairs home symlinks and shell bridges, refreshes `.gemini` shared assets, stamps the new version and re-suppresses the sandbox updater), and exposes the update in `GET /api/overview` (`appVersion`, `pendingRestart`, `versionUpdate`).
- **Post-Update Window Restore & One-Click Sync**: `POST /api/instances/resume` relaunches the windows that were running immediately before the update (with spacing), `POST /api/instances/sync` converges all profiles (`restart=true` gracefully restarts running windows), `POST /api/instances/{id}/restart` handles a single window, and `POST /api/instances/version-ack` dismisses the banner. The dashboard shows a version-update banner with **一键同步 / 同步并重启 / 恢复更新前窗口** actions, and account cards expose `待同步` / `待重启` badges.
- **`agymate profile sync [name...] [--restart]`**: CLI convergence pass with a JSON report, plus a new `客户端版本` column in `agymate profile list` and version hints in `agymate status`.
- **Doctor `profile_app_version` & `profile_dev_sync` Checks**: Flags stopped profiles whose recorded version lags the installed bundle, running windows executing the pre-update binary, and dev toolchain symlink/env drift across isolated profiles.
- **Colab Compute Workbench, Gemini.app Dock & Ultra Perks**: Added Colab workbench (`cmd/agymate/colab_cmd.go`, `internal/colab/`), Pure Go Gemini.app dock/subagent engine (`cmd/agymate/dock_cmd.go`, `internal/dock/`), and Google AI Ultra perks & GCP budget guard (`cmd/agymate/perks_cmd.go`, `internal/perks/`).
- **Sandbox Dev Toolchain Sync & Shell RC Bridge**: Overhauled dev toolchain synchronization, safe migration, host-home detection, and managed shell rc bridge to restore host `HOME` inside isolated terminals while keeping sandbox credentials isolated.

### Changed
- **Tone UI Refresh & Performance Decoupling**: Aligned Web UI (`frontend/`), MCP App (`mcpapp-ui/`), and Magpie plugin surfaces with Tone UI tokens & bundled fonts, decoupled cross-platform builds, and reduced CDP/telemetry polling overhead.

### Fixed
- **Antigravity v2.41+ Unified OAuth Token Discovery**: `ExtractAccountInfo` now prefers `jetski-standalone-oauth-token-unified` when `antigravity-unified-session` is present (and compares modification times otherwise), keeping isolated profile account detection accurate on v2.41+.
- **macOS Sandbox Keychain Prompt Suppression**: Isolated macOS Antigravity launches now pass `--use-mock-keychain` so Chromium/Electron `os_crypt` does not pop macOS keychain dialogs when `~/Library/Keychains` is intentionally omitted.
- **CDP Window Drag & Embedded Browser Filtering**: Prevented `#agymate-overlay-host` from blocking titlebar window dragging (`#1`), and filtered `ScanTargets` to the instance's own Hub HTTP/HTTPS ports (or Antigravity window titles before Hub discovery) so HUD and Chinese localization are not injected into embedded browser pages on unrelated loopback ports (`#2`).
- **Stale `run.pid` PID-Reuse False Positives**: `findProfilePID` no longer accepts a recycled PID merely because its command contains "Antigravity"; it now requires the process command line to still carry that profile's `--user-data-dir`, so a post-update main-window relaunch cannot make a dead sandbox look "running" and block its relaunch.
- **Profile Metadata Backfill**: Healing a profile without `profile.json` (or with an empty `name`/`version`) now writes complete metadata instead of repeatedly reporting a spurious version change.

## [0.6.1] - 2026-12-02

### Fixed
- **Prevent Leaked-Account Cache & HUD Poisoning**: When an isolated sandbox reports a mismatched live RPC account (`accountMismatch`), `reconcileInstanceSnapshot` now skips `RecordAccountSnapshot` entirely instead of writing the foreign account's plan and quota into the sandbox's `state.json` cache. `BuildOverview` and `buildHUDData` also strip leaked plan/quota/model/strip attribution.
- **Keep `SandboxAccount` Clean From `app_storage.json` Fallback**: `discoverProfile` now binds `SandboxAccount` strictly from the sandbox's own OAuth token file rather than falling back to `data/app_storage.json`, preventing brand-new profiles from masking an account leak.
- **Wire Live Account-Mismatch & Removed-Symlink Diagnostics in Doctor**: Activated `accountMismatches` reporting in `profile_oauth` across macOS (`doctor_darwin.go`) and Linux/Windows (`doctor_other.go`), preserved live mismatch state during `GET /api/doctor` and `POST /api/doctor/fix` (bypassing the 60s stale cache after repair), and included `symlinksRemoved` in `FixSafe` reports.
- **Eliminate 15s New-Window HUD Delay**: `SyncCDPOnce` now fast-probes `DevToolsActivePort` on disk with a 120ms loopback TCP liveness check (ignoring stale files from crashed profiles), and post-launch sync runs at 1.5s / 5s so newly opened windows receive the HUD and localization within ~2–3s.

### Added
- **Peer-Level Default-Slot Launch & One-Click "Enable HUD"**: `main` and `ide` can now be launched with `--remote-debugging-port=0` from the Web UI, MCP App, and `POST /api/instances/{id}/launch`, and gracefully restarted to enable the HUD via `RestartMainAppWithCDP` (strictly signaling the target PID with `SIGTERM` without touching other isolated windows) or `agymate launch --restart`. Destructive `/stop`, `/heal`, and `/delete` routes remain strictly protected (`403 Forbidden`) for `main` and `ide`.
- **End-to-End Isolation & HUD Warnings**: Added `账号串号` / `共享钥匙串` / `无浮窗` badges and bilingual (`zh`/`en`) tooltips across the Web Dashboard, MCP App, `agymate status`, and `agymate profile list`, alongside unified peer-level slot labels (`系统默认` / `独立空间`).

## [0.6.0] - 2026-11-29

### Fixed
- **Antigravity 2.36 Isolated-Instance Account Leak (`main` account bleeding into sandboxes)**: Antigravity 2.36 replaced the `SSH_CONNECTION`-based keychain bypass with an active `authstore.keychainAvailable` probe, so an isolated profile that symlinked the host `Library/Keychains` silently authenticated as the main account. `healHomeSymlinks` no longer creates that link and now removes it from existing sandboxes (reported via `symlinksRemoved`); verified on-device that the sandbox falls back to its own `jetski-standalone-oauth-token` once the link is gone. No tokens are deleted or rotated by the repair.
- **Silent Account Overwrite in Hub**: When a sandbox's live RPC email disagreed with its own OAuth token, the poll loop rewrote the instance (and `state.json`) to the foreign account, merging isolated profiles into the main account row. The sandbox token is now authoritative: the instance keeps its own identity, the mismatch is surfaced via `accountMismatch`, and the leaked account's plan/quota/context is never attributed to the sandbox or used for quota alerts and refill bookkeeping.
- **Keychain-Leak Diagnostics**: `agymate doctor` and `profile list` now report sandboxes that still share the host keychain (`hostKeychainLinked`), and isolated profiles expose `sandboxAccount` / `accountMismatch` in `/api/overview` instead of failing silently.

### Added
- **`agymate export` Conversation Export**: Read-only Markdown export of local sessions in `digest` / `full` / `handoff` modes, with `--redact` masking home directories, email addresses, bearer tokens, API keys, Telegram bot tokens, and PEM private keys. Also available as `GET /api/conversation/export`.
- **Workspace-Scoped Telemetry & Search**: `agymate search --workspace` and `QueryTelemetryFiltered` / `SearchConversationsFiltered` let the CLI, Web UI, and HUD scope token billing and conversation hits to a single project workspace.
- **Quota Refill Recovery Alerts**: New `telegram.notifyQuotaRefill` (default on) sends a bilingual alert when a previously low or exhausted quota pool recovers to >= 80%, deduplicated per reset window via `state.quotaRefillSent`.
- **Forensics Summary & Cache-Bust Waste**: Conversation detail now includes a forensics summary and `estimateCacheBustWasteUSD`, plus a compact context-window hint in the HUD (`buildHUDCompactHint`).

### Changed
- **Chinese Localization Auto-Detection**: `cdp.zhInject` now defaults to `false` in config/schema and is auto-enabled on first run when the system locale is Chinese (`IsChineseSystemLocale`), instead of being forced on for every user.
- **Colab CLI Path Optional**: `colab.cliPath` defaults to empty and falls back to the built-in OAuth flow, so an external orchestrator is no longer assumed to exist.
- **HUD, Dashboard & MCP App Refresh**: Updated `internal/cdp/hud.js`, the Notion-Tatami dashboard (`frontend/`), the native MCP App (`mcpapp-ui/`), and the Magpie plugin page/icon for the new export, workspace, and forensics surfaces.
- **Sidecar & Config Plumbing**: Reworked `internal/doctor/sidecar.go` registration/repair paths and extended `config.schema.json` for the new notification, Colab, and CDP defaults.

## [0.5.1] - 2026-11-24

### Added
- **Minimal Circular Quota Ring Cards**: Upgraded Web Dashboard (`frontend/`) and built-in MCP App (`mcpapp-ui/`) account cards from linear quota bars to compact SVG circular progress rings (`Gemini 5h`, `Gemini W`, `Claude W`, and live `Context`) with smart deduplicated account prefixes and compact currency formatting.
- **Per-Instance Missing-CDP Visibility**: `agymate doctor`, the Web Dashboard Doctor CDP table & overview instance tooltips, HUD sync feedback, and the MCP App Profiles tab now explicitly identify running Antigravity instances that lack an active `DevToolsActivePort` (even when other windows already have CDP) and provide exact restart instructions.
- **macOS Profile Launcher Icons**: `~/Applications/Antigravity (<profile>).app` launcher bundles now inherit the official `Antigravity.app` icon when available.

### Changed
- **CDP HUD Fast-Path Sync (~96% Less Payload)**: `internal/cdp/watcher.go` now sends a lightweight fingerprint-checked update expression (`~2KB`) on routine 3-second sync ticks instead of resending and reparsing the full `~60KB` `hud.js` script on every tick, falling back to full injection only on first attach, page reload, or script version change.
- **Reduced Overview Network & i18n Overhead**: Removed the unused `/api/quota/history` request and dead sparkline helper from `frontend/app.js` overview refreshes; deduplicated `EXACT` keys in `frontend/i18n.js` and added `data-tip-title` translation support plus complete EN patterns for circular ring tooltips.
- **CI JS Syntax Parity**: Added `frontend/i18n.js` and `internal/cdp/zh_inject.js` to `.github/workflows/ci.yml` syntax checks to match `Makefile`.

### Fixed
- **Magpie Sandboxed Iframe Blank Dashboard (`SecurityError`)**: Fixed `safeStorageGet/Set/Remove` in `frontend/app.js` evaluating bare `localStorage` before entering `try/catch`, which aborted `wireEvents()` and left the overview blank inside Magpie's `sandbox="allow-scripts"` (opaque `null` origin) iframe; added automated opaque-origin regression tests.
- **CDP `hudInstances` Teardown & Map Pruning**: Fixed `Watcher.SyncAll` not removing existing HUDs from instances excluded via `cdp.hudInstances`, and pruned closed target keys from `lastSeen`.
- **Backend Hardening**: Sanitized `preset` in `GET /api/telemetry/export.csv` `Content-Disposition`, guarded `cfg.Colab.Enabled` mutation under `cfgMu` in the Colab OAuth callback, exited SSE loops promptly on write errors, and removed a no-op post-exit goroutine in `agymate launch`.

## [0.5.0] - 2026-11-23

### Changed
- **Notion Tatami Workspace UI Redesign**: Rebuilt the Web Dashboard (`frontend/`), built-in MCP App (`mcpapp-ui/`), and Magpie boot page (`magpie-plugin/page/`) around crisp paper surfaces (`#ffffff` / `#191919`), warm-stone collapsible workspace sidebar (`#f7f6f3` / `#202020`), `1px` hairlines, 10-hue Tatami status tags, CJK + Latin typography guardrails (`tabular-nums`), and zero-bounce `75ms` / `150ms` motion.
- **Active vs. Recessed Account Hierarchy**: Online account cards sit on elevated `#ffffff` (`#262625` dark) cards with `1px` borders while offline accounts recede onto borderless `#f6f5f4` (`#222221` dark) stone surfaces; unified multi-instance footers into a single hairline disclosure row.
- **Settings Sub-Tabs & Copy Decluttering**: Split the 28-row Settings wall into 4 focused tabs (`常规与计价` / `浮窗与汉化` / `通知` / `Colab 算力`), removed 30+ redundant `?` tooltip icons, shortened verbose labels and confirmation dialogs across all views, collapsed overflow live sessions (`> 6`), tightened 26-week heatmap cell sizing, and updated the bilingual i18n dictionary.
- **Responsive & Sidecar Parity**: Narrow viewports (`<= 780px`) and `sidecar-mode` collapse cleanly into a single-row top navigation bar with zero horizontal overflow or duplicate header titles.

### Added
- **`⌘K` / `Ctrl+K` Quick Find Modal**: Keyboard-first quick jump across views, per-account billing filters, and common workspace actions with full arrow/Enter/Escape navigation.

## [0.4.0] - 2026-11-23

### Added
- **Built-in Antigravity Chinese UI Localization Engine**: Embedded the dynamic Antigravity 2.x Chinese localization engine (`internal/cdp/zh_inject.js`) directly inside the AgyMate binary (`cdp.zhInject: true` by default). Works out of the box with zero external files while preserving optional external `inject.js` override (`cdp.zhScriptPath`).
- **CDP Enhanced Launch for Antigravity 2.33+ (`agymate launch`)**: Added `agymate launch [workspace]` (`--ide`, `--no-cdp`, `--install-app`) to start official Antigravity with an ephemeral localhost CDP port (`--remote-debugging-port=0`) — restoring both the top-right floating HUD and dynamic Chinese UI localization without modifying `/Applications/Antigravity.app` or touching code signatures.
- **macOS Quick Launcher App (`Antigravity (AgyMate).app`)**: `agymate launch --install-app` generates `~/Applications/Antigravity (AgyMate).app` (with official icon) for one-click Spotlight/Dock launching.
- **`agymate zh on | off`**: Toggle Antigravity client Chinese localization from CLI (with `--builtin` and `--script <path>` flags) and immediately sync running CDP targets via local Hub; enhanced `agymate zh status` with engine source metadata.

### Changed
- **Automatic CDP Port for Isolated Profiles**: `agymate profile launch` automatically appends `--remote-debugging-port=0` whenever `cdp.enabled && (cdp.windowHud || cdp.zhInject)` is enabled so multi-account sandboxes always get the floating HUD and Chinese localization on Antigravity 2.33+.
- **Updated Dashboard Settings & Doctor Checks**: Clarified localization controls in Web Settings (with full Chinese/English i18n) and updated `agymate doctor` to recognize the built-in localization engine and surface `agymate launch` guidance when Antigravity 2.33+ runs without CDP.

## [0.3.0] - 2026-11-22

### Added
- **Self-contained `agymate setup` & `agymate uninstall`**: Embedded `antigravity-plugin/` and `magpie-plugin/` into the Go binary; supports `--dry-run`, `--minimal`, granular component flags, non-destructive hook removal, and `--purge`.
- **`agymate config` subcommands**: `path`, `show [--unmasked]`, `set <key> <value>`, and `reset --yes`.
- **Universal Webhook Notifications**: Auto-detects Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or generic JSON with optional HMAC-SHA256 signing (`X-AgyMate-Signature`), configurable from both CLI and Web Settings.
- **Hot-reloaded Custom Model Pricing (`~/.config/agymate/pricing.json`)**: Override or add model enum names and per-1M token rates without recompiling.
- **Redacted Diagnostics (`agymate doctor --redact`)**: Strips home directories and email prefixes for safe sharing in bug reports.
- **Custom Colab OAuth Client Override**: Supports `AGYMATE_COLAB_CLIENT_ID` and `AGYMATE_COLAB_CLIENT_SECRET`.
- **Open-Source Release Automation**: Added `.goreleaser.yaml`, GitHub Actions CI/Release workflows, `scripts/get.sh` checksum-verified installer, `config.schema.json`, bilingual READMEs, `SECURITY.md`, `CONTRIBUTING.md`, and `NOTICE`.

### Changed
- **100% Pure Go (`CGO_ENABLED=0`)**: Replaced deprecated CoreServices CGO calls in `internal/doctor/doctor_darwin.go` with native macOS `plutil` + AppKit `NSWorkspace` JXA, enabling zero-CGO cross-compilation across macOS, Linux, and Windows.
- **Cross-Platform Process Discovery**: Replaced Unix-only `ps -axo` with POSIX `ps -eo` on Unix and PowerShell `Win32_Process` JSON enumeration on Windows.
- **Portable Binary Resolution**: `install-hooks`, Sidecar registration, and `run-mcp.sh` now resolve the active executable / `PATH` / Homebrew paths cleanly instead of assuming `~/.local/bin/agymate`.
- **Simplified `scripts/install.sh`**: Now compiles the Pure Go binary and delegates all setup steps to `agymate setup`.

### Fixed
- Fixed `.gitignore` accidentally ignoring `internal/mcpapp/dist/app.html` (`dist/` → `/dist/`), preventing broken clean builds without Bun.
- Fixed lock race and unmasked credential echo in `PUT /api/config` (`handlePutConfig`).
- Removed leftover scratch file and desktop wrapper references.

## [0.2.0] - 2026-11-18

### Added
- Antigravity v2.34+ native plugin & MCP App (`agymate_hub`) with sidebar, auxiliary pane, and inline card support.
- Multi-account Google Colab PKCE OAuth2 compute pool monitoring and VM teardown (`agymate colab`).
- Per-account aggregation with offline quota snapshots and 14-day compacted quota trends.
- Cross-platform background service management (`launchd` / `systemd --user`) and `X-AgyMate-Token` CSRF protection.
- Magpie page plugin with offline health preflight and theme variable syncing.

## [0.1.0] - 2026-11-14

### Added
- Initial release with local Hub, CLI, read-only SQLite token telemetry, CDP window HUD, isolated multi-profile management, lifecycle Hooks, and Telegram notifications.
