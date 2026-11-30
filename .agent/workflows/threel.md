---
description: Threel 本地三元协同与多智能体编排工作流
globs: *
---

# /threel 工作流执行指南

启动三元协同（mini-trellis + write-notes-like-deepseek + Comet Native）：
1. 统一入口：`threel start [task]`（获取上下文与分流建议）、`threel recall <query>`、`threel status`。
2. 写入归属对照：
   - 现行契约规范 -> `.trellis/spec/`；调查与技术探索 -> `.trellis/research/`；个人会话交接 -> `.trellis/workspace/`
   - 架构决策与取舍 -> `.agents/notes/`（通过 write-notes-like-deepseek）；活动长程需求 -> Comet Native brief/change
3. 协同原则与验收：只提供信息与上下文建议，不拦截行为；完工运行 `threel verify` 与业务自测。详见 `docs/workflows/THREE_TOOL_WORKFLOW.md`。
