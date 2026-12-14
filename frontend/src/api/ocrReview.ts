import { get, post } from '@/utils/request'

export type ReviewAction = 'recognize' | 'retry' | 'confirm' | 'assist'
export interface ReviewPage {
  page: number
  status: 'pending' | 'processing' | 'ready' | 'failed' | 'confirmed' | 'unavailable'
  text: string
  hy4_text?: string
  can_assist?: boolean
  revision: string
  message: string
}

export async function requestOcrReview(id: string, page: number, action?: ReviewAction, revision?: string) {
  const url = `/api/v1/knowledge/${encodeURIComponent(id)}/ocr-review`
  const response = action
    ? await post<{ success: boolean; data: ReviewPage }>(url, { page, action, revision }, { timeout: 75000 })
    : await get<{ success: boolean; data: ReviewPage }>(url, { params: { page } })
  if (!response.success || response.data?.page !== page) throw new Error('Invalid OCR page')
  return response.data
}
