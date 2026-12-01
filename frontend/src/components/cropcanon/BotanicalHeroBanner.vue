<template>
  <section class="cc-hero-plate cc-enter" :class="{ 'cc-hero-plate--compact': compact }">
    <div class="cc-hero-plate__artwork" aria-hidden="true">
      <img :src="botanicalPlate" alt="" class="cc-hero-plate__img" />
      <div class="cc-hero-plate__fade" />
    </div>
    <div class="cc-hero-plate__body">
      <div v-if="eyebrow" class="cc-hero-plate__eyebrow">{{ eyebrow }}</div>
      <h1 class="cc-hero-plate__title cc-serif-title">{{ title }}</h1>
      <p v-if="subtitle" class="cc-hero-plate__subtitle">{{ subtitle }}</p>
      <div v-if="$slots.actions" class="cc-hero-plate__actions">
        <slot name="actions" />
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import botanicalPlate from '@/assets/cropcanon/botanical-studio-plate.jpg'

withDefaults(
  defineProps<{
    eyebrow?: string
    title: string
    subtitle?: string
    compact?: boolean
  }>(),
  {
    eyebrow: '',
    subtitle: '',
    compact: false,
  },
)
</script>

<style lang="less" scoped>
.cc-hero-plate {
  position: relative;
  overflow: hidden;
  border-radius: var(--cc-radius-panel);
  background: var(--cc-well-bg);
  padding: var(--app-space-6) var(--app-space-8);
  min-height: 152px;
  display: flex;
  align-items: center;
  box-shadow: var(--cc-shadow-paper);
}

.cc-hero-plate--compact {
  min-height: 112px;
  padding: var(--app-space-5) var(--app-space-6);
}

.cc-hero-plate__artwork {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.cc-hero-plate__img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: right center;
  opacity: 0.9;
}

:root[theme-mode="dark"] .cc-hero-plate__img {
  opacity: 0.24;
  filter: saturate(0.75) contrast(1.08);
}

.cc-hero-plate__fade {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    90deg,
    var(--cc-well-bg) 0%,
    color-mix(in srgb, var(--cc-well-bg) 92%, transparent) 46%,
    color-mix(in srgb, var(--cc-well-bg) 18%, transparent) 78%,
    transparent 100%
  );
}

.cc-hero-plate__body {
  position: relative;
  z-index: 1;
  max-width: 64%;
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-hero-plate__eyebrow {
  display: inline-flex;
  align-self: flex-start;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-xs);
  font-weight: 500;
}

.cc-hero-plate__title {
  margin: 0;
  font-size: var(--app-text-4xl);
  line-height: 1.28;
  color: var(--cc-ink-1);
}

.cc-hero-plate--compact .cc-hero-plate__title {
  font-size: var(--app-text-3xl);
}

.cc-hero-plate__subtitle {
  margin: 0;
  font-size: var(--app-text-base);
  line-height: 1.65;
  color: var(--cc-ink-2);
}

.cc-hero-plate__actions {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  margin-top: var(--app-space-1);
}

@media (max-width: 1024px) {
  .cc-hero-plate__body {
    max-width: 82%;
  }
}
</style>
