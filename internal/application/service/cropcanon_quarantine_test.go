package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestBuildRetrievalParamsAppliesQuarantineByAuditMode(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	kb := &types.KnowledgeBase{
		ID:               "kb-sugarcane",
		TenantID:         1,
		Type:             types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "embed-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}

	engine := buildBoundComposite(t, &fakeRetrieveEngineService{
		engineType: types.PostgresRetrieverEngineType,
		support:    []types.RetrieverType{types.VectorRetrieverType, types.KeywordsRetrieverType},
	})
	svc := &knowledgeBaseService{}

	// 1. audit_mode = false -> BOTH vector & keyword RetrieveParams exclude "parse_risk"
	safeParams, err := svc.buildRetrievalParams(ctx, engine, kb, []*types.KnowledgeBase{kb}, types.SearchParams{
		QueryText:           "sugarcane ROC22",
		QueryEmbedding:      []float32{0.1, 0.2},
		ExcludeKnowledgeIDs: []string{"doc-excluded"},
		AuditMode:           false,
	}, 20)
	require.NoError(t, err)
	require.Len(t, safeParams, 2)
	for _, rp := range safeParams {
		require.False(t, rp.AuditMode)
		require.Contains(t, rp.ExcludeTagIDs, quarantine.ParseRiskTagID)
		require.Contains(t, rp.ExcludeKnowledgeIDs, "doc-excluded")
	}

	// 2. audit_mode = true -> BOTH vector & keyword RetrieveParams omit "parse_risk"
	auditParams, err := svc.buildRetrievalParams(ctx, engine, kb, []*types.KnowledgeBase{kb}, types.SearchParams{
		QueryText:      "sugarcane ROC22",
		QueryEmbedding: []float32{0.1, 0.2},
		AuditMode:      true,
	}, 20)
	require.NoError(t, err)
	require.Len(t, auditParams, 2)
	for _, rp := range auditParams {
		require.True(t, rp.AuditMode)
		require.NotContains(t, rp.ExcludeTagIDs, quarantine.ParseRiskTagID)
	}
}

func TestBuildSearchResultSurfacesParseRiskMetadataInAuditMode(t *testing.T) {
	knowledge := &types.Knowledge{
		ID:              "doc-risk-1",
		KnowledgeBaseID: "kb-sugarcane",
		Title:           "Scanned Monograph 1995",
	}
	tagID, err := quarantine.ApplyToKnowledge(knowledge, quarantine.EvaluateFromReadMetadata(map[string]string{
		"parse_risk":          "true",
		"parse_quality_score": "0.35",
		"risk_reasons":        `["page_2:GARBLED:pua_span_garbled"]`,
		"parse_engine":        "builtin",
	}))
	require.NoError(t, err)
	require.Equal(t, quarantine.ParseRiskTagID, tagID)

	chunk := &types.Chunk{
		ID:              "chunk-risk-1",
		KnowledgeID:     knowledge.ID,
		KnowledgeBaseID: knowledge.KnowledgeBaseID,
		TagID:           tagID,
		Content:         "Scanned page content",
		ChunkType:       types.ChunkTypeText,
	}

	svc := &knowledgeBaseService{}
	sr := svc.buildSearchResult(chunk, knowledge, 0.92, types.MatchTypeKeywords, chunk.Content)
	require.Equal(t, "true", sr.Metadata["parse_risk"])
	require.Equal(t, "0.3500", sr.Metadata["parse_quality_score"])
	require.Equal(t, quarantine.ParseRiskTagID, sr.Metadata["quarantine_tag_id"])

	var reasons []string
	require.NoError(t, json.Unmarshal([]byte(sr.Metadata["risk_reasons"]), &reasons))
	require.Equal(t, []string{"page_2:GARBLED:pua_span_garbled"}, reasons)
}

func TestValidateParserEngineOverrideURLsCoversGrobidEndpoint(t *testing.T) {
	err := validateParserEngineOverrideURLs(map[string]string{
		"grobid_endpoint": "http://169.254.169.254/latest/meta-data",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "grobid_endpoint")
}
