// Package providers registers the local CropCanon acceleration node provider
// for self-hosted OpenAI-compatible embeddings (/v1/embeddings, e.g.
// Qwen3-Embedding-8B) and reranking (/v1/rerank, e.g. Qwen3-Reranker-4B).
//
// Authentication is optional for trusted local inference nodes: when neither
// APIKey nor ExtraConfig["auth_token"] is configured, no Authorization header
// is emitted; when either is configured, Authorization: Bearer <token> is sent
// and all credential fields are redacted in API responses.
package providers

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/models"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// LocalCropInferenceID is the provider identifier stored on model rows.
	LocalCropInferenceID = "local_crop_inference"
	// LocalCropInferenceBaseURL is a neutral placeholder operators replace with
	// their local acceleration node base URL.
	LocalCropInferenceBaseURL = "http://your_local_crop_inference_url/v1"
	// LocalCropInferenceExtraAuthToken is an optional secret Bearer token field.
	LocalCropInferenceExtraAuthToken = "auth_token"
)

func newLocalCropInferenceProvider() *Definition {
	return &Definition{
		ID:           LocalCropInferenceID,
		Name:         "Local Crop Inference",
		Names:        map[string]string{"zh-CN": "本地农学加速推理节点"},
		Description:  "Local OpenAI-compatible /v1/embeddings (Qwen3-Embedding-8B) and /v1/rerank (Qwen3-Reranker-4B) acceleration node",
		Descriptions: map[string]string{"zh-CN": "本地 OpenAI 兼容 /v1/embeddings（Qwen3-Embedding-8B）与 /v1/rerank（Qwen3-Reranker-4B）加速节点"},
		Website:      "https://github.com/Elixk/CropCanon",
		Icon:         genericIcon,
		API:          api.APIOpenAICompletions,
		EmbeddingAPI: api.EmbeddingOpenAI,
		RerankAPI:    api.RerankCohere,
		Order:        36,
		RequiresAuth: false,
		Auth:         AuthBearer,
		URLPatterns:  []string{"local_crop_inference", "local-crop-inference"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeEmbedding: LocalCropInferenceBaseURL,
			types.ModelTypeRerank:    LocalCropInferenceBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeEmbedding,
			types.ModelTypeRerank,
		},
		ExtraFields: []ExtraField{
			{
				Key:         LocalCropInferenceExtraAuthToken,
				Label:       "Bearer Token (Optional)",
				Labels:      map[string]string{"zh-CN": "可选访问令牌"},
				Type:        "password",
				Required:    false,
				Placeholder: "Leave empty for unauthenticated local node",
				Placeholders: map[string]string{
					"zh-CN": "本地免鉴权节点可留空",
				},
				Secret: true,
			},
			{
				Key:         models.ExtraTruncatePromptTokens,
				Label:       "Rerank prompt truncation",
				Labels:      map[string]string{"zh-CN": "Rerank 提示词截断长度"},
				Type:        "number",
				Required:    false,
				Placeholder: "empty unless the local rerank backend rejects long passages",
				Placeholders: map[string]string{
					"zh-CN": "留空，除非本地重排节点因文档过长而报错",
				},
				ModelTypes: []types.ModelType{types.ModelTypeRerank},
			},
		},
		Compat: VendorCompat{
			Embeddings: api.EmbeddingsCompat{
				SendEncodingFormat:          api.Ptr(true),
				DimensionsField:             api.Ptr("dimensions"),
				AcceptsTruncatePromptTokens: api.Ptr(true),
			},
			Rerank: api.RerankCompat{
				AcceptsTruncatePromptTokens: api.Ptr(true),
				ScoreScale:                  api.Ptr(api.ScoreProbability),
			},
		},
		Endpoint: func(req EndpointRequest) (string, map[string]string) {
			base := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
			if base == "" {
				return "", nil
			}
			switch req.ModelType {
			case types.ModelTypeEmbedding:
				if strings.HasSuffix(base, "/embeddings") {
					return base, nil
				}
				if strings.HasSuffix(base, "/v1") {
					return base + "/embeddings", nil
				}
				return base + "/v1/embeddings", nil
			case types.ModelTypeRerank:
				if strings.HasSuffix(base, "/rerank") {
					return base, nil
				}
				if strings.HasSuffix(base, "/v1") {
					return base + "/rerank", nil
				}
				return base + "/v1/rerank", nil
			default:
				return "", nil
			}
		},
		AuthExtra: func(req *http.Request, extra map[string]string) {
			if req == nil || req.Header.Get("Authorization") != "" {
				return
			}
			if token := strings.TrimSpace(extra[LocalCropInferenceExtraAuthToken]); token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
		},
		Validate: func(cfg *Config) error {
			if cfg == nil {
				return fmt.Errorf("config is nil")
			}
			if strings.TrimSpace(cfg.BaseURL) == "" {
				return fmt.Errorf("base URL is required for local_crop_inference provider")
			}
			if strings.TrimSpace(cfg.ModelName) == "" {
				return fmt.Errorf("model name is required")
			}
			return nil
		},
	}
}
