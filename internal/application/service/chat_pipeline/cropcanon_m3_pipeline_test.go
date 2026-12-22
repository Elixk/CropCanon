// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// m3StubKBService implements KnowledgeBaseService methods used by DOMAIN_ROUTE and MULTIHOP_SEARCH.
type m3StubKBService struct {
	interfaces.KnowledgeBaseService
	kbs        map[string]*types.KnowledgeBase
	searchFunc func(ctx context.Context, kbID string, params types.SearchParams) ([]*types.SearchResult, error)
}

func (s *m3StubKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, errors.New("kb not found")
}

func (s *m3StubKBService) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.GetKnowledgeBaseByIDOnly(ctx, id)
}

func (s *m3StubKBService) GetKnowledgeBasesByIDsOnly(_ context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	var out []*types.KnowledgeBase
	for _, id := range ids {
		if kb, ok := s.kbs[id]; ok {
			out = append(out, kb)
		}
	}
	return out, nil
}

func (s *m3StubKBService) HybridSearch(ctx context.Context, id string, params types.SearchParams) ([]*types.SearchResult, error) {
	if s.searchFunc != nil {
		return s.searchFunc(ctx, id, params)
	}
	return nil, nil
}

// m3StubKnowledgeService implements KnowledgeService methods used by DOMAIN_ROUTE.
type m3StubKnowledgeService struct {
	interfaces.KnowledgeService
	byKB map[string][]*types.Knowledge
}

func (s *m3StubKnowledgeService) GetRepository() interfaces.KnowledgeRepository {
	return &m3StubKnowledgeRepo{byKB: s.byKB}
}

func (s *m3StubKnowledgeService) ListKnowledgeByKnowledgeBaseID(_ context.Context, kbID string) ([]*types.Knowledge, error) {
	return s.byKB[kbID], nil
}

type m3StubKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	byKB map[string][]*types.Knowledge
}

func (r *m3StubKnowledgeRepo) ListKnowledgeByKnowledgeBaseID(_ context.Context, _ uint64, kbID string) ([]*types.Knowledge, error) {
	return r.byKB[kbID], nil
}

// m3StubReranker simulates a Reranker with configurable delay, error, or deterministic scores.
type m3StubReranker struct {
	delay   time.Duration
	err     error
	errAt   int
	calls   int
	scoreFn func(query string, doc string, idx int) float64
}

func (r *m3StubReranker) Rerank(ctx context.Context, query string, documents []string) ([]rerank.RankResult, error) {
	r.calls++
	if r.delay > 0 {
		select {
		case <-time.After(r.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.err != nil && (r.errAt == 0 || r.calls >= r.errAt) {
		return nil, r.err
	}
	out := make([]rerank.RankResult, len(documents))
	for i, doc := range documents {
		score := 0.80 - float64(i)*0.05
		if r.scoreFn != nil {
			score = r.scoreFn(query, doc, i)
		}
		out[i] = rerank.RankResult{
			Index:          i,
			RelevanceScore: score,
			Document:       rerank.DocumentInfo{Text: doc},
		}
	}
	return out, nil
}

func (r *m3StubReranker) GetModelName() string { return "stub-reranker" }
func (r *m3StubReranker) GetModelID() string   { return "rerank-1" }

type m3StubModelService struct {
	interfaces.ModelService
	reranker  rerank.Reranker
	rerankErr error
	chatModel chat.Chat
	chatErr   error
}

func (s *m3StubModelService) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	if s.rerankErr != nil {
		return nil, s.rerankErr
	}
	return s.reranker, nil
}

func (s *m3StubModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	if s.chatErr != nil {
		return nil, s.chatErr
	}
	return s.chatModel, nil
}

type m3CountingChatModel struct {
	chatCalls        int
	streamCalls      int
	reply            string
	omitDoneSentinel bool
}

func (m *m3CountingChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	m.chatCalls++
	return &types.ChatResponse{Content: m.reply, FinishReason: "stop"}, nil
}

func (m *m3CountingChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	m.streamCalls++
	ch := make(chan types.StreamResponse, 2)
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: m.reply, Done: false}
	if !m.omitDoneSentinel {
		ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "", Done: true, FinishReason: "stop"}
	}
	close(ch)
	return ch, nil
}

func (m *m3CountingChatModel) GetModelName() string { return "counting-chat" }
func (m *m3CountingChatModel) GetModelID() string   { return "chat-1" }

func TestPluginDomainRouteIsolationBridgingAndExclusions(t *testing.T) {
	ctx := context.Background()
	kbSvc := &m3StubKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-sugarcane": {ID: "kb-sugarcane", Name: "甘蔗种质与病害专库"},
			"kb-rice":      {ID: "kb-rice", Name: "水稻基因与性状专库"},
			"kb-maize":     {ID: "kb-maize", Name: "玉米育种专库"},
			"kb-public":    {ID: "kb-public", Name: "公共农学与统计年鉴通识库"},
		},
	}
	knowSvc := &m3StubKnowledgeService{
		byKB: map[string][]*types.Knowledge{
			"kb-sugarcane": {
				{
					ID:              "doc-sc-2024",
					KnowledgeBaseID: "kb-sugarcane",
					Title:           "2024 甘蔗宿根矮化病标准",
					Metadata:        types.JSON(`{"version_status":"active","version_year":"2024"}`),
				},
				{
					ID:              "doc-sc-2005-old",
					KnowledgeBaseID: "kb-sugarcane",
					Title:           "2005 甘蔗宿根矮化病旧版标准",
					Metadata:        types.JSON(`{"version_status":"superseded","version_year":"2005"}`),
				},
				{
					ID:              "doc-sc-risk",
					KnowledgeBaseID: "kb-sugarcane",
					Title:           "低质量扫描页",
					Metadata:        types.JSON(`{"parse_risk":true}`),
				},
			},
		},
	}

	em := NewEventManager()
	plugin := NewPluginDomainRoute(em, kbSvc, knowSvc)

	// 1. Single-crop sugarcane query isolates kb-sugarcane + kb-public, drops kb-rice & kb-maize,
	// and attaches ExcludeTagIDs (ParseRisk) + ExcludeKnowledgeIDs (superseded & quarantined).
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:            "Saccharum officinarum 宿根矮化病（RSD）热水脱毒温度是多少？",
			KnowledgeBaseIDs: []string{"kb-sugarcane", "kb-rice", "kb-maize", "kb-public"},
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-sugarcane"},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-rice"},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-maize"},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-public"},
			},
		},
	}
	err := plugin.OnEvent(ctx, types.DOMAIN_ROUTE, cm, func() *PluginError { return nil })
	require.Nil(t, err)
	require.ElementsMatch(t, []string{"kb-sugarcane", "kb-public"}, cm.KnowledgeBaseIDs)
	require.Len(t, cm.SearchTargets, 2)
	require.Contains(t, cm.ExcludeTagIDs, quarantine.ParseRiskTagID)
	require.ElementsMatch(t, []string{"doc-sc-2005-old", "doc-sc-risk"}, cm.ExcludeKnowledgeIDs)

	decision, ok := cm.DomainRouteDecision.(*router.RouteDecision)
	require.True(t, ok)
	require.Equal(t, router.RouteModeSingleCropIsolation, decision.Mode)

	// 2. Explicit cross-crop comparison query bridges sugarcane + rice + public while excluding maize.
	cmCompare := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:            "对比甘蔗 ROC22 与水稻在氮肥利用率上的差异",
			KnowledgeBaseIDs: []string{"kb-sugarcane", "kb-rice", "kb-maize", "kb-public"},
		},
	}
	require.Nil(t, plugin.OnEvent(ctx, types.DOMAIN_ROUTE, cmCompare, func() *PluginError { return nil }))
	require.ElementsMatch(t, []string{"kb-sugarcane", "kb-rice", "kb-public"}, cmCompare.KnowledgeBaseIDs)
}

func TestDomainRouteCannotWidenAnEmptyDocumentWhitelistToWholeKB(t *testing.T) {
	em := NewEventManager()
	plugin := NewPluginDomainRoute(em, &m3StubKBService{kbs: map[string]*types.KnowledgeBase{"kb": {ID: "kb", Name: "甘蔗"}}}, &m3StubKnowledgeService{byKB: map[string][]*types.Knowledge{"kb": {{ID: "old", KnowledgeBaseID: "kb", Metadata: types.JSON(`{"version_status":"superseded"}`)}}}})
	cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{Query: "甘蔗", KnowledgeBaseIDs: []string{"kb"}, SearchTargets: types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb", KnowledgeIDs: []string{"old"}}}}}
	require.Equal(t, ErrSearchNothing, plugin.OnEvent(context.Background(), types.DOMAIN_ROUTE, cm, func() *PluginError { return nil }))
	require.Empty(t, cm.SearchTargets)
	require.Empty(t, cm.KnowledgeBaseIDs)
}

func TestWeightedQueryExpansionPreservesExactTopRank(t *testing.T) {
	ctx := context.Background()
	ps := &PluginSearch{}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:                "GrLng",
			EnableQueryExpansion: true,
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "GrLng",
		},
	}

	require.True(t, hasTaxonomyExpansion(cm))
	variants := ps.expandWeightedQueries(ctx, cm)
	require.NotEmpty(t, variants)
	for _, v := range variants {
		require.False(t, v.IsExact)
		require.Less(t, v.Weight, 1.0)
	}

	// Exact match hit on "GrLng" with score 0.72 must retain rank #1 over an
	// expanded synonym hit whose raw score was 0.90 but weighted by 0.78 (0.702),
	// and even if an expanded hit had higher weighted score, mergeExpandedResultsPreservingExactTopRank
	// guarantees the top exact hit stays at index 0.
	baseExact := []*types.SearchResult{
		{ID: "exact-1", Content: "Rice QTL for GrLng on chromosome 3", Score: 0.72},
	}
	expanded := []*types.SearchResult{
		{ID: "syn-cn-1", Content: "水稻粒长（谷粒长度）主效基因 GS3 定位", Score: 0.85},
		{ID: "syn-en-1", Content: "Grain length phenotypic variation in indica rice", Score: 0.74},
	}
	merged := mergeExpandedResultsPreservingExactTopRank(baseExact, expanded)
	require.Len(t, merged, 3)
	require.Equal(t, "exact-1", merged[0].ID, "exact original query hit must retain highest rank #1")
	require.Greater(t, merged[0].Score, merged[1].Score, "exact hit score must remain strictly highest")
}

func TestPluginMultiHopSAG2BudgetCapAndFailOpenOnRerankerError(t *testing.T) {
	ctx := context.Background()

	round1 := []*types.SearchResult{
		{
			ID:              "seed-1",
			KnowledgeID:     "doc-1",
			KnowledgeBaseID: "kb-sugarcane",
			Content:         "甘蔗宿根矮化病（RSD）由 Leifsonia xyli 细菌引起，主栽品种 ROC22 感病后维管束堵塞。",
			Score:           0.88,
		},
		{
			ID:              "seed-2",
			KnowledgeID:     "doc-2",
			KnowledgeBaseID: "kb-sugarcane",
			Content:         "ROC22 种茎经 50℃ 热水处理 2 小时可有效脱除病原菌。",
			Score:           0.81,
		},
	}

	kbSvc := &m3StubKBService{
		searchFunc: func(_ context.Context, kbID string, params types.SearchParams) ([]*types.SearchResult, error) {
			return []*types.SearchResult{
				{
					ID:              "hop2-chunk-1",
					KnowledgeID:     "doc-3",
					KnowledgeBaseID: kbID,
					Content:         "Leifsonia xyli 在甘蔗木质部导管内繁殖并降低水分导度，导致宿根蔗减产 15%-30%。",
					Score:           0.84,
				},
				{
					ID:              "hop2-chunk-2",
					KnowledgeID:     "doc-4",
					KnowledgeBaseID: kbID,
					Content:         "ROC22 脱毒健康种苗可恢复单茎重与蔗糖分。",
					Score:           0.79,
				},
			}, nil
		},
	}

	t.Run("Simulated Reranker timeout or error fails open and preserves round-1 results intact", func(t *testing.T) {
		em := NewEventManager()
		failingReranker := &m3StubReranker{err: context.DeadlineExceeded}
		modelSvc := &m3StubModelService{reranker: failingReranker}
		plugin := NewPluginMultiHopSAG2(em, kbSvc, modelSvc)

		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:          "甘蔗宿根矮化病导致减产的机理是什么？",
				EnableMultiHop: true,
				RerankModelID:  "rerank-1",
				SearchTargets: types.SearchTargets{
					{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-sugarcane"},
				},
			},
			PipelineState: types.PipelineState{
				SearchResult: cloneResultPointers(round1),
			},
		}

		pErr := plugin.OnEvent(ctx, types.MULTIHOP_SEARCH, cm, func() *PluginError { return nil })
		require.Nil(t, pErr)
		require.Len(t, cm.SearchResult, 2)
		require.Equal(t, "seed-1", cm.SearchResult[0].ID)
		require.Equal(t, "seed-2", cm.SearchResult[1].ID)
		require.NotEmpty(t, cm.PipelineTrace)
		require.Contains(t, cm.PipelineTrace[len(cm.PipelineTrace)-1], "fail_open=true")
	})

	t.Run("Single-question scoring budget cap stops expansion when budget is reached", func(t *testing.T) {
		em := NewEventManager()
		okReranker := &m3StubReranker{}
		modelSvc := &m3StubModelService{reranker: okReranker}
		plugin := NewPluginMultiHopSAG2(em, kbSvc, modelSvc)
		plugin.MaxRerankBudget = 3 // 2 seeds + at most 1 hop-2 candidate

		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:          "甘蔗宿根矮化病导致减产的机理是什么？",
				EnableMultiHop: true,
				RerankModelID:  "rerank-1",
				SearchTargets: types.SearchTargets{
					{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-sugarcane"},
				},
			},
			PipelineState: types.PipelineState{
				SearchResult: cloneResultPointers(round1),
			},
		}

		pErr := plugin.OnEvent(ctx, types.MULTIHOP_SEARCH, cm, func() *PluginError { return nil })
		require.Nil(t, pErr)
		require.GreaterOrEqual(t, len(cm.SearchResult), 3)
		require.NotEmpty(t, cm.PipelineTrace)
		trace := cm.PipelineTrace[len(cm.PipelineTrace)-1]
		require.Contains(t, trace, "budget_exhausted=true")
		require.Contains(t, trace, "scored=3/3")
	})

	t.Run("Multi-KB full targets are batched into one combined BM25 call per bridge", func(t *testing.T) {
		var mu sync.Mutex
		var callCount int
		var sawBatchedKBCount int
		batchedKBSvc := &m3StubKBService{
			searchFunc: func(_ context.Context, kbID string, params types.SearchParams) ([]*types.SearchResult, error) {
				mu.Lock()
				callCount++
				if len(params.KnowledgeBaseIDs) > sawBatchedKBCount {
					sawBatchedKBCount = len(params.KnowledgeBaseIDs)
				}
				mu.Unlock()
				return []*types.SearchResult{
					{
						ID:              "batched-hop-" + params.QueryText,
						KnowledgeID:     "doc-hop",
						KnowledgeBaseID: kbID,
						Content:         "Leifsonia xyli 木质部导管定殖与宿根矮化病抗性机理。",
						Score:           0.85,
					},
				}, nil
			},
		}

		em := NewEventManager()
		plugin := NewPluginMultiHopSAG2(em, batchedKBSvc, &m3StubModelService{reranker: &m3StubReranker{}})
		plugin.MaxHops = 2
		plugin.MaxBridgeTerms = 3

		targets := make(types.SearchTargets, 0, 11)
		for i := 0; i < 11; i++ {
			targets = append(targets, &types.SearchTarget{
				Type:            types.SearchTargetTypeKnowledgeBase,
				TenantID:        1,
				KnowledgeBaseID: fmt.Sprintf("kb-%d", i),
			})
		}

		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:          "甘蔗宿根矮化病导致减产的机理是什么？",
				EnableMultiHop: true,
				RerankModelID:  "rerank-1",
				SearchTargets:  targets,
			},
			PipelineState: types.PipelineState{
				SearchResult: cloneResultPointers(round1),
			},
		}

		pErr := plugin.OnEvent(ctx, types.MULTIHOP_SEARCH, cm, func() *PluginError { return nil })
		require.Nil(t, pErr)
		require.Equal(t, 11, sawBatchedKBCount, "expected all 11 full-KB targets batched in KnowledgeBaseIDs")
		require.LessOrEqual(t, callCount, 3, "expected <= 3 batched bridge queries instead of 33 serial calls")
		require.Greater(t, len(cm.SearchResult), 2)
		require.Contains(t, cm.PipelineTrace[len(cm.PipelineTrace)-1], "fail_open=false")
	})
}

func TestDPPDiversityRerankPreventsSinglePageDomination(t *testing.T) {
	ctx := context.Background()

	// 4 near-duplicate chunks all from doc-A page 2 with slightly higher raw scores,
	// plus 2 distinct chunks from doc-A page 6 and doc-B page 1.
	candidates := []*types.SearchResult{
		{
			ID:             "p2-c1",
			KnowledgeID:    "doc-A",
			KnowledgeTitle: "Sugarcane Report A",
			Content:        "ROC22 平均锤度 14.8%，蔗糖分显著高于对照品种。",
			Score:          0.92,
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}},
		},
		{
			ID:             "p2-c2",
			KnowledgeID:    "doc-A",
			KnowledgeTitle: "Sugarcane Report A",
			Content:        "ROC22 平均锤度 14.8%，蔗糖分在崇左试验点表现稳定。",
			Score:          0.91,
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}},
		},
		{
			ID:             "p2-c3",
			KnowledgeID:    "doc-A",
			KnowledgeTitle: "Sugarcane Report A",
			Content:        "ROC22 平均锤度 14.8%，蔗糖分在来宾试验点表现稳定。",
			Score:          0.90,
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}},
		},
		{
			ID:             "p2-c4",
			KnowledgeID:    "doc-A",
			KnowledgeTitle: "Sugarcane Report A",
			Content:        "ROC22 平均锤度 14.8%，蔗糖分在南宁试验点表现稳定。",
			Score:          0.89,
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}},
		},
		{
			ID:             "p6-c1",
			KnowledgeID:    "doc-A",
			KnowledgeTitle: "Sugarcane Report A",
			Content:        "宿根矮化病（RSD）采用 50℃ 温汤浸种 2 小时脱毒，防效达 95%。",
			Score:          0.84,
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 6}},
		},
		{
			ID:             "docB-p1",
			KnowledgeID:    "doc-B",
			KnowledgeTitle: "2025 广西甘蔗主推品种公报",
			Content:        "2025 年桂糖42号（GT42）推广面积占比达 62%，抗倒伏能力优于 ROC22。",
			Score:          0.83,
			Metadata:       map[string]string{"version_year": "2025", "version_status": "active"},
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 1}},
		},
	}

	// Top-3 selection with maxPerPage=1 must pick at most 1 chunk from doc-A#p2
	// and promote p6-c1 and docB-p1 into Top-3!
	selectedIdx := SelectDPPDiverse(ctx, candidates, 3, 1)
	require.Len(t, selectedIdx, 3)

	page2Count := 0
	seenDocs := make(map[string]bool)
	for _, idx := range selectedIdx {
		r := candidates[idx]
		seenDocs[r.KnowledgeID] = true
		if resultPageKey(r) == "doc-A#p2" {
			page2Count++
		}
	}
	require.Equal(t, 1, page2Count, "DPP diversity with maxPerPage=1 must prevent doc-A#p2 from dominating Top-3")
	require.True(t, seenDocs["doc-A"] && seenDocs["doc-B"], "DPP diversity must cover both doc-A and doc-B in Top-3")
}

func TestEvidenceGateAndAnswerVerifyEndToEndPipelineAndSSE(t *testing.T) {
	ctx := context.Background()

	t.Run("EvidenceGate abstains before LLM call when out-of-scope or no evidence, clears citations, and emits SSE verification", func(t *testing.T) {
		em := NewEventManager()
		chatModel := &m3CountingChatModel{reply: "Should never be called"}
		modelSvc := &m3StubModelService{chatModel: chatModel}

		NewPluginEvidenceGate(em)
		NewPluginChatCompletion(em, modelSvc)
		NewPluginChatCompletionStream(em, modelSvc)
		NewPluginAnswerVerify(em)

		bus := &syncEventBus{}
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-gate-abstain",
				Query:     "2024 年云南咖啡与蓝莓种植面积是多少？",
			},
			PipelineState: types.PipelineState{
				SearchResult: []*types.SearchResult{
					{ID: "sc-1", KnowledgeID: "doc-sc", Content: "广西甘蔗品种 ROC22 平均蔗糖分为 14.8%。"},
				},
				MergeResult: []*types.SearchResult{
					{ID: "sc-1", KnowledgeID: "doc-sc", Content: "广西甘蔗品种 ROC22 平均蔗糖分为 14.8%。"},
				},
			},
			PipelineContext: types.PipelineContext{
				EventBus: bus,
			},
		}

		// Run EVIDENCE_GATE -> CHAT_COMPLETION_STREAM -> ANSWER_VERIFY
		for _, stage := range []types.EventType{types.EVIDENCE_GATE, types.CHAT_COMPLETION_STREAM, types.ANSWER_VERIFY} {
			require.Nil(t, em.Trigger(ctx, stage, cm))
		}

		require.True(t, cm.VerificationAbstained)
		require.Nil(t, cm.MergeResult, "MergeResult must be cleared on abstention")
		require.Nil(t, cm.SearchResult, "SearchResult must be cleared on abstention")
		require.Equal(t, 0, chatModel.chatCalls, "LLM Chat must not be called on EvidenceGate abstention")
		require.Equal(t, 0, chatModel.streamCalls, "LLM ChatStream must not be called on EvidenceGate abstention")
		require.NotNil(t, cm.ChatResponse)
		require.Contains(t, cm.ChatResponse.Content, "0")

		vr, ok := cm.VerificationResult.(*verifier.VerificationResult)
		require.True(t, ok)
		require.Equal(t, verifier.StatusAbstained, vr.Status)
		require.True(t, vr.CitationsCleared)
		require.Empty(t, vr.VerifiedCitations)

		// Verify EventVerification was emitted on EventBus
		bus.mu.Lock()
		defer bus.mu.Unlock()
		var verifyEvents []event.VerificationData
		for _, evt := range bus.events {
			if evt.Type == types.EventType(event.EventVerification) {
				verifyEvents = append(verifyEvents, evt.Data.(event.VerificationData))
			}
		}
		require.Len(t, verifyEvents, 1)
		require.True(t, verifyEvents[0].Abstained)
		require.True(t, verifyEvents[0].CitationsCleared)
	})

	t.Run("AnswerVerify flags numeric tampering in streaming pipeline and emits unsupported SSE verification", func(t *testing.T) {
		em := NewEventManager()
		// Model hallucinates 18.6% instead of 14.8%
		chatModel := &m3CountingChatModel{
			reply: "2024 年广西甘蔗区试中，新台糖22号（ROC22）平均蔗糖分为 18.6% [S1]。",
		}
		modelSvc := &m3StubModelService{chatModel: chatModel}

		NewPluginEvidenceGate(em)
		NewPluginChatCompletionStream(em, modelSvc)
		NewPluginAnswerVerify(em)

		bus := &syncEventBus{}
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-stream-tamper",
				Query:     "2024 年广西甘蔗区试 ROC22 平均蔗糖分是多少？",
			},
			PipelineState: types.PipelineState{
				MergeResult: []*types.SearchResult{
					{
						ID:             "sc-1",
						KnowledgeID:    "doc-sc",
						KnowledgeTitle: "2024 广西甘蔗区试报告",
						Content:        "2024 年广西甘蔗区试中，新台糖22号（ROC22）平均蔗糖分为 14.8%，平均单产 6.5 吨/亩。",
					},
				},
			},
			PipelineContext: types.PipelineContext{
				EventBus: bus,
			},
		}

		for _, stage := range []types.EventType{types.EVIDENCE_GATE, types.CHAT_COMPLETION_STREAM, types.ANSWER_VERIFY} {
			require.Nil(t, em.Trigger(ctx, stage, cm))
		}

		require.Equal(t, 1, chatModel.streamCalls)
		vr, ok := cm.VerificationResult.(*verifier.VerificationResult)
		require.True(t, ok)
		require.Equal(t, verifier.StatusUnsupported, vr.Status)
		require.NotEmpty(t, vr.Conflicts)
		require.Equal(t, verifier.ConflictNumericMismatch, vr.Conflicts[0].Type)

		bus.mu.Lock()
		defer bus.mu.Unlock()
		var verifyEvents []event.VerificationData
		for _, evt := range bus.events {
			if evt.Type == types.EventType(event.EventVerification) {
				verifyEvents = append(verifyEvents, evt.Data.(event.VerificationData))
			}
		}
		require.Len(t, verifyEvents, 1)
		emittedRes, ok := verifyEvents[0].Result.(*verifier.VerificationResult)
		require.True(t, ok)
		require.Equal(t, verifier.StatusUnsupported, emittedRes.Status)
	})

	t.Run("AnswerVerify passes supported answer and respects LettuceDetect HTTP hook and AgriStats short-circuit", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"spans":[]}`))
		}))
		defer srv.Close()

		em := NewEventManager()
		chatModel := &m3CountingChatModel{
			reply: "2024 年广西甘蔗区试中，新台糖22号（ROC22）平均蔗糖分为 14.8% [S1]。",
		}
		modelSvc := &m3StubModelService{chatModel: chatModel}

		NewPluginEvidenceGate(em)
		NewPluginChatCompletion(em, modelSvc)
		NewPluginAnswerVerify(em).WithLettuceClient(verifier.NewLettuceDetectClient(verifier.LettuceDetectConfig{
			Endpoint: srv.URL,
		}))

		bus := &syncEventBus{}
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-sync-supported",
				Query:     "2024 年广西甘蔗区试 ROC22 平均蔗糖分是多少？",
			},
			PipelineState: types.PipelineState{
				MergeResult: []*types.SearchResult{
					{
						ID:             "sc-1",
						KnowledgeID:    "doc-sc",
						KnowledgeTitle: "2024 广西甘蔗区试报告",
						Content:        "2024 年广西甘蔗区试中，新台糖22号（ROC22）平均蔗糖分为 14.8%，平均单产 6.5 吨/亩。",
					},
				},
			},
			PipelineContext: types.PipelineContext{
				EventBus: bus,
			},
		}

		for _, stage := range []types.EventType{types.EVIDENCE_GATE, types.CHAT_COMPLETION, types.ANSWER_VERIFY} {
			require.Nil(t, em.Trigger(ctx, stage, cm))
		}

		vr, ok := cm.VerificationResult.(*verifier.VerificationResult)
		require.True(t, ok)
		require.Equal(t, verifier.StatusSupported, vr.Status)
		require.True(t, vr.LettuceDetectUsed)
		require.Contains(t, vr.VerifiedCitations, "S1")

		// Verify AgriStatsResult deterministic short-circuit is respected without overwriting
		cmAgri := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-agri-preserve",
				Query:     "2023 年广西甘蔗产量",
			},
			PipelineState: types.PipelineState{
				AgriStatsResult: &agristats.AgriStatsResult{
					Matched:         true,
					SummaryMarkdown: "2023 年广西甘蔗产量为 7200 万吨。",
				},
			},
		}
		for _, stage := range []types.EventType{types.EVIDENCE_GATE, types.CHAT_COMPLETION, types.ANSWER_VERIFY} {
			require.Nil(t, em.Trigger(ctx, stage, cmAgri))
		}
		require.NotNil(t, cmAgri.ChatResponse)
		require.True(t, strings.Contains(cmAgri.ChatResponse.Content, "7200 万吨"))
		require.Nil(t, cmAgri.VerificationResult, "AgriStats deterministic short-circuit must not be overwritten by unstructured AnswerVerify")
	})

	t.Run("Streaming modelcontext <ref id=chunk://1/> expands to <kb/>, runs LettuceDetect BEFORE Done:true, handles EOF close, and populates AgriStats ChatResponse", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"spans":[]}`))
		}))
		defer srv.Close()

		// Isolated second EventManager with no LettuceClient must NOT clobber the first EventManager's verifier!
		emOther := NewEventManager()
		NewPluginAnswerVerify(emOther)

		em := NewEventManager()
		chunkUUID := "9f8e7d6c-5b4a-4321-8edc-ba9876543210"
		kbUUID := "aaaaaaaa-1999-4444-8888-209900112233"
		chatModel := &m3CountingChatModel{
			reply:            `2024 年广西甘蔗区试中，桂糖42号平均蔗糖分为 14.9% <ref id="chunk://1"/>。`,
			omitDoneSentinel: true,
		}
		modelSvc := &m3StubModelService{chatModel: chatModel}

		NewPluginEvidenceGate(em)
		NewPluginChatCompletionStream(em, modelSvc)
		NewPluginAnswerVerify(em).WithLettuceClient(verifier.NewLettuceDetectClient(verifier.LettuceDetectConfig{
			Endpoint: srv.URL,
		}))
		// Registering another verifier afterwards must not overwrite em's verifier.
		NewPluginAnswerVerify(emOther)

		bus := &syncEventBus{}
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-stream-ref-eof",
				Query:     "2024 年广西甘蔗区试桂糖42号平均蔗糖分是多少？",
			},
			PipelineState: types.PipelineState{
				MergeResult: []*types.SearchResult{
					{
						ID:              chunkUUID,
						KnowledgeID:     "doc-gt42",
						KnowledgeBaseID: kbUUID,
						KnowledgeTitle:  "Smith et al. (2024) Sugarcane Trial Bulletin.pdf",
						Content:         "2024 年广西甘蔗区试中，桂糖42号平均蔗糖分为 14.9%，公顷单产达 108.4 t/ha。",
					},
				},
			},
			PipelineContext: types.PipelineContext{
				EventBus: bus,
			},
		}

		for _, stage := range []types.EventType{types.EVIDENCE_GATE, types.CHAT_COMPLETION_STREAM, types.ANSWER_VERIFY} {
			require.Nil(t, em.Trigger(ctx, stage, cm))
		}

		require.NotNil(t, cm.ChatResponse)
		require.Contains(t, cm.ChatResponse.Content, `<kb `)
		require.Contains(t, cm.ChatResponse.Content, chunkUUID)

		vr, ok := cm.VerificationResult.(*verifier.VerificationResult)
		require.True(t, ok)
		require.Equal(t, verifier.StatusSupported, vr.Status, "unexpected conflicts: %+v", vr.Conflicts)
		require.True(t, vr.LettuceDetectUsed, "LettuceDetect must run on stream verifier bound via EventManager")
		require.Equal(t, []string{"S1"}, vr.VerifiedCitations)

		// Verify EventVerification arrived strictly BEFORE EventAgentFinalAnswer{Done: true} on EOF close
		bus.mu.Lock()
		verifyIdx, doneIdx := -1, -1
		for i, evt := range bus.events {
			if evt.Type == types.EventType(event.EventVerification) && verifyIdx == -1 {
				verifyIdx = i
			}
			if evt.Type == types.EventType(event.EventAgentFinalAnswer) {
				if d, ok := evt.Data.(event.AgentFinalAnswerData); ok && d.Done {
					doneIdx = i
				}
			}
		}
		bus.mu.Unlock()
		require.GreaterOrEqual(t, verifyIdx, 0, "EventVerification must be emitted")
		require.GreaterOrEqual(t, doneIdx, 0, "EventAgentFinalAnswer{Done: true} must be emitted on EOF close")
		require.Less(t, verifyIdx, doneIdx, "EventVerification (including LettuceDetect) must precede Done:true")

		// Verify streaming AgriStatsResult short-circuit populates ChatResponse
		busAgri := &syncEventBus{}
		cmStreamAgri := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SessionID: "sess-stream-agri",
				Query:     "2023 年广西甘蔗产量",
			},
			PipelineState: types.PipelineState{
				AgriStatsResult: &agristats.AgriStatsResult{
					Matched:         true,
					SummaryMarkdown: "2023 年广西甘蔗产量为 7200 万吨。",
				},
			},
			PipelineContext: types.PipelineContext{
				EventBus: busAgri,
			},
		}
		require.Nil(t, em.Trigger(ctx, types.CHAT_COMPLETION_STREAM, cmStreamAgri))
		require.NotNil(t, cmStreamAgri.ChatResponse)
		require.Equal(t, "2023 年广西甘蔗产量为 7200 万吨。", cmStreamAgri.ChatResponse.Content)
	})
}

func TestEvidenceGateAuditModeAllowsLiveVisionEvidenceAndBlocksNonAudit(t *testing.T) {
	ctx := context.Background()
	em := NewEventManager()
	NewPluginEvidenceGate(em)

	visionEvidence := []*types.SearchResult{
		{
			ID:             "vision:doc-scan-1:p1",
			KnowledgeID:    "doc-scan-1",
			KnowledgeTitle: "湿法制备甘蔗渣生物炭吸附亚甲基蓝性能研究_马千慧.pdf",
			Content:        "题目：湿法制备甘蔗渣生物炭吸附亚甲基蓝性能研究；作者：马千慧、徐嘉、王向辉。",
			Metadata: map[string]string{
				"source":     "vlm_inspector",
				"parse_risk": "true",
			},
		},
	}

	// 1. AuditMode=true with live vlm_inspector vision evidence MUST bypass lexical gate
	//    even when the user's audit instruction contains meta-words/UUIDs not printed on the scanned page.
	cmAudit := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:     "请调用 read_vision_page 检查文档 c8641ce2-7134-4e7d-a08f-1d176a9ae9e3 第1页的标题与全部作者",
			AuditMode: true,
		},
		PipelineState: types.PipelineState{
			MergeResult: visionEvidence,
		},
	}
	require.Nil(t, em.Trigger(ctx, types.EVIDENCE_GATE, cmAudit))
	require.False(t, cmAudit.VerificationAbstained, "AuditMode with live vlm_inspector evidence must not abstain")
	require.NotNil(t, cmAudit.EvidenceRegistry)

	// 2. Non-audit mode (AuditMode=false) MUST STILL abstain on out-of-scope meta/UUID query.
	cmNormal := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:     "请调用 read_vision_page 检查文档 c8641ce2-7134-4e7d-a08f-1d176a9ae9e3 第1页的咖啡与蓝莓数据",
			AuditMode: false,
		},
		PipelineState: types.PipelineState{
			MergeResult: visionEvidence,
		},
	}
	require.Nil(t, em.Trigger(ctx, types.EVIDENCE_GATE, cmNormal))
	require.True(t, cmNormal.VerificationAbstained, "Non-audit mode must remain strictly gated")
}

func TestCrossCropBalancedRerankPreservesBothBridgedKBs(t *testing.T) {
	ctx := context.Background()
	decision := &router.RouteDecision{
		Mode:          router.RouteModeCrossCropBridge,
		SelectedKBIDs: []string{"kb-sugarcane", "kb-maize"},
	}

	// Simulate a larger sugarcane KB whose 10 chunks all outscore maize chunks in rerank,
	// plus 2 maize chunks that even fell below the rerank score cutoff and only exist in SearchResult.
	boosted := make([]*types.SearchResult, 0, 10)
	for i := 0; i < 10; i++ {
		boosted = append(boosted, &types.SearchResult{
			ID:              "sc-chunk-" + string(rune('a'+i)),
			KnowledgeID:     "doc-sc-" + string(rune('a'+i)),
			KnowledgeBaseID: "kb-sugarcane",
			Content:         "Sugarcane leaf blight QTL qSLB-1 explains 16.4% phenotypic variation.",
			Score:           0.95 - float64(i)*0.02,
		})
	}
	allSearch := append([]*types.SearchResult{}, boosted...)
	allSearch = append(allSearch,
		&types.SearchResult{
			ID:              "mz-chunk-1",
			KnowledgeID:     "doc-mz-1",
			KnowledgeBaseID: "kb-maize",
			Content:         "Maize grain carotenoid biosynthesis involves 11 genes explaining 70.3%-90.9% variance.",
			Score:           0.55,
		},
		&types.SearchResult{
			ID:              "mz-chunk-quarantined",
			KnowledgeID:     "doc-mz-bad",
			KnowledgeBaseID: "kb-maize",
			Content:         "Corrupted scan page",
			Score:           0.99,
			Metadata:        map[string]string{"parse_risk": "true"},
		},
	)

	selected := selectCrossCropBalancedResults(ctx, boosted, allSearch, decision, 6, DefaultMaxSamePageInTopK)
	require.Len(t, selected, 6)

	var scCount, mzCount int
	for _, r := range selected {
		require.NotEqual(t, "mz-chunk-quarantined", r.ID, "backfill must never re-introduce ParseRisk chunks")
		if r.KnowledgeBaseID == "kb-sugarcane" {
			scCount++
		}
		if r.KnowledgeBaseID == "kb-maize" {
			mzCount++
		}
	}
	require.GreaterOrEqual(t, scCount, 1)
	require.GreaterOrEqual(t, mzCount, 1, "bridged maize KB must retain guaranteed Top-K representation")
}
