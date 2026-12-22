// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	DefaultSAG2MaxHops           = 2
	DefaultSAG2MaxRerankBudget   = 24
	DefaultSAG2MaxBridgeTerms    = 3
	DefaultSAG2HopTimeout        = 8 * time.Second
	DefaultSAG2SeedPassageWindow = 8
)

// SAG2Stats records execution telemetry for on-demand embedding-free multi-hop retrieval.
type SAG2Stats struct {
	Triggered        bool     `json:"triggered"`
	HopsExecuted     int      `json:"hops_executed"`
	BridgeTerms      []string `json:"bridge_terms,omitempty"`
	PassagesScored   int      `json:"passages_scored"`
	BudgetLimit      int      `json:"budget_limit"`
	AddedChunks      int      `json:"added_chunks"`
	RecallMs         int64    `json:"recall_ms,omitempty"`
	RerankMs         int64    `json:"rerank_ms,omitempty"`
	BudgetExhausted  bool     `json:"budget_exhausted,omitempty"`
	DegradedFailOpen bool     `json:"degraded_fail_open,omitempty"`
	DegradeReason    string   `json:"degrade_reason,omitempty"`
}

// PluginMultiHopSAG2 implements on-demand embedding-free multi-hop retrieval
// inspired by SAG2: seed scoring -> rare bridge term activation -> interleaved
// BM25 recall -> shared-context final scoring, with strict per-query scoring
// budget enforcement and fail-open fallback preserving round-1 hits.
type PluginMultiHopSAG2 struct {
	kbService    interfaces.KnowledgeBaseService
	modelService interfaces.ModelService

	MaxHops         int
	MaxRerankBudget int
	MaxBridgeTerms  int
	HopTimeout      time.Duration
}

// NewPluginMultiHopSAG2 creates and registers the MULTIHOP_SEARCH plugin.
func NewPluginMultiHopSAG2(
	eventManager *EventManager,
	kbService interfaces.KnowledgeBaseService,
	modelService interfaces.ModelService,
) *PluginMultiHopSAG2 {
	res := &PluginMultiHopSAG2{
		kbService:       kbService,
		modelService:    modelService,
		MaxHops:         DefaultSAG2MaxHops,
		MaxRerankBudget: DefaultSAG2MaxRerankBudget,
		MaxBridgeTerms:  DefaultSAG2MaxBridgeTerms,
		HopTimeout:      DefaultSAG2HopTimeout,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns MULTIHOP_SEARCH.
func (p *PluginMultiHopSAG2) ActivationEvents() []types.EventType {
	return []types.EventType{types.MULTIHOP_SEARCH}
}

// OnEvent runs on-demand SAG2 multi-hop expansion when EnableMultiHop=true or
// when DomainRouteDecision marks a complex cross-crop / causal query.
func (p *PluginMultiHopSAG2) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	if opts, ok := types.QARuntimeOptionsFromContext(ctx); ok && opts.EnableMultiHop != nil && !*opts.EnableMultiHop {
		return next()
	}
	if chatManage == nil || !chatManage.NeedsRetrieval() || chatManage.DisableKeywordsMatch {
		return next()
	}
	if len(chatManage.SearchResult) == 0 || p.kbService == nil {
		return next()
	}
	if !p.shouldTrigger(chatManage) {
		return next()
	}

	// Snapshot round-1 hits so any downstream timeout/error fails open cleanly
	// without losing or corrupting initial retrieval results.
	round1Snapshot := cloneResultPointers(chatManage.SearchResult)
	budgetLimit := p.MaxRerankBudget
	if budgetLimit <= 0 {
		budgetLimit = DefaultSAG2MaxRerankBudget
	}
	maxHops := p.MaxHops
	if maxHops <= 0 {
		maxHops = DefaultSAG2MaxHops
	}
	maxBridges := p.MaxBridgeTerms
	if maxBridges <= 0 {
		maxBridges = DefaultSAG2MaxBridgeTerms
	}
	hopTimeout := p.HopTimeout
	if hopTimeout <= 0 {
		hopTimeout = DefaultSAG2HopTimeout
	}

	stats := SAG2Stats{
		Triggered:   true,
		BudgetLimit: budgetLimit,
	}

	query := strings.TrimSpace(chatManage.RewriteQuery)
	if query == "" {
		query = strings.TrimSpace(chatManage.Query)
	}

	var reranker rerank.Reranker
	if chatManage.RerankModelID != "" && p.modelService != nil {
		rm, err := p.modelService.GetRerankModel(ctx, chatManage.RerankModelID)
		if err != nil {
			// Fail-open immediately if configured reranker cannot load.
			stats.DegradedFailOpen = true
			stats.DegradeReason = fmt.Sprintf("get_rerank_model_error: %v", err)
			p.recordTrace(ctx, chatManage, stats)
			chatManage.SearchResult = round1Snapshot
			return next()
		}
		reranker = rm
	}

	// Stage 1: Seed scoring (bounded by budgetLimit).
	seeds := round1Snapshot
	if len(seeds) > DefaultSAG2SeedPassageWindow {
		seeds = seeds[:DefaultSAG2SeedPassageWindow]
	}
	if reranker != nil {
		if stats.PassagesScored+len(seeds) > budgetLimit {
			canScore := budgetLimit - stats.PassagesScored
			if canScore <= 0 {
				stats.BudgetExhausted = true
				stats.DegradedFailOpen = true
				stats.DegradeReason = "budget_exhausted_before_seed_scoring"
				p.recordTrace(ctx, chatManage, stats)
				chatManage.SearchResult = round1Snapshot
				return next()
			}
			seeds = seeds[:canScore]
			stats.BudgetExhausted = true
		}
		scoredSeeds, nScored, err := p.scoreWithBudget(ctx, hopTimeout, reranker, query, seeds)
		stats.PassagesScored += nScored
		if err != nil {
			stats.DegradedFailOpen = true
			stats.DegradeReason = fmt.Sprintf("seed_rerank_fail_open: %v", err)
			p.recordTrace(ctx, chatManage, stats)
			chatManage.SearchResult = round1Snapshot
			return next()
		}
		seeds = scoredSeeds
	}

	seenChunkIDs := make(map[string]struct{}, len(round1Snapshot)*2)
	for _, r := range round1Snapshot {
		if r != nil {
			seenChunkIDs[r.ID] = struct{}{}
		}
	}
	usedBridges := make(map[string]struct{})
	accumulated := append([]*types.SearchResult(nil), round1Snapshot...)
	frontier := seeds

	// Stage 2 & 3: Iterative rare bridge term activation -> interleaved BM25 recall -> shared-context scoring.
	for hop := 1; hop < maxHops; hop++ {
		if stats.BudgetExhausted || (reranker != nil && stats.PassagesScored >= budgetLimit) {
			stats.BudgetExhausted = true
			break
		}

		bridges := extractRareBridgeTerms(query, frontier, usedBridges, maxBridges)
		if len(bridges) == 0 {
			break
		}
		for _, b := range bridges {
			usedBridges[strings.ToLower(b)] = struct{}{}
		}
		stats.BridgeTerms = append(stats.BridgeTerms, bridges...)
		stats.HopsExecuted++

		recallStart := time.Now()
		hopCandidates, recallErr := p.interleavedBM25Recall(ctx, hopTimeout, chatManage, query, bridges, seenChunkIDs)
		stats.RecallMs += time.Since(recallStart).Milliseconds()
		if recallErr != nil {
			stats.DegradedFailOpen = true
			stats.DegradeReason = fmt.Sprintf("hop_%d_recall_fail_open: %v", hop, recallErr)
			break
		}
		if len(hopCandidates) == 0 {
			break
		}

		// Stage 4: Shared-context final scoring with top seed snippet prepended.
		if reranker != nil {
			remaining := budgetLimit - stats.PassagesScored
			if remaining <= 0 {
				stats.BudgetExhausted = true
				break
			}
			if len(hopCandidates) > remaining {
				hopCandidates = hopCandidates[:remaining]
				stats.BudgetExhausted = true
			}
			sharedQuery := buildSharedContextQuery(query, seeds, bridges)
			rerankStart := time.Now()
			rescored, nScored, scoreErr := p.scoreWithBudget(ctx, hopTimeout, reranker, sharedQuery, hopCandidates)
			stats.RerankMs += time.Since(rerankStart).Milliseconds()
			stats.PassagesScored += nScored
			if scoreErr != nil {
				stats.DegradedFailOpen = true
				stats.DegradeReason = fmt.Sprintf("hop_%d_rerank_fail_open: %v", hop, scoreErr)
				break
			}
			hopCandidates = rescored
		}

		for _, cand := range hopCandidates {
			if cand == nil {
				continue
			}
			if _, exists := seenChunkIDs[cand.ID]; exists {
				continue
			}
			seenChunkIDs[cand.ID] = struct{}{}
			// Slightly discount multi-hop bridge hits so direct exact-match round-1
			// evidence keeps precedence on ties.
			cand.Score = math.Min(cand.Score*0.92, 0.98)
			if cand.Metadata == nil {
				cand.Metadata = make(map[string]string, 2)
			}
			cand.Metadata["multihop_sag2"] = "true"
			accumulated = append(accumulated, cand)
			stats.AddedChunks++
		}
		frontier = hopCandidates
	}

	if len(accumulated) == 0 {
		chatManage.SearchResult = round1Snapshot
	} else {
		chatManage.SearchResult = accumulated
	}
	p.recordTrace(ctx, chatManage, stats)
	return next()
}

func (p *PluginMultiHopSAG2) shouldTrigger(chatManage *types.ChatManage) bool {
	if chatManage.EnableMultiHop {
		return true
	}
	if dec, ok := chatManage.DomainRouteDecision.(*router.RouteDecision); ok && dec != nil {
		return dec.SuggestMultiHop
	}
	q := strings.TrimSpace(chatManage.RewriteQuery)
	if q == "" {
		q = strings.TrimSpace(chatManage.Query)
	}
	det := taxonomy.DefaultCatalog().DetectCrops(q)
	return router.IsCrossCropComparison(q, det.AllCrops)
}

func (p *PluginMultiHopSAG2) scoreWithBudget(
	ctx context.Context,
	timeout time.Duration,
	model rerank.Reranker,
	query string,
	candidates []*types.SearchResult,
) ([]*types.SearchResult, int, error) {
	if len(candidates) == 0 {
		return nil, 0, nil
	}
	passages := make([]string, 0, len(candidates))
	validCands := make([]*types.SearchResult, 0, len(candidates))
	for _, c := range candidates {
		if c == nil {
			continue
		}
		text := strings.TrimSpace(reranking.ModelPassage(ctx, c))
		if text == "" {
			text = strings.TrimSpace(c.Content)
		}
		if text == "" {
			continue
		}
		validCands = append(validCands, c)
		passages = append(passages, text)
	}
	if len(passages) == 0 {
		return nil, 0, nil
	}

	subCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	rankRes, err := model.Rerank(subCtx, query, passages)
	if err != nil {
		return nil, len(passages), err
	}

	scored := make([]*types.SearchResult, 0, len(rankRes))
	for _, rr := range rankRes {
		if rr.Index < 0 || rr.Index >= len(validCands) {
			continue
		}
		cp := *validCands[rr.Index]
		cp.Score = reranking.CompositeScore(&cp, rr.RelevanceScore, cp.Score)
		scored = append(scored, &cp)
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})
	return scored, len(passages), nil
}

func (p *PluginMultiHopSAG2) interleavedBM25Recall(
	ctx context.Context,
	timeout time.Duration,
	chatManage *types.ChatManage,
	baseQuery string,
	bridges []string,
	seenChunkIDs map[string]struct{},
) ([]*types.SearchResult, error) {
	subCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	perTargetTopK := max(4, chatManage.RerankTopK)

	// Batch full-KB targets sharing the same tenant (and without tag/doc filters)
	// into one multi-KB BM25 call per bridge instead of issuing O(bridges * KBs)
	// serial queries under a single shared deadline.
	fullKBByTenant := make(map[uint64][]string)
	var tenantOrder []uint64
	var individualTargets []*types.SearchTarget
	for _, target := range chatManage.SearchTargets {
		if target == nil || target.KnowledgeBaseID == "" {
			continue
		}
		if target.Type == types.SearchTargetTypeKnowledgeBase &&
			len(target.TagIDs) == 0 && len(target.ScopeTagIDs) == 0 && len(target.KnowledgeIDs) == 0 {
			if _, exists := fullKBByTenant[target.TenantID]; !exists {
				tenantOrder = append(tenantOrder, target.TenantID)
			}
			fullKBByTenant[target.TenantID] = append(fullKBByTenant[target.TenantID], target.KnowledgeBaseID)
		} else {
			individualTargets = append(individualTargets, target)
		}
	}

	bridgeSlots := make([][]*types.SearchResult, len(bridges))
	bridgeErrs := make([]error, len(bridges))

	var wg sync.WaitGroup
	for bi, bridge := range bridges {
		wg.Add(1)
		go func(idx int, b string) {
			defer wg.Done()
			hopQuery := strings.TrimSpace(baseQuery + " " + b)
			var bridgeHits []*types.SearchResult
			var firstErr error

			// 1. Batched full-KB BM25 recall (1 query per tenant group).
			for _, tid := range tenantOrder {
				kbIDs := fullKBByTenant[tid]
				if len(kbIDs) == 0 {
					continue
				}
				params := types.SearchParams{
					QueryText:             hopQuery,
					KeywordThreshold:      chatManage.KeywordThreshold * 0.75,
					MatchCount:            perTargetTopK,
					ExcludeKnowledgeIDs:   chatManage.ExcludeKnowledgeIDs,
					ExcludeTagIDs:         chatManage.ExcludeTagIDs,
					AuditMode:             chatManage.AuditMode,
					DisableVectorMatch:    true,
					SkipContextEnrichment: true,
				}
				if len(kbIDs) > 1 {
					params.KnowledgeBaseIDs = kbIDs
				}
				res, err := p.kbService.HybridSearch(subCtx, kbIDs[0], params)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				for _, r := range res {
					if r == nil {
						continue
					}
					if _, seen := seenChunkIDs[r.ID]; seen {
						continue
					}
					if r.KnowledgeBaseID == "" {
						r.KnowledgeBaseID = kbIDs[0]
					}
					bridgeHits = append(bridgeHits, r)
				}
			}

			// 2. Scoped knowledge/tag targets.
			for _, target := range individualTargets {
				_, kwTh := target.RecallThresholds(chatManage.VectorThreshold, chatManage.KeywordThreshold*0.75)
				params := types.SearchParams{
					QueryText:             hopQuery,
					KeywordThreshold:      kwTh,
					MatchCount:            perTargetTopK,
					ExcludeKnowledgeIDs:   chatManage.ExcludeKnowledgeIDs,
					TagIDs:                target.TagIDs,
					ExcludeTagIDs:         chatManage.ExcludeTagIDs,
					ScopeTagIDs:           target.ScopeTagIDs,
					AuditMode:             chatManage.AuditMode,
					DisableVectorMatch:    true,
					SkipContextEnrichment: true,
				}
				if target.Type == types.SearchTargetTypeKnowledge {
					params.KnowledgeIDs = target.KnowledgeIDs
				}
				res, err := p.kbService.HybridSearch(subCtx, target.KnowledgeBaseID, params)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				for _, r := range res {
					if r == nil {
						continue
					}
					if _, seen := seenChunkIDs[r.ID]; seen {
						continue
					}
					if r.KnowledgeBaseID == "" {
						r.KnowledgeBaseID = target.KnowledgeBaseID
					}
					bridgeHits = append(bridgeHits, r)
				}
			}

			bridgeSlots[idx] = bridgeHits
			bridgeErrs[idx] = firstErr
		}(bi, bridge)
	}
	wg.Wait()

	var interleaved [][]*types.SearchResult
	var anyErr error
	for i := range bridges {
		if len(bridgeSlots[i]) > 0 {
			interleaved = append(interleaved, bridgeSlots[i])
		}
		if bridgeErrs[i] != nil && anyErr == nil {
			anyErr = bridgeErrs[i]
		}
	}
	if len(interleaved) == 0 && anyErr != nil {
		return nil, anyErr
	}

	// Interleave hits round-robin across bridge queries so one prolific bridge
	// term cannot starve another bridge path before budget cut.
	var merged []*types.SearchResult
	localSeen := make(map[string]struct{})
	maxLen := 0
	for _, list := range interleaved {
		if len(list) > maxLen {
			maxLen = len(list)
		}
	}
	for pos := 0; pos < maxLen; pos++ {
		for _, list := range interleaved {
			if pos >= len(list) {
				continue
			}
			item := list[pos]
			if _, ok := localSeen[item.ID]; ok {
				continue
			}
			localSeen[item.ID] = struct{}{}
			merged = append(merged, item)
		}
	}
	return merged, nil
}

var (
	latinBinomialRe = regexp.MustCompile(`\b[A-Z][a-z]{3,}\s+[a-z]{4,}\b`)
	agriCodeRe      = regexp.MustCompile(`\b[A-Z]{2,6}[0-9]{1,4}(?:-[0-9]+)?\b`)
)

func extractRareBridgeTerms(
	query string,
	seeds []*types.SearchResult,
	alreadyUsed map[string]struct{},
	limit int,
) []string {
	lowerQuery := strings.ToLower(query)
	cat := taxonomy.DefaultCatalog()

	type bridgeCand struct {
		term  string
		score float64
	}
	candScores := make(map[string]*bridgeCand)
	addCand := func(term string, weight float64) {
		term = strings.TrimSpace(term)
		if utf8.RuneCountInString(term) < 2 {
			return
		}
		low := strings.ToLower(term)
		if strings.Contains(lowerQuery, low) {
			return
		}
		if _, used := alreadyUsed[low]; used {
			return
		}
		if _, stop := stopwords[low]; stop {
			return
		}
		if existing, ok := candScores[low]; ok {
			existing.score += weight * 0.4
			return
		}
		candScores[low] = &bridgeCand{term: term, score: weight}
	}

	maxSeeds := min(4, len(seeds))
	for i := 0; i < maxSeeds; i++ {
		s := seeds[i]
		if s == nil || strings.TrimSpace(s.Content) == "" {
			continue
		}
		rankDecay := 1.0 / float64(i+1)
		// 1. Agronomic ontology entities/traits/genes found in seed passage.
		entries, hits := cat.MatchText(s.Content)
		for idx, e := range entries {
			if e.Category != taxonomy.CategoryCrop {
				addCand(hits[idx], 3.0*rankDecay)
			}
		}
		// 2. Cultivar / gene / QTL codes (e.g. ROC22, GS3, Xa21).
		for _, code := range agriCodeRe.FindAllString(s.Content, 6) {
			addCand(code, 2.6*rankDecay)
		}
		// 3. Scientific binomials (e.g. Leifsonia xyli, Sporisorium scitamineum).
		for _, bin := range latinBinomialRe.FindAllString(s.Content, 4) {
			addCand(bin, 2.4*rankDecay)
		}
		// 4. Salient segmented multi-character terms from top seed.
		for _, kw := range extractKeywords(s.Content) {
			if utf8.RuneCountInString(kw) >= 3 && utf8.RuneCountInString(kw) <= 8 {
				addCand(kw, 1.0*rankDecay)
			}
		}
	}

	ordered := make([]*bridgeCand, 0, len(candScores))
	for _, c := range candScores {
		ordered = append(ordered, c)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].score != ordered[j].score {
			return ordered[i].score > ordered[j].score
		}
		return ordered[i].term < ordered[j].term
	})

	out := make([]string, 0, min(limit, len(ordered)))
	for i := 0; i < len(ordered) && len(out) < limit; i++ {
		out = append(out, ordered[i].term)
	}
	return out
}

func buildSharedContextQuery(query string, seeds []*types.SearchResult, bridges []string) string {
	var b strings.Builder
	b.WriteString(query)
	if len(bridges) > 0 {
		b.WriteString(" [Bridge: ")
		b.WriteString(strings.Join(bridges, ", "))
		b.WriteString("]")
	}
	if len(seeds) > 0 && seeds[0] != nil {
		snippet := []rune(strings.TrimSpace(seeds[0].Content))
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		if len(snippet) > 0 {
			b.WriteString("\nSeed Context: ")
			b.WriteString(string(snippet))
		}
	}
	return b.String()
}

func cloneResultPointers(in []*types.SearchResult) []*types.SearchResult {
	out := make([]*types.SearchResult, len(in))
	copy(out, in)
	return out
}

func (p *PluginMultiHopSAG2) recordTrace(ctx context.Context, chatManage *types.ChatManage, stats SAG2Stats) {
	chatManage.PipelineTrace = append(
		chatManage.PipelineTrace,
		fmt.Sprintf(
			"multihop_sag2:hops=%d,scored=%d/%d,added=%d,budget_exhausted=%t,fail_open=%t",
			stats.HopsExecuted, stats.PassagesScored, stats.BudgetLimit, stats.AddedChunks, stats.BudgetExhausted, stats.DegradedFailOpen,
		),
	)
	pipelineInfo(ctx, "MultiHopSAG2", "complete", map[string]interface{}{
		"session_id":       chatManage.SessionID,
		"hops":             stats.HopsExecuted,
		"bridges":          stats.BridgeTerms,
		"passages_scored":  stats.PassagesScored,
		"budget_limit":     stats.BudgetLimit,
		"added_chunks":     stats.AddedChunks,
		"recall_ms":        stats.RecallMs,
		"rerank_ms":        stats.RerankMs,
		"budget_exhausted": stats.BudgetExhausted,
		"fail_open":        stats.DegradedFailOpen,
		"degrade_reason":   stats.DegradeReason,
	})
}
