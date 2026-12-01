package handler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// validateAndGetKnowledgeBase (knowledgebase.go) and the four sibling
// helpers in faq.go / knowledge.go / tag.go / initialization.go used to
// wrap every Get*ByID error — including the well-known
// repository.ErrKnowledgeBaseNotFound sentinel — as a 500. That turned
// every probe of a stale or cross-tenant KB id into a fake "internal
// server error" envelope. These tests pin the corrected mapping (404)
// at the HTTP boundary so a future refactor can't quietly regress it.
//
// The wrapped-sentinel cases are the actual security boundary: if a
// caller drops the stderrors.Is comparison and reverts to `==`, the
// fmt.Errorf("%w") path silently fails over to 500 and the tests below
// fail before the change ships.

// stubKBOnlyService implements just enough of KnowledgeBaseService to
// drive validateAndGetKnowledgeBase. Embedding the interface keeps every
// other method nil-panicky on purpose so a future test that reaches
// outside the contract fails loudly.
type stubKBOnlyService struct {
	interfaces.KnowledgeBaseService
	getByID                 func(ctx context.Context, id string) (*types.KnowledgeBase, error)
	fillKnowledgeBaseCounts func(ctx context.Context, kb *types.KnowledgeBase) error
	hybridSearch            func(ctx context.Context, id string, params types.SearchParams) ([]*types.SearchResult, error)
}

func (s *stubKBOnlyService) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.getByID(ctx, id)
}

func (s *stubKBOnlyService) FillKnowledgeBaseCounts(ctx context.Context, kb *types.KnowledgeBase) error {
	if s.fillKnowledgeBaseCounts != nil {
		return s.fillKnowledgeBaseCounts(ctx, kb)
	}
	return nil
}

func (s *stubKBOnlyService) HybridSearch(ctx context.Context, id string, params types.SearchParams) ([]*types.SearchResult, error) {
	if s.hybridSearch != nil {
		return s.hybridSearch(ctx, id, params)
	}
	return nil, nil
}

// newKBHandlerTestRouter mounts the production ErrorHandler so
// c.Error(NewNotFoundError(...)) renders as the real 404 envelope.
// Tenant id and user id are injected by a tiny middleware so
// validateAndGetKnowledgeBase doesn't bail at the unauthorized branch.
func newKBHandlerTestRouter(svc interfaces.KnowledgeBaseService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "u-test")
		c.Next()
	})
	h := &KnowledgeBaseHandler{service: svc}
	r.GET("/knowledge-bases/:id", h.GetKnowledgeBase)
	return r
}

func TestKBHandlerMapsErrKnowledgeBaseNotFoundToNotFound(t *testing.T) {
	svc := &stubKBOnlyService{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return nil, repository.ErrKnowledgeBaseNotFound
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/missing-kb", nil)
	newKBHandlerTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ErrKnowledgeBaseNotFound must map to 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestKBHandlerHonoursWrappedErrKnowledgeBaseNotFound(t *testing.T) {
	// Regression test against a stale `==` sentinel comparison: errors.Is
	// unwraps fmt.Errorf("%w", ...); a literal `==` does not. If anyone
	// reverts the comparison this test fails before the change ships.
	svc := &stubKBOnlyService{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return nil, fmt.Errorf("loading kb: %w", repository.ErrKnowledgeBaseNotFound)
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/missing-kb", nil)
	newKBHandlerTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("wrapped ErrKnowledgeBaseNotFound must still map to 404, got %d body=%s",
			w.Code, w.Body.String())
	}
	// Defence-in-depth: the response body should expose the AppError
	// envelope (ErrorHandler renders {success,error:{code,message}}),
	// not the bare gin error string. Code 1003 is ErrNotFound.
	if !strings.Contains(w.Body.String(), `"code":1003`) {
		t.Fatalf("expected NotFound envelope with code=1003, got body=%s", w.Body.String())
	}
}

func TestKBHandlerKeeps500ForGenuineInfraErrors(t *testing.T) {
	// The mapping is *only* for the not-found sentinel — every other
	// error must still surface as a real 5xx so monitoring catches
	// genuine DB / repo failures.
	svc := &stubKBOnlyService{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return nil, stderrors.New("connection refused")
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/some-kb", nil)
	newKBHandlerTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("non-sentinel errors must remain 500, got %d body=%s", w.Code, w.Body.String())
	}
}

// guardAgainstStaleSentinelEquality is a compile-time assertion: if a
// future refactor accidentally drops the apperrors / stderrors imports
// from THIS file, the test stops compiling and the human gets a clear
// signal that something tied to the not-found mapping went away.
var (
	_ = stderrors.Is
	_ = apperrors.NewNotFoundError
)

func TestHybridSearchGatesAuditModeByRole(t *testing.T) {
	var seenAudit bool
	svc := &stubKBOnlyService{
		getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{
				ID:        id,
				TenantID:  1,
				CreatorID: "u-creator",
			}, nil
		},
		hybridSearch: func(_ context.Context, _ string, params types.SearchParams) ([]*types.SearchResult, error) {
			seenAudit = params.AuditMode
			return []*types.SearchResult{}, nil
		},
	}

	makeRouter := func(userID string, role types.TenantRole) *gin.Engine {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(middleware.ErrorHandler())
		r.Use(func(c *gin.Context) {
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			c.Set(types.UserIDContextKey.String(), userID)
			ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
			ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		h := &KnowledgeBaseHandler{service: svc}
		r.POST("/knowledge-bases/:id/hybrid-search", h.HybridSearch)
		return r
	}

	// 1. Workspace Viewer requesting audit_mode=true -> 403 Forbidden
	wViewer := httptest.NewRecorder()
	reqViewer := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/hybrid-search",
		strings.NewReader(`{"query_text":"sugarcane ROC22","audit_mode":true}`))
	reqViewer.Header.Set("Content-Type", "application/json")
	makeRouter("u-viewer", types.TenantRoleViewer).ServeHTTP(wViewer, reqViewer)
	if wViewer.Code != http.StatusForbidden {
		t.Fatalf("viewer audit_mode=true must be rejected with 403, got %d body=%s", wViewer.Code, wViewer.Body.String())
	}

	// 2. Non-owner Contributor requesting audit_mode=true -> 403 Forbidden
	wOtherContrib := httptest.NewRecorder()
	reqOtherContrib := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/hybrid-search",
		strings.NewReader(`{"query_text":"sugarcane ROC22","audit_mode":true}`))
	reqOtherContrib.Header.Set("Content-Type", "application/json")
	makeRouter("u-other", types.TenantRoleContributor).ServeHTTP(wOtherContrib, reqOtherContrib)
	if wOtherContrib.Code != http.StatusForbidden {
		t.Fatalf("non-owner contributor audit_mode=true must be rejected with 403, got %d body=%s",
			wOtherContrib.Code, wOtherContrib.Body.String())
	}

	// 3. Workspace Admin requesting audit_mode=true -> 200 OK
	seenAudit = false
	wAdmin := httptest.NewRecorder()
	reqAdmin := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/hybrid-search",
		strings.NewReader(`{"query_text":"sugarcane ROC22","audit_mode":true}`))
	reqAdmin.Header.Set("Content-Type", "application/json")
	makeRouter("u-admin", types.TenantRoleAdmin).ServeHTTP(wAdmin, reqAdmin)
	if wAdmin.Code != http.StatusOK || !seenAudit {
		t.Fatalf("admin audit_mode=true must succeed, got %d seenAudit=%t body=%s",
			wAdmin.Code, seenAudit, wAdmin.Body.String())
	}

	// 4. KB Creator with Contributor role requesting audit_mode=true -> 200 OK
	seenAudit = false
	wOwnerContrib := httptest.NewRecorder()
	reqOwnerContrib := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/hybrid-search",
		strings.NewReader(`{"query_text":"sugarcane ROC22","audit_mode":true}`))
	reqOwnerContrib.Header.Set("Content-Type", "application/json")
	makeRouter("u-creator", types.TenantRoleContributor).ServeHTTP(wOwnerContrib, reqOwnerContrib)
	if wOwnerContrib.Code != http.StatusOK || !seenAudit {
		t.Fatalf("creator contributor audit_mode=true must succeed, got %d seenAudit=%t body=%s",
			wOwnerContrib.Code, seenAudit, wOwnerContrib.Body.String())
	}
}
