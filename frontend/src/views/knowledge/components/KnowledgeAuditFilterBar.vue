<template>
  <div class="cc-audit-panel cc-enter" role="region" aria-label="文献解析质检与隔离审计筛选栏">
    <div class="cc-audit-kpis" aria-label="知识库典藏核心统计">
      <div class="cc-audit-kpi">
        <span class="cc-audit-kpi__label">典藏文献总计</span>
        <strong class="cc-audit-kpi__value cc-tabular">{{ totalCount }}</strong>
      </div>
      <div class="cc-audit-kpi cc-audit-kpi--clean">
        <span class="cc-audit-kpi__label">质检通过可用</span>
        <strong class="cc-audit-kpi__value cc-tabular">{{ cleanCount }}</strong>
      </div>
      <div class="cc-audit-kpi" :class="{ 'cc-audit-kpi--risk': quarantinedCount > 0 }">
        <span class="cc-audit-kpi__label">隔离复核 / 已废止</span>
        <strong class="cc-audit-kpi__value cc-tabular">
          {{ quarantinedCount }}
          <span v-if="supersededCount > 0" class="cc-audit-kpi__sub">· 旧版 {{ supersededCount }}</span>
        </strong>
      </div>
    </div>

    <div class="cc-audit-bar">
      <div class="cc-audit-bar__tabs" role="tablist" aria-label="文献质检状态筛选">
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-pressable"
          :class="{ 'is-active': modelValue === 'all' }"
          :aria-selected="modelValue === 'all'"
          @click="emit('update:modelValue', 'all')"
        >
          <span>全部文献</span>
          <span class="cc-audit-tab__count cc-tabular">{{ totalCount }}</span>
        </button>
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-pressable"
          :class="{ 'is-active': modelValue === 'clean' }"
          :aria-selected="modelValue === 'clean'"
          @click="emit('update:modelValue', 'clean')"
        >
          <span>仅正常文献</span>
          <span class="cc-audit-tab__count cc-tabular">{{ cleanCount }}</span>
        </button>
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-audit-tab--risk cc-pressable"
          :class="{ 'is-active': modelValue === 'quarantined' }"
          :aria-selected="modelValue === 'quarantined'"
          @click="emit('update:modelValue', 'quarantined')"
        >
          <span>仅风险隔离件</span>
          <span class="cc-audit-tab__count cc-tabular">{{ quarantinedCount }}</span>
        </button>
      </div>

      <div class="cc-audit-bar__versions" role="tablist" aria-label="文献与规程版本状态筛选">
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-pressable"
          :class="{ 'is-active': versionStatus === 'all' }"
          :aria-selected="versionStatus === 'all'"
          @click="emit('update:versionStatus', 'all')"
        >
          <span>全部版本</span>
        </button>
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-pressable"
          :class="{ 'is-active': versionStatus === 'current' }"
          :aria-selected="versionStatus === 'current'"
          @click="emit('update:versionStatus', 'current')"
        >
          <span>现行有效</span>
        </button>
        <button
          type="button"
          role="tab"
          class="cc-audit-tab cc-audit-tab--ochre cc-pressable"
          :class="{ 'is-active': versionStatus === 'superseded' }"
          :aria-selected="versionStatus === 'superseded'"
          @click="emit('update:versionStatus', 'superseded')"
        >
          <span>旧版/已废止</span>
          <span v-if="supersededCount > 0" class="cc-audit-tab__count cc-tabular">{{ supersededCount }}</span>
        </button>
      </div>

      <div class="cc-audit-bar__toggle">
        <span class="cc-audit-bar__status" :class="{ 'is-audit': cropcanonStore.auditMode }">
          {{ cropcanonStore.auditMode ? '已允许问答调阅隔离件' : '常规问答默认屏蔽隔离件' }}
        </span>
        <label class="cc-audit-switch">
          <span class="cc-audit-switch__label">风险文献审计</span>
          <t-switch
            size="small"
            :value="cropcanonStore.auditMode"
            @change="onAuditToggle"
          />
        </label>
      </div>
    </div>

    <nav class="cc-audit-crops" aria-label="文献作物学域筛选">
      <span class="cc-audit-crops__label">作物域</span>
      <button
        type="button"
        class="cc-audit-crop-pill cc-pressable"
        :class="{ 'is-active': !cropSlug }"
        :aria-pressed="!cropSlug"
        @click="emit('update:cropSlug', '')"
      >
        <span>全部作物</span>
      </button>
      <button
        v-for="crop in CROPCANON_DOMAINS"
        :key="crop.slug"
        type="button"
        class="cc-audit-crop-pill cc-pressable"
        :class="{ 'is-active': cropSlug === crop.slug }"
        :aria-pressed="cropSlug === crop.slug"
        @click="emit('update:cropSlug', cropSlug === crop.slug ? '' : crop.slug)"
      >
        <span>{{ crop.labelZh }}</span>
        <span v-if="cropCounts && cropCounts[crop.slug]" class="cc-audit-tab__count cc-tabular">
          {{ cropCounts[crop.slug] }}
        </span>
      </button>
    </nav>
  </div>
</template>

<script setup lang="ts">
import { useCropCanonStore } from '@/stores/cropcanon'
import {
  CROPCANON_DOMAINS,
  type DocumentRiskFilterTab,
  type DocumentVersionFilterTab,
} from './cropcanonKnowledgeHelpers'

withDefaults(
  defineProps<{
    modelValue: DocumentRiskFilterTab
    totalCount: number
    cleanCount: number
    quarantinedCount: number
    supersededCount?: number
    versionStatus?: DocumentVersionFilterTab
    cropSlug?: string
    cropCounts?: Record<string, number>
  }>(),
  {
    supersededCount: 0,
    versionStatus: 'all',
    cropSlug: '',
    cropCounts: () => ({}),
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: DocumentRiskFilterTab): void
  (e: 'update:versionStatus', value: DocumentVersionFilterTab): void
  (e: 'update:cropSlug', value: string): void
}>()

const cropcanonStore = useCropCanonStore()

function onAuditToggle(val: string | number | boolean) {
  cropcanonStore.setAuditMode(Boolean(val))
}
</script>

<style lang="less" scoped>
.cc-audit-panel {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  margin-bottom: var(--app-space-3);
}

.cc-audit-kpis {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--app-space-2);
}

.cc-audit-kpi {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--app-space-2);
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-audit-kpi--clean {
  background: var(--cc-sage-well);
}

.cc-audit-kpi--risk {
  background: var(--cc-terracotta-soft);
  border-color: color-mix(in srgb, var(--cc-terracotta) 25%, transparent);
}

.cc-audit-kpi__label {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  font-weight: 500;
}

.cc-audit-kpi__value {
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
  line-height: 1.2;
}

.cc-audit-kpi--clean .cc-audit-kpi__value {
  color: var(--cc-sage-ink);
}

.cc-audit-kpi--risk .cc-audit-kpi__value {
  color: var(--cc-terracotta-ink);
}

.cc-audit-kpi__sub {
  margin-left: var(--app-space-1);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  color: var(--cc-ochre-ink);
}

.cc-audit-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-3);
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
}

.cc-audit-bar__tabs,
.cc-audit-bar__versions {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
}

.cc-audit-tab {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 4px 12px;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: transparent;
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-sm);
  font-weight: 500;
  cursor: pointer;
}

.cc-audit-tab.is-active {
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-weight: 600;
  box-shadow: var(--cc-shadow-pill);
}

.cc-audit-tab--risk.is-active {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-audit-tab--ochre.is-active {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-audit-tab:focus-visible,
.cc-audit-crop-pill:focus-visible {
  outline: 2px solid var(--td-brand-color);
  outline-offset: 2px;
}

.cc-audit-tab__count {
  font-size: var(--app-text-2xs);
  opacity: 0.85;
}

.cc-audit-bar__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-3);
  margin-left: auto;
}

.cc-audit-bar__status {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-audit-bar__status.is-audit {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-weight: 600;
}

.cc-audit-switch {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  cursor: pointer;
}

.cc-audit-switch__label {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-audit-crops {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  padding: 0 var(--app-space-1);
}

.cc-audit-crops__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-3);
  margin-right: var(--app-space-1);
}

.cc-audit-crop-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 10px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-audit-crop-pill.is-active {
  background: var(--td-brand-color);
  border-color: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-weight: 600;
  box-shadow: var(--cc-shadow-pill);
}

@media (hover: hover) and (pointer: fine) {
  .cc-audit-tab:hover:not(.is-active) {
    color: var(--cc-ink-1);
    background: color-mix(in srgb, var(--cc-card-bg) 55%, transparent);
  }
  .cc-audit-crop-pill:hover:not(.is-active) {
    border-color: var(--td-brand-color);
    color: var(--cc-ink-1);
  }
}

@media (max-width: 720px) {
  .cc-audit-kpis {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
