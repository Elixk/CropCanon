<template>
  <div class="cc-chat-controls" :class="{ 'cc-chat-controls--compact': compact }" role="toolbar" aria-label="农学科研检索与核验控制栏">
    <div class="cc-chat-controls__pills">
      <!-- 作物域下拉胶囊 -->
      <t-popup
        v-model:visible="cropPopupVisible"
        trigger="click"
        placement="top-left"
        :overlay-inner-style="{ padding: '6px', borderRadius: 'var(--cc-radius-card)' }"
      >
        <button
          type="button"
          class="cc-pill cc-pressable"
          :class="{ 'cc-pill--active': cropStore.cropScope.length > 0 }"
          :aria-expanded="cropPopupVisible"
          aria-haspopup="listbox"
        >
          <svg class="cc-pill__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M8 14V7.5M8 9.5C5.2 9.5 3 7.3 3 4.2C6.1 4.2 8 6.2 8 9.5ZM8 7.8C8 5 10.1 2.8 13 2.5C13 5.6 10.9 7.8 8 7.8Z" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <span class="cc-pill__label">{{ cropScopeSummary }}</span>
          <svg class="cc-pill__caret" :class="{ 'is-open': cropPopupVisible }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </button>

        <template #content>
          <div class="cc-crop-menu" role="listbox" aria-multiselectable="true" aria-label="选择检索作物域">
            <button
              type="button"
              role="option"
              class="cc-crop-option cc-pressable"
              :class="{ 'is-selected': cropStore.cropScope.length === 0 }"
              :aria-selected="cropStore.cropScope.length === 0"
              @click="selectAllCrops"
            >
              <span class="cc-crop-option__main">
                <span class="cc-crop-option__zh">全部作物</span>
                <span class="cc-crop-option__sci">跨作物全域检索</span>
              </span>
              <span v-if="cropStore.cropScope.length === 0" class="cc-crop-option__check" aria-hidden="true">✓</span>
            </button>

            <div class="cc-crop-menu__divider" />

            <div class="cc-crop-menu__grid">
              <button
                v-for="crop in CROP_DOMAIN_OPTIONS"
                :key="crop.slug"
                type="button"
                role="option"
                class="cc-crop-option cc-pressable"
                :class="{ 'is-selected': cropStore.cropScope.includes(crop.slug) }"
                :aria-selected="cropStore.cropScope.includes(crop.slug)"
                @click="cropStore.toggleCrop(crop.slug)"
              >
                <span class="cc-crop-option__main">
                  <span class="cc-crop-option__zh">{{ crop.labelZh }}</span>
                  <span class="cc-crop-option__sci">{{ crop.scientificName }}</span>
                </span>
                <span v-if="cropStore.cropScope.includes(crop.slug)" class="cc-crop-option__check" aria-hidden="true">✓</span>
              </button>
            </div>
          </div>
        </template>
      </t-popup>

      <!-- 多跳推理胶囊开关 -->
      <button
        type="button"
        class="cc-pill cc-pressable"
        :class="{ 'cc-pill--active': cropStore.enableMultiHop }"
        :aria-pressed="cropStore.enableMultiHop"
        title="开启 SAG2 子图感知多跳检索，关联品种、基因与农艺性状跨段落证据"
        @click="cropStore.setEnableMultiHop(!cropStore.enableMultiHop)"
      >
        <svg class="cc-pill__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <circle cx="3.5" cy="8" r="1.75" stroke="currentColor" stroke-width="1.35" />
          <circle cx="12.5" cy="4" r="1.75" stroke="currentColor" stroke-width="1.35" />
          <circle cx="12.5" cy="12" r="1.75" stroke="currentColor" stroke-width="1.35" />
          <path d="M5.2 7.2L10.8 4.8M5.2 8.8L10.8 11.2" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" />
        </svg>
        <span class="cc-pill__label">多跳推理</span>
      </button>

      <!-- 引文核验胶囊开关 -->
      <button
        type="button"
        class="cc-pill cc-pressable"
        :class="{ 'cc-pill--active': cropStore.enableVerification }"
        :aria-pressed="cropStore.enableVerification"
        title="开启双阶事实与数值容差引文核验，证据不足时自动触发拒答门禁"
        @click="cropStore.setEnableVerification(!cropStore.enableVerification)"
      >
        <svg class="cc-pill__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <path d="M8 1.8L13 3.8V7.6C13 10.9 10.9 13.4 8 14.3C5.1 13.4 3 10.9 3 7.6V3.8L8 1.8Z" stroke="currentColor" stroke-width="1.35" stroke-linejoin="round" />
          <path d="M5.8 8.1L7.3 9.6L10.4 6.4" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <span class="cc-pill__label">引文核验</span>
      </button>

      <!-- 风险文献审计胶囊开关 -->
      <button
        type="button"
        class="cc-pill cc-pressable"
        :class="{ 'cc-pill--audit': cropStore.auditMode }"
        :aria-pressed="cropStore.auditMode"
        title="允许检索解析风险隔离区文献与历史废止标准（仅管理员或知识库贡献者可用）"
        @click="cropStore.setAuditMode(!cropStore.auditMode)"
      >
        <svg class="cc-pill__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <path d="M8 2.4L14 13H2L8 2.4Z" stroke="currentColor" stroke-width="1.35" stroke-linejoin="round" />
          <path d="M8 6.4V9.3M8 11.2H8.01" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
        </svg>
        <span class="cc-pill__label">风险文献审计</span>
      </button>
    </div>

    <span v-if="cropStore.auditModeForbidden" class="cc-audit-forbidden" role="status">
      无审计权限 · 已恢复标准检索
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { CROP_DOMAIN_OPTIONS } from '@/api/cropcanon'
import { useCropCanonStore } from '@/stores/cropcanon'

withDefaults(
  defineProps<{
    compact?: boolean
  }>(),
  {
    compact: false,
  },
)

const cropStore = useCropCanonStore()
const cropPopupVisible = ref(false)

const cropLabelMap = new Map(CROP_DOMAIN_OPTIONS.map((item) => [item.slug, item.labelZh]))

const cropScopeSummary = computed(() => {
  const selected = cropStore.cropScope
  if (!selected.length) return '全部作物'
  const firstLabel = cropLabelMap.get(selected[0]) || selected[0]
  if (selected.length === 1) return `作物 · ${firstLabel}`
  return `作物 · ${firstLabel} +${selected.length - 1}`
})

const selectAllCrops = () => {
  cropStore.setSingleCrop('')
  cropPopupVisible.value = false
}
</script>

<style lang="less" scoped>
.cc-chat-controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  width: 100%;
  max-width: 960px;
  padding: 0 var(--app-space-1);
  margin-bottom: var(--app-space-2);
  box-sizing: border-box;
  flex-wrap: wrap;
}

.cc-chat-controls--compact {
  margin-bottom: var(--app-space-1);
}

.cc-chat-controls__pills {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 11px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  white-space: nowrap;
}

.cc-pill__icon {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}

.cc-pill__caret {
  width: 11px;
  height: 11px;
  flex-shrink: 0;
  opacity: 0.72;
  transition: transform var(--app-motion-fast) var(--app-ease-out);

  &.is-open {
    transform: rotate(180deg);
  }
}

.cc-pill--active {
  background: var(--cc-sage-pill);
  border-color: color-mix(in srgb, var(--td-brand-color) 24%, transparent);
  color: var(--cc-sage-ink);
}

.cc-pill--audit {
  background: var(--cc-terracotta-pill);
  border-color: color-mix(in srgb, var(--cc-terracotta) 36%, transparent);
  color: var(--cc-terracotta-ink);
}

.cc-audit-forbidden {
  display: inline-flex;
  align-items: center;
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-soft);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-crop-menu {
  width: 292px;
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
}

.cc-crop-menu__divider {
  height: 1px;
  background: var(--cc-hairline);
  margin: 2px 0;
}

.cc-crop-menu__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px;
}

.cc-crop-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  padding: 6px 10px;
  border: 0;
  border-radius: var(--app-radius-md);
  background: transparent;
  color: var(--cc-ink-1);
  text-align: left;
  cursor: pointer;

  &.is-selected {
    background: var(--cc-sage-well);
    color: var(--cc-sage-ink);
  }
}

.cc-crop-option__main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.cc-crop-option__zh {
  font-size: var(--app-text-sm);
  font-weight: 500;
  line-height: 1.25;
}

.cc-crop-option__sci {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  font-style: italic;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cc-crop-option__check {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-brand-color);
  flex-shrink: 0;
}

@media (hover: hover) and (pointer: fine) {
  .cc-pill:hover:not(.cc-pill--active):not(.cc-pill--audit) {
    background: var(--cc-well-bg);
    color: var(--cc-ink-1);
    border-color: var(--cc-hairline-strong);
  }

  .cc-crop-option:hover:not(.is-selected) {
    background: var(--cc-well-bg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-pill__caret {
    transition: none;
  }
}
</style>
