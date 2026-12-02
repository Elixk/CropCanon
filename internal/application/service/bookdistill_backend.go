package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// BookDistillModelBackend resolves the caller's configured model through the
// existing tenant-aware model service. It never substitutes offline heuristics.
type BookDistillModelBackend struct{ models interfaces.ModelService }

func NewBookDistillModelBackend(models interfaces.ModelService) *BookDistillModelBackend {
	return &BookDistillModelBackend{models: models}
}

func (b *BookDistillModelBackend) complete(ctx context.Context, prompt string) (string, error) {
	if b.models == nil {
		return "", fmt.Errorf("book distillation model service is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	models, err := b.models.ListModels(ctx)
	if err != nil {
		return "", err
	}
	model := types.PickDefaultModel(models, types.ModelTypeKnowledgeQA)
	if model == nil {
		return "", fmt.Errorf("book distillation requires a configured KnowledgeQA model")
	}
	client, err := b.models.GetChatModel(ctx, model.ID)
	if err != nil {
		return "", err
	}
	response, err := client.Chat(ctx, []chat.Message{{Role: "user", Content: prompt}}, nil)
	if err != nil {
		return "", err
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return "", fmt.Errorf("book distillation model returned empty content")
	}
	switch strings.ToLower(response.FinishReason) {
	case "length", "max_tokens", "content_filter", "error", "cancelled":
		return "", fmt.Errorf("book distillation model did not complete: %s", response.FinishReason)
	}
	return strings.TrimSpace(response.Content), nil
}

func (b *BookDistillModelBackend) ExtractPage(ctx context.Context, _, _ int, _ string, _ bookdistill.RollingMemoryWindow, prompt string) (bookdistill.PageExtraction, error) {
	text, err := b.complete(ctx, "Extract this page without inventing facts. Return ONLY a JSON object with required fields has_content (boolean), page_gist (string), agronomic_notes (array of strings), and optional chapter_title. Each agronomic note must be supported by the supplied page; preserve numbers, units, years and uncertainty.\n\n"+prompt)
	if err != nil {
		return bookdistill.PageExtraction{}, err
	}
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(text, "```json"), "```"), "```"))
	var extraction bookdistill.PageExtraction
	if err := json.Unmarshal([]byte(text), &extraction); err != nil {
		return extraction, fmt.Errorf("invalid book page extraction JSON: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &fields); err != nil {
		return extraction, err
	}
	for _, key := range []string{"has_content", "page_gist", "agronomic_notes"} {
		if raw, ok := fields[key]; !ok || string(raw) == "null" {
			return extraction, fmt.Errorf("book extraction missing %s", key)
		}
	}
	if extraction.HasContent && strings.TrimSpace(extraction.PageGist) == "" {
		return extraction, fmt.Errorf("book extraction has empty gist")
	}
	return extraction, nil
}

func (b *BookDistillModelBackend) CompressUnderstanding(ctx context.Context, _, _ int, _ bookdistill.RunningUnderstanding, _ []bookdistill.AgronomicNote, prompt string) (string, error) {
	return b.complete(ctx, prompt)
}
