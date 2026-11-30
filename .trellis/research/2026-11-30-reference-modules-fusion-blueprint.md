# CropCanon 模块融合与选型调研蓝图（基于 WeKnora v0.9.0 接缝）

- **日期**：2026-11-30
- **调研范围**：本地参考库 52 个开源项目（`<REFERENCE_ROOT>/`，含 34 项既有收藏 + 18 项新增入库）源码与许可逐仓核验
- **目标基线**：`CropCanon`（基于 `Tencent/WeKnora v0.9.0`，MIT；Go 1.26 + Vue 3.5/Vite/TDesign + Python `docreader` + ParadeDB + Neo4j + DuckDB）
- **状态**：`Shape` 阶段调研证据，供拍板 `Q2`（架构路线）、`Q3`（替换/改造/新增模块清单）与 `Q4-detail`（UI 交互模式）

---

## 一、许可证与合规红线总表（先立底线）

`CropCanon` 沿用 **MIT** 许可证并保留 WeKnora 原版权及 `THIRD_PARTY_NOTICES.md`。全部参考项目按合规边界分为四类：

| 分类 | 项目清单 | 实际许可 / 风险点 | 允许的使用方式 |
|---|---|---|---|
| **A. 宽松兼容（可直接参考/按需移植，保留版权声明）** | `docling-v2.151.1`、`ai-localbase-v1.4.11`（Go）、`enterprise-rag-challenge-release-d0901`、`deepseek-v4-flash-vision-rag-d0901`、`AI-reads-books-page-by-page-d1126`、`academic-search-d1109`、`SAG-Wiki-v0.4.4`、`markitdown-v0.1.9`、`anything-llm-v1.20.0`、`quivr-v2.0.3`（Go）、`langflow-v1.13.3`、`llama_index-v0.14.26`、`scansci-pdf-v1.21.0`（仅取前置质检函数）、`dots.ocr-d1130`（MIT 优先）、`HippoRAG-v2.0.0a5`、`LightRAG-v1.5.8`、`PageIndex-d1130`、`LettuceDetect-v0.2.3`、`open-notebook-v1.16.0`、`plant-trait-ontology-d1130`（CC-BY-4.0） | MIT / CC-BY-4.0 | 可洁净室重写或按 MIT/CC-BY 规则移植轻量模块（`scansci-pdf` 仅取本地 PDF/CAJ 校验工具，不取下载器） |
| **B. Apache-2.0（可移植但须登记 NOTICE，优先洁净室 Go 实现）** | `ragflow-v1.0.0`（Go）、`MimirQ-v1.0.0`、`TriviumDB-v0.9.2`（Rust）、`bisheng-v3.0.2`（不含 `commercial_license/`）、`haystack-v3.5.0`、`grobid-v0.9.1`、`grobid_client_python-v0.2.2`、`olmocr-v0.4.27`、`SurfSense-v2.4.0`、`kotaemon-v0.12.0` | Apache-2.0 | 保留 Apache NOTICE，或用 Go 洁净室重写核心算法模式 / 外置进程边界调用 |
| **C. 仅限独立进程边界调用或纯思路借鉴（严禁静态并入源码）** | `MinerU-v4.2.3`（Apache-2.0 + 商用门槛与**在线服务显著署名**）、`nashsu_llm-wiki-v0.6.13`（**GPL-3.0**）、`khoj-v1.42.10`（**AGPL-3.0-only**）、`FastGPT-v4.17.4` & `dify-v1.20.0`（Modified Apache-2.0 + **外观专利声明**）、`Flowise-v3.1.4`（`enterprise/` 商用）、`onyx-v5.1.3`（`ee/` 商用）、`liangdabiao_llm-wiki-d0901` & `paper-feed-d1109`（**缺根 LICENSE**） | 强传染 / 商业限制 / 缺许可 / 外观专利 | `MinerU` 仅经 `docparser/engines.go` 外置 HTTP 调用并履行署名；其余仅做洁净室架构与算法思路借鉴，严禁拷源码或仿抄视觉布局 |
| **D. 安全/合规硬禁区（严禁引入）** | `PaperSearch-v0.6.1` & `paper-search-cli-v0.4.12`（默认开启 Sci-Hub + Patchright 过 Cloudflare + Tor）、`instsci-v0.2.0`（多处硬编码 `_SSL_VERIFY=False` + CloakBrowser）、`OmniKB-v0.3.4` Web 爬虫子模块（`patchright` + `@jshookmcp/jshook`） | 灰色来源 / 关闭 TLS 校验 / 绕过验证码 | 严禁引入其抓取、绕过或禁 TLS 代码（`OmniKB` 仅借鉴其离线 Wiki Lint 与图谱分析思路） |

---

## 二、面向 WeKnora v0.9.0 接缝的“替换 / 改造 / 新增 / 保留”蓝图

### 1. 文档解析、质检与长书处理（`docparser/` + `docreader/` + `sourceloc/`）

**WeKnora 现状缺口**：`engines.go` 已抽象 8 种引擎、`docreader` 已内置 `markitdown` 与 `[0,1]` 归一化 BBox，但 `pdf_parser.py` 仅按图像占比和字数判扫描页，**缺少 PUA/乱码页检测、Word OMML/Symbol 深度还原、学术参考文献剥离、跨页表合并、大专著滚动摘要及入库前坏文件/CAJ 拦截**。

- **直接替换 / 升级**：
  1. **Word OMML 与 Symbol PUA 还原**：直接复用 MIT `docling-v2.151.1` 的纯 Python `omml.py`（884 行 OMML→LaTeX）与 `symbol_fonts.py`（`U+F000–F0FF` 映射）升级 `docreader/`，替代 `markitdown` 较弱的 418 行 OMML 处理。
  2. **5 路质量感知 PDF 页路由 + `ParseRisk` 隔离**：洁净室融合 `MinerU`（span 级 PUA 阈值：`pua_count>=2` 且连串≥2 或占比≥5% 触发局部后置 OCR）与 `deepseek-v4-flash-vision-rag`（`TEXT/TABLE/GARBLED/SCAN/GRAPHIC` 5 路页路由 + 盲区页 150dpi 分批 VLM 转录自动对半拆批），增补中文农学乱码判定规则；坏页/低置信文档按 `Quivr v2`（Go/MIT）`quarantine` 隔离范式自动打 `ParseRisk` 元数据标签。
- **外置可插拔重解析引擎**：
  - 沿用 `engines.go` 外置 HTTP 边界接入 **`MinerU`**（中文扫描专著/多栏公式/跨页表）、**`GROBID`**（CPU 学术论文 TEI XML 章节与 `References` 剥离，配 `grobid_client_python`）、可选 MIT **`Docling`** 与 GPU VLM 解析候选 **`olmOCR 2` / `dots.ocr`**（难例盲测择优）。
- **新增能力**：
  1. **入库前置质检与知网 CAJ 识别**：复用 `scansci-pdf`（MIT）轻量纯 CPU 函数（`%PDF`/`%%EOF` 魔数、`<50KB`/`<=1` 页拦截、`CAJ/KDH/NH/TEB` 头检测提示与 `U+FFFD` 扫描）。
  2. **问答期按页视觉兜底（`read_vision`）**：借鉴 `deepseek-v4-flash-vision-rag`，当命中 `TABLE/GRAPHIC/ParseRisk` 页时允许 Agent 按页调 VLM 直读原图复核。
  3. **农学大部头专著离线蒸馏**：借鉴 `AI-reads-books-page-by-page`（MIT）滚动记忆状态机 + SHA-256 断点续读，离线生成 300–500 页专著章节摘要与 Wiki 底稿。

### 2. 检索路由、多跳增强、结构化统计与防幻觉核验（`chat_pipeline/` + `data_analysis.go`）

**WeKnora 现状缺口**：`query_expansion.go` 仅做停用词删减与词序微调；`data_analysis.go` 仅在检索后针对单文件 `dataFiles[0]` 触发 LLM 自由 SQL；`citation_sources.go` 虽有 `chunk://N` 短句柄，但无生成前证据门禁与生成后数值/原句/否定真值核验。

- **替换与改造**：
  1. **替换 `query_expansion.go`**：改为**农学分类学与同义词扩展插件**（拉丁学名 ↔ 中英文俗名 ↔ 性状/基因/QTL 符号，基于 `Planteome` 性状本体与 `FAO AGROVOC` 种子库非侵入加权）。
  2. **改造 `chat_pipeline/data_analysis.go`（解除 `dataFiles[0]` 单表限制）**：保留 Go 内嵌 `duckdb-go/v2` 运行时，前置加入 `MimirQ` 式表特征自动路由与多表 Join 规划 + `ai-localbase`（Go/MIT）`looksLikeStructuredDataQuery` 确定性统计短路 + CropCanon 农业统计规范目录（国家/东盟/分省口径优先级、单位换算、年份 `BETWEEN` 守卫），直出结构化表格与图表载荷。
  3. **增强 `citation_sources.go` 与 `rerank.go`**：吸收 `RAGFlow v1.0` `EvidenceRegistry` 多轮首见稳定 `[S1]` 编号与坐标透传；在 `rerank.go` 用 Go 洁净室补入 `TriviumDB` 式 **DPP 多样性重排**（避免同页多块挤占 Top-K）及 `LlamaIndex` 式时效加权（`node_recency`）。
- **新增 `chat_pipeline.Plugin`（沿接缝零侵入插入）**：
  1. **多作物领域路由与版本/风险门禁插件**：结合 `knowledge_custom_metadata`，借鉴 `Dify` 元数据预筛、`FastGPT` 标签过滤与 `Bisheng` `version_filter.py`（排除已废止旧标准），实现单作物硬隔离、跨作物桥接、默认屏蔽 `ParseRisk`（审计模式可切）。
  2. **前后双防幻觉核验插件（高优先级）**：直接借鉴 Go+MIT `ai-localbase` 的 `applyEvidenceGateWithStats` + `AssessCitationSupport`，叠加 `enterprise-rag-challenge`（MIT）`verify_quote`（70 字规范化原句比对、`1/1e3/1e6/1e9` 量级 1% 容差、`N/A` 与 `0` 严格禁推算边界）及 `MimirQ` 越界/否定词校验，可选外挂 `LettuceDetect`（MIT）抓语义偷换，通过 SSE 返回 `supported / unsupported / abstained` 核验态。
  3. **按需多跳检索插件（SAG2 / HippoRAG 2 范式）**：直接复用 WeKnora 已有 **ParadeDB BM25 + Reranker** 实现按需 SAG2 多跳扩展（加 `RAGFlow` `decision_filter` 故障 fail-open 保护与算力预算上限），并在图谱侧融合 `HippoRAG 2` 的“段落节点 + 同义边 + Personalized PageRank”增量多跳排序。
  4. **文档大纲树导航工具**：结合 `RAGFlow v1.0` `tool_doc_outline`/`tool_navigate_tree` 与 `PageIndex`（MIT）层级目录树推理，让 Agent 面对 500 页农学专著/标准能先查目录树再精准读章节。

### 3. 专题 Wiki、有向农学图谱与研究空白闭环（`wiki_*.go` + `graph.go` + Neo4j）

- **改造**：
  1. **农学本体特化**：基于 `plant-trait-ontology`（CC-BY-4.0）与 `CO_320/321/331` + 甘蔗自建本体，改写 `wiki_ingest_taxonomy.go` 与 `graph.go` 为有向农学本体（`Crop` / `Cultivar` / `Gene-QTL` / `Trait` / `Pathogen-Pest` / `AgronomyPractice` / `Region-Policy`）。
  2. **分层折叠缓存**：借鉴 `SAG-Wiki`（MIT）`document_fold.rs` 的多级章节折叠 + SHA-256 模型无关缓存。
- **新增**：
  1. **主动全库 Wiki Lint 与修链任务**（借鉴 `OmniKB` `run_lint`、零 LLM 溯源校验与 Levenshtein+CJK 断链候选建议）；
  2. **无破坏式双链补丁**（借鉴 `nashsu` 思路，仅输出 `(term → target)` 补丁不整页重写）；
  3. **Louvain 社区与研究空白（Research Gaps）闭环**（发现稀疏知识空白并生成补研选题种子）；
  4. **Query-to-Wiki 复利回流**（借鉴 `SAG-Wiki` `renumber_citations`，一键将已核验高价值问答沉淀为专题页）。

### 4. 学术文献合规摄取与前端科研工作台（`datasource/connector/` + `frontend/src/`）

- **新增合规学术数据源连接器（`internal/datasource/connector/academic/`）**：
  - 严格采用 `academic-search`（MIT）合规白名单：元数据仅接 **OpenAlex、CrossRef、Semantic Scholar、PubMed / Europe PMC、arXiv**；OA 全文仅走 arXiv / PMC / Unpaywall / OpenAIRE；内置 `DOI→arXiv→PMID` 去重与 PDF 魔数/首页标题验真；融合期刊 RSS 与更新时间游标实现增量入库。
- **前端 UI/UX 交互与评测增强（洁净室融入 CropCanon 新设计系统）**：
  - 知识库视图：入库前切片与元数据预览、`ParseRisk`/失败归因与写入历史审计抽屉、**常用农技标准/手册置顶常驻上下文**（AnythingLLM `usePinDocument`）；
  - 科研问答与笔记工作台：参考 `open-notebook` / `SurfSense` 的多源研究笔记本流，落地按文档聚合引文卡 + `[S1]` 核验徽章 + 点击联动 PDF.js BBox 页内高亮 + 内联 DuckDB 统计表/图表卡；
  - 调试与评测台：补齐前端评测空白（后端已有 `handler/evaluation.go`），落地**命中测试 + 阶段 Trace 折叠 + 持久化农学 Bench 版本回归对比图**。

### 5. 明确不建议替换的底座

- **不换 ParadeDB（`retriever/postgres/`）**：`TriviumDB`（Rust 无 Go SDK）会破坏单 PG 多租户事务；ParadeDB 155 万切片实测延迟与内存表现优异，继续作为主力检索底座。
- **不首期硬拆 `internal/sandbox/`**：`.codegraph` 实测外部非测试入边 998 条，通过配置与 UI 能力开关收口即可。

---

## 三、已入库核验的前沿补充参考仓汇总（`<REFERENCE_ROOT>/` 新增入库）

> 以下模块均已浅克隆至 `<REFERENCE_ROOT>/` 对应分类目录并完成本地一手 `LICENSE` / 源码核验（全量分类索引见 `<REFERENCE_ROOT>/README.md` 与 `manifest.json`）。

| 候选模块与本地目录 | 实核许可与版本 | 定位与互补价值 | 建议接入方式 |
|---|---|---|---|
| **GROBID**（`解析和清洗/grobid-v0.9.1` 稀疏检出 + `grobid_client_python-v0.2.2`） | Apache-2.0（`9777fcc` / `e1b9495`） | 生产级 CPU 学术论文 TEI XML 抽取（作者/机构/章节树/图表/DOI/PMID 与 `References` 剥离） | 外置 HTTP 服务接入 `docparser` / `docreader` |
| **olmOCR 2**（`解析和清洗/olmocr-v0.4.27`） | Apache-2.0（`f7cfe4c`） | Ai2 开源 GPU VLM PDF→Markdown 管线（公式与表格单元测试奖励训练） | 与 `MinerU`/`Docling` 在甘蔗/水稻难例样本上盲测择优 |
| **dots.ocr**（`解析和清洗/dots.ocr-d1130`） | MIT 优先（`36d7248`，附加协议第 1.6 条明示 MIT 优先且第 2.1 条允许商用） | 轻量多语种单阶段版面+OCR+公式+表格解析模型 | 与 `MinerU`/`olmOCR 2` 同台评估中文/多语种农学文献表现 |
| **HippoRAG 2**（`索引与图树检索/HippoRAG-v2.0.0a5`） | MIT（`d5c8329`，含 MCP Server） | OpenIE 三元组 + **段落节点** + 同义边 + Personalized PageRank 增量多跳检索 | 洁净室将“段落节点 + 同义边 + PPR”融入 WeKnora Neo4j + PG 切片 |
| **LightRAG**（`索引与图树检索/LightRAG-v1.5.8`） | MIT（`7169588d`） | 双层实体-关系增量混合检索（local/global/hybrid/mix），支持文档级增量增删 | 借鉴其双层增量更新与混合模式路由 |
| **PageIndex**（`索引与图树检索/PageIndex-d1130`） | MIT（`40aaee01`） | 无向量层级目录树推理与行/页级引文检索 | 与 `RAGFlow` 大纲树工具互补，适合 500 页农学专著/农业标准定向下钻 |
| **LettuceDetect**（`核验与评测/LettuceDetect-v0.2.3`） | MIT（`dcce161`） | 开源 Token/Span 级 RAG 幻觉定位器 | 可选接入生成后核验插件，与确定性 `verify_quote` 互补抓语义偷换 |
| **Planteome / Crop Ontology 5 仓**（`农学本体与词表/`）+ **FAO AGROVOC**（官方 RDF/SPARQL，无官方 Git 仓） | CC-BY-4.0 / Crop Ontology Zenodo DOI / FAO LOD | 跨物种植物性状顶层本体（`TO`）、15+ 作物映射、水稻/小麦/甘薯精确同义词；**已核实甘蔗无现成 CO 仓，须基于 `TO` + AGROVOC 自建甘蔗本体** | 离线编译为 CropCanon 农学同义词种子库与 Neo4j 有向农学 Schema |
| **科研工作台 UX 补充**（`研究工作台与笔记/open-notebook-v1.16.0` MIT、`SurfSense-v2.4.0` Apache-2.0；`khoj-v1.42.10` AGPL-3.0 仅观摩） | MIT / Apache-2.0（`khoj` AGPL 禁拷码） | 多源 NotebookLM 式科研工作台、笔记转换、跟踪修订与文档研究代理 UX | 供 `CropCanon` 新版科研工作台 UI 排版与多源研究笔记流借鉴 |

---

## 四、待拍板决策清单（收敛 `Q2`、`Q3`、`Q4-detail`）

1. **解析组合**：是否锁定「`docreader`（并入 Docling OMML/Symbol + `scansci-pdf` 质检 + 5 路质量路由与 VLM 兜底）+ 外置 `MinerU`（难例/扫描专著）+ 外置 `GROBID`（学术论文结构与参考文献剥离）」？
2. **检索与核验组合**：是否在 `chat_pipeline` 原生落地「农学同义词扩展（`Planteome` + `AGROVOC` 种子）+ 多作物/`ParseRisk`/版本门禁 + 前后双防幻觉核验（`ai-localbase` + `enterprise-rag` 规则）+ 按需 SAG2/HippoRAG 2 多跳插件」，并升级 `data_analysis.go` 为多表确定性农业统计引擎？
3. **Wiki、图谱与学术摄取**：是否基于 WeKnora 原生 `wiki_ingest` + Neo4j 改造农学本体、主动 Lint、Louvain 研究空白、无破坏双链与 Query-to-Wiki，并新增合规 `academic/` 连接器（OpenAlex/CrossRef/PubMed/arXiv/期刊 RSS）？
4. **首期取舍边界**：评测与命中调试面板、大专著滚动蒸馏（`AI-reads-books` 模式）、`LettuceDetect` 语义幻觉检测、`PageIndex` 长书目录树推理四项，哪些进 v1 主线、哪些排入 v1.1 扩展子任务？
