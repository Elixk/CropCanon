# CONTEXT

项目领域词汇表 —— 本仓库领域概念的唯一事实源。仅在领域术语影响决策（需求质询、编写目标 Spec、架构审查或编写测试）时**按需读取**，不默认全量注入会话。

当前工作流归属与阶段规则见 [三工具共存说明](docs/workflows/THREE_TOOL_WORKFLOW.md) 与 [辅助能力与治理详解](docs/workflows/AUXILIARY_AND_HARNESS_GUIDE.md)。

## Current workflow terms

**Task** (_task_):
显式启动的 Comet Native Change。由 Runtime 管理其阶段状态与 `continuation`；历史任务记录仅作为证据。
_Avoid_: ticket, issue

**Brief** (_task brief_):
当前 Change 的目标、范围、非目标、未决项与验收示例，位于 Runtime 返回的路径。

**Gate** (_gate_):
当前候选必须通过的可执行检查；Runtime 收据记录真实执行结果。

**Evidence** (_evidence_):
当前候选的 Runtime 检查收据与独立 Verifier 验收结论；历史报告不能证明当前通过。
_Avoid_: report

**Contract** (_contract_):
`.trellis/spec/` 中的长期工程约束与 Change 完整目标 Spec 中已确认的目标行为。
_Avoid_: plan

**Child** (_child_):
显式启用 Native Supervisor 时的可独立验证子任务交付单元。
_Avoid_: sub-ticket

**Note** (_engineering decision record_):
位于 `.agents/notes/` 下的工程取舍与备选方案记录；其生命周期独立于任务归档。

**Threel** (_local triad & multi-agent workflow_):
统一驱动 `mini-trellis`、`write-notes-like-deepseek` 与 `Comet Native` 的本地三元协同工作流框架，遵循“只提供上下文与信息，不拦截 agent 行为”原则。

**Fast-Path** (_zero-subprocess short-circuit_):
在当前仓库无活动未归档 Comet 任务时，直接在内存完成状态裁决并跳过路由子进程，将 Hook 响应时间压降至 10ms 以内。

**Start Context Pack** (_start context package_):
运行 `threel start [task]` 自动组装并输出 ≤60 行上下文包（活动任务、交接日志、Top 5 检索命中与已否决标记、anchor-stale 变更列表及三档建议）。

**Claim Leases** (_multi-agent claim leases_):
基于 `.comet/threel-claims.json` 的多智能体写租约登记与路径/资源冲突判定，提供 `threel claim add/release/list` 命令，作为多 Agent 协同凭据，不拦截写入。

**Symbol Anchor & Hash** (_code symbol anchor and hash_):
在 Note 或 Spec 中声明的 `Code-Anchor: <file>#<symbol>[@<hash>]` 锚点，由 `check-anchors.mjs` 校验目标文件与符号真实存在，定义体哈希不一致时提示 `anchor-stale`（仅 warning 不阻断），可通过 `threel anchor refresh` 批量更新回写。

**Complexity Fit** (_owner-fit complexity advisory_):
源码复杂度预检建议：大于 800 行发出架构关注提示，大于 1200 行给出 Owner-Fit 优化建议，作为代码健康参考，不硬阻断写入。

**Repair Track / Retirement Track** (_dual-track governance_):
缺陷修复、架构重构或契约迁移的双轨记录：修复轨说明根因、唯一权威 Owner 与最小修改；退役轨说明旧 Owner、重复分支或兼容层的同切片清理或受控暂留计划。

## Architecture (deep-module vocabulary)

来自 `codebase-design` 的深模块设计词汇表，保持以下七个核心术语语义稳定：

**module** (_module_):
任何具有接口（interface）与实现（implementation）的单元（函数、类、包或跨层切片）。
_Avoid_: component, service

**interface** (_interface_):
调用方正确使用该模块所需知道的全部事实（类型签名、不变量、时序约束、错误模式与配置前提）。
_Avoid_: API, signature

**depth** (_depth_):
接口上的杠杆率：调用方每学习一单位接口所能驱动的有效行为量。
_Avoid_: abstraction level

**seam** (_seam_):
无需修改调用点即可替换或观测行为的接口位置，也是行为测试的唯一挂载面。
_Avoid_: boundary

**adapter** (_adapter_):
在接缝（seam）处满足接口的具体实现角色。
_Avoid_: implementation

**leverage** (_leverage_):
调用方从深度（depth）中获得的能力收益。
_Avoid_: reuse

**locality** (_locality_):
维护者从深度（depth）中获得的集中度收益（改动、知识与验证汇聚在一处）。
_Avoid_: cohesion

## ADR

工程决定使用 [Notes](.agents/notes/) 与项目内置的 `write-notes-like-deepseek` 规则，不额外维护平行的编号 ADR 目录。
