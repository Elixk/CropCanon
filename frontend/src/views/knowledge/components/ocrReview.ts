import { computed, onScopeDispose, ref, shallowRef } from 'vue'
import type { requestOcrReview, ReviewAction, ReviewPage } from '@/api/ocrReview'

export function riskPageNumbers(reasons: string[], count: number): number[] {
  const pages = reasons.flatMap(reason => Array.from(reason.matchAll(/page_([1-9]\d*):/gi), hit => Number(hit[1])))
  return [...new Set(pages.filter(n => n <= count))].sort((a, b) => a - b)
}

export function usePageReview(id: string, request: typeof requestOcrReview) {
  const result = shallowRef<ReviewPage>()
  const busy = ref(false)
  const error = ref('')
  const page = ref(0)
  let generation = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  onScopeDispose(() => { generation++; clearTimeout(timer) })

  const action = computed<Exclude<ReviewAction, 'assist'> | undefined>(() => {
    const data = result.value
    if (!data?.revision || busy.value || error.value) return
    if (data.status === 'pending') return 'recognize'
    if (data.status === 'failed') return 'retry'
    if (data.status === 'ready' && data.text?.trim()) return 'confirm'
  })

  const canAssist = computed(() => !!result.value?.can_assist && !result.value.hy4_text &&
    (action.value === 'confirm' || action.value === 'retry'))

  async function load(n: number, operation?: ReviewAction) {
    if (operation && (n !== page.value || (operation === 'assist' ? !canAssist.value : operation !== action.value))) return
    clearTimeout(timer)
    const current = ++generation
    if (n !== page.value) result.value = undefined
    page.value = n
    error.value = ''
    busy.value = true
    try {
      const data = await request(id, n, operation, result.value?.revision)
      if (generation !== current) return
      result.value = data
      if (data.status === 'processing') timer = setTimeout(() => void load(n), 2500)
    } catch (e) {
      if (generation !== current) return
      const status = (e as { $httpStatus?: number })?.$httpStatus
      if (operation === 'assist' && status !== 409 && status !== 403) {
        error.value = status === 429 ? '服务忙或今日比对额度已用完。原识别结果已保留。'
          : '未取得 HY4 比对结果，原识别结果已保留。请刷新状态。'
        return
      }
      error.value = status === 409 ? '本页已变更，请刷新后重新核对。'
        : status === 403 ? '当前账号无权复核此文档。' : '无法确认本页状态，请刷新后重试。'
      result.value = undefined
    } finally {
      if (generation === current) busy.value = false
    }
  }
  return { page, result, busy, error, action, canAssist, load }
}
