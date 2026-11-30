// Note: Fast-Path 借鉴了 herduck 的零子进程快速短路概念（独立实现）；Comet 路由透传与 Cursor 适配衍生自 comet-v0.5.2 (MIT).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { projectRoot, runNode, readCometContext, evaluateWrite } from './workflow-context.mjs';

export function writeTargets(payload, root) {
  let input = payload.tool_input ?? payload.toolInput ?? payload.arguments ?? payload.input ?? payload;
  if (typeof input === 'string' && /^[\s]*[\[{]/.test(input)) input = JSON.parse(input);
  const targets = [];
  const add = value => {
    if (typeof value !== 'string' || !value) return;
    if (value.startsWith('file:')) value = fileURLToPath(value);
    targets.push(path.resolve(payload.cwd ?? root, value));
  };
  const patch = value => { if (typeof value === 'string') for (const match of value.matchAll(/^\*\*\* (?:Add File|Update File|Delete File|Move to): (.+)$/gm)) add(match[1].trim()); };
  function collect(record) {
    if (typeof record === 'string') { patch(record); return; }
    if (!record || typeof record !== 'object') return;
    for (const key of ['file_path', 'filePath', 'path', 'target_file', 'targetFile']) add(record[key]);
    for (const key of ['file_paths', 'filePaths', 'paths', 'files', 'targets', 'edits', 'operations']) {
      for (const value of Array.isArray(record[key]) ? record[key] : []) typeof value === 'string' ? add(value) : collect(value);
    }
    for (const key of ['command', 'patch', 'diff', 'patchText', 'patch_text']) patch(record[key]);
  }
  collect(input); if (input !== payload) collect(payload);
  return [...new Set(targets)];
}
export function deny(platform, reason) {
  if (platform === 'cursor') return { permission: 'deny', user_message: reason, agent_message: reason };
  return { hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: reason } };
}
export function routerOutput(platform, result) {
  if (platform !== 'cursor') return { stdout: result.stdout, stderr: result.stderr, exitCode: result.status ?? 2 };
  // Cursor uses compatible input but is not a Comet 0.5 Router platform id.
  if (result.status !== 0) return { stdout: JSON.stringify(deny(platform, result.stderr || 'Comet 拒绝写入。')) + '\n', stderr: '', exitCode: 2 };
  const output = result.stdout.trim() ? JSON.parse(result.stdout) : {};
  const context = output.hookSpecificOutput?.additionalContext;
  return { stdout: JSON.stringify({ permission: 'allow', ...(context ? { additional_context: context } : {}) }) + '\n', stderr: result.stderr, exitCode: 0 };
}
export function inspectPayload(payload, root, context) {
  for (const absolute of writeTargets(payload, root)) {
    const relative = path.relative(root, absolute).replaceAll('\\', '/');
    if (relative.startsWith('../') || path.isAbsolute(relative)) continue;
    evaluateWrite(relative, context, root);
  }
  return { allowed: true };
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const value = flag => process.argv[process.argv.indexOf(flag) + 1];
  const platform = process.argv.includes('--platform') ? value('--platform') : 'codex';
  const root = process.argv.includes('--project-root') ? path.resolve(value('--project-root')) : projectRoot;
  const raw = fs.readFileSync(0, 'utf8');
  try {
    const payload = raw.trim() ? JSON.parse(raw) : {};
    const context = readCometContext(root);
    inspectPayload(payload, root, context);
    if (context.fastPath) {
      // Fast path: skip spawnSync(comet-hook-router) to keep hook latency <10ms
      const output = routerOutput(platform, { status: 0, stdout: '', stderr: '' });
      if (output.stdout) process.stdout.write(output.stdout);
      process.exitCode = output.exitCode;
    } else {
      // Keep Comet's original guard, including its formal-artifact ownership checks.
      const router = path.join(root, '.agents/skills/comet/scripts/comet-hook-router.mjs');
      const result = runNode(router, ['--platform', platform === 'cursor' ? 'claude' : platform, '--project-root', root], { root, input: raw });
      const output = routerOutput(platform, result);
      if (output.stdout) process.stdout.write(output.stdout);
      if (output.stderr) process.stderr.write(output.stderr);
      process.exitCode = output.exitCode;
    }
  } catch (error) {
    console.log(JSON.stringify(deny(platform, `共存检查无法确定任务状态，停止写入：${error.message}`)));
    process.exitCode = 2;
  }
}
