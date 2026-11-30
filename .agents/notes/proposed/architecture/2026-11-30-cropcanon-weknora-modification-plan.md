# Agent Note: CropCanon 基于 WeKnora v0.9.0 的细粒度二开架构与模块改造规划

Status: proposed

Track: dual-track

## Problem

`CropCanon` 以 `Tencent/WeKnora v0.9.0`（MIT，`f17ee8a8d`）为工程底座，面向作物科学/农业科研文献与统计数据问答。对照既有实机基线（[ACCEPTANCE.md](../../../../docs/ops/ACCEPTANCE.md)）与源码精读，原生 WeKnora v0.9.0 存在六类阻碍农业科研落地的结构性短板：

1. **解析层缺少质量感知与风险隔离**：`docreader/parser/pdf_parser.py:193` 的 `_classify_page` 仅依据图像面积占比与字符数判定扫描页，无 span 级 PUA 乱码识别、中文农学坏字检测、Word OMML 深度公式还原、学术 `References` 剥离与 `ParseRisk` 隔离标注；且入库缺少坏 PDF / 知网 `CAJ` 前置拦截。
2. **检索隔离在 BM25 路径存在过滤缺口**：`internal/types/retriever.go:40-62` 的 `RetrieveParams` 虽定义了 `ExcludeKnowledgeIDs`，但 `internal/application/repository/retriever/postgres/repository.go:225-290` 的 `KeywordsRetrieve`（ParadeDB BM25）未应用 `ExcludeKnowledgeIDs` 与排除标签条件，无法保证 `ParseRisk` 或已废止旧标准在关键词召回中的零泄漏隔离。
3. **查询扩展与多跳召回偏通用弱领域**：`internal/application/service/chat_pipeline/query_expansion.go` 仅在低召回时删停用词与重排词序，不理解拉丁学名、中英文作物俗名、基因/QTL 符号与农学性状本体；缺少多作物硬隔离/跨作物桥接及按需多跳检索。
4. **农业统计查询局限于单文件自由 SQL**：`internal/application/service/chat_pipeline/data_analysis.go` 虽复用 `duckdb-go/v2`，但仅在检索后针对首个文件 `dataFiles[0]` 由 LLM 自由生成 SQL，缺少多表 Join 规划、区域/东盟/分省口径优先级与单位换算守卫（前序 `STATS-01..08` 自由路由仅 `48.4%`，确定性引擎达 `100%` / P50 `112.4 ms`）。
5. **缺少生成前证据门禁与生成后数值/引文真值核验**：`internal/application/service/chat_pipeline/citation_sources.go` 仅组织 `chunk://N` 句柄，无生成前属性覆盖门禁，也无生成后 70 字符原句核验、量级容差数值核验、否定词校验与 `N/A` 禁推算约束。
6. **农学图谱/Wiki、学术摄取与评测缺少领域闭环**：WeKnora 已具备基础 `wiki_ingest*.go`、`WikiLintService`（6 类结构检查）与 Neo4j `graph.go`，但抽取本体为开放域、缺少语义矛盾检测、Louvain 研究空白、无破坏双链补丁、Query-to-Wiki 回流；数据源连接器全为企业办公软件（飞书/钉钉/Notion），缺少合规开放学术源；评测服务 `internal/application/service/evaluation.go` 仅内存态，无法持久化农学 Bench 回归。

同时已确认：**新版 UI 视觉与排版设计排在全部后端功能完善并验收之后的最终阶段（届时走用户的 `design` 工作流）**。因此功能施工期仅做最小后端 API/SSE 契约暴露与能力开关收口，不提前改造视觉样式。

## Proposal

采用**“高内聚接缝原生内化（Go 主链路）+ 重算力/重解析外置进程边界（Python `docreader` / HTTP 服务）+ 非农学面先开关收口后择机退役 + UI 压轴重构”**的总体改造方案，沿 WeKnora v0.9.0 既有 5 个稳定接缝实施 6 大功能域改造，并预留第 7 阶段为 UI 设计专项。

### 总体修改原则与接缝地图

- **接缝 1 — 能力开关与模型网关**：`internal/handler/deployment_capabilities.go`、`internal/models/providers/`、`config/`
- **接缝 2 — 解析注册与文档质检**：`internal/infrastructure/docparser/engine_registry.go`、`docreader/parser/`、`internal/application/service/knowledge_process.go`
- **接缝 3 — 数据库级隔离过滤**：`internal/types/retriever.go`、`internal/application/repository/retriever/postgres/repository.go`、`internal/types/knowledge.go`
- **接缝 4 — 插件化对话管线与 DuckDB**：`internal/types/chat_manage.go`、`internal/application/service/session_knowledge_qa.go`、`internal/container/container.go`、`internal/application/service/chat_pipeline/`
- **接缝 5 — 知识合成、图谱、连接器与评测**：`internal/application/service/{wiki_*,graph,evaluation}.go`、`internal/datasource/connector/`

---

### 模块一（M1）：底座治理、非农学能力收口与模型网关原生适配

- **为什么要改**：去掉默认企业 IM/商业集成干扰并让 CropCanon 原生直连 `opencode-go`（需 `User-Agent`、`x-opencode-session`、`reasoning_effort` 与 `reasoning_content` 兼容）及本地推理节点（`Qwen3-Embedding-8B` / `Qwen3-Reranker-4B`），消除额外代理容器依赖；同时建立 64 位 Go/Docker 构建与单测验收基线（本机 Go 为 `windows/386`，不能直编 CGO 64 位依赖）。
- **修改与新增清单**：
  - 修改 `internal/handler/deployment_capabilities.go:12-70`：新增 `cropcanon` 发行配置开关，默认将 `organizations`、`integrations.im`、`integrations.embed`、`settings.sandbox*` 标为关闭态（路由与前端菜单按能力自动隐藏，不硬拆 `internal/sandbox/`）。
  - 新增 `internal/models/providers/opencode_go.go` 与 `internal/models/providers/local_crop_inference.go`，修改 `internal/models/providers/definition.go` 与 `internal/models/chat/`：原生支持自定义请求头注入、每会话稳定 `x-opencode-session`、`reasoning_effort` 传参与 `reasoning_content` 剥离/透传，以及 OpenAI 兼容嵌入与 `/v1/rerank` 重排端点。
  - 新增 `config/cropcanon.yaml` 与 `deploy/docker-compose.cropcanon.yml`：独立端口段与网络隔离配置，保留全部 WeKnora 基础中间件（ParadeDB、Redis、MinIO、Neo4j、DocReader），支持按 profile 启停外置 `MinerU` / `GROBID`。
  - 修改 `internal/types/builtin_agent_config.go`：新增 CropCanon 领域默认智能体配置（如 `builtin-cropcanon-research-qa`、`builtin-cropcanon-agristats`、`builtin-cropcanon-crop-comparison`）。
- **参考来源与合规方式**：参考既有实机验证规范（[PROGRESS_LOG.md](../../../../docs/ops/PROGRESS_LOG.md) §二.3），纯自研 Go 实现。
- **验收断言**：`GET /api/v1/system/capabilities` 返回 CropCanon 收口能力集；模拟/实测 `opencode-go` 与本地推理节点 Provider 单测全绿（含 `reasoning_effort=low` JSON 直出与密钥零回显）。

---

### 模块二（M2）：质量感知解析路由、DOCX OMML/PUA、入库质检与 `ParseRisk` 数据库级隔离

- **为什么要改**：农学语料包含大量老扫描中文专著、PUA 乱码 PDF、双栏英文期刊论文、含 Word OMML 公式与 `afchunk.mht` 的国标/报告以及知网 CAJ 文件；不从入口拦住坏文件并实现数据库级 `ParseRisk` 隔离，检索与回答必然被脏切片污染。
- **修改与新增清单**：
  - **Python `docreader/`（解析与前置质检）**：
    - 新增 `docreader/parser/preflight.py`：入库前置纯 CPU 校验——`%PDF`/`%%EOF` 魔数检查、`<50KB` 或 `<=1` 页封面拦截、知网 `CAJ/KDH/NH/TEB` 头识别提示、`U+FFFD` 与不可打印字符比率扫描。
    - 新增 `docreader/parser/omml_converter.py` 与 `docreader/parser/symbol_fonts.py`，修改 `docreader/parser/docx2_parser.py`：升级 DOCX 公式与 Symbol PUA（`U+F000–F0FF`）还原，同时补齐 `afchunk.mht` 检测与回退提取。
    - 修改 `docreader/parser/pdf_parser.py:193`（扩展 `_classify_page`）：由原 2 路（`scanned`/`text`）升级为 **5 路质量感知页路由**（`TEXT` / `TABLE` / `GARBLED` / `SCAN` / `GRAPHIC`），加入 span 级 PUA 阈值检测（`pua_count >= 2` 且连续 `>= 2` 或占比 `>= 5%`）与中英文乱码检测；盲区页调用 150dpi 分批 VLM 转录（失败自动对半拆批），无法彻底修复的页标记 `parse_risk=true` 与 `risk_reasons`。
    - 修改 `docreader/parser/source_locator.py`：确保普通解析与外置引擎输出统一落盘 `[0,1]` 归一化 PDF `page + bbox` 定位，并透传章节类型标记（区分正文与 `References` 参考文献区）。
  - **Go 解析注册与外置引擎（`internal/infrastructure/docparser/`）**：
    - 新增 `internal/infrastructure/docparser/grobid_converter.go` 并在 `engines.go` 注册 `grobid` 引擎（外置 HTTP 调用 GROBID TEI XML 接口，用于原生电子学术 PDF 精准章节树抽取、元数据提取及 `References` 剥离，配 `docreader` 侧可选客户端）。
    - 保留 `mineru_converter.go` 外置 HTTP 调用边界（难例/老扫描专著），预留 `olmocr`/`dots_ocr` 统一 VLM-Markdown HTTP 适配器接口以便后续盲测切换。
  - **Go 领域元数据与数据库级零泄漏隔离**：
    - 规范 `Knowledge.Metadata`（系统写入：`parse_quality_score`、`parse_risk`、`risk_reasons`、`parse_engine`、`doi`、`pmid`、`section_stats`）与 `Knowledge.CustomMetadata`（领域属性：`crop_taxon`、`doc_category`、`pub_year`、`version_status`）；在 `internal/application/service/knowledge_process.go` 落盘解析结果时自动写入风险状态，对 `parse_risk=true` 文档自动打隔离标签（`quarantine` 模式）。
    - **关键修复**：修改 `internal/types/retriever.go:40-65`（新增 `ExcludeTagIDs []string`）并修改 `internal/application/repository/retriever/postgres/repository.go` 的 **`KeywordsRetrieve`（L225–290）与 `VectorRetrieve`（L333–490）**，同时在 SQL `WHERE` 中强制生效 `ExcludeKnowledgeIDs` 与 `ExcludeTagIDs`（在 `LIMIT TopK` 之前过滤），彻底堵死 ParadeDB BM25 路径的 `ParseRisk` 泄漏洞。
    - 新增 Agent 按页视觉兜底工具 `internal/agent/tools/read_vision_page.go`：问答命中 `TABLE`/`GRAPHIC`/`ParseRisk` 页时按需渲染原页图像调 VLM 复核。
- **参考来源与合规方式**：
  - `解析和清洗/docling-v2.151.1`（MIT）：直接复用 `docling/backend/docx/latex/omml.py:302` 与 `docling/backend/utils/symbol_fonts.py:45`（保留 MIT 版权声明）；
  - `papers_download/scansci-pdf-v1.21.0`（MIT）：直接复用纯本地校验函数 `pdf_utils.py:21-98`、`caj.py:22-82`、`md_export.py:50-76`（严禁引入其下载器）；
  - `deepseek-v4-flash-vision-rag-d0901`（MIT）：洁净室借鉴 `01_skill/scripts/router.py` 5 路页路由、`transcribe.py`/`ingest.py` 分批对半 VLM 转录及 `agentic_tools.py` `read_vision`；
  - `解析和清洗/MinerU-v4.2.3`（Apache-2.0 + 附加条款）：**仅外置 HTTP 调用**（履行署名），洁净室借鉴 `pdf/text/native.py:27-34,809-830` 的 span 级 PUA 阈值；
  - `解析和清洗/grobid-v0.9.1` & `grobid_client_python-v0.2.2`（Apache-2.0）：外置 HTTP 调用；
  - `rag产品/quivr-v2.0.3`（Go/MIT）：借鉴 `internal/quarantine` 异常文档隔离契约。
- **验收断言**：4 类真实难例样本（英文论文、中文专著、Word OMML+MHT、PUA 乱码扫描件）解析单测/集成测试全过；`audit_mode=false` 时 ParadeDB BM25 与 pgvector 两条路径对 `ParseRisk` 文档召回恒为 `0`，`audit_mode=true` 时可正常召回并携带风险标。

---

### 模块三（M3）：农学检索路由、本体同义词扩展、按需多跳与前后双防幻觉核验

- **为什么要改**：农业科研跨语种学名/俗名/性状简称极多（如 *Saccharum officinarum* / 甘蔗 / sugarcane / `GrLng`），多作物文献库混搜会引发严重跨作物串味，而科研回答中的数字量级错误或张冠李戴引文属于致命缺陷。
- **修改与新增清单**：
  - **新增独立领域包 `internal/cropcanon/`（保持核心业务逻辑高内聚、易单测，最小化侵入 WeKnora 原文件）**：
    - `internal/cropcanon/taxonomy/`：离线编译并加载农学同义词与本体词典（源自 `Planteome` `to.obo`、`trait-mappings`、`CO_320/321/331` + 自建甘蔗中英拉丁学名/性状/品种词典 + 可选 FAO AGROVOC 导出的 JSON 词表），提供毫秒级非侵入同义词扩展与作物实体识别。
    - `internal/cropcanon/router/`：多作物知识库路由与边界判定器——根据查询识别目标作物（单作物硬隔离 vs 明确比较意图的跨作物桥接），自动组装 `KnowledgeBaseIDs`、`ExcludeTagIDs`（默认屏蔽 `ParseRisk` 与 `version_status=superseded` 旧版标准）。
    - `internal/cropcanon/verifier/`：前后双防幻觉核验引擎——
      - **生成前证据门禁（Evidence Gate）**：校验召回片段对问题核心实体/属性（作物名、年份、指标名）的覆盖度与越界检测，证据完全缺失时短路触发严格拒答（严禁把未披露指标推算成 `0`）；
      - **生成后引文与数值真值核验（Post-Hoc Verifier）**：逐句核验 `[S1]` 引用对应的 70 字符规范化原句重叠、数字与编码锚点、`1 / 1e3 / 1e6 / 1e9` 量级 1% 容差及否定词翻转检查；输出结构化 `VerificationReport`（`supported` / `unsupported` / `abstained`，拒答时自动清空引用）；预留可选 HTTP Hook 接入 `LettuceDetect` 做 Span 级语义幻觉辅助标红。
  - **接入 WeKnora `chat_pipeline` 插件链（`internal/application/service/chat_pipeline/` + `container.go:557` + `session_knowledge_qa.go:214`）**：
    - 修改 `internal/types/chat_manage.go`：在 `PipelineRequest` 增加 `AuditMode bool`、`CropScope []string`、`EnableMultiHop bool`、`EnableVerification bool`；在 `EventType` 新增 `DOMAIN_ROUTE`、`EVIDENCE_GATE`、`ANSWER_VERIFY` 三个标准事件节点，在 `PipelineState` 新增 `VerificationReport` 与 `PipelineTrace` 字段。
    - 新增 `chat_pipeline/crop_domain_route.go`（`DOMAIN_ROUTE`）：调用 `cropcanon/router` 改写检索目标与排除集，记录阶段快照。
    - 升级/替换 `chat_pipeline/query_expansion.go`：挂载 `cropcanon/taxonomy` 农学同义词非侵入扩展（原词权重 1.0，扩展学名/俗名/性状简称受控加权，绝不压过原精确词）。
    - 新增 `chat_pipeline/multihop_sag2.go`（可选挂载于 `CHUNK_SEARCH_PARALLEL` 后，仅当 `EnableMultiHop=true` 或跨作物复杂问句时按需触发）：直接复用 ParadeDB BM25 + 已配置 Reranker 实现“种子打分 → 稀有桥接词激活 → 分词交错召回 → 共享上下文重评”（内置单问打分预算上限与 fail-open 降级保护）。
    - 升级 `chat_pipeline/rerank.go`：新增 **DPP 多样性重排**（防同页多切片霸占 Top-K）、**版本排除过滤**（排除旧标准）与**轻量时效加权**（优先最新年份标准/品种）。
    - 升级 `chat_pipeline/citation_sources.go` + 新增 `chat_pipeline/evidence_gate.go`（`EVIDENCE_GATE`）与 `chat_pipeline/answer_verify.go`（`ANSWER_VERIFY`）：引入多轮首见稳定 `[S1]` 证据注册表，在 `CHAT_COMPLETION_STREAM` 结束后执行后置核验并推送标准 SSE `verification` 事件供后续前端消费。
    - 新增 Agent 大纲树导航工具 `internal/agent/tools/doc_outline.go`：支持按文档章节树下钻阅读长专著与标准。
- **参考来源与合规方式**：
  - `rag产品/ai-localbase-v1.4.11`（Go/MIT）：直接参考/洁净室移植 `retrieval_strategy.go`（`applyEvidenceGateWithStats`）与 `evidence_support.go`（`AssessCitationSupport`、`isEvidenceAbstention`）；
  - `enterprise-rag-challenge-release-d0901`（MIT）：洁净室移植 `agentic_tools.py` `verify_quote`（70 字符比对 + 量级容差 + `N/A` 禁推算纪律）；
  - `rag产品/MimirQ-v1.0.0`（Apache-2.0）：洁净室借鉴 `out_of_scope_live_gate.py`、`claim_verifier.py`（否定词校验）与 `evidence_capsule_builder.py`；
  - `rag产品/SAG-v1.9.2` + `SAG2` 论文（MIT/Apache-2.0）：洁净室复用 ParadeDB BM25 实现按需 SAG2 多跳；
  - `rag产品/ragflow-v1.0.0`（Go/Apache-2.0）：洁净室借鉴 `evidence_registry.go`、`decision_filter.go`（fail-open）与 `tool_doc_outline.go`；
  - `database engine/TriviumDB-v0.9.2`（Apache-2.0）：Go 洁净室重写 `DPP` 多样性重排；
  - `flow编排/bisheng-v3.0.2`（Apache-2.0）& `flame/llama_index-v0.14.26`（MIT）& `flame/haystack-v3.5.0`（Apache-2.0）：洁净室借鉴 `version_filter.py`、`node_recency`、`PipelineSnapshot`；
  - `索引与图树检索/PageIndex-d1130`（MIT）：长书目录树推理启发；
  - `农学本体与词表/` 5 仓（CC-BY-4.0 / DOI）+ `核验与评测/LettuceDetect-v0.2.3`（MIT，可选外挂）。
- **验收断言**：多作物隔离/跨作物桥接单测全绿；学名-俗名跨语种召回增益验证；构造数值篡改/量级差 10 倍/否定翻转/无证据 4 类测试桩时 `answer_verify` 100% 精准拦截或拒答；`multihop_sag2` 预算超限与 Reranker 异常时稳定 fail-open。

---

### 模块四（M4）：多表确定性农业统计 DuckDB 引擎

- **为什么要改**：WeKnora 原生 `chat_pipeline/data_analysis.go` 位于检索之后且硬编码只分析 `dataFiles[0]` 单文件，依赖 LLM 临时写 SQL，面对东盟国家排名、中国分省优先级、跨表单位换算（万吨/公顷/吨每公顷）与年份区间比较错误率高。
- **修改与新增清单**：
  - 新增 `internal/cropcanon/agristats/`（纯 Go + 复用现有 `duckdb-go/v2`）：
    - `registry.go`：多统计表规范目录与 Schema 关系图（解除单表限制，支持表注册、维度列/指标列/单位元数据声明与表间 Join 键定义）；
    - `router.go`：前置统计意图与特征分流器（识别产量/面积/单产/排名/区间/同比/国家与分省/东盟聚合），命中确定性统计库时在进入通用 RAG 之前即可路由短路；
    - `planner.go` & `executor.go`：确定性 SQL 构造与执行器——内置区域/分省压过国家别名规则、东盟优先路由、年份区间 `BETWEEN` 校验、动态 `LIMIT`（不再硬截断 5 条）、统一单位换算与极值/差值计算；同时保留对用户临时上传任意 CSV/XLSX 的受控回退能力；
    - `payload.go`：输出标准 `AgriStatsResult`（精确数值明细表、SQL 审计记录、数据来源表/年份口径、结构化图表 Spec JSON）供 SSE 与未来前端图表组件直接渲染。
  - 修改 `internal/application/service/chat_pipeline/data_analysis.go` 与 `internal/agent/tools/data_analysis.go`：将 `PluginDataAnalysis` 升级为优先调用 `agristats` 确定性引擎（支持跨多表路由与短路直出），未命中规范统计表时回退原通用单表 DuckDB 分析；并在 `internal/mcpserver/` 暴露 `cropcanon_agristats_query` MCP 工具。
- **参考来源与合规方式**：
  - `rag产品/MimirQ-v1.0.0`（Apache-2.0）：洁净室借鉴 `table_routing.py` 表特征分流与 `table_schema_graph.py` 多表 Join 规划；
  - `rag产品/ai-localbase-v1.4.11`（Go/MIT）：直接借鉴 `structured_data_answer.go` 的 `looksLikeStructuredDataQuery` 纯 Go 确定性短路结构；
  - 既有远程验证节点 `/data/cropcanon/` `STATS-01..08` 实测规则（[ACCEPTANCE.md](../../../../docs/ops/ACCEPTANCE.md) F3-8，8/8 100% 精准、P50 112.4 ms）。
- **验收断言**：迁移并扩充 `STATS-01..08` + 多表 Join + 单位换算回归集，数值精准度达 `100%`，结构化载荷附带完整出处与执行 SQL，未命中时无损回退原通道。

---

### 模块五（M5）：农学有向图谱、专题 Wiki 深度特化与合规学术文献连接器

- **为什么要改**：WeKnora 已有完整的 `wiki_ingest*.go`、`WikiLintService` 与 Neo4j `graph.go`，但缺少农学领域本体约束、图谱拓扑研究空白发现与合规学术文献自动摄取源，无法形成“文献自动追踪 → 解析入库 → 图谱/Wiki 演化 → 发现研究空白 → 指导新检索”的科研闭环。
- **修改与新增清单**：
  - **农学图谱与增量多跳（`internal/application/service/graph.go` + `internal/application/repository/retriever/neo4j/`）**：
    - 改造抽取 Schema 与提示词为有向农学本体（节点：`Crop`、`Cultivar`、`GeneQTL`、`Trait`、`PathogenPest`、`AgronomyPractice`、`RegionPolicy`；有向边：`HAS_TRAIT`、`REGULATES`、`RESISTANT_TO`、`INFECTS`、`IMPROVES_YIELD`、`APPLIED_IN`）；
    - 新增 `internal/cropcanon/graphinsights/`：实现 **Louvain 社区检测与研究空白（Research Gaps）分析**（输出社区内密度 `meanIntraDegree`、跨社区桥接节点与稀疏主题补研种子）以及 **HippoRAG 2 式“段落节点 + 同义边 + Personalized PageRank”** 增量多跳检索评分接口（直接挂载于现有 Neo4j + PG 切片，无需重算社区摘要）。
  - **专题 Wiki 增强（`internal/application/service/wiki_*.go`）**：
    - 改造 `wiki_ingest_taxonomy.go`：预置农学目录树骨架（按作物谱系 / 性状与基因 / 病虫害 / 农艺与统计 / 政策标准锚定），支持 `Planteome` 性状节点自动归类；借鉴 `SAG-Wiki` 引入章节多级折叠 + SHA-256 缓存减少大语料重编开销。
    - 扩展 `wiki_lint.go`（在现有 6 类结构检查基础上）：新增 `LintIssueContradiction`（语义/数值矛盾块）、`LintIssueOutdatedStandard`（过期标准声明）以及 Levenshtein + CJK 断链候选修复建议。
    - 升级 `wiki_linkify.go`：新增无破坏式补丁双链（LLM 仅输出 `(term → target)` 补丁对，绝不整页重写）。
    - 新增 `POST /api/v1/wiki/promote-qa`（Query-to-Wiki 复利回流）：将已通过 `ANSWER_VERIFY` 的高价值问答经引文重编号后一键沉淀为专题 Wiki 页。
  - **新增合规学术数据源连接器（`internal/datasource/connector/academic/`）**：
    - 实现 `internal/datasource/connector.go` 的 `Connector` 与 `StreamingConnector` 接口，并注册进 `datasource` 工厂；
    - 严格遵守合规白名单：元数据仅接 **OpenAlex、CrossRef、Semantic Scholar、PubMed / Europe PMC、arXiv** 与期刊 RSS（复用 `rss/connector.go`）；OA 全文仅走 arXiv / PMC / Unpaywall（邮箱鉴权）/ OpenAIRE，受限论文仅留元数据并标 `needs_institution`；
    - 内置 `DOI → arXiv ID → PMID` 级联去重、字段溯源 `field_sources`、`Retry-After` 限流预算、PDF 魔数 + SHA-256 + 首页 DOI/标题一致性校验，以规范化 `doi:`/`arxiv:` 为 `ExternalID` 实现游标增量同步。
- **参考来源与合规方式**：
  - `索引与图树检索/HippoRAG-v2.0.0a5`（MIT）：洁净室将段落节点 + 同义边 + PPR 排序融入 Go/Neo4j；
  - `llm kiwi/SAG-Wiki-v0.4.4`（MIT）：借鉴 `document_fold.rs` 折叠缓存与 `notes.rs` `renumber_citations` 问答回流；
  - `llm kiwi/OmniKB-v0.3.4`（MIT，**严禁碰其 Web 爬虫**）：仅借鉴 `wiki/insights.py` 矛盾/空白洞察逻辑；
  - `llm kiwi/nashsu_llm-wiki-v0.6.13`（**GPL-3.0 禁拷码**）：仅洁净室借鉴补丁双链与 Louvain 空白算法思路；
  - `papers_download/academic-search-d1109`（MIT，合规标杆）：对齐其零灰源白名单、`academic-records.mjs` 级联去重与 OA PDF 验真（**严禁引入 `PaperSearch`/`instsci` 任何代码**）。
- **验收断言**：农学本体抽取与 Louvain 研究空白报告端到端跑通；`WikiLintService` 检出人工构造的矛盾数值页与断链修复候选；`academic/` 连接器在 Mock/真实 OpenAlex+CrossRef 源下验证去重、HTML 假 PDF 拦截与零灰源/零 `InsecureSkipVerify` 静态检查。

---

### 模块六（M6）：持久化农学 Bench 评测引擎、长专著离线蒸馏与回归闭环

- **为什么要改**：WeKnora 当前 `internal/application/service/evaluation.go` 仅把评测任务存在内存 `evaluationMemoryStorage` 中，重启即丢，且缺乏农业科研专项指标（引文核验率、数值精确度、不可答拒答率、误拒答率、跨作物污染率、阶段耗时分解）。
- **修改与新增清单**：
  - 改造 `internal/application/service/evaluation.go` + 新增 Postgres 迁移表 `evaluation_runs` / `evaluation_case_results`：持久化评测集、每次运行配置快照、逐题 `PipelineTrace` 与跨版本指标 Diff 接口，兼容导入 `SugarcaneLit` / `AgriLit` / `CropBridge` / `Stats` 测试集格式。
  - 新增 `internal/cropcanon/bookdistill/`（或独立可触发任务作业）：洁净室移植 `AI-reads-books-page-by-page` 滚动记忆状态机（前页尾 600 字 + 近 5 页 gist + 近 8 条笔记 + 每 20 页压缩 + SHA-256 断点续跑），将 300–500 页农学专著离线蒸馏为章节结构摘要与专题 Wiki 初稿。
  - 补全 API 契约文档（Swagger / JSON Schema），冻结供最终阶段 UI 消费的全部接口（问答 SSE 核验与统计图表事件、作物元数据筛选、解析风险审计、`academic/` 连接器配置、Wiki/图谱空白与评测版本对比）。
- **参考来源与合规方式**：
  - `AI-reads-books-page-by-page-d1126`（MIT）：洁净室借鉴 `read_books.py:215-505` 滚动记忆与断点恢复；
  - `flow编排/Flowise-v3.1.4`（Apache-2.0，不含 `enterprise/`）& `flame/haystack-v3.5.0`（Apache-2.0）：借鉴评测版本对比数据结构与 `PipelineSnapshot` 阶段追踪。
- **验收断言**：评测结果重启不丢失，可查询跨版本指标对比；长专著蒸馏支持中途中断并从 SHA-256 检查点无损续跑。

---

### 阶段七（M7，压轴后置）：CropCanon 新版 UI 设计与前端重构（走 Design 工作流）

- **明确定位**：在 M1–M6 全部后端能力与 API/SSE 契约通过独立验收并冻结之后启动；届时激活用户的 `design` 工作流（视觉调研 → Design System Tokens → 核心工作台信息架构与交互原型 → Vue 3.5 + Vite 分层重构 → 真实浏览器多状态截图自检），完整覆盖科研三栏问答（对话 + `[S1]` 核验徽章 + DuckDB 图表 + PDF BBox 联动抽屉）、作物典藏分层管理、`ParseRisk` 审计、农学图谱/Wiki 空白视图、学术源订阅与评测调试面板。

---

## 修复轨 (Repair Track)

- **权威 Owner 归属**：
  - 检索隔离唯一权威 Owner：`internal/application/repository/retriever/postgres/repository.go`（`KeywordsRetrieve` 与 `VectorRetrieve` 统一执行 `ExcludeKnowledgeIDs`/`ExcludeTagIDs` SQL 下推，上游 `chat_pipeline/crop_domain_route.go` 负责组装过滤集合）；
  - 农业统计唯一权威 Owner：`internal/cropcanon/agristats`（通过 `PluginDataAnalysis` 接缝统一调度）；
  - 引文与数值核验唯一权威 Owner：`internal/cropcanon/verifier`（通过 `EVIDENCE_GATE` 与 `ANSWER_VERIFY` 管线事件统一裁决）；
  - 解析质量判定唯一权威 Owner：`docreader/parser/pdf_parser.py` 5 路页路由 + `preflight.py` 前置质检。
- **最小侵入原则**：新增领域核心代码集中收敛在 `internal/cropcanon/` 与新 `chat_pipeline` 插件文件，对高耦合热点文件（`container.go`、`knowledge_process.go`、`router.go`）只做声明式接线与最小钩子，配合 `threel claim` 防多代理写冲突。

## 退役轨 (Retirement Track)

- **同切片替换退役**：
  - `docreader` 旧版弱 OMML 处理（`markitdown` 内置 418 行转换）在 M2 合入 Docling `omml.py` + `symbol_fonts.py` 后同切片退役；
  - `chat_pipeline/query_expansion.go` 纯停用词重排策略在 M3 合入农学本体扩展插件后保留为无领域词命中时的退化分支，不再作为主策略；
  - `evaluationMemoryStorage` 纯内存评测存储于 M6 持久化迁移表上线后同切片退役；
  - 历史 `/data/cropcanon/sidecar/`（`:18091` Python 侧车与 `:18090` 代理容器）在 M1–M5 原生能力经同口径 `SugarcaneLit` / `Stats-8` 回归持平或反超后正式退役。
- **受控暂留对象（首期不硬删，避免高回归风险）**：
  - `internal/sandbox/`（`.codegraph` 实测 998 条外部入边）与 `internal/im/`（149 条外部入边）：M1 起通过 `deployment_capabilities.go` 默认关闭收口，不暴露给 CropCanon 用户；观测指标为 M1–M6 全链路稳定后，仅在独立低耦合清理任务中评估是否物理移除 `miniprogram/` 与非必需 IM 适配器。

## Alternatives considered

1. **备选 A：薄改 WeKnora + 长期保留独立 Python Sidecar（`:18091` + MCP 桥接）**
   - *最强理由*：Go 主仓改动极小，Python 生态迭代农业逻辑与科学计算极快，前序阶段 3 已有可运行原型。
   - *否定原因*：跨进程网络跳数增加检索与流式延迟；WeKnora 原生知识库、切片元数据、ParadeDB 事务与 Sidecar 形成双份配置与状态割裂；最关键的是无法原生堵住 WeKnora `KeywordsRetrieve` 的 `ParseRisk` 过滤缺口，也无法把 `[S1]` 核验态、DuckDB 图表与 PDF BBox 联动无缝注入 WeKnora SSE 协议，后续 UI 改造将背负沉重桥接债。
2. **备选 B：替换 ParadeDB（PostgreSQL）为 TriviumDB 或独立 Elasticsearch + Milvus**
   - *最强理由*：TriviumDB 单内核支持图/向量/全文三模融合；ES+Milvus 在大规模集群中有成熟扩展性。
   - *否定原因*：TriviumDB 为 Rust 单机嵌入式且无 Go SDK，破坏 WeKnora 单 PG 多租户事务；ES+Milvus 运维与内存开销远高于实测表现（ParadeDB 155 万切片下 HNSW `0.591 ms`、总内存 `~9.7 GiB`）。保留 ParadeDB 收益最高。
3. **备选 C：首期同步启动 UI 大改与后端改造，或在后端前先设计 UI**
   - *最强理由*：更早看到可视化界面效果。
   - *否定原因*：后端新能力（`ParseRisk` 审计、多作物作用域、`[S1]` 核验态、DuckDB 统计图表载荷、Louvain 研究空白、评测对比）的接口与数据结构在功能落地前仍会演进，先改 UI 会导致大量返工；用户已明确拍板先完成功能，最后走独立 `design` 工作流系统化设计 UI。
4. **备选 D：首期物理删除 `internal/sandbox/`、`internal/im/` 等全部非农学 Go 包**
   - *最强理由*：代码库体积立刻变小。
   - *否定原因*：`.codegraph/codegraph.db` 实测 `internal/sandbox/` 有 998 条非测试外部入边，贯穿 `container.go`、Agent 工具、租户配置与会话管理，硬拆会消耗数周并引入大量无关回归。通过能力开关先隐藏收口是更理性的工程权衡。

## Acceptance criteria

1. **分阶段独立验收**：M1–M6 每个子任务均在独立 Git worktree 中实现并通过对应 Go/Python 单元测试、真实农业样本集成测试与独立只读 Verifier 核验。
2. **数据库级零泄漏证明**：`ParseRisk` 与 `superseded` 文档在 `audit_mode=false` 下，ParadeDB BM25 与 pgvector 两条检索路径召回均为 `0`。
3. **核心质量不退化且可量化**：同口径回归中，农业统计确定性引擎达到 `STATS-01..08` `100%` 准确；防幻觉核验对人工构造的数值篡改/量级偏差/否定翻转/无证据 4 类测试桩达成 `100%` 拦截或拒答；合规学术源连接器 0 灰源、0 `InsecureSkipVerify`。
4. **合规与脱敏全绿**：`threel verify --root .` 6 项全过，无 GPL/AGPL/商业闭源源码混入，保留上游 MIT 与 `THIRD_PARTY_NOTICES.md` 声明。
5. **UI 后置衔接就绪**：M6 完结时输出冻结的后端 API / SSE 契约清单，无缝交棒给最终阶段（M7）的 `design` 工作流实施新版 UI。

## Risks

1. **本机 Go 32 位架构限制**：当前 Windows 本机为 `go1.26.1 windows/386`，无法本地直编依赖 64 位 CGO 的 `duckdb-go/v2` / `pg_query_go/v6`。应对：进入 Build 前明确采用本机升级 64 位 Go（+ MSYS2/zig CGO）或统一通过 Docker Linux amd64 容器 / 远程 Linux 构建节点运行集成测试。
2. **热点文件合并冲突**：`container.go`（1,038 边）、`knowledge_process.go`（1,059 边）、`router.go` 为高耦合中心。应对：Supervisor 阶段拓扑串行安排底座接线，并行子任务严格登记 `threel claim` 互斥写入范围，新增逻辑优先放在独立包 `internal/cropcanon/`。
3. **外部解析与 VLM 服务成本/可用性**：外置 `MinerU` / `GROBID` / VLM 不可用时不能导致常规入库雪崩。应对：所有增强解析与多跳插件均实现显式降级策略（`fail-open` 或降级回 `docreader` 基础解析并打 `ParseRisk` 标，绝不静默丢文本）。
4. **甘蔗本体从零补齐工作量**：CGIAR Crop Ontology 无甘蔗仓（已核实），需基于 `plant-trait-ontology`（`TO`）与既有甘蔗文献构建首版甘蔗词表与本体，先做核心高频农艺/育种/病虫害子集并支持增量热更新。
