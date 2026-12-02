<template>
  <t-dialog
    :visible="visible"
    header="沉淀已核验问答至专题 Wiki"
    width="620px"
    :confirm-btn="promotedResult ? null : { content: '确认沉淀词条', loading: submitting, disabled: !canSubmit }"
    :cancel-btn="{ content: promotedResult ? '关闭' : '取消' }"
    destroy-on-close
    @update:visible="emit('update:visible', $event)"
    @confirm="handleSubmit"
    @close="handleClose"
  >
    <div v-if="promotedResult" class="cc-promote-success cc-enter">
      <div class="cc-promote-success__header">
        <span class="cc-promote-success__badge">已写入专题 Wiki</span>
        <h3 class="cc-promote-success__title cc-serif-title">{{ promotedResult.page.title }}</h3>
        <div class="cc-promote-success__slug">词条标识：{{ promotedResult.page.slug }}</div>
      </div>

      <div v-if="mappingEntries.length > 0" class="cc-promote-mapping">
        <div class="cc-promote-mapping__label">引文序号重排映射</div>
        <div class="cc-promote-mapping__pills">
          <span
            v-for="[srcLabel, targetNum] in mappingEntries"
            :key="srcLabel"
            class="cc-mapping-pill cc-tabular"
          >
            {{ srcLabel }} → [{{ targetNum }}]
          </span>
        </div>
      </div>

      <div v-if="promotedResult.renumbered_answer" class="cc-promote-preview">
        <div class="cc-promote-preview__label">重排后词条正文预览</div>
        <div class="cc-promote-preview__body">{{ promotedResult.renumbered_answer }}</div>
      </div>

      <div class="cc-promote-success__actions">
        <button type="button" class="cc-open-wiki-btn cc-pressable" @click="openPromotedWikiPage">
          前往知识库查看词条
        </button>
      </div>
    </div>

    <div v-else class="cc-promote-form">
      <div class="cc-field">
        <label class="cc-field__label">目标专题知识库</label>
        <t-select
          v-model="selectedKbId"
          :loading="loadingKbs"
          placeholder="请选择承接词条的知识库"
        >
          <t-option
            v-for="kb in kbOptions"
            :key="kb.id"
            :value="kb.id"
            :label="kb.displayLabel"
          />
        </t-select>
      </div>

      <div class="cc-field-row">
        <div class="cc-field">
          <label class="cc-field__label">词条标题</label>
          <t-input v-model="titleInput" placeholder="例如：ROC22 宿根蔗高产栽培技术要点" />
        </div>
        <div class="cc-field">
          <label class="cc-field__label">自定义标识（选填）</label>
          <t-input v-model="slugInput" placeholder="留空自动按标题生成" />
        </div>
      </div>

      <div class="cc-field">
        <label class="cc-field__label">专题分类路径（以 / 分隔）</label>
        <t-input v-model="categoryText" placeholder="例如：作物专题 / 甘蔗 / 栽培生理" />
      </div>

      <div class="cc-sources-box">
        <div class="cc-sources-box__header">
          <span class="cc-sources-box__title cc-tabular">已核验引文来源（{{ normalizedSources.length }}）</span>
          <span class="cc-sources-box__hint">写入时自动按正文出现顺序重排为 [1], [2]…</span>
        </div>
        <div v-if="normalizedSources.length > 0" class="cc-sources-list">
          <div v-for="src in normalizedSources" :key="src.label" class="cc-source-row">
            <span class="cc-source-row__label cc-tabular">[{{ src.label }}]</span>
            <span class="cc-source-row__title">{{ src.title }}</span>
            <span v-if="src.doi" class="cc-source-row__doi cc-tabular">DOI: {{ src.doi }}</span>
          </div>
        </div>
        <div v-else class="cc-sources-empty">
          本轮回答已通过核验，将携正文直接生成专题词条。
        </div>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import { listKnowledgeBases } from '@/api/knowledge-base'
import {
  promoteQAToWiki,
  type VerificationResult,
  type WikiPromoteQAResponse,
  type WikiPromoteSource,
} from '@/api/cropcanon'
import { useChatResourcesStore } from '@/stores/chatResources'

const props = withDefaults(
  defineProps<{
    visible: boolean
    sessionId: string
    messageId: string
    question?: string
    answer?: string
    verification?: VerificationResult | null
    references?: Array<Record<string, any>>
    preferredKbIds?: string[]
  }>(),
  {
    question: '',
    answer: '',
    verification: null,
    references: () => [],
    preferredKbIds: () => [],
  },
)

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'promoted', payload: WikiPromoteQAResponse): void
}>()

const router = useRouter()
const chatResources = useChatResourcesStore()

const loadingKbs = ref(false)
const submitting = ref(false)
const rawKbs = ref<Array<Record<string, any>>>([])
const selectedKbId = ref('')
const titleInput = ref('')
const slugInput = ref('')
const categoryText = ref('农学专题 / 已核验问答')
const promotedResult = ref<WikiPromoteQAResponse | null>(null)

const kbOptions = computed(() => {
  const source = rawKbs.value.length > 0 ? rawKbs.value : chatResources.validKnowledgeBases
  return source
    .filter((kb: any) => kb && kb.id && kb.type !== 'faq')
    .map((kb: any) => {
      const hasWiki = Boolean(kb.type === 'wiki' || kb.capabilities?.wiki || kb.indexing_strategy?.wiki_enabled)
      return {
        id: String(kb.id),
        name: String(kb.name || kb.id),
        hasWiki,
        displayLabel: hasWiki ? `${kb.name}（已启用专题 Wiki）` : String(kb.name || kb.id),
      }
    })
})

const deriveDefaultTitle = (question: string, answer: string): string => {
  const q = String(question || '')
    .replace(/[？?！!。]+$/g, '')
    .trim()
  if (q) return q.length > 42 ? `${q.slice(0, 42)}…` : q
  const firstLine = String(answer || '')
    .split('\n')
    .map((line) => line.replace(/^#+\s*/, '').trim())
    .find(Boolean)
  return firstLine ? firstLine.slice(0, 36) : '农学科研核验专题词条'
}

const normalizedSources = computed<WikiPromoteSource[]>(() => {
  const refs = Array.isArray(props.references) ? props.references : []
  const mapped: WikiPromoteSource[] = refs.map((ref, index) => {
    const rawLabel = String(ref?.metadata?.citation_id || ref?.citation_id || ref?.label || `S${index + 1}`)
      .replace(/^\[|\]$/g, '')
      .trim()
    const title = String(
      ref?.knowledge_title ||
        ref?.document_title ||
        ref?.metadata?.title ||
        ref?.title ||
        `参考文献片段 ${index + 1}`,
    ).trim()
    const doi = String(ref?.doi || ref?.metadata?.doi || '').trim()
    return {
      label: rawLabel || `S${index + 1}`,
      title,
      ...(ref?.knowledge_id ? { knowledge_id: String(ref.knowledge_id) } : {}),
      ...(ref?.chunk_id || ref?.id ? { chunk_id: String(ref.chunk_id || ref.id) } : {}),
      ...(doi ? { doi } : {}),
    }
  })

  if (mapped.length > 0) return mapped

  // Fallback: synthesize cited S-labels referenced in verified_citations or answer
  const verifiedLabels = Array.isArray(props.verification?.verified_citations)
    ? props.verification!.verified_citations!
    : []
  return verifiedLabels.map((raw, idx) => {
    const clean = String(raw).replace(/^\[|\]$/g, '').trim() || `S${idx + 1}`
    return {
      label: clean,
      title: `已核验文献来源 ${clean}`,
    }
  })
})

const mappingEntries = computed<Array<[string, number]>>(() => {
  const mapping = promotedResult.value?.citation_mapping
  if (!mapping || typeof mapping !== 'object') return []
  const byTarget = new Map<number, string>()
  for (const [src, target] of Object.entries(mapping)) {
    const num = Number(target)
    if (!Number.isFinite(num)) continue
    const existing = byTarget.get(num)
    if (!existing || (/^S\d+$/i.test(src) && !/^S\d+$/i.test(existing))) {
      byTarget.set(num, src)
    }
  }
  return [...byTarget.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([num, src]) => [src, num])
})

const canSubmit = computed(
  () => !!props.sessionId && !!props.messageId &&
    Boolean(selectedKbId.value) &&
    Boolean(titleInput.value.trim()) &&
    Boolean(String(props.answer || '').trim()),
)

const hydrateModal = async () => {
  promotedResult.value = null
  titleInput.value = deriveDefaultTitle(props.question, props.answer)
  slugInput.value = ''

  loadingKbs.value = true
  try {
    const res: any = await listKnowledgeBases()
    const list = Array.isArray(res?.data) ? res.data : []
    if (list.length > 0) rawKbs.value = list
  } catch {
    /* fallback to cached validKnowledgeBases */
  } finally {
    loadingKbs.value = false
  }

  const options = kbOptions.value
  const preferred = props.preferredKbIds.find((id) => options.some((opt) => opt.id === id))
  const wikiPreferred = options.find((opt) => opt.hasWiki)?.id
  selectedKbId.value = preferred || wikiPreferred || options[0]?.id || ''
}

watch(
  () => props.visible,
  (open) => {
    if (open) void hydrateModal()
  },
)

const handleSubmit = async () => {
  if (!canSubmit.value || submitting.value) return
  submitting.value = true
  try {
    const categoryPath = categoryText.value
      .split(/[\/,，]+/)
      .map((s) => s.trim())
      .filter(Boolean)

    const res = await promoteQAToWiki({
      session_id: props.sessionId,
      message_id: props.messageId,
      knowledge_base_id: selectedKbId.value,
      question: String(props.question || titleInput.value).trim(),
      title: titleInput.value.trim(),
      ...(slugInput.value.trim() ? { slug: slugInput.value.trim() } : {}),
      ...(categoryPath.length > 0 ? { category_path: categoryPath } : {}),
      answer: String(props.answer || '').trim(),
      verified: true,
      abstained: false,
      verification_status: props.verification?.status || 'supported',
      sources: normalizedSources.value,
    })

    const payload = ((res as any)?.data ?? res) as WikiPromoteQAResponse | undefined
    if (payload?.page) {
      promotedResult.value = payload
      emit('promoted', payload)
      MessagePlugin.success('已成功沉淀至专题 Wiki')
    } else {
      MessagePlugin.error('沉淀至专题 Wiki 返回结果异常，请稍后刷新专题库确认')
    }
  } catch (err: any) {
    MessagePlugin.error(err?.message || '沉淀至专题 Wiki 失败，请检查知识库写入权限')
  } finally {
    submitting.value = false
  }
}

const openPromotedWikiPage = () => {
  if (!promotedResult.value || !selectedKbId.value) return
  const href = router.resolve({
    path: `/platform/knowledge-bases/${encodeURIComponent(selectedKbId.value)}`,
    query: { tab: 'wiki', slug: promotedResult.value.page.slug },
  }).href
  window.open(href, '_blank', 'noopener,noreferrer')
}

const handleClose = () => {
  emit('update:visible', false)
}
</script>

<style lang="less" scoped>
.cc-promote-form {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-field-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--app-space-3);
}

.cc-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-field__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-2);
}

.cc-sources-box {
  padding: var(--app-space-3);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-sources-box__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-sources-box__title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-sources-box__hint {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-sources-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 168px;
  overflow-y: auto;
}

.cc-source-row {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: 6px 10px;
  border-radius: var(--app-radius-sm);
  background: var(--cc-card-bg);
  font-size: var(--app-text-xs);
}

.cc-source-row__label {
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  flex-shrink: 0;
}

.cc-source-row__title {
  color: var(--cc-ink-1);
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cc-source-row__doi {
  color: var(--cc-ink-3);
  font-size: var(--app-text-2xs);
  flex-shrink: 0;
}

.cc-sources-empty {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-promote-success {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-promote-success__header {
  padding: var(--app-space-4);
  border-radius: var(--cc-radius-card);
  background: var(--cc-sage-well);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-promote-success__badge {
  align-self: flex-start;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-promote-success__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-promote-success__slug {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-promote-mapping {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-promote-mapping__label,
.cc-promote-preview__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-2);
}

.cc-promote-mapping__pills {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-mapping-pill {
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.cc-promote-preview {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-promote-preview__body {
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  color: var(--cc-ink-1);
  font-size: var(--app-text-sm);
  line-height: 1.65;
  max-height: 180px;
  overflow-y: auto;
  white-space: pre-wrap;
}

.cc-promote-success__actions {
  display: flex;
  justify-content: flex-end;
}

.cc-open-wiki-btn {
  padding: 7px 16px;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-family: var(--app-font-family);
  font-size: var(--app-text-sm);
  font-weight: 500;
  cursor: pointer;
}

@media (hover: hover) and (pointer: fine) {
  .cc-open-wiki-btn:hover {
    background: var(--td-brand-color-hover);
  }
}

@media (max-width: 640px) {
  .cc-field-row {
    grid-template-columns: 1fr;
  }
}
</style>
