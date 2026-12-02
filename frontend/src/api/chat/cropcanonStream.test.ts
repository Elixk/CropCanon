import assert from 'node:assert/strict'
import { after, before, beforeEach, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createPinia, setActivePinia } from 'pinia'
import { createServer, type ViteDevServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h, type Component } from 'vue'
import { renderToString } from 'vue/server-renderer'

test('statistics clear removes all steer segments of the matching turn only', () => {
  const rows = [
    { role: 'assistant', assistant_message_id: 'm', agristats: { matched: true } },
    { role: 'assistant', assistant_message_id: 'm', agristats: { matched: true } },
    { role: 'assistant', assistant_message_id: 'other', agristats: { matched: true } },
  ]
  assert.equal(applyCropCanonStreamEvent(rows, { response_type: 'agristats', assistant_message_id: 'm', data: { agristats: null, cleared: true } }), true)
  assert.equal(rows[0].agristats, undefined)
  assert.equal(rows[1].agristats, undefined)
  assert.deepEqual(rows[2].agristats, { matched: true })
})

type MockFetchEvent = {
  url: string
  options: {
    method?: string
    body?: string | null
    headers?: Record<string, string>
    onopen?: (res: { status: number; ok: boolean }) => Promise<void>
    onmessage?: (ev: { data: string }) => void
    onerror?: (err: unknown) => void
    onclose?: () => void
  }
}

let server: ViteDevServer
let useStream: typeof import('./streame').useStream
let applyCropCanonStreamEvent: typeof import('./streame').applyCropCanonStreamEvent
let AUDIT_MODE_FORBIDDEN_NOTICE: typeof import('./streame').AUDIT_MODE_FORBIDDEN_NOTICE
let useCropCanonStore: typeof import('../../stores/cropcanon').useCropCanonStore
let ToolResultRendererComp: Component
let AgriStatsCardComp: Component
let VerificationCardComp: Component
let transport: {
  requests: MockFetchEvent[]
  nextBehavior: null | ((url: string, options: MockFetchEvent['options']) => Promise<void>)
}

const REAL_COMPONENTS = [
  'ToolResultRenderer.vue',
  'VisionPageToolCard.vue',
  'DocOutlineToolCard.vue',
  'AgriStatsCard.vue',
  'VerificationCard.vue',
]

const storageMap = new Map<string, string>()
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')

before(async () => {
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => storageMap.get(key) ?? null,
      setItem: (key: string, val: string) => {
        storageMap.set(key, String(val))
      },
      removeItem: (key: string) => {
        storageMap.delete(key)
      },
      clear: () => {
        storageMap.clear()
      },
    },
  })

  const mocks: Record<string, string> = {
    '@microsoft/fetch-event-source': `
      export const requests = [];
      export let nextBehavior = null;
      export function setNextBehavior(fn) { nextBehavior = fn; }
      export async function fetchEventSource(url, options) {
        requests.push({ url, options });
        if (nextBehavior) {
          const fn = nextBehavior;
          nextBehavior = null;
          await fn(url, options);
        }
      }
    `,
    '@/utils/index': `export const generateRandomString = () => 'test-cc-req';`,
    '@/utils/request': `export const get = async () => ({}); export const post = async () => ({}); export const del = async () => ({});`,
    '@/i18n': `export default { global: { t: key => key, locale: { value: 'zh-CN' } } };`,
    'tdesign-vue-next': `export const MessagePlugin = { success: () => {}, warning: () => {}, info: () => {}, error: () => {} };`,
  }

  server = await createServer({
    configFile: false,
    plugins: [
      {
        name: 'cropcanon-stream-test',
        enforce: 'pre',
        resolveId(id) {
          if (id.startsWith('\0mock:')) return id
        },
        load(id) {
          if (id.startsWith('\0mock:')) return mocks[id.slice(6)]
          if (id.endsWith('.vue') && !REAL_COMPONENTS.some((name) => id.endsWith(`/${name}`))) {
            return '<template><div /></template>'
          }
        },
      },
      vue(),
    ],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: {
      alias: [
        ...Object.keys(mocks).map((find) => ({ find, replacement: '\0mock:' + find })),
        { find: '@', replacement: fileURLToPath(new URL('../../', import.meta.url)) },
      ],
    },
    server: { middlewareMode: true, hmr: false, watch: null },
    appType: 'custom',
  })

  ;({ useStream, applyCropCanonStreamEvent, AUDIT_MODE_FORBIDDEN_NOTICE } =
    await server.ssrLoadModule('/src/api/chat/streame.ts'))
  ;({ useCropCanonStore } = await server.ssrLoadModule('/src/stores/cropcanon.ts'))
  ToolResultRendererComp = (
    await server.ssrLoadModule('/src/views/chat/components/ToolResultRenderer.vue')
  ).default
  AgriStatsCardComp = (
    await server.ssrLoadModule('/src/components/cropcanon/AgriStatsCard.vue')
  ).default
  VerificationCardComp = (
    await server.ssrLoadModule('/src/components/cropcanon/VerificationCard.vue')
  ).default
  transport = (await server.ssrLoadModule('\0mock:@microsoft/fetch-event-source')) as typeof transport & {
    setNextBehavior: (fn: MockFetchEvent['options'] extends infer O ? (url: string, options: O) => Promise<void> : never) => void
  }
})

after(async () => {
  setActivePinia(undefined as any)
  await server?.close()
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
})

beforeEach(() => {
  storageMap.clear()
  storageMap.set('weknora_token', 'test-token')
  transport.requests.length = 0
  setActivePinia(undefined as any)
})

test('startStream forwards CropCanonQAControls from Pinia store and allows per-call overrides', async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = useCropCanonStore()
  store.setCropScope(['sugarcane', 'rice'])
  store.setAuditMode(true)
  store.setEnableMultiHop(false)
  store.setEnableVerification(true)

  let stream!: ReturnType<typeof useStream>
  await renderToString(
    createSSRApp({
      setup() {
        stream = useStream()
        return () => null
      },
    }).use(pinia),
  )

  try {
    await stream.startStream({
      session_id: 's-cc-1',
      query: '桂柳05136 与 ROC22 糖分对比',
      method: 'POST',
      url: '/api/v1/agent-chat',
    })
    assert.equal(stream.error.value, null)
    const body = JSON.parse(transport.requests.at(-1)!.options.body || '{}')
    assert.deepEqual(body.crop_scope, ['sugarcane', 'rice'])
    assert.equal(body.audit_mode, true)
    assert.equal(body.enable_multi_hop, false)
    assert.equal(body.enable_verification, true)
    assert.deepEqual(stream.lastStreamRequest.value?.body?.crop_scope, ['sugarcane', 'rice'])

    // Explicit per-call overrides take precedence over store state
    await stream.startStream({
      session_id: 's-cc-1',
      query: '小麦千粒重',
      method: 'POST',
      url: '/api/v1/agent-chat',
      crop_scope: ['wheat'],
      audit_mode: false,
      enable_multi_hop: true,
      enable_verification: false,
    })
    const overrideBody = JSON.parse(transport.requests.at(-1)!.options.body || '{}')
    assert.deepEqual(overrideBody.crop_scope, ['wheat'])
    assert.equal(overrideBody.audit_mode, false)
    assert.equal(overrideBody.enable_multi_hop, true)
    assert.equal(overrideBody.enable_verification, false)
  } finally {
    stream.stopStream()
  }
})

test('startStream forwards CropCanonQAControls from localStorage fallback when Pinia is inactive', async () => {
  storageMap.set(
    'cropcanon_research_controls_v1',
    JSON.stringify({
      cropScope: ['maize'],
      auditMode: true,
      enableMultiHop: true,
      enableVerification: false,
    }),
  )

  let stream!: ReturnType<typeof useStream>
  await renderToString(
    createSSRApp({
      setup() {
        stream = useStream()
        return () => null
      },
    }),
  )

  try {
    await stream.startStream({
      session_id: 's-cc-fallback',
      query: '玉米密植耐密性',
      method: 'POST',
      url: '/api/v1/agent-chat',
    })
    const body = JSON.parse(transport.requests.at(-1)!.options.body || '{}')
    assert.deepEqual(body.crop_scope, ['maize'])
    assert.equal(body.audit_mode, true)
    assert.equal(body.enable_multi_hop, true)
    assert.equal(body.enable_verification, false)
  } finally {
    stream.stopStream()
  }
})

test('startStream handles HTTP 403 audit_mode failure via store fallback and clear Chinese notice', async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = useCropCanonStore()
  store.setAuditMode(true)
  assert.equal(store.auditMode, true)

  const mockMod = (await server.ssrLoadModule('\0mock:@microsoft/fetch-event-source')) as {
    setNextBehavior: (fn: (url: string, options: MockFetchEvent['options']) => Promise<void>) => void
  }
  mockMod.setNextBehavior(async (_url, options) => {
    try {
      await options.onopen?.({ status: 403, ok: false })
    } catch (err) {
      options.onerror?.(err)
    }
  })

  let stream!: ReturnType<typeof useStream>
  await renderToString(
    createSSRApp({
      setup() {
        stream = useStream()
        return () => null
      },
    }).use(pinia),
  )

  try {
    await stream.startStream({
      session_id: 's-403',
      query: '查看 ParseRisk 文献',
      method: 'POST',
      url: '/api/v1/agent-chat',
    })
    assert.equal(transport.requests.length, 1, 'HTTP 403 must not retry')
    assert.equal(store.auditModeForbidden, true)
    assert.equal(store.auditMode, false)
    assert.equal(stream.error.value, AUDIT_MODE_FORBIDDEN_NOTICE)
    assert.equal(stream.isStreaming.value, false)

    const persisted = JSON.parse(storageMap.get('cropcanon_research_controls_v1') || '{}')
    assert.equal(persisted.auditMode, false)
  } finally {
    stream.stopStream()
  }
})

test('startStream clears localStorage auditMode on HTTP 403 even without active Pinia', async () => {
  storageMap.set(
    'cropcanon_research_controls_v1',
    JSON.stringify({
      cropScope: ['soybean'],
      auditMode: true,
      enableMultiHop: true,
      enableVerification: true,
    }),
  )

  const mockMod = (await server.ssrLoadModule('\0mock:@microsoft/fetch-event-source')) as {
    setNextBehavior: (fn: (url: string, options: MockFetchEvent['options']) => Promise<void>) => void
  }
  mockMod.setNextBehavior(async (_url, options) => {
    try {
      await options.onopen?.({ status: 403, ok: false })
    } catch (err) {
      options.onerror?.(err)
    }
  })

  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))

  try {
    await stream.startStream({
      session_id: 's-403-no-pinia',
      query: '大豆风险文献审计',
      method: 'POST',
      url: '/api/v1/agent-chat',
    })
    assert.equal(stream.error.value, AUDIT_MODE_FORBIDDEN_NOTICE)
    const persisted = JSON.parse(storageMap.get('cropcanon_research_controls_v1') || '{}')
    assert.equal(persisted.auditMode, false)
    assert.deepEqual(persisted.cropScope, ['soybean'])
  } finally {
    stream.stopStream()
  }
})

test('applyCropCanonStreamEvent attaches verification and clears references on abstention', () => {
  const clearedIds: string[] = []
  const msg: Record<string, any> = {
    id: 'msg-1',
    request_id: 'req-1',
    role: 'assistant',
    is_completed: false,
    knowledge_references: [{ id: 'chunk-1', knowledge_title: '水稻氮肥试验' }],
    agristats: { matched: true, rows: [[1]] },
  }
  const messagesList = [msg]

  // Supported verification keeps references intact
  const handledSupported = applyCropCanonStreamEvent(messagesList, {
    response_type: 'verification',
    id: 'req-1',
    data: {
      verification: {
        status: 'supported',
        abstained: false,
        citations_cleared: false,
        summary: '全部引文数值已通过核验。',
        verified_citations: ['S1'],
      },
    },
  })
  assert.equal(handledSupported, true)
  assert.equal(msg.verification.status, 'supported')
  assert.equal(msg.knowledge_references.length, 1)

  // Abstained verification empties knowledge_references immediately and blocks late non-empty refs
  const handledAbstained = applyCropCanonStreamEvent(
    messagesList,
    {
      response_type: 'verification',
      id: 'req-1',
      data: {
        verification: {
          status: 'abstained',
          abstained: true,
          citations_cleared: true,
          summary: '证据覆盖率不足，已拒答并清空引文。',
        },
      },
    },
    {
      onReferencesCleared: (m) => clearedIds.push(m.id),
    },
  )
  assert.equal(handledAbstained, true)
  assert.equal(msg.verification.abstained, true)
  assert.deepEqual(msg.knowledge_references, [])
  assert.deepEqual(clearedIds, ['msg-1'])
  assert.equal(msg.agristats, undefined)
  applyCropCanonStreamEvent(messagesList, { response_type: 'agristats', id: 'req-1', data: { agristats: { matched: true } } })
  assert.equal(msg.agristats, undefined)

  // Stale references event arriving after abstention cannot re-populate references
  const handledLateRefs = applyCropCanonStreamEvent(messagesList, {
    response_type: 'references',
    id: 'req-1',
    data: {
      references: [{ id: 'chunk-late' }],
    },
  })
  assert.equal(handledLateRefs, true)
  assert.deepEqual(msg.knowledge_references, [])
})

test('an old turn verification cannot clear or annotate the current turn', () => {
  const old: Record<string, any> = { id: 'old-message', request_id: 'old-request', role: 'assistant', is_completed: true, knowledge_references: [{ id: 'old-source' }] }
  const current: Record<string, any> = { id: 'new-message', request_id: 'new-request', role: 'assistant', is_completed: false, knowledge_references: [{ id: 'new-source' }] }
  applyCropCanonStreamEvent([old, current], {
    id: 'old-request', response_type: 'verification',
    data: { verification: { status: 'abstained', abstained: true, citations_cleared: true } },
  }, { currentAssistantMessageId: 'new-message' })
  assert.equal(old.verification?.status, 'abstained')
  assert.deepEqual(old.knowledge_references, [])
  assert.equal(current.verification, undefined)
  assert.deepEqual(current.knowledge_references, [{ id: 'new-source' }])
  applyCropCanonStreamEvent([old, current], {
    id: 'unknown-request', response_type: 'references', data: { references: [] },
  }, { currentAssistantMessageId: 'new-message' })
  assert.deepEqual(current.knowledge_references, [{ id: 'new-source' }])
})

test('applyCropCanonStreamEvent clears references on empty references array and keeps non-empty pass-through', () => {
  let clearedCount = 0
  const msg: Record<string, any> = {
    id: 'msg-ref-clear',
    request_id: 'req-ref',
    role: 'assistant',
    is_completed: false,
    knowledge_references: [{ id: 'chunk-a' }, { id: 'chunk-b' }],
  }
  const messagesList = [msg]

  // Non-empty references when not abstained pass through to standard handler
  const passThrough = applyCropCanonStreamEvent(messagesList, {
    response_type: 'references',
    id: 'req-ref',
    data: { references: [{ id: 'chunk-a' }] },
  })
  assert.equal(passThrough, false)
  assert.equal(msg.knowledge_references.length, 2)

  // Empty references: [] clears references and intercepts event
  const cleared = applyCropCanonStreamEvent(
    messagesList,
    {
      response_type: 'references',
      id: 'req-ref',
      data: { references: [] },
    },
    {
      onReferencesCleared: () => {
        clearedCount += 1
      },
    },
  )
  assert.equal(cleared, true)
  assert.deepEqual(msg.knowledge_references, [])
  assert.equal(clearedCount, 1)
})

test('applyCropCanonStreamEvent attaches agristats payload and creates shell when arriving first', () => {
  const created: Array<Record<string, any>> = []
  const messagesList: Array<Record<string, any>> = []

  const agristatsPayload = {
    query: '2020-2023年广西与云南甘蔗单产对比',
    matched: true,
    scope: 'china_province',
    operation: 'compare',
    crop: 'sugarcane',
    tables_used: ['china_province_sugarcane'],
    columns: [
      { key: 'province', label: '省区', type: 'string' },
      { key: 'yield_t_ha', label: '单产', unit: '吨/公顷', type: 'number' },
    ],
    rows: [
      { province: '广西', year: 2023, yield_t_ha: 76.5 },
      { province: '云南', year: 2023, yield_t_ha: 68.2 },
    ],
    sql: 'SELECT province, yield_t_ha FROM china_province_sugarcane WHERE year = 2023',
  }

  const handled = applyCropCanonStreamEvent(
    messagesList,
    {
      response_type: 'agristats',
      id: 'req-stats-1',
      assistant_message_id: 'ast-stats-1',
      data: { agristats: agristatsPayload },
    },
    {
      isAgentMode: true,
      onCreatedMessage: (m) => created.push(m),
    },
  )

  assert.equal(handled, true)
  assert.equal(messagesList.length, 1)
  assert.equal(created.length, 1)
  assert.equal(messagesList[0].id, 'ast-stats-1')
  assert.equal(messagesList[0].isAgentMode, true)
  assert.ok(messagesList[0].agentEventStream instanceof Array)
  assert.equal(messagesList[0].agristats.matched, true)
  assert.equal(messagesList[0].agristats.rows.length, 2)
})

async function renderComp(comp: Component, props: Record<string, unknown>): Promise<string> {
  const app = createSSRApp({ render: () => h(comp, props) })
  app.config.globalProperties.$t = (key: string) => key
  return renderToString(app)
}

test('ToolResultRenderer renders VisionPageToolCard and DocOutlineToolCard without leaking raw snake_case', async () => {
  const visionHtml = await renderComp(ToolResultRendererComp, {
    toolName: 'read_vision_page',
    success: true,
    toolData: {
      knowledge_id: 'kb-doc-1',
      title: '2024 广西甘蔗品种试验报告',
      page: 14,
      page_class: 'GARBLED',
      source: 'vlm_inspector',
      parse_risk: true,
      risk_reasons: ['garbled_text', 'ocr_low_confidence'],
      vision_summary: '图3 蔗糖分对比\n\n| 品种 | 蔗糖分(%) |\n| --- | --- |\n| 桂柳05136 | 14.8 |\n| ROC22 | 13.9 |',
      text_excerpt: '原始页内摘录内容',
    },
  })
  assert.match(visionHtml, /is-audit-highlight/)
  assert.match(visionHtml, /第 14 页/)
  assert.match(visionHtml, /150 DPI · 视觉模型复核/)
  assert.match(visionHtml, /乱码风险页/)
  assert.match(visionHtml, /解析风险复核/)
  assert.match(visionHtml, /字符映射疑似乱码/)
  assert.match(visionHtml, /结构化表格提取（1）/)
  assert.doesNotMatch(visionHtml, /fallback-output|vlm_inspector|garbled_text|ocr_low_confidence/)

  const outlineHtml = await renderComp(ToolResultRendererComp, {
    displayType: 'doc_outline',
    toolName: 'doc_outline',
    success: true,
    toolData: {
      knowledge_id: 'kb-doc-1',
      title: '水稻高产栽培规范',
      section_filter: '施肥',
      outline: [
        {
          section_id: 'S2',
          title: '第二章 氮肥运筹与施肥技术',
          path: '第二章 氮肥运筹与施肥技术',
          level: 1,
          page_start: 12,
          page_end: 18,
          chunk_count: 6,
          children: [
            {
              section_id: 'S2.1',
              title: '2.1 基肥与分蘖肥配比',
              path: '第二章 氮肥运筹与施肥技术 > 2.1 基肥与分蘖肥配比',
              level: 2,
              page_start: 12,
              page_end: 14,
              chunk_count: 3,
            },
          ],
        },
      ],
    },
  })
  assert.match(outlineHtml, /水稻高产栽培规范/)
  assert.match(outlineHtml, /P\.12–P\.18/)
  assert.match(outlineHtml, /S2\.1/)
  assert.match(outlineHtml, /6 段/)
  assert.doesNotMatch(outlineHtml, /fallback-output|section_filter/)
})

test('AgriStatsCard renders hero KPIs, SVG bars, and unit conversion toggles', async () => {
  const html = await renderComp(AgriStatsCardComp, {
    agristats: {
      query: '2023年广西与云南甘蔗单产与面积',
      matched: true,
      scope: 'china_province',
      operation: 'compare',
      crop: 'sugarcane',
      columns: [
        { key: 'province', label: '省区', type: 'string' },
        { key: 'yield_t_ha', label: '单产', unit: '吨/公顷', type: 'number' },
        { key: 'area_k_ha', label: '种植面积', unit: '千公顷', type: 'number' },
      ],
      rows: [
        { province: '广西', year: 2023, yield_t_ha: 76.5, area_k_ha: 750 },
        { province: '云南', year: 2023, yield_t_ha: 68.2, area_k_ha: 260 },
      ],
      chart_spec: {
        chart_type: 'grouped_bar',
        x_field: 'province',
        y_fields: ['yield_t_ha', 'area_k_ha'],
        units: { yield_t_ha: '吨/公顷', area_k_ha: '千公顷' },
      },
      sql: 'SELECT province, yield_t_ha, area_k_ha FROM china_province_sugarcane',
    },
  })
  assert.match(html, /广西/)
  assert.match(html, /云南/)
  assert.match(html, /吨\/公顷 \(t\/ha\)/)
  assert.match(html, /千公顷/)
  assert.match(html, /<svg[^>]*class="cc-chart-svg"/)
  assert.doesNotMatch(html, /china_province/)
})

test('VerificationCard gates Promote-to-Wiki action pill strictly to supported non-abstained results', async () => {
  const supportedHtml = await renderComp(VerificationCardComp, {
    canPromote: true,
    verification: {
      status: 'supported',
      abstained: false,
      summary: '全部引文与数值偏差在 1% 容差内。',
      verified_citations: ['S1'],
      evidence_gate_stats: {
        input_count: 5,
        direct_match_count: 4,
        query_term_count: 4,
        matched_term_count: 4,
        coverage_ratio: 1,
      },
    },
  })
  assert.match(supportedHtml, /沉淀至专题 Wiki/)
  assert.match(supportedHtml, /1\/1 引文已核验/)

  const abstainedHtml = await renderComp(VerificationCardComp, {
    canPromote: true,
    verification: {
      status: 'abstained',
      abstained: true,
      citations_cleared: true,
      summary: 'Insufficient evidence coverage',
    },
  })
  assert.doesNotMatch(abstainedHtml, /沉淀至专题 Wiki/)
  assert.doesNotMatch(abstainedHtml, /Insufficient evidence/)
  assert.match(abstainedHtml, /已自动清空候选引文列表/)
})

test('VerificationCard formats Go ConflictItem (claim_value, evidence_value, citation_ids) without leaking English detail', async () => {
  const unsupportedHtml = await renderComp(VerificationCardComp, {
    canPromote: true,
    defaultExpanded: true,
    verification: {
      status: 'unsupported',
      abstained: false,
      summary: '部分数值存在偏差。',
      conflicts: [
        {
          type: 'magnitude_error',
          sentence_index: 1,
          citation_ids: ['S1', 'S2'],
          claim_value: '64.5 吨/公顷',
          evidence_value: '6.45 吨/公顷',
          detail: 'magnitude error on 64.5 吨/公顷 vs evidence 6.45 吨/公顷',
        },
      ],
    },
  })
  assert.doesNotMatch(unsupportedHtml, /沉淀至专题 Wiki/)
  assert.match(unsupportedHtml, /数量级或单位错误/)
  assert.match(unsupportedHtml, /\[S1\]/)
  assert.match(unsupportedHtml, /\[S2\]/)
  assert.match(unsupportedHtml, /原文基准：6\.45 吨\/公顷/)
  assert.match(unsupportedHtml, /生成表述：64\.5 吨\/公顷/)
  assert.doesNotMatch(unsupportedHtml, /magnitude error/)
})

test('VisionPageToolCard localizes canonical contract risk_reasons via formatRiskReasonZh', async () => {
  const html = await renderComp(ToolResultRendererComp, {
    toolName: 'read_vision_page',
    success: true,
    toolData: {
      page: 4,
      page_class: 'SCAN',
      parse_risk: true,
      risk_reasons: ['garbled_pua_span', 'ocr_degraded_page'],
      vision_summary: '历史扫描页已通过视觉复核。',
    },
  })
  assert.match(html, /私用区（PUA）乱码/)
  assert.match(html, /OCR 识别置信度偏低/)
  assert.doesNotMatch(html, /garbled_pua_span|ocr_degraded_page/)
})

