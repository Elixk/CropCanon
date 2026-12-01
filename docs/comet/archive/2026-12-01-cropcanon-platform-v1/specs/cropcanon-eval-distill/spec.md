# Capability: cropcanon-eval-distill

## Overview

完成 `CropCanon` v1 后端科研闭环的最后拼图：将内存态评测升级为 Postgres 持久化农学 Bench 版本回归引擎，落地 300–500 页农学长专著的可断点续跑滚动记忆蒸馏，并输出冻结的 REST/SSE/数据模型契约文档供下游 UI 设计专项无缝对接。

## Requirements

### Requirement: 持久化农学 Bench 评测与跨版本回归对比
`internal/application/service/evaluation.go` 必须退役 `evaluationMemoryStorage`，通过新增 Postgres 迁移表 `evaluation_runs` 与 `evaluation_case_results` 持久化评测任务、模型/检索配置快照、逐题 `PipelineTrace` 与农学专项指标（引文核验率、数值精确度、不可答拒答率、误拒答率、跨作物污染率、P50/P95 延迟），支持导入 `SugarcaneLit`/`AgriLit`/`CropBridge`/`Stats` 格式数据集并提供跨版本指标 Diff API。

#### Scenario: 评测重启持久化与跨版本指标 Diff
验收：A6
- WHEN 创建并运行两组不同检索配置的农学 Bench 评测任务，随后重启后端服务或重新打开数据库会话
- THEN 两组评测记录与逐题 `PipelineTrace` 完整保留无丢失，且版本对比接口准确返回各农学专项指标的量化差值

### Requirement: 农学长专著滚动记忆蒸馏与断点续跑
`internal/cropcanon/bookdistill/` 必须实现滚动记忆状态机（注入前页尾 600 字 + 近 5 页 gist + 近 8 条笔记 + 每 20 页压缩的 `running_understanding`），结合输入文件 SHA-256 持久化每页检查点，支持作业中断后无损续跑并输出章节结构摘要与 Wiki 初稿。

#### Scenario: 长专著蒸馏中途中断后从检查点无损续跑
验收：A6
- WHEN 对多页农学专著测试样本启动蒸馏并在处理至一半页数时模拟中断重启
- THEN 续跑任务校验文件 SHA-256 后从上次落盘页继续处理，不重复消耗已完成页的 LLM 调用并产出完整终稿

### Requirement: 冻结 v1 后端契约清单与工作流全项验证
必须在 `docs/api/cropcanon-v1-contract.md` 固化 M1–M6 全部面向前端的 REST 端点、SSE 事件结构（`verification`、`agristats`、`source_locators`、`parse_risk`）、能力开关与评测对比契约，并确保 `threel verify --root .` 全项通过。

#### Scenario: 冻结契约完整性与双维工作流校验
验收：A6
- WHEN 检查 `docs/api/cropcanon-v1-contract.md` 并执行 `threel verify --root .`
- THEN 契约文档完整覆盖 M1–M6 全部新增/扩展接口与 JSON/SSE 字段样例，且 `threel verify` 6 项检查（含 Notes 同步、跨文档链接与隐私脱敏）全部退出码为 `0`
