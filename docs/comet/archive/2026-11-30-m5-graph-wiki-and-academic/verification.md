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
- 完成时间: 2026-11-30T18:33:39.626Z
- 摘要: Independent read-only verification of candidate d0feb89fa6e0d3a7624a8474a5afd71c04ef9765 PASSED Acceptance A5. Verified clean git status, author 安钰 <anyu@noreply.local>, 0 hygiene/compliance/TLS/gray-source violations across be5a1974..HEAD, and both action 43 runtime check logs exited 0 with matching SHA-256 (a144095bc3c9f26df83070f2605921010c8c3f646d837e9f02589f4aca5a3200 and 120fd6b561c8171abef63422b5a8e908de74a22954877dc71cb9a8519860e6b4). Verified production router mounts AnalyzeAgronomicInsights with KB read/tenant guards and graphRepo/evidenceRepo snapshot loading (routes_graph.go, graph_search.go, container.go, routes_graph_test.go), extract.go enforces SanitizeAgronomicGraphData before AddGraph (graph_agronomic_test.go), both POST /api/v1/wiki/promote-qa and /api/v1/knowledgebase/:kb_id/wiki/promote-qa enforce tenant isolation, KB write access, and ownership/admin checks (routes_knowledge.go, rbac.go, wiki_page.go, wiki_promote_qa_test.go, router_wiki_test.go), wiki_ingest.go/wiki_ingest_batch.go wire FoldDocumentWithCache, wiki_page.go RebuildLinks wires PatchLinkify + zero-byte-corruption guard, and academic/connector.go implements journal_rss with Retry-After, DOI->arXiv->PMID dedup, and fake PDF rejection (compliance_test.go).

## 验收

| 编号 | 结果 | 来源 | 验收项 | 原因 |
| --- | --- | --- | --- | --- |
| A5 | passed | brief.md | **M5 农学图谱、Wiki 特化与合规学术源**：Neo4j 农学有向本体抽取、Louvain 社区与研究空白报告及 HippoRAG 2 式段落节点 PPR 排序通过实测；`WikiLintService` 检出矛盾数值页与断链修复候选，`wiki_linkify` 补丁式双链不破坏原正文，`promote-qa` 成功将已核验问答沉淀为 Wiki 页；`academic/` 连接器在合规开放源（OpenAlex/CrossRef/PubMed/arXiv/RSS）下完成 `DOI→arXiv→PMID` 去重与假 PDF 拦截，且静态检查确认 0 灰源、0 禁用 TLS。 | Candidate d0feb89fa6e0d3a7624a8474a5afd71c04ef9765 passes all A5 requirements and resolves all prior defects: (1) routes_graph.go + router.go mount POST /knowledge-bases/:id/graph-insights and /graph-insights with Viewer/KBAccessRead guards and graphRepo/evidenceRepo snapshot loading (routes_graph_test.go); (2) extract.go:380 enforces SanitizeAgronomicGraphData before AddGraph (graph_agronomic_test.go); (3) routes_knowledge.go:394,404-408 + rbac.go:644-725 + handler/wiki_page.go:1328-1450 enforce tenant isolation, KB write access, and creator/Admin+ ownership on both promote-qa endpoints (wiki_promote_qa_test.go, router_wiki_test.go); (4) wiki_ingest.go/wiki_ingest_batch.go wire FoldDocumentWithCache, service/wiki_page.go RebuildLinks wires PatchLinkify + VerifyPatchLinkifyZeroByteCorruption, academic/connector.go implements PlatformJournalRSS with Retry-After and DOI->arXiv->PMID dedup + VerifyOAPDF; (5) both action 43 runtime logs exited 0 with matching SHA-256 and 0 hygiene/compliance violations. |

## 检查

| 检查 | 命令 | 工作目录 | 状态 | 退出码 | 耗时 |
| --- | --- | --- | --- | ---: | ---: |
| M5 Go graphinsights, academic connector (incl. journal_rss), and static compliance tests | -NoProfile -Command git archive --format=tar HEAD \| ssh -o BatchMode=yes <private-hostname> 'docker run --rm -i -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v cropcanon_gomod:/go/pkg/mod -v cropcanon_gocache:/root/.cache/go-build cropcanon-golang:1.26-bookworm bash -c "set -euo pipefail; mkdir -p /src && tar -xf - -C /src && cd /src && go test -count=1 -v ./internal/cropcanon/graphinsights/... ./internal/datasource/connector/academic/... ./internal/datasource"' | . | passed | 0 | 32341 ms |
| M5 Go graph/wiki/extract service, handler, router security tests and server build | -NoProfile -Command git archive --format=tar HEAD \| ssh -o BatchMode=yes <private-hostname> 'docker run --rm -i -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v cropcanon_gomod:/go/pkg/mod -v cropcanon_gocache:/root/.cache/go-build cropcanon-golang:1.26-bookworm bash -c "set -euo pipefail; mkdir -p /src && tar -xf - -C /src && cd /src && go test -count=1 -v -run \"Test(.*Graph.*\|.*Wiki.*\|.*ChunkExtract.*\|.*Linkify.*\|.*PromoteQA.*\|.*RebuildLinks.*\|.*PostProcessGraph.*\|.*BuiltinOperation.*\|.*APIKeyPolicies.*)\" ./internal/application/service ./internal/handler ./internal/router && go build -o /tmp/cropcanon-server ./cmd/server && rm -f /tmp/cropcanon-server"' | . | passed | 0 | 74418 ms |

### Builder 报告的证据

以下为 Builder 报告，不等同于 Runtime 检查凭据或独立验收结果。

- M5 Go graphinsights, academic connector (incl. journal_rss), and static compliance tests: passed — —
- M5 Go graph/wiki/extract service, handler, router security tests and server build: passed — —

## 阻塞项

_无。_

## 风险与跳过的工作

_未报告风险。_

## 之前的迭代

_没有之前的迭代。_



## 结论

Independent read-only verification of candidate d0feb89fa6e0d3a7624a8474a5afd71c04ef9765 PASSED Acceptance A5. Verified clean git status, author 安钰 <anyu@noreply.local>, 0 hygiene/compliance/TLS/gray-source violations across be5a1974..HEAD, and both action 43 runtime check logs exited 0 with matching SHA-256 (a144095bc3c9f26df83070f2605921010c8c3f646d837e9f02589f4aca5a3200 and 120fd6b561c8171abef63422b5a8e908de74a22954877dc71cb9a8519860e6b4). Verified production router mounts AnalyzeAgronomicInsights with KB read/tenant guards and graphRepo/evidenceRepo snapshot loading (routes_graph.go, graph_search.go, container.go, routes_graph_test.go), extract.go enforces SanitizeAgronomicGraphData before AddGraph (graph_agronomic_test.go), both POST /api/v1/wiki/promote-qa and /api/v1/knowledgebase/:kb_id/wiki/promote-qa enforce tenant isolation, KB write access, and ownership/admin checks (routes_knowledge.go, rbac.go, wiki_page.go, wiki_promote_qa_test.go, router_wiki_test.go), wiki_ingest.go/wiki_ingest_batch.go wire FoldDocumentWithCache, wiki_page.go RebuildLinks wires PatchLinkify + zero-byte-corruption guard, and academic/connector.go implements journal_rss with Retry-After, DOI->arXiv->PMID dedup, and fake PDF rejection (compliance_test.go).
