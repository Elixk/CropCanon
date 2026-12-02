import { get, post } from '@/utils/request'

// ============================================================================
// CropCanon v1 Frontend API & Frozen Contract Types
// Mirrors docs/api/cropcanon-v1-contract.md (M1–M6) verbatim.
// ============================================================================

export interface CropDomainOption {
  slug: string
  labelZh: string
  labelEn: string
  scientificName: string
}

export const CROP_DOMAIN_OPTIONS: readonly CropDomainOption[] = [
  { slug: 'sugarcane', labelZh: '甘蔗', labelEn: 'Sugarcane', scientificName: 'Saccharum officinarum' },
  { slug: 'rice', labelZh: '水稻', labelEn: 'Rice', scientificName: 'Oryza sativa' },
  { slug: 'wheat', labelZh: '小麦', labelEn: 'Wheat', scientificName: 'Triticum aestivum' },
  { slug: 'maize', labelZh: '玉米', labelEn: 'Maize', scientificName: 'Zea mays' },
  { slug: 'soybean', labelZh: '大豆', labelEn: 'Soybean', scientificName: 'Glycine max' },
  { slug: 'cassava', labelZh: '木薯', labelEn: 'Cassava', scientificName: 'Manihot esculenta' },
  { slug: 'cotton', labelZh: '棉花', labelEn: 'Cotton', scientificName: 'Gossypium hirsutum' },
  { slug: 'rapeseed', labelZh: '油菜', labelEn: 'Rapeseed', scientificName: 'Brassica napus' },
  { slug: 'peanut', labelZh: '花生', labelEn: 'Peanut', scientificName: 'Arachis hypogaea' },
  { slug: 'tea', labelZh: '茶树', labelEn: 'Tea', scientificName: 'Camellia sinensis' },
] as const

export const BUILTIN_CROPCANON_AGENTS = [
  {
    id: 'builtin-cropcanon-research-qa',
    nameZh: '农学科研问答',
    nameEn: 'Agronomy Research QA',
    badgeZh: '双阶核验',
    badgeEn: 'Verified QA',
    agentType: 'rag-qa',
  },
  {
    id: 'builtin-cropcanon-agristats',
    nameZh: '农业统计分析',
    nameEn: 'Agricultural Statistics Analyst',
    badgeZh: 'DuckDB 确定性',
    badgeEn: 'Deterministic SQL',
    agentType: 'data-analysis',
  },
  {
    id: 'builtin-cropcanon-parserisk-audit',
    nameZh: '风险文献审计复核',
    nameEn: 'ParseRisk Audit Reviewer',
    badgeZh: '隔离区审计',
    badgeEn: 'Audit Mode',
    agentType: 'custom',
  },
] as const

// ----------------------------------------------------------------------------
// M2 — Preflight Error Codes & ParseRisk Document Metadata
// ----------------------------------------------------------------------------

export type PreflightErrorCode =
  | 'ERR_CNKI_CAJ_UNSUPPORTED'
  | 'ERR_PDF_INVALID_MAGIC'
  | 'ERR_PDF_TRUNCATED_EOF'
  | 'ERR_PDF_SUSPECT_COVER_OR_EMPTY'

export type PageClass = 'TEXT' | 'TABLE' | 'GARBLED' | 'SCAN' | 'GRAPHIC'

export interface KnowledgeRiskMeta {
  parseRisk: boolean
  parseQualityScore: number | null
  riskReasons: string[]
  quarantineTagId: string
  parseEngine: string
  crop: string
  versionStatus: string
  versionYear: string
  doi: string
  pmid: string
  pageClasses: Record<string, PageClass>
  pageClassCounts: Record<PageClass, number>
}

export function parseKnowledgeRiskMeta(rawMeta: unknown): KnowledgeRiskMeta {
  let meta: Record<string, any> = {}
  if (typeof rawMeta === 'string' && rawMeta.trim()) {
    try {
      meta = JSON.parse(rawMeta)
    } catch {
      meta = {}
    }
  } else if (rawMeta && typeof rawMeta === 'object') {
    meta = rawMeta as Record<string, any>
  }

  const parseRisk = meta.parse_risk === true || meta.parse_risk === 'true'
  const rawScore = Number(meta.parse_quality_score)
  const parseQualityScore = Number.isFinite(rawScore) ? rawScore : null
  const riskReasons = Array.isArray(meta.risk_reasons)
    ? meta.risk_reasons.map((item) => String(item))
    : typeof meta.risk_reasons === 'string' && meta.risk_reasons.trim()
      ? meta.risk_reasons.split(',').map((s) => s.trim()).filter(Boolean)
      : []

  const pageClasses: Record<string, PageClass> = {}
  const pageClassCounts: Record<PageClass, number> = {
    TEXT: 0,
    TABLE: 0,
    GARBLED: 0,
    SCAN: 0,
    GRAPHIC: 0,
  }
  const rawPages = meta.page_classes
  if (rawPages && typeof rawPages === 'object') {
    for (const [page, cls] of Object.entries(rawPages)) {
      const upper = String(cls || '').toUpperCase() as PageClass
      if (upper in pageClassCounts) {
        pageClasses[page] = upper
        pageClassCounts[upper] += 1
      }
    }
  }

  return {
    parseRisk,
    parseQualityScore,
    riskReasons,
    quarantineTagId: String(meta.quarantine_tag_id || (parseRisk ? 'parse_risk' : '')),
    parseEngine: String(meta.parse_engine || ''),
    crop: String(meta.crop || meta.crop_domain || ''),
    versionStatus: String(meta.version_status || ''),
    versionYear: String(meta.version_year || ''),
    doi: String(meta.doi || ''),
    pmid: String(meta.pmid || ''),
    pageClasses,
    pageClassCounts,
  }
}

export function detectPreflightErrorCode(message?: string | null): PreflightErrorCode | null {
  const text = String(message || '')
  if (!text) return null
  if (text.includes('ERR_CNKI_CAJ_UNSUPPORTED') || /\b(CAJ|KDH|NH|TEB)\b/i.test(text)) {
    return 'ERR_CNKI_CAJ_UNSUPPORTED'
  }
  if (text.includes('ERR_PDF_INVALID_MAGIC')) return 'ERR_PDF_INVALID_MAGIC'
  if (text.includes('ERR_PDF_TRUNCATED_EOF')) return 'ERR_PDF_TRUNCATED_EOF'
  if (text.includes('ERR_PDF_SUSPECT_COVER_OR_EMPTY')) return 'ERR_PDF_SUSPECT_COVER_OR_EMPTY'
  return null
}

export interface PageVisionObservation {
  knowledge_id: string
  title: string
  page: number
  page_class?: string
  image_urls?: string[]
  vision_summary?: string
  ocr_text?: string
  text_excerpt?: string
  parse_risk?: boolean
  risk_reasons?: string[]
  source?: 'vlm_inspector' | 'stored_page_images' | 'page_chunks_fallback' | string
}

export interface DocOutlineNode {
  section_id: string
  title: string
  path?: string
  level: number
  page_start?: number
  page_end?: number
  chunk_start?: number
  chunk_end?: number
  chunk_count?: number
  chunk_ids?: string[]
  children?: DocOutlineNode[]
}

export interface DocOutlineDrillChunk {
  chunk_id: string
  chunk_index: number
  section_id?: string
  section_path?: string
  page?: number
  content: string
}

// ----------------------------------------------------------------------------
// M3 — Domain Request Controls & Dual-Stage Verification SSE Payload
// ----------------------------------------------------------------------------

export interface CropCanonQAControls {
  crop_scope?: string[]
  audit_mode?: boolean
  enable_multi_hop?: boolean
  enable_verification?: boolean
}

export type VerificationStatus = 'supported' | 'unsupported' | 'abstained'

export type VerificationConflictType =
  | 'quote_mismatch'
  | 'numeric_mismatch'
  | 'magnitude_error'
  | 'anchor_mismatch'
  | 'negation_flip'
  | 'undisclosed_as_zero'
  | 'missing_evidence'
  | 'lettucedetect_span'

export interface EvidenceGateStats {
  input_count: number
  direct_match_count: number
  query_term_count: number
  matched_term_count: number
  coverage_ratio: number
  target_crops?: string[]
  matched_crops?: string[]
}

export interface SentenceVerification {
  index: number
  sentence: string
  supported: boolean
  cited_ids?: string[]
  matched_citation?: string
  overlap_score?: number
  quote_verified?: boolean
}

export interface VerificationConflict {
  type: VerificationConflictType | string
  sentence_index?: number
  citation_id?: string
  citation_ids?: string[]
  detail?: string
  expected?: string
  actual?: string
  evidence_value?: string
  claim_value?: string
}

export interface VerificationResult {
  status: VerificationStatus
  abstained: boolean
  summary: string
  verified_citations?: string[]
  citations_cleared?: boolean
  lettucedetect_used?: boolean
  evidence_gate_stats?: EvidenceGateStats
  sentence_checks?: SentenceVerification[]
  conflicts?: VerificationConflict[]
}

// ----------------------------------------------------------------------------
// M4 — Multi-Table Deterministic Agricultural Statistics SSE Payload
// ----------------------------------------------------------------------------

export type AgriStatsTableScope =
  | 'china_province'
  | 'asean_country'
  | 'global_country'
  | 'crop_trade'
  | 'crop_benchmark'

export type AgriStatsOperation =
  | 'lookup'
  | 'rank'
  | 'compare'
  | 'trend'
  | 'extremum'
  | 'aggregate'

export interface AgriStatsColumn {
  key: string
  label: string
  unit?: string
  type: 'integer' | 'number' | 'string' | string
}

export interface AgriStatsSource {
  tables?: string[]
  display_names?: string[]
  sources?: string[]
  year_min?: number
  year_max?: number
  requested_year_span?: string
  unit_policy?: string
}

export interface AgriStatsUnitConversion {
  metric: string
  from_unit: string
  to_unit: string
  formula: string
}

export interface AgriStatsChartSeries {
  name: string
  field: string
  unit?: string
  type?: 'bar' | 'line' | string
}

export interface AgriStatsChartSpec {
  chart_type: 'grouped_bar' | 'bar' | 'line' | 'trend' | string
  title?: string
  subtitle?: string
  x_field: string
  y_fields: string[]
  unit?: string
  units?: Record<string, string>
  series?: AgriStatsChartSeries[]
  data?: Array<Record<string, any>>
}

export interface AgriStatsResult {
  query: string
  matched: boolean
  out_of_range?: boolean
  scope?: AgriStatsTableScope | string
  operation?: AgriStatsOperation | string
  crop?: string
  tables_used?: string[]
  join_path?: string[]
  sql?: string
  source?: AgriStatsSource
  columns?: AgriStatsColumn[]
  rows?: Array<Record<string, any>>
  row_count?: number
  units?: Record<string, string>
  unit_conversions?: AgriStatsUnitConversion[]
  summary_markdown?: string
  chart_spec?: AgriStatsChartSpec
}

// ----------------------------------------------------------------------------
// M5 — Directed Agronomic Graph Insights, Wiki Lint & Promote-QA, Academic Connector
// ----------------------------------------------------------------------------

export type AgronomicNodeType =
  | 'Crop'
  | 'Cultivar'
  | 'GeneQTL'
  | 'Trait'
  | 'PathogenPest'
  | 'AgronomyPractice'
  | 'RegionPolicy'

export type AgronomicEdgeType =
  | 'HAS_TRAIT'
  | 'CONFERS_RESISTANCE_TO'
  | 'AFFECTS_CROP'
  | 'APPLIED_TO'
  | 'REGULATED_IN'
  | 'ASSOCIATED_WITH_GENE'

export interface AgronomicGraphNode {
  id: string
  title: string
  type: AgronomicNodeType | string
  description?: string
}

export interface AgronomicGraphEdge {
  id?: string
  source: string
  target: string
  type: AgronomicEdgeType | string
  weight?: number
  strength?: number
}

export interface LouvainCommunity {
  community_id: number
  node_titles: string[]
  node_types?: string[]
  dominant_node_type?: string
  node_count: number
  internal_edges: number
  internal_weight?: number
  external_edges?: number
  density?: number
  mean_intra_degree?: number
}

export interface ResearchGap {
  community_a: number
  community_b: number
  focus_nodes_a: string[]
  focus_nodes_b: string[]
  dominant_type_a?: string
  dominant_type_b?: string
  observed_cross_edges: number
  cross_density?: number
  gap_score: number
  suggested_edge_type: AgronomicEdgeType | string
  suggested_topic: string
  research_question: string
}

export interface PPRPassageRank {
  passage_id: string
  document_id?: string
  content: string
  ppr_score: number
  matched_entities?: string[]
  hop_count?: number
  multi_hop_path?: string[]
}

export interface LouvainBridgeNode {
  title: string
  type?: string
  home_community_id?: number
  connected_communities?: number[]
  intra_degree?: number
  cross_community_degree?: number
  participation_coeff?: number
  bridge_score?: number
}

export interface AgronomicGraphInsightsRequest {
  knowledge_base_id?: string
  nodes?: AgronomicGraphNode[]
  edges?: AgronomicGraphEdge[]
  passages?: Array<{ passage_id: string; document_id?: string; content: string }>
  query?: string
  top_k?: number
  resolution?: number
  include_communities?: boolean
  skip_communities?: boolean
}

export interface AgronomicGraphInsightsData {
  knowledge_base_id?: string
  truncated?: boolean
  truncation_reasons?: string[]
  snapshot?: {
    nodes: AgronomicGraphNode[]
    edges: AgronomicGraphEdge[]
    dropped_nodes?: number
    dropped_edges?: number
  }
  louvain?: {
    total_nodes: number
    total_edges: number
    modularity: number
    communities: LouvainCommunity[]
    bridge_nodes?: Array<LouvainBridgeNode | string>
    research_gaps: ResearchGap[]
  }
  ppr?: {
    query?: string
    seed_entities?: string[]
    iterations?: number
    converged?: boolean
    community_recomputes?: number
    total_entity_nodes?: number
    total_passage_nodes?: number
    total_synonym_edges?: number
    passages: PPRPassageRank[]
  }
}

export function analyzeAgronomicGraphInsights(
  kbId: string,
  payload: AgronomicGraphInsightsRequest = {},
): Promise<{ success: boolean; data: AgronomicGraphInsightsData }> {
  if (kbId) {
    return post(`/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/graph-insights`, {
      ...payload,
      knowledge_base_id: kbId,
    })
  }
  return post('/api/v1/graph-insights', payload)
}

export type WikiLintIssueType =
  | 'orphan_page'
  | 'broken_link'
  | 'stale_ref'
  | 'missing_cross_ref'
  | 'empty_content'
  | 'duplicate_slug'
  | 'contradiction'
  | 'outdated_standard'

export interface WikiLintIssue {
  type: WikiLintIssueType | string
  severity: 'error' | 'warning' | 'info' | string
  page_slug: string
  target_slug?: string
  repair_candidates?: string[]
  description: string
  auto_fixable?: boolean
}

export interface WikiLintReport {
  issues: WikiLintIssue[]
  total_pages?: number
  checked_at?: string
}

export function getWikiLintReport(kbId: string): Promise<{ success: boolean; data: WikiLintReport | WikiLintIssue[] }> {
  return get(`/api/v1/knowledgebase/${encodeURIComponent(kbId)}/wiki/lint`)
}

export function rebuildWikiLinks(kbId: string): Promise<{ success: boolean; data?: any }> {
  return post(`/api/v1/knowledgebase/${encodeURIComponent(kbId)}/wiki/rebuild-links`, {})
}

export interface WikiPromoteSource {
  label: string
  title: string
  knowledge_id?: string
  chunk_id?: string
  doi?: string
}

export interface WikiPromoteQARequest {
  session_id: string
  message_id: string
  knowledge_base_id: string
  question: string
  title: string
  slug?: string
  category_path?: string[]
  answer: string
  verified: boolean
  abstained: boolean
  verification_status: string
  sources: WikiPromoteSource[]
}

export interface WikiPromoteQAResponse {
  page: {
    id: string
    slug: string
    title: string
    content?: string
  }
  renumbered_answer?: string
  kept_sources?: WikiPromoteSource[]
  citation_mapping?: Record<string, number>
}

export function promoteQAToWiki(
  payload: WikiPromoteQARequest,
): Promise<WikiPromoteQAResponse | { success?: boolean; data?: WikiPromoteQAResponse }> {
  return post('/api/v1/wiki/promote-qa', payload)
}

export const ACADEMIC_OPEN_PLATFORMS = [
  { id: 'openalex', label: 'OpenAlex', descZh: '开放学术元数据与 OA 链接' },
  { id: 'crossref', label: 'CrossRef', descZh: 'DOI 权威注册与期刊元数据' },
  { id: 'semantic_scholar', label: 'Semantic Scholar', descZh: '引文图谱与高影响论文' },
  { id: 'europe_pmc', label: 'Europe PMC', descZh: '生命科学与农业开放全文' },
  { id: 'pubmed', label: 'PubMed', descZh: '生物与植保期刊摘要索引' },
  { id: 'arxiv', label: 'arXiv', descZh: '农业 AI 与定量生物学预印本' },
  { id: 'openaire', label: 'OpenAIRE', descZh: '欧盟开放科研图谱与 OA 全文' },
  { id: 'journal_rss', label: 'Journal RSS', descZh: '合规期刊官方 RSS 订阅' },
] as const

export interface AcademicConnectorConfig {
  query: string
  platforms: string[]
  unpaywall_email?: string
  download_oa_pdf: boolean
  max_results: number
  rss_feed_urls?: string[]
}

// ----------------------------------------------------------------------------
// M6 — Persistent Agronomy Evaluation & Long-Monograph Rolling Distillation
// ----------------------------------------------------------------------------

export type BenchDatasetFormat = 'SugarcaneLit' | 'AgriLit' | 'CropBridge' | 'Stats'

export interface AgronomyMetrics {
  citation_verification_rate: number
  numeric_accuracy: number
  unanswerable_abstention_rate: number
  false_abstention_rate: number
  cross_crop_contamination_rate: number
  latency_p50_ms: number
  latency_p95_ms: number
}

export interface EvaluationMetricsBundle {
  retrieval_metrics?: Record<string, number>
  generation_metrics?: Record<string, number>
  agronomy_metrics?: AgronomyMetrics
}

export interface EvaluationPipelineStage {
  stage: string
  duration_ms: number
  status: string
}

export interface EvaluationCaseResult {
  id: string
  run_id: string
  case_index: number
  case_id: string
  crop_domain?: string
  question: string
  expected_answer?: string
  generated_answer?: string
  unanswerable?: boolean
  abstained?: boolean
  verification_status?: string
  citation_verified?: boolean
  numeric_accurate?: boolean
  cross_crop_contaminated?: boolean
  latency_ms?: number
  pipeline_trace?: {
    stage_order?: string[]
    stages?: EvaluationPipelineStage[]
    retrieved_docs?: Array<{
      knowledge_id: string
      chunk_id?: string
      crop_domain?: string
      parse_risk?: boolean
      score?: number
    }>
    verification_status?: string
    verified_citations?: string[]
    conflicts?: Array<string | VerificationConflict>
    total_latency_ms?: number
  }
}

export interface EvaluationTaskSummary {
  id: string
  tenant_id?: number
  dataset_id: string
  dataset_format?: BenchDatasetFormat | string
  knowledge_base_id: string
  version_tag?: string
  start_time?: string
  end_time?: string
  status: number
  total: number
  finished: number
}

export interface EvaluationDetail {
  task: EvaluationTaskSummary
  params?: {
    vector_threshold?: number
    keyword_threshold?: number
    embedding_top_k?: number
    rerank_top_k?: number
    crop_scope?: string[]
    audit_mode?: boolean
  }
  metric?: EvaluationMetricsBundle
  case_results?: EvaluationCaseResult[]
}

export interface StartEvaluationRequest {
  dataset_id: string
  knowledge_base_id: string
  chat_id: string
  rerank_id?: string
  version_tag?: string
  dataset_format?: BenchDatasetFormat | string
  crop_scope?: string[]
  audit_mode?: boolean
}

export interface ImportDatasetRequest {
  dataset_id: string
  format: BenchDatasetFormat | string
  payload?: string
  cases?: Array<Record<string, any>>
}

export interface EvaluationCaseDiff {
  case_id: string
  question: string
  base_verification_status?: string
  target_verification_status?: string
  base_numeric_accurate?: boolean
  target_numeric_accurate?: boolean
  base_abstained?: boolean
  target_abstained?: boolean
  latency_delta_ms?: number
  regressed: boolean
  improved: boolean
}

export interface EvaluationComparisonResult {
  base_run_id: string
  target_run_id: string
  base_version_tag?: string
  target_version_tag?: string
  dataset_id?: string
  base_metrics?: EvaluationMetricsBundle
  target_metrics?: EvaluationMetricsBundle
  agronomy_delta?: Record<string, number>
  retrieval_delta?: Record<string, number>
  regressed_case_count: number
  improved_case_count: number
  case_diffs?: EvaluationCaseDiff[]
}

export function startEvaluationRun(
  payload: StartEvaluationRequest,
): Promise<{ success: boolean; data: EvaluationDetail }> {
  return post('/api/v1/evaluation', payload)
}

export function getEvaluationDetail(
  taskId: string,
): Promise<{ success: boolean; data: EvaluationDetail }> {
  return get(`/api/v1/evaluation?task_id=${encodeURIComponent(taskId)}`)
}

export function listEvaluationRuns(
  datasetId = '',
): Promise<{ success: boolean; data: EvaluationDetail[] | EvaluationTaskSummary[] }> {
  const qs = datasetId ? `?dataset_id=${encodeURIComponent(datasetId)}` : ''
  return get(`/api/v1/evaluation/runs${qs}`)
}

export function compareEvaluationRuns(
  baseRunId: string,
  targetRunId: string,
): Promise<{ success: boolean; data: EvaluationComparisonResult }> {
  return post('/api/v1/evaluation/runs/compare', {
    base_run_id: baseRunId,
    target_run_id: targetRunId,
  })
}

export function importEvaluationDataset(
  payload: ImportDatasetRequest,
): Promise<{ success: boolean; data: any }> {
  return post('/api/v1/evaluation/datasets/import', payload)
}

export type BookDistillOCRMode = 'auto' | 'rapidocr' | 'paddleocr' | 'mineru' | 'vision' | 'off'

export interface BookDistillPageRoutingStats {
  source_format?: string
  ocr_mode?: string
  inspector_engine?: string
  ocr_engine?: string
  start_page?: number
  end_page?: number
  native_text_pages: number
  local_ocr_pages: number
  mineru_pages: number
  paddle_vl_pages: number
  vlm_pages: number
  empty_pages: number
  elapsed_ms?: number
}

export interface BookDistillRunningUnderstanding {
  text: string
  through_page?: number
  compression_count?: number
}

export interface BookDistillRequest {
  book_id: string
  book_title: string
  crop_domain: string
  pages?: string[]
  knowledge_id?: string
  ocr_mode?: BookDistillOCRMode
  start_page?: number
  max_pages?: number
  source_format?: string
  reset?: boolean
  stop_after_page?: number
}

export interface BookDistillChapterOutline {
  title: string
  start_page?: number
  end_page?: number
  summary?: string
}

export interface BookDistillWikiDraft {
  slug: string
  title: string
  content: string
}

export interface BookDistillResult {
  book_id: string
  book_title: string
  crop_domain: string
  content_sha256: string
  total_pages: number
  processed_pages: number
  resumed_from_page: number
  running_understanding: string | BookDistillRunningUnderstanding
  source_format?: string
  ocr_mode?: string
  page_routing_stats?: BookDistillPageRoutingStats
  chapter_outlines?: BookDistillChapterOutline[]
  wiki_draft_pages?: BookDistillWikiDraft[]
  run_page_llm_calls?: number
  run_compression_llm_calls?: number
  total_page_llm_calls?: number
  total_compression_llm_calls?: number
  checkpoint_path?: string
}

export interface BookDistillCheckpointState {
  tenant_id: number
  book_id: string
  book_title: string
  crop_domain: string
  content_sha256: string
  total_pages: number
  last_completed_page: number
  running_understanding: string | BookDistillRunningUnderstanding
  source_format?: string
  ocr_mode?: string
  page_routing_stats?: BookDistillPageRoutingStats
  notes_since_compress?: number
  page_llm_calls?: number
  compression_llm_calls?: number
  updated_at?: string
}

export function runBookDistill(
  payload: BookDistillRequest,
): Promise<{ success: boolean; data: BookDistillResult }> {
  // Never pass checkpoint_dir (rejected with HTTP 400 by backend security guard).
  return post('/api/v1/cropcanon/book-distill', payload, { timeout: 0 })
}

export function runBookDistillUpload(
  formData: FormData,
): Promise<{ success: boolean; data: BookDistillResult }> {
  // Never pass checkpoint_dir (rejected with HTTP 400 by backend security guard).
  // Override instance default application/json Content-Type so Axios emits multipart/form-data with boundary.
  if (typeof formData?.delete === 'function') {
    formData.delete('checkpoint_dir')
    formData.delete('checkpointDir')
  }
  return post('/api/v1/cropcanon/book-distill/upload', formData, {
    timeout: 0,
    headers: {
      'Content-Type': 'multipart/form-data',
    },
  })
}

export function getBookDistillStatus(
  bookId: string,
): Promise<{ success: boolean; data: BookDistillCheckpointState }> {
  return get(`/api/v1/cropcanon/book-distill/${encodeURIComponent(bookId)}/status`)
}
