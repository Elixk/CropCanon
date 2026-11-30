import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot, runNode, readThreelConfig } from './workflow-context.mjs';

export function normalizeNoteRel(p) {
  if (!p) return '';
  return p
    .replaceAll('\\', '/')
    .replace(/^\.?\//, '')
    .replace(/^(\.agents\/notes\/)/, '');
}

export function toProjectRelativeNotePath(p) {
  const norm = (p || '').replaceAll('\\', '/').replace(/^\.?\//, '');
  if (norm.startsWith('.agents/notes/')) return norm;
  return `.agents/notes/${norm}`;
}

export function parseNotePathFromError(errStr) {
  if (typeof errStr !== 'string') return null;
  const line = errStr.trim();
  if (!line) return null;

  // 1. format: <path> — <reason>
  const formatMatch = /^format:\s*([^\s—]+)\s*—\s*(.+)$/.exec(line);
  if (formatMatch) {
    return { noteRel: formatMatch[1], reason: formatMatch[2] };
  }

  // 2. link: <path> -> "<target>" ...
  const linkMatch = /^link:\s*([^\s—]+)\s*->\s*(.+)$/.exec(line);
  if (linkMatch) {
    return { noteRel: linkMatch[1], reason: `broken link: -> ${linkMatch[2]}` };
  }

  // 3. structure: <path> — <reason>
  const structMatch = /^structure:\s*([^\s—]+)\s*—\s*(.+)$/.exec(line);
  if (structMatch && structMatch[1].endsWith('.md')) {
    return { noteRel: structMatch[1], reason: structMatch[2] };
  }

  // 4. archived note: <rel> — <reason>
  const archivedMatch = /^([^\s—]+\.md)\s*—\s*(.+)$/.exec(line);
  if (archivedMatch) {
    const rel = archivedMatch[1].startsWith('archived/') ? archivedMatch[1] : `archived/${archivedMatch[1]}`;
    return { noteRel: rel, reason: archivedMatch[2] };
  }

  return null;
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

export function checkDualTrackNotes(root = projectRoot) {
  const noteDirs = [
    path.join(root, '.agents/notes/proposed'),
    path.join(root, '.agents/notes/implemented'),
  ];
  const files = noteDirs.flatMap(findMarkdownFiles);
  const errors = [];
  let checked = 0;

  for (const file of files) {
    const rel = path.relative(root, file).replaceAll('\\', '/');
    const text = fs.readFileSync(file, 'utf8');
    const isDeclaredDualTrack = /Track:\s*dual-track/i.test(text);
    const isArchitectureOrBugfix = rel.includes('/architecture/') || rel.includes('/bugfix/');
    const isDualTrack = isDeclaredDualTrack || (isArchitectureOrBugfix && /dual-track/i.test(text));

    if (isDualTrack) {
      checked++;
      const hasRepair = /(?:##\s*|[*_]{2})?(?:修复轨|Repair Track)/i.test(text);
      const hasRetire = /(?:##\s*|[*_]{2})?(?:退役轨|Retirement Track)/i.test(text);
      if (!hasRepair || !hasRetire) {
        errors.push({
          file: rel,
          reason: 'dual-track-note-missing-required-sections',
          missing: [
            !hasRepair ? '修复轨 (Repair Track)' : null,
            !hasRetire ? '退役轨 (Retirement Track)' : null,
          ].filter(Boolean),
        });
      }
    }
  }

  return {
    passed: errors.length === 0,
    checked,
    errors,
  };
}

export function collectNonCompliantNotes(root = projectRoot) {
  const notesDir = path.join(root, '.agents/notes');
  if (!fs.existsSync(notesDir)) return [];

  const nonCompliant = new Set();
  const scripts = ['verify-agent-note-tree.ts', 'verify-agent-note-format.ts', 'verify-archived-agent-notes.ts'];

  for (const script of scripts) {
    const scriptPath = path.join(projectRoot, '.agents/skills/write-notes-like-deepseek/scripts', script);
    const result = runNode(scriptPath, [], {
      root,
      env: { AGENT_NOTE_ROOT: notesDir },
    });
    if (result.status !== 0) {
      const outputLines = (result.stderr + '\n' + result.stdout).split('\n');
      for (const line of outputLines) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith('ok:')) continue;
        const parsed = parseNotePathFromError(trimmed);
        if (parsed) {
          nonCompliant.add(toProjectRelativeNotePath(parsed.noteRel));
        }
      }
    }
  }

  const dualTrackResult = checkDualTrackNotes(root);
  if (!dualTrackResult.passed) {
    for (const err of dualTrackResult.errors) {
      nonCompliant.add(toProjectRelativeNotePath(err.file));
    }
  }

  return [...nonCompliant].sort();
}

export function verifyNotes(root = projectRoot, options = {}) {
  const notesDir = path.join(root, '.agents/notes');
  if (!fs.existsSync(notesDir)) {
    return { passed: true, results: [], warnings: [], errors: [], dualTrackResult: { passed: true, checked: 0, errors: [] } };
  }

  const config = options.config || readThreelConfig(root);
  const legacySet = new Set((config.legacyNotes || []).map(normalizeNoteRel));

  const scripts = ['verify-agent-note-tree.ts', 'verify-agent-note-format.ts', 'verify-archived-agent-notes.ts'];
  const results = [];
  const warnings = [];
  const errors = [];

  for (const script of scripts) {
    const scriptPath = path.join(projectRoot, '.agents/skills/write-notes-like-deepseek/scripts', script);
    const result = runNode(scriptPath, [], {
      root,
      env: { AGENT_NOTE_ROOT: notesDir },
    });
    results.push({ script, exitCode: result.status, stdout: result.stdout.trim(), stderr: result.stderr.trim() });

    if (result.status !== 0) {
      const outputLines = (result.stderr + '\n' + result.stdout).split('\n');
      for (const line of outputLines) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith('ok:')) continue;
        const parsed = parseNotePathFromError(trimmed);
        if (parsed) {
          const norm = normalizeNoteRel(parsed.noteRel);
          const fullRel = toProjectRelativeNotePath(parsed.noteRel);
          if (legacySet.has(norm)) {
            warnings.push({ file: fullRel, message: parsed.reason, script });
          } else {
            errors.push({ file: fullRel, message: parsed.reason, script });
          }
        } else {
          errors.push({ file: '.agents/notes', message: trimmed, script });
        }
      }
    }
  }

  const dualTrackResult = checkDualTrackNotes(root);
  if (!dualTrackResult.passed) {
    for (const err of dualTrackResult.errors) {
      const norm = normalizeNoteRel(err.file);
      const fullRel = toProjectRelativeNotePath(err.file);
      const msg = `dual-track missing: ${(err.missing || []).join(', ')}`;
      if (legacySet.has(norm)) {
        warnings.push({ file: fullRel, message: msg, script: 'checkDualTrackNotes' });
      } else {
        errors.push({ file: fullRel, message: msg, script: 'checkDualTrackNotes' });
      }
    }
  }

  return {
    passed: errors.length === 0,
    results,
    warnings,
    errors,
    dualTrackResult,
  };
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const root = process.argv.includes('--root') ? path.resolve(process.argv[process.argv.indexOf('--root') + 1]) : projectRoot;
  const result = verifyNotes(root);
  if (result.warnings?.length) {
    for (const w of result.warnings) {
      console.warn(`WARNING: [legacy-note] ${w.file}: ${w.message}`);
    }
  }
  console.log(JSON.stringify(result, null, 2));
  process.exitCode = result.passed ? 0 : 1;
}
