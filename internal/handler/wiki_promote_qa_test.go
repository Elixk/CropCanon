// SPDX-License-Identifier: MIT
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type promoteQAMockWikiService struct {
	interfaces.WikiPageService
	pages map[string]*types.WikiPage
}

func (m *promoteQAMockWikiService) GetPageBySlug(_ context.Context, _ string, slug string) (*types.WikiPage, error) {
	if p, ok := m.pages[slug]; ok {
		return p, nil
	}
	return nil, errors.New("not found")
}

func (m *promoteQAMockWikiService) CreatePage(_ context.Context, page *types.WikiPage) (*types.WikiPage, error) {
	if m.pages == nil {
		m.pages = make(map[string]*types.WikiPage)
	}
	page.ID = "wiki-page-promoted-1"
	page.Version = 1
	m.pages[page.Slug] = page
	return page, nil
}

func (m *promoteQAMockWikiService) UpdatePage(_ context.Context, page *types.WikiPage) (*types.WikiPage, error) {
	page.Version++
	m.pages[page.Slug] = page
	return page, nil
}

func (m *promoteQAMockWikiService) FindOrCreateFolderPath(_ context.Context, _ string, _ uint64, path []string) (string, []string, error) {
	return "folder-agro-1", path, nil
}

type promoteQAMockKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (m promoteQAMockKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if m.kbs != nil {
		if kb, ok := m.kbs[id]; ok {
			return kb, nil
		}
	}
	return &types.KnowledgeBase{
		ID:               id,
		TenantID:         1,
		CreatorID:        "u-owner",
		Type:             types.KnowledgeBaseTypeWiki,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
	}, nil
}

type promoteQAMessageStore struct {
	interfaces.MessageService
	message *types.Message
}

func (s *promoteQAMessageStore) GetMessage(ctx context.Context, sessionID, messageID string) (*types.Message, error) {
	if sessionID != "session-1" || messageID != "message-1" || types.CallerFromContext(ctx).TenantID != 1 {
		return nil, errors.New("not found")
	}
	return s.message, nil
}
func storedPromotion(body service.WikiPromoteQARequest, kbID string) *promoteQAMessageStore {
	refs := make([]*types.SearchResult, 0, len(body.Sources))
	labels := make([]string, 0, len(body.Sources))
	for _, src := range body.Sources {
		refs = append(refs, &types.SearchResult{ID: src.ChunkID, KnowledgeID: src.KnowledgeID, KnowledgeBaseID: kbID, KnowledgeTitle: src.Title, Content: src.Snippet, Metadata: map[string]string{"citation_id": src.Label}})
		labels = append(labels, src.Label)
	}
	verification, _ := json.Marshal(map[string]interface{}{"status": "supported", "verified_citations": labels})
	return &promoteQAMessageStore{message: &types.Message{ID: "message-1", SessionID: "session-1", Role: "assistant", IsCompleted: true, Content: body.Answer, Verification: verification, KnowledgeReferences: refs}}
}

func newPromoteQATestRouter(h *WikiPageHandler, caller types.Caller) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), caller)
		if caller.TenantID != 0 {
			ctx = context.WithValue(ctx, types.TenantIDContextKey, caller.TenantID)
			c.Set(types.TenantIDContextKey.String(), caller.TenantID)
		}
		if caller.UserID != "" {
			ctx = context.WithValue(ctx, types.UserIDContextKey, caller.UserID)
			c.Set(types.UserIDContextKey.String(), caller.UserID)
		}
		if caller.Role != "" {
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, caller.Role)
			c.Set(types.TenantRoleContextKey.String(), caller.Role)
		}
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	r.POST("/api/v1/wiki/promote-qa", h.PromoteQA)
	r.POST("/api/v1/knowledgebase/:kb_id/wiki/promote-qa", h.PromoteQA)
	return r
}

func TestPromoteQA_EndpointRenumbersCitationsAndCreatesTopicWikiPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wikiSvc := &promoteQAMockWikiService{pages: make(map[string]*types.WikiPage)}
	h := NewWikiPageHandler(wikiSvc, promoteQAMockKBService{}, nil, nil, nil)

	r := newPromoteQATestRouter(h, types.Caller{
		TenantID: 1,
		UserID:   "u-owner",
		Role:     types.TenantRoleOwner,
	})

	reqBody := service.WikiPromoteQARequest{
		SessionID: "session-1", MessageID: "message-1",
		KnowledgeBaseID:    "kb-sugarcane-wiki",
		Question:           "新台糖22号在干旱胁迫下的蔗糖分变化与水肥一体化调控效果如何？",
		Title:              "新台糖22号水肥一体化与蔗糖分调控专题",
		Slug:               "concept/roc22-fertigation-sucrose",
		Answer:             "田间对比表明，水肥一体化滴灌使新台糖22号蔗糖分提升 1.4 个百分点 [S3]；结合 ScSPS1 表达分析 [S1, S3]，其单产亦有显著增益。代码示例 `[S2]` 不应被重编号。",
		Verified:           true,
		VerificationStatus: "passed",
		Sources: []service.WikiPromoteQASource{
			{
				Label:       "S1",
				Title:       "甘蔗ScSPS1基因克隆与表达分析",
				KnowledgeID: "kn-001",
				ChunkID:     "chk-001",
				DOI:         "10.1016/j.fcr.2023.108901",
				Snippet:     "ScSPS1在甘蔗成熟期茎秆中表达量与蔗糖分呈显著正相关。",
			},
			{
				Label:       "S2",
				Title:       "未被正文引用的冗余证据",
				KnowledgeID: "kn-002",
				ChunkID:     "chk-002",
			},
			{
				Label:       "S3",
				Title:       "广西崇左蔗区水肥一体化滴灌试验报告",
				KnowledgeID: "kn-003",
				ChunkID:     "chk-003",
				DOI:         "10.1360/agron-2024-003",
				Snippet:     "滴灌处理较常规施肥提升新台糖22号蔗糖分1.4%。",
			},
		},
	}

	store := storedPromotion(reqBody, "kb-sugarcane-wiki")
	h.WithMessageService(store)
	// Caller supplies a different answer and fabricated sources. Stored
	// provenance must determine the page content regardless of these fields.
	reqBody.Answer = "伪造的答案 [S1]"
	reqBody.Sources = []service.WikiPromoteQASource{{Label: "S1", KnowledgeID: "forged"}}
	raw, _ := json.Marshal(reqBody)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	var resp service.WikiPromoteQAResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	// Verify [S3] became [1], [S1, S3] became [2][1], code span `[S2]` stayed untouched, and uncited S2 was dropped!
	wantAnswer := "田间对比表明，水肥一体化滴灌使新台糖22号蔗糖分提升 1.4 个百分点 [1]；结合 ScSPS1 表达分析 [2][1]，其单产亦有显著增益。代码示例 `[S2]` 不应被重编号。"
	if resp.RenumberedAnswer != wantAnswer {
		t.Fatalf("RenumberedAnswer:\ngot:  %q\nwant: %q", resp.RenumberedAnswer, wantAnswer)
	}
	if len(resp.KeptSources) != 2 {
		t.Fatalf("expected 2 kept cited sources (S3 then S1), got %d", len(resp.KeptSources))
	}
	if resp.KeptSources[0].KnowledgeID != "kn-003" || resp.KeptSources[1].KnowledgeID != "kn-001" {
		t.Fatalf("expected kept sources ordered by first appearance [kn-003, kn-001], got %+v", resp.KeptSources)
	}
	if resp.Page == nil || !strings.Contains(resp.Page.Content, "## 参考文献与证据溯源") {
		t.Fatalf("expected promoted wiki page to contain bibliography section, got: %+v", resp.Page)
	}
	if len(resp.Page.SourceRefs) != 2 || resp.Page.SourceRefs[0] != "kn-003" || resp.Page.SourceRefs[1] != "kn-001" {
		t.Fatalf("expected page SourceRefs=[kn-003 kn-001], got %v", resp.Page.SourceRefs)
	}

	// Persisted abstention cannot be overridden by a forged client success flag.
	store.message.Verification = types.JSON(`{"status":"abstained","abstained":true,"citations_cleared":true}`)
	abstainedReq := reqBody
	abstainedReq.Abstained = false
	abstainedReq.VerificationStatus = "supported"
	rawAbstained, _ := json.Marshal(abstainedReq)
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", bytes.NewReader(rawAbstained))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 when promoting stored abstained QA, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestPromoteQA_EnforcesTenantIsolationAndRBACWriteAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wikiSvc := &promoteQAMockWikiService{pages: make(map[string]*types.WikiPage)}
	kbSvc := promoteQAMockKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-tenant1": {
				ID:               "kb-tenant1",
				TenantID:         1,
				CreatorID:        "u-creator",
				Type:             types.KnowledgeBaseTypeWiki,
				IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			},
			"kb-tenant2": {
				ID:               "kb-tenant2",
				TenantID:         2,
				CreatorID:        "u-victim",
				Type:             types.KnowledgeBaseTypeWiki,
				IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			},
		},
	}
	h := NewWikiPageHandler(wikiSvc, kbSvc, nil, nil, nil)
	h.WithMessageService(storedPromotion(service.WikiPromoteQARequest{
		Answer:  "破垄松蔸结合早施壮尾肥可显著提升宿根蔗产量 <kb chunk_id=\"chk-101\"/>。",
		Sources: []service.WikiPromoteQASource{{Label: "S8", Title: "宿根蔗高产栽培规程", KnowledgeID: "kn-101", ChunkID: "chk-101"}},
	}, "kb-tenant1"))

	buildBody := func(kbID, slug string) []byte {
		raw, _ := json.Marshal(service.WikiPromoteQARequest{
			SessionID: "session-1", MessageID: "message-1",
			KnowledgeBaseID:    kbID,
			Question:           "甘蔗宿根管理关键措施有哪些？",
			Slug:               slug,
			Answer:             "破垄松蔸结合早施壮尾肥可显著提升宿根蔗产量 [S1]。",
			Verified:           true,
			VerificationStatus: "passed",
			Sources: []service.WikiPromoteQASource{
				{Label: "S1", Title: "宿根蔗高产栽培规程", KnowledgeID: "kn-101"},
			},
		})
		return raw
	}

	// (a) Cross-tenant knowledge_base_id must be rejected even for Tenant 1 Owner.
	rOwnerT1 := newPromoteQATestRouter(h, types.Caller{
		TenantID: 1,
		UserID:   "u-owner",
		Role:     types.TenantRoleOwner,
	})
	for _, endpoint := range []string{
		"/api/v1/wiki/promote-qa",
		"/api/v1/knowledgebase/kb-tenant2/wiki/promote-qa",
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(buildBody("kb-tenant2", "topic/hijack")))
		req.Header.Set("Content-Type", "application/json")
		rOwnerT1.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden for cross-tenant promote-qa on %s, got %d: %s", endpoint, w.Code, w.Body.String())
		}
	}
	if len(wikiSvc.pages) != 0 {
		t.Fatalf("cross-tenant request must not create any wiki page, got %d", len(wikiSvc.pages))
	}

	// Path/body mismatch smuggling check (:kb_id=kb-tenant1, body=kb-tenant2).
	wMismatch := httptest.NewRecorder()
	reqMismatch := httptest.NewRequest(http.MethodPost, "/api/v1/knowledgebase/kb-tenant1/wiki/promote-qa",
		bytes.NewReader(buildBody("kb-tenant2", "topic/smuggle")))
	reqMismatch.Header.Set("Content-Type", "application/json")
	rOwnerT1.ServeHTTP(wMismatch, reqMismatch)
	if wMismatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request on path/body kb_id mismatch, got %d: %s", wMismatch.Code, wMismatch.Body.String())
	}

	// (b) Unauthorized read-only Viewer role in Tenant 1 -> 403 Forbidden.
	rViewerT1 := newPromoteQATestRouter(h, types.Caller{
		TenantID: 1,
		UserID:   "u-creator",
		Role:     types.TenantRoleViewer,
	})
	for _, endpoint := range []string{
		"/api/v1/wiki/promote-qa",
		"/api/v1/knowledgebase/kb-tenant1/wiki/promote-qa",
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(buildBody("kb-tenant1", "topic/viewer-blocked")))
		req.Header.Set("Content-Type", "application/json")
		rViewerT1.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden for Viewer role on %s, got %d: %s", endpoint, w.Code, w.Body.String())
		}
	}

	// Non-owner Contributor in Tenant 1 -> 403 Forbidden.
	rNonOwnerContrib := newPromoteQATestRouter(h, types.Caller{
		TenantID: 1,
		UserID:   "u-other-contributor",
		Role:     types.TenantRoleContributor,
	})
	wContrib := httptest.NewRecorder()
	reqContrib := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", bytes.NewReader(buildBody("kb-tenant1", "topic/non-owner")))
	reqContrib.Header.Set("Content-Type", "application/json")
	rNonOwnerContrib.ServeHTTP(wContrib, reqContrib)
	if wContrib.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for non-owner Contributor, got %d: %s", wContrib.Code, wContrib.Body.String())
	}
	if len(wikiSvc.pages) != 0 {
		t.Fatalf("unauthorized roles must not create any wiki page, got %d", len(wikiSvc.pages))
	}

	// (c) Authorized KB creator Contributor and Tenant Owner succeed -> 201 Created.
	rCreator := newPromoteQATestRouter(h, types.Caller{
		TenantID: 1,
		UserID:   "u-creator",
		Role:     types.TenantRoleContributor,
	})
	wOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", bytes.NewReader(buildBody("kb-tenant1", "topic/ratoon-management")))
	reqOK.Header.Set("Content-Type", "application/json")
	rCreator.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for authorized KB creator, got %d: %s", wOK.Code, wOK.Body.String())
	}
}
