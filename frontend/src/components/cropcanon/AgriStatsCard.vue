<template>
  <section class="cc-agristats-card cc-enter" aria-label="农业统计确定性查询结果">
    <!-- 顶部标题与口径控制条 -->
    <header class="cc-agristats-head">
      <div class="cc-agristats-head__meta">
        <div class="cc-agristats-pills">
          <span class="cc-agristats-eyebrow">DuckDB 确定性统计</span>
          <span v-if="cropLabel" class="cc-agristats-tag">{{ cropLabel }}</span>
          <span v-if="scopeLabel" class="cc-agristats-tag cc-agristats-tag--muted">{{ scopeLabel }}</span>
          <span v-if="operationLabel" class="cc-agristats-tag cc-agristats-tag--muted">{{ operationLabel }}</span>
        </div>
        <h3 class="cc-agristats-title cc-serif-title">{{ displayTitle }}</h3>
        <p v-if="displaySubtitle" class="cc-agristats-subtitle">{{ displaySubtitle }}</p>
      </div>

      <!-- 实时单位换算开关 -->
      <div v-if="hasYieldToggle || hasAreaToggle" class="cc-unit-controls" role="group" aria-label="农学计量单位切换">
        <button
          v-if="hasYieldToggle"
          type="button"
          class="cc-unit-pill cc-pressable"
          :class="{ 'is-converted': isYieldConverted }"
          :aria-pressed="isYieldConverted"
          title="按 1 吨/公顷 = 66.6667 公斤/亩 实时换算单产口径"
          @click="toggleYieldUnit"
        >
          <span class="cc-unit-pill__dim">单产</span>
          <span class="cc-unit-pill__val cc-tabular">
            {{ activeYieldUnit === 'ton_ha' ? '吨/公顷 (t/ha)' : '公斤/亩 (kg/mu)' }}
          </span>
          <span class="cc-unit-pill__swap" aria-hidden="true">⇄</span>
        </button>

        <button
          v-if="hasAreaToggle"
          type="button"
          class="cc-unit-pill cc-pressable"
          :class="{ 'is-converted': isAreaConverted }"
          :aria-pressed="isAreaConverted"
          title="按 1 千公顷 = 1.5 万亩 实时换算面积口径"
          @click="toggleAreaUnit"
        >
          <span class="cc-unit-pill__dim">面积</span>
          <span class="cc-unit-pill__val cc-tabular">
            {{ activeAreaUnit === 'kha' ? '千公顷' : '万亩' }}
          </span>
          <span class="cc-unit-pill__swap" aria-hidden="true">⇄</span>
        </button>
      </div>
    </header>

    <!-- 年份超范围提示 -->
    <div v-if="agristats.out_of_range" class="cc-agristats-notice" role="status">
      <span>
        {{
          agristats.source?.year_min && agristats.source?.year_max
            ? `请求年份超出当前统计表覆盖范围（可用年份：${agristats.source.year_min}–${agristats.source.year_max}）。`
            : '当前请求年份区间超出已注册统计表覆盖范围。'
        }}
      </span>
    </div>

    <!-- 最多 3 张核心指标卡片 -->
    <div v-if="heroKpis.length > 0" class="cc-kpi-grid" :style="{ '--kpi-cols': heroKpis.length }">
      <article v-for="(kpi, idx) in heroKpis" :key="kpi.key" class="cc-kpi-card cc-lift" :class="`cc-enter-stagger-${Math.min(idx + 1, 3)}`">
        <div class="cc-kpi-card__label">{{ kpi.label }}</div>
        <div class="cc-kpi-card__value cc-tabular">
          <span>{{ kpi.valueText }}</span>
          <span v-if="kpi.unit" class="cc-kpi-card__unit">{{ kpi.unit }}</span>
        </div>
        <div v-if="kpi.caption" class="cc-kpi-card__caption cc-tabular">{{ kpi.caption }}</div>
      </article>
    </div>

    <!-- 动画 SVG 图表区 -->
    <div v-if="chartPoints.length > 0 && activeSeries.length > 0" class="cc-chart-box">
      <div class="cc-chart-bar">
        <div class="cc-chart-legend">
          <span v-for="(s, sIdx) in activeSeries" :key="s.field" class="cc-chart-legend__item">
            <i class="cc-chart-legend__swatch" :class="`is-series-${sIdx}`" aria-hidden="true" />
            <span>{{ s.name }}</span>
            <span v-if="s.displayUnit" class="cc-chart-legend__unit">({{ s.displayUnit }})</span>
          </span>
        </div>
        <div v-if="activePoint" class="cc-chart-readout cc-tabular" role="status" aria-live="polite">
          <strong class="cc-chart-readout__x">{{ activePoint.label }}</strong>
          <span v-for="(val, vIdx) in activePoint.values" :key="val.field" class="cc-chart-readout__val" :class="`is-series-${vIdx}`">
            {{ val.name }} {{ val.formatted }}{{ val.unit ? ` ${val.unit}` : '' }}
          </span>
        </div>
      </div>

      <div class="cc-chart-stage" @mouseleave="hoveredIndex = null">
        <svg
          class="cc-chart-svg"
          :viewBox="`0 0 ${svgWidth} ${svgHeight}`"
          role="img"
          :aria-label="`${displayTitle} 统计图表`"
        >
          <!-- 水平网格线 -->
          <g v-for="tick in yGridTicks" :key="tick.ratio">
            <line
              :x1="padLeft"
              :x2="svgWidth - padRight"
              :y1="ratioToY(tick.ratio)"
              :y2="ratioToY(tick.ratio)"
              class="cc-svg-grid"
            />
            <text
              v-if="showYAxisLabels"
              :x="padLeft - 8"
              :y="ratioToY(tick.ratio) + 4"
              text-anchor="end"
              class="cc-svg-axis cc-tabular"
            >
              {{ tick.label }}
            </text>
          </g>

          <!-- 趋势平滑折线模式 -->
          <template v-if="isLineMode && chartPoints.length >= 2">
            <path
              v-for="(line, lIdx) in lineSeriesPaths"
              :key="`area-${line.field}`"
              :d="line.areaPath"
              class="cc-svg-area"
              :class="`is-series-${lIdx}`"
            />
            <path
              v-for="(line, lIdx) in lineSeriesPaths"
              :key="`line-${line.field}`"
              :d="line.linePath"
              fill="none"
              class="cc-svg-line"
              :class="`is-series-${lIdx}`"
            />
          </template>

          <!-- 各数据点分组（柱状图或折线交互热点） -->
          <g
            v-for="(pt, pIdx) in chartPoints"
            :key="`pt-${pIdx}`"
            class="cc-svg-group"
            :class="{ 'is-active': activeIndex === pIdx }"
            tabindex="0"
            role="button"
            :aria-label="pointAriaLabel(pt)"
            @mouseenter="hoveredIndex = pIdx; selectedIndex = pIdx"
            @focus="hoveredIndex = pIdx; selectedIndex = pIdx"
          >
            <rect
              :x="groupLeftX(pIdx)"
              :y="padTop - 8"
              :width="groupSlotWidth"
              :height="plotHeight + 14"
              rx="8"
              class="cc-svg-hover-well"
            />

            <!-- 柱状模式：成对或单柱 -->
            <template v-if="!isLineMode || chartPoints.length < 2">
              <template v-for="(val, sIdx) in pt.values" :key="val.field">
                <rect
                  v-if="val.y !== null"
                  :x="barX(pIdx, sIdx, pt.values.length)"
                  :y="val.y"
                  :width="barWidth(pt.values.length)"
                  :height="Math.max(3, plotBottom - val.y)"
                  rx="5"
                  class="cc-svg-bar"
                  :class="`is-series-${sIdx}`"
                  :style="{ animationDelay: `${pIdx * 32 + sIdx * 40}ms` }"
                />
              </template>
            </template>

            <!-- 折线模式圆点 -->
            <template v-else>
              <line
                v-if="activeIndex === pIdx"
                :x1="groupCenterX(pIdx)"
                :x2="groupCenterX(pIdx)"
                :y1="padTop"
                :y2="plotBottom"
                class="cc-svg-cursor"
              />
              <template v-for="(val, sIdx) in pt.values" :key="val.field">
                <circle
                  v-if="val.y !== null"
                  :cx="groupCenterX(pIdx)"
                  :cy="val.y"
                  :r="activeIndex === pIdx ? 5.5 : 4"
                  class="cc-svg-dot"
                  :class="`is-series-${sIdx}`"
                />
              </template>
            </template>

            <!-- X 轴标签 -->
            <text
              :x="groupCenterX(pIdx)"
              :y="plotBottom + 20"
              text-anchor="middle"
              class="cc-svg-xlabel cc-tabular"
            >
              {{ truncateLabel(pt.label, chartPoints.length > 7 ? 6 : 10) }}
            </text>
          </g>
        </svg>

        <!-- 悬停浮层提示卡 -->
        <div
          v-if="hoveredPoint"
          class="cc-chart-tooltip cc-tabular"
          :style="tooltipPositionStyle"
          role="tooltip"
        >
          <div class="cc-chart-tooltip__head">{{ hoveredPoint.label }}</div>
          <div v-for="(val, idx) in hoveredPoint.values" :key="val.field" class="cc-chart-tooltip__row">
            <span class="cc-chart-tooltip__dot" :class="`is-series-${idx}`" />
            <span class="cc-chart-tooltip__name">{{ val.name }}</span>
            <strong class="cc-chart-tooltip__num">{{ val.formatted }}{{ val.unit ? ` ${val.unit}` : '' }}</strong>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="!agristats.out_of_range && convertedRows.length === 0" class="cc-agristats-empty">
      当前查询条件下暂无符合统计口径的明细记录。
    </div>

    <!-- 底部出处与折叠明细开关 -->
    <footer class="cc-agristats-foot">
      <div class="cc-agristats-provenance">
        <span v-if="provenanceLabel" class="cc-agristats-provenance__src">来源：{{ provenanceLabel }}</span>
        <span v-if="yearSpanText" class="cc-agristats-provenance__years cc-tabular">年份覆盖：{{ yearSpanText }}</span>
      </div>

      <button
        type="button"
        class="cc-drawer-toggle cc-pressable"
        :aria-expanded="drawerOpen"
        @click="drawerOpen = !drawerOpen"
      >
        <span>{{ drawerOpen ? '收起数据明细' : `展开明细 (${convertedRows.length} 行)` }}</span>
        <svg class="cc-drawer-toggle__caret" :class="{ 'is-open': drawerOpen }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>
    </footer>

    <!-- 可折叠详情抽屉：数据表格 + 来源口径 + SQL 预览 -->
    <div v-if="drawerOpen" class="cc-agristats-drawer cc-enter">
      <div v-if="convertedRows.length > 0 && displayColumns.length > 0" class="cc-table-wrap">
        <table class="cc-stats-table">
          <thead>
            <tr>
              <th
                v-for="col in displayColumns"
                :key="col.key"
                :class="{ 'is-num': col.isNumeric }"
              >
                <span>{{ col.label }}</span>
                <span v-if="col.activeUnit" class="cc-th-unit">({{ col.activeUnit }})</span>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, rIdx) in convertedRows" :key="rIdx">
              <td
                v-for="col in displayColumns"
                :key="col.key"
                :class="{ 'is-num cc-tabular': col.isNumeric || col.key === 'year' }"
              >
                {{ formatCell(row[col.key], col) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="cc-audit-meta">
        <div v-if="tableNamesDisplay" class="cc-audit-row">
          <span class="cc-audit-row__key">数据表口径</span>
          <span class="cc-audit-row__val">{{ tableNamesDisplay }}</span>
        </div>
        <div v-if="agristats.source?.sources?.length" class="cc-audit-row">
          <span class="cc-audit-row__key">权威出处</span>
          <span class="cc-audit-row__val">{{ agristats.source.sources.join('；') }}</span>
        </div>
        <div v-if="agristats.join_path?.length" class="cc-audit-row">
          <span class="cc-audit-row__key">关联路径</span>
          <span class="cc-audit-row__val cc-audit-row__mono">{{ agristats.join_path.join(' → ') }}</span>
        </div>
        <div v-if="unitConversionNotes.length" class="cc-audit-row">
          <span class="cc-audit-row__key">单位换算</span>
          <span class="cc-audit-row__val cc-tabular">{{ unitConversionNotes.join('；') }}</span>
        </div>
      </div>

      <div v-if="agristats.sql" class="cc-sql-box">
        <div class="cc-sql-box__bar">
          <button
            type="button"
            class="cc-sql-toggle cc-pressable"
            :aria-expanded="sqlOpen"
            @click="sqlOpen = !sqlOpen"
          >
            <span>{{ sqlOpen ? '收起 DuckDB 查询语句' : '查看 DuckDB 可审计 SQL' }}</span>
          </button>
          <button
            v-if="sqlOpen"
            type="button"
            class="cc-sql-copy cc-pressable"
            @click="copySql"
          >
            复制 SQL
          </button>
        </div>
        <pre v-if="sqlOpen" class="cc-sql-pre">{{ agristats.sql }}</pre>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  CROP_DOMAIN_OPTIONS,
  type AgriStatsColumn,
  type AgriStatsResult,
} from '@/api/cropcanon'

const props = defineProps<{
  agristats: AgriStatsResult
}>()

type YieldUnitMode = 'ton_ha' | 'kg_mu'
type AreaUnitMode = 'kha' | 'wan_mu'

const SCOPE_LABELS: Record<string, string> = {
  china_province: '中国分省统计',
  asean_country: '东盟国家统计',
  global_country: '全球主要产区',
  crop_trade: '农产品贸易',
  crop_benchmark: '作物基准指标',
}

const OP_LABELS: Record<string, string> = {
  lookup: '指标查询',
  rank: '排序对比',
  compare: '多维对比',
  trend: '趋势变化',
  extremum: '极值检索',
  aggregate: '汇总统计',
}

const COLUMN_LABEL_FALLBACK: Record<string, string> = {
  year: '年份',
  province: '省份',
  country: '国家',
  region: '区域',
  crop: '作物',
  planted_area_kha: '播种面积',
  production_10kt: '总产量',
  yield: '单产',
  yield_t_ha: '单产',
  yield_kg_mu: '单产',
}

const METRIC_LABELS: Record<string, string> = {
  area: '播种面积',
  yield: '单产',
  production: '总产量',
  trade: '贸易量',
  export: '出口量',
  import: '进口量',
}

const cropMap = new Map(CROP_DOMAIN_OPTIONS.map((c) => [c.slug, c.labelZh]))

const drawerOpen = ref(false)
const sqlOpen = ref(false)
const hoveredIndex = ref<number | null>(null)
const selectedIndex = ref<number>(0)

function detectYieldKind(unit?: string): YieldUnitMode | null {
  const norm = String(unit || '').trim().toLowerCase()
  if (!norm) return null
  if (norm === '吨/公顷' || norm === 't/ha' || norm === '吨/公顷 (t/ha)') return 'ton_ha'
  if (norm === '公斤/亩' || norm === 'kg/mu' || norm === '公斤/亩 (kg/mu)') return 'kg_mu'
  return null
}

function detectAreaKind(unit?: string): AreaUnitMode | null {
  const norm = String(unit || '').trim().toLowerCase()
  if (!norm) return null
  if (norm === '千公顷' || norm === 'kha') return 'kha'
  if (norm === '万亩' || norm === '10k mu' || norm === '10k_mu') return 'wan_mu'
  return null
}

const allKnownUnits = computed<string[]>(() => {
  const list: string[] = []
  for (const col of props.agristats.columns || []) {
    if (col?.unit) list.push(col.unit)
  }
  if (props.agristats.units) {
    list.push(...Object.values(props.agristats.units))
  }
  if (props.agristats.chart_spec?.unit) {
    list.push(props.agristats.chart_spec.unit)
  }
  if (props.agristats.chart_spec?.units) {
    list.push(...Object.values(props.agristats.chart_spec.units))
  }
  for (const s of props.agristats.chart_spec?.series || []) {
    if (s?.unit) list.push(s.unit)
  }
  return list
})

const baseYieldUnit = computed<YieldUnitMode | null>(() => {
  for (const u of allKnownUnits.value) {
    const kind = detectYieldKind(u)
    if (kind) return kind
  }
  return null
})

const baseAreaUnit = computed<AreaUnitMode | null>(() => {
  for (const u of allKnownUnits.value) {
    const kind = detectAreaKind(u)
    if (kind) return kind
  }
  return null
})

const activeYieldUnit = ref<YieldUnitMode>('ton_ha')
const activeAreaUnit = ref<AreaUnitMode>('kha')

watch(
  () => props.agristats,
  () => {
    activeYieldUnit.value = baseYieldUnit.value ?? 'ton_ha'
    activeAreaUnit.value = baseAreaUnit.value ?? 'kha'
    hoveredIndex.value = null
    selectedIndex.value = 0
  },
  { immediate: true },
)

const hasYieldToggle = computed(() => baseYieldUnit.value !== null)
const hasAreaToggle = computed(() => baseAreaUnit.value !== null)
const isYieldConverted = computed(
  () => baseYieldUnit.value !== null && activeYieldUnit.value !== baseYieldUnit.value,
)
const isAreaConverted = computed(
  () => baseAreaUnit.value !== null && activeAreaUnit.value !== baseAreaUnit.value,
)

function toggleYieldUnit() {
  activeYieldUnit.value = activeYieldUnit.value === 'ton_ha' ? 'kg_mu' : 'ton_ha'
}

function toggleAreaUnit() {
  activeAreaUnit.value = activeAreaUnit.value === 'kha' ? 'wan_mu' : 'kha'
}

// Number(null) and Number(' ') are zero, but neither is an observation.
function metricNumber(raw: unknown): number {
  if (typeof raw === 'number') return raw
  return typeof raw === 'string' && raw.trim() ? Number(raw) : NaN
}

function convertNumericByUnit(raw: unknown, rawUnit?: string): { value: number | null; unit: string } {
  const baseUnit = String(rawUnit || '').trim()
  const num = metricNumber(raw)
  const yieldKind = detectYieldKind(baseUnit)
  if (yieldKind) {
    const target = activeYieldUnit.value
    const targetLabel = target === 'ton_ha' ? '吨/公顷' : '公斤/亩'
    if (!Number.isFinite(num)) return { value: null, unit: targetLabel }
    if (yieldKind === target) return { value: num, unit: targetLabel }
    // 1 t/ha = 1000 / 15 kg/mu (≈ 66.6667 kg/mu); 1 kg/mu = 0.015 t/ha
    const converted = target === 'kg_mu' ? (num * 1000) / 15 : num * 0.015
    return { value: converted, unit: targetLabel }
  }

  const areaKind = detectAreaKind(baseUnit)
  if (areaKind) {
    const target = activeAreaUnit.value
    const targetLabel = target === 'kha' ? '千公顷' : '万亩'
    if (!Number.isFinite(num)) return { value: null, unit: targetLabel }
    if (areaKind === target) return { value: num, unit: targetLabel }
    // 1 千公顷 = 1.5 万亩
    const converted = target === 'wan_mu' ? num * 1.5 : num / 1.5
    return { value: converted, unit: targetLabel }
  }

  return { value: Number.isFinite(num) ? num : null, unit: baseUnit }
}

function resolveActiveUnit(rawUnit?: string): string {
  const yieldKind = detectYieldKind(rawUnit)
  if (yieldKind) {
    return activeYieldUnit.value === 'ton_ha' ? '吨/公顷' : '公斤/亩'
  }
  const areaKind = detectAreaKind(rawUnit)
  if (areaKind) {
    return activeAreaUnit.value === 'kha' ? '千公顷' : '万亩'
  }
  return String(rawUnit || '').trim()
}

const rawColumns = computed<AgriStatsColumn[]>(() => {
  if (Array.isArray(props.agristats.columns) && props.agristats.columns.length > 0) {
    return props.agristats.columns
  }
  const firstRow = props.agristats.rows?.[0] || props.agristats.chart_spec?.data?.[0]
  if (!firstRow) return []
  return Object.keys(firstRow).map((key) => ({
    key,
    label: COLUMN_LABEL_FALLBACK[key] || key,
    unit: props.agristats.units?.[key] || props.agristats.chart_spec?.units?.[key] || '',
    type: typeof firstRow[key] === 'number' ? 'number' : 'string',
  }))
})

interface NormalizedColumn {
  key: string
  label: string
  rawUnit: string
  activeUnit: string
  type: string
  isNumeric: boolean
}

const displayColumns = computed<NormalizedColumn[]>(() =>
  rawColumns.value.map((col) => {
    const rawUnit = col.unit || props.agristats.units?.[col.key] || props.agristats.chart_spec?.units?.[col.key] || ''
    const isNumeric = col.type === 'number' || (col.type === 'integer' && col.key !== 'year')
    return {
      key: col.key,
      label: col.label || COLUMN_LABEL_FALLBACK[col.key] || col.key,
      rawUnit,
      activeUnit: resolveActiveUnit(rawUnit),
      type: col.type,
      isNumeric,
    }
  }),
)

const rawRows = computed<Array<Record<string, any>>>(() => {
  if (Array.isArray(props.agristats.rows) && props.agristats.rows.length > 0) {
    return props.agristats.rows
  }
  if (Array.isArray(props.agristats.chart_spec?.data)) {
    return props.agristats.chart_spec!.data!
  }
  return []
})

const convertedRows = computed<Array<Record<string, any>>>(() => {
  const unitByKey = new Map(displayColumns.value.map((c) => [c.key, c.rawUnit]))
  return rawRows.value.map((row) => {
    const next: Record<string, any> = { ...row }
    for (const [key, rawUnit] of unitByKey.entries()) {
      if (detectYieldKind(rawUnit) || detectAreaKind(rawUnit)) {
        const res = convertNumericByUnit(row[key], rawUnit)
        if (res.value !== null) {
          next[key] = res.value
        }
      }
    }
    return next
  })
})

const cropLabel = computed(() => {
  const raw = String(props.agristats.crop || '').trim().toLowerCase()
  if (!raw) return ''
  return cropMap.get(raw) || props.agristats.crop || ''
})

const scopeLabel = computed(() => {
  const raw = String(props.agristats.scope || '').trim()
  return raw ? SCOPE_LABELS[raw] || '' : ''
})

const operationLabel = computed(() => {
  const raw = String(props.agristats.operation || '').trim()
  return raw ? OP_LABELS[raw] || '' : ''
})

const displayTitle = computed(() => {
  if (props.agristats.chart_spec?.title) return props.agristats.chart_spec.title
  if (props.agristats.query) return props.agristats.query
  return '农业统计确定性查询结果'
})

const displaySubtitle = computed(() => {
  if (props.agristats.chart_spec?.subtitle) return props.agristats.chart_spec.subtitle
  const names = props.agristats.source?.display_names
  if (names?.length) return `统计口径：${names.join(' + ')}`
  return ''
})

const provenanceLabel = computed(() => {
  const src = props.agristats.source
  if (src?.sources?.length) return src.sources.join('；')
  if (src?.display_names?.length) return src.display_names.join(' + ')
  return ''
})

const tableNamesDisplay = computed(() => {
  const src = props.agristats.source
  if (src?.display_names?.length) return src.display_names.join(' + ')
  if (props.agristats.tables_used?.length) return props.agristats.tables_used.join('、')
  return ''
})

const yearSpanText = computed(() => {
  const src = props.agristats.source
  if (!src?.year_min || !src?.year_max) return src?.requested_year_span || ''
  const base = `${src.year_min}–${src.year_max}`
  return src.requested_year_span ? `${base}（当前查询：${src.requested_year_span}）` : base
})

const unitConversionNotes = computed<string[]>(() => {
  const records = props.agristats.unit_conversions || []
  return records.map((item) => {
    const metric = METRIC_LABELS[String(item.metric || '').toLowerCase()] || '指标换算'
    return `${metric}：${item.from_unit} → ${item.to_unit}`
  })
})

function formatNumeric(val: unknown, isInteger = false): string {
  const n = metricNumber(val)
  if (!Number.isFinite(n)) return '—'
  if (isInteger || (Math.abs(n) >= 1 && Math.abs(n - Math.round(n)) < 1e-6)) {
    return Math.round(n).toLocaleString('zh-CN')
  }
  const abs = Math.abs(n)
  const decimals = abs >= 100 ? 1 : abs >= 10 ? 2 : 2
  return n.toLocaleString('zh-CN', {
    minimumFractionDigits: 0,
    maximumFractionDigits: decimals,
  })
}

function formatXValue(raw: unknown): string {
  if (raw === null || raw === undefined || raw === '') return '—'
  const str = String(raw)
  const mappedCrop = cropMap.get(str.toLowerCase())
  return mappedCrop || str
}

function formatCell(raw: unknown, col: NormalizedColumn): string {
  if (raw === null || raw === undefined || raw === '') return '—'
  if (col.key === 'year') return String(Math.round(Number(raw) || 0) || raw)
  if (col.key === 'crop') return formatXValue(raw)
  if (col.isNumeric) return formatNumeric(raw, col.type === 'integer')
  return String(raw)
}

const xFieldKey = computed(() => {
  if (props.agristats.chart_spec?.x_field) return props.agristats.chart_spec.x_field
  const regionCol = displayColumns.value.find((c) =>
    ['province', 'country', 'region'].includes(c.key),
  )
  if (regionCol) return regionCol.key
  const stringCol = displayColumns.value.find((c) => !c.isNumeric)
  return stringCol?.key || displayColumns.value[0]?.key || ''
})

function rowLabel(row: Record<string, any>): string {
  const primary = formatXValue(row[xFieldKey.value])
  if (xFieldKey.value !== 'year' && row.year !== undefined && row.year !== null) {
    const distinctYears = new Set(convertedRows.value.map((r) => r.year).filter(Boolean))
    if (distinctYears.size > 1) return `${primary} · ${row.year}`
  }
  return primary
}

interface HeroKpiItem {
  key: string
  label: string
  valueText: string
  unit: string
  caption: string
}

const heroKpis = computed<HeroKpiItem[]>(() => {
  const rows = convertedRows.value
  const metrics = displayColumns.value.filter((c) => c.isNumeric)
  if (rows.length === 0 || metrics.length === 0) return []

  if (rows.length === 1) {
    const row = rows[0]
    const entity = rowLabel(row)
    return metrics.slice(0, 3).map((col) => ({
      key: col.key,
      label: col.label,
      valueText: formatNumeric(row[col.key], col.type === 'integer'),
      unit: col.activeUnit,
      caption: entity !== '—' ? entity : '',
    }))
  }

  if (metrics.length >= 2) {
    return metrics.slice(0, 3).map((col) => {
      const valid = rows
        .map((r) => ({ row: r, val: metricNumber(r[col.key]) }))
        .filter((item) => Number.isFinite(item.val))
      if (valid.length === 0) {
        return { key: col.key, label: col.label, valueText: '—', unit: col.activeUnit, caption: '' }
      }
      if (props.agristats.operation === 'trend') {
        const latest = valid[valid.length - 1]
        const first = valid[0]
        const pct = valid.length > 1 && first.val !== 0 ? ((latest.val - first.val) / Math.abs(first.val)) * 100 : null
        const deltaCaption =
          pct !== null ? `较 ${rowLabel(first.row)} ${pct >= 0 ? '+' : ''}${pct.toFixed(1)}%` : rowLabel(latest.row)
        return {
          key: col.key,
          label: `${col.label}（最新）`,
          valueText: formatNumeric(latest.val, col.type === 'integer'),
          unit: col.activeUnit,
          caption: deltaCaption,
        }
      }
      const best = valid.reduce((acc, cur) => (cur.val > acc.val ? cur : acc), valid[0])
      return {
        key: col.key,
        label: `${col.label}（最高）`,
        valueText: formatNumeric(best.val, col.type === 'integer'),
        unit: col.activeUnit,
        caption: `${rowLabel(best.row)} · 共 ${valid.length} 项`,
      }
    })
  }

  // 单指标多行：输出 最高 / 最低 / 均值（或趋势首尾变化）
  const col = metrics[0]
  const valid = rows
    .map((r) => ({ row: r, val: metricNumber(r[col.key]) }))
    .filter((item) => Number.isFinite(item.val))
  if (valid.length === 0) return []

  const maxItem = valid.reduce((acc, cur) => (cur.val > acc.val ? cur : acc), valid[0])
  const minItem = valid.reduce((acc, cur) => (cur.val < acc.val ? cur : acc), valid[0])
  const avg = valid.reduce((sum, cur) => sum + cur.val, 0) / valid.length

  if (props.agristats.operation === 'trend' && valid.length >= 2) {
    const first = valid[0]
    const latest = valid[valid.length - 1]
    const pct = first.val !== 0 ? ((latest.val - first.val) / Math.abs(first.val)) * 100 : null
    return [
      {
        key: `${col.key}-latest`,
        label: `最新${col.label}`,
        valueText: formatNumeric(latest.val, col.type === 'integer'),
        unit: col.activeUnit,
        caption: `${rowLabel(latest.row)}`,
      },
      {
        key: `${col.key}-delta`,
        label: '区间累计变化',
        valueText: pct === null ? '—' : `${pct >= 0 ? '+' : ''}${pct.toFixed(1)}%`,
        unit: '',
        caption: `${rowLabel(first.row)} → ${rowLabel(latest.row)}`,
      },
      {
        key: `${col.key}-avg`,
        label: `区间均值`,
        valueText: formatNumeric(avg),
        unit: col.activeUnit,
        caption: `峰值 ${formatNumeric(maxItem.val)} (${rowLabel(maxItem.row)})`,
      },
    ]
  }

  return [
    {
      key: `${col.key}-max`,
      label: `最高${col.label}`,
      valueText: formatNumeric(maxItem.val, col.type === 'integer'),
      unit: col.activeUnit,
      caption: rowLabel(maxItem.row),
    },
    {
      key: `${col.key}-min`,
      label: `最低${col.label}`,
      valueText: formatNumeric(minItem.val, col.type === 'integer'),
      unit: col.activeUnit,
      caption: rowLabel(minItem.row),
    },
    {
      key: `${col.key}-avg`,
      label: `平均${col.label}`,
      valueText: formatNumeric(avg),
      unit: col.activeUnit,
      caption: `样本数 ${valid.length} 条`,
    },
  ]
})

interface NormalizedSeries {
  name: string
  field: string
  rawUnit: string
  displayUnit: string
  type: 'bar' | 'line'
  isInteger: boolean
}

const activeSeries = computed<NormalizedSeries[]>(() => {
  const colMap = new Map(displayColumns.value.map((c) => [c.key, c]))
  const specSeries = props.agristats.chart_spec?.series
  if (Array.isArray(specSeries) && specSeries.length > 0) {
    return specSeries.slice(0, 3).map((s) => {
      const col = colMap.get(s.field)
      const rawUnit = s.unit || col?.rawUnit || props.agristats.chart_spec?.units?.[s.field] || props.agristats.chart_spec?.unit || ''
      return {
        name: s.name || col?.label || s.field,
        field: s.field,
        rawUnit,
        displayUnit: resolveActiveUnit(rawUnit),
        type: s.type === 'line' ? 'line' : 'bar',
        isInteger: col?.type === 'integer',
      }
    })
  }
  return displayColumns.value
    .filter((c) => c.isNumeric)
    .slice(0, 3)
    .map((c) => ({
      name: c.label,
      field: c.key,
      rawUnit: c.rawUnit,
      displayUnit: c.activeUnit,
      type: props.agristats.operation === 'trend' ? 'line' : 'bar',
      isInteger: c.type === 'integer',
    }))
})

const isLineMode = computed(() => {
  const type = props.agristats.chart_spec?.chart_type
  if (type === 'line' || type === 'trend') return true
  return activeSeries.value.length > 0 && activeSeries.value.every((s) => s.type === 'line')
})

const hasMixedUnits = computed(() => {
  const units = new Set(activeSeries.value.map((s) => s.displayUnit || s.field))
  return activeSeries.value.length > 1 && units.size > 1
})

const svgWidth = 740
const svgHeight = 236
const padLeft = 56
const padRight = 24
const padTop = 22
const plotBottom = 194
const plotHeight = plotBottom - padTop

const chartSourceRows = computed(() => convertedRows.value.slice(0, 12))

const seriesMaxValues = computed<number[]>(() => {
  const rows = chartSourceRows.value
  const series = activeSeries.value
  if (!hasMixedUnits.value) {
    let globalMax = 0
    for (const row of rows) {
      for (const s of series) {
        const v = metricNumber(row[s.field])
        if (Number.isFinite(v) && v > globalMax) globalMax = v
      }
    }
    const safeMax = globalMax > 0 ? globalMax * 1.12 : 1
    return series.map(() => safeMax)
  }
  return series.map((s) => {
    let localMax = 0
    for (const row of rows) {
      const v = metricNumber(row[s.field])
      if (Number.isFinite(v) && v > localMax) localMax = v
    }
    return localMax > 0 ? localMax * 1.12 : 1
  })
})

const showYAxisLabels = computed(() => !hasMixedUnits.value && activeSeries.value.length > 0)

const yGridTicks = computed(() => {
  const ratios = [1, 0.75, 0.5, 0.25, 0]
  const maxVal = seriesMaxValues.value[0] || 1
  return ratios.map((ratio) => ({
    ratio,
    label: formatNumeric(maxVal * ratio),
  }))
})

function ratioToY(ratio: number): number {
  const clamped = Math.max(0, Math.min(1, ratio))
  return plotBottom - clamped * plotHeight
}

const groupSlotWidth = computed(() => {
  const count = Math.max(1, chartSourceRows.value.length)
  return (svgWidth - padLeft - padRight) / count
})

function groupLeftX(index: number): number {
  return padLeft + index * groupSlotWidth.value
}

function groupCenterX(index: number): number {
  return groupLeftX(index) + groupSlotWidth.value / 2
}

function barWidth(seriesCount: number): number {
  const slot = groupSlotWidth.value
  const maxSingle = seriesCount === 1 ? 38 : seriesCount === 2 ? 24 : 18
  const fitted = Math.floor((slot * 0.64) / Math.max(1, seriesCount))
  return Math.max(10, Math.min(maxSingle, fitted))
}

function barX(groupIdx: number, seriesIdx: number, seriesCount: number): number {
  const w = barWidth(seriesCount)
  const gap = seriesCount > 1 ? 5 : 0
  const totalW = seriesCount * w + (seriesCount - 1) * gap
  return groupCenterX(groupIdx) - totalW / 2 + seriesIdx * (w + gap)
}

interface ChartPointValue {
  field: string
  name: string
  formatted: string
  unit: string
  y: number | null
}

interface ChartPoint {
  label: string
  values: ChartPointValue[]
}

const chartPoints = computed<ChartPoint[]>(() => {
  const rows = chartSourceRows.value
  const series = activeSeries.value
  const maxList = seriesMaxValues.value
  return rows.map((row) => ({
    label: rowLabel(row),
    values: series.map((s, sIdx) => {
      const raw = metricNumber(row[s.field])
      return {
        field: s.field,
        name: s.name,
        formatted: formatNumeric(raw, s.isInteger),
        unit: Number.isFinite(raw) ? s.displayUnit : '',
        y: Number.isFinite(raw) ? ratioToY(raw / maxList[sIdx]) : null,
      }
    }),
  }))
})

function buildSmoothLinePath(pts: Array<{ x: number; y: number }>): string {
  if (pts.length === 0) return ''
  if (pts.length === 1) return `M ${pts[0].x} ${pts[0].y}`
  let d = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[i]
    const p1 = pts[i + 1]
    const midX = (p0.x + p1.x) / 2
    d += ` C ${midX.toFixed(1)} ${p0.y.toFixed(1)}, ${midX.toFixed(1)} ${p1.y.toFixed(1)}, ${p1.x.toFixed(1)} ${p1.y.toFixed(1)}`
  }
  return d
}

const lineSeriesPaths = computed(() => {
  if (!isLineMode.value || chartPoints.value.length < 2) return []
  return activeSeries.value.map((s, sIdx) => {
    const segments: Array<Array<{ x: number; y: number }>> = [[]]
    chartPoints.value.forEach((pt, pIdx) => {
      const y = pt.values[sIdx].y
      if (y === null) segments.push([])
      else segments[segments.length - 1].push({ x: groupCenterX(pIdx), y })
    })
    const lines: string[] = []
    const areas: string[] = []
    for (const coords of segments) {
      if (coords.length < 2) continue // Isolated observations are drawn as dots.
      const line = buildSmoothLinePath(coords)
      lines.push(line)
      areas.push(`${line} L ${coords[coords.length - 1].x.toFixed(1)} ${plotBottom} L ${coords[0].x.toFixed(1)} ${plotBottom} Z`)
    }
    return { field: s.field, linePath: lines.join(' '), areaPath: areas.join(' ') }
  })
})

const activeIndex = computed(() => {
  if (hoveredIndex.value !== null && chartPoints.value[hoveredIndex.value]) return hoveredIndex.value
  return chartPoints.value[selectedIndex.value] ? selectedIndex.value : 0
})

const activePoint = computed(() => chartPoints.value[activeIndex.value] ?? null)
const hoveredPoint = computed(() =>
  hoveredIndex.value !== null ? chartPoints.value[hoveredIndex.value] ?? null : null,
)

const tooltipPositionStyle = computed(() => {
  if (hoveredIndex.value === null) return {}
  const pct = (groupCenterX(hoveredIndex.value) / svgWidth) * 100
  const clamped = Math.max(22, Math.min(78, pct))
  return {
    left: `${clamped}%`,
  }
})

function pointAriaLabel(pt: ChartPoint): string {
  const details = pt.values
    .map((v) => `${v.name} ${v.formatted}${v.unit ? ` ${v.unit}` : ''}`)
    .join('，')
  return `${pt.label}：${details}`
}

function truncateLabel(text: string, maxLen: number): string {
  if (!text) return ''
  return text.length > maxLen ? `${text.slice(0, maxLen)}…` : text
}

async function copySql() {
  if (!props.agristats.sql) return
  try {
    await navigator.clipboard.writeText(props.agristats.sql)
    MessagePlugin.success('已复制 SQL 语句')
  } catch {
    MessagePlugin.warning('复制失败，请手动选取 SQL 内容')
  }
}
</script>

<style lang="less" scoped>
.cc-agristats-card {
  margin: var(--app-space-2) 0;
  padding: var(--app-space-4) var(--app-space-5);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-paper);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-agristats-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-agristats-head__meta {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  min-width: 0;
  flex: 1;
}

.cc-agristats-pills {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.cc-agristats-eyebrow {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-agristats-tag {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-1);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-agristats-tag--muted {
  color: var(--cc-ink-2);
}

.cc-agristats-title {
  margin: 0;
  font-size: var(--app-text-xl);
  line-height: 1.35;
  color: var(--cc-ink-1);
}

.cc-agristats-subtitle {
  margin: 0;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  line-height: 1.5;
}

.cc-unit-controls {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-unit-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border: 1px solid var(--cc-hairline-strong);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-1);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  cursor: pointer;

  &.is-converted {
    background: var(--cc-terracotta-soft);
    border-color: color-mix(in srgb, var(--cc-terracotta) 36%, transparent);
    color: var(--cc-terracotta-ink);
  }
}

.cc-unit-pill__dim {
  color: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

.cc-unit-pill.is-converted .cc-unit-pill__dim {
  color: var(--cc-terracotta-ink);
}

.cc-unit-pill__val {
  font-weight: 600;
}

.cc-unit-pill__swap {
  font-size: var(--app-text-2xs);
  opacity: 0.72;
}

.cc-agristats-notice {
  padding: 8px 12px;
  border-radius: var(--app-radius-md);
  background: var(--cc-terracotta-soft);
  border: 1px solid color-mix(in srgb, var(--cc-terracotta) 28%, transparent);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-xs);
  line-height: 1.5;
}

.cc-kpi-grid {
  display: grid;
  grid-template-columns: repeat(var(--kpi-cols, 3), minmax(0, 1fr));
  gap: var(--app-space-3);
}

.cc-kpi-card {
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.cc-kpi-card__label {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cc-kpi-card__value {
  display: flex;
  align-items: baseline;
  gap: 4px;
  font-size: var(--app-text-2xl);
  font-weight: 700;
  color: var(--cc-ink-1);
  line-height: 1.2;
}

.cc-kpi-card__unit {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--cc-ink-2);
}

.cc-kpi-card__caption {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cc-chart-box {
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-chart-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-chart-legend {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  flex-wrap: wrap;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-chart-legend__item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.cc-chart-legend__swatch {
  width: 10px;
  height: 10px;
  border-radius: var(--app-radius-xs);
  display: inline-block;

  &.is-series-0 {
    background: var(--td-brand-color);
  }
  &.is-series-1 {
    background: var(--cc-terracotta);
  }
  &.is-series-2 {
    background: var(--app-accent-blue);
  }
}

.cc-chart-legend__unit {
  color: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

.cc-chart-readout {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-chart-readout__x {
  color: var(--cc-ink-1);
}

.cc-chart-readout__val.is-series-0 {
  color: var(--td-brand-color);
}
.cc-chart-readout__val.is-series-1 {
  color: var(--cc-terracotta-ink);
}
.cc-chart-readout__val.is-series-2 {
  color: var(--app-accent-blue);
}

.cc-chart-stage {
  position: relative;
  width: 100%;
  overflow-x: auto;
}

.cc-chart-svg {
  width: 100%;
  min-width: 460px;
  height: auto;
  display: block;
}

.cc-svg-grid {
  stroke: var(--cc-hairline-strong);
  stroke-dasharray: 3 3;
  stroke-width: 1;
}

.cc-svg-axis {
  fill: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

.cc-svg-group {
  cursor: pointer;
  outline: none;
}

.cc-svg-hover-well {
  fill: transparent;
  transition: fill var(--app-motion-fast) var(--app-ease-out);
}

.cc-svg-group.is-active .cc-svg-hover-well {
  fill: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
}

.cc-svg-bar {
  transform-box: fill-box;
  transform-origin: center bottom;
  animation: cc-bar-rise var(--app-motion-slow) var(--app-ease-out) both;

  &.is-series-0 {
    fill: var(--td-brand-color);
  }
  &.is-series-1 {
    fill: var(--cc-terracotta);
  }
  &.is-series-2 {
    fill: var(--app-accent-blue);
  }
}

.cc-svg-line {
  stroke-width: 2.5;
  stroke-linecap: round;
  stroke-linejoin: round;
  animation: cc-line-draw var(--app-motion-slow) var(--app-ease-out) both;

  &.is-series-0 {
    stroke: var(--td-brand-color);
  }
  &.is-series-1 {
    stroke: var(--cc-terracotta);
  }
  &.is-series-2 {
    stroke: var(--app-accent-blue);
  }
}

.cc-svg-area {
  opacity: 0.14;

  &.is-series-0 {
    fill: var(--td-brand-color);
  }
  &.is-series-1 {
    fill: var(--cc-terracotta);
  }
  &.is-series-2 {
    fill: var(--app-accent-blue);
  }
}

.cc-svg-cursor {
  stroke: var(--cc-hairline-strong);
  stroke-width: 1;
  stroke-dasharray: 3 3;
}

.cc-svg-dot {
  stroke: var(--cc-card-bg);
  stroke-width: 2;

  &.is-series-0 {
    fill: var(--td-brand-color);
  }
  &.is-series-1 {
    fill: var(--cc-terracotta);
  }
  &.is-series-2 {
    fill: var(--app-accent-blue);
  }
}

.cc-svg-xlabel {
  fill: var(--cc-ink-1);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-chart-tooltip {
  position: absolute;
  top: 8px;
  transform: translateX(-50%);
  pointer-events: none;
  z-index: 2;
  min-width: 150px;
  padding: 8px 10px;
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline-strong);
  box-shadow: var(--cc-shadow-float);
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: var(--app-text-xs);
}

.cc-chart-tooltip__head {
  font-weight: 600;
  color: var(--cc-ink-1);
  border-bottom: 1px solid var(--cc-hairline);
  padding-bottom: 3px;
}

.cc-chart-tooltip__row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.cc-chart-tooltip__dot {
  width: 7px;
  height: 7px;
  border-radius: var(--app-radius-pill);
  flex-shrink: 0;

  &.is-series-0 {
    background: var(--td-brand-color);
  }
  &.is-series-1 {
    background: var(--cc-terracotta);
  }
  &.is-series-2 {
    background: var(--app-accent-blue);
  }
}

.cc-chart-tooltip__name {
  color: var(--cc-ink-2);
}

.cc-chart-tooltip__num {
  margin-left: auto;
  color: var(--cc-ink-1);
}

.cc-agristats-empty {
  padding: var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-3);
}

.cc-agristats-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-agristats-provenance {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  flex-wrap: wrap;
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-drawer-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-drawer-toggle__caret {
  width: 11px;
  height: 11px;
  transition: transform var(--app-motion-fast) var(--app-ease-out);

  &.is-open {
    transform: rotate(180deg);
  }
}

.cc-agristats-drawer {
  padding-top: var(--app-space-3);
  border-top: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.cc-table-wrap {
  width: 100%;
  overflow-x: auto;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline);
  background: var(--cc-card-bg);
}

.cc-stats-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-xs);
  text-align: left;

  th {
    padding: 8px 12px;
    background: var(--cc-sage-well);
    color: var(--cc-ink-1);
    font-weight: 600;
    border-bottom: 1px solid var(--cc-hairline);
    white-space: nowrap;
  }

  td {
    padding: 8px 12px;
    border-bottom: 1px solid var(--cc-hairline);
    color: var(--cc-ink-1);
    white-space: nowrap;
  }

  th.is-num,
  td.is-num {
    text-align: right;
  }

  tbody tr:last-child td {
    border-bottom: 0;
  }
}

.cc-th-unit {
  margin-left: 3px;
  color: var(--cc-ink-3);
  font-weight: 400;
}

.cc-audit-meta {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
}

.cc-audit-row {
  display: flex;
  align-items: baseline;
  gap: var(--app-space-2);
  font-size: var(--app-text-xs);
  line-height: 1.5;
}

.cc-audit-row__key {
  color: var(--cc-ink-3);
  font-weight: 600;
  flex-shrink: 0;
  min-width: 68px;
}

.cc-audit-row__val {
  color: var(--cc-ink-2);
  word-break: break-word;
}

.cc-audit-row__mono {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
}

.cc-sql-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-sql-box__bar {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
}

.cc-sql-toggle,
.cc-sql-copy {
  padding: 3px 10px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  cursor: pointer;
}

.cc-sql-pre {
  margin: 0;
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  line-height: 1.55;
  color: var(--cc-ink-1);
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-word;
}

@media (hover: hover) and (pointer: fine) {
  .cc-unit-pill:hover:not(.is-converted),
  .cc-drawer-toggle:hover,
  .cc-sql-toggle:hover,
  .cc-sql-copy:hover {
    background: var(--cc-sage-well);
    color: var(--cc-ink-1);
  }

  .cc-svg-group:hover .cc-svg-hover-well {
    fill: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  }
}

@media (max-width: 640px) {
  .cc-kpi-grid {
    grid-template-columns: 1fr;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-svg-bar,
  .cc-svg-line {
    animation: none;
  }

  .cc-svg-hover-well,
  .cc-drawer-toggle__caret {
    transition: none;
  }
}
</style>
