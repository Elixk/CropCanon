<template>
  <section
    class="cc-verify-card cc-enter"
    :class="`cc-verify-card--${effectiveStatus}`"
    aria-label="引文与事实双阶核验结果"
  >
    <div class="cc-verify-bar">
      <div class="cc-verify-bar__main">
        <span class="cc-verify-badge cc-tabular">
          <svg v-if="effectiveStatus === 'supported'" class="cc-verify-badge__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M8 1.8L13 3.8V7.6C13 10.9 10.9 13.4 8 14.3C5.1 13.4 3 10.9 3 7.6V3.8L8 1.8Z" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" />
            <path d="M5.7 8.1L7.3 9.7L10.5 6.4" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <svg v-else-if="effectiveStatus === 'abstained'" class="cc-verify-badge__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <circle cx="8" cy="8" r="5.8" stroke="currentColor" stroke-width="1.4" />
            <path d="M5.4 5.4L10.6 10.6" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
          </svg>
          <svg v-else class="cc-verify-badge__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M8 2.4L14 13H2L8 2.4Z" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" />
            <path d="M8 6.4V9.3M8 11.2H8.01" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
          </svg>
          <span>{{ primaryBadgeText }}</span>
        </span>

        <span v-if="verification.lettucedetect_used" class="cc-verify-tag">
          LettuceDetect 语义复核
        </span>

        <span v-if="gateCoverageText" class="cc-verify-tag cc-tabular">
          {{ gateCoverageText }}
        </span>

        <span class="cc-verify-summary">{{ localizedSummary }}</span>
      </div>

      <div class="cc-verify-bar__actions">
        <button
          v-if="canPromote && effectiveStatus === 'supported'"
          type="button"
          class="cc-promote-pill cc-pressable"
          @click="emit('promote-wiki')"
        >
          <svg class="cc-promote-pill__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M3 2.8A1.3 1.3 0 0 1 4.3 1.5h6.9A1.3 1.3 0 0 1 12.5 2.8v10.4a1.3 1.3 0 0 1-1.3 1.3H4.3A1.3 1.3 0 0 1 3 13.2V2.8Z" stroke="currentColor" stroke-width="1.3" />
            <path d="M5.5 5.5h4.5M5.5 8h4.5M5.5 10.5h3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
          </svg>
          <span>沉淀至专题 Wiki</span>
        </button>

        <button
          v-if="hasExpandableDetails"
          type="button"
          class="cc-verify-toggle cc-pressable"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >
          <span>{{ expanded ? '收起核验明细' : '核验明细' }}</span>
          <svg class="cc-verify-toggle__caret" :class="{ 'is-open': expanded }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </button>
      </div>
    </div>

    <div v-if="expanded && hasExpandableDetails" class="cc-verify-drawer">
      <div v-if="conflicts.length > 0" class="cc-verify-section">
        <div class="cc-verify-section__title cc-tabular">不一致项诊断（{{ conflicts.length }}）</div>
        <div
          v-for="(conflict, idx) in conflicts"
          :key="`conflict-${idx}`"
          class="cc-conflict-item"
        >
          <span class="cc-conflict-item__label">{{ formatConflictType(conflict.type) }}</span>
          <span
            v-for="cid in resolveConflictCitations(conflict)"
            :key="cid"
            class="cc-cite-chip cc-tabular"
          >[{{ cid }}]</span>
          <span class="cc-conflict-item__detail">
            {{ formatConflictDetail(conflict) }}
          </span>
        </div>
      </div>

      <div v-if="sentenceChecks.length > 0" class="cc-verify-section">
        <div class="cc-verify-section__title cc-tabular">逐句证据对齐（{{ sentenceChecks.length }}）</div>
        <div
          v-for="item in sentenceChecks"
          :key="`sent-${item.index}`"
          class="cc-sentence-item"
          :class="{ 'is-unsupported': !item.supported }"
        >
          <span class="cc-sentence-item__status" :aria-label="item.supported ? '已核验' : '存疑'">
            {{ item.supported ? '●' : '▲' }}
          </span>
          <span class="cc-sentence-item__text">{{ item.sentence }}</span>
          <span class="cc-sentence-item__meta cc-tabular">
            <span
              v-for="cid in resolveSentenceCitations(item)"
              :key="cid"
              class="cc-cite-chip"
            >[{{ cid }}]</span>
            <span v-if="item.quote_verified" class="cc-quote-ok">原文一致</span>
            <span v-if="typeof item.overlap_score === 'number'" class="cc-overlap">
              重合度 {{ Math.round(item.overlap_score * 100) }}%
            </span>
          </span>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type {
  SentenceVerification,
  VerificationConflict,
  VerificationResult,
  VerificationStatus,
} from '@/api/cropcanon'

const props = withDefaults(
  defineProps<{
    verification: VerificationResult
    canPromote?: boolean
    defaultExpanded?: boolean
  }>(),
  {
    canPromote: false,
    defaultExpanded: false,
  },
)

const emit = defineEmits<{
  (event: 'promote-wiki'): void
}>()

const expanded = ref(props.defaultExpanded)

const CONFLICT_TYPE_LABELS: Record<string, string> = {
  quote_mismatch: '引文片段不匹配',
  numeric_mismatch: '数值偏差超限',
  magnitude_error: '数量级或单位错误',
  anchor_mismatch: '品种与性状锚点错位',
  negation_flip: '肯定与否定语义反转',
  undisclosed_as_zero: '未披露值误作零值',
  missing_evidence: '缺少直接支撑证据',
  lettucedetect_span: '语义幻觉片段检出',
}

const effectiveStatus = computed<VerificationStatus>(() => {
  if (props.verification.abstained || props.verification.status === 'abstained') {
    return 'abstained'
  }
  if (props.verification.status === 'supported') {
    return 'supported'
  }
  return 'unsupported'
})

const sentenceChecks = computed<SentenceVerification[]>(() =>
  Array.isArray(props.verification.sentence_checks) ? props.verification.sentence_checks : [],
)

const conflicts = computed<VerificationConflict[]>(() =>
  Array.isArray(props.verification.conflicts) ? props.verification.conflicts : [],
)

const hasExpandableDetails = computed(
  () => sentenceChecks.value.length > 0 || conflicts.value.length > 0,
)

const primaryBadgeText = computed(() => {
  if (effectiveStatus.value === 'abstained') {
    return '证据不足 · 已触发拒答门禁，未输出未核验引文'
  }
  if (effectiveStatus.value === 'unsupported') {
    const count = conflicts.value.length
    return count > 0 ? `检出 ${count} 处引文或数值冲突` : '部分陈述未通过引文核验'
  }
  if (sentenceChecks.value.length > 0) {
    const supportedCount = sentenceChecks.value.filter((s) => s.supported).length
    return `${supportedCount}/${sentenceChecks.value.length} 引文已核验`
  }
  const verifiedCount = Array.isArray(props.verification.verified_citations)
    ? props.verification.verified_citations.length
    : 0
  return verifiedCount > 0 ? `${verifiedCount}/${verifiedCount} 引文已核验` : '事实与数值引文已核验'
})

const gateCoverageText = computed(() => {
  const stats = props.verification.evidence_gate_stats
  if (!stats || typeof stats.coverage_ratio !== 'number') return ''
  return `术语覆盖 ${Math.round(stats.coverage_ratio * 100)}%`
})

const localizedSummary = computed(() => {
  if (effectiveStatus.value === 'abstained') {
    return props.verification.citations_cleared
      ? '已自动清空候选引文列表，避免输出未经证据支撑的结论。'
      : '当前检索片段不足以覆盖关键农学实体或数值条件。'
  }
  const raw = String(props.verification.summary || '').trim()
  if (!raw || !/[\u4e00-\u9fff]/.test(raw)) {
    return effectiveStatus.value === 'supported'
      ? '全部事实陈述与引文数值已在 1% 容差范围内完成核验。'
      : '部分生成陈述与检索证据存在数值或锚点偏差，请结合原文复核。'
  }
  return raw
})

const normalizeCiteId = (raw: string): string => String(raw || '').replace(/^\[|\]$/g, '').trim()

const resolveSentenceCitations = (item: SentenceVerification): string[] => {
  const list = Array.isArray(item.cited_ids) ? item.cited_ids.map(normalizeCiteId).filter(Boolean) : []
  if (list.length > 0) return list
  if (item.matched_citation) return [normalizeCiteId(item.matched_citation)]
  return []
}

const resolveConflictCitations = (conflict: VerificationConflict): string[] => {
  const fromArray = Array.isArray(conflict.citation_ids)
    ? conflict.citation_ids.map(normalizeCiteId).filter(Boolean)
    : []
  if (fromArray.length > 0) return Array.from(new Set(fromArray))
  if (conflict.citation_id) {
    const single = normalizeCiteId(conflict.citation_id)
    return single ? [single] : []
  }
  return []
}

const formatConflictType = (type?: string): string => {
  if (!type) return '证据一致性冲突'
  return CONFLICT_TYPE_LABELS[type] || '证据一致性冲突'
}

const formatConflictDetail = (conflict: VerificationConflict): string => {
  const parts: string[] = []
  const expectedVal = String(conflict.evidence_value ?? conflict.expected ?? '').trim()
  const actualVal = String(conflict.claim_value ?? conflict.actual ?? '').trim()
  if (expectedVal || actualVal) {
    if (expectedVal) parts.push(`原文基准：${expectedVal}`)
    if (actualVal) parts.push(`生成表述：${actualVal}`)
  } else if (conflict.detail) {
    const cleaned = conflict.detail.replace(/\b[a-z]+_[a-z_]+\b/g, '').trim()
    const hasChinese = /[\u4e00-\u9fff]/.test(cleaned)
    const startsWithAsciiSentence = /^[A-Za-z]{3,}\s+[A-Za-z]{2,}/.test(cleaned)
    if (cleaned && hasChinese && !startsWithAsciiSentence) {
      parts.push(cleaned)
    }
  }
  return parts.join(' · ') || '与支撑文献片段存在语义或数值偏差'
}
</script>

<style lang="less" scoped>
.cc-verify-card {
  margin: var(--app-space-2) 0;
  padding: 10px 14px;
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-verify-card--supported {
  background: color-mix(in srgb, var(--cc-sage-well) 72%, var(--cc-card-bg));
  border-color: color-mix(in srgb, var(--td-brand-color) 16%, transparent);
}

.cc-verify-card--unsupported,
.cc-verify-card--abstained {
  background: var(--cc-terracotta-soft);
  border-color: color-mix(in srgb, var(--cc-terracotta) 28%, transparent);
}

.cc-verify-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-verify-bar__main {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  min-width: 0;
  flex: 1;
}

.cc-verify-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 600;
  animation: cc-badge-pop var(--app-motion-fast) var(--app-ease-out) both;
}

.cc-verify-card--supported .cc-verify-badge {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-verify-card--unsupported .cc-verify-badge,
.cc-verify-card--abstained .cc-verify-badge {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-verify-badge__icon {
  width: 13px;
  height: 13px;
  flex-shrink: 0;
}

.cc-verify-tag {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-verify-summary {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  line-height: 1.5;
}

.cc-verify-card--unsupported .cc-verify-summary,
.cc-verify-card--abstained .cc-verify-summary {
  color: var(--cc-terracotta-ink);
}

.cc-verify-bar__actions {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-shrink: 0;
  flex-wrap: wrap;
}

.cc-promote-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 10px;
  border: 1px solid color-mix(in srgb, var(--td-brand-color) 28%, transparent);
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  cursor: pointer;
  flex-shrink: 0;
}

.cc-promote-pill__icon {
  width: 12px;
  height: 12px;
  flex-shrink: 0;
}

.cc-verify-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 9px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  cursor: pointer;
  flex-shrink: 0;
}

.cc-verify-toggle__caret {
  width: 11px;
  height: 11px;
  transition: transform var(--app-motion-fast) var(--app-ease-out);

  &.is-open {
    transform: rotate(180deg);
  }
}

.cc-verify-drawer {
  margin-top: var(--app-space-3);
  padding-top: var(--app-space-3);
  border-top: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.cc-verify-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-verify-section__title {
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-conflict-item,
.cc-sentence-item {
  display: flex;
  align-items: baseline;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  padding: 6px 10px;
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  font-size: var(--app-text-xs);
  line-height: 1.5;
}

.cc-conflict-item__label {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  flex-shrink: 0;
}

.cc-conflict-item__detail {
  color: var(--cc-ink-1);
  flex: 1;
  min-width: 180px;
}

.cc-sentence-item__status {
  color: var(--td-brand-color);
  font-size: var(--app-text-2xs);
  flex-shrink: 0;
}

.cc-sentence-item.is-unsupported .cc-sentence-item__status {
  color: var(--cc-terracotta);
}

.cc-sentence-item__text {
  color: var(--cc-ink-1);
  flex: 1;
  min-width: 200px;
}

.cc-sentence-item__meta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.cc-cite-chip {
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-quote-ok {
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-overlap {
  color: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

@media (hover: hover) and (pointer: fine) {
  .cc-promote-pill:hover {
    background: var(--td-brand-color-hover);
  }

  .cc-verify-toggle:hover {
    background: var(--cc-well-bg);
    color: var(--cc-ink-1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-verify-badge {
    animation: none;
  }

  .cc-verify-toggle__caret {
    transition: none;
  }
}
</style>
