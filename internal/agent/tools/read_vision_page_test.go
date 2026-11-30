package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type visionTestChunkService struct {
	interfaces.ChunkService
	repo interfaces.ChunkRepository
}

func (s *visionTestChunkService) GetRepository() interfaces.ChunkRepository {
	return s.repo
}

func TestReadVisionPageToolWithInspectorAndStoredImages(t *testing.T) {
	knowledge := &types.Knowledge{
		ID:              "doc-risk-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-sugarcane",
		Title:           "Guangxi Sugarcane Monograph 1998",
		FileName:        "sugarcane_1998.pdf",
		FilePath:        "local/sugarcane_1998.pdf",
		Metadata: types.JSON(`{
			"parse_risk": true,
			"parse_quality_score": 0.42,
			"risk_reasons": ["page_3:SCAN:vlm_unavailable"],
			"page_classes": {"1": "TEXT", "3": "SCAN"}
		}`),
	}

	ks := &readDocKnowledgeService{
		docs: map[string]*types.Knowledge{
			knowledge.ID: knowledge,
		},
	}
	imgJSON, err := json.Marshal([]types.ImageInfo{
		{
			URL:         "/files/images/sugarcane_1998_page_3.jpg",
			OriginalURL: "images/sugarcane_1998_page_3.jpg",
			Caption:     "Table 2: Sucrose content across Guangxi trial plots",
			OCRText:     "ROC22 Brix 14.8%",
		},
	})
	require.NoError(t, err)

	chunkRepo := &readDocChunkRepo{
		ordered: []*types.Chunk{
			{
				ID:              "c-p1",
				KnowledgeID:     knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID,
				ChunkType:       types.ChunkTypeText,
				Content:         "Page 1 introduction text.",
				SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 1}},
			},
			{
				ID:              "c-p3",
				KnowledgeID:     knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID,
				ChunkType:       types.ChunkTypeText,
				Content:         "![sugarcane_1998_page_3.jpg](images/sugarcane_1998_page_3.jpg)",
				ImageInfo:       string(imgJSON),
				SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 3}},
			},
		},
	}
	cs := &visionTestChunkService{repo: chunkRepo}
	targets := types.SearchTargets{
		{KnowledgeBaseID: "kb-sugarcane", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	}

	// 1. Without live VLM inspector -> falls back to stored page image + OCR/caption + ParseRisk metadata
	tool := NewReadVisionPageTool(ks, cs, targets)
	require.Equal(t, ToolReadVisionPage, tool.Name())

	args, _ := json.Marshal(ReadVisionPageInput{
		ID:       knowledge.ID,
		Page:     3,
		Question: "Verify ROC22 Brix in Table 2",
	})
	res, execErr := tool.Execute(context.Background(), args)
	require.NoError(t, execErr)
	require.True(t, res.Success)
	require.Equal(t, "stored_page_images", res.Data["source"])
	require.Equal(t, true, res.Data["parse_risk"])
	require.Equal(t, "SCAN", res.Data["page_class"])
	require.Contains(t, res.Output, "ROC22 Brix 14.8%")
	require.Contains(t, res.Output, "page_3:SCAN:vlm_unavailable")

	// 2. With live VLM inspector -> uses vlm_inspector and forwards question + image URLs
	var seenReq PageVisionRequest
	toolWithVLM := NewReadVisionPageTool(ks, cs, targets).WithVisionInspector(
		PageVisionInspectorFunc(func(_ context.Context, req PageVisionRequest) (*PageVisionObservation, error) {
			seenReq = req
			return &PageVisionObservation{
				Page:          req.Page,
				PageClass:     req.PageClass,
				VisionSummary: "Table 2 row ROC22 shows mean sucrose 14.8% (n=12 plots).",
			}, nil
		}),
	)
	res2, execErr2 := toolWithVLM.Execute(context.Background(), args)
	require.NoError(t, execErr2)
	require.True(t, res2.Success)
	require.Equal(t, "vlm_inspector", res2.Data["source"])
	require.Equal(t, 3, seenReq.Page)
	require.Equal(t, "SCAN", seenReq.PageClass)
	require.Equal(t, []string{"/files/images/sugarcane_1998_page_3.jpg"}, seenReq.ImageURLs)
	require.Contains(t, res2.Output, "mean sucrose 14.8%")

	// 3. Unauthorized document outside SearchTargets is rejected
	outOfScopeTool := NewReadVisionPageTool(ks, cs, types.SearchTargets{
		{KnowledgeBaseID: "kb-other", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	})
	deniedRes, deniedErr := outOfScopeTool.Execute(context.Background(), args)
	require.Error(t, deniedErr)
	require.False(t, deniedRes.Success)
}
