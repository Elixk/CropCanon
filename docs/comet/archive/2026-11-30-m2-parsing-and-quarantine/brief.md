# m2-parsing-and-quarantine

子任务归档: cropcanon-platform-v1

本归档仅覆盖以下已确认验收项。Spec 是 Parent 已确认内容的快照，不表示独立 Child Spec 变更或新增验收。

- A2: **M2 解析质检与 `ParseRisk` 零泄漏**：`docreader` 通过坏 PDF/知网 CAJ 前置拦截、DOCX OMML+Symbol PUA+MHT 还原、PDF 5 路页路由（含 PUA 阈值与 VLM 降级）及外置 `GROBID`/`MinerU` 路由验证；对标记 `ParseRisk` 的文档，在 `audit_mode=false` 下 ParadeDB BM25（`KeywordsRetrieve`）与 pgvector（`VectorRetrieve`）两条路径召回恒为 `0`，在 `audit_mode=true` 下可召回并携带风险标。

[Parent Spec](spec.md) · [来源与原始简报](archive-source.md) · [验收记录](verification.md)
