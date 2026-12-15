# CropCanon（基于 WeKnora）二次开发完整记录文档

> **文档性质**：面向研发、运维与课题组维护者的收敛态二次开发总记录（统计截至 `2026-12-14`，线上运行基线 `cropcanon-stage-app:qa-1214-r15`、`cropcanon-stage-docreader:qa-1213-r8`、`cropcanon-stage-frontend:qa-1212-r7`）。  
> **配套文档**：[生产部署、操作与维护手册](ops/OPERATIONS_AND_MAINTENANCE_MANUAL.md) · [现行 API v1 契约](api/cropcanon-v1-contract.md) · [阶段 2 实机收口记录](../.trellis/research/2026-12-14-stage2-p0-closure.md)

---

## 一、项目定位与总体改造概览

**CropCanon** 是基于上游开源 RAG 框架 **WeKnora** 深度特化改造的**农业科研知识管理、可核验文献问答、确定性农业统计与长专著阅读平台**（当前重点深耕甘蔗学科，架构上支持多作物隔离扩展）。

相较于原始 WeKnora，二次开发围绕农业科研场景的六大痛点完成了系统性重构：

| 痛点维度 | 上游 WeKnora 原始状态 | CropCanon 二次开发收敛实现 |
|---|---|---|
| **平台形态与安全边界** | 面向通用多端 SaaS，含 IM 渠道、飞书/企微集成、代码执行沙箱及混合租户默认配置 | 新增 `EDITION=cropcanon` 发行版门禁，裁除与科研无关的外部渠道/共享/代码沙箱路由，全栈品牌与提示词切换为 CropCanon |
| **模型网关与成本控制** | 仅内置通用商业厂商配置，无 OpenCode Go 协议头及内网受控转发 | 新增原生 `opencode_go`（`User-Agent`、`x-opencode-session`、`reasoning_effort`、思考与正文分离）与 `local_crop_inference` 适配器；落地 `mac2` MPS 免费 2048 维嵌入/重排 + 受控白名单回环中继 |
| **扫描专著与乱码污染** | 扫描 PDF / PUA 符号乱码易静默入库污染检索，长书在图片 URL 改写后丢失页码定位 | 建立 5 路页质检路由、`ParseRisk` 数据库级双路径零泄漏隔离、DOCX OMML/Symbol PUA/MHT 还原、GROBID 结构化章节、人工 OCR 逐页审核流、`RemapBlocks` 长书保真定位与离线精准页码补齐 |
| **农学检索与防幻觉** | 通用语义检索，缺少作物分库隔离、拉丁学名/性状同义词与严格数值/标准号核验 | 新增多作物领域路由、`Planteome`/甘蔗本体加权扩展、SAG2 按需多跳、DPP 多样性重排、`doc_outline` / `read_vision_page` 工具，以及前后双防幻觉核验器（编号/数值/量级/表格行/否定翻转 + SSE `verification` 载荷） |
| **农业统计数据查询** | 表格切成文本切片交给 LLM 估读，易产生跨年错配、排名幻觉或单位换算错误 | 新增 `AgriStats` DuckDB 确定性统计引擎（6 张统计表 524 行，直接输出 SQL 审计证据），并内置跨年重复源数据冲突拦截护栏 |
| **前端体验与文献生态** | 通用管理后台风格，缺少科研工作台与文献持续入库闭环 | 按方向 B（*Modern Botanical Studio*）重构全套前端设计令牌与悬浮工作台，新增 `OcrReviewDrawer` 审核抽屉、运维看板、PaperPipe 原生 PDF 接收端与每日加密灾备体系 |

---

## 二、分层二次开发明细（M1–M7 及阶段 2 硬化）

### 2.1 M1：发行版门禁、原生模型网关与凭据隔离

- **核心模块**：
  - `config/cropcanon.yaml`、`internal/config/`、`internal/router/`：引入 `EDITION=cropcanon` 发行版能力裁剪，关闭 IM 渠道、代码沙箱与桌面活动等非科研路由，并保持启动路由断言一致。
  - `internal/models/providers/opencode_go.go`：注册 `opencode_go` 推理网关，支持 `https://opencode.ai/inference/go/openai/v1`（向后兼容旧版 `/zen/go/v1` 识别）、自定义 `User-Agent`、会话粘性头 `x-opencode-session`、多档 `reasoning_effort` 映射与 `reasoning_content` 正文分离。
  - `internal/models/providers/local_crop_inference.go`：注册内网 `local_crop_inference` 适配器，直连 `mac2` MPS 托管的 `Qwen/Qwen3-Embedding-8B`（2048 维）与 `Qwen/Qwen3-Reranker-4B`。
  - `internal/handler/model_credentials.go` 与 `internal/handler/dto/`：凭据与普通模型属性彻底解耦，敏感字段标记 `Secret: true`，接口回显强制脱敏，底层由 `SYSTEM_AES_KEY` 加密存储。
- **对应规格与测试**：[cropcanon-foundation spec](comet/specs/cropcanon-foundation/spec.md)、`internal/models/providers/cropcanon_providers_test.go`。

### 2.2 M2：质量感知解析、ParseRisk 双路径隔离与 OCR 审核闭环

- **文档前置质检与格式还原（`docreader/parser/`）**：
  - `preflight.py`：纯 CPU 拦截损坏 PDF（缺 `%PDF`/`%%EOF`）、`<50KB` 单页错误拦截页及知网 `CAJ`/`KDH`/`NH`/`TEB` 文件头。
  - `docx2_parser.py`、`omml_converter.py`、`symbol_fonts.py`：引入 OMML 数学公式转 LaTeX、Word Symbol/PUA 字符还原及 `afchunk.mht` 回退抽取。
  - `pdf_parser.py`：实现 `TEXT` / `TABLE` / `GARBLED` / `SCAN` / `GRAPHIC` 5 路页路由、span 级 PUA 阈值与中英文乱码校准；保留被隔离扫描件的可读审核文本供后续低成本评估，避免静默丢页。
- **外置学术解析与页级视觉工具**：
  - 集成 `GROBID`（`0.8.2-crf`）提取学术论文 TEI XML 章节树并分离 `References` 参考文献区。
  - 新增 Agent 工具 `read_vision_page`，允许问答或审计阶段按需对原始 PDF 单页实时渲染并调用 `VLLM` 核查图表与公式。
- **数据库级 `ParseRisk` 零泄漏隔离**：
  - `internal/cropcanon/quarantine/quarantine.go`：统一管理 `parse_risk`、`parse_quality_score`、`risk_reasons`、`resolved_risk_reasons` 与 `quarantine_tag_id` 生命周期契约（`ApplyToKnowledge` / `IsParseRiskResult`）。
  - `internal/application/repository/retriever/postgres/repository.go`：在 ParadeDB BM25（`KeywordsRetrieve`）与 pgvector（`VectorRetrieve`）的 SQL `WHERE`（`LIMIT TopK` 之前）同步执行 `ExcludeKnowledgeIDs` 与 `ExcludeTagIDs` 过滤；默认检索（`audit_mode=false`）严格 `0` 泄漏，审计模式（`audit_mode=true`）可定点溯源。
- **人工 OCR 逐页审核与受控沙箱**：
  - 后端 `internal/cropcanon/ocrreview/`（含 `relay.go`、`assist.go`）+ 独立无网 CPU RapidOCR 容器（`cropcanon-stage-ocr`，Unix Socket）+ `mac2` 逐页对照中继（`ocr_relay.py` + `ocr_tunnel.py`）+ 前端 `OcrReviewDrawer` 审核抽屉，形成“隔离查看 → 逐页对照 → 人工审定”完整闭环。
- **对应规格**：[cropcanon-ingestion-quarantine spec](comet/specs/cropcanon-ingestion-quarantine/spec.md)。

### 2.3 M3：农学领域检索、跨语种扩展与双防幻觉核验

- **检索增强管线（`internal/application/service/chat_pipeline/` & `knowledgebase_search_fusion.go`）**：
  - `crop_domain_route.go`：单作物查询严格锁定对应作物库与公共农学库，跨作物比较查询按需桥接，默认排除 `ParseRisk` 与 `superseded` 废止标准。
  - `query_expansion.go` & `internal/cropcanon/taxonomy/`：集成 `Planteome` 性状本体与甘蔗中英术语库（含组织培养、体细胞胚胎发生、愈伤组织诱导等跨语种概念），执行非侵入加权扩展，并对缺失概念分组补检，防止单一词汇占满召回位。
  - `knowledgebase_search_fusion.go`：混合检索为满足严格多关键词/短语匹配的证据保留候选席位。
  - `multihop_sag2.go` & `rerank.go`：支持预算受控的 SAG2 多跳扩展（超时/超预算自动 fail-open 保序降级）与 DPP 多样性重排（防止单页切片垄断 Top-K）；Agent 新增 `doc_outline` 目录树导航工具。
- **前后双防幻觉核验（`internal/cropcanon/verifier/` & `chat_pipeline/{evidence_gate,answer_verify,citation_sources}.go`）**：
  - `EVIDENCE_GATE`：生成前检查证据覆盖度，对无依据提问及虚构标准号/品种号直接短路拒答并清空引用。
  - `citation_sources.go`：维护多轮对话首见稳定的 `[S1]` 证据注册表。
  - `ANSWER_VERIFY`：生成后逐句核查原文重叠、年份/地区/作物/数值/单位绑定、`1/1e3/1e6/1e9` 量级容差、否定词翻转以及表格行/标题/等级/区间/复合阈值（广西甘蔗抗旱标准 10 行表格核验 `10/10`），通过 SSE `verification` 事件输出 `supported` / `unsupported` / `abstained`。
  - 外发正文清理特定出版社下载水印，保留完整正文与可追溯引用。
- **对应规格**：[cropcanon-retrieval-verification spec](comet/specs/cropcanon-retrieval-verification/spec.md)。

### 2.4 M4：AgriStats DuckDB 确定性统计与源数据冲突拦截

- **核心模块**：`internal/cropcanon/agristats/`（`router.go`、`planner.go`、`executor.go`、`payload.go`、`source_conflict.go`）及 `internal/application/service/chat_pipeline/stats_source_filter.go`。
- **数据资产**：DuckDB 内建 6 张结构化农业统计表（共 `524` 行），覆盖全球主要产糖国（FAO 数据库 2010–2023）及国内甘蔗/糖料统计；查询直接走确定性 SQL 并附带完整审计表、来源说明与 SQL 语句。
- **源数据污染保护（r12+）**：排查确认原始文件 `2010-2022年甘蔗总产量、收获面积与单产.docx` 存在 47 个非中国地区 2021–2022 年产量/面积跨年重复（其中 42 个地区与 2010 年雷同，94 条记录定位、74 条换算偏差 `>5%`）。系统已上线双层防护：
  1. 确定性统计通道自动拦截受影响的 2021–2022 全球总产量、收获面积、排名与衍生计算，返回明确待复核提示；
  2. `stats_source_filter.go` 阻断异常表格切片经普通 RAG 重新混入生成上下文，同时保留 2023 年、中国独立来源及未受污染指标的正常回答。
- **对应规格**：[cropcanon-agristats spec](comet/specs/cropcanon-agristats/spec.md)。

### 2.5 M5：农学知识图谱、Wiki 合成与学术连接器

- **核心模块**：`internal/cropcanon/graph/`、`internal/application/service/wiki*`、`internal/cropcanon/academic/`。
- **主要改造**：
  - 基于 Neo4j + APOC 建立农学有向本体图谱，支持 2 跳关系召回、Louvain 社区洞察与 HippoRAG-2 PPR 检索扩展；
  - 增强 Wiki 折叠、双向链接与 `promote-qa`（带严格 RBAC 与租户隔离校验）；
  - 学术源连接器补齐 OpenAIRE 兼容、OA 首页文本验真与持久化引文编号。
- **对应规格**：[cropcanon-knowledge-synthesis spec](comet/specs/cropcanon-knowledge-synthesis/spec.md)。

### 2.6 M6：长专著蒸馏、长书页码精确定位与评测持久化

- **长专著处理与多格式分页（`bookdistill`）**：支持多格式电子书分页与本地 `pdf-inspector` / `RapidOCR` / 外置 `MinerU` / `VLLM` 分级解析，以及带 SHA-256 断点的滚动记忆蒸馏。
- **长书页码保真定位架构根因修复（`9b9d14972`，已随 `r15` 上线）**：
  - 定位并修复 `internal/sourceloc/remap.go` 中的 `RemapBlocks`：此前在图片 URL 改写后退回全局 `Align`，重复页眉或局部双栏重排会让单调 `cursor` 跨页跳越导致数千条切片丢定位。
  - 修复后：未改写行经 `matchLines` + 逐字符全等校验直接映射保留原 `bbox`/`page`；仅对触及图片/表格改写的行在相邻锚点局部窗口内执行 `Align`，严格零比例插值。
- **离线精确页码修复工具**：新增 `scripts/book_page_candidates.py` 及单测 `scripts/test_book_page_candidates.py`（基于 `pdftotext` 文字层 + 原件 SHA-256 + 双 96 字符唯一锚点 + 顺序冲突零容忍 + `partial=true` 零伪造 BBox），已用于对 `#54`（`+5,111` 切片）、`#55`（`+624` 切片）、`#61`（`+100` 切片）、`#51`（`+24`）、`#58`（`+7`）完成无损定位补齐。
- **农学评测持久化**：持久化 `evaluation_runs` 评测结果，严禁使用标准答案反补生成证据。
- **对应规格**：[cropcanon-eval-distill spec](comet/specs/cropcanon-eval-distill/spec.md)。

### 2.7 M7 与阶段 2：前端植物工作台、PaperPipe 集成、OpenCode Go 受控中继与运维闭环

- **前端重构（`frontend/src/`）**：按方向 B（*Modern Botanical Studio*）重写 CSS 设计令牌、主题防闪烁、动效体系与悬浮工作台，彻底替换用户可见的 WeKnora 文案与外链，新增 `OcrReviewDrawer` 审核抽屉与 `cropcanon-operations` 运维看板入口。
- **PaperPipe 自动论文入库接收端**：在 `19522` 实现原生 PDF 接收（`internal/handler/paperpipe.go` 严格表单/元数据白名单、`builtin` 零付费解析策略）、SHA-256/MD5 原件去重（重复上传返回 HTTP `409 duplicate_file` 并恢复原文档 ID、不改写原 `created_at`）、单库作用域 `X-API-Key` 鉴权与重启回执恢复；已与 `mac2` 主 `PaperPipe-V2`（`:8766` + `local.paperpipe.daemon`，支持 OA 24×7 + `CarsiWindowGuard` `07:00–23:00` 并平滑替代旧独立 `local.paperpipe.cane-daily`）经 `127.0.0.1:29522` 加密隧道完成生产级联调，接收端无日频限流。
- **OpenCode Go 受控回环中继与隧道（`52e3acb0a`，已随 `r15` 上线）**：
  - 新增 `scripts/cropcanon/opencode_relay.py` 与 `test_opencode_relay.py`（7/7 通过），在 `mac2` 仅绑定 `127.0.0.1:29625`，严格白名单锁定 `deepseek-v4.1-flash` / `hy4-flash` / `mimo-v2.6-flash`、支持原生系统代理感知与实时 SSE 分块透传、保留 `deepseek-v4.1-flash` `reasoning_effort: "none"`（0 思考 token，降低 10 倍消耗）及 5 分钟缓存 `/v1/usage` 配额熔断；
  - 在 `linux5` 部署只读无特权容器 `cropcanon-stage-opencode-tunnel`（内网 `http://opencode-tunnel:18195/v1`，SSH 强制 `restrict,port-forwarding,command="/usr/bin/false",permitopen="127.0.0.1:29625"`），实现 OpenCode Go 凭据绝不离开 `mac2` 且不暴露宿主机端口。
- **每日加密灾备与隔离恢复演练**：`linux5` 每日定时运行 `daily.py`，备份 `stage.dump`、`minio` 硬链增量、`duckdb`、`graph.json` 与 AES-GCM 加密配置 `config.aesgcm`，并在独立无网容器内完成 `0` 错误全量真机恢复演练（`111s`）。

---

## 三、关键源码目录与脚本索引

| 路径 | 职责说明 |
|---|---|
| `internal/cropcanon/agristats/` | AgriStats DuckDB 确定性统计查询、别名映射与 2021–2022 源冲突护栏 |
| `internal/cropcanon/quarantine/` | `ParseRisk` 标签与元数据生命周期契约及双路径过滤判定 |
| `internal/cropcanon/verifier/` | 科研问答后置核验器（编号、数值、单位、量级、表格行与否定翻转） |
| `internal/cropcanon/taxonomy/` | 农学与甘蔗中英术语/学名本体同义词词典 |
| `internal/cropcanon/ocrreview/` | 隔离文档人工 OCR 审核、本地 RapidOCR 沙箱与 `mac2` 逐页对照客户端 |
| `internal/cropcanon/graph/`、`academic/` | 农学有向图谱洞察、OA 学术连接器与运维健康状态聚合 |
| `internal/application/service/chat_pipeline/` | 作物域路由、术语扩展、SAG2 多跳、DPP 重排、统计源过滤、前后双核验门禁 |
| `internal/sourceloc/` | 切片原文页码与 BBox 对齐（含 `remap.go` 长书保真定位修复） |
| `internal/models/providers/{opencode_go,local_crop_inference}.go` | OpenCode Go 推理网关与 `mac2` 本地嵌入/重排原生适配器 |
| `docreader/parser/` | PDF 5 路质检路由、`preflight.py`、`docx2_parser.py`、OMML/Symbol PUA 还原 |
| `frontend/src/` | CropCanon 方向 B 植物工作台前端、`OcrReviewDrawer` 与运维看板 UI |
| `scripts/book_page_candidates.py` | 长书离线精确页码定位候选生成与校验工具（配 `test_book_page_candidates.py`） |
| `scripts/cropcanon/opencode_relay.py` | `mac2` OpenCode Go 回环白名单中继（配 `test_opencode_relay.py`） |
| `scripts/cropcanon/{ocr_relay,ocr_tunnel,ocr_page,scan_triage}.py` | 人工 OCR 逐页对照中继、SSH 隧道与扫描件分诊工具集 |

---

## 四、实测验证总览（截至 `2026-12-15`）

| 验证维度 | 实测结果（`VERIFIED`） |
|---|---|
| **离线 Go `-race` 回归** | `internal/sourceloc` 29/29、`internal/models/providers` 全过、`internal/cropcanon/agristats` 全过、`internal/application/service` 跨包及 `r14` 225/225 离线回归全绿 |
| **前端与脚本单元测试** | 前端 CropCanon 9 套单测 `59/59` 通过；离线脚本单测 `14/14` + `test_opencode_relay.py` `7/7` 通过；`threel verify` 退出码 `0` |
| **正式知识库规模** | 正式甘蔗四库合计 **`1,451`** 份活跃文档（`甘蔗书籍` **`9/9` 本完成、`0` 风险、92%–100% 页码定位**）；全站 `11` 个知识库、`1,483` 活跃文档、`156,241` 切片与 `156,241` 条 `2048` 维向量（0 孤立） |
| **检索、PaperPipe 切流与风险隔离** | 主 `PaperPipe-V2`（`local.paperpipe.daemon`）实机通过 `200 → ready → 409 duplicate_file` 幂等重放与多 Topic 隔离，新入库正宗甘蔗论文混合检索均第 1 名、`ParseRisk` 新文档默认检索 `0` 泄漏；`#61`/`#56`/`#48` 晋升后默认模式探测全部 `1.0` 分第 1 名；隔离库风险文档默认检索 `0` 泄漏、审计模式可定点召回 |
| **OpenCode Go 全栈实测（`r15`）** | `deepseek-v4.1-flash` 调试 `3.14s`（0 思考 token）、`甘蔗科研问答` 跨书引用 `#61` & `#56` 耗时 `7.63s` 且核验器 **`status: "supported"`（3/3 句全过）**；`hy4-flash` 标题摘要 `2.60s`、`快速问答` `2.82s`；`#61` 第 430 页 `Table 3` 真实图像双视觉 OCR：`hy4-flash` `5.28s` 与 `mimo-v2.6-flash` `21.15s` 精准还原比较符与数值；`AgriStats` 2022 拦截 `0.12s` / 2023 返回 `78259 万吨`（`0.13s`）；测后 OpenCode Go 三档额度仍为 `0%` |
| **灾备真机恢复演练** | `daily-20261213T192001Z` 在独立无网 `paradedb` 容器内 `pg_restore --exit-on-error` `0` 错误耗时 `111s` 全量还原（含 1,181 MB HNSW 索引、`config.aesgcm` 解密、DuckDB、Neo4j 与 MinIO 校验） |
| **硬件隔离与稳态** | `linux5` 12 个 `cropcanon-stage-*` 容器全 `healthy`、双 RTX 4090 显存占用 **`0 MiB`**；`mac2` 嵌入/重排连续稳跑 9 天 21 小时+ 零泄漏 |

---

## 五、当前未完全收尾的边界与后续计划（诚实披露）

新版 CropCanon 已完全具备课题组日常科研使用条件；以下 5 项属后续按需推进项，不阻断当前使用：

1. **远端代码推送**：本地 `main` 分支已有已完成验收的阶段 2 提交领先 `origin/main`，待确认后执行 `git push` 同步至 GitHub 远端。
2. **正式入口切流与旧栈退役**：当前新版稳定运行在 `19522` 端口，旧版 `cropcanon-*`（`19222`）与 `ragflow_v1-*` 完整保留作零风险回退；正式切流前需安排停写窗口与冷备。
3. **纯扫描专著与剩余候选书库**：隔离库中纯扫描专著 `#39`（367 页）与 `#41`（257 页）暂未做全书 OCR，其余 60 份历史候选书（含真菌类 35、综合待审 16、甘蔗相关 6、其他作物 3）待分批甄别。
4. **历史统计污染源替换**：`2010-2022` 全球甘蔗统计表的 2021–2022 重复数据已被代码安全拦截，须取得经独立核验的权威替代数据源（如官方 FAOSTAT 导出表）后方可解除限制。
5. **长尾风险文档治理**：正式库中仍有历史解析标记为 `ParseRisk` 的论文 `113` 篇、标准政策专利 `101` 份（均已从默认检索严格隔离，不污染问答），可按需通过审计模式与 `OcrReviewDrawer` 逐步治理；`#61` 检出的少量 Springer 符号字体控制符（`\x01`/`\x04`/`\x05`）后续可统一归入 `symbol_fonts.py` 清洗。
