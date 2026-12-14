import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import vue from '@vitejs/plugin-vue'
import { createServer, type ViteDevServer } from 'vite'
import { createSSRApp, h, type Component } from 'vue'
import { renderToString } from 'vue/server-renderer'

let server: ViteDevServer
let card: Component

before(async () => {
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'agristats-ui-stubs',
      enforce: 'pre',
      resolveId(id) {
        if (id === '@/api/cropcanon' || id === 'tdesign-vue-next') return '\0' + id
      },
      load(id) {
        if (id === '\0@/api/cropcanon') return 'export const CROP_DOMAIN_OPTIONS = []'
        if (id === '\0tdesign-vue-next') return 'export const MessagePlugin = {}'
      },
    }, vue()],
    optimizeDeps: { noDiscovery: true, entries: [] },
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  })
  card = (await server.ssrLoadModule('/src/components/cropcanon/AgriStatsCard.vue')).default
})
after(() => server?.close())

async function render(values: unknown[], operation = 'compare') {
  const agristats = {
    matched: true, operation,
    columns: [{ key: 'year', type: 'integer' }, { key: 'yield', label: '单产', unit: '吨/公顷', type: 'number' }],
    rows: values.map((value, i) => ({ year: 2020 + i, yield: value })),
  }
  const html = await renderToString(createSSRApp({ render: () => h(card, { agristats }) }))
  return html.replace(/ data-v-[a-f0-9]+/g, '')
}

test('missing values do not become bars or lower the minimum and mean', async () => {
  const html = await render([10, null, '20', ' ', '', undefined])
  assert.match(html, /最低单产.*?<span>10<\/span>/s)
  assert.match(html, /平均单产.*?<span>15<\/span>/s)
  assert.match(html, /样本数 2 条/)
  assert.equal(html.match(/cc-svg-bar\b/g)?.length, 2)
  assert.match(html, /单产 —/)
  const zero = await render([10, 0, 20])
  assert.match(zero, /最低单产.*?<span>0<\/span>/s)
  assert.match(zero, /样本数 3 条/)
  assert.equal(zero.match(/cc-svg-bar\b/g)?.length, 3)
})

test('trend lines and areas break at gaps and preserve actual zero points', async () => {
  const html = await render([0, 10, null, 20, 30], 'trend')
  assert.equal(html.match(/cc-svg-dot\b/g)?.length, 4)
  for (const kind of ['area', 'line']) {
    const path = html.match(new RegExp('<path[^>]+d="([^"]*)"[^>]+class="[^"]*cc-svg-' + kind + '"'))?.[1]
    assert.equal(path?.match(/M /g)?.length, 2)
  }
  assert.match(html, /区间累计变化.*?<span>—<\/span>/s)
})
