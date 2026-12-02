package handler

import (
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// Client verification flags and source snippets are never a provenance proof.
// Load a completed, authorized turn and use only its persisted result.
func (h *WikiPageHandler) resolvePromotionSource(c *gin.Context, req *service.WikiPromoteQARequest) error {
	if strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.MessageID) == "" {
		return errors.NewBadRequestError("session_id and message_id are required to promote a verified answer")
	}
	if h.messageService == nil {
		return errors.NewServiceUnavailableError("Message verification is unavailable")
	}
	message, err := h.messageService.GetMessage(c.Request.Context(), req.SessionID, req.MessageID)
	if err != nil || message == nil {
		return errors.NewNotFoundError("Source message not found")
	}
	var result verifier.VerificationResult
	if message.Role != "assistant" || !message.IsCompleted || json.Unmarshal(message.Verification, &result) != nil ||
		result.Status != verifier.StatusSupported || result.Abstained || result.CitationsCleared || len(result.Conflicts) != 0 {
		return errors.NewConflictError("Source message is incomplete or has no supported verification result")
	}
	sources := make([]service.WikiPromoteQASource, 0, len(message.KnowledgeReferences))
	checked := make(map[string]bool)
	verified := make(map[string]bool, len(result.VerifiedCitations))
	for _, id := range result.VerifiedCitations {
		verified[id] = true
	}
	byChunk := make(map[string]string)
	for _, source := range message.KnowledgeReferences {
		if source == nil {
			continue
		}
		label := source.Metadata["citation_id"]
		if !verified[label] {
			continue
		}
		if source.KnowledgeBaseID == "" || source.Metadata["source_type"] == "wiki" {
			return errors.NewConflictError("Promotion requires verified document sources")
		}
		byChunk[source.ID] = label
		if !checked[source.KnowledgeBaseID] {
			if _, err := resolveHandlerKBAccessFor(c, source.KnowledgeBaseID, h.kbService, nil, nil, types.OrgRoleViewer); err != nil {
				return err
			}
			checked[source.KnowledgeBaseID] = true
		}
		sources = append(sources, service.WikiPromoteQASource{
			Label: label, Title: source.KnowledgeTitle, KnowledgeID: source.KnowledgeID,
			ChunkID: source.ID, Snippet: source.Content,
		})
	}
	if len(sources) == 0 {
		return errors.NewConflictError("Source message has no stored citations")
	}
	answer, err := verifier.NormalizeStoredCitations(message.Content, byChunk)
	if err != nil {
		return errors.NewConflictError(err.Error())
	}
	req.Answer, req.Sources = answer, sources
	req.Verified, req.Abstained, req.VerificationStatus = true, false, string(result.Status)
	return nil
}
