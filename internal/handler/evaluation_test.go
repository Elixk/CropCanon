package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeEvaluationService struct {
	runs     map[string]*types.EvaluationDetail
	datasets map[string][]*types.QAPair
	lastOpts types.EvaluationRunOptions
}

func newFakeEvaluationService() *fakeEvaluationService {
	return &fakeEvaluationService{
		runs:     make(map[string]*types.EvaluationDetail),
		datasets: make(map[string][]*types.QAPair),
	}
}

func (f *fakeEvaluationService) Evaluation(ctx context.Context, datasetID, kbID, chatID, rerankID string, opts ...types.EvaluationRunOptions) (*types.EvaluationDetail, error) {
	tid := types.MustTenantIDFromContext(ctx)
	var runOpts types.EvaluationRunOptions
	if len(opts) > 0 {
		runOpts = opts[0]
	}
	f.lastOpts = runOpts
	d := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              "eval-task-1",
			TenantID:        tid,
			DatasetID:       datasetID,
			DatasetFormat:   runOpts.DatasetFormat,
			KnowledgeBaseID: kbID,
			VersionTag:      runOpts.VersionTag,
			Status:          types.EvaluationStatuePending,
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				ChatModelID:   chatID,
				RerankModelID: rerankID,
				CropScope:     runOpts.CropScope,
				AuditMode:     runOpts.AuditMode,
			},
		},
	}
	f.runs[d.Task.ID] = d
	return d, nil
}

func (f *fakeEvaluationService) EvaluationResult(ctx context.Context, taskID string) (*types.EvaluationDetail, error) {
	tid := types.MustTenantIDFromContext(ctx)
	d, ok := f.runs[taskID]
	if !ok {
		return nil, errors.NewNotFoundError("task not found")
	}
	if d.Task.TenantID != tid {
		return nil, errors.NewForbiddenError("tenant ID does not match")
	}
	return d, nil
}

func (f *fakeEvaluationService) CompareEvaluationRuns(ctx context.Context, baseRunID, targetRunID string) (*types.EvaluationComparisonResult, error) {
	b, err := f.EvaluationResult(ctx, baseRunID)
	if err != nil {
		return nil, err
	}
	t, err := f.EvaluationResult(ctx, targetRunID)
	if err != nil {
		return nil, err
	}
	return &types.EvaluationComparisonResult{
		BaseRunID:   b.Task.ID,
		TargetRunID: t.Task.ID,
		DatasetID:   t.Task.DatasetID,
		AgronomyDelta: types.AgronomyMetricsDelta{
			CitationVerificationRateDelta: 0.25,
			NumericAccuracyDelta:          0.20,
		},
	}, nil
}

func (f *fakeEvaluationService) ListEvaluationRuns(ctx context.Context, datasetID string) ([]*types.EvaluationTask, error) {
	tid := types.MustTenantIDFromContext(ctx)
	out := make([]*types.EvaluationTask, 0)
	for _, d := range f.runs {
		if d.Task.TenantID == tid && (datasetID == "" || d.Task.DatasetID == datasetID) {
			out = append(out, d.Task)
		}
	}
	return out, nil
}

func (f *fakeEvaluationService) ImportDataset(_ context.Context, datasetID, format string, _ []byte) ([]*types.QAPair, error) {
	pairs := []*types.QAPair{{QID: 1, Question: "Q1", DatasetFormat: format}}
	f.datasets[datasetID] = pairs
	return pairs, nil
}

func TestEvaluationHandlerCompareAndImportDataset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newFakeEvaluationService()
	svc.runs["run-1"] = &types.EvaluationDetail{
		Task: &types.EvaluationTask{ID: "run-1", TenantID: 7, DatasetID: "sugarcane-bench"},
	}
	svc.runs["run-2"] = &types.EvaluationDetail{
		Task: &types.EvaluationTask{ID: "run-2", TenantID: 7, DatasetID: "sugarcane-bench"},
	}
	cpDir := t.TempDir()
	h := NewEvaluationHandlerWithDistiller(svc, bookdistill.NewDistiller(bookdistill.NewHeuristicBackend(), cpDir))

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		if hdr := c.GetHeader("X-Test-Tenant-ID"); hdr != "" {
			if parsed, err := strconv.ParseUint(hdr, 10, 64); err == nil {
				if parsed > 0 {
					c.Set(string(types.TenantIDContextKey), parsed)
				}
				c.Next()
				return
			}
		}
		c.Set(string(types.TenantIDContextKey), uint64(7))
		c.Next()
	})
	r.GET("/api/v1/evaluation/compare", h.CompareEvaluationRuns)
	r.POST("/api/v1/evaluation/runs/compare", h.CompareEvaluationRuns)
	r.POST("/api/v1/evaluation/datasets/import", h.ImportDataset)
	r.GET("/api/v1/evaluation/runs", h.ListEvaluationRuns)
	r.POST("/api/v1/evaluation/book-distill", h.RunBookDistill)
	r.GET("/api/v1/evaluation/book-distill/:book_id", h.GetBookDistillStatus)
	r.POST("/api/v1/cropcanon/book-distill", h.RunBookDistill)
	r.GET("/api/v1/cropcanon/book-distill/:book_id/status", h.GetBookDistillStatus)

	// 1. GET compare
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation/compare?base_run_id=run-1&target_run_id=run-2", nil)
	r.ServeHTTP(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code)
	var resp1 struct {
		Success bool                             `json:"success"`
		Data    types.EvaluationComparisonResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &resp1))
	require.True(t, resp1.Success)
	require.InDelta(t, 0.25, resp1.Data.AgronomyDelta.CitationVerificationRateDelta, 1e-6)

	// 2. POST compare
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/evaluation/runs/compare",
		bytes.NewBufferString(`{"base_run_id":"run-1","target_run_id":"run-2"}`))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code)

	// 3. POST import dataset
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/evaluation/datasets/import",
		bytes.NewBufferString(`{"dataset_id":"sugarcane-lit-v1","format":"SugarcaneLit","cases":[{"question":"Q","answer":"A"}]}`))
	req3.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w3, req3)
	require.Equal(t, http.StatusOK, w3.Code)

	// 4. POST book-distill & GET status (server-managed tenant-scoped checkpoint)
	w4 := httptest.NewRecorder()
	body4, _ := json.Marshal(map[string]any{
		"book_id":     "book-sc-1",
		"book_title":  "甘蔗栽培学",
		"crop_domain": "sugarcane",
		"pages":       []string{"# 第一章 甘蔗品种\nROC22亩产6.45吨。", "第二页：宿根蔗管理技术。"},
	})
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill", bytes.NewReader(body4))
	req4.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w4, req4)
	require.Equal(t, http.StatusOK, w4.Code)

	w5 := httptest.NewRecorder()
	req5 := httptest.NewRequest(http.MethodGet, "/api/v1/cropcanon/book-distill/book-sc-1/status", nil)
	r.ServeHTTP(w5, req5)
	require.Equal(t, http.StatusOK, w5.Code)
}

func TestEvaluationHandlerBookDistillSecurityAndTenantIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cpBase := t.TempDir()
	h := NewEvaluationHandlerWithDistiller(newFakeEvaluationService(), bookdistill.NewDistiller(bookdistill.NewHeuristicBackend(), cpBase))

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		if hdr := c.GetHeader("X-Test-Tenant-ID"); hdr != "" {
			if parsed, err := strconv.ParseUint(hdr, 10, 64); err == nil && parsed > 0 {
				c.Set(string(types.TenantIDContextKey), parsed)
			}
		}
		c.Next()
	})
	r.POST("/api/v1/cropcanon/book-distill", h.RunBookDistill)
	r.GET("/api/v1/cropcanon/book-distill/:book_id/status", h.GetBookDistillStatus)
	r.POST("/api/v1/evaluation/book-distill", h.RunBookDistill)
	r.GET("/api/v1/evaluation/book-distill/:book_id", h.GetBookDistillStatus)

	// 1. Missing/zero tenantID must be rejected with 401 Unauthorized
	wUnauth := httptest.NewRecorder()
	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"b1","pages":["p1"]}`))
	reqUnauth.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wUnauth, reqUnauth)
	require.Equal(t, http.StatusUnauthorized, wUnauth.Code)

	// 2. Client supplying checkpoint_dir in POST body or GET query must fail with 400 Bad Request
	wBadPostBody := httptest.NewRecorder()
	reqBadPostBody := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"b1","pages":["p1"],"checkpoint_dir":"../escape"}`))
	reqBadPostBody.Header.Set("Content-Type", "application/json")
	reqBadPostBody.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wBadPostBody, reqBadPostBody)
	require.Equal(t, http.StatusBadRequest, wBadPostBody.Code)
	require.Contains(t, wBadPostBody.Body.String(), "checkpoint_dir override is not permitted")

	wBadPostQuery := httptest.NewRecorder()
	reqBadPostQuery := httptest.NewRequest(http.MethodPost, "/api/v1/evaluation/book-distill?checkpoint_dir=/tmp/evil",
		bytes.NewBufferString(`{"book_id":"b1","pages":["p1"]}`))
	reqBadPostQuery.Header.Set("Content-Type", "application/json")
	reqBadPostQuery.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wBadPostQuery, reqBadPostQuery)
	require.Equal(t, http.StatusBadRequest, wBadPostQuery.Code)
	require.Contains(t, wBadPostQuery.Body.String(), "checkpoint_dir override is not permitted")

	wBadGetQuery := httptest.NewRecorder()
	reqBadGetQuery := httptest.NewRequest(http.MethodGet, "/api/v1/cropcanon/book-distill/b1/status?checkpoint_dir=../escape", nil)
	reqBadGetQuery.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wBadGetQuery, reqBadGetQuery)
	require.Equal(t, http.StatusBadRequest, wBadGetQuery.Code)
	require.Contains(t, wBadGetQuery.Body.String(), "checkpoint_dir override is not permitted")

	// 3. Tenant A (10) distills "shared-monograph"; Tenant B (20) cannot read Tenant A's status (404) and can distill same book_id with zero SHA-256 collision
	wTenantA := httptest.NewRecorder()
	reqTenantA := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"shared-monograph","book_title":"Tenant A Book","pages":["Tenant A page 1 content"]}`))
	reqTenantA.Header.Set("Content-Type", "application/json")
	reqTenantA.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wTenantA, reqTenantA)
	require.Equal(t, http.StatusOK, wTenantA.Code)

	wTenantBPeek := httptest.NewRecorder()
	reqTenantBPeek := httptest.NewRequest(http.MethodGet, "/api/v1/cropcanon/book-distill/shared-monograph/status", nil)
	reqTenantBPeek.Header.Set("X-Test-Tenant-ID", "20")
	r.ServeHTTP(wTenantBPeek, reqTenantBPeek)
	require.Equal(t, http.StatusNotFound, wTenantBPeek.Code)

	wTenantBPeekAlias := httptest.NewRecorder()
	reqTenantBPeekAlias := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation/book-distill/shared-monograph", nil)
	reqTenantBPeekAlias.Header.Set("X-Test-Tenant-ID", "20")
	r.ServeHTTP(wTenantBPeekAlias, reqTenantBPeekAlias)
	require.Equal(t, http.StatusNotFound, wTenantBPeekAlias.Code)

	wTenantB := httptest.NewRecorder()
	reqTenantB := httptest.NewRequest(http.MethodPost, "/api/v1/evaluation/book-distill",
		bytes.NewBufferString(`{"book_id":"shared-monograph","book_title":"Tenant B Book","pages":["Tenant B completely different page 1"]}`))
	reqTenantB.Header.Set("Content-Type", "application/json")
	reqTenantB.Header.Set("X-Test-Tenant-ID", "20")
	r.ServeHTTP(wTenantB, reqTenantB)
	require.Equal(t, http.StatusOK, wTenantB.Code)

	var statusRespA, statusRespB struct {
		Success bool                        `json:"success"`
		Data    bookdistill.CheckpointState `json:"data"`
	}
	wGetA := httptest.NewRecorder()
	reqGetA := httptest.NewRequest(http.MethodGet, "/api/v1/cropcanon/book-distill/shared-monograph/status", nil)
	reqGetA.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wGetA, reqGetA)
	require.Equal(t, http.StatusOK, wGetA.Code)
	require.NoError(t, json.Unmarshal(wGetA.Body.Bytes(), &statusRespA))
	require.Equal(t, uint64(10), statusRespA.Data.TenantID)
	require.Equal(t, "Tenant A Book", statusRespA.Data.BookTitle)

	wGetB := httptest.NewRecorder()
	reqGetB := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation/book-distill/shared-monograph", nil)
	reqGetB.Header.Set("X-Test-Tenant-ID", "20")
	r.ServeHTTP(wGetB, reqGetB)
	require.Equal(t, http.StatusOK, wGetB.Code)
	require.NoError(t, json.Unmarshal(wGetB.Body.Bytes(), &statusRespB))
	require.Equal(t, uint64(20), statusRespB.Data.TenantID)
	require.Equal(t, "Tenant B Book", statusRespB.Data.BookTitle)
	require.NotEqual(t, statusRespA.Data.ContentSHA256, statusRespB.Data.ContentSHA256)

	// 4. book_id traversal attempt ("../../escape") stays confined inside <cpBase>/tenant_10/
	wTraversal := httptest.NewRecorder()
	reqTraversal := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"../../escape","book_title":"Traversal","pages":["Page 1"]}`))
	reqTraversal.Header.Set("Content-Type", "application/json")
	reqTraversal.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wTraversal, reqTraversal)
	require.Equal(t, http.StatusOK, wTraversal.Code)

	_, outsideErr := os.Stat(filepath.Join(cpBase, "escape.checkpoint.json"))
	require.ErrorIs(t, outsideErr, os.ErrNotExist)
	_, insideErr := os.Stat(filepath.Join(cpBase, "tenant_10", "escape.checkpoint.json"))
	require.NoError(t, insideErr)
}

type failingDistillBackend struct {
	err error
}

func (b *failingDistillBackend) ExtractPage(_ context.Context, _ int, _ int, _ string, _ bookdistill.RollingMemoryWindow, _ string) (bookdistill.PageExtraction, error) {
	return bookdistill.PageExtraction{}, b.err
}

func (b *failingDistillBackend) CompressUnderstanding(_ context.Context, _ int, _ int, _ bookdistill.RunningUnderstanding, _ []bookdistill.AgronomicNote, _ string) (string, error) {
	return "", b.err
}

func TestEvaluationHandlerOptionsStatusCodesAndBodyCap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newFakeEvaluationService()
	cpDir := t.TempDir()
	h := NewEvaluationHandlerWithDistiller(svc, bookdistill.NewDistiller(&failingDistillBackend{err: os.ErrPermission}, cpDir))

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		tid := uint64(7)
		if hdr := c.GetHeader("X-Test-Tenant-ID"); hdr != "" {
			if parsed, err := strconv.ParseUint(hdr, 10, 64); err == nil && parsed > 0 {
				tid = parsed
			}
		}
		c.Set(string(types.TenantIDContextKey), tid)
		c.Next()
	})
	r.POST("/api/v1/evaluation", h.Evaluation)
	r.GET("/api/v1/evaluation", h.GetEvaluationResult)
	r.GET("/api/v1/evaluation/compare", h.CompareEvaluationRuns)
	r.POST("/api/v1/cropcanon/book-distill", h.RunBookDistill)

	// 1. VersionTag, DatasetFormat, CropScope, and AuditMode propagate into EvaluationService
	wCreate := httptest.NewRecorder()
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/evaluation",
		bytes.NewBufferString(`{"dataset_id":"stats-8","knowledge_base_id":"kb-1","version_tag":"v1.2-rc1","dataset_format":"Stats","crop_scope":["sugarcane"],"audit_mode":true}`))
	reqCreate.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wCreate, reqCreate)
	require.Equal(t, http.StatusOK, wCreate.Code)
	require.Equal(t, "v1.2-rc1", svc.lastOpts.VersionTag)
	require.Equal(t, "Stats", svc.lastOpts.DatasetFormat)
	require.Equal(t, []string{"sugarcane"}, svc.lastOpts.CropScope)
	require.True(t, svc.lastOpts.AuditMode)

	// 2. Missing task returns 404 Not Found, cross-tenant task returns 403 Forbidden
	wNotFound := httptest.NewRecorder()
	reqNotFound := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation?task_id=missing-task", nil)
	r.ServeHTTP(wNotFound, reqNotFound)
	require.Equal(t, http.StatusNotFound, wNotFound.Code)

	wForbidden := httptest.NewRecorder()
	reqForbidden := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation?task_id=eval-task-1", nil)
	reqForbidden.Header.Set("X-Test-Tenant-ID", "99")
	r.ServeHTTP(wForbidden, reqForbidden)
	require.Equal(t, http.StatusForbidden, wForbidden.Code)

	wCompareMissing := httptest.NewRecorder()
	reqCompareMissing := httptest.NewRequest(http.MethodGet, "/api/v1/evaluation/compare?base_run_id=eval-task-1&target_run_id=missing-run", nil)
	r.ServeHTTP(wCompareMissing, reqCompareMissing)
	require.Equal(t, http.StatusNotFound, wCompareMissing.Code)

	// 3. Internal backend failure in RunBookDistill maps to 500 instead of 400
	wDistill500 := httptest.NewRecorder()
	reqDistill500 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"b-err","pages":["page 1"]}`))
	reqDistill500.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wDistill500, reqDistill500)
	require.Equal(t, http.StatusInternalServerError, wDistill500.Code)

	// 4. Oversized (>32 MiB) RunBookDistill payload is rejected with 413 Request Entity Too Large
	oversized := make([]byte, maxEvaluationBodyBytes+1024)
	for i := range oversized {
		oversized[i] = 'a'
	}
	wTooLarge := httptest.NewRecorder()
	reqTooLarge := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill", bytes.NewReader(oversized))
	reqTooLarge.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wTooLarge, reqTooLarge)
	require.Equal(t, http.StatusRequestEntityTooLarge, wTooLarge.Code)
}
