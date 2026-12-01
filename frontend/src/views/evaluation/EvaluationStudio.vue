<template>
  <div class="cc-eval-studio">
    <BotanicalHeroBanner
      eyebrow="CropCanon 评测与长专著蒸馏"
      title="农学科研基准评测与专著滚动记忆工作台"
      subtitle="持久化保存农学 Bench 评测轨迹，支持跨版本指标对比与长专著 SHA-256 断点无损蒸馏。"
      compact
    />
  </div>
</template>

<script setup lang="ts">
import BotanicalHeroBanner from '@/components/cropcanon/BotanicalHeroBanner.vue'
</script>

<style lang="less" scoped>
.cc-eval-studio {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--app-space-6);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-5);
}
</style>
