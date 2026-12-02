package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCropCanonCompletionSelectsStatisticsWithoutTextVerification(t *testing.T) {
	e := newTestEngine(t, &mockChat{})
	e.config.CropCanon = &types.ChatManage{}
	var payloads []event.AgriStatsData
	e.eventBus.On(event.EventAgriStats, func(_ context.Context, evt event.Event) error {
		payloads = append(payloads, evt.Data.(event.AgriStatsData))
		return nil
	})
	stats := types.ToolCall{Name: agenttools.ToolDataAnalysis, Result: &types.ToolResult{Success: true, Data: map[string]interface{}{"agristats": map[string]interface{}{"matched": true, "summary_markdown": "computed"}}}}
	state := &types.AgentState{FinalAnswer: "computed", RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{stats}}}}
	e.emitCompletionEvent(context.Background(), state, "s", "m", time.Now())
	require.Len(t, payloads, 1)
	require.False(t, payloads[0].Clear)
	require.NotNil(t, payloads[0].Result)
	state.RoundSteps = append(state.RoundSteps, types.AgentStep{UserMessagesBefore: []string{"new question"}})
	e.emitCompletionEvent(context.Background(), state, "s", "m", time.Now())
	require.True(t, payloads[1].Clear)
	require.Nil(t, payloads[1].Result)
}

func TestAnswerPolicySuppressesDraftAndGatesFinalSynthesis(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "unverified 999 tonnes", FinishReason: "stop", Done: true},
	}}}}
	e := newTestEngine(t, model)
	e.toolRegistry = agenttools.NewToolRegistry()
	var published []string
	var complete event.AgentCompleteData
	e.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		published = append(published, evt.Data.(event.AgentFinalAnswerData).Content)
		return nil
	})
	e.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		complete = evt.Data.(event.AgentCompleteData)
		return nil
	})
	e.SetAnswerPolicy(func(_ context.Context, state *types.AgentState, _ func(context.Context, []chat.Message) error) error {
		state.FinalAnswer = "Insufficient evidence."
		return nil
	})
	state, err := e.Execute(context.Background(), "s", "m", "What is the yield?", nil)
	require.NoError(t, err)
	require.Equal(t, 1, model.callCount, "gate rejection must not call the synthesis model")
	require.Equal(t, []string{"Insufficient evidence."}, published)
	require.Equal(t, state.FinalAnswer, complete.FinalAnswer)
	for _, step := range state.RoundSteps {
		require.Empty(t, step.Thought, "draft must not replay from history")
	}
}

func TestProtectedSnapshotRetainsPrivateReasoningButNotHistory(t *testing.T) {
	e := newTestEngine(t, &mockChat{})
	e.SetAnswerPolicy(func(context.Context, *types.AgentState, func(context.Context, []chat.Message) error) error {
		return nil
	})
	steps := e.policySteps([]types.AgentStep{{Thought: "unverified draft", ReasoningContent: "provider private reasoning", ReasoningSignature: "signature", Progress: "candidate"}})
	require.Equal(t, "provider private reasoning", steps[0].ReasoningContent)
	public := agenttools.SanitizeAgentStepsForStorage(steps)
	require.Empty(t, public[0].Thought)
	require.Empty(t, public[0].ReasoningContent)
	require.Empty(t, public[0].ReasoningSignature)
	require.Empty(t, public[0].Progress)
	require.Equal(t, "provider private reasoning", steps[0].ReasoningContent, "sanitizing history must not corrupt the private provider transcript")
	_, err := encodeRunSnapshot(&RunSnapshot{Query: strings.Repeat("x", maxRunSnapshotBytes)})
	require.ErrorContains(t, err, "exceeds 4 MiB")
	_, err = DecodeRunSnapshot([]byte(strings.Repeat("x", maxRunSnapshotBytes+1)))
	require.ErrorContains(t, err, "exceeds 4 MiB")
}

func TestAnswerPolicySuppressesUnverifiedPublicEvents(t *testing.T) {
	e := newTestEngine(t, &mockChat{})
	e.SetAnswerPolicy(func(context.Context, *types.AgentState, func(context.Context, []chat.Message) error) error {
		return nil
	})
	for _, kind := range []event.EventType{event.EventAgentThought, event.EventAgentProgress, event.EventAgentFinalAnswer, event.EventAgentReferences} {
		called := false
		e.eventBus.On(kind, func(context.Context, event.Event) error { called = true; return nil })
		require.NoError(t, e.emitEvent(context.Background(), event.Event{Type: kind}))
		require.False(t, called, "event %s must wait for verification", kind)
	}
}

func TestAnswerPolicyBuffersSynthesisUntilPostVerification(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		{chunks: []types.StreamResponse{{ResponseType: types.ResponseTypeAnswer, Content: "planning draft", FinishReason: "stop", Done: true}}},
		{chunks: []types.StreamResponse{{ResponseType: types.ResponseTypeAnswer, Content: "unsafe final draft", FinishReason: "stop", Done: true}}},
	}}
	e := newTestEngine(t, model)
	e.toolRegistry = agenttools.NewToolRegistry()
	var published []string
	e.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		published = append(published, evt.Data.(event.AgentFinalAnswerData).Content)
		return nil
	})
	e.SetAnswerPolicy(func(ctx context.Context, state *types.AgentState, synth func(context.Context, []chat.Message) error) error {
		require.Empty(t, published)
		err := synth(ctx, []chat.Message{{Role: "user", Content: "verified evidence"}})
		require.NoError(t, err)
		require.Equal(t, "unsafe final draft", state.FinalAnswer)
		require.Empty(t, published, "post verifier must run before any candidate is published")
		state.FinalAnswer = "Rejected unsupported value."
		return nil
	})
	_, err := e.Execute(context.Background(), "s", "m", "question", nil)
	require.NoError(t, err)
	require.Equal(t, "none", model.opts[1].ToolChoice)
	require.Equal(t, []string{"Rejected unsupported value."}, published)
}

func TestAnswerPolicyFailureClearsStateAndDoesNotPublishDraft(t *testing.T) {
	e := newTestEngine(t, &mockChat{})
	called := false
	e.SetAnswerPolicy(func(context.Context, *types.AgentState, func(context.Context, []chat.Message) error) error {
		called = true
		return nil
	})
	state := &types.AgentState{FinalAnswer: "draft", KnowledgeRefs: []*types.SearchResult{{ID: "c"}}, RoundSteps: []types.AgentStep{{Thought: "draft"}}}
	err := e.finishWithPolicy(context.Background(), state, "q", "s", errors.New("stream interrupted"))
	require.Error(t, err)
	require.False(t, called)
	require.Empty(t, state.FinalAnswer)
	require.Empty(t, state.KnowledgeRefs)
	require.Empty(t, state.RoundSteps[0].Thought)
}
