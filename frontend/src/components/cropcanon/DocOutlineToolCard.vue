<template>
  <section class="cc-outline-card cc-enter" aria-label="文档目录大纲结构">
    <header class="cc-outline-head">
      <div class="cc-outline-head__title-group">
        <span class="cc-outline-badge">章节目录导航</span>
        <h4 class="cc-outline-doc-title">{{ docTitle }}</h4>
      </div>

      <div class="cc-outline-head__meta cc-tabular">
        <span class="cc-outline-meta-pill">{{ totalSectionCount }} 个章节</span>
        <span v-if="pageRangeSummary" class="cc-outline-meta-pill">{{ pageRangeSummary }}</span>
        <span v-if="sectionFilter" class="cc-outline-filter-pill">
          筛选：{{ sectionFilter }}
        </span>
        <button
          v-if="hasNestedNodes"
          type="button"
          class="cc-outline-action-btn cc-pressable"
          @click="toggleExpandAll"
        >
          {{ allExpanded ? '全部折叠' : '全部展开' }}
        </button>
      </div>
    </header>

    <div v-if="visibleRows.length > 0" class="cc-outline-list" role="tree">
      <div
        v-for="row in visibleRows"
        :key="row.node.section_id"
        class="cc-outline-row"
        :class="{ 'is-selected': selectedId === row.node.section_id }"
        :style="{ paddingLeft: `${10 + Math.min(row.depth, 4) * 16}px` }"
        role="treeitem"
        :aria-expanded="row.hasChildren ? row.isExpanded : undefined"
        @click="selectNode(row.node)"
      >
        <button
          v-if="row.hasChildren"
          type="button"
          class="cc-outline-chevron cc-pressable"
          :aria-label="row.isExpanded ? '折叠子章节' : '展开子章节'"
          @click.stop="toggleNode(row.node.section_id)"
        >
          <svg class="cc-outline-chevron__svg" :class="{ 'is-open': row.isExpanded }" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <path d="M4.5 3L7.5 6L4.5 9" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </button>
        <span v-else class="cc-outline-leaf-dot" aria-hidden="true" />

        <span class="cc-outline-row__id cc-tabular">{{ row.node.section_id }}</span>
        <span class="cc-outline-row__title">{{ row.node.title }}</span>

        <span class="cc-outline-row__pills cc-tabular">
          <span v-if="formatPageSpan(row.node)" class="cc-outline-page-pill">
            {{ formatPageSpan(row.node) }}
          </span>
          <span v-if="row.node.chunk_count" class="cc-outline-chunk-pill">
            {{ row.node.chunk_count }} 段
          </span>
        </span>
      </div>
    </div>

    <div v-else class="cc-outline-empty">
      当前文档尚未提取出分层章节大纲，可按分段读取正文。
    </div>

    <div v-if="selectedNode" class="cc-outline-inspector">
      <div class="cc-outline-inspector__main">
        <div class="cc-outline-inspector__path">
          {{ selectedNode.path || selectedNode.title }}
        </div>
        <div class="cc-outline-inspector__meta cc-tabular">
          <span v-if="formatPageSpan(selectedNode)">页码范围：{{ formatPageSpan(selectedNode) }}</span>
          <span v-if="formatChunkSpan(selectedNode)">分段索引：{{ formatChunkSpan(selectedNode) }}</span>
        </div>
      </div>

      <button
        type="button"
        class="cc-outline-copy-btn cc-pressable"
        @click.stop="copyLocator(selectedNode)"
      >
        {{ copiedId === selectedNode.section_id ? '已复制定位' : '复制定位' }}
      </button>
    </div>

    <div v-if="drillDownChunks.length > 0" class="cc-outline-drill">
      <button
        type="button"
        class="cc-outline-action-btn cc-pressable"
        :aria-expanded="drillExpanded"
        @click="drillExpanded = !drillExpanded"
      >
        <span class="cc-tabular">
          {{ drillExpanded ? '收起章节命中分段' : `展开章节命中分段（${drillDownChunks.length}）` }}
        </span>
      </button>

      <div v-if="drillExpanded" class="cc-outline-drill__list">
        <article
          v-for="chunk in drillDownChunks"
          :key="chunk.chunk_id"
          class="cc-outline-drill-item"
        >
          <div class="cc-outline-drill-item__head cc-tabular">
            <span v-if="chunk.section_id" class="cc-outline-row__id">{{ chunk.section_id }}</span>
            <span v-if="chunk.page" class="cc-outline-page-pill">P.{{ chunk.page }}</span>
            <span class="cc-outline-chunk-pill">分段 #{{ chunk.chunk_index }}</span>
          </div>
          <p class="cc-outline-drill-item__body">{{ chunk.content }}</p>
        </article>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import type { DocOutlineDrillChunk, DocOutlineNode } from '@/api/cropcanon'

interface FlattenedOutlineRow {
  node: DocOutlineNode
  depth: number
  hasChildren: boolean
  isExpanded: boolean
}

const props = defineProps<{
  data: {
    knowledge_id?: string
    title?: string
    outline?: DocOutlineNode[]
    flat_sections?: DocOutlineNode[]
    section_filter?: string
    drill_down_chunks?: DocOutlineDrillChunk[]
  } | Record<string, any>
}>()

const expandedIds = ref<Set<string>>(new Set())
const selectedId = ref('')
const copiedId = ref('')
const drillExpanded = ref(false)

const rawData = computed(() => props.data || {})
const docTitle = computed(() => String(rawData.value.title || '文档章节目录').trim())
const sectionFilter = computed(() => String(rawData.value.section_filter || '').trim())

const outlineRoots = computed<DocOutlineNode[]>(() => {
  if (Array.isArray(rawData.value.outline) && rawData.value.outline.length > 0) {
    return rawData.value.outline
  }
  if (Array.isArray(rawData.value.flat_sections) && rawData.value.flat_sections.length > 0) {
    return rawData.value.flat_sections
  }
  return []
})

const drillDownChunks = computed<DocOutlineDrillChunk[]>(() =>
  Array.isArray(rawData.value.drill_down_chunks) ? rawData.value.drill_down_chunks : [],
)

function collectAllNodes(nodes: DocOutlineNode[]): DocOutlineNode[] {
  const result: DocOutlineNode[] = []
  const stack = [...nodes]
  while (stack.length > 0) {
    const current = stack.shift()!
    result.push(current)
    if (Array.isArray(current.children) && current.children.length > 0) {
      stack.unshift(...current.children)
    }
  }
  return result
}

const allNodes = computed<DocOutlineNode[]>(() => {
  if (Array.isArray(rawData.value.flat_sections) && rawData.value.flat_sections.length > 0) {
    return rawData.value.flat_sections
  }
  return collectAllNodes(outlineRoots.value)
})

const totalSectionCount = computed(() => allNodes.value.length)

const expandableIds = computed<string[]>(() =>
  collectAllNodes(outlineRoots.value)
    .filter((node) => Array.isArray(node.children) && node.children.length > 0)
    .map((node) => node.section_id),
)

const hasNestedNodes = computed(() => expandableIds.value.length > 0)
const allExpanded = computed(
  () => hasNestedNodes.value && expandableIds.value.every((id) => expandedIds.value.has(id)),
)

const pageRangeSummary = computed(() => {
  let minPage = Infinity
  let maxPage = 0
  for (const node of allNodes.value) {
    if (typeof node.page_start === 'number' && node.page_start > 0 && node.page_start < minPage) {
      minPage = node.page_start
    }
    const endCandidate =
      typeof node.page_end === 'number' && node.page_end > 0
        ? node.page_end
        : typeof node.page_start === 'number' && node.page_start > 0
          ? node.page_start
          : 0
    if (endCandidate > maxPage) maxPage = endCandidate
  }
  if (!Number.isFinite(minPage) || maxPage <= 0) return ''
  return minPage === maxPage ? `P.${minPage}` : `P.${minPage}–P.${maxPage}`
})

watch(
  outlineRoots,
  (roots) => {
    const initialExpanded = new Set<string>()
    const flat = collectAllNodes(roots)
    if (flat.length <= 16) {
      for (const n of flat) {
        if (n.children && n.children.length > 0) initialExpanded.add(n.section_id)
      }
    } else {
      for (const root of roots) {
        if (root.children && root.children.length > 0) initialExpanded.add(root.section_id)
      }
    }
    expandedIds.value = initialExpanded
    selectedId.value = roots[0]?.section_id || ''
    drillExpanded.value = false
  },
  { immediate: true },
)

const visibleRows = computed<FlattenedOutlineRow[]>(() => {
  const rows: FlattenedOutlineRow[] = []
  const visit = (nodes: DocOutlineNode[], depth: number) => {
    for (const node of nodes) {
      const hasChildren = Array.isArray(node.children) && node.children.length > 0
      const isExpanded = expandedIds.value.has(node.section_id)
      rows.push({ node, depth, hasChildren, isExpanded })
      if (hasChildren && isExpanded) {
        visit(node.children!, depth + 1)
      }
    }
  }
  visit(outlineRoots.value, 0)
  return rows
})

const selectedNode = computed<DocOutlineNode | null>(
  () => allNodes.value.find((n) => n.section_id === selectedId.value) || null,
)

function toggleNode(sectionId: string) {
  const next = new Set(expandedIds.value)
  if (next.has(sectionId)) next.delete(sectionId)
  else next.add(sectionId)
  expandedIds.value = next
}

function toggleExpandAll() {
  if (allExpanded.value) {
    expandedIds.value = new Set()
  } else {
    expandedIds.value = new Set(expandableIds.value)
  }
}

function selectNode(node: DocOutlineNode) {
  selectedId.value = node.section_id
}

function formatPageSpan(node: DocOutlineNode): string {
  const start = Number(node.page_start)
  const end = Number(node.page_end)
  if (Number.isFinite(start) && start > 0) {
    if (Number.isFinite(end) && end > start) {
      return `P.${start}–P.${end}`
    }
    return `P.${start}`
  }
  return ''
}

function formatChunkSpan(node: DocOutlineNode): string {
  const start = Number(node.chunk_start)
  const end = Number(node.chunk_end)
  if (Number.isFinite(start) && start >= 0) {
    if (Number.isFinite(end) && end > start) {
      return `#${start}–#${end}`
    }
    return `#${start}`
  }
  return ''
}

async function copyLocator(node: DocOutlineNode) {
  const pageSpan = formatPageSpan(node)
  const chunkSpan = formatChunkSpan(node)
  const parts = [
    `《${docTitle.value}》`,
    node.path || node.title,
    pageSpan || undefined,
    chunkSpan ? `分段 ${chunkSpan}` : undefined,
  ].filter(Boolean)
  const text = parts.join(' · ')
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    }
    copiedId.value = node.section_id
    MessagePlugin.success('已复制章节定位')
    setTimeout(() => {
      if (copiedId.value === node.section_id) copiedId.value = ''
    }, 1800)
  } catch {
    MessagePlugin.warning('当前环境不支持自动写入剪贴板')
  }
}
</script>

<style lang="less" scoped>
.cc-outline-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding: 12px 14px;
  border-radius: var(--cc-radius-card);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-outline-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-outline-head__title-group {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1;
}

.cc-outline-badge {
  flex-shrink: 0;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-outline-doc-title {
  margin: 0;
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-ink-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cc-outline-head__meta {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.cc-outline-meta-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
  font-size: var(--app-text-2xs);
}

.cc-outline-filter-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-soft);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-outline-action-btn {
  padding: 2px 9px;
  border: 1px solid var(--cc-hairline);
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-outline-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 280px;
  overflow-y: auto;
  padding: 4px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-outline-row {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  border-radius: var(--app-radius-sm);
  cursor: pointer;
  transition: background-color var(--app-motion-instant) var(--app-ease-out);

  &.is-selected {
    background: var(--cc-sage-well);
  }
}

.cc-outline-chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  padding: 0;
  border: none;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--cc-ink-2);
  cursor: pointer;
  flex-shrink: 0;
}

.cc-outline-chevron__svg {
  width: 12px;
  height: 12px;
  transition: transform var(--app-motion-fast) var(--app-ease-out);

  &.is-open {
    transform: rotate(90deg);
  }
}

.cc-outline-leaf-dot {
  width: 5px;
  height: 5px;
  margin: 0 6px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-ink-3);
  flex-shrink: 0;
}

.cc-outline-row__id {
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  flex-shrink: 0;
}

.cc-outline-row__title {
  flex: 1;
  min-width: 0;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cc-outline-row__pills {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.cc-outline-page-pill {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-outline-chunk-pill {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-card-bg);
  color: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
}

.cc-outline-empty {
  padding: 12px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-outline-inspector {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  padding: 8px 10px;
  border-radius: var(--app-radius-md);
  background: color-mix(in srgb, var(--cc-sage-well) 65%, var(--cc-card-bg));
  border: 1px solid color-mix(in srgb, var(--td-brand-color) 14%, transparent);
}

.cc-outline-inspector__main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1;
}

.cc-outline-inspector__path {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-1);
  word-break: break-word;
}

.cc-outline-inspector__meta {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
}

.cc-outline-copy-btn {
  flex-shrink: 0;
  padding: 4px 10px;
  border: 1px solid color-mix(in srgb, var(--td-brand-color) 28%, transparent);
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  cursor: pointer;
}

.cc-outline-drill {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding-top: 2px;
}

.cc-outline-drill__list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-outline-drill-item {
  padding: 8px 10px;
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-outline-drill-item__head {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 4px;
}

.cc-outline-drill-item__body {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-1);
  white-space: pre-wrap;
}

@media (hover: hover) and (pointer: fine) {
  .cc-outline-row:hover {
    background: var(--cc-card-bg);
  }

  .cc-outline-row.is-selected:hover {
    background: var(--cc-sage-well);
  }

  .cc-outline-action-btn:hover {
    background: var(--cc-sage-well);
    color: var(--cc-sage-ink);
  }

  .cc-outline-copy-btn:hover {
    background: var(--td-brand-color-hover);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-outline-row,
  .cc-outline-chevron__svg {
    transition: none;
  }
}
</style>
