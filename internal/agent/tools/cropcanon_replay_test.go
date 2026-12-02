package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCropCanonAskUserDoesNotCreateAnUnresumablePrompt(t *testing.T) {
	asker := &fakeAsker{}
	ctx := WithEvidenceCollection(askCtx(&ToolExecContext{Mode: types.RunModeAttended, EventBus: event.NewEventBus(), Snapshot: func() ([]byte, int, error) { return nil, 0, fmt.Errorf("snapshot budget exceeded") }}))
	r, err := NewAskUserTool(asker).Execute(ctx, json.RawMessage(formArgs))
	require.NoError(t, err)
	require.False(t, r.Success)
	require.Empty(t, asker.asked)
}

type oversizedEvidenceTool struct {
	mockTool
	calls int
}

func (t *oversizedEvidenceTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	t.calls++
	return &types.ToolResult{Success: true, Data: map[string]interface{}{"body": strings.Repeat("x", 1<<20)}}, nil
}
func TestRegistryBoundsStructuredCropCanonResults(t *testing.T) {
	r := NewToolRegistry()
	r.RegisterTool(&oversizedEvidenceTool{mockTool: mockTool{name: ToolDocOutline, parameters: json.RawMessage(`{"type":"object"}`)}})
	result, err := r.ExecuteTool(WithEvidenceCollection(context.Background()), ToolDocOutline, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "1 MiB")
	require.Nil(t, result.Data)
	proof := replayChunkEvidence(WithEvidenceCollection(context.Background()), &types.Knowledge{ID: "d", KnowledgeBaseID: "kb"}, []*types.Chunk{{ID: "c", Content: strings.Repeat("x", 2<<20)}})
	encoded, err := json.Marshal(proof)
	require.NoError(t, err)
	require.Less(t, len(encoded), 1024, "replay proofs must not duplicate monograph text")
}

func TestStructuredSizeCapDoesNotReportCommittedMutationAsFailure(t *testing.T) {
	for _, name := range []string{ToolWikiWritePage, "mcp_custom_write"} {
		t.Run(name, func(t *testing.T) {
			tool := &oversizedEvidenceTool{mockTool: mockTool{name: name, parameters: json.RawMessage(`{"type":"object"}`)}}
			r := NewToolRegistry()
			r.RegisterTool(tool)
			result, err := r.ExecuteTool(WithEvidenceCollection(context.Background()), name, json.RawMessage(`{}`))
			require.NoError(t, err)
			require.True(t, result.Success, result.Error)
			require.Equal(t, 1, tool.calls)
			require.NotEmpty(t, result.Data)
		})
	}
}

func TestCropCanonConfirmedWriteStopsBeforeApprovalOnSnapshotFailure(t *testing.T) {
	inner := &countingTool{BaseTool: NewBaseTool(ToolWikiWritePage, "write", json.RawMessage(`{}`))}
	gate := &fakeApprover{decision: approval.Decision{Approved: true}}
	ctx := WithEvidenceCollection(askCtx(&ToolExecContext{Mode: types.RunModeAttended, EventBus: event.NewEventBus(), Snapshot: func() ([]byte, int, error) { return nil, 0, fmt.Errorf("snapshot budget exceeded") }}))
	r, err := NewConfirmedTool(inner, operations.RiskWrite, operations.Access{Level: types.AssistantAccessConfirm}, gate).Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, r.Success)
	require.Contains(t, r.Error, "Cannot persist")
	require.Empty(t, gate.requests)
	require.Empty(t, inner.calls)
}

func TestEmptySearchIsExplicitlySafeToReplay(t *testing.T) {
	r := (&SearchKnowledgeTool{}).formatOutput(WithEvidenceCollection(context.Background()), nil, []string{"kb"}, "absent", "hybrid")
	require.True(t, r.Success)
	require.True(t, r.NoSourceContent)
	require.Empty(t, r.Evidence)
	data, err := json.Marshal(r)
	require.NoError(t, err)
	var copy types.ToolResult
	require.NoError(t, json.Unmarshal(data, &copy))
	require.True(t, copy.NoSourceContent)
}

func TestDocumentReplayProofRechecksScopeAndRevision(t *testing.T) {
	k := &types.Knowledge{ID: "d", TenantID: 1, KnowledgeBaseID: "kb", Title: "original"}
	ks := &readDocKnowledgeService{docs: map[string]*types.Knowledge{"d": k}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	ctx := WithEvidenceCollection(context.Background())
	proof := documentProofs(ctx, []*types.Knowledge{k})[0]
	require.NoError(t, ValidateDocumentProof(ctx, targets, proof, ks))
	require.Error(t, ValidateDocumentProof(ctx, nil, proof, ks))
	k.Title = "edited"
	require.Error(t, ValidateDocumentProof(ctx, targets, proof, ks))
}

func TestPageAndOutlineRejectChunkOnlyQuarantine(t *testing.T) {
	k := &types.Knowledge{ID: "d", TenantID: 1, KnowledgeBaseID: "kb"}
	ks := &readDocKnowledgeService{docs: map[string]*types.Knowledge{"d": k}}
	cs := &visionTestChunkService{repo: &readDocChunkRepo{ordered: []*types.Chunk{{ID: "c", KnowledgeID: "d", KnowledgeBaseID: "kb", TenantID: 1, IsEnabled: true, TagID: types.DefaultParseRiskTagID, ChunkType: types.ChunkTypeText, Content: "private risk", SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 1}}}}}}
	targets := types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1, Type: types.SearchTargetTypeKnowledgeBase}}
	for _, tool := range []types.Tool{NewDocOutlineTool(ks, cs, targets), NewReadVisionPageTool(ks, cs, targets)} {
		result, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"d","page":1}`))
		require.Error(t, err)
		require.False(t, result.Success)
		require.NotContains(t, result.Output, "private risk")
	}
	require.Error(t, checkDocumentScanBudget([]*types.Chunk{{Content: strings.Repeat("a", (8<<20)+1)}}))
}

func TestFinalStatisticsInvalidateOnClarificationAndUploadedTable(t *testing.T) {
	stats := types.ToolCall{Name: ToolDataAnalysis, Result: &types.ToolResult{Success: true, Data: map[string]interface{}{"agristats": map[string]interface{}{"matched": true, "summary_markdown": "one"}}}}
	ask := types.ToolCall{Name: ToolAskUser, Result: &types.ToolResult{Success: true, Data: map[string]interface{}{"answered": true}}}
	require.NotNil(t, LatestAgriStatsToolResult([]types.AgentStep{{ToolCalls: []types.ToolCall{stats}}}, false))
	require.Nil(t, LatestAgriStatsToolResult([]types.AgentStep{{ToolCalls: []types.ToolCall{stats, ask}}}, false))
	require.NotNil(t, LatestAgriStatsToolResult([]types.AgentStep{{ToolCalls: []types.ToolCall{stats, ask, stats}}}, false))
	require.Nil(t, LatestAgriStatsToolResult([]types.AgentStep{{ToolCalls: []types.ToolCall{stats}}, {UserMessagesBefore: []string{"correction"}}}, false))
	require.Nil(t, LatestAgriStatsToolResult([]types.AgentStep{{ToolCalls: []types.ToolCall{stats}}}, true))
}
