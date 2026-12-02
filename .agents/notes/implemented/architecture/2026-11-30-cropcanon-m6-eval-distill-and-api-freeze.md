# Agent Note: CropCanon M6 持久化农学 Bench 评测、长专著滚动记忆蒸馏与 v1 后端契约冻结

Status: implemented

Track: dual-track

## Problem

WeKnora 原生评测模块 `internal/application/service/evaluation.go` 仅通过进程内 `evaluationMemoryStorage` 保存任务状态，服务重启或重开数据库会话后评测记录全部丢失；指标层面仅包含通用检索/BLEU/ROUGE 指标，缺少农学科研必需的引文核验率（`citation_verification_rate`）、数值精确度（`numeric_accuracy`）、不可答拒答率（`unanswerable_abstention_rate`）、误拒答率（`false_abstention_rate`）、跨作物污染率（`cross_crop_contamination_rate`）与逐题 `PipelineTrace` 及跨版本回归对比接口。同时，300–500 页农学长专著缺少有界上下文的滚动记忆离线蒸馏与 SHA-256 断点续跑机制，M1–M6 全部后端能力也需要冻结为与真实源码逐字段对齐的 REST/SSE 契约供下游 M7 UI 设计专项消费。

## Decision

评测证据来源、阶段计时、消息核验结果持久化及生产蒸馏后端的现行约束由 [跨栈审查修复](2026-12-02-cropcanon-audit-repair.md) 补充；原规格中仍未实现的范围保持显式开放。

1. **双库同步迁移与持久化评测引擎**：
   - 新增 PostgreSQL 迁移 `migrations/versioned/000135_evaluation_runs.{up,down}.sql` 与 SQLite 迁移 `migrations/sqlite/000052_evaluation_runs.{up,down}.sql`，创建 `evaluation_runs` 与 `evaluation_case_results` 两张持久化表，并在 `internal/database/migration_sqlite_versioned_schema_test.go` 登记双库一致性断言。
   - 在 `internal/application/service/evaluation.go` 中注入 `*gorm.DB` 构建 `evaluationPersistentStore`，持久化每次评测运行的检索/模型配置快照（`config_snapshot`）、聚合指标（`metric_snapshot` + 7 项农学指标列）及逐题 `EvaluationCaseResult`（含 `EvaluationPipelineTrace` 阶段耗时、召回文档作物域/风险状态与 `verifier.VerificationResult` 核验明细）。
   - 在 `internal/application/service/dataset.go` 支持导入 `SugarcaneLit`、`AgriLit`、`CropBridge`、`Stats` 四类 JSON/JSONL 格式农学测试集，并在 `internal/handler/evaluation.go` 暴露 `GET /api/v1/evaluation/compare`、`POST /api/v1/evaluation/runs/compare`、`GET /api/v1/evaluation/runs` 与 `POST /api/v1/evaluation/datasets/import`。
2. **长专著滚动记忆蒸馏与 SHA-256 断点续跑（`internal/cropcanon/bookdistill/`）**：
   - 洁净室实现 `AI-reads-books-page-by-page`（MIT）有界滚动记忆状态机：每页仅向模型注入前页末尾 `600` 字符（`PrevTailRunes = 600`）、近 `5` 页非空主旨（`RecentGistsWindow = 5`）、近 `8` 条农学要点笔记（`RecentNotesWindow = 8`）以及每 `20` 页折叠压缩一次的全局理解（`CompressInterval = 20`）。
   - 每页完成后通过 `.tmp` 原子替换落盘 `<book_id>.checkpoint.json`，记录输入内容 `content_sha256`；中断续跑时强校验 SHA-256（内容被篡改且未传 `reset=true` 时返回 `ErrSHA256Mismatch`），校验通过后严格从 `last_completed_page + 1` 继续，已完成页零重复 LLM 调用，最终汇编出章节大纲摘要（`ChapterOutlineSummary`）与专题 Wiki 初稿（`WikiDraftPage`）。
3. **冻结 M1–M6 后端契约（[cropcanon-v1-contract.md](../../../../docs/api/cropcanon-v1-contract.md)）**：
   - 将 M1–M6 全部 REST 端点、请求/响应 JSON 字段、SSE 事件（`verification`、`agristats`、`source_locators`、`parse_risk`）、能力开关与 MCP 工具契约统一冻结于 `docs/api/cropcanon-v1-contract.md`，作为下游 `cropcanon-ui-v1` 的唯一权威后端接口基线。

## 修复轨 (Repair Track)

- **权威 Owner 归属**：
  - 农学 Bench 评测持久化与跨版本对比唯一权威 Owner：`internal/application/service/evaluation.go`（`evaluationPersistentStore` 统一读写 `evaluation_runs` 与 `evaluation_case_results`）；
  - 农学 Bench 数据集解析与注册唯一权威 Owner：`internal/application/service/dataset.go`（`ParseAgronomyBenchDataset` 与 `DatasetService.ImportDataset`）；
  - 长专著滚动记忆蒸馏与 SHA-256 检查点唯一权威 Owner：`internal/cropcanon/bookdistill/distiller.go`（`Distiller.Distill` 与 `LoadCheckpoint`）。

## 退役轨 (Retirement Track)

- **同切片替换退役**：
  - `internal/application/service/evaluation.go` 内的 `evaluationMemoryStorage` 纯内存评测存储已随 `evaluation_runs` / `evaluation_case_results` 持久化表与 `evaluationPersistentStore` 上线同切片彻底移除，不再保留双轨内存映射。

## Alternatives considered

1. **备选 A：保留 `evaluationMemoryStorage` 作为主存储，仅在评测结束时异步导出 JSON 文件落盘**
   - *最强理由*：无需新增数据库迁移脚本。
   - *否定原因*：多副本或进程崩溃时进行中的逐题 `PipelineTrace` 仍会丢失，且无法按 `tenant_id` 与 `dataset_id` 执行结构化版本查询与多租户隔离校验；同时违背退役 `evaluationMemoryStorage` 的架构承诺。
2. **备选 B：长专著蒸馏直接将整本 300–500 页专著一次性塞入超长上下文窗口**
   - *最强理由*：只需单次 LLM 调用，实现简单。
   - *否定原因*：300–500 页农学专著含大量品种表型与区域试验参数，全量塞入单次请求会出现严重的中间章节注意力衰减（Lost-in-the-Middle），且一旦中途超时失败将损失全部 Token 成本；有界滚动记忆窗口（600 字页尾 + 5 页 gist + 8 条笔记 + 20 页压缩）配合每页 SHA-256 原子检查点，使单页提示词长度恒定且支持任意页中断无损续跑。

## Consequences

- `evaluation_runs` 与 `evaluation_case_results` 在 PostgreSQL 与 SQLite 双方言迁移下保持 100% Schema 同步，评测结果与逐题 `PipelineTrace` 跨进程重启零丢失，`CompareEvaluationRuns` 可精确输出 7 项农学指标与 6 项检索指标的量化差值及逐题退化/改善分类。
- `internal/cropcanon/bookdistill` 在任意页中断后重跑仅对剩余未完成页发起 LLM 调用，并在输入文件发生变动时通过 SHA-256 校验主动拦截脏检查点复用。
- M1–M6 后端代码与 `docs/api/cropcanon-v1-contract.md` 契约完全冻结，可无缝交棒下游 M7 UI 设计与重构专项（`cropcanon-ui-v1`）。
