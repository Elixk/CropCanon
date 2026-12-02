// Package tencentvectordb implements retrieval against its configured vector backend.
package tencentvectordb

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"

	"github.com/tencent/vectordatabase-sdk-go/tcvectordb"
)

func (r *repository) MoveKnowledgeIndices(
	ctx context.Context,
	sourceKB, targetKB, knowledgeID string,
	_ []string,
	dimension int,
	_ string,
) error {

	for _, risk := range []bool{true, false} {
		base := tcvectordb.In(fieldKnowledgeBaseID, []string{sourceKB}) + " and " + tcvectordb.In(fieldKnowledgeID, []string{knowledgeID})
		tag := ""
		if risk {
			tag = types.DefaultParseRiskTagID
			base += " and " + tcvectordb.In(fieldTagID, []string{tag})
		} else {
			base += " and " + tcvectordb.NotIn(fieldTagID, []string{types.DefaultParseRiskTagID})
		}
		_, err := r.client.Database(r.databaseName).Collection(r.collectionName(dimension)).Update(ctx, tcvectordb.UpdateDocumentParams{QueryFilter: tcvectordb.NewFilter(base), UpdateFields: map[string]tcvectordb.Field{fieldKnowledgeBaseID: {Val: targetKB}, fieldTagID: {Val: tag}}})
		if err != nil {
			return err
		}
	}
	return nil
}
