package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubWikiKBLookup struct {
	kbs map[string]*types.KnowledgeBase
}

func (s *stubWikiKBLookup) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

func newWikiRouteTestEngine(t *testing.T, callerTenantID uint64, kbLookup *stubWikiKBLookup) *gin.Engine {
	return newKBRouteTestEngine(t, callerTenantID, kbLookup, nil, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterWikiPageRoutes(r, &handler.WikiPageHandler{}, guards)
	})
}

func newInitializationRouteTestEngine(t *testing.T, callerTenantID uint64, kbLookup *stubWikiKBLookup) *gin.Engine {
	return newKBRouteTestEngine(t, callerTenantID, kbLookup, nil, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterInitializationRoutes(r, &handler.InitializationHandler{}, guards)
	})
}

func newKBRouteTestEngine(
	t *testing.T,
	callerTenantID uint64,
	kbLookup *stubWikiKBLookup,
	apiKeyScope *types.TenantAPIKeyScope,
	register func(r *gin.RouterGroup, guards *rbacGuards),
) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	enabled := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enabled},
	}
	guards := &rbacGuards{
		cfg:       cfg,
		kbService: kbLookup,
	}

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, callerTenantID)
		role := types.TenantRoleViewer
		if apiKeyScope != nil {
			ctx = types.WithTenantAPIKeyScope(ctx, *apiKeyScope)
			if apiKeyScope.FullAccess {
				role = types.TenantRoleOwner
			}
		}
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), callerTenantID)
		c.Next()
	})

	register(r.Group("/api/v1"), guards)
	return r
}

func tenantKBLookupFixture() *stubWikiKBLookup {
	return &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-allowed": {ID: "kb-allowed", TenantID: 1, Type: types.KnowledgeBaseTypeWiki},
			"kb-other":   {ID: "kb-other", TenantID: 1, Type: types.KnowledgeBaseTypeWiki},
		},
	}
}

func TestInitializationConfigRouteDenyCrossTenantKB(t *testing.T) {
	kbLookup := &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-victim": {ID: "kb-victim", TenantID: 999},
		},
	}
	engine := newInitializationRouteTestEngine(t, 1, kbLookup)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/initialization/config/kb-victim", nil)
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
}

func TestWikiReadRoutesDenyCrossTenantKB(t *testing.T) {
	kbLookup := &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-victim": {
				ID:       "kb-victim",
				TenantID: 999,
				Type:     types.KnowledgeBaseTypeWiki,
			},
		},
	}
	engine := newWikiRouteTestEngine(t, 1, kbLookup)

	paths := []string{
		"/api/v1/knowledgebase/kb-victim/wiki/pages",
		"/api/v1/knowledgebase/kb-victim/wiki/pages/secret-page",
		"/api/v1/knowledgebase/kb-victim/wiki/folders",
		"/api/v1/knowledgebase/kb-victim/wiki/index",
		"/api/v1/knowledgebase/kb-victim/wiki/graph",
		"/api/v1/knowledgebase/kb-victim/wiki/stats",
		"/api/v1/knowledgebase/kb-victim/wiki/search?q=test",
		"/api/v1/knowledgebase/kb-victim/wiki/lint",
		"/api/v1/knowledgebase/kb-victim/wiki/issues",
		"/api/v1/knowledgebase/kb-victim/wiki/revisions/secret-page",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

func TestWikiOperationLogRouteIsRemoved(t *testing.T) {
	engine := newWikiRouteTestEngine(t, 1, tenantKBLookupFixture())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledgebase/kb-allowed/wiki/log", nil)
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "body=%s", rec.Body.String())
}

func TestInitializationWriteRoutesDenyOutOfScopeAPIKeyKB(t *testing.T) {
	kbLookup := tenantKBLookupFixture()
	scope := &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityManageKnowledgeBases)},
	}
	engine := newKBRouteTestEngine(t, 1, kbLookup, scope, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterInitializationRoutes(r, &handler.InitializationHandler{}, guards)
	})

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/initialization/config/kb-other", `{}`},
		{http.MethodPost, "/api/v1/initialization/initialize/kb-other", `{}`},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

func TestWikiWriteRoutesDenyOutOfScopeAPIKeyKB(t *testing.T) {
	kbLookup := tenantKBLookupFixture()
	scope := &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityIngest)},
	}
	engine := newKBRouteTestEngine(t, 1, kbLookup, scope, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterWikiPageRoutes(r, &handler.WikiPageHandler{}, guards)
	})

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/pages"},
		{http.MethodPut, "/api/v1/knowledgebase/kb-other/wiki/pages/some-page"},
		{http.MethodDelete, "/api/v1/knowledgebase/kb-other/wiki/pages/some-page"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/folders"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/rebuild-links"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/auto-fix"},
		{http.MethodPut, "/api/v1/knowledgebase/kb-other/wiki/issues/1/status"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/revert"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

type stubRouterWikiService struct {
	types.WikiPage
	pages map[string]*types.WikiPage
}

func TestWikiPromoteQARoutes_EnforceTenantAndRBACWriteAccess(t *testing.T) {
	kbLookup := &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-allowed": {
				ID:               "kb-allowed",
				TenantID:         1,
				CreatorID:        "u-creator",
				Type:             types.KnowledgeBaseTypeWiki,
				IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			},
			"kb-other": {
				ID:               "kb-other",
				TenantID:         1,
				CreatorID:        "u-creator",
				Type:             types.KnowledgeBaseTypeWiki,
				IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			},
			"kb-victim": {
				ID:               "kb-victim",
				TenantID:         999,
				CreatorID:        "u-victim",
				Type:             types.KnowledgeBaseTypeWiki,
				IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			},
		},
	}

	newRoleEngine := func(caller types.Caller) *gin.Engine {
		gin.SetMode(gin.TestMode)
		enabled := true
		cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
		kbSvc := &stubRouterKBService{kbs: kbLookup.kbs}
		wikiHandler := handler.NewWikiPageHandler(nil, kbSvc, nil, nil, nil)
		guards := &rbacGuards{
			cfg:           cfg,
			kbService:     kbLookup,
			wikiKBCreator: wikiHandler.KBCreatorLookupFromKBPath,
		}
		r := gin.New()
		r.Use(middleware.ErrorHandler())
		r.Use(func(c *gin.Context) {
			ctx := types.WithCaller(c.Request.Context(), caller)
			ctx = context.WithValue(ctx, types.TenantIDContextKey, caller.TenantID)
			ctx = context.WithValue(ctx, types.UserIDContextKey, caller.UserID)
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, caller.Role)
			c.Request = c.Request.WithContext(ctx)
			c.Set(types.TenantIDContextKey.String(), caller.TenantID)
			c.Set(types.UserIDContextKey.String(), caller.UserID)
			c.Set(types.TenantRoleContextKey.String(), caller.Role)
			c.Next()
		})
		RegisterWikiPageRoutes(r.Group("/api/v1"), wikiHandler, guards)
		return r
	}

	// (a) Cross-tenant KB rejected on both top-level /wiki/promote-qa and /knowledgebase/:kb_id/wiki/promote-qa.
	ownerEngine := newRoleEngine(types.Caller{TenantID: 1, UserID: "u-owner", Role: types.TenantRoleOwner})
	for _, endpoint := range []string{
		"/api/v1/wiki/promote-qa",
		"/api/v1/knowledgebase/kb-victim/wiki/promote-qa",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"knowledge_base_id":"kb-victim","question":"Q","answer":"A [1]","verified":true}`))
		req.Header.Set("Content-Type", "application/json")
		ownerEngine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, "endpoint=%s body=%s", endpoint, rec.Body.String())
	}

	// (b) Viewer role rejected with 403 on both routes even for own tenant's KB.
	viewerEngine := newRoleEngine(types.Caller{TenantID: 1, UserID: "u-creator", Role: types.TenantRoleViewer})
	for _, endpoint := range []string{
		"/api/v1/wiki/promote-qa",
		"/api/v1/knowledgebase/kb-allowed/wiki/promote-qa",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"knowledge_base_id":"kb-allowed","question":"Q","answer":"A [1]","verified":true}`))
		req.Header.Set("Content-Type", "application/json")
		viewerEngine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, "endpoint=%s body=%s", endpoint, rec.Body.String())
	}

	// (c) Out-of-scope API key rejected on top-level /api/v1/wiki/promote-qa.
	scopedKeyEngine := newKBRouteTestEngine(t, 1, kbLookup, &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityIngest)},
	}, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterWikiPageRoutes(r, &handler.WikiPageHandler{}, guards)
	})
	recKey := httptest.NewRecorder()
	reqKey := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", strings.NewReader(`{"knowledge_base_id":"kb-other","question":"Q","answer":"A"}`))
	reqKey.Header.Set("Content-Type", "application/json")
	scopedKeyEngine.ServeHTTP(recKey, reqKey)
	require.Equal(t, http.StatusForbidden, recKey.Code, "body=%s", recKey.Body.String())
}
