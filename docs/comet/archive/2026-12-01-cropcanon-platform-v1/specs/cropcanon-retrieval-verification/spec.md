# Capability: cropcanon-retrieval-verification

## Overview

在 WeKnora `chat_pipeline` 插件总线与新建 `internal/cropcanon/{taxonomy,router,verifier}` 包中实现农业领域检索路由、本体同义词非侵入扩展、按需 SAG2 无嵌入多跳扩展、DPP/版本/时效重排、多轮稳定 `[S1]` 引用与前后双防幻觉核验，并向 SSE 流输出标准化核验事件。

## Requirements

### Requirement: 多作物知识库路由、版本排除与本体同义词扩展
`chat_pipeline/crop_domain_route.go`（`DOMAIN_ROUTE`）必须识别查询涉及的作物范围：单作物查询仅检索对应作物库与公共农学库（硬隔离他作物库）；显式跨作物比较查询才桥接多个作物库；默认排除 `ParseRisk` 标签与 `version_status=superseded` 旧版标准。`query_expansion.go` 必须接入 `internal/cropcanon/taxonomy`（编译自 `Planteome` 性状本体与甘蔗自建词典），对拉丁学名、中英文俗名与性状简称执行非侵入加权扩展（原精确词保持最高权重）。

#### Scenario: 单作物隔离、跨作物桥接与学名俗名召回
验收：A3
- WHEN 用户提问仅涉及甘蔗（如 *Saccharum officinarum* 宿根矮化病）且未显式对比其他作物
- THEN 领域路由器将检索范围收敛至甘蔗与公共库，不混入水稻/玉米分库切片，且排除旧版废止标准
- WHEN 查询仅使用拉丁学名或英文性状简称（如 `GrLng`）
- THEN 同义词扩展补充对应中英文俗名检索词，召回中英文相关片段且不降低原精确词排序

### Requirement: 按需 SAG2 多跳扩展、DPP 多样性重排与大纲树导航
`chat_pipeline/multihop_sag2.go` 在 `EnableMultiHop=true` 或复杂跨作物问句时，必须直接复用 ParadeDB BM25 与已配置 Reranker 执行“种子打分→稀有桥接词激活→交错召回→共享上下文终评”，并强制实施单问打分预算上限与异常 fail-open 保序降级。`rerank.go` 必须支持 DPP 多样性重排（限制同页切片挤占）与轻量时效加权。Agent 必须新增 `doc_outline` 工具支持按文档目录树下钻阅读。

#### Scenario: 多跳预算控制、故障降级与多样性重排
验收：A3
- WHEN 复杂多跳查询触发 `multihop_sag2` 且 Reranker 模拟超时或达到单问打分上限
- THEN 插件立即停止扩展并 fail-open 保留首轮有效检索结果，不阻塞问答链路
- WHEN 同一 PDF 页面命中超过阈值的多个相邻切片
- THEN DPP 多样性重排提升跨页/跨文献证据覆盖度而非让单页独占 Top-K

### Requirement: 前后双防幻觉核验门禁与 SSE 结构化核验载荷
`chat_pipeline/evidence_gate.go`（`EVIDENCE_GATE`）必须在调用 LLM 生成前核查证据对目标实体/属性的覆盖度，完全缺乏有效证据或越界时直接短路拒答并严禁将未披露数值推算为 `0`。`citation_sources.go` 维护多轮首见稳定 `[S1]` 证据注册表。`chat_pipeline/answer_verify.go`（`ANSWER_VERIFY`）必须在流式生成后逐句核验 70 字符规范化原句重叠、数值与编码锚点、`1/1e3/1e6/1e9` 量级 1% 容差及否定词翻转（并预留可选 `LettuceDetect` HTTP Hook），最终通过 SSE 发送 `verification` 事件（标注 `supported` / `unsupported` / `abstained`，拒答时清空引用）。

#### Scenario: 四类幻觉测试桩拦截与核验态输出
验收：A3
- WHEN 分别输入构造的数值篡改、10 倍量级误差、否定词翻转与无证据 4 类测试桩
- THEN `EVIDENCE_GATE` 在无证据场景直接触发拒答并清空引用列表
- AND `ANSWER_VERIFY` 对数值篡改、量级偏差与否定翻转 100% 标为 `unsupported` 并附具体冲突证据项，经 SSE 推送标准 `verification` 载荷
