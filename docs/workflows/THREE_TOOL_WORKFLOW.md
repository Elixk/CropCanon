# 本地三元协同与多智能体编排工作流（Threel）使用与阶段权威说明

目前的设计是：通过 `threel`（CLI `bin/threel.mjs` 与技能 `/threel`）统一驱动三工具闭环与多智能体编排：`mini-trellis` 作为跨会话唯一记忆事实源保存知识，`Notes` 记录工程取舍与双轨治理，`Comet Native` 管理显式启动的正式任务；质询、抽象审查、测试排错与机械化护栏按需辅助。只读分析不会创建文件，所有写入仍受本次用户授权范围约束。

## 1. 默认怎样工作

| 当前需求 | 执行方式 |
| :--- | :--- |
| **普通修复、排版、局部修改** | 运行 `node bin/threel.mjs start` 自动分流为 **Tier 1 (轻量日常)**；零流程仪式，直接修改代码与单测，不创建 Note 或 Change |
| **改变行为、架构、接口、数据格式、流程或测试策略** | 自动分流为 **Tier 2 (架构决策)**；使用 `write-notes-like-deepseek` 记录重要决定，优先就地更新已有 Note；重构与修复同步交代修复轨与退役轨 |
| **需要正式阶段管理、恢复或跨工作树/多智能体并行编排** | 自动分流为 **Tier 3 (Comet Native + 多智能体编排)**；显式启动 Comet Native，可通过 `threel claim` 登记租约协同 |
| **只分析、暂不修改** | 保持只读；保存研究结论至 `.trellis/research/` 需要相应写入授权 |

- **统一启动与分流入口**：调用 `node bin/threel.mjs start [task]` 输出 ≤60 行上下文包（含活动 Change、交接四元组、Top 5 检索命中与已否决标注、变更符号锚点及档位建议）。
- **Fast-Path 快速短路**：无活动 Comet 任务时自动快速短路，Hook 响应压降至 `<10ms`。
- **多代理写租约登记**：通过 `node bin/threel.mjs claim <add|release|list>` 登记 worker 写租约与冲突检测，作为多 Agent 并行编排凭据，不接入 Hook 阻断路径。
- **符号锚点与哈希提示**：支持 `Code-Anchor: path#symbol@<hash>`；符号定义体变动时提示 `anchor-stale`（仅 warning 不阻断 verify），可通过 `threel anchor refresh` 批量回写。
- **轻量检索入口**：需要历史背景时执行 `npm run recall:context -- "主题"`（或 `node bin/threel.mjs recall "主题"`）；输出保留原始来源、生命周期（`sourceIdentity`）和 `mini-trellis` 的展开引用。没有相关问题时不检索，没有可复用结论时不记日志。
- **提示词卫生（Prompt Hygiene）**：长日志、终端输出、检索结果与历史转录默认保留在磁盘或工具引用中，先以“来源 + 范围 + 关键事实 + 行号引用 + 未验证点”摘要进入上下文，仅在验证需要时按需回读最小原文片段。
- **未知项三级分流**：澄清时将未知项分为 `blocking`（实质改变范围、用户可见行为、架构、不可逆成本、验收或权威归属，必须暂停提问）、`recommendable`（有清晰优劣，给受限选项与推荐）、`defaultable`（低影响可逆且符合惯例，显式声明默认值直接推进）。仓库事实由 Agent 自查，已确认决定继续沿用。

## 2. 产物各有归属

| 内容 | 唯一维护位置与责任 |
| :--- | :--- |
| **调查事实、实验或排查证据** | `mini-trellis` 的 `.trellis/research/` |
| **已确认的长期工程约定** | `mini-trellis` 的 `.trellis/spec/` |
| **决定、理由、真实备选及代价** | `Notes`（`.agents/notes/`，有效决定位于 `implemented/`） |
| **当前任务范围、非目标、目标行为** | Comet `brief.md` 与目标 Spec |
| **已发布产品行为** | `docs/comet/specs/` |
| **正式任务阶段、检查收据和验收状态** | Comet Runtime（Markdown 报告由 Runtime 生成） |
| **会话交接** | `.trellis/workspace/` 简短日志，链接原始产物 |

同一决定不复制多份正文。研究材料提供证据，Note 解释取舍，`brief` 引用本次决定；目标 Spec 仍须完整描述目标行为，链接不能替代必需正文。代码与 Note/Spec 之间通过 `Code-Anchor: <file>#<symbol>` 维持强符号级双向锚点，通过 `npm run check-anchors` 进行软体检。

历史任务、提案（`proposed`）、否决方案（`rejected`）、归档报告和过去的 `passed` 均保留来源身份，不能直接充当当前规范或验收结果。

## 3. 按阶段限制修改

| 阶段 | 允许的操作 |
| :--- | :--- |
| **无活动 Change** | 按当前用户授权与各工具原规则正常工作 |
| **Shape** | 调查研究（`.trellis/research/`）、起草合法 `proposed` Note、明确任务目标（`brief` / 目标 Spec） |
| **Build** | 修改源码与测试，同步当前规范（`.trellis/spec/`）、研究、已实现决定（`implemented/`）和日志 |
| **Verify** | 检查源码、规范与 Notes；Comet 原生守卫保持上游行为，threel 自身不拦截 |
| **Archive** | 知识产物由 Runtime 执行归档；归档完成（`status=done`）后再记录最终摘要与归档链接 |

Note 随实现转入 `implemented`；Comet 任务完成不自动归档 Note，决定被新决策完全取代且低参考价值时才按 Notes 规则归档。历史冻结材料继续只读。

- **复杂度健康提示（Complexity Advisory）**：触碰大文件（800+ 行提示、1200+ 行建议关注）给出 Owner-Fit 建议（`wiring-only`、`move-out/extract-first` 等），作为代码健康度参考，不硬阻断写入。
- **双轨治理（Dual-Track Governance）**：缺陷修复、架构重构、接口替换或兼容层迁移必须同步交代**修复轨**（根因、唯一权威 Owner、最小必要改动、验证方式）与**退役轨**（旧 Owner、重复逻辑、临时 Fallback 的同切片清理，或登记保留对象、原因、观测指标与退役时机）。
- **多子任务协同**：Comet Supervisor 并行编排时，单子任务受阻仅标记该 Child `blocked`；多 Agent 使用 `threel claim` 登记租约与排查冲突。

项目 Hook（`.agents/scripts/coexistence-hook.mjs`）无任务时快速短路，有任务时调用未修改的 Comet Router。threel 遵循只提供上下文与信息、不拦截 agent 行为原则。宿主配置与协议细节见 [多宿主接入与排错手册](HOST_SETUP_AND_TROUBLESHOOTING.md)。

## 4. 辅助能力怎样加入

- **需求质询与红队**：用户要求深入质询，或存在影响范围、成本、验收的重要未决问题（`blocking`）时使用模型调用的 `grilling` / `grill-with-docs` 与 `domain-modeling`。若需深度澄清需求、精炼意图或攻击单向门选型，建议用户运行 `/task-clarifier`、`/intent-refine` 或 `/judgment-redteam`。事实由 Agent 自查，已确认决定继续沿用，结果直接更新现有 `brief.md` 与 `CONTEXT.md`，强反方论点写入 Note 的 `## Alternatives considered`。
- **抽象审查**：发现职责混杂、重复变化或调用方负担过高时使用。日常工程审查以 `codebase-design`（深模块、接缝 Seam、深度 Depth、局部性 Locality、删除测试）与 `simplification-checklist.md` 为准，向上提炼（Lift up）与向下剥离（Peel off）同等对待；原版交互辅导建议用户运行 `/abstraction-uplift`，**不设为每篇 Note 的前置步骤**。
- **测试驱动开发（Test-Driven Development，TDD）与复现排错**：`tdd` 适用于需要行为测试的实现与修复，在预确认接缝（Seam）处在 Build 中取得从失败到通过（Red → Green）的证据，**不强制用于所有修改**。复杂或偶发缺陷使用 `diagnosing-bugs`，修改代码前先建立紧凑且对该缺陷变红的反馈闭环并最小化复现场景；外部工程取证使用 `pavedpath-code`。
- **两轴审查、收尾对齐与文档/技能演进**：代码审查按 `code-review` 拆分 Standards 轴与 Spec 轴独立报告；收尾对齐建议用户运行 `/neat-freak`；会话交接建议用户运行 `/session-handoff-prompt`；Agent 规则与 Skill 维护遵循 `writing-for-agents` 成对实测验证棘轮；项目仓库文档（`docs/`、`README.md`、状态页、归档）遵循 `project-docs` 收敛态与原地重写规范（`.agents/notes/` 保留备选章节）。完整触发矩阵见 [辅助能力与治理详解](AUXILIARY_AND_HARNESS_GUIDE.md)。

## 5. 双维验证与提交

验证始终包含两个维度：
1. **工作流机械化全检**：`npm run verify:workflows`（等价于 `node bin/threel.mjs verify`）：串联执行 Notes 原生树/格式/归档校验与双轨检查（`verify-notes`）、跨文档死链扫描（`check-cross-links`）、符号级锚点与复杂度预检（`check-anchors`）、Mancode 本地脱敏防泄漏扫描（`check-sanitization`）、项目文档卫生检查（`check-docs-hygiene`，默认 `warn` 模式）及回归测试套件（`test:workflows`）。verify 仅对 Note 格式/结构损坏、死链、隐私脱敏及配置为 `error` 模式的文档卫生错误报错（exit 1），其他提示不阻断。
2. **任务自身的检查**：验证业务功能、回归或科研协议。

Comet 正式任务将适用检查一并登记到 `verificationChecks`，以当前执行收据和独立只读 Verifier 推进；自报测试结果或历史报告不替代 Runtime 收据。

- **测试失败铁律**：先对照已确认 Spec 判定业务实现错误还是测试期望过时，严禁修改测试以掩盖业务缺陷。同一类错误重复出现两次以上时，优先转化为确定性检查脚本接入 `verify:workflows`，仅把主观判断标准留在 `.trellis/spec/`。
- **版本控制与提交**：`mini-trellis` 的 `session_auto_commit` 保持 `false`；Comet 活动期间不另行提交记忆文件。Note 与对应实现代码在同一批次/提交中从 `proposed/` 转入 `implemented/`。

## 6. 许可证声明

`CropCanon` 本体代码基于 `Tencent/WeKnora v0.9.0` 二次开发，沿用 [LICENSE](../../LICENSE)（MIT）与 [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md) 的第三方许可声明；仓库内用于本地开发的 `threel` 工作流脚手架（`bin/threel.mjs`、`.agents/scripts/`）保留其上游修改与许可登记，详见 [UPSTREAM_PATCHES.md](UPSTREAM_PATCHES.md)。
