#!/usr/bin/env node
// Note: 本地三元协同与多智能体编排工作流 见 .agents/notes/implemented/process/2026-11-09-threel-unified-workflow.md
import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

import { projectRoot, readCometContext, readThreelConfig } from '../.agents/scripts/workflow-context.mjs';
import { verifyNotes } from '../.agents/scripts/verify-notes.mjs';
import { checkLinks, currentDocuments } from '../.agents/scripts/check-cross-links.mjs';
import { checkAnchors, checkSymbolAnchors } from '../.agents/scripts/check-anchors.mjs';
import { checkSanitization } from '../.agents/scripts/check-sanitization.mjs';
import { getClaims, runClaims } from '../.agents/scripts/claims.mjs';
import { refreshAnchors } from '../.agents/scripts/anchor-hash.mjs';
import { currentDocumentHits } from '../.agents/scripts/recall-context.mjs';
import { checkDocsHygiene } from '../.agents/scripts/check-docs-hygiene.mjs';

let installThreel, runGlobalSetup, runDoctor;
try {
  ({ installThreel } = await import('../scripts/install-threel.mjs'));
} catch {}
try {
  ({ runGlobalSetup, runDoctor } = await import('../scripts/global-setup.mjs'));
} catch {}

export function getGitInfo(root = projectRoot) {
  try {
    const branchRes = spawnSync('git', ['rev-parse', '--abbrev-ref', 'HEAD'], {
      cwd: root, encoding: 'utf8', windowsHide: true, timeout: 5000,
    });
    const logRes = spawnSync('git', ['log', '-1', '--oneline'], {
      cwd: root, encoding: 'utf8', windowsHide: true, timeout: 5000,
    });
    if (branchRes.status === 0 && logRes.status === 0) {
      return `branch: ${branchRes.stdout.trim()}, commit: ${logRes.stdout.trim()}`;
    }
  } catch {}
  return 'non-git repository';
}

export function getLatestHandoff(root = projectRoot) {
  const wsDir = path.join(root, '.trellis/workspace');
  if (!fs.existsSync(wsDir)) return { goal: null, status: null, blocker: null, next: null, rawPreview: null, isStructured: false, journalFile: null };

  const journals = [];
  function collect(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) collect(full);
      else if (ent.isFile() && ent.name.startsWith('journal-') && ent.name.endsWith('.md')) {
        journals.push(full);
      }
    }
  }
  collect(wsDir);
  if (!journals.length) return { goal: null, status: null, blocker: null, next: null, rawPreview: null, isStructured: false, journalFile: null };

  journals.sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
  const latestText = fs.readFileSync(journals[0], 'utf8');
  const entries = latestText.split(/\r?\n(?=## Session \d+:)/);
  const latestEntry = entries[entries.length - 1] ?? latestText;

  const matchField = pattern => {
    const m = pattern.exec(latestEntry);
    return m ? m[1].trim() : null;
  };

  const goal = matchField(/(?:Goal|Task|目标|任务)[:：]\s*([^\n]+)/i);
  const status = matchField(/(?:Status|状态)[:：]\s*([^\n]+)/i);
  const blocker = matchField(/(?:Blocker|阻塞|卡点)[:：]\s*([^\n]+)/i);
  const next = matchField(/(?:Next|下一步|后续)[:：]\s*([^\n]+)/i);

  const isStructured = Boolean(goal || status || blocker || next);
  const rawPreview = latestEntry.split('\n').slice(0, 8).join('\n');

  return {
    goal: goal || null,
    status: status || null,
    blocker: blocker || (isStructured ? 'none' : null),
    next: next || (isStructured ? 'continue with current plan' : null),
    isStructured,
    rawPreview,
    journalFile: path.relative(root, journals[0]).replaceAll('\\', '/'),
  };
}

export function getSpecCount(root = projectRoot) {
  const specDir = path.join(root, '.trellis/spec');
  if (!fs.existsSync(specDir)) return 0;
  let count = 0;
  function collect(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) collect(full);
      else if (ent.isFile() && ent.name.endsWith('.md')) count++;
    }
  }
  collect(specDir);
  return count;
}

export function getNotesSummary(root = projectRoot) {
  const propDir = path.join(root, '.agents/notes/proposed');
  const impDir = path.join(root, '.agents/notes/implemented');

  const listFiles = dir => {
    if (!fs.existsSync(dir)) return [];
    const files = [];
    function collect(d) {
      for (const ent of fs.readdirSync(d, { withFileTypes: true })) {
        const full = path.join(d, ent.name);
        if (ent.isDirectory()) collect(full);
        else if (ent.isFile() && ent.name.endsWith('.md')) files.push(path.relative(root, full).replaceAll('\\', '/'));
      }
    }
    collect(dir);
    return files;
  };

  const proposed = listFiles(propDir);
  const implemented = listFiles(impDir);
  return { proposedCount: proposed.length, proposed, implementedCount: implemented.length };
}

export function resolveDefaultRoot(cwd = process.cwd(), fallbackRoot = projectRoot) {
  const resolvedCwd = path.resolve(cwd);
  if (
    fs.existsSync(path.join(resolvedCwd, '.threel')) ||
    (fs.existsSync(path.join(resolvedCwd, '.trellis')) && fs.existsSync(path.join(resolvedCwd, '.agents/notes')))
  ) {
    return resolvedCwd;
  }
  return fallbackRoot;
}

export async function runThreel(args = process.argv.slice(2), options = {}) {
  const rootFlagIdx = args.indexOf('--root');
  const root = options.root
    ? path.resolve(options.root)
    : rootFlagIdx !== -1 && args[rootFlagIdx + 1]
      ? path.resolve(args[rootFlagIdx + 1])
      : resolveDefaultRoot();

  const command = args[0] || 'status';
  const jsonOutput = args.includes('--json') || options.json;

  switch (command) {
    case 'status': {
      const git = getGitInfo(root);
      const comet = readCometContext(root);
      const notes = getNotesSummary(root);
      const handoff = getLatestHandoff(root);
      const specs = getSpecCount(root);
      const activeClaims = getClaims(root);
      const config = readThreelConfig(root);

      const statusData = {
        refs: git,
        sanitization: config.sanitization,
        comet: {
          phase: comet.phase,
          change: comet.change,
          fastPath: comet.fastPath === true,
        },
        specsCount: specs,
        notes: {
          proposedCount: notes.proposedCount,
          proposedList: notes.proposed,
          implementedCount: notes.implementedCount,
        },
        handoff: {
          goal: handoff.goal,
          status: handoff.status,
          blocker: handoff.blocker,
          next: handoff.next,
          source: handoff.journalFile,
        },
        claimsCount: activeClaims.length,
        claims: activeClaims,
      };

      if (jsonOutput) {
        console.log(JSON.stringify(statusData, null, 2));
      } else {
        console.log('=== Threel Workflow Status ===');
        console.log(`Refs: ${statusData.refs}`);
        console.log(`Sanitization: mode=${statusData.sanitization}`);
        console.log(`Comet: phase=${statusData.comet.phase || 'none'}, change=${statusData.comet.change || 'none'}, fastPath=${statusData.comet.fastPath}`);
        console.log(`Specs: ${statusData.specsCount} active contracts in .trellis/spec/`);
        console.log(`Notes: ${statusData.notes.proposedCount} proposed, ${statusData.notes.implementedCount} implemented`);
        console.log(`Claims: ${activeClaims.length} active lease(s)`);
        for (const c of activeClaims) {
          console.log(`  - [${c.workerId}] paths: ${c.paths.join(', ')}${c.resources?.length ? ` (resources: ${c.resources.join(', ')})` : ''}`);
        }
        console.log('Handoff:');
        console.log(`  Goal:    ${statusData.handoff.goal || 'n/a'}`);
        console.log(`  Status:  ${statusData.handoff.status || 'n/a'}`);
        console.log(`  Blocker: ${statusData.handoff.blocker}`);
        console.log(`  Next:    ${statusData.handoff.next}`);
      }
      return { exitCode: 0, data: statusData };
    }

    case 'start': {
      const taskDesc = args.slice(1).filter(a => !a.startsWith('--')).join(' ') || 'Routine development task';
      const comet = readCometContext(root);
      const specs = getSpecCount(root);
      const handoff = getLatestHandoff(root);
      const anchorsRes = checkSymbolAnchors(root);
      const staleAnchors = (anchorsRes.staleAnchors || []).slice(0, 5);

      let tier = 1;
      let tierName = 'Tier 1 (轻量日常)';
      let instruction = '零流程仪式，直接修改代码与单测，本地验证通过即完结，不创建 Note 或 Change。';

      if (/架构|接口|契约|格式|通信|重构|存储|协议|schema|architecture|contract|refactor|migration/i.test(taskDesc)) {
        tier = 2;
        tierName = 'Tier 2 (架构决策 Note + 双轨治理)';
        instruction = '建议使用 write-notes-like-deepseek 撰写或就地更新 Note，记录真实备选与代价；涉及重构与修复必须声明双轨治理（修复轨 + 退役轨）。';
      } else if (/大型|并行|编排|多智能体|长程|跨工作树|supervisor|multi-agent|orchestrat|feature/i.test(taskDesc)) {
        tier = 3;
        tierName = 'Tier 3 (Comet Native + 多智能体编排)';
        instruction = '建议显式唤醒 Comet Native (Shape -> Build -> Verify -> Archive)。';
      }

      // 1. Active Comet change
      const activeChangeInfo = comet.change
        ? `${comet.change} (阶段: ${comet.phase || 'none'})`
        : '无';

      // 2. Recall hits (top 5) if task provided
      let recallHits = [];
      if (taskDesc && taskDesc !== 'Routine development task') {
        try {
          const recRes = currentDocumentHits(taskDesc, root);
          recallHits = (recRes.hits || []).slice(0, 5).map(h => ({
            path: h.path,
            line: h.line,
            title: h.title,
            state: h.identity?.state || 'doc',
            isRejected: h.identity?.state === 'rejected',
          }));
        } catch {}
      }

      // 3. Tier advisory
      const tierAdvisory = comet.change
        ? `存在活动 Comet change "${comet.change}"（阶段: ${comet.phase || 'none'}），建议继续使用 Tier 3 (Comet Native) 推进。`
        : '建议档位自判: Tier 1 (轻量日常，无仪式) | Tier 2 (架构决策，需 Note/双轨治理) | Tier 3 (长程复杂，Comet Native)。';

      const packet = {
        schema: 'threel.start.v2',
        task: taskDesc,
        triage: {
          tier,
          name: tierName,
          instruction,
        },
        activeChange: comet.change || null,
        handoff,
        recallHits,
        staleAnchors,
        advisory: tierAdvisory,
        currentContext: {
          cometPhase: comet.phase,
          activeChange: comet.change,
          specCount: specs,
          latestHandoff: handoff,
        },
      };

      if (jsonOutput) {
        console.log(JSON.stringify(packet, null, 2));
      } else {
        const outLines = [];
        outLines.push('=== Threel Start Context ===');
        outLines.push(`任务描述: ${taskDesc}`);
        outLines.push('');
        outLines.push(`[1] 活动 Comet Change: ${activeChangeInfo}`);
        outLines.push('');

        outLines.push('[2] 最近交接 (.trellis/workspace):');
        if (!handoff.journalFile) {
          outLines.push('  无');
        } else if (handoff.isStructured) {
          outLines.push(`  Goal:    ${handoff.goal || 'n/a'}`);
          outLines.push(`  Status:  ${handoff.status || 'n/a'}`);
          outLines.push(`  Blocker: ${handoff.blocker || 'none'}`);
          outLines.push(`  Next:    ${handoff.next || 'continue with current plan'}`);
          outLines.push(`  Source:  ${handoff.journalFile}`);
        } else {
          outLines.push(`  Source: ${handoff.journalFile}`);
          for (const l of (handoff.rawPreview || '').split('\n').slice(0, 8)) {
            outLines.push(`  ${l}`);
          }
        }
        outLines.push('');

        outLines.push('[3] 相关上下文 (Top 5 命中):');
        if (!recallHits.length) {
          outLines.push('  无检索命中');
        } else {
          for (const hit of recallHits) {
            const tag = hit.isRejected ? '[rejected (已否决)]' : `[${hit.state}]`;
            outLines.push(`  - ${tag} ${hit.path}:${hit.line} ${hit.title ? `(${hit.title})` : ''}`);
          }
        }
        outLines.push('');

        outLines.push('[4] 变更符号锚点 (anchor-stale, 最多 5 条):');
        if (!staleAnchors.length) {
          outLines.push('  无');
        } else {
          for (const s of staleAnchors) {
            outLines.push(`  - ${s.sourceFile}:${s.line} -> ${s.target} (lines ${s.lineRange?.[0]}-${s.lineRange?.[1]})`);
          }
        }
        outLines.push('');

        outLines.push('[5] 档位建议 (Advisory):');
        outLines.push(`  ${tierAdvisory}`);

        if (outLines.length > 60) {
          const truncated = outLines.slice(0, 59);
          truncated.push('... (输出已截断至 60 行，请运行 threel recall 或 threel status 查看完整内容)');
          console.log(truncated.join('\n'));
        } else {
          console.log(outLines.join('\n'));
        }
      }
      return { exitCode: 0, packet };
    }

    case 'verify': {
      console.log('=== [1/6] Verifying Agent Notes ===');
      const notesRes = verifyNotes(root);
      if (notesRes.warnings?.length) {
        for (const w of notesRes.warnings) {
          console.warn(`WARNING: [legacy-note] ${w.file}: ${w.message}`);
        }
      }
      if (!notesRes.passed) {
        console.error('FAILED: Agent Notes verification failed.');
        console.error(JSON.stringify(notesRes, null, 2));
        return { exitCode: 1, error: 'verify-notes failed' };
      }
      console.log('PASS: Agent Notes verified.');

      console.log('=== [2/6] Checking Cross Links ===');
      const docs = currentDocuments(root);
      const linksRes = checkLinks(docs, root);
      if (linksRes.warnings?.length) {
        for (const w of linksRes.warnings) {
          console.warn(`WARNING: [foreign-absolute-path] ${w.file}:${w.line}`);
        }
      }
      if (!linksRes.passed) {
        console.error('FAILED: Cross link check failed.');
        console.error(JSON.stringify(linksRes, null, 2));
        return { exitCode: 1, error: 'check-cross-links failed' };
      }
      const warnPart = linksRes.warningCount ? `, ${linksRes.warningCount} foreign-absolute-path warning(s)` : '';
      console.log(`PASS: ${linksRes.checked} link(s) checked across ${linksRes.files} document(s), ${linksRes.errorCount ?? 0} error(s)${warnPart}.`);

      console.log('=== [3/6] Checking Symbol Anchors & Complexity ===');
      const anchorsRes = checkAnchors(root);
      if (anchorsRes.complexity?.warnings?.length) {
        for (const w of anchorsRes.complexity.warnings) {
          console.warn(`WARNING: [complexity] ${w.file}: ${w.message} (${w.lines} lines)`);
        }
      }
      if (anchorsRes.staleAnchors?.length) {
        for (const s of anchorsRes.staleAnchors) {
          console.warn(`WARNING: [anchor-stale] ${s.sourceFile}:${s.line} Code-Anchor ${s.target} body modified (lines ${s.lineRange?.[0]}-${s.lineRange?.[1]}). Run 'threel anchor refresh' to update.`);
        }
      }
      if (!anchorsRes.symbolAnchors.passed) {
        console.error('FAILED: Dangling symbol anchor(s) detected (dead links).');
        console.error(JSON.stringify(anchorsRes.symbolAnchors.errors, null, 2));
        return { exitCode: 1, error: 'check-anchors failed' };
      }
      console.log(`PASS: Note anchors and ${anchorsRes.symbolAnchors.checked} symbol anchor(s) verified; complexity within budget.`);

      console.log('=== [4/6] Checking Sanitization & Anti-Leak ===');
      const sanitRes = checkSanitization(root);
      if (sanitRes.mode === 'warn' && sanitRes.warnings?.length) {
        console.warn(`WARNING: [sanitization] 命中脱敏规则（模式: warn，共 ${sanitRes.hitFiles} 个文件，${sanitRes.totalHits} 处匹配）：`);
        for (const hit of sanitRes.warnings.slice(0, 10)) {
          console.warn(`  - ${hit.file}:${hit.line}`);
        }
      }
      if (!sanitRes.passed) {
        console.error('FAILED: Sanitization leak check failed.');
        console.error(JSON.stringify(sanitRes, null, 2));
        return { exitCode: 1, error: 'check-sanitization failed' };
      }
      console.log(`PASS: ${sanitRes.checkedFiles} file(s) sanitized.`);

      console.log('=== [5/6] Checking Project Docs Hygiene ===');
      // Note: 融合 project-docs 文档收敛与结构卫生检查 见 .agents/notes/implemented/process/2026-11-27-project-docs-integration.md
      const docsRes = checkDocsHygiene(root);
      if (docsRes.mode === 'off') {
        console.log('SKIP: Project docs hygiene check disabled (mode: off).');
      } else {
        if (docsRes.warnings?.length) {
          console.warn(`WARNING: [docs-hygiene] 命中文档卫生规则（模式: warn，共 ${docsRes.warnings.length} 处）：`);
          for (const d of docsRes.warnings.slice(0, 15)) {
            console.warn(`  - ${d.path}:${d.line} [${d.rule}] ${d.message}`);
          }
        }
        if (!docsRes.passed) {
          console.error('FAILED: Project docs hygiene check failed.');
          console.error(JSON.stringify(docsRes.errors, null, 2));
          return { exitCode: 1, error: 'check-docs-hygiene failed' };
        }
        console.log(`PASS: ${docsRes.checkedFiles} project doc(s) checked (mode: ${docsRes.mode}, ${docsRes.warnings.length} warning(s)).`);
      }

      console.log('=== [6/6] Running Threel Workflow Regression Tests ===');
      const testsDir = path.join(root, '.agents/tests');
      const selfTestFile = path.join(testsDir, 'threel.test.mjs');
      let testTargets = [];
      if (fs.existsSync(selfTestFile)) {
        testTargets = [selfTestFile];
      } else {
        const pkgFile = path.join(root, 'package.json');
        if (fs.existsSync(pkgFile)) {
          try {
            const pkg = JSON.parse(fs.readFileSync(pkgFile, 'utf8'));
            const script = pkg?.scripts?.['test:workflows'];
            if (typeof script === 'string' && !/\b(?:threel\s+verify|verify:workflows)\b/.test(script)) {
              const matches = script.match(/[^\s"']+\.test\.[cm]?js/g) || [];
              testTargets = matches
                .map(rel => path.resolve(root, rel))
                .filter(full => fs.existsSync(full));
            }
          } catch {}
        }
        if (!testTargets.length && fs.existsSync(testsDir)) {
          testTargets = fs.readdirSync(testsDir, { withFileTypes: true })
            .filter(ent => ent.isFile() && /\.test\.[cm]?js$/.test(ent.name))
            .map(ent => path.join(testsDir, ent.name))
            .sort();
        }
      }

      if (testTargets.length > 0) {
        const testRes = spawnSync(process.execPath, ['--test', ...testTargets], {
          cwd: root,
          encoding: 'utf8',
          windowsHide: true,
          timeout: 120_000,
          env: process.env,
        });
        if (testRes.stdout) process.stdout.write(testRes.stdout);
        if (testRes.stderr) process.stderr.write(testRes.stderr);
        if (testRes.status !== 0) {
          console.error(`FAILED: Threel test suite exited with code ${testRes.status}.`);
          return { exitCode: testRes.status ?? 1, error: 'test:workflows failed' };
        }
        console.log('PASS: All Threel workflow tests passed successfully.');
      } else if (path.resolve(root) === path.resolve(projectRoot)) {
        console.error('FAILED: missing regression test suite in project root: .agents/tests/');
        return { exitCode: 1, error: 'missing regression test suite' };
      } else {
        console.log('SKIP: No regression tests file in target root.');
      }

      console.log('\n>>> All Threel verification checks PASSED (exit code 0). <<<');
      return { exitCode: 0 };
    }

    case 'claim': {
      return runClaims(args.slice(1), root, { json: jsonOutput });
    }

    case 'anchor': {
      const sub = args[1];
      if (sub === 'refresh') {
        const target = args.slice(2);
        if (!target.length) {
          console.error('Usage: threel anchor refresh <note-path|--all>');
          return { exitCode: 1, error: 'missing target' };
        }
        const res = refreshAnchors(target, root);
        if (jsonOutput) {
          console.log(JSON.stringify(res, null, 2));
        } else {
          console.log(`PASS: Code-Anchor @hash 刷新完成（共更新 ${res.count} 处锚点）：`);
          for (const u of res.updates) {
            console.log(`  - ${u.file}: ${u.target}#${u.symbol} -> @${u.newHash}${u.oldHash ? ` (was @${u.oldHash})` : ' (new)'}`);
          }
        }
        return { exitCode: 0, data: res };
      }
      console.error(`Unknown anchor subcommand: ${sub}`);
      console.error('Usage: threel anchor refresh <note-path|--all>');
      return { exitCode: 1, error: 'unknown anchor subcommand' };
    }

    case 'recall': {
      const query = args.slice(1).filter(a => !a.startsWith('--')).join(' ');
      if (!query) {
        console.error('Usage: threel recall <query> [--history]');
        return { exitCode: 1, error: 'missing query' };
      }
      const script = path.join(root, '.agents/scripts/recall-context.mjs');
      const child = spawnSync(process.execPath, [script, ...args.slice(1)], {
        cwd: root,
        encoding: 'utf8',
        windowsHide: true,
        stdio: 'inherit',
      });
      return { exitCode: child.status ?? 0 };
    }

    case 'init': {
      if (!installThreel) {
        console.error('threel init 只能在 threel 源码仓库中运行，请用源码仓库的 bin/threel.mjs init --target <dir>');
        return { exitCode: 1, error: 'threel init is only supported from source package' };
      }
      const targetIdx = args.indexOf('--target');
      const targetRoot = targetIdx !== -1 ? args[targetIdx + 1] : args.find(a => !a.startsWith('--') && a !== 'init');
      const dryRun = args.includes('--dry-run');
      const includeAuxiliarySkills = !args.includes('--core-only');
      const forceDocs = args.includes('--force-docs');
      const result = installThreel({ targetRoot, dryRun, includeAuxiliarySkills, forceDocs });
      console.log(JSON.stringify(result, null, 2));
      return { exitCode: 0, result };
    }

    case 'global-setup': {
      if (!runGlobalSetup) {
        console.error('threel global-setup 只能在 threel 源码仓库中运行，请用源码仓库的 bin/threel.mjs global-setup');
        return { exitCode: 1, error: 'threel global-setup is only supported from source package' };
      }
      const homeIdx = args.indexOf('--home');
      const home = homeIdx !== -1 ? args[homeIdx + 1] : undefined;
      const apply = args.includes('--apply');
      const remove = args.includes('--remove');
      const result = runGlobalSetup({ home, apply, remove });
      console.log(JSON.stringify(result, null, 2));
      return { exitCode: 0, plan: result, result };
    }

    case 'doctor': {
      if (!runDoctor) {
        console.error('threel doctor 只能在 threel 源码仓库中运行，请用源码仓库的 bin/threel.mjs doctor');
        return { exitCode: 1, error: 'threel doctor is only supported from source package' };
      }
      const homeIdx = args.indexOf('--home');
      const home = homeIdx !== -1 ? args[homeIdx + 1] : undefined;
      const report = runDoctor({ home });
      console.log('\n=== Threel Doctor System Health Check ===');
      for (const check of report.checks) {
        const tag = check.status === 'PASS' ? ' PASS ' : (check.status === 'WARN' ? ' WARN ' : ' NOTICE ');
        console.log(`[${tag}] ${check.name}: ${check.message}`);
      }
      console.log('========================================\n');
      return { exitCode: 0, report };
    }

    default: {
      console.log(`Unknown threel command: ${command}`);
      console.log('Available commands: start, status, verify, recall, claim, anchor, init, global-setup, doctor');
      return { exitCode: 1 };
    }
  }
}

function resolveRealPath(targetPath) {
  try {
    return fs.realpathSync(targetPath);
  } catch {
    return path.resolve(targetPath);
  }
}

export function isMainModule(argv1 = process.argv[1], metaUrl = import.meta.url) {
  if (!argv1) return false;
  const argvReal = resolveRealPath(argv1);
  const selfReal = resolveRealPath(fileURLToPath(metaUrl));
  return process.platform === 'win32'
    ? argvReal.toLowerCase() === selfReal.toLowerCase()
    : argvReal === selfReal;
}

if (isMainModule()) {
  runThreel(process.argv.slice(2)).then(res => {
    process.exitCode = res.exitCode;
  });
}
