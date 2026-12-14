package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestSearchDocumentVisibilityRawTag(t *testing.T) {
	s := &knowledgeBaseService{}
	docs := map[string]*types.Knowledge{"doc": {ID: "doc", ParseStatus: "completed", EnableStatus: "enabled"}}
	input := []*types.IndexWithScore{{ChunkID: "hit", KnowledgeID: "doc", TagID: types.DefaultParseRiskTagID}}
	chunks := map[string]*types.Chunk{"hit": {ID: "hit", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "sample"}}
	idx := s.buildChunkIndex(input)
	for _, audit := range []bool{false, true} {
		got := s.assembleSearchResults(context.Background(), input, chunks, docs, idx, false, audit)
		if (len(got) == 1) != audit || len(got) > 1 {
			t.Errorf("audit=%v got %d results", audit, len(got))
		}
	}
}

func TestSearchDocumentVisibility(t *testing.T) {
	s := &knowledgeBaseService{}
	for _, tc := range []struct {
		name, parse, enable, tag string
		audit, visible           bool
	}{
		{"ready", "completed", "enabled", "", false, true},
		{"in flight", "processing", "disabled", "", false, false},
		{"pending", "pending", "enabled", "", false, false},
		{"finalizing", "finalizing", "enabled", "", false, false},
		{"failed", "failed", "enabled", "", false, false},
		{"disabled", "completed", "disabled", "", false, false},
		{"unknown", "", "", "", false, false},
		{"risk", "completed", "enabled", types.DefaultParseRiskTagID, false, false},
		{"risk audit", "completed", "enabled", types.DefaultParseRiskTagID, true, true},
		{"disabled audit", "completed", "disabled", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs := map[string]*types.Knowledge{"doc": {ID: "doc", ParseStatus: tc.parse, EnableStatus: tc.enable}}
			input := []*types.IndexWithScore{{ChunkID: "hit", KnowledgeID: "doc", Score: 1}}
			idx := s.buildChunkIndex(input)
			idx.matchTypes["neighbor"] = types.MatchTypeParentChunk
			chunks := map[string]*types.Chunk{}
			for _, id := range []string{"hit", "neighbor"} {
				chunks[id] = &types.Chunk{ID: id, KnowledgeID: "doc", ChunkType: types.ChunkTypeText, IsEnabled: true, TagID: tc.tag, Content: "sample"}
			}
			for _, skip := range []bool{true, false} {
				got := s.assembleSearchResults(context.Background(), input, chunks, docs, idx, skip, tc.audit)
				want := 0
				if tc.visible {
					want = 1
					if !skip {
						want++
					}
				}
				if len(got) != want {
					t.Errorf("skip=%v got %d results, want %d", skip, len(got), want)
				}
			}
		})
	}
}
