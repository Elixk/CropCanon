// Package qdrant implements vector retrieval and metadata updates in Qdrant.
package qdrant

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"

	"github.com/qdrant/go-client/qdrant"
)

func (q *qdrantRepository) MoveKnowledgeIndices(
	ctx context.Context,
	sourceKB, targetKB, knowledgeID string,
	_ []string,
	dimension int,
	_ string,
) error {

	wait := true
	for _, risk := range []bool{true, false} {
		filter := &qdrant.Filter{Must: []*qdrant.Condition{qdrant.NewMatch(fieldKnowledgeBaseID, sourceKB), qdrant.NewMatch(fieldKnowledgeID, knowledgeID)}}
		tag := ""
		if risk {
			tag = types.DefaultParseRiskTagID
			filter.Must = append(filter.Must, qdrant.NewMatch(fieldTagID, tag))
		} else {
			filter.MustNot = []*qdrant.Condition{qdrant.NewMatch(fieldTagID, types.DefaultParseRiskTagID)}
		}
		_, err := q.client.SetPayload(ctx, &qdrant.SetPayloadPoints{CollectionName: q.getCollectionName(dimension), Wait: &wait, Payload: newQdrantValueMap(map[string]any{fieldKnowledgeBaseID: targetKB, fieldTagID: tag}), PointsSelector: qdrant.NewPointsSelectorFilter(filter)})
		if err != nil {
			return err
		}
	}
	return nil
}
