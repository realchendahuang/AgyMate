---
name: agymate
description: >-
  通过内置 MCP App（agymate_hub）或本机 AgyMate CLI（~/.local/bin/agymate）与本地遥测 Hub（127.0.0.1:3778）
  查询和管理 Antigravity 多账号实时配额余量、重置倒计时、上下文水位、SQLite Token 消耗与等效 API 账单、
  历史会话全文检索、隔离多开实例沙盒、多账号 Google Colab 云算力池、旧缓存清理及环境健康体检。
  当用户询问剩余额度/配额、Token 花费/回本率、打开 AgyMate 看板、多开 Profile 管理、Colab CCU 算力状态或体检排障时激活。
---

# AgyMate 本地遥测与多开管理技能

本机已部署 **AgyMate** 插件与统一守护服务：
- **原生 MCP App（`agymate_hub`）**：可在 Antigravity 2.34+ 中调用 `get_status`（内联卡片）、`open_dashboard`（右侧面板 / 全页看板）、`get_tokens`（支持 `source` / `workspace`）、`search_sessions`（支持 `workspace`）、`recommend_quota`（最佳实例与待命满血候选）、`export_session`（默认脱敏导出 / Handoff 交接）、`run_doctor`；用户也可从左侧边栏 **Plugins > AgyMate** 或右侧辅助面板 **`+` > AgyMate** 直接打开。
- **原生 Dock MCP（`agymate dock mcp`）**：19 个工具，含 `dispatch`/`followup`/`status`/`pool_status`/`resolve_mount`/`batch`/`watch`/`cancel`/`batches`/`chat`/`media`/`research`/`gc`/`swarm_run`/`swarm_status`/`swarm_merge`/`guardian_approve`/`nightshift_run`/`list`；`geminidock`/`grun`/`gswarm` 已由 shim 全量路由到原生 AgyMate，不再执行 Python。
- **可执行文件**：`~/.local/bin/agymate`（若 `PATH` 未包含 `~/.local/bin`，请直接调用 `~/.local/bin/agymate`）
- **本地控制台与 API**：`http://127.0.0.1:3778`（后台守护服务 macOS `io.agymate.hub` / Linux `agymate.service`）
- **配置文件**：`~/.config/agymate/config.json`

当用户询问与配额、账单、上下文、多开实例、Colab 算力或客户端健康相关的信息时，**优先调用 `agymate_hub` MCP 工具（需要展示面板或内联卡片时）或运行 `agymate` 对应子命令获取权威实时数据**，不要凭空估算或手动解析底层 SQLite 二进制文件。

---

## 核心命令速查

### 1. 账号总览、配额余量与重置倒计时

```bash
# 查看按 Google 账号聚合的在线实例、套餐、配额百分比、上下文水位、今日账单及 Colab 概览
~/.local/bin/agymate status
~/.local/bin/agymate status --json
~/.local/bin/agymate status --watch                 # 终端实时刷新驾驶舱（支持 --interval 5s）

# 在桌面伴侣（AgyMate.app）或默认浏览器中快速打开指定视图
~/.local/bin/agymate open [overview|telemetry|sessions|dock|colab|perks|doctor|storage|settings]

# 查看各在线实例的分桶配额明细、重置倒计时与速率耗尽预警（Runway / 安全速率）
~/.local/bin/agymate quota
~/.local/bin/agymate quota --json

# 合规只读推荐当前余量最高且健康未串号的实例（支持 auto | gemini | claude）
~/.local/bin/agymate quota --best --pool auto --json

# 一键生成最新会话脱敏交接简报（Handoff）并复制到剪贴板，可选置前/拉起推荐实例
~/.local/bin/agymate handoff --pool auto --copy
~/.local/bin/agymate handoff --pool gemini --copy --focus
```

### 2. SQLite Token 消耗与等效 API 账单统计

支持时间预设 `--preset`：`today`（默认）、`yesterday`、`last_5h`、`last_24h`、`since_monday`、`last_7d`、`last_30d`、`this_month`、`all`。
支持计价口径 `--mode`：`std`（标准价）、`promo`（活动价）、`nc_std`（无缓存标准价）、`nc_promo`（无缓存活动价）。

```bash
# 统计今日 / 最近 7 天 / 本月 Token 消耗、缓存命中率、缓存节省金额、订阅回本倍数与分模型明细
~/.local/bin/agymate tokens --preset today
~/.local/bin/agymate tokens --preset last_7d
~/.local/bin/agymate tokens --preset this_month --json

# 按指定实例 / 项目工作区（或当前目录 --cwd）过滤，或展示分项目效率排行
~/.local/bin/agymate tokens --preset last_7d --cwd
~/.local/bin/agymate tokens --preset last_7d --by-workspace
~/.local/bin/agymate tokens --preset last_30d --instance main --csv

# 按数据源过滤（all | antigravity | gemini-cli，默认聚合全部只读本地源）
~/.local/bin/agymate tokens --preset this_month --source gemini-cli --json
```

### 3. 跨实例历史会话全文检索（FTS5）

```bash
# 查询或导出单条会话（Markdown / 脱敏交接简报，支持 --copy 直写剪贴板）
~/.local/bin/agymate export latest --mode digest
~/.local/bin/agymate export latest --mode handoff --redact --copy
~/.local/bin/agymate export <cascade-id> --mode full --redact

# 权益与 GCP 预算护栏（Ultra / Pro）
~/.local/bin/agymate perks
~/.local/bin/agymate perks --json
~/.local/bin/agymate perks verify-key
~/.local/bin/agymate perks budget-guard

# 子代理中枢（Gemini.app 后台任务调度）
~/.local/bin/agymate dock status
~/.local/bin/agymate dock run --dir /path/to/repo --brief brief.md
~/.local/bin/agymate dock steer --conv-id <conv-id> --dir /path/to/repo --text "修正方向"
~/.local/bin/agymate dock conv-health --conv-id <conv-id>
~/.local/bin/agymate dock rename-conv --conv-id <conv-id> --title "新标题"

# 跨全部发现的实例检索历史对话标题、工作区与摘要片段（支持 --cwd 按当前目录过滤）
~/.local/bin/agymate search "<关键词>" --limit 20
~/.local/bin/agymate search "<关键词>" --cwd --limit 20
~/.local/bin/agymate search "<关键词>" --instance main --json
```

### 4. 多账号 Google Colab 云算力池管理

```bash
# 查询多账号 CCU 余额、每小时燃烧速率、可用 GPU/TPU 池及活跃/孤儿 VM 列表
~/.local/bin/agymate colab
~/.local/bin/agymate colab --json

# 通过 Google OAuth2 绑定新的 Colab 算力账号（需本地 Hub 在线接收回调）
~/.local/bin/agymate colab login --hint user@gmail.com

# 解绑或隐藏指定 Colab 账号
~/.local/bin/agymate colab remove user@gmail.com

# 强制销毁云端活跃/孤儿 Colab VM（高危操作：执行前务必先展示当前活跃 VM 并征得用户确认）
~/.local/bin/agymate colab nuke
~/.local/bin/agymate colab nuke --account user@gmail.com
```

### 5. 隔离多开实例沙盒生命周期（`profile`）

> **安全红线**：`main`（官方主客户端）与 `ide`（Antigravity IDE）受严格只读保护，禁止对其执行 `stop` 或 `delete`。

```bash
# 列出全部主客户端、IDE 与隔离沙盒实例状态（PID、账号、登录态、断链数）
~/.local/bin/agymate profile list

# 创建新的隔离多开沙盒（可选 --desc / --links / --inherit / --no-mcp / --launch / --workspace）
~/.local/bin/agymate profile create <name> --desc "工作账号" --links minimal --inherit host --launch

# 启动 / 停止 / 自愈修复 / 同步 / 删除指定隔离实例
~/.local/bin/agymate profile launch <name> --workspace /path/to/repo
~/.local/bin/agymate profile stop <name>
~/.local/bin/agymate profile heal <name> --sync-env --upgrade-links   # 无参数或 --all 批量修复
~/.local/bin/agymate profile sync                                     # 按主客户端版本收敛已停止实例
~/.local/bin/agymate profile bind /path/to/repo <name>                  # 绑定工作区到指定实例（agymate launch 自动路由）
~/.local/bin/agymate profile unbind /path/to/repo                       # 解除工作区绑定
~/.local/bin/agymate profile bindings --json                            # 查看全部工作区绑定
~/.local/bin/agymate profile delete <name>                            # 删除前务必向用户二次确认
```

### 6. 环境健康体检、窗口浮窗（HUD）与后台服务

```bash
# 执行全量环境健康检查（客户端版本、断链、OAuth、CDP 目标、Hooks、Sidecar 与 agent_config 静默故障体检：MCP/Hooks/Skills/Rules）
~/.local/bin/agymate doctor
~/.local/bin/agymate doctor --fix               # 执行一键无损安全修复
~/.local/bin/agymate doctor --redact --json     # 导出脱敏诊断信息（用于提交 Issue）

# 配置查看与修改 / 自包含部署与卸载
~/.local/bin/agymate config show                # 查看当前配置（自动脱敏密钥）
~/.local/bin/agymate config set pricing.currency CNY
~/.local/bin/agymate setup --dry-run            # 预览初始化/部署路径
~/.local/bin/agymate uninstall --dry-run        # 预览卸载影响范围（高危操作：执行前务必确认）

# 以 CDP 增强模式启动官方客户端以启用右上角 HUD 浮窗
~/.local/bin/agymate launch --install-app       # macOS 创建 ~/Applications/Antigravity (AgyMate).app 快捷启动器
~/.local/bin/agymate launch                     # 以 CDP 增强模式启动官方客户端（开启悬浮窗 HUD）
~/.local/bin/agymate launch --restart           # 优雅重启以开启 CDP 浮窗
curl -fsS -X POST -H "X-AgyMate-Token: $(cat ~/.config/agymate/hub.token)" http://127.0.0.1:3778/api/cdp/sync

# 管理后台常驻 Hub 服务（install | restart | status | uninstall）
~/.local/bin/agymate service status
~/.local/bin/agymate service restart
```

### 7. 超龄会话与 Brain 缓存扫描清理

```bash
# 只读扫描可安全回收的旧会话缓存体积（默认每个实例保留最近 20 条活跃/最新会话）
~/.local/bin/agymate cache scan --keep 20

# 执行清理（执行 clean 前必须先跑 scan 向用户汇报可释放空间并获得确认）
~/.local/bin/agymate cache clean --keep 20 --instance all
```

---

## 执行准则

1. **只读优先**：回答状态、配额、账单、缓存体积问题时，直接运行对应只读命令（需要精确结构化字段时加 `--json`），用简洁清晰的简体中文表格或要点呈现给用户。
2. **破坏性操作先确认**：涉及 `colab nuke`、`profile stop`、`profile delete`、`cache clean`、`service uninstall` 时，除非用户在当前指令中已明确要求立即执行，否则先运行只读探测展示影响范围，经用户确认后再执行。
3. **服务离线自愈**：若遇到本地 Hub 未运行（如 `127.0.0.1:3778` 连接失败），先检查 `~/.local/bin/agymate service status`，必要时运行 `~/.local/bin/agymate service install && ~/.local/bin/agymate service restart` 恢复守护服务。
