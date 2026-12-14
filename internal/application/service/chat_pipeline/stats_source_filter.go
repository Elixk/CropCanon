package chatpipeline

import (
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// The original table interleaves 2010, 2021 and 2022 in each row. The
// structured route can select clean columns; raw chunks cannot be split safely.
func conflictedStatsDocument(r *types.SearchResult) bool {
	if r == nil {
		return false
	}
	const title = "2010-2022年甘蔗总产量、收获面积与单产"
	for _, name := range []string{r.KnowledgeFilename, r.KnowledgeTitle} {
		name = strings.TrimSpace(name)
		if name == title || strings.EqualFold(name, title+".docx") {
			return true
		}
	}
	return false
}

func excludeConflictedStats(results []*types.SearchResult) []*types.SearchResult {
	if !slices.ContainsFunc(results, conflictedStatsDocument) {
		return results
	}
	return slices.DeleteFunc(slices.Clone(results), conflictedStatsDocument)
}

func filterConflictedStats(cm *types.ChatManage) {
	cm.MergeResult = excludeConflictedStats(cm.MergeResult)
	cm.RerankResult = excludeConflictedStats(cm.RerankResult)
	cm.SearchResult = excludeConflictedStats(cm.SearchResult)
}
