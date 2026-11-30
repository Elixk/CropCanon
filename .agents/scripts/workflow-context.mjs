import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';

export const projectRoot = path.resolve(import.meta.dirname, '../..');

export function readThreelConfig(root = projectRoot) {
  const defaults = {
    sanitization: 'error',
    legacyNotes: [],
    docsHygiene: 'warn',
    docsHygieneConfig: null,
  };

  const configPath = path.join(root, '.threel/config.json');
  if (!fs.existsSync(configPath)) {
    return defaults;
  }

  try {
    const raw = fs.readFileSync(configPath, 'utf8');
    const parsed = JSON.parse(raw);
    const sanitization = (parsed && (parsed.sanitization === 'warn' || parsed.sanitization === 'error'))
      ? parsed.sanitization
      : defaults.sanitization;
    const legacyNotes = (parsed && Array.isArray(parsed.legacyNotes))
      ? parsed.legacyNotes.filter(p => typeof p === 'string')
      : defaults.legacyNotes;
    const docsHygiene = (parsed && (parsed.docsHygiene === 'warn' || parsed.docsHygiene === 'error' || parsed.docsHygiene === 'off'))
      ? parsed.docsHygiene
      : defaults.docsHygiene;
    const docsHygieneConfig = (parsed && parsed.docsHygieneConfig && typeof parsed.docsHygieneConfig === 'object' && !Array.isArray(parsed.docsHygieneConfig))
      ? parsed.docsHygieneConfig
      : defaults.docsHygieneConfig;

    return {
      sanitization,
      legacyNotes,
      docsHygiene,
      docsHygieneConfig,
    };
  } catch (err) {
    console.warn(`WARNING: [threel] .threel/config.json 格式损坏，采用默认配置: ${err.message}`);
    return defaults;
  }
}

export function runNode(script, args = [], options = {}) {
  const result = spawnSync(process.execPath, [script, ...args], {
    cwd: options.root ?? projectRoot, encoding: 'utf8', windowsHide: true,
    timeout: options.timeout ?? 60_000, maxBuffer: 8 * 1024 * 1024,
    input: options.input, env: { ...process.env, ...options.env },
  });
  if (result.error) throw result.error;
  return result;
}
export function packageBin(packageName, command) {
  for (const directory of (process.env.PATH ?? '').split(path.delimiter)) {
    const metadata = path.join(directory, 'node_modules', packageName, 'package.json');
    if (fs.existsSync(metadata)) {
      const info = JSON.parse(fs.readFileSync(metadata, 'utf8'));
      const bin = typeof info.bin === 'string' ? info.bin : info.bin?.[command];
      if (bin) return path.resolve(path.dirname(metadata), bin);
    }
    const executable = path.join(directory, command);
    if (process.platform !== 'win32' && fs.existsSync(executable)) return fs.realpathSync(executable);
  }
  throw new Error(`未找到已安装的 ${command}；未安装或切换其他版本。`);
}
export function nativeCommand(args, root = projectRoot) {
  const command = args[0];
  let entry = path.join(root, '.agents/skills/comet-native/scripts', `comet-native-${command}.mjs`);
  if (!fs.existsSync(entry)) {
    const fallback = path.join(projectRoot, '.agents/skills/comet-native/scripts', `comet-native-${command}.mjs`);
    if (fs.existsSync(fallback)) entry = fallback;
  }
  const result = runNode(entry, [...args.slice(1), '--project-root', root, '--json'], { root });
  let response;
  try { response = JSON.parse(result.stdout); }
  catch { throw new Error(`Comet ${command} 返回无效结果：${result.stderr || result.stdout}`); }
  if (result.status !== 0 || response.exitCode !== 0) {
    throw new Error(`Comet ${command} 失败：${JSON.stringify(response)}`);
  }
  return response;
}

export function readCometContext(root = projectRoot) {
  if (!fs.existsSync(path.join(root, '.comet/config.yaml'))) return { phase: null, change: null, fastPath: true };
  const selectionFile = path.join(root, '.comet/current-change.json');
  const changesDir = path.join(root, 'docs/comet/changes');
  let hasChanges = false;
  if (fs.existsSync(changesDir)) {
    try {
      const entries = fs.readdirSync(changesDir, { withFileTypes: true });
      hasChanges = entries.some(e => e.isDirectory() && !e.name.startsWith('.'));
    } catch {}
  }
  if (!fs.existsSync(selectionFile) && !hasChanges) {
    return { phase: null, change: null, fastPath: true };
  }

  let selected;
  if (fs.existsSync(selectionFile)) {
    const selection = JSON.parse(fs.readFileSync(selectionFile, 'utf8'));
    if (selection.workflow && selection.workflow !== 'native') throw new Error('当前选择不是 Native，停止共存写入。');
    selected = selection.change;
    if (typeof selected !== 'string' || !selected) throw new Error('Comet 当前任务选择损坏。');
  }
  if (!selected) {
    try {
      const listing = nativeCommand(['status'], root);
      const items = listing.data?.items;
      if (!Array.isArray(items)) throw new Error('Comet 任务清单格式不受支持。');
      const active = items.filter(item => !isSettled(item));
      if (!active.length) return { phase: null, change: null, fastPath: true };
      if (active.length !== 1) throw new Error('存在多个活动 Comet 任务，需要明确选择。');
      selected = active[0].name ?? active[0].change;
      if (typeof selected !== 'string' || !selected) throw new Error('Comet 清单缺少任务名称。');
    } catch {
      return { phase: null, change: null, fastPath: true };
    }
  }
  try {
    const status = nativeCommand(['status', selected], root);
    const phase = status.agent?.phase;
    if (isSettled(status.agent) || isSettled(status.data)) return { phase: null, change: null, fastPath: false };
    if (!['shape', 'build', 'verify', 'archive'].includes(phase)) throw new Error(`无法识别 Comet 阶段：${phase}`);
    return { phase, change: selected, stateVersion: status.agent.stateVersion, status, fastPath: false };
  } catch (err) {
    if (selected) {
      return { phase: null, change: selected, fastPath: false };
    }
    throw err;
  }
}
export function isSettled(state) {
  return state?.archived === true || ['done', 'cancelled', 'archived'].includes(state?.status) || ['done', 'cancelled'].includes(state?.phase);
}
export function artifactRole(relative) {
  const portable = relative.replaceAll('\\', '/');
  const name = process.platform === 'win32' ? portable.toLowerCase() : portable;
  const within = prefix => name === prefix || name.startsWith(prefix + '/');
  if (within('.agents/notes/proposed')) return 'proposal';
  if (within('.agents/notes')) return 'decision';
  if (within('.trellis/research')) return 'research';
  if (within('.trellis/spec') || name === '.trellis') return 'convention';
  if (within('.trellis/workspace')) return 'journal';
  return 'other';
}
export function evaluateWrite(relative, context = {}, root = projectRoot) {
  const role = artifactRole(relative);
  return { allowed: true, role };
}

