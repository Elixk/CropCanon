package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func wikiSourceAvailable(ctx context.Context, page *types.WikiPage, knowledge interfaces.KnowledgeService) bool {
	if page == nil {
		return false
	}
	if _, cropScope := ctx.Value(excludedDocumentsKey{}).([]string); !cropScope && !collectEvidence(ctx) {
		return true
	}
	if targets, ok := ctx.Value(evidenceTargetsKey{}).(types.SearchTargets); ok && targets.GetTenantIDForKB(page.KnowledgeBaseID) != page.TenantID {
		return false
	}
	ids := page.SourceKnowledgeIDs()
	if len(ids) > 64 {
		return false
	}
	var docs []*types.Knowledge
	if len(ids) > 0 {
		if knowledge == nil {
			return false
		}
		var err error
		docs, err = knowledge.GetKnowledgeBatch(ctx, page.TenantID, ids)
		if err != nil || len(docs) != len(ids) {
			return false
		}
	}
	byID := make(map[string]*types.Knowledge, len(docs))
	for _, doc := range docs {
		if doc != nil {
			byID[doc.ID] = doc
		}
	}
	for _, id := range ids {
		if excludedDocument(ctx, id) {
			return false
		}
		k := byID[id]
		if k == nil || k.TenantID != page.TenantID {
			return false
		}
		if targets, ok := ctx.Value(evidenceTargetsKey{}).(types.SearchTargets); ok {
			if _, err := authorizeLoadedKnowledge(ctx, targets, k, knowledge); err != nil {
				return false
			}
		}
		if !types.AuditModeFromContext(ctx) && quarantine.EvaluateFromReadMetadata(k.GetMetadata()).ParseRisk {
			return false
		}
	}
	return true
}

func wikiPageEvidence(page *types.WikiPage, kbID, body string) *types.SearchResult {
	return &types.SearchResult{ID: "wiki:" + page.ID, KnowledgeID: page.ID, KnowledgeBaseID: kbID,
		KnowledgeTitle: page.Title, Content: body, KnowledgeSource: "wiki://" + kbID + "/" + page.Slug, Score: 1,
		Metadata: map[string]string{"source_type": "wiki", "wiki_slug": page.Slug,
			"wiki_version": strconv.Itoa(page.Version), "wiki_content_sha256": wikiEvidenceFingerprint(page)},
	}
}

func wikiEvidenceFingerprint(page *types.WikiPage) string {
	// A saved tool body includes metadata and source/link labels as well as
	// Markdown. Bind all of those to the same revision when authorizing replay.
	data, _ := json.Marshal(page)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func ValidateWikiEvidence(ctx context.Context, targets types.SearchTargets, source *types.SearchResult,
	wiki interfaces.WikiPageService, knowledge interfaces.KnowledgeService,
) error {
	ctx = WithEvidenceScope(ctx, targets)
	if source == nil || wiki == nil || !strings.HasPrefix(source.ID, "wiki:") {
		return fmt.Errorf("Wiki evidence is unavailable")
	}
	page, err := wiki.GetPageByID(ctx, strings.TrimPrefix(source.ID, "wiki:"))
	if err != nil || page == nil || page.KnowledgeBaseID != source.KnowledgeBaseID || page.TenantID != targets.GetTenantIDForKB(page.KnowledgeBaseID) || !wikiSourceAvailable(ctx, page, knowledge) {
		return fmt.Errorf("Wiki evidence is no longer accessible")
	}
	if source.Metadata["wiki_version"] != strconv.Itoa(page.Version) || source.Metadata["wiki_content_sha256"] != wikiEvidenceFingerprint(page) {
		return fmt.Errorf("Wiki evidence changed")
	}
	if page.PageType == types.WikiPageTypeIndex && source.Metadata["index_navigation_version"] != "2" {
		return fmt.Errorf("legacy aggregate Wiki index lacks per-page replay authorization")
	}
	for _, scope := range NewWikiScopesFromSearchTargets(targets, []string{page.KnowledgeBaseID}) {
		if ok, err := WikiPageInScope(ctx, page, scope, knowledge); err == nil && ok {
			return nil
		}
	}
	return fmt.Errorf("Wiki evidence is outside current scope")
}

// The old Intro and totals were synthesized across the whole KB and have no
// per-source provenance. Preserve navigation using individually authorized
// current rows, never promote their summaries to factual answer evidence.
func scopedWikiIndex(ctx context.Context, view *types.WikiIndexResponse, kbID string, scopes []WikiScope,
	wiki interfaces.WikiPageService, knowledge interfaces.KnowledgeService, budget *int,
) (*types.WikiIndexResponse, []*types.SearchResult) {
	filtered := &types.WikiIndexResponse{Intro: "Authorized page sample. Use wiki_search for further scoped discovery."}
	var proofs []*types.SearchResult
	for _, group := range view.Groups {
		safe := types.WikiIndexGroup{Type: group.Type}
		for _, item := range group.Items {
			if *budget <= 0 {
				break
			}
			*budget--
			p, err := wiki.GetPageBySlug(ctx, kbID, item.Slug)
			if err != nil || p == nil || p.KnowledgeBaseID != kbID || !wikiSourceAvailable(ctx, p, knowledge) {
				continue
			}
			allowed := false
			for _, scope := range scopes {
				if ok, err := WikiPageInScope(ctx, p, scope, knowledge); err == nil && ok {
					allowed = true
					break
				}
			}
			if !allowed || p.PageType == types.WikiPageTypeIndex {
				continue
			}
			safe.Items = append(safe.Items, types.WikiIndexEntry{Slug: p.Slug, Title: p.Title, Summary: p.Summary})
			proofs = append(proofs, wikiPageEvidence(p, kbID, ""))
		}
		safe.Total = int64(len(safe.Items))
		if safe.Total > 0 {
			filtered.Groups = append(filtered.Groups, safe)
		}
	}
	return filtered, proofs
}
