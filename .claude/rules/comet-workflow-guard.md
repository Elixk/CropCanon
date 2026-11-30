# Threel 协同与产物归属规则

统一入口：`node bin/threel.mjs start [task]`、`threel recall <query>`、`threel status`。

## 产物写入归属对照
- 现行契约与规范 -> `.trellis/spec/`
- 调研探索与临时材料 -> `.trellis/research/`
- 开发者个人会话日志与交接 -> `.trellis/workspace/`
- 架构设计决策与技术备选 -> `.agents/notes/`
- 复杂需求生命周期与 brief -> `docs/comet/changes/<change>/`

threel 遵循只提供上下文与信息、不拦截 agent 行为原则；多代理租约用 `threel claim` 登记；验证运行 `node bin/threel.mjs verify`。
遇到疑问请查阅 `docs/workflows/THREE_TOOL_WORKFLOW.md`。
