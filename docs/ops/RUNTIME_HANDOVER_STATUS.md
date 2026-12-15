# CropCanon 现网运行情况与成品直接交付说明

> **文档用途**：面向成品直接接管与免迁移使用方的现网运行态总览（交接核验时间：`2026-12-15 17:52 CST`）。  
> **现网版本**：`cropcanon-stage-app:qa-1214-r15` · `docreader:qa-1215-r9` · `frontend:qa-1212-r7` · `PaperPipe-V2`（`cad7042`）  
> **配套手册**：[生产部署、操作与维护手册](OPERATIONS_AND_MAINTENANCE_MANUAL.md) · [二次开发完整记录文档](../DEVELOPMENT_RECORD.md) · [API v1 契约](../api/cropcanon-v1-contract.md)  
> **安全说明**：本文档不含任何真实主机 IP、系统用户名、登录口令或 API 明文密钥；管理员登录账密、SSH 连接信息与离线密钥材料请通过线下安全通道单独移交。

---

## 一、成品就绪结论（可直接原址使用，无需迁移）

**当前部署在现网双机上的 CropCanon 已处于完整可运行、免迁移直接交付状态**：

- **访问入口**：浏览器打开 `http://<linux5-host>:19522` 登录即可使用（已预置 `2` 个管理员账号，管理员登录后可在后台为课题组成员开设普通账号；后端 API 调试端口为 `:19580`）。
- **核心能力全绿**：甘蔗科研文献问答、跨专著页码/BBox 溯源、逐句防幻觉核验（`supported` / `unsupported` / `abstained`）、`AgriStats` 确定性农业统计查询与冲突护栏、双视觉模型读图 OCR、`ParseRisk` 数据库级零泄漏隔离、无人值守论文自动入库及每日凌晨加密全量备份均已在线运行。
- **硬件零干扰**：`linux5` 全部 12 个容器运行稳定，双张 RTX 4090 上 **CropCanon 显存占用恒为 `0 MiB`**，不抢占任何训练卡算力；向量化与重排由 `mac2` Apple Silicon 统一内存本地常驻承担（零 API 费用，已连续稳定运行超过 **10 天 18 小时**）。

---

## 二、现网运行节点与服务全景（实机实时核验）

系统当前原址分布在两台局域网主机与一个零留存云端推理订阅上，无需重装即可直接维持运行：

### 2.1 `linux5` 主业务节点（12 个隔离容器 + 1 条定时灾备）

数据根目录：`/data/cropcanon-v2/`（当前共占用 **`61 GiB`**，所在 `/data` 分区剩余 **`86 TB`**，仅使用 `3%`）；历史语料盘以只读方式挂载于 `/data/cropcanon/corpus`。

| 容器名 | 现网镜像 | 端口 / 通道 | 当前状态 | 职责 |
|---|---|---|---|---|
| `cropcanon-stage-frontend` | `qa-1212-r7` | **`0.0.0.0:19522 → 80`** | `healthy` | 对外唯一 Web 工作台与 API 反向代理 |
| `cropcanon-stage-app` | `qa-1214-r15` | `0.0.0.0:19580 → 8080` | `healthy` | Go 主程序、检索融合、核验器、AgriStats DuckDB、PaperPipe 接收端 |
| `cropcanon-stage-postgres` | `paradedb:v0.25.11-pg17` | `127.0.0.1:15532` | `healthy` | 主库 + ParadeDB BM25 + pgvector `2048` 维向量库 |
| `cropcanon-stage-redis` | `redis:7.0-alpine` | `127.0.0.1:16579` | `healthy` | Asynq 异步解析队列、会话锁与缓存 |
| `cropcanon-stage-minio` | `pgsty/minio` | `127.0.0.1:19500/19501` | `healthy` | 原始文献 PDF/DOCX 与渲染图像存储 |
| `cropcanon-stage-neo4j` | `neo4j:2025.10.1` | `127.0.0.1:17574/17787` | `healthy` | 农学有向本体知识图谱 |
| `cropcanon-stage-docreader` | `qa-1215-r9` | 内网 gRPC `:50051` | `healthy` | PDF 5 路质检解析（含单页坏对象容错与 `MIN_PDF_PAGES=1`）、Word OMML/PUA 还原与页图渲染 |
| `cropcanon-stage-grobid` | `grobid:0.8.2-crf` | `127.0.0.1:18570` | `healthy` | 学术 PDF 章节结构与参考文献剥离 |
| `cropcanon-stage-ocr` | `docreader:v2` | `network_mode: none` + Unix Socket | `healthy` | 无网只读 CPU RapidOCR 隔离沙箱 |
| `cropcanon-stage-opencode-tunnel` | `ocr-tunnel:qa-1212-r7` | 内网 `opencode-tunnel:18195` | `healthy` | 受限 SSH 隧道，仅端口转发至 `mac2` `:29625` |
| `cropcanon-stage-ocr-tunnel` | `ocr-tunnel:qa-1212-r7` | 内网 Unix Socket | `healthy` | 人工 OCR 逐页对照专用 SSH 隧道（至 `mac2` `:29624`） |
| `cropcanon-stage-llm-bridge` | `frontend:v2` | 历史遗留 | 运行中 | 已无在线模型依赖，保留作缓冲 |

- **每日自动备份**：`crontab` 每日北京时间 `03:20` 执行 `/data/cropcanon-v2/backups/daily.py`，最新备份 `2026-12-15 03:21 CST`（`20261214T192100Z`）状态为 **`OK`**，且已完成独立无网真机 `0` 错误恢复演练（`111s`）。

### 2.2 `mac2` 本地推理与自动入库节点（7 项监听服务）

| 服务 / 守护任务 | 监听地址 | 运行实态 | 核心作用 |
|---|---|---|---|
| **CropCanon 向量化**（`~/cropcanon-embed/`） | `*:18181` | 持续运行 `10天18小时+`（RSS `~690 MB`） | `Qwen/Qwen3-Embedding-8B`（`2048` 维本地 MPS，零费用） |
| **CropCanon 重排**（`~/cropcanon-embed/`） | `*:18182` | 持续运行 `10天18小时+`（RSS `~685 MB`） | `Qwen/Qwen3-Reranker-4B`（本地 MPS，零费用） |
| **OpenCode Go 白名单中继**（`local.cropcanon.opencode-relay`） | `127.0.0.1:29625` | 稳定运行（RSS `~54 MB`） | 保管云端 Key（不出本机），白名单透传 3 款零留存模型并执行配额熔断 |
| **人工 OCR 对照中继**（`local.cropcanon.ocr-relay`） | `127.0.0.1:29624` | 稳定运行（RSS `~30 MB`） | 固定 `hy4-flash` 逐页人工审核对照（每日 3 槽） |
| **PaperPipe-V2 文献工作台与后台守护**（`local.paperpipe.{v2,daemon,cropcanon}`） | `*:8766`、`127.0.0.1:29522` | 全部在线，守护最近退出码 `0` | 每 5 分钟轮询甘蔗新论文（OA 24×7 + CARSI `07:00–23:00` + 标题双层硬过滤 + 无日配额上限）经加密隧道自动送入 CropCanon |

---

## 三、已交付知识库资产盘点（实机实时统计）

测试与重复验收知识库（原 6 个测试/验收库及 1 个测试智能体）已带 `0600` 备份全部清理完毕（孤立向量 `0`）。现网已按「**甘蔗核心生产五库 + 26 个全作物与植物学扩展库**」结构整理完毕（总计 **`31` 个正式知识库**、**`8` 个在线智能体**）：

### 3.1 甘蔗核心生产五库（已全部完成，100% 就绪）

| 知识库名称 | `kb_id` | 活跃文档 | Wiki 开关 / 现有页数 | 说明 |
|---|---|---:|---|---|
| **甘蔗论文** | `51ed73b6-d244-4821-a454-38239613e8d0` | `1,280` | `false` / `0` | 正式主库（`1,280/1,280 completed`、`0` 失败，含 `PaperPipe-V2` 自动续增与 4 篇 VLM 完整转录老论文；`179` 篇风险/扫描件隔离） |
| **甘蔗标准政策专利** | `de92e8a2-72bd-4c64-a658-6a9c45f3eaf3` | `156` | `false` / `0` | 国标/行标/地方抗旱与栽培标准、政策与专利（`156/156 completed`、`0` 失败；含 2 份 `hy4-flash` 完整转录的 2025 广西抗旱通知，`104` 份扫描/风险件隔离） |
| **甘蔗农学专题Wiki** | `291d9ca0-2c56-4b63-87fe-838aa824b446` | `26` | **`true` / `283`** | 已整合 15 篇旧版精品甘蔗品种/病害/产糖对比专题并由 `hy4-flash` 扩充至 `283` 页农学 Wiki |
| **甘蔗书籍** | `64316413-cb94-4ace-8f6d-ecb6e72b20b0` | `9` | **`true`**（新书自动生成） | **9 本权威英文甘蔗专著全部 0 风险且 92%–100% 精确页码定位** |
| **甘蔗统计数据** | `5a675a85-fb2c-4cbe-965b-4b9cde91fad6` | `8` | `false` / `0` | `8/8 completed`、`0` 失败（5 份单页统计年鉴已由 `hy4-flash` 完整转录），配合 `AgriStats` DuckDB 6 张结构化统计表（2021–2022 异常源已代码拦截） |

### 3.2 全作物与植物学扩展库（26 个分库，`10,085` 篇原件，后台自动导入中）

为补齐旧版 `19222` / `RAGFlow` 中除甘蔗外的全作物与通用植物学语料，已按 `DOMAIN_ROUTE` 命名规范创建 **16 个单一作物分库**（水稻 `1,662`、玉米 `1,052`、番茄 `631`、大豆 `542`、柑橘 `227`、葡萄 `209`、马铃薯 `191`、油菜 `188`、茶树 `167`、花生 `100`、小麦 `81`、香蕉 `75`、木薯 `69`、西瓜 `42`、高粱 `20`、甘薯 `8`）及 **10 个通用/跨作物植物学分库**（`KB_Plant_General` `2,568`、分子机理 `514`、基因组 `446`、生理 `441`、病害 `342`、栽培 `199`、多作物 `173`、方法 `112`、资源 `16`、综述 `10`），全部采用免费 `mac2` `2048` 维本地向量化（关闭批量 Wiki/图谱，**零云端模型消耗**、`linux5` GPU 占用 `0 MiB`）：

- **交接时刻实时进度（`2026-12-15 17:52 CST`）**：已入库 **`1,033 / 10,085`（`10.2%`）**，其中 **`12 / 26` 个分库已 100% 完结**（多作物综合 `173`、茶树 `167`、植物方法 `112`、花生 `100`、小麦 `81`、香蕉 `75`、木薯 `69`、西瓜 `42`、高粱 `20`、植物资源 `16`、前沿综述 `10`、甘薯 `8`），第 13 个分库 `油菜论文 (KB_Rapeseed)` 已至 `160 / 188`；全站现存 **`2,512` 份活跃文档（`2,495` `completed`、`17` 在途、`0` `failed`）**，`290,754` 切片 / `288,575` 条 `2048` 维向量（自 `docreader:qa-1215-r9` 缺页容错上线后持续保持 **`0` 新增失败**）。
- **后台断点续跑进程**：`linux5` 常驻脱钩进程 `/data/cropcanon-v2/ingest/import_all_crops.py`（当前 **`PID 293240`**，PID 文件 `/data/cropcanon-v2/ingest/import_all_crops.pid`，断点文件 `/data/cropcanon-v2/ingest/full-crop-import-state.json`，在途反压上限 `16`，按实测稳态 `2.3–2.5` 篇/分钟预计剩余约 `2.6` 天无人值守自动跑完，期间不影响 `甘蔗科研问答` 正常使用）。
- **一键查看实时导入进度**：在 `linux5` 运行 `/data/cropcanon-v2/ingest/import_progress.sh`（如需暂停：`kill -TERM $(cat /data/cropcanon-v2/ingest/import_all_crops.pid)`，重跑同脚本即自动从断点无损续传）。

---

## 四、已配置模型矩阵、智能体分工与实时配额

### 4.1 在线模型（全部 7 项 `active`，零断连残留）

| 槽位 | 模型 | 是否默认 | 运行路径 | 隐私与实时配额（`2026-12-15 17:52 CST`） |
|---|---|---|---|---|
| **主科研问答（`KnowledgeQA`）** | `deepseek-v4.1-flash` | 默认 | `opencode-tunnel` → `mac2` → OpenCode Go | 0 天留存、不训练、关思考（`reasoning_effort=none`）；5h/周/月已用 **`0% / 0% / 0%`** |
| **高频辅助（`Utility`）& 快答** | `hy4-flash` | 租户辅助默认 | 同上 | 0 天留存、不训练、无工作日白天 `2×` 倍率，与上共享月池（`0%`） |
| **主力视觉读图 / OCR（`VLLM`）** | `hy4-flash` | 默认 | 同上 | 实测真实专著复杂表页 `5.28s` 精准提取 |
| **视觉交叉复核（`VLLM` 备选）** | `mimo-v2.6-flash` | 备选 | 同上 | 0 天留存、不训练，供复杂公式/表格双模型复核 |
| **备用文本对话** | `deepseek/deepseek-v4.1-flash` | 备选 | 第三方兼容 API | 原先配置保留未删，随时可切换 |
| **向量化（`Embedding`）** | `Qwen/Qwen3-Embedding-8B` | 默认 | `mac2:18181` 本地 MPS | **本地免费、切片不出内网** |
| **重排（`Rerank`）** | `Qwen/Qwen3-Reranker-4B` | 默认 | `mac2:18182` 本地 MPS | **本地免费、切片不出内网** |

### 4.2 全部 8 个在线智能体使用建议

- **日常首选 `甘蔗科研问答`**（精准绑定正式甘蔗四库 + `deepseek-v4.1-flash` + `mac2` 重排）：文献问答、专著页码溯源、抗旱等标准阈值查询、以及甘蔗产量/面积/单产统计问答（自动路由 `AgriStats` DuckDB），不受其他作物库导入影响。
- **高频轻量 `Quick Answer`（快速问答）**（绑定 `hy4-flash`）：术语速查、英汉摘要、简单概念解释，响应最快且最省额度。
- **跨作物与深度分析场景**：`Agronomy Research QA`（全作物农学科研问答，自动执行单作物隔离与跨作物桥接）、`Smart Reasoning`（多步推理）、`Agricultural Statistics Analyst` / `Data Analyst`（统计与数据分析）、`Wiki Questioner`（Wiki 知识整理，可查 `甘蔗农学专题Wiki` 283 页内容）、`ParseRisk Audit Reviewer`（风险文档审计与按页看图复核）。

---

## 五、自动运行流水线与使用方日常须知

### 5.1 无人值守论文自动入库（`PaperPipe-V2` → `CropCanon`）

- **当前生效策略**：`mac2` 的 `local.paperpipe.daemon` 每 5 分钟轮询一次甘蔗主题 `cane-daily`，开放获取论文 **24×7** 自动抓筛回传，机构付费论文（Springer / *Sugar Tech* / CNKI / IEEE 等）遵守 **`CarsiWindowGuard`（北京时间 `07:00–23:00`）** 窗口自动抓取，夜间挂起至次日 `07:00` 续抓。
- **防污染与配额**：已启用发现/投递**双层标题强校验**（标题必须命中甘蔗/`Saccharum` 关键词，过滤泛主题漂移与水泥/医学边缘文章）及**无每日数量上限**（`daily_cap=0`，每 5 分钟小批平滑推流）；当前累计已同步 `21` 篇就绪、自动本地拦截离题 `5` 篇（0 上传）、CropCanon 侧隔离 `1` 篇。
- **可选人工辅助**：遇到 Elsevier / RSC / Taylor & Francis 等强人机验证出版社页面时，论文会归入 `needs_human_auth`（当前 `7` 篇），使用方可按需打开 `http://<mac2-host>:8766` 在浏览器完成一次点击即可自动续抓入库，不处理也不影响其余来源自动运行。

### 5.2 接管后严禁触碰的共存禁区（重要！）

因接收方原址运行不再迁移，日常操作两台主机时**必须避开**以下同机共存的其他业务，切勿按进程名批量清理或全局重启 Docker/代理：

- **`linux5` 禁区**：旧版 `cropcanon-*`（`:19222` / `:19380`，7 容器）、`ragflow_v1-*`（6 容器）、`docker-{mysql,es01,minio,redis}-1`（4 容器）、`/data/cropcanon/`（仅只读挂载，勿写删）、以及两张 RTX 4090 上的训练进程。
- **`mac2` 禁区**：`llama-server`（`:18080`）、`LM Studio`（`:41343`）、`exo`（`:52415`）、`plant3d_cluster`、以及系统网络/代理软件（`FlClash` 等）。

### 5.3 关键到期时间与容量关注点（接管运维日历）

| 监控项 | 当前状态 | 关键阈值 / 到期时间 | 处理方式 |
|---|---|---|---|
| **PaperPipe 推流 API Key** (`paperpipe-cane-daily-p04`) | 正常生效（仅授权写 `甘蔗论文` 库） | **`2027-01-11 20:01 CST`** | 到期前在 CropCanon 后台重签单库作用域 Key 并替换 `mac2` `binding.json` |
| **OpenCode Go 订阅账期** | `rolling/weekly/monthly` 均 `0%` | 本周期重置 **`2027-01-13 11:32 CST`** | 续费或更换 Key 时仅需更新 `mac2` `~/.config/cropcanon-opencode-relay/provider.key` 并重启中继 |
| **租户逻辑存储上限** (`tenants.storage_quota`) | 已扩容至 **`500 GiB`**（`/data` 余量 `86 TB`） | 足以容纳全量 26 作物库（`~42 GiB`）及长期增量文献 | 后续按需在数据库 `tenants.storage_quota` 调整 |
| **容器重建后前端 502 预防** | 正常 | 每次单独重建 `cropcanon-stage-app` 后 | 立即执行 `docker exec cropcanon-stage-frontend nginx -s reload` 刷新上游容器 IP |

### 5.4 一分钟健康自检清单（判断系统是否一切正常）

1. 打开 `http://<linux5-host>:19522` 能正常登录，进入运维看板确认 `backup_status: ok` 且最新备份为当日凌晨 `03:20 CST` 左右；
2. 用 `甘蔗科研问答` 提问一个甘蔗专著或 2023 年巴西产量问题，能带 `[S1]` 引用正常返回且核验通过；
3. 如遇问答无响应或检索异常，直接查阅 [生产部署、操作与维护手册 §六 常见故障排查速查表](OPERATIONS_AND_MAINTENANCE_MANUAL.md#六常见故障排查速查表) 按图索骥（含 `mac2` 嵌入/中继、`opencode-tunnel` 与前端 Nginx 一键恢复命令）。

---

## 六、已知边界说明（向使用方透明交底）

1. **2021–2022 全球甘蔗统计表保护拦截**：原始 Word 源表存在跨年数据重复与换算偏差，系统已主动拦截该受污染年份并返回待复核提示；查询 `2023` 年或国内独立年鉴指标正常返回，待取得权威替代数据源核验后方可解除限制。
2. **历史 `ParseRisk` 文档、部分缺页原件与纯扫描件**：低质扫描件、原件真实缺失页面对象的部分期刊 PDF 以及 `11` 篇已完成 `hy4-flash` 精准转录（`149,981` 字）但仍保留 `ParseRisk` 标记的扫描/字体转曲件均处于严格隔离态，**绝不污染默认科研回答**；确需查阅时可切换 `ParseRisk Audit Reviewer` 智能体或使用 `OcrReviewDrawer` 逐页审校，纯扫描专著 `#39`（367 页）/`#41`（257 页）原件继续只读保留在语料盘。
3. **访问端口维持 `19522`**：现网新版继续稳定服务于 `:19522`，旧版 `:19222` 原样保留作为零风险对照与兜底，不强制切流即可长期稳定使用。
