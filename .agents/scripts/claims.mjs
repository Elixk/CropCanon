import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot } from './workflow-context.mjs';

export const TWO_HOURS_MS = 2 * 60 * 60 * 1000;

export function comparePath(p) {
  const norm = (p || '').replaceAll('\\', '/');
  return process.platform === 'win32' ? norm.toLowerCase() : norm;
}

export function validateAndNormalizePath(rawPath, root = projectRoot) {
  if (typeof rawPath !== 'string' || !rawPath.trim()) {
    throw new Error(`无效路径：${rawPath}`);
  }
  let p = rawPath.trim().replaceAll('\\', '/');

  // Check escaping root
  if (p.startsWith('../') || p.includes('/../') || p === '..') {
    throw new Error(`路径越出项目根目录：${rawPath}`);
  }
  const resolved = path.resolve(root, p);
  const rel = path.relative(root, resolved).replaceAll('\\', '/');
  if (rel.startsWith('../') || path.isAbsolute(rel)) {
    throw new Error(`路径越出项目根目录：${rawPath}`);
  }

  // Handle /** directory prefix conversion
  if (p.endsWith('/**')) {
    p = p.slice(0, -2); // keep trailing slash: 'src/**' -> 'src/'
  } else if (p === '**') {
    p = './';
  } else if (/[*?[\]{}]/.test(p)) {
    throw new Error(`路径包含不支持的通配符：${rawPath}`);
  }

  if (p.startsWith('./') && p.length > 2) {
    p = p.slice(2);
  }

  return p;
}

export function pathsConflict(p1, p2) {
  const c1 = comparePath(p1);
  const c2 = comparePath(p2);
  if (c1 === c2) return true;
  if (c1.endsWith('/') && c2.startsWith(c1)) return true;
  if (c2.endsWith('/') && c1.startsWith(c2)) return true;
  return false;
}

export function resourcesConflict(r1 = [], r2 = []) {
  const set = new Set((r1 || []).map(r => r.trim().toLowerCase()));
  for (const r of (r2 || [])) {
    const key = r.trim().toLowerCase();
    if (set.has(key)) return r.trim();
  }
  return null;
}

export function isClaimStale(claim, now = Date.now()) {
  const t = new Date(claim.claimedAt).getTime();
  return isNaN(t) || (now - t) > TWO_HOURS_MS;
}

export function readClaims(root = projectRoot) {
  const stateFile = path.join(root, '.comet/threel-claims.json');
  if (!fs.existsSync(stateFile)) return { version: '1.0.0', claims: [] };
  try {
    const data = JSON.parse(fs.readFileSync(stateFile, 'utf8'));
    return {
      version: data.version || '1.0.0',
      claims: Array.isArray(data.claims) ? data.claims : [],
    };
  } catch {
    return { version: '1.0.0', claims: [] };
  }
}

export function writeClaims(data, root = projectRoot) {
  const cometDir = path.join(root, '.comet');
  if (!fs.existsSync(cometDir)) {
    fs.mkdirSync(cometDir, { recursive: true });
  }
  const stateFile = path.join(cometDir, 'threel-claims.json');
  const tmpFile = path.join(cometDir, `threel-claims.${process.pid}.${Date.now()}.${Math.random().toString(36).slice(2)}.tmp`);
  fs.writeFileSync(tmpFile, JSON.stringify(data, null, 2), 'utf8');
  fs.renameSync(tmpFile, stateFile);
}

export function getClaims(root = projectRoot, now = Date.now()) {
  const data = readClaims(root);
  return data.claims.filter(c => !isClaimStale(c, now));
}

export function addClaim({ workerId, paths, resources = [], root = projectRoot, now = Date.now() }) {
  if (!workerId || typeof workerId !== 'string') {
    throw new Error('缺少必须的 --worker 参数。');
  }
  if (!paths || !paths.length) {
    throw new Error('缺少必须的 --paths 参数。');
  }

  const normPaths = paths.map(p => validateAndNormalizePath(p, root));
  const normResources = (resources || []).map(r => r.trim()).filter(Boolean);

  const data = readClaims(root);

  // Check conflicts with active claims from other workers
  for (const existing of data.claims) {
    if (existing.workerId === workerId) continue;
    if (isClaimStale(existing, now)) continue;

    for (const np of normPaths) {
      for (const ep of existing.paths || []) {
        if (pathsConflict(np, ep)) {
          throw new Error(`多智能体写租约冲突：路径 "${np}" 与 Worker "${existing.workerId}" 的现有租约 "${ep}" 冲突。`);
        }
      }
    }

    const confRes = resourcesConflict(normResources, existing.resources);
    if (confRes) {
      throw new Error(`多智能体写租约冲突：资源令牌 "${confRes}" 与 Worker "${existing.workerId}" 的现有租约冲突。`);
    }
  }

  // Overwrite existing claim for same worker
  const remaining = data.claims.filter(c => c.workerId !== workerId);
  const newClaim = {
    workerId,
    paths: normPaths,
    resources: normResources,
    claimedAt: new Date(now).toISOString(),
  };
  remaining.push(newClaim);

  writeClaims({ version: '1.0.0', claims: remaining }, root);
  return { success: true, claim: newClaim };
}

export function releaseClaim({ workerId, root = projectRoot }) {
  if (!workerId || typeof workerId !== 'string') {
    throw new Error('缺少必须的 --worker 参数。');
  }

  const data = readClaims(root);
  const remaining = data.claims.filter(c => c.workerId !== workerId);
  writeClaims({ version: '1.0.0', claims: remaining }, root);
  return { success: true, released: workerId };
}

export function listClaims({ root = projectRoot, now = Date.now() } = {}) {
  const data = readClaims(root);
  const claimsWithStatus = data.claims.map(c => ({
    ...c,
    stale: isClaimStale(c, now),
  }));
  return { version: data.version, claims: claimsWithStatus };
}

export function parseClaimArgs(args) {
  let subCommand = args[0];
  let workerId = null;
  const paths = [];
  const resources = [];
  let jsonOutput = false;

  for (let i = 1; i < args.length; i++) {
    const a = args[i];
    if (a === '--json') {
      jsonOutput = true;
      continue;
    }
    if (a === '--worker') {
      workerId = args[++i];
      continue;
    }
    if (a === '--paths') {
      while (i + 1 < args.length && !args[i + 1].startsWith('--')) {
        const item = args[++i];
        if (item.includes(',')) paths.push(...item.split(',').map(s => s.trim()).filter(Boolean));
        else paths.push(item.trim());
      }
      continue;
    }
    if (a === '--resources') {
      while (i + 1 < args.length && !args[i + 1].startsWith('--')) {
        const item = args[++i];
        if (item.includes(',')) resources.push(...item.split(',').map(s => s.trim()).filter(Boolean));
        else resources.push(item.trim());
      }
      continue;
    }
  }

  return { subCommand, workerId, paths, resources, jsonOutput };
}

export function runClaims(args, root = projectRoot, options = {}) {
  const parsed = parseClaimArgs(args);
  const jsonOutput = parsed.jsonOutput || options.json;

  try {
    switch (parsed.subCommand) {
      case 'add': {
        const res = addClaim({
          workerId: parsed.workerId,
          paths: parsed.paths,
          resources: parsed.resources,
          root,
        });
        if (jsonOutput) {
          console.log(JSON.stringify(res, null, 2));
        } else {
          console.log(`PASS: Worker ${res.claim.workerId} 租约添加成功：`);
          console.log(`  Paths: ${res.claim.paths.join(', ')}`);
          if (res.claim.resources.length) console.log(`  Resources: ${res.claim.resources.join(', ')}`);
          console.log(`  ClaimedAt: ${res.claim.claimedAt}`);
        }
        return { exitCode: 0, data: res };
      }

      case 'release': {
        const res = releaseClaim({ workerId: parsed.workerId, root });
        if (jsonOutput) {
          console.log(JSON.stringify(res, null, 2));
        } else {
          console.log(`PASS: Worker ${res.released} 租约已释放。`);
        }
        return { exitCode: 0, data: res };
      }

      case 'list': {
        const res = listClaims({ root });
        if (jsonOutput) {
          console.log(JSON.stringify(res, null, 2));
        } else {
          console.log('=== Threel Active Claims ===');
          if (!res.claims.length) {
            console.log('无活动租约。');
          } else {
            for (const c of res.claims) {
              const statusTag = c.stale ? ' (stale)' : '';
              console.log(`- [${c.workerId}]${statusTag}: paths: ${c.paths.join(', ')}${c.resources.length ? ` (resources: ${c.resources.join(', ')})` : ''} at ${c.claimedAt}`);
            }
          }
        }
        return { exitCode: 0, data: res };
      }

      default: {
        console.error(`Unknown claim subcommand: ${parsed.subCommand}`);
        console.error('Usage: threel claim <add|release|list> [options]');
        return { exitCode: 1, error: 'unknown subcommand' };
      }
    }
  } catch (error) {
    if (jsonOutput) {
      console.log(JSON.stringify({ success: false, error: error.message }, null, 2));
    } else {
      console.error(`FAILED: ${error.message}`);
    }
    return { exitCode: 1, error: error.message };
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const root = process.argv.includes('--root')
    ? path.resolve(process.argv[process.argv.indexOf('--root') + 1])
    : projectRoot;
  const res = runClaims(process.argv.slice(2), root);
  process.exitCode = res.exitCode;
}
