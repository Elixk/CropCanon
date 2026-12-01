<template>
  <aside
    v-if="guide"
    class="cc-preflight-card cc-enter"
    :class="{ 'cc-preflight-card--compact': compact }"
    role="alert"
    @click.stop
  >
    <div class="cc-preflight-card__head">
      <span class="cc-preflight-card__badge">{{ guide.badge }}</span>
      <span class="cc-preflight-card__title">
        <template v-if="fileName">{{ fileName }} · </template>{{ guide.title }}
      </span>
    </div>
    <p v-if="!compact" class="cc-preflight-card__cause">{{ guide.cause }}</p>
    <p class="cc-preflight-card__fix">
      <strong class="cc-preflight-card__fix-label">处置建议：</strong>{{ guide.action }}
    </p>
  </aside>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { detectPreflightErrorCode, type PreflightErrorCode } from '@/api/cropcanon'
import { PREFLIGHT_DIAGNOSTIC_GUIDES } from '@/views/knowledge/components/cropcanonKnowledgeHelpers'

const props = withDefaults(
  defineProps<{
    message?: string | null
    code?: PreflightErrorCode | null
    fileName?: string
    compact?: boolean
  }>(),
  {
    message: '',
    code: null,
    fileName: '',
    compact: false,
  },
)

const resolvedCode = computed<PreflightErrorCode | null>(
  () => props.code || detectPreflightErrorCode(props.message),
)

const guide = computed(() => (resolvedCode.value ? PREFLIGHT_DIAGNOSTIC_GUIDES[resolvedCode.value] : null))
</script>

<style lang="less" scoped>
.cc-preflight-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--cc-radius-card);
  background: var(--cc-terracotta-soft);
  border: 1px solid color-mix(in srgb, var(--cc-terracotta) 26%, transparent);
  color: var(--cc-ink-1);
}

.cc-preflight-card--compact {
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
}

.cc-preflight-card__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.cc-preflight-card__badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.4;
  flex-shrink: 0;
}

.cc-preflight-card__title {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--cc-terracotta-ink);
  line-height: 1.45;
}

.cc-preflight-card__cause {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-2);
}

.cc-preflight-card__fix {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-1);
}

.cc-preflight-card__fix-label {
  color: var(--cc-terracotta-ink);
  font-weight: 600;
}
</style>
