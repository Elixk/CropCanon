# `CropCanon` 优化重构与双机协同实机验收清单 (`ACCEPTANCE.md`)

- **编写者**：安钰（Coordinator）
- **生效时间**：2026-11-22
- **部署目标**：
  - 主计算与存储节点：`linux5`（`<linux5-host>`，Ubuntu 22.04 LTS x86_64，Dual RTX 4090 24 GiB，87.3 TiB `/data` XFS）
  - 向量与重排加速节点：`mac2`（`<mac2-host>`，Apple M3 Ultra，512 GiB Unified Memory，macOS 26.4.1）
  - 大语言模型推理网关：`opencode-go`（`https://opencode.ai/inference/go/openai/v1`，模型 `deepseek-v4.1-flash`）
- **核心安全与验收铁律**：
  1. **原版零破坏原则**：`/data/rag/` 原版服务、数据卷、脚本与同机共存科研进程（`linux5` `sugarcane_yield`、`mac2` `:18080`/`exo`/`plant3d_cluster` 及用户代理）严禁受影响；对原版任何测试或调整前必须先完成并核验完整备份。
  2. **秘密零落盘文档原则**：严禁在本文档、进度日志、Git 仓库或聊天汇报中记录任何主机口令、数据库密码或 API Key 原文。
  3. **真实宿主验收原则**：未在目标真机与真实数据集实测跑通的条目一律标 `NOT_PROVEN`；需用户在浏览器核验的交互视图标注 `REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION`。

---

## 阶段 0：原版 `linux5` RAGFlow 全量备份与无损健康核验

| 编号 | 验收项 | 实机验证命令 / 方法 | 当前状态 | 实测摘要 |
|---|---|---|---|---|
| P0-1 | 触发施工前原版完整灾备快照（MySQL + ES + Restic） | `sudo systemctl start rag-backup.service`；`restic snapshots` 与 `restic check`；MySQL dump `gzip -t` | `PASS` | Restic `40cf6267`（`107.916 GiB`，`restic check` 0 错）；MySQL `rag_flow_2026-11-21_181041.sql.gz` `gzip -vt` OK；ES `snap_20261121_181042` `SUCCESS` |
| P0-2 | 导出原版 `ragflow/` 17 个未提交修改文件与关键脚本独立冷备包 | 在 `/data/backups/rag/` 或 `/data/rag/backups_local/` 保存 `git diff` 补丁、修改文件原件打包与 SHA-256 | `PASS` | `/data/rag/backups_local/pre_cropcanon_20261122/` 已生成（patch + 17 文件 tar.gz + `sha256sum -c` 全通过，无密钥泄露） |
| P0-3 | 原版全链路无损功能验收（`:6381`、`:9380`、`:9222`、`w1..w8`、检索与对话测试） | 调用 `/api/v1/system/healthz`、`/api/v1/datasets`、`v2_KB_SweetPotato` 检索冒烟及对话验证 | `FAIL`（对话密钥失效） | 基础设施、`:6381`/`9380`/`9222`、`w1..w8` 及英文检索（`total=90`）正常；**实测发现旧 DeepSeek Key (`****572f`) 返回 HTTP 401 且直连 IPv6 挂起，对话/摘要/跨语言暂不可用（原版未擅自改动）** |
| P0-4 | 原版关联科研项目（`AgriLit`/`SugarcaneLit`/`CropBridge`）只读兼容性核查 | 确认 `:9380`/`:1200`/`:6381` 端口与文件树零改动，脚本配置路径解析正常 | `PASS_WITH_NOTES` | 端口与 `<legacy_rag_symlink>` 软链兼容；3 个 Bench 默认仍绑定旧 `mac1` tenant (`c57d4fbe...`)、旧 token 与 `/opt/anaconda3/bin/python`，且 `linux5` 新卷暂仅含 8 篇试跑库（`10,719` 篇待按需重导） |
| P0-U1 | 原版 Web UI 人工浏览器确认（`REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION`） | `ssh -L 9222:127.0.0.1:9222 -L 9380:127.0.0.1:9380 <ops-user>@<linux5-host>` 后浏览器实测检索与对话 | `REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION` | — |

---

## 阶段 1：`mac2` 高精度 Embedding + Reranker 服务部署与跨机验收

| 编号 | 验收项 | 实机验证命令 / 方法 | 当前状态 | 实测摘要 |
|---|---|---|---|---|
| M2-1 | 独立虚拟环境与模型落盘（零干扰 `mac2` 既有进程） | `~/cropcanon-embed/` 独立环境就位；`:18080`/`:52415`/`plant3d_cluster`/`FlClash` 进程与内存保持正常 | `PASS`（当前按计划停机待命） | Python 3.12.10 + MPS；`2026-11-25 20:40 CST` 停用 `:18181/:18182` 后 GPU 利用率由 `99%` 降至 `0%`，`Alloc` 释出 `75.7 GiB`、空闲内存增 `76.8 GiB`；`:18080` (`HTTP 200`) / `exo :52415` (`HTTP 200`) / `LM Studio` 完好 |
| M2-2 | 更强多语种科研 Embedding 服务（`:18181`，OpenAI `/v1/embeddings` 兼容） | 本机及 `linux5` 调用 `http://<mac2-host>:18181/v1/embeddings` 实测中英文农学文本向量输出维度一致且批量延迟稳定 | `PAUSED`（前期实测 `PASS`） | `Qwen/Qwen3-Embedding-8B`（`bf16`, MRL `1024` 维，`norm=1.000000`）；跨机 64 条短批 `1.74s`（`36.77 chunks/s`），全摘要 `14.10 chunks/s`；权重缓存保留于 `mac2`，可通过 `start.sh` 随时恢复 |
| M2-3 | 更强多语种 Reranker 服务（`:18182`，`/v1/rerank` 兼容） | 本机及 `linux5` 调用 `http://<mac2-host>:18182/v1/rerank` 实测甘蔗中英文候选重排打分排序正确 | `PAUSED`（前期实测 `PASS`） | `Qwen/Qwen3-Reranker-4B`（`fp16`, `[0,1]` 概率归一化）；跨语种 `Mean_NDCG@4=0.8671`（正例 `0.9999/0.9981`，无关 `0.0001`）；跨机 5 候选 `424.1 ms`；当前已停机释放 `49 GB` Footprint |
| M2-4 | 启停与回退脚本验证 | 核实 `start.sh` / `stop.sh` / `status.sh` 仅管理本任务自建 PID/进程 | `PASS` | `2026-11-25 20:40 CST` 实测 `~/cropcanon-embed/stop.sh` 仅精确关闭 `.pids/{embed,rerank}.pid`，对同机 `:18080`/`exo`/`LM Studio` 零干扰 |

---

## 阶段 2：`linux5:/data/cropcanon/` 隔离底座、数据复制与 `WeKnora v0.9.0` + `opencode-go` 网关搭建

| 编号 | 验收项 | 实机验证命令 / 方法 | 当前状态 | 实测摘要 |
|---|---|---|---|---|
| C2-1 | 语料与 Benchmark 完整物理复制至 `/data/cropcanon/corpus/` | 校验 `rag_corpus_v1`、`dataset`、`AgriLit-RAGBench`、`SugarcaneLit-RAGBench` 文件数与 `/data/rag/workspace/` 匹配且源目录只读未改 | `PASS` | `rag_corpus_v1`(33431)、`dataset`(8065)、`AgriLit`(20420文件/731软链，730内部软链自洽重写，`leaked_to_old_rag=0`)、`SugarcaneLit`(306) 1:1 对齐 |
| C2-2 | 网络/端口/容器完全隔离 | `docker-compose.cropcanon.yml` 使用 `10.234.*` 子网、独立项目名 `cropcanon`、独立端口段（`19222/19380/15432/16379/19000/17474/17687/18090/18091`），无端口或网桥冲突 | `PASS` | `cropcanon_net` `<docker-subnet-a>`；旧版 `docker-*` 4 容器与 `11` 个 `sugarcane_yield` 进程零干扰 |
| C2-3 | `opencode-go` (`deepseek-v4.1-flash`) 网关服务就绪 | 调用 `http://127.0.0.1:18090/v1/chat/completions`（带 `User-Agent`、`x-opencode-session`、`reasoning_content` 兼容与 `0600` 密钥隔离）返回 HTTP 200 有效回答 | `PASS` | `18090` `/health` 200、短 JSON 直出 `{"ready":true}`（`reasoning_tokens=0`）、流式 SSE `[DONE]`；`.env` 权限 `600`，Git/日志 0 密钥泄漏 |
| C2-4 | `WeKnora v0.9.0` 核心栈（ParadeDB + Redis + MinIO + Neo4j + App + Docreader）健康运行 | 容器全 `healthy`，Web UI `19222` 返回 200，Go API `19380` 认证与新建知识库/配置 `mac2` Embedding+Rerank 及 `18090` LLM 全通 | `PASS` | 7/7 容器 `healthy`（PG migrations `0->134` 含 1024 HNSW 与 `chinese_lindera` BM25）；`models` 表 4 条 builtin 模型 `active`，实测连 `mac2` `:18181`/`:18182` 通过 |

---

## 阶段 3：`CropCanon` 多项目精华融合模块、核心数据集导入与对比评测

| 编号 | 验收项 | 实机验证命令 / 方法 | 当前状态 | 实测摘要 |
|---|---|---|---|---|
| F3-1 | 质量感知解析路由与 `bbox` 原文溯源（融合 `Docling`/`MinerU`/`WeKnora`/`MarkItDown`） | 分别实测正常英文论文、中文专著、`ParseRisk` 扫描件、Word/表格，验证解析成功率、公式保留及 `bbox` 高亮定位 | `PASS` | 4 类真样本实测全过（英文/中文混排局部OCR/`omml`+`afchunk.mht`/`ParseRisk` PUA VLM+OCR 修复）；WeKnora `19,434` chunks 含 PDF BBox `source_locators` |
| F3-2 | 农业统计数据 DuckDB 结构化短路引擎（借鉴 `ai-localbase`） | 导入 `converted_stats_table_v2` 全部统计表，实测产量/面积/单产比较题命中确定性 SQL 返回 100% 精确数值与出处 | `PASS` | DuckDB 7 表/视图就绪（`435+145+144+64+1+6`）；3 道真题（巴西 2023 `78259.0`/`10066.0`/`77749.0`、中印巴 2020 对比、2010–2022 最高）100% 精确返回 |
| F3-3 | 农业领域路由 + 非侵入同义词重排 + `[S1]` 短句柄与数值/引文后置核验（融合 `FastGPT`/`Bisheng`/`RAGFlow`/`enterprise-rag`） | 实测跨知识域查询路由、学名/俗名同义词召回增益、`[S1]` 引用准确还原及 `verify_quote` 拦截幻觉 | `PASS` | `:18091` 单测 `17/17 PASS`（`0.120s`，新增多作物隔离与跨作物桥接测试）；`audit_mode=false` 严格屏蔽 `ParseRisk`、`audit_mode=true` 返回并 `verify=supported`；`:18090`+`:18091`+`mac2` 跨机实测全通 |
| F3-4 | 甘蔗核心子集导入 + 离线 Wiki/Neo4j 有向图谱编译（融合 `RAGFlow v1.0`/`OmniKB`/`nashsu_llm-wiki`） | 成功导入甘蔗核心库（书籍/论文/标准政策专利/统计数据）+ `ParseRisk` 隔离标签库，并生成示范专题 Wiki 与有向图谱及 Louvain 研究空白报告 | `PASS` | `甘蔗标准政策专利` 已补全至 `156/156`（`0` 错，`4,013` chunks），全量共 `32` 库（`6` 核心 + `26` 作物库，已就绪 `294` 完成 / `24,427` chunks，HNSW `0.591 ms`）；Neo4j `187` 节点/`138` 有向边；15 页 Wiki 0 断链 + Louvain `Q=0.9569` |
| F3-5 | `SugarcaneLit-RAGBench` 客观对比评测与原版对照 | 在相同评估样本集上实测 `CropCanon` vs 原版基线 Recall/Precision/Citation/Numeric Accuracy，记录真实硬件、样本数与耗时 | `PASS` | 30 题分层无偏样本实测落地（`git diff -- scripts/run_benchmark.py` 为空、`mismatches=0`）：B1 调优后 `Keyword Recall 37.1% (+3.8pp)`、`Citation Verification 53.8% (+38.5pp)`、`Abstention 100%`、`False Abstention 23.1%`、`Avg Latency 6,517.9 ms` |
| F3-6 | `CropCanon` 全量语料续导（`156` 标准专利 + `66` 书籍 + `280` ParseRisk + `1,257` 甘蔗论文 + `10,085` 多作物论文） | 调优 `BATCH_EMBED_SIZE=16`/`CONCURRENCY_POOL_SIZE=12`/`DOCREADER_GRPC_MAX_WORKERS=8`，分阶段断点续导 | `PAUSED_AT_CHECKPOINT` | 已平稳暂停于 `2026-11-25 20:40 CST`（断点 `/data/cropcanon/volumes/ingest_state.json` + `.pause_20261125.bak.json`、`PAUSE_CHECKPOINT_20261125.md`）：PG 实时累计 **`10,275` 篇 `completed`**、**`1,559,636` 条有效切片**、`42` 篇 `failed`、`0` 篇 `processing`；前 `25` 个多作物分库全毕，余最后一个分库 `KB_Rice`（已完 `99/1,662`，`--dry-run` 余 `1,623` 篇待续），可随时重拉 `mac2` 后一键续传 |
| F3-7 | Web UI `:19222` 全套智能体与 `cropcanon-fusion` MCP 闭环配置及 `bench_eval/` 隔离副本 | 绑定 4 个内置与 2 个定制智能体至 `deepseek-v4.1-flash` + `Qwen3-Reranker-4B`；注册 `/mcp` Streamable HTTP；端到端对话与 `rsync` 校验 | `PASS` | Git `54de16c` -> `c7d270b`（`18/18` 单测 PASS）；4 内置+2 定制智能体 `/knowledge-chat` & `/agent-chat` 全返回 `200`（`0` `ParseRisk` 误漏）；`cropcanon-fusion` MCP 实测返回精确统计与 `[S1]` 核验引用；`/data/cropcanon/bench_eval/` 原版零改动 |
| F3-8 | 农业统计 DuckDB 路由与区间计算修补（`STATS-01..08`） | `unittest` 18/18 与 `:18091` 实机 `STATS-01..08` 端到端比对检验 | `PASS` | 修复东盟优先路由、分省压过国家别名、年份区间 `BETWEEN`、`LIMIT 10` 及跨表单位换算/极值计算（Git `c7d270b`），8 题数值精准度由初测 `0.4838` 升至 **`1.0000` (`8/8`)**，P50 **`112.4 ms`** |
| F3-U1 | 新版 `CropCanon` Web UI 人工端到端审阅（`REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION`） | 用户通过 SSH 隧道打开 `http://127.0.0.1:19222/` 核对知识库、Wiki/图谱、统计查询与 PDF BBox 原图跳转 | `REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION` | — |

---

## 阶段 4：第 1 线修复、第 2 线升级版 `RAGFlow v1.0.0` 与三线跨 Bench 总对比

| 编号 | 验收项 | 实机验证命令 / 方法 | 当前状态 | 实测摘要 |
|---|---|---|---|---|
| L1-1 | 第 1 线原版无损冷热备与 `OpenAI-API-Compatible` 修复 | Restic + 冷备校验；`:9222`、`:9380/api/v1/system/healthz`、`Sugarcane_Core_Chat` 检索与流式对话 | `PASS` | Restic `dcb36bae`（28.742 GiB / 0 错）+ staging DB 验通；改接 `:18090` `deepseek-v4.1-flash`；`Sugarcane_Core_Chat` 检索与问答 HTTP 200（`stream=True`）；原 `run_ragflow_v2_import.py` 与 3 个 Bench 原件零改动 |
| L1-2 | 第 1 线甘蔗核心复原与 `KB_Sugarcane_EN` 后台队列续导 | MySQL `rag_flow` 状态核查与 `tmux line1_full_import` 进度校验 | `IN_PROGRESS` | `甘蔗统计数据`(`8/8`)、`甘蔗标准政策专利`(`155/155`)、`甘蔗论文`(`728/728`)、`甘蔗书籍`(`61/61 <=220MB`, `218,841` chunks; 余 `2` 本 ~500MB 超大扫描件留存防 OOM) 完成；`KB_Sugarcane_EN` 批 1 已完 `250/250`（`102.9 docs/h`）并自动切入批 2 推进中（已达 `74+/250`） |
| L1-U1 | 第 1 线 `:9222` Web UI 人工浏览器确认 | `ssh -L 9222:127.0.0.1:9222 <ops-user>@<linux5-host>` 实测检索问答 | `REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION` | — |
| L2-1 | 第 2 线升级版 `RAGFlow v1.0.0` 隔离集群与助手上线 | `<docker-subnet-b>` 容器健康检查、`:29222`/`:29380` HTTP 200、GPU 0 `:26381` 与双助手检索问答 | `PASS` | 6 容器全 `healthy`；`甘蔗全库智能问答助手_v1` + `甘蔗AgenticRAG专家助手_v1` 绑定 8 库（含 `Wiki/图谱编译` `29+29` chunks）端到端返回 200；RAM `~25.7 GiB` + GPU0 `7,110 MiB` |
| L2-2 | 第 2 线甘蔗全量金标准就绪与多作物优先级续导 | `run_line2_sugarcane.py --phase map_check` 与 `priority_core_crops.log` | `IN_PROGRESS` | `甘蔗论文`(`728`)、`KB_Sugarcane_EN`(`596/596`, `158.5 docs/h`)、`KB_Sugarcane_ZH_CNKI`(`38/38`, `279.2 docs/h`) 完成、`gold_covered=634/634`；1 篇 Word `afchunk.mht` 文档出现 Go XML `0` 切片（已如实记录）；`KB_Plant_Genomics` 续导中（`369+/446`, `1 FAILED`） |
| L2-U1 | 第 2 线 `:29222` Web UI 人工浏览器确认 | `ssh -L 29222:127.0.0.1:29222 ubuntu@<linux5-host>` 实测 | `REQUIRES_MANUAL_OUT_OF_AGENT_VALIDATION` | — |
| T4-1 | 原版三套 Bench 与原脚本目录零污染验证 | `find /data/rag/workspace/{AgriLit-RAGBench,SugarcaneLit-RAGBench,CropBridge-RAG} -type f -printf ...` 最新修改时间核查 + 密钥扫描 | `PASS` | 3 份原目录最新文件均停留在 2026-05–07 原始时间戳，全部测试仅写入 `/data/{rag/bench_eval_linux5,ragflow_v1/bench_eval,cropcanon/bench_eval}/`，密钥扫描 0 命中 |
| T4-2 | 三线同口径对比汇总报表落盘（准确度、效率、实用性、同金标准交集） | `build_three_way_comparison.py` 生成 `three_way_summary.{json,md}` 与 `stats_practicality_8.{json,md}` | `PASS` | 全面覆盖 `SugarcaneLit (N=725 / 起跑前交集 366 / N=120 / 起跑前交集 72)`、`AgriLit (N=600 / 120 / Live / 交集 12)`、`CropBridge (N=200 / 80)` 与 `Stats-8`，`Line 3 CropCanon` 在准确度、引文核验、跨作物抑制及宿主内存 (`43x` 更省) 全面领先 |
