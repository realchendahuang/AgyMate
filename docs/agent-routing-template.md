# 宿主 Agent 算力路由规则模板（`AGENTS.md` / `CLAUDE.md`）

> 返回：[文档中心](README.md) · [Gemini.app 桥接指南](gemini-app-bridge.md) · [项目首页](../README.md)

将下方模板复制到你的全局或项目级 Agent 规则文件（例如 Antigravity 全局规则、`~/.claude/CLAUDE.md`、`~/.codex/AGENTS.md` 或 Cursor Rules）中，即可让主控 Agent 自动遵循「**主控做大脑、重活下放本机 Gemini.app 独立额度池**」的高效协作工作流。

> **前置准备**：先完成 [gemini-app-bridge.md](gemini-app-bridge.md) 的 5 分钟接入（`agymate dock install-shim` + `agymate dock install-shell-mcp` + 在 Gemini.app 绑定 `gemini-shell-mcp` 与顶层代码目录）。

---

## 双引擎分工（快车道原生 vs 后台省额 Gemini.app）

| 场景 / 任务特征 | 推荐路由 | 原因 |
| :--- | :--- | :--- |
| 需求定界、拆解、验收合码、纯 git、极速快车道或 `≤2` 文件且 `≤40` 行极小改 | **快车道原生（主控 / 原生 `invoke_subagent` / 原生 `/swarm`）** | 零派发与 AX 交互延迟，响应最快；适合交互密集或小体量改动 |
| 单线新功能、Bug 排查修复、`>2` 文件或 `>40` 行实现、补单测 | **`grun run`**（`agymate dock run`） | 吃 Gemini.app 独立额度池，后台静默不占主控上下文 |
| `2+` 独立模块并行开发、批量重构/测试、多视角调研 | **`gswarm`**（`agymate swarm`） | DAG 波次 + 自动 Git Worktree 防撞车 + 验绿原子合码 |
| 纯文案写作、联网深度调研、生图/视频/作曲（无需改本地仓） | **`grun --chat`** / `profile: cloud-vm` | 跳过目录挂载与 worktree，直接落盘结果文件 |
| 下放关闭 / Gemini.app 未运行 / 15 槽位已满溢出 | **立即回退原生 `invoke_subagent` 或原生 `/swarm`** | 零阻塞接管溢出节点，避免排队死等 |

## 三态下放开关与 15 槽位溢出回退

- **三态下放开关（`auto` / `on` / `off`）**：支持在 macOS 菜单栏面板（顶部单行「Gemini.app 下放」三段开关）、Web 子代理页或 CLI 一键切换：
  - `auto`（默认，自动跟随 App）：Gemini.app 正在运行时下放，未运行时自动退出 `20` 提示走原生快车道，不强制拉起 App。
  - `on`（强制开启）：始终下放，若 Gemini.app 未运行则后台静默拉起。
  - `off`（关闭，原生优先）：立即停止下放并全部走原生引擎；支持 `grun off --quit-app` 一键关闭并退出 Gemini.app。
  - CLI 快捷命令：`grun mode` / `grun auto` / `grun on` / `grun off [--quit-app]`（等价于 `agymate dock mode|auto|on|off`）。
- **15 槽位溢出自动提示回退原生 Swarm**：
  - `grun run` / `grun batch` / `gswarm run` 支持 `--on-full fallback|queue`（默认 `fallback`）。
  - 槽位部分可用时先吃满剩余槽位，超出部分通过 JSON 字段 `overflow_tasks` / `overflow_nodes` 返回；全部占满时返回退出码 `21`（`[FALLBACK_TO_NATIVE_SWARM]`），提示宿主立刻把溢出任务转交原生 Swarm。

---

## 可直接复制的规则模板

```markdown
## 算力路由（双引擎分工：快车道原生 vs 后台省额 Gemini.app）

- **快车道原生优先（轻活 / 紧急交互 / 关闭下放时）**：主控负责需求定界、任务拆解、验收、合码、纯 git 操作以及一眼能改完的极微小修改（`≤2` 文件且 `≤40` 行）；当需要零延迟快车道或下放不可用时，直接使用原生 `invoke_subagent` 或原生 `/swarm`。
- **单线重活下放 `grun`（`agymate dock`）**：凡涉及新功能实现、Bug 排查修复、多文件改动（`>2` 文件或 `>40` 行）、批量补单测、重构或深度调研，优先下放本机 `/Applications/Gemini.app`：
  ```bash
  grun run --dir <repo> --brief <brief.md> --model Neon --new-conv --on-full fallback
  ```
- **多模块并行走 `gswarm`（`agymate swarm`）**：当任务可拆为 `2+` 互不重叠 `owned_paths` 的独立切片时，编写 `plan.json`（并行写代码节点一律设 `"worktree": true`、显式写 `"model": "Neon"`，推荐并发 `8–12`，硬上限 `15`），依次执行：
  ```bash
  gswarm validate plan.json --json
  gswarm run plan.json --max-concurrent 12 --on-full fallback --json
  gswarm merge latest --strategy squash --verify-cmd "<验收命令>" --cleanup --json
  ```
- **三态下放开关（`auto` / `on` / `off`）**：用户可通过菜单栏一键切换或执行 `grun mode|auto|on|off`（含 `grun off --quit-app`）随时控制是否下放，主控不得违背当前开关状态强行拉起 Gemini.app。
- **原生回退协议（15 槽位溢出 / 开关关闭，零犹豫接管）**：只要 `grun` / `gswarm` 返回退出码 `20`（`[FALLBACK_TO_NATIVE]`：下放已关闭或 `auto` 模式下 Gemini.app 未运行）或 `21`（`[FALLBACK_TO_NATIVE_SWARM]`：15 槽位已满），或者输出中包含 `overflow_tasks` / `overflow_nodes`，主控**必须零犹豫立即将这些任务或溢出节点改派给 Antigravity 原生 `invoke_subagent` 或原生 `/swarm`**，严禁重试下放或排队死等。
- **无本地仓任务走轻量 Chat / Cloud VM**：纯深度调研、长文起草或媒体生成使用 `grun --chat --brief <brief.md> --out <out.md> --model Neon`（或在 `plan.json` 设 `"chat_mode": true` / `"profile": "cloud-vm"`）。
- **显式模型约束**：`--tier` 仅用于记录不会切换 UI 档位，切模型必须显式传 `--model Neon`（常规开发主力）/ `--model Helium`（极速批处理），仅在确需重推理时显式使用 `--model Carbon`；派发后必要时用 `grun read-model` 核验。
- **任务书与交付协议**：给 Gemini.app 的任务书须写清目标、修改范围、禁止事项与可机验命令；Worker 完成后将结果写入 `.gemini-task/<id>/result.md` 并在最后一行单独写 `DONE`。
- **防递归与零弹窗通道**：在 `.gemini-task` / `.gemini-swarm` 环境下作为 Worker 运行时，严禁递归调用 `grun` / `gswarm` / `agymate dock`；本地文件读写、搜索与命令执行优先走已绑定的 `@gemini-shell-mcp`（`read_files` / `edit_file` / `rg_search` / `host_exec` / `read_log`）。
```
