# CropCanon 阶段 2 完整工程交接文档（交接至 Codex 6.3-astra）

- **交接核验时间**：`2026-12-12 15:54 CST`（全部状态均为当次实机核验 `VERIFIED`）
- **本地工作目录**：`CropCanon/`（上游基座 WeKnora，远端 `git@github.com:Elixk/CropCanon.git`）
- **部署拓扑**：主计算与存储节点 `linux5`（Ubuntu 22.04，双 RTX 4090 24 GiB，`/data` XFS 剩 `86 TiB`）+ 向量与重排加速节点 `mac2`（Apple M3 Ultra，512 GiB 统一内存，MPS）

---

## 1. 绝对红线与安全边界（接手后必须严守）

1. **旧版生产环境零触碰**：`linux5` 上旧版生产服务已稳定运行 2 周，严禁停止、修改、重启或删除：
   - `cropcanon-*`（7 容器，`19222`/`19380`）与 `ragflow_v1-*`（6 容器）
   - 宿主机 `:18090`（`llm_gateway`）与 `:26381`
   - `/data/cropcanon/`（语料库 `/data/cropcanon/corpus/` 仅允许只读挂载）
   - 同机 GPU 训练进程（如 `sugarcane_yield` 等）
2. **`linux5` 双 RTX 4090 零显存硬约束**：新版 `cropcanon-stage-*`（含 `cropcanon-stage-grobid` 与入库脚本）对 `linux5` 双 4090 保持 **`0 MiB`** 显存占用；所有 Embedding（`2048` 维）与 Rerank 统一走 `mac2`。
3. **`mac2` 共存服务与用户代理零触碰**：严禁干扰 `mac2` 上的 `llama-server`（`:18080`）、`LM Studio`（`:41343`）、`exo`（`:52415`）、`plant3d_cluster` 及任意宿主代理客户端（`FlClash` 等）；网络排查一律只读，确需变更代理或网络配置必须先请用户批准。
4. **隐私脱敏与凭据安全**：严禁在代码、文档、提交历史或日志中写入真实 OS 用户名、含用户名的本机绝对路径、真实内网 IP 或明文密钥/口令。隔离栈凭据集中保存于 `linux5` `0600` 权限文件：`/data/cropcanon-v2/.env` 与 `/data/cropcanon-v2/.stage_admin_creds`。

---

## 2. 本地仓库与 Git 基线（`VERIFIED`）

- **远端与分支**：`main...origin/main` 已对齐在 `6376dc7ec`（`f17ee8a8d..6376dc7ec` 共 47 笔 CropCanon 提交已完成全历史脱敏扫描 `0` 泄漏并推至 `git@github.com:Elixk/CropCanon.git`）。
- **工作区当前未提交改动（3 个业务文件 + 1 个未跟踪状态文件）**：
  - `M internal/cropcanon/agristats/router.go`：新增 `sugarbeet`（甜菜）与 `sugar_crops`（糖料）作物词典别名（保持 `糖料蔗` 最长匹配优先仍路由 `sugarcane`）。
  - `M internal/cropcanon/agristats/payload.go`：`cropDisplayZH` 补充 `甜菜` / `糖料` 展示名。
  - `M internal/cropcanon/agristats/agristats_test.go`：新增 `TestSugarbeetAndSugarCropsRoutingAndPriority`。
  - 以上 3 处改动已在 `linux5` 通过 `go test -race ./internal/cropcanon/agristats/...`（`1.47s`）及 6 表真实目录直连探针（`0.07s` 6/6 命中），并已编译打入当前在线镜像 `cropcanon-stage-app:v2`；尚未 `git commit` / `git push`。
  - `?? docs/comet/archive/2026-12-01-cropcanon-platform-v1/comet-state.yaml`：Comet 归档状态文件，处理提交前先确认是否纳入忽略或保留。

---

## 3. 在线基础设施实态（`2026-12-12 15:54 CST VERIFIED`）

### 3.1 `linux5` 新版隔离栈（`/data/cropcanon-v2/`，全部 9 容器已稳定运行 7 天 `healthy`）

- **正式编排文件**：`/data/cropcanon-v2/docker-compose.yml`（项目名 `cropcanon-stage`，`~/cropcanon-stage/docker-compose.stage.yml` 保持同步副本；迁移前冷备卷保留于 `~/cropcanon-stage/volumes/`，迁移前 PG 逻辑冷备在 `/data/cropcanon-v2/backups/pre_v2_migration_20261205.dump` `23 MB`）。
- **服务与端口**：
  - `cropcanon-stage-frontend`：`19522`（Web UI，`HTTP 200`）
  - `cropcanon-stage-app`：`19580`（Go API，`cropcanon-stage-app:v2`，`/health` 返回 `{"status":"ok"}`）
  - `cropcanon-stage-docreader`：gRPC `50051`（`cropcanon-stage-docreader:v2`，含 `pdf-inspector 1.27.1` + `RapidOCR 3.10.0` + 已配 `MinerU Cloud`）
  - `cropcanon-stage-grobid`：`127.0.0.1:18570`（`grobid/grobid:0.8.2-crf` 纯 CPU，`/api/isalive=true`，CropCanon `parser-engines` 返回 `grobid: true`）
  - `cropcanon-stage-postgres`：`127.0.0.1:15532`（ParadeDB PG17，已建 `embeddings_embedding_idx_2048` HNSW 偏索引，`2.2 GiB`）
  - `cropcanon-stage-redis`：`127.0.0.1:16579`（`75 MiB`）
  - `cropcanon-stage-minio`：`127.0.0.1:19500`/`19501`（`7.7 GiB`）
  - `cropcanon-stage-neo4j`：`127.0.0.1:17574`/`17787`（`517 MiB`，`320` 节点）
  - `cropcanon-stage-llm-bridge`：`18190` 转发宿主机 `:18090`
- **全部持久化卷（位于 `/data/cropcanon-v2/volumes/`，`/data` 剩 `86 TiB`）**：
  - `postgres`、`minio`、`neo4j`、`redis`、`bookdistill`、`files`、`docreader-tmp`
  - `eval-datasets`（已挂载至容器 `/data/eval-datasets`，`CROP_EVAL_DATASET_DIR=/data/eval-datasets`）
  - `duckdb`（已挂载至容器 `/data/agristats:ro` 与容器内置 `.duckdb` 目录；`catalog.json` 已扩充至 **6 表 `524` 行 + 1 条分省联表边**：`china_provincial_sugarcane`、`china_provincial_sugarcane_production`、`china_provincial_sugarbeet`、`china_provincial_sugar_crops`、`china_asean_sugarcane`、`fao_global_sugarcane`）
- **显存实测**：`nvidia-smi --query-compute-apps` 确认 `cropcanon-stage-*`（含 `grobid`）在双 4090 上占用 **`0 MiB`**。

### 3.2 `mac2` 向量与重排加速服务（`~/cropcanon-embed/`，已连续运行 7 天 16 小时）

- `:18181`（PID `71488`）：`Qwen/Qwen3-Embedding-8B`（`2048` 维 MRL，`bfloat16`，MPS，物理内存稳在 **`15.0 GiB`**，批算实测 `~967 tok/s`）
- `:18182`（PID `71490`）：`Qwen/Qwen3-Reranker-4B`（`bfloat16`，MPS，物理内存稳在 **`9.57 GiB`**）
- 两端均已合入 `torch.mps.empty_cache()` 修复（较优化前 `75.7 GiB` 省下 `~51 GiB`，经历 11.2 万条切片压测零泄漏；原脚本备份为 `*.bak.20261204`）。
- 3 个受保护共存服务（`llama-server :18080`、`LM Studio :41343`、`exo :52415`）全部正常在线。

### 3.3 账户与模型 ID（`cropcanon-stage-postgres`，`tenant_id = 10000`）

- **账号**：
  - `stage_admin@cropcanon.local`（`e1e5783d-c584-4cbb-abb1-83ef115a2eae`，工作区 owner，凭据见 `/data/cropcanon-v2/.stage_admin_creds`）
  - `gxucropcanon@st.gxu.edu.cn`（`4330dc8f-a6e9-4517-9015-f138717ca8a4`，`is_system_admin=true` + `can_access_all_tenants=true` + role `owner`）
- **注册模型（已全部同步至 3 个内置智能体、租户 `default-settings` 与 `retrieval-config`）**：
  - Embedding（默认，2048d）：`cropcanon-5a10d38236f89219d650f794f3bc281b`（`Qwen/Qwen3-Embedding-8B`）
  - Rerank（默认）：`cropcanon-0ae253b37942ad4f0358161fc890f8f5`（`Qwen/Qwen3-Reranker-4B`）
  - KnowledgeQA：`cropcanon-e5fa5493947993868cdda1a2e5c4bb85`（`deepseek-v4.1-flash`，当前受出网阻断）
  - VLLM：`d50e5652-cc8e-4ea6-be36-d72c04daca1a`（`deepseek-v4.1-flash`，当前受出网阻断）

---

## 4. 知识库与阶段 2.2 P0 入库实态（`VERIFIED`）

全站 **7 座知识库合计 `1,344` 篇已完成文档、`114,820` 条 100% `2048` 维切片**（`min_dim = max_dim = 2048`）：

| 知识库 ID | 名称 | 总记录 | 已完成 | `2048` 维切片数 | 说明 |
|---|---|---:|---:|---:|---|
| `a0d86fea-c71d-4024-98dd-99f39392f8bd` | 甘蔗科研隔离试运行库 | 2 | 2 | 421 | 第一阶段试运行（含 Neo4j 图谱） |
| `d55ff309-14f6-453a-beba-b7bba0262b86` | 甘蔗农学Wiki试运行库 | 1 | 1 | 141 | 2048 维 Go 管线实测库 |
| `291d9ca0-2c56-4b63-87fe-838aa824b446` | 甘蔗实战评测与Wiki库 | 11 | 11 | 1,464 | 第一阶段真语料评测库（含 105 篇 Wiki） |
| `5ce28112-f4fd-4af2-bbad-8bc0a0667a1e` | 玉米水稻对照测试库 | 4 | 4 | 706 | 跨作物隔离对照库 |
| `5a675a85-fb2c-4cbe-965b-4b9cde91fad6` | **甘蔗统计数据**（P0） | 8 | 3 | 27 | 另 5 份单页年鉴 PDF 被 M2 单页防呆拦截（全部数据已在 DuckDB 6 表，且 `converted_stats/` 有文本版可补导） |
| `de92e8a2-72bd-4c64-a658-6a9c45f3eaf3` | **甘蔗标准政策专利**（P0） | 156 | 153 | 1,483 | `builtin` 153 篇（干净 52 + 扫描件 `ParseRisk` 101）；2 篇单页拦截 + 1 篇真解析失败（`桂农厅办发〔2025〕50号.pdf`） |
| `51ed73b6-d244-4821-a454-38239613e8d0` | **甘蔗论文**（P0） | 1,256 | 1,170 | 110,578 | `grobid` 980 + `builtin` 190（干净 1,057 + `ParseRisk` 113）；82 篇单页拦截 + 4 篇真解析失败 + 1 篇超 100 MB 跳过（`60.pdf`, `143.8 MB`） |

- **可复用断点续传工具链**（`linux5:/data/cropcanon-v2/ingest/`）：
  - `p0_ingest_v2.py`：支持 `--dry-run`、`--batches`、`--workers 3`、`--retry-failed`，单文件 `process_config` 精准传递 `summary_enabled: false` 与 `grobid_fallback_policy: "fallback"`。
  - `p0_state.json`（原子 `fsync+replace` 断点）、`p0_ingest.log`、`p0_status.sh`（一键巡检）。
  - P0 全量 1,420 篇已于 `2026-12-05` 耗时 `4.29h`（`328.4 docs/h`）自动跑完退出，多页有效件成功率 **`99.62%`（`1,326 / 1,331`）**。

---

## 5. 当前唯一阻塞项与待接手路线图

### 5.1 当前阻塞项：对话 / VLM LLM 通道（已只读定位，待用户拍板）

- **已验证根因**：`opencode.ai` 云端本身存活（经 `mac2` 代理只读 `HEAD` 秒通），但 `linux5` 宿主机直连 Cloudflare（`opencode.ai`）自 `2026-12-04 23:58 CST` 起持续超时（截至 `2026-12-12 15:54` 仍超时 `10s`），导致 `:18090` 返回 `502 Upstream error`。而 `linux5` 直连国内 `api.deepseek.com` 及内网 `mac2:18080`（`qwen3.8-27b`，带 `mmproj` 视觉与 1M 上下文，`/health 200`，经 `:18090` 转发 `17 ms` 但缺有效 Key 报 `401`）均畅通。
- **三条待用户拍板的解锁方案（零触碰旧版 `:18090`）**：
  - **方案 A**：经用户授权，将 `mac2:18080` 的 `qwen3.8-27b`（带 `mmproj` 视觉 + 1M ctx，`--parallel 1`）以加密凭据接入 `19522` 作默认对话 + VLM（保留原 `deepseek-v4.1-flash` 记录）。
  - **方案 B**：给 `19522` 接入 `linux5` 可直连的国内高并发 OpenAI 兼容 API（如 `api.deepseek.com/v1` / 硅基流动 / 火山方舟，由用户提供 Key），支撑高并发 M6 全量评测与自动 Wiki。
  - **方案 C**：用户排查恢复 `linux5 -> Cloudflare` 出网，或在用户批准后仅对隔离栈 `19522` 配置指定合规代理转发 `opencode.ai`。

### 5.2 后续待推进任务清单（按优先级）

1. **解决 LLM 通道（上述方案 A/B/C）**并活体验通 `19522` 对话问答、视觉审计（`read_vision_page`）与自动 Wiki。
2. **收口本地 3 处 `agristats` 改动**：跑 `threel verify` 与脱敏核查，经用户同意后提交并推仓。
3. **阶段 2.2 P0 尾项补齐 + 甘蔗书籍（66 本）**：
   - 将 `converted_stats/` 下 5 份单页统计年鉴的 UTF-8 文本版导入 `甘蔗统计数据`；
   - 用 `MinerU Cloud` / OCR 补救 P0 的 5 篇真解析失败 PDF；
   - 对 66 本 `甘蔗书籍`（含 11 本 `>100 MB` 影印专著）走 `book-distill` `auto` 三级 OCR（常规页本地 `RapidOCR`，公式/表格难点页自动 `subset.pdf` 升 `MinerU Cloud`）入库。
4. **阶段 2.2 P1 多作物分库（约 8,000+ 篇）与 P2 问题件队列（`KB_Sugarcane_ParseRisk` 236 篇）**：
   - 基于 `/data/cropcanon/corpus/rag_corpus_v1/manifests/knowledge_base_plan_v2.csv`（跳过已并入 `甘蔗论文` 的 `KB_Sugarcane_EN`/`KB_Sugarcane_ZH_CNKI`）按作物建库，复用 `p0_ingest_v2.py` 架构（`workers=3`、`2048` 维 `mac2`、英文 `GROBID+fallback`、中文 `builtin`、`summary_enabled=false`）。
5. **阶段 2.3 全量规模 M6 大考**：导入 `SugarcaneLit-RAGBench` 全量核心集、`AgriLit`、`CropBridge`、`Stats-01..08`（自动持久化于 `/data/cropcanon-v2/volumes/eval-datasets/`），与既有三线基线做同口径对比，并收掉长尾细节（如跨语种核验兼容英文单词数字 `six`/`eleven`）。
6. **阶段 2.4 灰度切流正式端口与灾备闭环**：旧版 `19222` 完整冷备后切流（保留 1–2 周只读回滚窗口）、配置 `/data/backups/` 定时增量备份、用 `gxucropcanon@st.gxu.edu.cn` 建课题组账号。

---

## 6. 实测避坑记录（不要重复踩坑）

- **`Dockerfile.app.stage` 二进制路径**：构建上下文拷贝的是 `out/WeKnora`（不是 `out/cropcanon-server`），重编 Go 二进制后务必覆写 `~/cropcanon-stage/out/WeKnora` 并核查构建日志非 `CACHED`。
- **`GROBID` 容器健康检查**：`grobid/grobid:0.8.2-crf` 精简镜像内无 `curl`/`wget`，必须保留 `bash /dev/tcp/127.0.0.1/8070` 探针。
- **`GROBID` 镜像拉取**：`docker.1ms.run` 拉取该镜像会卡死在 `~3 KB/s`，`DaoCloud` 拒绝白名单；官方 `grobid/grobid:0.8.2-crf` 已完整导入 `linux5` 本地 `/data/docker-root`，切勿盲目 `docker image prune` 删掉。
- **SSH 远程脚本 stdin 冲突**：在 `ssh linux5 'bash -s' <<'EOF'` 内调用 `docker exec -i`（未重定向 stdin）会吞掉剩余脚本；批量远端脚本应先写入 `/tmp/*.sh` 再执行并清理。
- **已有文档的知识库切换 Embedding**：`PUT /api/v1/knowledge-bases/:id` 不允许修改已有文档库的 `embedding_model_id`；新建库务必直接传入 `embedding_model_id: "cropcanon-5a10d38236f89219d650f794f3bc281b"`，批量灌库期间将 `summary_model_id` 置空并传 `summary_enabled: false`。
- **`AgriStats` CSV 排行防污染**：禁止将 `世界`/`全国`/`东盟总计` 等汇总行混入分国/分省明细 CSV，否则 `ORDER BY ... DESC LIMIT N` 排名会把汇总行排第 1。
