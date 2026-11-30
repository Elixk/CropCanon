# m4-agristats-duckdb

子任务归档: cropcanon-platform-v1

本归档仅覆盖以下已确认验收项。Spec 是 Parent 已确认内容的快照，不表示独立 Child Spec 变更或新增验收。

- A4: **M4 多表确定性农业统计引擎**：`agristats` 基于内嵌 DuckDB 支持多统计表注册与 Join 规划，在 `STATS-01..08` 及新增多表单位换算测试集上达成 100% 数值精确度并输出含明细表、执行 SQL、出处与图表 Spec 的结构化载荷；非规范统计查询无损回退原单表 DuckDB 分析。

[Parent Spec](spec.md) · [来源与原始简报](archive-source.md) · [验收记录](verification.md)
