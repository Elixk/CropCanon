import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { parse } from '@vue/compiler-sfc'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'

function component(path) {
  const source = readFileSync(new URL(path, import.meta.url), 'utf8')
  const { descriptor, errors } = parse(source)
  assert.deepEqual(errors, [])
  return { template: descriptor.template.content, css: descriptor.styles[0].content }
}

const catalog = component('../../views/knowledge/KnowledgeBaseList.vue')
const chat = component('../../views/creatChat/creatChat.vue')
const banner = component('./BotanicalHeroBanner.vue')

test('the platform shell fits a phone and an expanded rail does not shrink the content', () => {
  const shell = component('../../views/platform/index.vue')
  assert.match(shell.css, /\.main\s*\{[^}]*min-width:\s*0;/)
  assert.match(shell.css, /\.aside_box:not\(\.aside_box--collapsed\)\s*\{[^}]*position:\s*absolute/)
})

test('crop and keyword filters share one empty state with independent reset actions', async () => {
  const start = catalog.template.indexOf('<div class="kb-list-main">')
  const end = catalog.template.indexOf('<!--', start)
  assert.ok(start >= 0 && end > start)
  const template = catalog.template.slice(start, end) + '</div>'
  async function render(selectedCropFilter, keyword, loading = false, visibleResultCount = 0) {
    const app = createSSRApp({
      template,
      data: () => ({ selectedCropFilter, keyword, loading, spaceKbsLoading: false, visibleResultCount }),
      methods: { selectCropFilter() {} },
      components: {
        EmptyState: { template: '<section><slot /></section>' },
        TButton: { template: '<button><slot /></button>' },
      },
    })
    app.config.globalProperties.$t = key => key
    return renderToString(app)
  }
  const combined = await render('rice', 'query')
  assert.equal(combined.match(/<section/g)?.length, 1)
  assert.match(combined, /common.clear/)
  assert.match(combined, /查看全部作物/)
  assert.doesNotMatch(await render('rice', '  '), /common.clear/)
  assert.doesNotMatch(await render('', 'query'), /查看全部作物/)
  assert.doesNotMatch(await render('rice', 'query', true), /<section/)
  assert.doesNotMatch(await render('rice', 'query', false, 1), /<section/)
})

test('small screens scroll the heading and cards together without shrinking the list', () => {
  const responsive = catalog.css.slice(catalog.css.indexOf('@media (max-width: 1200px), (max-height: 820px)'))
  assert.match(responsive, /\.kb-list-content\s*\{\s*overflow-y: auto/)
  assert.match(responsive, /\.kb-list-main\s*\{\s*flex: none;\s*overflow: visible/)
})

test('the welcome panel can scroll to its start and agent buttons opt out of window dragging', () => {
  assert.match(chat.css, /\.dialogue-wrap\s*\{[^}]*align-items: flex-start;[^}]*overflow-y: auto/)
  assert.match(chat.css, /\.dialogue-answers\s*\{[^}]*margin-block: auto/)
  assert.match(chat.css, /\.cc-agent-chip\s*\{[^}]*--wails-draggable: no-drag/)
  assert.match(chat.template, /:aria-pressed="settingsStore.selectedAgentId === agent.id"/)
})

test('narrow panoramas reserve a right-hand illustration without multiplying dark mode opacity', () => {
  const narrow = banner.css.slice(banner.css.indexOf('@container botanical-hero (max-width: 640px)'))
  assert.match(narrow, /\.cc-hero-plate__artwork\s*\{[^}]*inset: 0 0 auto auto;[^}]*mask-image:/)
  assert.doesNotMatch(narrow, /opacity:/)
})
