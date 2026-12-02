---
generated_from_state_version: 1
---

# 验证

## 当前结果

- 结果: **已归档**
- 验证情况: **已完成检查，验证结果已确认**
- 目标周期: 1
- 迭代: 1
- 验证器尝试次数: 1
- 完成时间: 2026-11-30T13:02:48.489Z
- 摘要: Independent read-only verification PASSED for child m1-foundation-and-gateway (candidateCommit 7b51c4fa5bbed309ac40ee85f97fc9f990211748, worktree clean, base e36f12ec4..HEAD touches 24 M1-scoped files without deleting internal/sandbox or internal/im or breaking internal/container DI; zero personal path/username/private IP/SSH alias/hardcoded secret leaks). Request review confirmed alignment with original request and confirmed Shape (D1-D6/R1-R4) and specs/cropcanon-foundation/spec.md with no unauthorized exclusions. Verified Runtime check logs for cropcanon-platform-v1:7 (m1-linux-amd64-go-test-and-build exit 0 across 27 Go test packages + cmd/server build; m1-compose-config-validate exit 0) and ran independent read-only Linux amd64 verification confirming TestCatalogInvariants (including opencode_go and local_crop_inference), TestConcurrentResolve, TestRerankScoreScalesMatchTheVendorDocs, TestEveryExtraFieldProseIsLocalized, all M1 verbose tests, and internal/application/service agent/builtin tests pass with zero credential echo in responses or runtime logs.

## 验收

| 编号 | 结果 | 来源 | 验收项 | 原因 |
| --- | --- | --- | --- | --- |
| A1 | passed | brief.md | **M1 底座与网关就绪**：在 Linux amd64 构建/测试环境下，CropCanon 发行模式通过 `GET /api/v1/system/capabilities` 默认关闭商业 IM/`embed`/`organizations`/`sandbox`，原生 `opencode-go`（含自定义头与 `reasoning_effort`/`reasoning_content`）及 `mac2` 嵌入/重排 Provider 与 3 个农学默认智能体通过单元与集成测试，且配置接口零密钥明文回显。 | Verified all A1 requirements directly from source, git diff, Runtime check logs, and independent Linux amd64 container test execution: (1) Capability gate: internal/handler/deployment_capabilities.go:12-254, internal/router/deployment_capabilities.go:9-37, internal/router/router.go:315, internal/router/routes_auth_tenant.go:261, and internal/handler/system.go:364-371 serve GET /api/v1/system/capabilities returning HTTP 200 with edition=cropcanon, disabling organizations, integrations.im, integrations.embed, settings.sandbox and all sandbox sub-flags (not_supported_in_cropcanon, enforced even under live WEKNORA_SANDBOX_DOCKER_ENABLED=true overlay) while preserving agents, integrations.mcpserver, settings.mcp, and exact key sync with frontend/src/config/deploymentCapabilities.ts. (2) Native providers & zero secret echo: internal/models/providers/opencode_go.go:48-164, local_crop_inference.go:31-139, definition.go:212-223, internal/models/api/endpoint.go:144-162, and internal/models/runtime/connection.go:55-80 inject non-empty User-Agent, stable per-session x-opencode-session across turns, reasoning_effort=low, and clean reasoning_content separation without corrupting structured JSON (non-stream & SSE stream), plus real /v1/embeddings and /v1/rerank round-trips; Secret: true fields (gateway_token, auth_token) and api_key are stripped by dto.NewModelResponse (internal/handler/dto/model.go:280-313) and redactedDebugConfig (internal/handler/model.go:339-363) with zero plaintext echo in JSON responses or runtime logs. (3) Agronomy built-in agents & isolated Linux amd64 deployment: internal/types/builtin_agent_config.go:48-261, custom_agent.go:36-41,720-797, and config/builtin_agents.yaml:339-463 define and validate 3 role-scoped CropCanon built-in agents (builtin-cropcanon-research-qa, builtin-cropcanon-agristats, builtin-cropcanon-parserisk-audit) with distinct AllowedTools and retrieval thresholds; config/cropcanon.yaml loads cleanly via internal/config/config.go:546-660; deploy/docker-compose.cropcanon.yml passes docker compose config -q and targets linux/amd64 on isolated subnet 172.30.0.0/24 with host ports 15051/15432/16379/17474/17687/18070/18071/18080/18081/19000/19001 completely disjoint from WeKnora and RAGFlow defaults. |

## 检查

| 检查 | 命令 | 工作目录 | 状态 | 退出码 | 耗时 |
| --- | --- | --- | --- | ---: | ---: |
| M1 Linux amd64 CGO Go tests and server build | -NoProfile -Command $cmd = 'docker run --rm -i -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v cropcanon_gomod:/go/pkg/mod -v cropcanon_gocache:/root/.cache/go-build cropcanon-golang:1.26-bookworm bash -c "set -euo pipefail; mkdir -p /src && tar -xf - -C /src && cd /src && go test -count=1 ./internal/handler ./internal/handler/dto ./internal/router ./internal/models/providers ./internal/models/api/... ./internal/models/runtime ./internal/models/chat ./internal/models/embedding ./internal/models/rerank ./internal/types ./internal/config && go test -count=1 -run TestEveryRerankVendorResolvesToAKnownProtocol ./internal/models/parity && go test -count=1 -run TestTruncatePromptTokensIsReachableFromTheEditor ./internal/models/parity && go build ./cmd/server"'; git archive --format=tar HEAD \| ssh -o BatchMode=yes <private-hostname> $cmd; exit $LASTEXITCODE | . | passed | 0 | 66864 ms |
| Validate deploy/docker-compose.cropcanon.yml syntax | -NoProfile -Command Get-Content -Raw deploy/docker-compose.cropcanon.yml \| ssh -o BatchMode=yes <private-hostname> "docker compose -f - config -q"; exit $LASTEXITCODE | . | passed | 0 | 2467 ms |

### Builder 报告的证据

以下为 Builder 报告，不等同于 Runtime 检查凭据或独立验收结果。

- M1 Linux amd64 CGO Go tests and server build: passed — —
- Validate deploy/docker-compose.cropcanon.yml syntax: passed — —

## 阻塞项

_无。_

## 风险与跳过的工作

_未报告风险。_

## 之前的迭代

_没有之前的迭代。_



## 结论

Independent read-only verification PASSED for child m1-foundation-and-gateway (candidateCommit 7b51c4fa5bbed309ac40ee85f97fc9f990211748, worktree clean, base e36f12ec4..HEAD touches 24 M1-scoped files without deleting internal/sandbox or internal/im or breaking internal/container DI; zero personal path/username/private IP/SSH alias/hardcoded secret leaks). Request review confirmed alignment with original request and confirmed Shape (D1-D6/R1-R4) and specs/cropcanon-foundation/spec.md with no unauthorized exclusions. Verified Runtime check logs for cropcanon-platform-v1:7 (m1-linux-amd64-go-test-and-build exit 0 across 27 Go test packages + cmd/server build; m1-compose-config-validate exit 0) and ran independent read-only Linux amd64 verification confirming TestCatalogInvariants (including opencode_go and local_crop_inference), TestConcurrentResolve, TestRerankScoreScalesMatchTheVendorDocs, TestEveryExtraFieldProseIsLocalized, all M1 verbose tests, and internal/application/service agent/builtin tests pass with zero credential echo in responses or runtime logs.
