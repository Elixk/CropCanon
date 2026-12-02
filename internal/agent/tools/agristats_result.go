package tools

import (
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/types"
)

// AgriStatsToolResult reads the server's successful deterministic tool result,
// including its JSON snapshot representation. Never call it on model arguments.
func AgriStatsToolResult(call types.ToolCall) *agristats.AgriStatsResult {
	if call.Name != ToolDataAnalysis || call.Result == nil || !call.Result.Success {
		return nil
	}
	value := call.Result.Data["agristats"]
	if value == nil {
		return nil
	}
	var result agristats.AgriStatsResult
	data, err := json.Marshal(value)
	if err != nil || json.Unmarshal(data, &result) != nil || !result.Matched || result.SummaryMarkdown == "" {
		return nil
	}
	return &result
}

func LatestAgriStatsToolResult(steps []types.AgentStep, pendingClarification bool) *agristats.AgriStatsResult {
	var selected *agristats.AgriStatsResult
	for _, step := range steps {
		if len(step.UserMessagesBefore) > 0 {
			selected = nil
		}
		for _, call := range step.ToolCalls {
			if call.Result == nil || !call.Result.Success {
				continue
			}
			if call.Name == ToolAskUser && call.Result.Data["answered"] == true {
				selected = nil
			}
			if call.Name == ToolDataAnalysis && call.Result.ComputedTable != nil {
				selected = nil
			}
			if result := AgriStatsToolResult(call); result != nil {
				selected = result
			}
		}
	}
	if pendingClarification {
		return nil
	}
	return selected
}
