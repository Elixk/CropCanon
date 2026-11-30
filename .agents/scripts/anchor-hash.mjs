import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { projectRoot } from './workflow-context.mjs';

const JS_EXTS = new Set(['.js', '.mjs', '.cjs', '.ts', '.tsx', '.jsx']);
const PY_EXTS = new Set(['.py']);

export function normalizeBody(body) {
  if (typeof body !== 'string') return '';
  return body
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map(line => line.trimEnd())
    .join('\n');
}

export function computeHash(normalizedBody) {
  return crypto.createHash('sha256').update(normalizedBody, 'utf8').digest('hex').slice(0, 12);
}

export function getSymbolRegex(symbolName) {
  return new RegExp(
    '(?:' +
      '(?:export\\s+)?(?:default\\s+)?(?:async\\s+)?function\\s*\\*?\\s*' + symbolName + '\\b|' +
      '(?:export\\s+)?(?:default\\s+)?class\\s+' + symbolName + '\\b|' +
      '(?:export\\s+)?(?:const|let|var)\\s+' + symbolName + '\\b|' +
      '(?:def|class)\\s+' + symbolName + '\\b|' +
      '\\bexport\\s*\\{[^}]*\\b' + symbolName + '\\b[^}]*\\}|' +
      '(?:^|\\s+)' + symbolName + '\\s*(?:\\([^)]*\\)\\s*\\{|=\\s*(?:async\\s+)?(?:function|\\([^)]*\\)\\s*=>)|:\\s*(?:async\\s+)?(?:function|\\([^)]*\\)\\s*=>))' +
    ')',
    'm'
  );
}

const REGEX_PUNCT = new Set([
  '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '+', '-', '*', '%', '<', '>', '~', '^',
]);

const REGEX_KEYWORDS = new Set([
  'return', 'typeof', 'instanceof', 'in', 'of', 'new', 'delete', 'void',
  'throw', 'case', 'do', 'else', 'yield', 'await',
]);

export function extractJsSymbolBody(code, startIndex) {
  let i = startIndex;
  const len = code.length;

  let firstBraceIndex = -1;
  while (i < len) {
    const ch = code[i];
    if (ch === '/' && code[i + 1] === '/') {
      i += 2;
      while (i < len && code[i] !== '\n') i++;
      continue;
    }
    if (ch === '/' && code[i + 1] === '*') {
      i += 2;
      while (i < len && !(code[i] === '*' && code[i + 1] === '/')) i++;
      if (i < len) i += 2;
      continue;
    }
    if (ch === "'" || ch === '"') {
      const q = ch;
      i++;
      while (i < len && code[i] !== q) {
        if (code[i] === '\\') i++;
        i++;
      }
      if (i < len) i++;
      continue;
    }
    if (ch === '`') {
      i++;
      while (i < len && code[i] !== '`') {
        if (code[i] === '\\') i++;
        i++;
      }
      if (i < len) i++;
      continue;
    }
    if (ch === '{') {
      firstBraceIndex = i;
      break;
    }
    if (ch === ';') {
      return { body: code.slice(startIndex, i + 1), startIndex, endIndex: i + 1 };
    }
    i++;
  }

  if (firstBraceIndex === -1) return null;

  let depth = 0;
  i = firstBraceIndex;
  const stack = [];
  let prevToken = null;

  while (i < len) {
    const ch = code[i];

    if (stack.length > 0 && stack[stack.length - 1].type === 'template') {
      if (ch === '\\') {
        i += 2;
        continue;
      }
      if (ch === '`') {
        stack.pop();
        i++;
        prevToken = '`';
        continue;
      }
      if (ch === '$' && code[i + 1] === '{') {
        stack.push({ type: 'template_expr', braceDepth: 0 });
        i += 2;
        prevToken = '{';
        continue;
      }
      i++;
      continue;
    }

    if (ch === ' ' || ch === '\t' || ch === '\r' || ch === '\n') {
      i++;
      continue;
    }

    if (ch === '/' && code[i + 1] === '/') {
      i += 2;
      while (i < len && code[i] !== '\n') i++;
      continue;
    }
    if (ch === '/' && code[i + 1] === '*') {
      i += 2;
      while (i < len && !(code[i] === '*' && code[i + 1] === '/')) i++;
      if (i < len) i += 2;
      continue;
    }
    if (ch === "'" || ch === '"') {
      const q = ch;
      i++;
      while (i < len && code[i] !== q) {
        if (code[i] === '\\') i++;
        i++;
      }
      if (i < len) i++;
      prevToken = 'string';
      continue;
    }
    if (ch === '`') {
      stack.push({ type: 'template' });
      i++;
      continue;
    }

    if (ch === '{') {
      if (stack.length > 0 && stack[stack.length - 1].type === 'template_expr') {
        stack[stack.length - 1].braceDepth++;
      } else {
        depth++;
      }
      prevToken = '{';
      i++;
      continue;
    }

    if (ch === '}') {
      if (stack.length > 0 && stack[stack.length - 1].type === 'template_expr') {
        if (stack[stack.length - 1].braceDepth === 0) {
          stack.pop();
          i++;
          continue;
        } else {
          stack[stack.length - 1].braceDepth--;
          i++;
          continue;
        }
      } else {
        depth--;
        if (depth === 0) {
          const endIndex = i + 1;
          return { body: code.slice(startIndex, endIndex), startIndex, endIndex };
        }
      }
      prevToken = '}';
      i++;
      continue;
    }

    if (ch === '/') {
      const isRegex = prevToken === null || REGEX_PUNCT.has(prevToken) || REGEX_KEYWORDS.has(prevToken);
      if (isRegex) {
        i++; // skip opening '/'
        let inCharClass = false;
        while (i < len) {
          const rc = code[i];
          if (rc === '\\') {
            i += 2;
            continue;
          }
          if (rc === '\n') break;
          if (rc === '[') {
            inCharClass = true;
            i++;
            continue;
          }
          if (rc === ']' && inCharClass) {
            inCharClass = false;
            i++;
            continue;
          }
          if (rc === '/' && !inCharClass) {
            i++; // skip closing '/'
            while (i < len && /[a-z]/i.test(code[i])) i++; // skip flags
            break;
          }
          i++;
        }
        prevToken = 'regex';
        continue;
      } else {
        prevToken = '/';
        i++;
        continue;
      }
    }

    if (/[a-zA-Z0-9_$]/.test(ch)) {
      const wStart = i;
      while (i < len && /[a-zA-Z0-9_$]/.test(code[i])) i++;
      prevToken = code.slice(wStart, i);
      continue;
    }

    prevToken = ch;
    i++;
  }

  return null;
}

export function extractPySymbolBody(code, startIndex) {
  const before = code.slice(0, startIndex);
  const lineStart = before.lastIndexOf('\n') + 1;
  const initialLine = code.slice(lineStart).split('\n')[0];
  const baseIndentMatch = initialLine.match(/^[ \t]*/);
  const baseIndent = baseIndentMatch ? baseIndentMatch[0].length : 0;

  const lines = code.slice(lineStart).split('\n');
  let lineOffset = lineStart;
  let lastBodyEnd = lineStart + lines[0].length;
  let colonFound = false;

  for (let idx = 0; idx < lines.length; idx++) {
    const line = lines[idx];
    const currentLineEnd = lineOffset + line.length;

    if (!colonFound) {
      if (line.includes(':')) {
        colonFound = true;
      }
      lastBodyEnd = currentLineEnd;
      lineOffset = currentLineEnd + 1;
      continue;
    }

    if (!line.trim()) {
      lineOffset = currentLineEnd + 1;
      continue;
    }

    const currentIndent = line.match(/^[ \t]*/)[0].length;
    if (currentIndent > baseIndent) {
      lastBodyEnd = currentLineEnd;
    } else {
      break;
    }
    lineOffset = currentLineEnd + 1;
  }

  return {
    body: code.slice(startIndex, lastBodyEnd),
    startIndex,
    endIndex: lastBodyEnd,
  };
}

export function extractSymbolBody(code, filePath, symbolName) {
  const ext = path.extname(filePath).toLowerCase();
  const isJs = JS_EXTS.has(ext);
  const isPy = PY_EXTS.has(ext);

  if (!isJs && !isPy) {
    return { supported: false };
  }

  const regex = getSymbolRegex(symbolName);
  const match = regex.exec(code);
  if (!match) return { supported: true, notFound: true };

  let startIndex = match.index;
  if (/^\s+/.test(match[0])) {
    const lead = match[0].match(/^\s+/)[0];
    startIndex += lead.length;
  }

  const extracted = isJs
    ? extractJsSymbolBody(code, startIndex)
    : extractPySymbolBody(code, startIndex);

  if (!extracted) {
    return { supported: true, extractFailed: true };
  }

  const startLine = code.slice(0, extracted.startIndex).split('\n').length;
  const endLine = code.slice(0, extracted.endIndex).split('\n').length;

  return {
    supported: true,
    body: extracted.body,
    startIndex: extracted.startIndex,
    endIndex: extracted.endIndex,
    lineRange: [startLine, endLine],
  };
}

export function inspectAnchorHash(code, filePath, symbolName, expectedHash) {
  const extracted = extractSymbolBody(code, filePath, symbolName);
  if (!extracted.supported) {
    return { supported: false, status: 'hash-unsupported' };
  }
  if (extracted.notFound) {
    return { supported: true, status: 'symbol-not-found' };
  }
  if (extracted.extractFailed) {
    return { supported: true, status: 'extract-failed' };
  }

  const normalized = normalizeBody(extracted.body);
  const actualHash = computeHash(normalized);

  if (!expectedHash) {
    return {
      supported: true,
      status: 'unhashed',
      actualHash,
      lineRange: extracted.lineRange,
    };
  }

  if (actualHash === expectedHash) {
    return {
      supported: true,
      status: 'match',
      actualHash,
      expectedHash,
      lineRange: extracted.lineRange,
    };
  }

  return {
    supported: true,
    status: 'stale',
    actualHash,
    expectedHash,
    lineRange: extracted.lineRange,
  };
}

function findMarkdownFiles(dir) {
  if (!fs.existsSync(dir)) return [];
  const entries = fs.readdirSync(dir, { withFileTypes: true });
  const files = [];
  for (const ent of entries) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      files.push(...findMarkdownFiles(full));
    } else if (ent.isFile() && ent.name.endsWith('.md')) {
      files.push(full);
    }
  }
  return files;
}

export function refreshAnchors(target, root = projectRoot) {
  let noteFiles = [];
  if (target === '--all' || (Array.isArray(target) && target.includes('--all'))) {
    const noteRoots = [
      path.join(root, '.agents/notes'),
      path.join(root, '.trellis/spec'),
      path.join(root, 'docs/comet/specs'),
    ];
    noteFiles = noteRoots.flatMap(findMarkdownFiles);
  } else {
    const targets = Array.isArray(target) ? target : [target];
    for (const t of targets) {
      if (!t || t.startsWith('--')) continue;
      const full = path.resolve(root, t);
      if (fs.existsSync(full)) {
        if (fs.statSync(full).isDirectory()) {
          noteFiles.push(...findMarkdownFiles(full));
        } else {
          noteFiles.push(full);
        }
      }
    }
  }

  const updates = [];
  const anchorLineRegex = /^([ \t]*(?:[*_]{0,2}|[-*>]|\/\/)?\s*Code-Anchor:\s*)([^\s#@]+)#([a-zA-Z0-9_$]+)(?:@[a-fA-F0-9]{12})?(.*)$/gm;

  for (const noteFile of noteFiles) {
    const relNote = path.relative(root, noteFile).replaceAll('\\', '/');
    let text = fs.readFileSync(noteFile, 'utf8');
    let fileModified = false;

    text = text.replace(anchorLineRegex, (match, prefix, targetRel, symbolName, suffix) => {
      const targetPath = path.resolve(root, targetRel.replace(/\\/g, '/'));
      if (!fs.existsSync(targetPath)) return match;
      const code = fs.readFileSync(targetPath, 'utf8');
      const inspected = inspectAnchorHash(code, targetPath, symbolName, null);

      if (inspected.supported && inspected.actualHash) {
        const oldHashMatch = match.match(/@([a-fA-F0-9]{12})/);
        const oldHash = oldHashMatch ? oldHashMatch[1] : null;
        if (oldHash !== inspected.actualHash) {
          updates.push({
            file: relNote,
            target: targetRel,
            symbol: symbolName,
            oldHash,
            newHash: inspected.actualHash,
            lineRange: inspected.lineRange,
          });
          fileModified = true;
          return `${prefix}${targetRel}#${symbolName}@${inspected.actualHash}${suffix}`;
        }
      }
      return match;
    });

    if (fileModified) {
      fs.writeFileSync(noteFile, text, 'utf8');
    }
  }

  return {
    success: true,
    count: updates.length,
    updates,
  };
}
