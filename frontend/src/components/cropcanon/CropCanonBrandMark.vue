<template>
  <div class="cc-brand" :class="{ 'cc-brand--compact': compact }">
    <span class="cc-brand__emblem" aria-hidden="true">
      <svg viewBox="0 0 32 32" width="24" height="24" fill="none" xmlns="http://www.w3.org/2000/svg">
        <rect x="2" y="2" width="28" height="28" rx="9" fill="var(--td-brand-color)" />
        <path
          d="M9.5 22.5C10.2 15.6 15.2 10.6 22.5 9.5C21.8 16.5 16.8 21.6 9.5 22.5Z"
          fill="var(--cc-on-brand)"
          fill-opacity="0.92"
        />
        <path
          d="M10.5 21.5L20.4 11.6"
          stroke="var(--td-brand-color)"
          stroke-width="1.6"
          stroke-linecap="round"
        />
        <circle cx="21.5" cy="21.5" r="2.4" fill="var(--cc-terracotta)" />
      </svg>
    </span>
    <span v-if="!compact" class="cc-brand__text">
      <span class="cc-brand__name">CropCanon</span>
      <span class="cc-brand__sub">农学科研工作台</span>
    </span>
  </div>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ compact?: boolean }>(), { compact: false })
</script>

<style lang="less" scoped>
.cc-brand {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  user-select: none;
  min-width: 0;
}

.cc-brand__emblem {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  border-radius: var(--app-radius-md);
  box-shadow: var(--cc-shadow-pill);
  transition: transform var(--app-motion-fast) var(--app-ease-out);
}

@media (hover: hover) and (pointer: fine) {
  .cc-brand:hover .cc-brand__emblem {
    transform: translateY(-1px) scale(1.03);
  }
}

.cc-brand__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  line-height: 1.15;
}

.cc-brand__name {
  font-family: var(--app-font-serif);
  font-size: var(--app-text-xl);
  font-weight: 600;
  color: var(--cc-ink-1);
  letter-spacing: 0.01em;
}

.cc-brand__sub {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (prefers-reduced-motion: reduce) {
  .cc-brand__emblem {
    transition: none;
  }
  .cc-brand:hover .cc-brand__emblem {
    transform: none;
  }
}
</style>
