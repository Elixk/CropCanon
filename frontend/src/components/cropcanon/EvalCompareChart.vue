<template>
  <section class="cc-compare-panel cc-enter">
    <header class="cc-compare-panel__header">
      <div class="cc-compare-panel__heading">
        <div class="cc-compare-panel__eyebrow">跨版本回归实验室</div>
        <h3 class="cc-compare-panel__title cc-serif-title">基线版本与目标版本指标对比</h3>
        <p class="cc-compare-panel__sub">
          <span>基线：</span>
          <strong class="cc-tabular">{{ comparison.base_version_tag || comparison.base_run_id }}</strong>
          <span class="cc-compare-panel__arrow" aria-hidden="true">→</span>
          <span>目标：</span>
          <strong class="cc-tabular">{{ comparison.target_version_tag || comparison.target_run_id }}</strong>
          <span v-if="comparison.dataset_id" class="cc-compare-panel__dataset">
            · 数据集 {{ comparison.dataset_id }}
          </span>
        </p>
      </div>

      <div class="cc-compare-panel__summary-pills">
        <span class="cc-summary-pill cc-summary-pill--improved cc-tabular">
          正向改进 {{ comparison.improved_case_count }} 题
        </span>
        <span
          class="cc-summary-pill cc-tabular"
          :class="comparison.regressed_case_count > 0 ? 'cc-summary-pill--regressed' : 'cc-summary-pill--neutral'"
        >
          回归退化 {{ comparison.regressed_case_count }} 题
        </span>
      </div>
    </header>

    <!-- 图例与悬停读数条 -->
    <div class="cc-compare-panel__toolbar">
      <div class="cc-chart-legend" aria-label="图表图例">
        <span class="cc-chart-legend__item">
          <i class="cc-chart-legend__swatch cc-chart-legend__swatch--base" aria-hidden="true" />
          基线版本 ({{ comparison.base_version_tag || shortId(comparison.base_run_id) }})
        </span>
        <span class="cc-chart-legend__item">
          <i class="cc-chart-legend__swatch cc-chart-legend__swatch--target" aria-hidden="true" />
          目标版本 ({{ comparison.target_version_tag || shortId(comparison.target_run_id) }})
        </span>
      </div>

      <div v-if="activeBar" class="cc-chart-readout cc-tabular" role="status" aria-live="polite">
        <span class="cc-chart-readout__name">{{ activeBar.label }}</span>
        <span>基线 {{ activeBar.baseDisplay }}</span>
        <span>目标 {{ activeBar.targetDisplay }}</span>
        <span class="cc-delta-badge" :class="`cc-delta-badge--${activeBar.delta.direction}`">
          {{ activeBar.delta.text }}
        </span>
      </div>
    </div>

    <!-- 成对纵向柱状 SVG 图 -->
    <div class="cc-chart-stage">
      <svg
        class="cc-chart-svg"
        viewBox="0 0 780 264"
        role="img"
        aria-label="跨版本农学核心评测指标成对柱状对比图"
      >
        <!-- 水平参考网格线 -->
        <g v-for="tick in yTicks" :key="tick.pct">
          <line
            :x1="chartLeft"
            :x2="chartRight"
            :y1="pctToY(tick.pct)"
            :y2="pctToY(tick.pct)"
            class="cc-chart-svg__grid"
          />
          <text
            :x="chartLeft - 10"
            :y="pctToY(tick.pct) + 4"
            text-anchor="end"
            class="cc-chart-svg__axis-label cc-tabular"
          >
            {{ tick.label }}
          </text>
        </g>

        <!-- 各指标成对柱 -->
        <g
          v-for="(bar, idx) in metricBars"
          :key="bar.key"
          class="cc-chart-svg__group"
          :class="{ 'is-active': activeIndex === idx }"
          tabindex="0"
          role="button"
          :aria-label="`${bar.label}：基线 ${bar.baseDisplay}，目标 ${bar.targetDisplay}，变化 ${bar.delta.text}`"
          @mouseenter="activeIndex = idx"
          @focus="activeIndex = idx"
        >
          <!-- 悬停背景槽 -->
          <rect
            :x="groupCenterX(idx) - 56"
            :y="chartTop - 16"
            width="112"
            :height="chartBottom - chartTop + 22"
            rx="10"
            class="cc-chart-svg__hover-well"
          />

          <!-- 顶部差值徽标 -->
          <rect
            :x="groupCenterX(idx) - 34"
            :y="Math.min(pctToY(bar.basePercent), pctToY(bar.targetPercent)) - 26"
            width="68"
            height="19"
            rx="9.5"
            class="cc-chart-svg__delta-pill"
            :class="`is-${bar.delta.direction}`"
          />
          <text
            :x="groupCenterX(idx)"
            :y="Math.min(pctToY(bar.basePercent), pctToY(bar.targetPercent)) - 13"
            text-anchor="middle"
            class="cc-chart-svg__delta-text cc-tabular"
            :class="`is-${bar.delta.direction}`"
          >
            {{ bar.delta.text }}
          </text>

          <!-- 基线柱 -->
          <rect
            :x="groupCenterX(idx) - barWidth - barGap / 2"
            :y="pctToY(bar.basePercent)"
            :width="barWidth"
            :height="Math.max(3, chartBottom - pctToY(bar.basePercent))"
            rx="6"
            class="cc-chart-svg__bar cc-chart-svg__bar--base"
            :style="{ animationDelay: `${idx * 35}ms` }"
          />

          <!-- 目标柱（深松苔品牌色） -->
          <rect
            :x="groupCenterX(idx) + barGap / 2"
            :y="pctToY(bar.targetPercent)"
            :width="barWidth"
            :height="Math.max(3, chartBottom - pctToY(bar.targetPercent))"
            rx="6"
            class="cc-chart-svg__bar cc-chart-svg__bar--target"
            :style="{ animationDelay: `${idx * 35 + 45}ms` }"
          />

          <!-- X 轴指标名称 -->
          <text
            :x="groupCenterX(idx)"
            :y="chartBottom + 22"
            text-anchor="middle"
            class="cc-chart-svg__x-label"
          >
            {{ bar.label }}
          </text>
          <text
            v-if="bar.lowerIsBetter"
            :x="groupCenterX(idx)"
            :y="chartBottom + 38"
            text-anchor="middle"
            class="cc-chart-svg__x-hint"
          >
            越低越优
          </text>
        </g>
      </svg>
    </div>

    <!-- 延迟对比摘要条 -->
    <div v-if="latencyItems.length" class="cc-latency-strip">
      <div v-for="item in latencyItems" :key="item.key" class="cc-latency-strip__card cc-tabular">
        <span class="cc-latency-strip__label">{{ item.label }}</span>
        <span class="cc-latency-strip__values">
          {{ item.baseDisplay }}
          <span class="cc-compare-panel__arrow" aria-hidden="true">→</span>
          <strong>{{ item.targetDisplay }}</strong>
        </span>
        <span class="cc-delta-badge" :class="`cc-delta-badge--${item.delta.direction}`">
          {{ item.delta.text }}
        </span>
      </div>
    </div>

    <!-- 逐题回归差异明细表 -->
    <div class="cc-diff-section">
      <div class="cc-diff-section__bar">
        <span class="cc-diff-section__title">逐样本回归差异明细</span>
        <div class="cc-diff-filter" role="tablist" aria-label="样本差异筛选">
          <button
            v-for="tab in filterOptions"
            :key="tab.value"
            type="button"
            role="tab"
            :aria-selected="diffFilter === tab.value"
            class="cc-diff-filter__btn cc-pressable"
            :class="{ 'is-active': diffFilter === tab.value }"
            @click="diffFilter = tab.value"
          >
            {{ tab.label }}
            <span class="cc-tabular">({{ tab.count }})</span>
          </button>
        </div>
      </div>

      <div v-if="filteredCaseDiffs.length === 0" class="cc-diff-empty">
        当前筛选条件下暂无差异样本记录。
      </div>

      <div v-else class="cc-diff-table-wrap">
        <table class="cc-diff-table">
          <thead>
            <tr>
              <th>样本编号</th>
              <th>评测问题</th>
              <th>双阶核验迁移</th>
              <th>数值精确</th>
              <th>耗时差值</th>
              <th>回归判定</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in filteredCaseDiffs" :key="row.case_id">
              <td class="cc-diff-table__id cc-tabular">{{ row.case_id }}</td>
              <td class="cc-diff-table__question">{{ row.question }}</td>
              <td>
                <span class="cc-status-mini">
                  {{ formatVerificationStatusZh(row.base_verification_status, row.base_abstained).label }}
                  <span class="cc-compare-panel__arrow" aria-hidden="true">→</span>
                  <strong>
                    {{ formatVerificationStatusZh(row.target_verification_status, row.target_abstained).label }}
                  </strong>
                </span>
              </td>
              <td>
                <span class="cc-status-mini">
                  {{ row.base_numeric_accurate ? '精确' : '偏差' }}
                  <span class="cc-compare-panel__arrow" aria-hidden="true">→</span>
                  <strong>{{ row.target_numeric_accurate ? '精确' : '偏差' }}</strong>
                </span>
              </td>
              <td class="cc-tabular">
                {{ formatSignedDelta(row.latency_delta_ms, 'ms', true).text }}
              </td>
              <td>
                <span
                  v-if="row.regressed"
                  class="cc-verdict-pill cc-verdict-pill--regressed"
                >
                  退化
                </span>
                <span
                  v-else-if="row.improved"
                  class="cc-verdict-pill cc-verdict-pill--improved"
                >
                  改进
                </span>
                <span v-else class="cc-verdict-pill cc-verdict-pill--neutral">持平</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { EvaluationComparisonResult } from '@/api/cropcanon'
import {
  buildComparisonMetricBars,
  buildLatencyComparisonSummary,
  formatSignedDelta,
  formatVerificationStatusZh,
} from '@/views/evaluation/evaluationHelpers'

const props = defineProps<{
  comparison: EvaluationComparisonResult
}>()

const chartLeft = 58
const chartRight = 754
const chartTop = 38
const chartBottom = 206
const barWidth = 24
const barGap = 8

const yTicks = [
  { pct: 100, label: '100%' },
  { pct: 75, label: '75%' },
  { pct: 50, label: '50%' },
  { pct: 25, label: '25%' },
  { pct: 0, label: '0%' },
]

const activeIndex = ref<number>(0)
const diffFilter = ref<'all' | 'regressed' | 'improved'>('all')

const metricBars = computed(() => buildComparisonMetricBars(props.comparison))
const latencyItems = computed(() => buildLatencyComparisonSummary(props.comparison))
const activeBar = computed(() => metricBars.value[activeIndex.value] ?? metricBars.value[0] ?? null)

const allDiffs = computed(() => props.comparison.case_diffs ?? [])

const filterOptions = computed(() => [
  { value: 'all' as const, label: '全部样本', count: allDiffs.value.length },
  {
    value: 'regressed' as const,
    label: '回归退化',
    count: allDiffs.value.filter((item) => item.regressed).length,
  },
  {
    value: 'improved' as const,
    label: '正向改进',
    count: allDiffs.value.filter((item) => item.improved).length,
  },
])

const filteredCaseDiffs = computed(() => {
  if (diffFilter.value === 'regressed') {
    return allDiffs.value.filter((item) => item.regressed)
  }
  if (diffFilter.value === 'improved') {
    return allDiffs.value.filter((item) => item.improved)
  }
  return allDiffs.value
})

function pctToY(pct: number): number {
  const clamped = Math.max(0, Math.min(100, pct))
  return chartBottom - (clamped / 100) * (chartBottom - chartTop)
}

function groupCenterX(idx: number): number {
  const count = Math.max(1, metricBars.value.length)
  const step = (chartRight - chartLeft) / count
  return chartLeft + step * idx + step / 2
}

function shortId(id: string): string {
  if (!id) return '—'
  return id.length > 12 ? `${id.slice(0, 10)}…` : id
}
</script>

<style lang="less" scoped>
.cc-compare-panel {
  background: var(--cc-card-bg);
  border-radius: var(--cc-radius-panel);
  box-shadow: var(--cc-shadow-panel);
  border: 1px solid var(--cc-hairline);
  padding: var(--app-space-6);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-compare-panel__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--app-space-4);
  flex-wrap: wrap;
}

.cc-compare-panel__heading {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
}

.cc-compare-panel__eyebrow {
  display: inline-flex;
  align-self: flex-start;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-compare-panel__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-compare-panel__sub {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-2);
  display: flex;
  align-items: center;
  gap: var(--app-space-1);
  flex-wrap: wrap;
}

.cc-compare-panel__arrow {
  color: var(--cc-ink-3);
  margin: 0 2px;
}

.cc-compare-panel__dataset {
  color: var(--cc-ink-3);
}

.cc-compare-panel__summary-pills {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-summary-pill {
  display: inline-flex;
  align-items: center;
  padding: 5px 12px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.cc-summary-pill--improved {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-summary-pill--regressed {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-summary-pill--neutral {
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
}

.cc-compare-panel__toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-chart-legend {
  display: flex;
  align-items: center;
  gap: var(--app-space-4);
  flex-wrap: wrap;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-chart-legend__item {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
}

.cc-chart-legend__swatch {
  width: 12px;
  height: 12px;
  border-radius: var(--app-radius-xs);
  display: inline-block;
}

.cc-chart-legend__swatch--base {
  background: color-mix(in srgb, var(--cc-terracotta) 48%, var(--td-gray-color-5));
}

.cc-chart-legend__swatch--target {
  background: var(--td-brand-color);
}

.cc-chart-readout {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-3);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-chart-readout__name {
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-delta-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-delta-badge--improved {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-delta-badge--regressed {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-delta-badge--neutral {
  background: var(--td-bg-color-component);
  color: var(--cc-ink-2);
}

.cc-chart-stage {
  width: 100%;
  overflow-x: auto;
  padding: var(--app-space-2) 0;
}

.cc-chart-svg {
  width: 100%;
  min-width: 580px;
  height: auto;
  display: block;
}

.cc-chart-svg__grid {
  stroke: var(--cc-hairline-strong);
  stroke-dasharray: 3 3;
  stroke-width: 1;
}

.cc-chart-svg__axis-label {
  fill: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

.cc-chart-svg__group {
  cursor: pointer;
  outline: none;
}

.cc-chart-svg__hover-well {
  fill: transparent;
  transition: fill var(--app-motion-fast) var(--app-ease-out);
}

.cc-chart-svg__group.is-active .cc-chart-svg__hover-well {
  fill: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
}

@media (hover: hover) and (pointer: fine) {
  .cc-chart-svg__group:hover .cc-chart-svg__hover-well {
    fill: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  }
}

.cc-chart-svg__bar {
  transform-box: fill-box;
  transform-origin: center bottom;
  animation: cc-bar-rise var(--app-motion-slow) var(--app-ease-out) both;
}

.cc-chart-svg__bar--base {
  fill: color-mix(in srgb, var(--cc-terracotta) 48%, var(--td-gray-color-5));
}

.cc-chart-svg__bar--target {
  fill: var(--td-brand-color);
}

.cc-chart-svg__delta-pill {
  fill: var(--cc-well-bg);
}

.cc-chart-svg__delta-pill.is-improved {
  fill: var(--cc-sage-pill);
}

.cc-chart-svg__delta-pill.is-regressed {
  fill: var(--cc-terracotta-pill);
}

.cc-chart-svg__delta-text {
  font-size: var(--app-text-2xs);
  font-weight: 600;
  fill: var(--cc-ink-2);
}

.cc-chart-svg__delta-text.is-improved {
  fill: var(--cc-sage-ink);
}

.cc-chart-svg__delta-text.is-regressed {
  fill: var(--cc-terracotta-ink);
}

.cc-chart-svg__x-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  fill: var(--cc-ink-1);
}

.cc-chart-svg__x-hint {
  font-size: var(--app-text-2xs);
  fill: var(--cc-ink-3);
}

.cc-latency-strip {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: var(--app-space-3);
}

.cc-latency-strip__card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  font-size: var(--app-text-sm);
}

.cc-latency-strip__label {
  color: var(--cc-ink-2);
  font-weight: 500;
}

.cc-latency-strip__values {
  color: var(--cc-ink-1);
}

.cc-diff-section {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
  padding-top: var(--app-space-2);
  border-top: 1px solid var(--cc-hairline);
}

.cc-diff-section__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-diff-section__title {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-diff-filter {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 3px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
}

.cc-diff-filter__btn {
  border: 0;
  background: transparent;
  padding: 4px 12px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  cursor: pointer;
}

.cc-diff-filter__btn.is-active {
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-weight: 600;
  box-shadow: var(--cc-shadow-pill);
}

.cc-diff-empty {
  padding: var(--app-space-5);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-3);
}

.cc-diff-table-wrap {
  width: 100%;
  overflow-x: auto;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline);
}

.cc-diff-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-sm);
  text-align: left;

  th {
    padding: var(--app-space-3) var(--app-space-4);
    background: var(--cc-well-bg);
    color: var(--cc-ink-2);
    font-weight: 600;
    font-size: var(--app-text-xs);
    border-bottom: 1px solid var(--cc-hairline);
    white-space: nowrap;
  }

  td {
    padding: var(--app-space-3) var(--app-space-4);
    border-bottom: 1px solid var(--cc-hairline);
    color: var(--cc-ink-1);
    vertical-align: top;
  }

  tbody tr:last-child td {
    border-bottom: 0;
  }
}

.cc-diff-table__id {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  white-space: nowrap;
}

.cc-diff-table__question {
  max-width: 320px;
  line-height: 1.5;
}

.cc-status-mini {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  white-space: nowrap;
}

.cc-verdict-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-verdict-pill--improved {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-verdict-pill--regressed {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-verdict-pill--neutral {
  background: var(--cc-well-bg);
  color: var(--cc-ink-3);
}

@media (prefers-reduced-motion: reduce) {
  .cc-chart-svg__bar {
    animation: none;
  }
  .cc-chart-svg__hover-well {
    transition: none;
  }
}
</style>
