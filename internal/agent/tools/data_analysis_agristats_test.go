package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/types"
)

func newTestToolAgriStatsEngine(t *testing.T) *agristats.Engine {
	t.Helper()
	reg := agristats.NewRegistry()
	if err := reg.RegisterTable(agristats.TableSpec{
		Name:         "asean_sugarcane",
		DisplayName:  "东盟各国甘蔗专项统计表",
		Scope:        agristats.ScopeASEANCountry,
		SourceName:   "AFSIS & FAOSTAT (2022)",
		SourceFormat: agristats.SourceFormatInlineCSV,
		InlineCSV: strings.Join([]string{
			"crop,country,year,production_10k_ton",
			"sugarcane,泰国,2022,9207.0",
			"sugarcane,印度尼西亚,2022,3630.0",
			"sugarcane,菲律宾,2022,2346.0",
			"sugarcane,越南,2022,1108.0",
			"sugarcane,缅甸,2022,1025.0",
			"sugarcane,老挝,2022,245.0",
		}, "\n") + "\n",
		YearMin:      2022,
		YearMax:      2022,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   agristats.DimensionColumns{Crop: "crop", Country: "country", Year: "year"},
		Metrics: map[agristats.MetricKind]agristats.MetricColumn{
			agristats.MetricProduction: {Column: "production_10k_ton", Unit: agristats.Unit10kTon, Label: "产量"},
		},
		Priority: 30,
	}); err != nil {
		t.Fatalf("register asean table: %v", err)
	}
	eng, err := agristats.NewEngine(reg)
	if err != nil {
		t.Fatalf("new agristats engine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

func TestDataAnalysisToolPrioritizesAgriStatsAndFallsBackToSingleCSV(t *testing.T) {
	ctx := context.Background()
	agriEng := newTestToolAgriStatsEngine(t)

	knowledge := &types.Knowledge{ID: "adhoc-csv", FileType: "csv", FilePath: "trial.csv"}
	files := &csvFileService{files: map[string]string{
		knowledge.FilePath: "plot,brix\nA,20.5\nB,22.5\nC,23.0\n",
	}}
	tool := NewDataAnalysisTool(
		nil,
		&mapKnowledgeService{docs: map[string]*types.Knowledge{knowledge.ID: knowledge}},
		nil,
		files,
		newPlainDuckDB(t),
		"test-tool-agristats",
	).WithAgriStatsEngine(agriEng)
	t.Cleanup(func() { tool.Cleanup(ctx) })

	// 1. Canonical agricultural statistics query routes directly to agristats engine.
	agriArgs, _ := json.Marshal(DataAnalysisInput{
		Query: "2022年东盟各国甘蔗产量排名",
	})
	res, err := tool.Execute(ctx, agriArgs)
	if err != nil || res == nil || !res.Success {
		t.Fatalf("agristats execution failed: res=%+v err=%v", res, err)
	}
	if res.Data["display_type"] != "agristats" {
		t.Fatalf("display_type = %v, want agristats", res.Data["display_type"])
	}
	if res.Data["row_count"] != 6 {
		t.Fatalf("row_count = %v, want 6", res.Data["row_count"])
	}
	agriPayload, ok := res.Data["agristats"].(*agristats.AgriStatsResult)
	if !ok || agriPayload == nil || agriPayload.ChartSpec == nil || agriPayload.SQL == "" {
		t.Fatalf("expected structured agristats payload with SQL and ChartSpec, got %+v", res.Data)
	}

	// 2. Unmatched ad-hoc uploaded CSV query seamlessly falls back to single-table DuckDB.
	fallbackArgs, _ := json.Marshal(DataAnalysisInput{
		Query:       "分析上传的 trial.csv 的总行数",
		KnowledgeID: knowledge.ID,
		SQL:         `SELECT COUNT(*) AS n FROM dataset`,
	})
	fbRes, err := tool.Execute(ctx, fallbackArgs)
	if err != nil || fbRes == nil || !fbRes.Success {
		t.Fatalf("fallback CSV execution failed: res=%+v err=%v", fbRes, err)
	}
	if fbRes.Data["display_type"] != ToolDataAnalysis {
		t.Fatalf("fallback display_type = %v, want %s", fbRes.Data["display_type"], ToolDataAnalysis)
	}
	if !strings.Contains(fbRes.Output, `"n":"3"`) {
		t.Fatalf("fallback output missing expected count: %s", fbRes.Output)
	}
}
