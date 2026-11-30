package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeEvaluationService struct {
	runs     map[string]*types.EvaluationDetail
	datasets map[string][]*types.QAPair
}

func newFakeEvaluationService() *fakeEvaluationService {
	return &fakeEvaluationService{
		runs:     make(map[string]*types.EvaluationDetail),
		datasets: make(map[string][]*types.QAPair),
	}
}

func (f *fakeEvaluationService) Evaluation(ctx context.Context, datasetID, kbID, chatID, rerankID string) (*types.EvaluationDetail, error) {
	tid := types.MustTenantIDFromContext(ctx)
	d := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              "eval-task-1",
			TenantID:        tid,
			DatasetID:       datasetID,
			KnowledgeBaseID: kbID,
			Status:          types.EvaluationStatuePending,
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
	h := NewEvaluationHandler(svc)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(types.TenantIDContextKey), uint64(7))
		c.Next()
	})
	r.GET("/api/v1/evaluation/compare", h.CompareEvaluationRuns)
	r.POST("/api/v1/evaluation/runs/compare", h.CompareEvaluationRuns)
	r.POST("/api/v1/evaluation/datasets/import", h.ImportDataset)
	r.GET("/api/v1/evaluation/runs", h.ListEvaluationRuns)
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

	// 4. POST book-distill & GET status
	cpDir := t.TempDir()
	w4 := httptest.NewRecorder()
	body4, _ := json.Marshal(map[string]any{
		"book_id":        "book-sc-1",
		"book_title":     "甘蔗栽培学",
		"crop_domain":    "sugarcane",
		"pages":          []string{"# 第一章 甘蔗品种\nROC22亩产6.45吨。", "第二页：宿根蔗管理技术。"},
		"checkpoint_dir": cpDir,
	})
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/cropcanon/book-distill", bytes.NewReader(body4))
	req4.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w4, req4)
	require.Equal(t, http.StatusOK, w4.Code)

	w5 := httptest.NewRecorder()
	req5 := httptest.NewRequest(http.MethodGet, "/api/v1/cropcanon/book-distill/book-sc-1/status?checkpoint_dir="+cpDir, nil)
	r.ServeHTTP(w5, req5)
	require.Equal(t, http.StatusOK, w5.Code)
}
