// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// PluginEvidenceGate enforces CropCanon's pre-generation Evidence Gate before
// invoking the chat LLM. When retrieved evidence lacks target crop/attribute
// coverage or is out-of-scope, it short-circuits into deterministic abstention,
// clears all citations, and forbids inferring undisclosed values as 0.
type PluginEvidenceGate struct{}

// NewPluginEvidenceGate constructs and registers the EVIDENCE_GATE plugin.
func NewPluginEvidenceGate(eventManager *EventManager) *PluginEvidenceGate {
	res := &PluginEvidenceGate{}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns EVIDENCE_GATE.
func (p *PluginEvidenceGate) ActivationEvents() []types.EventType {
	return []types.EventType{types.EVIDENCE_GATE}
}

// OnEvent evaluates pre-generation evidence coverage.
func (p *PluginEvidenceGate) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	if chatManage == nil || !chatManage.NeedsRetrieval() || !chatManage.VerificationEnabled() {
		return next()
	}

	// Deterministic AgriStats DuckDB answers carry verified SQL table provenance
	// and bypass unstructured text gating cleanly.
	if agriRes, ok := chatManage.AgriStatsResult.(*agristats.AgriStatsResult); ok &&
		agriRes != nil && agriRes.Matched && strings.TrimSpace(agriRes.SummaryMarkdown) != "" {
		return next()
	}

	reg := bindEvidenceRegistry(chatManage)
	entries := reg.CurrentTurnEntries()

	query := strings.TrimSpace(chatManage.Query)
	if query == "" {
		query = strings.TrimSpace(chatManage.RewriteQuery)
	}

	decision := verifier.EvaluateEvidenceGate(query, entries, verifier.GateOptions{})
	if decision.Abstain && chatManage.AuditMode && hasLiveVisionInspectionEvidence(chatManage) {
		decision.Abstain = false
		decision.Reason = "audit_mode_live_vision_evidence"
	}
	chatManage.PipelineTrace = append(
		chatManage.PipelineTrace,
		fmt.Sprintf("evidence_gate:abstain=%t,coverage=%.2f", decision.Abstain, decision.Stats.CoverageRatio),
	)

	if !decision.Abstain {
		// Store pre-generation stats for downstream ANSWER_VERIFY attachment.
		chatManage.VerificationResult = &verifier.VerificationResult{
			Status:            verifier.StatusSupported,
			EvidenceGateStats: &decision.Stats,
			VerifiedCitations: []string{},
		}
		pipelineInfo(ctx, "EvidenceGate", "pass", map[string]interface{}{
			"session_id":   chatManage.SessionID,
			"input_chunks": decision.Stats.InputCount,
			"coverage":     decision.Stats.CoverageRatio,
		})
		return next()
	}

	// Abstain deterministically: clear every retrieved chunk & citation list,
	// set safe abstention response (never inferring 0), and emit verification SSE.
	reg.Clear()
	chatManage.MergeResult = nil
	chatManage.RerankResult = nil
	chatManage.SearchResult = nil
	chatManage.RenderedContexts = ""
	chatManage.ContextImages = nil
	chatManage.ContextImageChunkIDs = nil
	chatManage.VerificationAbstained = true

	abstentionText := decision.AbstentionAnswer
	if strings.TrimSpace(abstentionText) == "" {
		abstentionText = verifier.DefaultAbstentionAnswer
	}
	chatManage.ChatResponse = &types.ChatResponse{
		Content:      abstentionText,
		FinishReason: "stop",
	}

	report := &verifier.VerificationResult{
		Status:            verifier.StatusAbstained,
		Abstained:         true,
		Summary:           decision.Reason,
		VerifiedCitations: []string{},
		CitationsCleared:  true,
		EvidenceGateStats: &decision.Stats,
	}
	chatManage.VerificationResult = report
	emitVerificationEvent(ctx, chatManage, report)

	pipelineInfo(ctx, "EvidenceGate", "abstain_short_circuit", map[string]interface{}{
		"session_id": chatManage.SessionID,
		"reason":     decision.Reason,
	})
	return next()
}

func hasLiveVisionInspectionEvidence(chatManage *types.ChatManage) bool {
	if chatManage == nil {
		return false
	}
	for _, list := range [][]*types.SearchResult{chatManage.MergeResult, chatManage.RerankResult, chatManage.SearchResult} {
		for _, sr := range list {
			if sr == nil || strings.TrimSpace(sr.Content) == "" || sr.Metadata == nil {
				continue
			}
			if strings.TrimSpace(sr.Metadata["source"]) == "vlm_inspector" {
				return true
			}
		}
	}
	return false
}

func emitVerificationEvent(
	ctx context.Context,
	chatManage *types.ChatManage,
	report *verifier.VerificationResult,
) {
	if chatManage == nil || chatManage.EventBus == nil || report == nil || chatManage.VerificationEmitted {
		return
	}
	chatManage.VerificationEmitted = true
	evtID := fmt.Sprintf("%s-verify", uuid.New().String()[:8])
	_ = chatManage.EventBus.Emit(ctx, types.Event{
		ID:        evtID,
		Type:      types.EventType(event.EventVerification),
		SessionID: chatManage.SessionID,
		Data: event.VerificationData{
			Result:           report,
			Abstained:        report.Abstained || report.Status == verifier.StatusAbstained,
			CitationsCleared: report.CitationsCleared,
		},
	})
}
