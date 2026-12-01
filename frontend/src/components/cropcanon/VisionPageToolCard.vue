<template>
  <section
    ref="cardRef"
    class="cc-vision-card cc-enter"
    :class="{ 'is-audit-highlight': isAuditHighlight }"
    aria-label="按页视觉复核结果"
  >
    <header class="cc-vision-head">
      <div class="cc-vision-head__main">
        <span class="cc-vision-page-badge cc-tabular">
          第 {{ pageNumberLabel }} 页
        </span>
        <span class="cc-vision-dpi-pill cc-tabular">
          {{ engineBadgeText }}
        </span>
        <span
          class="cc-vision-class-pill"
          :class="pageClassToneClass"
        >
          {{ pageClassLabel }}
        </span>
        <span v-if="hasParseRisk" class="cc-vision-risk-pill">
          解析风险复核
        </span>
      </div>

      <div v-if="documentTitle" class="cc-vision-doc-title" :title="documentTitle">
        {{ documentTitle }}
      </div>
    </header>

    <div v-if="localizedRiskReasons.length > 0" class="cc-vision-risk-reasons">
      <span class="cc-vision-risk-reasons__label">风险标注：</span>
      <span
        v-for="(reason, idx) in localizedRiskReasons"
        :key="`risk-${idx}`"
        class="cc-vision-reason-tag"
      >
        {{ reason }}
      </span>
    </div>

    <div v-if="renderedImages.length > 0" class="cc-vision-images">
      <figure
        v-for="(img, idx) in renderedImages"
        :key="`page-img-${idx}`"
        class="cc-vision-figure"
      >
        <div class="cc-vision-figure__frame" v-html="img.html" />
        <figcaption class="cc-vision-figure__cap cc-tabular">
          页图 {{ idx + 1 }} · 第 {{ pageNumberLabel }} 页（150 DPI 渲染视图）
        </figcaption>
      </figure>
    </div>

    <div v-if="proseHtml" class="cc-vision-prose">
      <div class="cc-vision-section-label">版面视觉观察与图注解析</div>
      <div class="cc-vision-markdown markdown-content" v-html="proseHtml" />
    </div>

    <div v-if="extractedTables.length > 0" class="cc-vision-drawer-block">
      <button
        type="button"
        class="cc-vision-drawer-toggle cc-pressable"
        :aria-expanded="tablesExpanded"
        @click="tablesExpanded = !tablesExpanded"
      >
        <span class="cc-tabular">结构化表格提取（{{ extractedTables.length }}）</span>
        <svg class="cc-vision-caret" :class="{ 'is-open': tablesExpanded }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>

      <div v-if="tablesExpanded" class="cc-vision-tables-list">
        <div
          v-for="(table, tIdx) in extractedTables"
          :key="`tbl-${tIdx}`"
          class="cc-vision-table-wrap"
        >
          <div v-if="table.caption" class="cc-vision-table-caption">
            {{ table.caption }}
          </div>
          <div class="cc-vision-table-scroll">
            <table class="cc-vision-table cc-tabular">
              <thead v-if="table.headers.length > 0">
                <tr>
                  <th v-for="(header, hIdx) in table.headers" :key="`h-${hIdx}`">
                    {{ header }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(row, rIdx) in table.rows" :key="`r-${rIdx}`">
                  <td v-for="(cell, cIdx) in row" :key="`c-${cIdx}`">
                    {{ cell }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>

    <div v-if="hasRawTextLayer" class="cc-vision-drawer-block">
      <button
        type="button"
        class="cc-vision-drawer-toggle cc-pressable"
        :aria-expanded="textExpanded"
        @click="textExpanded = !textExpanded"
      >
        <span>页内原文与 OCR 文本对照</span>
        <svg class="cc-vision-caret" :class="{ 'is-open': textExpanded }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>

      <div v-if="textExpanded" class="cc-vision-text-drawer">
        <div v-if="ocrText" class="cc-vision-text-pane">
          <div class="cc-vision-text-pane__label">OCR 识别文本</div>
          <pre class="cc-vision-text-pane__pre">{{ ocrText }}</pre>
        </div>
        <div v-if="textExcerpt" class="cc-vision-text-pane">
          <div class="cc-vision-text-pane__label">页内文本片段</div>
          <pre class="cc-vision-text-pane__pre">{{ textExcerpt }}</pre>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUpdated, ref, watch } from 'vue'
import type { PageVisionObservation } from '@/api/cropcanon'
import { formatRiskReasonZh } from '@/views/knowledge/components/cropcanonKnowledgeHelpers'
import {
  createSafeImage,
  hydrateProtectedFileImages,
  safeMarkdownToHTML,
  sanitizeHTML,
  sanitizeMarkdownHTML,
} from '@/utils/security'

interface ParsedTable {
  caption?: string
  headers: string[]
  rows: string[][]
}

const props = defineProps<{
  data: PageVisionObservation | Record<string, any>
}>()

const cardRef = ref<HTMLElement | null>(null)
const tablesExpanded = ref(false)
const textExpanded = ref(false)

const PAGE_CLASS_LABELS: Record<string, string> = {
  TEXT: '纯文本页',
  TABLE: '结构表格页',
  GARBLED: '乱码风险页',
  SCAN: '扫描图像页',
  GRAPHIC: '图表曲线页',
}

const RISK_REASON_LABELS: Record<string, string> = {
  garbled_text: '字符映射疑似乱码',
  ocr_low_confidence: 'OCR 置信度偏低',
  high_math_density: '公式符号密集',
  scanned_pdf: '扫描图像型页面',
  broken_font_cmap: '字体编码异常',
  empty_text_layer: '缺少可用文本层',
  symbol_font_fallback: '符号字体回退',
}

const rawData = computed<Record<string, any>>(() => props.data || {})

const pageNumberLabel = computed(() => {
  const num = Number(rawData.value.page)
  return Number.isFinite(num) && num > 0 ? String(num) : '1'
})

const documentTitle = computed(() => String(rawData.value.title || '').trim())

const pageClassUpper = computed(() => String(rawData.value.page_class || '').trim().toUpperCase())

const pageClassLabel = computed(
  () => PAGE_CLASS_LABELS[pageClassUpper.value] || '待核验页面',
)

const sourceKey = computed(() => String(rawData.value.source || '').trim())

const engineBadgeText = computed(() => {
  if (sourceKey.value === 'vlm_inspector') return '150 DPI · 视觉模型复核'
  if (sourceKey.value === 'stored_page_images') return '150 DPI · 已存页面图像'
  if (sourceKey.value === 'page_chunks_fallback') return '文本层回退复核'
  return '150 DPI · 视觉页面复核'
})

const hasParseRisk = computed(() => rawData.value.parse_risk === true)

const isAuditHighlight = computed(
  () =>
    hasParseRisk.value ||
    sourceKey.value === 'vlm_inspector' ||
    pageClassUpper.value === 'SCAN' ||
    pageClassUpper.value === 'GARBLED' ||
    pageClassUpper.value === 'GRAPHIC',
)

const pageClassToneClass = computed(() => {
  if (pageClassUpper.value === 'GARBLED' || pageClassUpper.value === 'SCAN') {
    return 'is-terracotta'
  }
  if (pageClassUpper.value === 'TABLE' || pageClassUpper.value === 'GRAPHIC') {
    return 'is-ochre'
  }
  return 'is-sage'
})

const localizedRiskReasons = computed<string[]>(() => {
  const list = Array.isArray(rawData.value.risk_reasons) ? rawData.value.risk_reasons : []
  return list
    .map((item) => {
      const text = String(item || '').trim()
      if (!text) return ''
      if (text.startsWith('vision_inspector_error')) return '视觉模型复核异常（已回退至文本校验）'
      if (RISK_REASON_LABELS[text]) return RISK_REASON_LABELS[text]
      const canonical = formatRiskReasonZh(text).replace(/\b[a-z]+_[a-z_]+\b/g, '').trim()
      return canonical || '版面解析存在潜在失真'
    })
    .filter(Boolean)
})

const renderedImages = computed(() => {
  const urls = Array.isArray(rawData.value.image_urls) ? rawData.value.image_urls : []
  return urls
    .map((u, idx) => {
      const url = String(u || '').trim()
      if (!url) return null
      const imgHtml = sanitizeHTML(
        createSafeImage(url, `第 ${pageNumberLabel.value} 页视图 ${idx + 1}`, ''),
      )
      return { url, html: imgHtml }
    })
    .filter((item): item is { url: string; html: string } => Boolean(item))
})

function splitPipeRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '')
  return trimmed.split('|').map((cell) => cell.trim())
}

function isSeparatorLine(line: string): boolean {
  const trimmed = line.trim()
  return /^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?$/.test(trimmed)
}

function extractMarkdownTables(text: string): { prose: string; tables: ParsedTable[] } {
  const lines = text.split('\n')
  const proseLines: string[] = []
  const tables: ParsedTable[] = []

  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    const nextLine = lines[i + 1]
    if (line.includes('|') && nextLine !== undefined && isSeparatorLine(nextLine)) {
      const headers = splitPipeRow(line)
      const rows: string[][] = []
      i += 2
      while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') {
        rows.push(splitPipeRow(lines[i]))
        i += 1
      }
      tables.push({ headers, rows })
      continue
    }
    proseLines.push(line)
    i += 1
  }

  return {
    prose: proseLines.join('\n').trim(),
    tables,
  }
}

const summaryParsed = computed(() => {
  const raw = String(rawData.value.vision_summary || '').trim()
  if (!raw) return { prose: '', tables: [] as ParsedTable[] }
  // Localize simple English prefix labels returned by stored-page fallback without losing content.
  const localized = raw
    .replace(/^Captions:\s*/gm, '图注识别：')
    .replace(/^OCR:\s*/gm, '图像 OCR 摘录：')
  return extractMarkdownTables(localized)
})

const extractedTables = computed<ParsedTable[]>(() => {
  const explicit = Array.isArray(rawData.value.tables)
    ? (rawData.value.tables as Array<Record<string, any>>).map((tbl) => ({
        caption: typeof tbl.caption === 'string' ? tbl.caption : typeof tbl.title === 'string' ? tbl.title : undefined,
        headers: Array.isArray(tbl.headers || tbl.columns)
          ? (tbl.headers || tbl.columns).map((h: unknown) => String(h ?? ''))
          : [],
        rows: Array.isArray(tbl.rows)
          ? tbl.rows.map((r: unknown) =>
              Array.isArray(r) ? r.map((c) => String(c ?? '')) : [String(r ?? '')],
            )
          : [],
      }))
    : []
  const merged = [...explicit, ...summaryParsed.value.tables]
  return merged.filter((t) => t.headers.length > 0 || t.rows.length > 0)
})

const proseHtml = computed(() => {
  const prose = summaryParsed.value.prose
  if (!prose) return ''
  return sanitizeMarkdownHTML(safeMarkdownToHTML(prose))
})

const ocrText = computed(() => String(rawData.value.ocr_text || '').trim())
const textExcerpt = computed(() => String(rawData.value.text_excerpt || '').trim())
const hasRawTextLayer = computed(() => Boolean(ocrText.value || textExcerpt.value))

watch(
  () => rawData.value.page,
  () => {
    tablesExpanded.value = false
    textExpanded.value = false
  },
)

const hydrateImages = () => {
  nextTick(async () => {
    if (cardRef.value) {
      await hydrateProtectedFileImages(cardRef.value)
    }
  })
}

onMounted(hydrateImages)
onUpdated(hydrateImages)
</script>

<style lang="less" scoped>
.cc-vision-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
  padding: 12px 14px;
  border-radius: var(--cc-radius-card);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);

  &.is-audit-highlight {
    border: 1.5px solid color-mix(in srgb, var(--cc-terracotta) 48%, transparent);
    background: linear-gradient(
      180deg,
      color-mix(in srgb, var(--cc-terracotta-soft) 55%, var(--cc-card-bg)) 0%,
      var(--cc-card-bg) 52px
    );
  }
}

.cc-vision-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-vision-head__main {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.cc-vision-page-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.cc-vision-dpi-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
  border: 1px solid var(--cc-hairline);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-vision-class-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;

  &.is-sage {
    background: var(--cc-sage-pill);
    color: var(--cc-sage-ink);
  }

  &.is-ochre {
    background: var(--cc-ochre-pill);
    color: var(--cc-ochre-ink);
  }

  &.is-terracotta {
    background: var(--cc-terracotta-pill);
    color: var(--cc-terracotta-ink);
  }
}

.cc-vision-risk-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta);
  color: var(--cc-on-brand);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-vision-doc-title {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
  max-width: 280px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cc-vision-risk-reasons {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  padding: 6px 10px;
  border-radius: var(--app-radius-md);
  background: var(--cc-terracotta-soft);
}

.cc-vision-risk-reasons__label {
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-terracotta-ink);
}

.cc-vision-reason-tag {
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-vision-images {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: var(--app-space-2);
}

.cc-vision-figure {
  margin: 0;
  padding: 8px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-vision-figure__frame {
  display: flex;
  justify-content: center;
  align-items: center;
  overflow: hidden;
  border-radius: var(--app-radius-sm);
  background: var(--cc-card-bg);

  :deep(img) {
    display: block;
    max-width: 100%;
    max-height: 220px;
    object-fit: contain;
  }
}

.cc-vision-figure__cap {
  margin-top: 6px;
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  text-align: center;
}

.cc-vision-prose {
  padding: 10px 12px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-vision-section-label {
  margin-bottom: 4px;
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-vision-markdown {
  font-size: var(--app-text-xs);
  line-height: 1.65;
  color: var(--cc-ink-1);

  :deep(p) {
    margin: 4px 0;
  }

  :deep(p:first-child) {
    margin-top: 0;
  }

  :deep(p:last-child) {
    margin-bottom: 0;
  }
}

.cc-vision-drawer-block {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-vision-drawer-toggle {
  align-self: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-vision-caret {
  width: 11px;
  height: 11px;
  transition: transform var(--app-motion-fast) var(--app-ease-out);

  &.is-open {
    transform: rotate(180deg);
  }
}

.cc-vision-tables-list {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-vision-table-wrap {
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline);
  background: var(--cc-card-bg);
  overflow: hidden;
}

.cc-vision-table-caption {
  padding: 6px 10px;
  background: var(--cc-well-bg);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-ink-2);
}

.cc-vision-table-scroll {
  overflow-x: auto;
}

.cc-vision-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-xs);

  th,
  td {
    padding: 6px 10px;
    border-bottom: 1px solid var(--cc-hairline);
    text-align: left;
    color: var(--cc-ink-1);
    white-space: nowrap;
  }

  th {
    background: var(--cc-well-bg);
    color: var(--cc-ink-2);
    font-weight: 600;
  }

  tbody tr:last-child td {
    border-bottom: none;
  }
}

.cc-vision-text-drawer {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-vision-text-pane {
  padding: 8px 10px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-vision-text-pane__label {
  margin-bottom: 4px;
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-vision-text-pane__pre {
  margin: 0;
  max-height: 220px;
  overflow: auto;
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-1);
  white-space: pre-wrap;
  word-break: break-word;
}

@media (hover: hover) and (pointer: fine) {
  .cc-vision-drawer-toggle:hover {
    background: var(--cc-sage-well);
    color: var(--cc-sage-ink);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-vision-caret {
    transition: none;
  }
}
</style>
