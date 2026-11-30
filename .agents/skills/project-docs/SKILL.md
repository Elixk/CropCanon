---
name: project-docs
description: Rules for writing converged project docs (contracts, guides, status, records, findings, archives). Use when creating, rewriting, or reviewing docs/, README, or status pages.
---
<!-- Modified from project-docs-d1127 (MIT, Copyright (c) 2026 mq-yuan) for Threel - 2026-11-27 -->

# Project Docs（项目文档收敛态规范）

文档是后续所有 Agent 与协作者的上下文：只写项目的**收敛态（Converged State）**，不把试错路径、被淘汰猜想与过程流水账写入项目文档。

## 一、六类文档与 Threel 单一事实源映射

| 文档类型 | 核心回答 | 写入方式 | 默认是否必读 | Threel 单一事实源落点 |
| :--- | :--- | :--- | :--- | :--- |
| **Contract（契约）** | 系统必须是什么：接口、不变量、坐标与边界 | 设计变更时**原地重写**，不写运行流水 | 是 | `.trellis/spec/`、`docs/comet/specs/` 或 `docs/contracts/` |
| **Guide（指南）** | 如何使用或运行已实现的功能 | 与对应代码同批次同步更新 | 是 | `README.md`、`docs/guides/` 或 `docs/workflows/` |
| **Status（状态页）** | 当前进行中工作、下一步、阻塞项 | 原地覆写，单屏简短（≤60 非空行） | 是 | 可选 `docs/status.md`（会话交接日志仍写入 `.trellis/workspace/`） |
| **Record（实验/任务记录）** | 单次实验或任务：配置、实测输出、结论 | 结论先行，进行中原地更新 | 按需 | `docs/records/` |
| **Finding（专题发现）** | 跨实验成立的收敛结论 | 简短，按主题命名，每项结论链接证据 | 索引必读，细节按需 | `.trellis/research/` 或 `docs/findings/`（不含 `index.md` / `README.md`） |
| **Archive（归档）** | 应用户要求冻结保存的历史记录与迭代过程 | 只读冻结 | 否（仅用户要求时打开） | `docs/archive/` 或 `docs/comet/archive/` |

## 二、`.agents/notes/` 显式豁免边界

- **普通项目文档（`docs/`、`README.md`、`docs/status.md`）**：只写经讨论或实验收敛后的结论；严禁堆砌 `Update (date):` 追加段落、变更日志、"ruled out / alternatives considered / earlier hypothesis" 等过程章节，除非用户明确要求保留并归入 Archive。
- **架构决策笔记（`.agents/notes/`）显式豁免**：架构取舍记录仍严格遵循 `write-notes-like-deepseek` 规范，**必须保留** `## Alternatives considered`、双轨治理（`Repair Track` / `Retirement Track`）与 `.agents/notes/rejected/` 否决记录，不受上述“禁止备选章节”约束。
- **事实只留一处**：研究材料提供证据，Note 记录取舍，Guide/Contract 陈述现行行为，其他位置只用相对链接引用，不重复复制长段落。

## 三、作用域与原地重写原则

1. **不擅自建树**：仅在项目已有 `docs/` 结构或用户明确要求创建项目文档时应用本目录约定；小项目可只保留 `README.md` 或单个文档。
2. **不改第三方基线代码文档**：为跑对照实验而克隆的第三方代码库不新建文档，也不修改其 `README.md`；对照运行配置与结果记入宿主项目自己的 `docs/records/`。
3. **原地重写（Rewrite, Do Not Append）**：受代码或决策影响的段落应直接重写，使文档读起来像今天刚写成一样；直接删除被取代的旧表述，不靠打“已过时”补丁保留陈旧说法。Git 负责保存历史。
4. **Findings 按主题归档与索引一行结论**：Finding 文件以主题命名（例如 `cache-ttl.md`），而不是按实验编号命名；`docs/index.md`（或 `docs/README.md`）用单行 `[topic](findings/topic.md) - 一句话结论` 列出每篇 Finding，使读者不打开正文即可获得结论。

## 四、状态页纪律（`docs/status.md`）

- 保持单屏可读：**≤60 非空行**（可通过 `.project-docs.toml` 的 `status_max_lines` 或 `.threel/config.json` 的 `docsHygieneConfig.statusMaxLines` 调整）。
- 仅记录当前活跃工作、现态、下一步与阻塞项；已完结条目移出状态页，保留结果至 Record 或 Finding（必要时仅留一条链接）。
- 每条状态必须附带截至日期 `YYYY-MM-DD`（不能是未来日期）与信息来源（如日志、检查点、进程表或用户确认）；严禁把计划态或预期态写成现态。
- 依据状态页行动前先与真实运行态核对；若已过期，先核实并更新状态页。

## 五、阅读隔离与归档横幅（Reading Boundary）

- **入口禁直链归档（`PD001`）**：入口文档（`AGENTS.md`、`CLAUDE.md`、`CLAUDE.local.md`、`.claude/CLAUDE.md`、根目录 `README*.md`、`docs/index.md`、`docs/status.md`）不得直接链接到 `docs/archive/` 或 `docs/comet/archive/` 下的具体归档正文（允许链接到归档目录自身的索引页 `archive/index.md`）。
- **归档首行横幅（`PD002`）**：每篇归档正文（跳过前置 YAML frontmatter 后的首条非空行）必须以 `>` 引用横幅开头，例如 `> Historical, not current guidance, read only when asked.`。
- 除非用户点名或明确要求追溯历史，否则不要主动打开归档目录下的文档。

## 六、完成文档修改前自检与验证

- [ ] 仅写入收敛结论，未将试错流水写入普通文档（`.agents/notes/` 保留备选章节）。
- [ ] 相关段落已原地重写并删除旧说法，无 `Update (YYYY-MM-DD):` 追加堆叠。
- [ ] 若维护了 `docs/status.md`，长度未超 60 非空行且包含有效 `YYYY-MM-DD` 日期与真实来源。
- [ ] `docs/findings/` 下的专题发现已在 `docs/index.md` 以 `[topic](path) - 一句话结论` 登记。
- [ ] 入口文档未直链归档正文，归档文件首行带有 `>` 历史声明。
- [ ] 运行 `threel verify`（内含 `.agents/scripts/check-docs-hygiene.mjs` 对 `PD001/002/003/004/007` 的检查，以及 `check-cross-links.mjs` 死链校验）。
