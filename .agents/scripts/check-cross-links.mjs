import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot } from './workflow-context.mjs';

export function markdownFiles(target) {
  if (!fs.existsSync(target)) return [];
  const stat = fs.lstatSync(target);
  if (stat.isSymbolicLink()) return [];
  if (stat.isFile()) return /\.mdx?$/i.test(target) ? [target] : [];
  return fs.readdirSync(target).flatMap(name => markdownFiles(path.join(target, name)));
}
export const FOREIGN_POSIX_PREFIXES = [
  '/users/',
  '/home/',
  '/volumes/',
  '/opt/',
  '/private/',
  '/mnt/',
  '/var/',
  '/tmp/',
  '/etc/',
];

export function isForeignAbsolutePath(raw, platform = process.platform, root = projectRoot) {
  const withoutFrag = raw.split('#')[0].trim();
  if (/^file:/i.test(withoutFrag)) {
    try {
      const parsed = new URL(withoutFrag);
      const isWinPath = /^\/[a-zA-Z]:[/\\]/.test(parsed.pathname);
      if (platform === 'win32') {
        if (isWinPath) return false;
        let decodedPath = parsed.pathname;
        try { decodedPath = decodeURIComponent(parsed.pathname); } catch {}
        const normPath = decodedPath.toLowerCase();
        return FOREIGN_POSIX_PREFIXES.some(p => normPath.startsWith(p) || normPath === p.slice(0, -1));
      }
      return isWinPath;
    } catch {
      const isWinFileUrl = /^file:\/\/\/(?:[a-zA-Z]:[/\\])/i.test(withoutFrag);
      if (platform === 'win32') {
        if (isWinFileUrl) return false;
        let urlPath = withoutFrag.replace(/^file:\/\/(?:localhost)?/i, '');
        try { urlPath = decodeURIComponent(urlPath); } catch {}
        const norm = urlPath.toLowerCase();
        return FOREIGN_POSIX_PREFIXES.some(p => norm.startsWith(p) || norm === p.slice(0, -1));
      }
      return isWinFileUrl;
    }
  }

  if (platform === 'win32') {
    if (!withoutFrag.startsWith('/')) return false;
    let decoded = withoutFrag;
    try { decoded = decodeURIComponent(withoutFrag); } catch {}
    // 1. 先按仓库根解析：path.resolve(root, '.' + withoutFrag)。目标存在，就视为有效链接。
    if (root) {
      try {
        const repoTarget = path.resolve(root, '.' + decoded);
        if (fs.existsSync(repoTarget)) return false;
      } catch {}
    }
    // 2. 目标不存在时，只有路径匹配常见的系统或用户级根前缀，才判为 foreign-absolute-path 警告。
    const norm = decoded.toLowerCase();
    return FOREIGN_POSIX_PREFIXES.some(p => norm.startsWith(p) || norm === p.slice(0, -1));
  } else {
    return /^[a-zA-Z]:[/\\]/.test(withoutFrag);
  }
}

export function checkLinks(files, root = projectRoot, options = {}) {
  const platform = options.platform || process.platform;
  const errors = [];
  const warnings = [];
  let checked = 0;
  for (const file of files) {
    let text = fs.readFileSync(file, 'utf8');
    // Code samples and HTML comments do not declare document dependencies.
    text = text.replace(/^\s*(`{3,}|~{3,})[^\n]*\n[\s\S]*?^\s*\1\s*$/gm, match => match.replace(/[^\n]/g, ' '));
    text = text.replace(/<!--[\s\S]*?-->/g, match => match.replace(/[^\n]/g, ' '));
    const links = [...text.matchAll(/!?\[[^\]\n]*\]\((<[^>]+>|[^\s)]+)(?:\s+["'][^\n]*?["'])?\)/g),
      ...text.matchAll(/^ {0,3}\[[^\]\n]+\]:[ \t]*(<[^>]+>|\S+)/gm)];
    for (const match of links) {
      const raw = match[1].replace(/^<|>$/g, '');
      if (/^(?:https?:|mailto:|data:|#)/i.test(raw)) continue;
      if (/[<>]|\{\{|…/.test(raw)) continue;
      const withoutFragment = raw.split('#')[0];
      if (!withoutFragment) continue;

      const line = text.slice(0, match.index).split('\n').length;
      const relFile = path.relative(root, file).replaceAll('\\', '/');

      if (isForeignAbsolutePath(withoutFragment, platform, root)) {
        checked++;
        warnings.push({
          file: relFile,
          line,
          reason: 'foreign-absolute-path',
        });
        continue;
      }

      let target;
      try {
        if (raw.startsWith('file:')) {
          target = fileURLToPath(new URL(withoutFragment));
        } else if (withoutFragment.startsWith('/')) {
          let decoded = withoutFragment;
          try { decoded = decodeURIComponent(withoutFragment); } catch {}
          const repoTarget = path.resolve(root, '.' + decoded);
          if (fs.existsSync(repoTarget)) {
            target = repoTarget;
          } else if (platform === 'win32') {
            target = repoTarget;
          } else {
            target = path.resolve(path.dirname(file), decoded);
          }
        } else {
          target = path.resolve(path.dirname(file), decodeURIComponent(withoutFragment));
        }
      } catch {
        errors.push({ file: relFile, line, target: raw, reason: '无效本地链接' });
        continue;
      }
      checked++;
      if (!fs.existsSync(target)) {
        errors.push({ file: relFile, line, target: raw, reason: '目标不存在' });
      }
    }
  }
  return {
    passed: errors.length === 0,
    files: files.length,
    checked,
    errorCount: errors.length,
    warningCount: warnings.length,
    errors,
    warnings,
  };
}
export function currentDocuments(root = projectRoot) {
  const roots = ['AGENTS.md', 'CLAUDE.md', 'README.md', 'CONTEXT.md', 'docs', '.agents/notes', '.trellis/spec', '.trellis/research'];
  const migration = path.join(root, '.agent-workbench/coexistence/migration.json');
  const historical = fs.existsSync(migration) ? new Set(JSON.parse(fs.readFileSync(migration, 'utf8')).fileMapping.map(item => item.to)) : new Set();
  return [...new Set(roots.flatMap(name => markdownFiles(path.join(root, name))))].filter(file => {
    const relative = path.relative(root, file).replaceAll('\\', '/');
    return !relative.startsWith('docs/comet/archive/')
      && !relative.startsWith('docs/handoffs/archive/')
      && !relative.startsWith('.agents/notes/archived/')
      && !(relative.startsWith('.trellis/research/') &&
        (relative.startsWith('.trellis/research/archive/') || relative.includes('/legacy/') || historical.has(relative)));
  });
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  const rootIndex = args.indexOf('--root');
  const root = rootIndex === -1 ? projectRoot : path.resolve(args[rootIndex + 1]);
  if (rootIndex !== -1) args.splice(rootIndex, 2);
  const files = args.length ? args.flatMap(name => markdownFiles(path.resolve(root, name))) : currentDocuments(root);
  const result = checkLinks(files, root);
  if (result.warnings?.length) {
    for (const w of result.warnings) {
      console.warn(`WARNING: [foreign-absolute-path] ${w.file}:${w.line}`);
    }
  }
  console.log(JSON.stringify(result, null, 2));
  process.exitCode = result.passed ? 0 : 1;
}
