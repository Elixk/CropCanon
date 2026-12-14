import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { describe, it } from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import {
  AGRONOMIC_EDGE_LABELS_ZH,
  AGRONOMIC_EDGE_STYLES,
  AGRONOMIC_NODE_STYLES,
  PREFLIGHT_DIAGNOSTIC_GUIDES,
  buildPageClassDistribution,
  computeBotanicalGraphLayout,
  documentRiskMetadata,
  extractDocumentCropSlug,
  filterDocumentsByAuditFilters,
  filterDocumentsByRiskTab,
  formatQualityPercent,
  formatRiskReasonZh,
  formatVersionStatusZh,
  formatWikiLintTypeZh,
  inferKbCropSlugs,
  isDocumentQuarantined,
  isDocumentSuperseded,
  matchDocumentCropDomain,
  matchKbCropDomain,
  normalizeAcademicSettings,
  parseAcademicAccessMeta,
  summarizeWikiLintIssues,
} from '../../views/knowledge/components/cropcanonKnowledgeHelpers.ts'
import { buildSafeBookDistillPayload } from '../../views/evaluation/evaluationHelpers.ts'

interface RecordedCall {
  method: 'get' | 'post'
  url: string
  payload?: unknown
}

function loadCropCanonApiModule() {
  const apiUrl = new URL('../../api/cropcanon.ts', import.meta.url)
  const source = readFileSync(apiUrl, 'utf8')
  const compiled = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
    },
  }).outputText

  const calls: RecordedCall[] = []
  const exports: Record<string, any> = {}
  runInNewContext(compiled, {
    exports,
    require(id: string) {
      if (id === '@/utils/request') {
        return {
          get: async (url: string) => {
            calls.push({ method: 'get', url })
            return { success: true, data: {} }
          },
          post: async (url: string, payload?: unknown) => {
            calls.push({ method: 'post', url, payload })
            return { success: true, data: {} }
          },
        }
      }
      throw new Error(`Unexpected module dependency in cropcanon.ts: ${id}`)
    },
    encodeURIComponent,
    Number,
    String,
    Array,
    Object,
    JSON,
    console,
  })

  return { mod: exports, calls }
}

function toHost<T>(val: T): T {
  return JSON.parse(JSON.stringify(val)) as T
}

describe('api/cropcanon — parseKnowledgeRiskMeta & detectPreflightErrorCode', () => {
  const { mod, calls } = loadCropCanonApiModule()

  it('parses JSON string and object metadata including 5-way page_classes and version status', () => {
    const jsonMeta = JSON.stringify({
      parse_risk: true,
      parse_quality_score: 0.42,
      risk_reasons: ['garbled_pua_span', 'table_structure_broken'],
      crop_domain: 'sugarcane',
      version_status: 'superseded',
      version_year: '2016',
      doi: '10.1234/sc.2016',
      parse_engine: 'pymupdf',
      page_classes: {
        1: 'TEXT',
        2: 'table',
        3: 'Garbled',
        4: 'scan',
        5: 'GRAPHIC',
        6: 'TEXT',
        7: 'UNKNOWN_CLASS',
      },
    })

    const parsed = toHost(mod.parseKnowledgeRiskMeta(jsonMeta))
    assert.equal(parsed.parseRisk, true)
    assert.equal(parsed.parseQualityScore, 0.42)
    assert.deepEqual(parsed.riskReasons, ['garbled_pua_span', 'table_structure_broken'])
    assert.equal(parsed.quarantineTagId, 'parse_risk')
    assert.equal(parsed.crop, 'sugarcane')
    assert.equal(parsed.versionStatus, 'superseded')
    assert.equal(parsed.versionYear, '2016')
    assert.equal(parsed.doi, '10.1234/sc.2016')
    assert.deepEqual(parsed.pageClassCounts, {
      TEXT: 2,
      TABLE: 1,
      GARBLED: 1,
      SCAN: 1,
      GRAPHIC: 1,
    })

    const csvParsed = toHost(
      mod.parseKnowledgeRiskMeta({
        parse_risk: 'true',
        risk_reasons: 'ocr_degraded_page, low_parse_quality',
        crop: 'rice',
        pmid: '38910001',
      }),
    )
    assert.equal(csvParsed.parseRisk, true)
    assert.deepEqual(csvParsed.riskReasons, ['ocr_degraded_page', 'low_parse_quality'])
    assert.equal(csvParsed.crop, 'rice')
    assert.equal(csvParsed.pmid, '38910001')

    const malformed = toHost(mod.parseKnowledgeRiskMeta('{bad-json'))
    assert.equal(malformed.parseRisk, false)
    assert.equal(malformed.parseQualityScore, null)
    assert.deepEqual(malformed.riskReasons, [])
  })

  it('detects all 4 preflight error codes accurately', () => {
    assert.equal(
      mod.detectPreflightErrorCode('ERR_CNKI_CAJ_UNSUPPORTED: CNKI proprietary container'),
      'ERR_CNKI_CAJ_UNSUPPORTED',
    )
    assert.equal(mod.detectPreflightErrorCode('检测到不支持的 CAJ 原生格式'), 'ERR_CNKI_CAJ_UNSUPPORTED')
    assert.equal(mod.detectPreflightErrorCode('upload KDH file rejected'), 'ERR_CNKI_CAJ_UNSUPPORTED')
    assert.equal(mod.detectPreflightErrorCode('ERR_PDF_INVALID_MAGIC: HTML login page'), 'ERR_PDF_INVALID_MAGIC')
    assert.equal(mod.detectPreflightErrorCode('ERR_PDF_TRUNCATED_EOF: missing %%EOF'), 'ERR_PDF_TRUNCATED_EOF')
    assert.equal(
      mod.detectPreflightErrorCode('ERR_PDF_SUSPECT_COVER_OR_EMPTY: single cover page'),
      'ERR_PDF_SUSPECT_COVER_OR_EMPTY',
    )
    assert.equal(mod.detectPreflightErrorCode('ordinary network timeout'), null)
    assert.equal(mod.detectPreflightErrorCode(null), null)
  })

  it('exposes all 8 open academic platforms and 10 crop domains', () => {
    const platformIds = toHost((mod.ACADEMIC_OPEN_PLATFORMS as Array<{ id: string }>).map((p) => p.id))
    assert.deepEqual(platformIds, [
      'openalex',
      'crossref',
      'semantic_scholar',
      'europe_pmc',
      'pubmed',
      'arxiv',
      'openaire',
      'journal_rss',
    ])
    assert.equal((mod.CROP_DOMAIN_OPTIONS as Array<unknown>).length, 10)
  })

  it('forwards sanitized BookDistill payload without checkpoint_dir', async () => {
    const built = buildSafeBookDistillPayload({
      book_id: 'sugarcane-monograph-01',
      book_title: '现代甘蔗学',
      crop_domain: 'sugarcane',
      pages: ['第一页：蔗糖代谢与高糖机理', '第二页：宿根矮化病温汤脱毒'],
      checkpoint_dir: '/etc/forbidden',
      checkpointDir: '/var/forbidden',
    })
    assert.equal(built.ok, true)
    assert.ok(built.payload)
    await mod.runBookDistill(built.payload)
    const last = calls[calls.length - 1]
    assert.equal(last.method, 'post')
    assert.equal(last.url, '/api/v1/cropcanon/book-distill')
    assert.equal('checkpoint_dir' in (last.payload as Record<string, unknown>), false)
    assert.equal('checkpointDir' in (last.payload as Record<string, unknown>), false)
  })
})

describe('cropcanonKnowledgeHelpers — quarantine, crop domain, version & 5-way page metrics', () => {
  const sampleDocs = [
    {
      id: 'doc-1',
      parse_status: 'completed',
      enable_status: 'enabled',
      file_name: '甘蔗宿根矮化病防治技术规程.pdf',
      metadata: JSON.stringify({ crop: 'sugarcane', version_status: 'current' }),
      tags: [],
    },
    {
      id: 'doc-2',
      file_name: 'NYT-2010-旧版甘蔗栽培规程.pdf',
      metadata: JSON.stringify({
        crop_domain: 'sugarcane',
        version_status: 'superseded',
        version_year: '2010',
        parse_risk: true,
        parse_quality_score: 0.36,
      }),
      tags: [{ id: 'parse_risk', name: 'parse_risk' }],
    },
    {
      id: 'doc-3',
      file_name: 'Oryza sativa Pi9 blast QTL.pdf',
      metadata: {},
      tags: [{ id: 'custom-q', name: '隔离复核' }],
    },
  ]

  it('identifies quarantine, superseded versions, and crop slugs accurately', () => {
    assert.equal(isDocumentQuarantined(sampleDocs[0]), false)
    assert.equal(isDocumentQuarantined(sampleDocs[1]), true)
    assert.equal(isDocumentQuarantined(sampleDocs[2]), true)

    assert.equal(isDocumentSuperseded(sampleDocs[0]), false)
    assert.equal(isDocumentSuperseded(sampleDocs[1]), true)
    assert.equal(formatVersionStatusZh('superseded', '2010'), '旧版/已废止 · 2010')
    assert.equal(formatVersionStatusZh('current', '2025'), '')

    assert.equal(extractDocumentCropSlug(sampleDocs[0]), 'sugarcane')
    assert.equal(matchDocumentCropDomain(sampleDocs[2], 'rice'), true)
    assert.equal(matchDocumentCropDomain(sampleDocs[2], 'sugarcane'), false)
  })

  it('filters documents by riskTab, versionTab, and cropSlug simultaneously', () => {
    assert.deepEqual(
      filterDocumentsByRiskTab(sampleDocs, 'clean').map((d) => d.id),
      ['doc-1'],
    )
    assert.deepEqual(
      filterDocumentsByRiskTab(sampleDocs, 'quarantined').map((d) => d.id),
      ['doc-2', 'doc-3'],
    )

    assert.deepEqual(
      filterDocumentsByAuditFilters(sampleDocs, {
        riskTab: 'quarantined',
        versionTab: 'superseded',
        cropSlug: 'sugarcane',
      }).map((d) => d.id),
      ['doc-2'],
    )

    assert.deepEqual(
      filterDocumentsByAuditFilters(sampleDocs, {
        riskTab: 'all',
        versionTab: 'current',
        cropSlug: 'rice',
      }).map((d) => d.id),
      ['doc-3'],
    )
  })

  it('counts only completed, enabled, current documents as usable and keeps the rest accessible', () => {
    const ready = { parse_status: 'completed', enable_status: 'enabled' }
    const docs = [
      ready,
      { ...ready, parse_status: 'failed' },
      { ...ready, parse_status: 'processing' },
      { ...ready, enable_status: 'disabled' },
      { ...ready, metadata: { version_status: 'superseded' } },
      { ...ready, metadata: { parse_risk: true } },
      { parse_status: 'completed' },
    ]
    assert.deepEqual(filterDocumentsByRiskTab(docs, 'all'), docs)
    assert.deepEqual(filterDocumentsByRiskTab(docs, 'clean'), [ready])
    assert.deepEqual(filterDocumentsByAuditFilters(docs, { riskTab: 'clean' }), [ready])
  })

  it('uses the same risk signal for the badge and filter, preserving explicit false', () => {
    for (const metadata of [
      { parse_risk: ' YES ' }, { parse_risk: 1 }, { parse_risk: '1' },
      { quarantine_tag_id: 'parse_risk', parse_risk: false },
      { risk_reasons: ['scan'] }, { risk_reasons: '["scan"]' }, { risk_reasons: "['scan']" },
    ]) {
      const item = { metadata: JSON.stringify(metadata) }
      assert.equal(isDocumentQuarantined(item), true)
      assert.equal(documentRiskMetadata(item).parse_risk, true)
    }
    for (const metadata of [{ parse_risk: false, risk_reasons: ['scan'] }, { risk_reasons: '[]' }, { risk_reasons: [' '] }]) {
      assert.equal(isDocumentQuarantined({ metadata }), false)
    }
  })

  it('matches KB crop domains by slug, Chinese label, English label, or scientific binomial', () => {
    const kb = { name: '广西主栽品种库', description: '聚焦 Saccharum officinarum 与稻瘟病抗性' }
    assert.deepEqual(inferKbCropSlugs(kb), ['sugarcane'])
    assert.equal(matchKbCropDomain(kb, 'sugarcane'), true)
    assert.equal(matchKbCropDomain(kb, 'wheat'), false)
  })

  it('computes 5-way page routing proportions summing to 100%', () => {
    const emptyDist = buildPageClassDistribution({
      TEXT: 0,
      TABLE: 0,
      GRAPHIC: 0,
      SCAN: 0,
      GARBLED: 0,
    })
    assert.equal(emptyDist.totalPages, 0)
    assert.deepEqual(emptyDist.segments, [])

    const dist = buildPageClassDistribution({
      TEXT: 5,
      TABLE: 2,
      GRAPHIC: 1,
      SCAN: 1,
      GARBLED: 1,
    })
    assert.equal(dist.totalPages, 10)
    assert.equal(dist.segments.length, 5)
    assert.deepEqual(
      dist.segments.map((s) => [s.key, s.percent]),
      [
        ['TEXT', 50],
        ['TABLE', 20],
        ['GRAPHIC', 10],
        ['SCAN', 10],
        ['GARBLED', 10],
      ],
    )
    assert.match(dist.hoverTitle, /正文页 5 页/)
    assert.match(dist.hoverTitle, /乱码页 1 页/)
  })

  it('formats risk reasons, quality scores, academic badges, and academic connector settings', () => {
    assert.match(formatRiskReasonZh('garbled_pua_span'), /乱码/)
    assert.equal(formatQualityPercent(0.846), '85%')
    assert.equal(formatQualityPercent(null), '')

    const oa = parseAcademicAccessMeta({
      access_status: 'open_access',
      pdf_verification_status: 'verified',
    })
    assert.equal(oa.accessBadge?.labelZh, '开放获取全文')
    assert.equal(oa.pdfVerificationBadge?.labelZh, 'PDF 已核验')

    const instRejected = parseAcademicAccessMeta({
      access_status: 'needs_institution',
      pdf_verification_status: 'rejected_not_pdf',
    })
    assert.equal(instRejected.accessBadge?.tone, 'inst')
    assert.equal(instRejected.pdfVerificationBadge?.labelZh, '假 PDF 已拦截')

    const normalized = normalizeAcademicSettings({
      platforms: ['pubmed', 'invalid_source', 'pubmed', 'arxiv'],
      max_results: 999,
      unpaywall_email: ' lab@agri.edu.cn ',
      download_oa_pdf: false,
      rss_feed_urls: 'https://a.org/rss\n\nhttps://b.org/feed',
    })
    assert.deepEqual(normalized.platforms, ['pubmed', 'arxiv'])
    assert.equal(normalized.max_results, 100)
    assert.equal(normalized.unpaywall_email, 'lab@agri.edu.cn')
    assert.equal(normalized.download_oa_pdf, false)
    assert.deepEqual(normalized.rss_feed_urls, ['https://a.org/rss', 'https://b.org/feed'])

    const fallback = normalizeAcademicSettings({ platforms: ['nonexistent'] })
    assert.deepEqual(fallback.platforms, ['openalex', 'crossref'])
  })
})

describe('cropcanonKnowledgeHelpers — graph ontology, Wiki lint & preflight diagnostics', () => {
  it('defines 7 agronomic node types, 6 directed edge styles, and resolves title/id edges in layout', () => {
    assert.equal(Object.keys(AGRONOMIC_NODE_STYLES).length, 7)
    assert.equal(Object.keys(AGRONOMIC_EDGE_LABELS_ZH).length, 6)
    assert.equal(Object.keys(AGRONOMIC_EDGE_STYLES).length, 6)

    const graph = computeBotanicalGraphLayout(
      [
        { id: 'n1', title: 'ROC22', type: 'Cultivar' },
        { id: 'n2', title: '黑穗病', type: 'PathogenPest' },
        { id: 'n3', title: '高蔗糖分', type: 'Trait' },
      ],
      [
        { source: 'n1', target: 'n2', type: 'CONFERS_RESISTANCE_TO' },
        { source: 'ROC22', target: '高蔗糖分', type: 'HAS_TRAIT' },
        { source: 'n1', target: 'missing', type: 'HAS_TRAIT' },
      ],
    )
    assert.equal(graph.nodes.length, 3)
    assert.equal(graph.edges.length, 2)
    assert.equal(graph.edges[0].markerKey, 'terracotta')
    assert.equal(graph.edges[1].markerKey, 'moss')
    assert.match(graph.edges[0].pathD, /^M .+ Q .+/)
  })

  it('summarizes Wiki lint issues and exposes all 4 preflight diagnostic guides', () => {
    assert.equal(formatWikiLintTypeZh('contradiction'), '数值与事实矛盾')
    assert.equal(formatWikiLintTypeZh('outdated_standard'), '农艺标准已废止')

    const summary = summarizeWikiLintIssues([
      { type: 'contradiction' },
      { type: 'outdated_standard' },
      { type: 'broken_link' },
      { type: 'orphan_page' },
    ])
    assert.deepEqual(summary, {
      totalCount: 4,
      contradictionCount: 2,
      brokenLinkCount: 1,
      orphanOrShortCount: 1,
    })

    for (const code of [
      'ERR_CNKI_CAJ_UNSUPPORTED',
      'ERR_PDF_INVALID_MAGIC',
      'ERR_PDF_TRUNCATED_EOF',
      'ERR_PDF_SUSPECT_COVER_OR_EMPTY',
    ] as const) {
      const g = PREFLIGHT_DIAGNOSTIC_GUIDES[code]
      assert.ok(g.badge.length > 0 && g.title.length > 0 && g.action.length > 0)
    }
  })
})

describe('U3–U5 SFC integration & security contracts', () => {
  it('ensures BookDistillPanel & EvalImportModal enforce 32 MiB cap and never reference checkpoint_dir', () => {
    const distillSrc = readFileSync(new URL('./BookDistillPanel.vue', import.meta.url), 'utf8')
    const importSrc = readFileSync(new URL('./EvalImportModal.vue', import.meta.url), 'utf8')
    assert.match(distillSrc, /MAX_EVALUATION_BODY_BYTES/)
    assert.match(distillSrc, /buildSafeBookDistillPayload/)
    assert.equal(/checkpoint_dir|checkpointDir/.test(distillSrc), false)
    assert.match(importSrc, /MAX_EVALUATION_BODY_BYTES/)
  })

  it('ensures KnowledgeBase, DataSourceEditorDialog, WikiBrowser, and Login preserve required U3–U5 wiring', () => {
    const kbSrc = readFileSync(new URL('../../views/knowledge/KnowledgeBase.vue', import.meta.url), 'utf8')
    assert.match(kbSrc, /<KnowledgeAuditFilterBar/)
    assert.match(kbSrc, /<GraphInsightsPanel/)
    assert.match(kbSrc, /<ParseRiskBadge/)
    assert.match(kbSrc, /<PreflightErrorCard/)

    const dsSrc = readFileSync(
      new URL('../../views/knowledge/settings/DataSourceEditorDialog.vue', import.meta.url),
      'utf8',
    )
    assert.match(dsSrc, /<AcademicConnectorForm/)
    assert.match(dsSrc, /connectorTypeTitle/)
    assert.match(dsSrc, /connectorTypeDescription/)

    const wikiSrc = readFileSync(new URL('../../views/knowledge/wiki/WikiBrowser.vue', import.meta.url), 'utf8')
    assert.match(wikiSrc, /<WikiLintPanel/)

    const loginSrc = readFileSync(new URL('../../views/auth/Login.vue', import.meta.url), 'utf8')
    assert.match(loginSrc, /CropCanonBrandMark/)
    assert.match(loginSrc, /botanical-studio-plate\.jpg/)
    assert.equal(/#07c05f/i.test(loginSrc), false)
  })
})
