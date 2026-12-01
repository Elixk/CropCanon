<template>
  <button
    type="button"
    class="cc-pinned-book cc-pressable"
    @click="openMonograph"
    title="前往长专著滚动蒸馏与典藏工作台"
  >
    <div class="cc-pinned-book__cover">
      <img
        :src="monographCover"
        alt="现代甘蔗学植物标本封面"
        class="cc-pinned-book__img"
      />
      <span class="cc-pinned-book__spine" aria-hidden="true" />
    </div>
    <div class="cc-pinned-book__meta">
      <span class="cc-pinned-book__badge">置顶典藏</span>
      <span class="cc-pinned-book__title">现代甘蔗学</span>
      <span class="cc-pinned-book__sub">滚动记忆蒸馏 · SHA-256 续跑</span>
    </div>
  </button>
</template>

<script setup lang="ts">
import { useRouter } from 'vue-router'
import monographCover from '@/assets/cropcanon/monograph-sugarcane-cover.jpg'

const router = useRouter()

const openMonograph = () => {
  router.push({ path: '/platform/evaluation', query: { tab: 'distill' } })
}
</script>

<style lang="less" scoped>
.cc-pinned-book {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  width: 100%;
  padding: var(--app-space-2);
  margin: var(--app-space-1) 0 var(--app-space-2);
  border: 0;
  border-radius: var(--app-radius-lg);
  background: color-mix(in srgb, var(--cc-card-bg) 62%, transparent);
  text-align: left;
  cursor: pointer;
}

@media (hover: hover) and (pointer: fine) {
  .cc-pinned-book:hover {
    background: var(--cc-card-bg);
    box-shadow: var(--cc-shadow-pill);
  }
  .cc-pinned-book:hover .cc-pinned-book__cover {
    transform: translateY(-1px) rotate(-1deg);
  }
}

.cc-pinned-book__cover {
  position: relative;
  width: 44px;
  height: 58px;
  flex-shrink: 0;
  border-radius: var(--app-radius-xs);
  overflow: hidden;
  box-shadow: var(--cc-shadow-paper);
  transition: transform var(--app-motion-fast) var(--app-ease-out);
}

.cc-pinned-book__img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.cc-pinned-book__spine {
  position: absolute;
  inset: 0 auto 0 0;
  width: 4px;
  background: linear-gradient(
    90deg,
    color-mix(in srgb, var(--td-brand-color) 42%, transparent),
    transparent
  );
}

.cc-pinned-book__meta {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.cc-pinned-book__badge {
  display: inline-flex;
  align-self: flex-start;
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-pinned-book__title {
  font-family: var(--app-font-serif);
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--cc-ink-1);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cc-pinned-book__sub {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (prefers-reduced-motion: reduce) {
  .cc-pinned-book__cover {
    transition: none;
  }
  .cc-pinned-book:hover .cc-pinned-book__cover {
    transform: none;
  }
}
</style>
