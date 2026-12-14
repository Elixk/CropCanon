import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const source = (file: string) => readFileSync(new URL(file, import.meta.url), 'utf8')
const { descriptor } = parse(source('./OperationsPanel.vue'))
const compiled = compileScript(descriptor, { id: 'ops' })
const valid = { total: 5, completed: 3, failed: 1, today_added: 0, processing: 1, quarantined: 2,
  backup_status: 'ok', backup_at: '2026-12-12T19:20:00Z' }

function load(code: string, imports: Record<string, unknown>) {
  const exports: Record<string, any> = {}
  const js = ts.transpileModule(code, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  runInNewContext(js, { exports, require: (name: string) => imports[name] })
  return exports
}

function fixture(t: test.TestContext) {
  const calls: Array<{ path: string; resolve: (value: unknown) => void }> = []
  const api = load(source('../../api/cropcanonOperations.ts'), {
    '@/utils/request': { get: (path: string) => new Promise(resolve => calls.push({ path, resolve })) },
  })
  const panel = load(compiled.content, { vue, '@/api/cropcanonOperations': api })
  const props = vue.reactive({ tenantId: 11 })
  const scope = vue.effectScope()
  t.after(() => scope.stop())
  const state = scope.run(() => panel.default.setup(props, { expose() {} }))
  const settle = () => new Promise<void>(resolve => setImmediate(resolve))
  return { props, calls, state, settle }
}

test('only owner of active tenant has a keyed panel; template compiles', () => {
  const page = source('../../views/knowledge/KnowledgeBaseList.vue')
  assert.match(page, /<OperationsPanel\s+v-if="authStore.hasRole\('owner'\) && authStore.effectiveTenantId"\s+:key="authStore.effectiveTenantId"\s+:tenant-id="authStore.effectiveTenantId"/)
  assert.deepEqual(compileTemplate({ id: 'ops', filename: 'OperationsPanel.vue', source: descriptor.template!.content }).errors, [])
})

test('opens on demand and discards late results across tenant switches', async t => {
  const { calls, state, props, settle } = fixture(t)
  assert.equal(calls.length, 0)
  state.open.value = true
  await settle()
  props.tenantId = 12
  await settle()
  assert.deepEqual(calls.map(x => x.path), ['/api/v1/tenants/11/cropcanon-operations', '/api/v1/tenants/12/cropcanon-operations'])
  calls[1].resolve({ success: true, data: valid })
  await settle()
  calls[0].resolve({ success: true, data: { ...valid, total: 999 } })
  await settle()
  assert.equal(state.snapshot.value.total, 5)
  assert.equal(state.snapshot.value.today_added, 0)
  assert.match(state.backup.value.time, /03:20:00/)
  state.open.value = false
  await settle()
  assert.equal(state.snapshot.value, undefined)
})

test('refresh, unconfigured backups, stale records, failures and malformed responses', async t => {
  const { calls, state, settle } = fixture(t)
  state.open.value = true
  for (const [status, label] of [['unknown', '暂无'], ['failed', '失败'], ['stale', '36 小时'], ['ok', '暂无']]) {
    await settle()
    calls.at(-1)!.resolve({ success: true, data: { ...valid, backup_status: status, backup_at: '' } })
    await settle()
    assert.ok(state.backup.value.label.includes(label))
    state.revision.value++
  }
  await settle()
  calls.at(-1)!.resolve({ success: true, data: { ...valid, failed: null } })
  await settle()
  assert.equal(state.snapshot.value, undefined)
  assert.equal(state.loading.value, false)
})
