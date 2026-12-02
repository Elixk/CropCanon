package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiEvidenceKnowledge struct {
	interfaces.KnowledgeService
	docs map[string]*types.Knowledge
}

func (k wikiEvidenceKnowledge) GetKnowledgeBatch(_ context.Context, _ uint64, ids []string) ([]*types.Knowledge, error) {
	var out []*types.Knowledge
	for _, id := range ids {
		if doc := k.docs[id]; doc != nil {
			out = append(out, doc)
		}
	}
	return out, nil
}

func TestWikiEvidenceRequiresEverySourceAndOmitsNeighborSummaries(t *testing.T) {
	page := &types.WikiPage{ID: "page", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/cane", Content: "甘蔗蔗糖分14%。", SourceRefs: types.StringArray{"doc|Allowed"}, OutLinks: types.StringArray{"concept/private"}}
	neighbor := &types.WikiPage{ID: "other", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/private", Summary: "private neighbor fact"}
	wiki := &fakeWikiPageService{pages: map[string]*types.WikiPage{wikiPageKey("kb", page.Slug): page, wikiPageKey("kb", neighbor.Slug): neighbor}}
	knowledge := wikiEvidenceKnowledge{docs: map[string]*types.Knowledge{"doc": {ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}, "other": {ID: "other", TenantID: 1, KnowledgeBaseID: "kb"}}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, KnowledgeIDs: []string{"doc"}}}
	ctx := WithEvidenceScope(WithEvidenceCollection(WithExcludedDocuments(context.Background(), nil)), targets)
	tool := NewWikiReadPageTool(wiki, knowledge, NewWikiScopesFromSearchTargets(targets, []string{"kb"}), nil)
	args := json.RawMessage(`{"slugs":["concept/cane"]}`)
	result, err := tool.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.NotContains(t, result.Output, neighbor.Summary)
	require.Len(t, result.Evidence, 1)
	require.Equal(t, page.Content, result.Evidence[0].Content)
	require.Equal(t, []string{wikiPageKey("kb", page.Slug)}, wiki.getCalls)
	page.SourceRefs = append(page.SourceRefs, "other|Outside selected documents")
	result, err = tool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, result.Evidence)
}

func TestWikiEvidenceFingerprintBindsMetadataAndVersion(t *testing.T) {
	p := &types.WikiPage{Content: "unchanged body", Summary: "original", Version: 1}
	hash := wikiEvidenceFingerprint(p)
	p.Summary = "changed summary"
	require.NotEqual(t, hash, wikiEvidenceFingerprint(p))
}

func TestWikiTitleOnlyHitRetainsReplayAuthorizationWithoutInventingPassage(t *testing.T) {
	p := &types.WikiPage{ID: "page", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/needle", Title: "needle", Content: "unrelated body", Summary: "private summary", Version: 1}
	wiki := &fakeWikiPageService{searchResults: map[string][]*types.WikiPage{"kb": {p}}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	ctx := WithEvidenceScope(WithEvidenceCollection(context.Background()), targets)
	tool := NewWikiSearchTool(wiki, nil, NewWikiScopesFromSearchTargets(targets, []string{"kb"}), NewWikiRouteResolver())
	r, err := tool.Execute(ctx, json.RawMessage(`{"queries":["needle"]}`))
	require.NoError(t, err)
	require.True(t, r.Success, r.Error)
	require.Contains(t, r.Output, p.Summary)
	require.Len(t, r.Evidence, 1)
	require.Empty(t, r.Evidence[0].Content)
	require.Equal(t, wikiEvidenceFingerprint(p), r.Evidence[0].Metadata["wiki_content_sha256"])
}

type evidenceIndexWiki struct {
	*fakeWikiPageService
	view *types.WikiIndexResponse
}

func (w evidenceIndexWiki) GetIndexView(context.Context, string, []string, int, string) (*types.WikiIndexResponse, error) {
	return w.view, nil
}

func TestWikiIndexFiltersEachSourceAndDoesNotCiteAggregateText(t *testing.T) {
	index := &types.WikiPage{ID: "index-id", TenantID: 1, KnowledgeBaseID: "kb", Slug: "index", PageType: types.WikiPageTypeIndex, Title: "legacy private title", Content: "legacy private intro", OutLinks: types.StringArray{"concept/private"}}
	index.Aliases = types.StringArray{"private alias"}
	index.InLinks = types.StringArray{"private-incoming"}
	good := &types.WikiPage{ID: "good", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/good", PageType: types.WikiPageTypeConcept, Title: "Current allowed title", Summary: "Allowed summary", SourceRefs: types.StringArray{"allowed|Source"}}
	bad := &types.WikiPage{ID: "bad", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/private", PageType: types.WikiPageTypeConcept, Title: "Quarantined title", Summary: "Quarantined summary", SourceRefs: types.StringArray{"risk|Source"}}
	wiki := evidenceIndexWiki{fakeWikiPageService: &fakeWikiPageService{pages: map[string]*types.WikiPage{wikiPageKey("kb", "index"): index, wikiPageKey("kb", good.Slug): good, wikiPageKey("kb", bad.Slug): bad}}, view: &types.WikiIndexResponse{Intro: "unscoped generated intro", Groups: []types.WikiIndexGroup{{Type: types.WikiPageTypeConcept, Total: 999, Items: []types.WikiIndexEntry{{Slug: good.Slug, Title: "stale title", Summary: "stale summary"}, {Slug: bad.Slug}}}}}}
	knowledge := wikiEvidenceKnowledge{docs: map[string]*types.Knowledge{"allowed": {ID: "allowed", TenantID: 1, KnowledgeBaseID: "kb"}, "risk": {ID: "risk", TenantID: 1, KnowledgeBaseID: "kb", Metadata: types.JSON(`{"parse_risk":true}`)}}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	ctx := WithEvidenceScope(WithEvidenceCollection(context.Background()), targets)
	tool := NewWikiReadPageTool(wiki, knowledge, NewWikiScopesFromSearchTargets(targets, []string{"kb"}), nil)
	r, err := tool.Execute(ctx, json.RawMessage(`{"slugs":["index"]}`))
	require.NoError(t, err)
	require.True(t, r.Success, r.Error)
	require.Contains(t, r.Output, good.Title)
	for _, forbidden := range []string{index.Title, index.Content, wiki.view.Intro, "stale summary", bad.Title, bad.Summary, "999", "private alias", "private-incoming", bad.Slug} {
		require.NotContains(t, r.Output, forbidden)
	}
	data, err := json.Marshal(r.Data)
	require.NoError(t, err)
	require.NotContains(t, string(data), bad.Slug)
	require.NotContains(t, string(data), "private-incoming")
	require.Contains(t, string(data), good.Slug)
	require.Empty(t, r.Evidence)
	require.Len(t, r.ReplayEvidence, 2)
	require.Equal(t, "2", r.ReplayEvidence[0].Metadata["index_navigation_version"])
}

func TestWikiSearchDoesNotExposeAggregateIndex(t *testing.T) {
	index := &types.WikiPage{ID: "index", TenantID: 1, KnowledgeBaseID: "kb", Slug: "index", PageType: types.WikiPageTypeIndex, Title: "needle index", Content: "needle private aggregate", Summary: "private summary"}
	page := &types.WikiPage{ID: "page", TenantID: 1, KnowledgeBaseID: "kb", Slug: "concept/needle", PageType: types.WikiPageTypeConcept, Title: "needle", Content: "needle public content"}
	wiki := &fakeWikiPageService{searchResults: map[string][]*types.WikiPage{"kb": {index, page}}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	ctx := WithEvidenceScope(WithEvidenceCollection(context.Background()), targets)
	tool := NewWikiSearchTool(wiki, nil, NewWikiScopesFromSearchTargets(targets, []string{"kb"}), nil)
	r, err := tool.Execute(ctx, json.RawMessage(`{"queries":["needle"],"limit":1}`))
	require.NoError(t, err)
	require.True(t, r.Success, r.Error)
	require.NotContains(t, r.Output, "private")
	require.Contains(t, r.Output, page.Content)
	require.Len(t, r.Evidence, 1)
	require.Equal(t, "wiki:page", r.Evidence[0].ID)
}
