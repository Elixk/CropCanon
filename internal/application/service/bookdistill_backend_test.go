package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type distillModelFixture struct {
	interfaces.ModelService
	models []*types.Model
	client chat.Chat
}

func (m distillModelFixture) ListModels(ctx context.Context) ([]*types.Model, error) {
	return m.models, nil
}
func (m distillModelFixture) GetChatModel(ctx context.Context, id string) (chat.Chat, error) {
	return m.client, nil
}

type distillChatBase = chat.Chat

type distillChatFixture struct {
	distillChatBase
	t        *testing.T
	response *types.ChatResponse
}

func (m distillChatFixture) Chat(ctx context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	m.t.Helper()
	require.Equal(m.t, uint64(7), ctx.Value(types.TenantIDContextKey))
	deadline, ok := ctx.Deadline()
	require.True(m.t, ok)
	require.LessOrEqual(m.t, time.Until(deadline), 120*time.Second)
	require.Contains(m.t, messages[0].Content, "agronomic_notes")
	return m.response, nil
}

func TestBookDistillModelBackendRequiresCompleteStructuredModelOutput(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	for _, tc := range []struct {
		name, content, finish string
		valid                 bool
	}{
		{"valid", `{"has_content":true,"page_gist":"sugarcane","agronomic_notes":["yield: 80 t/ha"]}`, "stop", true},
		{"missing_fields", `{}`, "stop", false},
		{"null_notes", `{"has_content":false,"page_gist":"","agronomic_notes":null}`, "stop", false},
		{"empty_gist", `{"has_content":true,"page_gist":"","agronomic_notes":[]}`, "stop", false},
		{"malformed", `{"has_content":true`, "stop", false},
		{"truncated_valid_json", `{"has_content":true,"page_gist":"partial","agronomic_notes":[]}`, "length", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := NewBookDistillModelBackend(distillModelFixture{
				models: []*types.Model{{ID: "model", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsDefault: true}},
				client: distillChatFixture{t: t, response: &types.ChatResponse{Content: tc.content, FinishReason: tc.finish}},
			})
			_, err := backend.ExtractPage(ctx, 1, 1, "text", bookdistill.RollingMemoryWindow{}, "page")
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
	_, err := NewBookDistillModelBackend(distillModelFixture{}).ExtractPage(ctx, 1, 1, "text", bookdistill.RollingMemoryWindow{}, "page")
	require.ErrorContains(t, err, "configured KnowledgeQA model")
}
