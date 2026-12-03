// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// DefaultMaxSamePageInTopK caps how many chunks from a single (KnowledgeID, Page)
	// can occupy Top-K when cross-page or cross-document evidence is available.
	DefaultMaxSamePageInTopK = 2

	defaultRecencyMaxBoost = 0.03
	recencyBaselineYear    = 2000
	recencyCeilingYear     = 2026
)

var titleYearPattern = regexp.MustCompile(`(?:^|[^0-9])(19[89]\d|20[0-3]\d)(?:[^0-9]|$)`)

// filterSupersededAndQuarantine drops chunks marked version_status=superseded
// (or parse_risk=true when AuditMode is false) as defense-in-depth alongside DB filters.
func filterSupersededAndQuarantine(results []*types.SearchResult, auditMode bool) []*types.SearchResult {
	if len(results) == 0 || auditMode {
		return results
	}
	kept := make([]*types.SearchResult, 0, len(results))
	for _, r := range results {
		if r == nil {
			continue
		}
		if isResultSupersededOrQuarantined(r) {
			continue
		}
		kept = append(kept, r)
	}
	return kept
}

func isResultSupersededOrQuarantined(r *types.SearchResult) bool {
	if r == nil {
		return false
	}
	if r.Metadata != nil {
		if router.IsSupersededStatus(r.Metadata[router.MetadataKeyVersionStatus]) {
			return true
		}
		if pr := strings.ToLower(strings.TrimSpace(r.Metadata[quarantine.MetadataKeyParseRisk])); pr == "true" || pr == "1" {
			return true
		}
	}
	for _, rawJSON := range []string{string(r.ChunkMetadata), r.KnowledgeCustomMetadata} {
		rawJSON = strings.TrimSpace(rawJSON)
		if rawJSON == "" || rawJSON[0] != '{' {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			continue
		}
		if vs, ok := m[router.MetadataKeyVersionStatus]; ok && router.IsSupersededStatus(fmt.Sprint(vs)) {
			return true
		}
		if pr, ok := m[quarantine.MetadataKeyParseRisk]; ok {
			s := strings.ToLower(strings.TrimSpace(fmt.Sprint(pr)))
			if s == "true" || s == "1" {
				return true
			}
		}
	}
	return false
}

// applyRecencyBoost adds a bounded lightweight recency bonus (up to +0.03) based
// on version_year / publish_year / standard year so recent standards and cultivars
// win near-ties without overriding strong semantic relevance.
func applyRecencyBoost(results []*types.SearchResult) []*types.SearchResult {
	if len(results) == 0 {
		return results
	}
	out := make([]*types.SearchResult, 0, len(results))
	for _, r := range results {
		if r == nil {
			continue
		}
		year := extractResultYear(r)
		if year <= 0 {
			out = append(out, r)
			continue
		}
		cp := *r
		cp.Metadata = maps.Clone(r.Metadata)
		if cp.Metadata == nil {
			cp.Metadata = make(map[string]string, 2)
		}
		clampedYear := min(max(year, recencyBaselineYear), recencyCeilingYear)
		frac := float64(clampedYear-recencyBaselineYear) / float64(recencyCeilingYear-recencyBaselineYear)
		boost := frac * defaultRecencyMaxBoost
		cp.Score = math.Min(1.0, cp.Score+boost)
		cp.Metadata["recency_year"] = strconv.Itoa(year)
		cp.Metadata["recency_boost"] = strconv.FormatFloat(boost, 'f', 4, 64)
		out = append(out, &cp)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return reranking.PreBoostScore(out[i]) > reranking.PreBoostScore(out[j])
	})
	return out
}

func extractResultYear(r *types.SearchResult) int {
	if r == nil {
		return 0
	}
	if r.Metadata != nil {
		for _, k := range []string{"version_year", "publish_year", "year", "published_at"} {
			if y := parseFourDigitYear(r.Metadata[k]); y > 0 {
				return y
			}
		}
	}
	for _, rawJSON := range []string{string(r.ChunkMetadata), r.KnowledgeCustomMetadata} {
		rawJSON = strings.TrimSpace(rawJSON)
		if rawJSON == "" || rawJSON[0] != '{' {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &m); err == nil {
			for _, k := range []string{"version_year", "publish_year", "year"} {
				if v, ok := m[k]; ok {
					if y := parseFourDigitYear(fmt.Sprint(v)); y > 0 {
						return y
					}
				}
			}
		}
	}
	if y := parseFourDigitYear(r.KnowledgeTitle); y > 0 {
		return y
	}
	return 0
}

func parseFourDigitYear(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	m := titleYearPattern.FindStringSubmatch(s)
	if len(m) >= 2 {
		if y, err := strconv.Atoi(m[1]); err == nil && y >= 1980 && y <= 2099 {
			return y
		}
	}
	return 0
}

// SelectDPPDiverse performs clean-room fast greedy MAP Determinantal Point Process
// (DPP) selection over results, combining relevance quality q_i with a positive
// semi-definite feature similarity kernel S_ij that penalizes lexical redundancy,
// same-PDF-page crowding, and same-document adjacency.
//
// Returns indices into results of length min(k, len(results)).
func SelectDPPDiverse(
	ctx context.Context,
	results []*types.SearchResult,
	k int,
	maxPerPage int,
) []int {
	n := len(results)
	if k <= 0 || n == 0 {
		return nil
	}
	if k >= n {
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		return idx
	}
	if maxPerPage <= 0 {
		maxPerPage = DefaultMaxSamePageInTopK
	}

	// Build normalized unit feature vectors phi_i in a sparse feature space:
	//   - lexical tokens (weight 0.55)
	//   - same-PDF-page indicator (KnowledgeID#Page, weight 0.78)
	//   - same-document indicator (KnowledgeID, weight 0.25)
	// Because S_ij = <phi_i, phi_j>, the kernel L_ij = q_i * S_ij * q_j + eps*I
	// is strictly Symmetric Positive Definite.
	features := make([]map[string]float64, n)
	pageKeys := make([]string, n)
	qualities := make([]float64, n)

	for i, r := range results {
		feat := make(map[string]float64)
		if r != nil {
			tokSet := searchutil.TokenizeSimple(reranking.EnrichedPassage(ctx, r))
			if len(tokSet) > 0 {
				lexW := 0.55 / math.Sqrt(float64(len(tokSet)))
				for tok := range tokSet {
					feat["t:"+tok] = lexW
				}
			}
			pk := resultPageKey(r)
			pageKeys[i] = pk
			if pk != "" {
				feat["p:"+pk] = 0.78
			}
			if r.KnowledgeID != "" {
				feat["d:"+r.KnowledgeID] = 0.25
			}
			// Unique self component ensures full rank even for identical short strings.
			feat[fmt.Sprintf("self:%d", i)] = 0.08
			qualities[i] = math.Pow(math.Max(r.Score, 0.02), 1.15)
		} else {
			feat[fmt.Sprintf("self:%d", i)] = 1.0
			qualities[i] = 0.01
		}

		normSq := 0.0
		for _, v := range feat {
			normSq += v * v
		}
		invNorm := 1.0 / math.Sqrt(math.Max(normSq, 1e-12))
		for key, v := range feat {
			feat[key] = v * invNorm
		}
		features[i] = feat
	}

	kernel := func(i, j int) float64 {
		if i == j {
			return qualities[i]*qualities[i] + 1e-6
		}
		small, large := features[i], features[j]
		if len(small) > len(large) {
			small, large = large, small
		}
		dot := 0.0
		for key, val := range small {
			if lv, ok := large[key]; ok {
				dot += val * lv
			}
		}
		return qualities[i] * dot * qualities[j]
	}

	// Incremental Cholesky state for greedy MAP DPP:
	// c[i] holds the length-t Cholesky row for item i; di2[i] is residual marginal variance.
	c := make([][]float64, n)
	di2 := make([]float64, n)
	selectedMask := make([]bool, n)
	for i := 0; i < n; i++ {
		c[i] = make([]float64, 0, k)
		di2[i] = kernel(i, i)
	}

	pageCounts := make(map[string]int)
	selected := make([]int, 0, k)

	for step := 0; step < k; step++ {
		// Check whether any unselected item sits on an unsaturated page.
		hasUnsaturatedCandidate := false
		for i := 0; i < n; i++ {
			if selectedMask[i] {
				continue
			}
			pk := pageKeys[i]
			if pk == "" || pageCounts[pk] < maxPerPage {
				hasUnsaturatedCandidate = true
				break
			}
		}

		bestIdx := -1
		bestGain := math.Inf(-1)
		for i := 0; i < n; i++ {
			if selectedMask[i] {
				continue
			}
			gain := di2[i]
			pk := pageKeys[i]
			if hasUnsaturatedCandidate && pk != "" && pageCounts[pk] >= maxPerPage {
				// Hard-demote over-saturated PDF pages when other pages/docs exist.
				gain *= 1e-6
			}
			if gain > bestGain {
				bestGain = gain
				bestIdx = i
			}
		}
		if bestIdx < 0 || di2[bestIdx] <= 1e-12 {
			// Fill any remaining slots deterministically if numerical floor reached.
			for i := 0; i < n && len(selected) < k; i++ {
				if !selectedMask[i] {
					selectedMask[i] = true
					selected = append(selected, i)
				}
			}
			break
		}

		selectedMask[bestIdx] = true
		selected = append(selected, bestIdx)
		if pk := pageKeys[bestIdx]; pk != "" {
			pageCounts[pk]++
		}
		if len(selected) == k {
			break
		}

		denom := math.Sqrt(math.Max(di2[bestIdx], 1e-12))
		cBest := c[bestIdx]
		for i := 0; i < n; i++ {
			if selectedMask[i] {
				continue
			}
			proj := 0.0
			ci := c[i]
			for t := 0; t < len(cBest); t++ {
				proj += cBest[t] * ci[t]
			}
			e := (kernel(bestIdx, i) - proj) / denom
			c[i] = append(c[i], e)
			di2[i] = math.Max(0, di2[i]-e*e)
		}
	}
	return selected
}

func resultPageKey(r *types.SearchResult) string {
	if r == nil {
		return ""
	}
	docID := strings.TrimSpace(r.KnowledgeID)
	if docID == "" {
		docID = strings.TrimSpace(r.KnowledgeTitle)
	}
	for _, loc := range r.SourceLocators {
		if loc.Page > 0 {
			return fmt.Sprintf("%s#p%d", docID, loc.Page)
		}
	}
	if r.Metadata != nil {
		if p := strings.TrimSpace(r.Metadata["page"]); p != "" && p != "0" {
			return fmt.Sprintf("%s#p%s", docID, p)
		}
	}
	return ""
}

// selectCrossCropBalancedResults ensures that in explicit cross-crop comparison
// mode (RouteModeCrossCropBridge across >=2 selected KBs), no single larger KB
// monopolizes Top-K and crowds out the compared crop KB. It reserves a small
// floor of top candidates per represented bridged KB (backfilling from filtered
// search candidates only if a bridged KB was dropped below rerank threshold) and
// fills the remaining slots with DPP-diverse global picks.
func selectCrossCropBalancedResults(
	ctx context.Context,
	boostedScored []*types.SearchResult,
	allSearchResults []*types.SearchResult,
	decision *router.RouteDecision,
	topK int,
	maxSamePage int,
) []*types.SearchResult {
	if topK <= 0 || decision == nil || decision.Mode != router.RouteModeCrossCropBridge || len(decision.SelectedKBIDs) < 2 {
		picks := SelectDPPDiverse(ctx, boostedScored, min(topK, len(boostedScored)), maxSamePage)
		out := make([]*types.SearchResult, 0, len(picks))
		for _, idx := range picks {
			out = append(out, boostedScored[idx])
		}
		return out
	}

	selectedKBSet := make(map[string]struct{}, len(decision.SelectedKBIDs))
	for _, kbID := range decision.SelectedKBIDs {
		selectedKBSet[kbID] = struct{}{}
	}

	// Build candidate pool starting from reranked & recency-boosted results.
	pool := make([]*types.SearchResult, 0, len(boostedScored)+len(decision.SelectedKBIDs)*3)
	seenChunk := make(map[string]struct{}, len(boostedScored))
	kbCountInPool := make(map[string]int, len(decision.SelectedKBIDs))
	for _, r := range boostedScored {
		if r == nil {
			continue
		}
		pool = append(pool, r)
		if r.ID != "" {
			seenChunk[r.ID] = struct{}{}
		}
		if _, ok := selectedKBSet[r.KnowledgeBaseID]; ok {
			kbCountInPool[r.KnowledgeBaseID]++
		}
	}

	// Backfill up to perKBFloor candidates for any bridged KB whose hits scored
	// below global rerank threshold, strictly honoring audit/quarantine filtering.
	perKBFloor := max(1, min(3, topK/len(decision.SelectedKBIDs)))
	for _, kbID := range decision.SelectedKBIDs {
		if kbCountInPool[kbID] > 0 {
			continue
		}
		var kbFallback []*types.SearchResult
		for _, sr := range allSearchResults {
			if sr == nil || sr.KnowledgeBaseID != kbID || isResultSupersededOrQuarantined(sr) {
				continue
			}
			if sr.ID != "" {
				if _, dup := seenChunk[sr.ID]; dup {
					continue
				}
			}
			kbFallback = append(kbFallback, sr)
		}
		sort.SliceStable(kbFallback, func(i, j int) bool {
			return kbFallback[i].Score > kbFallback[j].Score
		})
		limit := min(perKBFloor, len(kbFallback))
		for i := 0; i < limit; i++ {
			r := kbFallback[i]
			pool = append(pool, r)
			if r.ID != "" {
				seenChunk[r.ID] = struct{}{}
			}
			kbCountInPool[kbID]++
		}
	}

	if len(pool) <= topK {
		return pool
	}

	// Reserve up to perKBFloor top-scoring chunks from each represented bridged KB.
	presentKBs := make([]string, 0, len(decision.SelectedKBIDs))
	for _, kbID := range decision.SelectedKBIDs {
		if kbCountInPool[kbID] > 0 {
			presentKBs = append(presentKBs, kbID)
		}
	}
	if len(presentKBs) < 2 {
		picks := SelectDPPDiverse(ctx, pool, min(topK, len(pool)), maxSamePage)
		out := make([]*types.SearchResult, 0, len(picks))
		for _, idx := range picks {
			out = append(out, pool[idx])
		}
		return out
	}

	floor := max(1, min(3, topK/len(presentKBs)))
	pickedIdx := make(map[int]struct{}, topK)
	out := make([]*types.SearchResult, 0, topK)
	pageCounts := make(map[string]int, topK)

	for _, kbID := range presentKBs {
		taken := 0
		for i, r := range pool {
			if taken >= floor || len(out) >= topK {
				break
			}
			if r == nil || r.KnowledgeBaseID != kbID {
				continue
			}
			if _, used := pickedIdx[i]; used {
				continue
			}
			pk := resultPageKey(r)
			if maxSamePage > 0 && pk != "" && pageCounts[pk] >= maxSamePage {
				continue
			}
			pickedIdx[i] = struct{}{}
			out = append(out, r)
			if pk != "" {
				pageCounts[pk]++
			}
			taken++
		}
	}

	// Fill remaining slots with DPP-diverse selections over unpicked candidates.
	remainingSlots := topK - len(out)
	if remainingSlots > 0 {
		remaining := make([]*types.SearchResult, 0, len(pool)-len(pickedIdx))
		for i, r := range pool {
			if _, used := pickedIdx[i]; !used {
				remaining = append(remaining, r)
			}
		}
		dppPicks := SelectDPPDiverse(ctx, remaining, min(remainingSlots, len(remaining)), maxSamePage)
		for _, idx := range dppPicks {
			out = append(out, remaining[idx])
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Score > out[j].Score
	})
	return out
}
