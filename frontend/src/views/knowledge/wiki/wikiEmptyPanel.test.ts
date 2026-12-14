import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compile, createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'
import ts from 'typescript'

const source = readFileSync(new URL('./WikiBrowser.vue', import.meta.url), 'utf8')
const fragment = source.slice(source.indexOf('<div v-if="!graphReady"'), source.indexOf('<!-- Graph page detail drawer'))
const render = compile(fragment)

async function panel(state: Record<string, unknown>) {
  const app = createSSRApp({
    render,
    setup: () => ({
      graphReady: false, graphLoading: false, graphLoadFailed: false,
      graphMode: 'overview', graphFiltered: false, loadGraph() {}, showAllGraphTypes() {}, ...state,
    }),
  })
  app.config.globalProperties.$t = (key: string) => key
  app.component('BotanicalHeroBanner', {
    setup: (_, { attrs, slots }) => () => h('section', attrs, slots.actions?.()),
  })
  app.component('t-button', { setup: (_, { slots }) => () => h('button', slots.default?.()) })
  app.component('t-loading', { setup: (_, { attrs }) => () => h('span', attrs) })
  return renderToString(app)
}

test('only a settled empty overview recommends uploading documents', async () => {
  const empty = await panel({})
  assert.match(empty, /artwork="sugarcane"/)
  assert.match(empty, /graphNoData/)
  assert.match(empty, /common.refresh/)
  for (const [state, label] of [
    [{ graphLoading: true }, 'graphEmpty'],
    [{ graphLoadFailed: true, graphFiltered: true }, 'common.retry'],
    [{ graphFiltered: true }, 'knowledgeBase.clearFilters'],
    [{ graphMode: 'ego' }, 'backToOverview'],
  ] as const) {
    const html = await panel(state)
    assert.ok(html.includes(label), html)
    assert.doesNotMatch(html, /graphNoData/)
  }
  assert.doesNotMatch(await panel({ graphReady: true }), /wiki-graph-empty/)
})

test('clearing filters restores all types and keeps the current neighborhood', () => {
  const body = source.slice(source.indexOf('function showAllGraphTypes()'), source.indexOf('function graphFilterSelectsNothing()'))
  const graphFilterTypes = { value: new Set<string>() }
  const graphMode = { value: 'ego' }
  const showAll = runInNewContext(ts.transpile(body) + '\nshowAllGraphTypes', {
    graphFilterTypes, graphMode, graphCenter: { value: 'roots' }, allGraphTypes: ['summary', 'entity'],
    loadEgoGraph: (slug: string) => slug, loadGraph: () => 'overview',
  })
  assert.equal(showAll(), 'roots')
  assert.deepEqual([...graphFilterTypes.value], ['summary', 'entity'])
  graphMode.value = 'overview'
  assert.equal(showAll(), 'overview')
})
