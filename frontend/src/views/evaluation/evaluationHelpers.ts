import type {
  AgronomyMetrics,
  BenchDatasetFormat,
  BookDistillRequest,
  EvaluationComparisonResult,
  EvaluationDetail,
  EvaluationPipelineStage,
  EvaluationTaskSummary,
  ImportDatasetRequest,
} from '../../api/cropcanon'
import { CROPCANON_DOMAINS } from '../knowledge/components/cropcanonKnowledgeHelpers'

/** 后端 http.MaxBytesReader 上限：32 MiB */
export const MAX_EVALUATION_BODY_BYTES = 32 * 1024 * 1024

export interface DatasetFormatOption {
  value: BenchDatasetFormat
  label: string
  badge: string
  description: string
  sampleHint: string
}

export const DATASET_FORMAT_OPTIONS: readonly DatasetFormatOption[] = [
  {
    value: 'SugarcaneLit',
    label: '甘蔗文献基准集',
    badge: '专著与品比',
    description: '聚焦甘蔗种质资源、宿根栽培、蔗糖分与抗病性文献问答核验。',
    sampleHint: '{"id":"SC-01","crop_domain":"sugarcane","question":"ROC22在广西蔗区宿根蔗平均亩产是多少？","answer":"平均亩产为 6.45 吨 [S1]。"}',
  },
  {
    value: 'AgriLit',
    label: '综合农学文献集',
    badge: '多作物检索',
    description: '覆盖水稻、小麦、玉米、大豆等主粮与经济作物的双阶证据核验。',
    sampleHint: '{"id":"AG-01","crop_domain":"rice","question":"再生稻头季收割留桩高度宜控制在多少厘米？","answer":"宜控制在 25–40 厘米 [S1]。"}',
  },
  {
    value: 'CropBridge',
    label: '跨作物迁移评测集',
    badge: '防串味与拒答',
    description: '检验跨作物实体隔离、不可答问题审慎拒答与多跳推理表现。',
    sampleHint: '{"id":"CB-01","crop_domain":"wheat","unanswerable":true,"question":"某未公开品种在盐碱地的千粒重是多少？","answer":""}',
  },
  {
    value: 'Stats',
    label: '农业统计确定性集',
    badge: '统计计算',
    description: '验证分省面积、总产量、进出口与单产对标的确定性 SQL 计算精度。',
    sampleHint: '{"id":"ST-01","crop_domain":"sugarcane","question":"2023年广西甘蔗播种面积和总产量分别是多少？","answer":"播种面积 747.0 千公顷，总产量 6480.0 万吨。"}',
  },
] as const

const STAGE_LABELS_ZH: Record<string, string> = {
  domain_route: '作物域路由',
  crop_domain_route: '作物域路由',
  query_expansion: '农学术语扩展',
  multihop_sag2: '多跳子图检索',
  chunk_search: '混合证据召回',
  dpp_diversity: '多样性重排',
  chunk_rerank: '语义精排',
  data_analysis: '统计确定性计算',
  evidence_gate: '前置证据门控',
  chat_completion: '受控生成',
  answer_verify: '双阶幻觉核验',
}

const CONFLICT_LABELS_ZH: Record<string, string> = {
  quote_mismatch: '引文原文不匹配',
  numeric_mismatch: '数值偏差超限',
  magnitude_error: '数量级或单位错误',
  anchor_mismatch: '实体锚点偏移',
  negation_flip: '肯定/否定极性反转',
  undisclosed_as_zero: '未披露值误作零值',
  missing_evidence: '缺少直接支撑证据',
  lettucedetect_span: '跨度幻觉风险片段',
}

const utf8Encoder = new TextEncoder()

export function measureUtf8Bytes(input: string): number {
  return utf8Encoder.encode(String(input ?? '')).byteLength
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${Math.round(bytes)} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`
}

export interface ByteBudgetCheck {
  ok: boolean
  byteLength: number
  limitBytes: number
  formattedSize: string
  message: string
}

export function validatePayloadByteBudget(
  payload: string,
  maxBytes: number = MAX_EVALUATION_BODY_BYTES,
): ByteBudgetCheck {
  const byteLength = measureUtf8Bytes(payload)
  const formattedSize = formatByteSize(byteLength)
  if (byteLength > maxBytes) {
    return {
      ok: false,
      byteLength,
      limitBytes: maxBytes,
      formattedSize,
      message: `请求体积为 ${formattedSize}，超出 32 MiB 安全上限，请拆分后分批提交。`,
    }
  }
  return {
    ok: true,
    byteLength,
    limitBytes: maxBytes,
    formattedSize,
    message: `当前体积 ${formattedSize} / 32.00 MiB`,
  }
}

export interface ParsedDatasetValidation {
  ok: boolean
  error?: string
  byteLength: number
  estimatedCount: number
  request?: ImportDatasetRequest
}

export function parseAndValidateDatasetInput(
  rawText: string,
  datasetId: string,
  format: BenchDatasetFormat,
  maxBytes: number = MAX_EVALUATION_BODY_BYTES,
): ParsedDatasetValidation {
  const cleanId = String(datasetId || '').trim()
  if (!cleanId) {
    return { ok: false, error: '请填写数据集标识（如 sugarcane-bench-v1）。', byteLength: 0, estimatedCount: 0 }
  }
  if (!/^[A-Za-z0-9._-]+$/.test(cleanId)) {
    return {
      ok: false,
      error: '数据集标识仅支持字母、数字、连字符、下划线与点号。',
      byteLength: 0,
      estimatedCount: 0,
    }
  }

  const trimmed = String(rawText || '').trim()
  if (!trimmed) {
    return { ok: false, error: '请粘贴或上传 JSON / JSONL 格式的农学评测样本。', byteLength: 0, estimatedCount: 0 }
  }

  const rawCheck = validatePayloadByteBudget(trimmed, maxBytes)
  if (!rawCheck.ok) {
    return { ok: false, error: rawCheck.message, byteLength: rawCheck.byteLength, estimatedCount: 0 }
  }

  let estimatedCount = 0
  if (trimmed.startsWith('[') || trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed)
      if (Array.isArray(parsed)) {
        if (parsed.length === 0) {
          return { ok: false, error: 'JSON 样本数组不能为空。', byteLength: rawCheck.byteLength, estimatedCount: 0 }
        }
        estimatedCount = parsed.length
      } else if (parsed && typeof parsed === 'object') {
        const maybeList =
          (parsed as Record<string, unknown>).cases ??
          (parsed as Record<string, unknown>).items ??
          (parsed as Record<string, unknown>).data
        if (Array.isArray(maybeList)) {
          if (maybeList.length === 0) {
            return { ok: false, error: '数据集样本列表不能为空。', byteLength: rawCheck.byteLength, estimatedCount: 0 }
          }
          estimatedCount = maybeList.length
        } else {
          // 可能是单行 JSONL（恰好以 { 开头）或单条对象
          estimatedCount = 1
        }
      }
    } catch {
      // 回退按 JSONL 逐行解析
      const lines = trimmed
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean)
      for (let i = 0; i < lines.length; i += 1) {
        try {
          const row = JSON.parse(lines[i])
          if (!row || typeof row !== 'object' || Array.isArray(row)) {
            return {
              ok: false,
              error: `第 ${i + 1} 行需为 JSON 对象样本。`,
              byteLength: rawCheck.byteLength,
              estimatedCount: 0,
            }
          }
        } catch {
          return {
            ok: false,
            error: `第 ${i + 1} 行 JSON 解析失败，请检查引号或逗号语法。`,
            byteLength: rawCheck.byteLength,
            estimatedCount: 0,
          }
        }
      }
      estimatedCount = lines.length
    }
  } else {
    return {
      ok: false,
      error: '数据格式无效：请提供 JSON 数组或每行一条 JSON 对象的 JSONL 文本。',
      byteLength: rawCheck.byteLength,
      estimatedCount: 0,
    }
  }

  const request: ImportDatasetRequest = {
    dataset_id: cleanId,
    format,
    payload: trimmed,
  }
  const serializedCheck = validatePayloadByteBudget(JSON.stringify(request), maxBytes)
  if (!serializedCheck.ok) {
    return {
      ok: false,
      error: serializedCheck.message,
      byteLength: serializedCheck.byteLength,
      estimatedCount: 0,
    }
  }

  return {
    ok: true,
    byteLength: serializedCheck.byteLength,
    estimatedCount,
    request,
  }
}

export function normalizeEvaluationRunList(
  raw: EvaluationDetail[] | EvaluationTaskSummary[] | unknown,
): EvaluationTaskSummary[] {
  if (!Array.isArray(raw)) return []
  const list: EvaluationTaskSummary[] = []
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object') continue
    const candidate = 'task' in entry && entry.task ? (entry as EvaluationDetail).task : (entry as EvaluationTaskSummary)
    if (!candidate || typeof candidate !== 'object' || !candidate.id) continue
    list.push({
      id: String(candidate.id),
      tenant_id: candidate.tenant_id,
      dataset_id: String(candidate.dataset_id || ''),
      dataset_format: candidate.dataset_format ? String(candidate.dataset_format) : '',
      knowledge_base_id: String(candidate.knowledge_base_id || ''),
      version_tag: candidate.version_tag ? String(candidate.version_tag) : '',
      start_time: candidate.start_time ? String(candidate.start_time) : '',
      end_time: candidate.end_time ? String(candidate.end_time) : '',
      status: Number.isFinite(Number(candidate.status)) ? Number(candidate.status) : 0,
      total: Number.isFinite(Number(candidate.total)) ? Number(candidate.total) : 0,
      finished: Number.isFinite(Number(candidate.finished)) ? Number(candidate.finished) : 0,
    })
  }
  return list.sort((a, b) => {
    const ta = a.start_time ? Date.parse(a.start_time) : 0
    const tb = b.start_time ? Date.parse(b.start_time) : 0
    if (Number.isFinite(ta) && Number.isFinite(tb) && ta !== tb) return tb - ta
    return 0
  })
}

export function formatEvalTaskStatus(status: number): {
  label: string
  tone: 'pending' | 'running' | 'success' | 'danger'
} {
  switch (Number(status)) {
    case 1:
      return { label: '评测运行中', tone: 'running' }
    case 2:
      return { label: '已完成', tone: 'success' }
    case 3:
      return { label: '执行失败', tone: 'danger' }
    case 0:
    default:
      return { label: '排队待执行', tone: 'pending' }
  }
}

export function formatDatasetFormatLabel(format?: string | null): string {
  if (!format) return '默认评测集'
  const match = DATASET_FORMAT_OPTIONS.find((opt) => opt.value.toLowerCase() === format.toLowerCase())
  return match ? `${match.label} (${match.value})` : format
}

export function formatCropLabelZh(slug?: string | null): string {
  const clean = String(slug || '').trim().toLowerCase()
  if (!clean) return '全作物通用'
  const found = CROPCANON_DOMAINS.find((item) => item.slug === clean)
  return found ? found.labelZh : clean
}

export function formatVerificationStatusZh(
  status?: string | null,
  abstained?: boolean,
): { label: string; tone: 'supported' | 'abstained' | 'unsupported' | 'neutral' } {
  const norm = String(status || '').trim().toLowerCase()
  if (abstained || norm === 'abstained') {
    return { label: '审慎拒答', tone: 'abstained' }
  }
  if (norm === 'supported' || norm === 'verified' || norm === 'passed') {
    return { label: '核验通过', tone: 'supported' }
  }
  if (norm === 'unsupported' || norm === 'failed' || norm === 'conflict') {
    return { label: '证据冲突', tone: 'unsupported' }
  }
  return { label: '待核验', tone: 'neutral' }
}

export function formatConflictLabelZh(conflict: unknown): string {
  if (typeof conflict === 'string') {
    const clean = conflict.trim()
    return CONFLICT_LABELS_ZH[clean] || clean.replaceAll('_', ' ')
  }
  if (conflict && typeof conflict === 'object') {
    const obj = conflict as Record<string, unknown>
    const typeKey = String(obj.type || '').trim()
    const base = CONFLICT_LABELS_ZH[typeKey] || '证据核验异常'
    const detail = String(obj.detail || '').trim()
    return detail ? `${base}：${detail}` : base
  }
  return '证据核验异常'
}

export function formatRatePercent(value?: number | null, digits = 1): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  const scaled = value <= 1 && value >= -1 ? value * 100 : value
  return `${scaled.toFixed(digits)}%`
}

export function formatLatencyMs(ms?: number | null): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  return `${ms.toFixed(1)} ms`
}

export function formatDateTimeShort(iso?: string | null): string {
  if (!iso) return '—'
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return iso
  const d = new Date(ts)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export interface SignedDeltaDisplay {
  text: string
  direction: 'improved' | 'regressed' | 'neutral'
  rawDelta: number
}

export function formatSignedDelta(
  delta?: number | null,
  kind: 'rate' | 'ms' = 'rate',
  lowerIsBetter = false,
): SignedDeltaDisplay {
  if (delta === null || delta === undefined || !Number.isFinite(delta)) {
    return { text: '0.0%', direction: 'neutral', rawDelta: 0 }
  }
  const eps = 1e-6
  let direction: 'improved' | 'regressed' | 'neutral' = 'neutral'
  if (Math.abs(delta) > eps) {
    if (lowerIsBetter) {
      direction = delta < 0 ? 'improved' : 'regressed'
    } else {
      direction = delta > 0 ? 'improved' : 'regressed'
    }
  }
  if (kind === 'ms') {
    const sign = delta > eps ? '+' : ''
    return {
      text: `${sign}${delta.toFixed(1)} ms`,
      direction,
      rawDelta: delta,
    }
  }
  const pct = delta <= 1 && delta >= -1 ? delta * 100 : delta
  const sign = pct > 1e-4 ? '+' : ''
  return {
    text: `${sign}${pct.toFixed(1)}%`,
    direction,
    rawDelta: delta,
  }
}

export interface ComparisonMetricBarItem {
  key: keyof AgronomyMetrics
  label: string
  lowerIsBetter: boolean
  baseValue: number
  targetValue: number
  basePercent: number
  targetPercent: number
  baseDisplay: string
  targetDisplay: string
  delta: SignedDeltaDisplay
}

const COMPARISON_RATE_METRICS: ReadonlyArray<{
  key: keyof AgronomyMetrics
  label: string
  lowerIsBetter: boolean
}> = [
  { key: 'citation_verification_rate', label: '引文核验率', lowerIsBetter: false },
  { key: 'numeric_accuracy', label: '数值精确度', lowerIsBetter: false },
  { key: 'unanswerable_abstention_rate', label: '不可答拒答率', lowerIsBetter: false },
  { key: 'false_abstention_rate', label: '误拒答率', lowerIsBetter: true },
  { key: 'cross_crop_contamination_rate', label: '跨作物污染率', lowerIsBetter: true },
]

function clampPercent(ratio: number): number {
  if (!Number.isFinite(ratio)) return 0
  const pct = ratio <= 1 && ratio >= 0 ? ratio * 100 : ratio
  return Math.max(0, Math.min(100, pct))
}

function readAgronomyDeltaField(
  deltaMap: Record<string, number> | undefined,
  key: keyof AgronomyMetrics,
  fallbackDiff: number,
): number {
  if (deltaMap && typeof deltaMap === 'object') {
    const withSuffix = deltaMap[`${key}_delta`]
    if (typeof withSuffix === 'number' && Number.isFinite(withSuffix)) return withSuffix
    const direct = deltaMap[key]
    if (typeof direct === 'number' && Number.isFinite(direct)) return direct
  }
  return Number.isFinite(fallbackDiff) ? fallbackDiff : 0
}

export function buildComparisonMetricBars(
  comparison: EvaluationComparisonResult | null | undefined,
): ComparisonMetricBarItem[] {
  if (!comparison) return []
  const baseAgro = comparison.base_metrics?.agronomy_metrics
  const targetAgro = comparison.target_metrics?.agronomy_metrics
  const deltaMap = comparison.agronomy_delta as Record<string, number> | undefined

  return COMPARISON_RATE_METRICS.map(({ key, label, lowerIsBetter }) => {
    const baseValue = Number(baseAgro?.[key] ?? 0)
    const targetValue = Number(targetAgro?.[key] ?? 0)
    const rawDelta = readAgronomyDeltaField(deltaMap, key, targetValue - baseValue)
    return {
      key,
      label,
      lowerIsBetter,
      baseValue: Number.isFinite(baseValue) ? baseValue : 0,
      targetValue: Number.isFinite(targetValue) ? targetValue : 0,
      basePercent: clampPercent(baseValue),
      targetPercent: clampPercent(targetValue),
      baseDisplay: formatRatePercent(baseValue),
      targetDisplay: formatRatePercent(targetValue),
      delta: formatSignedDelta(rawDelta, 'rate', lowerIsBetter),
    }
  })
}

export function buildLatencyComparisonSummary(comparison: EvaluationComparisonResult | null | undefined): Array<{
  key: string
  label: string
  baseDisplay: string
  targetDisplay: string
  delta: SignedDeltaDisplay
}> {
  if (!comparison) return []
  const baseAgro = comparison.base_metrics?.agronomy_metrics
  const targetAgro = comparison.target_metrics?.agronomy_metrics
  const deltaMap = comparison.agronomy_delta as Record<string, number> | undefined

  const specs: Array<{ key: 'latency_p50_ms' | 'latency_p95_ms'; label: string }> = [
    { key: 'latency_p50_ms', label: 'P50 响应延迟' },
    { key: 'latency_p95_ms', label: 'P95 尾部延迟' },
  ]

  return specs.map(({ key, label }) => {
    const baseVal = baseAgro?.[key]
    const targetVal = targetAgro?.[key]
    const fallback =
      typeof targetVal === 'number' && typeof baseVal === 'number' ? targetVal - baseVal : 0
    const rawDelta = readAgronomyDeltaField(deltaMap, key, fallback)
    return {
      key,
      label,
      baseDisplay: formatLatencyMs(baseVal),
      targetDisplay: formatLatencyMs(targetVal),
      delta: formatSignedDelta(rawDelta, 'ms', true),
    }
  })
}

export interface WaterfallStageBar {
  stageKey: string
  label: string
  durationMs: number
  durationDisplay: string
  offsetPct: number
  widthPct: number
  statusLabel: string
  isError: boolean
}

export function formatPipelineStageLabel(stage: string): string {
  const clean = String(stage || '').trim().toLowerCase()
  if (STAGE_LABELS_ZH[clean]) return STAGE_LABELS_ZH[clean]
  if (!clean) return '管线阶段'
  return '扩展检索阶段'
}

export function buildPipelineWaterfall(
  stages?: EvaluationPipelineStage[] | null,
  totalLatencyMs?: number | null,
): WaterfallStageBar[] {
  if (!Array.isArray(stages) || stages.length === 0) return []
  const sanitized = stages.map((item) => ({
    stageKey: String(item.stage || ''),
    durationMs: Math.max(0, Number(item.duration_ms) || 0),
    status: String(item.status || 'ok').toLowerCase(),
  }))
  const sumMs = sanitized.reduce((acc, cur) => acc + cur.durationMs, 0)
  const denominator = Math.max(sumMs, Number(totalLatencyMs) || 0, 0.1)

  let cursorMs = 0
  return sanitized.map((item) => {
    const rawOffset = (cursorMs / denominator) * 100
    const rawWidth = (item.durationMs / denominator) * 100
    cursorMs += item.durationMs
    const offsetPct = Math.min(96, Math.max(0, rawOffset))
    const widthPct =
      item.durationMs > 0 ? Math.min(100 - offsetPct, Math.max(3.5, rawWidth)) : 2
    const isError = item.status === 'error' || item.status === 'failed'
    const statusLabel = isError
      ? '异常'
      : item.status === 'skipped'
        ? '已跳过'
        : '正常'
    return {
      stageKey: item.stageKey,
      label: formatPipelineStageLabel(item.stageKey),
      durationMs: item.durationMs,
      durationDisplay: formatLatencyMs(item.durationMs),
      offsetPct: Number(offsetPct.toFixed(2)),
      widthPct: Number(widthPct.toFixed(2)),
      statusLabel,
      isError,
    }
  })
}

/**
 * 将长专著文本拆分为分页数组：
 * 1. 若含换页符 `\f`，按 `\f` 精确分页；
 * 2. 若含显式分页标记（如 `=== PAGE 1 ===` / `--- PAGE 2 ---`），按分页标记切分；
 * 3. 否则按自然空行段落聚合为每页约 maxCharsPerChunk 字符的分页块。
 */
export function splitMonographPages(rawText: string, maxCharsPerChunk = 1800): string[] {
  const normalized = String(rawText || '').replace(/\r\n/g, '\n').trim()
  if (!normalized) return []

  if (normalized.includes('\f')) {
    return normalized
      .split('\f')
      .map((page) => page.trim())
      .filter(Boolean)
  }

  const pageMarkerRegex = /(?:^|\n)\s*(?:={3,}|-{3,})\s*PAGE(?:\s+\d+)?[^\n]*(?:={3,}|-{3,})?\s*(?:\n|$)/i
  if (pageMarkerRegex.test(normalized)) {
    return normalized
      .split(/(?:^|\n)\s*(?:={3,}|-{3,})\s*PAGE(?:\s+\d+)?[^\n]*(?:={3,}|-{3,})?\s*(?:\n|$)/gi)
      .map((page) => page.trim())
      .filter(Boolean)
  }

  const safeLimit = Math.max(300, maxCharsPerChunk)
  const paragraphs = normalized
    .split(/\n{2,}/)
    .map((p) => p.trim())
    .filter(Boolean)

  const pages: string[] = []
  let current = ''

  for (const para of paragraphs) {
    if (!current) {
      if (para.length <= safeLimit) {
        current = para
      } else {
        for (let offset = 0; offset < para.length; offset += safeLimit) {
          pages.push(para.slice(offset, offset + safeLimit).trim())
        }
      }
      continue
    }

    if (current.length + 2 + para.length <= safeLimit) {
      current = `${current}\n\n${para}`
    } else {
      pages.push(current)
      if (para.length <= safeLimit) {
        current = para
      } else {
        current = ''
        for (let offset = 0; offset < para.length; offset += safeLimit) {
          pages.push(para.slice(offset, offset + safeLimit).trim())
        }
      }
    }
  }

  if (current) {
    pages.push(current)
  }
  return pages.filter(Boolean)
}

export interface SanitizedBookDistillInput {
  book_id?: unknown
  book_title?: unknown
  crop_domain?: unknown
  pages?: unknown
  reset?: unknown
  stop_after_page?: unknown
  [extraKey: string]: unknown
}

export interface SanitizedBookDistillBuildResult {
  ok: boolean
  error?: string
  byteLength: number
  payload?: BookDistillRequest
}

/**
 * 构造严格合规的长专著蒸馏请求体：
 * - 强制剥离任何外部传入的 `checkpoint_dir` / `checkpointDir` / `tenant_id`（后端安全门禁若检测到 checkpoint_dir 直接返回 400）；
 * - 校验 `book_id` 无路径穿越字符；
 * - 校验整体序列化体积不超过 32 MiB（匹配后端 413 上限）。
 */
export function buildSafeBookDistillPayload(
  rawInput: SanitizedBookDistillInput,
  maxBytes: number = MAX_EVALUATION_BODY_BYTES,
): SanitizedBookDistillBuildResult {
  const bookId = String(rawInput.book_id ?? '').trim()
  if (!bookId) {
    return { ok: false, error: '请填写专著唯一标识（如 sugarcane-monograph-01）。', byteLength: 0 }
  }
  if (bookId.includes('..') || bookId.includes('/') || bookId.includes('\\') || !/^[A-Za-z0-9._-]+$/.test(bookId)) {
    return {
      ok: false,
      error: '专著标识仅允许字母、数字、连字符、下划线与点号，禁止包含路径分隔符。',
      byteLength: 0,
    }
  }

  const bookTitle = String(rawInput.book_title ?? '').trim()
  if (!bookTitle) {
    return { ok: false, error: '请填写专著书名（如《现代甘蔗学》）。', byteLength: 0 }
  }

  const cropDomain = String(rawInput.crop_domain ?? 'sugarcane').trim() || 'sugarcane'
  const rawPages = Array.isArray(rawInput.pages) ? rawInput.pages : []
  const pages = rawPages.map((p) => String(p ?? '').trim()).filter(Boolean)
  if (pages.length === 0) {
    return { ok: false, error: '请至少提供一页有效的专著正文内容。', byteLength: 0 }
  }

  // 严格白名单构造，绝不包含 checkpoint_dir
  const payload: BookDistillRequest = {
    book_id: bookId,
    book_title: bookTitle,
    crop_domain: cropDomain,
    pages,
  }

  if (rawInput.reset === true) {
    payload.reset = true
  }

  if (
    rawInput.stop_after_page !== undefined &&
    rawInput.stop_after_page !== null &&
    String(rawInput.stop_after_page).trim() !== ''
  ) {
    const parsedStop = Number(rawInput.stop_after_page)
    if (!Number.isInteger(parsedStop) || parsedStop < 0) {
      return { ok: false, error: '断点停止页码须为非负整数。', byteLength: 0 }
    }
    if (parsedStop > 0) {
      payload.stop_after_page = parsedStop
    }
  }

  const serialized = JSON.stringify(payload)
  const budget = validatePayloadByteBudget(serialized, maxBytes)
  if (!budget.ok) {
    return { ok: false, error: budget.message, byteLength: budget.byteLength }
  }

  return {
    ok: true,
    byteLength: budget.byteLength,
    payload,
  }
}

export interface NormalizedRunningUnderstanding {
  text: string
  throughPage: number | null
  compressionCount: number | null
}

export function normalizeRunningUnderstanding(raw: unknown): NormalizedRunningUnderstanding {
  if (typeof raw === 'string') {
    return { text: raw.trim(), throughPage: null, compressionCount: null }
  }
  if (raw && typeof raw === 'object') {
    const obj = raw as Record<string, unknown>
    const text = String(obj.text ?? '').trim()
    const tp = Number(obj.through_page)
    const cc = Number(obj.compression_count)
    return {
      text,
      throughPage: Number.isFinite(tp) && tp > 0 ? tp : null,
      compressionCount: Number.isFinite(cc) && cc >= 0 ? cc : null,
    }
  }
  return { text: '', throughPage: null, compressionCount: null }
}

export interface NormalizedChapterOutline {
  index: number
  title: string
  startPage: number | null
  endPage: number | null
  summary: string
  keyNotes: string[]
}

export function normalizeChapterOutlines(raw: unknown): NormalizedChapterOutline[] {
  if (!Array.isArray(raw)) return []
  return raw
    .filter((item) => item && typeof item === 'object')
    .map((item, idx) => {
      const obj = item as Record<string, unknown>
      const title = String(obj.chapter_title ?? obj.title ?? `第 ${idx + 1} 节`).trim()
      const sp = Number(obj.start_page)
      const ep = Number(obj.end_page)
      const keyNotes = Array.isArray(obj.key_notes)
        ? obj.key_notes.map((n) => String(n ?? '').trim()).filter(Boolean)
        : []
      return {
        index: Number.isFinite(Number(obj.chapter_index)) ? Number(obj.chapter_index) : idx + 1,
        title: title || `第 ${idx + 1} 节`,
        startPage: Number.isFinite(sp) && sp > 0 ? sp : null,
        endPage: Number.isFinite(ep) && ep > 0 ? ep : null,
        summary: String(obj.summary ?? '').trim(),
        keyNotes,
      }
    })
}

export interface NormalizedWikiDraft {
  slug: string
  title: string
  markdown: string
  categoryPath: string
  pageRange: string
}

export function normalizeWikiDrafts(raw: unknown): NormalizedWikiDraft[] {
  if (!Array.isArray(raw)) return []
  return raw
    .filter((item) => item && typeof item === 'object')
    .map((item, idx) => {
      const obj = item as Record<string, unknown>
      const sp = Number(obj.start_page)
      const ep = Number(obj.end_page)
      const pageRange =
        Number.isFinite(sp) && sp > 0
          ? Number.isFinite(ep) && ep >= sp
            ? `P.${sp}–${ep}`
            : `P.${sp}`
          : ''
      return {
        slug: String(obj.slug ?? `draft-${idx + 1}`).trim(),
        title: String(obj.title ?? `专题草稿 ${idx + 1}`).trim(),
        markdown: String(obj.markdown ?? obj.content ?? '').trim(),
        categoryPath: String(obj.category_path ?? '').trim(),
        pageRange,
      }
    })
}

export function isCheckpointBoundaryStopError(err: unknown): boolean {
  const msg =
    err && typeof err === 'object'
      ? `${(err as Record<string, unknown>).message ?? ''} ${(err as Record<string, unknown>).details ?? ''}`
      : String(err ?? '')
  return /interrupted at checkpoint boundary|stopped or failed.*checkpoint/i.test(msg)
}
