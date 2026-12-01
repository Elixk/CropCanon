package types

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCropCanonBuiltinAgentsInitializedAndValidated(t *testing.T) {
	ids := GetCropCanonBuiltinAgentIDs()
	require.Equal(t, []string{
		BuiltinCropCanonResearchQAID,
		BuiltinCropCanonAgriStatsID,
		BuiltinCropCanonParseRiskAuditID,
	}, ids)

	agents := GetCropCanonBuiltinAgents(42)
	require.Len(t, agents, 3)

	byID := make(map[string]*CustomAgent, len(agents))
	for _, agent := range agents {
		require.NotNil(t, agent)
		require.True(t, agent.IsBuiltin)
		require.Equal(t, uint64(42), agent.TenantID)
		require.True(t, IsBuiltinAgentID(agent.ID))
		require.Contains(t, GetBuiltinAgentIDs(), agent.ID)
		require.NoError(t, agent.Validate())
		require.NotNil(t, agent.Config.CitationEnabled)
		require.True(t, *agent.Config.CitationEnabled)
		require.False(t, agent.Config.WebSearchEnabled, "agronomy built-in agents default to curated KB evidence")
		byID[agent.ID] = agent
	}

	// Verify zh-CN localization resolves cleanly.
	zhCtx := context.WithValue(context.Background(), LanguageContextKey, "zh-CN")
	require.Equal(t, "农学科研问答", GetBuiltinAgentWithContext(zhCtx, BuiltinCropCanonResearchQAID, 42).Name)
	require.Equal(t, "农业统计分析", GetBuiltinAgentWithContext(zhCtx, BuiltinCropCanonAgriStatsID, 42).Name)
	require.Equal(t, "ParseRisk 审计复核", GetBuiltinAgentWithContext(zhCtx, BuiltinCropCanonParseRiskAuditID, 42).Name)

	// Verify distinct role-scoped retrieval & tool permissions across the 3 agents.
	qa := byID[BuiltinCropCanonResearchQAID]
	stats := byID[BuiltinCropCanonAgriStatsID]
	audit := byID[BuiltinCropCanonParseRiskAuditID]

	// 1. Agronomy Research QA: routes through verified quick-answer RAG pipeline, no SQL or sandbox exec.
	require.Equal(t, AgentModeQuickAnswer, qa.Config.AgentMode)
	require.False(t, qa.IsAgentMode())
	require.True(t, qa.Config.EnableQueryExpansion)
	require.Contains(t, qa.Config.AllowedTools, "search_knowledge")
	require.Contains(t, qa.Config.AllowedTools, "query_knowledge_graph")
	require.NotContains(t, qa.Config.AllowedTools, "data_analysis")
	require.NotContains(t, qa.Config.AllowedTools, "wiki_flag_issue")
	require.NotContains(t, qa.Config.AllowedTools, "shell_exec")

	// 2. Agricultural Statistics Analyst: structured CSV/Excel SQL tools, no graph or wiki issue edits.
	require.Equal(t, "data-analysis", stats.Config.AgentType)
	require.Equal(t, []string{"csv", "xlsx"}, stats.Config.SupportedFileTypes)
	require.Contains(t, stats.Config.AllowedTools, "data_schema")
	require.Contains(t, stats.Config.AllowedTools, "data_analysis")
	require.NotContains(t, stats.Config.AllowedTools, "wiki_flag_issue")
	require.NotContains(t, stats.Config.AllowedTools, "shell_exec")

	// 3. ParseRisk Audit Reviewer: document inspection & issue flagging, broader recall thresholds, no SQL or wiki delete.
	require.Contains(t, audit.Config.AllowedTools, "read_document")
	require.Contains(t, audit.Config.AllowedTools, "wiki_flag_issue")
	require.Contains(t, audit.Config.AllowedTools, "wiki_read_issue")
	require.NotContains(t, audit.Config.AllowedTools, "data_analysis")
	require.NotContains(t, audit.Config.AllowedTools, "wiki_delete_page")
	require.NotContains(t, audit.Config.AllowedTools, "shell_exec")
	require.Less(t, audit.Config.RerankThreshold, qa.Config.RerankThreshold)

	// Ensure tool scopes are genuinely distinct across all 3 roles.
	require.False(t, slices.Equal(qa.Config.AllowedTools, stats.Config.AllowedTools))
	require.False(t, slices.Equal(qa.Config.AllowedTools, audit.Config.AllowedTools))
	require.False(t, slices.Equal(stats.Config.AllowedTools, audit.Config.AllowedTools))

	// Returned agents must deep-copy AllowedTools so caller mutation does not poison registry.
	qa.Config.AllowedTools[0] = "mutated"
	freshQA := GetBuiltinAgent(BuiltinCropCanonResearchQAID, 42)
	require.NotEqual(t, "mutated", freshQA.Config.AllowedTools[0])
}

func TestCustomAgentValidateRejectsInvalidConfig(t *testing.T) {
	badMode := GetBuiltinAgent(BuiltinCropCanonResearchQAID, 1)
	badMode.Config.AgentMode = "invalid-mode"
	require.Error(t, badMode.Validate())

	badDupTool := GetBuiltinAgent(BuiltinCropCanonAgriStatsID, 1)
	badDupTool.Config.AllowedTools = []string{"data_analysis", "data_analysis"}
	require.Error(t, badDupTool.Validate())

	badTemp := GetBuiltinAgent(BuiltinCropCanonParseRiskAuditID, 1)
	badTemp.Config.Temperature = 3.5
	require.Error(t, badTemp.Validate())
}
