import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot, runNode } from './workflow-context.mjs';
import { inspectAnchorHash } from './anchor-hash.mjs';

export function checkNoteAnchors(root = projectRoot) {
  const script = path.join(projectRoot, '.agents/skills/write-notes-like-deepseek/scripts/check-note-anchors.ts');
  const result = runNode(script, [], {
    root,
    env: {
      AGENT_NOTE_ROOT: path.join(root, '.agents/notes'),
      AGENT_NOTE_CODE_ROOT: root,
    },
  });
  return {
    passed: result.status === 0,
    exitCode: result.status,
    stdout: result.stdout.trim(),
    stderr: result.stderr.trim(),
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

export function checkSymbolAnchors(root = projectRoot) {
  const noteRoots = [
    path.join(root, '.agents/notes'),
    path.join(root, '.trellis/spec'),
    path.join(root, 'docs/comet/specs'),
  ];
  const mdFiles = noteRoots.flatMap(findMarkdownFiles);
  const errors = [];
  const warnings = [];
  const staleAnchors = [];
  const infos = [];
  let checked = 0;

  for (const mdFile of mdFiles) {
    let text = fs.readFileSync(mdFile, 'utf8');
    // Code blocks, inline code, and HTML comments do not declare actual anchors
    text = text.replace(/^\s*(`{3,}|~{3,})[^\n]*\n[\s\S]*?^\s*\1\s*$/gm, match => match.replace(/[^\n]/g, ' '));
    text = text.replace(/`[^`\n]+`/g, match => ' '.repeat(match.length));
    text = text.replace(/<!--[\s\S]*?-->/g, match => match.replace(/[^\n]/g, ' '));

    const lines = text.split('\n');
    for (let lineIdx = 0; lineIdx < lines.length; lineIdx++) {
      const line = lines[lineIdx];
      const match = /^[ \t]*(?:[*_]{0,2}|[-*>]|\/\/)?\s*Code-Anchor:\s*([^\s#@]+)#([a-zA-Z0-9_$]+)(?:@([a-fA-F0-9]{12}))?/.exec(line);
      if (!match) continue;
      checked++;
      const targetRel = match[1].replace(/\\/g, '/');
      const symbolName = match[2];
      const expectedHash = match[3] || null;
      const targetPath = path.resolve(root, targetRel);
      const relMd = path.relative(root, mdFile).replaceAll('\\', '/');

      if (!fs.existsSync(targetPath)) {
        errors.push({
          sourceFile: relMd,
          line: lineIdx + 1,
          target: `${targetRel}#${symbolName}`,
          symbol: symbolName,
          reason: 'dangling-symbol-anchor: target file does not exist',
        });
        continue;
      }

      const code = fs.readFileSync(targetPath, 'utf8');
      const symbolRegex = new RegExp(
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

      if (!symbolRegex.test(code)) {
        errors.push({
          sourceFile: relMd,
          line: lineIdx + 1,
          target: `${targetRel}#${symbolName}`,
          symbol: symbolName,
          reason: 'dangling-symbol-anchor: symbol not found in target file',
        });
        continue;
      }

      const inspected = inspectAnchorHash(code, targetPath, symbolName, expectedHash);
      if (!inspected.supported) {
        infos.push({
          sourceFile: relMd,
          line: lineIdx + 1,
          target: `${targetRel}#${symbolName}`,
          symbol: symbolName,
          reason: 'hash-unsupported',
        });
      } else if (inspected.status === 'unhashed') {
        infos.push({
          sourceFile: relMd,
          line: lineIdx + 1,
          target: `${targetRel}#${symbolName}`,
          symbol: symbolName,
          actualHash: inspected.actualHash,
          reason: 'anchor-unhashed',
        });
      } else if (inspected.status === 'stale') {
        const item = {
          sourceFile: relMd,
          line: lineIdx + 1,
          target: `${targetRel}#${symbolName}`,
          symbol: symbolName,
          lineRange: inspected.lineRange,
          expectedHash: inspected.expectedHash,
          actualHash: inspected.actualHash,
          reason: 'anchor-stale',
        };
        staleAnchors.push(item);
        warnings.push(item);
      }
    }
  }

  return {
    passed: errors.length === 0,
    checked,
    errors,
    warnings,
    staleAnchors,
    infos,
  };
}

export function checkComplexityFit(root = projectRoot) {
  const codeDirs = [
    path.join(root, 'bin'),
    path.join(root, 'scripts'),
    path.join(root, '.agents/scripts'),
    path.join(root, 'src'),
    path.join(root, 'lib'),
  ];
  const validExts = new Set(['.js', '.mjs', '.cjs', '.ts', '.tsx', '.py']);
  const filesToScan = [];

  function collect(dir) {
    if (!fs.existsSync(dir)) return;
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) {
        if (['node_modules', '.git', '__pycache__', 'dist', 'build'].includes(ent.name)) continue;
        collect(full);
      } else if (ent.isFile() && validExts.has(path.extname(ent.name))) {
        filesToScan.push(full);
      }
    }
  }

  for (const d of codeDirs) collect(d);

  const warnings = [];

  for (const file of filesToScan) {
    const rel = path.relative(root, file).replaceAll('\\', '/');
    const content = fs.readFileSync(file, 'utf8');
    const lineCount = content.split('\n').length;

    if (lineCount > 1200) {
      warnings.push({
        file: rel,
        lines: lineCount,
        limit: 1200,
        message: 'file-exceeds-1200-lines-advisory',
      });
    } else if (lineCount > 800) {
      warnings.push({
        file: rel,
        lines: lineCount,
        limit: 800,
        message: 'file-exceeds-800-lines-soft-signal',
      });
    }
  }

  return {
    passed: true,
    scannedCount: filesToScan.length,
    warnings,
    errors: [],
  };
}

export function checkAnchors(root = projectRoot) {
  const noteAnchors = checkNoteAnchors(root);
  const symbolAnchors = checkSymbolAnchors(root);
  const complexity = checkComplexityFit(root);
  const staleAnchors = symbolAnchors.staleAnchors || [];
  const warnings = [
    ...(complexity.warnings || []),
    ...(symbolAnchors.warnings || []),
  ];
  return {
    passed: symbolAnchors.passed,
    noteAnchors,
    symbolAnchors,
    complexity,
    staleAnchors,
    warnings,
  };
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const root = process.argv.includes('--root')
    ? path.resolve(process.argv[process.argv.indexOf('--root') + 1])
    : projectRoot;
  const result = checkAnchors(root);
  console.log(JSON.stringify(result, null, 2));
  process.exitCode = result.passed ? 0 : 1;
}
