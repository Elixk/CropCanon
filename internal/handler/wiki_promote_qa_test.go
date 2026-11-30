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
}

func (promoteQAMockKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{
		ID:               id,
		TenantID:         1,
		Type:             types.KnowledgeBaseTypeWiki,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
	}, nil
}

func TestPromoteQA_EndpointRenumbersCitationsAndCreatesTopicWikiPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wikiSvc := &promoteQAMockWikiService{pages: make(map[string]*types.WikiPage)}
	h := NewWikiPageHandler(wikiSvc, promoteQAMockKBService{}, nil, nil, nil)

	r := gin.New()
	r.POST("/api/v1/wiki/promote-qa", h.PromoteQA)
	r.POST("/api/v1/knowledgebase/:kb_id/wiki/promote-qa", h.PromoteQA)

	reqBody := service.WikiPromoteQARequest{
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

	// Verify abstained QA is rejected with HTTP 400.
	abstainedReq := reqBody
	abstainedReq.Abstained = true
	abstainedReq.VerificationStatus = "abstained"
	rawAbstained, _ := json.Marshal(abstainedReq)
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/wiki/promote-qa", bytes.NewReader(rawAbstained))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 when promoting abstained QA, got %d: %s", w2.Code, w2.Body.String())
	}
}
