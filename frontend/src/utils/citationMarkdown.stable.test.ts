import assert from 'node:assert/strict'
import test from 'node:test'
import { extractCitationHtmlPlaceholders, restoreCitationHtmlPlaceholders } from './citationMarkdown'

const refs = [{ id: 'chunk', knowledge_base_id: 'kb', knowledge_title: '<script>alert(1)</script>', metadata: { citation_id: 'S7' } }]
const render = (text: string, sources = refs) => {
  const result = extractCitationHtmlPlaceholders(text, sources)
  return restoreCitationHtmlPlaceholders(result.content, result.htmlSnippets)
}

test('persisted labels survive gaps without positional renumbering', () => {
  const html = render('事实 [S7]；未知 [S1]')
  assert.match(html, /data-chunk-id="chunk"/)
  assert.match(html, />\[S7\]<\/span>/)
  assert.match(html, /未知 \[S1\]/)
  assert.ok(!html.includes('<script>'))
})

test('code, escaped labels and existing Markdown links remain literal', () => {
  for (const text of ['`[S7]`', '```text\n[S7]\n```', '~~~\n[S7]\n~~~', '\\[S7]', '[S7](https://example.org)']) {
    assert.equal(render(text), text)
  }
})

test('ambiguous labels cannot silently point at another document', () => {
  assert.equal(render('[S7]', [...refs, { ...refs[0], id: 'other' }]), '[S7]')
})

test('Wiki evidence carries its exact KB and slug, not chunk navigation', () => {
  const html = render('[S7]', [{ ...refs[0], metadata: { citation_id: 'S7', source_type: 'wiki', wiki_slug: 'concept/cane' } } as typeof refs[0]])
  assert.match(html, /data-kb-id="kb" data-slug="concept\/cane"/)
  assert.ok(!html.includes('data-chunk-id'))
})
