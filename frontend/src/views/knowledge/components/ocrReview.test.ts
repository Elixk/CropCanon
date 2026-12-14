import assert from 'node:assert/strict'
import test from 'node:test'
import { effectScope } from 'vue'
import { riskPageNumbers, usePageReview } from './ocrReview'
import type { ReviewPage } from '../../../api/ocrReview'

const snapshot = (status: ReviewPage['status'], page = 1): ReviewPage => ({
  page, status, text: status === 'ready' ? '提取的文字' : '', revision: 'rev-' + status, message: '',
})

test('HY4 requires explicit per-page permission and preserves OCR on quota failure', async () => {
  const scope = effectScope()
  let calls = 0
  const state = scope.run(() => usePageReview('doc', async (_, page, action) => {
    if (action === 'assist') {
      calls++
      throw { $httpStatus: 429 }
    }
    return { ...snapshot('ready', page), can_assist: page === 2 }
  }))!
  await state.load(1)
  await state.load(1, 'assist')
  await state.load(2)
  assert.equal(state.canAssist.value, true)
  await state.load(1, 'assist')
  assert.equal(calls, 0)
  await state.load(2, 'assist')
  assert.match(state.error.value, /额度/)
  assert.equal(state.result.value?.text, '提取的文字')
  await state.load(2, 'assist')
  assert.equal(calls, 1)
  scope.stop()
})

test('risk page navigation only offers original pages, in order, without duplicates', () => {
  assert.deepEqual(riskPageNumbers(['page_4:SCAN;page_1:GARBLED', 'page_4:SCAN', 'page_0:SCAN', 'page_5:SCAN'], 4), [1, 4])
})

test('recognize, retry, and confirm each use the exact displayed page revision; confirmation is final', async t => {
  const scope = effectScope()
  t.after(() => scope.stop())
  const calls: unknown[] = []
  const state = scope.run(() => usePageReview('doc', async (id, page, action, revision) => {
    calls.push([id, page, action, revision])
    return snapshot(action === 'recognize' ? 'failed' : action === 'retry' ? 'ready' : action === 'confirm' ? 'confirmed' : 'pending', page)
  }))!
  await state.load(3)
  await state.load(3, 'confirm')
  await state.load(3, 'recognize')
  await state.load(3, 'retry')
  await state.load(2, 'confirm')
  await state.load(3, 'confirm')
  await state.load(3, 'confirm')
  assert.equal(state.result.value?.status, 'confirmed')
  assert.equal(state.action.value, undefined)
  assert.deepEqual(calls, [
    ['doc', 3, undefined, undefined], ['doc', 3, 'recognize', 'rev-pending'],
    ['doc', 3, 'retry', 'rev-failed'], ['doc', 3, 'confirm', 'rev-ready'],
  ])
})

test('switching page discards late OCR results and unavailable service never enables actions', async t => {
  const scope = effectScope()
  t.after(() => scope.stop())
  let finish!: (p: ReviewPage) => void
  const state = scope.run(() => usePageReview('doc', async (_, n) =>
    n === 1 ? new Promise<ReviewPage>(resolve => { finish = resolve }) : snapshot('unavailable', n)))!
  const old = state.load(1)
  await state.load(2)
  finish(snapshot('ready'))
  await old
  assert.equal(state.page.value, 2)
  assert.equal(state.result.value?.status, 'unavailable')
  assert.equal(state.action.value, undefined)
})

test('conflict clears obsolete text, requires refresh, and never replays confirmation', async t => {
  const scope = effectScope()
  t.after(() => scope.stop())
  const state = scope.run(() => usePageReview('doc', async (_, __, action) => {
    if (action) throw { $httpStatus: 409 }
    return snapshot('ready')
  }))!
  await state.load(1)
  await state.load(1, 'confirm')
  assert.match(state.error.value, /刷新/)
  assert.equal(state.result.value, undefined)
  assert.equal(state.action.value, undefined)
})

test('processing state polls the same page and stops after results arrive', async t => {
  const scope = effectScope()
  t.after(() => scope.stop())
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const api = t.mock.fn(async (_: string, page: number) => snapshot('ready', page))
  api.mock.mockImplementationOnce(async (_, page) => snapshot('processing', page))
  const state = scope.run(() => usePageReview('doc', api))!
  await state.load(2)
  t.mock.timers.tick(2500)
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(state.result.value?.status, 'ready')
  t.mock.timers.tick(2500)
  assert.equal(api.mock.callCount(), 2)
  assert.equal(api.mock.calls[1].arguments[1], 2)
})
