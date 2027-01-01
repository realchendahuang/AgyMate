# AgyMate 代码地图（CODEBASE_MAP）

> **v0.18.0（Pure Rust + Native Shell `nsh 0.12.0` 全栈重构版）**
> 历史 Go 实现已归档于保护 Tag `archive/go-v0.17.0`。主干为 11 个高内聚 Rust Workspace Crate + 零 QuickJS 纯 Rust NSH 原生界面。

## 1. 仓库顶层目录树

```text
AgyMate/
├── Cargo.toml                      # Rust 2024 Workspace 根清单（11 crates，版本 0.18.0）
├── nsh.json                        # Native Shell 0.12 配置（rust: crates/agymate-app, root: App）
├── Makefile                        # clippy / test / version-check / build / build-app / install-app
├── config.schema.json              # ~/.config/agymate/config.json 兼容 JSON Schema
├── antigravity-plugin/             # 内嵌于 agymate-ops 的 Antigravity 插件清单与 3 套中文 Skill
├── crates/
│   ├── agymate-core/               # 底座：version、paths（防沙盒逃逸+原子写盘）、listen（回环校验）、binary、config、state（14天历史/Runway）、redact、mcpproto（4MB NDJSON+取消）、hubclient（401自动重载重试）
│   ├── agymate-rpc/                # Antigravity 本地 Connect-RPC 客户端（含 256 条上下文 LRU 缓存）
│   ├── agymate-instances/          # 多实例发现、隔离沙盒生命周期、OAuth/只读 state.vscdb、符号链接与 TCC/Keychain 防护、shell_bridge、version_sync
│   ├── agymate-telemetry/          # 严格只读 SQLite（query_only=1）WAL 缓存、零拷贝 Protobuf 解码、定价与 pricing.json 热覆盖、FTS5 检索、上下文法医、Gemini CLI、CSV/Markdown/ZIP 导出、cache_gc
│   ├── agymate-cdp/                # CDP 端口发现与增量 Shadow-DOM HUD 注入（内嵌 assets/hud.js）
│   ├── agymate-ops/                # 运维子系统：notify（Telegram + SSRF 加固 Webhook/HMAC）、hooks、service（LaunchAgent/systemd）、updater（SHA-512/Zip-Slip/codesign/原子替换）、sidecar-proxy、doctor、setup（内嵌 antigravity-plugin）
│   ├── agymate-dock/               # 跨平台子代理与 Swarm 引擎：15 槽位与三态下放门控、公平锁、会话池/账本、内嵌 8 模块 Swift AX / Windows UIA / CLI / API 后端、Ready-Queue DAG Swarm、Guardian 失败关闭策略、Fleet 采集、17 个 Dock MCP 工具、5 个 Shell-MCP 工具
│   ├── agymate-hub/                # Axum 本地回环 HTTP + SSE 服务（默认拒绝读鉴权、64 订阅上限、全量 /api/* 路由、内嵌 Web/Sidecar 回退资产）
│   ├── agymate-mcpapp/             # 原生 MCP App 服务（agymate_hub，10 工具 + 内嵌 ui://agymate/app.html）
│   ├── agymate-cli/                # 全量 Clap 4 `agymate` CLI 二进制 + 跨平台 Shim（grun/geminidock/gswarm）
│   └── agymate-app/                # 纯 Rust + NSH 0.12 原生界面（零 QuickJS、Tone UI v1.3 Radix Sand 明暗主题、系统托盘 + 实时彩色菜单栏、应用菜单、7 大视图 + ⌘K 命令面板 + 双语切换 + nsh-testing 无头 UI 测试）
├── mcpapp-ui/                      # MCP App 源码（构建产物落盘 crates/agymate-mcpapp/assets/app.html）
├── docs/                           # 中文文档中心
└── scripts/                        # 安装脚本
```

## 2. 核心验证与构建命令

```bash
# 全工作区严格静态检查 + 全量单测（含 NSH 无头 UI 测试）+ 版本对齐 + Release 编译
make check

# 单独执行各项门禁
cargo clippy --workspace --all-targets -- -D warnings
cargo test --workspace
nsh check

# 构建并安装 CLI 与 macOS 原生 .app
make build && make build-app
make install-app

# 使用 NSH 原生打包（macOS / Web 等目标）
nsh package --target macos
nsh package --target web
```

## 3. 架构红线

- **严格只读 SQLite**：`agymate-telemetry` 与 `agymate-instances` 读外部数据库恒定 `SQLITE_OPEN_READ_ONLY` + `PRAGMA query_only = ON`；缓存清理严格隔离在 `agymate-telemetry::cache_gc`。
- **默认拒绝读鉴权与纯回环**：`agymate-core::listen` 拒绝非回环监听；`agymate-hub::security` 校验回环 IP、`Host`、`Origin` 与常量时间 `X-AgyMate-Token`，仅豁免 `/api/health` 与 `/api/events`。
- **三套 MCP 统一协议层**：`agymate-mcpapp`、`agymate-dock::mcp`、`agymate-dock::shell_mcp` 全部复用 `agymate-core::mcpproto`。
- **纯 Rust 零 QuickJS**：`agymate-app` 直接基于 `nsh-core 0.12` + `nsh-base 0.12` + 平台原生后端构建，支持 `cargo test -p agymate-app` 无头 UI 回归。
