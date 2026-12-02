// Package postgres implements retrieval against its configured vector backend.
package postgres

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

func (g *pgRepository) MoveKnowledgeIndices(
	ctx context.Context,
	sourceKB, targetKB, knowledgeID string,
	_ []string,
	_ int,
	_ string,
) error {
	return g.db.WithContext(ctx).Model(&pgVector{}).
		Where("knowledge_base_id = ? AND knowledge_id = ?", sourceKB, knowledgeID).
		Updates(map[string]any{"knowledge_base_id": targetKB, "tag_id": gorm.Expr("CASE WHEN tag_id = ? THEN tag_id ELSE '' END", types.DefaultParseRiskTagID)}).Error
}
