// SPDX-License-Identifier: MIT
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const docOutlineDescription = "" +
	"Extract the hierarchical chapter/section heading outline tree of a document in scope, " +
	"including heading level, 1-based PDF page range, and chunk index range. " +
	"Optionally pass section (a heading title, breadcrumb substring, or section_id like '2.1') " +
	"to drill down and read the chunks under that specific section."

var docOutlineSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "id": {
      "type": "string",
      "description": "doc://N document handle or knowledge_id of the document in scope",
      "minLength": 1
    },
    "section": {
      "type": "string",
      "description": "Optional section title, breadcrumb substring, or section_id (e.g. '1.2') to drill down and read matching chunks"
    },
    "max_depth": {
      "type": "integer",
      "description": "Maximum heading depth to include in the outline tree (1-6, default 6)",
      "minimum": 1,
      "maximum": 6
    }
  },
  "required": ["id"],
  "additionalProperties": false
}`)

// DocOutlineInput holds parsed arguments for doc_outline.
type DocOutlineInput struct {
	ID       string `json:"id"`
	Section  string `json:"section,omitempty"`
	MaxDepth int    `json:"max_depth,omitempty"`
}

// DocOutlineNode represents one chapter or section node in the document outline tree.
type DocOutlineNode struct {
	SectionID  string            `json:"section_id"`
	Title      string            `json:"title"`
	Path       string            `json:"path"`
	Level      int               `json:"level"`
	PageStart  int               `json:"page_start,omitempty"`
	PageEnd    int               `json:"page_end,omitempty"`
	ChunkStart int               `json:"chunk_start"`
	ChunkEnd   int               `json:"chunk_end"`
	ChunkCount int               `json:"chunk_count"`
	ChunkIDs   []string          `json:"chunk_ids,omitempty"`
	Children   []*DocOutlineNode `json:"children,omitempty"`
}

// DocOutlineDrillChunk represents one chunk returned when drilling down into a section.
type DocOutlineDrillChunk struct {
	ChunkID     string `json:"chunk_id"`
	ChunkIndex  int    `json:"chunk_index"`
	SectionID   string `json:"section_id"`
	SectionPath string `json:"section_path"`
	Page        int    `json:"page,omitempty"`
	Content     string `json:"content"`
}

// DocOutlineTool extracts hierarchical document outlines and supports section drill-down.
type DocOutlineTool struct {
	BaseTool
	knowledgeService interfaces.KnowledgeService
	chunkService     interfaces.ChunkService
	searchTargets    types.SearchTargets
}

// NewDocOutlineTool constructs a doc_outline tool.
func NewDocOutlineTool(
	knowledgeService interfaces.KnowledgeService,
	chunkService interfaces.ChunkService,
	searchTargets types.SearchTargets,
) *DocOutlineTool {
	return &DocOutlineTool{
		BaseTool:         NewBaseTool(ToolDocOutline, docOutlineDescription, docOutlineSchema),
		knowledgeService: knowledgeService,
		chunkService:     chunkService,
		searchTargets:    searchTargets,
	}
}

var (
	mdHeadingLineRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	cnChapterLineRe = regexp.MustCompile(`^(第[一二三四五六七八九十百零0-9]+[章节篇部分])\s*(.*)$`)
	numSecLineRe    = regexp.MustCompile(`^(\d+(?:\.\d+){1,3})\s+(\S.*)$`)
)

type parsedHeadingItem struct {
	Level int
	Title string
}

// Execute implements types.Tool.
func (t *DocOutlineTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var input DocOutlineInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("invalid arguments: %v", err)}, err
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return &types.ToolResult{Success: false, Error: "id is required"}, fmt.Errorf("missing id")
	}
	maxDepth := input.MaxDepth
	if maxDepth <= 0 || maxDepth > 6 {
		maxDepth = 6
	}
	if t.knowledgeService == nil || t.chunkService == nil {
		return &types.ToolResult{Success: false, Error: "document services are unavailable"}, fmt.Errorf("services unavailable")
	}

	knowledge, err := t.resolveAuthorizedDocument(ctx, id)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}
	if err := checkDocumentQuality(ctx, knowledge, nil); err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}

	allChunks, err := t.loadDocumentChunks(ctx, knowledge)
	if err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("list chunks failed: %v", err)}, err
	}
	if err := checkDocumentQuality(ctx, knowledge, allChunks); err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}
	if err := checkDocumentScanBudget(allChunks); err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}

	var docChunks []*types.Chunk
	for _, ch := range allChunks {
		if ch == nil {
			continue
		}
		switch ch.ChunkType {
		case types.ChunkTypeText, types.ChunkType(""), types.ChunkTypeTableSummary:
			docChunks = append(docChunks, ch)
		}
	}
	sort.Slice(docChunks, func(i, j int) bool {
		if docChunks[i].ChunkIndex != docChunks[j].ChunkIndex {
			return docChunks[i].ChunkIndex < docChunks[j].ChunkIndex
		}
		return docChunks[i].ID < docChunks[j].ID
	})

	docTitle := firstNonEmptyString(knowledge.Title, knowledge.FileName, knowledge.ID)
	roots, flatNodes, chunkSectionMap := buildDocumentOutlineTree(docTitle, docChunks, maxDepth)

	sectionQuery := strings.TrimSpace(input.Section)
	var drillChunks []DocOutlineDrillChunk
	var matchedNodes []*DocOutlineNode
	var evidenceRows []readChunkRow

	if sectionQuery != "" {
		matchedNodes = matchOutlineSections(flatNodes, sectionQuery)
		matchedPaths := make(map[string]*DocOutlineNode)
		for _, mn := range matchedNodes {
			matchedPaths[mn.Path] = mn
			for _, fn := range flatNodes {
				if strings.HasPrefix(fn.Path, mn.Path+" > ") {
					matchedPaths[fn.Path] = fn
				}
			}
		}
		for _, ch := range docChunks {
			node := chunkSectionMap[ch.ID]
			if node == nil {
				continue
			}
			if _, ok := matchedPaths[node.Path]; ok {
				evidenceRows = append(evidenceRows, readChunkRow{chunk: ch})
				pMin, _ := chunkPageBounds(ch)
				drillChunks = append(drillChunks, DocOutlineDrillChunk{
					ChunkID:     ch.ID,
					ChunkIndex:  ch.ChunkIndex,
					SectionID:   node.SectionID,
					SectionPath: node.Path,
					Page:        pMin,
					Content:     strings.TrimSpace(ch.Content),
				})
			}
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Document Outline: %s (%s)\n", docTitle, knowledge.ID)
	fmt.Fprintf(&out, "Total Sections: %d | Total Chunks: %d\n\n", len(flatNodes), len(docChunks))
	renderOutlineNodes(&out, roots, 0)

	if sectionQuery != "" {
		fmt.Fprintf(&out, "\n--- Section Drill-Down (%q): %d chunk(s) ---\n", sectionQuery, len(drillChunks))
		for _, dc := range drillChunks {
			pageTag := ""
			if dc.Page > 0 {
				pageTag = fmt.Sprintf(" | Page %d", dc.Page)
			}
			fmt.Fprintf(&out, "[%s] %s (Chunk #%d, ID=%s%s)\n%s\n\n",
				dc.SectionID, dc.SectionPath, dc.ChunkIndex, dc.ChunkID, pageTag, dc.Content)
		}
	}

	return &types.ToolResult{
		Success:        true,
		Output:         out.String(),
		DocumentProofs: documentProofs(ctx, []*types.Knowledge{knowledge}),
		ReplayEvidence: replayChunkEvidence(ctx, knowledge, docChunks),
		Evidence:       readDocumentEvidence(ctx, knowledge, evidenceRows),
		Data: map[string]interface{}{
			"knowledge_id":      knowledge.ID,
			"title":             docTitle,
			"outline":           roots,
			"flat_sections":     flatNodes,
			"section_filter":    sectionQuery,
			"drill_down_chunks": drillChunks,
		},
	}, nil
}

func (t *DocOutlineTool) resolveAuthorizedDocument(ctx context.Context, id string) (*types.Knowledge, error) {
	knowledge, err := t.knowledgeService.GetKnowledgeByIDOnly(ctx, id)
	if err != nil || knowledge == nil {
		if t.chunkService != nil {
			if repo := t.chunkService.GetRepository(); repo != nil {
				if ch, chErr := repo.GetChunkByIDOnly(ctx, id); chErr == nil && ch != nil {
					knowledge, err = t.knowledgeService.GetKnowledgeByIDOnly(ctx, ch.KnowledgeID)
				}
			}
		}
	}
	if err != nil || knowledge == nil {
		return nil, fmt.Errorf("document not found: %s", id)
	}
	authorized, authErr := authorizeLoadedKnowledge(ctx, t.searchTargets, knowledge, t.knowledgeService)
	if authErr != nil {
		return nil, fmt.Errorf("document is not accessible: %w", authErr)
	}
	return authorized, nil
}

func (t *DocOutlineTool) loadDocumentChunks(ctx context.Context, knowledge *types.Knowledge) ([]*types.Chunk, error) {
	tenantID := knowledge.TenantID
	if tenantID == 0 {
		tenantID = t.searchTargets.GetTenantIDForKB(knowledge.KnowledgeBaseID)
	}
	if repo := t.chunkService.GetRepository(); repo != nil {
		enabled := true
		const outlineChunkBatchSize = 500
		var allChunks []*types.Chunk
		for pageNum := 1; ; pageNum++ {
			batch, total, err := repo.ListPagedChunksByKnowledgeID(
				ctx,
				tenantID,
				knowledge.ID,
				&types.Pagination{Page: pageNum, PageSize: outlineChunkBatchSize},
				[]types.ChunkType{types.ChunkTypeText, types.ChunkTypeTableSummary},
				nil, "", "", "", "", &enabled,
			)
			if err != nil {
				return nil, err
			}
			allChunks = append(allChunks, batch...)
			if err := checkDocumentScanBudget(allChunks); err != nil {
				return nil, err
			}
			if len(batch) < outlineChunkBatchSize || (total > 0 && int64(len(allChunks)) >= total) {
				break
			}
		}
		return allChunks, nil
	}
	return t.chunkService.ListChunksByKnowledgeID(ctx, knowledge.ID)
}

func buildDocumentOutlineTree(
	docTitle string,
	chunks []*types.Chunk,
	maxDepth int,
) ([]*DocOutlineNode, []*DocOutlineNode, map[string]*DocOutlineNode) {
	var roots []*DocOutlineNode
	var flatNodes []*DocOutlineNode
	nodeByPath := make(map[string]*DocOutlineNode)
	chunkSectionMap := make(map[string]*DocOutlineNode, len(chunks))

	var activeChain []parsedHeadingItem

	ensurePath := func(chain []parsedHeadingItem) *DocOutlineNode {
		var parent *DocOutlineNode
		var pathParts []string
		for idx, item := range chain {
			if idx >= maxDepth {
				break
			}
			title := strings.TrimSpace(item.Title)
			if title == "" {
				continue
			}
			pathParts = append(pathParts, title)
			fullPath := strings.Join(pathParts, " > ")
			node, exists := nodeByPath[fullPath]
			if !exists {
				lvl := item.Level
				if lvl <= 0 {
					lvl = idx + 1
				}
				if lvl > maxDepth {
					lvl = maxDepth
				}
				node = &DocOutlineNode{
					Title:      title,
					Path:       fullPath,
					Level:      lvl,
					ChunkStart: -1,
					ChunkEnd:   -1,
				}
				nodeByPath[fullPath] = node
				flatNodes = append(flatNodes, node)
				if parent == nil {
					roots = append(roots, node)
				} else {
					parent.Children = append(parent.Children, node)
				}
			}
			parent = node
		}
		return parent
	}

	recordChunkOnChain := func(chain []parsedHeadingItem, ch *types.Chunk) *DocOutlineNode {
		leaf := ensurePath(chain)
		if leaf == nil {
			return nil
		}
		pMin, pMax := chunkPageBounds(ch)
		var pathParts []string
		for idx, item := range chain {
			if idx >= maxDepth {
				break
			}
			title := strings.TrimSpace(item.Title)
			if title == "" {
				continue
			}
			pathParts = append(pathParts, title)
			fullPath := strings.Join(pathParts, " > ")
			n := nodeByPath[fullPath]
			if n == nil {
				continue
			}
			if n.ChunkStart < 0 || ch.ChunkIndex < n.ChunkStart {
				n.ChunkStart = ch.ChunkIndex
			}
			if n.ChunkEnd < 0 || ch.ChunkIndex > n.ChunkEnd {
				n.ChunkEnd = ch.ChunkIndex
			}
			n.ChunkCount++
			n.ChunkIDs = append(n.ChunkIDs, ch.ID)
			if pMin > 0 && (n.PageStart == 0 || pMin < n.PageStart) {
				n.PageStart = pMin
			}
			if pMax > 0 && pMax > n.PageEnd {
				n.PageEnd = pMax
			}
		}
		return leaf
	}

	for _, ch := range chunks {
		extracted := extractChunkHeadings(ch, maxDepth)
		if len(extracted) > 0 {
			activeChain = mergeHeadingChain(activeChain, extracted, maxDepth)
		}
		if len(activeChain) == 0 {
			activeChain = []parsedHeadingItem{{Level: 1, Title: docTitle}}
		}
		leaf := recordChunkOnChain(activeChain, ch)
		chunkSectionMap[ch.ID] = leaf
	}

	assignSectionIDs(roots, "")
	return roots, flatNodes, chunkSectionMap
}

func extractChunkHeadings(ch *types.Chunk, maxDepth int) []parsedHeadingItem {
	if ch == nil {
		return nil
	}

	// 1. Prefer explicit ContextHeader breadcrumb when present.
	if hdr := strings.TrimSpace(ch.ContextHeader); hdr != "" {
		items := parseHeaderBreadcrumb(hdr, maxDepth)
		if len(items) > 0 {
			return items
		}
	}

	// 2. Check SourceLocators with section/slide titles.
	for _, loc := range ch.SourceLocators {
		if t := strings.TrimSpace(loc.Title); t != "" {
			items := parseHeaderBreadcrumb(t, maxDepth)
			if len(items) > 0 {
				return items
			}
		}
	}

	// 3. Scan Markdown or numbered headings inside chunk content.
	var items []parsedHeadingItem
	lines := strings.Split(ch.Content, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if m := mdHeadingLineRe.FindStringSubmatch(line); len(m) == 3 {
			lvl := min(len(m[1]), maxDepth)
			title := cleanHeadingTitle(m[2])
			if title != "" {
				items = mergeHeadingChain(items, []parsedHeadingItem{{Level: lvl, Title: title}}, maxDepth)
			}
			continue
		}
		if m := cnChapterLineRe.FindStringSubmatch(line); len(m) == 3 {
			title := cleanHeadingTitle(strings.TrimSpace(m[1] + " " + m[2]))
			if title != "" {
				items = mergeHeadingChain(items, []parsedHeadingItem{{Level: 1, Title: title}}, maxDepth)
			}
			continue
		}
		if m := numSecLineRe.FindStringSubmatch(line); len(m) == 3 {
			dots := strings.Count(m[1], ".")
			lvl := min(dots+1, maxDepth)
			title := cleanHeadingTitle(m[1] + " " + m[2])
			if title != "" && len([]rune(title)) <= 64 {
				items = mergeHeadingChain(items, []parsedHeadingItem{{Level: lvl, Title: title}}, maxDepth)
			}
		}
	}
	return items
}

func parseHeaderBreadcrumb(raw string, maxDepth int) []parsedHeadingItem {
	var out []parsedHeadingItem
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var parts []string
		if strings.Contains(line, " > ") {
			parts = strings.Split(line, " > ")
		} else if strings.Contains(line, " / ") && !strings.HasPrefix(line, "#") {
			parts = strings.Split(line, " / ")
		} else {
			parts = []string{line}
		}
		for idx, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			lvl := idx + 1
			if m := mdHeadingLineRe.FindStringSubmatch(part); len(m) == 3 {
				lvl = len(m[1])
				part = m[2]
			} else if len(out) > 0 {
				lvl = out[len(out)-1].Level + 1
			}
			if lvl > maxDepth {
				lvl = maxDepth
			}
			title := cleanHeadingTitle(part)
			if title != "" {
				out = mergeHeadingChain(out, []parsedHeadingItem{{Level: lvl, Title: title}}, maxDepth)
			}
		}
	}
	return out
}

func mergeHeadingChain(current []parsedHeadingItem, incoming []parsedHeadingItem, maxDepth int) []parsedHeadingItem {
	res := append([]parsedHeadingItem(nil), current...)
	for _, item := range incoming {
		lvl := item.Level
		if lvl <= 0 {
			lvl = 1
		}
		if lvl > maxDepth {
			lvl = maxDepth
		}
		item.Level = lvl
		// Truncate any active headings at or deeper than item.Level.
		cut := len(res)
		for i, existing := range res {
			if existing.Level >= lvl {
				cut = i
				break
			}
		}
		res = append(res[:cut], item)
	}
	return res
}

func cleanHeadingTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.TrimSpace(s)
}

func chunkPageBounds(ch *types.Chunk) (int, int) {
	if ch == nil {
		return 0, 0
	}
	minP, maxP := 0, 0
	for _, loc := range ch.SourceLocators {
		if loc.Page > 0 {
			if minP == 0 || loc.Page < minP {
				minP = loc.Page
			}
			if loc.Page > maxP {
				maxP = loc.Page
			}
		}
	}
	return minP, maxP
}

func assignSectionIDs(nodes []*DocOutlineNode, prefix string) {
	for i, n := range nodes {
		if prefix == "" {
			n.SectionID = fmt.Sprintf("%d", i+1)
		} else {
			n.SectionID = fmt.Sprintf("%s.%d", prefix, i+1)
		}
		if len(n.Children) > 0 {
			assignSectionIDs(n.Children, n.SectionID)
		}
	}
}

func matchOutlineSections(flatNodes []*DocOutlineNode, query string) []*DocOutlineNode {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var exact []*DocOutlineNode
	var partial []*DocOutlineNode
	for _, n := range flatNodes {
		if strings.EqualFold(n.SectionID, q) || strings.EqualFold(n.Title, q) || strings.EqualFold(n.Path, q) {
			exact = append(exact, n)
			continue
		}
		if strings.Contains(strings.ToLower(n.Title), q) || strings.Contains(strings.ToLower(n.Path), q) {
			partial = append(partial, n)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

func renderOutlineNodes(b *strings.Builder, nodes []*DocOutlineNode, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, n := range nodes {
		pageInfo := ""
		if n.PageStart > 0 {
			if n.PageEnd > n.PageStart {
				pageInfo = fmt.Sprintf(" | Pages %d-%d", n.PageStart, n.PageEnd)
			} else {
				pageInfo = fmt.Sprintf(" | Page %d", n.PageStart)
			}
		}
		fmt.Fprintf(b, "%s- [%s] %s (Level %d | Chunks #%d-#%d, count=%d%s)\n",
			indent, n.SectionID, n.Title, n.Level, n.ChunkStart, n.ChunkEnd, n.ChunkCount, pageInfo)
		if len(n.Children) > 0 {
			renderOutlineNodes(b, n.Children, depth+1)
		}
	}
}
