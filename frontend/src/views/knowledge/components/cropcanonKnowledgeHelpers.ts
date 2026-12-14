// Pure domain helpers for CropCanon Slices U3 & U4 (zero network/store side effects,
// safe for Node tsx unit tests and vueFixture component evaluation).
import { isKnowledgeParseInFlight } from '../wikiStatusRefresh'

export type CropDomainItem = {
  slug: string
  labelZh: string
  labelEn: string
  scientificName: string
}

export const CROPCANON_DOMAINS: readonly CropDomainItem[] = [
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

export type PageClassKey = 'TEXT' | 'TABLE' | 'GRAPHIC' | 'SCAN' | 'GARBLED'

export interface PageClassSegment {
  key: PageClassKey
  labelZh: string
  count: number
  percent: number
  colorVar: string
}

export const PAGE_CLASS_ORDER: readonly {
  key: PageClassKey
  labelZh: string
  colorVar: string
}[] = [
  { key: 'TEXT', labelZh: '正文页', colorVar: 'var(--td-brand-color)' },
  { key: 'TABLE', labelZh: '表格页', colorVar: 'var(--app-accent-teal)' },
  { key: 'GRAPHIC', labelZh: '图版页', colorVar: 'var(--cc-ochre-ink)' },
  { key: 'SCAN', labelZh: '扫描页', colorVar: 'var(--cc-ink-3)' },
  { key: 'GARBLED', labelZh: '乱码页', colorVar: 'var(--cc-terracotta)' },
] as const

const RISK_REASON_LABELS_ZH: Record<string, string> = {
  garbled_pua_span: '检测到私用区（PUA）乱码字符段',
  ocr_degraded_page: '扫描页 OCR 识别置信度偏低',
  low_parse_quality: '整体解析质量评分低于安全入库线',
  low_quality_score: '整体解析质量评分低于安全入库线',
  suspect_formula_loss: '数学或农艺公式上下标结构退化',
  omml_degraded: 'Word 公式对象（OMML）转换受损',
  symbol_font_unmapped: '特殊符号字体（Symbol）字符映射缺失',
  table_structure_broken: '多栏或跨页农学试验表格结构残缺',
  empty_or_cover_only: '疑似仅含期刊封面或空白短页',
  garbled_ratio_high: '异常乱码版面占比超标',
  missing_text_layer: '缺失原生文本层且未完成视觉补全',
  scanned_without_ocr: '纯扫描图像页缺少可靠文本提取',
}

export function formatRiskReasonZh(rawReason: string): string {
  const key = String(rawReason || '').trim()
  if (!key) return ''
  const lower = key.toLowerCase()
  if (RISK_REASON_LABELS_ZH[lower]) {
    return RISK_REASON_LABELS_ZH[lower]
  }
  // If already Chinese, preserve cleanly
  if (/[\u4e00-\u9fff]/.test(key)) {
    return key
  }
  if (lower.includes('garbled') || lower.includes('pua')) {
    return '版面存在字符编码异常或乱码片段'
  }
  if (lower.includes('ocr') || lower.includes('scan')) {
    return '扫描图像页文字识别清晰度不足'
  }
  if (lower.includes('table')) {
    return '试验数据表格行列结构待人工复核'
  }
  if (lower.includes('formula') || lower.includes('math')) {
    return '公式与计量单位符号待人工核对'
  }
  return '版面解析置信度偏低，建议对照原件复核'
}

export function formatQualityPercent(score: number | null | undefined): string {
  if (score === null || score === undefined || !Number.isFinite(score)) return ''
  const pct = score <= 1 && score >= 0 ? Math.round(score * 100) : Math.round(score)
  const clamped = Math.max(0, Math.min(100, pct))
  return `${clamped}%`
}

export function buildPageClassDistribution(counts: Record<PageClassKey, number>): {
  totalPages: number
  segments: PageClassSegment[]
  hoverTitle: string
} {
  const totalPages = PAGE_CLASS_ORDER.reduce((sum, item) => sum + (counts[item.key] || 0), 0)
  if (totalPages <= 0) {
    return { totalPages: 0, segments: [], hoverTitle: '' }
  }
  const segments: PageClassSegment[] = PAGE_CLASS_ORDER.filter((item) => (counts[item.key] || 0) > 0).map(
    (item) => {
      const count = counts[item.key] || 0
      return {
        key: item.key,
        labelZh: item.labelZh,
        count,
        percent: Number(((count / totalPages) * 100).toFixed(2)),
        colorVar: item.colorVar,
      }
    },
  )
  const parts = segments.map((seg) => `${seg.labelZh} ${seg.count} 页`)
  return {
    totalPages,
    segments,
    hoverTitle: `版面五分类（共 ${totalPages} 页）：${parts.join(' · ')}`,
  }
}

export function resolveCropLabelZh(rawCrop: string): string {
  const trimmed = String(rawCrop || '').trim()
  if (!trimmed) return ''
  const lower = trimmed.toLowerCase()
  const found = CROPCANON_DOMAINS.find(
    (item) =>
      item.slug === lower ||
      item.labelZh === trimmed ||
      item.labelEn.toLowerCase() === lower ||
      item.scientificName.toLowerCase() === lower,
  )
  return found ? found.labelZh : trimmed
}

const SUPERSEDED_STATUS_SET = new Set([
  'superseded',
  'obsolete',
  'deprecated',
  'withdrawn',
  'abolished',
  '废止',
  '已废止',
  '旧版',
  '已替代',
])

export function isSupersededVersionStatus(status?: string | null): boolean {
  const norm = String(status || '').trim().toLowerCase()
  if (!norm) return false
  return SUPERSEDED_STATUS_SET.has(norm)
}

export function formatVersionStatusZh(status?: string | null, year?: string | null): string {
  if (!isSupersededVersionStatus(status)) return ''
  const yr = String(year || '').trim()
  return yr ? `旧版/已废止 · ${yr}` : '旧版/已废止'
}

function parseRawObject(raw: unknown): Record<string, any> {
  if (!raw) return {}
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw)
      return parsed && typeof parsed === 'object' ? parsed : {}
    } catch {
      return {}
    }
  }
  return typeof raw === 'object' ? (raw as Record<string, any>) : {}
}

export function inferKbCropSlugs(kb: Record<string, any> | null | undefined): string[] {
  if (!kb) return []
  const meta = parseRawObject(kb.metadata)
  const haystack = [
    kb.name,
    kb.description,
    kb.crop,
    kb.crop_domain,
    meta.crop,
    meta.crop_domain,
    Array.isArray(meta.crop_scope) ? meta.crop_scope.join(' ') : meta.crop_scope,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()

  if (!haystack) return []
  const matched: string[] = []
  for (const domain of CROPCANON_DOMAINS) {
    if (
      haystack.includes(domain.labelZh.toLowerCase()) ||
      haystack.includes(domain.slug.toLowerCase()) ||
      haystack.includes(domain.labelEn.toLowerCase()) ||
      haystack.includes(domain.scientificName.toLowerCase())
    ) {
      matched.push(domain.slug)
    }
  }
  return matched
}

export function matchKbCropDomain(kb: Record<string, any> | null | undefined, cropSlug: string): boolean {
  if (!cropSlug) return true
  return inferKbCropSlugs(kb).includes(cropSlug)
}

export function extractDocumentCropSlug(item: Record<string, any> | null | undefined): string {
  if (!item) return ''
  const meta = parseRawObject(item.metadata)
  const candidates = [
    item.crop,
    item.crop_domain,
    meta.crop,
    meta.crop_domain,
    Array.isArray(meta.crop_scope) ? meta.crop_scope[0] : meta.crop_scope,
  ]
  for (const cand of candidates) {
    const clean = String(cand || '').trim().toLowerCase()
    if (!clean) continue
    const found = CROPCANON_DOMAINS.find(
      (d) =>
        d.slug === clean ||
        d.labelZh.toLowerCase() === clean ||
        d.labelEn.toLowerCase() === clean ||
        d.scientificName.toLowerCase() === clean,
    )
    if (found) return found.slug
  }
  return ''
}

export function matchDocumentCropDomain(item: Record<string, any> | null | undefined, cropSlug: string): boolean {
  if (!cropSlug || !item) return !cropSlug
  const explicit = extractDocumentCropSlug(item)
  if (explicit) return explicit === cropSlug
  return inferKbCropSlugs({
    name: item.file_name || item.display_name || item.title || '',
    description: item.description || '',
    metadata: item.metadata,
  }).includes(cropSlug)
}

export function isDocumentSuperseded(item: Record<string, any> | null | undefined): boolean {
  if (!item) return false
  const meta = parseRawObject(item.metadata)
  return isSupersededVersionStatus(meta.version_status ?? item.version_status)
}

function hasRiskReasons(raw: unknown): boolean {
  if (Array.isArray(raw)) return raw.some((reason) => typeof reason === 'string' && reason.trim())
  if (typeof raw !== 'string' || !raw.trim()) return false
  // Legacy parsers also emit Python-style lists, not just JSON.
  return raw.replace(/[\s\[\]',"]/g, '').length > 0
}

function quarantined(meta: Record<string, any>, tags: unknown): boolean {
  const flag = String(meta.parse_risk ?? '').trim().toLowerCase()
  if (['true', 'yes', '1'].includes(flag)) return true
  if (!flag && hasRiskReasons(meta.risk_reasons)) return true
  if (String(meta.quarantine_tag_id ?? '').trim().toLowerCase() === 'parse_risk') return true
  return Array.isArray(tags) && tags.some((tag) => {
    const id = String(tag?.id ?? '').trim().toLowerCase()
    const name = String(tag?.name ?? '').trim().toLowerCase()
    return id === 'parse_risk' || name === 'parse_risk' || name === '隔离复核'
  })
}

export function documentRiskMetadata(item: Record<string, any>): Record<string, any> {
  const meta = parseRawObject(item.metadata)
  return { ...meta, parse_risk: quarantined(meta, item.tags) }
}

export function isDocumentQuarantined(item: Record<string, any> | null | undefined): boolean {
  return !!item && quarantined(parseRawObject(item.metadata), item.tags)
}

export function isDocumentUsable(item: Record<string, any>): boolean {
  if (item.parse_status !== 'completed' || item.enable_status !== 'enabled') {
    return false
  }
  const meta = parseRawObject(item.metadata)
  return !quarantined(meta, item.tags) && !isSupersededVersionStatus(meta.version_status ?? item.version_status)
}

export type DocumentRiskFilterTab = 'all' | 'clean' | 'quarantined' | 'failed' | 'processing'
export type DocumentVersionFilterTab = 'all' | 'current' | 'superseded'

// Parse progress and quarantine are independent: a failed retry can retain risk metadata.
export function matchesDocumentRiskTab(item: Record<string, any>, tab: DocumentRiskFilterTab): boolean {
  switch (tab) {
    case 'clean': return isDocumentUsable(item)
    case 'quarantined': return isDocumentQuarantined(item)
    case 'failed': return item.parse_status === 'failed'
    case 'processing': return isKnowledgeParseInFlight(item.parse_status)
    case 'all': return true
  }
}

export function filterDocumentsByRiskTab<T extends Record<string, any>>(
  items: readonly T[],
  tab: DocumentRiskFilterTab,
): T[] {
  return items.filter((item) => matchesDocumentRiskTab(item, tab))
}

export function filterDocumentsByAuditFilters<T extends Record<string, any>>(
  items: readonly T[],
  filters: {
    riskTab?: DocumentRiskFilterTab
    versionTab?: DocumentVersionFilterTab
    cropSlug?: string
  },
): T[] {
  const { riskTab = 'all', versionTab = 'all', cropSlug = '' } = filters
  return items.filter((item) => {
    if (!matchesDocumentRiskTab(item, riskTab)) return false
    if (versionTab === 'current' && isDocumentSuperseded(item)) return false
    if (versionTab === 'superseded' && !isDocumentSuperseded(item)) return false
    if (cropSlug && !matchDocumentCropDomain(item, cropSlug)) return false
    return true
  })
}

export function readCropCanonAuditMode(): boolean {
  try {
    if (typeof localStorage === 'undefined') return false
    const raw = localStorage.getItem('cropcanon_research_controls_v1')
    if (!raw) return false
    const parsed = JSON.parse(raw)
    return parsed?.auditMode === true
  } catch {
    return false
  }
}

export interface AcademicAccessBadge {
  key: string
  labelZh: string
  tone: 'oa' | 'inst' | 'verified' | 'rejected'
  title: string
}

export function parseAcademicAccessMeta(rawMeta: unknown): {
  accessBadge: AcademicAccessBadge | null
  pdfVerificationBadge: AcademicAccessBadge | null
} {
  const meta = parseRawObject(rawMeta)
  const accessStatus = String(meta.access_status || '').trim().toLowerCase()
  const pdfVerifyStatus = String(meta.pdf_verification_status || '').trim().toLowerCase()

  let accessBadge: AcademicAccessBadge | null = null
  if (accessStatus === 'open_access') {
    accessBadge = {
      key: 'open_access',
      labelZh: '开放获取全文',
      tone: 'oa',
      title: '具备合规开放获取许可并已收录可用全文',
    }
  } else if (accessStatus === 'needs_institution') {
    accessBadge = {
      key: 'needs_institution',
      labelZh: '需机构订阅 · 仅存摘要',
      tone: 'inst',
      title: '原文受机构订阅保护或 OA 全文下载未通过校验，已安全保留题录与摘要',
    }
  }

  let pdfVerificationBadge: AcademicAccessBadge | null = null
  if (pdfVerifyStatus === 'verified') {
    pdfVerificationBadge = {
      key: 'verified',
      labelZh: 'PDF 已核验',
      tone: 'verified',
      title: '已通过 %PDF- 文件头与文献标题一致性核验',
    }
  } else if (pdfVerifyStatus === 'rejected_not_pdf') {
    pdfVerificationBadge = {
      key: 'rejected_not_pdf',
      labelZh: '假 PDF 已拦截',
      tone: 'rejected',
      title: '远端返回非标准 PDF 负载（如 HTML 登录拦截页），已自动剔除正文字节',
    }
  } else if (pdfVerifyStatus === 'rejected_title_mismatch') {
    pdfVerificationBadge = {
      key: 'rejected_title_mismatch',
      labelZh: 'PDF 标题不匹配',
      tone: 'rejected',
      title: '下载文件内部标题与学术题录不一致，已降级保留题录摘要',
    }
  }

  return { accessBadge, pdfVerificationBadge }
}

export type PreflightDiagnosticCode =
  | 'ERR_CNKI_CAJ_UNSUPPORTED'
  | 'ERR_PDF_INVALID_MAGIC'
  | 'ERR_PDF_TRUNCATED_EOF'
  | 'ERR_PDF_SUSPECT_COVER_OR_EMPTY'

export interface PreflightDiagnosticGuide {
  code: PreflightDiagnosticCode
  badge: string
  title: string
  cause: string
  action: string
}

export const PREFLIGHT_DIAGNOSTIC_GUIDES: Record<PreflightDiagnosticCode, PreflightDiagnosticGuide> = {
  ERR_CNKI_CAJ_UNSUPPORTED: {
    code: 'ERR_CNKI_CAJ_UNSUPPORTED',
    badge: '知网格式预检拦截',
    title: '检测到知网 CAJ / KDH / NH / TEB 专有封装文件',
    cause: '入库预检识别到中国知网专有容器文件头，不支持直接提取双栏版面与农学表格。',
    action: '请先使用知网官方 CAJViewer「导出/打印为标准 PDF」或开源工具 caj2pdf 转为原生 PDF 后再入库。',
  },
  ERR_PDF_INVALID_MAGIC: {
    code: 'ERR_PDF_INVALID_MAGIC',
    badge: '假 PDF 魔数拦截',
    title: '文件缺失标准 PDF 头部（疑似网页登录页或付费墙）',
    cause: '文件起始字节不含 %PDF- 标识，通常因机构订阅跳转将 HTML 登录拦截页保存为了 .pdf 文件。',
    action: '请用阅读器核验本地文件能否正常打开，并通过合规开放获取（OA）或机构授权渠道重新下载真实 PDF。',
  },
  ERR_PDF_TRUNCATED_EOF: {
    code: 'ERR_PDF_TRUNCATED_EOF',
    badge: '损坏文件预检拦截',
    title: 'PDF 文件尾部截断（缺失结束标记）',
    cause: '文件末尾未检测到完整 %%EOF 索引尾标，常见于网络下载中断或转存写入不完整。',
    action: '请重新下载完整文献文件，或在本地 PDF 阅读器中执行「另存为」修复交叉引用表后重新上传。',
  },
  ERR_PDF_SUSPECT_COVER_OR_EMPTY: {
    code: 'ERR_PDF_SUSPECT_COVER_OR_EMPTY',
    badge: '空页与封面预警',
    title: '文件体积过小或疑似仅含单页封面摘要',
    cause: '预检发现有效字节数低于安全阈值或页数不大于 1 页，疑似出版社试读扉页或空白扫描件。',
    action: '请确认文件是否包含完整试验数据与正文页；若确为短篇农技简报，可改用手工新建文档入库。',
  },
}

export function extractItemPreflightMessage(item: Record<string, any> | null | undefined): string {
  if (!item) return ''
  const meta = parseRawObject(item.metadata)
  const candidates = [item.error_message, meta.preflight_error, meta.error_code, item.parse_status === 'failed' ? item.description : '']
  for (const c of candidates) {
    const s = String(c || '').trim()
    if (s) return s
  }
  return ''
}

// ----------------------------------------------------------------------------
// M5 — Directed Agronomic Graph Ontology Labels & Layout Helpers
// ----------------------------------------------------------------------------

export interface OntologyNodeStyle {
  type: string
  labelZh: string
  bgVar: string
  inkVar: string
  strokeVar: string
}

export const AGRONOMIC_NODE_STYLES: Record<string, OntologyNodeStyle> = {
  Crop: {
    type: 'Crop',
    labelZh: '作物物种',
    bgVar: 'var(--td-brand-color)',
    inkVar: 'var(--cc-on-brand)',
    strokeVar: 'var(--td-brand-color)',
  },
  Cultivar: {
    type: 'Cultivar',
    labelZh: '优良品种',
    bgVar: 'var(--cc-sage-pill)',
    inkVar: 'var(--cc-sage-ink)',
    strokeVar: 'var(--td-brand-color)',
  },
  PathogenPest: {
    type: 'PathogenPest',
    labelZh: '病虫草害',
    bgVar: 'var(--cc-terracotta-pill)',
    inkVar: 'var(--cc-terracotta-ink)',
    strokeVar: 'var(--cc-terracotta)',
  },
  GeneQTL: {
    type: 'GeneQTL',
    labelZh: '基因/QTL',
    bgVar: 'color-mix(in srgb, var(--app-accent-purple) 15%, var(--cc-card-bg))',
    inkVar: 'var(--app-accent-purple)',
    strokeVar: 'var(--app-accent-purple)',
  },
  Trait: {
    type: 'Trait',
    labelZh: '农艺性状',
    bgVar: 'color-mix(in srgb, var(--app-accent-teal) 15%, var(--cc-card-bg))',
    inkVar: 'var(--app-accent-teal)',
    strokeVar: 'var(--app-accent-teal)',
  },
  AgronomyPractice: {
    type: 'AgronomyPractice',
    labelZh: '栽培农艺',
    bgVar: 'var(--cc-ochre-pill)',
    inkVar: 'var(--cc-ochre-ink)',
    strokeVar: 'var(--cc-ochre-ink)',
  },
  RegionPolicy: {
    type: 'RegionPolicy',
    labelZh: '产区与规程',
    bgVar: 'var(--cc-well-bg)',
    inkVar: 'var(--cc-ink-2)',
    strokeVar: 'var(--cc-ink-3)',
  },
}

export function getAgronomicNodeStyle(nodeType?: string): OntologyNodeStyle {
  const key = String(nodeType || '').trim()
  return (
    AGRONOMIC_NODE_STYLES[key] || {
      type: key || 'Entity',
      labelZh: '农学实体',
      bgVar: 'var(--cc-sage-well)',
      inkVar: 'var(--cc-ink-1)',
      strokeVar: 'var(--cc-hairline-strong)',
    }
  )
}

export const AGRONOMIC_EDGE_LABELS_ZH: Record<string, string> = {
  HAS_TRAIT: '具备性状',
  CONFERS_RESISTANCE_TO: '赋予抗性',
  AFFECTS_CROP: '侵染作物',
  APPLIED_TO: '施用于',
  REGULATED_IN: '适栽产区',
  ASSOCIATED_WITH_GENE: '关联基因座',
}

export interface OntologyEdgeStyle {
  type: string
  labelZh: string
  colorVar: string
  markerKey: string
}

export const AGRONOMIC_EDGE_STYLES: Record<string, OntologyEdgeStyle> = {
  HAS_TRAIT: {
    type: 'HAS_TRAIT',
    labelZh: '具备性状',
    colorVar: 'var(--td-brand-color)',
    markerKey: 'moss',
  },
  CONFERS_RESISTANCE_TO: {
    type: 'CONFERS_RESISTANCE_TO',
    labelZh: '赋予抗性',
    colorVar: 'var(--cc-terracotta)',
    markerKey: 'terracotta',
  },
  AFFECTS_CROP: {
    type: 'AFFECTS_CROP',
    labelZh: '侵染作物',
    colorVar: 'var(--cc-ochre-ink)',
    markerKey: 'ochre',
  },
  APPLIED_TO: {
    type: 'APPLIED_TO',
    labelZh: '施用于',
    colorVar: 'var(--app-accent-teal)',
    markerKey: 'teal',
  },
  REGULATED_IN: {
    type: 'REGULATED_IN',
    labelZh: '适栽产区',
    colorVar: 'var(--cc-ink-2)',
    markerKey: 'slate',
  },
  ASSOCIATED_WITH_GENE: {
    type: 'ASSOCIATED_WITH_GENE',
    labelZh: '关联基因座',
    colorVar: 'var(--app-accent-purple)',
    markerKey: 'purple',
  },
}

export function getAgronomicEdgeStyle(edgeType?: string): OntologyEdgeStyle {
  const key = String(edgeType || '').trim().toUpperCase()
  return (
    AGRONOMIC_EDGE_STYLES[key] || {
      type: key || 'RELATES_TO',
      labelZh: '农学关联',
      colorVar: 'var(--cc-ink-3)',
      markerKey: 'default',
    }
  )
}

export function formatAgronomicEdgeZh(edgeType?: string): string {
  const key = String(edgeType || '').trim().toUpperCase()
  return AGRONOMIC_EDGE_LABELS_ZH[key] || '农学关联'
}

export function formatTruncationReasonZh(reason: string): string {
  const r = String(reason || '').trim()
  if (!r) return ''
  if (/[\u4e00-\u9fff]/.test(r)) return r
  const lower = r.toLowerCase()
  if (lower.includes('node')) return '图谱节点数达到单次分析安全上限，已截取核心高连接度实体'
  if (lower.includes('edge')) return '有向关系边数达到单次分析安全上限，已优先保留高权重关系'
  if (lower.includes('passage') || lower.includes('chunk')) return '候选文献段落数达到上限，已按相关性截断参与重排的段落'
  return '知识库规模较大，当前视图展示高优先级子图快照'
}

export interface PositionedGraphNode {
  id: string
  title: string
  type: string
  description?: string
  x: number
  y: number
  pillWidth: number
  style: OntologyNodeStyle
}

export interface PositionedGraphEdge {
  key: string
  sourceId: string
  targetId: string
  type: string
  labelZh: string
  colorVar: string
  markerKey: string
  pathD: string
  labelX: number
  labelY: number
  weight: number
}

export function computeBotanicalGraphLayout(
  rawNodes: ReadonlyArray<{ id: string; title: string; type: string; description?: string }>,
  rawEdges: ReadonlyArray<{ id?: string; source: string; target: string; type: string; weight?: number; strength?: number }>,
  width = 760,
  height = 420,
): { nodes: PositionedGraphNode[]; edges: PositionedGraphEdge[] } {
  if (!rawNodes.length) return { nodes: [], edges: [] }

  const cx = width / 2
  const cy = height / 2
  const rx = Math.max(160, width * 0.36)
  const ry = Math.max(110, height * 0.34)

  // Group central cultivars/crops smoothly while distributing peripheral nodes on an organic ellipse
  const central = rawNodes.filter((n) => n.type === 'Crop' || n.type === 'Cultivar')
  const outer = rawNodes.filter((n) => n.type !== 'Crop' && n.type !== 'Cultivar')

  const estimatePillWidth = (title: string) => {
    let units = 0
    for (const ch of String(title || '')) {
      units += /[\u4e00-\u9fff]/.test(ch) ? 14 : 8.5
    }
    return Math.max(88, Math.min(184, Math.round(units + 36)))
  }

  const positioned: PositionedGraphNode[] = []

  if (central.length > 0 && outer.length > 0) {
    central.forEach((node, idx) => {
      const spread = central.length === 1 ? 0 : (idx - (central.length - 1) / 2) * 86
      const x = Math.max(96, Math.min(width - 96, cx + (central.length <= 2 ? spread * 0.45 : Math.cos((idx / central.length) * Math.PI * 2) * 74)))
      const y = Math.max(54, Math.min(height - 54, cy + (central.length <= 2 ? spread * 0.65 : Math.sin((idx / central.length) * Math.PI * 2) * 58)))
      positioned.push({
        ...node,
        x,
        y,
        pillWidth: estimatePillWidth(node.title),
        style: getAgronomicNodeStyle(node.type),
      })
    })
    outer.forEach((node, idx) => {
      const angle = -Math.PI / 2 + (idx / outer.length) * Math.PI * 2
      const wobble = idx % 2 === 0 ? 1 : 0.88
      const x = Math.max(96, Math.min(width - 96, cx + Math.cos(angle) * rx * wobble))
      const y = Math.max(48, Math.min(height - 48, cy + Math.sin(angle) * ry * wobble))
      positioned.push({
        ...node,
        x,
        y,
        pillWidth: estimatePillWidth(node.title),
        style: getAgronomicNodeStyle(node.type),
      })
    })
  } else {
    rawNodes.forEach((node, idx) => {
      if (rawNodes.length === 1) {
        positioned.push({
          ...node,
          x: cx,
          y: cy,
          pillWidth: estimatePillWidth(node.title),
          style: getAgronomicNodeStyle(node.type),
        })
        return
      }
      const angle = -Math.PI / 2 + (idx / rawNodes.length) * Math.PI * 2
      const x = Math.max(96, Math.min(width - 96, cx + Math.cos(angle) * rx))
      const y = Math.max(48, Math.min(height - 48, cy + Math.sin(angle) * ry))
      positioned.push({
        ...node,
        x,
        y,
        pillWidth: estimatePillWidth(node.title),
        style: getAgronomicNodeStyle(node.type),
      })
    })
  }

  // Resolve endpoints by either node.id or node.title (contract §5.2 allows edges to reference title or id)
  const byKey = new Map<string, PositionedGraphNode>()
  for (const n of positioned) {
    byKey.set(n.id, n)
    byKey.set(n.title, n)
  }

  const pairCounts = new Map<string, number>()
  const edges: PositionedGraphEdge[] = []
  rawEdges.forEach((edge, idx) => {
    const src = byKey.get(edge.source)
    const dst = byKey.get(edge.target)
    if (!src || !dst || src.id === dst.id) return

    const pairKey = [src.id, dst.id].sort().join('::')
    const seen = pairCounts.get(pairKey) || 0
    pairCounts.set(pairKey, seen + 1)

    const dx = dst.x - src.x
    const dy = dst.y - src.y
    const dist = Math.hypot(dx, dy) || 1
    const ux = dx / dist
    const uy = dy / dist

    // Trim endpoints slightly outside capsule boundaries so arrowheads land cleanly
    const startPad = Math.min(src.pillWidth * 0.42, 54)
    const endPad = Math.min(dst.pillWidth * 0.44, 58)
    const sx = src.x + ux * startPad
    const sy = src.y + uy * 18
    const tx = dst.x - ux * endPad
    const ty = dst.y - uy * 18

    const curveSign = seen % 2 === 0 ? 1 : -1
    const curveMag = 22 + seen * 16
    const nx = -uy * curveMag * curveSign
    const ny = ux * curveMag * curveSign
    const cxCtrl = (sx + tx) / 2 + nx
    const cyCtrl = (sy + ty) / 2 + ny

    // Quadratic bezier midpoint at t = 0.5
    const labelX = 0.25 * sx + 0.5 * cxCtrl + 0.25 * tx
    const labelY = 0.25 * sy + 0.5 * cyCtrl + 0.25 * ty

    const edgeStyle = getAgronomicEdgeStyle(edge.type)

    edges.push({
      key: edge.id || `${src.id}->${dst.id}#${idx}`,
      sourceId: src.id,
      targetId: dst.id,
      type: edge.type,
      labelZh: edgeStyle.labelZh,
      colorVar: edgeStyle.colorVar,
      markerKey: edgeStyle.markerKey,
      pathD: `M ${sx.toFixed(1)} ${sy.toFixed(1)} Q ${cxCtrl.toFixed(1)} ${cyCtrl.toFixed(1)} ${tx.toFixed(1)} ${ty.toFixed(1)}`,
      labelX: Number(labelX.toFixed(1)),
      labelY: Number(labelY.toFixed(1)),
      weight: Number(edge.weight ?? edge.strength ?? 1),
    })
  })

  return { nodes: positioned, edges }
}

// ----------------------------------------------------------------------------
// M5 — Wiki Lint Categorization & Labels
// ----------------------------------------------------------------------------

const WIKI_LINT_LABELS_ZH: Record<string, string> = {
  contradiction: '数值与事实矛盾',
  outdated_standard: '农艺标准已废止',
  broken_link: '双链引用断链',
  stale_ref: '文献引用失效',
  missing_cross_ref: '缺少交叉互链',
  orphan_page: '孤立专题词条',
  empty_content: '正文篇幅过短',
  duplicate_slug: '词条标识重复',
}

export function formatWikiLintTypeZh(issueType?: string): string {
  const key = String(issueType || '').trim()
  return WIKI_LINT_LABELS_ZH[key] || '词条健康提醒'
}

export function summarizeWikiLintIssues(issues: ReadonlyArray<{ type?: string }>) {
  let contradictionCount = 0
  let brokenLinkCount = 0
  let orphanOrShortCount = 0

  for (const issue of issues) {
    const t = String(issue?.type || '')
    if (t === 'contradiction' || t === 'outdated_standard') {
      contradictionCount += 1
    } else if (t === 'broken_link' || t === 'stale_ref' || t === 'missing_cross_ref') {
      brokenLinkCount += 1
    } else {
      orphanOrShortCount += 1
    }
  }

  return {
    totalCount: issues.length,
    contradictionCount,
    brokenLinkCount,
    orphanOrShortCount,
  }
}

// ----------------------------------------------------------------------------
// M5 — Compliant Open Academic Connector Config Normalizer
// ----------------------------------------------------------------------------

const ALLOWED_ACADEMIC_PLATFORM_IDS = new Set([
  'openalex',
  'crossref',
  'semantic_scholar',
  'europe_pmc',
  'pubmed',
  'arxiv',
  'openaire',
  'journal_rss',
])

export interface NormalizedAcademicSettings {
  query: string
  platforms: string[]
  unpaywall_email: string
  download_oa_pdf: boolean
  max_results: number
  rss_feed_urls: string[]
}

export function normalizeAcademicSettings(raw?: Record<string, any> | null): NormalizedAcademicSettings {
  const src = raw && typeof raw === 'object' ? raw : {}
  const rawPlatforms = Array.isArray(src.platforms) ? src.platforms : ['openalex', 'crossref']
  const platforms = rawPlatforms
    .map((p) => String(p || '').trim().toLowerCase())
    .filter((p, idx, arr) => ALLOWED_ACADEMIC_PLATFORM_IDS.has(p) && arr.indexOf(p) === idx)

  const rawMax = Number(src.max_results)
  const maxResults = Number.isFinite(rawMax) && rawMax > 0 ? Math.min(100, Math.round(rawMax)) : 25

  const rawFeeds = Array.isArray(src.rss_feed_urls)
    ? src.rss_feed_urls
    : typeof src.rss_feed_urls === 'string'
      ? src.rss_feed_urls.split(/\r?\n/)
      : []
  const rssFeedUrls = rawFeeds.map((u) => String(u || '').trim()).filter(Boolean)

  return {
    query: String(src.query || ''),
    platforms: platforms.length > 0 ? platforms : ['openalex', 'crossref'],
    unpaywall_email: String(src.unpaywall_email || '').trim(),
    download_oa_pdf: src.download_oa_pdf !== false,
    max_results: maxResults,
    rss_feed_urls: rssFeedUrls,
  }
}
