import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import {
  MAX_EVALUATION_BODY_BYTES,
  buildComparisonMetricBars,
  buildLatencyComparisonSummary,
  buildPipelineWaterfall,
  buildSafeBookDistillPayload,
  formatEvalTaskStatus,
  formatSignedDelta,
  isCheckpointBoundaryStopError,
  measureUtf8Bytes,
  normalizeChapterOutlines,
  normalizeEvaluationRunList,
  normalizeRunningUnderstanding,
  normalizeWikiDrafts,
  parseAndValidateDatasetInput,
  splitMonographPages,
  validatePayloadByteBudget,
} from './evaluationHelpers'

describe('evaluationHelpers — 32 MiB body guard & dataset validation', () => {
  it('enforces 32 MiB UTF-8 byte cap accurately', () => {
    const small = validatePayloadByteBudget('{"id":"SC-01"}', 1024)
    assert.equal(small.ok, true)
    assert.equal(small.byteLength, measureUtf8Bytes('{"id":"SC-01"}'))

    const oversized = validatePayloadByteBudget('甘蔗'.repeat(300), 512)
    assert.equal(oversized.ok, false)
    assert.ok(oversized.byteLength > 512)
    assert.match(oversized.message, /32 MiB/)
    assert.equal(MAX_EVALUATION_BODY_BYTES, 32 * 1024 * 1024)
  })

  it('validates JSONL and JSON array Bench datasets and rejects malformed input', () => {
    const jsonl = [
      '{"id":"SC-01","question":"ROC22亩产？","answer":"6.45吨"}',
      '{"id":"SC-02","question":"桂糖42号糖分？","answer":"15.2%"}',
    ].join('\n')

    const okJsonl = parseAndValidateDatasetInput(jsonl, 'sugarcane-bench-v1', 'SugarcaneLit')
    assert.equal(okJsonl.ok, true)
    assert.equal(okJsonl.estimatedCount, 2)
    assert.equal(okJsonl.request?.dataset_id, 'sugarcane-bench-v1')
    assert.equal(okJsonl.request?.format, 'SugarcaneLit')

    const badJsonl = parseAndValidateDatasetInput('{"id":"SC-01"}\n{broken_json}', 'sugarcane-bench-v1', 'AgriLit')
    assert.equal(badJsonl.ok, false)
    assert.match(badJsonl.error || '', /第 2 行/)

    const badId = parseAndValidateDatasetInput(jsonl, '../escape', 'CropBridge')
    assert.equal(badId.ok, false)

    const overCap = parseAndValidateDatasetInput(jsonl, 'sugarcane-bench-v1', 'Stats', 64)
    assert.equal(overCap.ok, false)
  })
})

describe('evaluationHelpers — run list, metric deltas & pipeline waterfall', () => {
  it('normalizes both EvaluationTaskSummary[] and EvaluationDetail[] shapes', () => {
    const normalized = normalizeEvaluationRunList([
      {
        id: 'run-old',
        dataset_id: 'sc-bench',
        knowledge_base_id: 'kb-1',
        start_time: '2026-11-29T10:00:00Z',
        status: 2,
        total: 10,
        finished: 10,
      },
      {
        task: {
          id: 'run-new',
          dataset_id: 'sc-bench',
          dataset_format: 'SugarcaneLit',
          knowledge_base_id: 'kb-1',
          version_tag: 'v2.1',
          start_time: '2026-11-30T10:00:00Z',
          status: 1,
          total: 10,
          finished: 6,
        },
      },
    ])
    assert.equal(normalized.length, 2)
    assert.equal(normalized[0].id, 'run-new')
    assert.equal(normalized[0].version_tag, 'v2.1')
    assert.equal(formatEvalTaskStatus(normalized[0].status).tone, 'running')
    assert.equal(formatEvalTaskStatus(normalized[1].status).tone, 'success')
  })

  it('computes paired comparison bars and respects lowerIsBetter polarity + _delta keys', () => {
    const bars = buildComparisonMetricBars({
      base_run_id: 'run-v1',
      target_run_id: 'run-v2',
      regressed_case_count: 1,
      improved_case_count: 4,
      base_metrics: {
        agronomy_metrics: {
          citation_verification_rate: 0.72,
          numeric_accuracy: 0.8,
          unanswerable_abstention_rate: 0.65,
          false_abstention_rate: 0.18,
          cross_crop_contamination_rate: 0.12,
          latency_p50_ms: 220,
          latency_p95_ms: 410,
        },
      },
      target_metrics: {
        agronomy_metrics: {
          citation_verification_rate: 0.91,
          numeric_accuracy: 0.94,
          unanswerable_abstention_rate: 0.88,
          false_abstention_rate: 0.06,
          cross_crop_contamination_rate: 0.02,
          latency_p50_ms: 185,
          latency_p95_ms: 340,
        },
      },
      agronomy_delta: {
        citation_verification_rate_delta: 0.19,
        numeric_accuracy_delta: 0.14,
        unanswerable_abstention_rate_delta: 0.23,
        false_abstention_rate_delta: -0.12,
        cross_crop_contamination_rate_delta: -0.1,
        latency_p50_ms_delta: -35,
        latency_p95_ms_delta: -70,
      },
    })

    assert.equal(bars.length, 5)
    assert.equal(bars[0].delta.text, '+19.0%')
    assert.equal(bars[0].delta.direction, 'improved')
    // 跨作物污染率下降 -10.0% 属于正向改进
    assert.equal(bars[4].delta.text, '-10.0%')
    assert.equal(bars[4].delta.direction, 'improved')

    const regressedCheck = formatSignedDelta(0.05, 'rate', true)
    assert.equal(regressedCheck.direction, 'regressed')

    const latencies = buildLatencyComparisonSummary({
      base_run_id: 'run-v1',
      target_run_id: 'run-v2',
      regressed_case_count: 0,
      improved_case_count: 1,
      agronomy_delta: { latency_p50_ms_delta: -18.5, latency_p95_ms_delta: 12.0 },
    })
    assert.equal(latencies[0].delta.direction, 'improved')
    assert.equal(latencies[1].delta.direction, 'regressed')
  })

  it('builds localized PipelineTrace waterfall without raw snake_case stage names', () => {
    const waterfall = buildPipelineWaterfall(
      [
        { stage: 'domain_route', duration_ms: 15, status: 'ok' },
        { stage: 'chunk_search', duration_ms: 45, status: 'ok' },
        { stage: 'answer_verify', duration_ms: 40, status: 'ok' },
      ],
      100,
    )
    assert.equal(waterfall.length, 3)
    assert.equal(waterfall[0].label, '作物域路由')
    assert.equal(waterfall[0].offsetPct, 0)
    assert.equal(waterfall[1].offsetPct, 15)
    assert.equal(waterfall[2].label, '双阶幻觉核验')
    for (const stage of waterfall) {
      assert.equal(stage.label.includes('_'), false)
    }
  })
})

describe('evaluationHelpers — book distill splitter, checkpoint_dir stripping & normalizers', () => {
  it('splits multi-page monograph text by form-feed, PAGE markers, or paragraphs', () => {
    const byFormFeed = splitMonographPages('第一页内容\f第二页内容\f第三页内容')
    assert.deepEqual(byFormFeed, ['第一页内容', '第二页内容', '第三页内容'])

    const byMarker = splitMonographPages('=== PAGE 1 ===\n第一章 种质资源\n=== PAGE 2 ===\n第二章 宿根栽培')
    assert.deepEqual(byMarker, ['第一章 种质资源', '第二章 宿根栽培'])

    const byParagraph = splitMonographPages(`${'甲'.repeat(220)}\n\n${'乙'.repeat(220)}`, 320)
    assert.equal(byParagraph.length, 2)
  })

  it('strips checkpoint_dir unconditionally and blocks path traversal in book_id', () => {
    const sanitized = buildSafeBookDistillPayload({
      book_id: 'sugarcane-monograph-01',
      book_title: '现代甘蔗学',
      crop_domain: 'sugarcane',
      pages: ['第一页：甘蔗起源与分类', '第二页：高糖品种选育'],
      reset: false,
      stop_after_page: 2,
      checkpoint_dir: '/tmp/evil-override',
      checkpointDir: '/tmp/evil-camel',
      tenant_id: 999,
    })

    assert.equal(sanitized.ok, true)
    assert.ok(sanitized.payload)
    assert.equal('checkpoint_dir' in (sanitized.payload as unknown as Record<string, unknown>), false)
    assert.equal('checkpointDir' in (sanitized.payload as unknown as Record<string, unknown>), false)
    assert.equal('tenant_id' in (sanitized.payload as unknown as Record<string, unknown>), false)
    assert.equal(sanitized.payload?.stop_after_page, 2)

    const traversal = buildSafeBookDistillPayload({
      book_id: '../etc/passwd',
      book_title: '现代甘蔗学',
      crop_domain: 'sugarcane',
      pages: ['第一页'],
    })
    assert.equal(traversal.ok, false)
  })

  it('normalizes Go struct running_understanding, chapter_outlines, and wiki_draft_pages', () => {
    const ru = normalizeRunningUnderstanding({
      text: '甘蔗宿根矮化病由木质部细菌引起，温汤脱毒可显著降低带菌率。',
      through_page: 20,
      compression_count: 1,
    })
    assert.equal(ru.throughPage, 20)
    assert.equal(ru.compressionCount, 1)
    assert.match(ru.text, /温汤脱毒/)

    const chapters = normalizeChapterOutlines([
      {
        chapter_index: 1,
        chapter_title: '第一章 甘蔗种质资源',
        start_page: 1,
        end_page: 18,
        summary: '系统梳理热带种与割手密杂交系谱。',
        key_notes: ['热带种高糖', '割手密高抗逆'],
      },
    ])
    assert.equal(chapters[0].title, '第一章 甘蔗种质资源')
    assert.equal(chapters[0].keyNotes.length, 2)

    const drafts = normalizeWikiDrafts([
      {
        slug: 'sugarcane-germplasm',
        title: '甘蔗种质资源系谱',
        markdown: '# 甘蔗种质资源系谱\n\n现代栽培甘蔗多为多倍体杂交种。',
        start_page: 1,
        end_page: 18,
      },
    ])
    assert.equal(drafts[0].slug, 'sugarcane-germplasm')
    assert.match(drafts[0].markdown, /多倍体/)
    assert.equal(drafts[0].pageRange, 'P.1–18')

    assert.equal(
      isCheckpointBoundaryStopError({
        message: 'Book distillation stopped or failed',
        details: 'bookdistill: distillation interrupted at checkpoint boundary',
      }),
      true,
    )
  })
})
