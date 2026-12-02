package session

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// capturingStreamManager records every appended event so a handler's output
// can be asserted without a real stream backend. Embedding the interface keeps
// everything else nil-panicky so an un-stubbed call fails loudly.
type capturingStreamManager struct {
	interfaces.StreamManager
	events []interfaces.StreamEvent
}

func (s *capturingStreamManager) AppendEvent(
	_ context.Context, _, _ string, evt interfaces.StreamEvent,
) error {
	s.events = append(s.events, evt)
	return nil
}

// A failed tool execution is still a tool result: the SSE event must keep
// response_type=tool_result with success=false in its metadata, because
// response_type=error is reserved for internal agent failures (handleError).
func TestAgentStreamHandlerToolResultFailureKeepsToolResultType(t *testing.T) {
	streams := &capturingStreamManager{}
	h := NewAgentStreamHandler(
		context.Background(), "sess-1", "msg-1", "req-1", 1, time.Now(),
		&types.Message{}, streams, nil, nil, nil, nil,
	)

	err := h.handleToolResult(context.Background(), event.Event{
		ID: "evt-1", Type: event.EventAgentToolResult,
		Data: event.AgentToolResultData{
			ToolName:   "shell_exec",
			ToolCallID: "call-1",
			Success:    false,
			Error:      "exit status 1",
		},
	})
	require.NoError(t, err)
	require.Len(t, streams.events, 1)

	evt := streams.events[0]
	require.Equal(t, types.ResponseTypeToolResult, evt.Type)
	require.Equal(t, false, evt.Data["success"])
	require.Equal(t, "exit status 1", evt.Data["error"])
	require.Equal(t, "call-1", evt.Data["tool_call_id"])
}

// Internal error events keep response_type=error with done=true, so clients
// can still distinguish a crashed run from a failed tool call.
func TestAgentStreamHandlerInternalErrorKeepsErrorType(t *testing.T) {
	streams := &capturingStreamManager{}
	h := NewAgentStreamHandler(
		context.Background(), "sess-1", "msg-1", "req-1", 1, time.Now(),
		&types.Message{}, streams, nil, nil, nil, nil,
	)

	err := h.handleError(context.Background(), event.Event{
		ID: "evt-err", Type: event.EventError,
		Data: event.ErrorData{Stage: "think", Error: "llm unavailable"},
	})
	require.NoError(t, err)
	require.Len(t, streams.events, 1)

	evt := streams.events[0]
	require.Equal(t, types.ResponseTypeError, evt.Type)
	require.True(t, evt.Done)
}

func TestAgentStreamHandlerForwardsOperationDataChange(t *testing.T) {
	streams := &capturingStreamManager{}
	h := NewAgentStreamHandler(
		context.Background(), "sess-1", "msg-1", "req-1", 1, time.Now(),
		&types.Message{}, streams, nil, nil, nil, nil,
	)
	marker := map[string]any{"operation": "agent.delete", "area": "agent"}
	err := h.handleToolResult(context.Background(), event.Event{
		Type: event.EventAgentToolResult,
		Data: event.AgentToolResultData{
			ToolName: "run_operation", Success: true, Data: map[string]any{"data_change": marker},
		},
	})
	require.NoError(t, err)
	require.Len(t, streams.events, 1)
	require.Equal(t, types.ResponseTypeToolResult, streams.events[0].Type)
	require.Equal(t, marker, streams.events[0].Data["data_change"])
}

func TestAgentStreamHandlerProgressIsSeparateFromReasoningAndFinalAnswer(t *testing.T) {
	streams := &capturingStreamManager{}
	bus := event.NewEventBus()
	h := NewAgentStreamHandler(
		context.Background(),
		"s",
		"m",
		"r",
		1,
		time.Now(),
		&types.Message{},
		streams,
		bus,
		nil,
		nil,
		nil,
	)
	h.Subscribe()
	require.NoError(
		t,
		bus.Emit(
			t.Context(),
			event.Event{
				ID:   "progress-1",
				Type: event.EventAgentProgress,
				Data: event.AgentProgressData{Content: "Two tasks finished; one awaits approval.", Iteration: 3},
			},
		),
	)
	require.Len(t, streams.events, 1)
	e := streams.events[0]
	require.Equal(t, types.ResponseTypeProgress, e.Type)
	require.Equal(t, "progress-1", e.Data["event_id"])
	require.Equal(t, 3, e.Data["iteration"])
	require.True(t, e.Done)
	require.Empty(t, h.finalAnswer)
	require.Empty(t, h.answerSegments)
	require.Empty(t, h.eventStartTimes)
}

func TestPageButtonKeepsTheAnswerBeforeIt(t *testing.T) {
	h := NewAgentStreamHandler(
		context.Background(), "s", "m", "r", 1, time.Now(), &types.Message{},
		&capturingStreamManager{}, nil, nil, nil, nil,
	)
	ctx := context.Background()
	answer := func(id, content string) {
		require.NoError(t, h.handleFinalAnswer(ctx, event.Event{
			ID: id, Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Content: content},
		}))
	}
	call := func(name string, args map[string]any) {
		require.NoError(t, h.handleToolCall(ctx, event.Event{
			ID: "call", Type: event.EventAgentToolCall,
			Data: event.AgentToolCallData{ToolCallID: "c-" + name, ToolName: name, Arguments: args},
		}))
	}

	answer("a1", "the report")
	call("open_page", nil)
	call("open_page", map[string]any{"page": "agents"})
	require.Equal(t, "the report", h.finalAnswer, "a page button follows the answer")

	call("view_page", map[string]any{"page": "settings"})
	require.Empty(t, h.finalAnswer, "viewing a page is more work, so the text was a preamble")

	answer("a2", "second report")
	require.NoError(t, h.handleProgress(ctx, event.Event{
		ID: "a2", Type: event.EventAgentProgress, Data: event.AgentProgressData{Content: "second report"},
	}))
	require.Empty(t, h.finalAnswer, "progress with the answer's id retracts it")
}

func TestProtocolAnswerReplacementOnlyResetsMatchingSegment(t *testing.T) {
	streams := &capturingStreamManager{}
	h := NewAgentStreamHandler(
		context.Background(),
		"s",
		"m",
		"r",
		1,
		time.Now(),
		&types.Message{},
		streams,
		nil,
		nil,
		nil,
		nil,
	)
	send := func(id, content string, replace bool) {
		require.NoError(
			t,
			h.handleFinalAnswer(context.Background(), event.Event{
				ID: id, Type: event.EventAgentFinalAnswer,
				Data: event.AgentFinalAnswerData{Content: content, Replace: replace},
			}),
		)
	}
	send("prior", "Earlier legitimate answer.", false)
	send("current", "refs\nprivate prefix", false)
	send("current", "", true)
	send("current", "## 进展\ncomplete report", false)
	require.Equal(t, "Earlier legitimate answer.", h.findAnswerSegment("prior").content)
	require.Equal(t, "## 进展\ncomplete report", h.findAnswerSegment("current").content)
	require.NotContains(t, h.finalAnswer, "private prefix")
	require.Equal(t, true, streams.events[2].Data["replace"])
	require.Equal(t, "current", streams.events[2].Data["event_id"])
}

func TestAgentStreamHandlerEmitsAgriStatsEvent(t *testing.T) {
	streams := &capturingStreamManager{}
	bus := event.NewEventBus()
	h := NewAgentStreamHandler(
		context.Background(), "sess-stats", "msg-stats", "req-stats", 1, time.Now(),
		&types.Message{}, streams, bus, nil, nil, nil,
	)
	h.Subscribe()

	payload := map[string]any{
		"matched":     true,
		"scope":       "china_province",
		"tables_used": []string{"china_prov_production", "china_prov_area"},
		"sql":         `SELECT province, yield FROM "china_prov_production"`,
	}
	require.NoError(t, bus.Emit(context.Background(), event.Event{
		ID:   "evt-agristats",
		Type: event.EventAgriStats,
		Data: event.AgriStatsData{Result: payload},
	}))
	require.Len(t, streams.events, 1)
	require.Equal(t, types.ResponseTypeAgriStats, streams.events[0].Type)
	require.Equal(t, false, streams.events[0].Done)
	require.Equal(t, payload, streams.events[0].Data["agristats"])
}

func TestAgentToolStatisticsStayIntermediateUntilFinalSelection(t *testing.T) {
	streams := &capturingStreamManager{}
	msg := &types.Message{}
	h := NewAgentStreamHandler(context.Background(), "s", "m", "r", 1, time.Now(), msg, streams, event.NewEventBus(), nil, nil, nil)
	err := h.handleToolResult(context.Background(), event.Event{ID: "tool-stats", Data: event.AgentToolResultData{
		ToolName: "data_analysis", Success: true, Data: map[string]interface{}{"agristats": map[string]interface{}{
			"matched": true, "summary_markdown": "deterministic result", "sql": "SELECT 1", "row_count": 1,
		}},
	}})
	require.NoError(t, err)
	require.Len(t, streams.events, 1)
	require.Equal(t, types.ResponseTypeToolResult, streams.events[0].Type)
	require.Empty(t, msg.AgriStats)
	require.NoError(t, h.handleAgriStats(context.Background(), event.Event{Data: event.AgriStatsData{Result: map[string]interface{}{"summary_markdown": "deterministic result"}}}))
	require.Contains(t, string(msg.AgriStats), "deterministic result")
	require.NoError(t, h.handleAgriStats(context.Background(), event.Event{Data: event.AgriStatsData{Clear: true}}))
	require.Equal(t, "null", string(msg.AgriStats), "nonzero JSON null must clear an already persisted suspended turn")
	require.Empty(t, msg.Verification)
}

func TestAgentStreamHandlerEmitsVerificationEventAndClearsReferencesOnAbstention(t *testing.T) {
	streams := &capturingStreamManager{}
	bus := event.NewEventBus()
	assistantMsg := &types.Message{
		KnowledgeReferences: types.References{
			{ID: "chunk-1", Content: "stale reference"},
		},
	}
	h := NewAgentStreamHandler(
		context.Background(), "sess-verify", "msg-verify", "req-verify", 1, time.Now(),
		assistantMsg, streams, bus, nil, nil, nil,
	)
	h.knowledgeRefs = []*types.SearchResult{{ID: "chunk-1", Content: "stale reference"}}
	h.Subscribe()

	// 1. Emit unsupported verification result (keeps references, appends SSE verification event)
	unsupportedPayload := map[string]any{
		"status":            "unsupported",
		"abstained":         false,
		"VerifiedCitations": []string{},
		"conflicts":         []map[string]any{{"type": "numeric_mismatch", "claim_value": "17.9%"}},
		"citations_cleared": false,
	}
	require.NoError(t, bus.Emit(context.Background(), event.Event{
		ID:   "evt-verify-1",
		Type: event.EventVerification,
		Data: event.VerificationData{
			Result:           unsupportedPayload,
			Abstained:        false,
			CitationsCleared: false,
		},
	}))
	require.Len(t, streams.events, 1)
	require.Equal(t, types.ResponseTypeVerification, streams.events[0].Type)
	require.Equal(t, false, streams.events[0].Done)
	require.Equal(t, unsupportedPayload, streams.events[0].Data["verification"])
	require.Len(t, h.knowledgeRefs, 1)

	// 2. Emit abstained verification result -> clears knowledgeRefs and assistantMessage.KnowledgeReferences
	abstainedPayload := map[string]any{
		"status":            "abstained",
		"abstained":         true,
		"citations_cleared": true,
	}
	require.NoError(t, bus.Emit(context.Background(), event.Event{
		ID:   "evt-verify-2",
		Type: event.EventVerification,
		Data: event.VerificationData{
			Result:           abstainedPayload,
			Abstained:        true,
			CitationsCleared: true,
		},
	}))
	require.Len(t, streams.events, 3)
	require.Equal(t, types.ResponseTypeReferences, streams.events[1].Type)
	require.Empty(t, streams.events[1].Data["references"])
	require.Equal(t, types.ResponseTypeVerification, streams.events[2].Type)
	require.Equal(t, abstainedPayload, streams.events[2].Data["verification"])
	require.Empty(t, h.knowledgeRefs)
	require.Empty(t, assistantMsg.KnowledgeReferences)
}

func TestCropCanonStreamPersistsResultsAndRejectsLateReferences(t *testing.T) {
	ctx := context.Background()
	streams := &capturingStreamManager{}
	msg := &types.Message{ID: "msg", SessionID: "session"}
	h := NewAgentStreamHandler(ctx, "session", "msg", "request", 1, time.Now(), msg, streams, nil, nil, nil, nil)
	require.NoError(t, h.handleAgriStats(ctx, event.Event{Data: event.AgriStatsData{Result: map[string]interface{}{"rows": [][]int{{1, 2}}}}}))
	require.JSONEq(t, `{"rows":[[1,2]]}`, string(msg.AgriStats))
	require.NoError(t, h.handleVerification(ctx, event.Event{Data: event.VerificationData{Result: map[string]interface{}{"status": "abstained", "citations_cleared": true}, Abstained: true, CitationsCleared: true}}))
	require.JSONEq(t, `{"status":"abstained","citations_cleared":true}`, string(msg.Verification))
	require.NoError(t, h.handleReferences(ctx, event.Event{Data: event.AgentReferencesData{References: []*types.SearchResult{{ID: "late"}}}}))
	require.Empty(t, msg.KnowledgeReferences)
	require.Empty(t, h.knowledgeRefs)
	require.Equal(t, "null", string(msg.AgriStats))
	require.NoError(t, h.handleAgriStats(ctx, event.Event{Data: event.AgriStatsData{Result: map[string]interface{}{"matched": true}}}))
	require.Equal(t, "null", string(msg.AgriStats))
	require.Len(t, streams.events, 3)
	require.Equal(t, types.ResponseTypeReferences, streams.events[1].Type)
	require.Empty(t, streams.events[1].Data["references"])
}
