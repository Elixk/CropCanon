---
doc_type: contract
---

# CropCanon v1 Backend API, SSE & Schema Contract

This contract defines the backend interfaces of `CropCanon` (built on `WeKnora v0.9.0`, MIT) consumed by the M7 UI. Examples describe wire shapes, not evidence that external integrations have passed end-to-end testing. Implementation limits are explicit below.

---

## 1. M1 — Deployment Capabilities, Model Providers & Built-in Agents

### 1.1 Deployment Capabilities (`GET /api/v1/system/capabilities`)

`deploy/docker-compose.cropcanon.yml` binds published ports to `127.0.0.1`. Operators must provide `CROPCANON_DB_PASSWORD`, `CROPCANON_REDIS_PASSWORD`, `CROPCANON_MINIO_ROOT_PASSWORD`, `CROPCANON_NEO4J_PASSWORD`, a persistent 32-byte `SYSTEM_AES_KEY` (or `CROPCANON_SYSTEM_AES_KEY`) and an existing `CROPCANON_AGRISTATS_DIR`; no weak default service passwords are supplied. Keep the AES key across restarts: removing/rotating it without reconfiguring stored credentials makes those credentials unavailable. Public access requires an explicitly configured reverse proxy. This changes deployment prerequisites, not running services automatically.

CropCanon startup consumes the environment-expanded `models` templates and reconciles only rows owned by `managed_by: "cropcanon"`. Manual/YAML model overrides and operator-selected defaults are preserved. Template validation fails before writes. The two native gateway providers require encryption for nonempty credentials, including `extra_config.gateway_token` and `extra_config.auth_token`; model registration is not a connectivity probe.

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

### 1.3 Built-in CropCanon Agents (`internal/types/builtin_agent_config.go` & `config/builtin_agents.yaml`)

| Agent ID | Display Name (zh-CN / default) | `agent_type` | Default Allowed Tools |
|---|---|---|---|
| `builtin-cropcanon-research-qa` | 农学科研问答 / Agronomy Research QA | `rag-qa` | `search_knowledge`, `read_document`, `list_documents`, `query_knowledge_graph`, `wiki_search`, `wiki_read_page`, `ask_user` |
| `builtin-cropcanon-agristats` | 农业统计分析 / Agricultural Statistics Analyst | `data-analysis` | `data_schema`, `data_analysis`, `list_documents`, `read_document`, `ask_user` |
| `builtin-cropcanon-parserisk-audit` | ParseRisk 审计复核 / ParseRisk Audit Reviewer | `custom` | `list_documents`, `read_document`, `search_knowledge`, `wiki_flag_issue`, `wiki_read_issue`, `ask_user` |

---

## 2. M2 — Quality-Aware Document Parsing, Preflight Diagnostics & `ParseRisk` Quarantine

### 2.1 Preflight Error Codes (`docreader/parser/preflight.py`)

| Error Code | Trigger Condition | Action |
|---|---|---|
| `ERR_CNKI_CAJ_UNSUPPORTED` | File magic matches `CAJ` / `KDH` / `NH` / `TEB` or `.caj`/`.kdh`/`.nh`/`.teb` container | Rejects ingestion before parser invocation with actionable conversion guidance |
| `ERR_PDF_INVALID_MAGIC` | Missing `%PDF-` header or payload is an HTML login/paywall page masquerading as PDF | Rejects ingestion immediately |
| `ERR_PDF_TRUNCATED_EOF` | Corrupted PDF missing `%%EOF` trailer marker | Rejects ingestion (`raise_on_error=True`) or reports preflight error |
| `ERR_PDF_SUSPECT_COVER_OR_EMPTY` | PDF smaller than `min_pdf_bytes` or `<= 1` page cover/preview stub | Rejects ingestion (`raise_on_error=True`) or reports preflight diagnostic reasons |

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
  - When `audit_mode: false` (default): `ExcludeTagIDs` automatically includes `"parse_risk"` and is pushed down into both PostgreSQL ParadeDB BM25 (`KeywordsRetrieve`) and `pgvector` (`VectorRetrieve`) `WHERE` clauses prior to `LIMIT` (plus SQLite/other retriever drivers and defense-in-depth post-filtering in `assembleSearchResults`), guaranteeing zero leakage.
  - When `audit_mode: true`: `"parse_risk"` is not excluded, and recalled results include `metadata.parse_risk = "true"`, `metadata.parse_quality_score`, and `metadata.risk_reasons`. Requests setting `audit_mode: true` on `POST /api/v1/knowledge-bases/:id/hybrid-search` or chat endpoints require workspace `Admin+`, KB creator `Contributor+`, or `FullAccess`/`Ingest` API key privileges (regular viewers receive `403 Forbidden`).
- **External Parser Engines (`GET /api/v1/system/parser-engines` & `POST /api/v1/system/parser-engines/check`)**: Exposes `grobid` (`internal/infrastructure/docparser/grobid_converter.go`, TEI XML academic structure & `References` stripping) and `mineru` alongside `docreader`.
  - CropCanon native GROBID/MinerU/MinerUCloud PDF ingestion first invokes the builtin docreader quality assessment; missing assessment or preflight failure prevents native parsing. This incurs a second parser pass. Temporary attachments reject parser errors and `parse_risk=true` instead of injecting quarantined content into chat; authorized inspection requires knowledge-base ingestion.
- **On-Demand Visual Page Inspection Tool (`read_vision_page` in `internal/agent/tools/read_vision_page.go`)**:
  - Input schema (`ReadVisionPageInput`): `{"id": "doc://1 or knowledge_id", "page": 3, "question": "Verify Table 2 sucrose values"}` (`id` and `page` required).
  - Output (`PageVisionObservation`): `knowledge_id`, `title`, `page`, `page_class`, `image_urls`, `vision_summary`, `ocr_text`, `text_excerpt`, `parse_risk`, `risk_reasons`, `source` (`"vlm_inspector"` | `"stored_page_images"` | `"page_chunks_fallback"`).
  - Production currently registers this tool without a live `PageVisionInspector`; `vlm_inspector` is an injectable interface, not a deployed adapter. Stored images/OCR or text fallback are reported with their actual `source`.
  - `read_vision_page`, `doc_outline` and `data_schema` reject quarantined document metadata or returned ParseRisk chunks unless server-authorized audit mode is active. Visual observations use the same canonical risk assessment as ingestion. Page/outline scans reject more than 10,000 chunks or 8 MiB of retained source text/metadata; no partial outline is reported as complete.
  - With a configured vision-language model and the matching docreader build, `read_vision_page` renders the requested original PDF page at up to 150 DPI (2048 px long edge, 32 MiB PDF limit). The server loads the original file from authorized storage and sends the page image to the caller's model. If rendering or inference is unavailable, the response identifies the stored-image or extracted-text source and adds `vision_inspector_unavailable`. Stored text spanning multiple pages cannot serve as an excerpt for a single page. Model-generated visual observations are not original-text citations.

---

## 3. M3 — Multi-Crop Domain Routing, `[S1]` Evidence Registry & Dual-Stage Verification

### 3.1 Request Controls (`CreateKnowledgeQARequest` / `PipelineRequest` / `SearchParams`)

`POST /api/v1/knowledge-chat/:session_id` accepts the controls below. `audit_mode: true` is checked before streaming and again against the resolved execution targets: same-tenant workspace `Admin+`, creator `Contributor+` for every target KB, or `FullAccess`/`Ingest` API keys. Selecting the builtin audit agent does not bypass these checks; unauthorized selection returns `403`. Hybrid search accepts search scope and audit controls but does not generate or verify an answer.

**Implementation boundary:** Quick-Answer and CropCanon knowledge Agent turns apply crop/version routing. Agent hybrid search shares one multi-hop expansion budget across tools and resume. With verification enabled, planning drafts/reasoning are not published as answers; typed tool evidence passes the pre-generation gate, a tool-free synthesis runs, and the post-verifier runs before final answer/reference publication. `unsupported` retains the answer with conflicts; `abstained` clears references and statistics. Pure chat and administrative/Wiki-maintenance agents are outside this evidence policy. Deterministic table/statistics outputs bypass LLM numeric restatement and are not labeled textually verified.

**Resume and source limits:** Server-owned controls survive suspension; audit permissions and source scope/quality/revision are checked again before replay. Empty-search diagnostics carry a private no-content marker. Document metadata, chunk render hashes and Wiki page fingerprints are replay authorization records, not factual evidence. Old snapshots without revalidatable provenance are rejected with a new-turn instruction; old aggregate Wiki index snapshots are also rejected. Wiki search excludes structural indexes before ranking and limiting results; index reads return individually authorized navigation entries. Read-only evidence tool results have a 1 MiB ceiling; private run snapshots have a 4 MiB ceiling; final evidence has a 500-source / 512 KiB ceiling (including a final JSON-size check). Oversized read results fail explicitly; the size check never turns a completed write into failure. Failed snapshot capture stops before creating a clarification or approval. Citation labels preserve persisted IDs in the loaded history window; historical source bodies are not current evidence.

**Wiki navigation:** An index overview hydrates and checks each displayed page against current source restrictions (up to 100 members per call). Unproven generated Intro/legacy aggregate text, unscreened totals and cursors are not exposed. Rendered member rows have separate replay fingerprints and are not inserted as factual source passages. Reading Wiki pages is limited to 200 page lookups per call; a limit error requests a narrower call.

```json
{
  "query": "ROC22宿根蔗亩产与蔗糖分表现如何？",
  "knowledge_base_ids": ["kb-sugarcane-01"],
  "crop_scope": ["sugarcane"],
  "audit_mode": false,
  "enable_multi_hop": true,
  "enable_verification": true,
  "exclude_tag_ids": ["parse_risk"],
  "exclude_knowledge_ids": []
}
```

- **KB & Document Metadata Keys (`internal/cropcanon/router/router.go`)**:
  - `crop` (`MetadataKeyCropScope`) / `crop_domain`: canonical crop slug (`sugarcane`, `rice`, `wheat`, `maize`, `soybean`, `cassava`, `cotton`, `rapeseed`, `peanut`, `tea`).
  - `version_status` (`MetadataKeyVersionStatus`) & `version_year` (`MetadataKeyVersionYear`): documents with `version_status` in `"superseded"`, `"obsolete"`, `"deprecated"`, `"withdrawn"`, `"abolished"` (or `"废止"` / `"已废止"` / `"旧版"`) are automatically added to `ExcludeKnowledgeIDs` unless `audit_mode: true`.

### 3.2 `verification` SSE Event Contract (`response_type: "verification"`)

Emitted at the end of a RAG answer turn by `PluginAnswerVerify` (`internal/application/service/chat_pipeline/answer_verify.go`) and serialized via `AgentStreamHandler.handleVerification` (`internal/handler/session/agent_stream_handler.go:657-672` & `internal/handler/session/helpers.go:191-199`) wrapping `verifier.VerificationResult` (`internal/cropcanon/verifier/post_verifier.go`) under `data.verification` with top-level `content: ""`:

```json
{
  "id": "msg-8f92a1",
  "response_type": "verification",
  "content": "",
  "done": false,
  "data": {
    "verification": {
      "status": "supported",
      "abstained": false,
      "summary": "All factual sentences verified against [S1] evidence within 1% numeric tolerance.",
      "verified_citations": ["S1"],
      "citations_cleared": false,
      "lettucedetect_used": false,
      "evidence_gate_stats": {
        "input_count": 3,
        "direct_match_count": 2,
        "query_term_count": 3,
        "matched_term_count": 3,
        "coverage_ratio": 1.0,
        "target_crops": ["sugarcane"],
        "matched_crops": ["sugarcane"]
      },
      "sentence_checks": [
        {
          "index": 0,
          "sentence": "ROC22在广西蔗区宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8% [S1]。",
          "supported": true,
          "cited_ids": ["S1"],
          "matched_citation": "S1",
          "overlap_score": 0.92,
          "quote_verified": true
        }
      ],
      "conflicts": []
    }
  }
}
```

- **Tri-State `data.verification.status` Enum**: `"supported"` | `"unsupported"` | `"abstained"`
- **`data.verification.conflicts[].type` Enum**: `"quote_mismatch"` | `"numeric_mismatch"` | `"magnitude_error"` | `"anchor_mismatch"` | `"negation_flip"` | `"undisclosed_as_zero"` | `"missing_evidence"` | `"lettucedetect_span"`
- **Abstention Reference Clearing**: When `abstained: true` or `citations_cleared: true`, `AgentStreamHandler.handleVerification` clears `KnowledgeReferences` on the assistant message and emits a cleared `response_type: "references"` SSE event (`references: []`) so unverified citations never leak to live clients or persisted history.
- **Message persistence**: Assistant messages store `verification` and `agristats` as separate JSON values (PostgreSQL migration `000136`, SQLite `000053`); history returns these fields for card reconstruction. A refusal latches citation clearing so late reference/completion events cannot restore citations. Explicit event message IDs take precedence over the UI's current turn; unknown explicit IDs are not applied to that turn.
- **Numeric verification limits**: Signs, year anchors and explicit dimensional unit conversions are checked. An arbitrary factor of 1,000 is not accepted as an implicit unit conversion. Multiple values in one dimension must align to a unique local label before comparison. If paraphrased labels cannot be aligned, verification reports `unsupported`; the check does not infer arbitrary semantic associations.
- **Source Locators (`source_locators` in `internal/types/source_locator.go`)**: Stored on chunk rows (`chunks.source_locators`) and surfaced in citation references with `type`, `page` (1-based), `bbox: [x0, y0, x1, y1]` (normalized `[0, 1]` fractions), and `quote` for PDF.js drawer highlighting.
- **Document Outline Tool (`doc_outline` in `internal/agent/tools/doc_outline.go`)**:
  - Input schema (`DocOutlineInput`): `{"id": "doc://1 or knowledge_id", "section": "2.1", "max_depth": 4}` (`id` required).
  - Returns hierarchical `DocOutlineNode` tree (`section_id`, `title`, `path`, `level`, `page_start`, `page_end`, `chunk_start`, `chunk_end`, `chunk_count`, `chunk_ids`, `children`) and `DocOutlineDrillChunk` items (`chunk_id`, `chunk_index`, `section_id`, `section_path`, `page`, `content`).

---

## 4. M4 — Multi-Table Deterministic Agricultural Statistics Engine (`agristats`)

### 4.1 `agristats` SSE Event Contract (`response_type: "agristats"`)

Agent tool computations first appear only in their tool cards. At completion, the engine publishes the last eligible deterministic result; a later user clarification, pending steer or uploaded-table result invalidates older candidates. `data: {"agristats": null, "cleared": true}` explicitly removes the answer-level card from every matching steer segment. Persisted message storage uses JSON `null` for clearing, so GORM zero-value omission cannot restore a suspended turn's old chart. This selection runs with or without textual verification. Refusal also clears the card and prevents late refills.

When `PluginDataAnalysis` matches a structured agricultural statistics query (`internal/cropcanon/agristats/`), it executes a deterministic DuckDB plan and `AgentStreamHandler.handleAgriStats` (`internal/handler/session/agent_stream_handler.go:640-655` & `internal/handler/session/helpers.go:191-199`) emits top-level `content: ""` with `data: {"agristats": <AgriStatsResult>}`:

Quick-Answer and evaluation try `AGRI_STATS` before text recall when data analysis is enabled. A matched deterministic answer does not require retrieved text. A configured but invalid catalog fails application initialization rather than silently disabling the engine. The CropCanon Compose file requires an existing `CROPCANON_AGRISTATS_DIR`, mounted read-only; it does not create an empty host directory.

- **Canonical `TableScope` Enum (`internal/cropcanon/agristats/registry.go:19-25`)**:
  - `"china_province"`, `"asean_country"`, `"global_country"`, `"crop_trade"`, `"crop_benchmark"`
- **Scope Routing Precedence (`internal/cropcanon/agristats/router.go:401-449`)**:
  - Explicit trade metrics (`export`/`import`) route to `"crop_trade"`; otherwise `"china_province"` overrides country aliases (`"中国"`/`"全国"`/`"我国"`), followed by `"asean_country"` > `"global_country"`, with `"crop_benchmark"` joined when target/benchmark yield is requested.
- **`QueryOperation` Enum (`internal/cropcanon/agristats/payload.go:12-19`)**:
  - `"lookup"` | `"rank"` | `"compare"` | `"trend"` | `"extremum"` | `"aggregate"`

```json
{
  "id": "msg-8f92a1",
  "response_type": "agristats",
  "content": "",
  "done": false,
  "data": {
    "agristats": {
      "query": "2022-2023年广西与云南甘蔗种植面积和产量对比",
      "matched": true,
      "out_of_range": false,
      "scope": "china_province",
      "operation": "compare",
      "crop": "sugarcane",
      "tables_used": ["china_provincial_crop_area", "china_provincial_crop_production"],
      "join_path": [
        "china_provincial_crop_area INNER JOIN china_provincial_crop_production ON (china_provincial_crop_area.year=china_provincial_crop_production.year AND china_provincial_crop_area.province=china_provincial_crop_production.province)"
      ],
      "sql": "SELECT t0.year AS year, t0.province AS province, ... FROM china_provincial_crop_area t0 INNER JOIN china_provincial_crop_production t1 ...",
      "source": {
        "tables": ["china_provincial_crop_area", "china_provincial_crop_production"],
        "display_names": ["中国分省农作物播种面积统计表", "中国分省农作物总产量统计表"],
        "sources": ["国家统计局农村社会经济调查司《中国农村统计年鉴》"],
        "year_min": 2015,
        "year_max": 2024,
        "requested_year_span": "2022-2023",
        "unit_policy": "planted_area_kha=千公顷, production_10kt=万吨"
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
      "units": {
        "planted_area_kha": "千公顷",
        "production_10kt": "万吨"
      },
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
}
```

### 4.2 MCP Server Tool (`cropcanon_agristats_query`)

- **Defined in**: `internal/mcpserver/tools_agristats.go` (`cropcanonAgriStatsQueryTool()` & `Server.handleCropCanonAgriStatsQuery`)
- **Tool Name**: `cropcanon_agristats_query`
- **Input Arguments**: `{"query": "string (required)"}` (natural-language agricultural statistics question in Chinese or English; read-only over the server's registered DuckDB catalog).
- **Output**: Structured `AgriStatsResult` (`mcp.NewToolResultStructured` with `summary_markdown` fallback text).

---

## 5. M5 — Directed Agronomic Graph Ontology, Louvain Research Gaps, Wiki & Academic Connector

### 5.1 Directed Agronomic Graph Ontology (`internal/cropcanon/graphinsights/ontology.go`)

- **Allowed Node Types (`NodeType`, `ontology.go:19-27`)**: `Crop`, `Cultivar`, `GeneQTL`, `Trait`, `PathogenPest`, `AgronomyPractice`, `RegionPolicy`
- **Allowed Directed Edge Types (`EdgeType`, `ontology.go:32-39`)**: `HAS_TRAIT`, `CONFERS_RESISTANCE_TO`, `AFFECTS_CROP`, `APPLIED_TO`, `REGULATED_IN`, `ASSOCIATED_WITH_GENE`

### 5.2 Louvain Research Gaps & HippoRAG-2 PPR API

- **Endpoints (`internal/router/routes_graph.go`)**:
  - `POST /api/v1/knowledge-bases/:id/graph-insights` (`Viewer+` + `KBAccessRead("id")`, API key capability `retrieve`)
  - `POST /api/v1/graph-insights` (`Viewer+`, API key capability `retrieve`, resolves KB access from `knowledge_base_id` when supplied)
- **Handler**: `internal/handler/graph_search.go` (`GraphSearchHandler.AnalyzeAgronomicInsights`) — prunes graph nodes and edges whose backing chunks are deleted or disabled via `GetGraphSourceChunks` (matching `graphSearchService.Search` liveness, excluding `ParseRisk` legacy/tag/metadata records) and excludes non-agronomic tags (`Person`, `Organization`, `Author`, `Institution`) via `graphinsights.IsKnownNonAgronomicTag`.
- **Incremental Multi-Hop & Community Separation**: Neo4j candidate hydration performs bounded `1..2`-hop expansion in a single read transaction (`GraphSearchMaxSeeds` / `GraphSearchMaxRows` with `candidate_relations` truncation reporting) so newly added 2-hop documents enter PPR ranking. Louvain community computation is decoupled from incremental PPR queries via an LRU + singleflight snapshot cache keyed by `(kb_id, canonical_topology_fingerprint, resolution)` and optional `include_communities` / `skip_communities` flags (`skip_communities: true` with `include_communities: true` returns `400`).
- **Budgets**: One JSON object, no unknown fields, body at most 2 MiB; at most 512 top-level nodes, 2048 total node records including passage entities, 4096 total edges including passage relations, 512 passages, 32 KiB per passage, 2048 query bytes and `top_k` in `0..100` (`0` selects the default). Limits also apply after persisted-graph hydration; excess/invalid data returns `400` rather than silent partial indexing.
- **Request (`AgronomicGraphInsightsRequest`)**:

```json
{
  "knowledge_base_id": "kb-sugarcane-01",
  "nodes": [
    { "id": "n1", "title": "ROC22", "type": "Cultivar", "description": "高糖主栽甘蔗品种" },
    { "id": "n2", "title": "宿根矮化病", "type": "PathogenPest", "description": "Leifsonia xyli subsp. xyli" }
  ],
  "edges": [
    { "id": "e1", "source": "ROC22", "target": "宿根矮化病", "type": "CONFERS_RESISTANCE_TO", "weight": 1.0, "strength": 8 }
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
    "truncated": false,
    "snapshot": {
      "nodes": [
        { "id": "n1", "title": "ROC22", "type": "Cultivar", "description": "高糖主栽甘蔗品种" },
        { "id": "n2", "title": "宿根矮化病", "type": "PathogenPest", "description": "Leifsonia xyli subsp. xyli" }
      ],
      "edges": [
        { "id": "e1", "source": "ROC22", "target": "宿根矮化病", "type": "CONFERS_RESISTANCE_TO", "weight": 1.0, "strength": 8 }
      ],
      "dropped_nodes": 0,
      "dropped_edges": 0
    },
    "louvain": {
      "total_nodes": 2,
      "total_edges": 1,
      "modularity": 0.41,
      "communities": [
        {
          "community_id": 0,
          "node_titles": ["ROC22", "宿根矮化病"],
          "node_types": ["Cultivar", "PathogenPest"],
          "dominant_node_type": "Cultivar",
          "node_count": 2,
          "internal_edges": 1,
          "internal_weight": 1.0,
          "external_edges": 0,
          "density": 1.0,
          "mean_intra_degree": 1.0
        }
      ],
      "bridge_nodes": [
        {
          "title": "ROC22",
          "type": "Cultivar",
          "home_community_id": 0,
          "connected_communities": [0, 1],
          "intra_degree": 1,
          "cross_community_degree": 1,
          "participation_coeff": 0.5,
          "bridge_score": 0.72
        }
      ],
      "research_gaps": [
        {
          "community_a": 0,
          "community_b": 1,
          "focus_nodes_a": ["ROC22"],
          "focus_nodes_b": ["GsSus1"],
          "dominant_type_a": "Cultivar",
          "dominant_type_b": "GeneQTL",
          "observed_cross_edges": 0,
          "cross_density": 0.0,
          "gap_score": 0.85,
          "suggested_edge_type": "ASSOCIATED_WITH_GENE",
          "suggested_topic": "ROC22 × GsSus1",
          "research_question": "探索 ROC22 与 GsSus1 之间的 ASSOCIATED_WITH_GENE 关联机理与表型耦合"
        }
      ]
    },
    "ppr": {
      "query": "ROC22宿根矮化病抗性机制",
      "seed_entities": ["ROC22", "宿根矮化病"],
      "iterations": 12,
      "converged": true,
      "community_recomputes": 0,
      "total_entity_nodes": 2,
      "total_passage_nodes": 1,
      "total_synonym_edges": 2,
      "passages": [
        {
          "passage_id": "chunk-01",
          "document_id": "doc-01",
          "content": "ROC22对宿根矮化病表现中抗...",
          "ppr_score": 0.642,
          "matched_entities": ["ROC22", "宿根矮化病"],
          "hop_count": 1
        }
      ]
    }
  }
}
```

  - Note: When KB graph projection hits safety caps (`maxNodes`, `maxEdges`, `maxPassages`), `data.truncated` is `true` and `data.truncation_reasons` (`string[]`, `omitempty`) lists each triggered bound.

### 5.3 Topic Wiki Lint, Patch Linkification & Query-to-Wiki Promotion

- **Wiki Lint (`GET /api/v1/knowledgebase/:kb_id/wiki/lint`, `Viewer+` + `KBAccessRead("kb_id")`)**:
  - Issue Types (`WikiLintIssueType` in `internal/application/service/wiki_lint.go:22-31`):
    - `"orphan_page"`, `"broken_link"`, `"stale_ref"`, `"missing_cross_ref"`, `"empty_content"` (`utf8.RuneCountInString(content) < 50`), `"duplicate_slug"`
    - `"contradiction"` (`LintIssueContradiction`: detects conflicting agronomic numbers/units across Wiki pages for the same cultivar/trait)
    - `"outdated_standard"` (`LintIssueOutdatedStandard`: detects superseded agricultural standard codes e.g. `NY/T`, `GB/T`)
  - Broken link issues populate `repair_candidates: ["slug-a", "slug-b"]` ranked by Levenshtein + CJK bigram similarity (`WikiLintIssue`: `type`, `severity`, `page_slug`, `target_slug`, `repair_candidates`, `description`, `auto_fixable`); `AutoFix` unwraps `[[target|display]]` broken links to their `display` text and propagates `RebuildLinks` errors.
- **Non-Destructive Patch Linkification (`POST /api/v1/knowledgebase/:kb_id/wiki/rebuild-links`, `internal/application/service/wiki_linkify.go` & `wiki_page.go`)**:
  - Masks existing `[[...]]` links, Markdown links/images, ATX headings (`# ...`), fenced/indented/inline code blocks, HTML tags/comments/anchors, and `[S1]`/`[1]` citations before inserting `[[slug|display]]` wiki links without altering prose; `RebuildLinks` persists `UpdateMeta` only when `OutLinks` or `InLinks` actually changed.
- **Query-to-Wiki Promotion (`POST /api/v1/wiki/promote-qa` & `POST /api/v1/knowledgebase/:kb_id/wiki/promote-qa`)**:
  - Auth: `OwnedWikiKBOrAdmin` / `OwnedWikiKBFromBodyOrAdmin("knowledge_base_id")` + `KBAccessWrite` (`Contributor+` owner or `Admin+`; API key requires `ingest`).
  - Requires `session_id` and `message_id` identifying a completed assistant message accessible to the caller. The server loads its persisted `supported` verification and verified citations, checks source KB access, and uses its stored answer/source snippets. Legacy client `answer`, `sources`, `verified`, `abstained` and `verification_status` fields are not trusted as evidence. Missing message identifiers return `400`, inaccessible/missing messages `404`, and incomplete/unsupported/abstained or invalid stored-citation proof `409`.
  - Request (`WikiPromoteQARequest`):
    ```json
    {
      "knowledge_base_id": "kb-sugarcane-01",
      "session_id": "session-01",
      "message_id": "assistant-message-01",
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
- **Strict Open Whitelist & Outbound SSRF Hardening (`internal/datasource/connector/academic/endpoints.go`, `records.go` & `connector.go`)**:
  - Metadata platforms (`platforms`): `"openalex"`, `"crossref"`, `"semantic_scholar"` (Semantic Scholar Graph API), `"europe_pmc"` / `"pubmed"` (Europe PMC REST API), `"arxiv"` (arXiv Atom 1.0 XML), `"openaire"` (OpenAIRE Research Graph API), `"journal_rss"`
  - Authorized OA full-text providers (`IsAllowedOAFullTextProvider`): `"arxiv"`, `"pmc"`, `"europe_pmc"`, `"unpaywall"` (v2 OA lookup when `unpaywall_email` is configured), `"openaire"`. Metadata-only records without an authorized OA full-text provider (or whose candidate URL fails provider host/path/SSRF/grey-source checks) downgrade cleanly to `access_status: "needs_institution"` without downloading arbitrary third-party links.
  - Outbound requests use SSRF validation during configuration and per-hop redirects. Metadata endpoint overrides and redirects must retain each platform's official HTTPS origin; journal RSS URLs are validated separately. PDF downloads have a strict `32 MiB` (`maxPDFBytes + 1`) body cap and bounded `2 MiB` pure-Go first-page content-stream decompression (`pdf_firstpage.go`). Substantive PDFs whose real first-page text mismatches the expected paper title/DOI are rejected as `rejected_title_mismatch` (even without a `/Title` metadata entry), while image-only scans lacking extractable text remain `not_checked` and are not attached as verified full text.
- **Connector Config Schema (`academic.Config`)**:
  ```json
  {
    "query": "Saccharum officinarum ratoon stunting disease",
    "platforms": ["openalex", "crossref", "semantic_scholar", "europe_pmc", "pubmed", "arxiv", "openaire", "journal_rss"],
    "unpaywall_email": "research-team@example.org",
    "download_oa_pdf": true,
    "max_results": 25,
    "rss_feed_urls": ["https://example.org/agronomy-journal/rss.xml"]
  }
  ```
- **Fetched Item Metadata (`records.go`)**:
  - Canonical `ExternalID`: `doi:<normalized_doi>` -> `arxiv:<id>` -> `pmid:<id>`; incremental sync maintains both `seen_fingerprints` and a bounded cross-sync `alias_index` (mapping normalized DOI/arXiv/PMID/title aliases back to canonical `ExternalID` with strong-ID conflict protection) before downloading OA PDFs.
  - `metadata.access_status`: `"open_access"` or `"needs_institution"` (when closed-access, OA PDF download fails, or `VerifyOAPDF` rejects an HTML paywall/interstitial or invalid PDF; metadata and abstract are preserved with cleared `pdf_url`/full-text bytes without failing the sync batch).
  - `metadata.pdf_verification_status`: `"verified"` | `"not_checked"` | `"rejected_not_pdf"` | `"rejected_title_mismatch"` (extracts real first-page PDF text via `/Pages -> /Page -> /Contents` including `/ObjStm`, `FlateDecode`/`ASCII85Decode`/`ASCIIHexDecode`, UTF-16BE/LE and `/ToUnicode` CMap alongside `/Title` fallback; populates `metadata.pdf_sha256` when verified).
  - `metadata.field_sources`: JSON-serialized map of field name (`title`, `abstract`, `doi`, `pdf_url`, etc.) to `[]FieldSourceProvenance` (`platform`, `source_url`, `checked_at`, `evidence_type`).

---

## 6. M6 — Persistent Agronomy Bench Evaluation, Cross-Version Diff & Long-Monograph Rolling Distillation

### 6.1 Persistent Evaluation & Cross-Version Regression API (`internal/handler/evaluation.go`)

- **Database Tables**: `evaluation_runs` and `evaluation_case_results` (PostgreSQL migration `000135_evaluation_runs` & SQLite migration `000052_evaluation_runs`). `evaluationMemoryStorage` is retired; `DatasetService` scopes imported Agronomy Bench datasets per tenant (`<tenant_id>:<dataset_id>`, with optional on-disk persistence via `CROP_EVAL_DATASET_DIR`).
- **Execution & Error Semantics**:
  - Evaluating an existing `knowledge_base_id` with zero inline dataset `passages` queries the caller's `knowledge_base_id` directly without creating or leaking an ephemeral `"evaluation"` KB; when inline `passages` are supplied, an ephemeral KB is created and cleaned up immediately via `defer`.
  - `Stats` datasets (`dataset_format: "Stats"`) enable `DataAnalysisEnabled = true` and attempt the `AGRI_STATS` stage before text retrieval (`evalStatsPipeline`).
  - Stage durations come from actual plugin execution, not equal division of total latency. Gold passages, crop labels or expected quotations are never substituted for missing retrieved evidence when calculating agronomy metrics.
  - Missing evaluation runs/datasets return `404 Not Found`, cross-tenant run reads/comparisons return `403 Forbidden`, and dataset import bodies above `32 MiB` return `413 Request Entity Too Large`.
- **Endpoints** (all gated under `/api/v1/evaluation` with tenant isolation and API key capability `run_evaluations`):

| Method & Path | RBAC Role | Purpose |
|---|---|---|
| `POST /api/v1/evaluation` | `Admin+` | Start an evaluation run (`EvaluationRequest`: `dataset_id`, `knowledge_base_id`, `chat_id`, `rerank_id`, plus optional `version_tag`, `dataset_format`, `crop_scope`, `audit_mode`) |
| `GET /api/v1/evaluation?task_id=<id>` | `Viewer+` | Retrieve persisted `EvaluationDetail` (including `AgronomyMetrics` & per-case `CaseResults[].PipelineTrace`) |
| `GET /api/v1/evaluation/runs?dataset_id=<id>` | `Viewer+` | List persisted evaluation runs for the current tenant |
| `GET /api/v1/evaluation/compare?base_run_id=<a>&target_run_id=<b>` | `Viewer+` | Compare two evaluation runs and return exact metric deltas & case regression diffs |
| `POST /api/v1/evaluation/runs/compare` | `Viewer+` | Compare two evaluation runs via JSON body `{"base_run_id": "...", "target_run_id": "..."}` |
| `POST /api/v1/evaluation/datasets/import` | `Admin+` | Import `SugarcaneLit` / `AgriLit` / `CropBridge` / `Stats` dataset (`ImportDatasetRequest`: `dataset_id`, `format`, `payload` or `cases`; `32 MiB` max body) |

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
        "created_at": "2026-11-30T18:00:05Z",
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
    "base_metrics": { "retrieval_metrics": {}, "generation_metrics": {}, "agronomy_metrics": {} },
    "target_metrics": { "retrieval_metrics": {}, "generation_metrics": {}, "agronomy_metrics": {} },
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

### 6.2 Long-Monograph Rolling Memory Distillation (`internal/cropcanon/bookdistill/` & `internal/handler/evaluation.go`)

- **Endpoints** (API key capability `run_evaluations`, non-zero authenticated `tenant_id` required):
  - `POST /api/v1/cropcanon/book-distill` (alias `POST /api/v1/evaluation/book-distill`, `Admin+`) — accepts inline `pages[]` **or** `knowledge_id` (reads tenant-owned file directly from server storage without re-uploading, capped at `64 MiB`), plus `ocr_mode`, `start_page`, `max_pages`, and `source_format`.
  - `POST /api/v1/cropcanon/book-distill/upload` (alias `POST /api/v1/evaluation/book-distill/upload`, `Admin+`) — `multipart/form-data` direct file upload (`64 MiB` binary file limit + `4 MiB` form overhead, returning `413 Request Entity Too Large` when exceeded) supporting `.pdf` (native or scanned/photocopied), `.epub`, `.docx`, `.md`, and `.txt`. Form fields: `file`, `book_id`, `book_title`, `crop_domain`, `ocr_mode`, `start_page`, `max_pages`, `stop_after_page`, `reset`.
  - `GET /api/v1/cropcanon/book-distill/:book_id/status` (alias `GET /api/v1/evaluation/book-distill/:book_id`, `Viewer+`)
- **Multi-Tenant Isolation, Format Preflight & Body/Error Guards**:
  - Checkpoints are strictly server-managed under `<CROPCANON_BOOKDISTILL_CHECKPOINT_DIR>/tenant_<tenant_id>/<safe_book_id>.checkpoint.json` (default `data/bookdistill`, durable volume in CropCanon Compose), validated via `filepath.Abs` + `filepath.Rel` with traversal tokens stripped from `book_id` and `CheckpointState.tenant_id` verified fail-closed (`ErrTenantMismatch`) on load/resume. Public HTTP results never contain server checkpoint paths.
  - Concurrent `Distill` invocations on the same `(tenant_id, book_id)` are serialized across the entire run using operating-system file locks, including separate processes sharing the directory. Lock waits respect context cancellation; filesystem lock semantics are required. Checkpoints use unique `os.CreateTemp` files before atomic `os.Rename`.
  - JSON request bodies on `/book-distill` are capped at `32 MiB` via `http.MaxBytesReader` (`413 Request Entity Too Large`); multipart upload bodies on `/book-distill/upload` are capped at `64 MiB` (`+ 4 MiB` form overhead, returning `413`). Client-supplied `checkpoint_dir` in the JSON body, URL query string, or multipart form fields is **explicitly rejected** with `400 Bad Request` (`"checkpoint_dir override is not permitted"`). Proprietary/legacy formats `.caj`/`.kdh`/`.nh`/`.teb` are rejected (`ERR_CNKI_CAJ_UNSUPPORTED`, `400`), as are `.mobi`/`.azw`/`.azw3`/`.doc` (`400` with conversion guidance). `ErrTenantMismatch` maps to `403 Forbidden`, `ErrInvalidBookPath` / `ErrSHA256Mismatch` / `ErrInterrupted` / empty `pages` map to `400 Bad Request`, `context.Canceled` / `context.DeadlineExceeded` map to `504 Gateway Timeout`, and backend/IO failures map to `500 Internal Server Error`.
- **Three-Tier Speed × Quality OCR Routing & Pagination (`ocr_mode`, `start_page`, `max_pages`)**:
  - Supported `ocr_mode` enum: `"auto"` (default: Tier 0 `pdf_inspector`/`pypdfium2` fast native extraction -> Tier 1 local Baidu `RapidOCR` PP-OCR -> Tier 2 selective escalation on low-confidence/empty/garbled pages to MinerU, PaddleOCR-VL, or Tenant VLM with safe Tier-1 fallback), `"rapidocr"` (local Baidu PP-OCR ONNX), `"paddleocr"` (Baidu PaddleOCR-VL / local PP-OCR), `"mineru"` (MinerU API high-precision formula & table extraction), `"vision"` (Tenant VLM page-by-page transcription), `"off"` (native text layer only; skips OCR).
  - `start_page` (1-indexed, default `1`) and `max_pages` (`0` = all remaining pages from `start_page`) allow progressive chapter/trial reading on large monographs while hashing the original source file + `ocr_mode` (independent of `start_page`/`max_pages`) so consecutive batches resume the same `CheckpointState`. Empty/blank pages are skipped with zero LLM extraction calls while advancing `last_completed_page`.
- **Rolling Memory State Machine Invariants**:
  - Production resolves the caller's active default `KnowledgeQA` model. Missing models fail explicitly; the heuristic backend is test-only and never increments model-call counters. Each model invocation has a 120-second timeout. Page extraction requires valid structured fields; empty or truncated model output fails without advancing that page. The HTTP operation remains synchronous and subject to reverse-proxy timeouts; it is not an asynchronous job queue.
  - `PrevTailRunes = 600` (`prev_tail_600`: trailing 600 runes of page `N-1`)
  - `RecentGistsWindow = 5` (`recent_gists`: last 5 non-empty page gists)
  - `RecentNotesWindow = 8` (`recent_notes`: last 8 agronomic notes)
  - `CompressInterval = 20` (`running_understanding` folded every 20 pages, capped at `MaxUnderstandingRunes = 2500`; completed page state is persisted before surfacing any boundary compression error, and trailing notes are folded and saved atomically at end-of-book)
  - Atomic per-page JSON checkpoint verified by `content_sha256` on resume (`ErrSHA256Mismatch` if input changed without `reset: true`). The digest uses a versioned, length-prefixed page encoding (or binary source file SHA-256 + `ocr_mode`), binding page count and boundaries; older digests require explicit `reset: true`. Page-count and completed-page bounds must also match before resume.
- **Request (`DistillRequest` over JSON HTTP)**:
  ```json
  {
    "book_id": "sugarcane-monograph-01",
    "book_title": "现代甘蔗遗传育种与高产栽培学",
    "crop_domain": "sugarcane",
    "pages": ["# 第一章 甘蔗种质资源...", "第二页内容..."],
    "knowledge_id": "",
    "ocr_mode": "auto",
    "start_page": 1,
    "max_pages": 0,
    "reset": false,
    "stop_after_page": 0
  }
  ```
- **Responses**:
  - `POST` (`DistillationResult`): Returns `book_id`, `book_title`, `crop_domain`, `content_sha256`, `total_pages`, `processed_pages`, `resumed_from_page`, `running_understanding`, `source_format`, `ocr_mode`, `page_routing_stats` (`source_format`, `ocr_mode`, `inspector_engine`, `ocr_engine`, `start_page`, `end_page`, `native_text_pages`, `local_ocr_pages`, `mineru_pages`, `paddle_vl_pages`, `vlm_pages`, `empty_pages`, `elapsed_ms`), `chapter_outlines`, `wiki_draft_pages`, `pages`, `run_page_llm_calls`, `run_compression_llm_calls`, `total_page_llm_calls`, and `total_compression_llm_calls`. `checkpoint_path` is omitted.
  - `GET` (`CheckpointState`): Returns `tenant_id`, `book_id`, `book_title`, `crop_domain`, `content_sha256`, `total_pages`, `last_completed_page`, `running_understanding`, `source_format`, `ocr_mode`, `page_routing_stats`, `pages`, `notes`, `notes_since_compress`, `page_llm_calls`, `compression_llm_calls`, and `updated_at`.

---

## 7. Downstream Handoff Contract for M7 UI (`cropcanon-ui-v1`)

The M7 UI parent change (`cropcanon-ui-v1`, executing via the `design` workflow) consumes this frozen contract across five primary workbench surfaces:

1. **Capabilities & Navigation Shell**: Query `GET /api/v1/system/capabilities` on boot; when `edition === "cropcanon"`, hide `organizations`, `integrations.im`, `integrations.embed`, and `settings.sandbox*`, and surface the three built-in agronomy agents (`builtin-cropcanon-research-qa`, `builtin-cropcanon-agristats`, `builtin-cropcanon-parserisk-audit`).
2. **Three-Pane Agronomy Research Q&A Workbench**:
   - Send `crop_scope`, `audit_mode`, `enable_multi_hop`, and `enable_verification` in chat/search requests.
   - Render `[S1]` citation badges synced to the `verification` SSE event (`data.verification.status: "supported" | "unsupported" | "abstained"`, `data.verification.sentence_checks`, `data.verification.evidence_gate_stats`, and `data.verification.conflicts`).
   - Render inline data tables, provenance cards, and charts from the `agristats` SSE event (`data.agristats.chart_spec`, `data.agristats.columns`, `data.agristats.rows`, `data.agristats.sql`, `data.agristats.source`, `data.agristats.unit_conversions`).
   - Open the PDF.js BBox highlight drawer using `source_locators` (`page`, `bbox: [x0, y0, x1, y1]`, `quote`).
3. **Crop Collection & `ParseRisk` Audit Drawer**:
   - Filter and badge documents by `metadata.crop` / `metadata.crop_domain`, `metadata.version_status`, `metadata.parse_risk`, `metadata.parse_quality_score`, `metadata.risk_reasons`, and `metadata.page_classes`.
   - Provide an Audit Mode toggle (`audit_mode: true`) to inspect quarantined documents (`builtin-cropcanon-parserisk-audit`) and trigger on-demand page inspection (`read_vision_page`).
4. **Agronomic Graph Insights, Topic Wiki & Academic Ingestion**:
   - Render Louvain community density (`louvain.communities`), `louvain.bridge_nodes`, `louvain.research_gaps`, and `ppr.passages` from `POST /api/v1/knowledge-bases/:id/graph-insights` using canonical `EdgeType` values (`HAS_TRAIT`, `CONFERS_RESISTANCE_TO`, `AFFECTS_CROP`, `APPLIED_TO`, `REGULATED_IN`, `ASSOCIATED_WITH_GENE`).
   - Surface Wiki Lint issues (`contradiction`, `outdated_standard`, `broken_link` with `repair_candidates`) from `GET /api/v1/knowledgebase/:kb_id/wiki/lint` and one-click Query-to-Wiki promotion via `POST /api/v1/wiki/promote-qa`.
   - Configure open-whitelist academic literature subscriptions (`type: "academic"`, platforms `"openalex"`, `"crossref"`, `"semantic_scholar"`, `"europe_pmc"`, `"pubmed"`, `"arxiv"`, `"openaire"`, `"journal_rss"`) and display `access_status: "needs_institution"` vs `"open_access"` (with `pdf_verification_status: "verified"`).
5. **Agronomy Bench Evaluation & Monograph Distillation Console**:
   - Import tenant-isolated `SugarcaneLit` / `AgriLit` / `CropBridge` / `Stats` benchmarks via `POST /api/v1/evaluation/datasets/import`.
   - Inspect per-case `pipeline_trace` stages and compare runs across versions via `GET /api/v1/evaluation/compare` or `POST /api/v1/evaluation/runs/compare`.
   - Trigger and monitor tenant-isolated long-monograph rolling distillation via `POST /api/v1/cropcanon/book-distill` (inline `pages` or `knowledge_id`), `POST /api/v1/cropcanon/book-distill/upload` (`64 MiB` multipart upload for `.pdf`/`.epub`/`.docx`/`.md`/`.txt`), and `GET /api/v1/cropcanon/book-distill/:book_id/status`, supporting `ocr_mode` (`auto|rapidocr|paddleocr|mineru|vision|off`), `start_page`/`max_pages` progressive pagination, and `page_routing_stats` telemetry (server-managed checkpoint paths; never send `checkpoint_dir`).
