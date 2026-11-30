# m5-graph-wiki-and-academic

子任务归档: cropcanon-platform-v1

本归档仅覆盖以下已确认验收项。Spec 是 Parent 已确认内容的快照，不表示独立 Child Spec 变更或新增验收。

- A5: **M5 农学图谱、Wiki 特化与合规学术源**：Neo4j 农学有向本体抽取、Louvain 社区与研究空白报告及 HippoRAG 2 式段落节点 PPR 排序通过实测；`WikiLintService` 检出矛盾数值页与断链修复候选，`wiki_linkify` 补丁式双链不破坏原正文，`promote-qa` 成功将已核验问答沉淀为 Wiki 页；`academic/` 连接器在合规开放源（OpenAlex/CrossRef/PubMed/arXiv/RSS）下完成 `DOI→arXiv→PMID` 去重与假 PDF 拦截，且静态检查确认 0 灰源、0 禁用 TLS。

[Parent Spec](spec.md) · [来源与原始简报](archive-source.md) · [验收记录](verification.md)
