<!-- THREEL:START -->
## 本地三元协同与多智能体编排（Threel）

本目录使用 `threel` 统一驱动三元协同（mini-trellis 记忆、Notes 决策、Comet 任务）。
- 统一入口：运行 `threel start "<任务>"`（或 `node bin/threel.mjs start`）获取上下文包与分流建议。
- 产物写入归属对照：
  - 现行契约规范 -> `.trellis/spec/`；探索调研 -> `.trellis/research/`；交接日志 -> `.trellis/workspace/`
  - 架构决策取舍 -> `.agents/notes/`（write-notes-like-deepseek）；活动需求生命周期 -> Comet Native
- 协同原则：只提供上下文与信息，不拦截 agent 行为；多代理写租约用 `threel claim` 登记。
- 双维验收：运行 `npm run verify:workflows`（等价 `node bin/threel.mjs verify`）与业务功能测试。
- 详见 [共存与使用说明](docs/workflows/THREE_TOOL_WORKFLOW.md) 与 [辅助指引](docs/workflows/AUXILIARY_AND_HARNESS_GUIDE.md)。
<!-- THREEL:END -->

<comet-ambient-resume>
<!-- Managed by Comet. Edits inside this block may be replaced by comet init/update. -->
<!-- Contract: comet.resume_probe.v2 -->

## Comet Ambient Resume

在这个仓库中，开始处理需要改动或调查的任务前，如果可能存在活跃 Comet workflow，把当前用户请求传入只读探针：`comet resume-probe . --stdin --json`。

- 如果用户通过宿主明确调用任意 Comet Skill（例如 `@comet`、`/comet`、`@comet-native` 或 `/comet-hotfix`），显式调用优先于本恢复协议；不要运行 resume probe，直接进入被调用的 Skill。
- 如果用户通过宿主明确调用的是非 Comet 的 Skill 或斜杠命令，任务意图已由该调用明确：不要运行 resume probe，直接执行该 Skill。
- 如果你正在 Comet 流程内（包括正在等待用户回复你在流程中提出的问题），不要运行 resume probe；把这类回复（例如方案/选项选择）当作当前 change 的继续，直接按用户的选择推进。
- 只信任返回的 `workflow`、`skill` 和 `entrySource`；它们只由项目配置或无配置兼容回退决定。不得扫描或切换另一套 workflow。
- 如果 probe 返回 `auto_resume`，简短说明选中的 active change，并进入 `nextCommand` 指向的永久入口。不要把状态命令当作恢复入口直接推进。
- 如果 probe 返回 `ask_user`，只问一个简短问题并等待用户回复。
- 如果当前请求未明确调用 Comet Skill，且 probe 返回 `out_of_scope` 或 `none`，不要进入 Comet workflow。
- `out_of_scope` 或 `none` 只表示不要因为这个新请求进入 Comet workflow；它绝不表示要暂停或退出一个已在进行的 Comet 流程。
- 如果配置或状态无效且没有 `nextCommand`，停止并报告原因；不要猜测另一个 workflow。
- 不能只因为存在 active change 就把无关任务挂到该 change。Native 的未提交改动由 Native 入口检查，不由探针自动归因。
</comet-ambient-resume>
