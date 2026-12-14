// SPDX-License-Identifier: MIT
package handler

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/ocrreview"
	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

func reviewablePDF(k *types.Knowledge) bool {
	if k == nil || k.Type != "file" || !strings.EqualFold(k.FileType, "pdf") || k.FilePath == "" || k.FileSize <= 0 || k.FileSize > ocrreview.MaxPDFBytes || k.ParseStatus == types.ParseStatusDeleting {
		return false
	}
	meta := k.GetMetadata()
	if quarantine.EvaluateFromReadMetadata(meta).ParseRisk || strings.EqualFold(strings.TrimSpace(meta[quarantine.MetadataKeyQuarantineTagID]), quarantine.ParseRiskTagID) {
		return true
	}
	for _, t := range k.Tags {
		if t != nil && (t.ID == quarantine.ParseRiskTagID || strings.EqualFold(t.Name, quarantine.ParseRiskTagID) || t.Name == "隔离复核") {
			return true
		}
	}
	return false
}

func (h *KnowledgeHandler) OCRReview(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	ctx := c.Request.Context()
	caller := middleware.KBAccessRequest(c).Caller
	_, isKey := types.TenantAPIKeyScopeFromContext(ctx)
	if isKey || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb || caller.UserID == "" || caller.TenantID == 0 {
		c.Error(errors.NewForbiddenError("OCR review requires a signed-in editor"))
		return
	}
	var request ocrreview.Request
	if c.Request.Method == http.MethodGet {
		request.Page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	} else {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if c.ShouldBindJSON(&request) != nil || request.Revision == "" || (request.Action != "recognize" && request.Action != "retry" && request.Action != "confirm" && request.Action != "assist") {
			c.Error(errors.NewBadRequestError("Invalid OCR review request"))
			return
		}
	}
	if !request.Valid() {
		c.Error(errors.NewBadRequestError("Page must be between 1 and 10000"))
		return
	}
	id := c.Param("id")
	k, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}
	if k.TenantID != caller.TenantID {
		c.Error(errors.NewForbiddenError("OCR review is limited to the current workspace"))
		return
	}
	if !reviewablePDF(k) {
		// ID-only lookups do not preload tags. Resolve legacy tag-only quarantine.
		full, e := h.kgService.GetKnowledgeByID(effCtx, id)
		if e != nil || !reviewablePDF(full) || full.TenantID != caller.TenantID || full.KnowledgeBaseID != k.KnowledgeBaseID {
			c.Error(errors.NewBadRequestError("Expected a quarantined PDF up to 100 MiB"))
			return
		}
		k = full
	}
	src := ocrreview.Source{
		Tenant: k.TenantID, KB: k.KnowledgeBaseID, Document: k.ID, Path: k.FilePath, Hash: k.FileHash, Size: k.FileSize,
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			file, _, err := h.kgService.GetKnowledgeFile(ctx, id)
			return file, err
		},
	}
	if assistant, ok := h.kgService.(interface {
		CompareHY4Page(context.Context, string, []byte, int) (string, error)
	}); ok {
		src.Assist = assistant.CompareHY4Page
	}
	page, err := ocrreview.Review(effCtx, src, request)
	switch err {
	case ocrreview.ErrAssistDenied:
		c.Error(errors.NewForbiddenError("Page not approved for HY4"))
	case ocrreview.ErrAssistLimit:
		c.Error(errors.NewTooManyRequestsError("Daily HY4 comparison limit reached"))
	case ocrreview.ErrAssistFailed:
		c.Error(errors.NewServiceUnavailableError("HY4 comparison unavailable"))
	case nil:
		c.JSON(http.StatusOK, gin.H{"success": true, "data": page})
	case ocrreview.ErrStale:
		c.Error(errors.NewConflictError("OCR review changed; refresh this page"))
	case ocrreview.ErrBusy:
		c.Error(errors.NewTooManyRequestsError("OCR review in progress"))
	default:
		c.Error(errors.NewServiceUnavailableError("OCR review storage unavailable"))
	}
}
