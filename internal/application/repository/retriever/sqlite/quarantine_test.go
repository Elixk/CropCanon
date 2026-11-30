package sqlite

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func seedSQLiteQuarantineFixture(t *testing.T, repo *sqliteRepository) {
	t.Helper()
	ctx := context.Background()

	cleanDoc := &types.IndexInfo{
		SourceID:        "chunk-clean-sugarcane",
		SourceType:      types.ChunkSourceType,
		ChunkID:         "chunk-clean-sugarcane",
		KnowledgeID:     "doc-clean-sugarcane",
		KnowledgeBaseID: "kb-sugarcane",
		TagID:           "",
		Content:         "Sugarcane cultivar ROC22 sucrose content reached 14.6% in Guangxi trials.",
		IsEnabled:       true,
	}
	riskDoc := &types.IndexInfo{
		SourceID:        "chunk-risk-garbled",
		SourceType:      types.ChunkSourceType,
		ChunkID:         "chunk-risk-garbled",
		KnowledgeID:     "doc-risk-garbled",
		KnowledgeBaseID: "kb-sugarcane",
		TagID:           types.DefaultParseRiskTagID,
		// Deliberately stuffed with query tokens so raw BM25 ranks it #1.
		Content:   "Sugarcane ROC22 sucrose sugarcane ROC22 sucrose sugarcane ROC22 sucrose garbled scan.",
		IsEnabled: true,
	}

	// Risk doc vector is an EXACT match [1,0,0,0] (score=1.0), clean doc is [0.8,0.6,0,0] (score=0.8).
	err := repo.BatchSave(ctx, []*types.IndexInfo{cleanDoc, riskDoc}, map[string]any{
		"embedding": map[string][]float32{
			cleanDoc.SourceID: {0.8, 0.6, 0.0, 0.0},
			riskDoc.SourceID:  {1.0, 0.0, 0.0, 0.0},
		},
	})
	require.NoError(t, err)
}

func TestSQLiteBuildFilterWhereEnforcesExclusions(t *testing.T) {
	params := types.RetrieveParams{
		KnowledgeBaseIDs:    []string{"kb-sugarcane"},
		ExcludeKnowledgeIDs: []string{"doc-superseded"},
		AuditMode:           false,
	}
	params.ApplyParseRiskFilter()

	clauses := buildFilterWhere(params, "e")
	var combined []string
	for _, c := range clauses {
		combined = append(combined, c.clause)
	}
	require.Contains(t, combined, "e.knowledge_base_id IN (?)")
	require.Contains(t, combined, "(e.knowledge_id IS NULL OR e.knowledge_id NOT IN (?))")
	require.Contains(t, combined, "(e.tag_id IS NULL OR e.tag_id NOT IN (?))")
}

// Scenario A2 real database execution test (sqlite-vec vector path):
// Seed a KB with BOTH a normal sugarcane document AND a ParseRisk-tagged garbled
// document that intentionally has HIGHER raw cosine similarity than the normal
// document. Verify with TopK=1 that audit_mode=false returns 0 ParseRisk chunks
// and fills TopK=1 with the clean doc (filtered BEFORE LIMIT), while audit_mode=true
// recalls the higher-scoring ParseRisk doc.
func TestSQLiteVectorZeroLeakQuarantineBeforeLimit(t *testing.T) {
	repo := newSQLiteRetrieverTestRepository(t)
	seedSQLiteQuarantineFixture(t, repo)
	ctx := context.Background()

	// audit_mode = false -> ZERO ParseRisk leakage, clean doc fills TopK=1
	vecSafe := types.RetrieveParams{
		RetrieverType:    types.VectorRetrieverType,
		Embedding:        []float32{1.0, 0.0, 0.0, 0.0},
		KnowledgeBaseIDs: []string{"kb-sugarcane"},
		TopK:             1,
		Threshold:        0.5,
		AuditMode:        false,
	}
	vecSafe.ApplyParseRiskFilter()

	vecRes, err := repo.Retrieve(ctx, vecSafe)
	require.NoError(t, err)
	require.Len(t, vecRes, 1)
	require.Len(t, vecRes[0].Results, 1, "normal doc must fill TopK=1 when ParseRisk is filtered BEFORE LIMIT")
	require.Equal(t, "doc-clean-sugarcane", vecRes[0].Results[0].KnowledgeID)
	for _, hit := range vecRes[0].Results {
		require.NotEqual(t, types.DefaultParseRiskTagID, hit.TagID)
	}

	// ExcludeKnowledgeIDs also enforced before LIMIT
	vecExclDoc := types.RetrieveParams{
		RetrieverType:       types.VectorRetrieverType,
		Embedding:           []float32{1.0, 0.0, 0.0, 0.0},
		KnowledgeBaseIDs:    []string{"kb-sugarcane"},
		ExcludeKnowledgeIDs: []string{"doc-clean-sugarcane"},
		TopK:                5,
		Threshold:           0.5,
		AuditMode:           false,
	}
	vecExclDoc.ApplyParseRiskFilter()
	vecEmpty, err := repo.Retrieve(ctx, vecExclDoc)
	require.NoError(t, err)
	require.Len(t, vecEmpty, 1)
	require.Empty(t, vecEmpty[0].Results)

	// audit_mode = true -> ParseRisk doc IS recalled first
	vecAudit := types.RetrieveParams{
		RetrieverType:    types.VectorRetrieverType,
		Embedding:        []float32{1.0, 0.0, 0.0, 0.0},
		KnowledgeBaseIDs: []string{"kb-sugarcane"},
		TopK:             2,
		Threshold:        0.5,
		AuditMode:        true,
	}
	vecAudit.ApplyParseRiskFilter()

	vecAuditRes, err := repo.Retrieve(ctx, vecAudit)
	require.NoError(t, err)
	require.Len(t, vecAuditRes, 1)
	require.Len(t, vecAuditRes[0].Results, 2)
	require.Equal(t, "doc-risk-garbled", vecAuditRes[0].Results[0].KnowledgeID)
	require.Equal(t, types.DefaultParseRiskTagID, vecAuditRes[0].Results[0].TagID)
}

// Scenario A2 real database execution test (SQLite FTS5 BM25 keyword path).
// Requires `-tags sqlite_fts5`; automatically skipped when built without fts5.
func TestSQLiteKeywordsZeroLeakQuarantineBeforeLimit(t *testing.T) {
	repo := newSQLiteRetrieverTestRepository(t)
	if repo.ftsUnavailable {
		t.Skip("sqlite driver built without fts5 module; re-run with -tags sqlite_fts5 to execute real FTS5 BM25 quarantine test")
	}
	seedSQLiteQuarantineFixture(t, repo)
	ctx := context.Background()

	// audit_mode = false -> ZERO ParseRisk leakage, clean doc fills TopK=1
	kwSafe := types.RetrieveParams{
		RetrieverType:    types.KeywordsRetrieverType,
		Query:            "sugarcane ROC22 sucrose",
		KnowledgeBaseIDs: []string{"kb-sugarcane"},
		TopK:             1,
		AuditMode:        false,
	}
	kwSafe.ApplyParseRiskFilter()

	kwRes, err := repo.Retrieve(ctx, kwSafe)
	require.NoError(t, err)
	require.Len(t, kwRes, 1)
	require.Len(t, kwRes[0].Results, 1, "normal doc must fill TopK=1 when ParseRisk is filtered BEFORE LIMIT")
	require.Equal(t, "doc-clean-sugarcane", kwRes[0].Results[0].KnowledgeID)
	for _, hit := range kwRes[0].Results {
		require.NotEqual(t, types.DefaultParseRiskTagID, hit.TagID)
	}

	// ExcludeKnowledgeIDs also enforced before LIMIT
	kwExclDoc := types.RetrieveParams{
		RetrieverType:       types.KeywordsRetrieverType,
		Query:               "sugarcane ROC22 sucrose",
		KnowledgeBaseIDs:    []string{"kb-sugarcane"},
		ExcludeKnowledgeIDs: []string{"doc-clean-sugarcane"},
		TopK:                5,
		AuditMode:           false,
	}
	kwExclDoc.ApplyParseRiskFilter()
	kwEmpty, err := repo.Retrieve(ctx, kwExclDoc)
	require.NoError(t, err)
	require.Len(t, kwEmpty, 1)
	require.Empty(t, kwEmpty[0].Results)

	// audit_mode = true -> ParseRisk document IS recalled
	kwAudit := types.RetrieveParams{
		RetrieverType:    types.KeywordsRetrieverType,
		Query:            "sugarcane ROC22 sucrose",
		KnowledgeBaseIDs: []string{"kb-sugarcane"},
		TopK:             2,
		AuditMode:        true,
	}
	kwAudit.ApplyParseRiskFilter()

	kwAuditRes, err := repo.Retrieve(ctx, kwAudit)
	require.NoError(t, err)
	require.Len(t, kwAuditRes, 1)
	require.Len(t, kwAuditRes[0].Results, 2)
	var kwSawRisk bool
	for _, hit := range kwAuditRes[0].Results {
		if hit.KnowledgeID == "doc-risk-garbled" && hit.TagID == types.DefaultParseRiskTagID {
			kwSawRisk = true
		}
	}
	require.True(t, kwSawRisk, "audit_mode=true must recall ParseRisk doc on keyword path")
}
