import { get } from '@/utils/request'

export const operationMetrics = {
  total: '文档总数',
  today_added: '今日新增',
  completed: '解析完成',
  processing: '处理中',
  failed: '解析失败',
  quarantined: '风险隔离',
} as const

export type OperationMetric = keyof typeof operationMetrics
export type OperationsSnapshot = Record<OperationMetric, number> & {
  backup_status: 'ok' | 'failed' | 'unknown' | 'stale'
  backup_at: string
}

export async function getOperations(tenantId: number): Promise<OperationsSnapshot> {
  const { success, data } = await get<{ success: boolean; data?: OperationsSnapshot }>(
    `/api/v1/tenants/${tenantId}/cropcanon-operations`,
  )
  if (!success || !data || Object.keys(operationMetrics).some(key => {
    const count = data[key as OperationMetric]
    return !Number.isSafeInteger(count) || count < 0
  })) throw new Error('Invalid operations snapshot')
  return data
}
