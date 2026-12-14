package providers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOpenCodeGoChatHeadersReasoningAndJSON(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")

	type capturedReq struct {
		Path         string
		UserAgent    string
		Session      string
		Auth         string
		GatewayToken string
		Body         map[string]any
	}

	var (
		mu       sync.Mutex
		captured []capturedReq
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(raw, &body))

		mu.Lock()
		captured = append(captured, capturedReq{
			Path:         r.URL.Path,
			UserAgent:    r.UserAgent(),
			Session:      r.Header.Get(providers.OpenCodeGoSessionHeader),
			Auth:         r.Header.Get("Authorization"),
			GatewayToken: r.Header.Get("X-OpenCode-Token"),
			Body:         body,
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-cropcanon-1",
			"choices": [{
				"index": 0,
				"message": {
					"role": "assistant",
					"reasoning_content": "Check sugarcane Brix and sucrose values from agronomic trial table.",
					"content": "{\"crop\":\"sugarcane\",\"sucrose_pct\":14.6,\"unit\":\"%\"}"
				},
				"finish_reason": "stop"
			}],
			"usage": {"prompt_tokens": 24, "completion_tokens": 18, "total_tokens": 42}
		}`))
	}))
	defer srv.Close()

	client, err := chat.NewRemoteChat(&chat.ChatConfig{
		Source:    types.ModelSourceRemote,
		Provider:  providers.OpenCodeGoID,
		BaseURL:   srv.URL + "/v1",
		ModelName: "glm-5",
		ModelID:   "model-opencode-1",
		APIKey:    "sk-opencode-secret-value-123",
		ExtraConfig: map[string]string{
			providers.OpenCodeGoExtraUserAgent:    "opencode/1.2-cropcanon",
			providers.OpenCodeGoExtraGatewayToken: "gw-secret-token-xyz",
		},
	})
	require.NoError(t, err)

	sessionCtx := types.WithSessionID(context.Background(), "session-cropcanon-alpha")
	opts := &chat.ChatOptions{
		ReasoningEffort: api.ReasoningLow,
		Temperature:     0.2,
	}

	resp1, err := client.Chat(sessionCtx, []chat.Message{
		{Role: "user", Content: "Return sugarcane sucrose percentage as JSON"},
	}, opts)
	require.NoError(t, err)
	require.Equal(t, "Check sugarcane Brix and sucrose values from agronomic trial table.", resp1.ReasoningContent)

	var parsed struct {
		Crop       string  `json:"crop"`
		SucrosePct float64 `json:"sucrose_pct"`
		Unit       string  `json:"unit"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp1.Content), &parsed), "structured JSON must stay uncorrupted")
	require.Equal(t, "sugarcane", parsed.Crop)
	require.InDelta(t, 14.6, parsed.SucrosePct, 1e-9)

	// Second turn in the same session must send the exact same x-opencode-session header.
	_, err = client.Chat(sessionCtx, []chat.Message{
		{Role: "user", Content: "Follow-up turn"},
	}, opts)
	require.NoError(t, err)

	// Call without a context session ID must fall back deterministically across calls.
	_, err = client.Chat(context.Background(), []chat.Message{
		{Role: "user", Content: "Fallback session turn 1"},
	}, opts)
	require.NoError(t, err)
	_, err = client.Chat(context.Background(), []chat.Message{
		{Role: "user", Content: "Fallback session turn 2"},
	}, opts)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, captured, 4)

	for i, req := range captured {
		require.Equal(t, "/v1/chat/completions", req.Path)
		require.Equal(t, "opencode/1.2-cropcanon", req.UserAgent, "turn %d User-Agent", i)
		require.NotEmpty(t, req.UserAgent)
		require.Equal(t, "Bearer sk-opencode-secret-value-123", req.Auth)
		require.Equal(t, "gw-secret-token-xyz", req.GatewayToken)
		require.Equal(t, "low", req.Body["reasoning_effort"], "turn %d reasoning_effort", i)
	}
	require.Equal(t, "session-cropcanon-alpha", captured[0].Session)
	require.Equal(t, captured[0].Session, captured[1].Session, "same session must keep stable x-opencode-session")
	require.NotEmpty(t, captured[2].Session)
	require.Equal(t, captured[2].Session, captured[3].Session, "fallback x-opencode-session must be deterministic")
	require.NotEqual(t, captured[0].Session, captured[2].Session)
}

func TestOpenCodeGoDefaultUserAgentAndStreamReasoningSeparation(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")

	var gotUA, gotSession string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.UserAgent()
		gotSession = r.Header.Get(providers.OpenCodeGoSessionHeader)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Inspecting yield series."}}]}`,
			`data: {"choices":[{"index":0,"delta":{"content":"{\"status\":\"ok\"}"}}]}`,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`,
		}
		for _, line := range chunks {
			_, _ = w.Write([]byte(line + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	client, err := chat.NewRemoteChat(&chat.ChatConfig{
		Source:    types.ModelSourceRemote,
		Provider:  providers.OpenCodeGoID,
		BaseURL:   srv.URL + "/v1",
		ModelName: "minimax-m2.5",
		ModelID:   "model-opencode-stream",
		APIKey:    "sk-stream-key",
		ExtraConfig: map[string]string{
			providers.OpenCodeGoExtraSessionID: "configured-stable-session",
		},
	})
	require.NoError(t, err)

	stream, err := client.ChatStream(context.Background(), []chat.Message{
		{Role: "user", Content: "Emit status JSON"},
	}, &chat.ChatOptions{ReasoningEffort: api.ReasoningLow})
	require.NoError(t, err)

	var thinking, answer strings.Builder
	for ev := range stream {
		switch ev.ResponseType {
		case types.ResponseTypeThinking:
			thinking.WriteString(ev.Content)
		case types.ResponseTypeAnswer:
			answer.WriteString(ev.Content)
		}
	}
	require.Equal(t, providers.OpenCodeGoDefaultUserAgent, gotUA)
	require.Equal(t, "configured-stable-session", gotSession)
	require.Contains(t, thinking.String(), "Inspecting yield series.")
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(answer.String()), &payload))
	require.Equal(t, "ok", payload["status"])
}

func TestOpenCodeGoURLDetectionSupportsInferenceAndLegacyZenEndpoints(t *testing.T) {
	require.Equal(t, "https://opencode.ai/inference/go/openai/v1", providers.OpenCodeGoBaseURL)
	for _, rawURL := range []string{
		"https://opencode.ai/inference/go/openai/v1",
		"https://opencode.ai/zen/go/v1",
	} {
		require.Equal(t, providers.OpenCodeGoID, modelruntime.DetectByURL(rawURL), "url=%s", rawURL)
	}
}

func TestLocalCropInferenceEmbeddingsAndRerankRoundTrip(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")

	var (
		mu             sync.Mutex
		embedAuth      []string
		embedPaths     []string
		rerankAuth     []string
		rerankPaths    []string
		rerankModels   []string
		embedModels    []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(raw, &body))

		mu.Lock()
		switch r.URL.Path {
		case "/v1/embeddings":
			embedAuth = append(embedAuth, r.Header.Get("Authorization"))
			embedPaths = append(embedPaths, r.URL.Path)
			embedModels = append(embedModels, body["model"].(string))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"object": "list",
				"data": [
					{"object": "embedding", "index": 0, "embedding": [0.1, 0.2, 0.3, 0.4]},
					{"object": "embedding", "index": 1, "embedding": [0.5, 0.6, 0.7, 0.8]}
				],
				"model": "Qwen3-Embedding-8B"
			}`))
		case "/v1/rerank":
			rerankAuth = append(rerankAuth, r.Header.Get("Authorization"))
			rerankPaths = append(rerankPaths, r.URL.Path)
			rerankModels = append(rerankModels, body["model"].(string))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{"index": 1, "relevance_score": 0.92, "document": {"text": "Saccharum officinarum sucrose accumulation"}},
					{"index": 0, "relevance_score": 0.31, "document": {"text": "Generic irrigation schedule"}}
				]
			}`))
		default:
			mu.Unlock()
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Validate local_crop_inference accepts no APIKey (local unauthenticated node).
	def, ok := modelruntime.Get(providers.LocalCropInferenceID)
	require.True(t, ok)
	require.NoError(t, def.ValidateConfig(&providers.Config{
		BaseURL:   srv.URL,
		ModelName: "Qwen3-Embedding-8B",
	}))
	require.Error(t, def.ValidateConfig(&providers.Config{
		ModelName: "Qwen3-Embedding-8B",
	}))

	// 2. Unauthenticated embedding round-trip (BaseURL without /v1 -> auto-resolves /v1/embeddings).
	embNoKey, err := embedding.NewEmbedder(embedding.Config{
		Source:     types.ModelSourceRemote,
		Provider:   providers.LocalCropInferenceID,
		BaseURL:    srv.URL,
		ModelName:  "Qwen3-Embedding-8B",
		ModelID:    "emb-local-1",
		Dimensions: 4,
	}, nil, nil)
	require.NoError(t, err)
	vecs, err := embNoKey.BatchEmbed(context.Background(), []string{"sugarcane", "rice"})
	require.NoError(t, err)
	require.Len(t, vecs, 2)
	require.Equal(t, []float32{0.1, 0.2, 0.3, 0.4}, vecs[0])

	// 3. Bearer-authenticated embedding round-trip (via APIKey).
	embWithKey, err := embedding.NewEmbedder(embedding.Config{
		Source:     types.ModelSourceRemote,
		Provider:   providers.LocalCropInferenceID,
		BaseURL:    srv.URL + "/v1",
		ModelName:  "Qwen3-Embedding-8B",
		ModelID:    "emb-local-2",
		APIKey:     "local-bearer-secret-1",
		Dimensions: 4,
	}, nil, nil)
	require.NoError(t, err)
	_, err = embWithKey.BatchEmbed(context.Background(), []string{"maize", "wheat"})
	require.NoError(t, err)

	// 4. Unauthenticated rerank round-trip.
	rerankerNoKey, err := rerank.NewReranker(&rerank.RerankerConfig{
		Source:    types.ModelSourceRemote,
		Provider:  providers.LocalCropInferenceID,
		BaseURL:   srv.URL,
		ModelName: "Qwen3-Reranker-4B",
		ModelID:   "rerank-local-1",
	})
	require.NoError(t, err)
	ranks, err := rerankerNoKey.Rerank(context.Background(), "sugarcane sucrose", []string{
		"Generic irrigation schedule",
		"Saccharum officinarum sucrose accumulation",
	})
	require.NoError(t, err)
	require.Len(t, ranks, 2)
	require.Equal(t, 1, ranks[0].Index)
	require.InDelta(t, 0.92, ranks[0].RelevanceScore, 1e-9)

	// 5. Secret extra auth_token Bearer round-trip for rerank.
	rerankerWithExtraToken, err := rerank.NewReranker(&rerank.RerankerConfig{
		Source:    types.ModelSourceRemote,
		Provider:  providers.LocalCropInferenceID,
		BaseURL:   srv.URL + "/v1/rerank",
		ModelName: "Qwen3-Reranker-4B",
		ModelID:   "rerank-local-2",
		ExtraConfig: map[string]string{
			providers.LocalCropInferenceExtraAuthToken: "local-extra-secret-2",
		},
	})
	require.NoError(t, err)
	_, err = rerankerWithExtraToken.Rerank(context.Background(), "sugarcane sucrose", []string{
		"Generic irrigation schedule",
		"Saccharum officinarum sucrose accumulation",
	})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"/v1/embeddings", "/v1/embeddings"}, embedPaths)
	require.Equal(t, []string{"", "Bearer local-bearer-secret-1"}, embedAuth)
	require.Equal(t, []string{"Qwen3-Embedding-8B", "Qwen3-Embedding-8B"}, embedModels)
	require.Equal(t, []string{"/v1/rerank", "/v1/rerank"}, rerankPaths)
	require.Equal(t, []string{"", "Bearer local-extra-secret-2"}, rerankAuth)
	require.Equal(t, []string{"Qwen3-Reranker-4B", "Qwen3-Reranker-4B"}, rerankModels)
}

func TestCropCanonProvidersRedactSecretsInModelResponses(t *testing.T) {
	adminCtx := context.WithValue(context.Background(), types.SystemAdminContextKey, true)

	cases := []struct {
		name      string
		model     *types.Model
		secretKey string
		secrets   []string
	}{
		{
			name: "opencode_go redacts api_key and gateway_token",
			model: &types.Model{
				ID:     "m-opencode-1",
				Name:   "glm-5",
				Type:   types.ModelTypeKnowledgeQA,
				Source: types.ModelSourceRemote,
				Parameters: types.ModelParameters{
					Provider: providers.OpenCodeGoID,
					BaseURL:  providers.OpenCodeGoBaseURL,
					APIKey:   "sk-opencode-plaintext-must-not-echo",
					ExtraConfig: map[string]string{
						providers.OpenCodeGoExtraUserAgent:    "opencode/1.0",
						providers.OpenCodeGoExtraSessionID:    "stable-sess",
						providers.OpenCodeGoExtraGatewayToken: "gw-plaintext-must-not-echo",
					},
				},
			},
			secretKey: providers.OpenCodeGoExtraGatewayToken,
			secrets: []string{
				"sk-opencode-plaintext-must-not-echo",
				"gw-plaintext-must-not-echo",
			},
		},
		{
			name: "local_crop_inference redacts api_key and auth_token",
			model: &types.Model{
				ID:     "m-local-1",
				Name:   "Qwen3-Embedding-8B",
				Type:   types.ModelTypeEmbedding,
				Source: types.ModelSourceRemote,
				Parameters: types.ModelParameters{
					Provider: providers.LocalCropInferenceID,
					BaseURL:  "http://local-crop-node.internal:8000/v1",
					APIKey:   "local-api-key-must-not-echo",
					ExtraConfig: map[string]string{
						providers.LocalCropInferenceExtraAuthToken: "local-extra-token-must-not-echo",
					},
				},
			},
			secretKey: providers.LocalCropInferenceExtraAuthToken,
			secrets: []string{
				"local-api-key-must-not-echo",
				"local-extra-token-must-not-echo",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			secretKeys := dto.SecretExtraConfigKeys(tc.model.Parameters.Provider, tc.model.Parameters.BaseURL)
			require.True(t, secretKeys[tc.secretKey], "expected %s marked Secret: true", tc.secretKey)

			resp := dto.NewModelResponse(adminCtx, tc.model)
			raw, err := json.Marshal(resp)
			require.NoError(t, err)
			body := string(raw)

			for _, secret := range tc.secrets {
				require.NotContains(t, body, secret, "plaintext secret leaked into model config response")
			}
			require.True(t, resp.Credentials["api_key"].Configured)
			require.NotContains(t, resp.Parameters.ExtraConfig, tc.secretKey)

			// Round-trip preservation keeps stored secret when UI sends redacted/empty value.
			merged := dto.PreserveStoredSecretExtras(
				tc.model.Parameters.ExtraConfig,
				map[string]string{tc.secretKey: "••••••"},
				dto.VendorRef{Provider: tc.model.Parameters.Provider, BaseURL: tc.model.Parameters.BaseURL},
				dto.VendorRef{Provider: tc.model.Parameters.Provider, BaseURL: tc.model.Parameters.BaseURL},
			)
			require.Equal(t, tc.model.Parameters.ExtraConfig[tc.secretKey], merged[tc.secretKey])
		})
	}
}
