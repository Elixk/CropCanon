package service

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestHybridStrongKeywords(t *testing.T) {
	const query = "harvest recovery irrigated yield planting"
	const body = "Irrigated plots: harvest and planting dates, yield and sugar recovery."
	for _, tc := range []struct {
		name, query, body string
		want              bool
	}{
		{"unordered full words", query, body, true},
		{"partial", query, "Irrigated plots: harvesting and planting dates, yield and sugar recovery.", false},
		{"missing", query, "Harvest yield and planting for irrigated fields.", false},
		{"short query", "harvest recovery yield planting", body, false},
		{"repeated", "harvest harvest recovery yield planting", body, false},
		{"numeric qualifier", query + " 2025", body, false},
		{"identifier qualifier", query + " ROC22", body, false},
		{"mixed qualifier", "广西 " + query, body, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vectors []*types.IndexWithScore
			for i := 0; i < 100; i++ {
				vectors = append(vectors, &types.IndexWithScore{ChunkID: fmt.Sprint(i), Score: .9 - float64(i)/1000})
			}
			h := &types.IndexWithScore{ChunkID: "k", SourceID: "k", Content: tc.body, Score: 10, MatchType: types.MatchTypeKeywords}
			got := fuseQueryCandidates(context.Background(), tc.query, [][]*types.IndexWithScore{vectors}, [][]*types.IndexWithScore{{h}}, nil)
			require.Equal(t, tc.want, got[0].ChunkID == "k")
			require.Zero(t, h.VectorScore)
			require.Equal(t, types.MatchTypeKeywords, h.MatchType)
			require.Len(t, got, 101)
		})
	}
	for _, tc := range []struct {
		source       string
		score, other float64
		cfg          *types.RetrievalConfig
	}{
		{"k-q1", 10, 1, nil}, {"k", 10, 11, nil}, {"k", 10, 10, nil}, {"k", .1, 0, nil},
		{"k", math.Inf(1), 1, nil}, {"k", 10, 1, &types.RetrievalConfig{RRFVectorWeight: .8, RRFKeywordWeight: .2}},
	} {
		kw := &types.IndexWithScore{ChunkID: "k", SourceID: tc.source, Content: body, Score: tc.score}
		v := &types.IndexWithScore{ChunkID: "v", Score: .8}
		got := fuseQueryCandidates(context.Background(), query, [][]*types.IndexWithScore{{v}}, [][]*types.IndexWithScore{{kw, {ChunkID: "other", Score: tc.other}}}, tc.cfg)
		require.Equal(t, "v", got[0].ChunkID)
	}
}

func TestHybridStrongKeywordsAcrossLists(t *testing.T) {
	const query = "harvest recovery irrigated yield planting"
	leader := func(id string) *types.IndexWithScore {
		return &types.IndexWithScore{ChunkID: id, SourceID: id, Content: "Irrigated harvest and planting: yield, recovery.", Score: 12}
	}
	for _, reverse := range []bool{false, true} {
		a, b := leader("a"), leader("b")
		if reverse {
			a, b = b, a
		}
		lists := [][]*types.IndexWithScore{{a}, {b}}
		id, _ := fullKeywordLeader(query, lists)
		require.Equal(t, "a", id)
		literal := leader("z")
		literal.Content = query
		lists = append(lists, []*types.IndexWithScore{literal})
		v := &types.IndexWithScore{ChunkID: "vector", Score: .93}
		got := fuseQueryCandidates(context.Background(), query, [][]*types.IndexWithScore{{v}}, lists, nil)
		require.Equal(t, "z", got[0].ChunkID)
		require.Equal(t, "vector", got[1].ChunkID)
		require.Equal(t, 4, len(got))
	}
}

func TestHybridPhraseSurvivesCandidateCut(t *testing.T) {
	const query = "Family BLUEs did not differ according to cross type"
	var vectors []*types.IndexWithScore
	for i := 0; i < 100; i++ {
		vectors = append(vectors, &types.IndexWithScore{ChunkID: fmt.Sprint(i), Score: 0.9 - float64(i)/1000})
	}
	keyword := &types.IndexWithScore{
		ChunkID: "paper", SourceID: "paper", MatchType: types.MatchTypeKeywords,
		Content: "Data. Family BLUEs did not differ according\n to cross type. Further results.", Score: 18,
	}
	got := fuseQueryCandidates(context.Background(), query, [][]*types.IndexWithScore{vectors},
		[][]*types.IndexWithScore{{keyword}}, nil)
	require.Len(t, got, len(vectors)+1)
	require.Equal(t, "paper", got[0].ChunkID)
	require.Equal(t, types.MatchTypeKeywords, got[0].MatchType)
	require.Zero(t, got[0].VectorScore)
	require.Equal(t, "0", got[1].ChunkID)
	require.InDelta(t, 0.7, got[1].Score, 1e-9)
}

func TestHybridPhraseRunnerUpWithinLeadingDocument(t *testing.T) {
	const q = "carbohydrate preservation inhibitor generation fermentable sugar recovery"
	first := &types.IndexWithScore{ChunkID: "a", KnowledgeBaseID: "kb", KnowledgeID: "paper", Score: 10}
	second := &types.IndexWithScore{ChunkID: "b", KnowledgeBaseID: "kb", KnowledgeID: "paper", Score: 9.734, Content: q}
	list := [][]*types.IndexWithScore{{second, first}}
	id, score := literalKeywordLeader(q, list)
	require.Equal(t, "b", id)
	require.InDelta(t, 0.9734, score, 1e-9)
	first.Content = q
	id, _ = literalKeywordLeader(q, list)
	require.Equal(t, "a", id)
	first.Content = ""
	for _, rank := range []float64{9.9, 10} {
		id, _ = literalKeywordLeader(q, [][]*types.IndexWithScore{{second, first, {ChunkID: "c", Score: rank}}})
		require.Empty(t, id)
	}
	first.KnowledgeID = "other"
	id, _ = literalKeywordLeader(q, list)
	require.Empty(t, id)
	first.KnowledgeID, first.KnowledgeBaseID = "paper", "other"
	id, _ = literalKeywordLeader(q, list)
	require.Empty(t, id)
}

func TestHybridPhraseOnlyPromotesLiteralBodyText(t *testing.T) {
	const query = "sugar content after harvest"
	for _, tc := range []struct {
		query, content, source string
		match                  bool
	}{
		{query, "Sugar CONTENT after harvest.", "k", true},
		{query, "sugar content after harvesting", "k", false},
		{query, "sugar content measured after harvest", "k", false},
		{query, query, "k-q1", false},
		{"sugar content", "sugar content", "k", false},
		{"甘蔗品种田间试验结果", "研究甘蔗品种田间试验结果。", "k", true},
	} {
		v := &types.IndexWithScore{ChunkID: "v", Score: 0.8}
		k := &types.IndexWithScore{ChunkID: "k", SourceID: tc.source, Content: tc.content, Score: 12}
		got := fuseQueryCandidates(context.Background(), tc.query, [][]*types.IndexWithScore{{v}}, [][]*types.IndexWithScore{{k}}, nil)
		require.Equal(t, tc.match, got[0].ChunkID == "k", tc.content)
		if !tc.match {
			require.InDelta(t, 0.3, k.Score, 1e-9)
		}
	}
}

func TestHybridPhraseTruncatedPassage(t *testing.T) {
	const passage = "irrigation measurements were collected in the same field over three growing seasons during "
	require.True(t, containsSearchPhrase(passage+"harvesting", passage+"har"))
	require.False(t, containsSearchPhrase(passage+"20260", passage+"2026"))
	require.False(t, containsSearchPhrase(passage+"roc222", passage+"roc22"))
	require.False(t, containsSearchPhrase("pre"+passage+"harvesting", passage+"har"))
	require.False(t, containsSearchPhrase("sugar content after harvesting", "sugar content after harvest"))
}

func TestHybridPhraseVerifiedPage(t *testing.T) {
	const q = "repeated text in a book"
	hits := []*types.IndexWithScore{
		{ChunkID: "first", KnowledgeID: "book", Score: 1},
		{ChunkID: "other", KnowledgeID: "another", Score: 0.8},
		{ChunkID: "verified", KnowledgeID: "book", Score: 0.5},
	}
	loc := types.SourceLocators{{Page: 12, Mapping: "exact", Quote: q}}
	chunks := []*types.Chunk{
		{ID: "other", KnowledgeID: "another", IsEnabled: true, SourceLocators: loc},
		{ID: "verified", KnowledgeID: "book", IsEnabled: true, SourceLocators: loc},
	}
	preferVerifiedOccurrence(hits, chunks, q)
	require.Equal(t, "verified", hits[0].ChunkID)
	require.Equal(t, 1.0, hits[0].Score)
	require.Equal(t, "other", hits[1].ChunkID)
	require.Equal(t, 0.5, hits[2].Score)
}

func TestHybridPhraseRespectsScopeAndRankingPolicy(t *testing.T) {
	const phrase = "post harvest sugar accumulation"
	one := &types.IndexWithScore{ChunkID: "a", Content: phrase, Score: 12}
	two := &types.IndexWithScore{ChunkID: "b", Content: phrase, Score: 100}
	for _, lists := range [][][]*types.IndexWithScore{{{one}, {two}}, {{two}, {one}}} {
		id, score := literalKeywordLeader(phrase, lists)
		require.Equal(t, "a", id)
		require.Equal(t, 1.0, score)
	}
	id, _ := literalKeywordLeader(phrase, [][]*types.IndexWithScore{{one, {ChunkID: "other", Score: 20}}})
	require.Empty(t, id, "a weaker lexical hit must not bypass the leading result")
	vec := &types.IndexWithScore{ChunkID: "v", Content: phrase, Score: 0.84}
	got := fuseQueryCandidates(context.Background(), phrase, [][]*types.IndexWithScore{{vec}}, nil, nil)
	require.Equal(t, 0.84, got[0].Score)
	got = fuseQueryCandidates(context.Background(), phrase, [][]*types.IndexWithScore{{vec}}, [][]*types.IndexWithScore{{one}},
		&types.RetrievalConfig{RRFVectorWeight: 0.9, RRFKeywordWeight: 0.1})
	require.Equal(t, "v", got[0].ChunkID)
	require.InDelta(t, 0.1, got[1].Score, 1e-9)
}
