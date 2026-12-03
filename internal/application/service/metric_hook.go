package service

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/Tencent/WeKnora/internal/application/service/metric"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// MetricList stores and aggregates metric results
type MetricList struct {
	results []*types.MetricResult
}

// metricCalculators defines all metrics to be calculated
var metricCalculators = []struct {
	calc     interfaces.Metrics                 // Metric calculator implementation
	getField func(*types.MetricResult) *float64 // Field accessor for result
}{
	// Retrieval Metrics
	{metric.NewPrecisionMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.Precision }},
	{metric.NewRecallMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.Recall }},
	{metric.NewNDCGMetric(3), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.NDCG3 }},
	{metric.NewNDCGMetric(10), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.NDCG10 }},
	{metric.NewMRRMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.MRR }},
	{metric.NewMAPMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.MAP }},

	// Generation Metrics
	{metric.NewBLEUMetric(true, metric.BLEU1Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU1
	}},
	{metric.NewBLEUMetric(true, metric.BLEU2Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU2
	}},
	{metric.NewBLEUMetric(true, metric.BLEU4Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU4
	}},
	{metric.NewRougeMetric(true, "rouge-1", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGE1
	}},
	{metric.NewRougeMetric(true, "rouge-2", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGE2
	}},
	{metric.NewRougeMetric(true, "rouge-l", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGEL
	}},
}

// Append calculates and stores metrics for given input
func (m *MetricList) Append(metricInput *types.MetricInput) {
	result := &types.MetricResult{}
	// Calculate all configured metrics
	for _, c := range metricCalculators {
		score := c.calc.Compute(metricInput)
		*c.getField(result) = score
	}
	logger.Infof(context.Background(), "metric: %v", result)
	m.results = append(m.results, result)
}

// Avg calculates average of all stored metric results
func (m *MetricList) Avg() *types.MetricResult {
	if len(m.results) == 0 {
		return &types.MetricResult{}
	}

	avgResult := &types.MetricResult{}
	count := float64(len(m.results))

	// Calculate average for each metric
	for _, config := range metricCalculators {
		sum := 0.0
		for _, r := range m.results {
			sum += *config.getField(r)
		}
		*config.getField(avgResult) = sum / count
	}
	return avgResult
}

// HookMetric tracks evaluation metrics for QA pairs
type HookMetric struct {
	qaPairMetricList []*qaPairMetric // Per-QA pair metrics
	metricResults    *MetricList     // Aggregated results
	mu               *sync.RWMutex   // Thread safety
}

// qaPairMetric stores metrics for a single QA pair
type qaPairMetric struct {
	qaPair       *types.QAPair
	searchResult []*types.SearchResult
	rerankResult []*types.SearchResult
	chatResponse *types.ChatResponse
}

// NewHookMetric creates a new HookMetric with given capacity
func NewHookMetric(capacity int) *HookMetric {
	return &HookMetric{
		metricResults:    &MetricList{},
		qaPairMetricList: make([]*qaPairMetric, capacity),
		mu:               &sync.RWMutex{},
	}
}

// recordInit initializes metric tracking for a QA pair
func (h *HookMetric) recordInit(index int) {
	h.qaPairMetricList[index] = &qaPairMetric{}
}

// recordQaPair records the QA pair data
func (h *HookMetric) recordQaPair(index int, qaPair *types.QAPair) {
	h.qaPairMetricList[index].qaPair = qaPair
}

// recordSearchResult records search results
func (h *HookMetric) recordSearchResult(index int, searchResult []*types.SearchResult) {
	h.qaPairMetricList[index].searchResult = searchResult
}

// recordRerankResult records reranked results
func (h *HookMetric) recordRerankResult(index int, rerankResult []*types.SearchResult) {
	h.qaPairMetricList[index].rerankResult = rerankResult
}

// recordChatResponse records the generated chat response
func (h *HookMetric) recordChatResponse(index int, chatResponse *types.ChatResponse) {
	h.qaPairMetricList[index].chatResponse = chatResponse
}

// recordFinish finalizes metrics for a QA pair
func (h *HookMetric) recordFinish(index int) {
	// Prepare retrieval source: prefer rerank results, fall back to search results
	retrievalSource := h.qaPairMetricList[index].rerankResult
	if len(retrievalSource) == 0 {
		retrievalSource = h.qaPairMetricList[index].searchResult
	}

	// Map retrieved chunks back to ground-truth IDs.
	// 1. When inline passages exist, match retrieved chunk content against Passages -> PIDs.
	// 2. When evaluating an existing KB via SugarcaneLit/external benchmarks (no inline passages,
	//    but GoldDocIDs or GoldDocTitles are provided), match unique retrieved documents in ranked
	//    order against gold IDs or normalized document titles/filenames so Recall, Precision, MRR,
	//    NDCG, and MAP reflect actual document-level retrieval performance.
	qaPair := h.qaPairMetricList[index].qaPair
	retrievalGT := [][]int{qaPair.PIDs}
	retrievalIDs := make([]int, 0, len(retrievalSource))

	if len(qaPair.Passages) > 0 {
		seen := make(map[int]struct{})
		for _, r := range retrievalSource {
			if r == nil || r.Content == "" {
				continue
			}
			for i, passage := range qaPair.Passages {
				if passage == "" {
					continue
				}
				if strings.Contains(passage, r.Content) || strings.Contains(r.Content, passage) {
					pid := qaPair.PIDs[i]
					if _, ok := seen[pid]; !ok {
						seen[pid] = struct{}{}
						retrievalIDs = append(retrievalIDs, pid)
					}
					break
				}
			}
		}
	} else if len(qaPair.GoldDocIDs) > 0 || len(qaPair.GoldDocTitles) > 0 {
		retrievalGT, retrievalIDs = matchGoldDocRetrieval(qaPair, retrievalSource)
	}

	// Get generated text if available
	generatedTexts := ""
	if h.qaPairMetricList[index].chatResponse != nil {
		generatedTexts = h.qaPairMetricList[index].chatResponse.Content
	}

	// Prepare metric input data
	metricInput := &types.MetricInput{
		RetrievalGT:    retrievalGT,
		RetrievalIDs:   retrievalIDs,
		GeneratedTexts: generatedTexts,
		GeneratedGT:    qaPair.Answer,
	}

	// Thread-safe append of metrics
	h.mu.Lock()
	defer h.mu.Unlock()
	h.metricResults.Append(metricInput)
}

var evalDocHashPrefixRe = regexp.MustCompile(`^[0-9a-f]{8,32}__+`)

func normalizeEvalDocTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	base := filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	ext := strings.ToLower(filepath.Ext(base))
	if ext == ".pdf" || ext == ".md" || ext == ".txt" || ext == ".docx" || ext == ".epub" {
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	base = strings.ToLower(strings.TrimSpace(base))
	base = evalDocHashPrefixRe.ReplaceAllString(base, "")
	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func matchGoldDocRetrieval(qaPair *types.QAPair, retrievalSource []*types.SearchResult) ([][]int, []int) {
	type goldTarget struct {
		pid       int
		docID     string
		normTitle string
	}
	targetCount := max(len(qaPair.GoldDocIDs), len(qaPair.GoldDocTitles))
	if targetCount == 0 {
		return nil, nil
	}
	targets := make([]goldTarget, 0, targetCount)
	gtIDs := make([]int, 0, targetCount)
	for i := 0; i < targetCount; i++ {
		var gid, gtitle string
		if i < len(qaPair.GoldDocIDs) {
			gid = strings.ToLower(strings.TrimSpace(qaPair.GoldDocIDs[i]))
		}
		if i < len(qaPair.GoldDocTitles) {
			gtitle = normalizeEvalDocTitle(qaPair.GoldDocTitles[i])
		}
		if gid == "" && gtitle == "" {
			continue
		}
		pid := len(targets) + 1
		targets = append(targets, goldTarget{pid: pid, docID: gid, normTitle: gtitle})
		gtIDs = append(gtIDs, pid)
	}
	if len(gtIDs) == 0 {
		return nil, nil
	}

	seenDocKey := make(map[string]struct{}, len(retrievalSource))
	seenPID := make(map[int]struct{}, len(gtIDs))
	retrievalIDs := make([]int, 0, len(retrievalSource))
	missID := -1

	for _, r := range retrievalSource {
		if r == nil {
			continue
		}
		docKey := strings.TrimSpace(r.KnowledgeID)
		if docKey == "" {
			docKey = normalizeEvalDocTitle(r.KnowledgeTitle)
		}
		if docKey == "" {
			docKey = r.ID
		}
		if docKey != "" {
			if _, dup := seenDocKey[docKey]; dup {
				continue
			}
			seenDocKey[docKey] = struct{}{}
		}

		candIDs := []string{strings.ToLower(strings.TrimSpace(r.KnowledgeID))}
		if r.Metadata != nil {
			for _, k := range []string{"external_doc_id", "doc_id", "source_doc_id", "benchmark_doc_id"} {
				if v := strings.ToLower(strings.TrimSpace(r.Metadata[k])); v != "" {
					candIDs = append(candIDs, v)
				}
			}
		}
		candTitles := []string{
			normalizeEvalDocTitle(r.KnowledgeTitle),
			normalizeEvalDocTitle(r.KnowledgeFilename),
		}

		matchedPID := 0
		for _, tgt := range targets {
			if tgt.docID != "" {
				for _, cid := range candIDs {
					if cid != "" && cid == tgt.docID {
						matchedPID = tgt.pid
						break
					}
				}
			}
			if matchedPID == 0 && tgt.normTitle != "" {
				for _, ct := range candTitles {
					if ct == "" {
						continue
					}
					if ct == tgt.normTitle ||
						(len(ct) >= 16 && len(tgt.normTitle) >= 16 &&
							(strings.Contains(ct, tgt.normTitle) || strings.Contains(tgt.normTitle, ct))) {
						matchedPID = tgt.pid
						break
					}
				}
			}
			if matchedPID != 0 {
				break
			}
		}

		if matchedPID != 0 {
			if _, ok := seenPID[matchedPID]; !ok {
				seenPID[matchedPID] = struct{}{}
				retrievalIDs = append(retrievalIDs, matchedPID)
			}
		} else {
			retrievalIDs = append(retrievalIDs, missID)
			missID--
		}
	}

	return [][]int{gtIDs}, retrievalIDs
}

// MetricResult returns the averaged metric results
func (h *HookMetric) MetricResult() *types.MetricResult {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.metricResults.Avg()
}
