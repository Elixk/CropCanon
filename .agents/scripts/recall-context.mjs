import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { markdownFiles, currentDocuments } from './check-cross-links.mjs';
import { projectRoot, packageBin, runNode } from './workflow-context.mjs';

export function sourceIdentity(source, kind = 'doc') {
  if (kind !== 'doc') return { kind: 'session', state: 'evidence-only' };
  const file = (source ?? '').replaceAll('\\', '/');
  if (file.startsWith('.trellis/tasks/')) return { kind: 'legacy-record', state: 'historical' };
  if (file.startsWith('docs/handoffs/archive/')) return { kind: 'handoff', state: 'historical' };
  if (file.includes('/notes/proposed/')) return { kind: 'decision', state: 'proposed' };
  if (file.includes('/notes/rejected/')) return { kind: 'decision', state: 'rejected' };
  if (file.includes('/notes/archived/')) return { kind: 'decision', state: 'archived' };
  if (file.includes('/notes/implemented/')) return { kind: 'decision', state: 'implemented' };
  if (file.startsWith('docs/comet/archive/')) return { kind: 'comet', state: 'historical' };
  if (file.startsWith('docs/comet/changes/')) return { kind: 'comet', state: 'target-not-published' };
  if (file.startsWith('docs/comet/specs/')) return { kind: 'product-spec', state: 'published' };
  if (file.startsWith('.trellis/spec/')) return { kind: 'convention', state: 'current' };
  if (file.startsWith('.trellis/research/archive/') || file.includes('/legacy/') || file.endsWith('/legacy-task-forest.md')) return { kind: 'research', state: 'historical' };
  if (file.startsWith('.trellis/research/')) return { kind: 'research', state: 'evidence-only' };
  return { kind: 'doc', state: 'check-source' };
}
function isSupersededChangeFile(relPath, root) {
  if (!relPath.startsWith('docs/comet/changes/')) return false;
  const parts = relPath.split('/');
  if (parts.length < 4) return false;
  const changeDir = path.join(root, 'docs', 'comet', 'changes', parts[3]);
  try {
    const stateFile = path.join(changeDir, 'comet-state.yaml');
    if (fs.existsSync(stateFile)) {
      const st = fs.readFileSync(stateFile, 'utf8');
      if (/^status:\s*(?:cancelled|archived|done)\b/m.test(st)) return true;
    }
    const briefFile = path.join(changeDir, 'brief.md');
    if (fs.existsSync(briefFile)) {
      const head = fs.readFileSync(briefFile, 'utf8').slice(0, 400);
      if (head.includes('SUPERSEDED')) return true;
    }
  } catch {}
  return false;
}
function rankState(state) {
  if (state === 'current') return 0;
  if (state === 'published' || state === 'implemented') return 1;
  if (state === 'evidence-only') return 2;
  if (state === 'proposed' || state === 'target-not-published') return 3;
  return 4;
}
export function currentDocumentHits(query, root) {
  const activeFiles = currentDocuments(root).filter(file => {
    const rel = path.relative(root, file).replaceAll('\\', '/');
    return !rel.startsWith('.agents/notes/archived/') && !isSupersededChangeFile(rel, root);
  });
  const res = documentHits(query, activeFiles, root, 'project-current-direct');
  res.hits.sort((a, b) => rankState(a.identity?.state) - rankState(b.identity?.state));
  return res;
}
export function historicalDocumentHits(query, root) {
  const migration = path.join(root, '.agent-workbench/coexistence/migration.json');
  const mapped = fs.existsSync(migration) ? JSON.parse(fs.readFileSync(migration, 'utf8')).fileMapping
    .filter(item => (item.to.startsWith('.trellis/research/') || item.to.startsWith('.trellis/tasks/')) && /\.mdx?$/i.test(item.to)).map(item => path.join(root, item.to)) : [];
  const files = [...new Set([...mapped, ...markdownFiles(path.join(root, '.trellis/research/archive')), ...markdownFiles(path.join(root, 'docs/comet/archive')), ...markdownFiles(path.join(root, 'docs/handoffs/archive'))])];
  return documentHits(query, files, root, 'project-history-direct');
}
function documentHits(query, files, root, retrieval) {
  const terms = query.toLowerCase().split(/\s+/u).filter(Boolean);
  const hits = [];
  for (const file of files) {
    const source = path.relative(root, file).replaceAll('\\', '/');
    const text = fs.readFileSync(file, 'utf8');
    const haystack = (source + '\n' + text).toLowerCase();
    if (!terms.every(term => haystack.includes(term))) continue;
    const index = Math.max(0, text.toLowerCase().indexOf(terms[0]));
    hits.push({ sourceKind: 'doc', path: source, line: text.slice(0, index).split('\n').length,
      title: text.match(/^#\s+(.+)$/m)?.[1]?.slice(0, 140), excerpt: text.slice(Math.max(0, index - 120), index + 500),
      retrieval, identity: retrieval === 'project-history-direct' ? { kind: 'legacy-record', state: 'historical' } : sourceIdentity(source) });
  }
  if (hits.length === 0 && query.trim()) {
    const tokens = [];
    const clean = query.replace(/[^\p{Script=Han}\w]/gu, ' ');
    for (const part of clean.split(/\s+/).filter(Boolean)) {
      if (/[\u4e00-\u9fa5]/.test(part)) {
        for (let i = 0; i <= part.length - 2; i += 2) {
          tokens.push(part.slice(i, i + 2).toLowerCase());
        }
        if (part.length % 2 !== 0 && part.length > 2) {
          tokens.push(part.slice(-2).toLowerCase());
        }
      } else if (part.length >= 2) {
        tokens.push(part.toLowerCase());
      }
    }
    const tokenSet = [...new Set(tokens)];
    if (tokenSet.length > 0) {
      const scored = [];
      for (const file of files) {
        const source = path.relative(root, file).replaceAll('\\', '/');
        const text = fs.readFileSync(file, 'utf8');
        const haystack = (source + '\n' + text).toLowerCase();
        let matchCount = 0;
        let matchedTok = null;
        for (const tok of tokenSet) {
          if (haystack.includes(tok)) {
            matchCount++;
            if (!matchedTok) matchedTok = tok;
          }
        }
        if (matchCount > 0) {
          const index = matchedTok ? Math.max(0, text.toLowerCase().indexOf(matchedTok)) : 0;
          scored.push({
            hit: {
              sourceKind: 'doc',
              path: source,
              line: text.slice(0, index).split('\n').length,
              title: text.match(/^#\s+(.+)$/m)?.[1]?.slice(0, 140),
              excerpt: text.slice(Math.max(0, index - 120), index + 500),
              retrieval,
              identity: retrieval === 'project-history-direct' ? { kind: 'legacy-record', state: 'historical' } : sourceIdentity(source),
            },
            score: matchCount,
          });
        }
      }
      scored.sort((a, b) => b.score - a.score);
      hits.push(...scored.map(s => s.hit));
    }
  }
  return { hits, searched: files.length };
}
export function recall(query, { root = projectRoot, history = false } = {}) {
  if (!query.trim()) throw new Error('检索主题不能为空。');
  const result = runNode(packageBin('mini-trellis', 'mini-trellis'), ['mem', 'recall', query, '--cwd', root, '--limit', '12', '--max-chars', '8000', '--json'], { root });
  if (result.status !== 0) throw new Error(result.stderr || result.stdout);
  const original = JSON.parse(result.stdout);
  const migrationFile = path.join(root, '.agent-workbench/coexistence/migration.json');
  const migrated = fs.existsSync(migrationFile) ? new Set(JSON.parse(fs.readFileSync(migrationFile, 'utf8')).fileMapping.map(item => item.to)) : new Set();
  const hits = (original.hits ?? []).map(hit => ({ ...hit, title: hit.title?.length > 140 ? hit.title.slice(0, 140) + '…' : hit.title,
    identity: migrated.has(hit.path) ? { kind: 'legacy-record', state: 'historical' } : sourceIdentity(hit.path, hit.sourceKind),
  }));
  // A large migrated archive can consume mini-trellis's fixed discovery cap.
  // Read the current project inventory directly; never conceal partial history.
  const fallback = (original.warnings ?? []).some(item => item.code === 'doc-search-incomplete') ? currentDocumentHits(query, root) : null;
  if (fallback) hits.push(...fallback.hits);
  const historical = history ? historicalDocumentHits(query, root) : null;
  if (historical) hits.push(...historical.hits);
  const terms = query.toLowerCase().split(/\s+/u).filter(Boolean);
  for (const file of markdownFiles(path.join(root, '.agents/notes'))) {
    const source = path.relative(root, file).replaceAll('\\', '/');
    const identity = sourceIdentity(source);
    if (!history && identity.state === 'archived') continue;
    const text = fs.readFileSync(file, 'utf8');
    if (!terms.every(term => (source + '\n' + text).toLowerCase().includes(term))) continue;
    const index = Math.max(0, text.toLowerCase().indexOf(terms[0]));
    hits.push({ sourceKind: 'doc', path: source, line: text.slice(0, index).split('\n').length,
      excerpt: text.slice(Math.max(0, index - 120), index + 500), identity });
  }
  const rank = hit => ['current', 'published', 'implemented'].includes(hit.identity.state) ? 0 : hit.identity.state === 'historical' || hit.identity.state === 'archived' ? 2 : 1;
  const unique = new Map(hits.map(hit => [hit.path ?? hit.ref ?? hit.sessionId, hit]));
  return { schema: 'skills.context-recall.v1', query, incomplete: original.incomplete ?? false, warnings: original.warnings ?? [],
    ...(fallback ? { currentDocumentFallback: { searched: fallback.searched, reason: 'mini-trellis document discovery limit' } } : {}),
    ...(historical ? { historicalSupplement: { searched: historical.searched } } : {}),
    hits: [...unique.values()].sort((a, b) => rank(a) - rank(b)).slice(0, 12),
    rule: '只读来源；历史、提案、否决和会话均不自动成为现行契约。当前任务进度另读 Comet。' };
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2); const history = args.includes('--history');
  console.log(JSON.stringify(recall(args.filter(arg => arg !== '--history').join(' '), { history }), null, 2));
}
