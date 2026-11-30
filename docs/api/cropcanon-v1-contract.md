---
doc_type: contract
---

# CropCanon v1 Backend API, SSE & Schema Contract

This contract freezes the backend interfaces implemented across M1–M6 of `CropCanon` (built on `WeKnora v0.9.0`, MIT) for downstream consumption by the M7 UI redesign (`cropcanon-ui-v1`). All endpoints, HTTP methods, JSON field names, and Server-Sent Events (SSE) payloads below correspond verbatim to the production Go and Python (`docreader`) implementations.

---

## 1. M1 — Deployment Capabilities, Model Providers & Built-in Agents

### 1.1 Deployment Capabilities (`GET /api/v1/system/capabilities`)

- **Handler**: `internal/handler/deployment_capabilities.go` (`SystemHandler.GetDeploymentCapabilities`)
- **Auth**: Any authenticated JWT user (`Viewer+`) or valid workspace API key.
- **Edition Resolution Precedence**: `CROPCANON_EDITION` env -> `WEKNORA_EDITION` env -> config edition -> compile-time `Edition`.
- **Response (`200 OK`)**:

```json
{
  "success": true,
  "data": {
    "edition": "cropcanon",
    "capabilities": {
      "organizations": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "agents": { "supported": true },
      "integrations.im": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "integrations.embed": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "integrations.api": { "supported": true },
      "integrations.mcpserver": { "supported": true },
      "settings.mcp": { "supported": true },
      "settings.websearch": { "supported": true },
      "settings.vectorstore": { "supported": true },
      "settings.storage": { "supported": true },
      "settings.sandbox": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "settings.sandbox.docker": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "settings.sandbox.host": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "settings.sandbox.remote": { "supported": false, "reason": "not_supported_in_cropcanon" },
      "settings.sandbox.user_allocation": { "supported": false, "reason": "not_supported_in_cropcanon" }
    }
  }
}
```

### 1.2 Native Model Providers (`GET /api/v1/models/providers`)

| Provider ID | Supported `ModelTypes` | Default Base URL | Extra Fields (`ExtraConfig`) | Secret Redaction & Wire Behavior |
|---|---|---|---|---|
| `opencode_go` | `KnowledgeQA`, `VLLM` | `https://opencode.ai/zen/go/v1` | `user_agent` (default `"opencode/1.0"`), `session_id`, `gateway_token` (`Secret: true`) | Injects `User-Agent` and sticky `x-opencode-session` header; maps `ThinkingLevels` (`none`/`minimal`/`low`/`medium`/`high`) to `reasoning_effort` and parses `reasoning_content`; redacts `api_key` and `gateway_token` in all read responses |
| `local_crop_inference` | `Embedding`, `Rerank` | `http://your_local_crop_inference_url/v1` | `auth_token` (`Secret: true`), `truncate_prompt_tokens` | Routes `/v1/embeddings` (`Qwen3-Embedding-8B`) and `/v1/rerank` (`Qwen3-Reranker-4B`); omits `Authorization` header when unauthenticated local node has empty token; redacts `api_key` and `auth_token` |

### 1.3 Built-in CropCanon Agents (`internal/types/builtin_agent_config.go`)

| Agent ID | Display Name (zh-CN / en) | `agent_type` | Default Allowed Tools |
|---|---|---|---|
| `builtin-cropcanon-research-qa` | 农学科研问答 / Agronomy Research QA | `rag-qa` | `search_knowledge`, `read_document`, `list_documents`, `query_knowledge_graph`, `wiki_search`, `wiki_read_page`, `ask_user` |
| `builtin-cropcanon-agristats` | 农业统计分析 / Agricultural Statistics Analyst | `data-analysis` | `data_schema`, `data_analysis`, `search_knowledge`, `list_documents`, `ask_user` |
| `builtin-cropcanon-crop-comparison` | 多作物对比综述 / Multi-Crop Comparative Review | `multi-crop-review` | `search_knowledge`, `read_document`, `list_documents`, `query_knowledge_graph`, `wiki_search`, `wiki_read_page`, `web_search`, `web_fetch`, `ask_user` |

---

## 2. M2 — Quality-Aware Document Parsing, Preflight Diagnostics & `ParseRisk` Quarantine

### 2.1 Preflight Error Codes (`docreader/parser/preflight.py`)

| Error Code | Trigger Condition | Action |
|---|---|---|
| `ERR_CNKI_CAJ_UNSUPPORTED` | File magic matches `CAJ` / `KDH` / `NH` / `TEB` or `.caj`/`.kdh`/`.nh`/`.teb` container | Rejects ingestion before parser invocation with actionable conversion message |
| `ERR_PDF_INVALID_MAGIC` | Missing `%PDF-` header or payload is an HTML login/paywall page masquerading as PDF | Rejects ingestion immediately |
| `ERR_PDF_TRUNCATED_EOF` | Corrupted PDF missing `%%EOF` trailer marker | Rejects or flags `parse_risk=true` |
| `ERR_PDF_SUSPECT_COVER_OR_EMPTY` | PDF smaller than `min_pdf_bytes` (`50,000` bytes) or `<= 1` page cover stub | Flags `parse_risk=true` with diagnostic reason |

### 2.2 `Knowledge.Metadata` Quarantine Contract (`internal/cropcanon/quarantine/quarantine.go`)

Every ingested `Knowledge` document and recalled `SearchResult.Metadata` exposes the following keys:

```json
{
  "parse_risk": true,
  "parse_quality_score": 0.42,
  "risk_reasons": ["garbled_pua_span", "ocr_degraded_page"],
  "quarantine_tag_id": "parse_risk",
  "parse_engine": "docreader_5way",
  "doi": "10.1016/j.fcr.2024.109234",
  "pmid": "38492011",
  "section_stats": { "references_stripped": true, "body_chars": 28450 },
  "page_classes": { "1": "TEXT", "2": "TABLE", "3": "GARBLED", "4": "SCAN", "5": "GRAPHIC" }
}
```

- **Database Quarantine Enforcement**: All chunks and embeddings of a `parse_risk=true` document are bound to `tag_id = "parse_risk"`.
- **Hybrid Search & Chat Audit Mode (`audit_mode`)**:
  - When `audit_mode: false` (default): `ExcludeTagIDs` automatically includes `"parse_risk"` and is pushed down into both PostgreSQL ParadeDB BM25 (`KeywordsRetrieve`) and `pgvector` (`VectorRetrieve`) `WHERE` clauses prior to `LIMIT`, guaranteeing zero leakage.
  - When `audit_mode: true`: `"parse_risk"` is not excluded, and recalled results include `metadata.parse_risk = "true"`, `metadata.parse_quality_score`, and `metadata.risk_reasons`.
- **External Parser Engines (`GET /api/v1/system/parser-engines`)**: Includes `grobid` (`internal/infrastructure/docparser/grobid_converter.go`, TEI XML academic structure & `References` stripping) and `mineru` alongside `docreader`.
- **On-Demand Visual Page Inspection Tool (`read_vision_page`)**:
  - Input schema: `{"id": "doc://1 or knowledge_id", "page": 3, "question": "Verify Table 2 sucrose values"}`
  - Output (`PageVisionObservation`): `knowledge_id`, `title`, `page`, `page_class`, `image_urls`, `vision_summary`, `ocr_text`, `text_excerpt`, `parse_risk`, `risk_reasons`, `source`.

---

## 3. M3 — Multi-Crop Domain Routing, `[S1]` Evidence Registry & Dual-Stage Verification

### 3.1 Request Controls (`PipelineRequest` / Knowledge QA & Search)

```json
{
  "query": "ROC22宿根蔗亩产与蔗糖分表现如何？",
  "knowledge_base_ids": ["kb-sugarcane-01"],
  "crop_scope": ["sugarcane"],
  "audit_mode": false,
  "enable_multi_hop": true,
  "enable_verification": true,
  "exclude_tag_ids": ["superseded"],
  "exclude_knowledge_ids": []
}
```

- **Document Metadata Keys (`internal/cropcanon/router/router.go`)**:
  - `crop_domain`: canonical crop slug (`sugarcane`, `rice`, `wheat`, `maize`, `soybean`, `cassava`, `cotton`, `rapeseed`, `peanut`, `tea`, `general_agronomy`).
  - `version_status`: `"active"` | `"superseded"` | `"deprecated"` (documents with `version_status: "superseded"` or `"deprecated"` are automatically added to `ExcludeKnowledgeIDs` unless `audit_mode: true`).

### 3.2 `verification` SSE Event Contract (`response_type: "verification"`)

Emitted at the end of a RAG answer turn by `PluginAnswerVerify` (`internal/application/service/chat_pipeline/answer_verify.go`) using `verifier.VerificationResult` (`internal/cropcanon/verifier/post_verifier.go`):

```json
{
  "id": "msg-8f92a1",
  "response_type": "verification",
  "content": "",
  "done": false,
  "data": {
    "status": "supported",
    "abstained": false,
    "summary": "All 2 factual sentences verified against [S1] evidence within 1% numeric tolerance.",
    "verified_citations": ["S1"],
    "citations_cleared": false,
    "lettucedetect_used": false,
    "evidence_gate_stats": {
      "passed": true,
      "query_attributes": ["亩产", "蔗糖分"],
      "covered_attributes": ["亩产", "蔗糖分"],
      "coverage_ratio": 1.0
    },
    "sentence_checks": [
      {
        "index": 0,
        "sentence": "ROC22在广西蔗区宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8% [S1]。",
        "supported": true,
        "cited_ids": ["S1"],
        "matched_citation": "S1",
        "overlap_score": 0.92,
        "quote_verified": true,
        "conflicts": []
      }
    ],
    "conflicts": []
  }
}
```

- **Tri-State `status` Enum**: `"supported"` | `"unsupported"` | `"abstained"`
- **`conflicts[].type` Enum**: `"quote_mismatch"` | `"numeric_mismatch"` | `"magnitude_error"` | `"anchor_mismatch"` | `"negation_flip"` | `"undisclosed_as_zero"` | `"missing_evidence"` | `"lettucedetect_span"`
- **Source Locators (`source_locators`)**: Stored on chunk rows (`chunks.source_locators`) and surfaced in citation references with normalized `[0, 1]` PDF bounding boxes (`page`, `bbox: [x0, y0, x1, y1]`) for PDF.js drawer highlighting.
- **Document Outline Tool (`doc_outline`)**:
  - Input schema: `{"id": "doc://1 or knowledge_id", "section": "2.1", "max_depth": 4}`
  - Returns hierarchical `DocOutlineNode` tree (`section_id`, `title`, `path`, `level`, `page_start`, `page_end`, `chunk_start`, `chunk_end`, `children`) and `DocOutlineDrillChunk` items.

---

## 4. M4 — Multi-Table Deterministic Agricultural Statistics Engine (`agristats`)

### 4.1 `agristats` SSE Event Contract (`response_type: "agristats"`)

When `PluginDataAnalysis` matches a structured agricultural statistics query (`internal/cropcanon/agristats/`), it executes a deterministic DuckDB plan (with multi-table joins, scope precedence `country_asean` > `national` > `provincial`, unit conversion, and `BETWEEN` year guards) and emits:

```json
{
  "id": "msg-8f92a1",
  "response_type": "agristats",
  "content": "### 农业统计确定性查询结果（DuckDB）...",
  "done": false,
  "data": {
    "query": "2022-2023年广西与云南甘蔗种植面积和产量对比",
    "matched": true,
    "out_of_range": false,
    "scope": "provincial",
    "operation": "compare",
    "crop": "sugarcane",
    "tables_used": ["china_provincial_crop_area", "china_provincial_crop_production"],
    "join_path": ["china_provincial_crop_area.year = china_provincial_crop_production.year AND china_provincial_crop_area.province = china_provincial_crop_production.province"],
    "sql": "SELECT a.year, a.province, ... FROM china_provincial_crop_area a JOIN china_provincial_crop_production p ...",
    "source": {
      "tables": ["china_provincial_crop_area", "china_provincial_crop_production"],
      "display_names": ["中国分省农作物播种面积统计表", "中国分省农作物总产量统计表"],
      "sources": ["国家统计局农村社会经济调查司《中国农村统计年鉴》"],
      "year_min": 2015,
      "year_max": 2024,
      "requested_year_span": "2022-2023"
    },
    "columns": [
      { "key": "year", "label": "年份", "type": "integer" },
      { "key": "province", "label": "省份", "type": "string" },
      { "key": "planted_area_kha", "label": "播种面积", "unit": "千公顷", "type": "number" },
      { "key": "production_10kt", "label": "总产量", "unit": "万吨", "type": "number" }
    ],
    "rows": [
      { "year": 2023, "province": "广西", "planted_area_kha": 747.0, "production_10kt": 6480.0 }
    ],
    "row_count": 1,
    "unit_conversions": [
      { "metric": "area", "from_unit": "千公顷", "to_unit": "万亩", "formula": "value_kha * 1.5" }
    ],
    "summary_markdown": "### 农业统计确定性查询结果（DuckDB）...",
    "chart_spec": {
      "chart_type": "grouped_bar",
      "title": "2022-2023 甘蔗 播种面积与总产量 对比",
      "subtitle": "口径: 中国分省农作物播种面积统计表 + 中国分省农作物总产量统计表 | 年份: 2022-2023",
      "x_field": "province",
      "y_fields": ["planted_area_kha", "production_10kt"],
      "unit": "千公顷",
      "units": { "planted_area_kha": "千公顷", "production_10kt": "万吨" },
      "series": [
        { "name": "播种面积", "field": "planted_area_kha", "unit": "千公顷", "type": "bar" },
        { "name": "总产量", "field": "production_10kt", "unit": "万吨", "type": "bar" }
      ],
      "data": [
        { "year": 2023, "province": "广西", "planted_area_kha": 747.0, "production_10kt": 6480.0 }
      ]
    }
  }
}
```

### 4.2 MCP Server Tool (`cropcanon_agristats_query`)

- **Registered in**: `internal/mcpserver/tools.go`
- **Tool Name**: `cropcanon_agristats_query`
- **Input Arguments**: `{"query": "string (required)", "tables": "optional custom table definitions"}`
- **Output**: JSON-serialized `AgriStatsResult`.

---

## 5. M5 — Directed Agronomic Graph Ontology, Louvain Research Gaps, Wiki & Academic Connector

### 5.1 Directed Agronomic Graph Ontology (`internal/cropcanon/graphinsights/ontology.go`)

- **Allowed Node Types (`NodeType`)**: `Crop`, `Cultivar`, `GeneQTL`, `Trait`, `PathogenPest`, `AgronomyPractice`, `RegionPolicy`
- **Allowed Directed Edge Types (`EdgeType`)**: `HAS_TRAIT`, `REGULATES`, `RESISTANT_TO`, `INFECTS`, `IMPROVES_YIELD`, `APPLIED_IN`

### 5.2 Louvain Research Gaps & HippoRAG-2 PPR API

- **Endpoints**:
  - `POST /api/v1/knowledge-bases/:id/graph-insights` (`Viewer+` + `KBAccessRead("id")`, API key capability `retrieve`)
  - `POST /api/v1/graph-insights` (`Viewer+`, API key capability `retrieve`)
- **Handler**: `internal/handler/graph_search.go` (`GraphSearchHandler.AnalyzeAgronomicInsights`)
- **Request (`AgronomicGraphInsightsRequest`)**:

```json
{
  "knowledge_base_id": "kb-sugarcane-01",
  "nodes": [
    { "id": "n1", "title": "ROC22", "type": "Cultivar", "description": "高糖主栽甘蔗品种" },
    { "id": "n2", "title": "宿根矮化病", "type": "PathogenPest", "description": "Leifsonia xyli subsp. xyli" }
  ],
  "edges": [
    { "id": "e1", "source": "ROC22", "target": "宿根矮化病", "type": "RESISTANT_TO", "weight": 1.0 }
  ],
  "passages": [
    { "passage_id": "chunk-01", "document_id": "doc-01", "content": "ROC22对宿根矮化病表现中抗..." }
  ],
  "query": "ROC22宿根矮化病抗性机制",
  "top_k": 5,
  "resolution": 1.0
}
```

- **Response (`AgronomicGraphInsightsResponse`)**:

```json
{
  "success": true,
  "data": {
    "knowledge_base_id": "kb-sugarcane-01",
    "snapshot": {
      "nodes": [],
      "edges": [],
      "rejected_nodes": 0,
      "rejected_edges": 0
    },
    "louvain": {
      "modularity": 0.41,
      "communities": [
        {
          "community_id": 0,
          "label": "Cultivar: ROC22",
          "node_ids": ["ROC22", "宿根矮化病"],
          "node_types": { "Cultivar": 1, "PathogenPest": 1 },
          "internal_edges": 1,
          "mean_intra_degree": 1.0
        }
      ],
      "bridge_nodes": [],
      "research_gaps": [
        {
          "gap_id": "gap-0-1",
          "community_a": 0,
          "community_b": 1,
          "topic_a": "Cultivar: ROC22",
          "topic_b": "GeneQTL: GsSus1",
          "missing_edge_types": ["REGULATES", "HAS_TRAIT"],
          "cross_edge_density": 0.0,
          "rationale": "Sparse cross-community linkage between Cultivar cluster and GeneQTL cluster",
          "research_seed_question": "探索 ROC22 与 GsSus1 之间的 REGULATES 调控机理与田间表型关联"
        }
      ]
    },
    "ppr": {
      "query": "ROC22宿根矮化病抗性机制",
      "matched_seed_entities": ["ROC22", "宿根矮化病"],
      "synonym_edges_count": 2,
      "ranked_passages": [
        { "passage_id": "chunk-01", "document_id": "doc-01", "score": 0.642, "matched_entities": ["ROC22"] }
      ],
      "ranked_entities": [
        { "node_id": "ROC22", "type": "Cultivar", "score": 0.512 }
      ]
    }
  }
}
```

### 5.3 Topic Wiki Lint & Query-to-Wiki Promotion

- **Wiki Lint (`GET /api/v1/knowledgebase/:kb_id/wiki/lint`)**:
  - Issue Types (`WikiLintIssueType` in `internal/application/service/wiki_lint.go`):
    - `"orphan_page"`, `"broken_link"`, `"stale_ref"`, `"missing_cross_ref"`, `"empty_content"`, `"duplicate_slug"`
    - `"contradiction"` (`LintIssueContradiction`: detects conflicting agronomic numbers/units across Wiki pages for the same cultivar/trait)
    - `"outdated_standard"` (`LintIssueOutdatedStandard`: detects superseded agricultural standard codes e.g. `NY/T`, `GB/T`)
  - Broken link issues populate `repair_candidates: ["slug-a", "slug-b"]` ranked by Levenshtein + CJK bigram similarity.
- **Query-to-Wiki Promotion (`POST /api/v1/wiki/promote-qa` & `POST /api/v1/knowledgebase/:kb_id/wiki/promote-qa`)**:
  - Auth: `OwnedWikiKBOrAdmin` + `KBAccessWrite` (`Contributor+` owner or `Admin+`; API key requires `ingest`).
  - Rejects unverified (`verified: false` or `verification_status != "supported"`) or abstained (`abstained: true`) QA turns with `400 Bad Request`.
  - Request (`WikiPromoteQARequest`):
    ```json
    {
      "knowledge_base_id": "kb-sugarcane-01",
      "question": "ROC22宿根蔗高产栽培要点有哪些？",
      "title": "ROC22宿根蔗高产栽培专题",
      "slug": "roc22-ratoon-cultivation",
      "category_path": ["crops", "sugarcane", "agronomy_practices"],
      "answer": "ROC22宿根蔗平均亩产可达 6.45 吨 [S2]，建议早春破垄松蔸并施用缓释氮肥 [S1]。",
      "verified": true,
      "abstained": false,
      "verification_status": "supported",
      "sources": [
        { "label": "S1", "title": "广西甘蔗宿根管理规程", "knowledge_id": "doc-1", "chunk_id": "c-1", "doi": "10.1000/sc.1" },
        { "label": "S2", "title": "ROC22品比试验报告", "knowledge_id": "doc-2", "chunk_id": "c-2", "doi": "10.1000/sc.2" }
      ]
    }
    ```
  - Response (`201 Created`, `WikiPromoteQAResponse`): Returns `page`, `renumbered_answer` (citations rewritten sequentially `[1]`, `[2]` in order of first appearance), `kept_sources`, and `citation_mapping` (`{"S2": 1, "S1": 2}`).

### 5.4 Compliant Academic Literature Connector (`internal/datasource/connector/academic/`)

- **Connector Type**: `"academic"` (exposed via `GET /api/v1/datasource/types` and `POST /api/v1/datasource`)
- **Strict Open Whitelist**:
  - Metadata platforms (`platforms`): `"openalex"`, `"crossref"`, `"semanticscholar"`, `"pubmed"`, `"europepmc"`, `"arxiv"`, `"journal_rss"`
  - OA PDF Hosts: `arxiv.org`, `ncbi.nlm.nih.gov` / `europepmc.org`, `api.unpaywall.org` (with `unpaywall_email`), `api.openaire.eu`
- **Connector Config Schema**:
  ```json
  {
    "query": "Saccharum officinarum ratoon stunting disease",
    "platforms": ["openalex", "crossref", "pubmed", "arxiv", "journal_rss"],
    "unpaywall_email": "research-team@example.org",
    "download_oa_pdf": true,
    "max_results": 25,
    "rss_feed_urls": ["https://example.org/agronomy-journal/rss.xml"]
  }
  ```
- **Fetched Item Metadata**:
  - Canonical `ExternalID`: `doi:<normalized_doi>` -> `arxiv:<id>` -> `pmid:<id>`
  - `metadata.access_status`: `"oa_fulltext_verified"` (when PDF passes `%PDF-` magic, SHA-256, and first-page title/DOI check) or `"needs_institution"` (when closed-access or HTML paywall page is intercepted; metadata and abstract are preserved without failing the sync batch).
  - `metadata.field_sources`: map of field name (`title`, `abstract`, `doi`, `pdf_url`) to contributing platform.

---

## 6. M6 — Persistent Agronomy Bench Evaluation, Cross-Version Diff & Long-Monograph Rolling Distillation

### 6.1 Persistent Evaluation & Cross-Version Regression API (`internal/handler/evaluation.go`)

- **Database Tables**: `evaluation_runs` and `evaluation_case_results` (PostgreSQL migration `000135_evaluation_runs` & SQLite migration `000052_evaluation_runs`). `evaluationMemoryStorage` is retired.
- **Endpoints** (all gated under `/api/v1/evaluation` with tenant isolation and API key capability `run_evaluations`):

| Method & Path | RBAC Role | Purpose |
|---|---|---|
| `POST /api/v1/evaluation` | `Admin+` | Start an evaluation run against a dataset and knowledge base |
| `GET /api/v1/evaluation?task_id=<id>` | `Viewer+` | Retrieve persisted `EvaluationDetail` (including `AgronomyMetrics` & per-case `CaseResults[].PipelineTrace`) |
| `GET /api/v1/evaluation/runs?dataset_id=<id>` | `Viewer+` | List persisted evaluation runs for the current tenant |
| `GET /api/v1/evaluation/compare?base_run_id=<a>&target_run_id=<b>` | `Viewer+` | Compare two evaluation runs and return exact metric deltas & case regression diffs |
| `POST /api/v1/evaluation/runs/compare` | `Viewer+` | Compare two evaluation runs via JSON body `{"base_run_id": "...", "target_run_id": "..."}` |
| `POST /api/v1/evaluation/datasets/import` | `Admin+` | Import `SugarcaneLit` / `AgriLit` / `CropBridge` / `Stats` dataset in JSON or JSONL format |

- **`EvaluationDetail` Response Payload (`GET /api/v1/evaluation?task_id=<id>`)**:

```json
{
  "success": true,
  "data": {
    "task": {
      "id": "eval-run-v2",
      "tenant_id": 1,
      "dataset_id": "sugarcane-bench",
      "dataset_format": "SugarcaneLit",
      "knowledge_base_id": "kb-sugarcane-01",
      "version_tag": "v2-cropcanon",
      "start_time": "2026-11-30T18:00:00Z",
      "end_time": "2026-11-30T18:00:12Z",
      "status": 2,
      "total": 2,
      "finished": 2
    },
    "params": {
      "vector_threshold": 0.6,
      "keyword_threshold": 0.25,
      "embedding_top_k": 15,
      "rerank_top_k": 5,
      "crop_scope": ["sugarcane"],
      "audit_mode": false
    },
    "metric": {
      "retrieval_metrics": {
        "precision": 1.0,
        "recall": 1.0,
        "ndcg3": 1.0,
        "ndcg10": 1.0,
        "mrr": 1.0,
        "map": 1.0
      },
      "generation_metrics": {
        "bleu1": 0.82,
        "bleu2": 0.76,
        "bleu4": 0.68,
        "rouge1": 0.85,
        "rouge2": 0.74,
        "rougel": 0.81
      },
      "agronomy_metrics": {
        "citation_verification_rate": 1.0,
        "numeric_accuracy": 1.0,
        "unanswerable_abstention_rate": 1.0,
        "false_abstention_rate": 0.0,
        "cross_crop_contamination_rate": 0.0,
        "latency_p50_ms": 112.4,
        "latency_p95_ms": 184.2
      }
    },
    "case_results": [
      {
        "id": "eval-run-v2-case-0001",
        "run_id": "eval-run-v2",
        "tenant_id": 1,
        "case_index": 0,
        "case_id": "SC-01",
        "crop_domain": "sugarcane",
        "question": "ROC22在广西蔗区宿根蔗亩产是多少？",
        "expected_answer": "ROC22在广西蔗区宿根蔗平均亩产为 6.45 吨 [S1]。",
        "generated_answer": "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨 [S1]。",
        "unanswerable": false,
        "abstained": false,
        "verification_status": "supported",
        "citation_verified": true,
        "numeric_accurate": true,
        "cross_crop_contaminated": false,
        "latency_ms": 112.4,
        "pipeline_trace": {
          "stage_order": ["domain_route", "chunk_search", "chunk_rerank", "evidence_gate", "chat_completion", "answer_verify"],
          "stages": [
            { "stage": "domain_route", "duration_ms": 18.73, "status": "ok" }
          ],
          "retrieved_docs": [
            { "knowledge_id": "doc-sc-1", "chunk_id": "chunk-sc-1", "crop_domain": "sugarcane", "parse_risk": false, "score": 0.95 }
          ],
          "verification_status": "supported",
          "verified_citations": ["S1"],
          "conflicts": [],
          "total_latency_ms": 112.4
        }
      }
    ]
  }
}
```

- **Cross-Version Comparison Response (`EvaluationComparisonResult`)**:

```json
{
  "success": true,
  "data": {
    "base_run_id": "eval-run-v1",
    "target_run_id": "eval-run-v2",
    "base_version_tag": "v1-baseline",
    "target_version_tag": "v2-cropcanon",
    "dataset_id": "sugarcane-bench",
    "agronomy_delta": {
      "citation_verification_rate_delta": 1.0,
      "numeric_accuracy_delta": 1.0,
      "unanswerable_abstention_rate_delta": 1.0,
      "false_abstention_rate_delta": 0.0,
      "cross_crop_contamination_rate_delta": -0.5,
      "latency_p50_ms_delta": -14.2,
      "latency_p95_ms_delta": -21.8
    },
    "retrieval_delta": {
      "precision_delta": 0.5,
      "recall_delta": 0.0,
      "ndcg3_delta": 0.35,
      "ndcg10_delta": 0.35,
      "mrr_delta": 0.5,
      "map_delta": 0.5
    },
    "regressed_case_count": 0,
    "improved_case_count": 2,
    "case_diffs": [
      {
        "case_id": "SC-01",
        "question": "ROC22在广西蔗区宿根蔗亩产是多少？",
        "base_verification_status": "unsupported",
        "target_verification_status": "supported",
        "base_numeric_accurate": false,
        "target_numeric_accurate": true,
        "base_abstained": false,
        "target_abstained": false,
        "latency_delta_ms": -14.2,
        "regressed": false,
        "improved": true
      }
    ]
  }
}
```

### 6.2 Long-Monograph Rolling Memory Distillation (`internal/cropcanon/bookdistill/`)

- **Endpoints**:
  - `POST /api/v1/cropcanon/book-distill` (alias `POST /api/v1/evaluation/book-distill`, `Admin+`)
  - `GET /api/v1/cropcanon/book-distill/:book_id/status` (alias `GET /api/v1/evaluation/book-distill/:book_id`, `Viewer+`)
- **Rolling Memory State Machine Invariants**:
  - `PrevTailRunes = 600` (`prev_tail_600`: trailing 600 runes of page `N-1`)
  - `RecentGistsWindow = 5` (`recent_gists`: last 5 non-empty page gists)
  - `RecentNotesWindow = 8` (`recent_notes`: last 8 agronomic notes)
  - `CompressInterval = 20` (`running_understanding` folded every 20 pages)
  - Atomic per-page JSON checkpoint (`<book_id>.checkpoint.json`) verified by `content_sha256` on resume (`ErrSHA256Mismatch` if input changed without `reset: true`).
- **Request (`DistillRequest`)**:
  ```json
  {
    "book_id": "sugarcane-monograph-01",
    "book_title": "现代甘蔗遗传育种与高产栽培学",
    "crop_domain": "sugarcane",
    "pages": ["# 第一章 甘蔗种质资源...", "第二页内容..."],
    "reset": false
  }
  ```
- **Response (`DistillationResult`)**: Returns `book_id`, `book_title`, `crop_domain`, `content_sha256`, `total_pages`, `processed_pages`, `resumed_from_page`, `running_understanding`, `chapter_outlines`, `wiki_draft_pages`, `run_page_llm_calls`, `total_page_llm_calls`, and `checkpoint_path`.

---

## 7. Downstream Handoff Contract for M7 UI (`cropcanon-ui-v1`)

The M7 UI parent change (`cropcanon-ui-v1`, executing via the `design` workflow) consumes this frozen contract across five primary workbench surfaces:

1. **Capabilities & Navigation Shell**: Query `GET /api/v1/system/capabilities` on boot; when `edition === "cropcanon"`, hide `organizations`, `integrations.im`, `integrations.embed`, and `settings.sandbox*`, and surface the three built-in agronomy agents (`builtin-cropcanon-research-qa`, `builtin-cropcanon-agristats`, `builtin-cropcanon-crop-comparison`).
2. **Three-Pane Agronomy Research Q&A Workbench**:
   - Send `crop_scope`, `audit_mode`, `enable_multi_hop`, and `enable_verification` in chat/search requests.
   - Render `[S1]` citation badges synced to the `verification` SSE event (`status: "supported" | "unsupported" | "abstained"`, per-sentence checks, and conflict callouts).
   - Render inline data tables, provenance cards, and charts from the `agristats` SSE event (`data.chart_spec`, `data.columns`, `data.rows`, `data.sql`, `data.unit_conversions`).
   - Open the PDF.js BBox highlight drawer using `source_locators` (`page`, `bbox: [x0, y0, x1, y1]`).
3. **Crop Collection & `ParseRisk` Audit Drawer**:
   - Filter and badge documents by `metadata.crop_domain`, `metadata.version_status`, `metadata.parse_risk`, `metadata.parse_quality_score`, `metadata.risk_reasons`, and `metadata.page_classes`.
   - Provide an Audit Mode toggle (`audit_mode: true`) to inspect quarantined documents and trigger on-demand page inspection (`read_vision_page`).
4. **Agronomic Graph Insights, Topic Wiki & Academic Ingestion**:
   - Render Louvain community density, bridge nodes, and `research_gaps` from `POST /api/v1/knowledge-bases/:id/graph-insights`.
   - Surface Wiki Lint issues (`contradiction`, `outdated_standard`, `broken_link` with `repair_candidates`) from `GET /api/v1/knowledgebase/:kb_id/wiki/lint` and one-click Query-to-Wiki promotion via `POST /api/v1/wiki/promote-qa`.
   - Configure open-whitelist academic literature subscriptions (`type: "academic"`) and display `access_status: "needs_institution"` vs `"oa_fulltext_verified"`.
5. **Agronomy Bench Evaluation & Monograph Distillation Console**:
   - Import `SugarcaneLit` / `AgriLit` / `CropBridge` / `Stats` benchmarks via `POST /api/v1/evaluation/datasets/import`.
   - Inspect per-case `pipeline_trace` stages and compare runs across versions via `GET /api/v1/evaluation/compare`.
   - Trigger and monitor long-monograph rolling distillation via `POST /api/v1/cropcanon/book-distill` and `GET /api/v1/cropcanon/book-distill/:book_id/status`.
