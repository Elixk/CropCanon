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
