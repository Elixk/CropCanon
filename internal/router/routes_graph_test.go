package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type stubRouterKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *stubRouterKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

type stubRouterGraphRepo struct {
	calls      int
	lastKB     string
	candidates *types.GraphSearchCandidates
}

func (r *stubRouterGraphRepo) SearchGraph(_ context.Context, ns types.NameSpace, _ string) (*types.GraphSearchCandidates, error) {
	r.calls++
	r.lastKB = ns.KnowledgeBase
	return r.candidates, nil
}

func TestGraphSearchRouteCapability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	r := gin.New()
	RegisterGraphSearchRoutes(r.Group("/api/v1"), &handler.GraphSearchHandler{}, g)
	g.assertAPIKeyPoliciesMatchRoutes(r)

	for _, path := range []string{
		"/api/v1/knowledge-bases/:id/graph-search",
		"/api/v1/knowledge-bases/:id/graph-insights",
		"/api/v1/graph-insights",
	} {
		policy := mustLookupAPIKeyPolicy(t, g, http.MethodPost, path)
		require.True(t, policy.RequireFullAccess, path)
		require.True(t, policyHasCapability(policy, types.APIKeyCapabilityRetrieve), path)
		require.False(t, policyHasCapability(policy, types.APIKeyCapabilityChat), path)
		require.False(t, policyHasCapability(policy, types.APIKeyCapabilityIngest), path)
		require.False(t, policyHasCapability(policy, types.APIKeyCapabilityManageKnowledgeBases), path)
	}
	require.Len(t, r.Routes(), 3)
	for _, ri := range r.Routes() {
		require.Equal(t, http.MethodPost, ri.Method)
	}
}

func TestGraphInsightsProductionRoutes_TenantAccessAndSnapshotRepo(t *testing.T) {
	kbs := map[string]*types.KnowledgeBase{
		"kb-allowed": {
			ID:            "kb-allowed",
			TenantID:      1,
			ExtractConfig: &types.ExtractConfig{Enabled: true},
			IndexingStrategy: types.IndexingStrategy{
				GraphEnabled: true,
			},
		},
		"kb-other": {
			ID:            "kb-other",
			TenantID:      1,
			ExtractConfig: &types.ExtractConfig{Enabled: true},
			IndexingStrategy: types.IndexingStrategy{
				GraphEnabled: true,
			},
		},
		"kb-victim": {
			ID:            "kb-victim",
			TenantID:      999,
			ExtractConfig: &types.ExtractConfig{Enabled: true},
			IndexingStrategy: types.IndexingStrategy{
				GraphEnabled: true,
			},
		},
	}

	graphRepo := &stubRouterGraphRepo{
		candidates: &types.GraphSearchCandidates{
			Graph: &types.GraphData{
				Node: []*types.GraphNode{
					{ID: "n1", KnowledgeID: "doc", Name: "ROC22", Attributes: []string{"type:Cultivar"}, Chunks: []string{"c1"}},
					{ID: "n2", KnowledgeID: "doc", Name: "蔗糖分", Attributes: []string{"type:Trait"}, Chunks: []string{"c1"}},
					{ID: "n3", KnowledgeID: "doc", Name: "UnknownAuthor", Attributes: []string{"type:Person"}, Chunks: []string{"c1"}},
					{ID: "n4", KnowledgeID: "risk-doc", Name: "QUARANTINED", Attributes: []string{"type:Cultivar"}, Chunks: []string{"c2"}},
				},
				Relation: []*types.GraphRelation{
					{ID: "r1", SourceID: "n1", TargetID: "n2", Type: "HAS_TRAIT"},
				},
			},
		},
	}

	kbSvc := &stubRouterKBService{kbs: kbs}
	kbHandler := handler.NewKnowledgeBaseHandler(nil, kbSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	graphHandler := handler.NewGraphSearchHandlerWithRepo(kbHandler, nil, graphRepo, nil)

	kbLookup := &stubWikiKBLookup{kbs: kbs}
	engine := newKBRouteTestEngine(t, 1, kbLookup, nil, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterGraphRoutes(r, graphHandler, guards)
	})

	// 1. Cross-tenant KB on path route -> 403 Forbidden, graphRepo untouched.
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb-victim/graph-insights", strings.NewReader(`{}`))
	req1.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusForbidden, rec1.Code, rec1.Body.String())
	require.Zero(t, graphRepo.calls)

	// 2. Cross-tenant KB on body route (/api/v1/graph-insights) -> 403 Forbidden, graphRepo untouched.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/graph-insights", strings.NewReader(`{"knowledge_base_id":"kb-victim"}`))
	req2.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusForbidden, rec2.Code, rec2.Body.String())
	require.Zero(t, graphRepo.calls)

	// Missing source validation must fail before reading the graph.
	recMissing := httptest.NewRecorder()
	engine.ServeHTTP(recMissing, httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb-allowed/graph-insights", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusServiceUnavailable, recMissing.Code)
	require.Zero(t, graphRepo.calls)

	// Exercise production SQL evidence filtering, not a mock of its answer.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))
	for _, id := range []string{"doc", "risk-doc"} {
		knowledge := &types.Knowledge{ID: id, TenantID: 1, KnowledgeBaseID: "kb-allowed", EnableStatus: "enabled", ParseStatus: types.ParseStatusCompleted}
		if id == "risk-doc" {
			knowledge.Metadata = types.JSON(`{"parse_risk":true}`)
		}
		require.NoError(t, db.Create(knowledge).Error)
	}
	for i, docID := range []string{"doc", "risk-doc"} {
		id := []string{"c1", "c2"}[i]
		require.NoError(t, db.Create(&types.Chunk{ID: id, TenantID: 1, KnowledgeBaseID: "kb-allowed", KnowledgeID: docID, IsEnabled: true, IndexStatus: "ready"}).Error)
	}
	graphHandler.WithEvidenceRepository(apprepo.NewGraphSearchEvidenceRepository(db))

	// 3. Authorized KB -> live snapshot, no quarantined source, one non-ontology Person dropped.
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb-allowed/graph-insights", strings.NewReader(`{}`))
	req3.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec3, req3)
	require.Equal(t, http.StatusOK, rec3.Code, rec3.Body.String())
	require.Equal(t, 1, graphRepo.calls)
	require.Equal(t, "kb-allowed", graphRepo.lastKB)
	require.Contains(t, rec3.Body.String(), `"dropped_nodes":1`)
	require.Contains(t, rec3.Body.String(), `"ROC22"`)
	require.NotContains(t, rec3.Body.String(), "QUARANTINED")

	// 4. Scoped API key restricted to kb-allowed cannot query kb-other -> 403 Forbidden.
	scopedEngine := newKBRouteTestEngine(t, 1, kbLookup, &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityRetrieve)},
	}, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterGraphRoutes(r, graphHandler, guards)
	})
	rec4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb-other/graph-insights", strings.NewReader(`{}`))
	req4.Header.Set("Content-Type", "application/json")
	scopedEngine.ServeHTTP(rec4, req4)
	require.Equal(t, http.StatusForbidden, rec4.Code, rec4.Body.String())
}
