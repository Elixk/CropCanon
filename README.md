<p align="center">
  <a href="https://github.com/Elixk/CropCanon">
    <img src="./docs/images/cropcanon/readme-hero.jpg" alt="CropCanon — 面向作物科学与农业科研的证据驱动知识平台" width="100%">
  </a>
</p>

<h1 align="center">CropCanon</h1>

<p align="center">
  <strong>面向作物科学与农业科研的证据驱动知识问答、统计分析与文献质检平台</strong>
</p>

<p align="center">
  <a href="https://github.com/Elixk/CropCanon"><img alt="CropCanon Edition" src="https://img.shields.io/badge/CropCanon-Modern%20Botanical%20Studio-1B4D3E?style=flat-square&labelColor=15221D"></a>
  <a href="./docs/DEVELOPMENT_RECORD.md"><img alt="Development Record" src="https://img.shields.io/badge/docs-二开记录与运维手册-C85A32?style=flat-square&labelColor=15221D"></a>
  <a href="./docs/api/cropcanon-v1-contract.md"><img alt="API Contract" src="https://img.shields.io/badge/API-v1%20Contract-1B4D3E?style=flat-square&labelColor=15221D"></a>
  <a href="./LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-1B4D3E?style=flat-square&labelColor=15221D"></a>
  <a href="https://github.com/Elixk/CropCanon/stargazers"><img alt="GitHub Stars" src="https://img.shields.io/github/stars/Elixk/CropCanon?style=flat-square&labelColor=15221D&color=C85A32"></a>
  <br/>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.25%2B-1B4D3E?style=flat-square&labelColor=DFE9E1">
  <img alt="Vue 3.5" src="https://img.shields.io/badge/Vue-3.5%20%2B%20Vite-1B4D3E?style=flat-square&labelColor=DFE9E1">
  <img alt="ParadeDB PG17" src="https://img.shields.io/badge/ParadeDB-PG17%20%2B%20pgvector%202048d-1B4D3E?style=flat-square&labelColor=DFE9E1">
  <img alt="DuckDB" src="https://img.shields.io/badge/AgriStats-DuckDB%20Deterministic-C85A32?style=flat-square&labelColor=DFE9E1">
</p>

<p align="center">
  <a href="#项目概览">项目概览</a> ·
  <a href="#核心科研能力">核心科研能力</a> ·
  <a href="#系统架构与零显存设计">系统架构</a> ·
  <a href="#界面美学现代植物悬浮工作台">工作台美学</a> ·
  <a href="#模型驱动与知识库基线">模型与知识基线</a> ·
  <a href="#快速部署与开发">快速部署</a> ·
  <a href="#工程文档索引">工程文档</a>
</p>

---

## 项目概览

**CropCanon** 是面向作物科学（当前以甘蔗科研为核心生产语料，支持多作物分库扩展）深度定制的开源科研知识平台。系统围绕农业文献**双栏扫描多、专著页码长、中英拉丁学名混杂、统计年鉴易串口径、科研引文容错率为零**五大真实痛点构建，将**质量感知解析、数据库级风险隔离、农学本体检索、确定性 DuckDB 统计计算、前后双防幻觉核验与无人值守学术文献入库**收敛于统一工作台。

- **每一句结论可核验**：生成前证据覆盖门禁 + 生成后逐句原句、数值、单位、量级、表格行与否定翻转核验，支持虚构标准号/品种号自动拒答。
- **长篇专著页级可溯源**：`[0, 1]` 归一化 PDF 页码与 BBox 锚定，长书自动解析精确行配对与局部窗口对齐，杜绝跨页跳越掉页码。
- **统计查询零自由编造**：`AgriStats` DuckDB 确定性统计引擎配合跨年重复源冲突守卫，返回可审计 SQL 与明确待复核提示。
- **不抢占训练 GPU 显存**：核心业务与数据库运行在 Linux 节点（GPU 显存占用 `0 MiB`），高维向量化与重排卸载至 Apple Silicon 统一内存节点，大模型经回环白名单中继安全接入零留存云端推理。

---

## 核心科研能力

<p align="center">
  <img src="./docs/images/cropcanon/readme-capabilities.jpg" alt="CropCanon 三大核心能力：01 证据驱动科研问答与长书页码溯源、02 AgriStats 确定性统计与源冲突守卫、03 质量感知解析、ParseRisk 隔离与自动文献入库" width="100%">
</p>

<table>
  <tr>
    <td width="33%" valign="top">
      <strong>01 · 证据驱动科研问答与专著页码溯源</strong><br/><br/>
      <ul>
        <li><strong>多作物域路由</strong>：单作物查询硬隔离他作物库，跨作物比较按需桥接，默认排除 <code>ParseRisk</code> 与废止标准。</li>
        <li><strong>农学本体同义词扩展</strong>：内置中英俗名、拉丁学名（如 <em>Saccharum officinarum</em>）与性状简称词典，原精确词权重最高。</li>
        <li><strong>SAG2 按需多跳 + DPP 多样性重排</strong>：防止单页相邻切片霸占 Top-K，支持 <code>doc_outline</code> 目录树下钻与 <code>read_vision_page</code> 按页视觉核查。</li>
        <li><strong>前后双防幻觉核验</strong>：逐句核对 <code>[S1]</code> 原文重叠、数值量级容差（<code>1/1e3/1e6/1e9</code>）、表格行列与否定词，经 SSE 输出 <code>supported / unsupported / abstained</code>。</li>
      </ul>
    </td>
    <td width="33%" valign="top">
      <strong>02 · AgriStats 确定性农业统计引擎</strong><br/><br/>
      <ul>
        <li><strong>结构化 DuckDB 直查</strong>：覆盖全球/分省/东盟产量、面积、单产与产糖量统计表，确定性规划并附带可审计 SQL 与多口径单位换算。</li>
        <li><strong>异常源冲突护栏</strong>：自动识别并拦截含跨年重复污染的 2021–2022 历史统计表（同步屏蔽其原始文本切片进入生成上下文），返回明确待复核提示，同时保留正常年份与独立年鉴指标正常返回。</li>
        <li><strong>科研图表载荷</strong>：输出标准化对比柱状图与趋势曲线结构，配合工作台 <code>tabular-nums</code> 精确呈现。</li>
      </ul>
    </td>
    <td width="33%" valign="top">
      <strong>03 · 质检解析、风险隔离与自动文献入库</strong><br/><br/>
      <ul>
        <li><strong>入库前置质检 + PDF 5 路路由</strong>：拦截坏 PDF 与知网 CAJ，升级 DOCX OMML 公式与 Symbol PUA 还原，按 <code>TEXT / TABLE / GARBLED / SCAN / GRAPHIC</code> 路由，支持外置 <code>GROBID</code> 与 <code>MinerU</code>。</li>
        <li><strong>数据库级 ParseRisk 零泄漏隔离</strong>：ParadeDB BM25 与 pgvector 双路径 SQL <code>WHERE</code> 强制过滤，默认检索 0 泄漏，审计模式可定点召回并唤起 <code>OcrReviewDrawer</code> 人工审校。</li>
        <li><strong>PaperPipe 原生 PDF 接收闭环</strong>：强制 <code>SHA-256 / MD5</code> 指纹核验、<code>HTTP 409 duplicate_file</code> 幂等重放恢复与单库作用域 <code>X-API-Key</code>，对接独立 <code>PaperPipe-V2</code> 实现 OA 24×7 + 机构窗口无人值守自动入库。</li>
      </ul>
    </td>
  </tr>
</table>

---

## 系统架构与零显存设计

<p align="center">
  <img src="./docs/images/cropcanon/readme-architecture.jpg" alt="CropCanon 双机分工与受控中继架构：浏览器植物工作台、Linux 核心数据与解析栈、Apple Silicon 本地向量重排与自动文献推流、零留存云端模型中继" width="100%">
</p>

CropCanon 采用**“双机分工 + 受控回环中继”**架构，确保核心业务容器在 Linux 训练服务器上保持 **`0 MiB` GPU 显存占用**，同时兼顾高维检索精度、科研数据隐私与成本可控：

| 节点 / 层级 | 核心组件与职责 | 运行模型 / 关键特性 |
|---|---|---|
| **应用与数据主节点**（Linux Docker 隔离栈） | `frontend`（Nginx）、`app`（Go 核心 / 检索 / 核验 / AgriStats DuckDB）、`postgres`（ParadeDB PG17 + pgvector 2048d）、`redis`、`minio`、`neo4j`、`docreader`（gRPC）、`grobid`、无网只读 `ocr` 沙箱、`opencode-tunnel` / `ocr-tunnel` | 仅 CPU 轻量 `RapidOCR` 与 `GROBID` CRF；**GPU 显存占用 `0 MiB`**；每日定时 AES-GCM 加密全量备份（经独立无网真机 `0` 错误恢复演练） |
| **本地推理与文献协同节点**（Apple Silicon 统一内存） | `Qwen3-Embedding-8B`（2048 维）、`Qwen3-Reranker-4B`、OpenCode Go 回环白名单中继（`scripts/cropcanon/opencode_relay.py`）、人工 OCR 对照中继、以及独立维护的 `PaperPipe-V2` 后台守护 | 向量化与重排常驻本地 MPS（**零 API 费用、切片不出内网**）；云端 API 凭据严格隔离在本机回环中继内；`PaperPipe-V2` 经加密 SSH 隧道自动推送终稿 PDF |
| **零留存云端推理层**（经回环白名单中继访问） | 仅放行通过隐私审计的零留存、不训练、无地区限制模型，支持实时 SSE 分块透传与 `/v1/usage` 配额熔断 | 主科研问答 `deepseek-v4.1-flash`（`reasoning_effort=none` 省 10× 消耗）、辅助/快答/主力视觉 `hy4-flash`、视觉交叉复核 `mimo-v2.6-flash` |

---

## 界面美学：现代植物悬浮工作台

前端围绕 **Direction B（*Modern Botanical Studio* · 现代植物悬浮工作台）** 深度重构，彻底摒弃生硬灰线后台框与高饱和暗黑霓虹，提供安静、通透、高可读性的学术阅读与检索体验：

- **统一色彩语言**：雾鼠尾草画布 `#E8EFE9` · 侧栏鼠尾草纸面 `#DFE9E1` · 悬浮纯白主卡片 `#FFFFFF` · 深松苔绿主品牌 `#1B4D3E` · 赤陶橙重点标注 `#C85A32`（PDF BBox 高亮、对比图表与风险提示）· 薄荷核验浅绿 `#DFF1E4`，同步标定暗色 *Obsidian Botanical* 模式。
- **科研专属交互面**：三栏悬浮问答与原文页码/BBox 联动抽屉、`[S1]` 逐句核验徽章、作物典藏分层管理、`OcrReviewDrawer` 隔离文档对照审校抽屉，以及 `cropcanon-operations` 备份与集群健康运维看板。

---

## 模型驱动与知识库基线

当前生产实例已通过全栈端到端实测验证（截至 `2026-12-15`）：

| 维度 | 实测基线 |
|---|---|
| **知识库规模** | 全站 `11` 个知识库、`1,485` 份活跃文档、`156,413` 条切片与 `156,413` 条 `2048` 维向量（严格 1:1，0 孤立）；正式 `甘蔗书籍` 库 `9/9` 本全覆精确页码定位（单书覆盖率 `92%–100%`，`0` 风险） |
| **科研问答与核验** | `甘蔗科研问答` 跨专著精准引用并返回 `status: "supported"`（`3/3` 全过）；`AgriStats` 确定性通道毫秒级响应并准确拦截 2021–2022 源冲突；`ParseRisk` 默认检索 `0` 泄漏 |
| **双视觉读图 OCR** | 实测读取真实专著复杂表格页，`hy4-flash`（`5.28s`）与 `mimo-v2.6-flash` 交叉复核均精准提取比较符（`≤` / `≥`）与百分比阈值 |
| **自动化文献闭环** | 接入主 `PaperPipe-V2`（OA 24×7 + 机构服务窗 `07:00–23:00` + 双层标题强校验 + 无日上限推送），实机通过 `200 → ready → 409 duplicate_file` 幂等重放，新入库正刊论文默认混合检索均命中第 1 名 |

---

## 快速部署与开发

### 1. 使用隔离编排启动 CropCanon

仓库提供独立网段与隔离端口段的 [`deploy/docker-compose.cropcanon.yml`](./deploy/docker-compose.cropcanon.yml) 及发行配置 [`config/cropcanon.yaml`](./config/cropcanon.yaml)，避免与宿主既有服务冲突：

```bash
git clone https://github.com/Elixk/CropCanon.git
cd CropCanon

# 1. 准备环境变量（设置持久化 32 字节 SYSTEM_AES_KEY、JWT_SECRET、CROPCANON_AGRISTATS_DIR 等）
cp .env.example .env

# 2. 启动 CropCanon 隔离容器栈（默认前端 127.0.0.1:18080，后端 127.0.0.1:18081）
docker compose -f deploy/docker-compose.cropcanon.yml --env-file .env up -d --build
```

> 若需将 `Qwen3-Embedding-8B` / `Qwen3-Reranker-4B` 与 OpenCode Go 回环中继部署在独立 Apple Silicon 节点并保持 Linux 主节点 `0 MiB` GPU 占用，请按 [生产部署、操作与维护手册](./docs/ops/OPERATIONS_AND_MAINTENANCE_MANUAL.md) 执行标准双机配置。

### 2. 本地开发与离线回归测试

```bash
# 后端 Go 核心包回归测试（Linux amd64 / CGO 环境）
go test -race ./internal/sourceloc/... ./internal/models/providers/... ./internal/cropcanon/...

# 前端构建与 CropCanon 单元测试
cd frontend && npm ci && npm test

# Python 脚本单元测试（长书精确页码候选 + OpenCode Go 回环中继）
python3 -m unittest scripts/test_book_page_candidates.py scripts/cropcanon/test_opencode_relay.py
```

---

## 工程文档索引

| 文档 | 内容说明 |
|---|---|
| [现网运行情况与成品直接交付说明](./docs/ops/RUNTIME_HANDOVER_STATUS.md) | 面向免迁移直接交付使用方的现网运行态快照：入口、双机服务、11 知识库资产、模型与智能体、共存禁区与到期日历 |
| [二次开发完整记录文档](./docs/DEVELOPMENT_RECORD.md) | 痛点对照、M1–M7 与阶段 2 全模块改造细节、源码索引、实测验收指标与现存边界 |
| [生产部署、操作与维护手册](./docs/ops/OPERATIONS_AND_MAINTENANCE_MANUAL.md) | 双机拓扑、每机服务与端口表、零触碰共存红线、日常巡检、模型配额运维、长书入库与灾备恢复 SOP |
| [CropCanon API v1 契约](./docs/api/cropcanon-v1-contract.md) | 领域扩展接口、SSE 核验载荷、AgriStats、OCR 审核与运维状态接口定义 |
| [运维资料与阶段台账索引](./docs/ops/README.md) | 验收基线、灾备方案与专项运维索引 |

---

## 致谢与开源许可

- **开源协议**：本项目遵循 [MIT License](./LICENSE)。
- **上游致谢**：CropCanon 以开源知识管理框架 [Tencent/WeKnora](https://github.com/Tencent/WeKnora)（`v0.9.0`，MIT License）为工程底座进行农业科研领域深度二次开发；同时在文档解析与农学能力建设中遵循开源许可协议借鉴或外置集成了 `ParadeDB`、`DuckDB`、`Docling`、`GROBID`、`MinerU`、`RapidOCR` 与 `Planteome` 等优秀开源项目与科学本体。
