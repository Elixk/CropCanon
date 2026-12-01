// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/types"
)

// PluginAnswerVerify implements CropCanon's post-generation sentence-level
// verification stage (ANSWER_VERIFY). It evaluates 70-char normalized quote
// overlap, 1/1e3/1e6/1e9 scale 1%-tolerance numeric alignment, exact code/year
// anchors, negation polarity flips, and optional LettuceDetect HTTP span checks,
// emitting a standardized verification SSE event.
type PluginAnswerVerify struct {
	LettuceClient     *verifier.LettuceDetectClient
	RelativeTolerance float64
}

// NewPluginAnswerVerify constructs and registers the ANSWER_VERIFY plugin.
func NewPluginAnswerVerify(eventManager *EventManager) *PluginAnswerVerify {
	endpoint := strings.TrimSpace(os.Getenv("CROPCANON_LETTUCEDETECT_URL"))
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("LETTUCEDETECT_ENDPOINT"))
	}
	res := &PluginAnswerVerify{
		LettuceClient:     verifier.NewLettuceDetectClient(verifier.LettuceDetectConfig{Endpoint: endpoint}),
		RelativeTolerance: 0.01,
	}
	if eventManager != nil {
		eventManager.Register(res)
	}
	return res
}

// WithLettuceClient configures an explicit LettuceDetectClient on the plugin.
func (p *PluginAnswerVerify) WithLettuceClient(client *verifier.LettuceDetectClient) *PluginAnswerVerify {
	if p == nil {
		return nil
	}
	p.LettuceClient = client
	return p
}

// ActivationEvents returns ANSWER_VERIFY.
func (p *PluginAnswerVerify) ActivationEvents() []types.EventType {
	return []types.EventType{types.ANSWER_VERIFY}
}

// OnEvent runs post-generation verification over the completed answer.
func (p *PluginAnswerVerify) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	if chatManage == nil || !chatManage.NeedsRetrieval() || !chatManage.VerificationEnabled() {
		return next()
	}

	// Respect M4 AgriStats deterministic DuckDB short-circuit without overwriting.
	if isAgriStatsShortCircuit(chatManage) {
		return next()
	}

	// Respect pre-generation EVIDENCE_GATE abstention without overwriting.
	if chatManage.VerificationAbstained {
		clearCitationsOnAbstention(chatManage)
		if existing, ok := chatManage.VerificationResult.(*verifier.VerificationResult); ok && existing != nil {
			emitVerificationEvent(ctx, chatManage, existing)
		}
		return next()
	}

	// If streaming completion is active, wait for the stream goroutine to finish
	// BEFORE reading or mutating shared fields on chatManage (channel close
	// establishes happens-before synchronization and prevents data races).
	if chatManage.StreamDone != nil {
		select {
		case <-chatManage.StreamDone:
		case <-ctx.Done():
			return next()
		}
	}

	if chatManage.AnswerVerifier == nil {
		chatManage.AnswerVerifier = p
	}

	// Check whether stream hook already computed post-generation verification.
	if existing, ok := chatManage.VerificationResult.(*verifier.VerificationResult); ok && existing != nil &&
		(len(existing.SentenceChecks) > 0 || len(existing.Conflicts) > 0 || existing.Abstained) {
		lettuceAlreadyAttempted := existing.LettuceDetectUsed || hasLettuceFailOpenWarning(existing.Warnings)
		needLettuceRerun := p != nil && p.LettuceClient != nil && p.LettuceClient.Enabled() && !lettuceAlreadyAttempted
		if !needLettuceRerun {
			emitVerificationEvent(ctx, chatManage, existing)
			return next()
		}
		// Allow emitting the updated report after LettuceDetect re-evaluation.
		chatManage.VerificationEmitted = false
	}

	p.VerifyTurn(ctx, chatManage)
	return next()
}

// VerifyTurn executes post-generation verification against chatManage's current
// answer and EvidenceRegistry, updates ChatManage state, and emits EventVerification.
func (p *PluginAnswerVerify) VerifyTurn(
	ctx context.Context,
	chatManage *types.ChatManage,
) *verifier.VerificationResult {
	if chatManage == nil || !chatManage.NeedsRetrieval() || !chatManage.VerificationEnabled() {
		return nil
	}
	if isAgriStatsShortCircuit(chatManage) {
		return nil
	}
	if chatManage.VerificationAbstained {
		clearCitationsOnAbstention(chatManage)
		if existing, ok := chatManage.VerificationResult.(*verifier.VerificationResult); ok && existing != nil {
			emitVerificationEvent(ctx, chatManage, existing)
			return existing
		}
		return nil
	}

	var gateStats *verifier.EvidenceGateStats
	if existing, ok := chatManage.VerificationResult.(*verifier.VerificationResult); ok && existing != nil {
		gateStats = existing.EvidenceGateStats
	}

	answer := ""
	if chatManage.ChatResponse != nil {
		answer = chatManage.ChatResponse.Content
	}

	reg := bindEvidenceRegistry(chatManage)
	entries := reg.Entries()
	if len(entries) == 0 {
		entries = reg.CurrentTurnEntries()
	}

	query := strings.TrimSpace(chatManage.Query)
	if query == "" {
		query = strings.TrimSpace(chatManage.RewriteQuery)
	}

	tol := 0.01
	var lettuce *verifier.LettuceDetectClient
	if p != nil {
		if p.RelativeTolerance > 0 {
			tol = p.RelativeTolerance
		}
		lettuce = p.LettuceClient
	}

	res := verifier.VerifyAnswer(ctx, query, answer, entries, verifier.VerifyOptions{
		RelativeTolerance: tol,
		GateStats:         gateStats,
		LettuceClient:     lettuce,
	})

	if res.Abstained || res.Status == verifier.StatusAbstained {
		clearCitationsOnAbstention(chatManage)
		res.Abstained = true
		res.Status = verifier.StatusAbstained
		res.CitationsCleared = true
		res.VerifiedCitations = []string{}
	}

	chatManage.VerificationResult = &res
	chatManage.PipelineTrace = append(
		chatManage.PipelineTrace,
		fmt.Sprintf("answer_verify:status=%s,conflicts=%d,verified_citations=%d",
			res.Status, len(res.Conflicts), len(res.VerifiedCitations)),
	)
	emitVerificationEvent(ctx, chatManage, &res)

	pipelineInfo(ctx, "AnswerVerify", string(res.Status), map[string]interface{}{
		"session_id":         chatManage.SessionID,
		"conflicts":          len(res.Conflicts),
		"verified_citations": len(res.VerifiedCitations),
		"abstained":          res.Abstained,
	})
	return &res
}

func isAgriStatsShortCircuit(chatManage *types.ChatManage) bool {
	if chatManage == nil {
		return false
	}
	agriRes, ok := chatManage.AgriStatsResult.(*agristats.AgriStatsResult)
	return ok && agriRes != nil && agriRes.Matched && strings.TrimSpace(agriRes.SummaryMarkdown) != ""
}

func clearCitationsOnAbstention(chatManage *types.ChatManage) {
	if chatManage == nil {
		return
	}
	if reg, ok := chatManage.EvidenceRegistry.(*verifier.EvidenceRegistry); ok && reg != nil {
		reg.Clear()
	}
	chatManage.MergeResult = nil
	chatManage.RerankResult = nil
	chatManage.SearchResult = nil
	chatManage.RenderedContexts = ""
	chatManage.ContextImages = nil
	chatManage.ContextImageChunkIDs = nil
	chatManage.VerificationAbstained = true
}

func shouldAutoVerifyStream(chatManage *types.ChatManage) bool {
	if chatManage == nil || !chatManage.NeedsRetrieval() || !chatManage.VerificationEnabled() {
		return false
	}
	if chatManage.VerificationAbstained || isAgriStatsShortCircuit(chatManage) {
		return false
	}
	return len(chatManage.MergeResult) > 0 ||
		len(chatManage.RerankResult) > 0 ||
		len(chatManage.SearchResult) > 0 ||
		chatManage.EvidenceRegistry != nil ||
		chatManage.VerificationResult != nil
}

func hasLettuceFailOpenWarning(warnings []string) bool {
	for _, w := range warnings {
		if strings.HasPrefix(w, "lettucedetect_fail_open:") {
			return true
		}
	}
	return false
}

func resolveAnswerVerifier(chatManage *types.ChatManage, em *EventManager) *PluginAnswerVerify {
	if chatManage != nil {
		if av, ok := chatManage.AnswerVerifier.(*PluginAnswerVerify); ok && av != nil {
			return av
		}
	}
	if em != nil && em.listeners != nil {
		for _, listener := range em.listeners[types.ANSWER_VERIFY] {
			if av, ok := listener.(*PluginAnswerVerify); ok && av != nil {
				if chatManage != nil {
					chatManage.AnswerVerifier = av
				}
				return av
			}
		}
	}
	av := &PluginAnswerVerify{RelativeTolerance: 0.01}
	if chatManage != nil {
		chatManage.AnswerVerifier = av
	}
	return av
}

func runStreamAnswerVerification(ctx context.Context, chatManage *types.ChatManage, answer string, em ...*EventManager) {
	if chatManage == nil {
		return
	}
	var mgr *EventManager
	if len(em) > 0 {
		mgr = em[0]
	}
	av := resolveAnswerVerifier(chatManage, mgr)
	runStreamAnswerVerificationWith(ctx, chatManage, answer, av)
}

func runStreamAnswerVerificationWith(ctx context.Context, chatManage *types.ChatManage, answer string, av *PluginAnswerVerify) {
	if chatManage == nil {
		return
	}
	if chatManage.ChatResponse == nil {
		chatManage.ChatResponse = &types.ChatResponse{
			Content:      answer,
			FinishReason: "stop",
		}
	} else if chatManage.ChatResponse.Content == "" {
		chatManage.ChatResponse.Content = answer
	}
	if chatManage.StreamVerifyHook != nil {
		chatManage.StreamVerifyHook(ctx, answer)
		return
	}
	if !shouldAutoVerifyStream(chatManage) {
		return
	}
	if av == nil {
		av = &PluginAnswerVerify{RelativeTolerance: 0.01}
	}
	av.VerifyTurn(ctx, chatManage)
}
