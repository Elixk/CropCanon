<template>
  <button type="button" class="cc-ops-open" aria-haspopup="dialog" @click="open = true">
    <t-icon name="chart" aria-hidden="true" />运行看板
  </button>
  <t-dialog v-model:visible="open" header="运行看板" :footer="false" width="min(520px, 94vw)">
    <div class="cc-ops" aria-live="polite" :aria-busy="loading">
      <p>当前租户全部知识库（含试验库） · 北京时间</p>
      <p v-if="loading" role="status">正在读取运行数据…</p>
      <template v-else-if="snapshot">
        <dl>
          <div v-for="(label, key) in operationMetrics" :key="key" :class="{
            attention: (key === 'failed' || key === 'quarantined') && snapshot[key] > 0,
          }">
            <dt>{{ label }}</dt>
            <dd class="cc-tabular">{{ snapshot[key].toLocaleString('zh-CN') }}</dd>
          </div>
        </dl>
        <p>风险隔离与解析状态可能重叠，已完成的文档也可能被隔离。</p>
        <section class="cc-ops-backup">
          <strong>隔离栈备份</strong>
          <span :class="{ attention: backup.alert }">{{ backup.label }}</span>
          <time v-if="backup.time" :datetime="snapshot.backup_at">{{ backup.time }}</time>
        </section>
      </template>
      <p v-else role="alert">未能获取运行数据，请重试。</p>
      <t-button size="small" variant="outline" :disabled="loading" @click="revision++">
        {{ !loading && !snapshot ? '重试' : '刷新' }}
      </t-button>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getOperations, operationMetrics, type OperationsSnapshot } from '@/api/cropcanonOperations'

const props = defineProps<{ tenantId: number }>()
const open = ref(false)
const loading = ref(false)
const revision = ref(0)
const snapshot = ref<OperationsSnapshot>()

watch([open, revision, () => props.tenantId], async ([visible], _, onCleanup) => {
  snapshot.value = undefined
  if (!visible) return
  let active = true
  onCleanup(() => { active = false })
  loading.value = true
  try {
    const result = await getOperations(props.tenantId)
    if (active) snapshot.value = result
  } catch {
    // A missing response must not look like an empty tenant or a healthy backup.
    if (active) snapshot.value = undefined
  } finally {
    if (active) loading.value = false
  }
})

const backup = computed(() => {
  const status = snapshot.value?.backup_status
  const at = Date.parse(snapshot.value?.backup_at || '')
  const time = Number.isFinite(at) ? new Date(at).toLocaleString('zh-CN', {
    timeZone: 'Asia/Shanghai', dateStyle: 'short', timeStyle: 'medium', hour12: false,
  }) : ''
  if (status === 'failed') return { label: '最近一次失败', alert: true, time }
  if (status === 'stale') return { label: '超过 36 小时未更新', alert: true, time }
  if (status === 'ok' && time) return { label: '最近一次成功', alert: false, time }
  return { label: '暂无可核验的备份记录', alert: false, time: '' }
})
</script>

<style scoped>
.cc-ops-open {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  padding: 8px 14px; border-radius: var(--cc-radius-card); border: 1px solid var(--cc-hairline-strong);
  background: var(--cc-sage-well); color: var(--cc-sage-ink); font: inherit;
  font-size: var(--app-text-sm); font-weight: 600; cursor: pointer; --wails-draggable: no-drag;
}
.cc-ops-open:hover { background: var(--cc-sage-pill); }
.cc-ops { max-height: 65vh; overflow-y: auto; color: var(--cc-ink-2); }
.cc-ops p { margin: 0 0 14px; font-size: var(--app-text-sm); }
.cc-ops dl {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(min(128px, 100%), 1fr));
  gap: 8px; margin: 0 0 12px;
}
.cc-ops dl div { padding: 12px; background: var(--cc-well-bg); border-radius: var(--cc-radius-card); }
.cc-ops dd { margin: 4px 0 0; font-size: 20px; font-weight: 600; overflow-wrap: anywhere; }
.cc-ops .attention { color: var(--cc-terracotta-ink); }
.cc-ops-backup {
  display: flex; align-items: baseline; flex-wrap: wrap; gap: 6px 12px;
  padding: 14px 0; border-top: 1px solid var(--cc-hairline);
}
.cc-ops-backup time { font-size: var(--app-text-sm); }
</style>
