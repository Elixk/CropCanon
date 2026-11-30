// Modified from project-docs-d1127 (MIT, Copyright (c) 2026 mq-yuan) for Threel - 2026-11-27
// Note: 融合 project-docs 文档收敛与结构卫生检查 见 .agents/notes/implemented/process/2026-11-27-project-docs-integration.md
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot, readThreelConfig } from './workflow-context.mjs';

const VALID_MODES = new Set(['warn', 'error', 'off']);
const NAMED_DOC_TYPES = new Set([
  'index',
  'status',
  'contract',
  'guide',
  'record',
  'finding',
  'archive',
  'archive_index',
]);
const SKIP_DIRS = new Set([
  '.git',
  'node_modules',
  '.threel-backup',
  '.agent-workbench',
  'licenses',
]);
const ENTRY_FILENAMES = new Set(['AGENTS.md', 'CLAUDE.md', 'CLAUDE.local.md']);
const DOCS_SUBDIR_TYPES = {
  contracts: 'contract',
  guides: 'guide',
  records: 'record',
  findings: 'finding',
  archive: 'archive',
};
const INDEX_BASENAMES = new Set(['index.md', 'readme.md']);
const ENTRY_TYPES = new Set(['entry', 'index', 'status']);

const FRONTMATTER_KEY_RE = /^[A-Za-z_][\w.-]*[ \t]*:(?:[ \t]|$)/;
const FENCE_OPEN_RE = /^[ \t>]*(`{3,}|~{3,})(.*)$/;
const FENCE_CLOSE_RE = /^[ \t>]*(`{3,}|~{3,})[ \t]*$/;
const INLINE_TOKEN_RE = /<!--|`+/g;
const DATE_RE = /(?<!\d)(20\d{2}-\d{2}-\d{2})(?!\d)/g;
const LIST_MARKER_RE = /^\s*(?:[-*+]|\d{1,9}[.)])\s+/;
const WORD_RE = /[\p{L}\p{N}_]/u;
const SCHEME_RE = /^[A-Za-z][A-Za-z0-9+.-]*:/;
const ESCAPE_RE = /\\([!-/:-@\[-`{-~])/g;

const TITLE_PART = '(?:[ \\t]+(?:"[^"]*"|\'[^\']*\'|\\([^()]*\\)))?';
const LABEL_PART = '\\[((?:[^\\[\\]]|\\[[^\\[\\]]*\\])*)\\]';
const INLINE_LINK_RE = new RegExp(
  `${LABEL_PART}\\(\\s*(<[^<>]*>|(?:[^()\\s]|\\([^()\\s]*\\))+)${TITLE_PART}\\s*\\)`,
  'g',
);
const REF_DEF_RE = new RegExp(
  `^ {0,3}\\[([^\\]^][^\\]]*)\\]:[ \\t]*(<[^<>]*>|\\S+)${TITLE_PART}[ \\t]*$`,
);
const REF_USE_RE = new RegExp(`${LABEL_PART}\\[([^\\[\\]]*)\\]`, 'g');
const HREF_RE = /<a\s[^>]*?\bhref\s*=\s*(?:"([^"]*)"|'([^']*)')/gi;

function toPosix(relPath) {
  return relPath.replace(/\\/g, '/');
}

export function normalizeGlob(pattern) {
  return pattern.trim().replace(/^\.\//, '').replace(/^\/+|\/+$/g, '');
}

/**
 * Match a root-relative POSIX path against a glob pattern (`*`, `?`, `**`).
 * @param {string} relPath
 * @param {string} pattern
 * @returns {boolean}
 */
export function globMatch(relPath, pattern) {
  const pat = normalizeGlob(pattern);
  const rel = toPosix(relPath);
  let regex = '';
  let i = 0;
  while (i < pat.length) {
    if (pat.startsWith('**/', i)) {
      regex += '(?:.*/)?';
      i += 3;
    } else if (pat.startsWith('/**', i) && i + 3 === pat.length) {
      regex += '(?:/.*)?';
      i += 3;
    } else if (pat.startsWith('**', i)) {
      regex += '.*';
      i += 2;
    } else if (pat[i] === '*') {
      regex += '[^/]*';
      i += 1;
    } else if (pat[i] === '?') {
      regex += '[^/]';
      i += 1;
    } else {
      regex += pat[i].replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      i += 1;
    }
  }
  return new RegExp(`^${regex}$`).test(rel);
}

function stripTomlComment(line) {
  let inDouble = false;
  let inSingle = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (inDouble) {
      if (ch === '\\') i += 1;
      else if (ch === '"') inDouble = false;
    } else if (inSingle) {
      if (ch === '\'') inSingle = false;
    } else if (ch === '"') {
      inDouble = true;
    } else if (ch === '\'') {
      inSingle = true;
    } else if (ch === '#') {
      return line.slice(0, i);
    }
  }
  return line;
}

function hasUnclosedArray(expr) {
  let inDouble = false;
  let inSingle = false;
  let depth = 0;
  for (let i = 0; i < expr.length; i++) {
    const ch = expr[i];
    if (inDouble) {
      if (ch === '\\') i += 1;
      else if (ch === '"') inDouble = false;
    } else if (inSingle) {
      if (ch === '\'') inSingle = false;
    } else if (ch === '"') {
      inDouble = true;
    } else if (ch === '\'') {
      inSingle = true;
    } else if (ch === '[') {
      depth += 1;
    } else if (ch === ']') {
      depth -= 1;
    }
  }
  return depth > 0;
}

function parseTomlValue(rawValue) {
  const val = rawValue.trim();
  if (/^\d+$/.test(val)) return Number.parseInt(val, 10);
  if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith('\'') && val.endsWith('\''))) {
    if (val.startsWith('"')) {
      return val.slice(1, -1).replace(/\\(["\\ntr])/g, (_, esc) => {
        if (esc === 'n') return '\n';
        if (esc === 't') return '\t';
        if (esc === 'r') return '\r';
        return esc;
      });
    }
    return val.slice(1, -1);
  }
  if (val.startsWith('[') && val.endsWith(']')) {
    const inner = val.slice(1, -1).trim();
    if (!inner) return [];
    const items = [];
    let cur = '';
    let inDouble = false;
    let inSingle = false;
    for (let i = 0; i < inner.length; i++) {
      const ch = inner[i];
      if (inDouble) {
        cur += ch;
        if (ch === '\\' && i + 1 < inner.length) {
          cur += inner[i + 1];
          i += 1;
        } else if (ch === '"') {
          inDouble = false;
        }
      } else if (inSingle) {
        cur += ch;
        if (ch === '\'') inSingle = false;
      } else if (ch === '"') {
        inDouble = true;
        cur += ch;
      } else if (ch === '\'') {
        inSingle = true;
        cur += ch;
      } else if (ch === ',') {
        if (cur.trim()) items.push(parseTomlValue(cur));
        cur = '';
      } else {
        cur += ch;
      }
    }
    if (cur.trim()) items.push(parseTomlValue(cur));
    return items.filter(v => typeof v === 'string');
  }
  return null;
}

/**
 * Parse a minimal `.project-docs.toml` configuration without external TOML dependencies.
 * @param {string} tomlText
 * @returns {{ statusMaxLines?: number, exclude?: string[], paths?: Record<string, string[]> }}
 */
export function parseSimpleProjectDocsToml(tomlText) {
  const result = {};
  const lines = tomlText.replace(/^\uFEFF/, '').split(/\r?\n/);
  let section = '';
  let idx = 0;

  while (idx < lines.length) {
    const cleaned = stripTomlComment(lines[idx]).trim();
    idx += 1;
    if (!cleaned) continue;

    if (cleaned.startsWith('[') && cleaned.endsWith(']')) {
      section = cleaned.slice(1, -1).trim();
      continue;
    }

    const eqIdx = cleaned.indexOf('=');
    if (eqIdx === -1) continue;

    const key = cleaned.slice(0, eqIdx).trim();
    let valPart = cleaned.slice(eqIdx + 1).trim();
    while (hasUnclosedArray(valPart) && idx < lines.length) {
      const nextClean = stripTomlComment(lines[idx]).trim();
      idx += 1;
      if (nextClean) valPart += ` ${nextClean}`;
    }

    const parsed = parseTomlValue(valPart);
    if (parsed === null) continue;

    if (section === '' || section === 'tool.project-docs') {
      if (key === 'status_max_lines' && Number.isInteger(parsed) && parsed >= 1) {
        result.statusMaxLines = parsed;
      } else if (key === 'exclude' && Array.isArray(parsed)) {
        result.exclude = parsed;
      }
    } else if (section === 'paths' || section === 'tool.project-docs.paths') {
      if (NAMED_DOC_TYPES.has(key)) {
        const globs = typeof parsed === 'string' ? [parsed] : Array.isArray(parsed) ? parsed : null;
        if (globs) {
          if (!result.paths) result.paths = {};
          result.paths[key] = globs;
        }
      }
    }
  }
  return result;
}

function normalizeDocPaths(rawPaths) {
  const out = {};
  if (!rawPaths || typeof rawPaths !== 'object') return out;
  for (const [key, val] of Object.entries(rawPaths)) {
    if (!NAMED_DOC_TYPES.has(key)) continue;
    if (typeof val === 'string') out[key] = [val];
    else if (Array.isArray(val)) out[key] = val.filter(x => typeof x === 'string');
  }
  return out;
}

/**
 * Load effective docs hygiene configuration from `.threel/config.json` and `.project-docs.toml`.
 * @param {string} root
 * @param {{ mode?: string }} [options]
 */
export function loadDocsHygieneConfig(root = projectRoot, options = {}) {
  const threelCfg = readThreelConfig(root);
  const mode = options.mode && VALID_MODES.has(options.mode)
    ? options.mode
    : (threelCfg.docsHygiene && VALID_MODES.has(threelCfg.docsHygiene) ? threelCfg.docsHygiene : 'warn');

  const base = threelCfg.docsHygieneConfig && typeof threelCfg.docsHygieneConfig === 'object'
    ? threelCfg.docsHygieneConfig
    : {};
  let statusMaxLines = Number.isInteger(base.statusMaxLines) && base.statusMaxLines >= 1 ? base.statusMaxLines : 60;
  let exclude = Array.isArray(base.exclude) ? base.exclude.filter(x => typeof x === 'string') : [];
  let paths = normalizeDocPaths(base.paths);
  let explicitToml = false;

  const tomlFile = path.join(root, '.project-docs.toml');
  if (fs.existsSync(tomlFile)) {
    explicitToml = true;
    try {
      const tomlParsed = parseSimpleProjectDocsToml(fs.readFileSync(tomlFile, 'utf8'));
      if (Number.isInteger(tomlParsed.statusMaxLines)) statusMaxLines = tomlParsed.statusMaxLines;
      if (Array.isArray(tomlParsed.exclude)) exclude = tomlParsed.exclude;
      if (tomlParsed.paths) paths = { ...paths, ...tomlParsed.paths };
    } catch (err) {
      console.warn(`WARNING: [docs-hygiene] .project-docs.toml 解析失败，使用默认配置: ${err.message}`);
    }
  }

  return { mode, statusMaxLines, exclude, paths, explicitToml };
}

function isEntryPath(rel) {
  if (rel === '.claude/CLAUDE.md') return true;
  if (rel.includes('/')) return false;
  const upper = rel.toUpperCase();
  return ENTRY_FILENAMES.has(rel) || (upper.startsWith('README') && upper.endsWith('.MD'));
}

function conventionType(rel) {
  if (isEntryPath(rel)) return 'entry';
  const lower = rel.toLowerCase();
  if (lower === 'docs/index.md' || lower === 'docs/readme.md') return 'index';
  if (lower === 'docs/status.md') return 'status';
  const parts = rel.split('/');
  if (parts.length > 2 && parts[0] === 'docs' && DOCS_SUBDIR_TYPES[parts[1]]) {
    return DOCS_SUBDIR_TYPES[parts[1]];
  }
  if (parts.length > 3 && parts[0] === 'docs' && parts[1] === 'comet' && parts[2] === 'archive') {
    return 'archive';
  }
  return 'other';
}

/**
 * Assign a project-docs role (`entry`, `index`, `status`, `archive`, `finding`, etc.) to a relative path.
 * @param {string} relPath
 * @param {{ paths?: Record<string, string[]> }} config
 * @returns {string}
 */
export function classifyDoc(relPath, config = {}) {
  const rel = toPosix(relPath);
  let found = null;
  if (config.paths) {
    for (const [type, globs] of Object.entries(config.paths)) {
      if (globs.some(g => globMatch(rel, g))) {
        found = type;
        break;
      }
    }
  }
  if (found === null) found = conventionType(rel);
  const baseLower = path.posix.basename(rel).toLowerCase();
  if (INDEX_BASENAMES.has(baseLower)) {
    if (found === 'archive') return 'archive_index';
    if (found === 'finding') return 'other';
  }
  return found;
}

function frontmatterEnd(lines) {
  if (!lines.length || lines[0].trimEnd() !== '---') return 0;
  let end = -1;
  for (let i = 1; i < lines.length; i++) {
    const trimmed = lines[i].trimEnd();
    if (trimmed === '---' || trimmed === '...') {
      end = i;
      break;
    }
  }
  if (end === -1) return 0;
  const hasKey = lines.slice(1, end).some(raw => FRONTMATTER_KEY_RE.test(raw));
  return hasKey ? end + 1 : 0;
}

function blankInline(line, inComment) {
  const chars = Array.from(line);
  let pos = 0;
  let commentState = inComment;

  while (true) {
    if (commentState) {
      const end = line.indexOf('-->', pos);
      const stop = end === -1 ? line.length : end + 3;
      for (let i = pos; i < stop; i++) chars[i] = ' ';
      if (end === -1) return { text: chars.join(''), inComment: true };
      pos = stop;
      commentState = false;
    }
    INLINE_TOKEN_RE.lastIndex = pos;
    const token = INLINE_TOKEN_RE.exec(line);
    if (!token) return { text: chars.join(''), inComment: false };

    if (token[0] === '<!--') {
      for (let i = token.index; i < token.index + 4; i++) chars[i] = ' ';
      pos = token.index + 4;
      commentState = true;
      continue;
    }

    const width = token[0].length;
    let closing = null;
    const closeRe = /`+/g;
    closeRe.lastIndex = token.index + width;
    let m;
    while ((m = closeRe.exec(line)) !== null) {
      if (m[0].length === width) {
        closing = m;
        break;
      }
    }
    if (!closing) {
      pos = token.index + width;
    } else {
      const endStop = closing.index + closing[0].length;
      for (let i = token.index; i < endStop; i++) chars[i] = ' ';
      pos = endStop;
    }
  }
}

function labelKey(label) {
  return label.trim().replace(/\s+/g, ' ').toLowerCase();
}

function extractLinks(body) {
  const prose = body.filter(item => item.text !== null);
  const defs = new Map();
  const links = [];

  for (const { line, text } of prose) {
    const refDef = REF_DEF_RE.exec(text);
    if (refDef) {
      const key = labelKey(refDef[1]);
      if (!defs.has(key)) defs.set(key, refDef[2]);
      links.push({ line, kind: 'ref_def', target: refDef[2], start: 0, end: refDef[0].length });
      continue;
    }
    INLINE_LINK_RE.lastIndex = 0;
    let m;
    while ((m = INLINE_LINK_RE.exec(text)) !== null) {
      links.push({ line, kind: 'inline', target: m[2], start: m.index, end: m.index + m[0].length });
    }
    HREF_RE.lastIndex = 0;
    while ((m = HREF_RE.exec(text)) !== null) {
      const href = m[1] ?? m[2] ?? '';
      links.push({ line, kind: 'html', target: href, start: m.index, end: m.index + m[0].length });
    }
  }

  for (const { line, text } of prose) {
    if (REF_DEF_RE.test(text)) continue;
    REF_USE_RE.lastIndex = 0;
    let m;
    while ((m = REF_USE_RE.exec(text)) !== null) {
      const key = labelKey(m[2] || m[1]);
      if (defs.has(key)) {
        links.push({ line, kind: 'ref_use', target: defs.get(key), start: m.index, end: m.index + m[0].length });
      }
    }
  }

  links.sort((a, b) => a.line - b.line || a.start - b.start);
  return links;
}

function parseMarkdownBody(rawText) {
  const lines = rawText.replace(/^\uFEFF/, '').split(/\r?\n/);
  const bodyStart = frontmatterEnd(lines);
  const body = [];
  let fence = null;
  let inComment = false;

  for (let i = bodyStart; i < lines.length; i++) {
    const raw = lines[i];
    if (fence) {
      const close = FENCE_CLOSE_RE.exec(raw);
      if (close && close[1][0] === fence.char && close[1].length >= fence.len) {
        fence = null;
      }
      body.push({ line: i + 1, raw, text: null });
      continue;
    }
    const open = inComment ? null : FENCE_OPEN_RE.exec(raw);
    if (open && !(open[1][0] === '`' && open[2].includes('`'))) {
      fence = { char: open[1][0], len: open[1].length };
      body.push({ line: i + 1, raw, text: null });
      continue;
    }
    const blanked = blankInline(raw, inComment);
    inComment = blanked.inComment;
    body.push({ line: i + 1, raw, text: blanked.text });
  }

  return { bodyStart, bodyStartLine: bodyStart + 1, lines, body, links: extractLinks(body) };
}

function resolveLocalLink(sourceRel, rawTarget) {
  let target = rawTarget.trim();
  if (target.startsWith('<') && target.endsWith('>')) target = target.slice(1, -1).trim();
  const basePart = target.split('#', 1)[0].split('?', 1)[0].replace(ESCAPE_RE, '$1');
  let decoded = basePart;
  try {
    decoded = decodeURIComponent(basePart);
  } catch {
    decoded = basePart;
  }
  if (!decoded || SCHEME_RE.test(decoded) || /^[\/~\\]/.test(decoded)) return null;
  const joined = path.posix.normalize(path.posix.join(path.posix.dirname(sourceRel), decoded));
  if (joined === '..' || joined.startsWith('../') || joined.includes('\0')) return null;
  return joined;
}

function isValidRecentDate(isoText, latestUtcMs) {
  const [y, m, d] = isoText.split('-').map(n => Number.parseInt(n, 10));
  const dt = new Date(Date.UTC(y, m - 1, d));
  if (dt.getUTCFullYear() !== y || dt.getUTCMonth() !== m - 1 || dt.getUTCDate() !== d) {
    return false;
  }
  return dt.getTime() <= latestUtcMs;
}

function todayUtcLimitMs(todayOverride) {
  if (todayOverride && /^\d{4}-\d{2}-\d{2}$/.test(todayOverride)) {
    const [y, m, d] = todayOverride.split('-').map(n => Number.parseInt(n, 10));
    return Date.UTC(y, m - 1, d) + 86_400_000;
  }
  const now = new Date();
  return Date.UTC(now.getFullYear(), now.getMonth(), now.getDate()) + 86_400_000;
}

function discoverDocs(root, config) {
  const seen = new Set();
  const docs = [];
  const hasCustomPaths = Object.keys(config.paths).length > 0;

  function shouldExclude(rel) {
    return config.exclude.some(p => globMatch(rel, p));
  }

  function addFile(relPath) {
    const rel = toPosix(relPath);
    if (seen.has(rel) || shouldExclude(rel)) return;
    const full = path.join(root, rel);
    if (!fs.existsSync(full) || !fs.statSync(full).isFile()) return;
    seen.add(rel);
    try {
      const raw = fs.readFileSync(full, 'utf8');
      docs.push({ rel, docType: classifyDoc(rel, config), parsed: parseMarkdownBody(raw) });
    } catch {
      // Unreadable file skipped gracefully in hygiene check
    }
  }

  function walk(dir, relPrefix, onlyManagedTree) {
    if (!fs.existsSync(dir)) return;
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const rel = relPrefix ? `${relPrefix}/${ent.name}` : ent.name;
      if (ent.isDirectory()) {
        if (SKIP_DIRS.has(ent.name)) continue;
        if (!hasCustomPaths && onlyManagedTree && rel !== 'docs' && !rel.startsWith('docs/')) continue;
        walk(path.join(dir, ent.name), rel, onlyManagedTree);
      } else if (ent.isFile() && ent.name.toLowerCase().endsWith('.md')) {
        if (!onlyManagedTree || isEntryPath(rel) || rel.startsWith('docs/') || classifyDoc(rel, config) !== 'other') {
          addFile(rel);
        }
      }
    }
  }

  for (const name of ['AGENTS.md', 'CLAUDE.md', 'CLAUDE.local.md', '.claude/CLAUDE.md']) {
    addFile(name);
  }
  if (fs.existsSync(root)) {
    for (const ent of fs.readdirSync(root, { withFileTypes: true })) {
      if (ent.isFile() && /^README.*\.md$/i.test(ent.name)) addFile(ent.name);
    }
  }
  walk(path.join(root, 'docs'), 'docs', false);
  if (hasCustomPaths) walk(root, '', true);

  docs.sort((a, b) => a.rel.localeCompare(b.rel));
  return docs;
}

function checkArchiveLinks(doc, root, config, diags) {
  for (const link of doc.parsed.links) {
    const resolved = resolveLocalLink(doc.rel, link.target);
    if (!resolved) continue;
    const targetFull = path.join(root, resolved);
    if (fs.existsSync(targetFull) && fs.statSync(targetFull).isDirectory()) continue;
    if (classifyDoc(resolved, config) === 'archive') {
      diags.push({
        rule: 'PD001',
        path: doc.rel,
        line: link.line,
        message: `Entry document links to archived file '${link.target}'; link at most to archive index.`,
      });
    }
  }
}

function checkArchiveBanner(doc, diags) {
  const first = doc.parsed.body.find(b => b.text === null || b.text.trim().length > 0);
  if (first && first.text !== null && first.text.trimStart().startsWith('>')) return;
  diags.push({
    rule: 'PD002',
    path: doc.rel,
    line: first ? first.line : doc.parsed.bodyStartLine,
    message: "Archived file must open with a '>' historical banner line.",
  });
}

function checkStatusDoc(doc, maxLines, latestUtcMs, diags) {
  const filled = doc.parsed.body.filter(b => (b.text !== null ? b.text : b.raw).trim().length > 0);
  if (filled.length > maxLines) {
    diags.push({
      rule: 'PD003',
      path: doc.rel,
      line: filled[maxLines].line,
      message: `Status has ${filled.length} non-empty lines (limit ${maxLines}); trim or move finished items.`,
    });
  }

  let hasDate = false;
  for (const b of doc.parsed.body) {
    if (b.text === null) continue;
    DATE_RE.lastIndex = 0;
    let m;
    while ((m = DATE_RE.exec(b.text)) !== null) {
      if (isValidRecentDate(m[1], latestUtcMs)) {
        hasDate = true;
        break;
      }
    }
    if (hasDate) break;
  }
  if (!hasDate) {
    diags.push({
      rule: 'PD004',
      path: doc.rel,
      line: doc.parsed.bodyStartLine,
      message: 'Status has no valid as-of date (YYYY-MM-DD, not in the future).',
    });
  }
}

function checkFindings(docs, diags) {
  const findings = docs.filter(d => d.docType === 'finding').map(d => d.rel);
  if (!findings.length) return;
  const findingSet = new Set(findings);
  const indexes = docs.filter(d => d.docType === 'index');
  const listed = new Set();
  const bare = new Map();

  for (const idxDoc of indexes) {
    const lineTextMap = new Map(idxDoc.parsed.body.map(b => [b.line, b.text ?? '']));
    for (const link of idxDoc.parsed.links) {
      if (link.kind === 'ref_def') continue;
      const rel = resolveLocalLink(idxDoc.rel, link.target);
      if (!rel || !findingSet.has(rel)) continue;

      const lineText = lineTextMap.get(link.line) ?? '';
      const marker = LIST_MARKER_RE.exec(lineText);
      const begin = marker && marker[0].length <= link.start ? marker[0].length : 0;
      const remainder = lineText.slice(begin, link.start) + lineText.slice(link.end);
      const nextText = lineTextMap.get(link.line + 1) ?? '';
      const continued = (nextText.startsWith(' ') || nextText.startsWith('\t')) && WORD_RE.test(nextText);

      if (WORD_RE.test(remainder) || continued) {
        listed.add(rel);
      } else if (!bare.has(rel)) {
        bare.set(rel, `${idxDoc.rel}:${link.line}`);
      }
    }
  }

  for (const rel of findings) {
    if (listed.has(rel)) continue;
    const prefix = bare.has(rel)
      ? `Finding is listed at ${bare.get(rel)} without a conclusion`
      : indexes.length
        ? 'Finding is not listed in the docs index'
        : 'Finding is not listed because there is no docs index (docs/index.md)';
    diags.push({
      rule: 'PD007',
      path: rel,
      line: 1,
      message: `${prefix}; list it as '[topic](path) - one-sentence conclusion'.`,
    });
  }
}

/**
 * Run project-docs structural hygiene checks (`PD001`/`002`/`003`/`004`/`007`) across `root`.
 * @param {string} root
 * @param {{ mode?: string, today?: string }} [options]
 */
export function checkDocsHygiene(root = projectRoot, options = {}) {
  const config = loadDocsHygieneConfig(root, options);
  if (config.mode === 'off') {
    return {
      passed: true,
      mode: 'off',
      checkedFiles: 0,
      warnings: [],
      errors: [],
      diagnostics: [],
      countsByRule: {},
    };
  }

  const docs = discoverDocs(root, config);
  const diags = [];
  const latestUtcMs = todayUtcLimitMs(options.today);

  for (const doc of docs) {
    if (ENTRY_TYPES.has(doc.docType)) checkArchiveLinks(doc, root, config, diags);
    if (doc.docType === 'archive') checkArchiveBanner(doc, diags);
    if (doc.docType === 'status') checkStatusDoc(doc, config.statusMaxLines, latestUtcMs, diags);
  }
  checkFindings(docs, diags);

  diags.sort((a, b) => a.path.localeCompare(b.path) || a.line - b.line || a.rule.localeCompare(b.rule));
  const countsByRule = {};
  for (const d of diags) countsByRule[d.rule] = (countsByRule[d.rule] ?? 0) + 1;

  const isErrorMode = config.mode === 'error';
  return {
    passed: isErrorMode ? diags.length === 0 : true,
    mode: config.mode,
    checkedFiles: docs.length,
    warnings: isErrorMode ? [] : diags,
    errors: isErrorMode ? diags : [],
    diagnostics: diags,
    countsByRule,
  };
}

function resolveRealPath(targetPath) {
  try {
    return fs.realpathSync(targetPath);
  } catch {
    return path.resolve(targetPath);
  }
}

function isMainEntry() {
  if (!process.argv[1]) return false;
  const a = resolveRealPath(process.argv[1]);
  const b = resolveRealPath(fileURLToPath(import.meta.url));
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

if (isMainEntry()) {
  const args = process.argv.slice(2);
  const rootIdx = args.indexOf('--root');
  const root = rootIdx !== -1 && args[rootIdx + 1] ? path.resolve(args[rootIdx + 1]) : projectRoot;
  const modeIdx = args.indexOf('--mode');
  const mode = modeIdx !== -1 && args[modeIdx + 1] ? args[modeIdx + 1] : undefined;
  const jsonOutput = args.includes('--json');

  const result = checkDocsHygiene(root, { mode });
  if (jsonOutput) {
    console.log(JSON.stringify(result, null, 2));
  } else if (result.mode === 'off') {
    console.log('SKIP: Project docs hygiene check disabled (mode: off).');
  } else {
    if (result.warnings.length) {
      console.warn(`WARNING: [docs-hygiene] 命中文档卫生规则（模式: warn，共 ${result.warnings.length} 处）：`);
      for (const d of result.warnings) {
        console.warn(`  - ${d.path}:${d.line} [${d.rule}] ${d.message}`);
      }
    }
    if (!result.passed) {
      console.error(`FAILED: Project docs hygiene check failed (${result.errors.length} error(s)).`);
      for (const d of result.errors) {
        console.error(`  - ${d.path}:${d.line} [${d.rule}] ${d.message}`);
      }
    } else {
      console.log(`PASS: ${result.checkedFiles} project doc(s) checked (mode: ${result.mode}, ${result.warnings.length} warning(s)).`);
    }
  }
  process.exitCode = result.passed ? 0 : 1;
}
