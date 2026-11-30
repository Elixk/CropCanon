# m3-retrieval-and-verification

子任务归档: cropcanon-platform-v1

本归档仅覆盖以下已确认验收项。Spec 是 Parent 已确认内容的快照，不表示独立 Child Spec 变更或新增验收。

- A3: **M3 农学检索、多跳与防幻觉核验**：单作物查询严格隔离他作物库且明确比较查询可跨作物桥接；基于 `Planteome`+甘蔗词典的同义词扩展在跨语种农学测试集上保持原词优先并提升召回；按需 SAG2 多跳在预算上限与 Reranker 异常时稳定 fail-open；前后双防幻觉核验对数值篡改、10 倍量级误差、否定词翻转与无证据 4 类测试桩实现 100% 拦截或拒答（拒答时清空引用），并经 SSE 输出 `verification` 结构化载荷。

[Parent Spec](spec.md) · [来源与原始简报](archive-source.md) · [验收记录](verification.md)
