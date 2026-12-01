package chatpipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// EmptyTruncatedAnswerFallback explains an output-budget exhaustion with no answer text.
const EmptyTruncatedAnswerFallback = "Sorry, this answer hit the model's per-response output limit " +
	"before any text was produced. Try narrowing the question, or raise max_completion_tokens."

// IsLengthFinishReason reports whether a provider ended a response because its
// completion-token budget was exhausted.
func IsLengthFinishReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "length", "max_tokens", "max_output_tokens":
		return true
	default:
		return false
	}
}

// PluginChatCompletionStream implements streaming chat completion functionality
// as a plugin that can be registered to EventManager
type PluginChatCompletionStream struct {
	eventManager *EventManager
	modelService interfaces.ModelService // Interface for model operations
}

// NewPluginChatCompletionStream creates a new PluginChatCompletionStream instance
// and registers it with the EventManager
func NewPluginChatCompletionStream(eventManager *EventManager,
	modelService interfaces.ModelService,
) *PluginChatCompletionStream {
	res := &PluginChatCompletionStream{
		eventManager: eventManager,
		modelService: modelService,
	}
	if eventManager != nil {
		eventManager.Register(res)
	}
	return res
}

// ActivationEvents returns the event types this plugin handles
func (p *PluginChatCompletionStream) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHAT_COMPLETION_STREAM}
}

// OnEvent handles streaming chat completion events
// It prepares the chat model, messages, and initiates streaming response
func (p *PluginChatCompletionStream) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	// Deterministic short-circuit: when PluginDataAnalysis matched a canonical
	// agricultural statistics query, emit the verified DuckDB summary directly
	// without invoking the LLM to estimate or re-synthesize numbers.
	if agriRes, ok := chatManage.AgriStatsResult.(*agristats.AgriStatsResult); ok &&
		agriRes != nil && agriRes.Matched && strings.TrimSpace(agriRes.SummaryMarkdown) != "" {
		chatManage.ChatResponse = &types.ChatResponse{
			Content:      agriRes.SummaryMarkdown,
			FinishReason: "stop",
		}
		if chatManage.EventBus == nil {
			return ErrModelCall.WithError(errors.New("EventBus is required for streaming"))
		}
		answerID := fmt.Sprintf("%s-agristats", uuid.New().String()[:8])
		_ = chatManage.EventBus.Emit(ctx, types.Event{
			ID:        answerID,
			Type:      types.EventType(event.EventAgentFinalAnswer),
			SessionID: chatManage.SessionID,
			Data: event.AgentFinalAnswerData{
				Content: agriRes.SummaryMarkdown,
				Done:    true,
			},
		})
		pipelineInfo(ctx, "Stream", "agristats_short_circuit", map[string]interface{}{
			"session_id":  chatManage.SessionID,
			"tables_used": agriRes.TablesUsed,
			"row_count":   agriRes.RowCount,
		})
		return next()
	}

	if chatManage != nil && chatManage.VerificationAbstained {
		if chatManage.EventBus == nil {
			return ErrModelCall.WithError(errors.New("EventBus is required for streaming"))
		}
		abstentionText := verifier.DefaultAbstentionAnswer
		if chatManage.ChatResponse != nil && strings.TrimSpace(chatManage.ChatResponse.Content) != "" {
			abstentionText = chatManage.ChatResponse.Content
		} else if chatManage.ChatResponse == nil {
			chatManage.ChatResponse = &types.ChatResponse{
				Content:      abstentionText,
				FinishReason: "stop",
			}
		}
		if existing, ok := chatManage.VerificationResult.(*verifier.VerificationResult); ok && existing != nil {
			emitVerificationEvent(ctx, chatManage, existing)
		}
		answerID := fmt.Sprintf("%s-abstain", uuid.New().String()[:8])
		_ = chatManage.EventBus.Emit(ctx, types.Event{
			ID:        answerID,
			Type:      types.EventType(event.EventAgentFinalAnswer),
			SessionID: chatManage.SessionID,
			Data: event.AgentFinalAnswerData{
				Content: abstentionText,
				Done:    true,
			},
		})
		pipelineInfo(ctx, "Stream", "evidence_gate_abstained_short_circuit", map[string]interface{}{
			"session_id": chatManage.SessionID,
		})
		return next()
	}

	pipelineInfo(ctx, "Stream", "input", map[string]interface{}{
		"session_id":     chatManage.SessionID,
		"user_question":  chatManage.UserContent,
		"history_rounds": len(chatManage.History),
		"chat_model":     chatManage.ChatModelID,
	})

	// Prepare chat model and options
	chatModel, opt, err := prepareChatModel(ctx, p.modelService, chatManage)
	if err != nil {
		return ErrGetChatModel.WithError(err)
	}

	// Prepare base messages without history

	chatMessages, modelContext := prepareMessagesWithModelContext(ctx, chatManage)
	chatMessages = modelContext.EncodeMessages(chatMessages)
	reportModelContextLeaks(ctx, "Stream", modelContext, chatMessages)
	ctx = withPromptCacheMetadata(ctx, chatModel, chatMessages, opt, "knowledge_qa")
	pipelineInfo(ctx, "Stream", "messages_ready", map[string]interface{}{
		"message_count": len(chatMessages),
		"system_prompt": chatMessages[0].Content,
	})
	pipelineInfo(ctx, "Stream", "user_message", map[string]interface{}{
		"content": chatMessages[len(chatMessages)-1].Content,
	})
	// EventBus is required for event-driven streaming
	if chatManage.EventBus == nil {
		pipelineError(ctx, "Stream", "eventbus_missing", map[string]interface{}{
			"session_id": chatManage.SessionID,
		})
		return ErrModelCall.WithError(errors.New("EventBus is required for streaming"))
	}
	eventBus := chatManage.EventBus

	pipelineInfo(ctx, "Stream", "eventbus_ready", map[string]interface{}{
		"session_id": chatManage.SessionID,
	})

	// Initiate streaming chat model call with independent context
	pipelineInfo(ctx, "Stream", "model_call", map[string]interface{}{
		"chat_model": chatManage.ChatModelID,
	})
	responseChan, err := chatModel.ChatStream(ctx, chatMessages, opt)
	if err != nil {
		pipelineError(ctx, "Stream", "model_call", map[string]interface{}{
			"chat_model": chatManage.ChatModelID,
			"error":      err.Error(),
		})
		return ErrModelCall.WithError(err)
	}
	if responseChan == nil {
		pipelineError(ctx, "Stream", "model_call", map[string]interface{}{
			"chat_model": chatManage.ChatModelID,
			"error":      "nil_channel",
		})
		return ErrModelCall.WithError(errors.New("chat stream returned nil channel"))
	}

	pipelineInfo(ctx, "Stream", "model_started", map[string]interface{}{
		"session_id": chatManage.SessionID,
	})

	// Resolve the answer verifier on the calling goroutine BEFORE launching the
	// stream consumer so the spawned goroutine never reads/writes
	// chatManage.AnswerVerifier concurrently with PluginAnswerVerify.OnEvent.
	streamVerifier := resolveAnswerVerifier(chatManage, p.eventManager)

	// Start goroutine to consume channel and emit events directly.
	// reasoning_content is routed to EventAgentThought (SSE response_type=thinking)
	// and plain answer text to EventAgentFinalAnswer, matching the Agent pipeline.
	// The goroutine monitors ctx.Done() to avoid leaking when the context is cancelled
	// and the upstream channel is not closed promptly.
	streamDone := make(chan struct{})
	chatManage.StreamDone = streamDone
	go func() {
		defer close(streamDone)
		var fullAnswer strings.Builder
		answerDecoder := modelContext.StreamDecoder()
		thinkingDecoder := modelContext.StreamDecoder()
		thinkingID := fmt.Sprintf("%s-thinking", uuid.New().String()[:8])
		answerID := fmt.Sprintf("%s-answer", uuid.New().String()[:8])
		thinkingOpen := false
		answerCompleted := false
		answerProduced := false
		streamErrored := false

		closeThinking := func() {
			if !thinkingOpen {
				return
			}
			eventBus.Emit(ctx, types.Event{
				ID:        thinkingID,
				Type:      types.EventType(event.EventAgentThought),
				SessionID: chatManage.SessionID,
				Data: event.AgentThoughtData{
					Done: true,
				},
			})
			thinkingOpen = false
		}

		// flushDecoders drains any handle suffix the stream decoders held back to
		// bridge references split across provider chunks. Both the normal close
		// and the cancellation path must call this, otherwise a resource
		// reference in flight at teardown is silently dropped (and never
		// persisted, since the assistant message is saved from these events).
		flushDecoders := func() {
			thinkingTail := thinkingDecoder.Flush()
			if thinkingTail != "" {
				_ = eventBus.Emit(ctx, types.Event{
					ID:        thinkingID,
					Type:      types.EventType(event.EventAgentThought),
					SessionID: chatManage.SessionID,
					Data:      event.AgentThoughtData{Content: thinkingTail},
				})
			}
			answerTail := answerDecoder.Flush()
			if answerTail != "" {
				fullAnswer.WriteString(answerTail)
				_ = eventBus.Emit(ctx, types.Event{
					ID:        answerID,
					Type:      types.EventType(event.EventAgentFinalAnswer),
					SessionID: chatManage.SessionID,
					Data:      event.AgentFinalAnswerData{Content: answerTail},
				})
			}
		}

		for {
			select {
			case <-ctx.Done():
				flushDecoders()
				closeThinking()
				pipelineInfo(ctx, "Stream", "context_cancelled", map[string]interface{}{
					"session_id": chatManage.SessionID,
				})
				return

			case response, ok := <-responseChan:
				if !ok {
					flushDecoders()
					closeThinking()
					if !answerCompleted && !streamErrored && fullAnswer.Len() > 0 {
						answerCompleted = true
						if chatManage.ChatResponse == nil {
							chatManage.ChatResponse = &types.ChatResponse{
								Content:      fullAnswer.String(),
								FinishReason: "stop",
							}
						}
						runStreamAnswerVerificationWith(ctx, chatManage, fullAnswer.String(), streamVerifier)
						eventBus.Emit(ctx, types.Event{
							ID:        answerID,
							Type:      types.EventType(event.EventAgentFinalAnswer),
							SessionID: chatManage.SessionID,
							Data: event.AgentFinalAnswerData{
								Content: "",
								Done:    true,
							},
						})
					}
					pipelineInfo(ctx, "Stream", "channel_close", map[string]interface{}{
						"session_id": chatManage.SessionID,
					})
					return
				}

				// A stream that stopped without a finish reason is a broken
				// one, not a short answer: report it the way a read error is
				// reported instead of closing the answer as complete.
				if response.ResponseType == types.ResponseTypeAnswer && response.Done &&
					response.FinishReason == types.FinishReasonIncomplete {
					response.ResponseType = types.ResponseTypeError
					response.Content = types.StreamEndedEarlyError
				}
				if response.ResponseType == types.ResponseTypeError {
					streamErrored = true
					pipelineError(ctx, "Stream", "stream_error", map[string]interface{}{
						"session_id": chatManage.SessionID,
						"error":      response.Content,
					})
					eventBus.Emit(ctx, types.Event{
						ID:        fmt.Sprintf("%s-error", uuid.New().String()[:8]),
						Type:      types.EventType(event.EventError),
						SessionID: chatManage.SessionID,
						Data: event.ErrorData{
							Error:     response.Content,
							Stage:     "chat_completion_stream",
							SessionID: chatManage.SessionID,
						},
					})
					continue
				}

				if response.ResponseType == types.ResponseTypeThinking {
					response.Content = thinkingDecoder.Feed(response.Content)
					if response.Done {
						response.Content += thinkingDecoder.Flush()
					}
					if response.Content != "" {
						thinkingOpen = true
						eventBus.Emit(ctx, types.Event{
							ID:        thinkingID,
							Type:      types.EventType(event.EventAgentThought),
							SessionID: chatManage.SessionID,
							Data: event.AgentThoughtData{
								Content: response.Content,
								Done:    false,
							},
						})
					}
					if response.Done {
						closeThinking()
					}
					continue
				}

				if response.ResponseType == types.ResponseTypeAnswer {
					// Providers can emit a completion once for finish_reason and again
					// for their EOF sentinel. A final answer is a terminal event for a
					// single stream, so forwarding a later duplicate would put an answer
					// after the session's complete event.
					if answerCompleted {
						continue
					}
					response.Content = answerDecoder.Feed(response.Content)
					if response.Done {
						response.Content += answerDecoder.Flush()
						answerCompleted = true
					}
					if strings.TrimSpace(response.Content) != "" {
						answerProduced = true
					}
					truncated := response.Done && IsLengthFinishReason(response.FinishReason)
					if truncated && !answerProduced {
						response.Content = EmptyTruncatedAnswerFallback
						answerProduced = true
					}
					fullAnswer.WriteString(response.Content)
					closeThinking()
					if response.Done {
						chatManage.ChatResponse = &types.ChatResponse{
							Content:      fullAnswer.String(),
							FinishReason: response.FinishReason,
						}
						runStreamAnswerVerificationWith(ctx, chatManage, fullAnswer.String(), streamVerifier)
					}
					eventBus.Emit(ctx, types.Event{
						ID:        answerID,
						Type:      types.EventType(event.EventAgentFinalAnswer),
						SessionID: chatManage.SessionID,
						Data: event.AgentFinalAnswerData{
							Content:   response.Content,
							Done:      response.Done,
							Truncated: truncated,
						},
					})
				}
			}
		}
	}()

	return next()
}
