package service

import (
	"context"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// ValidateQAAuditScope resolves the same scope as execution before an SSE
// response begins. Execution rechecks it to avoid relying on an HTTP caller.
func (s *sessionService) ValidateQAAuditScope(ctx context.Context, req *types.QARequest) error {
	if req == nil || req.SharedAgentReadOnly {
		return errors.NewForbiddenError("audit_mode is unavailable to read-only shared agents")
	}
	kbIDs, docIDs, err := s.resolveKnowledgeBases(ctx, req)
	if err != nil {
		return err
	}
	targets, err := s.buildSearchTargets(ctx, s.resolveRetrievalTenantID(ctx, req), kbIDs, docIDs, req.TagScopes)
	if err != nil {
		return err
	}
	return s.authorizeAuditTargets(ctx, targets)
}

func (s *sessionService) authorizeAuditTargets(ctx context.Context, targets types.SearchTargets) error {
	if !types.AuditModeFromContext(ctx) {
		return nil
	}
	caller := types.CallerFromContext(ctx).Normalize()
	scope, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	if apiKey && !scope.FullAccess && !scope.HasCapability(types.APIKeyCapabilityIngest) {
		return errors.NewForbiddenError("audit_mode requires ingest capability")
	}
	if !apiKey && !caller.Role.HasPermission(types.TenantRoleContributor) {
		return errors.NewForbiddenError("audit_mode requires knowledge base ownership or Admin+ role")
	}
	for _, target := range targets {
		if target == nil {
			continue
		}
		// Membership of the execution tenant never grants audit access to the
		// caller's foreign/shared resources.
		if target.TenantID != caller.TenantID {
			return errors.NewForbiddenError("audit_mode cannot inspect a foreign tenant's knowledge base")
		}
		kb, err := s.knowledgeBaseService.GetKnowledgeBaseByID(ctx, target.KnowledgeBaseID)
		if err != nil || kb == nil || kb.TenantID != caller.TenantID {
			return errors.NewForbiddenError("audit source is unavailable")
		}
		if !apiKey && !caller.Role.HasPermission(types.TenantRoleAdmin) && (caller.UserID == "" || kb.CreatorID != caller.UserID) {
			return errors.NewForbiddenError("audit_mode requires ownership of every selected knowledge base")
		}
	}
	return nil
}
