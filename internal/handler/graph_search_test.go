package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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
