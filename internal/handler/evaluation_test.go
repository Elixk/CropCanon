package handler

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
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

type handlerBookDocReader struct {
	fn func(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error)
}

func (r handlerBookDocReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	return r.fn(ctx, req)
}

type handlerKnowledgeStub struct {
	interfaces.KnowledgeService
	files map[string]struct {
		tenantID uint64
		name     string
		data     []byte
	}
}

func (k *handlerKnowledgeStub) GetKnowledgeFile(ctx context.Context, id string) (io.ReadCloser, string, error) {
	tid, ok := types.TenantIDFromContext(ctx)
	if !ok || tid == 0 {
		return nil, "", stderrors.New("tenant ID does not match")
	}
	entry, exists := k.files[id]
	if !exists || entry.tenantID != tid {
		return nil, "", stderrors.New("knowledge not found")
	}
	return io.NopCloser(bytes.NewReader(entry.data)), entry.name, nil
}

func newUploadMultipartRequest(t *testing.T, url, fieldName, fileName string, fileBytes []byte, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		require.NoError(t, mw.WriteField(k, v))
	}
	if fileName != "" {
		part, err := mw.CreateFormFile(fieldName, fileName)
		require.NoError(t, err)
		_, err = part.Write(fileBytes)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	req := httptest.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestEvaluationHandlerBookDistillKnowledgeAndUploadEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cpDir := t.TempDir()

	kbStub := &handlerKnowledgeStub{
		files: map[string]struct {
			tenantID uint64
			name     string
			data     []byte
		}{
			"kb-doc-10": {tenantID: 10, name: "sugarcane_guide.pdf", data: []byte("%PDF-1.5\nsugarcane\n%%EOF")},
		},
	}

	docReader := handlerBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			require.Equal(t, "cropcanon-book-pages", req.FileType)
			fmtName := req.ParserEngineOverrides["source_format"]
			startPage, _ := strconv.Atoi(req.ParserEngineOverrides["start_page"])
			if startPage <= 0 {
				startPage = 1
			}
			maxPages, _ := strconv.Atoi(req.ParserEngineOverrides["max_pages"])

			var pages []map[string]any
			totalPages := 4
			if fmtName == "md" || fmtName == "epub" {
				totalPages = 2
			}
			endPage := totalPages
			if maxPages > 0 && startPage+maxPages-1 < endPage {
				endPage = startPage + maxPages - 1
			}
			for p := startPage; p <= endPage; p++ {
				pages = append(pages, map[string]any{
					"page_number":             p,
					"text":                    "# 第" + strconv.Itoa(p) + "章 甘蔗栽培\n第" + strconv.Itoa(p) + "页：ROC22 蔗糖分 15.1%。",
					"route":                   "native_text",
					"confidence":              1.0,
					"needs_hosted_escalation": false,
				})
			}
			payload, err := json.Marshal(map[string]any{
				"source_format":    fmtName,
				"total_pages":      totalPages,
				"start_page":       startPage,
				"end_page":         endPage,
				"inspector_engine": "pdf_inspector",
				"ocr_engine":       "rapidocr_ppocr",
				"pages":            pages,
				"stats": map[string]any{
					"native_text_pages": len(pages),
					"local_ocr_pages":   0,
					"escalated_pages":   0,
					"empty_pages":       0,
					"elapsed_ms":        42,
				},
			})
			require.NoError(t, err)
			return &types.ReadResult{MarkdownContent: string(payload)}, nil
		},
	}

	ingestor := service.NewBookDistillIngestor(kbStub, nil, nil, docReader)
	h := NewEvaluationHandlerWithDistiller(
		newFakeEvaluationService(),
		bookdistill.NewDistiller(bookdistill.NewHeuristicBackend(), cpDir),
	).WithBookDistillIngestor(ingestor)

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
	r.POST("/api/v1/cropcanon/book-distill/upload", h.RunBookDistillUpload)
	r.POST("/api/v1/evaluation/book-distill/upload", h.RunBookDistillUpload)

	// 1. knowledge_id tenant-isolated distillation (cross-tenant -> 404, owner -> 200)
	wOtherTenant := httptest.NewRecorder()
	reqOther := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"knowledge_id":"kb-doc-10","ocr_mode":"auto","start_page":1,"max_pages":2}`))
	reqOther.Header.Set("Content-Type", "application/json")
	reqOther.Header.Set("X-Test-Tenant-ID", "99")
	r.ServeHTTP(wOtherTenant, reqOther)
	require.Equal(t, http.StatusNotFound, wOtherTenant.Code)

	wKB1 := httptest.NewRecorder()
	reqKB1 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"kb-book-10","knowledge_id":"kb-doc-10","crop_domain":"sugarcane","ocr_mode":"auto","start_page":1,"max_pages":2}`))
	reqKB1.Header.Set("Content-Type", "application/json")
	reqKB1.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wKB1, reqKB1)
	require.Equal(t, http.StatusOK, wKB1.Code)
	var kbResp1 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wKB1.Body.Bytes(), &kbResp1))
	require.True(t, kbResp1.Success)
	require.Equal(t, 4, kbResp1.Data.TotalPages)
	require.Equal(t, 2, kbResp1.Data.ProcessedPages)
	require.Equal(t, "pdf", kbResp1.Data.SourceFormat)
	require.Equal(t, "auto", kbResp1.Data.OCRMode)
	require.NotNil(t, kbResp1.Data.PageRoutingStats)
	require.Equal(t, 2, kbResp1.Data.PageRoutingStats.NativeTextPages)
	require.Empty(t, kbResp1.Data.CheckpointPath)

	// Resume pages 3..4 of the same knowledge_id without reset
	wKB2 := httptest.NewRecorder()
	reqKB2 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"book_id":"kb-book-10","knowledge_id":"kb-doc-10","crop_domain":"sugarcane","ocr_mode":"auto","start_page":3,"max_pages":2}`))
	reqKB2.Header.Set("Content-Type", "application/json")
	reqKB2.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wKB2, reqKB2)
	require.Equal(t, http.StatusOK, wKB2.Code)
	var kbResp2 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wKB2.Body.Bytes(), &kbResp2))
	require.Equal(t, 2, kbResp2.Data.ResumedFromPage)
	require.Equal(t, 4, kbResp2.Data.ProcessedPages)

	// 2. Multipart /upload valid PDF, EPUB, and MD uploads
	for _, tc := range []struct {
		url      string
		fileName string
		payload  []byte
		wantFmt  string
	}{
		{"/api/v1/cropcanon/book-distill/upload", "monograph.pdf", []byte("%PDF-1.6\nbody\n%%EOF"), "pdf"},
		{"/api/v1/evaluation/book-distill/upload", "handbook.epub", []byte("PK\x03\x04epub"), "epub"},
		{"/api/v1/cropcanon/book-distill/upload", "notes.md", []byte("# 第一章 农艺\n桂糖42号高产技术。"), "md"},
	} {
		wUp := httptest.NewRecorder()
		reqUp := newUploadMultipartRequest(t, tc.url, "file", tc.fileName, tc.payload, map[string]string{
			"book_id":     "upload-" + tc.wantFmt,
			"book_title":  "Uploaded " + tc.wantFmt,
			"crop_domain": "sugarcane",
			"ocr_mode":    "auto",
			"start_page":  "1",
			"max_pages":   "2",
		})
		reqUp.Header.Set("X-Test-Tenant-ID", "10")
		r.ServeHTTP(wUp, reqUp)
		require.Equal(t, http.StatusOK, wUp.Code, wUp.Body.String())
		var upResp struct {
			Success bool                           `json:"success"`
			Data    bookdistill.DistillationResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(wUp.Body.Bytes(), &upResp))
		require.True(t, upResp.Success)
		require.Equal(t, tc.wantFmt, upResp.Data.SourceFormat)
		require.Empty(t, upResp.Data.CheckpointPath)
	}

	// 3. Reject checkpoint_dir in query or form field with 400 Bad Request
	wCPQuery := httptest.NewRecorder()
	reqCPQuery := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload?checkpoint_dir=/tmp/evil", "file", "a.md", []byte("# test"), nil)
	reqCPQuery.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wCPQuery, reqCPQuery)
	require.Equal(t, http.StatusBadRequest, wCPQuery.Code)
	require.Contains(t, wCPQuery.Body.String(), "checkpoint_dir override is not permitted")

	wCPForm := httptest.NewRecorder()
	reqCPForm := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "a.md", []byte("# test"), map[string]string{
		"checkpoint_dir": "../escape",
	})
	reqCPForm.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wCPForm, reqCPForm)
	require.Equal(t, http.StatusBadRequest, wCPForm.Code)
	require.Contains(t, wCPForm.Body.String(), "checkpoint_dir override is not permitted")

	// 4. Reject .caj with 400 ERR_CNKI_CAJ_UNSUPPORTED
	wCAJ := httptest.NewRecorder()
	reqCAJ := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "paper.caj", []byte("CAJ\x00data"), nil)
	reqCAJ.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wCAJ, reqCAJ)
	require.Equal(t, http.StatusBadRequest, wCAJ.Code)
	require.Contains(t, wCAJ.Body.String(), "ERR_CNKI_CAJ_UNSUPPORTED")

	// 5. Missing tenant -> 401
	wNoTenant := httptest.NewRecorder()
	reqNoTenant := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "a.md", []byte("# test"), nil)
	r.ServeHTTP(wNoTenant, reqNoTenant)
	require.Equal(t, http.StatusUnauthorized, wNoTenant.Code)

	// 6. Oversize (>64 MiB + 4 MiB body cap) -> 413 Request Entity Too Large
	tooBigBody := strings.NewReader(strings.Repeat("x", maxBookDistillUploadBodyBytes+1024))
	wBig := httptest.NewRecorder()
	reqBig := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill/upload", tooBigBody)
	reqBig.Header.Set("Content-Type", "multipart/form-data; boundary=boundary123")
	reqBig.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wBig, reqBig)
	require.Equal(t, http.StatusRequestEntityTooLarge, wBig.Code)
}

func TestEvaluationHandlerBookDistillProgressiveResumeBlankStartPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cpDir := t.TempDir()

	kbStub := &handlerKnowledgeStub{
		files: map[string]struct {
			tenantID uint64
			name     string
			data     []byte
		}{
			"kb-doc-auto": {tenantID: 10, name: "sugarcane_progressive.pdf", data: []byte("%PDF-1.7\nkb\n%%EOF")},
		},
	}

	var seenStarts []string
	docReader := handlerBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			seenStarts = append(seenStarts, req.ParserEngineOverrides["start_page"])
			startPage, _ := strconv.Atoi(req.ParserEngineOverrides["start_page"])
			if startPage <= 0 {
				startPage = 1
			}
			maxPages, _ := strconv.Atoi(req.ParserEngineOverrides["max_pages"])
			totalPages := 4
			endPage := totalPages
			if maxPages > 0 && startPage+maxPages-1 < endPage {
				endPage = startPage + maxPages - 1
			}
			var pages []map[string]any
			for p := startPage; p <= endPage; p++ {
				pages = append(pages, map[string]any{
					"page_number":             p,
					"text":                    "# 第" + strconv.Itoa(p) + "章 甘蔗培育\n第" + strconv.Itoa(p) + "页内容 [TAIL_P" + strconv.Itoa(p) + "]",
					"route":                   "native_text",
					"confidence":              1.0,
					"needs_hosted_escalation": false,
				})
			}
			payload, err := json.Marshal(map[string]any{
				"source_format":    "pdf",
				"total_pages":      totalPages,
				"start_page":       startPage,
				"end_page":         endPage,
				"inspector_engine": "pdf_inspector",
				"ocr_engine":       "rapidocr_ppocr",
				"pages":            pages,
				"stats": map[string]any{
					"native_text_pages": len(pages),
					"elapsed_ms":        50,
				},
			})
			require.NoError(t, err)
			return &types.ReadResult{MarkdownContent: string(payload)}, nil
		},
	}

	distiller := bookdistill.NewDistiller(bookdistill.NewHeuristicBackend(), cpDir)
	ingestor := service.NewBookDistillIngestor(kbStub, nil, nil, docReader)
	h := NewEvaluationHandlerWithDistiller(newFakeEvaluationService(), distiller).WithBookDistillIngestor(ingestor)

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
	r.POST("/api/v1/cropcanon/book-distill/upload", h.RunBookDistillUpload)

	uploadPDF := []byte("%PDF-1.7\nupload-book\n%%EOF")

	// Upload call 1: start_page omitted, max_pages=2 -> processes pages 1..2
	w1 := httptest.NewRecorder()
	req1 := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "auto_mono.pdf", uploadPDF, map[string]string{
		"book_id":   "auto-resume-upload",
		"ocr_mode":  "auto",
		"max_pages": "2",
	})
	req1.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	var resp1 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &resp1))
	require.Equal(t, 2, resp1.Data.ProcessedPages)
	require.Equal(t, 4, resp1.Data.TotalPages)
	require.Equal(t, []string{"1"}, seenStarts)

	// Upload call 2: start_page STILL omitted, max_pages=2 -> auto-advances to start_page=3 and accumulates stats!
	w2 := httptest.NewRecorder()
	req2 := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "auto_mono.pdf", uploadPDF, map[string]string{
		"book_id":   "auto-resume-upload",
		"ocr_mode":  "auto",
		"max_pages": "2",
	})
	req2.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	var resp2 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp2))
	require.Equal(t, 2, resp2.Data.ResumedFromPage)
	require.Equal(t, 4, resp2.Data.ProcessedPages)
	require.Equal(t, []string{"1", "3"}, seenStarts)
	require.NotNil(t, resp2.Data.PageRoutingStats)
	require.Equal(t, 1, resp2.Data.PageRoutingStats.StartPage)
	require.Equal(t, 4, resp2.Data.PageRoutingStats.EndPage)
	require.Equal(t, 4, resp2.Data.PageRoutingStats.NativeTextPages)
	require.True(t, strings.HasSuffix(resp2.Data.Pages[2].MemorySnapshot.PrevTail600, "[TAIL_P2]"))

	// Upload call 3: book already completed (4/4) with start_page omitted -> returns cached result with 0 docreader calls!
	w3 := httptest.NewRecorder()
	req3 := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "auto_mono.pdf", uploadPDF, map[string]string{
		"book_id":   "auto-resume-upload",
		"ocr_mode":  "auto",
		"max_pages": "2",
	})
	req3.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(w3, req3)
	require.Equal(t, http.StatusOK, w3.Code, w3.Body.String())
	var resp3 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &resp3))
	require.Equal(t, 4, resp3.Data.ProcessedPages)
	require.Equal(t, 0, resp3.Data.RunPageLLMCalls)
	require.Empty(t, resp3.Data.CheckpointPath)
	require.Equal(t, []string{"1", "3"}, seenStarts)

	// Upload call 4: reset=true with start_page omitted restarts from page 1.
	w4 := httptest.NewRecorder()
	req4 := newUploadMultipartRequest(t, "/api/v1/cropcanon/book-distill/upload", "file", "auto_mono.pdf", uploadPDF, map[string]string{
		"book_id":   "auto-resume-upload",
		"ocr_mode":  "auto",
		"max_pages": "2",
		"reset":     "true",
	})
	req4.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(w4, req4)
	require.Equal(t, http.StatusOK, w4.Code, w4.Body.String())
	var resp4 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp4))
	require.Equal(t, 0, resp4.Data.ResumedFromPage)
	require.Equal(t, 2, resp4.Data.ProcessedPages)
	require.Equal(t, []string{"1", "3", "1"}, seenStarts)

	// knowledge_id path with omitted book_id and blank start_page also auto-advances via derived book_id lookup!
	wKB1 := httptest.NewRecorder()
	reqKB1 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"knowledge_id":"kb-doc-auto","ocr_mode":"auto","max_pages":2}`))
	reqKB1.Header.Set("Content-Type", "application/json")
	reqKB1.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wKB1, reqKB1)
	require.Equal(t, http.StatusOK, wKB1.Code, wKB1.Body.String())

	wKB2 := httptest.NewRecorder()
	reqKB2 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill",
		bytes.NewBufferString(`{"knowledge_id":"kb-doc-auto","ocr_mode":"auto","max_pages":2}`))
	reqKB2.Header.Set("Content-Type", "application/json")
	reqKB2.Header.Set("X-Test-Tenant-ID", "10")
	r.ServeHTTP(wKB2, reqKB2)
	require.Equal(t, http.StatusOK, wKB2.Code, wKB2.Body.String())
	var kbResp2 struct {
		Success bool                           `json:"success"`
		Data    bookdistill.DistillationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wKB2.Body.Bytes(), &kbResp2))
	require.Equal(t, 2, kbResp2.Data.ResumedFromPage)
	require.Equal(t, 4, kbResp2.Data.ProcessedPages)
	require.Equal(t, 4, kbResp2.Data.PageRoutingStats.NativeTextPages)
	require.Equal(t, []string{"1", "3", "1", "1", "3"}, seenStarts)
}
