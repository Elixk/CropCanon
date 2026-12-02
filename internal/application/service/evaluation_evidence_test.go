package service

import (
	"context"
	"testing"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationDoesNotInventEvidenceOrStageTimings(t *testing.T) {
	qa := &types.QAPair{Question: "What is the sugarcane yield?", Answer: "Sugarcane yield is 80 t/ha [S1].", Passages: []string{"Sugarcane yield is 80 t/ha."}}
	cm := &types.ChatManage{PipelineState: types.PipelineState{ChatResponse: &types.ChatResponse{Content: qa.Answer}, PipelineTrace: []string{"chunk_search", "answer_verify"}}}
	result := buildEvaluationCaseResult(context.Background(), "run", 1, 0, qa, cm, 300)
	require.Empty(t, result.PipelineTrace.RetrievedDocs)
	require.Empty(t, result.PipelineTrace.Stages, "event names and total duration cannot supply measured stage durations")
	require.False(t, result.CitationVerified, "gold passages are not retrieved evidence")

	recordCropCanonStage(cm, types.CHUNK_SEARCH, 7*time.Millisecond, chatpipeline.ErrSearchNothing)
	recordCropCanonStage(cm, types.EVIDENCE_GATE, 2*time.Millisecond, nil)
	result = buildEvaluationCaseResult(context.Background(), "run", 1, 0, qa, cm, 300)
	require.Equal(t, []types.EvaluationStageSpan{{Stage: string(types.CHUNK_SEARCH), DurationMs: 7, Status: "empty"}, {Stage: string(types.EVIDENCE_GATE), DurationMs: 2, Status: "ok"}}, result.PipelineTrace.Stages)
}
