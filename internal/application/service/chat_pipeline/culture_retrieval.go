package chatpipeline

import (
	"slices"

	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/types"
)

func cultureTerms(cm *types.ChatManage) []string {
	if cm.AuditMode || !cm.VerificationEnabled() || cm.RerankModelID == "" || cm.WebSearchEnabled {
		return nil
	}
	if d, ok := cm.DomainRouteDecision.(*router.RouteDecision); ok && d != nil && d.Mode == router.RouteModeCrossCropBridge {
		return nil
	}
	terms := verifier.CultureSearchTerms(cm.Query)
	if len(terms) < 2 {
		return nil
	}
	crops := taxonomy.DefaultCatalog().DetectCrops(cm.Query).AllCrops
	if len(crops) != 1 || crops[0] != "sugarcane" {
		return nil
	}
	return terms
}

func cultureHit(term string, r *types.SearchResult) bool {
	if r == nil || r.KnowledgeBaseID == "" || !verifier.MatchesCultureTerm(term, r.Content) {
		return false
	}
	crops := taxonomy.DefaultCatalog().DetectCrops(r.KnowledgeTitle + " " + r.Content).AllCrops
	return len(crops) == 0 || slices.Contains(crops, "sugarcane")
}

func missingCultureTerms(terms []string, hits []*types.SearchResult) []string {
	var missing []string
	for _, term := range terms {
		if !slices.ContainsFunc(hits, func(r *types.SearchResult) bool { return cultureHit(term, r) }) {
			missing = append(missing, term)
		}
	}
	return missing
}

// Only exchange redundant picks for hits that already passed the reranker.
// Never drop an existing concept, increase TopK or exceed the per-page cap.
func preserveCultureEvidence(terms []string, picks, ranked []*types.SearchResult) {
	missing := missingCultureTerms(terms, picks)
	for _, r := range ranked {
		if len(missing) == 0 {
			return
		}
		if !slices.ContainsFunc(missing, func(term string) bool { return cultureHit(term, r) }) {
			continue
		}
		page := resultPageKey(r)
		for i := len(picks) - 1; i > 0; i-- {
			old := picks[i]
			picks[i] = r
			count := 0
			for _, hit := range picks {
				if page != "" && resultPageKey(hit) == page {
					count++
				}
			}
			left := missingCultureTerms(terms, picks)
			lost := slices.ContainsFunc(left, func(t string) bool { return !slices.Contains(missing, t) })
			if count <= DefaultMaxSamePageInTopK && len(left) < len(missing) && !lost {
				missing = left
				break
			}
			picks[i] = old
		}
	}
}
