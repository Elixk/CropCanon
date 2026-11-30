package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
)

func cropcanonAgriStatsQueryTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolCropCanonAgriStatsQuery,
		mcp.WithDescription("Execute deterministic multi-table agricultural statistics queries over CropCanon's "+
			"registered DuckDB catalog (production, harvested/planted area, yield, China provincial rankings, "+
			"ASEAN country priority comparisons, BETWEEN year range extrema/trends, cross-table joins, and "+
			"exact unit conversions). Returns audited SQL, provenance, exact rows, and frontend ChartSpec JSON."),
		mcp.WithString("query", mcp.Required(),
			mcp.Description("Natural-language agricultural statistics question (Chinese or English), e.g. "+
				"\"2023年中国广西、云南、广东甘蔗产量排名\" or \"2022年东盟各国甘蔗产量排名\"")),
		readOnlyEndpointAnnotations(),
	)
}

func (s *Server) handleCropCanonAgriStatsQuery(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	query := strings.TrimSpace(req.GetString("query", ""))
	if query == "" {
		return mcp.NewToolResultError("query is required"), nil
	}

	eng := s.getAgriStatsEngine()
	if eng == nil || !eng.HasTables() {
		unmatched := &agristats.AgriStatsResult{
			Query:           query,
			Matched:         false,
			SummaryMarkdown: "No canonical agricultural statistics catalog is currently loaded; fall back to single-table data analysis or document search.",
		}
		raw, _ := json.Marshal(unmatched)
		return mcp.NewToolResultStructured(unmatched, string(raw)), nil
	}

	res, err := eng.Query(ctx, query)
	if err != nil {
		return mcp.NewToolResultErrorf("agristats query failed: %v", err), nil
	}
	if res == nil {
		return mcp.NewToolResultError("agristats engine returned empty result"), nil
	}
	text := res.SummaryMarkdown
	if strings.TrimSpace(text) == "" {
		raw, _ := json.Marshal(res)
		text = string(raw)
	}
	return mcp.NewToolResultStructured(res, text), nil
}
