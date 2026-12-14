import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'
import * as helpers from './evaluationHelpers'

const filename = 'EvaluationStudio.vue'
const source = readFileSync(new URL(filename, import.meta.url), 'utf8')
const { descriptor } = parse(source, { filename })
const { content } = compileScript(descriptor, { id: 'studio' })
const script = ts.transpileModule(content, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

// Run the real setup logic without mounting the network-backed workspace.
function studio(listEvaluationRuns: (filter: string) => Promise<unknown>) {
  const modules: Record<string, unknown> = {
    vue: { ...vue, onMounted() {} },
    'vue-router': { useRoute: () => ({ query: {} }), useRouter: () => ({}) },
    './evaluationHelpers': helpers,
    '@/api/cropcanon': { listEvaluationRuns, getEvaluationDetail: async () => ({}) },
    '@/api/model': { listModels: async () => [] },
    '@/api/knowledge-base': { listKnowledgeBases: async () => [] },
  }
  const exports: { default?: any } = {}
  runInNewContext(script, { exports, require: (id: string) => modules[id] ?? {} })
  return exports.default.setup({}, { expose() {} })
}

test('initial history, connection failure and filtered results have distinct actions', async () => {
  const page = studio(async (filter) => {
    if (filter === 'offline') throw new Error('offline')
    return { success: true, data: filter === 'found' ? [{ id: 'run-a' }] : [] }
  })
  assert.equal(page.emptyHistoryState.value, 'loading')
  await page.loadRuns()
  assert.equal(page.emptyHistoryState.value, 'first')
  page.datasetFilter.value = 'missing'
  assert.equal(page.emptyHistoryState.value, 'first')
  await page.loadRuns()
  assert.equal(page.emptyHistoryState.value, 'filtered')
  page.datasetFilter.value = 'offline'
  assert.equal(page.appliedDatasetFilter.value, 'missing')
  await page.loadRuns()
  assert.equal(page.emptyHistoryState.value, 'error')
  await page.clearDatasetFilter()
  assert.equal(page.datasetFilter.value, '')
  assert.equal(page.emptyHistoryState.value, 'first')
  page.datasetFilter.value = 'found'
  await page.loadRuns()
  assert.equal(page.emptyHistoryState.value, null)
  assert.equal(page.selectedRunId.value, 'run-a')
})

test('a late empty response cannot replace the list after clearing a filter', async () => {
  let finish!: (value: unknown) => void
  const pending = new Promise((resolve) => { finish = resolve })
  const page = studio(async (filter) => filter ? pending : { success: true, data: [{ id: 'current' }] })
  page.datasetFilter.value = 'old'
  const stale = page.loadRuns()
  await page.clearDatasetFilter()
  finish({ success: true, data: [] })
  await stale
  assert.equal(page.selectedRunId.value, 'current')
  assert.equal(page.emptyHistoryState.value, null)
})

test('configuration action reveals the form and never toggles it shut', async () => {
  const page = studio(async () => ({}))
  let focused = 0
  let visible = 0
  page.launchPanel.value = { focus() { focused++ }, scrollIntoView() { visible++ } }
  await page.openLaunchPanel()
  await page.openLaunchPanel()
  assert.equal(page.showLaunchCard.value, true)
  assert.equal(focused, 2)
  assert.equal(visible, 2)
  const template = compileTemplate({ id: 'studio', filename, source: descriptor.template!.content })
  assert.deepEqual(template.errors, [])
})
