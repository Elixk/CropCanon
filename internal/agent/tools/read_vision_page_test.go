package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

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
	denied, deniedErr := tool.Execute(context.Background(), args)
	require.Error(t, deniedErr)
	require.False(t, denied.Success)
	auditCtx := types.WithQARuntimeOptions(context.Background(), types.QARuntimeOptions{AuditMode: true})
	res, execErr := tool.Execute(auditCtx, args)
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
				OCRText:       "model rewrite",
				VisionSummary: "Table 2 row ROC22 shows mean sucrose 14.8% (n=12 plots).",
			}, nil
		}),
	)
	res2, execErr2 := toolWithVLM.Execute(WithEvidenceCollection(auditCtx), args)
	require.NoError(t, execErr2)
	require.True(t, res2.Success)
	require.Equal(t, "vlm_inspector", res2.Data["source"])
	require.Equal(t, 3, seenReq.Page)
	require.Equal(t, "SCAN", seenReq.PageClass)
	require.Equal(t, []string{"/files/images/sugarcane_1998_page_3.jpg"}, seenReq.ImageURLs)
	require.Contains(t, res2.Output, "mean sucrose 14.8%")
	require.Equal(t, "ROC22 Brix 14.8%", res2.Data["ocr_text"])
	require.Contains(t, res2.Output, "Page OCR:\nROC22 Brix 14.8%")
	var foundVisionEv bool
	for _, ev := range res2.Evidence {
		if ev != nil && ev.ID == "vision:doc-risk-1:p3" && ev.Metadata["source"] == "vlm_inspector" {
			foundVisionEv = true
			require.Contains(t, ev.Content, "mean sucrose 14.8%")
		}
	}
	require.True(t, foundVisionEv, "live vlm_inspector output must attach grounded Evidence for audit synthesis")

	// 3. Unauthorized document outside SearchTargets is rejected
	outOfScopeTool := NewReadVisionPageTool(ks, cs, types.SearchTargets{
		{KnowledgeBaseID: "kb-other", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	})
	deniedRes, deniedErr := outOfScopeTool.Execute(context.Background(), args)
	require.Error(t, deniedErr)
	require.False(t, deniedRes.Success)
}

func TestVisionPageRouting(t *testing.T) {
	k := &types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	page := &types.Chunk{ID: "c", KnowledgeID: "doc", KnowledgeBaseID: "kb", TenantID: 1, IsEnabled: true,
		ChunkType: types.ChunkTypeText, SourceLocators: types.SourceLocators{{Page: 1}}}
	calls := 0
	tool := NewReadVisionPageTool(&readDocKnowledgeService{docs: map[string]*types.Knowledge{"doc": k}},
		&visionTestChunkService{repo: &readDocChunkRepo{ordered: []*types.Chunk{page}}}, targets).
		WithVisionInspector(PageVisionInspectorFunc(func(_ context.Context, req PageVisionRequest) (*PageVisionObservation, error) {
			calls++
			return &PageVisionObservation{Page: req.Page, VisionSummary: "图示补识结果"}, nil
		}))
	const zh = "甘蔗田间试验使用随机区组设计，所有品种按统一施肥标准管理，成熟期分别测量产量与蔗糖分。"
	for _, tc := range []struct{ text, class, question, route string }{
		{zh, "TEXT", "", "readable_text"},
		{"A and B were compared using a new model of sugarcane growth in controlled field trials.", "TEXT", "", "readable_text"},
		{"N P K Ca Mg Mn Fe S Cu B Mo Zn " + zh, "TEXT", "", "readable_text"},
		{"h i id ti Th t i dd thi d b iti ll " + zh, "TEXT", "", "garbled"},
		{strings.Repeat(zh, 60) + "h i id ti Th t i dd thi d b iti ll", "TEXT", "", "garbled"},
		{zh, "TEXT", "核对品种编号", "explicit_question"},
		{zh, "TABLE", "", "visual_class"},
		{"第十二章", "", "", "sparse"},
		{zh + "\ue000\ue001\ue002���", "", "", "garbled"},
	} {
		page.Content = tc.text
		k.Metadata = types.JSON(fmt.Sprintf(`{"page_classes":{"1":%q}}`, tc.class))
		args, err := json.Marshal(ReadVisionPageInput{ID: "doc", Page: 1, Question: tc.question})
		require.NoError(t, err)
		before := calls
		result, err := tool.Execute(WithEvidenceCollection(t.Context()), args)
		require.NoError(t, err)
		require.Equal(t, tc.route, result.Data["vision_route"])
		require.Equal(t, truncateString(tc.text, 2000), result.Data["text_excerpt"])
		if tc.route == "readable_text" {
			require.Equal(t, before, calls)
		} else {
			require.Equal(t, before+1, calls)
			last := result.Evidence[len(result.Evidence)-1]
			require.Equal(t, "1", last.Metadata["page"])
			require.Equal(t, "图示补识结果", last.Content)
		}
	}
}

func TestVisionAuditReportsCanonicalLegacyRiskMetadata(t *testing.T) {
	for _, metadata := range []string{`{"parse_risk":"yes"}`, `{"parse_risk":1}`, `{"risk_reasons":["scan_unreadable"]}`} {
		k := &types.Knowledge{ID: "d", TenantID: 1, KnowledgeBaseID: "kb", Metadata: types.JSON(metadata)}
		targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
		tool := NewReadVisionPageTool(&readDocKnowledgeService{docs: map[string]*types.Knowledge{"d": k}}, &visionTestChunkService{repo: &readDocChunkRepo{}}, targets)
		ctx := types.WithQARuntimeOptions(context.Background(), types.QARuntimeOptions{AuditMode: true})
		r, err := tool.Execute(ctx, json.RawMessage(`{"id":"d","page":1}`))
		require.NoError(t, err)
		require.Equal(t, true, r.Data["parse_risk"])
	}
}

func TestVisionDoesNotAttributeMixedPageChunkOrImagesToRequestedPage(t *testing.T) {
	k := &types.Knowledge{ID: "d", TenantID: 1, KnowledgeBaseID: "kb", Title: "Trials"}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	chunks := []*types.Chunk{{ID: "other", KnowledgeID: "d", KnowledgeBaseID: "kb", TenantID: 1, IsEnabled: true,
		Content: "page four fact 88%", SourceLocators: types.SourceLocators{{Page: 3}, {Page: 4}},
		ImageInfo: `[{"url":"scan_page_3.jpg","caption":"page three image"},{"url":"scan_page_4.jpg","caption":"page four image"}]`}}
	tool := NewReadVisionPageTool(&readDocKnowledgeService{docs: map[string]*types.Knowledge{"d": k}}, &visionTestChunkService{repo: &readDocChunkRepo{ordered: chunks}}, targets)
	r, err := tool.Execute(WithEvidenceCollection(context.Background()), json.RawMessage(`{"id":"d","page":3}`))
	require.NoError(t, err)
	require.Equal(t, k.Title, r.Data["title"])
	require.Contains(t, r.Output, "page three image")
	require.NotContains(t, r.Output, "page four")
	require.Equal(t, []string{"scan_page_3.jpg"}, r.Data["image_urls"])
	require.Empty(t, r.Evidence)
	require.Len(t, r.ReplayEvidence, 1)
}

func TestReadVisionPageAndDocOutlinePaginateBeyondFirstBatchAndTruncateUTF8Runes(t *testing.T) {
	knowledge := &types.Knowledge{
		ID:              "doc-large-520",
		TenantID:        1,
		KnowledgeBaseID: "kb-sugarcane",
		Title:           "广西甘蔗种质资源全编",
		FileName:        "sugarcane_compendium.pdf",
	}
	ks := &readDocKnowledgeService{docs: map[string]*types.Knowledge{knowledge.ID: knowledge}}
	targets := types.SearchTargets{
		{KnowledgeBaseID: "kb-sugarcane", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase},
	}

	// Build 520 chunks so chunk #519 sits past both 200 (read_vision_page) and 500 (doc_outline) batch caps.
	chunks := make([]*types.Chunk, 0, 520)
	for i := 0; i < 519; i++ {
		chunks = append(chunks, &types.Chunk{
			ID:              fmt.Sprintf("c-%d", i),
			KnowledgeID:     knowledge.ID,
			KnowledgeBaseID: knowledge.KnowledgeBaseID,
			ChunkIndex:      i,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
			Content:         fmt.Sprintf("## 第 %d 节 基础记录\n常规农艺性状描述。", i+1),
			SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 1}},
		})
	}
	imgJSON, err := json.Marshal([]types.ImageInfo{
		{
			URL:         "/files/images/sugarcane_compendium_page_99.jpg",
			OriginalURL: "images/sugarcane_compendium_page_99.jpg",
			OCRText:     "第99页桂糖42号宿根高产核心指标",
		},
	})
	require.NoError(t, err)
	chunks = append(chunks, &types.Chunk{
		ID:              "c-519",
		KnowledgeID:     knowledge.ID,
		KnowledgeBaseID: knowledge.KnowledgeBaseID,
		ChunkIndex:      519,
		ChunkType:       types.ChunkTypeText,
		IsEnabled:       true,
		Content:         "# 终章 宿根高产栽培规程\n![sugarcane_compendium_page_99.jpg](images/sugarcane_compendium_page_99.jpg)",
		ImageInfo:       string(imgJSON),
		SourceLocators:  types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 99}},
	})

	chunkRepo := &readDocChunkRepo{ordered: chunks}
	cs := &visionTestChunkService{repo: chunkRepo}

	visionTool := NewReadVisionPageTool(ks, cs, targets)
	visionArgs, _ := json.Marshal(ReadVisionPageInput{ID: knowledge.ID, Page: 99})
	visionRes, visionErr := visionTool.Execute(context.Background(), visionArgs)
	require.NoError(t, visionErr)
	require.True(t, visionRes.Success)
	require.Contains(t, visionRes.Output, "第99页桂糖42号宿根高产核心指标")
	require.GreaterOrEqual(t, len(chunkRepo.requests), 3, "read_vision_page must paginate across 200-chunk pages")

	chunkRepo.requests = nil
	outlineTool := NewDocOutlineTool(ks, cs, targets)
	outlineArgs, _ := json.Marshal(DocOutlineInput{ID: knowledge.ID, Section: "宿根高产栽培规程"})
	outlineRes, outlineErr := outlineTool.Execute(context.Background(), outlineArgs)
	require.NoError(t, outlineErr)
	require.True(t, outlineRes.Success)
	require.Contains(t, outlineRes.Output, "宿根高产栽培规程")
	require.GreaterOrEqual(t, len(chunkRepo.requests), 2, "doc_outline must paginate across 500-chunk pages")

	// Verify UTF-8 multi-byte rune-safe truncation never splits Chinese characters
	cjk := "广西甘蔗品种桂糖42号与新台糖22号田间蔗糖分对比分析"
	truncated := truncateString(cjk, 5)
	require.True(t, utf8.ValidString(truncated))
	require.Equal(t, "广西甘蔗品...", truncated)
}
