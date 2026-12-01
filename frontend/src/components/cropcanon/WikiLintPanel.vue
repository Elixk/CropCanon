<template>
  <section class="cc-wiki-lint cc-enter" aria-label="专题 Wiki 健康巡检面板">
    <header class="cc-wiki-lint__head">
      <div class="cc-wiki-lint__title-wrap">
        <h3 class="cc-wiki-lint__title cc-serif-title">专题 Wiki 健康巡检与双链补丁</h3>
        <p class="cc-wiki-lint__sub">
          自动核查跨词条农艺数值矛盾、已废止农业标准（NY/T · GB/T）与双链断链，支持不改动原文措辞的补丁式双链重建。
        </p>
      </div>
      <div class="cc-wiki-lint__actions">
        <t-button size="small" variant="outline" :loading="loading" @click="fetchLintReport">
          重新巡检
        </t-button>
        <button
          v-if="canEdit"
          type="button"
          class="cc-rebuild-btn cc-pressable"
          :disabled="rebuilding"
          @click="handleRebuildLinks"
        >
          <t-loading v-if="rebuilding" size="small" />
          <span>{{ rebuilding ? '正在重建双链…' : '补丁式重建双链' }}</span>
        </button>
      </div>
    </header>

    <div class="cc-wiki-lint__kpis">
      <div class="cc-lint-kpi" :class="{ 'cc-lint-kpi--alert': summary.contradictionCount > 0 }">
        <span class="cc-lint-kpi__label">矛盾数值与废止标准</span>
        <strong class="cc-lint-kpi__val cc-tabular">{{ summary.contradictionCount }}</strong>
      </div>
      <div class="cc-lint-kpi" :class="{ 'cc-lint-kpi--warn': summary.brokenLinkCount > 0 }">
        <span class="cc-lint-kpi__label">断链与待修复</span>
        <strong class="cc-lint-kpi__val cc-tabular">{{ summary.brokenLinkCount }}</strong>
      </div>
      <div class="cc-lint-kpi">
        <span class="cc-lint-kpi__label">孤立或过短页</span>
        <strong class="cc-lint-kpi__val cc-tabular">{{ summary.orphanOrShortCount }}</strong>
      </div>
    </div>

    <div v-if="errorMsg" class="cc-wiki-lint__error" role="alert">
      <span>{{ errorMsg }}</span>
      <t-button size="small" variant="text" @click="fetchLintReport">重试</t-button>
    </div>

    <div v-else-if="loading && !issues.length" class="cc-wiki-lint__empty">
      <t-loading size="small" />
      <span>正在扫描专题词条双链拓扑与农艺标准一致性…</span>
    </div>

    <div v-else-if="!issues.length" class="cc-wiki-lint__healthy">
      <span class="cc-healthy-pill">巡检全绿</span>
      <span>当前专题 Wiki 未检出数值矛盾、废止标准或断链词条。</span>
    </div>

    <div v-else class="cc-wiki-lint__list">
      <article
        v-for="(issue, idx) in issues"
        :key="`${issue.page_slug}-${issue.type}-${idx}`"
        class="cc-lint-item"
        :class="{ 'cc-lint-item--critical': isCriticalIssue(issue.type) }"
      >
        <div class="cc-lint-item__top">
          <span
            class="cc-lint-type-pill"
            :class="{
              'is-critical': isCriticalIssue(issue.type),
              'is-warn': issue.type === 'broken_link',
            }"
          >
            {{ formatWikiLintTypeZh(issue.type) }}
          </span>
          <button
            type="button"
            class="cc-lint-slug-link cc-pressable"
            :title="`打开词条：${issue.page_slug}`"
            @click="emit('select-slug', issue.page_slug)"
          >
            词条：{{ issue.page_slug }}
          </button>
          <span v-if="issue.target_slug" class="cc-lint-target">
            失效目标：{{ issue.target_slug }}
          </span>
        </div>

        <p class="cc-lint-item__desc">{{ issue.description }}</p>

        <div v-if="issue.repair_candidates?.length" class="cc-lint-candidates">
          <span class="cc-lint-candidates__label">候选修复词条：</span>
          <button
            v-for="cand in issue.repair_candidates"
            :key="cand"
            type="button"
            class="cc-candidate-pill cc-pressable"
            :title="`跳转并核对候选词条 ${cand}`"
            @click="handleCandidateClick(cand)"
          >
            {{ cand }}
          </button>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { getWikiLintReport, rebuildWikiLinks, type WikiLintIssue } from '@/api/cropcanon'
import {
  formatWikiLintTypeZh,
  summarizeWikiLintIssues,
} from '@/views/knowledge/components/cropcanonKnowledgeHelpers'

const props = withDefaults(
  defineProps<{
    kbId: string
    canEdit?: boolean
  }>(),
  {
    canEdit: false,
  },
)

const emit = defineEmits<{
  (e: 'select-slug', slug: string): void
  (e: 'rebuilt'): void
}>()

const loading = ref(false)
const rebuilding = ref(false)
const errorMsg = ref('')
const issues = ref<WikiLintIssue[]>([])

const summary = computed(() => summarizeWikiLintIssues(issues.value))

function isCriticalIssue(type?: string): boolean {
  return type === 'contradiction' || type === 'outdated_standard'
}

async function fetchLintReport() {
  if (!props.kbId) return
  loading.value = true
  errorMsg.value = ''
  try {
    const res = await getWikiLintReport(props.kbId)
    const raw = (res as any)?.data ?? res
    if (Array.isArray(raw)) {
      issues.value = raw
    } else if (raw && Array.isArray(raw.issues)) {
      issues.value = raw.issues
    } else {
      issues.value = []
    }
  } catch (err: any) {
    errorMsg.value = err?.message || '拉取 Wiki 健康巡检报告失败，请稍后重试。'
  } finally {
    loading.value = false
  }
}

async function handleRebuildLinks() {
  if (!props.kbId || rebuilding.value) return
  rebuilding.value = true
  try {
    await rebuildWikiLinks(props.kbId)
    MessagePlugin.success('已完成无损补丁式双链重建，原文段落与引文标号保持不变')
    await fetchLintReport()
    emit('rebuilt')
  } catch (err: any) {
    MessagePlugin.error(err?.message || '重建 Wiki 双链失败，请稍后重试')
  } finally {
    rebuilding.value = false
  }
}

function handleCandidateClick(candidateSlug: string) {
  emit('select-slug', candidateSlug)
  MessagePlugin.info(`已定位至候选词条「${candidateSlug}」，可核对标题后替换断链`)
}

watch(
  () => props.kbId,
  (nextId) => {
    if (nextId) void fetchLintReport()
  },
)

onMounted(() => {
  if (props.kbId) void fetchLintReport()
})
</script>

<style lang="less" scoped>
.cc-wiki-lint {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
  padding: var(--app-space-4);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-card-bg);
}

.cc-wiki-lint__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-3);
}

.cc-wiki-lint__title-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  max-width: 540px;
}

.cc-wiki-lint__title {
  margin: 0;
  font-size: var(--app-text-xl);
  color: var(--cc-ink-1);
}

.cc-wiki-lint__sub {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-2);
}

.cc-wiki-lint__actions {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-shrink: 0;
}

.cc-rebuild-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 5px 14px;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 600;
  cursor: pointer;
}

.cc-rebuild-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.cc-wiki-lint__kpis {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--app-space-2);
}

.cc-lint-kpi {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
}

.cc-lint-kpi--alert {
  background: var(--cc-terracotta-soft);
}

.cc-lint-kpi--warn {
  background: color-mix(in srgb, var(--cc-ochre-pill) 55%, var(--cc-card-bg));
}

.cc-lint-kpi__label {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
  font-weight: 500;
}

.cc-lint-kpi__val {
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
  line-height: 1.25;
}

.cc-lint-kpi--alert .cc-lint-kpi__val {
  color: var(--cc-terracotta-ink);
}

.cc-lint-kpi--warn .cc-lint-kpi__val {
  color: var(--cc-ochre-ink);
}

.cc-wiki-lint__error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-terracotta-soft);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-xs);
}

.cc-wiki-lint__empty {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: var(--app-space-4);
  color: var(--cc-ink-2);
  font-size: var(--app-text-xs);
}

.cc-wiki-lint__healthy {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-xs);
}

.cc-healthy-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 700;
}

.cc-wiki-lint__list {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  max-height: 440px;
  overflow-y: auto;
}

.cc-lint-item {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  padding: var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
}

.cc-lint-item--critical {
  background: var(--cc-terracotta-soft);
  border: 1px solid color-mix(in srgb, var(--cc-terracotta) 25%, transparent);
}

.cc-lint-item__top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.cc-lint-type-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-lint-type-pill.is-critical {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-lint-type-pill.is-warn {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-lint-slug-link {
  border: 0;
  padding: 2px 8px;
  border-radius: var(--app-radius-sm);
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 600;
  cursor: pointer;
}

.cc-lint-target {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-lint-item__desc {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-1);
}

.cc-lint-candidates {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  margin-top: 2px;
}

.cc-lint-candidates__label {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
  font-weight: 600;
}

.cc-candidate-pill {
  padding: 2px 9px;
  border: 1px solid var(--cc-hairline-strong);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  cursor: pointer;
}

@media (max-width: 640px) {
  .cc-wiki-lint__kpis {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (hover: hover) and (pointer: fine) {
  .cc-rebuild-btn,
  .cc-candidate-pill,
  .cc-lint-slug-link {
    transition: background-color var(--app-motion-fast) var(--app-ease-out),
      transform var(--app-motion-fast) var(--app-ease-out);
  }
  .cc-rebuild-btn:hover:not(:disabled) {
    background: var(--td-brand-color-hover);
    transform: translateY(-1px);
  }
  .cc-candidate-pill:hover,
  .cc-lint-slug-link:hover {
    background: var(--cc-sage-well);
    transform: translateY(-1px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-rebuild-btn,
  .cc-candidate-pill,
  .cc-lint-slug-link {
    transition: none;
  }
}
</style>
