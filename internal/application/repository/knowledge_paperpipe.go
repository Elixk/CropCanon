package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
)

// ListPaperPipeCandidates includes terminal failures so a late retry cannot
// create another row. The service checks the complete digest and canonical DOI.
func (r *knowledgeRepository) ListPaperPipeCandidates(ctx context.Context, tenantID uint64,
	kbID, md5Hash, sha256Hash, doi string,
) ([]*types.Knowledge, error) {
	if r.db.Dialector.Name() != "postgres" {
		return nil, errors.New("PaperPipe ingestion requires PostgreSQL")
	}
	q := r.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Where("type = 'file' AND lower(file_type) = 'pdf'")
	// strpos treats DOI punctuation literally (unlike LIKE wildcards).
	match := r.db.Where("lower(file_hash) = ?", md5Hash).
		Or("lower(metadata->>'paperpipe_sha256') = ?", sha256Hash).
		Or("lower(metadata->>'p0_sha256') = ?", sha256Hash)
	if doi != "" {
		match = match.Or("strpos(lower(metadata->>'doi'), ?) > 0", doi)
	}
	var rows []*types.Knowledge
	err := q.Where(match).Find(&rows).Error
	return rows, err
}
