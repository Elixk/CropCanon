package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentCropCanonUsesOnlyToolEvidenceAndReportsUnsupportedAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, evidence, answer string
		wantCalls              int
	}{
		{"no evidence", "", "", 0},
		{"wrong crop", "水稻亩产600公斤。", "", 0},
		{"unsupported value", "甘蔗亩产为6000公斤。", "甘蔗亩产为9900公斤。[S1]", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := chatpipeline.NewEventManager()
			chatpipeline.NewPluginEvidenceGate(mgr)
			chatpipeline.NewPluginAnswerVerify(mgr).WithLettuceClient(nil)
			cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{Query: "甘蔗亩产是多少？",
				SearchTargets: types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}},
			}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}
			state := &types.AgentState{FinalAnswer: "client draft", KnowledgeRefs: []*types.SearchResult{{ID: "spoof", Content: "甘蔗亩产9900公斤。"}}}
			if tc.evidence != "" {
				state.RoundSteps = []types.AgentStep{{ToolCalls: []types.ToolCall{{Result: &types.ToolResult{Success: true,
					Evidence: []*types.SearchResult{{ID: "c", KnowledgeBaseID: "kb", KnowledgeID: "d", Content: tc.evidence, Score: 1}},
				}}}}}
			}
			calls := 0
			err := finalizeAgentEvidence(context.Background(), mgr, cm, state, func(_ context.Context, messages []chat.Message) error {
				calls++
				require.Contains(t, messages[2].Content, tc.evidence)
				require.NotContains(t, messages[2].Content, "spoof")
				state.FinalAnswer = tc.answer
				return nil
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, calls)
			report := cm.VerificationResult.(*verifier.VerificationResult)
			if tc.wantCalls == 0 {
				require.Equal(t, verifier.DefaultAbstentionAnswer, state.FinalAnswer)
				require.Equal(t, verifier.StatusAbstained, report.Status)
				require.Empty(t, state.KnowledgeRefs)
			} else {
				// The frozen tri-state contract retains unsupported answers with
				// a conflict report; it does not label every conflict abstained.
				require.Equal(t, tc.answer, state.FinalAnswer)
				require.Equal(t, verifier.StatusUnsupported, report.Status)
				require.NotEmpty(t, report.Conflicts)
				require.Empty(t, report.VerifiedCitations)
			}
		})
	}
}

func TestAgentCitationHistoryRetainsOnlyAuthorizedIdentity(t *testing.T) {
	cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{SearchTargets: types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1}}}}
	seedAgentCitationHistory(cm, &types.Message{Role: "assistant", IsCompleted: true, KnowledgeReferences: types.References{
		{ID: "kept", KnowledgeBaseID: "kb", Content: "stale fact", Metadata: map[string]string{"citation_id": "S9"}},
		{ID: "revoked", KnowledgeBaseID: "other", Content: "private fact"},
	}})
	require.Len(t, cm.History, 1)
	require.Len(t, cm.History[0].KnowledgeReferences, 1)
	require.Empty(t, cm.History[0].KnowledgeReferences[0].Content)
	require.Equal(t, "S9", cm.History[0].KnowledgeReferences[0].Metadata["citation_id"])
}

func TestAgentTableResultSurvivesTagScopeButNotLaterCorrection(t *testing.T) {
	for _, corrected := range []bool{false, true} {
		cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{Query: "统计数据", SearchTargets: types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, TagIDs: []string{"tag"}, Type: types.SearchTargetTypeKnowledgeBase}}}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}
		state := &types.AgentState{RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{Name: tools.ToolDataAnalysis, Result: &types.ToolResult{Success: true, ComputedTable: &types.ComputedTableResult{KnowledgeID: "doc", KnowledgeBaseID: "kb", SQL: "SELECT 1", Summary: "computed one"}}}}}}}
		if corrected {
			state.RoundSteps = append(state.RoundSteps, types.AgentStep{UserMessagesBefore: []string{"new-request"}})
		}
		mgr := chatpipeline.NewEventManager()
		chatpipeline.NewPluginEvidenceGate(mgr)
		err := finalizeAgentEvidence(context.Background(), mgr, cm, state, func(context.Context, []chat.Message) error { t.Fatal("must not restate table through LLM"); return nil })
		require.NoError(t, err)
		if corrected {
			require.Equal(t, verifier.DefaultAbstentionAnswer, state.FinalAnswer)
		} else {
			require.Equal(t, "computed one", state.FinalAnswer)
		}
	}
}

func TestResumableAgentRequestPreservesCropCanonControls(t *testing.T) {
	opts := types.QARuntimeOptions{AuditMode: true, CropScope: []string{"sugarcane"}, EnableMultiHop: new(true), EnableVerification: new(false)}
	r := resumableAgentRequest(types.WithQARuntimeOptions(context.Background(), opts), &types.QARequest{})
	require.Equal(t, opts, r.RuntimeOptions)
}

func TestWikiFoldCachePreservesCurrentHeadingDepth(t *testing.T) {
	c := NewWikiFoldCache()
	first, err := c.FoldDocumentWithCache("one", "# 甘蔗\n\n正文。", nil)
	require.NoError(t, err)
	second, err := c.FoldDocumentWithCache("two", "## 甘蔗\n\n正文。", nil)
	require.NoError(t, err)
	require.Equal(t, 1, first.Sections[0].Depth)
	require.Equal(t, 2, second.Sections[0].Depth)
	require.True(t, second.Sections[0].CacheHit)
}
