---
name: threel
description: Local triad workflow orchestrating mini-trellis memory, write-notes-like-deepseek architectural decisions, and Comet Native change tasks. Use when starting or continuing work, checking context, triaging task scope, coordinating parallel agents, or verifying workflow standards.
---

# Threel 工作流操作指南

threel 统一驱动三元协同（mini-trellis 记忆、Notes 决策、Comet 任务），为 agent 提供完整上下文与执行信息，具体工程判断由 agent 自行做出。

## 一、工作循环

### 1. 开始任务
开始处理任务前，运行 `threel start "<任务描述>"` 获取紧凑上下文包并阅读以下内容：
- **活动任务**：检查是否存在活跃的 Comet change；
- **交接日志**：阅读 `.trellis/workspace/` 中的最新会话目标与状态；
- **相关上下文**：查看命中的现行规范、历史调研与已否决方案（标有 `[rejected]`）；
- **变更符号锚点**：核对与任务相关的代码锚点状态。

### 2. 判断规模
根据改动影响自主评估任务规模（档位为建议性分流）：
- **轻量修改**：单文件局部修复、样式微调、常规单测，直接修改代码与测试，运行测试验证后完结；
- **架构决策**：改变跨模块契约、接口、持久化格式或测试策略时，先运行 `threel recall "<关键词>"`，再 Call the Skill tool with "write-notes-like-deepseek" 撰写或就地更新 Note，记录真实备选与代价；涉及重构与修复时同步声明双轨治理（修复轨与退役轨）；
- **长程特性**：跨工作树并行开发、大型阶段性迭代或需独立只读验收时，Call the Skill tool with "comet-native" 启动或恢复任务。

### 3. 进行中协同
- **多 Agent 并行**：多个 agent 同时工作时，运行 `threel claim add --worker <id> --paths <路径...>` 登记写入租约；任务完成后运行 `threel claim release --worker <id>` 释放；
- **符号级锚点**：在 Note 中为关键函数或类声明 `Code-Anchor: path/to/file#symbol`，实现变化后运行 `threel anchor refresh` 自动更新锚点哈希；
- **按需检索**：需要更多历史背景或规范时，运行 `threel recall "<主题>"`，或 Call the Skill tool with "mini-trellis-session-insight"。

### 4. 完工收尾
- **双维机械化验证**：改动完成后运行 `threel verify`（等价 `npm run verify:workflows`），确保笔记格式、跨文档链接、符号锚点与脱敏检查通过，并运行项目自身的业务功能测试；
- **记录会话**：产生可复用结论或交接时，Call the Skill tool with "mini-trellis-remember" 保存记录；
- **规范晋升**：确认长期有效的工程边界与跨会话约定，Call the Skill tool with "mini-trellis-update-spec" 晋升为 `.trellis/spec/` 规范；
- **状态迁移**：实现完毕且验证通过后，将 Note 从 `proposed` 迁移到 `implemented`。

## 二、“什么写到哪里”归属对照表

| 产物内容 | 唯一归属位置 | 说明 |
| :--- | :--- | :--- |
| **长期工程约定与规范** | `.trellis/spec/` | 通过 mini-trellis 维护，保持简短、真实与高权威 |
| **技术调研与实验证据** | `.trellis/research/` | 探索性调查、测试数据与排查结论 |
| **开发者日志与会话交接** | `.trellis/workspace/` | 记录简短会话交接，链接原始产物，避免大段正文冗余 |
| **架构决策与备选方案** | `.agents/notes/` | 记录为什么选择、真实备选代价及双轨治理方案 |
| **活动需求与验收规格** | Comet `brief.md` / `specs/` | 管理需求生命周期与阶段验收状态 |

## 三、用户调用技能建议指南

当遇到对应场景时，可主动向用户建议运行以下斜杠命令：
- 需求存在阻塞性未决项或需深度质询：建议用户运行 `/intent-refine` 或 `/task-clarifier`；
- 涉及高风险或单向门决策：建议用户运行 `/judgment-redteam` 进行红队反方推演；
- 模块职责混杂或调用方认知负担过重：建议用户运行 `/abstraction-uplift`；
- 交付前需进行整洁度对齐与多余痕迹清理：建议用户运行 `/neat-freak`；
- 准备换班或跨会话交接：建议用户运行 `/session-handoff-prompt` 生成交接 prompt；
- 需独立进行 Comet 规格审查：建议用户运行 `/comet-review`。

## 四、深入参考

- 任务分流、双轨治理与 Note 生命周期：[references/task-triage-and-notes.md](references/task-triage-and-notes.md)
- 多代理租约与写锁协同：[references/multi-agent-claims.md](references/multi-agent-claims.md)
- 符号级代码锚点与验收流水线：[references/anchors-and-verification.md](references/anchors-and-verification.md)
