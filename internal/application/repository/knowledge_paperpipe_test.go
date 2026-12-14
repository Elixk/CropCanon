package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPaperPipeCandidatesScopeAllFingerprints(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	repo := &knowledgeRepository{db: db}
	mock.ExpectQuery(`tenant_id = \$1 AND knowledge_base_id = \$2.*AND \(lower\(file_hash\).* OR .*paperpipe_sha256.* OR .*p0_sha256.* OR .*strpos.*\) AND .*deleted_at.*IS NULL`).
		WithArgs(7, "test-kb", "md5", "sha", "sha", "10.1/a_b").
		WillReturnRows(sqlmock.NewRows([]string{"id", "parse_status"}).AddRow("old", "failed"))
	rows, err := repo.ListPaperPipeCandidates(t.Context(), 7, "test-kb", "md5", "sha", "10.1/a_b")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "failed", rows[0].ParseStatus)
	require.NoError(t, mock.ExpectationsWereMet())
}
