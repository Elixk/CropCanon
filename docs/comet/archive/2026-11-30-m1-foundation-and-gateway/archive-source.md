# 归档材料来源

- Parent Run: cropcanon-platform-v1
- Archive Action: cropcanon-platform-v1:11
- Contract: 509c14d34543a6f019d72c7a587f44ab8ba5aa5f6043fe0ae0db8b5e04217ae8
- Candidate: 7b51c4fa5bbed309ac40ee85f97fc9f990211748
- Verifier: subagent-m1-foundation-verifier-1
- Integration checks: cropcanon-platform-v1:10
- Shape confirmation: 37e44a7751809d0ea5a2fc00cc532a2d556de7cf08fc7bd6c114011863a35372

- brief.md: SHA256 9621ed04212c64f5fb488c65a34215cdaf2d9b45e6b7147bd36278284344036c
- specs/cropcanon-agristats/spec.md: SHA256 53fe08b49a1b7e911f4b487f9be41d44f5f42ac29d43709b34210b77838d699d
- specs/cropcanon-eval-distill/spec.md: SHA256 4bf70223c0666b1f97c22dbb36a3ee7589d5996103b0d46289c226b0f12be561
- specs/cropcanon-foundation/spec.md: SHA256 7fefc28600bbc5cb39f2a08d6e2ac5709caee0e0cc4fbbb48af0c36bc981726e
- specs/cropcanon-ingestion-quarantine/spec.md: SHA256 89560d014207299709f2a556eec4a95ad90fa6d6fd2f6fa910495cd6584c9eb5
- specs/cropcanon-knowledge-synthesis/spec.md: SHA256 55d2e3d74c1b7f8664910b360f1696bccb21d5da8e2d896bcd013561b967f875
- specs/cropcanon-retrieval-verification/spec.md: SHA256 24bb3a3923747486d197fad5b8fcf3b0ffb0131880475f82c8ce3df7b9d8a46b

## Parent 原始简报

# 目标

以 `Tencent/WeKnora v0.9.0`（`f17ee8a8d`，MIT）源码为工程底座，在独立仓库 `git@github.com:Elixk/CropCanon.git`（工作目录 `CropCanon/`）上完成面向作物科学/农业科研领域的全栈功能二开，在 M1–M6 六大阶段交付可量化验证的 **CropCanon v1 核心引擎与冻结 API/SSE 契约**，为后续独立走 `design` 工作流开展的新版 UI 重构奠定零返工基础：

1. **底座收口与推理网关原生化（M1）**：通过能力开关收起无关商业企业面，原生接入 `opencode-go` 与本地 `mac2` 嵌入/重排服务，建立 64 位 Linux amd64 容器化构建与回归基线。
2. **质量感知解析与数据库级 `ParseRisk` 隔离（M2）**：升级 `docreader` 前置质检、Word OMML/Symbol PUA 还原与 5 路 PDF 质量路由，外置对接 `GROBID` / `MinerU`，并修补 ParadeDB BM25 与 pgvector 的排除过滤，实现 `ParseRisk` 零泄漏。
3. **农学检索路由、本体扩展与前后双防幻觉核验（M3）**：基于 `chat_pipeline.Plugin` 接缝落地多作物隔离/跨作物桥接、`Planteome`+甘蔗同义词扩展、按需 SAG2 多跳、DPP 多样性重排、`[S1]` 证据注册表及前后双核验门禁。
4. **多表确定性农业统计引擎（M4）**：突破 WeKnora 单表限制，基于内嵌 DuckDB 构建确定性农业统计路由、多表 Join、单位换算与结构化图表载荷输出。
5. **农学有向图谱、专题 Wiki 与合规学术摄取（M5）**：特化 Neo4j 与 `wiki_ingest*` 为农学本体，补齐 Louvain 研究空白、HippoRAG 2 式增量 PPR、语义矛盾 Lint、无破坏双链与问答回流，并新增零灰源 `academic/` 文献连接器。
6. **持久化农学 Bench 评测、长专著蒸馏与契约冻结（M6）**：替换纯内存评测为 Postgres 持久化版本回归，落地长专著滚动记忆蒸馏，并冻结全部 REST/SSE 契约供下游 UI 设计专项消费。

# 范围

本父任务统筹 `CropCanon` v1 后端核心引擎、Python `docreader` 解析管线、领域元数据与数据库迁移、MCP 工具接口及冻结 API/SSE 契约（M1–M6）。完整架构依据、双轨治理（修复轨/退役轨）与备选方案分析见 [`2026-11-30-cropcanon-weknora-modification-plan.md`](../../../../.agents/notes/proposed/architecture/2026-11-30-cropcanon-weknora-modification-plan.md)；参考仓许可核验见 [`2026-11-30-reference-modules-fusion-blueprint.md`](../../../../.trellis/research/2026-11-30-reference-modules-fusion-blueprint.md)。

## 目录结构

### 新建

- `internal/cropcanon/` — CropCanon 领域核心高内聚 Go 包，隔离业务逻辑并降低对 WeKnora 热点文件的侵入：
  - `internal/cropcanon/taxonomy/` — 农学本体与中英拉丁学名/性状同义词词典加载器与编译脚本。
  - `internal/cropcanon/router/` — 多作物知识库隔离、跨作物桥接与 `ParseRisk`/旧版标准排除路由器。
  - `internal/cropcanon/verifier/` — 生成前证据属性覆盖门禁、生成后 70 字符原句/数值量级/否定词核验器及可选 `LettuceDetect` 适配器。
  - `internal/cropcanon/agristats/` — 多表农业统计 DuckDB 目录注册、表特征分流、多表 Join 规划、单位换算与结构化图表载荷生成。
  - `internal/cropcanon/graphinsights/` — Neo4j 农学本体模板、Louvain 社区与研究空白计算及 HippoRAG 2 式段落节点 PPR 多跳排序。
  - `internal/cropcanon/bookdistill/` — 农学长专著滚动记忆状态机与 SHA-256 断点续跑蒸馏器。
- `internal/application/service/chat_pipeline/{crop_domain_route,multihop_sag2,evidence_gate,answer_verify}.go` — 挂载至 `EventManager` 的 4 个 CropCanon 管线插件。
- `internal/models/providers/{opencode_go,local_crop_inference}.go` — `opencode-go` 与本地 `mac2` 嵌入/重排原生 Provider。
- `internal/infrastructure/docparser/grobid_converter.go` — 外置 `GROBID` HTTP TEI XML 解析适配器。
- `internal/agent/tools/{read_vision_page,doc_outline}.go` — 问答期按页 VLM 复核与长书大纲树导航工具。
- `internal/datasource/connector/academic/` — 合规开放学术文献连接器（OpenAlex/CrossRef/Semantic Scholar/PubMed/arXiv/期刊 RSS）。
- `docreader/parser/{preflight,omml_converter,symbol_fonts}.py` — 入库前置质检（魔数/CAJ/乱码）与 Docling MIT OMML/Symbol PUA 转换模块。
- `config/cropcanon.yaml` & `deploy/docker-compose.cropcanon.yml` — CropCanon 发行配置与隔离容器编排。
- `migrations/` — 新增 `evaluation_runs`、`evaluation_case_results` 与必要索引迁移脚本。
- `docs/api/cropcanon-v1-contract.md` — 冻结供后续 UI 设计专项消费的 REST/SSE/数据模型契约清单。

### 修改

- `internal/handler/deployment_capabilities.go` — 增加 CropCanon 能力收口配置，默认隐藏商业 IM、`embed`、`organizations`、`sandbox`。
- `internal/models/providers/definition.go`、`internal/types/builtin_agent_config.go` — 注册新增 Provider 与 3 个农学默认智能体。
- `internal/infrastructure/docparser/engines.go` — 注册 `grobid` 引擎并保留 `mineru` 外置边界。
- `docreader/parser/{pdf_parser,docx2_parser,source_locator}.py` — 升级 5 路质量感知页路由、分批 VLM 补救、DOCX OMML/MHT 回退及 `References` 标记透传。
- `internal/application/service/knowledge_process.go` — 最小钩子落盘 `parse_risk` 元数据与自动绑定隔离 `TagID`。
- `internal/types/retriever.go` & `internal/application/repository/retriever/postgres/repository.go` — 新增 `ExcludeTagIDs`，并在 `KeywordsRetrieve`（ParadeDB BM25）与 `VectorRetrieve` SQL `WHERE` 中同步强制下推 `ExcludeKnowledgeIDs`/`ExcludeTagIDs`。
- `internal/types/chat_manage.go`、`internal/container/container.go`、`internal/application/service/session_knowledge_qa.go` — 增加领域请求字段、3 个标准 `EventType`（`DOMAIN_ROUTE`/`EVIDENCE_GATE`/`ANSWER_VERIFY`）与插件注册接线。
- `internal/application/service/chat_pipeline/{query_expansion,rerank,citation_sources,data_analysis}.go` — 替换为农学同义词扩展、增加 DPP/版本/时效重排、升级多轮稳定 `[S1]` 注册表并优先路由多表确定性统计引擎。
- `internal/agent/tools/data_analysis.go`、`internal/mcpserver/` — 接入确定性统计工具与领域 MCP 暴露。
- `internal/application/service/{graph,wiki_ingest_taxonomy,wiki_lint,wiki_linkify,evaluation}.go` — 农学本体、折叠缓存、矛盾与断链 Lint、补丁双链、问答回流接口与持久化评测存储。

### 删除

- `docreader` 内旧版弱 OMML 路径在并入 Docling `omml_converter.py` 后同切片退役。
- `internal/application/service/evaluation.go` 内 `evaluationMemoryStorage` 纯内存存储于 M6 Postgres 持久化表上线后同切片退役。

### 明确不建

- 不在本父任务 M1–M6 阶段提前重构前端视觉样式与排版（保留至全部功能定型后走独立 `design` 工作流）。
- 不新建独立于 Go 主服务的长期 Python Sidecar 编排进程（重解析 `docreader`/`MinerU`/`GROBID` 与可选 `LettuceDetect` 除外）。
- 不替换 ParadeDB（PostgreSQL + `pgvector` + BM25）为 TriviumDB/ES/Milvus。
- 不在首期物理拆除高耦合的 `internal/sandbox/`（998 外部入边）与 `internal/im/`，统一通过能力开关收口。

# 非目标

- 不触碰或破坏 `<private-hostname>:/data/rag/` 原版 RAGFlow、`<private-hostname>:/data/ragflow_v1/`、`mac2` 共存科研进程及本机网络代理配置。
- 不引入任何 GPL/AGPL 传染代码、Dify/FastGPT 源码或 UI 布局、商用 `ee/` 目录、Sci-Hub/LibGen/Tor/反爬绕过验证码或禁用 TLS 校验的代码。
- 不在当前父任务中开展前端视觉设计系统与全站 UI 重构（已按 D4 后置至功能全部验收完成后的 UI 专项任务）。
- 不将含历史主机私密路径的 `ops-local/current-fasion/` 提交至版本库，也不在未获授权前执行 `git push`。

# 验收示例

1. **M1 底座与网关就绪**：在 Linux amd64 构建/测试环境下，CropCanon 发行模式通过 `GET /api/v1/system/capabilities` 默认关闭商业 IM/`embed`/`organizations`/`sandbox`，原生 `opencode-go`（含自定义头与 `reasoning_effort`/`reasoning_content`）及 `mac2` 嵌入/重排 Provider 与 3 个农学默认智能体通过单元与集成测试，且配置接口零密钥明文回显。
2. **M2 解析质检与 `ParseRisk` 零泄漏**：`docreader` 通过坏 PDF/知网 CAJ 前置拦截、DOCX OMML+Symbol PUA+MHT 还原、PDF 5 路页路由（含 PUA 阈值与 VLM 降级）及外置 `GROBID`/`MinerU` 路由验证；对标记 `ParseRisk` 的文档，在 `audit_mode=false` 下 ParadeDB BM25（`KeywordsRetrieve`）与 pgvector（`VectorRetrieve`）两条路径召回恒为 `0`，在 `audit_mode=true` 下可召回并携带风险标。
3. **M3 农学检索、多跳与防幻觉核验**：单作物查询严格隔离他作物库且明确比较查询可跨作物桥接；基于 `Planteome`+甘蔗词典的同义词扩展在跨语种农学测试集上保持原词优先并提升召回；按需 SAG2 多跳在预算上限与 Reranker 异常时稳定 fail-open；前后双防幻觉核验对数值篡改、10 倍量级误差、否定词翻转与无证据 4 类测试桩实现 100% 拦截或拒答（拒答时清空引用），并经 SSE 输出 `verification` 结构化载荷。
4. **M4 多表确定性农业统计引擎**：`agristats` 基于内嵌 DuckDB 支持多统计表注册与 Join 规划，在 `STATS-01..08` 及新增多表单位换算测试集上达成 100% 数值精确度并输出含明细表、执行 SQL、出处与图表 Spec 的结构化载荷；非规范统计查询无损回退原单表 DuckDB 分析。
5. **M5 农学图谱、Wiki 特化与合规学术源**：Neo4j 农学有向本体抽取、Louvain 社区与研究空白报告及 HippoRAG 2 式段落节点 PPR 排序通过实测；`WikiLintService` 检出矛盾数值页与断链修复候选，`wiki_linkify` 补丁式双链不破坏原正文，`promote-qa` 成功将已核验问答沉淀为 Wiki 页；`academic/` 连接器在合规开放源（OpenAlex/CrossRef/PubMed/arXiv/RSS）下完成 `DOI→arXiv→PMID` 去重与假 PDF 拦截，且静态检查确认 0 灰源、0 禁用 TLS。
6. **M6 持久化农学评测、专著蒸馏与契约冻结**：评测任务与逐题 `PipelineTrace` 持久化至 Postgres 且重启不丢失，支持导入农学 Bench 数据集并输出跨版本指标对比；长专著滚动记忆蒸馏支持从 SHA-256 检查点无损续跑；冻结的 `docs/api/cropcanon-v1-contract.md` 覆盖全部 M1–M6 REST/SSE 契约且 `threel verify --root .` 全项通过。

# 约束与不变量

- **许可证与合规**：仓库本体沿用 MIT 许可并保留 Tencent 版权与 `THIRD_PARTY_NOTICES.md`；移植 Apache-2.0 代码须登记 NOTICE；`MinerU` 仅外置调用并保留署名；严禁混入 GPL/AGPL/商业 `ee/` 或灰源/禁 TLS 代码。
- **隐私脱敏**：源码、注释、测试夹具与文档严禁出现本机私有用户路径、明文口令或 API Key；仓库本地 Git 提交署名固定为匿名作者。
- **可降级原则**：外置 `GROBID`/`MinerU`/VLM/`LettuceDetect` 或多跳重排不可用时，必须显式降级并记录状态（或标 `ParseRisk`），严禁静默丢文本或阻塞基础问答。
- **上游参考**：保留 `upstream`（`Tencent/WeKnora.git`，`pushurl=no_push`）仅作按需择优审阅，以自主维护 `CropCanon` `main` 主干为主。

# 关键决定

- **D1（已确认｜仓库根目录对齐）**：`CropCanon/` 为唯一 Git 与 Comet/Threel 根目录，前序运维记录归入 `docs/ops/`，含主机路径的旧 RAGFlow 手册留在本地忽略目录 `ops-local/current-fasion/`。
- **D2（已确认｜前端工程复用）**：后续前端二开基于现有 Vue 3.5 + Vite + TypeScript 工程推进，不推倒重换框架。
- **D3（已确认｜自主维护与 MIT 许可）**：基于 WeKnora v0.9.0 自主维护 `CropCanon` `main` 主干，沿用 MIT，保留 `upstream (no_push)` 仅作按需择优借鉴。
- **D4（已确认｜UI 设计后置策略）**：UI 视觉与排版重构明确排在全部后端功能完善并通过验收之后，届时走用户的 `design` 工作流系统化设计实施。
- **D5（已选推进方式）**：选择 **A（多会话协作）**——当前主会话负责统筹调度与串行集成，可执行子任务由独立会话/subagent 并行实施并由独立只读 Verifier 验收。
- **D6（Supervisor 父任务与 6 子任务拆分）**：由 Supervisor Change `cropcanon-platform-v1` 统筹 6 个可独立实现与验证的子任务：
  - `m1-foundation-and-gateway`（无前置，覆盖 `A1`）
  - `m2-parsing-and-quarantine`（依赖 `m1`，覆盖 `A2`）
  - `m4-agristats-duckdb`（依赖 `m1`，可与 `m2`/`m3` 并行，覆盖 `A4`）
  - `m3-retrieval-and-verification`（依赖 `m2`，覆盖 `A3`）
  - `m5-graph-wiki-and-academic`（依赖 `m2`、`m3`，覆盖 `A5`）
  - `m6-eval-distill-and-api-freeze`（依赖 `m3`、`m4`、`m5`，覆盖 `A6`）
- **R1（待随 Shape 最终确认｜原生接缝路线）**：核心领域能力沿 WeKnora Go 接缝原生内化（`internal/cropcanon/` + `chat_pipeline.Plugin`），重解析外置进程边界，非农学高耦合包（`internal/sandbox/`、`internal/im/`）首期通过 `deployment_capabilities` 开关收口不硬删。
- **R2（待随 Shape 最终确认｜v1 范围取舍）**：`GROBID` 外置适配器、`academic/` 合规学术连接器与 `bookdistill` 长专著蒸馏纳入 v1（M2/M5/M6），`LettuceDetect` 在 M3 预留可插拔 HTTP Hook（默认关闭，按需启用）。
- **R3（待随 Shape 最终确认｜构建测试载体）**：因本机为 `go1.26.1 windows/386`，M1–M6 完整 64 位 CGO 构建与集成测试统一在 Docker Linux amd64 容器（或 `<private-hostname>`）中执行。
- **R4（待随 Shape 最终确认｜UI 单独接力）**：本父任务 `cropcanon-platform-v1` 聚焦完成 M1–M6 全栈功能闭环并冻结 `docs/api/cropcanon-v1-contract.md` 后归档，随后单独开启走 `design` 工作流的 UI 专项父任务（`cropcanon-ui-v1`）。
