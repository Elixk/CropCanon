package chatpipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/stretchr/testify/require"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

func newTestAgriStatsEngineForPipeline(t *testing.T) *agristats.Engine {
	t.Helper()
	reg := agristats.NewRegistry()
	require.NoError(t, reg.RegisterTable(agristats.TableSpec{
		Name:         "china_prov_prod",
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
	}))
	require.NoError(t, reg.RegisterTable(agristats.TableSpec{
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
	}))
	require.NoError(t, reg.RegisterJoinEdge(agristats.JoinEdge{
		LeftTable:  "china_prov_prod",
		RightTable: "china_prov_area",
		JoinType:   "INNER",
		Keys: []agristats.JoinKeyPair{
			{LeftColumn: "crop", RightColumn: "crop"},
			{LeftColumn: "province", RightColumn: "province"},
			{LeftColumn: "year", RightColumn: "year"},
		},
	}))

	eng, err := agristats.NewEngine(reg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

func TestPluginDataAnalysisPrioritizesAgriStatsAndShortCircuitsStream(t *testing.T) {
	ctx := context.Background()
	eng := newTestAgriStatsEngineForPipeline(t)

	em := NewEventManager()
	// Nil modelService proves neither DataAnalysis nor ChatCompletionStream calls any LLM.
	pluginDA := NewPluginDataAnalysis(em, nil, nil, nil, nil, nil, nil, nil, nil).WithAgriStatsEngine(eng)
	pluginStream := NewPluginChatCompletionStream(em, nil)
	pluginSync := NewPluginChatCompletion(em, nil)

	bus := &recordingEventBus{}
	turn := &types.ChatManage{}
	turn.SessionID = "sess-agristats"
	turn.Query = "2023年中国广西、云南、广东甘蔗单产（吨/公顷）排名"
	turn.EventBus = bus

	continued := false
	pluginErr := pluginDA.OnEvent(ctx, types.DATA_ANALYSIS, turn, func() *PluginError {
		continued = true
		return nil
	})
	require.Nil(t, pluginErr)
	require.True(t, continued)

	agriRes, ok := turn.AgriStatsResult.(*agristats.AgriStatsResult)
	require.True(t, ok)
	require.NotNil(t, agriRes)
	require.True(t, agriRes.Matched)
	require.Equal(t, agristats.ScopeChinaProvince, agriRes.Scope)
	require.Equal(t, 3, agriRes.RowCount)
	require.Len(t, agriRes.TablesUsed, 2)
	require.Contains(t, agriRes.SQL, `INNER JOIN "china_prov_area"`)
	require.NotNil(t, agriRes.ChartSpec)
	require.Equal(t, "ranked_bar", agriRes.ChartSpec.ChartType)

	// Verify MergeResult carries deterministic result with serialized JSON payload.
	require.Len(t, turn.MergeResult, 1)
	require.Equal(t, types.MatchTypeDataAnalysis, turn.MergeResult[0].MatchType)
	require.Contains(t, turn.MergeResult[0].Content, "96")
	require.NotEmpty(t, turn.MergeResult[0].Metadata["agristats_json"])
	var decoded agristats.AgriStatsResult
	require.NoError(t, json.Unmarshal([]byte(turn.MergeResult[0].Metadata["agristats_json"]), &decoded))
	require.Equal(t, 3, decoded.RowCount)

	// Verify EventAgriStats was emitted before completion.
	require.Len(t, bus.events, 1)
	require.Equal(t, types.EventType(event.EventAgriStats), bus.events[0].Type)

	// Verify PluginChatCompletionStream short-circuits directly without calling LLM.
	streamErr := pluginStream.OnEvent(ctx, types.CHAT_COMPLETION_STREAM, turn, func() *PluginError { return nil })
	require.Nil(t, streamErr)
	require.Len(t, bus.events, 2)
	require.Equal(t, types.EventType(event.EventAgentFinalAnswer), bus.events[1].Type)
	finalData, ok := bus.events[1].Data.(event.AgentFinalAnswerData)
	require.True(t, ok)
	require.True(t, finalData.Done)
	require.Contains(t, finalData.Content, "广西")
	require.Contains(t, finalData.Content, "96")

	// Verify non-streaming PluginChatCompletion also short-circuits cleanly.
	syncErr := pluginSync.OnEvent(ctx, types.CHAT_COMPLETION, turn, func() *PluginError { return nil })
	require.Nil(t, syncErr)
	require.NotNil(t, turn.ChatResponse)
	require.Contains(t, turn.ChatResponse.Content, "广西")
}

func TestPluginDataAnalysisLosslessFallbackForUnregisteredTempCSV(t *testing.T) {
	ctx := context.Background()
	eng := newTestAgriStatsEngineForPipeline(t)

	backendID := "workspace-lab-storage"
	workspaceFiles := filesvc.NewLocalFileService(t.TempDir(), "")
	path, err := workspaceFiles.SaveBytes(ctx, []byte("plot,brix\nA,21.5\nB,22.5\nC,23.5\n"), 7, "exp_trial.csv", false)
	require.NoError(t, err)

	knowledge := &types.Knowledge{
		ID:              "3f1c2a8e-0000-4000-8000-000000000099",
		KnowledgeBaseID: "kb-lab",
		TenantID:        7,
		Title:           "exp_trial.csv",
		FileName:        "exp_trial.csv",
		FileType:        "csv",
		FilePath:        "storage://" + backendID + "/" + path,
	}
	resolver := &analysisStorageResolver{
		service: filesvc.NewBackendScopedFileService(backendID, workspaceFiles),
	}

	db, err := sql.Open("duckdb", "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	model := &scriptedChat{replies: []string{
		`{"needs_analysis": true, "sql": "SELECT COUNT(*) AS plots, AVG(CAST(brix AS DOUBLE)) AS avg_brix FROM dataset"}`,
	}}

	em := NewEventManager()
	plugin := NewPluginDataAnalysis(
		em,
		&stubModelService{model: model},
		&analysisStorageKBService{kb: &types.KnowledgeBase{ID: knowledge.KnowledgeBaseID, TenantID: 7}},
		&analysisStorageKnowledgeService{knowledge: knowledge},
		filesvc.NewLocalFileService(t.TempDir(), ""),
		nil,
		nil,
		db,
		resolver,
	).WithAgriStatsEngine(eng)

	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
		ID:                      7,
		DefaultStorageBackendID: &backendID,
	})

	bus := &recordingEventBus{}
	turn := &types.ChatManage{}
	turn.SessionID = "fallback-csv-test"
	turn.Query = "分析上传的 exp_trial.csv 的试验小区数与平均糖度"
	turn.EventBus = bus
	turn.MergeResult = []*types.SearchResult{
		{KnowledgeID: knowledge.ID, KnowledgeFilename: knowledge.FileName},
	}

	pluginErr := plugin.OnEvent(ctx, types.DATA_ANALYSIS, turn, func() *PluginError { return nil })
	require.Nil(t, pluginErr)
	require.Nil(t, turn.AgriStatsResult)
	require.Empty(t, bus.events, "fallback path must not emit agristats event")
	require.Len(t, turn.MergeResult, 2)
	require.Equal(t, types.MatchTypeDataAnalysis, turn.MergeResult[1].MatchType)
	require.Contains(t, turn.MergeResult[1].Content, `"plots":"3"`)
	require.Contains(t, turn.MergeResult[1].Content, `"avg_brix":"22.5"`)
}
