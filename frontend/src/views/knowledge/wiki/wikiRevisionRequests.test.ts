import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const source = readFileSync(new URL('./WikiRevisionDrawer.vue', import.meta.url), 'utf8')
const { descriptor } = parse(source, { filename: 'WikiRevisionDrawer.vue' })
const script = compileScript(descriptor, { id: 'revision-requests' }).content
const js = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture(api: Record<string, unknown>) {
  const events: string[] = []
  const exports: any = {}
  runInNewContext(js, {
    exports,
    require(name: string) {
      if (name === 'vue') return vue
      if (name === '@/components/settings/SettingDrawer.vue' || name === '@/utils/wikiRevisionDiff') return {}
      if (name === '@/api/wiki') return api
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: {
        success: () => events.push('success'), error: () => events.push('error'),
      } }
      throw new Error(name)
    },
  })
  const props = vue.reactive({ kbId: 'a', slug: 'same', visible: false, currentPage: { version: 2 } })
  const scope = vue.effectScope()
  const vm: any = scope.run(() => exports.default.setup(props, {
    expose() {}, emit: (event: string) => events.push(event),
  }))
  props.visible = true
  return { props, vm, events, close: () => scope.stop() }
}

const settle = () => new Promise<void>(resolve => setImmediate(resolve))

function deferred() {
  let resolve!: (value: unknown) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<unknown>((ok, fail) => { resolve = ok; reject = fail })
  return { promise, resolve, reject }
}

test('same slug in a new library ignores old list and snapshot responses', async (t) => {
  const list = deferred()
  const snapshot = deferred()
  const f = fixture({
    listWikiRevisions: (kb: string) => kb === 'a' ? list.promise : { revisions: [{ id: 'b' }] },
    getWikiRevision: (kb: string) => kb === 'a' ? snapshot.promise : { content: 'new' },
  })
  t.after(f.close)
  await settle()
  f.props.kbId = 'b'
  await settle()
  list.resolve({ revisions: [{ id: 'a' }] })
  snapshot.resolve({ content: 'old' })
  await settle()
  assert.equal(f.vm.revisions.value[0].id, 'b')
  assert.equal((await f.vm.loadVersionSnapshot(1)).content, 'new')
  assert.deepEqual(f.events, [])
})

test('late list errors and reverts cannot update another page', async (t) => {
  const list = deferred()
  const next = deferred()
  const revert = deferred()
  const f = fixture({
    listWikiRevisions: (_kb: string, slug: string) => slug === 'same' ? list.promise : next.promise,
    getWikiRevision: () => ({ content: 'body' }),
    revertWikiPage: () => revert.promise,
  })
  t.after(f.close)
  await settle()
  await f.vm.selectRevision({ version: 1 })
  const pending = f.vm.doRevert()
  f.props.slug = 'other'
  await settle()
  list.reject(new Error('stale list'))
  revert.resolve({ version: 3 })
  await pending
  assert.deepEqual(f.events, [])
  assert.equal(f.vm.loadingList.value, true)
  next.resolve({ revisions: [] })
  await settle()
  assert.equal(f.vm.loadingList.value, false)
})

test('closing the drawer during a same-page revert updates the parent without reopening history', async (t) => {
  const revert = deferred()
  let requests = 0
  const f = fixture({
    listWikiRevisions: () => { requests++; return { revisions: [] } },
    getWikiRevision: () => ({ content: 'body' }),
    revertWikiPage: () => revert.promise,
  })
  t.after(f.close)
  await settle()
  await f.vm.selectRevision({ version: 1 })
  const pending = f.vm.doRevert()
  f.props.visible = false
  await settle()
  revert.resolve({ version: 3 })
  await pending
  assert.deepEqual(f.events, ['success', 'reverted'])
  assert.equal(requests, 1)
})
