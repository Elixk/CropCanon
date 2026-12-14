package service

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// classifyRetrievalResults separates retrieval results by retriever type
// (vector vs keyword). Each RetrieveResult stays its own list: they come from
// different engines, store groups and parameter sets (document vs FAQ), are
// appended in goroutine completion order, and their positions are only
// meaningful within the list.
func classifyRetrievalResults(ctx context.Context, retrieveResults []*types.RetrieveResult) (
	vectorLists, keywordLists [][]*types.IndexWithScore,
) {
	for _, retrieveResult := range retrieveResults {
		logger.Infof(ctx, "Retrieval results, engine: %v, retriever: %v, count: %v",
			retrieveResult.RetrieverEngineType,
			retrieveResult.RetrieverType,
			len(retrieveResult.Results),
		)
		if len(retrieveResult.Results) == 0 {
			continue
		}
		if retrieveResult.RetrieverType == types.VectorRetrieverType {
			vectorLists = append(vectorLists, retrieveResult.Results)
		} else {
			keywordLists = append(keywordLists, retrieveResult.Results)
		}
	}
	return
}

// flattenLists concatenates retrieval lists.
func flattenLists(lists [][]*types.IndexWithScore) []*types.IndexWithScore {
	var out []*types.IndexWithScore
	for _, list := range lists {
		out = append(out, list...)
	}
	return out
}

// fuseQueryCandidates preserves one strong lexical hit before the candidate cut.
// With default RRF weights the best keyword-only hit scores 0.3, below even
// the 80th vector-only hit. The reranker cannot recover a discarded passage.
// Retain its keyword-only normalized score if stronger; never synthesize a
// vector hit or insert a row not returned by the scoped, filtered retrievers.
func fuseQueryCandidates(ctx context.Context, query string, vectors, keywords [][]*types.IndexWithScore,
	cfg *types.RetrievalConfig,
) []*types.IndexWithScore {
	// A tenant's custom weighting is an explicit ranking policy.
	if len(vectors) == 0 || len(keywords) == 0 || (cfg != nil && (cfg.RRFVectorWeight > 0 || cfg.RRFKeywordWeight > 0)) {
		return fuseOrDeduplicate(ctx, vectors, keywords, cfg)
	}
	// Fusion rewrites the raw scores, so read keyword evidence first.
	bestID, bestScore := literalKeywordLeader(query, keywords)
	if bestID == "" {
		bestID, bestScore = fullKeywordLeader(query, keywords)
	}
	result := fuseOrDeduplicate(ctx, vectors, keywords, cfg)
	if bestID != "" {
		for _, hit := range result {
			if hit.ChunkID == bestID && hit.Score < bestScore {
				hit.Score = bestScore
				slices.SortStableFunc(result, sortByScoreDesc)
				break
			}
		}
	}
	return result
}

// A keyword list copied from a paper need not occur as a contiguous phrase.
// Limit this fallback to distinct long Latin words; never discard a number,
// identifier, punctuation mark or non-Latin qualifier to manufacture a match.
func fullKeywordLeader(query string, lists [][]*types.IndexWithScore) (string, float64) {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) < 5 || len(terms) > 12 {
		return "", 0
	}
	for i, term := range terms {
		if utf8.RuneCountInString(term) < 5 || slices.Contains(terms[:i], term) ||
			strings.IndexFunc(term, func(r rune) bool { return !unicode.Is(unicode.Latin, r) }) >= 0 {
			return "", 0
		}
	}
	var best string
	for _, list := range lists {
		var leader *types.IndexWithScore
		tied := false
		for _, h := range list {
			if h == nil || math.IsNaN(h.Score) || h.Score < 1 {
				continue
			}
			if leader == nil || h.Score > leader.Score {
				leader, tied = h, false
			} else if h.Score == leader.Score && h.ChunkID != leader.ChunkID {
				tied = true
			}
		}
		// A unique keyword leader with raw score >= 1 normalizes to 1
		// in the keyword-only path. Reuse that score, never a vector score.
		if leader == nil || tied || math.IsInf(leader.Score, 1) || leader.ChunkID == "" ||
			leader.SourceType != types.ChunkSourceType ||
			types.IsGeneratedQuestionSource(leader.ChunkID, leader.SourceID, leader.SourceType) {
			continue
		}
		if !slices.ContainsFunc(terms, func(term string) bool { return !containsSearchPhrase(leader.Content, term) }) &&
			(best == "" || leader.ChunkID < best) {
			best = leader.ChunkID
		}
	}
	if best == "" {
		return "", 0
	}
	return best, 1
}

// A literal runner-up can refine the top document, never replace it with
// another document. Compare only list-normalized scores across indexes.
func literalKeywordLeader(query string, keywords [][]*types.IndexWithScore) (string, float64) {
	terms := strings.Fields(strings.ToLower(query))
	phrase := strings.Join(terms, " ")
	// Require a phrase, not an isolated crop name or a short acronym.
	if utf8.RuneCountInString(phrase) < 8 || (len(terms) < 4 && strings.IndexFunc(phrase, func(r rune) bool {
		return unicode.Is(unicode.Han, r)
	}) < 0) {
		return "", 0
	}
	var bestID string
	var bestScore float64
	for _, list := range keywords {
		var top, second float64
		var leader *types.IndexWithScore
		for _, hit := range list {
			if hit == nil || math.IsInf(hit.Score, 1) {
				continue
			}
			if hit.Score > top {
				second, top, leader = top, hit.Score, hit
			} else if hit.Score > second {
				second = hit.Score
			}
		}
		if leader == nil || min(top, 1.0) < bestScore {
			continue
		}
		for _, hit := range list {
			if hit == nil || hit.Score <= 0 || hit.SourceType != types.ChunkSourceType ||
				types.IsGeneratedQuestionSource(hit.ChunkID, hit.SourceID, hit.SourceType) {
				continue
			}
			if hit.Score != top && (hit.Score != second || hit.KnowledgeID == "" ||
				hit.KnowledgeID != leader.KnowledgeID || hit.KnowledgeBaseID != leader.KnowledgeBaseID ||
				leader.SourceType != types.ChunkSourceType ||
				types.IsGeneratedQuestionSource(leader.ChunkID, leader.SourceID, leader.SourceType)) {
				continue
			}
			score := hit.Score / max(top, 1.0)
			// List completion order varies when multiple stores fan out.
			if (score > bestScore || (score == bestScore && hit.ChunkID < bestID)) && containsSearchPhrase(hit.Content, phrase) {
				bestID, bestScore = hit.ChunkID, score
			}
		}
	}
	return bestID, bestScore
}

func containsSearchPhrase(content, phrase string) bool {
	text := strings.ToLower(strings.Join(strings.Fields(content), " "))
	if phrase == "" {
		return false
	}
	word := func(r rune) bool {
		return unicode.Is(unicode.Latin, r) || unicode.IsDigit(r) || r == '_'
	}
	first, _ := utf8.DecodeRuneInString(phrase)
	last, _ := utf8.DecodeLastRuneInString(phrase)
	for {
		left, right, found := strings.Cut(text, phrase)
		if !found {
			return false
		}
		before, _ := utf8.DecodeLastRuneInString(left)
		after, _ := utf8.DecodeRuneInString(right)
		// A copied passage may end inside a word. Keep strict boundaries for
		// short terms, numbers and identifiers; require a long verbatim prefix.
		if (!word(first) || !word(before)) && (!word(last) || !word(after) ||
			(unicode.Is(unicode.Latin, after) && longPassagePrefix(phrase))) {
			return true
		}
		text = right
	}
}

func longPassagePrefix(phrase string) bool {
	terms := strings.Fields(phrase)
	if len(terms) < 10 || utf8.RuneCountInString(phrase) < 64 {
		return false
	}
	tail := terms[len(terms)-1]
	return utf8.RuneCountInString(tail) >= 3 && strings.IndexFunc(tail, func(r rune) bool {
		return !unicode.Is(unicode.Latin, r)
	}) < 0
}

// A recurring passage cannot identify one particular page. Prefer a verified
// occurrence over an unlocated copy, without changing the winning document.
func (s *knowledgeBaseService) preferLocatedPassage(ctx context.Context, query string, hits []*types.IndexWithScore) {
	phrase := strings.ToLower(strings.Join(strings.Fields(query), " "))
	if len(hits) < 2 || utf8.RuneCountInString(phrase) < 64 || hits[0].KnowledgeID == "" {
		return
	}
	first := hits[0]
	var ids []string
	for i, h := range hits {
		if h.KnowledgeID != first.KnowledgeID || h.KnowledgeBaseID != first.KnowledgeBaseID ||
			h.SourceType != types.ChunkSourceType || types.IsGeneratedQuestionSource(h.ChunkID, h.SourceID, h.SourceType) ||
			!containsSearchPhrase(h.Content, phrase) {
			if i == 0 {
				return
			}
			continue
		}
		ids = append(ids, h.ChunkID)
		if len(ids) == 32 {
			break
		}
	}
	if len(ids) < 2 {
		return
	}
	chunks, err := s.listChunksByIDWithShared(ctx, types.MustTenantIDFromContext(ctx), ids)
	if err != nil {
		return
	}
	preferVerifiedOccurrence(hits, chunks, phrase)
}

func preferVerifiedOccurrence(hits []*types.IndexWithScore, chunks []*types.Chunk, phrase string) {
	located := make(map[string]bool)
	for _, c := range chunks {
		if c.KnowledgeID != hits[0].KnowledgeID || c.KnowledgeBaseID != hits[0].KnowledgeBaseID ||
			!c.IsEnabled || c.IndexStatus == "processing" || c.IndexStatus == "failed" {
			continue
		}
		for _, loc := range c.SourceLocators {
			if loc.Page > 0 && loc.Mapping == "exact" && containsSearchPhrase(loc.Quote, phrase) {
				located[c.ID] = true
				break
			}
		}
	}
	for i, h := range hits {
		if located[h.ChunkID] {
			h.Score, hits[0].Score = hits[0].Score, h.Score
			hits[0], hits[i] = hits[i], hits[0]
			return
		}
	}
}

// fuseOrDeduplicate either fuses vector+keyword results via RRF or deduplicates
// single-retriever results. Every path returns scores in [0, 1] so results of
// separate searches (per-document targets, embedding-model groups, FAQ vs
// document calls) can be ranked together downstream:
//   - vector only: the engines' cosine similarity, unchanged (FAQ thresholds
//     depend on it);
//   - keyword only: BM25 divided by the best score of its own list;
//   - hybrid: weighted RRF divided by its maximum (a chunk ranked first by
//     both retrievers scores 1).
//
// retrievalCfg may be nil — defaults are then used for RRF parameters.
func fuseOrDeduplicate(
	ctx context.Context, vectorLists, keywordLists [][]*types.IndexWithScore, retrievalCfg *types.RetrievalConfig,
) []*types.IndexWithScore {
	if len(keywordLists) == 0 {
		// Vector-only: keep original embedding scores (important for FAQ)
		result := deduplicateByScore(flattenLists(vectorLists))
		logger.Infof(ctx, "Result count after deduplication: %d", len(result))
		return result
	}
	if len(vectorLists) == 0 {
		// Keyword-only: keep relative BM25 order, but fold unbounded
		// scores into [0, 1] before they reach rerank/MMR. Raw BM25
		// (often >10) saturates compositeScore's 0.3*base term. BM25 from
		// different engines or indexes is not comparable, so each list is
		// scaled by its own best score.
		for _, list := range keywordLists {
			rescaleUnboundedScores(list)
		}
		result := deduplicateByScore(flattenLists(keywordLists))
		logger.Infof(ctx, "Result count after deduplication: %d", len(result))
		return result
	}
	// Hybrid: use RRF fusion to merge vector + keyword results
	result := fuseWithRRF(ctx, vectorLists, keywordLists, retrievalCfg)
	logger.Infof(ctx, "Result count after RRF fusion: %d", len(result))
	return result
}

// sortByScoreDesc is a reusable sort comparator for IndexWithScore slices (descending by Score).
func sortByScoreDesc(a, b *types.IndexWithScore) int {
	if a.Score > b.Score {
		return -1
	} else if a.Score < b.Score {
		return 1
	}
	return 0
}

// deduplicateByScore deduplicates retrieval results by chunk ID, keeping the highest score
// for each chunk. Returns the results sorted by score descending.
// Used when only a single retriever (e.g. vector-only for FAQ) is active.
func deduplicateByScore(results []*types.IndexWithScore) []*types.IndexWithScore {
	chunkInfoMap := make(map[string]*types.IndexWithScore, len(results))
	for _, r := range results {
		if existing, exists := chunkInfoMap[r.ChunkID]; !exists || r.Score > existing.Score {
			chunkInfoMap[r.ChunkID] = r
		}
	}
	deduped := make([]*types.IndexWithScore, 0, len(chunkInfoMap))
	for _, info := range chunkInfoMap {
		deduped = append(deduped, info)
	}
	slices.SortFunc(deduped, sortByScoreDesc)
	return deduped
}

// rescaleUnboundedScores maps a single-retriever candidate set onto [0, 1]
// by dividing through the maximum finite score. Keyword (BM25) scores are
// unbounded; leaving them in place saturates compositeScore (0.3*base with
// a [0, 1] clamp) so every candidate ties at 1.0 and MMR degenerates to
// diversity-only ordering.
//
// Scores already in [0, 1] are left unchanged so engines that stamp
// keyword hits at 1.0 (Qdrant, Doris) and already-normalized vector
// scores keep their current magnitude. Relative order is preserved
// either way. Retrieve/Langfuse sampling happens before fusion, so
// raw BM25 remains visible in the retrieve span.
func rescaleUnboundedScores(results []*types.IndexWithScore) {
	maxScore := 0.0
	for _, r := range results {
		if r == nil {
			continue
		}
		if math.IsNaN(r.Score) || math.IsInf(r.Score, 0) {
			continue
		}
		if r.Score > maxScore {
			maxScore = r.Score
		}
	}
	if maxScore <= 1 {
		return
	}
	for _, r := range results {
		if r == nil {
			continue
		}
		switch {
		case math.IsNaN(r.Score), math.IsInf(r.Score, -1), r.Score <= 0:
			r.Score = 0
		case math.IsInf(r.Score, 1):
			r.Score = 1
		default:
			r.Score = r.Score / maxScore
		}
	}
}

// fuseWithRRF merges vector and keyword retrieval results using Reciprocal Rank Fusion.
// RRF score = vectorWeight/(k+vectorRank) + keywordWeight/(k+keywordRank),
// divided by its maximum (vectorWeight+keywordWeight)/(k+1) so it lands in
// [0, 1] like the single-retriever paths. Raw RRF tops out near 0.016, which
// made hybrid hits lose to any vector-only or keyword-only result they were
// ranked against and left rerank's base-score term and MMR's relevance term
// with nothing to work with.
//
// A chunk's rank for a retriever is its best position in any one list of
// that retriever, each list ordered by its own score. Positions in the
// concatenation of several lists are arbitrary: the second list's best hit
// would otherwise rank behind every hit of the first.
// k, vectorWeight and keywordWeight are sourced from retrievalCfg (with defaults).
// The merged results are sorted by RRF score descending.
func fuseWithRRF(
	ctx context.Context, vectorLists, keywordLists [][]*types.IndexWithScore, retrievalCfg *types.RetrievalConfig,
) []*types.IndexWithScore {
	rrfK := retrievalCfg.GetEffectiveRRFK()
	vectorWeight, keywordWeight := retrievalCfg.GetEffectiveRRFWeights()
	maxRRF := (vectorWeight + keywordWeight) / float64(rrfK+1)

	vectorRanks := bestRanks(vectorLists)
	keywordRanks := bestRanks(keywordLists)

	// Collect all unique chunks — prefer vector result's metadata for each chunk
	chunkInfoMap := make(map[string]*types.IndexWithScore)
	for _, r := range flattenLists(vectorLists) {
		if existing, exists := chunkInfoMap[r.ChunkID]; !exists || r.Score > existing.Score {
			chunkInfoMap[r.ChunkID] = r
		}
	}
	for _, r := range flattenLists(keywordLists) {
		if _, exists := chunkInfoMap[r.ChunkID]; !exists {
			chunkInfoMap[r.ChunkID] = r
		}
	}

	// Compute weighted RRF scores and assign to each chunk
	result := make([]*types.IndexWithScore, 0, len(chunkInfoMap))
	for chunkID, info := range chunkInfoMap {
		rrfScore := 0.0
		if rank, ok := vectorRanks[chunkID]; ok {
			rrfScore += vectorWeight / float64(rrfK+rank)
		}
		if rank, ok := keywordRanks[chunkID]; ok {
			rrfScore += keywordWeight / float64(rrfK+rank)
		}
		info.Score = rrfScore / maxRRF
		result = append(result, info)
	}
	slices.SortFunc(result, sortByScoreDesc)

	// Log top results for debugging
	for i, chunk := range result {
		if i >= 15 {
			break
		}
		vRank, vOk := vectorRanks[chunk.ChunkID]
		kRank, kOk := keywordRanks[chunk.ChunkID]
		logger.Debugf(ctx, "RRF rank %d: chunk_id=%s, rrf_score=%.6f, vector_rank=%v(%v), keyword_rank=%v(%v)",
			i, chunk.ChunkID, chunk.Score, vRank, vOk, kRank, kOk)
	}

	return result
}

// bestRanks returns each chunk's best 1-based rank across lists, ranking every
// list on its own by score (a chunk repeated in a list keeps its best score).
func bestRanks(lists [][]*types.IndexWithScore) map[string]int {
	ranks := make(map[string]int)
	for _, list := range lists {
		for i, r := range deduplicateByScore(list) {
			if current, ok := ranks[r.ChunkID]; !ok || i+1 < current {
				ranks[r.ChunkID] = i + 1
			}
		}
	}
	return ranks
}
