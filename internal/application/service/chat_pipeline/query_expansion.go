// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/types"
)

const localHeuristicExpansionWeight = 0.55

// hasTaxonomyExpansion reports whether the query triggers any agronomic ontology
// synonym expansion (Latin scientific names, trait abbreviations, cultivar codes).
func hasTaxonomyExpansion(chatManage *types.ChatManage) bool {
	if chatManage == nil {
		return false
	}
	q := strings.TrimSpace(chatManage.RewriteQuery)
	if q == "" {
		q = strings.TrimSpace(chatManage.Query)
	}
	if q == "" {
		return false
	}
	plan := taxonomy.DefaultCatalog().ExpandQuery(q, 4)
	return len(plan.WeightedVariants) > 0
}

// mergeExpandedResultsPreservingExactTopRank appends deduplicated synonym-expanded
// hits while guaranteeing that exact-query top hits strictly retain highest rank.
func mergeExpandedResultsPreservingExactTopRank(
	exactResults []*types.SearchResult,
	expResults []*types.SearchResult,
) []*types.SearchResult {
	if len(expResults) == 0 {
		return exactResults
	}
	seenID := make(map[string]struct{}, len(exactResults)+len(expResults))
	maxExactScore := 0.0
	for _, r := range exactResults {
		if r == nil {
			continue
		}
		seenID[r.ID] = struct{}{}
		if r.Score > maxExactScore {
			maxExactScore = r.Score
		}
	}

	out := make([]*types.SearchResult, 0, len(exactResults)+len(expResults))
	out = append(out, exactResults...)

	// Sort expanded hits by their weighted score descending before merging.
	sortedExp := make([]*types.SearchResult, 0, len(expResults))
	for _, r := range expResults {
		if r != nil {
			sortedExp = append(sortedExp, r)
		}
	}
	sort.SliceStable(sortedExp, func(i, j int) bool {
		return sortedExp[i].Score > sortedExp[j].Score
	})

	for _, r := range sortedExp {
		if _, dup := seenID[r.ID]; dup {
			continue
		}
		seenID[r.ID] = struct{}{}
		// Non-invasive invariant: an expanded variant hit never outranks the
		// top exact-query hit when exact matches already exist.
		if maxExactScore > 0 && r.Score >= maxExactScore {
			r.Score = math.Max(0, maxExactScore-0.0005)
		}
		out = append(out, r)
	}
	return out
}

// runQueryExpansion performs non-invasive weighted query expansion using both
// CropCanon's agronomic ontology dictionary (Planteome + Sugarcane) and local
// keyword variants. Expansion searches keywords only and respects domain exclusions.
func (p *PluginSearch) runQueryExpansion(ctx context.Context, chatManage *types.ChatManage) []*types.SearchResult {
	pipelineInfo(ctx, "Search", "recall_low", map[string]interface{}{
		"current":   len(chatManage.SearchResult),
		"threshold": chatManage.EmbeddingTopK,
	})
	if chatManage.DisableKeywordsMatch {
		pipelineInfo(ctx, "Search", "expansion_skip", map[string]interface{}{
			"reason": "keyword_match_disabled",
		})
		return nil
	}
	variants := p.expandWeightedQueries(ctx, chatManage)
	if len(variants) == 0 {
		return nil
	}

	pipelineInfo(ctx, "Search", "expansion_start", map[string]interface{}{
		"variants": len(variants),
	})
	expTopK := max(chatManage.EmbeddingTopK*2, chatManage.RerankTopK*2)
	if expTopK <= 0 {
		expTopK = 10
	}
	expKwTh := chatManage.KeywordThreshold * 0.8

	expResults := make([]*types.SearchResult, 0, expTopK*len(variants))
	var muExp sync.Mutex
	var wgExp sync.WaitGroup
	jobs := len(variants) * len(chatManage.SearchTargets)
	capSem := 16
	if jobs < capSem {
		capSem = jobs
	}
	if capSem <= 0 {
		capSem = 1
	}
	sem := make(chan struct{}, capSem)
	pipelineInfo(ctx, "Search", "expansion_concurrency", map[string]interface{}{
		"jobs": jobs,
		"cap":  capSem,
	})
	for _, variant := range variants {
		for _, target := range chatManage.SearchTargets {
			if target == nil || target.KnowledgeBaseID == "" {
				continue
			}
			wgExp.Add(1)
			go func(v taxonomy.WeightedQuery, t *types.SearchTarget) {
				defer wgExp.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				vectorThreshold, keywordThreshold := t.RecallThresholds(
					chatManage.VectorThreshold,
					expKwTh,
				)
				paramsExp := types.SearchParams{
					QueryText:             v.Query,
					VectorThreshold:       vectorThreshold,
					KeywordThreshold:      keywordThreshold,
					MatchCount:            expTopK,
					ExcludeKnowledgeIDs:   chatManage.ExcludeKnowledgeIDs,
					TagIDs:                t.TagIDs,
					ExcludeTagIDs:         chatManage.ExcludeTagIDs,
					ScopeTagIDs:           t.ScopeTagIDs,
					AuditMode:             chatManage.AuditMode,
					DisableVectorMatch:    true,
					SkipContextEnrichment: true, // Pipeline handles context assembly in merge stage
				}
				if t.Type == types.SearchTargetTypeKnowledge {
					paramsExp.KnowledgeIDs = t.KnowledgeIDs
				}
				res, err := p.knowledgeBaseService.HybridSearch(ctx, t.KnowledgeBaseID, paramsExp)
				if err != nil {
					pipelineWarn(ctx, "Search", "expansion_error", map[string]interface{}{
						"kb_id": t.KnowledgeBaseID,
						"error": err.Error(),
					})
					return
				}
				if len(res) > 0 {
					w := v.Weight
					if w <= 0 || w >= taxonomy.ExactQueryWeight {
						w = taxonomy.MaxExpansionWeight
					}
					for _, r := range res {
						if r == nil {
							continue
						}
						r.KnowledgeBaseID = t.KnowledgeBaseID
						r.Score = r.Score * w
						if r.Metadata == nil {
							r.Metadata = make(map[string]string, 3)
						}
						r.Metadata["expansion_weight"] = strconv.FormatFloat(w, 'f', 3, 64)
						if v.SourceOntologyID != "" {
							r.Metadata["expansion_ontology_id"] = v.SourceOntologyID
						}
					}
					pipelineInfo(ctx, "Search", "expansion_hits", map[string]interface{}{
						"kb_id":  t.KnowledgeBaseID,
						"query":  v.Query,
						"weight": w,
						"hits":   len(res),
					})
					muExp.Lock()
					expResults = append(expResults, res...)
					muExp.Unlock()
				}
			}(variant, target)
		}
	}
	wgExp.Wait()

	if len(expResults) > 0 {
		pipelineInfo(ctx, "Search", "expansion_done", map[string]interface{}{
			"added": len(expResults),
		})
	}
	return expResults
}

// expandWeightedQueries combines non-invasive agronomic ontology variants
// (weights strictly < 1.0) with local lexical variants.
func (p *PluginSearch) expandWeightedQueries(ctx context.Context, chatManage *types.ChatManage) []taxonomy.WeightedQuery {
	query := strings.TrimSpace(chatManage.RewriteQuery)
	if query == "" {
		query = strings.TrimSpace(chatManage.Query)
	}
	if query == "" {
		return nil
	}

	seen := map[string]struct{}{
		strings.ToLower(query): {},
	}
	if q := strings.ToLower(strings.TrimSpace(chatManage.Query)); q != "" {
		seen[q] = struct{}{}
	}

	var out []taxonomy.WeightedQuery
	taxPlan := taxonomy.DefaultCatalog().ExpandQuery(query, 5)
	for _, v := range taxPlan.WeightedVariants {
		key := strings.ToLower(strings.TrimSpace(v.Query))
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}

	for _, plain := range p.expandLocalHeuristicQueries(query, chatManage.Query) {
		key := strings.ToLower(strings.TrimSpace(plain))
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, taxonomy.WeightedQuery{
			Query:   plain,
			Weight:  localHeuristicExpansionWeight,
			IsExact: false,
		})
	}

	if len(out) > 8 {
		out = out[:8]
	}
	pipelineInfo(ctx, "Search", "weighted_expansion_result", map[string]interface{}{
		"variants":          len(out),
		"taxonomy_variants": len(taxPlan.WeightedVariants),
	})
	return out
}

// expandQueries generates query variants locally without LLM to improve keyword recall.
// Preserves backwards-compatible []string return while surfacing agronomic ontology variants first.
func (p *PluginSearch) expandQueries(ctx context.Context, chatManage *types.ChatManage) []string {
	weighted := p.expandWeightedQueries(ctx, chatManage)
	if len(weighted) == 0 {
		return nil
	}
	limit := min(6, len(weighted))
	expansions := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		expansions = append(expansions, weighted[i].Query)
	}
	pipelineInfo(ctx, "Search", "local_expansion_result", map[string]interface{}{
		"variants": len(expansions),
	})
	return expansions
}

func (p *PluginSearch) expandLocalHeuristicQueries(query, rawQuery string) []string {
	expansions := make([]string, 0, 5)
	seen := make(map[string]struct{})
	seen[strings.ToLower(query)] = struct{}{}
	if q := strings.ToLower(strings.TrimSpace(rawQuery)); q != "" {
		seen[q] = struct{}{}
	}

	addIfNew := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || len(s) < 3 {
			return
		}
		key := strings.ToLower(s)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		expansions = append(expansions, s)
	}

	// 1. Remove common stopwords and create keyword-only variant
	keywords := extractKeywords(query)
	if len(keywords) >= 2 {
		addIfNew(strings.Join(keywords, " "))
	}

	// 2. Extract quoted phrases or key segments
	phrases := extractPhrases(query)
	for _, phrase := range phrases {
		addIfNew(phrase)
	}

	// 3. Split by common delimiters and use longest segment
	segments := splitByDelimiters(query)
	for _, seg := range segments {
		if len(seg) > 5 {
			addIfNew(seg)
		}
	}

	// 4. Remove question words (什么/如何/怎么/为什么/哪个 etc.)
	cleaned := removeQuestionWords(query)
	if cleaned != query {
		addIfNew(cleaned)
	}

	if len(expansions) > 5 {
		expansions = expansions[:5]
	}
	return expansions
}

// Common Chinese and English stopwords
var stopwords = map[string]struct{}{
	"的": {}, "是": {}, "在": {}, "了": {}, "和": {}, "与": {}, "或": {},
	"a": {}, "an": {}, "the": {}, "is": {}, "are": {}, "was": {}, "were": {},
	"be": {}, "been": {}, "being": {}, "have": {}, "has": {}, "had": {},
	"do": {}, "does": {}, "did": {}, "will": {}, "would": {}, "could": {},
	"should": {}, "may": {}, "might": {}, "must": {}, "can": {},
	"to": {}, "of": {}, "in": {}, "for": {}, "on": {}, "with": {}, "at": {},
	"by": {}, "from": {}, "as": {}, "into": {}, "through": {}, "about": {},
	"what": {}, "how": {}, "why": {}, "when": {}, "where": {}, "which": {},
	"who": {}, "whom": {}, "whose": {},
}

// Question words in Chinese
var questionWords = regexp.MustCompile(`^(什么是|什么|如何|怎么|怎样|为什么|为何|哪个|哪些|谁|何时|何地|请问|请告诉我|帮我|我想知道|我想了解)`)

var (
	quotedPhrasePattern = regexp.MustCompile(`["'"'「」『』]([^"'"'「」『』]+)["'"'「」『』]`)
	delimiterPattern    = regexp.MustCompile(`[,，;；、。！？!?\s]+`)
)

func extractKeywords(text string) []string {
	words := tokenize(text)
	keywords := make([]string, 0, len(words))
	for _, w := range words {
		lower := strings.ToLower(w)
		if _, isStop := stopwords[lower]; !isStop && utf8.RuneCountInString(w) > 1 {
			keywords = append(keywords, w)
		}
	}
	return keywords
}

func extractPhrases(text string) []string {
	var phrases []string
	matches := quotedPhrasePattern.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		if len(m) > 1 && len(m[1]) > 2 {
			phrases = append(phrases, m[1])
		}
	}
	return phrases
}

func splitByDelimiters(text string) []string {
	parts := delimiterPattern.Split(text, -1)
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func removeQuestionWords(text string) string {
	return strings.TrimSpace(questionWords.ReplaceAllString(text, ""))
}

func tokenize(text string) []string {
	var tokens []string
	var current strings.Builder
	currentIsHan := false

	flush := func() {
		if current.Len() == 0 {
			return
		}

		if currentIsHan {
			for _, word := range types.Jieba.CutForSearch(current.String(), true) {
				word = strings.TrimSpace(word)
				if word != "" {
					tokens = append(tokens, word)
				}
			}
		} else {
			tokens = append(tokens, current.String())
		}

		current.Reset()
		currentIsHan = false
	}

	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			if current.Len() > 0 && !currentIsHan {
				flush()
			}
			currentIsHan = true
			current.WriteRune(r)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if current.Len() > 0 && currentIsHan {
				flush()
			}
			currentIsHan = false
			current.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}
