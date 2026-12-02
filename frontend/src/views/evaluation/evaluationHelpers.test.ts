import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { describe, it } from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import {
  MAX_BOOK_DISTILL_UPLOAD_BYTES,
  MAX_EVALUATION_BODY_BYTES,
  buildBookDistillFormData,
  buildComparisonMetricBars,
  buildLatencyComparisonSummary,
  buildPipelineWaterfall,
  buildSafeBookDistillPayload,
  formatBookRoutingSummary,
  formatEvalTaskStatus,
  formatSignedDelta,
  isCheckpointBoundaryStopError,
  measureUtf8Bytes,
  normalizeBookDistillResult,
  normalizeBookDistillStatus,
  normalizeChapterOutlines,
  normalizeEvaluationRunList,
  normalizeRunningUnderstanding,
  normalizeWikiDrafts,
  parseAndValidateDatasetInput,
  splitMonographPages,
  suggestBookIdFromFileName,
  validateBookDistillUploadFile,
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

describe('evaluationHelpers — ebook upload validation, FormData builder & routing summary', () => {
  it('validates allowed ebook/PDF extensions, 64 MiB limit, and proprietary format rejections', () => {
    assert.equal(MAX_BOOK_DISTILL_UPLOAD_BYTES, 64 * 1024 * 1024)

    for (const [name, fmt] of [
      ['甘蔗育种学.pdf', 'pdf'],
      ['rice-handbook.EPUB', 'epub'],
      ['maize-guide.docx', 'docx'],
      ['notes.md', 'md'],
      ['draft.txt', 'txt'],
    ] as const) {
      const ok = validateBookDistillUploadFile(name, 2048)
      assert.equal(ok.ok, true)
      assert.equal(ok.sourceFormat, fmt)
    }

    const oversized = validateBookDistillUploadFile('big.pdf', MAX_BOOK_DISTILL_UPLOAD_BYTES + 1)
    assert.equal(oversized.ok, false)
    assert.match(oversized.error || '', /64 MiB/)

    const zeroBytes = validateBookDistillUploadFile('empty.pdf', 0)
    assert.equal(zeroBytes.ok, false)

    const caj = validateBookDistillUploadFile('cnki-paper.caj', 1024)
    assert.equal(caj.ok, false)
    assert.match(caj.error || '', /CAJ.*PDF/)

    const mobi = validateBookDistillUploadFile('book.azw3', 1024)
    assert.equal(mobi.ok, false)
    assert.match(mobi.error || '', /EPUB|PDF/)

    const doc = validateBookDistillUploadFile('legacy.doc', 1024)
    assert.equal(doc.ok, false)
    assert.match(doc.error || '', /\.docx/)
  })

  it('derives deterministic safe book_id for ASCII and CJK filenames', () => {
    assert.equal(suggestBookIdFromFileName('Modern Sugarcane Breeding 2025.pdf'), 'modern-sugarcane-breeding-2025')
    const zhId1 = suggestBookIdFromFileName('现代甘蔗遗传育种与高产栽培学.pdf')
    const zhId2 = suggestBookIdFromFileName('现代甘蔗遗传育种与高产栽培学.pdf')
    assert.equal(zhId1, zhId2)
    assert.match(zhId1, /^[A-Za-z0-9._-]+$/)
  })

  it('supports knowledge_id, ocr_mode, start_page, and max_pages in buildSafeBookDistillPayload', () => {
    const kbPayload = buildSafeBookDistillPayload({
      book_id: 'kb-sugarcane-book',
      book_title: '甘蔗栽培专著',
      crop_domain: 'sugarcane',
      knowledge_id: 'doc-uuid-1001',
      ocr_mode: 'mineru',
      start_page: 31,
      max_pages: 5,
      checkpoint_dir: '/tmp/evil',
    })
    assert.equal(kbPayload.ok, true)
    assert.equal(kbPayload.payload?.knowledge_id, 'doc-uuid-1001')
    assert.equal(kbPayload.payload?.pages, undefined)
    assert.equal(kbPayload.payload?.ocr_mode, 'mineru')
    assert.equal(kbPayload.payload?.start_page, 31)
    assert.equal(kbPayload.payload?.max_pages, 5)
    assert.equal('checkpoint_dir' in (kbPayload.payload as unknown as Record<string, unknown>), false)

    const badStart = buildSafeBookDistillPayload({
      book_id: 'kb-sugarcane-book',
      book_title: '甘蔗栽培专著',
      knowledge_id: 'doc-1',
      start_page: 0,
    })
    assert.equal(badStart.ok, false)

    const badMode = buildSafeBookDistillPayload({
      book_id: 'kb-sugarcane-book',
      book_title: '甘蔗栽培专著',
      knowledge_id: 'doc-1',
      ocr_mode: 'unknown_mode',
    })
    assert.equal(badMode.ok, false)
  })

  it('builds multipart FormData safely and strips checkpoint_dir', () => {
    const blob = new Blob(['%PDF-1.7 sample bytes'], { type: 'application/pdf' })
    const built = buildBookDistillFormData({
      file: blob,
      fileName: 'scanned-sugarcane.pdf',
      book_id: 'scanned-sc-01',
      book_title: '甘蔗影印专著',
      crop_domain: 'sugarcane',
      ocr_mode: 'auto',
      start_page: 11,
      max_pages: 3,
      stop_after_page: 12,
      reset: true,
      checkpoint_dir: '/etc/shadow',
      checkpointDir: '/var/tmp',
      tenant_id: 42,
    })

    assert.equal(built.ok, true)
    assert.equal(built.sourceFormat, 'pdf')
    assert.ok(built.formData)
    assert.equal(built.formData?.get('book_id'), 'scanned-sc-01')
    assert.equal(built.formData?.get('ocr_mode'), 'auto')
    assert.equal(built.formData?.get('start_page'), '11')
    assert.equal(built.formData?.get('max_pages'), '3')
    assert.equal(built.formData?.get('stop_after_page'), '12')
    assert.equal(built.formData?.get('reset'), 'true')
    assert.equal(built.formData?.has('checkpoint_dir'), false)
    assert.equal(built.formData?.has('checkpointDir'), false)
    assert.equal(built.formData?.has('tenant_id'), false)

    const badUpload = buildBookDistillFormData({
      file: new Blob(['caj']),
      fileName: 'paper.caj',
      book_id: 'paper-caj',
      book_title: '知网文献',
    })
    assert.equal(badUpload.ok, false)
    assert.match(badUpload.error || '', /CAJ/)
  })

  it('formats page_routing_stats to natural Chinese without snake_case and preserves metadata in normalizers', () => {
    const summary = formatBookRoutingSummary({
      source_format: 'pdf',
      ocr_mode: 'auto',
      inspector_engine: 'pdf_inspector',
      ocr_engine: 'rapidocr_ppocr',
      start_page: 31,
      end_page: 35,
      native_text_pages: 3,
      local_ocr_pages: 1,
      mineru_pages: 1,
      paddle_vl_pages: 0,
      vlm_pages: 0,
      empty_pages: 0,
      elapsed_ms: 420,
    })
    assert.ok(summary)
    assert.equal(summary.sourceFormatLabel, 'PDF 文献')
    assert.equal(summary.ocrModeLabel, '智能三级分流')
    assert.equal(summary.inspectorLabel, 'Rust 极速版面检视')
    assert.equal(summary.ocrEngineLabel, '本地百度 PP-OCR')
    assert.equal(summary.pageRangeLabel, '第 31–35 页')
    assert.equal(summary.totalEscalatedPages, 1)
    assert.equal(summary.elapsedDisplay, '420 ms')
    assert.equal(summary.sourceFormatLabel.includes('_'), false)
    assert.equal(summary.inspectorLabel.includes('_'), false)
    assert.equal(summary.ocrEngineLabel.includes('_'), false)
    assert.equal(summary.summaryText.includes('_'), false)
    assert.equal(formatBookRoutingSummary(null), null)

    const reflowSummary = formatBookRoutingSummary({
      source_format: 'epub',
      ocr_mode: 'off',
      inspector_engine: 'reflowable',
      ocr_engine: 'rapidocr_ppocr+mineru',
      native_text_pages: 12,
      local_ocr_pages: 0,
      mineru_pages: 0,
      paddle_vl_pages: 0,
      vlm_pages: 0,
      empty_pages: 0,
    })
    assert.equal(reflowSummary?.inspectorLabel, '流式文档智能分页')
    assert.equal(reflowSummary?.ocrEngineLabel, '本地百度 PP-OCR + MinerU 高精解析')
    assert.equal(reflowSummary?.inspectorLabel.includes('_'), false)
    assert.equal(reflowSummary?.ocrEngineLabel.includes('_'), false)

    const normalizedResult = normalizeBookDistillResult({
      book_id: 'sc-01',
      book_title: '现代甘蔗学',
      crop_domain: 'sugarcane',
      content_sha256: 'abc123',
      total_pages: 100,
      processed_pages: 5,
      resumed_from_page: 0,
      running_understanding: { text: '综述', through_page: 5, compression_count: 0 },
      source_format: 'pdf',
      ocr_mode: 'auto',
      checkpoint_path: '/secret/server/path.json',
      page_routing_stats: {
        source_format: 'pdf',
        ocr_mode: 'auto',
        inspector_engine: 'pdf_inspector',
        ocr_engine: 'rapidocr_ppocr',
        native_text_pages: 4,
        local_ocr_pages: 1,
        mineru_pages: 0,
        paddle_vl_pages: 0,
        vlm_pages: 0,
        empty_pages: 0,
        elapsed_ms: 1250,
      },
    })
    assert.ok(normalizedResult)
    assert.equal(normalizedResult.source_format, 'pdf')
    assert.equal(normalizedResult.ocr_mode, 'auto')
    assert.equal(normalizedResult.page_routing_stats?.local_ocr_pages, 1)
    assert.equal('checkpoint_path' in normalizedResult, false)

    const normalizedStatus = normalizeBookDistillStatus({
      tenant_id: 1,
      book_id: 'sc-01',
      book_title: '现代甘蔗学',
      crop_domain: 'sugarcane',
      content_sha256: 'abc123',
      total_pages: 100,
      last_completed_page: 5,
      running_understanding: { text: '综述', through_page: 5, compression_count: 0 },
      source_format: 'epub',
      ocr_mode: 'off',
      page_routing_stats: {
        native_text_pages: 5,
        local_ocr_pages: 0,
        mineru_pages: 0,
        paddle_vl_pages: 0,
        vlm_pages: 0,
        empty_pages: 0,
      },
    })
    assert.ok(normalizedStatus)
    assert.equal(normalizedStatus.source_format, 'epub')
    assert.equal(normalizedStatus.ocr_mode, 'off')
    assert.equal(normalizedStatus.page_routing_stats?.native_text_pages, 5)
  })

  it('prefers backend 413 error message over 50MB fallback and configures 68M upload proxy in nginx.conf', async () => {
    const nginxConf = readFileSync(new URL('../../../nginx.conf', import.meta.url), 'utf8')
    const uploadBlockIdx = nginxConf.indexOf('location ~ ^/api/v1/(?:cropcanon|evaluation)/book-distill/upload$')
    const apiBlockIdx = nginxConf.indexOf('\n    location /api/ {')
    assert.ok(uploadBlockIdx > 0 && apiBlockIdx > 0 && uploadBlockIdx < apiBlockIdx)
    assert.match(
      nginxConf.slice(uploadBlockIdx, apiBlockIdx),
      /client_max_body_size\s+68M;/,
    )

    const requestSrc = readFileSync(new URL('../../utils/request.ts', import.meta.url), 'utf8')
    const compiled = ts.transpileModule(requestSrc, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText

    let capturedResponseError: ((err: any) => Promise<any>) | null = null
    const exports: Record<string, any> = {}
    runInNewContext(compiled, {
      exports,
      require(id: string) {
        if (id === 'axios') {
          return {
            __esModule: true,
            default: {
              create: () => ({
                interceptors: {
                  request: { use: () => {} },
                  response: {
                    use: (_ok: unknown, onErr: (err: any) => Promise<any>) => {
                      capturedResponseError = onErr
                    },
                  },
                },
              }),
            },
          }
        }
        if (id === './index') {
          return { generateRandomString: () => 'rand12345678', MAX_FILE_SIZE_MB: 50, MAX_SKILL_BUNDLE_SIZE_MB: 256 }
        }
        if (id === '@/i18n') {
          return {
            __esModule: true,
            default: {
              global: {
                locale: { value: 'zh-CN' },
                t: (key: string, params?: Record<string, unknown>) => `${key}:${params?.size ?? ''}`,
              },
            },
          }
        }
        if (id === './api-base') return { getApiBaseUrl: () => '' }
        if (id === './uploadLimit') {
          return {
            isSkillBundleUploadUrl: (u?: string) => Boolean(u && /skills\/catalog/.test(u)),
          }
        }
        if (id === './requestTimeouts') {
          return { isTimeoutError: () => false, uploadTimeoutMs: () => 300000 }
        }
        if (id === './authRefresh') {
          return { forceReloginRedirect: () => {}, isEmbedPage: () => false, refreshAccessTokenShared: async () => '' }
        }
        throw new Error(`Unexpected module in request.ts: ${id}`)
      },
      localStorage: { getItem: () => null },
      Blob,
      Object,
      Promise,
      String,
    })

    assert.ok(capturedResponseError)
    const onRejected = capturedResponseError as (err: any) => Promise<any>

    await assert.rejects(
      () =>
        onRejected({
          config: { url: '/api/v1/cropcanon/book-distill/upload' },
          response: {
            status: 413,
            data: { success: false, error: { message: 'book-distill upload exceeds 64 MiB limit' } },
          },
        }),
      (err: any) => err.message === 'book-distill upload exceeds 64 MiB limit' && err.$httpStatus === 413,
    )

    await assert.rejects(
      () =>
        onRejected({
          config: { url: '/api/v1/cropcanon/book-distill/upload' },
          response: { status: 413, data: '<html>413 Request Entity Too Large</html>' },
        }),
      (err: any) => err.message === 'error.fileSizeExceeded:64' && err.$httpStatus === 413,
    )

    await assert.rejects(
      () =>
        onRejected({
          config: { url: '/api/v1/knowledge-bases/kb-1/knowledge/file' },
          response: { status: 413, data: '<html>413 Request Entity Too Large</html>' },
        }),
      (err: any) => err.message === 'error.fileSizeExceeded:50',
    )

    await assert.rejects(
      () =>
        onRejected({
          config: { url: '/api/v1/skills/catalog' },
          response: { status: 413, data: '<html>413 Request Entity Too Large</html>' },
        }),
      (err: any) => err.message === 'settings.sandbox.skillBundleTooLarge:256',
    )
  })
})
