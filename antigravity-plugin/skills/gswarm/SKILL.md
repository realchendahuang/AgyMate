---
name: gswarm
description: 用本机 Gemini.app 独立额度池跑多 Agent DAG Swarm（推荐 8–12 路并发，硬上限 15 路；自动 worktree 隔离 + 可选对抗审查 + 2 轮熔断 + 验绿原子合码），把 Antigravity / Codex / Claude Code 主控配额消耗压到最低。
---

# `/gswarm` — Gemini.app 高并发多 Agent 编排（DAG + Worktree）

> 核心目标：**主控只做大脑（拆解、派活、验收、拍板），将实现、批量单测、重构与媒体产出并发下放至本机 Gemini.app 独立额度池（推荐 8–12 路并发，硬上限 15 路）**。
> 命令：`gswarm`（=`agymate swarm`）、`grun`（=`agymate dock`）。全程**后台静默执行不抢焦点**，不打断前台 IDE 或阅读窗口。

## 标准 5 步执行流

1. **快速定界（主控避免通读大仓）**
   - 仅看目录骨架、`git status` 与核心接口，将任务拆为 2–12 个**互不重叠 `owned_paths`** 的独立节点，并明确可机验的测试命令。
   - 确认仓库已挂载：`grun resolve-mount --dir <repo>`（未挂载则先在 Gemini.app「设置 → 任务 → 关联的文件夹」添加顶层父目录）。
2. **编写 `plan.json`（显式模型 + Profile + Worktree）**
   - **显式模型**：在每个节点显式写 `"model": "Neon"`（常规开发主力）或 `"model": "Helium"`（高速批处理），仅在确需重推理时使用 `"model": "Carbon"`。
   - **4 大 Profile**（`code|ops|creative|cloud-vm`）：纯云端 Python/文件导出任务用 `"profile": "cloud-vm"`；纯文案/生图/视频/作曲节点可设 `"chat_mode": true`（自动跳过 git worktree），搭配 `tool` / `notebook` / `gem`。
   - **内置模板**：`gswarm init --out plan.json --template code|ui-audit|content-media`。
   - 并行写代码节点一律设 `"worktree": true`；`"review"` 默认关闭，仅在需要独立交叉审查时启用。
3. **静态校验 + 并发派发**
   ```bash
   # 按需切换下放模式（auto 自动跟随 App / on 强制开启 / off 关闭走原生；支持 --quit-app）
   grun mode | grun auto | grun on | grun off [--quit-app]

   gswarm validate plan.json --json
   gswarm run plan.json --max-concurrent 12 --on-full fallback --json
   ```
   - `--on-full fallback|queue` 控制 15 槽位满时的行为：默认 `fallback`（吃满剩余槽位，超出部分立刻返回 `overflow_nodes` 交由原生 Swarm 接管），也可按需指定 `queue` 排队等待。
   - 扁平无依赖且无需自动合并的批处理，可直接用 `grun batch --spec tasks.json --on-full fallback --json && grun watch --batch <batch_id> --json`。
4. **运行中盯盘、纠偏与断点续跑**
   - 查状态 / 留言板：`gswarm status latest`、`gswarm board latest --tail 30`
   - 单任务透视：`grun peek <task_id>`
   - 部分失败或修正后仅续跑未完成节点：
     `gswarm resume latest --max-concurrent 12 --json`
   - 退出码 `3`（开启 review 且 2 轮熔断 `needs_human`）：读取 `board` 摘要，向用户呈现 2–3 个决策选项。
5. **验绿原子合码与清理**
   ```bash
   gswarm merge latest --dry-run --json
   gswarm merge latest --verify-cmd "<验收命令>" --cleanup --json
   ```
   - 若验收命令失败，`gswarm merge` 会自动 `git reset --hard` 回滚并保留 worktree 供排查。
   - 侧栏会话累积过多时执行：`grun gc --max-age-hours 6 --keep 15`。

## 原生回退协议（硬约束）
- 只要 `grun` / `gswarm` 退出码为 **`20`**（`[FALLBACK_TO_NATIVE]`：开关关闭或 `auto` 模式下 Gemini.app 未运行）或 **`21`**（`[FALLBACK_TO_NATIVE_SWARM]`：15 槽位已满），或者输出中包含 `overflow_tasks` / `overflow_nodes`，宿主 AI **必须零犹豫立即将这些任务或溢出节点交给 Antigravity 原生 `invoke_subagent` 或原生 `/swarm` 执行**，禁止重试下放或排队死等。

## 进阶参考
- 完整 `plan.json` 字段、内置模板与合码护栏：[../gemini-app/references/swarm-playbook.md](../gemini-app/references/swarm-playbook.md)
- 4 大 Profile、`--chat` + 6 工具、`media`/`gc`/`perf`：[../gemini-app/references/capabilities.md](../gemini-app/references/capabilities.md)
- 退出码、`needs_attention` 与 `shell-mcp` 排障：[../gemini-app/references/troubleshooting.md](../gemini-app/references/troubleshooting.md)
