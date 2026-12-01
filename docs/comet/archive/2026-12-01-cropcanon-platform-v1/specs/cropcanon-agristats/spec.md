# Capability: cropcanon-agristats

## Overview

在 `internal/cropcanon/agristats/` 下基于 WeKnora 已引入的 `duckdb-go/v2` 构建多表确定性农业统计查询引擎，解除原生 `chat_pipeline/data_analysis.go` 仅能分析检索后单文件 `dataFiles[0]` 的限制，为产量、面积、单产、区域对比与时间区间查询提供 100% 精确数值与图表载荷，并在非规范统计场景下无损回退。

## Requirements

### Requirement: 多统计表规范目录与多表 Join 规划
`internal/cropcanon/agristats/registry.go` 与 `planner.go` 必须支持注册多张规范农业统计表及维度/指标/单位元数据与表间 Join 键图，自动依据查询特征（国家、东盟、分省、作物、年份区间、产量/面积/单产）完成目标表路由与多表关联 SQL 构造。

#### Scenario: 多表路由、区域口径优先级与跨表单位换算
验收：A4
- WHEN 用户查询中国分省统计、东盟国家排名、年份区间（`BETWEEN`）极值或需跨表换算面积/产量/单产单位的 `STATS-01..08` 与扩展回归题
- THEN `agristats` 正确执行分省压过国家别名、东盟优先路由、动态 `LIMIT` 与统一单位换算
- AND 返回结果与标准真值集达成 100% 数值一致（误差为 0 或在口径规定小数精度内）

### Requirement: 结构化统计图表载荷与单表无损回退
`chat_pipeline/data_analysis.go`（`PluginDataAnalysis`）与 `agent/tools/data_analysis.go` 必须优先调用 `agristats` 确定性引擎，输出包含精确明细行、审计 SQL、来源表/年份口径与前端可直接渲染的图表 Spec JSON（`AgriStatsResult`），并通过 MCP 暴露 `cropcanon_agristats_query`；对未命中规范统计目录的普通临时上传 CSV/XLSX 查询，必须无损回退原通用单表 DuckDB 分析路径。

#### Scenario: 规范统计直出结构化载荷与非规范表格回退
验收：A4
- WHEN 对话命中已注册农业统计表查询
- THEN 流式响应携带结构化 `AgriStatsResult`（明细表 + 执行 SQL + 出处 + 图表 Spec）且不依赖模型自由拼接估算数字
- WHEN 用户针对未注册的临时实验 CSV 文件发起探索性分析
- THEN 系统平滑回退至原有通用 DuckDB 单表分析工具并正常返回结果
