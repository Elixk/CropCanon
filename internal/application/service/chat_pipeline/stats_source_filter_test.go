package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestConflictedStatsFallback(t *testing.T) {
	const title = "2010-2022年甘蔗总产量、收获面积与单产"
	bad := &types.SearchResult{KnowledgeTitle: title}
	other := &types.SearchResult{KnowledgeFilename: "2023年甘蔗总产量、收获面积与单产.docx"}
	original := []*types.SearchResult{bad, other, {KnowledgeFilename: title + ".docx"}}
	cm := &types.ChatManage{}
	cm.MergeResult, cm.RerankResult, cm.SearchResult = original[:1], original, original
	filterConflictedStats(cm)
	if len(cm.MergeResult) != 0 || len(cm.RerankResult) != 1 || len(cm.SearchResult) != 1 || cm.RerankResult[0] != other || cm.SearchResult[0] != other || original[0] != bad {
		t.Fatal("conflicted fallback or independent source lost")
	}
}

func TestConflictedStatsRenderedEvidence(t *testing.T) {
	bad := &types.SearchResult{ID: "bad", KnowledgeID: "mixed", KnowledgeFilename: "2010-2022年甘蔗总产量、收获面积与单产.docx", Content: "UNSAFE_ROW"}
	good := &types.SearchResult{ID: "good", KnowledgeID: "independent", KnowledgeTitle: "独立统计资料", Content: "INDEPENDENT_ROW"}
	cm := &types.ChatManage{}
	cm.Query = "甘蔗收获面积"
	cm.SummaryConfig.ContextTemplate = "{{query}} {{contexts}}"
	cm.MergeResult = []*types.SearchResult{bad, good}
	cm.SearchResult = []*types.SearchResult{bad}
	require.Len(t, bindEvidenceRegistry(cm).CurrentTurnEntries(), 1)
	// Exercise direct rendering with a fresh result set, without relying on the registry.
	cm.MergeResult = []*types.SearchResult{bad, good}
	require.Nil(t, (&PluginIntoChatMessage{}).OnEvent(context.Background(), types.INTO_CHAT_MESSAGE, cm, func() *PluginError { return nil }))
	require.Contains(t, cm.UserContent, "INDEPENDENT_ROW")
	require.NotContains(t, cm.UserContent, "UNSAFE_ROW")
	require.NotContains(t, cm.RenderedContexts, "UNSAFE_ROW")
}

func TestConflictedStatsShortCircuit(t *testing.T) {
	reg := agristats.NewRegistry()
	require.NoError(t, reg.RegisterTable(agristats.TableSpec{
		Name: "fao_global_sugarcane", Scope: agristats.ScopeGlobalCountry,
		YearMin: 2010, YearMax: 2023, DefaultCrops: []string{"sugarcane"},
		InlineCSV:  "country,year,crop,production\n巴西,2022,sugarcane,1234567\n",
		Dimensions: agristats.DimensionColumns{Country: "country", Year: "year", Crop: "crop"},
		Metrics:    map[agristats.MetricKind]agristats.MetricColumn{agristats.MetricProduction: {Column: "production", Unit: agristats.Unit10kTon}},
	}))
	engine, err := agristats.NewEngine(reg)
	require.NoError(t, err)
	defer engine.Close()
	em := NewEventManager()
	ctx := context.Background()
	cm := &types.ChatManage{}
	cm.Query = "2022年巴西甘蔗产量是多少？"
	bus := &recordingEventBus{}
	cm.EventBus = bus
	next := func() *PluginError { return nil }
	analysis := NewPluginDataAnalysis(em, nil, nil, nil, nil, nil, nil, nil, nil).WithAgriStatsEngine(engine)
	require.Nil(t, analysis.OnEvent(ctx, types.AGRI_STATS, cm, next))
	require.IsType(t, &agristats.AgriStatsResult{}, cm.AgriStatsResult)
	res := cm.AgriStatsResult.(*agristats.AgriStatsResult)
	require.True(t, res.SourceConflict)
	require.Empty(t, res.Rows)
	require.Contains(t, res.SummaryMarkdown, "待复核")
	require.NotContains(t, res.SummaryMarkdown, "1234567")
	require.Nil(t, NewPluginChatCompletionStream(em, nil).OnEvent(ctx, types.CHAT_COMPLETION_STREAM, cm, next))
	require.Len(t, bus.events, 2)
	require.Equal(t, res.SummaryMarkdown, bus.events[1].Data.(event.AgentFinalAnswerData).Content)
	require.Nil(t, NewPluginChatCompletion(em, nil).OnEvent(ctx, types.CHAT_COMPLETION, cm, next))
	require.Equal(t, res.SummaryMarkdown, cm.ChatResponse.Content)
}
