// SPDX-License-Identifier: MIT
package handler

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestOCRReviewRejectAPIKey(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := types.WithPrincipalAuthSource(context.Background(), types.AuthSourceAPITenantKey)
	c.Request = httptest.NewRequest("GET", "/knowledge/doc/ocr-review?page=1", nil).WithContext(ctx)
	(&KnowledgeHandler{}).OCRReview(c)
	require.Len(t, c.Errors, 1)
	require.Contains(t, c.Errors[0].Error(), "signed-in editor")
}

func TestOCRQuarantineEligibility(t *testing.T) {
	k := &types.Knowledge{Type: "file", FileType: "pdf", FilePath: "resource://fixture", FileSize: 128}
	require.False(t, reviewablePDF(k))
	k.Metadata = types.JSON(`{"quarantine_tag_id":"parse_risk"}`)
	require.True(t, reviewablePDF(k))
	k.Metadata = nil
	k.Tags = []*types.KnowledgeTag{{Name: "隔离复核"}}
	require.True(t, reviewablePDF(k))
	k.FileType = "png"
	require.False(t, reviewablePDF(k))
}
