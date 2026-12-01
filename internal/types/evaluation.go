package types

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/yanyiwu/gojieba"
)

// Jieba is a global instance of Chinese text segmentation tool
var Jieba *gojieba.Jieba = newJieba()

func newJieba() *gojieba.Jieba {
	dictDir := os.Getenv("JIEBA_DICT_DIR")
	if dictDir == "" {
		return gojieba.NewJieba()
	}

	return gojieba.NewJieba(
		filepath.Join(dictDir, "jieba.dict.utf8"),
		filepath.Join(dictDir, "hmm_model.utf8"),
		filepath.Join(dictDir, "user.dict.utf8"),
		filepath.Join(dictDir, "idf.utf8"),
		filepath.Join(dictDir, "stop_words.utf8"),
	)
}

// EvaluationStatue represents the status of an evaluation task
type EvaluationStatue int

const (
	EvaluationStatuePending EvaluationStatue = iota // Task is waiting to start
	EvaluationStatueRunning                         // Task is in progress
	EvaluationStatueSuccess                         // Task completed successfully
	EvaluationStatueFailed                          // Task failed
)

// EvaluationTask contains information about an evaluation task
type EvaluationTask struct {
	ID              string `json:"id"`                          // Unique task ID
	TenantID        uint64 `json:"tenant_id"`                   // Tenant/Organization ID
	DatasetID       string `json:"dataset_id"`                  // Dataset ID for evaluation
	DatasetFormat   string `json:"dataset_format,omitempty"`    // SugarcaneLit / AgriLit / CropBridge / Stats / default
	KnowledgeBaseID string `json:"knowledge_base_id,omitempty"` // Evaluated knowledge base ID
	VersionTag      string `json:"version_tag,omitempty"`       // Version/tag label for regression diff

	StartTime time.Time        `json:"start_time"`         // Task start time
	EndTime   *time.Time       `json:"end_time,omitempty"` // Task completion time
	Status    EvaluationStatue `json:"status"`             // Current task status
	ErrMsg    string           `json:"err_msg,omitempty"`  // Error message if failed

	Total    int `json:"total,omitempty"`    // Total items to evaluate
	Finished int `json:"finished,omitempty"` // Completed items count
}

// EvaluationRunOptions carries optional CropCanon evaluation metadata and retrieval flags.
type EvaluationRunOptions struct {
	VersionTag    string   `json:"version_tag,omitempty"`
	DatasetFormat string   `json:"dataset_format,omitempty"`
	CropScope     []string `json:"crop_scope,omitempty"`
	AuditMode     bool     `json:"audit_mode,omitempty"`
}

// EvaluationDetail contains detailed evaluation information
type EvaluationDetail struct {
	Task        *EvaluationTask         `json:"task"`                   // Evaluation task info
	Params      *ChatManage             `json:"params"`                 // Evaluation parameters
	Metric      *MetricResult           `json:"metric,omitempty"`       // Evaluation metrics
	CaseResults []*EvaluationCaseResult `json:"case_results,omitempty"` // Per-case pipeline traces and agronomy outcomes
}

// String returns JSON representation of EvaluationTask
func (e *EvaluationTask) String() string {
	b, _ := json.Marshal(e)
	return string(b)
}

// MetricInput contains input data for metric calculation
type MetricInput struct {
	RetrievalGT  [][]int // Ground truth for retrieval
	RetrievalIDs []int   // Retrieved IDs

	GeneratedTexts string // Generated text for evaluation
	GeneratedGT    string // Ground truth text for comparison
}

// MetricResult contains evaluation metrics
type MetricResult struct {
	RetrievalMetrics  RetrievalMetrics  `json:"retrieval_metrics"`          // Retrieval performance metrics
	GenerationMetrics GenerationMetrics `json:"generation_metrics"`         // Text generation quality metrics
	AgronomyMetrics   *AgronomyMetrics  `json:"agronomy_metrics,omitempty"` // CropCanon agronomy bench metrics
}

// AgronomyMetrics holds domain-specific CropCanon evaluation metrics.
type AgronomyMetrics struct {
	CitationVerificationRate   float64 `json:"citation_verification_rate"`    // 引文核验率
	NumericAccuracy            float64 `json:"numeric_accuracy"`              // 数值精确度
	UnanswerableAbstentionRate float64 `json:"unanswerable_abstention_rate"`  // 不可答拒答率
	FalseAbstentionRate        float64 `json:"false_abstention_rate"`         // 误拒答率
	CrossCropContaminationRate float64 `json:"cross_crop_contamination_rate"` // 跨作物污染率
	LatencyP50Ms               float64 `json:"latency_p50_ms"`                // P50 延迟 (ms)
	LatencyP95Ms               float64 `json:"latency_p95_ms"`                // P95 延迟 (ms)
}

// RetrievalMetrics contains metrics for retrieval evaluation
type RetrievalMetrics struct {
	Precision float64 `json:"precision"` // Precision score
	Recall    float64 `json:"recall"`    // Recall score

	NDCG3  float64 `json:"ndcg3"`  // Normalized Discounted Cumulative Gain at 3
	NDCG10 float64 `json:"ndcg10"` // Normalized Discounted Cumulative Gain at 10
	MRR    float64 `json:"mrr"`    // Mean Reciprocal Rank
	MAP    float64 `json:"map"`    // Mean Average Precision
}

// GenerationMetrics contains metrics for text generation evaluation
type GenerationMetrics struct {
	BLEU1 float64 `json:"bleu1"` // BLEU-1 score
	BLEU2 float64 `json:"bleu2"` // BLEU-2 score
	BLEU4 float64 `json:"bleu4"` // BLEU-4 score

	ROUGE1 float64 `json:"rouge1"` // ROUGE-1 score
	ROUGE2 float64 `json:"rouge2"` // ROUGE-2 score
	ROUGEL float64 `json:"rougel"` // ROUGE-L score
}

// EvaluationStageSpan records timing and status of one pipeline stage in an evaluation case.
type EvaluationStageSpan struct {
	Stage      string  `json:"stage"`
	DurationMs float64 `json:"duration_ms"`
	Status     string  `json:"status,omitempty"`
	Detail     string  `json:"detail,omitempty"`
}

// EvaluationRetrievedDoc summarizes a retrieved document chunk in an evaluation case trace.
type EvaluationRetrievedDoc struct {
	KnowledgeID string  `json:"knowledge_id,omitempty"`
	ChunkID     string  `json:"chunk_id,omitempty"`
	CropDomain  string  `json:"crop_domain,omitempty"`
	ParseRisk   bool    `json:"parse_risk,omitempty"`
	Score       float64 `json:"score,omitempty"`
}

// EvaluationPipelineTrace captures the full per-case pipeline execution snapshot.
type EvaluationPipelineTrace struct {
	Stages             []EvaluationStageSpan    `json:"stages"`
	StageOrder         []string                 `json:"stage_order,omitempty"`
	RetrievedDocs      []EvaluationRetrievedDoc `json:"retrieved_docs,omitempty"`
	VerificationStatus string                   `json:"verification_status,omitempty"`
	VerifiedCitations  []string                 `json:"verified_citations,omitempty"`
	Conflicts          []string                 `json:"conflicts,omitempty"`
	TotalLatencyMs     float64                  `json:"total_latency_ms"`
}

// EvaluationCaseResult represents a persistent per-question evaluation outcome.
type EvaluationCaseResult struct {
	ID                    string                  `json:"id" gorm:"primaryKey;column:id"`
	RunID                 string                  `json:"run_id" gorm:"column:run_id"`
	TenantID              uint64                  `json:"tenant_id" gorm:"column:tenant_id"`
	CaseIndex             int                     `json:"case_index" gorm:"column:case_index"`
	CaseID                string                  `json:"case_id" gorm:"column:case_id"`
	CropDomain            string                  `json:"crop_domain" gorm:"column:crop_domain"`
	Question              string                  `json:"question" gorm:"column:question"`
	ExpectedAnswer        string                  `json:"expected_answer" gorm:"column:expected_answer"`
	GeneratedAnswer       string                  `json:"generated_answer" gorm:"column:generated_answer"`
	Unanswerable          bool                    `json:"unanswerable" gorm:"column:unanswerable"`
	Abstained             bool                    `json:"abstained" gorm:"column:abstained"`
	VerificationStatus    string                  `json:"verification_status" gorm:"column:verification_status"`
	CitationVerified      bool                    `json:"citation_verified" gorm:"column:citation_verified"`
	NumericAccurate       bool                    `json:"numeric_accurate" gorm:"column:numeric_accurate"`
	CrossCropContaminated bool                    `json:"cross_crop_contaminated" gorm:"column:cross_crop_contaminated"`
	LatencyMs             float64                 `json:"latency_ms" gorm:"column:latency_ms"`
	PipelineTraceRaw      string                  `json:"-" gorm:"column:pipeline_trace"`
	PipelineTrace         EvaluationPipelineTrace `json:"pipeline_trace" gorm:"-"`
	CreatedAt             time.Time               `json:"created_at" gorm:"column:created_at"`
}

// TableName specifies the database table name for EvaluationCaseResult.
func (EvaluationCaseResult) TableName() string {
	return "evaluation_case_results"
}

// AgronomyMetricsDelta holds exact numeric differences (Target - Base) across agronomy metrics.
type AgronomyMetricsDelta struct {
	CitationVerificationRateDelta   float64 `json:"citation_verification_rate_delta"`
	NumericAccuracyDelta            float64 `json:"numeric_accuracy_delta"`
	UnanswerableAbstentionRateDelta float64 `json:"unanswerable_abstention_rate_delta"`
	FalseAbstentionRateDelta        float64 `json:"false_abstention_rate_delta"`
	CrossCropContaminationRateDelta float64 `json:"cross_crop_contamination_rate_delta"`
	LatencyP50MsDelta               float64 `json:"latency_p50_ms_delta"`
	LatencyP95MsDelta               float64 `json:"latency_p95_ms_delta"`
}

// RetrievalMetricsDelta holds exact numeric differences (Target - Base) across retrieval metrics.
type RetrievalMetricsDelta struct {
	PrecisionDelta float64 `json:"precision_delta"`
	RecallDelta    float64 `json:"recall_delta"`
	NDCG3Delta     float64 `json:"ndcg3_delta"`
	NDCG10Delta    float64 `json:"ndcg10_delta"`
	MRRDelta       float64 `json:"mrr_delta"`
	MAPDelta       float64 `json:"map_delta"`
}

// EvaluationCaseDiff describes per-case regression or improvement between two runs.
type EvaluationCaseDiff struct {
	CaseID                   string  `json:"case_id"`
	Question                 string  `json:"question"`
	BaseVerificationStatus   string  `json:"base_verification_status"`
	TargetVerificationStatus string  `json:"target_verification_status"`
	BaseNumericAccurate      bool    `json:"base_numeric_accurate"`
	TargetNumericAccurate    bool    `json:"target_numeric_accurate"`
	BaseAbstained            bool    `json:"base_abstained"`
	TargetAbstained          bool    `json:"target_abstained"`
	LatencyDeltaMs           float64 `json:"latency_delta_ms"`
	Regressed                bool    `json:"regressed"`
	Improved                 bool    `json:"improved"`
}

// EvaluationComparisonResult represents the cross-version evaluation diff output.
type EvaluationComparisonResult struct {
	BaseRunID          string                `json:"base_run_id"`
	TargetRunID        string                `json:"target_run_id"`
	BaseVersionTag     string                `json:"base_version_tag,omitempty"`
	TargetVersionTag   string                `json:"target_version_tag,omitempty"`
	DatasetID          string                `json:"dataset_id"`
	BaseMetrics        *MetricResult         `json:"base_metrics"`
	TargetMetrics      *MetricResult         `json:"target_metrics"`
	AgronomyDelta      AgronomyMetricsDelta  `json:"agronomy_delta"`
	RetrievalDelta     RetrievalMetricsDelta `json:"retrieval_delta"`
	CaseDiffs          []EvaluationCaseDiff  `json:"case_diffs,omitempty"`
	RegressedCaseCount int                   `json:"regressed_case_count"`
	ImprovedCaseCount  int                   `json:"improved_case_count"`
}

// EvalState represents different stages of evaluation process
type EvalState int

const (
	StateBegin             EvalState = iota // Evaluation started
	StateAfterQaPairs                       // After loading QA pairs
	StateAfterDataset                       // After processing dataset
	StateAfterEmbedding                     // After generating embeddings
	StateAfterVectorSearch                  // After vector search
	StateAfterRerank                        // After reranking
	StateAfterComplete                      // After completion
	StateEnd                                // Evaluation ended
)
