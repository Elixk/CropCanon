# CropCanon 生产部署、操作与维护手册

> **适用版本**：`cropcanon-stage-app:qa-1214-r15` / `docreader:qa-1213-r8` / `frontend:qa-1212-r7`（核验日期 `2026-12-15`）  
> **配套文档**：[二次开发完整记录文档](../DEVELOPMENT_RECORD.md) · [现行 API v1 契约](../api/cropcanon-v1-contract.md) · [前序阶段台账](README.md)  
> **安全声明**：本手册严禁写入真实主机 IP、系统用户名、口令或 API 明文密钥；执行命令中的 `<linux5-host>`、`<mac2-host>` 请在本地 SSH 配置中映射。

---

## 一、系统总体拓扑：机器归属、模型分布与每机服务清单

CropCanon 采用**“双机分工 + 云端受控中继”**架构，核心设计目标是：**彻底不占用 `linux5` 的双张 RTX 4090 训练显存（`0 MiB`）**，将本地向量化与重排卸载到 `mac2` 统一内存（Apple M3 Ultra MPS），将大语言模型与视觉模型经 `mac2` 白名单中继安全接入 OpenCode Go。

```text
[用户浏览器] ──▶ linux5 :19522 (cropcanon-stage-frontend Nginx)
                      │
                      ▼
                 linux5 cropcanon-stage-app (Go 核心 / AgriStats DuckDB / 核验器)
                 ├── 数据层（linux5 仅本机回环）：Postgres+ParadeDB+pgvector / Redis / MinIO / Neo4j
                 ├── 解析层（linux5 内网）：docreader(gRPC) / GROBID / 无网 RapidOCR 沙箱
                 ├── 向量&重排（内网直连 mac2 MPS，零费用）：
                 │     ├── mac2 :18181  Qwen/Qwen3-Embedding-8B (2048d)
                 │     └── mac2 :18182  Qwen/Qwen3-Reranker-4B
                 └── 大模型&视觉（受限 SSH 隧道 → mac2 回环中继 → OpenCode Go 云端）：
                       ├── linux5 opencode-tunnel:18195 ──SSH──▶ mac2 127.0.0.1:29625 ──▶ OpenCode Go
                       │     ├── deepseek-v4.1-flash（主科研问答 KnowledgeQA）
                       │     ├── hy4-flash（高频辅助 Utility / 快速问答 / 主力视觉 VLLM）
                       │     └── mimo-v2.6-flash（视觉复核备选 VLLM）
                       └── linux5 ocr-tunnel(Unix Sock) ──SSH──▶ mac2 127.0.0.1:29624 ──▶ OpenCode Go (人工OCR对照)

[自动文献入库（独立协同学术栈）]
mac2 PaperPipe-V2 :8766 (local.paperpipe.daemon) ──SSH 127.0.0.1:29522──▶ linux5 :19522 原生 PDF 接收端
```

### 1.1 四类节点职责总览

| 机器 / 位置 | 硬件配置 | 承载内容 | 运行的模型 |
|---|---|---|---|
| **`linux5`（主业务服务器）** | Linux 5.15、112 vCPU、503 GiB RAM、2× RTX 4090（**CropCanon 显存占用 `0 MiB`**） | 新版 CropCanon 主程序、前端、全套数据库/对象存储/图谱、文档解析、加密隧道与每日备份（目录 `/data/cropcanon-v2/`） | 仅本地 CPU 轻量 `RapidOCR`（隔离沙箱）与 `GROBID` CRF 模型；**不跑任何 GPU LLM/Embedding** |
| **`mac2`（Apple 推理与外联节点）** | Apple M3 Ultra、32 核、512 GiB 统一内存（MPS） | 向量化/重排常驻服务、OpenCode Go 受控回环中继、人工 OCR 对照中继、独立维护的 PaperPipe-V2 文献推送栈 | **`Qwen/Qwen3-Embedding-8B`**（2048 维，`:18181`）、**`Qwen/Qwen3-Reranker-4B`**（`:18182`），均常驻 MPS、零 API 费用 |
| **云端 OpenCode Go** | `https://opencode.ai/inference/go/openai/v1`（经 `mac2` 转发） | 科研问答生成、辅助摘要/改写、视觉读图与 OCR | **`deepseek-v4.1-flash`**（主科研问答）、**`hy4-flash`**（辅助/快答/主力视觉）、**`mimo-v2.6-flash`**（视觉复核备选），均为 **0 天留存、不训练、无地区限制** |
| **本地开发机（Windows）** | 工作区 `CropCanon/` 仓库 | 源代码开发、Git 版本管理、离线单元测试与运维文档维护 | 不承载任何线上运行服务 |

### 1.2 `linux5` 服务与端口明细（12 个新版容器）

全部配置文件与持久化卷位于 `/data/cropcanon-v2/`（语料盘只读挂载 `/data/cropcanon/corpus`）：

| 容器名 | 当前镜像 | 暴露端口 / 通信方式 | 核心职责 |
|---|---|---|---|
| `cropcanon-stage-frontend` | `cropcanon-stage-frontend:qa-1212-r7` | **`0.0.0.0:19522 → 80`** | 唯一对外 Web UI 与 API 反向代理入口 |
| `cropcanon-stage-app` | `cropcanon-stage-app:qa-1214-r15` | `0.0.0.0:19580 → 8080` | Go 核心后端（检索、核验、AgriStats DuckDB、Asynq Worker、PaperPipe 接收端） |
| `cropcanon-stage-postgres` | `paradedb/paradedb:v0.25.11-pg17` | `127.0.0.1:15532 → 5432` | 主库 + ParadeDB BM25 + pgvector `2048` 维 HNSW（11 库 / 1,483 文档 / 156,241 切片与向量） |
| `cropcanon-stage-redis` | `redis:7.0-alpine` | `127.0.0.1:16579 → 6379` | Asynq 异步任务队列、缓存与会话锁 |
| `cropcanon-stage-minio` | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | `127.0.0.1:19500` / `19501` | 原始 PDF/DOCX 与渲染图片对象存储（约 `8.4 GiB`） |
| `cropcanon-stage-neo4j` | `neo4j:2025.10.1` | `127.0.0.1:17574` / `17787` | 农学有向本体图谱 + APOC（约 `517 MiB`） |
| `cropcanon-stage-docreader` | `cropcanon-stage-docreader:qa-1213-r8` | 内网 gRPC `:50051` | PDF 5 路质检解析、Word OMML/Symbol PUA 还原、页级 JPEG 渲染 |
| `cropcanon-stage-ocr` | `cropcanon-stage-docreader:v2` | `network_mode: none` + Unix Socket | 无网只读 CPU RapidOCR 沙箱（2 CPU / 3 GiB 限额） |
| `cropcanon-stage-grobid` | `grobid/grobid:0.8.2-crf` | `127.0.0.1:18570 → 8070` | 学术 PDF 章节树与参考文献结构化剥离 |
| `cropcanon-stage-opencode-tunnel` | `cropcanon-stage-ocr-tunnel:qa-1212-r7` | 内网 `opencode-tunnel:18195` | 只读无特权 SSH 隧道，仅端口转发至 `mac2` `127.0.0.1:29625` |
| `cropcanon-stage-ocr-tunnel` | `cropcanon-stage-ocr-tunnel:qa-1212-r7` | 内网 Unix Socket `/run/ocr/relay.sock` | 人工 OCR 逐页对照专用 SSH 隧道（转发至 `mac2` `:29624`） |
| `cropcanon-stage-llm-bridge` | `cropcanon-stage-frontend:v2` | 历史遗留桥接 | 已无在线模型依赖，保留作回退缓冲 |

- **定时任务（`crontab`）**：每日 `19:20 UTC`（北京时间 `03:20`）自动运行 `/data/cropcanon-v2/backups/daily.py`，状态写入 `/data/cropcanon-v2/ops-status/daily-status.json` 并在前端运维看板实时展示。

### 1.3 `mac2` 服务与守护进程明细

| 归属 | 守护配置 / 目录 | 监听地址 | 核心职责 |
|---|---|---|---|
| **CropCanon 向量化** | `~/cropcanon-embed/`（`start.sh`/`stop.sh`/`status.sh`） | `*:18181` | `Qwen/Qwen3-Embedding-8B`（2048d MPS） |
| **CropCanon 重排** | `~/cropcanon-embed/` | `*:18182` | `Qwen/Qwen3-Reranker-4B`（MPS） |
| **OpenCode Go 中继** | `~/Library/LaunchAgents/local.cropcanon.opencode-relay.plist`（目录 `~/.config/cropcanon-opencode-relay/`） | **`127.0.0.1:29625`**（仅回环） | 白名单转发 `deepseek-v4.1-flash` / `hy4-flash` / `mimo-v2.6-flash`，保管 `provider.key`、自动走系统代理并执行 `/v1/usage` 护栏 |
| **人工 OCR 对照中继** | `~/Library/LaunchAgents/local.cropcanon.ocr-relay.plist`（目录 `~/.config/cropcanon-ocr-relay/`） | **`127.0.0.1:29624`**（仅回环） | 固定 `hy4-flash` 逐页人工 OCR 对比，每日限 3 槽 |
| **PaperPipe-V2（独立维护）** | `local.paperpipe.{v2,daemon,cropcanon}.plist`（目录 `~/Documents/rag/PaperPipe-V2/` 与 `~/.config/paperpipe-v2/`） | `*:8766`、`127.0.0.1:29522` | 主实例后台守护（每 5 分钟轮询，OA 24×7 + `CarsiWindowGuard` `07:00–23:00`）经加密隧道推入 `linux5:19522`；旧独立纯 OA 任务 `local.paperpipe.cane-daily` 已停用退役；CropCanon 接收端无日频限流（单文件上限 `100 MiB`，`/data` 余量 `86 TB`，租户逻辑限额 `10 GiB` 可按需调高） |

### 1.4 严禁触碰的共存禁区（运维红线）

维护 CropCanon 时**绝不可**停止、重启或覆盖以下共存资产：

- **`linux5` 共存禁区**：旧版 `cropcanon-*`（7 容器，`:19222` / `:19380`）、`ragflow_v1-*`（6 容器）、`docker-{mysql,es01,minio,redis}-1`（4 容器）、`/data/cropcanon/`（仅允许只读挂载 `corpus`）、以及两张 RTX 4090 上正在运行的任何训练进程。
- **`mac2` 共存禁区**：`llama-server`（`:18080`）、`LM Studio`（`:41343`）、`exo`（`:52415`）、`plant3d_cluster`、`FlClash`（及任何用户代理/系统网络配置）、以及 `PaperPipe-V2` 代码与定时任务（由 PaperPipe 独立维护，严禁在 `linux5` 另起采集调度器）。

---

## 二、日常使用操作指南（科研人员 & 管理员）

### 2.1 访问入口与智能体分工

- **Web 工作台入口**：`http://<linux5-host>:19522`
- **推荐按场景选用智能体**：
  - **`甘蔗科研问答`**（默认首选，绑定全部甘蔗正式四库 + `deepseek-v4.1-flash` + `mac2` 重排）：日常文献综述、病虫害机理、育种与栽培标准查询、跨专著页码溯源、以及甘蔗产量/面积统计查询（自动分流 `AgriStats` DuckDB 并开启 2022 源冲突保护）。
  - **`快速问答`（`Quick Answer`）**（绑定 `hy4-flash`）：轻量概念速查、英文术语翻译、非复杂短问（响应最快且无工作日白天 `2×` 额度倍率）。
  - **`智能推理`（`Smart Reasoning`）** / **`农学科研问答`**：复杂跨文献对比或需要更长输出上限（`2048–4096` tokens）的深度分析。
  - **`ParseRisk 审计复核`**：需要定点检索被隔离的风险文档、配合 `read_vision_page` 按页看图核对原件时使用。
- **使用建议**：
  - 对高严谨度数据或标准阈值，可直接在界面查看每条结论附带的 `[S1]` 证据卡与 SSE 核验状态（`supported` / `unsupported` / `abstained`）；
  - 遇到 `AgriStats` 提示“2021–2022 全球表待复核”属正常安全拦截，改查 `2023` 年或国内独立年鉴指标即可获得确定性数值。

### 2.2 管理员常用后台功能

- **模型管理（设置 → 模型配置）**：所有模型凭据均由后端加密存储，前端不回显明文；如需验证连通性，可直接使用界面“模型调试”（底层走 `POST /api/v1/models/:id/debug`），视觉模型可直接上传单页图片验证 OCR 效果。
- **运维看板（`cropcanon-operations`）**：查看最近每日备份状态（`backup_status: ok`）、时间与隔离文档数量。
- **OCR 审核抽屉（`OcrReviewDrawer`）**：仅对带 `ParseRisk` 隔离标记的文档开放，可对照本地无网 RapidOCR 与 `mac2` 人工对照结果决定是否补录或晋升正式库。

---

## 三、常规运维与巡检 SOP

### 3.1 一键双机健康巡检命令

```bash
# 1) 在 linux5 检查新版 12 容器健康状态、Web 入口、显存零占用与最新备份状态
ssh linux5 '
  docker ps --filter "name=cropcanon-stage-" --format "table {{.Names}}\t{{.Image}}\t{{.Status}}"
  curl -fsS -o /dev/null -w "WEB_19522_HTTP=%{http_code}\n" http://127.0.0.1:19522/
  nvidia-smi --query-compute-apps=pid,process_name,used_memory --format=csv,noheader | grep -iE "cropcanon|weknora" || echo "GPU_OK: 0 MiB"
  cat /data/cropcanon-v2/ops-status/daily-status.json
'

# 2) 在 mac2 检查 Embedding/Rerank、双回环中继监听与 OpenCode Go 实时剩余额度
ssh mac2 '
  curl -fsS -m 5 http://127.0.0.1:18181/health; echo
  curl -fsS -m 5 http://127.0.0.1:18182/health; echo
  lsof -nP -iTCP:29624-29625 -sTCP:LISTEN
  TOKEN="$(cat ~/.config/cropcanon-opencode-relay/token)"
  curl -fsS -H "Authorization: Bearer $TOKEN" http://127.0.0.1:29625/v1/usage; echo
'
```

### 3.2 服务启停与安全重启

**重要规则**：只要在 `linux5` 重建（recreate）了 `cropcanon-stage-app`，容器内网 IP 会变化，**务必立刻重载前置 Nginx**，否则 `:19522` 会报 `502 Bad Gateway`。

```bash
# 仅重启新版栈应用层（绝不使用 down -v，避免误删卷；绝不触碰旧版 stack）
ssh linux5 '
  cd /data/cropcanon-v2
  docker compose up -d --no-deps opencode-tunnel app
  docker exec cropcanon-stage-frontend nginx -s reload
'

# 查看应用或隧道实时日志
ssh linux5 'docker logs --tail 100 cropcanon-stage-app'
ssh linux5 'docker logs --tail 50 cropcanon-stage-opencode-tunnel'

# 在 mac2 检查或重启嵌入/重排服务（若需停机释出内存用 stop.sh，恢复用 start.sh）
ssh mac2 '~/cropcanon-embed/status.sh'

# 在 mac2 热重启 OpenCode Go 回环中继
ssh mac2 'launchctl kickstart -k "gui/$(id -u)/local.cropcanon.opencode-relay"'
```

### 3.3 OpenCode Go 密钥轮换与模型白名单调整

OpenCode Go 真实凭据**只存放在 `mac2` 本机**（`0600` 权限），`linux5` 仅持有内网中继 Token：

1. **轮换 OpenCode Go 上游 API Key**：
   - 仅在 `mac2` 覆盖 `~/.config/cropcanon-opencode-relay/provider.key`（以及如需同步人工 OCR 对照则同步 `~/.config/cropcanon-ocr-relay/provider.key`），保持 `chmod 600`；
   - 执行 `launchctl kickstart -k "gui/$(id -u)/local.cropcanon.opencode-relay"`；
   - 调用 `GET http://127.0.0.1:29625/v1/usage` 确认返回 `HTTP 200`；**`linux5` 端无需修改任何配置**。
2. **扩增允许转发的 OpenCode Go 模型**：
   - 在 `mac2` 创建 `~/.config/cropcanon-opencode-relay/allowed_models.json`（JSON 字符串数组，例如 `["deepseek-v4.1-flash", "hy4-flash", "mimo-v2.6-flash"]`），`chmod 600` 后重启 LaunchAgent；
   - 再于 `19522` Web 后台新增对应模型行（Provider 选 `opencode_go`，Base URL 填 `http://opencode-tunnel:18195/v1`，API Key 填中继 Token）。
3. **配额与费用防踩坑**：
   - `deepseek-v4.1-flash` 与 `hy4-flash` 共享 Go 月池（`$10` 档折算 `$100/月`，5 小时限额 20%、周限额 50%）；
   - 工作日北京时间 **09:00–12:00** 与 **14:00–18:00** `deepseek-v4.1-flash` 触发 `2×` 扣额倍率，高频辅助与快速问答已自动分流给无 `2×` 倍率的 `hy4-flash`；
   - 中继内置 5 分钟缓存的 `/v1/usage` 护栏，任一窗口达 `>=99%` 或 `rate-limited` 时自动返回 `429`，防止意外透支；若确实用尽月池，可在 `19522` 模型管理中将默认问答临时切回备选行。

---

## 四、数据入库、长书晋升与备份灾备 SOP

### 4.1 正式长书入库与页码质检标准流程

1. **上传与解析**：通过 `19522` Web 或 API 上传至 `甘蔗书籍`（正式库）或 `甘蔗书籍隔离验收库`（先审后升）。`app:qa-1214-r15` 已内置 `RemapBlocks` 保真修复，常规文字型 PDF 自动保留绝大部分页码定位。
2. **缺失页码离线精补（如需）**：若特大长书（500+ 页）仍有未定位切片，可使用 `scripts/book_page_candidates.py` 基于原件 `pdftotext` 文字层做零伪造 BBox 的双 96 字符唯一锚点匹配，并先导出 `rollback-locators.jsonl`（`0600`）留底后再受控回写。
3. **合规解除 `ParseRisk` 隔离（仅限验收通过后）**：
   - 必须严格遵循 `internal/cropcanon/quarantine/quarantine.go` 的 `ApplyToKnowledge` 契约：同步清理 `chunks.tag_id`、`embeddings.tag_id`、置 `knowledges.metadata.parse_risk = false`、**删除 `quarantine_tag_id`**，并将原 `risk_reasons` 迁至 `resolved_risk_reasons` 保留审计轨迹；
   - 解除后务必在 `audit_mode=false` 默认检索下执行前/中/后段至少 3 组活体探针，确认目标切片命中第 1 名且页码精确。

### 4.2 每日加密备份与真机灾备恢复 SOP（实测 `0` 错误）

- **备份路径与内容**：`linux5:/data/cropcanon-v2/backups/daily-<YYYYMMDDTHHMMSSZ>/`，包含：
  - `stage.dump`（Postgres 自定义格式全库备份，含 155,669 条 2048 维向量与 ParadeDB 索引定义）
  - `minio/`（硬链增量对象存储）
  - `duckdb/`（`AgriStats` 统计库）
  - `graph.json`（Neo4j 农学知识图谱导出）
  - `config.aesgcm`（`.env`、`docker-compose.yml`、`llm-bridge.conf` 的 AES-GCM 加密打包）
  - `OK.json`（校验汇总与表行数快照）
- **真机恢复 3 条实测硬要求（演练沉淀，漏任一条均会报错）**：
  1. **洁净建库**：目标数据库必须执行 `CREATE DATABASE <db> TEMPLATE template0;`，否则 `paradedb/paradedb:v0.25.11-pg17` 镜像预建的 `paradedb` schema 会导致 `pg_restore --exit-on-error` 冲突退出；
  2. **充足共享内存**：恢复目标 Postgres 容器必须设置 **`--shm-size=4g`** 或更高（PG17 并行重建 15 万+ 条 2048 维 HNSW 索引约需 `2.14 GiB` `/dev/shm`，`1g` 会报 `No space left on device`）；
  3. **配置解密内存参数**：使用 Python `hashlib.scrypt` 解密 `config.aesgcm`（`N=32768, r=8, p=1`）时必须显式传入 `maxmem=64*1024*1024`。
- **标准隔离演练恢复命令框架**：
  ```bash
  # 1) 启动无网一次性验证容器（绝不触碰现网卷与端口）
  docker run -d --name cropcanon-dr-drill --network none --shm-size=4g \
    -e POSTGRES_USER=drill -e POSTGRES_PASSWORD=<TEMP_PW> -e POSTGRES_DB=postgres \
    -v /data/cropcanon-v2/backups/daily-<STAMP>/stage.dump:/backup/stage.dump:ro \
    paradedb/paradedb:v0.25.11-pg17

  # 2) 等待 TCP 127.0.0.1:5432 就绪（避免 initdb 阶段本地 socket 假就绪）
  # 3) 使用 TEMPLATE template0 建库并全量还原
  docker exec cropcanon-dr-drill psql -U drill -d postgres -c "CREATE DATABASE drill_db TEMPLATE template0;"
  docker exec cropcanon-dr-drill pg_restore --exit-on-error -U drill -d drill_db /backup/stage.dump

  # 4) 核对行数与 2048 维索引后立即销毁演练容器
  docker rm -f cropcanon-dr-drill
  ```

---

## 五、离线编译、发版与一键回滚 SOP

### 5.1 离线构建新版 `app` 镜像（零外网依赖）

`linux5` 已缓存全部 Go 模块（Docker 卷 `cropcanon-go-pkg` 与 `cropcanon-go-cache`）及离线工具链 `cropcanon-golang:1.26-bookworm`：

```bash
# 1) 离线跑 -race 单测（示例）
docker run --rm --network none \
  -v <SRC_DIR>:/src:ro -v cropcanon-go-pkg:/go/pkg -v cropcanon-go-cache:/root/.cache/go-build \
  -e GOPROXY=off -e GOSUMDB=off -w /src cropcanon-golang:1.26-bookworm \
  go test -race -count=1 ./internal/models/providers/... ./internal/sourceloc/...

# 2) 离线编译二进制（必须 CGO_ENABLED=1，支持 DuckDB 与 gojieba）
docker run --rm --network none \
  -v <SRC_DIR>:/src:ro -v cropcanon-go-pkg:/go/pkg -v cropcanon-go-cache:/root/.cache/go-build \
  -v /data/cropcanon-v2/<NEW_TAG>/bin:/out \
  -e GOPROXY=off -e GOSUMDB=off -e CGO_ENABLED=1 -w /src cropcanon-golang:1.26-bookworm \
  go build -o /out/WeKnora ./cmd/server

# 3) 基于上一稳定镜像增量打新标签并重启（先备份 docker-compose.yml）
cp /data/cropcanon-v2/docker-compose.yml /data/cropcanon-v2/docker-compose.yml.bak.pre-<NEW_TAG>
# 构建：FROM cropcanon-stage-app:qa-1214-r15 + COPY --chmod=755 WeKnora /app/WeKnora
# 更新 compose 中 app.image 后：
cd /data/cropcanon-v2 && docker compose up -d --no-deps app && docker exec cropcanon-stage-frontend nginx -s reload
```

### 5.2 快速回滚方法

- **回滚 `app` 镜像与隧道配置**：恢复 `/data/cropcanon-v2/docker-compose.yml.bak.pre-opencode-r15`（或将 `app.image` 改回 `cropcanon-stage-app:qa-1213-r14`），执行 `docker compose up -d --no-deps app && docker exec cropcanon-stage-frontend nginx -s reload`。
- **回滚模型与智能体绑定**：参照 `/data/cropcanon-v2/ingest/models-agents-backup-20261214-r15.json` 通过 `19522` API 或后台恢复原模型/智能体设置。
- **回滚 `mac2` 中继**：执行 `launchctl bootout "gui/$(id -u)/local.cropcanon.opencode-relay"` 即可停止新增中继，对原有 `ocr_relay.py`、嵌入/重排及 PaperPipe 零影响。

---

## 六、常见故障排查速查表

| 现象 | 优先排查原因 | 处理步骤 |
|---|---|---|
| 访问 `:19522` 返回 **`502 Bad Gateway`** | 重建 `cropcanon-stage-app` 后 Nginx 缓存了旧容器 IP | `docker exec cropcanon-stage-frontend nginx -s reload` |
| 对话报错 **`status 429`** / 额度提示 | OpenCode Go 5 小时/周/月池达到 `>=99%` | 在 `mac2` 查 `/v1/usage` 确认重置时间；临时改用备选模型或等 5 小时窗口重置 |
| 对话报错 **`status 503` / 连接 `opencode-tunnel` 失败** | `cropcanon-stage-opencode-tunnel` 断连或 `mac2` `local.cropcanon.opencode-relay` 未起 | 1) `linux5` 查 `docker ps` 与 `docker logs cropcanon-stage-opencode-tunnel`；2) `mac2` 查 `lsof -nP -iTCP:29625` 与 `launchctl kickstart`；3) 检查 `mac2` 系统代理是否正常运行（**只读排查，勿强杀代理**） |
| 对话报错 **`403 model not allowlisted`** | 请求的模型名不在 `mac2` 中继白名单内 | 核对模型名拼写（仅允许 `deepseek-v4.1-flash`、`hy4-flash`、`mimo-v2.6-flash`）或更新 `allowed_models.json` |
| 检索/入库报向量或重排超时 | `mac2` `:18181` 或 `:18182` 进程异常 | 在 `mac2` 执行 `~/cropcanon-embed/status.sh`，必要时执行 `start.sh` |
| 某篇刚解除风险的文档默认模式依然搜不到 | 解除风险时遗留了 `knowledges.metadata.quarantine_tag_id` 或 `embeddings.tag_id` | 检查该文档 `metadata` 与 `chunks`/`embeddings` 表 `tag_id`，按 `ApplyToKnowledge` 契约清空 `quarantine_tag_id` |
| 查询 2021–2022 全球甘蔗总产量提示“待复核” | **正常安全行为**（触发 `AgriStats` 跨年重复数据冲突护栏） | 改查 2023 年、单产指标或国内独立年鉴数据；待引入权威替代源并核验后再放开 |
| `linux5` 显存告警 | 检查是否有误启 GPU 容器 | 运行 `nvidia-smi --query-compute-apps=...`，确认 CropCanon 容器显存严格为 `0 MiB` |
