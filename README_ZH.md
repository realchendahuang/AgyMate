<p align="left">
  <img src="frontend/logo.svg" width="56" height="56" alt="AgyMate Logo" />
</p>

# AgyMate

**专为 Antigravity 打造的本地驾驶舱与知识黑匣子 —— 实时配额监控、上下文法医诊断、按项目只读 SQLite 账单、会话 Markdown/交接简报导出、账单复盘分享卡、安全多开管理及原生 MCP App。**

[English](README.md) | 简体中文

> **开源声明**：AgyMate 是独立的非官方社区伴侣工具。全部数据仅在本机闭环运行，零远端遥测上报；对 Antigravity 本地 SQLite 数据库严格只读（`mode=ro&_pragma=query_only(1)`），不修改官方客户端程序，不做多号反代劫持。

---

## 核心特性

- **面向单账号开箱即用，兼顾多开进阶管理**
  首次安装按系统语言自动收敛默认行为，支持中英双语瞬时切换与 URL `#hash` 直达路由（`#overview`、`#telemetry`、`#sessions`、`#dock`、`#colab`、`#perks`、`#doctor`、`#storage`、`#settings`）；多账号用户亦可安全创建、自愈、启停隔离沙盒（`agymate profile ...`），并对官方 `main` 与 `ide` 实施严格只读保护。
- **全链路上下文法医与实时 `/compact` 建议**
  只读解析每轮 Token 增量、缓存命中与工具占用，自动标出 **膨胀拐点**、**缓存断崖**（识别切换模型 / 缓存超时 / 压缩 / 前缀变动根因）、**估算缓存失效浪费** 与 **最吃上下文的工具排行**，并在 Web 控制台与 CDP 悬浮窗同步给出 `/compact` 止损建议。
- **按项目（Workspace）只读账单、子代理归并与订阅回本分析**
  纯 SQLite 聚合项目级费用与缓存效率，自动沿 `parent_conversation_id` 将子代理成本归并到父项目，支持点击项目下钻筛选账单与会话；支持 `today` / `yesterday` / `last_5h` / `last_7d` / `this_month` / `all` 区间、USD / CNY 换算、`Pro` (`$20`) / `Ultra` (`$200`) 回本倍率，以及 `~/.config/agymate/pricing.json` 热加载自定义模型单价。
- **双引擎会话导出、换号交接简报与复盘分享卡**
  - 支持将任意本地会话（含已修剪后由本地 FTS 索引还原的历史会话）导出为 **精简决策版 (`digest`)** 或 **完整记录版 (`full`)** Markdown（Web 一键下载 / CLI `agymate export`），以及一键复制 **跨号/新会话交接简报 (`handoff`)**；
  - 账单页内置纯前端 **Claude 杂志风 SVG / PNG 复盘分享卡片**（暖纸浅色 / 炭灰深色双主题）；
  - 全链路提供明确 **脱敏开关**（UI 勾选框 / CLI `--redact`），可自由选择是否掩码本机路径、邮箱、常见 API Key/Token 与项目名。
- **实时配额余量、耗尽预警与满血复活反向通知**
  通过本机 Connect-RPC 实时采集 5 小时 / 周度配额桶、重置倒计时与燃尽预测；仅无损合并 `~/.gemini/config/hooks.json` 中的 `"agymate"` 键，支持通过 **Telegram** 与 **通用 Webhook**（Slack、Discord、飞书、钉钉、企业微信、Bark、HMAC JSON）推送任务完成、异常中断、卡审批、**低配额预警** 及 **配额重置满血复活提醒**。
- **多形态轻量入口**
  - **Antigravity 原生插件 & MCP App（v2.34+）**：左侧栏 **Plugins > AgyMate**、右侧辅助栏与对话内联卡片（`agymate_hub`）；
  - **独立 Web 控制台**：`http://127.0.0.1:3778`（浏览器直开、无需桌面壳，Tone UI 风格 + `⌘K` 快速跳转）；
  - **macOS 原生桌面伴侣（`AgyMate.app`）**：可选 Wails v3 轻量伴侣应用（`cmd/agymate-desktop`，支持 `make build-app` / `make install-app` 或直接从 GitHub Releases 下载），提供 Dock 图标、SSE 实时驱动的菜单栏托盘（支持 `quota_eta` / `quota` / `cost` / `off` 四种显示模式）、分账号点击置前/启动、一键复制 Handoff 交接简报、体检异常一键自愈与 4 核心 Tab 快速状态面板；
  - **Shadow-DOM 悬浮窗（HUD）**：在 Antigravity 窗口内无损挂载可拖拽状态胶囊，通过 `agymate launch`（或 macOS `agymate launch --install-app`）一键启用；
  - **多账号 Google Colab 云算力与模型部署工作台（`agymate colab`）**：内置 PKCE OAuth2 绑定与 CCU 监控，并吸收 [colab-playground](https://github.com/scarletkc/colab-playground)（MIT）升级选卡开 VM（含 A100 80GB 显存抽卡）、VM 端独立看门狗防偷跑、带 `proxy_guard` 防误开的 `127.0.0.1` SSH 端口挂载、一键将 Hugging Face GGUF 大模型部署成 OpenAI 本地 API、以及离线 Notebook 无头执行；
  - **Google AI Ultra 全家桶权益宝库与 GCP/API 防反薅工作台（`agymate perks`）**：建立 $200 订阅 7 大独立不竞争权益池综合回本总账、每月 GCP/API 开发者赠金领券 4 步向导、`gcloud` 结算与 $95 预算护栏体检、`GEMINI_API_KEY` 本地 `0600` 安全验活与全工具导出、以及第三方编程代理试点池本地扫描；
  - **纯 Go 原生 Gemini.app 后台子代理中枢（`agymate dock`）**：内嵌 macOS Swift 辅助功能助手（零 Python 依赖、仅 Apple Silicon macOS 15+），将 `/Applications/Gemini.app` 任务模式封装为零弹窗复用槽位池、两级公平锁、自动续跑、五段式质量门禁、草稿保护重启、原生 stdio MCP Server（`agymate dock mcp`），并在看板「子代理」视图与 Telegram/Webhook 通知中统一联动管理（致谢 [GeminiDock](https://github.com/hejingzhouai/geminidock)）。

---

## 平台支持矩阵

| 平台 | Hub / CLI / 账单 / MCP App | 后台常驻服务 | 多开沙盒 | 支持等级 |
| :--- | :---: | :---: | :---: | :--- |
| **macOS** (`arm64` / `amd64`) | 支持（Core/Hub 纯 Go；Dock helper 需 Xcode CLT + 辅助功能权限） | LaunchAgent (`io.agymate.hub`) | 支持（含 `~/Applications` 启动器） | **Tier 1** |
| **Linux** (`amd64` / `arm64`) | 支持 | `systemd --user` (`agymate.service`) | 支持 | **Tier 1** |
| **Windows** (`amd64` / `arm64`) | 支持（Pure Go；插件 `run-mcp.sh` 需 Git Bash 或 WSL） | 手动前台（`agymate serve`） | 实验性支持 | **Beta** |

---

## 快速安装

AgyMate 采用 **单二进制自包含设计**（前端、MCP App UI 与插件资源全部内嵌，零 CGO 依赖），安装完毕执行 `agymate setup` 即可一步到位。

### 方式一：一行在线安装（macOS & Linux 推荐）

```sh
curl -fsSL https://raw.githubusercontent.com/realchendahuang/AgyMate/main/scripts/get.sh | sh
```

自动识别系统与架构 → 下载对应 Release 并校验 SHA256 → 安装到 `~/.local/bin/agymate` → 自动运行 `agymate setup`。

### 方式二：Homebrew（macOS）

```bash
brew install realchendahuang/tap/agymate
agymate setup
```

### 方式三：从源码编译安装

```bash
git clone https://github.com/realchendahuang/AgyMate.git
cd AgyMate
make install
```

### 预览变更与一键无残留卸载

```bash
agymate setup --dry-run      # 只读预览将要写入的每个文件与服务路径，绝不改盘
agymate setup --minimal      # 极简模式：仅装配置与后台 Hub，不改动 Antigravity/Magpie
agymate uninstall            # 卸载服务、Hooks/Sidecar/插件，并移除 /Applications/AgyMate.app、~/Applications 启动器与日志（保留配置）
agymate uninstall --keep-app # 同上但保留桌面应用与启动器
agymate uninstall --purge    # 彻底清理 ~/.config/agymate 与 ~/.local/share/agymate
```

> **macOS 桌面下载**：Release 同时提供 `AgyMate_<ver>_darwin_arm64.zip` 与 `AgyMate_<ver>_darwin_amd64.zip`。维护者可配置 `MACOS_CERTIFICATE_P12`、`MACOS_CERTIFICATE_PASSWORD`、`MACOS_SIGN_IDENTITY`、`APPLE_ID`、`APPLE_TEAM_ID` 与 `APPLE_APP_PASSWORD` 仓库 Secrets 启用 Developer ID 签名与公证；未配置时为 ad-hoc 签名，若提示「无法验证开发者」，请右键 → 打开，或执行 `xattr -dr com.apple.quarantine /Applications/AgyMate.app`。CLI 安装方式不受影响。

> **macOS Dock 首次运行**：`agymate dock` 会在首次使用时用 `swiftc` 编译内置 Swift 辅助功能助手，请先安装 Xcode Command Line Tools（`xcode-select --install`），并在「系统设置 → 隐私与安全性 → 辅助功能」中授权终端/宿主应用与 `gemini-ax-helper`。

---

## 配置指南（零配置开箱 + 三层渐进）

大多数用户无需手改任何 JSON——`agymate setup` 会自动探测客户端路径并启动本地 Hub（`http://127.0.0.1:3778`）。

### 1. 可视化配置（推荐）

打开 `http://127.0.0.1:3778` 或 Antigravity 左侧栏 **Plugins > AgyMate** → **设置**，可直接修改币种、计价口径、预警阈值、HUD 位置、Telegram 推送、通用 Webhook（支持一键测试）以及绑定 Google Colab 账号。

### 2. 终端快捷配置（`agymate config`）

```bash
agymate config path                              # 查看所有配置/状态/定价文件路径
agymate config show                              # 查看当前配置（默认脱敏密钥）
agymate config set pricing.currency CNY          # 切换人民币显示
agymate config set webhook.enabled true          # 启用 Webhook 推送
agymate config set webhook.url "https://open.feishu.cn/open-apis/bot/v2/hook/..."
```

### 3. 声明式文件与高阶覆盖

- **主配置（`0600`）**：`~/.config/agymate/config.json`（完整 Schema 见 [`config.schema.json`](config.schema.json)，环境变量 `AGYMATE_CONFIG` 可覆盖）。
- **自定义模型映射与单价（热加载）**：`~/.config/agymate/pricing.json`（环境变量 `AGYMATE_PRICING` 可覆盖）：
  ```json
  {
    "enums": { "1700": "Gemini 5 Pro" },
    "models": [
      { "match": "gemini 5", "stdIn": 3.0, "stdCache": 0.15, "stdOut": 15.0 }
    ]
  }
  ```
- **状态与凭据存储（`0600`）**：
  - 14 天配额趋势与离线快照：`~/.local/share/agymate/state.json`
  - 本地防 CSRF 鉴权令牌：`~/.config/agymate/hub.token`
  - Colab 多账号 OAuth 凭证：`~/.config/agymate/colab_accounts.json`
  - 可选自定义 Colab OAuth Client：环境变量 `AGYMATE_COLAB_CLIENT_ID` / `AGYMATE_COLAB_CLIENT_SECRET`

---

## CLI 命令速查

```bash
# 安装部署、卸载、配置与后台服务
agymate setup [--dry-run | --minimal | --no-hooks | --no-sidecar | --no-plugin | --with-magpie]
agymate uninstall [--dry-run | --purge | --keep-app]
agymate update-agy [--apply]                          # 诊断/应用官方 Antigravity 更新
agymate fleet [status|guardian|gc|nightshift]          # 原生 Dock 运维控制面
agymate config path | show [--unmasked] | set <key> <value> | reset --yes
agymate service status | install | restart | uninstall
agymate serve [--addr 127.0.0.1:3778]

# 账号总览、配额、交接、账单、全文检索与会话导出
agymate open [overview|telemetry|sessions|dock|colab|perks|doctor|storage|settings] [--web]
agymate status [--watch] [--interval 5s] [--json]
agymate quota [--best] [--pool auto|gemini|claude] [--json]
agymate handoff [--pool auto|gemini|claude] [--copy] [--focus | --launch] [--no-redact] [--json]
agymate tokens --preset last_7d [--mode std|promo|nc_std|nc_promo] [--source all|antigravity|gemini-cli] [--instance main] [--workspace <路径> | --cwd] [--by-workspace] [--csv | --json]
agymate search <关键词> [--workspace <路径> | --cwd] [--limit 25]
agymate export [cascade-id|latest] [--mode digest|full|handoff] [--redact] [--copy] [--out recap.md]

# 隔离多开实例沙盒管理（main 与 ide 严格受只读保护）
agymate profile list
agymate profile create <name> [--desc "工作账号"] [--links full|minimal|none] [--inherit host] [--no-mcp] [--launch]
agymate profile launch | stop | delete <name>
agymate profile heal [name|--all] [--sync-env] [--upgrade-links] [--policy full|minimal|none]
agymate profile sync [name...] [--restart]        # 客户端更新后一键收敛实例（清理旧版本缓存/优雅重启）
agymate profile bind <path> <instance> | unbind <path> | bindings [--json]

# Google Colab 多账号云算力池
agymate colab [--json]
agymate colab login [--hint user@gmail.com]
agymate colab remove <email>
agymate colab nuke [--account <email>]
agymate colab check                                     # 体检 google-colab-cli (>=0.8.1) 与 SSH 密钥
agymate colab up --gpu A100 --min-vram 60 --max-hours 4 # 选卡开 VM（支持 A100-80G 抽卡与看门狗）
agymate colab deploy --repo unsloth/Qwen3-30B-A3B-GGUF --gpu L4  # 一键部署 GGUF 成 127.0.0.1 OpenAI API
agymate colab deployments | extend <session> | forward --session <name> --remote-port 8000 | stop <session>
agymate colab notebook --url https://github.com/.../demo.ipynb

agymate perks [--json]                                  # Ultra 全家桶 7 大独立池综合回本总账
agymate perks probe                                     # 本机 gcloud 预算防反薅体检 + Key 验活 + 代理扫描
agymate perks claim [--tier ultra_20x|ultra_5x|pro]     # 打卡本月 GCP/API 开发者赠金
agymate perks verify-key --key <KEY> --save             # 本地 0600 安全落盘并直连验活 GEMINI_API_KEY
agymate perks budget-guard [--apply]                    # 生成或直接创建 95% 水位防反薅预算告警

# Gemini.app 纯 Go 原生后台子代理中枢（零 Python 依赖，Apple Silicon macOS 15+）
agymate dock check | status [--all] [--json] | pool-status
agymate dock prepare-pool --dir <父目录> [--count 2]
agymate dock run --dir <项目目录> --brief <任务书.md> [--timeout 15] [--quality-gate]
agymate dock followup --conv-id <conv_id> --dir <项目目录> --text "补充单测"
agymate dock stop --conv-id <conv_id> | resume | print-mcp-config
agymate dock steer --conv-id <conv_id> --dir <项目目录> --text "改为优先补充单测"
agymate dock conv-health --conv-id <conv_id> [--json]
agymate dock rename-conv --conv-id <conv_id> --title "<新标题>"
agymate dock mcp                                      # 纯 Go 零依赖 stdio MCP Server
agymate dock batch --spec tasks.json [--watch]        # 原生并发 batch（Hub 托管）
agymate dock watch --batch <batch-id> [--json]        # 等待 batch 或一组任务结束
agymate dock cancel --task <task-id> | --batch <id>   # 取消原生任务/batch
agymate dock status --fleet [--json]                  # 合并显示原生 + 遗留 GeminiDock 任务
agymate dock migrate-legacy [--dry-run]               # 把 /tmp GeminiDock 状态迁入原生持久目录
agymate dock install-shim [--dry-run]                 # 把 geminidock/grun/gswarm 全部路由到原生 AgyMate
agymate dock chat --prompt "..." [--dir] [--out]      # 轻量对话并读回助手回复
agymate dock media --kind image|video|music --prompt "..." --out-dir <目录>
agymate dock research --topic "..." --out-dir <目录> [--watch]
agymate dock gc [--max-age-hours 72] [--keep 50] [--dry-run]
agymate dock guardian status|approve-all|loop|install|mode|policy
agymate dock list tools|models|notebooks|gems|library|scheduled
agymate swarm init|validate|run|status|board|merge|resume|clean
agymate nightshift recipes|run|schedule|history

# 客户端增强启动（悬浮窗 HUD）、健康体检与缓存回收
agymate launch [workspace] [--ide] [--no-cdp] [--restart] [--install-app]   # 以 CDP 增强模式启动官方客户端或生成 macOS 快捷启动器
agymate doctor [--fix] [--json] [--redact]
agymate cache scan | clean [--keep 20]
```

---

## 安全与隐私承诺

完整安全模型见 [SECURITY.md](SECURITY.md)：

- **严格本地回环**：仅监听 `127.0.0.1`，强制校验回环 IP、`Host` 白名单、`Origin` 策略，全部写操作接口必须携带 `0600` 权限的 `X-AgyMate-Token`；
- **数据绝对只读**：Antigravity SQLite 数据库均以 `mode=ro&_pragma=query_only(1)` 打开，Gemini CLI 会话日志（`~/.gemini/tmp/`）亦严格只读扫描；
- **合规与 ToS 边界**：仅提供只读监控、隔离 `--user-data-dir` 沙盒与 `quota --best` 只读推荐，绝不做 OAuth 反代网关、订阅令牌池化、设备指纹伪造或假唤醒刷窗；
- **不触碰 Keychain 明文密钥**：macOS 体检仅读取只读元数据，绝不传递 `-w`；
- **一键脱敏排障**：提交 Issue 时运行 `agymate doctor --redact --json`（含 `agent_config` MCP/Hooks/Skills/Rules 静默故障体检），自动脱敏用户目录与邮箱前缀。

---

## 开发与验证

```bash
make verify       # 依次执行 go vet ./...、go test -race ./...、JS 语法校验与 version-check
make cross-check  # 验证 macOS / Linux / Windows 全平台 Pure Go (CGO_ENABLED=0) 交叉编译
make check        # 执行 verify + 编译二进制
make build-app    # 构建 macOS 桌面伴侣 ./bin/AgyMate.app（需 macOS + CGO）
make install-app  # 构建并安装 CLI 与 /Applications/AgyMate.app，同时重启本地 Hub
```

欢迎参与贡献，请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 开源许可

[MIT](LICENSE) —— 第三方开源组件与声明见 [NOTICE](NOTICE)。
