package postgres

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"
)

// Scenario A2 (Postgres ParadeDB BM25 + pgvector):
// Verify BOTH KeywordsRetrieve and VectorRetrieve enforce ExcludeKnowledgeIDs
// and ExcludeTagIDs in SQL WHERE strictly BEFORE ORDER BY / LIMIT when
// audit_mode=false, and omit quarantine tag exclusion when audit_mode=true.
func TestPostgresKeywordsRetrieveEnforcesExclusionsBeforeLimit(t *testing.T) {
	t.Run("audit_mode_false_excludes_parse_risk_tag_and_knowledge_ids_in_where", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)
		mock.ExpectQuery(regexp.QuoteMeta(keywordScoreFunctionSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"score_function"}).AddRow("paradedb.score"))

		params := types.RetrieveParams{
			RetrieverType:       types.KeywordsRetrieverType,
			Query:               "sugarcane ROC22 sucrose",
			KnowledgeBaseIDs:    []string{"kb-agri"},
			ExcludeKnowledgeIDs: []string{"doc-blocked-1"},
			TopK:                5,
			AuditMode:           false,
		}
		params.ApplyParseRiskFilter()
		require.Equal(t, []string{types.DefaultParseRiskTagID}, params.ExcludeTagIDs)

		// Notice both NOT IN predicates appear inside WHERE strictly BEFORE ORDER BY ... LIMIT.
		// GORM wraps clause.Expr containing OR in an extra pair of parentheses.
		expectedSQL := `SELECT paradedb\.score\(id\) as score,.*FROM "embeddings" WHERE ` +
			`"knowledge_base_id" = \$1 AND ` +
			`\(+knowledge_id IS NULL OR knowledge_id NOT IN \(\$2\)\)+ AND ` +
			`\(+tag_id IS NULL OR tag_id NOT IN \(\$3\)\)+ AND ` +
			`content \|\|\| \$4 AND \(+is_enabled IS NULL OR is_enabled = \$5\)+ ` +
			`ORDER BY "score" DESC LIMIT \$6`

		mock.ExpectQuery(expectedSQL).
			WithArgs("kb-agri", "doc-blocked-1", types.DefaultParseRiskTagID, params.Query, true, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(1, "ROC22 sucrose 14.6%", "c-clean", 1, "c-clean", "doc-clean", "kb-agri", "", 18.5))

		results, err := repo.KeywordsRetrieve(context.Background(), params)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Len(t, results[0].Results, 1)
		require.Equal(t, "doc-clean", results[0].Results[0].KnowledgeID)
		require.NotEqual(t, types.DefaultParseRiskTagID, results[0].Results[0].TagID)
	})

	t.Run("audit_mode_true_omits_parse_risk_tag_exclusion", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)
		mock.ExpectQuery(regexp.QuoteMeta(keywordScoreFunctionSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"score_function"}).AddRow("paradedb.score"))

		params := types.RetrieveParams{
			RetrieverType:    types.KeywordsRetrieverType,
			Query:            "sugarcane ROC22 sucrose",
			KnowledgeBaseIDs: []string{"kb-agri"},
			ExcludeTagIDs:    []string{types.DefaultParseRiskTagID},
			TopK:             5,
			AuditMode:        true,
		}
		params.ApplyParseRiskFilter()
		require.Empty(t, params.ExcludeTagIDs)

		expectedSQL := `SELECT paradedb\.score\(id\) as score,.*FROM "embeddings" WHERE ` +
			`"knowledge_base_id" = \$1 AND ` +
			`content \|\|\| \$2 AND \(+is_enabled IS NULL OR is_enabled = \$3\)+ ` +
			`ORDER BY "score" DESC LIMIT \$4`

		mock.ExpectQuery(expectedSQL).
			WithArgs("kb-agri", params.Query, true, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(2, "ROC22 scanned garbled", "c-risk", 1, "c-risk", "doc-risk", "kb-agri", types.DefaultParseRiskTagID, 25.0))

		results, err := repo.KeywordsRetrieve(context.Background(), params)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Len(t, results[0].Results, 1)
		require.Equal(t, "doc-risk", results[0].Results[0].KnowledgeID)
		require.Equal(t, types.DefaultParseRiskTagID, results[0].Results[0].TagID)
	})
}

func TestPostgresVectorRetrieveEnforcesExclusionsBeforeLimit(t *testing.T) {
	t.Run("audit_mode_false_filters_inside_inner_subquery_before_limit", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)

		params := types.RetrieveParams{
			RetrieverType:       types.VectorRetrieverType,
			Embedding:           []float32{0.8, 0.2},
			KnowledgeBaseIDs:    []string{"kb-agri"},
			ExcludeKnowledgeIDs: []string{"doc-blocked-1"},
			Threshold:           0.2,
			TopK:                5,
			AuditMode:           false,
		}
		params.ApplyParseRiskFilter()
		require.Equal(t, []string{types.DefaultParseRiskTagID}, params.ExcludeTagIDs)

		mock.ExpectBegin()
		mock.ExpectExec("SET LOCAL hnsw.ef_search = 100").WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec("SET LOCAL hnsw.iterative_scan = strict_order").WillReturnResult(sqlmock.NewResult(0, 0))

		// Both ExcludeKnowledgeIDs and ExcludeTagIDs appear inside the inner FROM embeddings WHERE ... BEFORE ORDER BY ... LIMIT $7
		expectedSQL := `(?s)FROM embeddings\s+WHERE dimension = \$2 AND knowledge_base_id IN \(\$3\) AND ` +
			`\(knowledge_id IS NULL OR knowledge_id NOT IN \(\$4\)\) AND ` +
			`\(tag_id IS NULL OR tag_id NOT IN \(\$5\)\) AND ` +
			`\(is_enabled IS NULL OR is_enabled = \$6\)\s+ORDER BY .*LIMIT \$7`

		mock.ExpectQuery(expectedSQL).
			WithArgs(sqlmock.AnyArg(), 2, "kb-agri", "doc-blocked-1", types.DefaultParseRiskTagID, true, 100, 0.8, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(1, "ROC22 sucrose 14.6%", "c-clean", 1, "c-clean", "doc-clean", "kb-agri", "", 0.91))
		mock.ExpectCommit()

		results, err := repo.VectorRetrieve(context.Background(), params)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Len(t, results[0].Results, 1)
		require.Equal(t, "doc-clean", results[0].Results[0].KnowledgeID)
	})

	t.Run("audit_mode_true_recalls_parse_risk_vectors", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)

		params := types.RetrieveParams{
			RetrieverType:    types.VectorRetrieverType,
			Embedding:        []float32{0.8, 0.2},
			KnowledgeBaseIDs: []string{"kb-agri"},
			ExcludeTagIDs:    []string{types.DefaultParseRiskTagID},
			Threshold:        0.2,
			TopK:             5,
			AuditMode:        true,
		}
		params.ApplyParseRiskFilter()
		require.Empty(t, params.ExcludeTagIDs)

		mock.ExpectBegin()
		mock.ExpectExec("SET LOCAL hnsw.ef_search = 100").WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec("SET LOCAL hnsw.iterative_scan = strict_order").WillReturnResult(sqlmock.NewResult(0, 0))

		expectedSQL := `(?s)FROM embeddings\s+WHERE dimension = \$2 AND knowledge_base_id IN \(\$3\) AND ` +
			`\(is_enabled IS NULL OR is_enabled = \$4\)\s+ORDER BY .*LIMIT \$5`

		mock.ExpectQuery(expectedSQL).
			WithArgs(sqlmock.AnyArg(), 2, "kb-agri", true, 100, 0.8, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(2, "ROC22 scanned garbled", "c-risk", 1, "c-risk", "doc-risk", "kb-agri", types.DefaultParseRiskTagID, 0.99))
		mock.ExpectCommit()

		results, err := repo.VectorRetrieve(context.Background(), params)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Len(t, results[0].Results, 1)
		require.Equal(t, "doc-risk", results[0].Results[0].KnowledgeID)
		require.Equal(t, types.DefaultParseRiskTagID, results[0].Results[0].TagID)
	})
}

func TestPostgresCopyIndicesPreservesTagID(t *testing.T) {
	repo, mock := newKeywordTestRepository(t)

	emb := pgvector.NewHalfVector([]float32{0.6, 0.8})
	mock.ExpectQuery(`SELECT \* FROM "embeddings" WHERE knowledge_base_id = \$1 AND knowledge_id IN \(\$2\) AND id > \$3 ORDER BY id LIMIT \$4`).
		WithArgs("kb-src", "doc-src-risk", 0, 500).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "content", "dimension", "embedding", "is_enabled",
		}).AddRow(10, "chunk-src-1", 1, "chunk-src-1", "doc-src-risk", "kb-src", types.DefaultParseRiskTagID, "garbled scanned row", 2, emb, true))

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "embeddings"`).
		WithArgs(
			sqlmock.AnyArg(), // created_at
			sqlmock.AnyArg(), // updated_at
			"chunk-dst-1",
			1,
			"chunk-dst-1",
			"doc-dst-risk",
			"kb-dst",
			types.DefaultParseRiskTagID,
			"garbled scanned row",
			2,
			emb,
			true,
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	mock.ExpectCommit()

	err := repo.CopyIndices(
		context.Background(),
		"kb-src",
		map[string]string{"doc-src-risk": "doc-dst-risk"},
		map[string]string{"chunk-src-1": "chunk-dst-1"},
		"kb-dst",
		2,
		"document",
	)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
