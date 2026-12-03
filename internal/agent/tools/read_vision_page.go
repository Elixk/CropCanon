package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const readVisionPageDescription = "" +
	"Inspect a specific 1-based page of a PDF or document visually during Q&A, " +
	"especially when the page is classified as GRAPHIC, SCAN, TABLE, or flagged with parse_risk=true. " +
	"Returns the page's visual inspection summary (via VLM when configured) together with stored rendered " +
	"page images, OCR/caption text, page classification, and ParseRisk diagnostics."

var readVisionPageSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "id": {
      "type": "string",
      "description": "doc://N document handle or knowledge_id of the document in scope",
      "minLength": 1
    },
    "page": {
      "type": "integer",
      "description": "1-based page number to inspect visually",
      "minimum": 1
    },
    "question": {
      "type": "string",
      "description": "Optional specific visual verification prompt (e.g., verify numbers in Table 2 or chart axis units)"
    }
  },
  "required": ["id", "page"],
  "additionalProperties": false
}`)

// ReadVisionPageInput holds parsed arguments for read_vision_page.
type ReadVisionPageInput struct {
	ID       string `json:"id"`
	Page     int    `json:"page"`
	Question string `json:"question,omitempty"`
}

// PageVisionRequest describes one on-demand visual page inspection request.
type PageVisionRequest struct {
	KnowledgeID string   `json:"knowledge_id"`
	TenantID    uint64   `json:"-"`
	FileName    string   `json:"file_name,omitempty"`
	FilePath    string   `json:"file_path,omitempty"`
	Page        int      `json:"page"`
	PageClass   string   `json:"page_class,omitempty"`
	Question    string   `json:"question,omitempty"`
	ImageURLs   []string `json:"image_urls,omitempty"`
}

// PageVisionObservation holds the visual reading result for a single page.
type PageVisionObservation struct {
	KnowledgeID   string   `json:"knowledge_id"`
	Title         string   `json:"title,omitempty"`
	Page          int      `json:"page"`
	PageClass     string   `json:"page_class,omitempty"`
	ImageURLs     []string `json:"image_urls,omitempty"`
	VisionSummary string   `json:"vision_summary"`
	OCRText       string   `json:"ocr_text,omitempty"`
	TextExcerpt   string   `json:"text_excerpt,omitempty"`
	ParseRisk     bool     `json:"parse_risk"`
	RiskReasons   []string `json:"risk_reasons,omitempty"`
	Source        string   `json:"source"` // "vlm_inspector" | "stored_page_images" | "page_chunks_fallback"
}

// PageVisionInspector allows plugging in a live VLM/page-rendering backend.
type PageVisionInspector interface {
	InspectPage(ctx context.Context, req PageVisionRequest) (*PageVisionObservation, error)
}

// PageVisionInspectorFunc adapts a function to PageVisionInspector.
type PageVisionInspectorFunc func(ctx context.Context, req PageVisionRequest) (*PageVisionObservation, error)

func (f PageVisionInspectorFunc) InspectPage(ctx context.Context, req PageVisionRequest) (*PageVisionObservation, error) {
	return f(ctx, req)
}

// ReadVisionPageTool inspects a specific page visually on demand during QA.
type ReadVisionPageTool struct {
	BaseTool
	knowledgeService interfaces.KnowledgeService
	chunkService     interfaces.ChunkService
	searchTargets    types.SearchTargets
	inspector        PageVisionInspector
}

// NewReadVisionPageTool constructs a read_vision_page tool.
func NewReadVisionPageTool(
	knowledgeService interfaces.KnowledgeService,
	chunkService interfaces.ChunkService,
	searchTargets types.SearchTargets,
) *ReadVisionPageTool {
	return &ReadVisionPageTool{
		BaseTool:         NewBaseTool(ToolReadVisionPage, readVisionPageDescription, readVisionPageSchema),
		knowledgeService: knowledgeService,
		chunkService:     chunkService,
		searchTargets:    searchTargets,
	}
}

// WithVisionInspector attaches an optional live VLM page inspector.
func (t *ReadVisionPageTool) WithVisionInspector(inspector PageVisionInspector) *ReadVisionPageTool {
	t.inspector = inspector
	return t
}

var pageImageNumberRe = regexp.MustCompile(`(?:_page_|_p)(\d+)(?:[_\.]|$)`)

// Execute implements types.Tool.
func (t *ReadVisionPageTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var input ReadVisionPageInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("invalid arguments: %v", err)}, err
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return &types.ToolResult{Success: false, Error: "id is required"}, fmt.Errorf("missing id")
	}
	if input.Page < 1 {
		return &types.ToolResult{Success: false, Error: "page must be >= 1"}, fmt.Errorf("invalid page %d", input.Page)
	}
	if t.knowledgeService == nil || t.chunkService == nil {
		return &types.ToolResult{Success: false, Error: "document services are unavailable"}, fmt.Errorf("services unavailable")
	}

	knowledge, err := t.knowledgeService.GetKnowledgeByIDOnly(ctx, id)
	if err != nil || knowledge == nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("document %s not found in current scope", id),
		}, fmt.Errorf("document not found: %s", id)
	}
	authorized, authErr := authorizeLoadedKnowledge(ctx, t.searchTargets, knowledge, t.knowledgeService)
	if authErr != nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("document is not accessible: %v", authErr),
		}, authErr
	}
	knowledge = authorized
	if t.inspector != nil && (knowledge.TenantID == 0 || knowledge.TenantID != t.searchTargets.GetTenantIDForKB(knowledge.KnowledgeBaseID)) {
		return &types.ToolResult{Success: false, Error: "document owner does not match the authorized scope"}, nil
	}
	if err := checkDocumentQuality(ctx, knowledge, nil); err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}
	if t.chunkService.GetRepository() == nil {
		return &types.ToolResult{Success: false, Error: "chunk repository unavailable"}, fmt.Errorf("chunk repository unavailable")
	}

	meta := knowledge.GetMetadata()
	assessment := quarantine.EvaluateFromReadMetadata(meta)
	parseRisk := assessment.ParseRisk
	riskReasons := assessment.RiskReasons
	pageClass := assessment.PageClasses[strconv.Itoa(input.Page)]

	tenantID := knowledge.TenantID
	if tenantID == 0 {
		tenantID = t.searchTargets.GetTenantIDForKB(knowledge.KnowledgeBaseID)
	}

	// Collect chunks across all pages of the document (text + image OCR/caption chunks)
	enabled := true
	const visionPageChunkBatchSize = 200
	var allChunks []*types.Chunk
	for pageNum := 1; ; pageNum++ {
		batch, total, listErr := t.chunkService.GetRepository().ListPagedChunksByKnowledgeID(
			ctx,
			tenantID,
			knowledge.ID,
			&types.Pagination{Page: pageNum, PageSize: visionPageChunkBatchSize},
			[]types.ChunkType{
				types.ChunkTypeText,
				types.ChunkTypeImageOCR,
				types.ChunkTypeImageCaption,
			},
			nil, "", "", "", "", &enabled,
		)
		if listErr != nil {
			return &types.ToolResult{
				Success: false,
				Error:   fmt.Sprintf("failed to load chunks for page %d: %v", input.Page, listErr),
			}, listErr
		}
		allChunks = append(allChunks, batch...)
		if err := checkDocumentQuality(ctx, knowledge, batch); err != nil {
			return &types.ToolResult{Success: false, Error: err.Error()}, err
		}
		if err := checkDocumentScanBudget(allChunks); err != nil {
			return &types.ToolResult{Success: false, Error: err.Error()}, err
		}
		if len(batch) < visionPageChunkBatchSize || (total > 0 && int64(len(allChunks)) >= total) {
			break
		}
	}

	var imageURLs []string
	seenURL := map[string]struct{}{}
	var ocrParts []string
	var captionParts []string
	var textParts []string
	var pageChunks []*types.Chunk

	addImageURL := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seenURL[u]; ok {
			return
		}
		seenURL[u] = struct{}{}
		imageURLs = append(imageURLs, u)
	}

	for _, ch := range allChunks {
		if ch == nil {
			continue
		}
		onPage := chunkOnlyOnPage(ch, input.Page)
		imgs := parseChunkImages(ch.ImageInfo)
		matchedImage := false
		for _, img := range imgs {
			if !imageBelongsToPage(img, input.Page, onPage) {
				continue
			}
			matchedImage = true
			addImageURL(img.URL)
			if img.URL == "" {
				addImageURL(img.OriginalURL)
			}
			if s := strings.TrimSpace(img.Caption); s != "" {
				captionParts = append(captionParts, s)
			}
			if s := strings.TrimSpace(img.OCRText); s != "" {
				ocrParts = append(ocrParts, s)
			}
		}
		if onPage || matchedImage {
			pageChunks = append(pageChunks, ch)
		}
		if !onPage {
			continue
		}
		switch ch.ChunkType {
		case types.ChunkTypeImageOCR:
			if s := strings.TrimSpace(ch.Content); s != "" {
				ocrParts = append(ocrParts, s)
			}
		case types.ChunkTypeImageCaption:
			if s := strings.TrimSpace(ch.Content); s != "" {
				captionParts = append(captionParts, s)
			}
		default:
			if s := strings.TrimSpace(ch.Content); s != "" {
				textParts = append(textParts, s)
			}
		}
	}

	obs := &PageVisionObservation{
		KnowledgeID: knowledge.ID,
		Title:       knowledge.Title,
		Page:        input.Page,
		PageClass:   pageClass,
		ImageURLs:   imageURLs,
		OCRText:     strings.Join(dedupNonEmpty(ocrParts), "\n"),
		TextExcerpt: truncateString(strings.Join(textParts, "\n\n"), 2000),
		ParseRisk:   parseRisk,
		RiskReasons: riskReasons,
	}

	// Prefer live VLM page inspector when configured.
	if t.inspector != nil {
		inspected, inspErr := t.inspector.InspectPage(ctx, PageVisionRequest{
			KnowledgeID: knowledge.ID,
			TenantID:    tenantID,
			FileName:    knowledge.FileName,
			FilePath:    knowledge.FilePath,
			Page:        input.Page,
			PageClass:   pageClass,
			Question:    strings.TrimSpace(input.Question),
			ImageURLs:   imageURLs,
		})
		if inspErr == nil && inspected != nil && strings.TrimSpace(inspected.VisionSummary) != "" {
			obs.VisionSummary = strings.TrimSpace(inspected.VisionSummary)
			if len(inspected.ImageURLs) > 0 {
				obs.ImageURLs = inspected.ImageURLs
			}
			if inspected.OCRText != "" {
				obs.OCRText = inspected.OCRText
			}
			if inspected.PageClass != "" {
				obs.PageClass = inspected.PageClass
			}
			obs.Source = "vlm_inspector"
		} else if inspErr != nil {
			obs.RiskReasons = append(obs.RiskReasons, "vision_inspector_unavailable")
		}
	}

	if obs.VisionSummary == "" {
		if len(captionParts) > 0 || len(ocrParts) > 0 || len(imageURLs) > 0 {
			obs.Source = "stored_page_images"
			var summary []string
			if len(captionParts) > 0 {
				summary = append(summary, "Captions: "+strings.Join(dedupNonEmpty(captionParts), " | "))
			}
			if obs.OCRText != "" {
				summary = append(summary, "OCR: "+truncateString(obs.OCRText, 1200))
			}
			if len(summary) == 0 {
				summary = append(summary, fmt.Sprintf("Page %d has %d rendered page image(s) available for visual inspection.", input.Page, len(imageURLs)))
			}
			obs.VisionSummary = strings.Join(summary, "\n")
		} else {
			obs.Source = "page_chunks_fallback"
			if obs.TextExcerpt != "" {
				obs.VisionSummary = fmt.Sprintf("No stored visual image for page %d; returning extracted text layer for verification.", input.Page)
			} else {
				obs.VisionSummary = fmt.Sprintf("No rendered image or extracted text found for page %d.", input.Page)
			}
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Document: %s (%s)\n", firstNonEmptyString(knowledge.Title, knowledge.FileName, knowledge.ID), knowledge.ID)
	fmt.Fprintf(&out, "Page: %d", obs.Page)
	if obs.PageClass != "" {
		fmt.Fprintf(&out, " | Class: %s", obs.PageClass)
	}
	fmt.Fprintf(&out, " | Source: %s | ParseRisk: %t\n", obs.Source, obs.ParseRisk)
	if len(obs.RiskReasons) > 0 {
		fmt.Fprintf(&out, "RiskReasons: %s\n", strings.Join(obs.RiskReasons, "; "))
	}
	if len(obs.ImageURLs) > 0 {
		fmt.Fprintf(&out, "PageImages: %s\n", strings.Join(obs.ImageURLs, ", "))
	}
	fmt.Fprintf(&out, "\nVision Summary:\n%s\n", obs.VisionSummary)
	if obs.TextExcerpt != "" {
		fmt.Fprintf(&out, "\nExtracted Page Text:\n%s\n", obs.TextExcerpt)
	}

	evidence := readDocumentEvidence(ctx, knowledge, visionTextEvidenceRows(pageChunks, input.Page))
	if collectEvidence(ctx) && obs.Source == "vlm_inspector" && strings.TrimSpace(obs.VisionSummary) != "" {
		visionContent := strings.TrimSpace(obs.VisionSummary)
		if ocr := strings.TrimSpace(obs.OCRText); ocr != "" && !strings.Contains(visionContent, ocr) {
			visionContent = visionContent + "\n\n" + ocr
		}
		evidence = append(evidence, &types.SearchResult{
			ID:                fmt.Sprintf("vision:%s:p%d", knowledge.ID, input.Page),
			Content:           visionContent,
			KnowledgeID:       knowledge.ID,
			KnowledgeBaseID:   knowledge.KnowledgeBaseID,
			KnowledgeTitle:    firstNonEmptyString(knowledge.Title, knowledge.FileName, knowledge.ID),
			KnowledgeFilename: knowledge.FileName,
			Score:             1.0,
			MatchType:         types.MatchTypeDirectLoad,
			Metadata: map[string]string{
				"page":       strconv.Itoa(input.Page),
				"source":     obs.Source,
				"parse_risk": strconv.FormatBool(obs.ParseRisk),
			},
		})
	}

	return &types.ToolResult{
		Success:        true,
		Output:         out.String(),
		DocumentProofs: documentProofs(ctx, []*types.Knowledge{knowledge}),
		ReplayEvidence: replayChunkEvidence(ctx, knowledge, pageChunks),
		Evidence:       evidence,
		Data: map[string]interface{}{
			"knowledge_id":   obs.KnowledgeID,
			"title":          obs.Title,
			"page":           obs.Page,
			"page_class":     obs.PageClass,
			"image_urls":     obs.ImageURLs,
			"vision_summary": obs.VisionSummary,
			"ocr_text":       obs.OCRText,
			"text_excerpt":   obs.TextExcerpt,
			"parse_risk":     obs.ParseRisk,
			"risk_reasons":   obs.RiskReasons,
			"source":         obs.Source,
		},
	}, nil
}

func visionTextEvidenceRows(chunks []*types.Chunk, page int) []readChunkRow {
	var rows []readChunkRow
	for _, c := range chunks {
		if chunkOnlyOnPage(c, page) {
			rows = append(rows, readChunkRow{chunk: c})
		}
	}
	return rows
}

func chunkOnlyOnPage(ch *types.Chunk, page int) bool {
	if !chunkMatchesPage(ch, page) {
		return false
	}
	for _, loc := range ch.SourceLocators {
		if loc.Page > 0 && loc.Page != page {
			return false
		}
	}
	return true
}

func imageBelongsToPage(img types.ImageInfo, page int, chunkOnlyOnRequestedPage bool) bool {
	matched := false
	for _, ref := range []string{img.URL, img.OriginalURL} {
		for _, m := range pageImageNumberRe.FindAllStringSubmatch(ref, -1) {
			n, err := strconv.Atoi(m[1])
			if err != nil || n != page {
				return false
			}
			matched = true
		}
	}
	return matched || chunkOnlyOnRequestedPage
}

func chunkMatchesPage(ch *types.Chunk, page int) bool {
	if ch == nil {
		return false
	}
	for _, loc := range ch.SourceLocators {
		if loc.Page == page {
			return true
		}
	}
	return false
}

func parseChunkImages(raw string) []types.ImageInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []types.ImageInfo
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list
	}
	var single types.ImageInfo
	if err := json.Unmarshal([]byte(raw), &single); err == nil && (single.URL != "" || single.OriginalURL != "") {
		return []types.ImageInfo{single}
	}
	return nil
}

func extractPageClassMetadata(raw string, page int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err == nil {
		return m[strconv.Itoa(page)]
	}
	return ""
}

func parseRiskReasonsMetadata(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list
	}
	parts := strings.Split(raw, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func dedupNonEmpty(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func truncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}
