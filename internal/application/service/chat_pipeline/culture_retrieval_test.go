package chatpipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const cultureQuery = "甘蔗组织培养中，体细胞胚胎发生与愈伤组织诱导有什么关系？请依据书籍或论文列出证据和页码。"

type cultureKB struct {
	recordingSearchKnowledgeBaseService
	original, supplement []*types.SearchResult
	fail                 bool
}

func (s *cultureKB) HybridSearch(_ context.Context, _ string, p types.SearchParams) ([]*types.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.params = append(s.params, p)
	if len(s.params) == 1 {
		return s.original, nil
	}
	if s.fail {
		return nil, errors.New("unavailable")
	}
	return s.supplement, nil
}

func cultureDoc(id, text string) *types.SearchResult {
	return &types.SearchResult{ID: id, KnowledgeID: id, KnowledgeBaseID: "kb-1", KnowledgeTitle: "Sugarcane", Content: text, Score: .6}
}

func cultureRequest(q string) *types.ChatManage {
	cm := rerankChatManage(0)
	cm.Query = q
	cm.RewriteQuery = q
	cm.SearchResult = nil
	cm.SearchTargets = types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"}}
	cm.EmbeddingTopK = 10
	cm.EventBus = &syncEventBus{}
	return cm
}

func TestCultureScopedSupplement(t *testing.T) {
	cm := cultureRequest(cultureQuery)
	cm.SearchTargets[0].Type = types.SearchTargetTypeKnowledge
	cm.SearchTargets[0].KnowledgeIDs = []string{"a", "b"}
	cm.SearchTargets[0].ScopeTagIDs = []string{"allowed"}
	cm.ExcludeKnowledgeIDs = []string{"excluded"}
	cm.ExcludeTagIDs = []string{"private"}
	a := cultureDoc("a", "Tissue culture and somatic embryogenesis")
	b := cultureDoc("b", "callus induction")
	risk := cultureDoc("risk", "callus induction")
	risk.Metadata = map[string]string{"parse_risk": "true"}
	kb := &cultureKB{original: []*types.SearchResult{a}, supplement: []*types.SearchResult{risk, b, b, cultureDoc("other", "plant growth")}}
	p := &PluginSearch{knowledgeBaseService: kb}
	got, err := p.searchByTargets(context.Background(), cm)
	require.NoError(t, err)
	require.Equal(t, []*types.SearchResult{a, b}, got)
	require.Len(t, kb.params, 2)
	require.Equal(t, "sugarcane callus induction", kb.params[1].QueryText)
	require.Equal(t, cm.SearchTargets[0].ScopeTagIDs, kb.params[1].ScopeTagIDs)
	require.Equal(t, cm.SearchTargets[0].KnowledgeIDs, kb.params[1].KnowledgeIDs)
	require.Equal(t, cm.ExcludeKnowledgeIDs, kb.params[1].ExcludeKnowledgeIDs)
	require.Equal(t, cm.ExcludeTagIDs, kb.params[1].ExcludeTagIDs)
	kb.params[1].QueryText = cultureQuery
	require.Equal(t, kb.params[0], kb.params[1])
	require.Equal(t, cultureQuery, cm.RewriteQuery)
	kb.params = nil
	kb.fail = true
	got, err = p.searchByTargets(context.Background(), cm)
	require.NoError(t, err)
	require.Equal(t, []*types.SearchResult{a}, got)
	for _, q := range []string{"水稻组织培养与愈伤组织诱导", "甘蔗产量是多少", "甘蔗组织培养"} {
		require.Empty(t, cultureTerms(cultureRequest(q)))
	}
	cm.AuditMode = true
	require.Empty(t, cultureTerms(cm))
}

func TestCulturePreserveTopK(t *testing.T) {
	terms := cultureTerms(cultureRequest(cultureQuery))
	require.Len(t, terms, 3)
	a := cultureDoc("a", "Tissue culture")
	b := cultureDoc("b", "Somatic embryogenesis")
	c := cultureDoc("c", "Somatic embryogenesis")
	d := cultureDoc("d", "callus induction")
	other := cultureDoc("rice", "rice callus induction")
	other.KnowledgeTitle = "Rice"
	picks := []*types.SearchResult{a, b, c}
	preserveCultureEvidence(terms, picks, []*types.SearchResult{other, d})
	require.Equal(t, []*types.SearchResult{a, b, d}, picks)
	for _, h := range []*types.SearchResult{a, b, c, d} {
		h.KnowledgeID = "same"
		h.Metadata = map[string]string{"page": "4"}
	}
	c.KnowledgeID = "other"
	picks = []*types.SearchResult{a, b, c}
	b.Content = "Tissue culture"
	preserveCultureEvidence(terms, picks, []*types.SearchResult{d})
	require.Equal(t, []*types.SearchResult{a, d, c}, picks)
}

func runCultureReplay(t *testing.T, cm *types.ChatManage, kb *cultureKB, scores []float64, answer string) *m3CountingChatModel {
	t.Helper()
	chat := &m3CountingChatModel{reply: answer}
	svc := &m3StubModelService{chatModel: chat, reranker: &fixedReranker{scores: scores}}
	em := NewEventManager()
	em.Register(&PluginSearchParallel{searchPlugin: &PluginSearch{knowledgeBaseService: kb}})
	NewPluginRerank(em, svc, kb)
	NewPluginMerge(em, nil, nil)
	NewPluginFilterTopK(em)
	NewPluginEvidenceGate(em)
	NewPluginIntoChatMessage(em, nil, nil)
	NewPluginChatCompletionStream(em, svc)
	NewPluginAnswerVerify(em)
	for _, stage := range []types.EventType{types.CHUNK_SEARCH_PARALLEL, types.CHUNK_RERANK, types.CHUNK_MERGE, types.FILTER_TOP_K, types.INTO_CHAT_MESSAGE, types.EVIDENCE_GATE, types.CHAT_COMPLETION_STREAM, types.ANSWER_VERIFY} {
		require.Nil(t, em.Trigger(context.Background(), stage, cm), "stage %v", stage)
	}
	return chat
}

func TestCultureShortQuestionKeepsSpecificEvidence(t *testing.T) {
	const q = "甘蔗组织培养中，愈伤组织诱导与体细胞胚胎发生有什么关系？"
	cm := cultureRequest(q)
	cm.SummaryConfig.ContextTemplate = "{{query}} {{contexts}}"
	kb := &cultureKB{
		original: []*types.SearchResult{
			cultureDoc("a", "Sugarcane tissue culture and callus growth."),
			cultureDoc("b", "Sugarcane somatic embryogenesis."),
			cultureDoc("c", "Regeneration from sugarcane roots."),
			cultureDoc("d", "Culture media and nutrients."),
			cultureDoc("e", "Shoot growth in sugarcane."),
		},
		supplement: []*types.SearchResult{cultureDoc("f", "Sugarcane callus induction.")},
	}
	chat := runCultureReplay(t, cm, kb, []float64{.99, .97, .96, .94, .93, .2}, "Sugarcane tissue culture [S1].")
	require.Len(t, kb.params, 2)
	require.Equal(t, "sugarcane callus induction", kb.params[1].QueryText)
	require.Equal(t, q, cm.RewriteQuery)
	require.False(t, cm.VerificationAbstained)
	require.Equal(t, 1, chat.streamCalls)
	require.Len(t, cm.MergeResult, 5)
	require.Contains(t, cm.UserContent, "somatic embryogenesis")
	require.Contains(t, cm.UserContent, "callus induction")
}

func TestCultureMissingProcessesSearchedSeparately(t *testing.T) {
	cm := cultureRequest("甘蔗组织培养中，愈伤组织诱导与体细胞胚胎发生有什么关系？")
	kb := &cultureKB{
		original: []*types.SearchResult{cultureDoc("a", "Sugarcane tissue culture and callus growth.")},
		supplement: []*types.SearchResult{
			cultureDoc("b", "Sugarcane somatic embryogenesis."),
			cultureDoc("c", "Sugarcane callus induction."),
		},
	}
	p := &PluginSearch{knowledgeBaseService: kb}
	hits, err := p.searchByTargets(context.Background(), cm)
	require.NoError(t, err)
	require.Len(t, kb.params, 3)
	require.Equal(t, "sugarcane somatic embryogenesis", kb.params[1].QueryText)
	require.Equal(t, "sugarcane callus induction", kb.params[2].QueryText)
	require.Len(t, hits, 3)
	require.Empty(t, missingCultureTerms(cultureTerms(cm), hits))
}

func TestCulturePipeline(t *testing.T) {
	for _, threshold := range []float64{0, .4} {
		cm := cultureRequest(cultureQuery)
		cm.RerankThreshold = threshold
		cm.RerankTopK = 2
		kb := &cultureKB{original: []*types.SearchResult{
			cultureDoc("a", "Sugarcane tissue culture and somatic embryogenesis."),
			cultureDoc("b", "Research on somatic embryogenesis in multiple cultivars."),
			cultureDoc("c", "Sugarcane callus induction.")}}
		chat := runCultureReplay(t, cm, kb, []float64{.98, .9, .2}, "Sugarcane tissue culture and somatic embryogenesis [S1].")
		require.Len(t, kb.params, 1)
		require.Equal(t, threshold > 0, cm.VerificationAbstained)
		if threshold > 0 {
			require.Zero(t, chat.streamCalls)
			require.Empty(t, cm.MergeResult)
		} else {
			require.Equal(t, 1, chat.streamCalls)
			require.Len(t, cm.MergeResult, 2)
			require.Empty(t, missingCultureTerms(cultureTerms(cm), cm.MergeResult))
			require.Equal(t, verifier.StatusSupported, cm.VerificationResult.(*verifier.VerificationResult).Status)
		}
	}
}

func TestCultureSupplementCitationBinding(t *testing.T) {
	for _, tc := range []struct {
		cite      string
		supported bool
	}{{"S2", true}, {"S1", false}, {"S99", false}} {
		t.Run(tc.cite, func(t *testing.T) {
			cm := cultureRequest(cultureQuery)
			kb := &cultureKB{
				original:   []*types.SearchResult{cultureDoc("a", "The sugarcane tissue culture chapter discusses somatic embryogenesis.")},
				supplement: []*types.SearchResult{cultureDoc("b", "A second chapter reviews sugarcane callus induction.")},
			}
			chat := runCultureReplay(t, cm, kb, []float64{.98, .81}, "文献提到“sugarcane callus induction” ["+tc.cite+"]。")
			require.Len(t, kb.params, 2)
			require.Equal(t, 1, chat.streamCalls)
			v := cm.VerificationResult.(*verifier.VerificationResult)
			if tc.supported {
				require.Equal(t, verifier.StatusSupported, v.Status)
				require.Equal(t, []string{"S2"}, v.VerifiedCitations)
			} else {
				require.Equal(t, verifier.StatusUnsupported, v.Status)
				require.NotEmpty(t, v.Conflicts)
				require.Empty(t, v.VerifiedCitations)
			}
		})
	}
}
