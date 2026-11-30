# specs/cropcanon-agristats/spec.md

# Capability: cropcanon-agristats

## Overview

在 `internal/cropcanon/agristats/` 下基于 WeKnora 已引入的 `duckdb-go/v2` 构建多表确定性农业统计查询引擎，解除原生 `chat_pipeline/data_analysis.go` 仅能分析检索后单文件 `dataFiles[0]` 的限制，为产量、面积、单产、区域对比与时间区间查询提供 100% 精确数值与图表载荷，并在非规范统计场景下无损回退。

## Requirements

### Requirement: 多统计表规范目录与多表 Join 规划
`internal/cropcanon/agristats/registry.go` 与 `planner.go` 必须支持注册多张规范农业统计表及维度/指标/单位元数据与表间 Join 键图，自动依据查询特征（国家、东盟、分省、作物、年份区间、产量/面积/单产）完成目标表路由与多表关联 SQL 构造。

#### Scenario: 多表路由、区域口径优先级与跨表单位换算
验收：A4
- WHEN 用户查询中国分省统计、东盟国家排名、年份区间（`BETWEEN`）极值或需跨表换算面积/产量/单产单位的 `STATS-01..08` 与扩展回归题
- THEN `agristats` 正确执行分省压过国家别名、东盟优先路由、动态 `LIMIT` 与统一单位换算
- AND 返回结果与标准真值集达成 100% 数值一致（误差为 0 或在口径规定小数精度内）

### Requirement: 结构化统计图表载荷与单表无损回退
`chat_pipeline/data_analysis.go`（`PluginDataAnalysis`）与 `agent/tools/data_analysis.go` 必须优先调用 `agristats` 确定性引擎，输出包含精确明细行、审计 SQL、来源表/年份口径与前端可直接渲染的图表 Spec JSON（`AgriStatsResult`），并通过 MCP 暴露 `cropcanon_agristats_query`；对未命中规范统计目录的普通临时上传 CSV/XLSX 查询，必须无损回退原通用单表 DuckDB 分析路径。

#### Scenario: 规范统计直出结构化载荷与非规范表格回退
验收：A4
- WHEN 对话命中已注册农业统计表查询
- THEN 流式响应携带结构化 `AgriStatsResult`（明细表 + 执行 SQL + 出处 + 图表 Spec）且不依赖模型自由拼接估算数字
- WHEN 用户针对未注册的临时实验 CSV 文件发起探索性分析
- THEN 系统平滑回退至原有通用 DuckDB 单表分析工具并正常返回结果


# specs/cropcanon-eval-distill/spec.md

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


# specs/cropcanon-foundation/spec.md

# Capability: cropcanon-foundation

## Overview

建立 `CropCanon` 基于 `WeKnora v0.9.0` 的工程发行基线：通过能力开关收起无关企业商业表面，原生集成 `opencode-go` 与本地 `mac2` 嵌入/重排模型网关，预置农学领域默认智能体，并提供可复现的 Linux amd64 构建与容器隔离编排。

## Requirements

### Requirement: CropCanon 能力开关收口
系统在 `cropcanon` 发行配置下，必须通过 `internal/handler/deployment_capabilities.go` 默认关闭非农学企业能力（`organizations`、`integrations.im`、`integrations.embed`、`settings.sandbox` 及子项），且不破坏底层 `internal/container/container.go` 依赖注入与既有基础路由。

#### Scenario: 能力接口返回 CropCanon 收口快照
验收：A1
- WHEN 客户端在 `cropcanon` 发行配置下请求 `GET /api/v1/system/capabilities`
- THEN 响应状态为 `200` 且 `edition` 为 `cropcanon`
- AND `organizations`、`integrations.im`、`integrations.embed`、`settings.sandbox` 的 `supported` 字段均为 `false`
- AND `agents`、`integrations.mcpserver`、`settings.mcp` 保持 `true`

### Requirement: 原生模型推理网关与本地加速节点 Provider
系统必须在 `internal/models/providers/` 下原生提供 `opencode_go`（支持自定义 `User-Agent`、每会话稳定 `x-opencode-session`、`reasoning_effort` 与 `reasoning_content` 兼容）与 `local_crop_inference`（支持 `mac2` OpenAI `/v1/embeddings` 与 `/v1/rerank` 协议），且所有敏感凭据字段标记 `Secret: true` 严禁在 API 响应或日志中回显明文。

#### Scenario: opencode-go 请求头注入与短 JSON 直出
验收：A1
- WHEN 使用 `opencode_go` Provider 发起带 `reasoning_effort: "low"` 的对话请求
- THEN 发往上游的 HTTP 请求包含非空 `User-Agent` 与稳定会话 `x-opencode-session` 头
- AND 模型返回内容正确分离或透传 `reasoning_content` 且不破坏结构化 JSON 输出
- AND 查询模型配置接口返回的密钥字段已脱敏，不含明文 API Key

### Requirement: 农学领域内置智能体与隔离部署基线
系统必须在 `internal/types/builtin_agent_config.go` 中预置 3 个 CropCanon 内置智能体（农学科研问答、农业统计分析、`ParseRisk` 审计复核），并在 `config/cropcanon.yaml` 与 `deploy/docker-compose.cropcanon.yml` 中使用独立子网与端口段支持 Linux amd64 容器化构建与测试。

#### Scenario: 农学内置智能体初始化与隔离编排校验
验收：A1
- WHEN 服务加载 `config/cropcanon.yaml` 启动或执行配置单测
- THEN 3 个 CropCanon 内置智能体配置校验通过并可按角色绑定检索与工具权限
- AND `deploy/docker-compose.cropcanon.yml` 通过配置校验且端口与默认 WeKnora / 原版 RAGFlow 集群完全隔离


# specs/cropcanon-ingestion-quarantine/spec.md

# Capability: cropcanon-ingestion-quarantine

## Overview

构建面向农业科研文献的质量感知文档摄取、解析路由与数据库级 `ParseRisk` 隔离能力：覆盖入库前置坏文件/CAJ 校验、DOCX OMML/Symbol PUA/MHT 还原、PDF 5 路页路由与 VLM 降级、外置 `GROBID`/`MinerU` 接入，以及在 ParadeDB BM25 与 pgvector 双路径强制执行数据库级排除过滤。

## Requirements

### Requirement: 入库前置质检与知网 CAJ 拦截
`docreader/parser/preflight.py` 必须在进入重解析前执行纯 CPU 质检：校验 `%PDF`/`%%EOF` 魔数、拦截 `<50KB` 或 `<=1` 页的疑似封面/错误页、识别知网 `CAJ`/`KDH`/`NH`/`TEB` 文件头并返回明确转码提示，以及扫描解析产物中的 `U+FFFD` 与不可打印字符比率。

#### Scenario: 前置质检拦截损坏 PDF 与知网 CAJ 文件
验收：A2
- WHEN 入库管线收到缺少 `%PDF` 魔数的 HTML 拦截页或 `<50KB` 单页预览文件
- THEN `preflight` 拒绝入库并返回可诊断的结构化错误码，不写入无效切片
- WHEN 收到含 `CAJ`/`KDH`/`NH`/`TEB` 文件头的文献
- THEN 返回明确的 CAJ 格式识别提示与转码指引，不静默产生乱码切片

### Requirement: Word OMML、Symbol PUA 与 afchunk.mht 还原
`docreader/parser/` 必须复用 MIT `docling` 的 OMML→LaTeX（`omml_converter.py`）与 Word Symbol/PUA 字符映射（`symbol_fonts.py`）升级 `docx2_parser.py`，并在标准 DOCX 正文为空但存在 `afchunk.mht` 时触发回退提取。

#### Scenario: 含 OMML 公式与 Symbol PUA 的 Word 文献准确还原
验收：A2
- WHEN 解析包含 OMML 数学公式、Symbol PUA（`U+F000–F0FF`）字符或 `afchunk.mht` 嵌入内容的 `.docx` 测试样本
- THEN 输出的 Markdown 完整保留 LaTeX 公式与正确农学符号，且 `afchunk.mht` 文档不再产生 `0` 切片

### Requirement: PDF 5 路质量感知页路由、外置引擎与按页视觉兜底
`docreader/parser/pdf_parser.py` 必须将页分类升级为 `TEXT`/`TABLE`/`GARBLED`/`SCAN`/`GRAPHIC` 5 路路由，引入 span 级 PUA 阈值（`pua_count >= 2` 且连续 `>= 2` 或占比 `>= 5%`）与中英文乱码判定；盲区页走 150dpi 分批 VLM 转录（失败自动对半拆批），无法修复的页写入 `parse_risk=true` 与 `risk_reasons`。Go 侧 `docparser/engines.go` 新增外置 HTTP `grobid` 引擎（TEI XML 章节树与 `References` 剥离）并保留 `mineru` 外置边界；Agent 新增 `read_vision_page` 工具供问答期按页核查。

#### Scenario: PUA 乱码页与原生学术 PDF 按质路由与降级
验收：A2
- WHEN 解析含 PUA 乱码或扫描页的农学专著样本
- THEN 正常文本页直出并保留 `[0,1]` 归一化 BBox，坏页自动触发 VLM 补救或在 VLM 不可用时显式标记 `parse_risk=true` 与原因（绝不静默丢页）
- WHEN 对原生电子英文论文启用外置 `grobid` 引擎
- THEN 提取出章节树元数据并将 `References` 参考文献区标记分离，外置服务不可用时显式报错或按策略降级

### Requirement: ParseRisk 元数据落盘与数据库级双路径零泄漏隔离
`knowledge_process.go` 在解析完成后必须将 `parse_risk`、`parse_quality_score`、`risk_reasons` 写入 `Knowledge.Metadata` 并为风险文档绑定隔离 `TagID`。`internal/types/retriever.go` 必须扩展 `ExcludeTagIDs`，且 `internal/application/repository/retriever/postgres/repository.go` 的 `KeywordsRetrieve`（ParadeDB BM25）与 `VectorRetrieve`（pgvector）必须在 SQL `WHERE`（`LIMIT TopK` 之前）同时执行 `ExcludeKnowledgeIDs` 与 `ExcludeTagIDs` 过滤。

#### Scenario: audit_mode 关闭与开启时的双路径隔离验证
验收：A2
- WHEN 知识库同时包含正常甘蔗文献与标记为 `ParseRisk` 的扫描乱码文献，且请求 `audit_mode=false`
- THEN `KeywordsRetrieve`（ParadeDB BM25）与 `VectorRetrieve`（pgvector）返回的候选切片中 `ParseRisk` 文档数量均为 `0`
- WHEN 同一查询将 `audit_mode` 切换为 `true`
- THEN `ParseRisk` 文献可被正常召回并在结果元数据中显式携带 `parse_risk: true` 与风险说明


# specs/cropcanon-knowledge-synthesis/spec.md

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


# specs/cropcanon-retrieval-verification/spec.md

# Capability: cropcanon-retrieval-verification

## Overview

在 WeKnora `chat_pipeline` 插件总线与新建 `internal/cropcanon/{taxonomy,router,verifier}` 包中实现农业领域检索路由、本体同义词非侵入扩展、按需 SAG2 无嵌入多跳扩展、DPP/版本/时效重排、多轮稳定 `[S1]` 引用与前后双防幻觉核验，并向 SSE 流输出标准化核验事件。

## Requirements

### Requirement: 多作物知识库路由、版本排除与本体同义词扩展
`chat_pipeline/crop_domain_route.go`（`DOMAIN_ROUTE`）必须识别查询涉及的作物范围：单作物查询仅检索对应作物库与公共农学库（硬隔离他作物库）；显式跨作物比较查询才桥接多个作物库；默认排除 `ParseRisk` 标签与 `version_status=superseded` 旧版标准。`query_expansion.go` 必须接入 `internal/cropcanon/taxonomy`（编译自 `Planteome` 性状本体与甘蔗自建词典），对拉丁学名、中英文俗名与性状简称执行非侵入加权扩展（原精确词保持最高权重）。

#### Scenario: 单作物隔离、跨作物桥接与学名俗名召回
验收：A3
- WHEN 用户提问仅涉及甘蔗（如 *Saccharum officinarum* 宿根矮化病）且未显式对比其他作物
- THEN 领域路由器将检索范围收敛至甘蔗与公共库，不混入水稻/玉米分库切片，且排除旧版废止标准
- WHEN 查询仅使用拉丁学名或英文性状简称（如 `GrLng`）
- THEN 同义词扩展补充对应中英文俗名检索词，召回中英文相关片段且不降低原精确词排序

### Requirement: 按需 SAG2 多跳扩展、DPP 多样性重排与大纲树导航
`chat_pipeline/multihop_sag2.go` 在 `EnableMultiHop=true` 或复杂跨作物问句时，必须直接复用 ParadeDB BM25 与已配置 Reranker 执行“种子打分→稀有桥接词激活→交错召回→共享上下文终评”，并强制实施单问打分预算上限与异常 fail-open 保序降级。`rerank.go` 必须支持 DPP 多样性重排（限制同页切片挤占）与轻量时效加权。Agent 必须新增 `doc_outline` 工具支持按文档目录树下钻阅读。

#### Scenario: 多跳预算控制、故障降级与多样性重排
验收：A3
- WHEN 复杂多跳查询触发 `multihop_sag2` 且 Reranker 模拟超时或达到单问打分上限
- THEN 插件立即停止扩展并 fail-open 保留首轮有效检索结果，不阻塞问答链路
- WHEN 同一 PDF 页面命中超过阈值的多个相邻切片
- THEN DPP 多样性重排提升跨页/跨文献证据覆盖度而非让单页独占 Top-K

### Requirement: 前后双防幻觉核验门禁与 SSE 结构化核验载荷
`chat_pipeline/evidence_gate.go`（`EVIDENCE_GATE`）必须在调用 LLM 生成前核查证据对目标实体/属性的覆盖度，完全缺乏有效证据或越界时直接短路拒答并严禁将未披露数值推算为 `0`。`citation_sources.go` 维护多轮首见稳定 `[S1]` 证据注册表。`chat_pipeline/answer_verify.go`（`ANSWER_VERIFY`）必须在流式生成后逐句核验 70 字符规范化原句重叠、数值与编码锚点、`1/1e3/1e6/1e9` 量级 1% 容差及否定词翻转（并预留可选 `LettuceDetect` HTTP Hook），最终通过 SSE 发送 `verification` 事件（标注 `supported` / `unsupported` / `abstained`，拒答时清空引用）。

#### Scenario: 四类幻觉测试桩拦截与核验态输出
验收：A3
- WHEN 分别输入构造的数值篡改、10 倍量级误差、否定词翻转与无证据 4 类测试桩
- THEN `EVIDENCE_GATE` 在无证据场景直接触发拒答并清空引用列表
- AND `ANSWER_VERIFY` 对数值篡改、量级偏差与否定翻转 100% 标为 `unsupported` 并附具体冲突证据项，经 SSE 推送标准 `verification` 载荷
