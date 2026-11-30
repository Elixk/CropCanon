// Modified by threel contributors, 2026-11: adapt local privacy sanitization and anti-leak checks (including JSON/YAML escaped separators). Original: mancode-v0.6.11, AGPL-3.0.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot, readThreelConfig } from './workflow-context.mjs';

const SCAN_ROOTS = [
  'README.md',
  'AGENTS.md',
  'CLAUDE.md',
  'CONTEXT.md',
  'THIRD_PARTY_NOTICES.md',
  'docs',
  '.agents/notes',
  '.agents/skills',
  '.trellis',
  'scripts',
  '.agents/scripts',
  'bin',
];

const IGNORE_PATTERNS = [
  'node_modules',
  '.git',
  '__pycache__',
  '.pyc',
  '.png',
  '.jpg',
  '.jpeg',
  '.ico',
  '.gif',
  '/evals/',
  'smoke_test_handoff.py',
];

function isIgnored(filePath) {
  const norm = filePath.replaceAll('\\', '/');
  return IGNORE_PATTERNS.some(p => norm.includes(p) || norm.endsWith(p));
}

function collectFiles(target) {
  if (!fs.existsSync(target)) return [];
  const stat = fs.lstatSync(target);
  if (stat.isSymbolicLink()) return [];
  if (stat.isFile()) {
    return isIgnored(target) ? [] : [target];
  }
  const files = [];
  for (const ent of fs.readdirSync(target, { withFileTypes: true })) {
    const full = path.join(target, ent.name);
    if (!isIgnored(full)) {
      files.push(...collectFiles(full));
    }
  }
  return files;
}

// Matches single slash, single backslash, or JSON/YAML double-escaped backslashes on Windows user paths
export const PRIVATE_WIN_PATH_PATTERN =
  /[A-Za-z]:(?:\\{1,4}|\/{1,2})(?:Users|user)(?:\\{1,4}|\/{1,2})(?!<|your-|username|example|public\b|default\b)([A-Za-z0-9._-]+)/i;

export const PRIVATE_POSIX_PATH_PATTERN =
  /(?:^|[\s"'`=(])\/(?:Users|home)\/(?!<|your-|username|example|public\b|default\b|runner\b|ubuntu\b)([A-Za-z0-9._-]+)\//;

export const PRIVATE_KEY_PATTERN = new RegExp(
  '(?:-----BEGIN (?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE ' + 'KEY-----|ghp_[A-Za-z0-9]{36}|sk-[A-Za-z0-9]{20,})'
);

export function scanLineForLeaks(line) {
  const hits = [];
  if (PRIVATE_WIN_PATH_PATTERN.test(line)) {
    hits.push({
      match: '[REDACTED_WINDOWS_USER_PATH]',
      reason: 'private-user-directory-leak: contains Windows private user directory path (raw or escaped)',
    });
  } else if (PRIVATE_POSIX_PATH_PATTERN.test(line)) {
    hits.push({
      match: '[REDACTED_POSIX_USER_PATH]',
      reason: 'private-user-directory-leak: contains POSIX private user directory path',
    });
  }

  if (PRIVATE_KEY_PATTERN.test(line)) {
    hits.push({
      match: '[REDACTED_SECRET_PREFIX]',
      reason: 'plaintext-private-key-leak: contains plaintext private key or token pattern',
    });
  }
  return hits;
}

export function checkSanitization(root = projectRoot, options = {}) {
  const config = options.config || readThreelConfig(root);
  const mode = options.mode || config.sanitization || 'error';

  const targets = SCAN_ROOTS.flatMap(rel => collectFiles(path.join(root, rel)));
  const files = [...new Set(targets)];
  const errors = [];

  for (const file of files) {
    const rel = path.relative(root, file).replaceAll('\\', '/');
    let text;
    try {
      text = fs.readFileSync(file, 'utf8');
    } catch {
      continue;
    }

    const lines = text.split('\n');
    for (let i = 0; i < lines.length; i++) {
      const lineHits = scanLineForLeaks(lines[i]);
      for (const h of lineHits) {
        errors.push({
          file: rel,
          line: i + 1,
          match: h.match,
          reason: h.reason,
        });
      }
    }
  }

  const hitFiles = new Set(errors.map(e => e.file)).size;
  const totalHits = errors.length;

  if (mode === 'warn') {
    const warnings = errors.map(e => ({
      file: e.file,
      line: e.line,
      reason: e.reason,
    }));
    return {
      passed: true,
      mode: 'warn',
      checkedFiles: files.length,
      hitFiles,
      totalHits,
      warnings,
      errors: [],
    };
  }

  return {
    passed: errors.length === 0,
    mode: 'error',
    checkedFiles: files.length,
    hitFiles,
    totalHits,
    errors,
    warnings: [],
  };
}

export function runSelfTest() {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'sanitize-selftest-'));
  try {
    fs.mkdirSync(path.join(tmpDir, 'docs', 'comet', 'archive'), { recursive: true });
    const bs2 = '\\\\';
    const bs1 = '\\';
    const leakYaml = [
      'workspace:',
      `  projectRoot: "${['D:', 'user', 'synthetic_alice', 'Desktop', 'projects', 'demo-project'].join(bs2)}"`,
      `  runtimeDir: "${['C:', 'Users', 'synthetic_bob', '.comet', 'workspaces', 'abc'].join(bs2)}"`,
      `  rawWin: ${['C:', 'Users', 'synthetic_carol', 'secret.txt'].join(bs1)}`,
      `  slashWin: ${['D:', 'user', 'synthetic_dave', 'notes.md'].join('/')}`,
    ].join('\n');
    fs.writeFileSync(path.join(tmpDir, 'docs', 'comet', 'archive', 'comet-state.yaml'), leakYaml, 'utf8');

    const failRes = checkSanitization(tmpDir, { mode: 'error', config: {} });
    assert.equal(failRes.passed, false, 'Expected escaped private paths to fail sanitization');
    assert.equal(failRes.totalHits, 4, `Expected 4 hits across raw/escaped paths, got ${failRes.totalHits}`);

    const cleanYaml = [
      'workspace:',
      '  projectRoot: "<WORKSPACE_ROOT>/demo-project"',
      '  placeholder1: "C:\\\\Users\\\\<username>\\\\demo"',
      '  placeholder2: "D:\\\\user\\\\<username>\\\\demo"',
      '  publicDir: "C:\\\\Users\\\\Public\\\\Documents"',
    ].join('\n');
    fs.writeFileSync(path.join(tmpDir, 'docs', 'comet', 'archive', 'comet-state.yaml'), cleanYaml, 'utf8');

    const passRes = checkSanitization(tmpDir, { mode: 'error', config: {} });
    assert.equal(passRes.passed, true, 'Expected sanitized placeholders to pass');
    assert.equal(passRes.totalHits, 0, 'Expected 0 hits on clean placeholders');

    return { selfTestPassed: true, verifiedCases: 8 };
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  if (process.argv.includes('--self-test')) {
    const res = runSelfTest();
    console.log(JSON.stringify(res, null, 2));
    process.exit(0);
  }
  const root = process.argv.includes('--root')
    ? path.resolve(process.argv[process.argv.indexOf('--root') + 1])
    : projectRoot;
  const modeArg = process.argv.includes('--mode')
    ? process.argv[process.argv.indexOf('--mode') + 1]
    : undefined;
  const result = checkSanitization(root, { mode: modeArg });
  if (result.mode === 'warn' && result.warnings?.length) {
    console.warn(`WARNING: [sanitization] 命中脱敏规则（模式: warn，共 ${result.hitFiles} 个文件，${result.totalHits} 处匹配）：`);
    for (const w of result.warnings.slice(0, 10)) {
      console.warn(`  - ${w.file}:${w.line}`);
    }
  }
  console.log(JSON.stringify(result, null, 2));
  process.exitCode = result.passed ? 0 : 1;
}
