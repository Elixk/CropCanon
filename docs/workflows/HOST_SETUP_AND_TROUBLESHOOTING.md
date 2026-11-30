# 多宿主接入、脚手架安装与排错手册

本手册说明如何将 `Threel`（本地三元协同与多智能体编排工作流包）安装到任意新项目或存量项目中，以及如何在 **OpenAI Codex**、**Claude Code**、**Cursor** 与 **Antigravity** 四个宿主中启用并验证组合 Hook 与全套机械化门禁。

---

## 一、环境前置要求

1. **Node.js `>= 22`**（支持原生运行 `.mjs`、内置测试运行器 `node --test` 及执行 TypeScript 校验脚本）。
2. **Python `>= 3.10`**（供 `.trellis/scripts/add_session.py` 及三宿主 `session-start.py` 使用）。
3. **全局 CLI 工具**（按需使用）：
   - `mini-trellis`：提供 `mini-trellis mem recall / read / doctor`（`recall-context.mjs` 会自动从 `PATH` 解析其入口）。
   - `comet`（`>= 0.5.0`）：提供 `comet native` 与 `comet resume-probe` 命令（项目内已自带 `.agents/skills/comet-native/scripts/` 与 `comet-hook-router.mjs` 自包含运行时 bundle）。

---

## 二、一键安装到目标项目

在 `threel` 项目根目录下执行：

```bash
# 步骤 1：干跑预览（查看将创建、更新或跳过的全部文件路径，不修改磁盘）
npm run install:threel -- --target "D:/workspace/project" --dry-run

# 步骤 2：正式安装（同步核心脚本、四宿主配置、9 个三工具核心技能 + 16 个按需辅助技能）
npm run install:threel -- --target "D:/workspace/project"

# 步骤 3：多宿主全局配置预览（绝不写盘）
node bin/threel.mjs global-setup --dry-run
```

### 安装器安全策略（`scripts/install-threel.mjs`）
- **始终同步（Always Sync）**：`bin/threel.mjs`、`.agents/scripts/*.mjs`、`.trellis/scripts/**`、`.agents/skills/**` 以及 `.codex/`、`.claude/`、`.cursor/` 下的 Hook 脚本与规则、`.agent/workflows/threel.md`。
- **存在即跳过（Seed If Missing）**：`.comet/config.yaml`、`.trellis/config.yaml`、`CONTEXT.md`、`docs/workflows/*.md`。若目标项目已有自定义配置或文档，默认保留不覆盖；如需强制刷新模板文档可追加 `--force-docs`。
- **绝不触碰项目已有知识**：目标项目的 `.trellis/spec/`、`.trellis/research/`、`.trellis/workspace/` 与 `.agents/notes/` 仅确保目录存在，绝不覆盖或删除任何已有文件。
- **项目策略配置（`.threel/config.json`）**：`sanitization`（"warn" / "error"）控制脱敏拦截强度；`docsHygiene`（"warn" / "error" / "off"，默认 "warn"）控制项目文档结构检查级别，并可结合 `.project-docs.toml` 自定义 `status_max_lines`、`exclude` 与 `[paths]`；`legacyNotes` 记录豁免的历史 Note（verify 时只警示不阻断）。公开项目应将 `sanitization` 改为 "error"。

### 在目标项目 `package.json` 中注册脚本

将以下脚本段合入目标项目的 `package.json`：

```json
{
  "scripts": {
    "verify-notes": "node .agents/scripts/verify-notes.mjs",
    "check-cross-links": "node .agents/scripts/check-cross-links.mjs",
    "check-anchors": "node .agents/scripts/check-anchors.mjs",
    "check-sanitization": "node .agents/scripts/check-sanitization.mjs",
    "check-docs-hygiene": "node .agents/scripts/check-docs-hygiene.mjs",
    "test:workflows": "node --test .agents/tests/threel.test.mjs",
    "verify:workflows": "node bin/threel.mjs verify",
    "recall:context": "node .agents/scripts/recall-context.mjs",
    "install:threel": "node scripts/install-threel.mjs"
  }
}
```

并在目标项目根目录的 `AGENTS.md` 与 `CLAUDE.md` 中合入本仓库 `AGENTS.md` 中的受管块（`TRELLIS`、`comet-ambient-resume`、`WORKFLOW-COEXISTENCE`）。

---

## 三、三宿主 Hook 架构与启用方式

项目只安装一个 `PreToolUse` 组合入口：`node .agents/scripts/coexistence-hook.mjs --platform <codex|claude|cursor>`。

### 组合 Hook 执行逻辑
threel 自身严格遵循“**只提供上下文与信息，不拦截 agent 行为**”原则。
1. **解析写入目标（`writeTargets`）**：支持提取 `Write`、`Edit`、`MultiEdit`、`StrReplace`、`apply_patch` 及 `mcp__fastctx__replace` 的全部目标路径。
2. **读取当前 Comet 状态（`readCometContext`）**：
   - 无 `.comet/config.yaml` 或无活动任务时，`fastPath = true`，直接放行，耗时压降至 <10ms。
   - 有活动 Comet 任务时，threel 自身不作任何 deny 拦截，直接透传调用未修改的 Comet 原生 Hook Router，保持 Comet 上游原样守卫行为。
3. **平台协议适配（`routerOutput`）**：针对 Cursor 宿主自动完成协议格式转换（`{"permission": "allow" | "deny"}`），Codex 与 Claude 保持标准透传。

### 各宿主启用注意事项
- **OpenAI Codex（`.codex/hooks.json`）**：
  - 从项目根目录启动 Codex；新增或修改 `.codex/hooks.json` 后，在新会话中输入 `/hooks` 审阅并信任项目 Hook（参考：[OpenAI Hooks 文档](https://learn.chatgpt.com/docs/hooks)）。
- **Claude Code（`.claude/settings.json`）**：
  - 从项目根目录启动 Claude Code，自动加载 `SessionStart` 与 `PreToolUse` Hook，并设置 `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=1`。
- **Cursor（`.cursor/hooks.json` + `.cursor/rules/`）**：
  - Comet 0.5 原生 Router 不包含 `cursor` 平台枚举；`coexistence-hook.mjs` 自动以 `claude` 协议调用 Router，并将输出转换为 Cursor 规范的 `{"permission": "allow" | "deny"}` JSON 及 `exitCode: 0 | 2`（参考：[Cursor Hooks 文档](https://cursor.com/docs/hooks)）。

---

## 四、常见问题与排错（Troubleshooting）

| 现象 | 原因 | 解决方法 |
| :--- | :--- | :--- |
| **`Shape` 阶段写 `.trellis/research/` 被 Comet 拒绝** | `.comet/config.yaml` 缺少 `hook.allow_paths` 配置 | 确认 `.comet/config.yaml` 包含 `allow_paths: [.trellis/research, .agents/notes/proposed]`，且宿主 `PreToolUse` 指向 `coexistence-hook.mjs` |
| **Comet 任务归档后仍无法写 `.trellis/spec/` 或日志** | 旧逻辑仅看 `phase === 'archive'`，未检查 `status === 'done'` | 使用本包 `.agents/scripts/workflow-context.mjs` 的 `isSettled()`，它会在 `status: 'done'` 时立即解除活动限制 |
| **`npm run recall:context` 返回 `incomplete: true`** | 历史语料较多触及 `mini-trellis` 单次文档发现上限 | 属于预期保护行为：`recall-context.mjs` 已自动触发 `currentDocumentFallback` 直接扫描当前有效规范、研究与活跃 Notes；需查历史归档时加 `--history` |
| **`verify-notes` 报错 `Missing required section: ## Alternatives considered`** | `proposed` 或 `implemented` Note 缺少备选方案章节 | 按 `write-notes-like-deepseek` 规范补充 `## Alternatives considered`（若确无备选，保留标题并写 `无。`）；`implemented` 笔记必须将 `## Proposal` 改为现在时的 `## Decision` |
| **`check-cross-links` 报告死链** | 文档中相对路径指向已移动或不存在的文件 | 根据输出的 `file`、`line`、`target` 修正相对链接；代码示例中的伪链接请放在 Markdown 代码围栏（```` ``` ````）内 |

---

## 五、许可证与版权 (License)

本项目整体采用 **AGPL-3.0-only** 分发，第三方开源组件许可声明与修改登记详见 [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md) 与 [UPSTREAM_PATCHES.md](UPSTREAM_PATCHES.md)。
