package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type auditKBFixture struct {
	interfaces.KnowledgeBaseService
}

func (auditKBFixture) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	owner := "caller"
	if id == "other" {
		owner = "other-user"
	}
	return &types.KnowledgeBase{ID: id, TenantID: 7, CreatorID: owner}, nil
}

func TestAuditTargetsRequireOwnershipOfEveryKBAndPreserveCallerTenant(t *testing.T) {
	s := &sessionService{knowledgeBaseService: auditKBFixture{}}
	for _, tc := range []struct {
		name         string
		role         types.TenantRole
		kb           string
		targetTenant uint64
		scope        *types.TenantAPIKeyScope
		allowed      bool
	}{
		{"viewer", types.TenantRoleViewer, "own", 7, nil, false},
		{"creator", types.TenantRoleContributor, "own", 7, nil, true},
		{"noncreator", types.TenantRoleContributor, "other", 7, nil, false},
		{"admin", types.TenantRoleAdmin, "other", 7, nil, true},
		{"foreign_admin", types.TenantRoleAdmin, "own", 8, nil, false},
		{"retrieve_key", types.TenantRoleViewer, "own", 7, &types.TenantAPIKeyScope{Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)}}, false},
		{"ingest_key", types.TenantRoleViewer, "own", 7, &types.TenantAPIKeyScope{Capabilities: types.StringArray{string(types.APIKeyCapabilityIngest)}}, true},
		{"foreign_full_key", types.TenantRoleViewer, "own", 8, &types.TenantAPIKeyScope{FullAccess: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, UserID: "caller", Role: tc.role})
			ctx = types.WithQARuntimeOptions(ctx, types.QARuntimeOptions{AuditMode: true})
			if tc.scope != nil {
				ctx = types.WithTenantAPIKeyScope(ctx, *tc.scope)
			}
			targets := types.SearchTargets{{KnowledgeBaseID: "own", TenantID: 7}, {KnowledgeBaseID: tc.kb, TenantID: tc.targetTenant}}
			err := s.authorizeAuditTargets(ctx, targets)
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
