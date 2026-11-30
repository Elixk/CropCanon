# `CropCanon` 施工进度、变更台账与分阶段回退指南 (`PROGRESS_LOG.md`)

- **记录者**：安钰（Coordinator）
- **起始时间**：2026-11-22
- **协作团队**：Coordinator + `Gemini 4 Hydrogen (XHigh)` 分工子代理
- **安全边界**：本文档严禁写入任何 API Key、主机密码或数据库明文口令；密钥仅保存在目标服务器受控 `0600` `.env` 文件中。

---

## 一、阶段推进台账（实时更新）

| 阶段 | 状态 | 涉及主机与目录 | 回滚锚点与恢复命令 |
|---|---|---|---|
| **阶段 0：原版预备与保护性全备** | `VERIFIED_WITH_FINDINGS` | `linux5:/data/rag/`、`/data/backups/rag/` | Restic `40cf6267` + MySQL `2026-11-21_181041` + ES `snap_20261121_181042` + `/data/rag/backups_local/pre_cropcanon_20261122/` |
| **阶段 1：`mac2` 嵌入/重排服务** | `PAUSED`（已按计划释放资源，可随时重启） | `mac2:~/cropcanon-embed/` | `~/cropcanon-embed/stop.sh` 已执行（释出 `76 GB` 显存与 `99%` GPU 算力）；重拉：`~/cropcanon-embed/start.sh`；彻底清理见 `ROLLBACK.md` |
| **阶段 2：`CropCanon` 隔离底座搭建** | `PASS` | `linux5:/data/cropcanon/` | `docker compose -p cropcanon down -v && rm -rf /data/cropcanon`；应用仓库 `/data/cropcanon/app` commit `8714b02` |
| **阶段 3：多源精华融合与数据导入评测** | `PAUSED_AT_CHECKPOINT`（主库已完成 `10,275` 篇 / `1,559,636` 切片，`processing=0`，待 `linux5` 优化后再续导或重构） | `linux5:/data/cropcanon/{app,sidecar,corpus}/` | `/data/cropcanon` Git `c7d270b`；断点状态 `/data/cropcanon/volumes/ingest_state.json` + `.pause_20261125.bak.json`；说明文档 `/data/cropcanon/PAUSE_CHECKPOINT_20261125.md` |
| **阶段 4：第 1/2 线落地与三线跨 Bench 总对比** | `PASS`（评测与报表闭环，第 1/2 线继续保留于 `linux5` 运行） | `linux5:/data/{rag,ragflow_v1,cropcanon}/` | `Line 1`: Restic `dcb36bae` + `/data/rag/backups_local/`；`Line 2`: `/data/ragflow_v1/` 独立容器组；`Line 3`: `c7d270b` + `/data/cropcanon/bench_eval/three_way_comparison/` |

---

## 二、预检已确认基线事实（2026-11-22 02:00–02:07）

1. **`linux5` (`<linux5-host>`) 原版现状**：
   - `docker-{mysql,es01,minio,redis}-1` 全部 healthy（监听 `127.0.0.1`），Docker 网桥为 `<docker-gateway-ip>/24` + `10.233.0.0/16`。
   - GPU 0（`6,946 / 24,564 MiB`）运行原版 `:6381` `BAAI/bge-m3` 与共存进程 `sugarcane_yield`；GPU 1（`19,793 / 24,564 MiB`）运行 `w1..w8` 与 `sugarcane_yield`。
   - `/data` 剩余 `87 TiB`。
   - `ragflow/` 存在 17 个未提交改动文件（含检索权重、语义重排、前端 `knowledge-base-item.tsx` 等），MySQL 新卷目前仅含 8 篇 `v2_KB_SweetPotato_bgem3_20260430` 试跑记录。
2. **`mac2` (`<mac2-host>`) 现状**：
   - Apple M3 Ultra，32 核，512 GiB 统一内存（`mlx.metal.is_available() == True`，当前空闲内存充裕 > 350 GiB），根盘剩余 `1.8 TiB`。
   - 已有进程：`llama-server` (`<mac2-host>:18080`, `qwen3.8-27b`)、`exo` (`:52415`)、`LM Studio` (`127.0.0.1:41343`)、`plant3d_cluster`、`FlClash`（均严禁触碰）。
   - `ping <linux5-host>` 平均延迟 `0.539 ms`，`https://huggingface.co` 直连返回 `HTTP/2 200`。
3. **`opencode-go` LLM 协议与使用边界**：
   - 端点：`https://opencode.ai/inference/go/openai/v1`；模型 ID：`deepseek-v4.1-flash`（`DeepSeek V4.1 Flash 1017`，支持 `text + image`、1M 上下文、`reasoning_effort: low/high/max`）。
   - 官方约束（`https://opencode.ai/docs/console/go.md`）：必须携带非通用 `User-Agent` 与每对话稳定 `x-opencode-session` 请求头，且存在 5 小时/周/月额度上限；已通过合法单次探针返回 HTTP 200 实证连通（同时注意到默认开启思考会消耗 `completion_tokens`，JSON 抽取/短输出需按需设置 `reasoning_effort: "low"` 与充足 `max_tokens`）。

---

## 三、事件流水账

- **2026-11-22 02:07**：初始化 `CropCanon/ACCEPTANCE.md` 与 `CropCanon/PROGRESS_LOG.md`，待检查 `linux5` `sudo`/Docker 缓存后正式启动阶段 0 保护性备份与团队施工。
- **2026-11-22 02:19**（`ops-legacy-guard`）：阶段 0 保护性全备通过（Restic `40cf6267`、`restic check` 0 错；17 个未提交文件本地冷备校验通过）。原版 `:6381`/`9380`/`9222` 及英文检索均正常；定位出原版对话/跨语言失效根因为库内 DeepSeek 旧 Key (`****572f`) 401 及 IPv6 直连挂起，未擅自改写原版配置，待与用户确认修复/测试策略及 `10,719` 篇全量导入节奏。
- **2026-11-22 02:43**（`mac2-embed-ops`）：阶段 1 完成且双端验收全绿。基于 64 条甘蔗中英文摘要与跨语种 30 候选重排实测，`Qwen/Qwen3-Embedding-8B`（1024 维 MRL，`14.1–36.8 chunks/s`）与 `Qwen/Qwen3-Reranker-4B`（`Mean_NDCG@4=0.8671`，跨语种较 `bge-reranker-v2-m3` 显著更优）已于 `:18181` / `:18182` 稳定服务；`mac2` 剩余可用内存 `226G`，同机既有服务零受影响。
- **2026-11-22 02:48**（`cropcanon-infra`）：阶段 2 完成。语料与 Bench 已 1:1 物理拷贝至 `/data/cropcanon/corpus/`；`WeKnora v0.9.0` 7/7 容器在 `<docker-subnet-a>` 与错位端口 `19222/19380` 全健康；`18090` `opencode-go` (`deepseek-v4.1-flash`) 网关实测返回 200 且连通 `mac2` `:18181/:18182`。`/data/cropcanon/app` 基线提交至 `8714b02`。
- **2026-11-22 05:03–05:15**（`cropcanon-fusion`）：阶段 3 融合模块、6 库 197 篇核心数据入库（`21,753` chunks）、DuckDB 统计引擎、Neo4j 有向图谱与 15 页专题 Wiki 全部完成（Git `047c9dd` -> `41b14b2` -> `6c2d327`）。经针对性并发与页码多样性调优后，同口径 `SugarcaneLit-RAGBench` 30 题实测耗时 `-47.6%`（`6,517.9 ms`）、引用核验率跃升至 `53.8%`（较 `B0` 高 `+38.5 pp`）、页码命中升至 `34.6%`、误拒答降至 `23.1%`、不可答拒答保持 `100%`。
- **2026-11-22 05:24**（`cropcanon-verifier`）：14 项独立只读实机验真全部 `VERIFIED`（0 偏差、0 密钥泄漏、`.env` `600`、`HNSW 0.591 ms`、原版与 `mac2` 既有服务全程零破坏），待用户浏览器手工 Review `19222` 与 `9222`。
- **2026-11-22 12:24**（全量导入升级与原版映射影响核查）：
  - 完成 `CropCanon` 批量入库并发调优（`BATCH_EMBED_SIZE=16`、`CONCURRENCY_POOL_SIZE=12`、`DOCREADER_GRPC_MAX_WORKERS=8`），升级 `rag_pipeline.py` 增加 26 个扩展作物/植物学知识库隔离与跨作物意图路由（`test_fusion_modules.py` `17/17 PASS`）；
  - 补齐 `甘蔗标准政策专利` 至 `156/156`（`0` 错、`4,013` chunks），完成 26 个多作物 `KB_*` 库创建，并在 `linux5` 独立 `tmux cropcanon_full_ingest` 启动剩余 `11,573` 篇全量续导流水线（顺序：`61` 书籍 -> `270` ParseRisk + VLM 修复 -> `1,157` 甘蔗论文 -> `10,085` 多作物论文，Git `5a21b69` / `5d7be33`，0 密钥泄露，当前库内 `294` 文档 / `24,427` chunks 已就绪并持续增长）；
  - 针对 `linux5` 原版重导与 3 个 Bench 映射更新完成代码级影响审计（核实 `AgriLit`/`SugarcaneLit`/`CropBridge` 均冻结引用 `20260430` 旧租户 `c57d4fbe...` 与题目内旧 `ragflow_document_id`/`chunk_id`，原版当前维持只读未动，待用户评估影响后拍板无损映射方案）。
- **2026-11-22 17:34–19:55**（三线并行推进与第 3 线完结）：
  - 放行 `<docker-subnet-b>` 至 `:18090` 网关（`e6c51cf`），拉起三路 `Gemini 4 Hydrogen (XHigh)` 并行专员分头推进原版修复、升级版 `RAGFlow v1.0.0` 部署与 `CropCanon` 闭环收尾；
  - **`line3-cropcanon-finish` 完成交付（`54de16c`）**：在不中断后台 `cropcanon_full_ingest` 前提下，将 Web UI `:19222` 4 内置智能体与 2 新建智能体绑定至 `deepseek-v4.1-flash` + `Qwen3-Reranker-4B`；于 `:18091/mcp` 上线 Streamable HTTP MCP 接入 `builtin-smart-reasoning` 实测调用 DuckDB 统计与融合核验（`18/18` 单测 PASS）；对 2 本超 200MB 扫描大书（460.3 MB / 504.6 MB）逐页 OCR 拆卷入库使 `甘蔗书籍` 达成 `66/66`（74/74 `completed`）；制备 `/data/cropcanon/bench_eval/` 三大 Bench 完整副本（原版零改动）；此时 `ParseRisk_审计隔离库` 已完成 `280/280`，`甘蔗论文` 推进至 `341+`（PG 累计 `902` 篇、`163,318` 切片、`0` 失败）；
  - **`line1-legacy-repair` 与 `line2-ragflow-v1` 推进中**：`line1` 已完成全量冷热备（Restic `dcb36bae` + 本地冷备 + staging DB 测试）与 `OpenAI-API-Compatible` 对话修复，完成 `甘蔗统计数据`(`8/8`)、`甘蔗标准政策专利`(`155/155`)，正在解析 `甘蔗论文`（`247/728`, `0` failed）并已拷贝 `/data/rag/bench_eval_linux5/`；`line2` 已在 `/data/ragflow_v1/`（`<docker-subnet-b>`, `:29222/:29380`）健康拉起 `RAGFlow v1.0.0` 6 容器与 GPU 0 `:26381`（`bge-m3` + `bge-reranker-base`），完成 `甘蔗统计数据`、`bench_eval/` 拷贝及 `甘蔗标准政策专利`（106+/156）入库解析。
- **2026-11-23 02:40–15:05**（三线隔离评测闭环、`DuckDB` 路由修补与三线横向总表落地）：
  - **第 3 线（`CropCanon`）**：完成全部 3 个隔离 Bench 新一轮 `v2` 全量评测（`SugarcaneLit Exp A 725 / Exp B 120`、`AgriLit 600 / 120 / Live`、`CropBridge 200 / 80`）；全库后台推进至 `KB_Grape`（PG 截至 `07:03 UTC` 累计 `512,680` 有效切片，其中 `485,628` 条 [`94.7%`] 含 `source_locators`、`435,429` 条 [`84.9%`] 含 PDF `page`、PDF 切片中 `388,659` 条 [`89.3%`] 同时含 `page`+`bbox`）。实用性实测发现 `stats_engine.py` 在东盟排名、分省别名、年份区间 `BETWEEN` 与 `LIMIT 5` 上存在边界瑕疵（初测 `0.4838`），修复并扩增 `18/18` 单测后提交至 `/data/cropcanon` Git `c7d270b`，重启 `:18091` 复测取得 `STATS-01..08` **`8/8 (1.0000)`、P50 `112.4 ms`**。
  - **第 2 线（`RAGFlow v1.0.0`）**：全量完成 `甘蔗论文 (728)`、`KB_Sugarcane_EN (596/596, 158.5 docs/h)`、`KB_Sugarcane_ZH_CNKI (38/38, 279.2 docs/h)` 与双助手 8 库绑定（`gold_covered=634/634`）；无争用跑通全套 3 个 Bench 与对称 `AgriLit 600/120` 对比；实证 Go XML 解析器对 1 篇 `afchunk.mht` `.docx` 静默输出 `0` 切片，且 `bge-reranker-base` 虽拦截噪声但误丢 `9.39pp` 金标导致检索 MRR 低于纯混合检索（`0.5938 -> 0.5559`）；完成后已自动恢复 `Priority 2..3B`（`KB_Plant_Genomics` 已达 `409+/446`）。
  - **第 1 线（原版修复 `/data/rag/`）**：完成 `甘蔗书籍` (`61/61 <=220MB`, `218,841` chunks；余 `2` 本 ~500MB 超大扫描件留存防 OOM) 与 `KB_Sugarcane_EN` 批 1 (`250/250`, `0` fail, `102.9 docs/h`)，批 2 (`104+/250`) 及后续全量队列在 `tmux line1_full_import` 持续运行；完成 `SugarcaneLit Exp A (725)`、`AgriLit Live` 与 `SugarcaneLit Exp B (120x2)` 评测。
  - **三线总对比落盘**：生成 `/data/cropcanon/bench_eval/three_way_comparison/three_way_summary.{json,md}`（含全量、严格起跑前无时差同金标准交集 `Exp A N=366 [296 docs cutoff] / Exp B N=72 [349 docs cutoff] / AgriLit N=12`、统计实用性 `N=8` 及宿主 RAM/VRAM/吞吐对比：`Line 1 ~417.0 GiB` -> `Line 2 ~25.7 GiB` -> `Line 3 ~9.7 GiB`）。
- **2026-11-25 20:40**（暂停 `mac2` 嵌入/重排服务并固化 `CropCanon` 断点）：
  - **平稳停机顺序**：先向 `linux5` `ingest_corpus.py`（PID `4037481`）发送 `SIGTERM`（2s 退出），待最后在途 `3` 篇文档完成嵌入落盘（`processing` 降至 `0`），备份 `/data/cropcanon/volumes/ingest_state.json` 至 `ingest_state.pause_20261125.bak.json`（`10,238` 条已上传记录）；再执行 `mac2:~/cropcanon-embed/stop.sh` 关闭 `:18181`（`Qwen3-Embedding-8B`）与 `:18182`（`Qwen3-Reranker-4B`）。
  - **资源释放与隔离核验**：`mac2` GPU 利用率由 `99%` 降至 `0%`，`Alloc` 内存释放约 `75.7 GiB`、空闲内存增约 `76.8 GiB`；共存 `:18080` (`HTTP 200`)、`EXO :52415` (`HTTP 200`)、`LM Studio` 及 `linux5` 17 个容器与 `sugarcane_yield`（10 进程）全部正常运行。
  - **断点快照与重续依据**：`cropcanon-postgres` 当前共有 `10,275` 篇 `completed`（含有效切片 `1,559,636` 条）、`42` 篇 `failed`、`0` 篇 `processing`（前 25 个多作物分库全毕，余 `KB_Rice` 完 `99/1,662`，`--dry-run` 确认 `crops` 余 `1,623` 篇待续）；重续说明与一键恢复命令已同时保存至 `linux5:/data/cropcanon/PAUSE_CHECKPOINT_20261125.md`。
