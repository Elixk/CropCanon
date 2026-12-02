# Agent Note: CropCanon 跨栈审查缺陷修复

Status: implemented

Track: dual-track

## Problem

`9358f697a` 的独立源码审查发现图谱证据查询遗漏 ParseRisk、默认中间件端口公开、跨轮 SSE 事件误匹配、核验结果未随消息持久化，以及解析、权限、统计、评测、蒸馏链路的实现缺口。用户已授权按审查报告修复；既有未跟踪状态文件不属于本轮产物。

## Decision

保留既有接口入口及有效数据含义，在生产调用链修复缺陷，补充经过该调用链的回归测试。按审查既定边界验证：消息事件应用、消息存储与重载、图谱来源查询、权限判定、解析预检、统计及核验器公共接口、部署配置展开。先修复信息泄漏与数据串写，再处理功能缺口。测试不可运行时保留明确的未验证记录。

修复轨由原模块负责：图谱查询在 SQL 取源阶段排除隔离件；消息行原子保存结构化结果与引文；事件携带的身份优先于 UI 当前轮；模型功能使用真实配置模型，缺配置明确报错。退役轨移除不安全的身份回退、公开默认凭据、虚构阶段耗时和生产静默启发式蒸馏，不同时维护第二条输出真值路径。

- 消息新增独立 `verification`、`agristats` 字段及 PG 136 / SQLite 53 迁移；拒答后禁止晚到引文与完成事件恢复引文。前端按消息身份处理旧轮事件及引用面板。
- 图谱 SQL 校验文档元数据和分块风险标签；缺少来源仓储时返回 503。迁移文档时，各检索驱动保留 `parse_risk` 标签。CropCanon 原生 PDF 解析先经过 docreader 质检，临时附件拒绝隔离内容。
- 审计请求在流开始前及执行范围解析后检查调用者、目标租户和每个知识库的创建者权限；内置审计 Agent 不提供角色特权。Wiki 沉淀使用已授权消息的持久化核验、正文和引文，不采信客户端核验标志。
- 统计查询在文本召回前尝试，配置目录失效使启动报错。评测不使用标准答案补充证据或虚构阶段耗时。数值核验保留符号、匹配年份，并要求明确量纲换算；不接受任意千倍等价。
- 蒸馏使用租户模型服务，要求完整结构化输出，拒绝截断；采用操作系统文件锁和持久卷。公开响应移除检查点路径。学术源固定元数据 API 来源，身份无法核实的 PDF 不作为已验证全文。
- Compose 公开端口绑定回环地址，数据库、Redis、MinIO、Neo4j 口令必须显式配置。CropCanon 不启动三个沙箱资源回收器。已跟踪历史材料仅替换私有路径/地址；原未跟踪状态文件保持原样。

后续对抗复核继续发现并修复了第一批未覆盖的调用链：

- CropCanon 知识 Agent 在真实工具执行前应用作物/版本范围，共享一次多跳预算；核验开启时仅用服务端来源重新生成答案，规划草稿和推理不发布。后置三态核验保留 `unsupported` 冲突报告，`abstained` 才拒答。恢复前重验当前权限、范围、隔离状态、正文或指纹；空搜索诊断与可引用正文分开记录。引用序号继承已加载历史中的身份，历史正文不充当本轮证据。
- Wiki 的每条标题/摘要命中都保留恢复凭证；整库 Index 逐页检查来源，只展示获授权页面的同版字段及导航映射。旧别名、旧链接、聚合正文和未筛总数不展示，搜索在数据库排名和限额前过滤 Index。旧聚合 Index 快照必须重新开始。只读证据结果、最终证据、暂停快照分别设限；超限不改写已执行写工具的成功状态。快照失败不创建澄清或审批。
- 统计工具中间结果留在工具卡；最终答案卡按澄清后的有效查询选择。清除事件覆盖同轮全部前端分段；JSON `null` 保证清除已持久化旧图表。关闭文字核验不关闭确定性统计卡。DOMPurify 的手工删节点与内置清洗发生二次删除；移除手工删节点，保留禁止标签规则，并用真实 Edge 验证。
- `models` 模板进入启动装配，以 `managed_by=cropcanon` 单独管理，保留人工覆盖和默认模型选择。模型 API Key、App Secret 和网关附加令牌加密后再写入。CropCanon 网关缺少 32 字节 AES 密钥则拒绝写入；加密失败一律传播错误。Compose 要求持久密钥。混合作物知识库纳入逐文档元数据分类，删空的文档白名单不会扩大成整库。
- 学术记录通过全部 DOI/arXiv/PMID 别名联通去重，修复桥接记录遗漏；公开来源 URL 不保留联系人查询参数。蒸馏哈希绑定版本、页数和长度边界，旧检查点须显式 reset。租户 API Key 写入节流使用原子比较交换，测试夹具对共享事件/安装状态加锁并等待工作线程退出。
- 图谱洞察拒绝多段 JSON、未知字段与超限结构；校验嵌套段落实体/关系，错误段落不再被静默忽略。该限制保护请求计算量，不等于已实现完整增量多跳召回。
- 带视觉模型的 CropCanon Agent 通过租户存储读取原始 PDF，用 docreader 渲染指定页并调用调用者的模型。跨页分块不充当单页摘录；视觉模型输出不充当原文证据。Go 与 Python 均限制原 PDF 体积，渲染失败只返回已标明来源的已有材料。
- 同一证据行含多个同量纲数值时，核验按局部文本标签定位唯一值，再检查大小和换算。无法对齐的改写标为 `unsupported`。持久知识元数据复用读入阶段的 ParseRisk 解析，重新索引使用规范标签；图谱 SQL 排除常见旧版显式标记和仅有风险原因的记录。

## Alternatives considered

只在前端隐藏风险结果可以减少改动，但不能保护直调接口；只将核验附加到引文字段可以避免迁移，但拒答清空引文会一并丢失核验。采用来源层过滤及独立消息结果字段，承担双数据库迁移成本。

## Consequences

- 隔离分块不能经普通图谱来源查询返回；无证据校验依赖时拒绝加载持久图谱。
- 旧轮拒答事件只修改旧轮；历史消息包含核验及统计结构；拒答后晚到事件不能恢复引文。
- Compose 展开后的服务端口只绑定回环地址，口令必须由环境提供；统计目录和蒸馏检查点挂载持久卷。
- 双数据库必须先执行新增迁移；回退迁移会删除新增结构化结果字段，但保留消息正文。
- Native PDF 增加一次 docreader 解析成本。严格隔离可能拒绝原先可直接用于聊天的低质附件。
- Wiki 旧消息没有已持久化核验证据时无法沉淀，不能用客户端补写证据。部署需填写新要求的环境变量并显式配置反向代理。
- 本轮是有边界的修复，不代表 M1–M7 全部缺口已关闭。
- 新版本暂停快照上限 4 MiB；CropCanon 只读证据工具结构化结果上限 1 MiB，最终证据最多 500 条 / 512 KiB。超限读请求应缩小页或章节范围。纯聊天、管理工具代理和完整图片证据核验不在知识 Agent 核验保证内。通过视觉模型检查新页需配套升级 Go 和 docreader，旧 docreader 不会把全篇渲染错误解释为指定页。
- 部署必须保留 AES 密钥。旧明文配置在后续写入时加密，未执行全库密钥迁移；历史备份中的明文不因本次代码修改而消失。

## Testing

第一批：Windows 前端核心门禁 80/80、知识库 367/367、type-check 与 build-only 退出 0。Linux 官方 docreader 镜像执行 unittest discovery：510 项，498 通过、12 跳过，退出 0。Compose 展开验证 9 个默认公开端口均为回环地址，统计目录只读且禁止自动创建；缺失 Neo4j 口令被拒绝。这次展开早于后续 AES 必填变更。

Linux 使用独立、无外网的临时容器和既有编译缓存，不挂载业务数据，不更改现有服务。`go build -mod=readonly -o /tmp/cropcanon-server ./cmd/server` 退出 0；带 `sqlite_fts5` 的检索器和数据库测试 74 个测试/子测试通过、5 跳过。独立 PostgreSQL 实例上的数据库迁移（含 136 升降级）及仓储测试两包通过；同次 Neo4j 测试连接被拒绝，单独启动重试退出 3，不能计为通过。

第一批执行 `go test -p 2 -race -json -count=1 -timeout=15m ./internal/cropcanon/... ./internal/types ./internal/infrastructure/docparser ./internal/datasource/connector/academic ./internal/handler ./internal/handler/session ./internal/router ./internal/application/repository/... ./internal/database`：4423 个测试/子测试通过、46 跳过，26 包通过、1 包无测试，退出 0。计数包含父测试与子测试，不能解释为 4423 个独立业务场景。

service 包执行 `go test -p 2 -race -json -count=1 -run 'Test.*(Evaluation|Dataset|BookDistill|TemporaryDocumentCannot|Audit|CropCanon|Domain|WikiPromote|Renumber)' ./internal/application/service`：44 个测试/子测试通过、0 失败，退出 0。覆盖评测持久化和不使用标准答案补证、真实模型适配器的结构化输出校验、附件隔离、跨租户及逐知识库审计授权。

`git diff --check` 退出 0。`threel verify --root .` 退出 0：5 项 PASS、1 项 SKIP；仍有原未跟踪状态文件的 1 处脱敏警告及历史归档的 32 处文档卫生警告。警告模式退出 0 不代表警告已处理。

扩大范围曾失败：首轮 7415 通过、58 失败、47 跳过；后续 7783 通过、1 失败、22 跳过。源码定位了生产 API Key 并发节流、共享测试夹具竞争、安装完成状态先于清理结束等问题。离线网络测试还依赖外部域名解析；仅在一次性无网络容器中添加固定域名解析夹具，未降低生产 SSRF 校验。

后续复验（在末轮 Wiki Index/附加密钥/结构预算补丁之前）：`go test -p 2 -race -mod=readonly -json -count=1 -timeout=15m ./internal/config ./internal/types ./internal/application/service` 共 5072 通过、11 跳过、0 失败，服务端构建退出 0。另一组 Agent、工具、类型、配置、academic、session handler、pipeline、router、repository 全包及 service 定向测试 3918 通过、41 跳过、0 失败，构建退出 0。不得相加作为不重复测试数。

隔离 Linux 后续全包 `-race`：Agent、模型类型/配置、学术源、HTTP handler、service/pipeline、领域模块、仓储、数据库共 9770 通过、57 跳过，构建退出 0。该快照早于审批/回执加密、Wiki Index 搜索补丁。受影响 Agent、类型、仓储补丁快照 3624 通过、41 跳过；数值绑定快照 3075 通过、11 跳过；视觉接入快照 2109 通过、13 跳过。各批次构建退出 0，计数有重叠。

最新 docreader 镜像内执行 `python -m unittest discover -s docreader/tests`：511 项，499 通过、12 跳过，退出 0。Go `GRPCDocumentReader` 实连隔离 Python docreader：两页 PDF 请求第 2 页返回唯一 JPEG，像素验证对应黑色第 2 页；越界页返回错误且无图。真实视觉模型未接入。ParadeDB 容器内用 PostgreSQL 执行新图谱元数据谓词，六行夹具中仅返回两条应放行记录，退出 0。

最终 ParseRisk 补丁回归：领域包、仓储、HTTP handler、session handler 全包，service 的 CropCanon/审计/隔离定向用例及 `sqlite_fts5` 仓储与数据库，共 13 包、2150 通过、36 跳过、0 失败，服务端构建退出 0。真实 SQLite 仓储用例复现了多行 `OR` 扩大 SQL 范围，显式分组后只返回预期记录。

前端后续实测：核心门禁含稳定引文新增用例 85/85，知识库 367/367；`npm run type-check`、`npm run build-only` 均退出 0（6944 模块，仍有大包警告）。`node scripts/cropcanon-browser-smoke.mjs` 用真实 Edge、真实 DOMPurify/Vue 组件检查 4/4；此前该检查实际复现了二次删节点错误。SSR 测试的 DOMPurify/Pinia 警告不能作为浏览器安全通过证据。

Neo4j 使用一次性、无网络、2 GiB 限额实例验证：容器退出 3，OOMKilled=false，仅输出启动日志配置和 shutdown 信息，未能建立 Bolt 连接。前台诊断亦退出 3，未提供更具体原因。一次性实例已清理；没有操作既有业务服务。

## Open boundaries

- 原图谱规格要求新增文献后可多跳召回且不重算全局社区摘要。当前持久图检索使用单跳候选，接口仍按请求计算社区。验收需要在活体 Neo4j 新增文献后验证二跳证据召回及社区计算次数。
- 学术 OA provider 白名单消费、OpenAIRE、真实 PDF 首页文本验真及跨同步别名持久化仍有缺口；扫描 PDF 前缀/元数据不能证明首页身份。
- 同量纲数值已核查可文本对齐的局部标签。复杂指代、转置表格与语义改写不在确定性绑定保证内。
- 引文序号仅继承已加载历史窗口；未加载旧轮的全会话唯一性未证明。部分旧/无来源工具快照保守拒绝恢复；视觉图片、审批后改写参数等意图仍需完整跨栈用例。未逐行重审全部上游目录与依赖许可，不声明全项目无风险。
- 未验证同环境真实推理网关、GROBID/MinerU、VLM、LettuceDetect 与浏览器全栈流量；Neo4j 活体回归本轮失败。

## 相关决策

[原始规划](../../proposed/architecture/2026-11-30-cropcanon-weknora-modification-plan.md) 部分重叠，保留未交付承诺；[M6 决策](2026-11-30-cropcanon-m6-eval-distill-and-api-freeze.md) 部分重叠，修正结果持久化及真实执行的缺口。现有笔记无完全吸收项，本轮不删除原决策。现行对外字段以 [API 契约](../../../../docs/api/cropcanon-v1-contract.md) 为准。
