---
generated_from_state_version: 1
---

# 验证

## 当前结果

- 结果: **已归档**
- 验证情况: **已完成检查，验证结果已确认**
- 目标周期: 1
- 迭代: 1
- 验证器尝试次数: 1
- 完成时间: 2026-11-30T15:06:34.047Z
- 摘要: Independent read-only verification passed for m2-parsing-and-quarantine (A2) at candidateCommit fcac26efe20c664dfd2cefecd6411a39cc887ad3. Request review: M2 scope aligns with brief.md (D6/R1-R3) and spec cropcanon-ingestion-quarantine/spec.md (UI redesign deferred per D4/R4). Verified clean git state, author 安钰 <anyu@noreply.local>, 0 private paths/IPs/secrets/GPL/AGPL/MinerU copied source, MIT attribution on Docling-derived omml_converter.py and symbol_fonts.py, all 3 action 26 runtime check logs (exit 0 with matching SHA-256), full ParseRisk TagID propagation across all non-test IndexInfo sites (knowledge_process.go, image_multimodal.go, chunk.go), PDFParser.parse_stream exception fallback metadata, ParadeDB BM25 & pgvector/SQLite WHERE-before-LIMIT exclusion filters, GROBID/MinerU boundaries, and read_vision_page.

## 验收

| 编号 | 结果 | 来源 | 验收项 | 原因 |
| --- | --- | --- | --- | --- |
| A2 | passed | brief.md | **M2 解析质检与 `ParseRisk` 零泄漏**：`docreader` 通过坏 PDF/知网 CAJ 前置拦截、DOCX OMML+Symbol PUA+MHT 还原、PDF 5 路页路由（含 PUA 阈值与 VLM 降级）及外置 `GROBID`/`MinerU` 路由验证；对标记 `ParseRisk` 的文档，在 `audit_mode=false` 下 ParadeDB BM25（`KeywordsRetrieve`）与 pgvector（`VectorRetrieve`）两条路径召回恒为 `0`，在 `audit_mode=true` 下可召回并携带风险标。 | Verified preflight.py (PDF magic/EOF/cover/CNKI CAJ/KDH/NH/TEB + quality scan), docx2_parser.py (OMML->LaTeX, Symbol PUA U+F000-F0FF, afchunk.mht fallback), pdf_parser.py (5-way router, VLM half-split, parse_stream exception fallback parse_risk=True), grobid_converter.go/engines.go, read_vision_page.go, postgres/sqlite WHERE-before-LIMIT ExcludeTagIDs/ExcludeKnowledgeIDs isolation on audit_mode=false and flagged recall on audit_mode=true, and complete ParseRisk TagID='parse_risk' propagation across all downstream IndexInfo paths. |

## 检查

| 检查 | 命令 | 工作目录 | 状态 | 退出码 | 耗时 |
| --- | --- | --- | --- | ---: | ---: |
| M2 Python docreader preflight, DOCX OMML/Symbol/MHT, 5-way PDF router, parse_stream fallback & DOCX table regression | -m pytest docreader/tests/test_cropcanon_m2.py docreader/tests/test_docx_tables.py -v | . | passed | 0 | 7682 ms |
| M2 Go Linux amd64 CGO core packages, GROBID, modelcontext, Postgres/SQLite FTS5+vec quarantine & agent tool policy tests | -NoProfile -Command git archive --format=tar HEAD \| ssh -o BatchMode=yes <private-hostname> 'docker run --rm -i -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v cropcanon_gomod:/go/pkg/mod -v cropcanon_gocache:/root/.cache/go-build cropcanon-golang:1.26-bookworm bash -c "set -euo pipefail; mkdir -p /src && tar -xf - -C /src && cd /src && go test -count=1 ./internal/types ./internal/cropcanon/... ./internal/infrastructure/docparser/... ./internal/modelcontext ./internal/application/repository/retriever/... && go test -count=1 -v -tags sqlite_fts5 -run TestSQLite ./internal/application/repository/retriever/sqlite && go test -count=1 -v -run \"TestReadVisionPage\|TestEveryBuiltInToolDeclaresAModelHandlePolicy\|TestAvailableToolDefinitionsDeclareModelHandlePolicies\|TestBuiltInToolSchemasAreValidJSON\|TestReadDocument\" ./internal/agent/tools"' | . | passed | 0 | 52056 ms |
| M2 Go Linux amd64 CGO service ParseRisk TagID propagation, image vector, URL security, agent tests and cmd/server build | -NoProfile -Command git archive --format=tar HEAD \| ssh -o BatchMode=yes <private-hostname> 'docker run --rm -i -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v cropcanon_gomod:/go/pkg/mod -v cropcanon_gocache:/root/.cache/go-build cropcanon-golang:1.26-bookworm bash -c "set -euo pipefail; mkdir -p /src && tar -xf - -C /src && cd /src && go test -count=1 -v -run \"TestParseRiskTagPropagation\|TestBuildRetrievalParams\|TestBuildSearchResult\|TestValidateParser\|TestIndexImageVector\|TestRegisterTools\|TestBuildAgentConfig\" ./internal/application/service && go test -count=1 ./internal/application/service/retriever ./internal/application/service/chat_pipeline && go build -o /tmp/cropcanon-server ./cmd/server && rm -f /tmp/cropcanon-server"' | . | passed | 0 | 59045 ms |

### Builder 报告的证据

以下为 Builder 报告，不等同于 Runtime 检查凭据或独立验收结果。

- M2 Python docreader preflight, DOCX OMML/Symbol/MHT, 5-way PDF router, parse_stream fallback & DOCX table regression: passed — —
- M2 Go Linux amd64 CGO core packages, GROBID, modelcontext, Postgres/SQLite FTS5+vec quarantine & agent tool policy tests: passed — —
- M2 Go Linux amd64 CGO service ParseRisk TagID propagation, image vector, URL security, agent tests and cmd/server build: passed — —

## 阻塞项

_无。_

## 风险与跳过的工作

_未报告风险。_

## 之前的迭代

_没有之前的迭代。_



## 结论

Independent read-only verification passed for m2-parsing-and-quarantine (A2) at candidateCommit fcac26efe20c664dfd2cefecd6411a39cc887ad3. Request review: M2 scope aligns with brief.md (D6/R1-R3) and spec cropcanon-ingestion-quarantine/spec.md (UI redesign deferred per D4/R4). Verified clean git state, author 安钰 <anyu@noreply.local>, 0 private paths/IPs/secrets/GPL/AGPL/MinerU copied source, MIT attribution on Docling-derived omml_converter.py and symbol_fonts.py, all 3 action 26 runtime check logs (exit 0 with matching SHA-256), full ParseRisk TagID propagation across all non-test IndexInfo sites (knowledge_process.go, image_multimodal.go, chunk.go), PDFParser.parse_stream exception fallback metadata, ParadeDB BM25 & pgvector/SQLite WHERE-before-LIMIT exclusion filters, GROBID/MinerU boundaries, and read_vision_page.
