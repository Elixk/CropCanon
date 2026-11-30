# m6-eval-distill-and-api-freeze

子任务归档: cropcanon-platform-v1

本归档仅覆盖以下已确认验收项。Spec 是 Parent 已确认内容的快照，不表示独立 Child Spec 变更或新增验收。

- A6: **M6 持久化农学评测、专著蒸馏与契约冻结**：评测任务与逐题 `PipelineTrace` 持久化至 Postgres 且重启不丢失，支持导入农学 Bench 数据集并输出跨版本指标对比；长专著滚动记忆蒸馏支持从 SHA-256 检查点无损续跑；冻结的 `docs/api/cropcanon-v1-contract.md` 覆盖全部 M1–M6 REST/SSE 契约且 `threel verify --root .` 全项通过。

[Parent Spec](spec.md) · [来源与原始简报](archive-source.md) · [验收记录](verification.md)
