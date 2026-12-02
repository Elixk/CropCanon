package types

import "testing"

func TestChatManageClonePreservesIndependentStageTimings(t *testing.T) {
	cm := &ChatManage{PipelineState: PipelineState{StageSpans: []EvaluationStageSpan{{Stage: "evidence_gate", DurationMs: 12, Status: "empty"}}}}
	cloned := cm.Clone()
	if len(cloned.StageSpans) != 1 || cloned.StageSpans[0] != cm.StageSpans[0] {
		t.Fatal("stage timing lost in clone")
	}
	cloned.StageSpans[0].DurationMs = 0
	if cm.StageSpans[0].DurationMs != 12 {
		t.Fatal("stage timing aliased")
	}
}
