<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { previewKnowledgeFile } from '@/api/knowledge-base/index'
import { parseKnowledgeRiskMeta } from '@/api/cropcanon'
import { requestOcrReview } from '@/api/ocrReview'
import { loadPdfJs, type PdfJs } from '@/components/source-preview/pdfjsLoader'
import { riskPageNumbers, usePageReview } from './ocrReview'

const props = defineProps<{ id: string; name: string; metadata: unknown }>()
const emit = defineEmits<{ close: [] }>()
const { page, result, busy, error, action, canAssist, load } = usePageReview(props.id, requestOcrReview)
const labels = { pending: '待识别', processing: '识别中', ready: '待人工核对', confirmed: '已确认', failed: '识别失败', unavailable: '识别服务不可用' }
const actions = { recognize: '识别本页', retry: '重新识别', confirm: '确认本页文字无误' }
const count = ref(0)
const suggestions = computed(() => riskPageNumbers(parseKnowledgeRiskMeta(props.metadata).riskReasons, count.value))
const source = ref<HTMLDivElement>()
const previewError = ref(false)
const rendered = ref(false)
const zoom = ref(false)
type LoadingTask = ReturnType<PdfJs['getDocument']>
let loading: LoadingTask | undefined
let disposed = false

// Keep the original fixed on the page whose revision will be confirmed.
// A free-scrolling preview could display a different page than the OCR result.
async function openPdf() {
  previewError.value = false
  try {
    const [lib, file] = await Promise.all([loadPdfJs(), previewKnowledgeFile(props.id)])
    const bytes = await file.arrayBuffer()
    if (disposed) return
    loading = lib.getDocument({ data: bytes, wasmUrl: `${import.meta.env.BASE_URL}pdfjs/wasm/` })
    const pdf = await loading.promise
    if (disposed) return
    count.value = Math.min(pdf.numPages, 10000)
    void load(suggestions.value[0] || 1)
  } catch {
    if (!disposed) previewError.value = true
  }
}

const redraw = ref(0)
watch([page, source, redraw], async ([n, pane], _, cleanup) => {
  if (!pane || !loading || !n) return
  let cancelled = false
  let task: { cancel(): void } | undefined
  cleanup(() => { cancelled = true; task?.cancel() })
  rendered.value = false
  previewError.value = false
  pane.replaceChildren()
  try {
    const pdf = await loading.promise
    const sheet = await pdf.getPage(n)
    if (cancelled) return
    const natural = sheet.getViewport({ scale: 1 })
    const viewport = sheet.getViewport({ scale: 2400 / Math.max(natural.width, natural.height) })
    const canvas = document.createElement('canvas')
    canvas.width = viewport.width
    canvas.height = viewport.height
    canvas.setAttribute('aria-label', `原文第 ${n} 页`)
    const render = sheet.render({ canvas, viewport })
    task = render
    await render.promise
    if (cancelled) return
    pane.replaceChildren(canvas)
    pane.scrollTo(0, 0)
    rendered.value = true
  } catch {
    if (!cancelled) previewError.value = true
  }
}, { flush: 'post' })
onMounted(openPdf)
onBeforeUnmount(() => { disposed = true; void loading?.destroy() })
</script>

<template>
  <t-drawer :visible="true" header="扫描文献 · OCR 复核" size="min(1120px, 100vw)" :footer="false"
    @close="emit('close')">
    <section class="ocr-review">
      <strong>{{ name }}</strong>
      <p>确认仅保存本页复核记录，不替换原文、不更新索引，也不解除隔离。</p>
      <div v-if="count" class="ocr-nav">
        <t-button variant="outline" size="small" :disabled="page <= 1" @click="load(page - 1)">上一页</t-button>
        <span>第 {{ page }} / {{ count }} 页</span>
        <t-button variant="outline" size="small" :disabled="page >= count" @click="load(page + 1)">下一页</t-button>
        <select v-if="suggestions.length" aria-label="跳到风险页" :value="suggestions.includes(page) ? page : ''"
          @change="load(Number(($event.target as HTMLSelectElement).value))">
          <option value="" disabled>跳到风险页</option>
          <option v-for="n in suggestions" :key="n" :value="n">风险页 · {{ n }}</option>
        </select>
        <t-button size="small" variant="text" @click="zoom = !zoom">{{ zoom ? '适应宽度' : '放大原文' }}</t-button>
      </div>
      <div class="ocr-pair">
        <div class="ocr-original">
          <div v-if="previewError" role="alert">无法显示原文。
            <t-button size="small" @click="count ? redraw++ : openPdf()">重试预览</t-button>
          </div>
          <span v-else-if="!rendered" role="status">正在读取原文…</span>
          <div ref="source" class="ocr-canvas" :class="{ zoom }"></div>
        </div>
        <div class="ocr-output" aria-live="polite">
          <strong v-if="page">第 {{ page }} 页 · {{ busy ? '请求中…' : result ? labels[result.status] : '未读取' }}</strong>
          <p v-if="error" role="alert">{{ error }}</p>
          <p v-else-if="result?.status === 'unavailable'">识别服务未配置或暂不可用，请联系管理员。</p>
          <p v-else-if="result?.status === 'failed'">未能提取可核对的文字。请检查页面是否为附图，或重新识别。</p>
          <p v-else-if="result?.status === 'pending'">请对照左侧原文，按需识别本页。</p>
          <strong v-if="result?.text && result.hy4_text">本地 OCR · 确认仅针对这份文字</strong>
          <pre v-if="result?.text">{{ result.text }}</pre>
          <details v-if="result?.hy4_text" open>
            <summary>HY4 Flash · 比对参考</summary>
            <pre>{{ result.hy4_text }}</pre>
          </details>
          <p v-if="canAssist">比对将本页图片发给 HY4 Flash，可能产生费用。</p>
          <div class="ocr-nav">
            <t-button v-if="canAssist" variant="outline" :disabled="!rendered" @click="load(page, 'assist')">发送本页比对</t-button>
            <t-button v-if="action" :disabled="!rendered" @click="load(page, action)">{{ actions[action] }}</t-button>
            <t-button v-if="page" variant="outline" :loading="busy" :disabled="busy" @click="load(page)">刷新状态</t-button>
          </div>
        </div>
      </div>
    </section>
  </t-drawer>
</template>

<style scoped lang="less">
.ocr-review, .ocr-output, .ocr-original {
  display: flex; flex-direction: column; gap: 12px; min-height: 0; overflow-wrap: anywhere;
}
.ocr-review {
  height: 100%;
  p { margin: 0; color: var(--td-text-color-secondary); }
  select { background: var(--td-bg-color-container); color: inherit; padding: 4px; border-radius: 6px; }
}
.ocr-nav { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.ocr-pair {
  flex: 1; min-height: 0; display: grid; gap: 16px; grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  grid-template-rows: minmax(0, 1fr);
}
.ocr-canvas {
  overflow: auto;
  :deep(canvas) { display: block; width: 100%; }
  &.zoom :deep(canvas) { width: 180%; }
}
.ocr-output {
  padding: 16px; border-radius: 12px; background: var(--td-bg-color-secondarycontainer);
  pre { margin: 0; flex: 1; overflow: auto; white-space: pre-wrap; font: inherit; line-height: 1.85; }
}
@media (max-width: 720px) {
  .ocr-review { height: auto; }
  .ocr-pair { grid-template-columns: minmax(0, 1fr); grid-template-rows: 42vh auto; }
  .ocr-output pre { flex: auto; max-height: 42vh; }
}
</style>
