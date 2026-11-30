package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

func newTestAgriStatsMCPEngine(t *testing.T, ep *types.MCPEndpoint, agri *agristats.Engine) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	repo := &recordingEndpointRepo{touched: make(chan string, 8)}
	srv := NewServer(nil, nil, nil, nil, nil, nil, nil, nil, nil, repo, nil, nil, nil, nil, nil, nil)
	srv.SetAgriStatsEngine(agri)
	r := gin.New()
	inject := func(c *gin.Context) {
		if ep != nil {
			ctx := context.WithValue(c.Request.Context(), types.MCPEndpointContextKey, ep)
			ctx = context.WithValue(ctx, types.TenantIDContextKey, ep.TenantID)
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
	r.POST("/mcp/:endpoint_id", inject, gin.WrapH(srv.Handler()))
	return r
}

func buildMCPFixtureEngine(t *testing.T) *agristats.Engine {
	t.Helper()
	reg := agristats.NewRegistry()
	if err := reg.RegisterTable(agristats.TableSpec{
		Name:         "china_prov_production",
		DisplayName:  "中国分省甘蔗产量表",
		Scope:        agristats.ScopeChinaProvince,
		SourceName:   "中国农村统计年鉴 (2023)",
		SourceFormat: agristats.SourceFormatInlineCSV,
		InlineCSV: strings.Join([]string{
			"crop,province,year,prod_10k_ton",
			"sugarcane,广西,2023,7200.0",
			"sugarcane,云南,2023,1800.0",
			"sugarcane,广东,2023,1200.0",
		}, "\n") + "\n",
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   agristats.DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics: map[agristats.MetricKind]agristats.MetricColumn{
			agristats.MetricProduction: {Column: "prod_10k_ton", Unit: agristats.Unit10kTon, Label: "产量"},
		},
		Priority: 20,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterTable(agristats.TableSpec{
		Name:         "china_prov_area",
		DisplayName:  "中国分省甘蔗面积表",
		Scope:        agristats.ScopeChinaProvince,
		SourceName:   "中国农村统计年鉴 (2023)",
		SourceFormat: agristats.SourceFormatInlineCSV,
		InlineCSV: strings.Join([]string{
			"crop,province,year,area_10k_mu",
			"sugarcane,广西,2023,1125.0",
			"sugarcane,云南,2023,300.0",
			"sugarcane,广东,2023,250.0",
		}, "\n") + "\n",
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   agristats.DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics: map[agristats.MetricKind]agristats.MetricColumn{
			agristats.MetricArea: {Column: "area_10k_mu", Unit: agristats.Unit10kMu, Label: "种植面积"},
		},
		Priority: 15,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterJoinEdge(agristats.JoinEdge{
		LeftTable:  "china_prov_production",
		RightTable: "china_prov_area",
		JoinType:   "INNER",
		Keys: []agristats.JoinKeyPair{
			{LeftColumn: "crop", RightColumn: "crop"},
			{LeftColumn: "province", RightColumn: "province"},
			{LeftColumn: "year", RightColumn: "year"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	eng, err := agristats.NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

func TestCropCanonAgriStatsQueryMCPTool(t *testing.T) {
	eng := buildMCPFixtureEngine(t)
	ep := &types.MCPEndpoint{
		ID:                 "ep-stats",
		TenantID:           1,
		Enabled:            true,
		RateLimitPerMinute: 100,
		Tools:              types.StringArray{types.MCPEndpointToolCropCanonAgriStatsQuery},
	}
	r := newTestAgriStatsMCPEngine(t, ep, eng)

	// 1. tools/list exposes cropcanon_agristats_query
	names := toolNames(t, rpc(t, r, "tools/list", map[string]any{}))
	if len(names) != 1 || names[0] != types.MCPEndpointToolCropCanonAgriStatsQuery {
		t.Fatalf("tools/list = %v, want [%s]", names, types.MCPEndpointToolCropCanonAgriStatsQuery)
	}

	// 2. tools/call executes multi-table Join derived yield over real DuckDB
	resp := rpc(t, r, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolCropCanonAgriStatsQuery,
		"arguments": map[string]any{"query": "2023年中国广西、云南、广东甘蔗单产（吨/公顷）排名"},
	})
	result, _ := resp["result"].(map[string]any)
	if result == nil || result["isError"] == true {
		t.Fatalf("unexpected MCP call error: %+v", resp)
	}
	sc, _ := result["structuredContent"].(map[string]any)
	if sc == nil || sc["matched"] != true {
		t.Fatalf("expected structuredContent matched=true, got %+v", result)
	}
	if sc["scope"] != string(agristats.ScopeChinaProvince) {
		t.Fatalf("scope = %v, want %s", sc["scope"], agristats.ScopeChinaProvince)
	}
	sqlStr, _ := sc["sql"].(string)
	if !strings.Contains(sqlStr, `INNER JOIN "china_prov_area"`) {
		t.Fatalf("expected multi-table INNER JOIN in structuredContent.sql, got %q", sqlStr)
	}
	rows, _ := sc["rows"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d (%+v)", len(rows), rows)
	}
	firstRow, _ := rows[0].(map[string]any)
	if firstRow["province"] != "广西" || firstRow["yield"] != float64(96) {
		t.Fatalf("unexpected first row: %+v", firstRow)
	}
	chartSpec, _ := sc["chart_spec"].(map[string]any)
	if chartSpec == nil || chartSpec["chart_type"] != "ranked_bar" {
		t.Fatalf("expected ranked_bar chart_spec, got %+v", chartSpec)
	}

	// 3. Non-canonical uploaded CSV returns matched=false cleanly
	fbResp := rpc(t, r, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolCropCanonAgriStatsQuery,
		"arguments": map[string]any{"query": "分析上传的 temp_lab.csv 糖度均值"},
	})
	fbRes, _ := fbResp["result"].(map[string]any)
	fbSC, _ := fbRes["structuredContent"].(map[string]any)
	if fbSC == nil || fbSC["matched"] != false {
		t.Fatalf("expected matched=false for ad-hoc CSV query, got %+v", fbRes)
	}

	// 4. Empty query returns validation error
	errResp := rpc(t, r, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolCropCanonAgriStatsQuery,
		"arguments": map[string]any{"query": "   "},
	})
	errRes, _ := errResp["result"].(map[string]any)
	if errRes == nil || errRes["isError"] != true {
		t.Fatalf("expected isError=true on empty query, got %+v", errResp)
	}
}
