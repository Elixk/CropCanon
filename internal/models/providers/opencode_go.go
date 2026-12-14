// Package providers registers the native OpenCode Go OpenAI-compatible gateway.
//
// Gateway contract:
//   - OpenAI Chat Completions wire protocol (/chat/completions) under a base URL
//     (default https://opencode.ai/inference/go/openai/v1; legacy /zen/go/v1
//     remains recognized for existing model rows);
//   - requires a non-empty client User-Agent (default "opencode/1.0", configurable
//     via ExtraConfig["user_agent"] or CustomHeaders["User-Agent"]);
//   - injects a stable per-session `x-opencode-session` HTTP header resolved from
//     request context (types.SessionIDFromContext), falling back to
//     ExtraConfig["session_id"] or a deterministic model-scoped session ID;
//   - supports graded `reasoning_effort` (low / medium / high / minimal / none)
//     and separates/passes through `reasoning_content` cleanly without corrupting
//     structured JSON answers;
//   - marks every sensitive credential field Secret: true so API responses and
//     logs never echo plaintext keys or tokens.
package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// OpenCodeGoID is the provider identifier stored on model rows.
	OpenCodeGoID = "opencode_go"
	// OpenCodeGoBaseURL is the default OpenCode Go OpenAI-compatible endpoint.
	OpenCodeGoBaseURL = "https://opencode.ai/inference/go/openai/v1"
	// OpenCodeGoDefaultUserAgent is the default User-Agent required by the gateway.
	OpenCodeGoDefaultUserAgent = "opencode/1.0"
	// OpenCodeGoSessionHeader is the sticky per-session header sent to OpenCode Go.
	OpenCodeGoSessionHeader = "x-opencode-session"

	// OpenCodeGoExtraUserAgent configures a custom User-Agent value.
	OpenCodeGoExtraUserAgent = "user_agent"
	// OpenCodeGoExtraSessionID configures a fallback stable session ID when
	// request context carries no conversation session ID.
	OpenCodeGoExtraSessionID = "session_id"
	// OpenCodeGoExtraGatewayToken carries an optional secondary gateway credential.
	OpenCodeGoExtraGatewayToken = "gateway_token"
)

func newOpenCodeGoProvider() *Definition {
	return &Definition{
		ID:           OpenCodeGoID,
		Name:         "OpenCode Go",
		Names:        map[string]string{"zh-CN": "OpenCode Go 推理网关"},
		Description:  "OpenAI-compatible reasoning gateway with session affinity headers and reasoning_effort/reasoning_content support",
		Descriptions: map[string]string{"zh-CN": "兼容 OpenAI 的推理网关，原生支持自定义 User-Agent、稳定会话头与 reasoning_effort / reasoning_content"},
		Website:      "https://opencode.ai",
		Icon:         genericIcon,
		API:          api.APIOpenAICompletions,
		Order:        35,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"opencode.ai/inference/go", "opencode.ai/zen/go"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: OpenCodeGoBaseURL,
			types.ModelTypeVLLM:        OpenCodeGoBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeVLLM,
		},
		ExtraFields: []ExtraField{
			{
				Key:         OpenCodeGoExtraUserAgent,
				Label:       "User-Agent",
				Labels:      map[string]string{"zh-CN": "客户端 User-Agent"},
				Type:        "string",
				Required:    false,
				Default:     OpenCodeGoDefaultUserAgent,
				Placeholder: OpenCodeGoDefaultUserAgent,
				Secret:      false,
			},
			{
				Key:         OpenCodeGoExtraSessionID,
				Label:       "Fallback Session ID",
				Labels:      map[string]string{"zh-CN": "默认会话标识"},
				Type:        "string",
				Required:    false,
				Placeholder: "cropcanon-session",
				Secret:      false,
			},
			{
				Key:         OpenCodeGoExtraGatewayToken,
				Label:       "Gateway Token (Optional)",
				Labels:      map[string]string{"zh-CN": "网关附加令牌（可选）"},
				Type:        "password",
				Required:    false,
				Placeholder: "Optional secondary gateway token",
				Placeholders: map[string]string{
					"zh-CN": "可选的附加网关认证令牌",
				},
				Secret: true,
			},
		},
		Compat: VendorCompat{
			OpenAICompletions: api.OpenAICompletionsCompat{
				ThinkingFormat:          api.Ptr(api.ThinkingFormatOpenAI),
				ReasoningEffortField:    api.Ptr("reasoning_effort"),
				SupportsReasoningEffort: api.Ptr(true),
				SupportsResponseFormat:  api.Ptr(true),
				ReplayReasoningContent:  api.Ptr(true),
				PromptCacheKey:          api.Ptr(true),
				PromptCacheAccounting:   api.Ptr(true),
				ReasoningFields:         []string{"reasoning_content", "reasoning", "reasoning_text"},
			},
		},
		ThinkingLevels: api.ThinkingLevelMap{
			api.ReasoningOff:     api.StringPtr("none"),
			api.ReasoningMinimal: api.StringPtr("minimal"),
			api.ReasoningLow:     api.StringPtr("low"),
			api.ReasoningMedium:  api.StringPtr("medium"),
			api.ReasoningHigh:    api.StringPtr("high"),
		},
		UserAgent: func(extra, headers map[string]string) string {
			if ua := strings.TrimSpace(extra[OpenCodeGoExtraUserAgent]); ua != "" {
				return ua
			}
			for k, v := range headers {
				if strings.EqualFold(strings.TrimSpace(k), "user-agent") {
					if ua := strings.TrimSpace(v); ua != "" {
						return ua
					}
				}
			}
			return OpenCodeGoDefaultUserAgent
		},
		SessionHeader: OpenCodeGoSessionHeader,
		DefaultSessionID: func(extra map[string]string, modelID, modelName string) string {
			if sid := strings.TrimSpace(extra[OpenCodeGoExtraSessionID]); sid != "" {
				return sid
			}
			sum := sha256.Sum256([]byte(strings.TrimSpace(modelID) + ":" + strings.TrimSpace(modelName)))
			return "cropcanon-opencode-" + hex.EncodeToString(sum[:6])
		},
		AuthExtra: func(req *http.Request, extra map[string]string) {
			if req == nil {
				return
			}
			if token := strings.TrimSpace(extra[OpenCodeGoExtraGatewayToken]); token != "" {
				req.Header.Set("X-OpenCode-Token", token)
			}
		},
		Validate: func(cfg *Config) error {
			if cfg == nil {
				return fmt.Errorf("config is nil")
			}
			if strings.TrimSpace(cfg.APIKey) == "" {
				return fmt.Errorf("API key is required for OpenCode Go provider")
			}
			if strings.TrimSpace(cfg.ModelName) == "" {
				return fmt.Errorf("model name is required")
			}
			return nil
		},
	}
}
