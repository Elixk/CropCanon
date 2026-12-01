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

func TestDataAnalysisToolEnforcesScopeBeforeAgriStatsAndSkipsExplicitFile(t *testing.T) {
	ctx := context.Background()
	agriEng := newTestToolAgriStatsEngine(t)

	allowedDoc := &types.Knowledge{
		ID:              "allowed-csv",
		KnowledgeBaseID: "kb-allowed",
		FileType:        "csv",
		FilePath:        "allowed.csv",
	}
	forbiddenDoc := &types.Knowledge{
		ID:              "forbidden-csv",
		KnowledgeBaseID: "kb-forbidden",
		FileType:        "csv",
		FilePath:        "forbidden.csv",
	}
	files := &csvFileService{files: map[string]string{
		allowedDoc.FilePath:   "country,production\nThailand,999\nVietnam,888\n",
		forbiddenDoc.FilePath: "secret,val\nx,1\n",
	}}
	tool := NewDataAnalysisTool(
		nil,
		&mapKnowledgeService{docs: map[string]*types.Knowledge{
			allowedDoc.ID:   allowedDoc,
			forbiddenDoc.ID: forbiddenDoc,
		}},
		nil,
		files,
		newPlainDuckDB(t),
		"test-tool-scope-guard",
	).WithAgriStatsEngine(agriEng).WithSearchTargets(types.SearchTargets{
		{KnowledgeBaseID: "kb-allowed", Type: types.SearchTargetTypeKnowledgeBase},
	})
	t.Cleanup(func() { tool.Cleanup(ctx) })

	// 1. Unauthorized knowledge_id MUST be rejected even when Query matches canonical agristats!
	unauthArgs, _ := json.Marshal(DataAnalysisInput{
		Query:       "2022年东盟各国甘蔗产量排名",
		KnowledgeID: forbiddenDoc.ID,
		SQL:         `SELECT COUNT(*) AS n FROM dataset`,
	})
	unauthRes, err := tool.Execute(ctx, unauthArgs)
	if err == nil || (unauthRes != nil && unauthRes.Success) {
		t.Fatalf("expected scope rejection for unauthorized knowledge_id, got res=%+v err=%v", unauthRes, err)
	}

	// 2. Authorized explicit knowledge_id + SQL MUST query the uploaded CSV instead of being hijacked by agristats!
	explicitArgs, _ := json.Marshal(DataAnalysisInput{
		Query:       "2022年东盟各国甘蔗产量排名",
		KnowledgeID: allowedDoc.ID,
		SQL:         `SELECT COUNT(*) AS n FROM dataset`,
	})
	expRes, err := tool.Execute(ctx, explicitArgs)
	if err != nil || expRes == nil || !expRes.Success {
		t.Fatalf("authorized explicit CSV query failed: res=%+v err=%v", expRes, err)
	}
	if expRes.Data["display_type"] != ToolDataAnalysis {
		t.Fatalf("explicit CSV query was hijacked by %v, want %s", expRes.Data["display_type"], ToolDataAnalysis)
	}
	if !strings.Contains(expRes.Output, `"n":"2"`) {
		t.Fatalf("expected 2 rows from allowed.csv, got: %s", expRes.Output)
	}
}
