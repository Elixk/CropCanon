# Capability: cropcanon-foundation

## Overview

建立 `CropCanon` 基于 `WeKnora v0.9.0` 的工程发行基线：通过能力开关收起无关企业商业表面，原生集成 `opencode-go` 与本地 `mac2` 嵌入/重排模型网关，预置农学领域默认智能体，并提供可复现的 Linux amd64 构建与容器隔离编排。

## Requirements

### Requirement: CropCanon 能力开关收口
系统在 `cropcanon` 发行配置下，必须通过 `internal/handler/deployment_capabilities.go` 默认关闭非农学企业能力（`organizations`、`integrations.im`、`integrations.embed`、`settings.sandbox` 及子项），且不破坏底层 `internal/container/container.go` 依赖注入与既有基础路由。

#### Scenario: 能力接口返回 CropCanon 收口快照
验收：A1
- WHEN 客户端在 `cropcanon` 发行配置下请求 `GET /api/v1/system/capabilities`
- THEN 响应状态为 `200` 且 `edition` 为 `cropcanon`
- AND `organizations`、`integrations.im`、`integrations.embed`、`settings.sandbox` 的 `supported` 字段均为 `false`
- AND `agents`、`integrations.mcpserver`、`settings.mcp` 保持 `true`

### Requirement: 原生模型推理网关与本地加速节点 Provider
系统必须在 `internal/models/providers/` 下原生提供 `opencode_go`（支持自定义 `User-Agent`、每会话稳定 `x-opencode-session`、`reasoning_effort` 与 `reasoning_content` 兼容）与 `local_crop_inference`（支持 `mac2` OpenAI `/v1/embeddings` 与 `/v1/rerank` 协议），且所有敏感凭据字段标记 `Secret: true` 严禁在 API 响应或日志中回显明文。

#### Scenario: opencode-go 请求头注入与短 JSON 直出
验收：A1
- WHEN 使用 `opencode_go` Provider 发起带 `reasoning_effort: "low"` 的对话请求
- THEN 发往上游的 HTTP 请求包含非空 `User-Agent` 与稳定会话 `x-opencode-session` 头
- AND 模型返回内容正确分离或透传 `reasoning_content` 且不破坏结构化 JSON 输出
- AND 查询模型配置接口返回的密钥字段已脱敏，不含明文 API Key

### Requirement: 农学领域内置智能体与隔离部署基线
系统必须在 `internal/types/builtin_agent_config.go` 中预置 3 个 CropCanon 内置智能体（农学科研问答、农业统计分析、`ParseRisk` 审计复核），并在 `config/cropcanon.yaml` 与 `deploy/docker-compose.cropcanon.yml` 中使用独立子网与端口段支持 Linux amd64 容器化构建与测试。

#### Scenario: 农学内置智能体初始化与隔离编排校验
验收：A1
- WHEN 服务加载 `config/cropcanon.yaml` 启动或执行配置单测
- THEN 3 个 CropCanon 内置智能体配置校验通过并可按角色绑定检索与工具权限
- AND `deploy/docker-compose.cropcanon.yml` 通过配置校验且端口与默认 WeKnora / 原版 RAGFlow 集群完全隔离
