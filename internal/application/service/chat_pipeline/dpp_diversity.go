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
