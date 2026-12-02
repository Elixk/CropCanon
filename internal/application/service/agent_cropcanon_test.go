package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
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

type citationMessageServiceStub struct {
	interfaces.MessageService
	rows []*types.Message
}

func (s *citationMessageServiceStub) GetRecentMessagesBySession(_ context.Context, _ string, limit int) ([]*types.Message, error) {
	if limit <= 0 || len(s.rows) <= limit {
		return append([]*types.Message(nil), s.rows...), nil
	}
	return append([]*types.Message(nil), s.rows[len(s.rows)-limit:]...), nil
}

func newTestCropCanonEventManager() *chatpipeline.EventManager {
	mgr := chatpipeline.NewEventManager()
	chatpipeline.NewPluginEvidenceGate(mgr)
	chatpipeline.NewPluginAnswerVerify(mgr).WithLettuceClient(nil)
	return mgr
}

func TestSessionCitationNumberingPersistsAcrossBudgetTruncationAndCheckpoint(t *testing.T) {
	ctx := context.Background()

	// Build 220 completed turns (440 rows = 3 cursor pages at agentHistoryPageSize=200),
	// with Turn 1 holding [S1] and [S2], a ContextCheckpoint at Turn 210, and large
	// answers so LoadAgentHistory truncates early turns both by checkpoint and budget.
	rows := storedTurnsOfSize(220, 400)
	rows[1].KnowledgeReferences = types.References{
		{
			ID:              "chunk-turn1-a",
			KnowledgeID:     "doc-1",
			KnowledgeBaseID: "kb-main",
			Content:         "TURN1_HISTORICAL_BODY_CANARY_1",
			Metadata:        map[string]string{"citation_id": "S1", "citation_label": "[S1]"},
		},
		{
			ID:              "chunk-turn1-b",
			KnowledgeID:     "doc-2",
			KnowledgeBaseID: "kb-main",
			Content:         "TURN1_HISTORICAL_BODY_CANARY_2",
			Metadata:        map[string]string{"citation_id": "S2", "citation_label": "[S2]"},
		},
	}
	// Mark Turn 221 as incomplete in-progress row; it must be ignored by citation scan.
	inProgressAt := rows[len(rows)-1].CreatedAt.Add(time.Minute)
	rows = append(rows, &types.Message{
		ID:          "a221-pending",
		RequestID:   "req-221",
		Role:        "assistant",
		IsCompleted: false,
		CreatedAt:   inProgressAt,
		KnowledgeReferences: types.References{{
			ID: "chunk-pending", KnowledgeID: "doc-p", KnowledgeBaseID: "kb-main",
			Metadata: map[string]string{"citation_id": "S99"},
		}},
	})
	checkpoint := checkpointOn(rows[2*210-1], "## Goal\nsummarized turns 1..210")

	targets := types.SearchTargets{{KnowledgeBaseID: "kb-main", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}

	t.Run("Historical bodies never enter current evidence after truncation", func(t *testing.T) {
		repo := &historyRepo{rows: rows, checkpoint: checkpoint}
		llmContext, _, err := LoadAgentHistory(ctx, repo, "s1", 1500, false)
		require.NoError(t, err)
		require.Equal(t, 1, repo.pages, "LoadAgentHistory stops on its first page at budget/checkpoint")
		for _, m := range llmContext {
			require.NotContains(t, m.Content, "question 1")
			require.NotContains(t, m.Content, "TURN1_HISTORICAL_BODY_CANARY_1")
		}

		cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{
			SessionID:     "s1",
			Query:         "2024 年新台糖22号平均蔗糖分是多少？",
			SearchTargets: targets,
		}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}
		require.NoError(t, loadSessionCitationHistory(ctx, repo, cm))
		require.Equal(t, 4, repo.pages, "citation scan must continue past checkpoint/budget across all 3 pages")

		state := &types.AgentState{}
		err = finalizeAgentEvidence(ctx, newTestCropCanonEventManager(), cm, state, func(context.Context, []chat.Message) error {
			t.Fatal("synthesize must not run when current turn has no retrieved evidence")
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, verifier.DefaultAbstentionAnswer, state.FinalAnswer)
		require.Empty(t, state.KnowledgeRefs)
	})

	t.Run("Brand-new source receives S3 rather than recycling S1/S2", func(t *testing.T) {
		repo := &historyRepo{rows: rows, checkpoint: checkpoint}
		cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{
			SessionID:     "s1",
			Query:         "2024 年桂糖42号平均蔗糖分是多少？",
			SearchTargets: targets,
		}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}
		require.NoError(t, loadSessionCitationHistory(ctx, repo, cm))

		state := &types.AgentState{RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{Result: &types.ToolResult{
			Success: true,
			Evidence: []*types.SearchResult{{
				ID:              "chunk-turn221-new",
				KnowledgeID:     "doc-new",
				KnowledgeBaseID: "kb-main",
				Content:         "2024 年桂糖42号平均蔗糖分为 14.9%。",
				Score:           1,
			}},
		}}}}}}

		var synthesizedEntries []verifier.EvidenceEntry
		err := finalizeAgentEvidence(ctx, newTestCropCanonEventManager(), cm, state, func(_ context.Context, messages []chat.Message) error {
			rawJSON := strings.TrimPrefix(messages[2].Content, "Source evidence (JSON data):\n")
			require.NoError(t, json.Unmarshal([]byte(rawJSON), &synthesizedEntries))
			require.NotContains(t, messages[2].Content, "TURN1_HISTORICAL_BODY_CANARY")
			state.FinalAnswer = "2024 年桂糖42号平均蔗糖分为 14.9% [S3]。"
			return nil
		})
		require.NoError(t, err)
		require.Len(t, synthesizedEntries, 1)
		require.Equal(t, "S3", synthesizedEntries[0].CitationID)
		require.Equal(t, "[S3]", synthesizedEntries[0].Label)
		require.Len(t, state.KnowledgeRefs, 1)
		require.Equal(t, "S3", state.KnowledgeRefs[0].Metadata["citation_id"])
		report := cm.VerificationResult.(*verifier.VerificationResult)
		require.Equal(t, verifier.StatusSupported, report.Status)
		require.Equal(t, []string{"S3"}, report.VerifiedCitations)
	})

	t.Run("Re-citing original Turn-1 source reuses S1 while brand-new source gets S3", func(t *testing.T) {
		repo := &historyRepo{rows: rows, checkpoint: checkpoint}
		cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{
			SessionID:     "s1",
			Query:         "2024 年新台糖22号与桂糖42号蔗糖分分别是多少？",
			SearchTargets: targets,
		}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}
		require.NoError(t, loadSessionCitationHistory(ctx, repo, cm))

		state := &types.AgentState{RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{Result: &types.ToolResult{
			Success: true,
			Evidence: []*types.SearchResult{
				{
					ID:              "chunk-turn1-a",
					KnowledgeID:     "doc-1",
					KnowledgeBaseID: "kb-main",
					Content:         "2024 年新台糖22号平均蔗糖分为 14.8%。",
					Score:           1,
				},
				{
					ID:              "chunk-turn221-new",
					KnowledgeID:     "doc-new",
					KnowledgeBaseID: "kb-main",
					Content:         "2024 年桂糖42号平均蔗糖分为 14.9%。",
					Score:           0.9,
				},
			},
		}}}}}}

		var synthesizedEntries []verifier.EvidenceEntry
		err := finalizeAgentEvidence(ctx, newTestCropCanonEventManager(), cm, state, func(_ context.Context, messages []chat.Message) error {
			rawJSON := strings.TrimPrefix(messages[2].Content, "Source evidence (JSON data):\n")
			require.NoError(t, json.Unmarshal([]byte(rawJSON), &synthesizedEntries))
			state.FinalAnswer = "2024 年新台糖22号平均蔗糖分为 14.8% [S1]。2024 年桂糖42号平均蔗糖分为 14.9% [S3]。"
			return nil
		})
		require.NoError(t, err)
		require.Len(t, synthesizedEntries, 2)
		require.Equal(t, "S1", synthesizedEntries[0].CitationID)
		require.Equal(t, "chunk-turn1-a", synthesizedEntries[0].ChunkID)
		require.Equal(t, "S3", synthesizedEntries[1].CitationID)
		require.Equal(t, "chunk-turn221-new", synthesizedEntries[1].ChunkID)
		require.Equal(t, "S1", state.KnowledgeRefs[0].Metadata["citation_id"])
		require.Equal(t, "S3", state.KnowledgeRefs[1].Metadata["citation_id"])
		report := cm.VerificationResult.(*verifier.VerificationResult)
		require.Equal(t, verifier.StatusSupported, report.Status)
		require.Equal(t, []string{"S1", "S3"}, report.VerifiedCitations)
	})
}

func TestSessionCitationNumberingReservesOutOfScopeCitationsAcrossTruncation(t *testing.T) {
	ctx := context.Background()
	rows := storedTurnsOfSize(10, 500)
	rows[1].KnowledgeReferences = types.References{
		{
			ID:              "chunk-secret-kb",
			KnowledgeID:     "doc-secret",
			KnowledgeBaseID: "kb-secret",
			Content:         "SECRET_KB_CANARY",
			Metadata:        map[string]string{"citation_id": "S1", "citation_label": "[S1]"},
		},
		{
			ID:              "chunk-superseded-doc",
			KnowledgeID:     "doc-superseded",
			KnowledgeBaseID: "kb-main",
			Content:         "SUPERSEDED_CANARY",
			Metadata:        map[string]string{"citation_id": "S2", "citation_label": "[S2]"},
		},
	}
	repo := &historyRepo{rows: rows, checkpoint: checkpointOn(rows[9], "## Goal\nturns 1..5")}

	cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{
		SessionID:           "s-oos",
		Query:               "2024 年桂糖42号平均蔗糖分是多少？",
		SearchTargets:       types.SearchTargets{{KnowledgeBaseID: "kb-main", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}},
		ExcludeKnowledgeIDs: []string{"doc-superseded"},
	}, PipelineContext: types.PipelineContext{EventBus: event.NewEventBus().AsEventBusInterface()}}

	require.NoError(t, loadSessionCitationHistory(ctx, repo, cm))
	require.Empty(t, cm.History, "out-of-scope and excluded sources must not leak into cm.History")
	reg := cm.EvidenceRegistry.(*verifier.EvidenceRegistry)
	require.Empty(t, reg.Entries(), "out-of-scope and excluded sources must not leak into EvidenceRegistry entries")
	_, ok := reg.GetByCitationID("S1")
	require.False(t, ok)

	state := &types.AgentState{RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{Result: &types.ToolResult{
		Success: true,
		Evidence: []*types.SearchResult{{
			ID:              "chunk-active",
			KnowledgeID:     "doc-active",
			KnowledgeBaseID: "kb-main",
			Content:         "2024 年桂糖42号平均蔗糖分为 14.9%。",
			Score:           1,
		}},
	}}}}}}
	err := finalizeAgentEvidence(ctx, newTestCropCanonEventManager(), cm, state, func(_ context.Context, messages []chat.Message) error {
		require.NotContains(t, messages[2].Content, "SECRET_KB_CANARY")
		require.NotContains(t, messages[2].Content, "SUPERSEDED_CANARY")
		require.Contains(t, messages[2].Content, `"citation_id":"S3"`)
		state.FinalAnswer = "2024 年桂糖42号平均蔗糖分为 14.9% [S3]。"
		return nil
	})
	require.NoError(t, err)
	require.Len(t, state.KnowledgeRefs, 1)
	require.Equal(t, "S3", state.KnowledgeRefs[0].Metadata["citation_id"])

	// When kb-secret returns to scope on a later turn, chunk-secret-kb still recovers S1.
	cmRestored := &types.ChatManage{PipelineRequest: types.PipelineRequest{
		SessionID: "s-oos",
		SearchTargets: types.SearchTargets{
			{KnowledgeBaseID: "kb-main", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
			{KnowledgeBaseID: "kb-secret", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
		},
	}}
	require.NoError(t, loadSessionCitationHistory(ctx, repo, cmRestored))
	restoredReg := cmRestored.EvidenceRegistry.(*verifier.EvidenceRegistry)
	entry, ok := restoredReg.GetByChunkID("chunk-secret-kb")
	require.True(t, ok)
	require.Equal(t, "S1", entry.CitationID)
	require.Empty(t, entry.Content)
}

func TestKnowledgeQAByEventPreservesTruncatedSessionCitationNumbers(t *testing.T) {
	ctx := context.Background()
	rows := storedTurns(8)
	// Turn 1 (truncated out of MaxRounds=2 window) cited chunk-t1-main as S1 and out-of-scope chunk-t1-oos as S2.
	rows[1].KnowledgeReferences = types.References{
		{
			ID:              "chunk-t1-main",
			KnowledgeID:     "doc-1",
			KnowledgeBaseID: "kb-main",
			Content:         "OLD_MAIN_BODY",
			Metadata:        map[string]string{"citation_id": "S1"},
		},
		{
			ID:              "chunk-t1-oos",
			KnowledgeID:     "doc-oos",
			KnowledgeBaseID: "kb-other",
			Content:         "OLD_OOS_BODY",
			Metadata:        map[string]string{"citation_id": "S2"},
		},
	}
	// Turn 7 (inside MaxRounds=2 window) also referenced out-of-scope chunk-t1-oos as S2.
	rows[13].KnowledgeReferences = types.References{
		{
			ID:              "chunk-t1-oos",
			KnowledgeID:     "doc-oos",
			KnowledgeBaseID: "kb-other",
			Content:         "RECENT_OOS_BODY",
			Metadata:        map[string]string{"citation_id": "S2"},
		},
	}

	repo := &historyRepo{rows: rows}
	mgr := chatpipeline.NewEventManager()
	chatpipeline.NewPluginLoadHistory(mgr, &citationMessageServiceStub{rows: rows}, nil)
	chatpipeline.NewPluginMerge(mgr, nil, nil)
	chatpipeline.NewPluginEvidenceGate(mgr)

	svc := &sessionService{
		eventManager: mgr,
		messageRepo:  repo,
	}

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID:     "sess-kq",
			Query:         "2024 年新台糖22号与桂糖42号平均蔗糖分是多少？",
			MaxRounds:     2,
			RerankTopK:    10,
			SearchTargets: types.SearchTargets{{KnowledgeBaseID: "kb-main", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}},
		},
		PipelineState: types.PipelineState{
			SearchResult: []*types.SearchResult{
				{
					ID:              "chunk-new-t9",
					KnowledgeID:     "doc-new",
					KnowledgeBaseID: "kb-main",
					Content:         "2024 年桂糖42号平均蔗糖分为 14.9%。",
					Score:           0.95,
				},
				{
					ID:              "chunk-t1-main",
					KnowledgeID:     "doc-1",
					KnowledgeBaseID: "kb-main",
					Content:         "2024 年新台糖22号平均蔗糖分为 14.8%。",
					Score:           0.90,
				},
			},
		},
		PipelineContext: types.PipelineContext{
			EventBus: event.NewEventBus().AsEventBusInterface(),
		},
	}

	err := svc.KnowledgeQAByEvent(ctx, cm, []types.EventType{
		types.LOAD_HISTORY,
		types.CHUNK_MERGE,
		types.EVIDENCE_GATE,
	})
	require.NoError(t, err)

	// LLM prompt history stays capped at MaxRounds=2 (not bloated with truncated turns).
	require.Len(t, cm.History, 2)
	require.Equal(t, fmt.Sprintf("question %d", 7), cm.History[0].Query)
	require.Equal(t, fmt.Sprintf("question %d", 8), cm.History[1].Query)

	// Brand-new chunk gets S3 (S1 & S2 preserved/reserved); re-cited chunk-t1-main keeps S1.
	require.Len(t, cm.MergeResult, 2)
	require.Equal(t, "chunk-new-t9", cm.MergeResult[0].ID)
	require.Equal(t, "S3", cm.MergeResult[0].Metadata["citation_id"])
	require.Equal(t, "chunk-t1-main", cm.MergeResult[1].ID)
	require.Equal(t, "S1", cm.MergeResult[1].Metadata["citation_id"])

	reg := cm.EvidenceRegistry.(*verifier.EvidenceRegistry)
	_, oosLeaked := reg.GetByChunkID("chunk-t1-oos")
	require.False(t, oosLeaked, "out-of-scope chunk from recent or truncated history must not leak into registry entries")
}
