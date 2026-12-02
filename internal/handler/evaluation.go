package handler

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// EvaluationHandler handles evaluation related HTTP requests
type EvaluationHandler struct {
	evaluationService   interfaces.EvaluationService // Service for evaluation operations
	bookDistiller       *bookdistill.Distiller       // Rolling-memory monograph distiller
	bookDistillIngestor *service.BookDistillIngestor // Multi-format book extractor & OCR orchestrator
}

// NewEvaluationHandler creates a new EvaluationHandler instance
func NewEvaluationHandler(evaluationService interfaces.EvaluationService) *EvaluationHandler {
	return NewEvaluationHandlerWithDistiller(evaluationService, bookdistill.NewDistiller(nil, ""))
}

// NewEvaluationHandlerWithDistiller creates an EvaluationHandler with an injected Distiller instance.
func NewEvaluationHandlerWithDistiller(evaluationService interfaces.EvaluationService, distiller *bookdistill.Distiller) *EvaluationHandler {
	if distiller == nil {
		distiller = bookdistill.NewDistiller(nil, "")
	}
	return &EvaluationHandler{
		evaluationService: evaluationService,
		bookDistiller:     distiller,
	}
}

// WithBookDistillIngestor attaches a multi-format book ingestor for knowledge_id and /upload distillation.
func (e *EvaluationHandler) WithBookDistillIngestor(ingestor *service.BookDistillIngestor) *EvaluationHandler {
	if e != nil {
		e.bookDistillIngestor = ingestor
	}
	return e
}

func (e *EvaluationHandler) getBookDistiller() *bookdistill.Distiller {
	if e != nil && e.bookDistiller != nil {
		return e.bookDistiller
	}
	return bookdistill.NewDistiller(nil, "")
}

func evaluationContextWithTenant(c *gin.Context) (context.Context, uint64, bool) {
	ctx := c.Request.Context()
	if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok && tid > 0 {
		return ctx, tid, true
	}
	if val, exists := c.Get(string(types.TenantIDContextKey)); exists {
		if tid, ok := val.(uint64); ok && tid > 0 {
			return context.WithValue(ctx, types.TenantIDContextKey, tid), tid, true
		}
	}
	return ctx, 0, false
}

const (
	// maxEvaluationBodyBytes caps dataset import and book-distill HTTP request bodies at 32 MiB.
	maxEvaluationBodyBytes = 32 << 20
	// maxBookDistillUploadBodyBytes caps multipart book-distill uploads (64 MiB file + 4 MiB form overhead).
	maxBookDistillUploadBodyBytes = service.MaxBookDistillUploadBytes + (4 << 20)
)

func handleEvaluationServiceError(c *gin.Context, err error) {
	var appErr *errors.AppError
	if stderrors.As(err, &appErr) {
		c.Error(appErr)
		return
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "tenant ID does not match"):
		c.Error(errors.NewForbiddenError("Forbidden"))
	case strings.Contains(msg, "not found"):
		c.Error(errors.NewNotFoundError(msg))
	default:
		c.Error(errors.NewInternalServerError(msg))
	}
}

// EvaluationRequest contains parameters for evaluation request
type EvaluationRequest struct {
	DatasetID       string   `json:"dataset_id"`               // ID of dataset to evaluate
	KnowledgeBaseID string   `json:"knowledge_base_id"`        // ID of knowledge base to use
	ChatModelID     string   `json:"chat_id"`                  // ID of chat model to use
	RerankModelID   string   `json:"rerank_id"`                // ID of rerank model to use
	VersionTag      string   `json:"version_tag,omitempty"`    // Optional version/release tag for run comparison
	DatasetFormat   string   `json:"dataset_format,omitempty"` // Optional dataset format override (SugarcaneLit / AgriLit / CropBridge / Stats)
	CropScope       []string `json:"crop_scope,omitempty"`     // Optional crop domain scope filter
	AuditMode       bool     `json:"audit_mode,omitempty"`     // Optional strict parse-risk audit mode
}

// Evaluation godoc
// @Summary      执行评估
// @Description  对知识库进行评估测试
// @Tags         评估
// @Accept       json
// @Produce      json
// @Param        request  body      EvaluationRequest  true  "评估请求参数"
// @Success      200      {object}  handler.DataResponse{data=types.EvaluationDetail}  "评估任务"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /evaluation/ [post]
func (e *EvaluationHandler) Evaluation(c *gin.Context) {
	ctx, tenantID, ok := evaluationContextWithTenant(c)
	if !ok {
		logger.Error(ctx, "Failed to get tenant ID")
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	var request EvaluationRequest
	if err := c.ShouldBind(&request); err != nil {
		logger.Error(ctx, "Failed to parse request parameters", err)
		c.Error(errors.NewBadRequestError("Invalid request parameters").WithDetails(err.Error()))
		return
	}

	logger.Infof(ctx, "Executing evaluation, tenant: %v, dataset: %s, knowledge_base: %s, chat: %s, rerank: %s, version_tag: %s, format: %s",
		tenantID,
		secutils.SanitizeForLog(request.DatasetID),
		secutils.SanitizeForLog(request.KnowledgeBaseID),
		secutils.SanitizeForLog(request.ChatModelID),
		secutils.SanitizeForLog(request.RerankModelID),
		secutils.SanitizeForLog(request.VersionTag),
		secutils.SanitizeForLog(request.DatasetFormat),
	)

	sanitizedCropScope := make([]string, 0, len(request.CropScope))
	for _, crop := range request.CropScope {
		if cleaned := secutils.SanitizeForLog(strings.TrimSpace(crop)); cleaned != "" {
			sanitizedCropScope = append(sanitizedCropScope, cleaned)
		}
	}

	task, err := e.evaluationService.Evaluation(ctx,
		secutils.SanitizeForLog(request.DatasetID),
		secutils.SanitizeForLog(request.KnowledgeBaseID),
		secutils.SanitizeForLog(request.ChatModelID),
		secutils.SanitizeForLog(request.RerankModelID),
		types.EvaluationRunOptions{
			VersionTag:    secutils.SanitizeForLog(request.VersionTag),
			DatasetFormat: secutils.SanitizeForLog(request.DatasetFormat),
			CropScope:     sanitizedCropScope,
			AuditMode:     request.AuditMode,
		},
	)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		handleEvaluationServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    task,
	})
}

// GetEvaluationRequest contains parameters for getting evaluation result
type GetEvaluationRequest struct {
	TaskID string `form:"task_id" binding:"required"` // ID of evaluation task
}

// GetEvaluationResult godoc
// @Summary      获取评估结果
// @Description  根据任务ID获取评估结果
// @Tags         评估
// @Accept       json
// @Produce      json
// @Param        task_id  query     string  true  "评估任务ID"
// @Success      200      {object}  handler.DataResponse{data=types.EvaluationDetail}  "评估结果"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /evaluation/ [get]
func (e *EvaluationHandler) GetEvaluationResult(c *gin.Context) {
	ctx, _, ok := evaluationContextWithTenant(c)
	if !ok {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	var request GetEvaluationRequest
	if err := c.ShouldBind(&request); err != nil {
		logger.Error(ctx, "Failed to parse request parameters", err)
		c.Error(errors.NewBadRequestError("Invalid request parameters").WithDetails(err.Error()))
		return
	}

	result, err := e.evaluationService.EvaluationResult(ctx, secutils.SanitizeForLog(request.TaskID))
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		handleEvaluationServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

// ListEvaluationRuns returns persisted evaluation tasks for the caller's tenant.
func (e *EvaluationHandler) ListEvaluationRuns(c *gin.Context) {
	ctx, _, ok := evaluationContextWithTenant(c)
	if !ok {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}
	datasetID := secutils.SanitizeForLog(c.Query("dataset_id"))
	runs, err := e.evaluationService.ListEvaluationRuns(ctx, datasetID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		handleEvaluationServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    runs,
	})
}

// CompareEvaluationRequest contains parameters for cross-version run comparison.
type CompareEvaluationRequest struct {
	BaseRunID   string `form:"base_run_id" json:"base_run_id"`
	TargetRunID string `form:"target_run_id" json:"target_run_id"`
}

// CompareEvaluationRuns computes exact agronomy & retrieval metric deltas between two runs.
func (e *EvaluationHandler) CompareEvaluationRuns(c *gin.Context) {
	ctx, _, ok := evaluationContextWithTenant(c)
	if !ok {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	var req CompareEvaluationRequest
	req.BaseRunID = strings.TrimSpace(c.Query("base_run_id"))
	req.TargetRunID = strings.TrimSpace(c.Query("target_run_id"))
	if (req.BaseRunID == "" || req.TargetRunID == "") && c.Request.ContentLength != 0 {
		_ = c.ShouldBindJSON(&req)
	}
	req.BaseRunID = strings.TrimSpace(req.BaseRunID)
	req.TargetRunID = strings.TrimSpace(req.TargetRunID)
	if req.BaseRunID == "" || req.TargetRunID == "" {
		c.Error(errors.NewBadRequestError("base_run_id and target_run_id are required"))
		return
	}

	diff, err := e.evaluationService.CompareEvaluationRuns(
		ctx,
		secutils.SanitizeForLog(req.BaseRunID),
		secutils.SanitizeForLog(req.TargetRunID),
	)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		handleEvaluationServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    diff,
	})
}

// ImportDatasetRequest represents an Agronomy Bench dataset import payload.
type ImportDatasetRequest struct {
	DatasetID string          `json:"dataset_id" binding:"required"`
	Format    string          `json:"format"`
	Payload   string          `json:"payload,omitempty"`
	Cases     json.RawMessage `json:"cases,omitempty"`
}

// ImportDataset imports SugarcaneLit, AgriLit, CropBridge, or Stats dataset JSON/JSONL cases.
func (e *EvaluationHandler) ImportDataset(c *gin.Context) {
	ctx, _, ok := evaluationContextWithTenant(c)
	if !ok {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	if c.Request != nil && c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxEvaluationBodyBytes)
	}

	var req ImportDatasetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if stderrors.As(err, &maxBytesErr) {
			c.Error(&errors.AppError{
				Code:     errors.ErrBadRequest,
				Message:  "dataset import payload exceeds 32 MiB limit",
				HTTPCode: http.StatusRequestEntityTooLarge,
			})
			return
		}
		c.Error(errors.NewBadRequestError("Invalid dataset import payload").WithDetails(err.Error()))
		return
	}

	rawBytes := []byte(strings.TrimSpace(req.Payload))
	if len(rawBytes) == 0 && len(req.Cases) > 0 {
		rawBytes = req.Cases
	}
	if len(rawBytes) == 0 {
		c.Error(errors.NewBadRequestError("dataset payload or cases array is required"))
		return
	}

	pairs, err := e.evaluationService.ImportDataset(
		ctx,
		secutils.SanitizeForLog(req.DatasetID),
		secutils.SanitizeForLog(req.Format),
		rawBytes,
	)
	if err != nil {
		c.Error(errors.NewBadRequestError("Failed to import dataset").WithDetails(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"dataset_id": req.DatasetID,
			"format":     req.Format,
			"count":      len(pairs),
		},
	})
}

func handleBookDistillError(c *gin.Context, err error) {
	var appErr *errors.AppError
	if stderrors.As(err, &appErr) {
		c.Error(appErr)
		return
	}
	switch {
	case stderrors.Is(err, bookdistill.ErrTenantMismatch),
		stderrors.Is(err, service.ErrBookDistillTenantForbidden),
		strings.Contains(err.Error(), "tenant ID does not match"):
		c.Error(errors.NewForbiddenError("Forbidden"))
	case stderrors.Is(err, service.ErrBookDistillNotFound):
		c.Error(errors.NewNotFoundError(err.Error()))
	case stderrors.Is(err, service.ErrBookDistillTooLarge):
		c.Error(&errors.AppError{
			Code:     errors.ErrBadRequest,
			Message:  err.Error(),
			HTTPCode: http.StatusRequestEntityTooLarge,
		})
	case stderrors.Is(err, bookdistill.ErrInvalidBookPath),
		stderrors.Is(err, bookdistill.ErrSHA256Mismatch),
		stderrors.Is(err, bookdistill.ErrInterrupted),
		stderrors.Is(err, service.ErrBookDistillValidation),
		strings.Contains(err.Error(), "pages cannot be empty"),
		strings.Contains(err.Error(), "unsupported ocr_mode"),
		strings.Contains(err.Error(), "exceeds total_pages"),
		strings.Contains(err.Error(), "start_page must be"),
		strings.Contains(err.Error(), "max_pages must be"):
		c.Error(errors.NewBadRequestError("Book distillation stopped or failed").WithDetails(err.Error()))
	case stderrors.Is(err, context.Canceled), stderrors.Is(err, context.DeadlineExceeded):
		c.Error(&errors.AppError{
			Code:     errors.ErrTimeout,
			Message:  "Book distillation timed out or canceled",
			Details:  err.Error(),
			HTTPCode: http.StatusGatewayTimeout,
		})
	default:
		c.Error(errors.NewInternalServerError("Book distillation failed").WithDetails(err.Error()))
	}
}

func deriveBookID(fileName, fallbackID string) string {
	stem := strings.TrimSpace(strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName)))
	if stem != "" && stem != "." {
		return bookdistill.SanitizeBookID(stem)
	}
	if clean := strings.TrimSpace(fallbackID); clean != "" {
		return bookdistill.SanitizeBookID(clean)
	}
	return "default-monograph"
}

func deriveBookTitle(fileName, fallbackTitle string) string {
	stem := strings.TrimSpace(strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName)))
	if stem != "" && stem != "." {
		return stem
	}
	return fallbackTitle
}

func parseOptionalNonNegIntForm(c *gin.Context, key string) (int, error) {
	raw := strings.TrimSpace(c.PostForm(key))
	if raw == "" {
		return 0, nil
	}
	val, err := strconv.Atoi(raw)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return val, nil
}

func parseOptionalBoolForm(c *gin.Context, key string) (bool, error) {
	raw := strings.TrimSpace(c.PostForm(key))
	if raw == "" {
		return false, nil
	}
	val, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return val, nil
}

func peekBookDistillCheckpoint(distiller *bookdistill.Distiller, tenantID uint64, bookID string) (*bookdistill.CheckpointState, error) {
	if distiller == nil {
		return nil, nil
	}
	cp, err := distiller.LoadCheckpoint(tenantID, bookID, "")
	if err != nil {
		if stderrors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return cp, nil
}

// RunBookDistill triggers or resumes rolling-memory monograph distillation with SHA-256 checkpoint verification.
func (e *EvaluationHandler) RunBookDistill(c *gin.Context) {
	ctx, tenantID, ok := evaluationContextWithTenant(c)
	if !ok || tenantID == 0 {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	if _, hasQueryCP := c.GetQuery("checkpoint_dir"); hasQueryCP {
		c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
		return
	}

	if c.Request == nil || c.Request.Body == nil {
		c.Error(errors.NewBadRequestError("Invalid book-distill request"))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxEvaluationBodyBytes)
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if stderrors.As(err, &maxBytesErr) {
			c.Error(&errors.AppError{
				Code:     errors.ErrBadRequest,
				Message:  "book-distill request body exceeds 32 MiB limit",
				HTTPCode: http.StatusRequestEntityTooLarge,
			})
			return
		}
		c.Error(errors.NewBadRequestError("Invalid book-distill request").WithDetails(err.Error()))
		return
	}

	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &rawFields); err != nil {
		c.Error(errors.NewBadRequestError("Invalid book-distill request").WithDetails(err.Error()))
		return
	}
	if _, hasBodyCP := rawFields["checkpoint_dir"]; hasBodyCP {
		c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
		return
	}

	var req bookdistill.DistillRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		c.Error(errors.NewBadRequestError("Invalid book-distill request").WithDetails(err.Error()))
		return
	}
	req.TenantID = tenantID
	req.CheckpointDir = ""

	if knowledgeID := strings.TrimSpace(req.KnowledgeID); knowledgeID != "" && len(req.Pages) == 0 {
		if e.bookDistillIngestor == nil {
			c.Error(errors.NewInternalServerError("Book distillation ingestor is unavailable"))
			return
		}

		distiller := e.getBookDistiller()
		var resumeCP *bookdistill.CheckpointState
		var resumeLookup func(fileName string) (*bookdistill.CheckpointState, error)
		if !req.Reset && req.StartPage <= 0 {
			if explicitBookID := strings.TrimSpace(req.BookID); explicitBookID != "" {
				var cpErr error
				resumeCP, cpErr = peekBookDistillCheckpoint(distiller, tenantID, explicitBookID)
				if cpErr != nil {
					handleBookDistillError(c, cpErr)
					return
				}
			} else {
				resumeLookup = func(fileName string) (*bookdistill.CheckpointState, error) {
					derivedID := deriveBookID(fileName, "kb-"+knowledgeID)
					return peekBookDistillCheckpoint(distiller, tenantID, derivedID)
				}
			}
		}

		ingested, ingestErr := e.bookDistillIngestor.ExtractPagesFromKnowledge(ctx, knowledgeID, service.BookDistillIngestOptions{
			OCRMode:                req.OCRMode,
			StartPage:              req.StartPage,
			MaxPages:               req.MaxPages,
			SourceFormat:           req.SourceFormat,
			ResumeCheckpoint:       resumeCP,
			ResumeCheckpointLookup: resumeLookup,
		})
		if ingestErr != nil {
			handleBookDistillError(c, ingestErr)
			return
		}
		if strings.TrimSpace(req.BookID) == "" {
			req.BookID = deriveBookID(ingested.FileName, "kb-"+knowledgeID)
		}
		if strings.TrimSpace(req.BookTitle) == "" {
			req.BookTitle = deriveBookTitle(ingested.FileName, req.BookID)
		}
		if ingested.AlreadyCompleted && ingested.CompletedCheckpoint != nil {
			res := distiller.BuildResultFromCheckpoint(ingested.CompletedCheckpoint)
			res.CheckpointPath = ""
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    res,
			})
			return
		}

		req.Pages = ingested.Pages
		req.PageNumbers = ingested.PageNumbers
		req.TotalBookPages = ingested.TotalPages
		req.SourceFormat = ingested.SourceFormat
		req.OCRMode = ingested.OCRMode
		req.SourceSHA256 = ingested.SourceSHA256
		req.PageRoutingStats = ingested.Stats
		if req.StartPage <= 0 && ingested.Stats != nil && ingested.Stats.StartPage > 0 {
			req.StartPage = ingested.Stats.StartPage
		}
	}

	res, err := e.getBookDistiller().Distill(ctx, req)
	if err != nil {
		handleBookDistillError(c, err)
		return
	}

	res.CheckpointPath = "" // Never publish a server filesystem path.

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}

// RunBookDistillUpload ingests an uploaded monograph (.pdf, .epub, .docx, .md, .txt) via
// multi-format pagination and selective Speed×Quality OCR, then runs rolling distillation.
func (e *EvaluationHandler) RunBookDistillUpload(c *gin.Context) {
	ctx, tenantID, ok := evaluationContextWithTenant(c)
	if !ok || tenantID == 0 {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	if _, hasQueryCP := c.GetQuery("checkpoint_dir"); hasQueryCP {
		c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
		return
	}

	if c.Request == nil || c.Request.Body == nil {
		c.Error(errors.NewBadRequestError("Invalid book-distill upload request"))
		return
	}
	if c.Request.ContentLength > maxBookDistillUploadBodyBytes {
		c.Error(&errors.AppError{
			Code:     errors.ErrBadRequest,
			Message:  "book-distill upload exceeds 64 MiB limit",
			HTTPCode: http.StatusRequestEntityTooLarge,
		})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBookDistillUploadBodyBytes)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		var maxBytesErr *http.MaxBytesError
		if stderrors.As(err, &maxBytesErr) || strings.Contains(err.Error(), "http: request body too large") {
			c.Error(&errors.AppError{
				Code:     errors.ErrBadRequest,
				Message:  "book-distill upload exceeds 64 MiB limit",
				HTTPCode: http.StatusRequestEntityTooLarge,
			})
			return
		}
		c.Error(errors.NewBadRequestError("Invalid multipart book-distill upload").WithDetails(err.Error()))
		return
	}
	defer func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
	}()

	if c.Request.MultipartForm != nil {
		if _, hasFormCP := c.Request.MultipartForm.Value["checkpoint_dir"]; hasFormCP {
			c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
			return
		}
		if _, hasFileCP := c.Request.MultipartForm.File["checkpoint_dir"]; hasFileCP {
			c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
			return
		}
	}

	fileHeader, err := c.FormFile("file")
	if err != nil || fileHeader == nil {
		c.Error(errors.NewBadRequestError("book file is required"))
		return
	}
	if fileHeader.Size > service.MaxBookDistillUploadBytes {
		c.Error(&errors.AppError{
			Code:     errors.ErrBadRequest,
			Message:  "book-distill upload exceeds 64 MiB limit",
			HTTPCode: http.StatusRequestEntityTooLarge,
		})
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		c.Error(errors.NewBadRequestError("Failed to open uploaded book file").WithDetails(err.Error()))
		return
	}
	defer f.Close()

	fileBytes, err := io.ReadAll(io.LimitReader(f, service.MaxBookDistillUploadBytes+1))
	if err != nil {
		c.Error(errors.NewBadRequestError("Failed to read uploaded book file").WithDetails(err.Error()))
		return
	}
	if len(fileBytes) > service.MaxBookDistillUploadBytes {
		c.Error(&errors.AppError{
			Code:     errors.ErrBadRequest,
			Message:  "book-distill upload exceeds 64 MiB limit",
			HTTPCode: http.StatusRequestEntityTooLarge,
		})
		return
	}
	if len(fileBytes) == 0 {
		c.Error(errors.NewBadRequestError("uploaded book file cannot be empty"))
		return
	}

	startPage, err := parseOptionalNonNegIntForm(c, "start_page")
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	maxPages, err := parseOptionalNonNegIntForm(c, "max_pages")
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	stopAfterPage, err := parseOptionalNonNegIntForm(c, "stop_after_page")
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	reset, err := parseOptionalBoolForm(c, "reset")
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	if e.bookDistillIngestor == nil {
		c.Error(errors.NewInternalServerError("Book distillation ingestor is unavailable"))
		return
	}

	bookID := strings.TrimSpace(c.PostForm("book_id"))
	if bookID == "" {
		bookID = deriveBookID(fileHeader.Filename, "upload")
	}
	bookTitle := strings.TrimSpace(c.PostForm("book_title"))
	if bookTitle == "" {
		bookTitle = deriveBookTitle(fileHeader.Filename, bookID)
	}

	distiller := e.getBookDistiller()
	var resumeCP *bookdistill.CheckpointState
	if !reset && startPage <= 0 {
		var cpErr error
		resumeCP, cpErr = peekBookDistillCheckpoint(distiller, tenantID, bookID)
		if cpErr != nil {
			handleBookDistillError(c, cpErr)
			return
		}
	}

	ocrMode := strings.TrimSpace(c.PostForm("ocr_mode"))
	sourceFormat := strings.TrimSpace(c.PostForm("source_format"))
	ingested, err := e.bookDistillIngestor.ExtractPagesFromBytes(ctx, fileHeader.Filename, fileBytes, service.BookDistillIngestOptions{
		OCRMode:          ocrMode,
		StartPage:        startPage,
		MaxPages:         maxPages,
		SourceFormat:     sourceFormat,
		ResumeCheckpoint: resumeCP,
	})
	if err != nil {
		handleBookDistillError(c, err)
		return
	}
	if ingested.AlreadyCompleted && ingested.CompletedCheckpoint != nil {
		res := distiller.BuildResultFromCheckpoint(ingested.CompletedCheckpoint)
		res.CheckpointPath = ""
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    res,
		})
		return
	}

	effectiveStartPage := startPage
	if effectiveStartPage <= 0 && ingested.Stats != nil && ingested.Stats.StartPage > 0 {
		effectiveStartPage = ingested.Stats.StartPage
	}

	res, err := distiller.Distill(ctx, bookdistill.DistillRequest{
		TenantID:         tenantID,
		BookID:           bookID,
		BookTitle:        bookTitle,
		CropDomain:       strings.TrimSpace(c.PostForm("crop_domain")),
		OCRMode:          ingested.OCRMode,
		StartPage:        effectiveStartPage,
		MaxPages:         maxPages,
		SourceFormat:     ingested.SourceFormat,
		Pages:            ingested.Pages,
		PageNumbers:      ingested.PageNumbers,
		TotalBookPages:   ingested.TotalPages,
		SourceSHA256:     ingested.SourceSHA256,
		PageRoutingStats: ingested.Stats,
		CheckpointDir:    "", // Never accepted from client.
		Reset:            reset,
		StopAfterPage:    stopAfterPage,
	})
	if err != nil {
		handleBookDistillError(c, err)
		return
	}

	res.CheckpointPath = "" // Never publish a server filesystem path.

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}

// GetBookDistillStatus retrieves the persisted SHA-256 checkpoint status for a monograph distillation job.
func (e *EvaluationHandler) GetBookDistillStatus(c *gin.Context) {
	_, tenantID, ok := evaluationContextWithTenant(c)
	if !ok || tenantID == 0 {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	if _, hasQueryCP := c.GetQuery("checkpoint_dir"); hasQueryCP {
		c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
		return
	}
	if c.Request != nil && c.Request.Body != nil && c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxEvaluationBodyBytes)
		if rawBody, err := io.ReadAll(c.Request.Body); err == nil && len(bytes.TrimSpace(rawBody)) > 0 {
			var rawFields map[string]json.RawMessage
			if json.Unmarshal(rawBody, &rawFields) == nil {
				if _, hasBodyCP := rawFields["checkpoint_dir"]; hasBodyCP {
					c.Error(errors.NewBadRequestError("checkpoint_dir override is not permitted"))
					return
				}
			}
		}
	}

	bookID := strings.TrimSpace(c.Param("book_id"))
	if bookID == "" {
		bookID = strings.TrimSpace(c.Query("book_id"))
	}
	if bookID == "" {
		c.Error(errors.NewBadRequestError("book_id is required"))
		return
	}

	state, err := e.getBookDistiller().LoadCheckpoint(tenantID, secutils.SanitizeForLog(bookID), "")
	if err != nil {
		if stderrors.Is(err, bookdistill.ErrTenantMismatch) {
			c.Error(errors.NewForbiddenError("Forbidden"))
			return
		}
		if stderrors.Is(err, bookdistill.ErrInvalidBookPath) {
			c.Error(errors.NewBadRequestError("Invalid book_id"))
			return
		}
		c.Error(errors.NewNotFoundError("Book distillation checkpoint not found"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    state,
	})
}
