---
name: gemini-app
description: 把代码、多模态分析、全媒体生成、云端沙箱或 DAG Swarm 任务通过纯 CLI 派给本机 Gemini.app（Task/Chat 模式），支持最高 15 路后台静默并发（推荐 8–12 路）与原生零弹窗 shell-mcp 通道。
---

# Gemini.app 桥接与并发算力池（`agymate dock` / `grun` / `gswarm`）

通过纯 CLI（`agymate dock` / `agymate swarm`，安装 shim 后可简写为 `grun` / `geminidock` / `gswarm`）把任务派发给本机 Gemini.app（macOS 原生 AX / Windows 原生 UIA），零额外上下文占用、**后台静默不抢焦点**、默认 `--new-conv` 新开干净对话、支持 **最高 15 路并发（推荐 8–12 路，受 Gemini.app 同时运行任务实测硬上限 15 限制）**，并内置纯 Go `agymate dock shell-mcp` 实现零弹窗高速本地文件读写与命令执行。

## 首次接入（一次性 3 步）

```bash
# 1. 安装快捷命令 shim（grun / geminidock / gswarm -> agymate）
agymate dock install-shim

# 2. 生成无参数本地终端 MCP 包装入口并握手自检（零弹窗核心）
agymate dock install-shell-mcp
# 将输出路径（~/.local/share/agymate/dock/gemini-shell-mcp）填入：
# Gemini.app -> 自定义 -> 关联应用（连接器）-> 自定义 -> 本地 MCP

# 3. 环境与权限体检（确认辅助功能权限与已关联父目录）
agymate dock check
```

## 核心命令速查

```bash
# 0. 三态下放开关（auto 自动跟随 App / on 强制开启 / off 关闭走原生；同 agymate dock mode|on|off|auto）
grun mode | grun auto | grun on | grun off [--quit-app]

# 1. Task / Chat 单任务派发（推荐显式指定 --model，如 Neon / Helium；支持 --on-full fallback|queue）
grun run --dir <目录> --brief <brief.md> --model Neon --new-conv [--on-full fallback|queue] [--timeout 25] [--json]
grun --chat --brief <brief.md> --out <out.md> --model Neon [--tool deep_research|canvas|remote_browser|image|video|music] [--notebook <名>] [--gem <名>]

# 2. 多路并发批处理与实时观测/纠偏/取消
grun batch --spec <tasks.json> [--on-full fallback|queue] --json && grun watch --batch <batch_id> [--json]
grun peek <task_id> [--json]
grun steer --conv-id <conv_id> --dir <目录> --text "修正方向"
grun cancel <task_id>

# 3. 全模态媒体、资产发现、槽位池、GC、性能诊断与自动审批守护
grun media --kind image|video|music --prompt "..." [--attach <参考图>] [--batch <prompts.json>] --out-dir <目录> [--json]
grun notebooks --json | grun gems --json | grun library --json | grun scheduled --json | grun list-models --json
grun pool-status --json
grun gc [--max-age-hours 6] [--keep 15] [--dry-run] [--json]
grun perf [--hours 24] [--json]
grun guardian status
grun guardian install
grun guardian mode <strict|balanced|auto|off|all|managed|pause>
grun guardian policy show
grun guardian approve-all [--dry-run] [--json]

# 4. 多 Agent DAG + 自动 Worktree 隔离 +（可选）对抗 Review + 断点续跑 + 原子合码回滚
gswarm init --out plan.json [--template code|ui-audit|content-media]
gswarm validate plan.json && gswarm run plan.json --max-concurrent 12 [--on-full fallback|queue] [--dry-run] [--json]
gswarm resume <id|latest> [--max-concurrent 12] [--json] | gswarm status <id|latest> | gswarm board <id|latest>
gswarm merge <id|latest> [--dry-run] [--verify-cmd "<cmd>"] [--cleanup] [--json]
gswarm clean <id|latest>
```

## 派活硬约束
- **原生回退协议（零犹豫接管）**：只要 `grun` / `gswarm` 返回退出码 **`20`**（`[FALLBACK_TO_NATIVE]`：下放开关已关闭，或 `auto` 模式下 Gemini.app 未运行）或 **`21`**（`[FALLBACK_TO_NATIVE_SWARM]`：15 个并发槽位已满），或者 JSON/日志输出了 `overflow_tasks` / `overflow_nodes`，宿主 AI **必须零犹豫立即将这些任务或溢出节点改派给 Antigravity 原生 `invoke_subagent` 或原生 `/swarm`**，严禁原地重试或死等排队。
- **目录须已挂载**：Task 模式先跑 `grun resolve-mount --dir <目录>` 确认位于 Gemini.app 已连接父目录下；纯对话/生图/写作可改用 `--chat` 跳过挂载与 worktree。
- **同仓多路必隔离**：并发改同仓一律开 `"worktree": true` 并划分互不重叠 `owned_paths`，收口用 `gswarm merge --verify-cmd`。
- **模型选择显式指定**：切模型请显式传 `--model Neon`（常规主力）、`--model Helium`（高速批处理）或 `--model Carbon`（重推理），或在 `plan.json` 每节点显式写 `"model": "Neon"`；派发后可用 `grun read-model` 核验。
- **零弹窗与高速回合**：已绑定 `gemini-shell-mcp` 后，引擎会自动引导 Worker 走 `read_files` / `edit_file` / `rg_search` / `host_exec` 批量执行，避免触发内置沙箱弹窗；需要完全无人值守放行确认框时可开启 `agymate dock guardian install`。
- **防递归**：Gemini.app Worker 侧规则应禁止递归调用 `agymate dock` / `grun` / `gswarm`。

## 进阶参考（按需读取）
- 能力矩阵（4 Profile、`--chat` + 6 原生工具、`media`、`gc`、`perf`）：[references/capabilities.md](references/capabilities.md)
- 最高 15 路多 Agent 编排、`plan.json` 字段、内置模板与原子合码回滚：[references/swarm-playbook.md](references/swarm-playbook.md)
- 退出码、`needs_attention`、`shell-mcp` 自检与高并发排障：[references/troubleshooting.md](references/troubleshooting.md)
