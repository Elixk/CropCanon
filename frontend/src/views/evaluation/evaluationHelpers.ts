import type {
  AgronomyMetrics,
  BenchDatasetFormat,
  BookDistillCheckpointState,
  BookDistillOCRMode,
  BookDistillPageRoutingStats,
  BookDistillRequest,
  BookDistillResult,
  EvaluationComparisonResult,
  EvaluationDetail,
  EvaluationPipelineStage,
  EvaluationTaskSummary,
  ImportDatasetRequest,
} from '../../api/cropcanon'
import { CROPCANON_DOMAINS } from '../knowledge/components/cropcanonKnowledgeHelpers'

/** 后端 http.MaxBytesReader 上限：32 MiB */
export const MAX_EVALUATION_BODY_BYTES = 32 * 1024 * 1024

/** 后端专著多格式上传接口上限：64 MiB */
export const MAX_BOOK_DISTILL_UPLOAD_BYTES = 64 * 1024 * 1024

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

export const BOOK_DISTILL_ALLOWED_EXTENSIONS = ['.pdf', '.epub', '.docx', '.md', '.txt'] as const

export type BookDistillSupportedFormat = 'pdf' | 'epub' | 'docx' | 'md' | 'txt'

export interface BookDistillOCRModeOption {
  value: BookDistillOCRMode
  label: string
  badge?: string
  description: string
}

export const BOOK_DISTILL_OCR_MODE_OPTIONS: readonly BookDistillOCRModeOption[] = [
  {
    value: 'auto',
    label: '智能三级分流（推荐）',
    badge: '推荐',
    description: '极速本地提取 + 百度 PP-OCR + 疑难页自动升级 MinerU/VLM',
  },
  {
    value: 'rapidocr',
    label: '本地百度 PP-OCR 极速',
    description: '纯本地 ONNX PP-OCR 识别扫描页，零外网调用耗时最短',
  },
  {
    value: 'mineru',
    label: 'MinerU API 高精公式与表格',
    description: '扫描/复杂版面直连 MinerU 还原公式、跨栏与复杂表格',
  },
  {
    value: 'paddleocr',
    label: '百度 PaddleOCR-VL / 本地 PP-OCR',
    description: '优先调用百度 PaddleOCR-VL 识别复杂图文并保留本地回退',
  },
  {
    value: 'vision',
    label: '视觉大模型（VLM）逐页精读',
    description: '渲染高清页面图像交由租户 VLM 逐页精细转录',
  },
  {
    value: 'off',
    label: '仅原生文字层（纯电子版最快）',
    description: '跳过全部 OCR 流程，仅提取 PDF/电子书内嵌原生文字层',
  },
] as const

const VALID_OCR_MODES = new Set<string>(['auto', 'rapidocr', 'paddleocr', 'mineru', 'vision', 'off'])

export interface BookDistillUploadValidation {
  ok: boolean
  extension: string
  sourceFormat?: BookDistillSupportedFormat
  error?: string
}

/**
 * 校验本地上传的专著/文献文件扩展名与体积（上限 64 MiB），
 * 对 CAJ/KDH、MOBI/AZW3、旧版 DOC 给出清晰友好的中文转换指引。
 */
export function validateBookDistillUploadFile(
  fileName: string,
  byteSize: number,
  maxBytes: number = MAX_BOOK_DISTILL_UPLOAD_BYTES,
): BookDistillUploadValidation {
  const cleanName = String(fileName || '').trim()
  if (!cleanName) {
    return { ok: false, extension: '', error: '请选择要上传的专著或文献文件。' }
  }

  const dotIdx = cleanName.lastIndexOf('.')
  const ext = dotIdx >= 0 ? cleanName.slice(dotIdx).toLowerCase() : ''

  if (ext === '.caj' || ext === '.kdh' || ext === '.nh' || ext === '.teb') {
    return {
      ok: false,
      extension: ext,
      error: `暂不支持知网专有格式（${ext.toUpperCase()}），请先在知网网页端下载 PDF 或在 CAJViewer 中导出为 PDF 后再上传。`,
    }
  }
  if (ext === '.mobi' || ext === '.azw' || ext === '.azw3') {
    return {
      ok: false,
      extension: ext,
      error: `暂不支持 ${ext.slice(1).toUpperCase()} 电子书格式，请先使用 Calibre 等工具转换为 EPUB 或 PDF 后再上传。`,
    }
  }
  if (ext === '.doc') {
    return {
      ok: false,
      extension: ext,
      error: '暂不支持旧版 .doc 二进制 Word 格式，请先另存为 .docx 或导出为 PDF 后再上传。',
    }
  }

  const formatMap: Record<string, BookDistillSupportedFormat> = {
    '.pdf': 'pdf',
    '.epub': 'epub',
    '.docx': 'docx',
    '.md': 'md',
    '.txt': 'txt',
  }
  const sourceFormat = formatMap[ext]
  if (!sourceFormat) {
    return {
      ok: false,
      extension: ext,
      error: '不支持的文件格式，请上传 .pdf、.epub、.docx、.md 或 .txt 专著文件。',
    }
  }

  if (!Number.isFinite(byteSize) || byteSize <= 0) {
    return {
      ok: false,
      extension: ext,
      error: '所选文件为空文件（0 B），请确认文件完整后重新选择。',
    }
  }

  if (byteSize > maxBytes) {
    return {
      ok: false,
      extension: ext,
      error: `专著文件体积为 ${formatByteSize(byteSize)}，超出 64 MiB 上传上限，请先按卷拆分后再上传。`,
    }
  }

  return { ok: true, extension: ext, sourceFormat }
}

/**
 * 基于文件名生成安全且确定性的专著标识（仅含字母、数字、点、连字符与下划线），
 * 对纯中文书名生成稳定短哈希以便断点续跑自动匹配同一检查点。
 */
export function suggestBookIdFromFileName(fileName: string): string {
  const cleanName = String(fileName || '').trim()
  const stem = cleanName.replace(/\.[^.]+$/, '').trim()
  const asciiSlug = stem
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^[._-]+|[._-]+$/g, '')
    .slice(0, 48)
  if (asciiSlug.length >= 3) {
    return asciiSlug
  }
  let hash = 2166136261
  for (let i = 0; i < stem.length; i += 1) {
    hash ^= stem.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  const suffix = (hash >>> 0).toString(36)
  return asciiSlug ? `${asciiSlug}-${suffix}` : `monograph-${suffix}`
}

export interface SanitizedBookDistillInput {
  book_id?: unknown
  book_title?: unknown
  crop_domain?: unknown
  pages?: unknown
  knowledge_id?: unknown
  ocr_mode?: unknown
  start_page?: unknown
  max_pages?: unknown
  source_format?: unknown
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

interface ValidatedBookDistillCommon {
  ok: boolean
  error?: string
  book_id?: string
  book_title?: string
  crop_domain?: string
  ocr_mode?: BookDistillOCRMode
  start_page?: number
  max_pages?: number
  stop_after_page?: number
  reset?: boolean
}

function parseOptionalIntField(
  raw: unknown,
  minValue: number,
  invalidMsg: string,
): { ok: boolean; value?: number; error?: string } {
  if (raw === undefined || raw === null || String(raw).trim() === '') {
    return { ok: true }
  }
  const num = Number(raw)
  if (!Number.isInteger(num) || num < minValue) {
    return { ok: false, error: invalidMsg }
  }
  return { ok: true, value: num }
}

function validateBookDistillCommonParams(rawInput: SanitizedBookDistillInput): ValidatedBookDistillCommon {
  const bookId = String(rawInput.book_id ?? '').trim()
  if (!bookId) {
    return { ok: false, error: '请填写专著唯一标识（如 sugarcane-monograph-01）。' }
  }
  if (bookId.includes('..') || bookId.includes('/') || bookId.includes('\\') || !/^[A-Za-z0-9._-]+$/.test(bookId)) {
    return {
      ok: false,
      error: '专著标识仅允许字母、数字、连字符、下划线与点号，禁止包含路径分隔符。',
    }
  }

  const bookTitle = String(rawInput.book_title ?? '').trim()
  if (!bookTitle) {
    return { ok: false, error: '请填写专著书名（如《现代甘蔗遗传育种与高产栽培学》）。' }
  }

  const cropDomain = String(rawInput.crop_domain ?? 'sugarcane').trim() || 'sugarcane'

  let ocrMode: BookDistillOCRMode | undefined
  if (rawInput.ocr_mode !== undefined && rawInput.ocr_mode !== null && String(rawInput.ocr_mode).trim() !== '') {
    const cleanMode = String(rawInput.ocr_mode).trim().toLowerCase()
    if (!VALID_OCR_MODES.has(cleanMode)) {
      return { ok: false, error: '不支持的 OCR 识别模式，请重新选择识别策略。' }
    }
    ocrMode = cleanMode as BookDistillOCRMode
  }

  const startRes = parseOptionalIntField(rawInput.start_page, 1, '起始页码须为大于或等于 1 的整数。')
  if (!startRes.ok) return { ok: false, error: startRes.error }

  const maxRes = parseOptionalIntField(rawInput.max_pages, 0, '本次试读页数须为非负整数。')
  if (!maxRes.ok) return { ok: false, error: maxRes.error }

  const stopRes = parseOptionalIntField(rawInput.stop_after_page, 0, '断点停止页码须为非负整数。')
  if (!stopRes.ok) return { ok: false, error: stopRes.error }

  return {
    ok: true,
    book_id: bookId,
    book_title: bookTitle,
    crop_domain: cropDomain,
    ocr_mode: ocrMode,
    start_page: startRes.value,
    max_pages: maxRes.value && maxRes.value > 0 ? maxRes.value : undefined,
    stop_after_page: stopRes.value && stopRes.value > 0 ? stopRes.value : undefined,
    reset: rawInput.reset === true,
  }
}

/**
 * 构造严格合规的长专著蒸馏 JSON 请求体：
 * - 强制剥离任何外部传入的 `checkpoint_dir` / `checkpointDir` / `tenant_id`（后端安全门禁若检测到 checkpoint_dir 直接返回 400）；
 * - 支持传入 `knowledge_id` 直读知识库文献（此时 `pages` 可为空）或直接传入 `pages`；
 * - 校验 `book_id` 无路径穿越字符，且整体序列化体积不超过 32 MiB（匹配后端 413 上限）。
 */
export function buildSafeBookDistillPayload(
  rawInput: SanitizedBookDistillInput,
  maxBytes: number = MAX_EVALUATION_BODY_BYTES,
): SanitizedBookDistillBuildResult {
  const common = validateBookDistillCommonParams(rawInput)
  if (!common.ok || !common.book_id || !common.book_title || !common.crop_domain) {
    return { ok: false, error: common.error, byteLength: 0 }
  }

  const knowledgeId = String(rawInput.knowledge_id ?? '').trim()
  if (knowledgeId) {
    if (
      knowledgeId.includes('..') ||
      knowledgeId.includes('/') ||
      knowledgeId.includes('\\') ||
      /\s/.test(knowledgeId)
    ) {
      return {
        ok: false,
        error: '知识库文献标识格式无效，禁止包含空白或路径分隔符。',
        byteLength: 0,
      }
    }
  }

  const rawPages = Array.isArray(rawInput.pages) ? rawInput.pages : []
  const pages = rawPages.map((p) => String(p ?? '').trim()).filter(Boolean)

  if (!knowledgeId && pages.length === 0) {
    return { ok: false, error: '请至少提供一页有效的专著正文内容，或填写知识库文献标识。', byteLength: 0 }
  }

  // 严格白名单构造，绝不包含 checkpoint_dir
  const payload: BookDistillRequest = {
    book_id: common.book_id,
    book_title: common.book_title,
    crop_domain: common.crop_domain,
  }

  if (pages.length > 0) {
    payload.pages = pages
  }
  if (knowledgeId) {
    payload.knowledge_id = knowledgeId
  }
  if (common.ocr_mode) {
    payload.ocr_mode = common.ocr_mode
  }
  if (common.start_page) {
    payload.start_page = common.start_page
  }
  if (common.max_pages) {
    payload.max_pages = common.max_pages
  }
  if (rawInput.source_format !== undefined && rawInput.source_format !== null && String(rawInput.source_format).trim()) {
    payload.source_format = String(rawInput.source_format).trim().toLowerCase()
  }
  if (common.reset) {
    payload.reset = true
  }
  if (common.stop_after_page) {
    payload.stop_after_page = common.stop_after_page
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

export interface BookDistillFormDataInput extends SanitizedBookDistillInput {
  file?: Blob | null
  fileName?: string
}

export interface BookDistillFormDataBuildResult {
  ok: boolean
  error?: string
  byteLength: number
  sourceFormat?: BookDistillSupportedFormat
  formData?: FormData
}

/**
 * 构造用于 `POST /api/v1/cropcanon/book-distill/upload` 的安全 Multipart FormData：
 * - 校验上传文件格式（.pdf/.epub/.docx/.md/.txt）与 64 MiB 体积上限；
 * - 严格白名单附加字段并彻底剥离任何 `checkpoint_dir` / `checkpointDir` / `tenant_id`。
 */
export function buildBookDistillFormData(
  rawInput: BookDistillFormDataInput,
  maxBytes: number = MAX_BOOK_DISTILL_UPLOAD_BYTES,
): BookDistillFormDataBuildResult {
  const file = rawInput.file
  if (!file) {
    return { ok: false, error: '请先选择要上传的专著或扫描 PDF 文件。', byteLength: 0 }
  }
  const resolvedName = String(
    rawInput.fileName ?? (typeof File !== 'undefined' && file instanceof File ? file.name : ''),
  ).trim()

  const fileCheck = validateBookDistillUploadFile(resolvedName, file.size, maxBytes)
  if (!fileCheck.ok) {
    return { ok: false, error: fileCheck.error, byteLength: file.size || 0 }
  }

  const common = validateBookDistillCommonParams(rawInput)
  if (!common.ok || !common.book_id || !common.book_title || !common.crop_domain) {
    return { ok: false, error: common.error, byteLength: file.size }
  }

  const formData = new FormData()
  formData.append('file', file, resolvedName)
  formData.append('book_id', common.book_id)
  formData.append('book_title', common.book_title)
  formData.append('crop_domain', common.crop_domain)
  formData.append('ocr_mode', common.ocr_mode || 'auto')

  if (common.start_page) {
    formData.append('start_page', String(common.start_page))
  }
  if (common.max_pages) {
    formData.append('max_pages', String(common.max_pages))
  }
  if (common.stop_after_page) {
    formData.append('stop_after_page', String(common.stop_after_page))
  }
  if (common.reset) {
    formData.append('reset', 'true')
  }

  // 防御性清理：严禁携带服务端保留目录参数
  formData.delete('checkpoint_dir')
  formData.delete('checkpointDir')
  formData.delete('tenant_id')

  return {
    ok: true,
    byteLength: file.size,
    sourceFormat: fileCheck.sourceFormat,
    formData,
  }
}

const BOOK_FORMAT_LABELS_ZH: Record<string, string> = {
  pdf: 'PDF 文献',
  epub: 'EPUB 电子书',
  docx: 'Word 文档',
  md: 'Markdown 文稿',
  markdown: 'Markdown 文稿',
  txt: '纯文本稿',
  text: '纯文本稿',
}

const BOOK_OCR_MODE_LABELS_ZH: Record<string, string> = {
  auto: '智能三级分流',
  rapidocr: '本地百度 PP-OCR 极速',
  paddleocr: '百度 PaddleOCR-VL / 本地 PP-OCR',
  mineru: 'MinerU API 高精公式与表格',
  vision: '视觉大模型逐页精读',
  off: '仅原生文字层',
}

const BOOK_INSPECTOR_LABELS_ZH: Record<string, string> = {
  pdf_inspector: 'Rust 极速版面检视',
  pypdfium2: 'PDFium 逐页检视',
  pypdfium2_fallback: 'PDFium 逐页检视',
  pypdf: 'PDF 结构读取',
  reflowable: '流式文档智能分页',
  ebooklib: 'EPUB 书脊分页',
  epub_zip: 'EPUB 书脊分页',
  python_docx: 'Word 结构分页',
  docx_xml: 'Word 结构分页',
  text_splitter: '语义段落分页',
  inline_pages: '分页文本直传',
  none: '内置分页器',
}

const BOOK_OCR_ENGINE_LABELS_ZH: Record<string, string> = {
  rapidocr_ppocr: '本地百度 PP-OCR',
  rapidocr: '本地百度 PP-OCR',
  rapidocr_unavailable: '本地 OCR 待就绪（仅原生文字）',
  mineru: 'MinerU 高精解析',
  mineru_cloud: 'MinerU 云端解析',
  pending_mineru: 'MinerU 高精队列',
  paddleocr_vl: '百度 PaddleOCR-VL',
  paddleocr_vl_cloud: '百度 PaddleOCR-VL',
  pending_paddleocr: 'PaddleOCR-VL 队列',
  paddleocr: '百度 PaddleOCR',
  vlm: '视觉大模型 VLM',
  vision: '视觉大模型 VLM',
  pending_vlm: '视觉大模型 VLM',
  hybrid: '多引擎混合分流',
  none: '无需 OCR',
  off: '已关闭 OCR',
}

function resolveZhLabel(raw: unknown, table: Record<string, string>, fallback: string): string {
  const clean = String(raw ?? '').trim().toLowerCase()
  if (!clean) return fallback
  if (table[clean]) return table[clean]
  if (clean.includes('+') || clean.includes(',')) {
    const parts = clean
      .split(/[+,]/)
      .map((part) => part.trim())
      .filter(Boolean)
      .map((part) => table[part] || (part.includes('_') ? fallback : part))
    if (parts.length > 0) return parts.join(' + ')
  }
  return clean.includes('_') ? fallback : String(raw).trim()
}

export interface FormattedBookRoutingSummary {
  sourceFormatLabel: string
  ocrModeLabel: string
  inspectorLabel: string
  ocrEngineLabel: string
  pageRangeLabel: string
  nativeTextPages: number
  localOcrPages: number
  escalatedMinerUPages: number
  escalatedPaddleVLPages: number
  escalatedVlmPages: number
  totalEscalatedPages: number
  emptyPages: number
  elapsedDisplay: string
  summaryText: string
}

/**
 * 将后端返回的 `page_routing_stats` 格式化为纯中文视图模型（不含任何 raw snake_case）。
 */
export function formatBookRoutingSummary(
  stats?: BookDistillPageRoutingStats | null,
): FormattedBookRoutingSummary | null {
  if (!stats || typeof stats !== 'object') return null

  const nativeTextPages = Math.max(0, Math.round(Number(stats.native_text_pages) || 0))
  const localOcrPages = Math.max(0, Math.round(Number(stats.local_ocr_pages) || 0))
  const escalatedMinerUPages = Math.max(0, Math.round(Number(stats.mineru_pages) || 0))
  const escalatedPaddleVLPages = Math.max(0, Math.round(Number(stats.paddle_vl_pages) || 0))
  const escalatedVlmPages = Math.max(0, Math.round(Number(stats.vlm_pages) || 0))
  const totalEscalatedPages = escalatedMinerUPages + escalatedPaddleVLPages + escalatedVlmPages
  const emptyPages = Math.max(0, Math.round(Number(stats.empty_pages) || 0))

  const startPage = Number(stats.start_page)
  const endPage = Number(stats.end_page)
  let pageRangeLabel = ''
  if (Number.isFinite(startPage) && startPage > 0) {
    pageRangeLabel =
      Number.isFinite(endPage) && endPage >= startPage
        ? `第 ${Math.round(startPage)}–${Math.round(endPage)} 页`
        : `自第 ${Math.round(startPage)} 页起`
  }

  const elapsedMs = Number(stats.elapsed_ms)
  let elapsedDisplay = '—'
  if (Number.isFinite(elapsedMs) && elapsedMs >= 0) {
    elapsedDisplay = elapsedMs >= 1000 ? `${(elapsedMs / 1000).toFixed(2)} s` : `${Math.round(elapsedMs)} ms`
  }

  const segments: string[] = []
  if (nativeTextPages > 0) segments.push(`原生文字 ${nativeTextPages} 页`)
  if (localOcrPages > 0) segments.push(`本地百度 OCR ${localOcrPages} 页`)
  if (escalatedMinerUPages > 0) segments.push(`MinerU 升级 ${escalatedMinerUPages} 页`)
  if (escalatedPaddleVLPages > 0) segments.push(`PaddleOCR-VL 升级 ${escalatedPaddleVLPages} 页`)
  if (escalatedVlmPages > 0) segments.push(`视觉精读 ${escalatedVlmPages} 页`)
  if (emptyPages > 0) segments.push(`空白跳过 ${emptyPages} 页`)

  return {
    sourceFormatLabel: resolveZhLabel(stats.source_format, BOOK_FORMAT_LABELS_ZH, '专著文献'),
    ocrModeLabel: resolveZhLabel(stats.ocr_mode, BOOK_OCR_MODE_LABELS_ZH, '智能三级分流'),
    inspectorLabel: resolveZhLabel(stats.inspector_engine, BOOK_INSPECTOR_LABELS_ZH, '内置版面检视'),
    ocrEngineLabel: resolveZhLabel(stats.ocr_engine, BOOK_OCR_ENGINE_LABELS_ZH, '按需混合识别'),
    pageRangeLabel,
    nativeTextPages,
    localOcrPages,
    escalatedMinerUPages,
    escalatedPaddleVLPages,
    escalatedVlmPages,
    totalEscalatedPages,
    emptyPages,
    elapsedDisplay,
    summaryText: segments.length > 0 ? segments.join(' · ') : '已完成页面路由预处理',
  }
}

export function normalizePageRoutingStats(raw: unknown): BookDistillPageRoutingStats | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const obj = raw as Record<string, unknown>
  const out: BookDistillPageRoutingStats = {
    native_text_pages: Math.max(0, Math.round(Number(obj.native_text_pages) || 0)),
    local_ocr_pages: Math.max(0, Math.round(Number(obj.local_ocr_pages) || 0)),
    mineru_pages: Math.max(0, Math.round(Number(obj.mineru_pages) || 0)),
    paddle_vl_pages: Math.max(0, Math.round(Number(obj.paddle_vl_pages) || 0)),
    vlm_pages: Math.max(0, Math.round(Number(obj.vlm_pages) || 0)),
    empty_pages: Math.max(0, Math.round(Number(obj.empty_pages) || 0)),
  }
  if (typeof obj.source_format === 'string' && obj.source_format.trim()) {
    out.source_format = obj.source_format.trim()
  }
  if (typeof obj.ocr_mode === 'string' && obj.ocr_mode.trim()) {
    out.ocr_mode = obj.ocr_mode.trim()
  }
  if (typeof obj.inspector_engine === 'string' && obj.inspector_engine.trim()) {
    out.inspector_engine = obj.inspector_engine.trim()
  }
  if (typeof obj.ocr_engine === 'string' && obj.ocr_engine.trim()) {
    out.ocr_engine = obj.ocr_engine.trim()
  }
  const sp = Number(obj.start_page)
  if (Number.isFinite(sp) && sp > 0) out.start_page = Math.round(sp)
  const ep = Number(obj.end_page)
  if (Number.isFinite(ep) && ep > 0) out.end_page = Math.round(ep)
  const elapsed = Number(obj.elapsed_ms)
  if (Number.isFinite(elapsed) && elapsed >= 0) out.elapsed_ms = Math.round(elapsed)
  return out
}

export function normalizeBookDistillResult(raw: unknown): BookDistillResult | null {
  if (!raw || typeof raw !== 'object') return null
  const obj = raw as Record<string, unknown>
  const routingStats = normalizePageRoutingStats(obj.page_routing_stats)
  const sourceFormat =
    typeof obj.source_format === 'string' && obj.source_format.trim()
      ? obj.source_format.trim()
      : routingStats?.source_format
  const ocrMode =
    typeof obj.ocr_mode === 'string' && obj.ocr_mode.trim()
      ? obj.ocr_mode.trim()
      : routingStats?.ocr_mode

  const rawUnderstanding = obj.running_understanding
  const runningUnderstanding =
    rawUnderstanding && typeof rawUnderstanding === 'object'
      ? {
          text: String((rawUnderstanding as Record<string, unknown>).text ?? ''),
          through_page: Number((rawUnderstanding as Record<string, unknown>).through_page) || undefined,
          compression_count:
            Number.isFinite(Number((rawUnderstanding as Record<string, unknown>).compression_count))
              ? Number((rawUnderstanding as Record<string, unknown>).compression_count)
              : undefined,
        }
      : String(rawUnderstanding ?? '')

  const res: BookDistillResult = {
    book_id: String(obj.book_id ?? ''),
    book_title: String(obj.book_title ?? ''),
    crop_domain: String(obj.crop_domain ?? ''),
    content_sha256: String(obj.content_sha256 ?? ''),
    total_pages: Math.max(0, Math.round(Number(obj.total_pages) || 0)),
    processed_pages: Math.max(0, Math.round(Number(obj.processed_pages) || 0)),
    resumed_from_page: Math.max(0, Math.round(Number(obj.resumed_from_page) || 0)),
    running_understanding: runningUnderstanding,
  }

  if (sourceFormat) res.source_format = sourceFormat
  if (ocrMode) res.ocr_mode = ocrMode
  if (routingStats) res.page_routing_stats = routingStats
  if (Array.isArray(obj.chapter_outlines)) res.chapter_outlines = obj.chapter_outlines
  if (Array.isArray(obj.wiki_draft_pages)) res.wiki_draft_pages = obj.wiki_draft_pages
  if (obj.run_page_llm_calls !== undefined) res.run_page_llm_calls = Number(obj.run_page_llm_calls) || 0
  if (obj.run_compression_llm_calls !== undefined) {
    res.run_compression_llm_calls = Number(obj.run_compression_llm_calls) || 0
  }
  if (obj.total_page_llm_calls !== undefined) res.total_page_llm_calls = Number(obj.total_page_llm_calls) || 0
  if (obj.total_compression_llm_calls !== undefined) {
    res.total_compression_llm_calls = Number(obj.total_compression_llm_calls) || 0
  }
  return res
}

export function normalizeBookDistillStatus(raw: unknown): BookDistillCheckpointState | null {
  if (!raw || typeof raw !== 'object') return null
  const obj = raw as Record<string, unknown>
  const routingStats = normalizePageRoutingStats(obj.page_routing_stats)
  const sourceFormat =
    typeof obj.source_format === 'string' && obj.source_format.trim()
      ? obj.source_format.trim()
      : routingStats?.source_format
  const ocrMode =
    typeof obj.ocr_mode === 'string' && obj.ocr_mode.trim()
      ? obj.ocr_mode.trim()
      : routingStats?.ocr_mode

  const rawUnderstanding = obj.running_understanding
  const runningUnderstanding =
    rawUnderstanding && typeof rawUnderstanding === 'object'
      ? {
          text: String((rawUnderstanding as Record<string, unknown>).text ?? ''),
          through_page: Number((rawUnderstanding as Record<string, unknown>).through_page) || undefined,
          compression_count:
            Number.isFinite(Number((rawUnderstanding as Record<string, unknown>).compression_count))
              ? Number((rawUnderstanding as Record<string, unknown>).compression_count)
              : undefined,
        }
      : String(rawUnderstanding ?? '')

  const state: BookDistillCheckpointState = {
    tenant_id: Math.max(0, Math.round(Number(obj.tenant_id) || 0)),
    book_id: String(obj.book_id ?? ''),
    book_title: String(obj.book_title ?? ''),
    crop_domain: String(obj.crop_domain ?? ''),
    content_sha256: String(obj.content_sha256 ?? ''),
    total_pages: Math.max(0, Math.round(Number(obj.total_pages) || 0)),
    last_completed_page: Math.max(0, Math.round(Number(obj.last_completed_page) || 0)),
    running_understanding: runningUnderstanding,
  }

  if (sourceFormat) state.source_format = sourceFormat
  if (ocrMode) state.ocr_mode = ocrMode
  if (routingStats) state.page_routing_stats = routingStats
  if (obj.notes_since_compress !== undefined) state.notes_since_compress = Number(obj.notes_since_compress) || 0
  if (obj.page_llm_calls !== undefined) state.page_llm_calls = Number(obj.page_llm_calls) || 0
  if (obj.compression_llm_calls !== undefined) {
    state.compression_llm_calls = Number(obj.compression_llm_calls) || 0
  }
  if (typeof obj.updated_at === 'string' && obj.updated_at.trim()) state.updated_at = obj.updated_at
  return state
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
