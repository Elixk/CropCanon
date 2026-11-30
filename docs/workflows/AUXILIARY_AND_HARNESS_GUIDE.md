# 按需辅助技能与 Harness 治理机制详解

本指南说明 `Workflow Triad` 内置的 16 个按需辅助技能与 11 项 Harness 治理机制何时触发、如何与三工具（`mini-trellis`、`Notes`、`Comet Native`）衔接，以及哪些场景明确不触发。

---

## 一、阶段与辅助技能映射表

| 所处阶段 | 痛点或触发信号 | 推荐加载技能（`.agents/skills/<name>/SKILL.md`） | 产物落点 | 明确不触发（反模式） |
| :--- | :--- | :--- | :--- | :--- |
| **Shape / 动工前** | 需求模糊、充斥“更好/更智能”等不可观测修辞 | 建议用户运行 `/intent-refine` 或 `/task-clarifier` | 更新 Comet `brief.md` 的 `# Outcome` 与 `# Acceptance examples` | 目标与验收已清晰的小范围改动 |
| **Shape / 动工前** | 用户要求深入质询，或多分支设计树存在 `blocking` 未决项 | `grilling`、`grill-with-docs`、`domain-modeling` | 更新 `brief.md`、`CONTEXT.md` 及 `.agents/notes/proposed/` | 仓库代码或配置可直接查明的客观事实 |
| **Shape / 选型前** | 单向门（One-way Door）、高代价迁移、核心架构下注 | 建议用户运行 `/judgment-redteam` | 强反方（Steelman）与前提漏洞写入 Note `## Alternatives considered` | 低风险可逆实现细节、常规库小版本更新 |
| **Shape / Build** | 模块职责混杂、改一处动多处（Shotgun Surgery）、调用方参数与前置心智负担过重 | `codebase-design`（日常默认）；建议用户运行 `/abstraction-uplift`（显式交互辅导） | 模块边界与裁剪决定写入 Note（`architecture` 或 `simplification`） | **严禁将 `abstraction-uplift` 设为每篇 Note 的强制前置步骤** |
| **Build** | 具备明确公开行为接缝（Seam）的新功能实现或行为缺陷修复 | `tdd` | 垂直切片测试与红到绿（Red → Green）证据；纳入 `verificationChecks` | 纯文档、配置文件、样式微调、无行为变更的机械重构 |
| **Build** | 复杂缺陷、偶发 Flaky 故障、性能回退，第一眼看不出根因 | `diagnosing-bugs` | 紧凑变红复现脚本（Tight Red-Capable Loop）+ `.trellis/research/` 根因证据 | 编译器已直接指出行号的语法或类型错误 |
| **Build** | 第三方库适配、跨框架迁移、需要开源已验证实现路径 | `pavedpath-code` | 开源 Issue/PR/源码证据摘要写入 `.trellis/research/` | 项目内部自有业务逻辑 |
| **Verify / 收尾** | 实现完成准备提交或进入独立验收 | `code-review`；建议用户运行 `/neat-freak` | Standards 轴与 Spec 轴独立审查结论；对齐 `AGENTS.md`、`.trellis/spec/` 与代码 | 严禁合并两轴评分以掩盖规格遗漏 |
| **Archive / 交接** | 会话即将达到上下文预算上限、跨 Agent 交接或优化工作流规则 | 建议用户运行 `/session-handoff-prompt`；`writing-for-agents`（Agent 规则）与 `project-docs`（仓库业务文档） | `.trellis/workspace/` 精简交接日志；成对实测验证后的 `SKILL.md`；收敛态 `docs/`、`README.md`、`docs/status.md` 与 `docs/archive/` | 严禁把完整终端日志塞入 `AGENTS.md`，也不得抹除 `.agents/notes/` 的备选与双轨章节 |

---

## 二、三大核心辅助能力执行细则

### 1. 需求质询与红队（Grilling & Red-Teaming）

1. **先分清事实（Facts）与决定（Decisions）**：
   - 仓库现状、已有接口、依赖版本、测试命令属于可调查事实，必须由 Agent 通过代码检索与 `npm run recall:context` 自查解决，严禁抛给用户。
   - 已在历史 Note（`.agents/notes/implemented/`）或当前会话确认过的决定直接沿用，不重复追问。
2. **未知项三级分流**：
   - `blocking`：会实质改变范围、用户可见行为、架构、不可逆成本、验收标准或权威归属 → 暂停受影响分支并提问（附推荐项与理由）。
   - `recommendable`：有清晰优劣的方案选择 → 给出受限选项与明确推荐。
   - `defaultable`：低影响、可逆且符合仓库惯例 → 显式声明所采用的默认值并直接执行。
3. **意图精炼与红队攻击**：
   - 遇到模糊目标时，建议用户运行 `/intent-refine` 追问 XY Problem 与可被第三方独立验证的可观察判据，结果直接写回当前 `brief.md`，不新建平行需求文档。
   - 面对高风险架构决定时，建议用户运行 `/judgment-redteam` 执行“前提崩塌（Premise Collapse）”与“最强反方（Steelman）”推演，将真实反方论点写入 Note 的 `## Alternatives considered`。

### 2. 抽象审查与深模块设计（Abstraction & Deep Modules）

1. **日常工程审查（`codebase-design` + `simplification-checklist.md`）**：
   - 使用深模块词汇表（`module`、`interface`、`depth`、`seam`、`adapter`、`leverage`、`locality`）评估接口杠杆率：小接口隐藏复杂实现为深模块（Deep Module），接口与实现一样复杂甚至仅做透传为浅模块（Shallow Module）。
   - **删除测试（Deletion Test）与双向同等对待**：同等评估 **Lift up（向上提取共享概念）** 与 **Peel off（向下剥离单实现接口、透传层或过度参数化）**。只有一个 Adapter 的 Seam 是假想接缝，优先内联删除。
2. **显式交互辅导（`abstraction-uplift`）**：
   - 原版 `abstraction-uplift` 采用苏格拉底式三阶段提问（画概念图 → 八把刀审查 → 用户自填升级方向与抽象债），禁止直接给重构方案。
   - 因此仅在用户显式要求交互辅导（运行 `/abstraction-uplift`）时触发，**不设为撰写每篇 Note 的前置步骤**。

### 3. 测试驱动开发（TDD）与复现排错（Diagnosing Bugs）

1. **条件化 TDD（`tdd`）**：
   - **先确认接缝（Seam）**：写测试前明确测试挂载的公开接口接缝，不针对内部私有函数或实现细节写测试。
   - **垂直切片（Vertical Slice）**：一次一个接缝、一个失败测试（Red）、一个最小实现（Green），禁止一次性批量先写完所有想象中的测试（Horizontal Slicing）。
   - **反模式拦截**：严禁重算式同义反复断言（Tautological Assertion，即测试把生产代码算式抄一遍）与破坏重构稳定性的内部 Mock。
2. **紧凑复现闭环排错（`diagnosing-bugs`）**：
   - 遇到复杂或偶发 Bug 时，在阅读大片代码猜原因之前，先构建一条**快速、确定、对该 Bug 变红的命令闭环（Tight Red-Capable Feedback Loop）**。
   - 复现后先做**最小化裁剪（Minimise）**，直到剩余每个输入与步骤都是触发故障的承重项，再提出 3–5 个竞争假设做隔离验证，最终将最小复现转化为回归测试。

### 4. 可选外部技能：birdview

Birdview 用于动手编码前的带证据架构图生成、改动范围影响面分析（Change Scope），以及 AI 技能环境冲突与重复触发审计（`skills audit`）。
因其运行依赖 Node.js 与 npm 外部依赖包（如 `ajv`），为保障 threel 框架自身的零外部依赖，threel 默认不打包该技能。需要使用的用户可直接从上游项目单独安装：
- 上游仓库地址：https://github.com/Qiuner/birdview
- 项目介绍页：https://qiuner.github.io/birdview/

---

## 三、从 Harness 生态吸收的十一项协同与治理能力

1. **双轨治理（Dual-Track Governance，源自 `Aegis`）**
   - 适用范围：缺陷修复、架构重构、接口调整、兼容层清理。
   - **修复轨（Repair Track）**：回答真实根因、唯一权威 Owner、最小必要改动、兼容边界与验证方式。
   - **退役轨（Retirement Track）**：默认在同一切片内删除已废弃的旧 Owner、死代码、重复分支与无效 Fallback；若因外部未观测消费方或持久化迁移阻塞暂不能删，必须在 Note 的 `## Consequences` 中登记：`保留对象（Retained Object）`、`保留原因（Retention Reason）`、`观测指标（Observation Metrics）` 与 `退役时机（Retirement Timing）`。
2. **复杂度健康建议（Complexity Advisory，源自 `Aegis`）**
   - 当目标文件已超过 800 行（提示）/ 1200 行（建议关注）时给出 Owner-Fit 建议（`wiring-only`、`move-out/extract-first` 等），作为代码健康度参考，不硬阻断写入。
3. **提示词卫生与原始输入隔离（Prompt Hygiene，源自 `Aegis`）**
   - 终端长输出、测试全量日志、历史会话转录、大文件与搜索结果默认作为“证据候选”留在磁盘或引用中，不原样灌入持久上下文。
   - 注入顺序：先注入结构化摘要（来源、范围、关键事实、行号引用、未验证点）→ 摘要不足时按引用读取最小原文片段。
4. **代码与决策双向锚点（Code Anchors，源自 `Spexcode` + `write-notes-like-deepseek`）**
   - 非平凡架构或反直觉妥协落地后，可在核心源码入口添加 `// Note: <简述> 见 .agents/notes/implemented/<class>/<file>.md`。
   - 支持在 Note 或 Spec 中声明 `Code-Anchor: <file>#<symbol>[@<hash>]`。`threel verify` 自动校验目标文件及导出符号真实存在（缺失判为死链报错），并比对定义体哈希（不一致输出 `anchor-stale` 提示警告，不影响退出码）。可通过 `node bin/threel.mjs anchor refresh <note|--all>` 批量更新回写哈希。
5. **两轴独立代码审查（Two-Axis Review，源自 `Keel` / `mattpocock-skills`）**
   - **Standards 轴**：对照 `.trellis/spec/` 与 Fowler 代码坏味道基线（Mysterious Name、Duplicated Code、Shotgun Surgery、Divergent Change、Speculative Generality、Middle Man 等）。
   - **Spec 轴**：对照 Comet 目标 Spec 与 `brief.md`，核查漏实现、范围蔓延（Scope Creep）与行为偏差。两轴独立呈现，互不抵消。
6. **测试失败铁律与结构化沉淀（Test Failure Iron Law & Encode Lessons，源自 `Aegis` + `Pctack`）**
   - 测试失败时，先对照已确认 Spec 判定是代码实现错误还是测试断言过时；严禁为了变绿而削弱测试断言或迁就错误测试。
   - 同一类错误或人工纠偏出现两次以上时，优先写成确定性检查脚本并入 `verify:workflows`，不靠堆砌散文规则防错。
7. **多智能体写租约登记（Claim Leases，源自 `ccg-workflow` + `Cursor-Orchestrate`）**
   - 多子代理并发协作时，通过 `threel claim add --worker <id> --paths <paths...> [--resources <tokens...>]` 登记租约与路径/资源冲突判定，支持 `claim list` 与 `claim release`；该机制作为多 Agent 协调凭据，不接入 Hook 阻断路径，Hook 始终放行。
8. **Mancode 本地脱敏与防开盒（Sanitization & Anti-Leak，源自 `Mancode`）**
   - 运行 `npm run check-sanitization` 严格扫描全部文档与代码，自动拦截泄露 Windows 本机私有用户目录（`Users/<username>`）或明文私钥/Token，确保协同与开源交付的安全性。
9. **Fast-Path 零子进程快速短路（Zero-Subprocess Fast-Path，源自 `OmO` + `Herduck`）**
   - 在仓库无活动未归档任务时，Hook 在进程内瞬间裁决放行并跳过一切子进程，将日常编辑与并发子代理的开销降至 10ms 以内。
10. **启动上下文包（Start Context Pack）**
   - 运行 `node bin/threel.mjs start [task]` 自动输出 ≤60 行上下文包（含活动 Change、交接四元组、Top 5 检索命中与已否决标记、anchor-stale 变更列表及三档建议），超出自动截断。
11. **项目文档收敛态与结构卫生（Project Docs Hygiene，源自 `project-docs`）**
   - 面向项目业务文档（`docs/`、`README.md`、`docs/status.md`、`docs/findings/`、`docs/archive/`），引导以收敛态原地重写，同时**显式豁免 `.agents/notes/`** 保留 `## Alternatives considered` 与双轨章节。
   - 通过零依赖脚本 `.agents/scripts/check-docs-hygiene.mjs`（接入 `threel verify` 第 `[5/6]` 步）机械检查 `PD001`（入口禁直链归档）、`PD002`（归档首行 `>` 历史横幅）、`PD003`（状态页 ≤60 非空行）、`PD004`（状态页有效 `YYYY-MM-DD` 截至日期）与 `PD007`（Finding 在 `docs/index.md` 单行带结论列出）；支持 `.threel/config.json`（`docsHygiene: 'warn' | 'error' | 'off'`，默认 `'warn'`）与 `.project-docs.toml`。

---

## 四、许可证声明

本项目整体采用 **AGPL-3.0-only** 分发，第三方开源组件许可声明与修改登记详见 [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md) 与 [UPSTREAM_PATCHES.md](UPSTREAM_PATCHES.md)。
