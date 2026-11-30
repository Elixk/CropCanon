// SPDX-License-Identifier: MIT
package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDocOutlineToolTreeAndSectionDrillDown(t *testing.T) {
	knowledge := &types.Knowledge{
		ID:              "doc-sugarcane-guide",
		TenantID:        1,
		KnowledgeBaseID: "kb-sugarcane",
		Title:           "Sugarcane Agronomy & Disease Control Handbook",
		FileName:        "sugarcane_handbook.pdf",
	}

	ks := &readDocKnowledgeService{
		docs: map[string]*types.Knowledge{
			knowledge.ID: knowledge,
		},
	}

	chunkRepo := &readDocChunkRepo{
		ordered: []*types.Chunk{
			{
				ID:              "chk-0",
				KnowledgeID:     knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID,
				ChunkIndex:      0,
				ChunkType:       types.ChunkTypeText,
				ContextHeader:   "# 第一章 甘蔗品种选育 > ## 1.1 ROC22 与桂糖42号表现",
				Content:         "ROC22（新台糖22号）与桂糖42号（GT42）在广西蔗区平均锤度（Brix）达 14.8%。",
				SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 1}},
			},
			{
				ID:              "chk-1",
				KnowledgeID:     knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID,
				ChunkIndex:      1,
				ChunkType:       types.ChunkTypeText,
				ContextHeader:   "# 第一章 甘蔗品种选育 > ## 1.2 宿根性评价",
				Content:         "桂糖42号宿根发株率比对照提高 12.5%，宿根蔗产量稳定。",
				SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}},
			},
			{
				ID:              "chk-2",
				KnowledgeID:     knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID,
				ChunkIndex:      2,
				ChunkType:       types.ChunkTypeText,
				ContextHeader:   "# 第二章 主要病害防控 > ## 2.1 宿根矮化病（RSD）热水脱毒",
				Content:         "甘蔗宿根矮化病（Ratoon Stunting Disease, Leifsonia xyli subsp. xyli）采用 50℃ 温汤浸种 2 小时脱毒。",
				SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 4}},
			},
		},
	}
	cs := &visionTestChunkService{repo: chunkRepo}
	targets := types.SearchTargets{
		{KnowledgeBaseID: "kb-sugarcane", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	}

	tool := NewDocOutlineTool(ks, cs, targets)
	require.Equal(t, ToolDocOutline, tool.Name())

	// 1. Full outline tree extraction
	args, err := json.Marshal(DocOutlineInput{ID: knowledge.ID})
	require.NoError(t, err)
	res, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, res.Success)
	require.Contains(t, res.Output, "第一章 甘蔗品种选育")
	require.Contains(t, res.Output, "1.1 ROC22 与桂糖42号表现")
	require.Contains(t, res.Output, "2.1 宿根矮化病（RSD）热水脱毒")

	roots, ok := res.Data["outline"].([]*DocOutlineNode)
	require.True(t, ok)
	require.Len(t, roots, 2)
	require.Equal(t, "1", roots[0].SectionID)
	require.Equal(t, 1, roots[0].PageStart)
	require.Equal(t, 2, roots[0].PageEnd)
	require.Len(t, roots[0].Children, 2)
	require.Equal(t, "1.1", roots[0].Children[0].SectionID)
	require.Equal(t, "2", roots[1].SectionID)
	require.Equal(t, 4, roots[1].PageStart)

	// 2. Drill-down by section_id or section title substring
	drillArgs, err := json.Marshal(DocOutlineInput{
		ID:      knowledge.ID,
		Section: "宿根矮化病",
	})
	require.NoError(t, err)
	drillRes, err := tool.Execute(context.Background(), drillArgs)
	require.NoError(t, err)
	require.True(t, drillRes.Success)
	require.Contains(t, drillRes.Output, "Leifsonia xyli subsp. xyli")
	drillChunks, ok := drillRes.Data["drill_down_chunks"].([]DocOutlineDrillChunk)
	require.True(t, ok)
	require.Len(t, drillChunks, 1)
	require.Equal(t, "chk-2", drillChunks[0].ChunkID)
	require.Equal(t, 4, drillChunks[0].Page)

	// 3. Unauthorized document outside SearchTargets is rejected
	outOfScopeTool := NewDocOutlineTool(ks, cs, types.SearchTargets{
		{KnowledgeBaseID: "kb-rice", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	})
	deniedRes, deniedErr := outOfScopeTool.Execute(context.Background(), args)
	require.Error(t, deniedErr)
	require.False(t, deniedRes.Success)
}
