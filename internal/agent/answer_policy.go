package agent

import (
	"context"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// SetAnswerPolicy installs a request-local publication boundary. Planning
// remains tool-capable; only the policy may authorize a tool-free synthesis.
// The policy must replace state.FinalAnswer and citations before returning.
func (e *AgentEngine) SetAnswerPolicy(policy func(context.Context, *types.AgentState, func(context.Context, []chat.Message) error) error) {
	e.answerPolicy = policy
}

// All engine events pass this boundary. Unverified candidate text is neither
// streamed nor persisted as the final answer by the downstream handler.
func (e *AgentEngine) emitEvent(ctx context.Context, evt event.Event) error {
	if e.answerPolicy != nil && (evt.Type == event.EventAgentFinalAnswer || evt.Type == event.EventAgentReferences || evt.Type == event.EventAgentProgress || evt.Type == event.EventAgentThought) {
		return nil
	}
	return e.eventBus.Emit(ctx, evt)
}

func (e *AgentEngine) policySteps(steps []types.AgentStep) []types.AgentStep {
	copySteps := append([]types.AgentStep(nil), steps...)
	if e.answerPolicy != nil {
		for i := range copySteps {
			copySteps[i].VerificationProtected = true
			copySteps[i].Thought = ""
			copySteps[i].Progress, copySteps[i].ProgressEventID = "", ""
		}
	}
	return copySteps
}

func (e *AgentEngine) finishWithPolicy(ctx context.Context, state *types.AgentState, query, sessionID string, runErr error) error {
	if e.answerPolicy == nil {
		return runErr
	}
	state.RoundSteps = e.policySteps(state.RoundSteps)
	if state.SuspendedStep != nil {
		state.SuspendedStep.Thought = ""
		state.SuspendedStep.Progress, state.SuspendedStep.ProgressEventID = "", ""
	}
	state.FinalAnswer, state.KnowledgeRefs = "", nil
	if runErr != nil || state.Suspended != nil || ctx.Err() != nil {
		return runErr
	}
	policyCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	state.AnswerInstructions = []string{query}
	e.progress.mu.Lock()
	for _, step := range state.RoundSteps {
		for _, id := range step.UserMessagesBefore {
			if text := e.progress.userMessages[id]; text != "" {
				state.AnswerInstructions = append(state.AnswerInstructions, text)
			}
		}
		for _, call := range step.ToolCalls {
			if call.Name == agenttools.ToolAskUser && call.Result != nil && call.Result.Success && call.Result.Data["answered"] == true {
				state.AnswerInstructions = append(state.AnswerInstructions, call.Result.Output)
			}
		}
	}
	for _, id := range state.PendingSteerMessages {
		if text := e.progress.userMessages[id]; text != "" {
			state.AnswerInstructions = append(state.AnswerInstructions, text)
		}
	}
	e.progress.mu.Unlock()
	err := e.answerPolicy(policyCtx, state, func(ctx context.Context, messages []chat.Message) error {
		// Keep the configured answer style/persona, without importing the
		// speculative planning transcript or historical evidence. The source
		// constraints remain explicit in the same system message.
		if e.systemPromptTemplate != "" && len(messages) > 0 && messages[0].Role == "system" {
			messages = append([]chat.Message(nil), messages...)
			messages[0].Content = e.systemPromptTemplate + "\n\nMandatory evidence constraints for this answer:\n" + messages[0].Content
		}
		e.policySynthesis = true
		defer func() { e.policySynthesis = false }()
		return e.streamFinalAnswerToEventBus(ctx, query, state, sessionID, messages)
	})
	if err != nil || policyCtx.Err() != nil {
		state.FinalAnswer, state.KnowledgeRefs = "", nil
		if err != nil {
			return err
		}
		return policyCtx.Err()
	}
	state.IsComplete = true
	e.policyPublished = true
	if err := e.eventBus.Emit(ctx, event.Event{
		ID: generateEventID("references"), Type: event.EventAgentReferences, SessionID: sessionID,
		Data: event.AgentReferencesData{References: state.KnowledgeRefs, Iteration: state.CurrentRound},
	}); err != nil {
		return err
	}
	return e.eventBus.Emit(ctx, event.Event{
		ID: generateEventID("answer"), Type: event.EventAgentFinalAnswer, SessionID: sessionID,
		Data: event.AgentFinalAnswerData{Content: state.FinalAnswer, Replace: true, Done: true},
	})
}
