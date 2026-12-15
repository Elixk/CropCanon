# Journal - cropcanon (Part 1)

> AI development session journal
> Started: 2026-12-12

---



## Session 1: 阶段 2 完整交接至 Codex 6.3-astra
<!-- trellis-session: v=2 fp=3c108f7e3c0ba9f4 -->

**Date**: 2026-12-12
**Task**: 阶段 2 完整交接至 Codex 6.3-astra
**Branch**: `main`

### Summary

完成方案 A（mac2 2048维 Qwen3-Embedding-8B + Qwen3-Reranker-4B，MPS 清理后稳占 24.6 GiB）、阶段 2.1（/data/cropcanon-v2 无损迁盘、CPU 版 GROBID 上线、AgriStats DuckDB 扩充至 6 表 524 行）及阶段 2.2 P0 甘蔗核心全量入库（1,326 篇完成、全站 7 库累计 1,344 篇 / 114,820 条 2048 维切片，linux5 双 4090 显存占用 0 MiB）。2026-12-12 实机全绿复核后向 Codex 6.3-astra 交接 LLM 通道阻塞（方案 A/B/C）、本地 3 处未提交 agristats 改动及阶段 2.2-2.4 路线图。
Topics: [.trellis/research/2026-12-12-stage2-handover-codex.md](../../research/2026-12-12-stage2-handover-codex.md)

### Git Commits

| Hash | Message |
|------|---------|
| `6376dc7ec` | chore(git): ignore machine-local .claude/settings.local.json |

### Status

[OK] **Completed**

### Next Steps

- 1) 由用户拍板 LLM 通道（方案 A/B/C）并活体验通 19522 对话/VLM/Wiki；2) 跑 threel verify 并经确认后提交本地 3 处 agristats 改动；3) 补齐 P0 尾项与 66 本甘蔗书籍，推进 P1 多作物分库、M6 全量评测与阶段 2.4 灰度切流。


## Session 2: 阶段 2 P0 收口：#61 正式入库、备份真机恢复演练与 5 模块本地提交
<!-- trellis-session: v=2 fp=a1cb2fd02f37572d -->

**Date**: 2026-12-14
**Task**: 阶段 2 P0 收口：#61 正式入库、备份真机恢复演练与 5 模块本地提交
**Branch**: `main`

### Summary

完成 #61（Modern Sugarcane Diseases）正式入库、100 条离线页码补齐、p.230/p.430 补充切片重建及合规风险解除（默认模式 6/6 1.0 分第 1 名，正式书籍库 7/7 0 风险）；完成 daily-20261213T192001Z 隔离恢复演练（0 错误 111s 全量还原并沉淀 template0 + 4g shm + scrypt maxmem 三条灾备手册要点）；完成 #48/#56 嵌入文字只读评估与 5 笔模块化本地提交（对齐线上 r14/docreader:r8/frontend:r7，未 push）。
Topics: [.trellis/research/2026-12-14-stage2-p0-closure.md](../../research/2026-12-14-stage2-p0-closure.md)

### Git Commits

| Hash | Message |
|------|---------|
| `1b92c019d` | feat(frontend): add OCR review drawer, operations panel, and CropCanon botanical UI updates |

### Status

[OK] **Completed**

### Next Steps

- 1) 经用户确认后 git push 本地提交；2) 抽检 #56/#48 关键表格与图版页推进零付费 OCR 正式晋升；3) 推进长书页码定位自动集成至解析管线、科研问答综合评测（需用户确认新模型额度）与 #39/#41 小样本 OCR。


## Session 3: 阶段 2 续推：9/9 正式书籍全覆页码、sourceloc 根因修复与全站智能体对齐
<!-- trellis-session: v=2 fp=8c1cf52d07c66a3f -->

**Date**: 2026-12-14
**Task**: 阶段 2 续推：9/9 正式书籍全覆页码、sourceloc 根因修复与全站智能体对齐
**Branch**: `main`

### Summary

补齐 #55(+624)/#51(+24)/#58(+7) 正式库页码，零付费 OCR 正式晋升 #56(412/412页) 与 #48(189/189页) 使正式甘蔗书籍库达 9/9 完成 0 风险；根因修复 internal/sourceloc/remap.go 长书掉页码（29/29 -race 绿灯）；统一对齐租户 default-settings.utility_model_id 与全部 5 个在线智能体至可用 ds-v4.1-flash + mac2 Reranker。
Topics: [.trellis/research/2026-12-14-stage2-p0-closure.md](../../research/2026-12-14-stage2-p0-closure.md)

### Git Commits

| Hash | Message |
|------|---------|
| `9b9d14972` | fix(sourceloc): preserve long-book page locators via exact line pairing and bounded alignment |

### Status

[OK] **Completed**

### Next Steps

- 1) 确认后 git push 本地 8 笔提交并构建上线 app:qa-1214-r15（含 sourceloc 修复）；2) 确认是否补配 VLLM（如 mac2:18080 qwen3.8-27b）及付费模型复测额度；3) 推进 #39/#41 纯扫描件 OCR 试点、历史统计数据替换源及正式端口切流。


## Session 4: OpenCode Go 模型驱动落地、app:qa-1214-r15 发版与全栈端到端验收
<!-- trellis-session: v=2 fp=5b6f379411473225 -->

**Date**: 2026-12-14
**Task**: OpenCode Go 模型驱动落地、app:qa-1214-r15 发版与全栈端到端验收
**Branch**: `main`

### Summary

升级 opencode_go 默认端点至 /inference/go/openai/v1 并新增受控回环中继 opencode_relay.py（7/7 单测）；在 mac2 部署 LaunchAgent（127.0.0.1:29625）及 linux5 强制 command=/usr/bin/false 端口转发容器 opencode-tunnel；离线构建上线 app:qa-1214-r15（同步生效 sourceloc 长书页码修复）；配齐 19522 五大默认槽位与 9 智能体绑定，通过 4 模型调试、#61 第 430 页双视觉 OCR、甘蔗科研问答 3/3 supported 引用核验、AgriStats 2022/2023 及 Quick Answer 实测（测后三档配额仍 0%）。
Topics: [.trellis/research/2026-12-14-stage2-p0-closure.md](../../research/2026-12-14-stage2-p0-closure.md)

### Git Commits

| Hash | Message |
|------|---------|
| `52e3acb0a` | feat(providers,scripts): update OpenCode Go endpoint and add allowlisted loopback relay |

### Status

[OK] **Completed**

### Next Steps

- 按需确认是否 git push 本地 10 笔提交至 origin/main，以及是否开启正式端口 19222 切流或对 #39/#41 开展扫描 OCR 试点。


## Session 5: PaperPipe-V2 cutover verification, off-topic cleanup, and docs sync
<!-- trellis-session: v=2 fp=993bb5861b8d53d7 -->

**Date**: 2026-12-15
**Task**: PaperPipe-V2 cutover verification, off-topic cleanup, and docs sync
**Branch**: `main`

### Summary

Independently verified main PaperPipe-V2 (b0492e8) cutover on 19522, backed up and removed 9 off-topic drifting papers (156,241/156,241 chunks/embeddings parity), confirmed unlimited ingest headroom, and synced CropCanon docs.
Topics: [.trellis/research/2026-12-14-stage2-p0-closure.md](../../research/2026-12-14-stage2-p0-closure.md)

### Git Commits

(No commits - planning session)

### Status

[OK] **Completed**
