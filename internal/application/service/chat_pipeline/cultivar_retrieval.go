package chatpipeline

import (
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/types"
)

// Use a registered alias only for a single sugarcane cultivar and metric.
// Keep the user's region, year and qualifiers in the supplemental query.
func cultivarLookup(cm *types.ChatManage) (string, string) {
	if cm.AuditMode || !cm.VerificationEnabled() || cm.RerankModelID == "" || cm.WebSearchEnabled {
		return "", ""
	}
	if d, ok := cm.DomainRouteDecision.(*router.RouteDecision); ok && d != nil && d.Mode == router.RouteModeCrossCropBridge {
		return "", ""
	}
	code := verifier.SucroseCultivar(cm.Query)
	if code == "" {
		return "", ""
	}
	q := strings.TrimSpace(cm.RewriteQuery)
	if q == "" || q != strings.TrimSpace(cm.Query) {
		return "", ""
	}
	cat := taxonomy.DefaultCatalog()
	if crops := cat.DetectCrops(q).AllCrops; len(crops) != 1 || crops[0] != "sugarcane" {
		return "", ""
	}
	entries, hits := cat.MatchText(q)
	for i, e := range entries {
		if e.Category == taxonomy.CategoryCultivar && e.Crop == "sugarcane" && e.Canonical == code {
			if !strings.EqualFold(hits[i], code) {
				q = strings.ReplaceAll(q, hits[i], code)
			}
			if !strings.Contains(strings.ToLower(q), "sucrose content") {
				q += " sucrose content"
			}
			return code, q
		}
	}
	return "", ""
}

func cultivarMeasurement(code string, h *types.SearchResult) bool {
	return h != nil && h.KnowledgeBaseID != "" && verifier.HasSucroseMeasurement(code, h.Content)
}

func preserveCultivarMeasurement(cm *types.ChatManage, picks, ranked []*types.SearchResult) {
	if len(picks) < 2 {
		return
	}
	code, _ := cultivarLookup(cm)
	match := func(h *types.SearchResult) bool { return cultivarMeasurement(code, h) }
	if code == "" || slices.ContainsFunc(picks, match) {
		return
	}
	for _, h := range ranked {
		if !match(h) {
			continue
		}
		page := resultPageKey(h)
		count := 0
		for _, old := range picks[:len(picks)-1] {
			if page != "" && resultPageKey(old) == page {
				count++
			}
		}
		if count < DefaultMaxSamePageInTopK {
			picks[len(picks)-1] = h
			return
		}
	}
}
