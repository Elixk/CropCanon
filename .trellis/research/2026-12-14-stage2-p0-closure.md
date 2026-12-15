# CropCanon 阶段 2 P0 收口：#61 正式入库、备份真机恢复演练、#48/#56 评估与代码基线对齐

- **核验时间**：`2026-12-14 20:54 CST`（全部指标均为当次实机核验 `VERIFIED`）
- **在线基线**：`cropcanon-stage-app:qa-1213-r14`、`cropcanon-stage-docreader:qa-1213-r8`、`cropcanon-stage-frontend:qa-1212-r7`（11 容器全 `healthy`，`linux5` 双 RTX 4090 显存占用 `0 MiB`，`mac2` 双服务连续稳跑 9 天 20 小时+）

---

## 1. `#61`（《Modern Sugarcane Diseases》）正式入库闭环（`VERIFIED`）

- **正式库文档**：知识库 `甘蔗书籍`（`64316413-cb94-4ace-8f6d-ecb6e72b20b0`，已绑定 `甘蔗科研问答` 智能体），新文档 ID `b7c688cf-5874-4443-8e51-48e8acb24af8`（文件名 `Modern Sugarcane Diseases.pdf`），耗时 `247.4s` 原生解析与 `mac2` 2048 维向量化完成；原件鉴权下载 SHA-256（`5a582123...392c46b`）与 MD5（`a029ac40...1d4e219b0`）三端 100% 匹配。
- **离线页码补齐**：对新文档全部 `1,491` 条原生切片运行 `scripts/book_page_candidates.py` 同源算法，无冲突补回 **`100`** 条精确页码定位（`existing=1358, candidate=100, cross_page=20, insufficient=13, order_conflict=0`），`partial=true` 零伪造 BBox。
- **补充切片重建**：以全新 UUID 在正式文档下重建第 230 页图注（`ccfe9765-9846-4a05-a576-b982ee5fb25b`，`Fig. 2.37`/`2.38`）与第 430 页 `Table 3` 含全部 11 个核验比较符（`b680c915-a916-47f6-9f3b-ea04e874c86e`）及对应 `mac2` 2048 维向量（未照搬隔离库任何 ID）。
- **最终数据态**：`1,493` 切片 / `1,493` 向量（`min_dim = max_dim = 2048`，0 孤立）、`1,460 / 1,493` 切片具定位（`97.79%`）、覆盖 `416 / 439` 页（`94.76%`）；第 274–295 页全彩图版页 50/50 图注核实完整无缺；全书另记录 71 条切片含符号字体控制字符（`\x01` 63 处为 `°`、`\x04` 37 处为 `·`、`\x05` 4 处为 p.426–437 `50 ± 0.5 °C`），不含其余 `\x06/\x07` 比较符错误。
- **风险标记解除与双模式验证**：
  - 解除前默认模式 6 探针 `0/6` 命中、审计模式 `6/6` 第 1 名；
  - 按 `internal/cropcanon/quarantine/quarantine.go` 的 `ApplyToKnowledge` 契约同步清理 `chunks.tag_id`、`embeddings.tag_id`、`knowledges.metadata.parse_risk=false` 并**删除 `quarantine_tag_id`**（原 3 条 `risk_reasons` 移存至 `resolved_risk_reasons` 保留审计轨迹）；
  - 解除后正式库 `甘蔗书籍` 默认模式 6 组活体探针（前段 p.30、中段 p.198、新修页码 p.301、后段 p.374、p.230 图注、p.430 Table 3）**`6/6` 以 `1.0` 分命中第 1 名且页码精确匹配**；正式 `甘蔗书籍` 库更新为 **`7/7` 完成、`0` 风险**；隔离库原件（`13f647a6-...`）保持 `parse_risk=true` 与默认 0 命中。
- **远端审计与回滚资产**：`/data/cropcanon-v2/ingest/book-061-formal-v1/`（`upload.json`、`candidates.jsonl`、`rollback-locators.jsonl`、`supplement.json`、`risk-clearance.json`，权限 `0600`）。

---

## 2. 最新每日备份（`daily-20261213T192001Z`）隔离恢复演练（`VERIFIED`）

- **数据库全量真机恢复**：一次性无网隔离容器 `paradedb/paradedb:v0.25.11-pg17` 实测 `pg_restore --exit-on-error` **`0` 错误通过**，耗时 **`111s`**；还原计数与 `OK.json` 1:1 吻合：`knowledges=1,475`、`chunks=151,617`、`embeddings=151,617`（全 `2048` 维）、`knowledge_bases=11`、`users=2`、`models=5`；成功重建 `embeddings_embedding_idx_2048`（`1,181 MB`）与 `embeddings_search_idx`（`80 MB`）；抽检 `#61` 隔离件 `1,492` 切片、`#54` 正式件 `6,312` 切片、PaperPipe 文档 `21` 篇全部吻合；演练容器已销毁归零。
- **其他备份件校验**：`config.aesgcm` 内存解密验证通过，`.env`、`docker-compose.yml`、`llm-bridge.conf` 三份配置与线上 SHA-256 3/3 一致；`graph.json`（`322` 节点、`4` 边）、`duckdb`（`6` 表 `524` 行）、`minio`（`5,315` `xl.meta` 对象，抽检 5/5 哈希匹配线上）全部完整。
- **演练实证沉淀的三条灾备恢复硬要求（Runbook 避坑）**：
  1. 目标库必须使用 `CREATE DATABASE <db> TEMPLATE template0;` 创建（否则 ParadeDB 镜像预建的 `paradedb` schema 会与 `pg_restore --exit-on-error` 冲突）；
  2. 恢复目标 Postgres 容器必须配置 `--shm-size=4g` 或更大（PG17 并行重建 15 万条 2048 维 HNSW 索引约需 `2.14 GiB` `/dev/shm`，`1g` 会报 `No space left on device`）；
  3. Python `hashlib.scrypt` 解密 `config.aesgcm`（`N=32768, r=8, p=1`）须显式传 `maxmem=64*1024*1024`。

---

## 3. `#48` 与 `#56` 嵌入文字质量只读评估（`VERIFIED`）

两本书均已在 `docreader:qa-1213-r8` 上线后经 `_usable_scan_review_text` 提取出高质量可读正文（目前保留在 `甘蔗书籍隔离验收库`、`parse_risk=true`）：

| 编号 | 书名 | 页数 | 切片（正文/总计） | 文本留存（切片/pdftotext） | 控制符 / PUA | 定位页覆盖 | P1 恢复建议 |
|---|---|---:|---:|---:|---:|---:|---|
| **#48** | *Sugarcane Pests and Diseases* (T.V. Sathe) | 189 | `344 / 345` | `155K / 191K`（`172` 文本页 0 漏提） | `0 / 0` | `189 / 189`（100%） | 零付费 OCR；抽检数字表格与偶发大小写 OCR 瑕疵（如 `PeSts`）后即可评估正式入库 |
| **#56** | *Diseases of Sugarcane: Major Diseases* (C. Ricaud et al.) | 412 | `2,179 / 2,183` | `979K / 1,036K`（`94.5%`，`386` 文本页 0 漏提） | `0 / 0` | `412 / 412`（`399` 正文页） | 出版级干净嵌入文字，零付费 OCR；抽检少量关键表格与图版页后优先晋升正式库 |

---

## 4. 本地代码与线上基线对齐（`VERIFIED`）

- 本地修改/新增的 70 个 Go 业务与测试文件与线上 `r14` 源码副本 `0` 差异；`docreader/parser/pdf_parser.py` 与运行中 `cropcanon-stage-docreader:qa-1213-r8` 哈希完全一致；27 个前端源文件对应线上 `cropcanon-stage-frontend:qa-1212-r7`（且 9 套前端单测 `59/59`、离线 Python 脚本单测 `14/14` 全过）。
- 已清理临时 `frontend/dist-qa1212r5/` 与 `dist-qa1212r7/` 至回收站，并通过全量 108 文件隐私扫描（0 命中）后完成 5 笔模块化本地提交（`517ccc0e0`..`1b92c019d`，未 `git push`；未跟踪的 `docs/comet/archive/2026-12-01-cropcanon-platform-v1/comet-state.yaml` 保持不提交）。

---

## 5. 续推成果：正式甘蔗书籍 9/9 全覆页码、`sourceloc` 根因修复与全站智能体对齐（`2026-12-14 21:14 CST VERIFIED`）

1. **旧书正式库页码缺口批量补齐**：对已有正式库书籍运行 `book_page_candidates` 并留存 `0600` 回滚记录（`/data/cropcanon-v2/ingest/book-{055,051,058}-formal-v1/`）：
   - `#55`：补回 `+624` 条切片定位，页码覆盖率由 `62.5%`（`197/315` 页）跃升至 **`94.92%`**（`299/315` 页，`1,742/1,887` 切片）；
   - `#51`：补回 `+24` 条（`2,119/2,125` 切片 `99.72%`，`444/449` 页）；`#58`：补回 `+7` 条（`1,620/1,625` 切片 `99.69%`，`276/276` 页 `100%`）。
2. **`#56` 与 `#48` 质量深查及正式晋升（正式 `甘蔗书籍` 7 → 9 本，0 付费 OCR）**：
   - `#56`（`792a9bc2-a09a-4e89-a33f-e1e714394226`，*Diseases of Sugarcane: Major Diseases*）：`2,206/2,206` 切片与 2048 维向量（`412/412` 页 `100%` 定位），混合大小写瑕疵率仅 `0.018%`，默认模式 3/3 第 1 名（`score 1.0`）；
   - `#48`（`022c0150-0bc3-476a-8c19-c0fa6c95690e`，*Sugarcane Pests and Diseases*）：`353/353` 切片与 2048 维向量（`189/189` 页 `100%` 定位），瑕疵率 `0.141%`，默认模式 3/3 第 1 名（`score 1.0`）；
   - 隔离验收库原件均保持 `parse_risk=true` 不动，审计与回滚记录存于 `/data/cropcanon-v2/ingest/book-{056,048}-formal-v1/promotion-audit.json`。
3. **长书掉页码架构根因修复（`9b9d14972`）**：定位并修复 `internal/sourceloc/remap.go` 的 `RemapBlocks`：未改写行经 `matchLines` + 逐字符全等校验直接保真映射（保留原 `bbox`/`page`），仅对触及图片 URL/表格改写的行在相邻锚点局部窗口内运行 `Align`，彻底杜绝单调 `cursor` 跨页跳越丢定位且零比例插值；在断网 Linux 容器通过 `internal/sourceloc` 29/29、 `internal/cropcanon/agristats` 全套及 `internal/application/service` 跨包 `-race` 回归（待下次发版 `app:qa-1214-r15` 生效）。
4. **全站默认模型与智能体配置对齐**：备份原配置至 `/data/cropcanon-v2/ingest/agent-settings-backup-20261214.json`（`0600`），将租户 `default-settings`（含原指向断连 `:18190` 的 `utility_model_id`）、默认 `KnowledgeQA` 模型标记以及 `Agronomy Research QA` / `Smart Reasoning` / `ParseRisk Audit Reviewer` 全部统一绑定至当前可用的 `ds-v4.1-flash`（`eb8321f4-...`）与 `mac2` `Qwen3-Reranker-4B`，并开启 `Agronomy Research QA` 的 `data_analysis_enabled=true` 与 `max_completion_tokens=2048`。`VLLM`（`d50e5652-...`）仍指向断连 `:18190`，留待用户选定本地 `mac2:18080` 或外部视觉模型。

---

## 6. OpenCode Go 模型驱动落地、`app:qa-1214-r15` 发版与全栈端到端验收（`2026-12-14 22:23 CST VERIFIED`）

1. **代码与协议升级**：
   - 更新 `internal/models/providers/opencode_go.go` 默认端点为官方现行 `https://opencode.ai/inference/go/openai/v1`（保留 `opencode.ai/zen/go` 兼容识别），并在 `internal/models/providers/cropcanon_providers_test.go` 补充 URL 自动识别测试；断网 Linux 容器通过 `internal/models/providers` 与 `internal/sourceloc` 跨包 `-race` 回归。
   - 新增版本受控回环中继 `scripts/cropcanon/opencode_relay.py` 与 7 项单元测试 `scripts/cropcanon/test_opencode_relay.py`（7/7 通过）：仅监听 `127.0.0.1:29625`、禁止重定向与外部 URL、严格白名单锁定 `deepseek-v4.1-flash` / `hy4-flash` / `mimo-v2.6-flash`、通过 `urllib.request` 原生遵循宿主系统代理并保留实时 SSE 分块透传、按实测结果保留 `deepseek-v4.1-flash` 的 `reasoning_effort: "none"`（0 思考 token）、5 分钟缓存 `/v1/usage` 配额熔断。
2. **隔离双机通道与 `app:qa-1214-r15` 上线**：
   - `mac2` 部署 LaunchAgent `local.cropcanon.opencode-relay`（`0600` 权限，复用现存 OpenCode Go `provider.key`，凭据绝不出 `mac2`；原 `ocr_relay.py` `:29624` 与 `:18181`/`:18182` 零触碰）。
   - `linux5` 生成专用 `ed25519` 密钥并在 `mac2` `authorized_keys` 强制 `restrict,port-forwarding,command="/usr/bin/false",permitopen="127.0.0.1:29625",from=...`（实测远程命令执行 `rc=1, stdout=0`）；备份 `docker-compose.yml` 至 `docker-compose.yml.bak.pre-opencode-r15` 后上线 `cropcanon-stage-opencode-tunnel`（内网 `http://opencode-tunnel:18195/v1`，未暴露宿主机端口）与离线编译的 `cropcanon-stage-app:qa-1214-r15`（同步上线 `9b9d14972` `sourceloc` 长书页码修复），并执行 `nginx -s reload` 刷新前端上游解析；全部 12 容器 `healthy`、`linux5` 双卡显存 `0 MiB`。
3. **`19522` 模型矩阵、默认槽位与 9 智能体对齐**：
   - 备份原配置至 `/data/cropcanon-v2/ingest/models-agents-backup-20261214-r15.json`（`0600`）；
   - 5 个工作区默认槽位全部落位：`KnowledgeQA` → `deepseek-v4.1-flash`（`cropcanon-e5fa5493947993868cdda1a2e5c4bb85`）、`Utility` → `hy4-flash`（`d2586c1d-c68d-43af-b484-9af0992e7e0c`）、`VLLM` → `hy4-flash`（`d50e5652-cc8e-4ea6-be36-d72c04daca1a`）、`Embedding` → `mac2` `Qwen3-Embedding-8B`、`Rerank` → `mac2` `Qwen3-Reranker-4B`；另登记 `mimo-v2.6-flash`（`bf0a1898-d04b-4723-9b62-c1868e9a6179`）为备选视觉/交叉复核 VLLM，原第三方 `eb8321f4` 保留为非默认备选；
   - 全部 9 个在线智能体同步完成绑定（`builtin-quick-answer` 绑 `hy4-flash`，`甘蔗科研问答` 与其余科研/推理/统计/审计智能体绑 `deepseek-v4.1-flash` + `mac2` Reranker）。
4. **全栈实机端到端验收（`VERIFIED`）**：
   - 模型调试器：`deepseek-v4.1-flash` `3.14s`（`reasoning_len=0`，14 tokens）；`hy4-flash` 标题摘要 `2.60s`（`reasoning_len=0`，62 tokens）；
   - 真实 PDF 视觉 OCR（`#61` 第 430 页 `Table 3` 渲染 JPEG）：`hy4-flash` VLLM `5.28s` 与 `mimo-v2.6-flash` VLLM `21.15s` 双双精确识别标题及 `≤1.0`、`≥2.2`、`100.0%` 等比较符与阈值；
   - 在线科研问答流式验收：`甘蔗科研问答`（`deepseek-v4.1-flash`）`7.63s` 跨书引用 `#61` 与 `#56`（`50±0.5°C` 持续 2 小时 / `50°C` 2–3 小时）且后置核验器判定 **`status: "supported"`（3/3 句全过）**；`AgriStats` 2022 冲突拦截 `0.12s`、2023 巴西总产量确定性返回 **`78259 万吨`**（`0.13s`，附 DuckDB SQL）；`Quick Answer`（`hy4-flash`）`2.82s` 流畅返回；临时测试会话全部删除归零，验收结束后 OpenCode Go `rolling/weekly/monthly` 配额仍为 `0% / 0% / 0%`。

---

## 7. 主 `PaperPipe-V2` 切流独立验收、9 篇漂移文档清理与文档同步（`2026-12-15 08:17 CST VERIFIED`）

1. **双端切流与独立验收**：
   - `mac2` 主 `PaperPipe-V2`（`:8766` + `local.paperpipe.daemon`，`b0492e8`）正式接管 `cane-daily` 推流至 `127.0.0.1:29522` → `甘蔗论文`（`51ed73b6-d244-4821-a454-38239613e8d0`），旧独立 `local.paperpipe.cane-daily` 已确认 `launchctl` 卸载；`icaps2027-crop-pcc` 0 混入；今晨 `07:00 CST` CARSI 服务窗开启后已自动归档 4 篇 Springer/*Sugar Tech* 论文；`linux5` 今日 `03:20 CST` 备份 `daily-20261214T192001Z` `backup_status=ok`，12 容器 `healthy`，GPU 占用 `0 MiB`。
   - 独立抽检新入库 `20f94e43` 与 `5d27d623` 及 `33e22828` 在 `19522` 默认 `hybrid-search` 均命中第 1 名；新入库 `ParseRisk` 论文 `925196c4` 默认检索 `0` 泄漏。
2. **9 篇主题漂移文档带备份清理**：
   - 核查发现 `verify_cropcanon_pdf_body` 将 `body_keywords` 放宽至标题+前两页正文，导致凌晨混入 9 篇标题不含甘蔗的漂移论文（油气开采、斑马鱼胆固醇、口溶膜、反刍饲料、有机全合成等）。
   - 经用户批准后，先备份至 `/data/cropcanon-v2/ingest/cleanup-offtopic-20261215.json`（`0600`，`18,758` 字节），再通过官方 `DELETE /api/v1/knowledge/{id}`（带标题安全守卫）全部删除；删后 4 组漂移检索 `0` 命中、剩余 5 篇今日正宗甘蔗论文均为第 1 名、全站 `1,483` 活跃文档 / `156,241` 切片 / `156,241` 条 2048 维向量严格 1:1（0 孤立）。
3. **无配额上限确认与文档同步**：
   - 用户确认论文下载/推送配额设为无限制；已核实 CropCanon 接收端无日频限流、`/data` 宿主机余量 `86 TB`（租户逻辑限额当前 `10 GiB`、已用 `~114 MiB`），已同步更新 `docs/DEVELOPMENT_RECORD.md` 与 `docs/ops/OPERATIONS_AND_MAINTENANCE_MANUAL.md`，并向 `PaperPipe-V2` 会话输出“放开 `daily_cap=0` + 必须补齐严格 `title_keywords` 过滤”的调整说明。
