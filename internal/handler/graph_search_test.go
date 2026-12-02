package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/cropcanon/graphinsights"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestGraphInsightsRejectsStructuralAndTrailingPayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.POST("/insights", NewGraphSearchHandler(nil, nil).AnalyzeAgronomicInsights)
	for _, body := range []string{`{} {}`, `{"unknown":true}`, `{"top_k":101}`, `{"nodes":[` + strings.Repeat(`{},`, 512) + `{}]}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/insights", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
	require.Error(t, (AgronomicGraphInsightsRequest{Passages: []graphinsights.PassageDocument{{Entities: make([]graphinsights.OntologyNode, 2049)}}}).validateBudget())
}

type graphSearchHandlerServiceStub struct {
	calls int
	req   types.GraphSearchRequest
	kb    *types.KnowledgeBase
	grant bool
	err   error
}

func (s *graphSearchHandlerServiceStub) Search(
	ctx context.Context, kb *types.KnowledgeBase, req types.GraphSearchRequest,
) (*types.GraphSearchResult, error) {
	s.calls++
	s.req, s.kb = req, kb
	s.grant = access.HasKBGrant(ctx, kb.ID, kb.TenantID, types.OrgRoleViewer)
	return &types.GraphSearchResult{
		KnowledgeBaseID: kb.ID, Query: req.Query,
		Entities: []types.GraphSearchEntity{}, Relationships: []types.GraphSearchRelation{},
		SourceChunks: []types.GraphSearchSourceChunk{},
	}, s.err
}

func graphSearchHandlerRouter(
	kbService interfaces.KnowledgeBaseService, shares interfaces.KBShareService,
	svc interfaces.GraphSearchService, caller uint64, scope *types.TenantAPIKeyScope,
	agents ...interfaces.AgentShareService,
) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), caller)
		c.Set(types.UserIDContextKey.String(), "reader")
		if scope != nil {
			c.Request = c.Request.WithContext(types.WithTenantAPIKeyScope(c.Request.Context(), *scope))
		}
		c.Next()
	})
	kbHandler := &KnowledgeBaseHandler{service: kbService, kbShareService: shares}
	if len(agents) > 0 {
		kbHandler.agentShareService = agents[0]
	}
	h := NewGraphSearchHandler(kbHandler, svc)
	r.POST("/knowledge-bases/:id/graph-search", h.Search)
	return r
}

func graphSearchHandlerKB(owner uint64) *stubKBOnlyService {
	return &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: id, TenantID: owner}, nil
	}}
}

func TestGraphSearchHandlerValidation(t *testing.T) {
	for name, body := range map[string]string{
		"empty":            "",
		"missing query":    `{}`,
		"null root":        `null`,
		"query whitespace": `{"query":"   "}`,
		"wrong query type": `{"query":1}`,
		"unknown field":    `{"query":"Acme","tenant_id":7}`,
		"trailing object":  `{"query":"Acme"} {}`,
		"fractional limit": `{"query":"Acme","max_nodes":1.5}`,
		"negative limit":   `{"query":"Acme","max_source_chunks":-1}`,
		"excessive limit":  `{"query":"Acme","max_relations":201}`,
		"long query":       `{"query":"` + strings.Repeat("中", 513) + `"}`,
		"large body":       `{"query":"Acme"}` + strings.Repeat(" ", 8192),
	} {
		t.Run(name, func(t *testing.T) {
			svc := &graphSearchHandlerServiceStub{}
			w := httptest.NewRecorder()
			graphSearchHandlerRouter(graphSearchHandlerKB(1), nil, svc, 1, nil).
				ServeHTTP(w, httptest.NewRequest(http.MethodPost,
					"/knowledge-bases/kb/graph-search", strings.NewReader(body)))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Zero(t, svc.calls)
			require.Contains(t, w.Body.String(), `"code":1000`)
		})
	}
}

func TestGraphSearchHandlerSharedAccessAndErrors(t *testing.T) {
	shares := &handlerKBShareStub{}
	svc := &graphSearchHandlerServiceStub{}
	r := graphSearchHandlerRouter(graphSearchHandlerKB(7), shares, svc, 1, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb/graph-search",
		strings.NewReader(`{"query":" Acme "}`)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.grant, "the service receives the exact KB read grant")
	require.Equal(t, uint64(7), svc.kb.TenantID)
	require.Equal(t, uint64(1), shares.caller)
	require.Equal(t, "Acme", svc.req.Query)
	require.Equal(t, 50, svc.req.MaxNodes)

	svc.err = apperrors.NewServiceUnavailableError("graph unavailable")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb/graph-search",
		strings.NewReader(`{"query":"Acme"}`)))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.NotContains(t, w.Body.String(), `"entities"`, "errors never expose partial results")
}

func TestGraphSearchHandlerDeniesBeforeQuery(t *testing.T) {
	for _, tt := range []struct {
		name      string
		caller    uint64
		scope     *types.TenantAPIKeyScope
		kbService interfaces.KnowledgeBaseService
		status    int
	}{
		{name: "unauthenticated", caller: 0, kbService: graphSearchHandlerKB(1), status: 401},
		{name: "unshared KB", caller: 1, kbService: graphSearchHandlerKB(7), status: 403},
		{
			name: "key outside allow list", caller: 1, kbService: graphSearchHandlerKB(1), status: 403,
			scope: &types.TenantAPIKeyScope{KnowledgeBaseIDs: types.StringArray{"other"}},
		},
		{
			name: "missing KB", caller: 1, status: 404,
			kbService: &stubKBOnlyService{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
				return nil, repository.ErrKnowledgeBaseNotFound
			}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &graphSearchHandlerServiceStub{}
			r := graphSearchHandlerRouter(tt.kbService, nil, svc, tt.caller, tt.scope)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb/graph-search",
				strings.NewReader(`{"query":"Acme"}`)))
			require.Equal(t, tt.status, w.Code, w.Body.String())
			require.Zero(t, svc.calls)
		})
	}
}

type graphSearchAgentStub struct {
	interfaces.AgentShareService
	config types.CustomAgentConfig
	owner  uint64
}

func (s *graphSearchAgentStub) GetSharedAgentForTenant(
	context.Context, uint64, types.TenantRole, string, ...uint64,
) (*types.CustomAgent, error) {
	return &types.CustomAgent{ID: "shared", TenantID: s.owner, Config: s.config}, nil
}

func TestGraphSearchHandlerSharedAgentScope(t *testing.T) {
	for _, tt := range []struct {
		name, mode string
		kbs        []string
		owner      uint64
		status     int
	}{
		{"selected KB", "selected", []string{"kb"}, 7, 200},
		{"none is not all", "none", nil, 7, 403},
		{"empty selected is not all", "selected", nil, 7, 403},
		{"another selection", "selected", []string{"other"}, 7, 403},
		{"all in another owner", "all", nil, 8, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &graphSearchHandlerServiceStub{}
			agent := &graphSearchAgentStub{
				owner:  tt.owner,
				config: types.CustomAgentConfig{KBSelectionMode: tt.mode, KnowledgeBases: tt.kbs},
			}
			r := graphSearchHandlerRouter(graphSearchHandlerKB(7), nil, svc, 1, nil, agent)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost,
				"/knowledge-bases/kb/graph-search?agent_id=shared", strings.NewReader(`{"query":"Acme"}`)))
			require.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.status == http.StatusOK {
				require.Equal(t, 1, svc.calls)
				require.True(t, svc.grant)
			} else {
				require.Zero(t, svc.calls)
			}
		})
	}
}

func TestGraphSearchHandler_AnalyzeAgronomicInsightsAndPPR(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewGraphSearchHandler(nil, nil)
	r.POST("/api/v1/graph-insights", h.AnalyzeAgronomicInsights)

	payload := `{
		"nodes": [
			{"title": "甘蔗", "type": "Crop"},
			{"title": "新台糖22号", "type": "Cultivar"},
			{"title": "蔗糖分", "type": "Trait"},
			{"title": "ScSPS1", "type": "GeneQTL"},
			{"title": "水肥一体化滴灌", "type": "AgronomyPractice"},
			{"title": "广西崇左蔗区", "type": "RegionPolicy"},
			{"title": "InvalidPerson", "type": "Person"}
		],
		"edges": [
			{"source": "新台糖22号", "target": "蔗糖分", "type": "HAS_TRAIT", "weight": 3.0},
			{"source": "新台糖22号", "target": "ScSPS1", "type": "ASSOCIATED_WITH_GENE", "weight": 2.5},
			{"source": "水肥一体化滴灌", "target": "广西崇左蔗区", "type": "APPLIED_TO", "weight": 2.5},
			{"source": "新台糖22号", "target": "甘蔗", "type": "INVALID_REL", "weight": 1.0}
		],
		"passages": [
			{
				"passage_id": "p1",
				"document_id": "d1",
				"content": "新台糖22号（ROC22）蔗糖分受 ScSPS1 调控。",
				"entities": [{"title": "新台糖22号", "type": "Cultivar"}, {"title": "ScSPS1", "type": "GeneQTL"}],
				"relations": [{"source": "新台糖22号", "target": "ScSPS1", "type": "ASSOCIATED_WITH_GENE", "weight": 2.0}]
			},
			{
				"passage_id": "p2",
				"document_id": "d2",
				"content": "In ROC22, drip fertigation (水肥一体化滴灌) enhances ScSPS1 expression.",
				"entities": [{"title": "ROC22", "type": "Cultivar"}, {"title": "水肥一体化滴灌", "type": "AgronomyPractice"}],
				"relations": [{"source": "水肥一体化滴灌", "target": "ROC22", "type": "APPLIED_TO", "weight": 2.2}]
			}
		],
		"query": "新台糖22号 滴灌调控",
		"top_k": 5
	}`

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/graph-insights", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"dropped_nodes":1`)
	require.Contains(t, w.Body.String(), `"dropped_edges":1`)
	require.Contains(t, w.Body.String(), `"research_gaps"`)
	require.Contains(t, w.Body.String(), `"passage_id":"p2"`)
}

type graphInsightsRepoStub struct {
	candidates *types.GraphSearchCandidates
}

func (g *graphInsightsRepoStub) SearchGraph(context.Context, types.NameSpace, string) (*types.GraphSearchCandidates, error) {
	return g.candidates, nil
}

type graphInsightsEvidenceStub struct {
	chunks []types.GraphSearchSourceChunk
}

func (e *graphInsightsEvidenceStub) GetGraphSourceChunks(context.Context, uint64, string, []string) ([]types.GraphSearchSourceChunk, error) {
	return e.chunks, nil
}

func TestGraphSearchHandler_KBGraphPrunesDisabledChunksExposesTruncationAndDropsPersonTag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "reader")
		c.Next()
	})
	kbSvc := &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{
			ID:               id,
			TenantID:         1,
			IndexingStrategy: types.IndexingStrategy{GraphEnabled: true},
			ExtractConfig:    &types.ExtractConfig{Enabled: true},
		}, nil
	}}
	graphRepo := &graphInsightsRepoStub{
		candidates: &types.GraphSearchCandidates{
			TruncationReasons: []string{"max_seed_nodes"},
			Graph: &types.GraphData{
				Node: []*types.GraphNode{
					{
						ID:          "n-live",
						Name:        "ROC22",
						KnowledgeID: "doc-live",
						Chunks:      []string{"chk-live"},
						Attributes:  []string{"type:Cultivar", "高糖品种"},
					},
					{
						ID:          "n-disabled",
						Name:        "SecretDisabledTrait",
						KnowledgeID: "doc-disabled",
						Chunks:      []string{"chk-disabled"},
						Attributes:  []string{"type:Trait"},
					},
					{
						ID:          "n-person",
						Name:        "Wei Chen",
						KnowledgeID: "doc-live",
						Chunks:      []string{"chk-live"},
						// Bare Person tag without "type:" prefix must NOT be misclassified via ROC22 keyword!
						Attributes: []string{"Person", "选育了甘蔗品种ROC22"},
					},
				},
				Relation: []*types.GraphRelation{
					{
						ID:       "r-disabled",
						SourceID: "n-live",
						TargetID: "n-disabled",
						Node1:    "ROC22",
						Node2:    "SecretDisabledTrait",
						Type:     "HAS_TRAIT",
					},
				},
			},
		},
	}
	evRepo := &graphInsightsEvidenceStub{
		chunks: []types.GraphSearchSourceChunk{
			{
				ID:              "chk-live",
				TenantID:        1,
				KnowledgeBaseID: "kb-1",
				KnowledgeID:     "doc-live",
				Content:         "ROC22 is a leading sugarcane cultivar.",
			},
		},
	}
	h := NewGraphSearchHandlerWithRepo(&KnowledgeBaseHandler{service: kbSvc}, nil, graphRepo, evRepo)
	r.POST("/knowledge-bases/:id/graph-insights", h.AnalyzeAgronomicInsights)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/graph-insights", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	require.Contains(t, body, `"truncated":true`)
	require.Contains(t, body, `"max_seed_nodes"`)
	require.Contains(t, body, `"ROC22"`)
	require.NotContains(t, body, `"SecretDisabledTrait"`)
	require.NotContains(t, body, `"Wei Chen"`)
	require.Contains(t, body, `"dropped_nodes":1`) // Wei Chen dropped as Person
}

type queryMatchingGraphRepoStub struct {
	mu      sync.Mutex
	queries []string
	graph   *types.GraphData
	matchFn func(query string) *types.GraphData
}

func (g *queryMatchingGraphRepoStub) SearchGraph(_ context.Context, _ types.NameSpace, query string) (*types.GraphSearchCandidates, error) {
	g.mu.Lock()
	g.queries = append(g.queries, query)
	fn := g.matchFn
	graph := g.graph
	g.mu.Unlock()
	if fn != nil {
		graph = fn(query)
	}
	if graph == nil {
		graph = &types.GraphData{}
	}
	return &types.GraphSearchCandidates{Graph: graph}, nil
}

func TestGraphSearchHandler_IncrementalPPRTwoHopRecallAndLouvainCache(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))

	seedDoc := func(id, chunkID, tagID, metadata, content string) {
		require.NoError(t, db.Create(&types.Knowledge{
			ID: id, TenantID: 1, KnowledgeBaseID: "kb-1",
			EnableStatus: "enabled", ParseStatus: types.ParseStatusCompleted,
			Title: id, Metadata: types.JSON(metadata),
		}).Error)
		require.NoError(t, db.Create(&types.Chunk{
			ID: chunkID, TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: id,
			TagID: tagID, Content: content, IsEnabled: true, IndexStatus: "ready",
		}).Error)
	}
	seedDoc("doc-seed", "chk-seed", "", "", "ROC22 is a leading sugarcane cultivar.")
	seedDoc("doc-mid", "chk-mid", "", "", "ScSPS1 regulates sucrose metabolism.")
	seedDoc("doc-new-2hop", "chk-new-2hop", "", `{"parse_risk":false}`, "Field sucrose content measurement.")
	seedDoc("doc-risk-2hop", "chk-risk-2hop", types.DefaultParseRiskTagID, `{"parse_risk":true}`, "Quarantined 2-hop gibberish.")

	kbSvc := &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{
			ID:               id,
			TenantID:         1,
			IndexingStrategy: types.IndexingStrategy{GraphEnabled: true},
			ExtractConfig:    &types.ExtractConfig{Enabled: true},
		}, nil
	}}

	// Initial graph: doc-seed (ROC22) -> doc-mid (ScSPS1).
	baseGraph := &types.GraphData{
		Node: []*types.GraphNode{
			{ID: "n-roc22", Name: "ROC22", KnowledgeID: "doc-seed", Chunks: []string{"chk-seed"}, Attributes: []string{"type:Cultivar"}},
			{ID: "n-gene", Name: "ScSPS1", KnowledgeID: "doc-mid", Chunks: []string{"chk-mid"}, Attributes: []string{"type:GeneQTL"}},
		},
		Relation: []*types.GraphRelation{
			{ID: "r1", SourceID: "n-roc22", TargetID: "n-gene", Type: "ASSOCIATED_WITH_GENE"},
		},
	}

	// Simulate Neo4j 2-hop search returning seed + 1-hop + 2-hop when query matches ROC22 (including via multi-term or synonym query).
	graphWith2Hop := &types.GraphData{
		Node: []*types.GraphNode{
			{ID: "n-roc22", Name: "ROC22", KnowledgeID: "doc-seed", Chunks: []string{"chk-seed"}, Attributes: []string{"type:Cultivar"}},
			{ID: "n-gene", Name: "ScSPS1", KnowledgeID: "doc-mid", Chunks: []string{"chk-mid"}, Attributes: []string{"type:GeneQTL"}},
			{ID: "n-trait", Name: "蔗糖分", KnowledgeID: "doc-new-2hop", Chunks: []string{"chk-new-2hop"}, Attributes: []string{"type:Trait"}},
			{ID: "n-risk", Name: "RiskTrait", KnowledgeID: "doc-risk-2hop", Chunks: []string{"chk-risk-2hop"}, Attributes: []string{"type:Trait"}},
		},
		Relation: []*types.GraphRelation{
			{ID: "r1", SourceID: "n-roc22", TargetID: "n-gene", Type: "ASSOCIATED_WITH_GENE"},
			{ID: "r2", SourceID: "n-gene", TargetID: "n-trait", Type: "HAS_TRAIT"},
			{ID: "r-risk", SourceID: "n-gene", TargetID: "n-risk", Type: "HAS_TRAIT"},
		},
	}

	var activeGraph *types.GraphData = baseGraph
	graphRepo := &queryMatchingGraphRepoStub{
		matchFn: func(q string) *types.GraphData {
			// Only exact seed "ROC22" or empty initial load matches n-roc22, testing multi-term & synonym fallback!
			if q == "" || strings.Contains(q, "ROC22") && !strings.Contains(q, " ") {
				return activeGraph
			}
			return &types.GraphData{}
		},
	}

	h := NewGraphSearchHandlerWithRepo(
		&KnowledgeBaseHandler{service: kbSvc},
		nil,
		graphRepo,
		repository.NewGraphSearchEvidenceRepository(db),
	)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "reader")
		c.Next()
	})
	r.POST("/knowledge-bases/:id/graph-insights", h.AnalyzeAgronomicInsights)

	postInsights := func(body string) (int, AgronomicGraphInsightsResponse) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/graph-insights", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var wrap struct {
			Success bool                           `json:"success"`
			Data    AgronomicGraphInsightsResponse `json:"data"`
		}
		if w.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &wrap))
		}
		return w.Code, wrap.Data
	}

	// Conflicting community flags must return 400 Bad Request.
	badCode, _ := postInsights(`{"skip_communities":true,"include_communities":true}`)
	require.Equal(t, http.StatusBadRequest, badCode)
	require.Equal(t, int64(0), h.LouvainComputeCount())

	// 1. Initial graph community analysis computes Louvain once.
	code, resp1 := postInsights(`{}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, int64(1), h.LouvainComputeCount())
	require.Len(t, resp1.Snapshot.Nodes, 2)

	// 2. Repeated query against unchanged graph hits Louvain cache (compute count stays 1).
	code, resp2 := postInsights(`{"query":"ROC22"}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, int64(1), h.LouvainComputeCount())
	require.Equal(t, int64(1), h.LouvainCacheHits())
	require.NotNil(t, resp2.PPR)
	require.Equal(t, resp1.Louvain.Modularity, resp2.Louvain.Modularity)

	// 3. Add a new 2-hop clean document (+ a quarantined ParseRisk 2-hop doc), then run incremental PPR
	//    with skip_communities=true and a multi-term/synonym query ("新台糖22号 蔗糖调控"):
	//    - Louvain compute count MUST NOT increase (remains 1)
	//    - Clean 2-hop passage chk-new-2hop MUST be recalled & ranked by PPR
	//    - Quarantined 2-hop RiskTrait / chk-risk-2hop MUST remain strictly excluded!
	activeGraph = graphWith2Hop
	code, resp3 := postInsights(`{"query":"新台糖22号 蔗糖调控","skip_communities":true,"top_k":5}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, int64(1), h.LouvainComputeCount(), "incremental PPR must not recompute Louvain")
	require.Empty(t, resp3.Louvain.Communities)
	require.NotNil(t, resp3.PPR)
	require.Zero(t, resp3.PPR.CommunityRecomputes)

	var recalledIDs []string
	var saw2Hop bool
	for _, p := range resp3.PPR.Passages {
		recalledIDs = append(recalledIDs, p.PassageID)
		if p.PassageID == "chk-new-2hop" {
			saw2Hop = true
			require.Greater(t, p.PPRScore, 0.0)
			require.GreaterOrEqual(t, p.HopCount, 3)
		}
	}
	require.True(t, saw2Hop, "expected newly added 2-hop passage chk-new-2hop in PPR results, got %+v", resp3.PPR.Passages)
	require.NotContains(t, recalledIDs, "chk-risk-2hop")
	for _, n := range resp3.Snapshot.Nodes {
		require.NotEqual(t, "RiskTrait", n.Title)
	}

	// Same check with include_communities=false: still skips Louvain recompute.
	code, _ = postInsights(`{"query":"ROC22","include_communities":false}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, int64(1), h.LouvainComputeCount())

	// 4. Full topology change with include_communities=true invalidates cache and recomputes Louvain once (1 -> 2).
	code, resp4 := postInsights(`{"query":"ROC22","include_communities":true}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, int64(2), h.LouvainComputeCount())
	require.Equal(t, 3, resp4.Louvain.TotalNodes)
}

func TestGraphSearchHandler_LouvainCacheConcurrentSafety(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewGraphSearchHandler(nil, nil)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.POST("/api/v1/graph-insights", h.AnalyzeAgronomicInsights)

	payload := `{
		"nodes": [
			{"title": "ROC22", "type": "Cultivar"},
			{"title": "ScSPS1", "type": "GeneQTL"},
			{"title": "蔗糖分", "type": "Trait"}
		],
		"edges": [
			{"source": "ROC22", "target": "ScSPS1", "type": "ASSOCIATED_WITH_GENE", "weight": 2.0},
			{"source": "ScSPS1", "target": "蔗糖分", "type": "HAS_TRAIT", "weight": 1.8}
		],
		"passages": [
			{"passage_id": "p1", "document_id": "d1", "content": "ROC22 carries ScSPS1.", "entities": [{"title": "ROC22", "type": "Cultivar"}]},
			{"passage_id": "p2", "document_id": "d2", "content": "ScSPS1 improves sucrose content.", "entities": [{"title": "蔗糖分", "type": "Trait"}]}
		],
		"query": "ROC22"
	}`

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			body := payload
			if idx%3 == 0 {
				body = strings.Replace(payload, `"query": "ROC22"`, `"query": "ROC22", "skip_communities": true`, 1)
			}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/graph-insights", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		}(i)
	}
	wg.Wait()
	require.Equal(t, int64(1), h.LouvainComputeCount())
}

func TestGraphSearchHandler_OversizedMergedFallbackCandidatesTruncateInsteadOf400(t *testing.T) {
	gin.SetMode(gin.TestMode)

	kbSvc := &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{
			ID:               id,
			TenantID:         1,
			IndexingStrategy: types.IndexingStrategy{GraphEnabled: true},
			ExtractConfig:    &types.ExtractConfig{Enabled: true},
		}, nil
	}}

	makeNodes := func(prefix string, count int, chunks []string) []*types.GraphNode {
		out := make([]*types.GraphNode, 0, count)
		for i := 0; i < count; i++ {
			out = append(out, &types.GraphNode{
				ID:          fmt.Sprintf("%s-id-%d", prefix, i),
				Name:        fmt.Sprintf("%sNode%d", prefix, i),
				KnowledgeID: "doc-1",
				Chunks:      chunks,
				Attributes:  []string{"type:Trait"},
			})
		}
		return out
	}

	t.Run("merged multi-term fallback nodes > 512 truncate to 200 OK", func(t *testing.T) {
		graphRepo := &queryMatchingGraphRepoStub{
			matchFn: func(q string) *types.GraphData {
				switch q {
				case "ROC22":
					return &types.GraphData{Node: makeNodes("t1", 300, []string{"chk-1"})}
				case "ScSPS1":
					return &types.GraphData{Node: makeNodes("t2", 300, []string{"chk-1"})}
				default:
					return &types.GraphData{}
				}
			},
		}
		evRepo := &graphInsightsEvidenceStub{
			chunks: []types.GraphSearchSourceChunk{
				{ID: "chk-1", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-1", Content: "ROC22 ScSPS1 evidence."},
			},
		}
		h := NewGraphSearchHandlerWithRepo(&KnowledgeBaseHandler{service: kbSvc}, nil, graphRepo, evRepo)
		r := gin.New()
		r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			c.Set(types.UserIDContextKey.String(), "reader")
			c.Next()
		})
		r.POST("/knowledge-bases/:id/graph-insights", h.AnalyzeAgronomicInsights)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/graph-insights",
			strings.NewReader(`{"query":"ROC22 ScSPS1","skip_communities":true}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var wrap struct {
			Success bool                           `json:"success"`
			Data    AgronomicGraphInsightsResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &wrap))
		require.True(t, wrap.Data.Truncated)
		require.Contains(t, wrap.Data.TruncationReasons, "max_nodes")
		require.LessOrEqual(t, len(wrap.Data.Snapshot.Nodes), maxGraphInsightsNodes)
	})

	t.Run("dense passage-entity expansion > 2048 combined nodes truncates to 200 OK", func(t *testing.T) {
		chunks := []string{"c0", "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9"}
		graphRepo := &queryMatchingGraphRepoStub{
			matchFn: func(q string) *types.GraphData {
				if q == "ROC22" {
					// 350 nodes * 10 chunks = 3500 passage entity links + 350 nodes > 2048 combined limit!
					return &types.GraphData{Node: makeNodes("dense", 350, chunks)}
				}
				return &types.GraphData{}
			},
		}
		evChunks := make([]types.GraphSearchSourceChunk, 0, len(chunks))
		for _, cid := range chunks {
			evChunks = append(evChunks, types.GraphSearchSourceChunk{
				ID: cid, TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-1", Content: "ROC22 dense chunk " + cid,
			})
		}
		h := NewGraphSearchHandlerWithRepo(&KnowledgeBaseHandler{service: kbSvc}, nil, graphRepo, &graphInsightsEvidenceStub{chunks: evChunks})
		r := gin.New()
		r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			c.Set(types.UserIDContextKey.String(), "reader")
			c.Next()
		})
		r.POST("/knowledge-bases/:id/graph-insights", h.AnalyzeAgronomicInsights)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/graph-insights",
			strings.NewReader(`{"query":"ROC22","skip_communities":true}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var wrap struct {
			Success bool                           `json:"success"`
			Data    AgronomicGraphInsightsResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &wrap))
		require.True(t, wrap.Data.Truncated)
		require.Contains(t, wrap.Data.TruncationReasons, "max_nodes")
		require.NotNil(t, wrap.Data.PPR)
	})
}
