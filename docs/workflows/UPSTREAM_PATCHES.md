# 上游补丁与修改登记表 (Upstream Patches)

依据 GNU Affero General Public License v3.0 (AGPL-3.0) 第 5(a) 条及各开源许可证规范，下表完整登记 Threel 对所集成的上游开源项目文件与模块的实质性修改。

| 上游组件 | 被修改文件 / 目录 | 修改内容说明 | 日期 | 对应的回归测试名 |
| :--- | :--- | :--- | :--- | :--- |
| comet-v0.5.2 | .agents/skills/comet/ | 移除冗余的 comet-memory 技能，确立 mini-trellis 为唯一跨会话记忆事实源 | 2026-11 | 核心技能、15 项按需辅助技能与完整使用文档齐备，且移除 comet-memory |
| comet-v0.5.2 (MIT) | .agents/scripts/coexistence-hook.mjs | 增加 Fast-Path 零子进程短路快速检查（概念借鉴自 herduck 独立实现，耗时 <10ms），彻底移除 threel 自有写入拦截死分支，保持上游 Comet Hook 原生透传与中立原则，并适配 Cursor 协议 | 2026-11 | NEW 2: fastPath 在无活动任务时直接短路且跳过子进程、NEW 9: Verify 阶段写知识产物时 threel 自身不返回 deny |
| mini-trellis-v0.3.7 | .agents/scripts/recall-context.mjs | 封装 mini-trellis mem recall CLI，增加中文短语分词降级打分命中、四元组状态归属解析与已否决 Note 独立标签标记 | 2026-11 | 历史语料达到检索上限时，当前资料可直接检索且不伪造 mini 引用、NEW 13: threel start 上下文包输出 <= 60 行且包含全部必选段落 |
| mini-trellis-v0.3.7 | .trellis/scripts/add_session.py | 跨平台 python 命令行调用兼容，放宽文档路径链接校验并支持关联架构笔记 | 2026-11 | 无 |
| mini-trellis-v0.3.7 | .codex/hooks/session-start.py, .claude/hooks/session-start.py, .cursor/hooks/session-start.py | 常驻上下文输出精简至 ≤20 行，注入 threel start/recall/status 命令与产物归属对照表，删除繁琐指令 | 2026-11 | 三个宿主均安装组合 Hook 且 session_auto_commit 保持 false |
| mini-trellis-v0.3.7 | .trellis/scripts/common/developer.py, active_task.py, io.py, session_context.py, get_context.py, init_developer.py | 适配 threel 的项目根目录解析、UTF-8 编码原子写入与 Windows 路径分隔符容错 | 2026-11 | 无 |
| mancode-v0.6.11 | .agents/scripts/check-sanitization.mjs | 提取并改写 mancode 隐私检测规则，实现独立的本机私有用户路径与明文秘钥泄漏全量检查器；支持从 .threel/config.json 读取 error/warn 分级策略并在 warn 模式下安全脱敏展示 | 2026-11 | NEW 7: Mancode 本地脱敏检查拦截私有用户名与明文秘钥泄漏、NEW 30: verify 两项策略（隐私脱敏分级与历史 Note 豁免及 .threel/config.json 生命周期） |
| Spexcode-d1109 | .agents/scripts/check-anchors.mjs, .agents/scripts/anchor-hash.mjs | 适配双向符号级代码锚点扫描与内容哈希校验，实现零依赖括号/正则/缩进扫描器与 anchor refresh 回写更新能力 | 2026-11 | NEW 5: Spexcode 符号级锚点 Code-Anchor: file#symbol 存在与悬空检测、NEW 12: 锚点内容哈希、stale 检测、refresh 与未支持语言处理 |
| Aegis-v2.15.0 | .agents/scripts/check-anchors.mjs | 适配双轨治理（修复轨/退役轨）声明与 800/1200 行代码复杂度预检（调整为 advisory warning，不硬拦截写入） | 2026-11 | NEW 6: Aegis 双轨治理校验与 800/1200 行复杂度仅 warning 不拦截 |
| ccg-workflow-v3.7.4 & cursor-orchestrate-d1011 | .agents/scripts/claims.mjs | 实现基于 JSON 租约的多智能体排他写作用域声明与目录/资源冲突判定，作为独立协作凭据，不接入 Hook 阻断路径 | 2026-11 | NEW 14: threel claim 租约增删查、路径规范化、冲突判定与钩子不拦截 |
| write-notes-like-deepseek-d1023 | .agents/scripts/verify-notes.mjs | 适配 verify 门禁级别拆分，维持 Note 格式错误 exit 1，非阻断性建议不拦截 | 2026-11 | 调用 Notes 原生校验与双向锚点检查通过、NEW 10: verify 级别拆分: 仅 warning 时退出码为 0，死链或脱敏命中时非 0 |
| mattpocock-skills-v1.3.1 | .agents/skills/domain-modeling/ | 引入上游 domain-modeling，将 ADR 目标改写为 `.agents/notes/proposed/` 规范（遵循 write-notes-like-deepseek 标准），保留 GLOSSARY.md 机制 | 2026-11 | NEW 20: 技能清单一致性、跨目录链接与用户调用标志校验 |
| mattpocock-skills-v1.3.1 | .agents/skills/code-review/SKILL.md | 移除不存在的 `/setup-matt-pocock-skills` 引导，改为向用户询问来源 issue/spec | 2026-11 | NEW 20: 技能清单一致性、跨目录链接与用户调用标志校验 |
| compass-skills-v0.3.0 | .agents/skills/task-clarifier/SKILL.md, .agents/skills/session-handoff-prompt/ | 转为用户调用（`disable-model-invocation: true` 与 `allow_implicit_invocation: false`），精简 description，移除不存在的伴随技能依赖 | 2026-11 | NEW 20: 技能清单一致性、跨目录链接与用户调用标志校验 |
| growth-d0904 | .agents/skills/intent-refine/, .agents/skills/judgment-redteam/, .agents/skills/abstraction-uplift/ | 转为用户调用并配套 openai.yaml，description 压缩为单行，将硬编码 Claude 改为宿主中立的 Agent 表达 | 2026-11 | NEW 20: 技能清单一致性、跨目录链接与用户调用标志校验 |
| khazix-skills-d0814 | .agents/skills/neat-freak/ | 转为用户调用，配套 agents/openai.yaml，description 压缩为单行，清理触发词堆叠 | 2026-11 | NEW 20: 技能清单一致性、跨目录链接与用户调用标志校验 |
| pavedpath-code-d0725 | .agents/skills/pavedpath-code/SKILL.md | 精简 description 至 ≤350 字符并明确触发时机，消除同义词堆叠 | 2026-11 | NEW 21: 模型调用技能 description 长度与字符预算断言 |
| project-docs-d1127 | .agents/skills/project-docs/SKILL.md, .agents/scripts/check-docs-hygiene.mjs | 适配 Threel 单一事实源（显式豁免 `.agents/notes/` 的 `## Alternatives considered` 与双轨章，映射 6 类文档至 `.trellis/` 与 `docs/`）；零外部依赖 Node ESM 移植 `PD001/002/003/004/007` 并接入 `threel verify`（默认 `warn`，支持 `warn`/`error`/`off` 与 `.project-docs.toml`）；省略 `PD009`（已由 `check-cross-links.mjs` 覆盖） | 2026-11 | NEW 37: project-docs 融合检查 |
| birdview-v0.4.0 | 无（外部技能） | 不打包；作为可选外部技能，由用户从上游安装（原因：依赖 ajv，threel 保持零外部依赖） | 2026-11 | 无 |
