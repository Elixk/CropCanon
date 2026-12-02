package qdrant

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/qdrant/go-client/qdrant"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

func TestMoveKnowledgeKeepsParseRiskInDisjointPayloadUpdates(t *testing.T) {
	var requests []*qdrant.SetPayloadPoints
	client := newInterceptedQdrantClient(t, func(_ context.Context, _ string, req, reply any, _ *grpc.ClientConn, _ grpc.UnaryInvoker, _ ...grpc.CallOption) error {
		request, ok := req.(*qdrant.SetPayloadPoints)
		require.True(t, ok)
		requests = append(requests, request)
		reply.(*qdrant.PointsOperationResponse).Result = &qdrant.UpdateResult{Status: qdrant.UpdateStatus_Completed}
		return nil
	})
	repo := &qdrantRepository{client: client, collectionBaseName: "vectors"}
	require.NoError(t, repo.MoveKnowledgeIndices(context.Background(), "source", "target", "doc", nil, 4, "doc"))
	require.Len(t, requests, 2)
	for i, request := range requests {
		require.True(t, request.GetWait())
		require.Equal(t, "target", request.Payload[fieldKnowledgeBaseID].GetStringValue())
		filter := &qdrant.Filter{Must: []*qdrant.Condition{qdrant.NewMatch(fieldKnowledgeBaseID, "source"), qdrant.NewMatch(fieldKnowledgeID, "doc")}}
		if i == 0 {
			filter.Must = append(filter.Must, qdrant.NewMatch(fieldTagID, types.DefaultParseRiskTagID))
			require.Equal(t, types.DefaultParseRiskTagID, request.Payload[fieldTagID].GetStringValue())
		} else {
			filter.MustNot = []*qdrant.Condition{qdrant.NewMatch(fieldTagID, types.DefaultParseRiskTagID)}
			require.Empty(t, request.Payload[fieldTagID].GetStringValue())
		}
		require.True(t, proto.Equal(filter, request.PointsSelector.GetFilter()), "risk and normal updates must be disjoint and source-scoped")
	}
}
