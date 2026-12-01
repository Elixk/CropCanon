<template>
  <span v-if="hasAnySignal" class="cc-risk-badge" :class="{ 'cc-risk-badge--compact': compact }" @click.stop>
    <span v-if="cropLabel" class="cc-risk-badge__crop" :title="`所属作物域：${cropLabel}`">
      {{ cropLabel }}
    </span>

    <span v-if="versionBadge" class="cc-risk-badge__version" :title="`标准/文献版本状态：${versionBadge}`">
      {{ versionBadge }}
    </span>

    <span
      v-if="academicMeta.accessBadge"
      class="cc-risk-badge__academic"
      :class="`is-${academicMeta.accessBadge.tone}`"
      :title="academicMeta.accessBadge.title"
    >
      {{ academicMeta.accessBadge.labelZh }}
    </span>

    <span
      v-if="academicMeta.pdfVerificationBadge"
      class="cc-risk-badge__academic"
      :class="`is-${academicMeta.pdfVerificationBadge.tone}`"
      :title="academicMeta.pdfVerificationBadge.title"
    >
      {{ academicMeta.pdfVerificationBadge.labelZh }}
    </span>

    <t-popup
      v-if="isQuarantined"
      v-model:visible="reasonsOpen"
      trigger="hover"
      placement="top"
      attach="body"
      destroy-on-close
    >
      <button
        type="button"
        class="cc-risk-badge__quarantine cc-pressable"
        :aria-expanded="reasonsOpen"
        @click.stop="reasonsOpen = !reasonsOpen"
      >
        <span class="cc-risk-badge__dot" aria-hidden="true" />
        <span>隔离复核</span>
        <span v-if="qualityLabel" class="cc-risk-badge__score cc-tabular">{{ qualityLabel }}</span>
      </button>
      <template #content>
        <div class="cc-risk-popover">
          <div class="cc-risk-popover__head">
            <span class="cc-risk-popover__title">解析质量风险隔离说明</span>
            <span v-if="qualityLabel" class="cc-risk-popover__score cc-tabular">质量分 {{ qualityLabel }}</span>
          </div>
          <p class="cc-risk-popover__desc">
            该文献切片已绑定数据库隔离标记，常规问答自动屏蔽；开启「风险文献审计」后可调阅核验。
          </p>
          <ul v-if="localizedReasons.length" class="cc-risk-popover__list">
            <li v-for="reason in localizedReasons" :key="reason">{{ reason }}</li>
          </ul>
          <div v-if="distribution.totalPages > 0" class="cc-risk-popover__foot cc-tabular">
            {{ distribution.hoverTitle }}
          </div>
        </div>
      </template>
    </t-popup>

    <span
      v-if="distribution.totalPages > 0"
      class="cc-risk-badge__bar-wrap"
      :title="distribution.hoverTitle"
      :aria-label="distribution.hoverTitle"
    >
      <span class="cc-risk-badge__bar">
        <span
          v-for="seg in distribution.segments"
          :key="seg.key"
          class="cc-risk-badge__seg"
          :style="{ width: `${seg.percent}%`, backgroundColor: seg.colorVar }"
        />
      </span>
      <span v-if="!compact" class="cc-risk-badge__pages cc-tabular">{{ distribution.totalPages }}页</span>
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { parseKnowledgeRiskMeta } from '@/api/cropcanon'
import {
  buildPageClassDistribution,
  formatQualityPercent,
  formatRiskReasonZh,
  formatVersionStatusZh,
  parseAcademicAccessMeta,
  resolveCropLabelZh,
} from '@/views/knowledge/components/cropcanonKnowledgeHelpers'

const props = withDefaults(
  defineProps<{
    metadata?: unknown
    tags?: Array<{ id?: string; name?: string }>
    compact?: boolean
  }>(),
  {
    metadata: undefined,
    tags: () => [],
    compact: false,
  },
)

const reasonsOpen = ref(false)

const parsedMeta = computed(() => parseKnowledgeRiskMeta(props.metadata))

const hasQuarantineTag = computed(() =>
  (props.tags || []).some((tag) => {
    const id = String(tag?.id || '').toLowerCase()
    const name = String(tag?.name || '').toLowerCase()
    return id === 'parse_risk' || name === 'parse_risk' || name === '隔离复核'
  }),
)

const isQuarantined = computed(() => parsedMeta.value.parseRisk || hasQuarantineTag.value)

const qualityLabel = computed(() => formatQualityPercent(parsedMeta.value.parseQualityScore))

const localizedReasons = computed(() => {
  const mapped = parsedMeta.value.riskReasons.map(formatRiskReasonZh).filter(Boolean)
  if (mapped.length > 0) return Array.from(new Set(mapped))
  return isQuarantined.value ? ['版面结构或字符置信度未达安全线，已转入隔离复核池'] : []
})

const cropLabel = computed(() => resolveCropLabelZh(parsedMeta.value.crop))

const versionBadge = computed(() =>
  formatVersionStatusZh(parsedMeta.value.versionStatus, parsedMeta.value.versionYear),
)

const academicMeta = computed(() => parseAcademicAccessMeta(props.metadata))

const distribution = computed(() => buildPageClassDistribution(parsedMeta.value.pageClassCounts))

const hasAnySignal = computed(
  () =>
    isQuarantined.value ||
    Boolean(cropLabel.value) ||
    Boolean(versionBadge.value) ||
    Boolean(academicMeta.value.accessBadge) ||
    Boolean(academicMeta.value.pdfVerificationBadge) ||
    distribution.value.totalPages > 0,
)
</script>

<style lang="less" scoped>
.cc-risk-badge {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  vertical-align: middle;
}

.cc-risk-badge__crop {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.45;
  white-space: nowrap;
}

.cc-risk-badge__version {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.45;
  white-space: nowrap;
}

.cc-risk-badge__academic {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.45;
  white-space: nowrap;
}

.cc-risk-badge__academic.is-oa,
.cc-risk-badge__academic.is-verified {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-risk-badge__academic.is-inst {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-risk-badge__academic.is-rejected {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-risk-badge__quarantine {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 2px 9px;
  border: 1px solid color-mix(in srgb, var(--cc-terracotta) 28%, transparent);
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 600;
  line-height: 1.4;
  cursor: pointer;
  white-space: nowrap;
}

.cc-risk-badge__quarantine:focus-visible {
  outline: 2px solid var(--cc-terracotta);
  outline-offset: 2px;
}

.cc-risk-badge__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--cc-terracotta);
  flex-shrink: 0;
}

.cc-risk-badge__score {
  padding-left: 4px;
  border-left: 1px solid color-mix(in srgb, var(--cc-terracotta-ink) 24%, transparent);
  font-weight: 700;
}

.cc-risk-badge__bar-wrap {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 2px 6px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
}

.cc-risk-badge__bar {
  display: inline-flex;
  width: 44px;
  height: 6px;
  border-radius: var(--app-radius-pill);
  overflow: hidden;
  background: var(--cc-hairline);
}

.cc-risk-badge--compact .cc-risk-badge__bar {
  width: 34px;
}

.cc-risk-badge__seg {
  height: 100%;
  min-width: 3px;
}

.cc-risk-badge__pages {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  line-height: 1;
}

.cc-risk-popover {
  max-width: 300px;
  padding: var(--app-space-3);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  color: var(--cc-ink-1);
}

.cc-risk-popover__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-risk-popover__title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-terracotta-ink);
}

.cc-risk-popover__score {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-risk-popover__desc {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-2);
}

.cc-risk-popover__list {
  margin: 0;
  padding-left: var(--app-space-4);
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-1);
}

.cc-risk-popover__foot {
  padding-top: var(--app-space-1);
  border-top: 1px solid var(--cc-hairline);
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}
</style>
