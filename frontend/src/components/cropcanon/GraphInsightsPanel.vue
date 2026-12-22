<template>
  <section class="cc-graph-panel cc-enter">
    <header class="cc-graph-toolbar">
      <div class="cc-graph-toolbar__title-block">
        <h3 class="cc-graph-toolbar__title cc-serif-title">农学有向本体图谱与研究空白洞察</h3>
        <div class="cc-ontology-legend" aria-label="农学本体节点类型图例">
          <span
            v-for="legend in legendItems"
            :key="legend.type"
            class="cc-legend-pill"
            :style="{ backgroundColor: legend.bgVar, color: legend.inkVar }"
          >
            {{ legend.labelZh }}
          </span>
        </div>
        <div class="cc-edge-legend" aria-label="农学有向关系类型图例">
          <span
            v-for="edgeStyle in edgeLegendItems"
            :key="edgeStyle.type"
            class="cc-edge-legend__item"
          >
            <span class="cc-edge-legend__line" :style="{ backgroundColor: edgeStyle.colorVar }" aria-hidden="true" />
            <span>{{ edgeStyle.labelZh }}</span>
          </span>
        </div>
      </div>

      <form class="cc-graph-toolbar__search" @submit.prevent="fetchInsights">
        <t-input
          v-model.trim="queryInput"
          placeholder="输入品种、性状或病害词执行 HippoRAG-2 PPR 重排…"
          clearable
          class="cc-graph-search-input"
          @clear="fetchInsights"
        >
          <template #prefix-icon><t-icon name="search" size="15px" /></template>
        </t-input>
        <t-button theme="primary" :loading="loading" type="submit">
          运行图谱洞察
        </t-button>
      </form>
    </header>

    <div v-if="errorMsg" class="cc-graph-error" role="alert">
      <span>{{ errorMsg }}</span>
      <t-button size="small" variant="outline" @click="fetchInsights">重试加载</t-button>
    </div>

    <div class="cc-graph-stage">
      <div class="cc-graph-canvas-card">
        <div v-if="loading && !layout.nodes.length" class="cc-graph-placeholder">
          <t-loading size="medium" />
          <span>正在构建农学有向本体快照与个性化 PageRank 排序…</span>
        </div>

        <div v-else-if="graphNotEnabled" class="cc-graph-placeholder">
          <t-icon name="relation" size="32px" />
          <p class="cc-graph-placeholder__title">当前知识库尚未启用知识图谱</p>
          <p class="cc-graph-placeholder__sub">
            可在知识库设置中开启实体关系抽取，完成建图后即可在此查看农学有向本体网络与研究空白洞察。
          </p>
        </div>

        <div v-else-if="!layout.nodes.length" class="cc-graph-placeholder">
          <t-icon name="relation" size="32px" />
          <p class="cc-graph-placeholder__title">当前知识库暂无可展示的农学有向实体图谱</p>
          <p class="cc-graph-placeholder__sub">
            完成农学文献解析与实体关系抽取后，此处将自动呈现品种、基因座、农艺性状、病虫害与产区规程的有向网络。
          </p>
        </div>

        <svg
          v-else
          class="cc-graph-svg"
          :viewBox="`0 0 ${SVG_WIDTH} ${SVG_HEIGHT}`"
          role="img"
          aria-label="农学有向本体关系图谱"
        >
          <defs>
            <marker
              v-for="m in edgeMarkers"
              :key="m.id"
              :id="m.id"
              viewBox="0 0 10 10"
              refX="8"
              refY="5"
              markerWidth="6.5"
              markerHeight="6.5"
              orient="auto-start-reverse"
            >
              <path d="M 0 1.5 L 8.5 5 L 0 8.5 z" :fill="m.colorVar" />
            </marker>
          </defs>

          <g class="cc-graph-svg__edges">
            <g
              v-for="edge in layout.edges"
              :key="edge.key"
              class="cc-graph-edge"
              :class="{
                'is-highlighted': isEdgeHighlighted(edge),
                'is-dimmed': Boolean(selectedNode) && !isEdgeHighlighted(edge),
              }"
            >
              <path
                :d="edge.pathD"
                fill="none"
                class="cc-graph-edge__path"
                :style="{ stroke: edge.colorVar }"
                :marker-end="`url(#cc-arrow-${edge.markerKey})`"
              />
              <rect
                :x="edge.labelX - 30"
                :y="edge.labelY - 9"
                width="60"
                height="18"
                rx="9"
                ry="9"
                class="cc-graph-edge__tag-bg"
                :style="{ stroke: isEdgeHighlighted(edge) ? edge.colorVar : undefined }"
              />
              <text
                :x="edge.labelX"
                :y="edge.labelY + 4"
                text-anchor="middle"
                class="cc-graph-edge__label"
                :style="{ fill: isEdgeHighlighted(edge) ? edge.colorVar : undefined }"
              >
                {{ edge.labelZh }}
              </text>
            </g>
          </g>

          <g class="cc-graph-svg__nodes">
            <g
              v-for="node in layout.nodes"
              :key="node.id"
              class="cc-graph-node"
              :class="{
                'is-selected': selectedNode?.id === node.id,
                'is-neighbor': connectedNodeIds.has(node.id),
                'is-dimmed': Boolean(selectedNode) && selectedNode?.id !== node.id && !connectedNodeIds.has(node.id),
              }"
              :transform="`translate(${node.x}, ${node.y})`"
              role="button"
              tabindex="0"
              :aria-label="`${node.style.labelZh}：${node.title}`"
              @click="selectNode(node.id)"
              @keydown.enter.prevent="selectNode(node.id)"
              @keydown.space.prevent="selectNode(node.id)"
            >
              <rect
                :x="-node.pillWidth / 2"
                y="-18"
                :width="node.pillWidth"
                height="36"
                rx="18"
                ry="18"
                :style="{ fill: node.style.bgVar, stroke: node.style.strokeVar }"
                class="cc-graph-node__pill"
              />
              <text
                x="0"
                y="5"
                text-anchor="middle"
                :style="{ fill: node.style.inkVar }"
                class="cc-graph-node__title"
              >
                {{ truncateLabel(node.title, 12) }}
              </text>
            </g>
          </g>
        </svg>
      </div>

      <aside class="cc-inspector-card" aria-label="实体检视器">
        <div class="cc-inspector-card__head">
          <span class="cc-inspector-card__eyebrow">实体检视器</span>
          <span
            v-if="selectedNode"
            class="cc-legend-pill"
            :style="{ backgroundColor: selectedNode.style.bgVar, color: selectedNode.style.inkVar }"
          >
            {{ selectedNode.style.labelZh }}
          </span>
        </div>

        <template v-if="selectedNode">
          <h4 class="cc-inspector-card__title cc-serif-title">{{ selectedNode.title }}</h4>
          <p class="cc-inspector-card__desc">
            {{ selectedNode.description || '已纳入农学有向本体子图，可点击下方相邻实体追踪多跳机理链路。' }}
          </p>

          <div class="cc-inspector-section">
            <div class="cc-inspector-section__title cc-tabular">
              有向邻接关系（{{ selectedNodeEdges.length }}）
            </div>
            <div v-if="selectedNodeEdges.length" class="cc-neighbor-list">
              <button
                v-for="rel in selectedNodeEdges"
                :key="rel.key"
                type="button"
                class="cc-neighbor-chip cc-pressable"
                @click="selectNode(rel.peerId)"
              >
                <span class="cc-neighbor-chip__dir">{{ rel.directionLabel }}</span>
                <span class="cc-neighbor-chip__rel">{{ rel.labelZh }}</span>
                <strong class="cc-neighbor-chip__peer">{{ rel.peerTitle }}</strong>
              </button>
            </div>
            <p v-else class="cc-inspector-empty">当前快照内暂无直接有向边连接。</p>
          </div>

          <div class="cc-inspector-section">
            <div class="cc-inspector-section__title cc-tabular">
              HippoRAG-2 PPR 段落排序（{{ rankedPassages.length }}）
            </div>
            <div v-if="rankedPassages.length" class="cc-ppr-list">
              <div v-for="passage in rankedPassages" :key="passage.passage_id" class="cc-ppr-item">
                <div class="cc-ppr-item__meta cc-tabular">
                  <span class="cc-ppr-score">PPR {{ passage.ppr_score.toFixed(3) }}</span>
                  <span v-if="passage.hop_count !== undefined" class="cc-ppr-hop">
                    {{ passage.hop_count }} 跳可达
                  </span>
                </div>
                <p class="cc-ppr-item__text">{{ passage.content }}</p>
              </div>
            </div>
            <p v-else class="cc-inspector-empty">输入上方农学检索词后可生成关联段落个性化 PageRank 排序。</p>
          </div>
        </template>

        <p v-else class="cc-inspector-empty">点击左侧图谱中的任意胶囊节点，检视有向农艺关系与高权重证据段落。</p>
      </aside>
    </div>

    <div class="cc-insights-bottom">
      <article class="cc-gap-card">
        <header class="cc-bottom-head">
          <h4 class="cc-bottom-title cc-serif-title">Louvain 跨社区研究空白</h4>
          <span class="cc-bottom-badge cc-tabular">{{ researchGaps.length }} 项候选命题</span>
        </header>

        <div v-if="researchGaps.length" class="cc-gap-list">
          <div v-for="(gap, idx) in researchGaps" :key="`${gap.suggested_topic}-${idx}`" class="cc-gap-row">
            <div class="cc-gap-row__top">
              <strong class="cc-gap-row__topic">{{ gap.suggested_topic }}</strong>
              <span class="cc-gap-row__score cc-tabular">空白度 {{ (gap.gap_score * 100).toFixed(0) }}%</span>
              <span class="cc-gap-row__edge">{{ formatAgronomicEdgeZh(gap.suggested_edge_type) }}</span>
            </div>
            <p class="cc-gap-row__question">{{ gap.research_question }}</p>
            <button
              type="button"
              class="cc-gap-cta cc-pressable"
              @click="startGapResearchQA(gap.research_question)"
            >
              发起研究问答 →
            </button>
          </div>
        </div>
        <p v-else class="cc-inspector-empty">
          当前子图各社区间耦合充分，暂未检出高显著度跨社区空白桥接点。
        </p>
      </article>

      <article class="cc-community-card">
        <header class="cc-bottom-head">
          <h4 class="cc-bottom-title cc-serif-title">社区概览与截断提示</h4>
          <span v-if="insights?.louvain" class="cc-bottom-badge cc-tabular">
            模块度 {{ insights.louvain.modularity.toFixed(2) }}
          </span>
        </header>

        <div v-if="insights?.truncated" class="cc-truncation-alert" role="status">
          <strong>大规模图谱安全截断已启用：</strong>
          <span>{{ localizedTruncationReasons.join('；') || '已按节点与边连接度截取高信息密度核心子图。' }}</span>
          <span
            v-if="insights.snapshot?.dropped_nodes || insights.snapshot?.dropped_edges"
            class="cc-truncation-alert__counts cc-tabular"
          >
            （已省略 {{ insights.snapshot?.dropped_nodes || 0 }} 个外围节点 · {{ insights.snapshot?.dropped_edges || 0 }} 条次级边）
          </span>
        </div>

        <div v-if="communities.length" class="cc-community-pills">
          <div
            v-for="comm in communities"
            :key="comm.community_id"
            class="cc-community-pill"
          >
            <span class="cc-community-pill__head cc-tabular">
              社区 #{{ comm.community_id + 1 }} · {{ getAgronomicNodeStyle(comm.dominant_node_type).labelZh }} · {{ comm.node_count }} 节点
            </span>
            <span class="cc-community-pill__nodes">
              {{ (comm.node_titles || []).slice(0, 5).join('、') }}
            </span>
          </div>
        </div>
        <p v-else class="cc-inspector-empty">待图谱快照加载完成后显示 Louvain 拓扑社区分布。</p>

        <div v-if="bridgeNodes.length" class="cc-bridge-strip">
          <span class="cc-bridge-strip__label">跨社区桥接实体：</span>
          <span
            v-for="(b, idx) in bridgeNodes"
            :key="typeof b === 'string' ? b : `${b.title}-${b.home_community_id ?? idx}`"
            class="cc-bridge-tag"
          >
            {{ typeof b === 'string' ? b : b.title }}
          </span>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  analyzeAgronomicGraphInsights,
  type AgronomicGraphInsightsData,
  type PPRPassageRank,
} from '@/api/cropcanon'
import { useMenuStore } from '@/stores/menu'
import {
  AGRONOMIC_EDGE_STYLES,
  AGRONOMIC_NODE_STYLES,
  computeBotanicalGraphLayout,
  formatAgronomicEdgeZh,
  formatTruncationReasonZh,
  getAgronomicNodeStyle,
  type PositionedGraphEdge,
} from '@/views/knowledge/components/cropcanonKnowledgeHelpers'

const props = withDefaults(
  defineProps<{
    kbId: string
    initialQuery?: string
  }>(),
  {
    initialQuery: '',
  },
)

const SVG_WIDTH = 760
const SVG_HEIGHT = 400

const router = useRouter()
const menuStore = useMenuStore()

const queryInput = ref(props.initialQuery || '')
const loading = ref(false)
const errorMsg = ref('')
const graphNotEnabled = ref(false)
const insights = ref<AgronomicGraphInsightsData | null>(null)
const selectedNodeId = ref('')

const legendItems = Object.values(AGRONOMIC_NODE_STYLES)
const edgeLegendItems = Object.values(AGRONOMIC_EDGE_STYLES)
const edgeMarkers = [
  ...edgeLegendItems.map((item) => ({ id: `cc-arrow-${item.markerKey}`, colorVar: item.colorVar })),
  { id: 'cc-arrow-default', colorVar: 'var(--cc-ink-3)' },
]

const layout = computed(() => {
  const nodes = insights.value?.snapshot?.nodes || []
  const edges = insights.value?.snapshot?.edges || []
  return computeBotanicalGraphLayout(nodes, edges, SVG_WIDTH, SVG_HEIGHT)
})

const selectedNode = computed(
  () => layout.value.nodes.find((n) => n.id === selectedNodeId.value) || layout.value.nodes[0] || null,
)

const nodeTitleById = computed(() => {
  const map = new Map<string, string>()
  for (const n of layout.value.nodes) {
    map.set(n.id, n.title)
  }
  return map
})

function isEdgeHighlighted(edge: PositionedGraphEdge): boolean {
  const active = selectedNode.value
  if (!active) return false
  return edge.sourceId === active.id || edge.targetId === active.id
}

const connectedNodeIds = computed(() => {
  const set = new Set<string>()
  const active = selectedNode.value
  if (!active) return set
  for (const edge of layout.value.edges) {
    if (edge.sourceId === active.id) set.add(edge.targetId)
    if (edge.targetId === active.id) set.add(edge.sourceId)
  }
  return set
})

const selectedNodeEdges = computed(() => {
  const active = selectedNode.value
  if (!active) return []
  return layout.value.edges
    .filter((edge) => edge.sourceId === active.id || edge.targetId === active.id)
    .map((edge) => {
      const outgoing = edge.sourceId === active.id
      const peerId = outgoing ? edge.targetId : edge.sourceId
      return {
        key: edge.key,
        peerId,
        peerTitle: nodeTitleById.value.get(peerId) || peerId,
        labelZh: edge.labelZh,
        directionLabel: outgoing ? '出边 →' : '← 入边',
      }
    })
})

const rankedPassages = computed<PPRPassageRank[]>(() => {
  const all = insights.value?.ppr?.passages || []
  if (!all.length) return []
  const active = selectedNode.value
  if (!active) return all.slice(0, 5)
  const matched = all.filter(
    (p) =>
      (p.matched_entities || []).some((e) => e === active.title || e === active.id) ||
      p.content.includes(active.title),
  )
  return (matched.length > 0 ? matched : all).slice(0, 5)
})

const researchGaps = computed(() => insights.value?.louvain?.research_gaps || [])
const communities = computed(() => insights.value?.louvain?.communities || [])
const bridgeNodes = computed(() => insights.value?.louvain?.bridge_nodes || [])

const localizedTruncationReasons = computed(() =>
  (insights.value?.truncation_reasons || []).map(formatTruncationReasonZh).filter(Boolean),
)

function selectNode(nodeId: string) {
  selectedNodeId.value = nodeId
}

function truncateLabel(text: string, maxLen: number): string {
  const s = String(text || '')
  return s.length > maxLen ? `${s.slice(0, maxLen - 1)}…` : s
}

async function fetchInsights() {
  if (!props.kbId) return
  loading.value = true
  errorMsg.value = ''
  graphNotEnabled.value = false
  try {
    const res = await analyzeAgronomicGraphInsights(props.kbId, {
      query: queryInput.value || undefined,
      top_k: 8,
    })
    const payload = (res as any)?.data ?? res
    insights.value = payload || null
    const firstId = payload?.snapshot?.nodes?.[0]?.id || ''
    if (firstId && !payload?.snapshot?.nodes?.some((n: any) => n.id === selectedNodeId.value)) {
      selectedNodeId.value = firstId
    }
  } catch (err: any) {
    const status = err?.response?.status ?? err?.status
    const msg = String(err?.message || err?.error?.message || '')
    if (status === 409 || /not enabled/i.test(msg)) {
      insights.value = null
      graphNotEnabled.value = true
      errorMsg.value = ''
    } else {
      errorMsg.value = msg || '获取农学有向图谱洞察失败，请检查知识库权限或稍后重试。'
    }
  } finally {
    loading.value = false
  }
}

function startGapResearchQA(question: string) {
  const q = String(question || '').trim()
  if (!q) return
  menuStore.setPrefillQuery(q)
  router.push('/platform/creatChat')
}

watch(
  () => props.kbId,
  (nextKb) => {
    if (nextKb) void fetchInsights()
  },
)

onMounted(() => {
  if (props.kbId) void fetchInsights()
})
</script>

<style lang="less" scoped>
.cc-graph-panel {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
  height: 100%;
  overflow-y: auto;
  padding-bottom: var(--app-space-6);
}

.cc-graph-toolbar {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-4);
  padding: var(--app-space-4) var(--app-space-5);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-card-bg);
  box-shadow: var(--cc-shadow-panel);
}

.cc-graph-toolbar__title-block {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-graph-toolbar__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-ontology-legend {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-1);
}

.cc-edge-legend {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--app-space-3);
  margin-top: var(--app-space-1);
}

.cc-edge-legend__item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
}

.cc-edge-legend__line {
  width: 14px;
  height: 2px;
  border-radius: var(--app-radius-pill);
  flex-shrink: 0;
}

.cc-truncation-alert__counts {
  margin-left: var(--app-space-1);
  font-weight: 600;
}

.cc-legend-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.4;
}

.cc-graph-toolbar__search {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex: 1 1 320px;
  max-width: 460px;
}

.cc-graph-search-input {
  flex: 1;
  min-width: 180px;
}

.cc-graph-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--cc-radius-card);
  background: var(--cc-terracotta-soft);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-sm);
}

.cc-graph-stage {
  display: grid;
  grid-template-columns: minmax(0, 1.65fr) minmax(290px, 1fr);
  gap: var(--app-space-4);
  align-items: stretch;
}

.cc-graph-canvas-card {
  position: relative;
  min-height: 390px;
  border-radius: var(--cc-radius-panel);
  background: var(--cc-well-bg);
  box-shadow: var(--cc-shadow-paper);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}

.cc-graph-placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--app-space-2);
  max-width: 420px;
  padding: var(--app-space-6);
  text-align: center;
  color: var(--cc-ink-2);
  font-size: var(--app-text-sm);
}

.cc-graph-placeholder__title {
  margin: var(--app-space-1) 0 0;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-graph-placeholder__sub {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-3);
}

.cc-graph-svg {
  width: 100%;
  height: 100%;
  min-height: 380px;
  display: block;
}

.cc-graph-edge {
  transition: opacity var(--app-motion-fast) var(--app-ease-out);
}

.cc-graph-edge.is-dimmed {
  opacity: 0.22;
}

.cc-graph-edge__path {
  stroke: var(--cc-ink-3);
  stroke-width: 1.65;
  transition: stroke var(--app-motion-fast) var(--app-ease-out),
    stroke-width var(--app-motion-fast) var(--app-ease-out);
}

.cc-graph-edge.is-highlighted .cc-graph-edge__path {
  stroke-width: 2.6;
}

.cc-graph-edge__tag-bg {
  fill: var(--cc-card-bg);
  stroke: var(--cc-hairline);
  stroke-width: 1;
}

.cc-graph-edge__label {
  fill: var(--cc-ink-2);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  pointer-events: none;
}

.cc-graph-edge.is-highlighted .cc-graph-edge__label {
  font-weight: 600;
}

.cc-graph-node {
  cursor: pointer;
  outline: none;
  transition: opacity var(--app-motion-fast) var(--app-ease-out);
}

.cc-graph-node.is-dimmed {
  opacity: 0.36;
}

.cc-graph-node__pill {
  stroke-width: 1.5;
  filter: drop-shadow(0 4px 10px rgba(18, 46, 36, 0.08));
  transition: stroke-width var(--app-motion-fast) var(--app-ease-out);
}

.cc-graph-node.is-selected .cc-graph-node__pill {
  stroke-width: 2.8;
}

.cc-graph-node:focus-visible .cc-graph-node__pill {
  stroke-width: 3;
}

.cc-graph-node__title {
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 600;
  pointer-events: none;
}

.cc-inspector-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
  padding: var(--app-space-4) var(--app-space-5);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-card-bg);
  box-shadow: var(--cc-shadow-panel);
}

.cc-inspector-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-inspector-card__eyebrow {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-inspector-card__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-inspector-card__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.6;
  color: var(--cc-ink-2);
}

.cc-inspector-section {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding-top: var(--app-space-2);
  border-top: 1px solid var(--cc-hairline);
}

.cc-inspector-section__title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-2);
}

.cc-neighbor-list {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-1);
}

.cc-neighbor-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: 1px solid var(--cc-hairline-strong);
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-1);
  font-family: var(--app-font-family);
  font-size: var(--app-text-2xs);
  cursor: pointer;
}

.cc-neighbor-chip__dir {
  color: var(--cc-ink-3);
}

.cc-neighbor-chip__rel {
  color: var(--td-brand-color);
  font-weight: 600;
}

.cc-ppr-list {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  max-height: 196px;
  overflow-y: auto;
}

.cc-ppr-item {
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-ppr-item__meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  margin-bottom: 4px;
  font-size: var(--app-text-2xs);
}

.cc-ppr-score {
  color: var(--td-brand-color);
  font-weight: 700;
}

.cc-ppr-hop {
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-weight: 600;
}

.cc-ppr-item__text {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-1);
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.cc-inspector-empty {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-3);
}

.cc-insights-bottom {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--app-space-4);
}

.cc-gap-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
  padding: var(--app-space-4) var(--app-space-5);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-sage-well);
  box-shadow: var(--cc-shadow-paper);
}

.cc-community-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
  padding: var(--app-space-4) var(--app-space-5);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-card-bg);
  box-shadow: var(--cc-shadow-panel);
}

.cc-bottom-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-bottom-title {
  margin: 0;
  font-size: var(--app-text-xl);
  color: var(--cc-ink-1);
}

.cc-bottom-badge {
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-gap-list {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-gap-row {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  padding: var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-card-bg);
}

.cc-gap-row__top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.cc-gap-row__topic {
  font-size: var(--app-text-md);
  color: var(--cc-ink-1);
}

.cc-gap-row__score {
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
  font-weight: 700;
}

.cc-gap-row__edge {
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-gap-row__question {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-2);
}

.cc-gap-cta {
  align-self: flex-start;
  margin-top: var(--app-space-1);
  padding: 5px 12px;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  font-weight: 600;
  cursor: pointer;
}

.cc-truncation-alert {
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
  font-size: var(--app-text-xs);
  line-height: 1.55;
}

.cc-community-pills {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-community-pill {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-community-pill__head {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-community-pill__nodes {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-bridge-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  padding-top: var(--app-space-2);
  border-top: 1px solid var(--cc-hairline);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-bridge-strip__label {
  font-weight: 600;
}

.cc-bridge-tag {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

@media (max-width: 1080px) {
  .cc-graph-stage,
  .cc-insights-bottom {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (hover: hover) and (pointer: fine) {
  .cc-neighbor-chip:hover {
    border-color: var(--td-brand-color);
    transform: translateY(-1px);
  }
  .cc-gap-cta:hover {
    background: var(--td-brand-color-hover);
    transform: translateY(-1px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-graph-edge,
  .cc-graph-edge__path,
  .cc-graph-node,
  .cc-graph-node__pill {
    transition: none;
  }
}
</style>
