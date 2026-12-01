# Capability: cropcanon-knowledge-synthesis

## Overview

在 WeKnora 现有 Neo4j 知识图谱、`wiki_ingest*.go` 全栈与 `datasource/connector/` 框架上完成农学领域深度特化：实现有向农学本体、Louvain 研究空白、HippoRAG 2 式增量 PPR 排序、语义矛盾与模糊修链 Wiki Lint、无破坏补丁双链、问答复利回流，以及零灰源合规开放学术文献连接器。

## Requirements

### Requirement: 有向农学图谱本体、Louvain 研究空白与段落节点 PPR
`internal/application/service/graph.go` 与 `internal/cropcanon/graphinsights/` 必须以有向农学本体（`Crop`/`Cultivar`/`GeneQTL`/`Trait`/`PathogenPest`/`AgronomyPractice`/`RegionPolicy` 节点及 6 类有向边）替代开放域抽取，并在 Neo4j 农学图谱上支持 Louvain 社区密度分析、跨社区桥接节点与稀疏知识研究空白（Research Gaps）编译，以及 HippoRAG 2 式“段落节点 + 同义边 + Personalized PageRank”增量多跳检索评分。

#### Scenario: 农学本体入图、Louvain 研究空白与增量 PPR 排序
验收：A5
- WHEN 对农学测试语料执行图谱构建与拓扑洞察任务
- THEN Neo4j 中仅写入符合有向农学本体约束的节点与边，且洞察接口输出可验证的社区密度指标、跨社区桥接点与稀疏研究空白选题列表
- AND 增量新增一篇文献后，段落节点 PPR 可在不重算全局社区摘要的情况下召回多跳相关段落

### Requirement: 专题 Wiki 农学分类、增强 Lint、补丁双链与问答回流
`wiki_ingest_taxonomy.go` 必须采用农学目录骨架并支持章节多级折叠 + SHA-256 缓存；`wiki_lint.go` 在保留现有 6 类结构检查基础上新增 `LintIssueContradiction`（矛盾数值/声明）、`LintIssueOutdatedStandard`（旧版标准）与 Levenshtein+CJK 断链候选修复；`wiki_linkify.go` 支持补丁式双链注入不覆盖原正文；新增 `POST /api/v1/wiki/promote-qa` 将已核验问答经引文重编号后沉淀为专题 Wiki 页。

#### Scenario: 矛盾检测、无破坏双链与问答沉淀闭环
验收：A5
- WHEN `WikiLintService` 扫描包含同一作物指标矛盾数值与断链的测试 Wiki 空间
- THEN 报告准确检出矛盾项与断链修复候选
- WHEN 执行补丁式双链更新与 `POST /api/v1/wiki/promote-qa`
- THEN 原页面非链接正文字节零损坏，且已核验问答生成带重编号引文与出处的新专题页

### Requirement: 合规开放学术文献数据源连接器
`internal/datasource/connector/academic/` 必须实现 `datasource.Connector` 与 `StreamingConnector`，严格限定白名单开放源（元数据：OpenAlex、CrossRef、Semantic Scholar、PubMed/Europe PMC、arXiv 与期刊 RSS；OA 全文：arXiv/PMC/Unpaywall/OpenAIRE，受限文献仅留元数据标 `needs_institution`）；执行 `DOI → arXiv ID → PMID` 级联去重、`Retry-After` 限流、PDF 魔数 + SHA-256 + 首页标题一致性验真与游标增量同步；严禁任何 Sci-Hub/LibGen/Tor/反爬绕过或禁用 TLS 校验代码。

#### Scenario: 学术连接器去重、假 PDF 拦截与合规静态守卫
验收：A5
- WHEN `academic` 连接器从 OpenAlex/CrossRef 同步包含重复 DOI 与返回 HTML 拦截页的模拟/真实文献列表
- THEN 同一文献按规范化 `doi:` `ExternalID` 幂等去重并记录 `field_sources`，假 PDF 被魔数/标题校验拦截不入库
- AND 静态合规扫描确认 `internal/datasource/connector/academic/` 中 `0` 处灰源域名、`0` 处 `InsecureSkipVerify: true` 或反爬绕过依赖
