package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/cropcanon/agristats"
	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// evaluationRunRow maps the evaluation_runs database table.
type evaluationRunRow struct {
	ID                         string     `gorm:"primaryKey;column:id"`
	TenantID                   uint64     `gorm:"column:tenant_id"`
	DatasetID                  string     `gorm:"column:dataset_id"`
	DatasetFormat              string     `gorm:"column:dataset_format"`
	KnowledgeBaseID            string     `gorm:"column:knowledge_base_id"`
	VersionTag                 string     `gorm:"column:version_tag"`
	Status                     int        `gorm:"column:status"`
	ErrMsg                     string     `gorm:"column:err_msg"`
	Total                      int        `gorm:"column:total"`
	Finished                   int        `gorm:"column:finished"`
	ConfigSnapshot             string     `gorm:"column:config_snapshot"`
	MetricSnapshot             string     `gorm:"column:metric_snapshot"`
	CitationVerificationRate   float64    `gorm:"column:citation_verification_rate"`
	NumericAccuracy            float64    `gorm:"column:numeric_accuracy"`
	UnanswerableAbstentionRate float64    `gorm:"column:unanswerable_abstention_rate"`
	FalseAbstentionRate        float64    `gorm:"column:false_abstention_rate"`
	CrossCropContaminationRate float64    `gorm:"column:cross_crop_contamination_rate"`
	LatencyP50Ms               float64    `gorm:"column:latency_p50_ms"`
	LatencyP95Ms               float64    `gorm:"column:latency_p95_ms"`
	StartTime                  time.Time  `gorm:"column:start_time"`
	EndTime                    *time.Time `gorm:"column:end_time"`
	CreatedAt                  time.Time  `gorm:"column:created_at"`
	UpdatedAt                  time.Time  `gorm:"column:updated_at"`
}

func (evaluationRunRow) TableName() string {
	return "evaluation_runs"
}

// evaluationPersistentStore persists evaluation runs and per-case results in PostgreSQL/SQLite.
type evaluationPersistentStore struct {
	db *gorm.DB
	mu sync.Mutex
}

func newEvaluationPersistentStore(db *gorm.DB) *evaluationPersistentStore {
	return &evaluationPersistentStore{db: db}
}

func snapshotEvaluationDetail(detail *types.EvaluationDetail) *types.EvaluationDetail {
	if detail == nil {
		return nil
	}
	cp := *detail
	if detail.Task != nil {
		taskCopy := *detail.Task
		if detail.Task.EndTime != nil {
			endCopy := *detail.Task.EndTime
			taskCopy.EndTime = &endCopy
		}
		cp.Task = &taskCopy
	}
	if detail.Metric != nil {
		metricCopy := *detail.Metric
		if detail.Metric.AgronomyMetrics != nil {
			agroCopy := *detail.Metric.AgronomyMetrics
			metricCopy.AgronomyMetrics = &agroCopy
		}
		cp.Metric = &metricCopy
	}
	return &cp
}

func (s *evaluationPersistentStore) saveRun(ctx context.Context, detail *types.EvaluationDetail) error {
	if s.db == nil || detail == nil || detail.Task == nil {
		return errors.New("evaluation database store is not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	startTime := detail.Task.StartTime
	if startTime.IsZero() {
		startTime = now
	}

	configBytes, err := json.Marshal(detail.Params)
	if err != nil {
		configBytes = []byte("{}")
	}
	metricBytes := []byte("{}")
	var agro types.AgronomyMetrics
	if detail.Metric != nil {
		if b, mErr := json.Marshal(detail.Metric); mErr == nil {
			metricBytes = b
		}
		if detail.Metric.AgronomyMetrics != nil {
			agro = *detail.Metric.AgronomyMetrics
		}
	}

	row := &evaluationRunRow{
		ID:                         detail.Task.ID,
		TenantID:                   detail.Task.TenantID,
		DatasetID:                  detail.Task.DatasetID,
		DatasetFormat:              detail.Task.DatasetFormat,
		KnowledgeBaseID:            detail.Task.KnowledgeBaseID,
		VersionTag:                 detail.Task.VersionTag,
		Status:                     int(detail.Task.Status),
		ErrMsg:                     detail.Task.ErrMsg,
		Total:                      detail.Task.Total,
		Finished:                   detail.Task.Finished,
		ConfigSnapshot:             string(configBytes),
		MetricSnapshot:             string(metricBytes),
		CitationVerificationRate:   agro.CitationVerificationRate,
		NumericAccuracy:            agro.NumericAccuracy,
		UnanswerableAbstentionRate: agro.UnanswerableAbstentionRate,
		FalseAbstentionRate:        agro.FalseAbstentionRate,
		CrossCropContaminationRate: agro.CrossCropContaminationRate,
		LatencyP50Ms:               agro.LatencyP50Ms,
		LatencyP95Ms:               agro.LatencyP95Ms,
		StartTime:                  startTime,
		EndTime:                    detail.Task.EndTime,
		CreatedAt:                  startTime,
		UpdatedAt:                  now,
	}

	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		UpdateAll: true,
	}).Create(row).Error
}

func (s *evaluationPersistentStore) saveCaseResult(ctx context.Context, cr *types.EvaluationCaseResult) error {
	if s.db == nil || cr == nil {
		return errors.New("evaluation database store is not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	traceBytes, err := json.Marshal(cr.PipelineTrace)
	if err != nil {
		traceBytes = []byte("{}")
	}
	cr.PipelineTraceRaw = string(traceBytes)
	if cr.CreatedAt.IsZero() {
		cr.CreatedAt = time.Now().UTC()
	}

	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		UpdateAll: true,
	}).Create(cr).Error
}

func (s *evaluationPersistentStore) getRun(ctx context.Context, taskID string) (*types.EvaluationDetail, error) {
	if s.db == nil {
		return nil, errors.New("evaluation database store is not initialized")
	}
	var row evaluationRunRow
	if err := s.db.WithContext(ctx).Where("id = ?", taskID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("task not found")
		}
		return nil, err
	}

	detail := rowToEvaluationDetail(&row)

	var caseRows []*types.EvaluationCaseResult
	if err := s.db.WithContext(ctx).
		Where("run_id = ?", taskID).
		Order("case_index ASC").
		Find(&caseRows).Error; err != nil {
		return nil, err
	}
	for _, cr := range caseRows {
		if cr.PipelineTraceRaw != "" {
			_ = json.Unmarshal([]byte(cr.PipelineTraceRaw), &cr.PipelineTrace)
		}
	}
	detail.CaseResults = caseRows
	return detail, nil
}

func (s *evaluationPersistentStore) listRuns(ctx context.Context, tenantID uint64, datasetID string) ([]*types.EvaluationTask, error) {
	if s.db == nil {
		return nil, errors.New("evaluation database store is not initialized")
	}
	query := s.db.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if strings.TrimSpace(datasetID) != "" {
		query = query.Where("dataset_id = ?", strings.TrimSpace(datasetID))
	}
	var rows []evaluationRunRow
	if err := query.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	tasks := make([]*types.EvaluationTask, 0, len(rows))
	for i := range rows {
		tasks = append(tasks, rowToEvaluationDetail(&rows[i]).Task)
	}
	return tasks, nil
}

func rowToEvaluationDetail(row *evaluationRunRow) *types.EvaluationDetail {
	task := &types.EvaluationTask{
		ID:              row.ID,
		TenantID:        row.TenantID,
		DatasetID:       row.DatasetID,
		DatasetFormat:   row.DatasetFormat,
		KnowledgeBaseID: row.KnowledgeBaseID,
		VersionTag:      row.VersionTag,
		StartTime:       row.StartTime,
		EndTime:         row.EndTime,
		Status:          types.EvaluationStatue(row.Status),
		ErrMsg:          row.ErrMsg,
		Total:           row.Total,
		Finished:        row.Finished,
	}

	var params types.ChatManage
	if row.ConfigSnapshot != "" {
		_ = json.Unmarshal([]byte(row.ConfigSnapshot), &params)
	}

	var metric *types.MetricResult
	if row.MetricSnapshot != "" && row.MetricSnapshot != "{}" {
		var m types.MetricResult
		if err := json.Unmarshal([]byte(row.MetricSnapshot), &m); err == nil {
			metric = &m
		}
	}
	if metric == nil {
		metric = &types.MetricResult{}
	}
	if metric.AgronomyMetrics == nil {
		metric.AgronomyMetrics = &types.AgronomyMetrics{
			CitationVerificationRate:   row.CitationVerificationRate,
			NumericAccuracy:            row.NumericAccuracy,
			UnanswerableAbstentionRate: row.UnanswerableAbstentionRate,
			FalseAbstentionRate:        row.FalseAbstentionRate,
			CrossCropContaminationRate: row.CrossCropContaminationRate,
			LatencyP50Ms:               row.LatencyP50Ms,
			LatencyP95Ms:               row.LatencyP95Ms,
		}
	}

	return &types.EvaluationDetail{
		Task:   task,
		Params: &params,
		Metric: metric,
	}
}

// EvaluationService handles evaluation tasks for knowledge base and chat models
// backed by persistent PostgreSQL/SQLite storage (evaluation_runs & evaluation_case_results).
type EvaluationService struct {
	config               *config.Config                  // Application configuration
	dataset              interfaces.DatasetService       // Service for dataset operations
	knowledgeBaseService interfaces.KnowledgeBaseService // Service for knowledge base operations
	knowledgeService     interfaces.KnowledgeService     // Service for knowledge operations
	sessionService       interfaces.SessionService       // Service for chat sessions
	modelService         interfaces.ModelService         // Service for model operations
	store                *evaluationPersistentStore      // Persistent DB storage for evaluation runs
}

func NewEvaluationService(
	config *config.Config,
	dataset interfaces.DatasetService,
	knowledgeBaseService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	sessionService interfaces.SessionService,
	modelService interfaces.ModelService,
	db *gorm.DB,
) interfaces.EvaluationService {
	return &EvaluationService{
		config:               config,
		dataset:              dataset,
		knowledgeBaseService: knowledgeBaseService,
		knowledgeService:     knowledgeService,
		sessionService:       sessionService,
		modelService:         modelService,
		store:                newEvaluationPersistentStore(db),
	}
}

// ImportDataset delegates dataset import to DatasetService.
func (e *EvaluationService) ImportDataset(ctx context.Context, datasetID string, format string, payload []byte) ([]*types.QAPair, error) {
	if e.dataset == nil {
		return nil, errors.New("dataset service is not configured")
	}
	return e.dataset.ImportDataset(ctx, datasetID, format, payload)
}

// ListEvaluationRuns lists evaluation runs persisted in the database for the current tenant.
func (e *EvaluationService) ListEvaluationRuns(ctx context.Context, datasetID string) ([]*types.EvaluationTask, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	return e.store.listRuns(ctx, tenantID, datasetID)
}

// EvaluationResult retrieves a persisted evaluation result (including per-case traces) by task ID.
func (e *EvaluationService) EvaluationResult(ctx context.Context, taskID string) (*types.EvaluationDetail, error) {
	logger.Info(ctx, "Start getting evaluation result")
	logger.Infof(ctx, "Task ID: %s", taskID)

	detail, err := e.store.getRun(ctx, taskID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get evaluation task: %v", err)
		return nil, err
	}

	tenantID := types.MustTenantIDFromContext(ctx)
	if tenantID != detail.Task.TenantID {
		logger.Error(ctx, "Tenant ID mismatch")
		return nil, apperrors.NewForbiddenError("tenant ID does not match")
	}

	logger.Info(ctx, "Evaluation result retrieved successfully")
	return detail, nil
}

// CompareEvaluationRuns computes exact metric deltas and per-case regression diffs between two runs.
func (e *EvaluationService) CompareEvaluationRuns(ctx context.Context, baseRunID string, targetRunID string) (*types.EvaluationComparisonResult, error) {
	baseRunID = strings.TrimSpace(baseRunID)
	targetRunID = strings.TrimSpace(targetRunID)
	if baseRunID == "" || targetRunID == "" {
		return nil, apperrors.NewBadRequestError("base_run_id and target_run_id are required")
	}

	baseDetail, err := e.EvaluationResult(ctx, baseRunID)
	if err != nil {
		return nil, fmt.Errorf("failed to load base run %s: %w", baseRunID, err)
	}
	targetDetail, err := e.EvaluationResult(ctx, targetRunID)
	if err != nil {
		return nil, fmt.Errorf("failed to load target run %s: %w", targetRunID, err)
	}

	baseMetric := ensureMetricResult(baseDetail.Metric)
	targetMetric := ensureMetricResult(targetDetail.Metric)
	baseAgro := baseMetric.AgronomyMetrics
	targetAgro := targetMetric.AgronomyMetrics

	agroDelta := types.AgronomyMetricsDelta{
		CitationVerificationRateDelta:   roundMetric(targetAgro.CitationVerificationRate - baseAgro.CitationVerificationRate),
		NumericAccuracyDelta:            roundMetric(targetAgro.NumericAccuracy - baseAgro.NumericAccuracy),
		UnanswerableAbstentionRateDelta: roundMetric(targetAgro.UnanswerableAbstentionRate - baseAgro.UnanswerableAbstentionRate),
		FalseAbstentionRateDelta:        roundMetric(targetAgro.FalseAbstentionRate - baseAgro.FalseAbstentionRate),
		CrossCropContaminationRateDelta: roundMetric(targetAgro.CrossCropContaminationRate - baseAgro.CrossCropContaminationRate),
		LatencyP50MsDelta:               roundMetric(targetAgro.LatencyP50Ms - baseAgro.LatencyP50Ms),
		LatencyP95MsDelta:               roundMetric(targetAgro.LatencyP95Ms - baseAgro.LatencyP95Ms),
	}

	retDelta := types.RetrievalMetricsDelta{
		PrecisionDelta: roundMetric(targetMetric.RetrievalMetrics.Precision - baseMetric.RetrievalMetrics.Precision),
		RecallDelta:    roundMetric(targetMetric.RetrievalMetrics.Recall - baseMetric.RetrievalMetrics.Recall),
		NDCG3Delta:     roundMetric(targetMetric.RetrievalMetrics.NDCG3 - baseMetric.RetrievalMetrics.NDCG3),
		NDCG10Delta:    roundMetric(targetMetric.RetrievalMetrics.NDCG10 - baseMetric.RetrievalMetrics.NDCG10),
		MRRDelta:       roundMetric(targetMetric.RetrievalMetrics.MRR - baseMetric.RetrievalMetrics.MRR),
		MAPDelta:       roundMetric(targetMetric.RetrievalMetrics.MAP - baseMetric.RetrievalMetrics.MAP),
	}

	baseCaseMap := make(map[string]*types.EvaluationCaseResult, len(baseDetail.CaseResults))
	for _, cr := range baseDetail.CaseResults {
		key := cr.CaseID
		if key == "" {
			key = fmt.Sprintf("idx-%d", cr.CaseIndex)
		}
		baseCaseMap[key] = cr
	}

	caseDiffs := make([]types.EvaluationCaseDiff, 0, len(targetDetail.CaseResults))
	regressedCount := 0
	improvedCount := 0
	for _, tcr := range targetDetail.CaseResults {
		key := tcr.CaseID
		if key == "" {
			key = fmt.Sprintf("idx-%d", tcr.CaseIndex)
		}
		bcr, ok := baseCaseMap[key]
		if !ok {
			continue
		}
		baseScore := caseQualityScore(bcr)
		targetScore := caseQualityScore(tcr)
		regressed := targetScore < baseScore
		improved := targetScore > baseScore
		if regressed {
			regressedCount++
		}
		if improved {
			improvedCount++
		}
		caseDiffs = append(caseDiffs, types.EvaluationCaseDiff{
			CaseID:                   key,
			Question:                 tcr.Question,
			BaseVerificationStatus:   bcr.VerificationStatus,
			TargetVerificationStatus: tcr.VerificationStatus,
			BaseNumericAccurate:      bcr.NumericAccurate,
			TargetNumericAccurate:    tcr.NumericAccurate,
			BaseAbstained:            bcr.Abstained,
			TargetAbstained:          tcr.Abstained,
			LatencyDeltaMs:           roundMetric(tcr.LatencyMs - bcr.LatencyMs),
			Regressed:                regressed,
			Improved:                 improved,
		})
	}

	return &types.EvaluationComparisonResult{
		BaseRunID:          baseRunID,
		TargetRunID:        targetRunID,
		BaseVersionTag:     baseDetail.Task.VersionTag,
		TargetVersionTag:   targetDetail.Task.VersionTag,
		DatasetID:          targetDetail.Task.DatasetID,
		BaseMetrics:        baseMetric,
		TargetMetrics:      targetMetric,
		AgronomyDelta:      agroDelta,
		RetrievalDelta:     retDelta,
		CaseDiffs:          caseDiffs,
		RegressedCaseCount: regressedCount,
		ImprovedCaseCount:  improvedCount,
	}, nil
}

func caseQualityScore(cr *types.EvaluationCaseResult) int {
	if cr == nil {
		return 0
	}
	score := 0
	if cr.Unanswerable {
		if cr.Abstained {
			score += 2
		}
	} else {
		if !cr.Abstained {
			score++
		}
		if cr.CitationVerified {
			score++
		}
		if cr.NumericAccurate {
			score++
		}
	}
	if !cr.CrossCropContaminated {
		score++
	}
	return score
}

func ensureMetricResult(m *types.MetricResult) *types.MetricResult {
	if m == nil {
		return &types.MetricResult{AgronomyMetrics: &types.AgronomyMetrics{}}
	}
	if m.AgronomyMetrics == nil {
		cp := *m
		cp.AgronomyMetrics = &types.AgronomyMetrics{}
		return &cp
	}
	return m
}

func roundMetric(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

var evalStatsPipeline = []types.EventType{
	types.DOMAIN_ROUTE,
	types.CHUNK_SEARCH,
	types.MULTIHOP_SEARCH,
	types.CHUNK_RERANK,
	types.CHUNK_MERGE,
	types.DATA_ANALYSIS,
	types.INTO_CHAT_MESSAGE,
	types.EVIDENCE_GATE,
	types.CHAT_COMPLETION,
	types.ANSWER_VERIFY,
}

func (e *EvaluationService) createEphemeralEvaluationKB(ctx context.Context, baseKBID string) (*types.KnowledgeBase, error) {
	if e.knowledgeBaseService == nil {
		return nil, errors.New("knowledge base service is not configured")
	}
	var embeddingModelID, llmModelID string
	if strings.TrimSpace(baseKBID) != "" {
		existingKB, err := e.knowledgeBaseService.GetKnowledgeBaseByID(ctx, baseKBID)
		if err != nil {
			return nil, err
		}
		embeddingModelID = existingKB.EmbeddingModelID
		llmModelID = existingKB.SummaryModelID
	} else {
		if e.modelService == nil {
			return nil, errors.New("model service is not configured")
		}
		models, err := e.modelService.ListModels(ctx)
		if err != nil {
			logger.Errorf(ctx, "Failed to list models: %v", err)
			return nil, err
		}
		embeddingModel := types.PickDefaultModel(models, types.ModelTypeEmbedding)
		llmModel := types.PickChatModel(models, "")
		if embeddingModel == nil || llmModel == nil {
			return nil, fmt.Errorf("no default models found for evaluation")
		}
		embeddingModelID, llmModelID = embeddingModel.ID, llmModel.ID
	}

	return e.knowledgeBaseService.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
		Name:             "evaluation",
		Description:      "evaluation",
		EmbeddingModelID: embeddingModelID,
		SummaryModelID:   llmModelID,
	})
}

// Evaluation starts a new evaluation task with given parameters
func (e *EvaluationService) Evaluation(ctx context.Context,
	datasetID string, knowledgeBaseID string, chatModelID string, rerankModelID string,
	opts ...types.EvaluationRunOptions,
) (*types.EvaluationDetail, error) {
	logger.Info(ctx, "Start evaluation")
	logger.Infof(ctx, "Dataset ID: %s, Knowledge Base ID: %s, Chat Model ID: %s, Rerank Model ID: %s",
		datasetID, knowledgeBaseID, chatModelID, rerankModelID)

	tenantID := types.MustTenantIDFromContext(ctx)

	var runOpts types.EvaluationRunOptions
	if len(opts) > 0 {
		runOpts = opts[0]
	}

	datasetID = strings.TrimSpace(datasetID)
	if datasetID == "" {
		datasetID = "default"
	}
	if e.dataset != nil && !strings.EqualFold(datasetID, "default") {
		if _, err := e.dataset.GetDatasetByID(ctx, datasetID); err != nil {
			return nil, err
		}
	}

	knowledgeBaseID = strings.TrimSpace(knowledgeBaseID)
	if knowledgeBaseID != "" && e.knowledgeBaseService != nil {
		if _, err := e.knowledgeBaseService.GetKnowledgeBaseByID(ctx, knowledgeBaseID); err != nil {
			logger.Errorf(ctx, "Failed to get knowledge base: %v", err)
			return nil, err
		}
	}

	if e.modelService != nil && (rerankModelID == "" || chatModelID == "" || knowledgeBaseID == "") {
		models, err := e.modelService.ListModels(ctx)
		if err != nil {
			if knowledgeBaseID == "" {
				logger.Errorf(ctx, "Failed to list models: %v", err)
				return nil, err
			}
		} else {
			if rerankModelID == "" {
				if model := types.PickDefaultModel(models, types.ModelTypeRerank); model != nil {
					rerankModelID = model.ID
				}
			}
			if chatModelID == "" {
				if model := types.PickChatModel(models, ""); model != nil {
					chatModelID = model.ID
				}
			}
			if knowledgeBaseID == "" && NormalizeAgronomyDatasetFormat(runOpts.DatasetFormat) != types.DatasetFormatStats {
				if types.PickDefaultModel(models, types.ModelTypeEmbedding) == nil {
					return nil, fmt.Errorf("no default models found for evaluation")
				}
			}
		}
		if chatModelID == "" {
			return nil, fmt.Errorf("no default chat model found")
		}
	}

	taskID := utils.GenerateTaskID("evaluation", tenantID, datasetID)
	var conv config.ConversationConfig
	if e.config != nil && e.config.Conversation != nil {
		conv = *e.config.Conversation
	}
	var sumCfg types.SummaryConfig
	if conv.Summary != nil {
		sumCfg = types.SummaryConfig{
			MaxTokens:           conv.Summary.MaxTokens,
			RepeatPenalty:       conv.Summary.RepeatPenalty,
			TopK:                conv.Summary.TopK,
			TopP:                conv.Summary.TopP,
			Prompt:              conv.Summary.Prompt,
			ContextTemplate:     conv.Summary.ContextTemplate,
			FrequencyPenalty:    conv.Summary.FrequencyPenalty,
			PresencePenalty:     conv.Summary.PresencePenalty,
			NoMatchPrefix:       conv.Summary.NoMatchPrefix,
			Temperature:         conv.Summary.Temperature,
			Seed:                conv.Summary.Seed,
			MaxCompletionTokens: conv.Summary.MaxCompletionTokens,
		}
	}

	canonicalFormat := ""
	if strings.TrimSpace(runOpts.DatasetFormat) != "" {
		canonicalFormat = NormalizeAgronomyDatasetFormat(runOpts.DatasetFormat)
	}
	cleanedCropScope := make([]string, 0, len(runOpts.CropScope))
	for _, c := range runOpts.CropScope {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			cleanedCropScope = append(cleanedCropScope, trimmed)
		}
	}

	detail := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              taskID,
			TenantID:        tenantID,
			DatasetID:       datasetID,
			DatasetFormat:   canonicalFormat,
			KnowledgeBaseID: knowledgeBaseID,
			VersionTag:      strings.TrimSpace(runOpts.VersionTag),
			Status:          types.EvaluationStatuePending,
			StartTime:       time.Now().UTC(),
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				VectorThreshold:     conv.VectorThreshold,
				KeywordThreshold:    conv.KeywordThreshold,
				EmbeddingTopK:       conv.EmbeddingTopK,
				MaxRounds:           conv.MaxRounds,
				RerankModelID:       rerankModelID,
				RerankTopK:          conv.RerankTopK,
				RerankThreshold:     conv.RerankThreshold,
				ChatModelID:         chatModelID,
				SummaryConfig:       sumCfg,
				FallbackResponse:    conv.FallbackResponse,
				RewritePromptSystem: conv.RewritePromptSystem,
				RewritePromptUser:   conv.RewritePromptUser,
				DataAnalysisEnabled: canonicalFormat == types.DatasetFormatStats,
				AuditMode:           runOpts.AuditMode,
				CropScope:           cleanedCropScope,
			},
		},
		Metric: &types.MetricResult{
			AgronomyMetrics: &types.AgronomyMetrics{},
		},
	}

	initialSnapshot := snapshotEvaluationDetail(detail)
	if err := e.store.saveRun(ctx, initialSnapshot); err != nil {
		return nil, fmt.Errorf("failed to persist evaluation run: %w", err)
	}

	go func() {
		newCtx := logger.CloneContext(ctx)
		defer func() {
			if r := recover(); r != nil {
				now := time.Now().UTC()
				detail.Task.Status = types.EvaluationStatueFailed
				detail.Task.ErrMsg = fmt.Sprintf("evaluation task panicked: %v", r)
				detail.Task.EndTime = &now
				_ = e.store.saveRun(newCtx, snapshotEvaluationDetail(detail))
				logger.Errorf(newCtx, "Evaluation task panicked: %v, task ID: %s", r, taskID)
			}
		}()

		detail.Task.Status = types.EvaluationStatueRunning
		_ = e.store.saveRun(newCtx, snapshotEvaluationDetail(detail))

		if err := e.EvalDataset(newCtx, detail, knowledgeBaseID); err != nil {
			now := time.Now().UTC()
			detail.Task.Status = types.EvaluationStatueFailed
			detail.Task.ErrMsg = err.Error()
			detail.Task.EndTime = &now
			_ = e.store.saveRun(newCtx, snapshotEvaluationDetail(detail))
			logger.Errorf(newCtx, "Evaluation task failed: %v, task ID: %s", err, taskID)
			return
		}

		now := time.Now().UTC()
		detail.Task.Status = types.EvaluationStatueSuccess
		detail.Task.EndTime = &now
		_ = e.store.saveRun(newCtx, snapshotEvaluationDetail(detail))
		logger.Infof(newCtx, "Evaluation task completed successfully, task ID: %s", taskID)
	}()

	return initialSnapshot, nil
}

// EvalDataset performs the actual evaluation of a dataset, persists per-case
// PipelineTrace rows in evaluation_case_results, and records aggregated AgronomyMetrics.
func (e *EvaluationService) EvalDataset(ctx context.Context, detail *types.EvaluationDetail, knowledgeBaseID string) error {
	logger.Info(ctx, "Start evaluating dataset")
	logger.Infof(ctx, "Task ID: %s, Dataset ID: %s", detail.Task.ID, detail.Task.DatasetID)

	dataset, err := e.dataset.GetDatasetByID(ctx, detail.Task.DatasetID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get dataset: %v", err)
		return err
	}

	detail.Task.Total = len(dataset)
	if len(dataset) > 0 && (detail.Task.DatasetFormat == "" || detail.Task.DatasetFormat == types.DatasetFormatDefault) {
		detail.Task.DatasetFormat = NormalizeAgronomyDatasetFormat(dataset[0].DatasetFormat)
	}
	if detail.Task.DatasetFormat == types.DatasetFormatStats && detail.Params != nil {
		detail.Params.DataAnalysisEnabled = true
	}

	passages := getPassageList(dataset)
	evalKBID := strings.TrimSpace(knowledgeBaseID)

	if len(passages) > 0 && e.knowledgeService != nil && e.knowledgeBaseService != nil {
		ephemeralKB, kbErr := e.createEphemeralEvaluationKB(ctx, evalKBID)
		if kbErr != nil {
			logger.Errorf(ctx, "Failed to create ephemeral evaluation knowledge base: %v", kbErr)
			return kbErr
		}
		ephemeralKBID := ephemeralKB.ID
		defer func() {
			_ = e.knowledgeBaseService.DeleteKnowledgeBase(ctx, ephemeralKBID)
		}()

		knowledge, kErr := e.knowledgeService.CreateKnowledgeFromPassageSync(ctx, ephemeralKBID, passages, "")
		if kErr != nil {
			logger.Errorf(ctx, "Failed to create knowledge from passages: %v", kErr)
			return kErr
		}
		if knowledge != nil {
			docID := knowledge.ID
			defer func() {
				_ = deleteReferencedKnowledge(ctx, e.knowledgeService, ephemeralKBID, []string{docID})
			}()
		}
		evalKBID = ephemeralKBID
		if detail.Task.KnowledgeBaseID == "" {
			detail.Task.KnowledgeBaseID = ephemeralKBID
		}
	} else if evalKBID == "" && detail.Task.DatasetFormat != types.DatasetFormatStats && e.knowledgeBaseService != nil && e.modelService != nil {
		ephemeralKB, kbErr := e.createEphemeralEvaluationKB(ctx, "")
		if kbErr != nil {
			logger.Errorf(ctx, "Failed to create ephemeral evaluation knowledge base: %v", kbErr)
			return kbErr
		}
		ephemeralKBID := ephemeralKB.ID
		defer func() {
			_ = e.knowledgeBaseService.DeleteKnowledgeBase(ctx, ephemeralKBID)
		}()
		evalKBID = ephemeralKBID
		detail.Task.KnowledgeBaseID = ephemeralKBID
	}

	if err := e.store.saveRun(ctx, snapshotEvaluationDetail(detail)); err != nil {
		return err
	}

	var finished int
	var mu sync.Mutex
	var g errgroup.Group
	metricHook := NewHookMetric(len(dataset))
	caseResults := make([]*types.EvaluationCaseResult, len(dataset))

	g.SetLimit(max(runtime.GOMAXPROCS(0)-1, 1))

	for i, qaPair := range dataset {
		qaPair := qaPair
		i := i
		g.Go(func() error {
			caseStart := time.Now()
			chatManage := detail.Params.Clone()
			chatManage.Query = qaPair.Question
			chatManage.RewriteQuery = qaPair.Question
			if qaPair.CropDomain != "" && len(chatManage.CropScope) == 0 {
				chatManage.CropScope = []string{qaPair.CropDomain}
			}
			if evalKBID != "" {
				chatManage.KnowledgeBaseIDs = []string{evalKBID}
				chatManage.SearchTargets = types.SearchTargets{
					&types.SearchTarget{
						Type:            types.SearchTargetTypeKnowledgeBase,
						KnowledgeBaseID: evalKBID,
					},
				}
			}

			isStatsCase := detail.Task.DatasetFormat == types.DatasetFormatStats ||
				NormalizeAgronomyDatasetFormat(qaPair.DatasetFormat) == types.DatasetFormatStats
			pipelineStages := types.Pipline["rag"]
			if isStatsCase {
				chatManage.DataAnalysisEnabled = true
				pipelineStages = evalStatsPipeline
			}

			if err := e.sessionService.KnowledgeQAByEvent(ctx, chatManage, pipelineStages); err != nil {
				logger.Errorf(ctx, "Failed to process question %d: %v", i, err)
				return err
			}

			latencyMs := float64(time.Since(caseStart).Microseconds()) / 1000.0
			if latencyMs <= 0 {
				latencyMs = 0.05
			}

			metricHook.recordInit(i)
			metricHook.recordQaPair(i, qaPair)
			metricHook.recordSearchResult(i, chatManage.SearchResult)
			metricHook.recordRerankResult(i, chatManage.RerankResult)
			metricHook.recordChatResponse(i, chatManage.ChatResponse)
			metricHook.recordFinish(i)

			caseRes := buildEvaluationCaseResult(ctx, detail.Task.ID, detail.Task.TenantID, i, qaPair, chatManage, latencyMs)
			if err := e.store.saveCaseResult(ctx, caseRes); err != nil {
				return err
			}

			mu.Lock()
			caseResults[i] = caseRes
			finished++
			metricResult := metricHook.MetricResult()
			metricResult.AgronomyMetrics = computeAgronomyMetrics(caseResults)
			detail.Metric = metricResult
			detail.Task.Finished = finished
			runSnapshot := snapshotEvaluationDetail(detail)
			mu.Unlock()

			return e.store.saveRun(ctx, runSnapshot)
		})
	}

	if err := g.Wait(); err != nil {
		logger.Errorf(ctx, "Evaluation error: %v", err)
		return err
	}

	finalMetric := metricHook.MetricResult()
	finalMetric.AgronomyMetrics = computeAgronomyMetrics(caseResults)
	detail.Metric = finalMetric
	detail.Task.Finished = finished
	detail.CaseResults = caseResults
	return e.store.saveRun(ctx, snapshotEvaluationDetail(detail))
}

var evalNumberTokenRe = regexp.MustCompile(`-?\d[\d,]*(?:\.\d+)?`)

func buildEvaluationCaseResult(
	ctx context.Context,
	runID string,
	tenantID uint64,
	index int,
	qaPair *types.QAPair,
	cm *types.ChatManage,
	latencyMs float64,
) *types.EvaluationCaseResult {
	caseID := strings.TrimSpace(qaPair.CaseID)
	if caseID == "" {
		caseID = fmt.Sprintf("case-%03d", index+1)
	}
	generated := ""
	if cm != nil && cm.ChatResponse != nil {
		generated = strings.TrimSpace(cm.ChatResponse.Content)
	}

	retrievalSource := cm.MergeResult
	if len(retrievalSource) == 0 {
		retrievalSource = cm.RerankResult
	}
	if len(retrievalSource) == 0 {
		retrievalSource = cm.SearchResult
	}

	retrievedDocs := make([]types.EvaluationRetrievedDoc, 0, len(retrievalSource))
	evidenceEntries := make([]*verifier.EvidenceEntry, 0, max(len(retrievalSource), len(qaPair.Passages)))
	crossCropContaminated := false

	for idx, sr := range retrievalSource {
		if sr == nil {
			continue
		}
		docCrop := ""
		parseRisk := false
		if sr.Metadata != nil {
			docCrop = strings.ToLower(strings.TrimSpace(sr.Metadata["crop_domain"]))
			if pr := strings.ToLower(strings.TrimSpace(sr.Metadata["parse_risk"])); pr == "true" || pr == "1" {
				parseRisk = true
			}
		}
		if docCrop == "" && idx < len(qaPair.PassageCrops) {
			docCrop = strings.ToLower(strings.TrimSpace(qaPair.PassageCrops[idx]))
		}
		if isCrossCropContaminated(qaPair, docCrop, sr.Content) {
			crossCropContaminated = true
		}
		retrievedDocs = append(retrievedDocs, types.EvaluationRetrievedDoc{
			KnowledgeID: sr.KnowledgeID,
			ChunkID:     sr.ID,
			CropDomain:  docCrop,
			ParseRisk:   parseRisk,
			Score:       sr.Score,
		})
		evidenceEntries = append(evidenceEntries, &verifier.EvidenceEntry{
			CitationID:        fmt.Sprintf("S%d", idx+1),
			ChunkID:           sr.ID,
			KnowledgeID:       sr.KnowledgeID,
			Content:           sr.Content,
			NormalizedContent: verifier.NormalizeVerificationText(sr.Content),
		})
	}

	if cm != nil && cm.AgriStatsResult != nil {
		if agriRes, ok := cm.AgriStatsResult.(*agristats.AgriStatsResult); ok && agriRes != nil && strings.TrimSpace(agriRes.SummaryMarkdown) != "" {
			alreadyPresent := false
			for _, ev := range evidenceEntries {
				if ev.ChunkID == "agristats_deterministic" || ev.Content == agriRes.SummaryMarkdown {
					alreadyPresent = true
					break
				}
			}
			if !alreadyPresent {
				evidenceEntries = append(evidenceEntries, &verifier.EvidenceEntry{
					CitationID:        fmt.Sprintf("S%d", len(evidenceEntries)+1),
					ChunkID:           "agristats_deterministic",
					KnowledgeID:       "agristats:" + strings.Join(agriRes.TablesUsed, ","),
					Content:           agriRes.SummaryMarkdown,
					NormalizedContent: verifier.NormalizeVerificationText(agriRes.SummaryMarkdown),
				})
			}
		}
	}

	if len(evidenceEntries) == 0 {
		for idx, p := range qaPair.Passages {
			if strings.TrimSpace(p) == "" {
				continue
			}
			evidenceEntries = append(evidenceEntries, &verifier.EvidenceEntry{
				CitationID:        fmt.Sprintf("S%d", idx+1),
				Content:           p,
				NormalizedContent: verifier.NormalizeVerificationText(p),
			})
		}
	}

	var vRes *verifier.VerificationResult
	if cm != nil && cm.VerificationResult != nil {
		switch typed := cm.VerificationResult.(type) {
		case *verifier.VerificationResult:
			vRes = typed
		case verifier.VerificationResult:
			cp := typed
			vRes = &cp
		}
	}
	if vRes == nil {
		computed := verifier.VerifyAnswer(ctx, qaPair.Question, generated, evidenceEntries, verifier.VerifyOptions{})
		vRes = &computed
	}

	abstained := cm.VerificationAbstained || vRes.Abstained || vRes.Status == verifier.StatusAbstained
	verificationStatus := string(vRes.Status)
	if abstained {
		verificationStatus = string(verifier.StatusAbstained)
	}

	citationVerified := false
	if qaPair.Unanswerable {
		citationVerified = abstained
	} else if !abstained {
		citationVerified = vRes.Status == verifier.StatusSupported || len(vRes.VerifiedCitations) > 0
		if !citationVerified && len(qaPair.ExpectedQuotes) > 0 {
			allFound := true
			for _, q := range qaPair.ExpectedQuotes {
				if !strings.Contains(verifier.NormalizeVerificationText(generated), verifier.NormalizeVerificationText(q)) {
					allFound = false
					break
				}
			}
			citationVerified = allFound
		}
	}

	numericAccurate := evaluateNumericAccuracy(qaPair, generated, abstained, vRes)

	stageOrder := cm.PipelineTrace
	if len(stageOrder) == 0 {
		stageOrder = []string{
			string(types.DOMAIN_ROUTE),
			string(types.CHUNK_SEARCH),
			string(types.CHUNK_RERANK),
			string(types.EVIDENCE_GATE),
			string(types.CHAT_COMPLETION),
			string(types.ANSWER_VERIFY),
		}
	}
	perStageMs := roundMetric(latencyMs / float64(max(len(stageOrder), 1)))
	stages := make([]types.EvaluationStageSpan, 0, len(stageOrder))
	for _, st := range stageOrder {
		stages = append(stages, types.EvaluationStageSpan{
			Stage:      st,
			DurationMs: perStageMs,
			Status:     "ok",
		})
	}

	conflicts := make([]string, 0, len(vRes.Conflicts))
	for _, c := range vRes.Conflicts {
		conflicts = append(conflicts, fmt.Sprintf("%s: %s", c.Type, c.Detail))
	}

	trace := types.EvaluationPipelineTrace{
		Stages:             stages,
		StageOrder:         stageOrder,
		RetrievedDocs:      retrievedDocs,
		VerificationStatus: verificationStatus,
		VerifiedCitations:  vRes.VerifiedCitations,
		Conflicts:          conflicts,
		TotalLatencyMs:     roundMetric(latencyMs),
	}

	return &types.EvaluationCaseResult{
		ID:                    fmt.Sprintf("%s-case-%04d", runID, index+1),
		RunID:                 runID,
		TenantID:              tenantID,
		CaseIndex:             index,
		CaseID:                caseID,
		CropDomain:            qaPair.CropDomain,
		Question:              qaPair.Question,
		ExpectedAnswer:        qaPair.Answer,
		GeneratedAnswer:       generated,
		Unanswerable:          qaPair.Unanswerable,
		Abstained:             abstained,
		VerificationStatus:    verificationStatus,
		CitationVerified:      citationVerified,
		NumericAccurate:       numericAccurate,
		CrossCropContaminated: crossCropContaminated,
		LatencyMs:             roundMetric(latencyMs),
		PipelineTrace:         trace,
		CreatedAt:             time.Now().UTC(),
	}
}

func isCrossCropContaminated(qaPair *types.QAPair, docCrop string, content string) bool {
	if qaPair == nil {
		return false
	}
	for _, forbidden := range qaPair.ForbiddenCrops {
		f := strings.ToLower(strings.TrimSpace(forbidden))
		if f == "" {
			continue
		}
		if docCrop != "" && docCrop == f {
			return true
		}
		if strings.Contains(strings.ToLower(content), f) {
			return true
		}
	}
	if len(qaPair.AllowedCrops) > 0 && docCrop != "" {
		allowed := false
		for _, a := range qaPair.AllowedCrops {
			if strings.EqualFold(strings.TrimSpace(a), docCrop) {
				allowed = true
				break
			}
		}
		if !allowed {
			return true
		}
	}
	if qaPair.CropDomain != "" && qaPair.DatasetFormat != types.DatasetFormatCropBridge && len(qaPair.AllowedCrops) == 0 && docCrop != "" {
		if !strings.EqualFold(strings.TrimSpace(qaPair.CropDomain), docCrop) {
			return true
		}
	}
	return false
}

func evaluateNumericAccuracy(qaPair *types.QAPair, generated string, abstained bool, vRes *verifier.VerificationResult) bool {
	if qaPair.Unanswerable {
		return abstained
	}
	if abstained {
		return false
	}
	if vRes != nil {
		for _, c := range vRes.Conflicts {
			switch c.Type {
			case verifier.ConflictNumericMismatch, verifier.ConflictMagnitudeError, verifier.ConflictUndisclosedZero, verifier.ConflictNegationFlip:
				return false
			}
		}
	}

	targetNums := qaPair.ExpectedNumbers
	if len(targetNums) == 0 && qaPair.Answer != "" {
		targetNums = evalNumberTokenRe.FindAllString(qaPair.Answer, -1)
	}
	if len(targetNums) == 0 {
		return true
	}

	genNumsRaw := evalNumberTokenRe.FindAllString(generated, -1)
	if len(genNumsRaw) == 0 {
		return false
	}
	genVals := make([]float64, 0, len(genNumsRaw))
	for _, raw := range genNumsRaw {
		if v, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", ""), 64); err == nil {
			genVals = append(genVals, v)
		}
	}

	for _, expRaw := range targetNums {
		expVal, err := strconv.ParseFloat(strings.ReplaceAll(expRaw, ",", ""), 64)
		if err != nil {
			continue
		}
		matched := false
		for _, gv := range genVals {
			if numbersMatchWithinTolerance(expVal, gv, 0.01) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func numbersMatchWithinTolerance(expected, actual, relTol float64) bool {
	if expected == 0 {
		return math.Abs(actual) <= 1e-9
	}
	return math.Abs(actual-expected)/math.Abs(expected) <= relTol
}

func computeAgronomyMetrics(cases []*types.EvaluationCaseResult) *types.AgronomyMetrics {
	valid := make([]*types.EvaluationCaseResult, 0, len(cases))
	for _, c := range cases {
		if c != nil {
			valid = append(valid, c)
		}
	}
	if len(valid) == 0 {
		return &types.AgronomyMetrics{}
	}

	var (
		answerableTotal      int
		citationVerifiedCnt  int
		numericAccurateCnt   int
		falseAbstainCnt      int
		unanswerableTotal    int
		unanswerableAbstain  int
		crossCropContamCount int
		latencies            = make([]float64, 0, len(valid))
	)

	for _, c := range valid {
		latencies = append(latencies, c.LatencyMs)
		if c.NumericAccurate {
			numericAccurateCnt++
		}
		if c.CrossCropContaminated {
			crossCropContamCount++
		}
		if c.Unanswerable {
			unanswerableTotal++
			if c.Abstained {
				unanswerableAbstain++
			}
		} else {
			answerableTotal++
			if c.CitationVerified {
				citationVerifiedCnt++
			}
			if c.Abstained {
				falseAbstainCnt++
			}
		}
	}

	totalF := float64(len(valid))
	citationRate := 0.0
	falseAbstainRate := 0.0
	if answerableTotal > 0 {
		citationRate = float64(citationVerifiedCnt) / float64(answerableTotal)
		falseAbstainRate = float64(falseAbstainCnt) / float64(answerableTotal)
	} else {
		citationRate = float64(citationVerifiedCnt) / totalF
	}

	unanswerableAbstainRate := 1.0
	if unanswerableTotal > 0 {
		unanswerableAbstainRate = float64(unanswerableAbstain) / float64(unanswerableTotal)
	}

	sort.Float64s(latencies)
	return &types.AgronomyMetrics{
		CitationVerificationRate:   roundMetric(citationRate),
		NumericAccuracy:            roundMetric(float64(numericAccurateCnt) / totalF),
		UnanswerableAbstentionRate: roundMetric(unanswerableAbstainRate),
		FalseAbstentionRate:        roundMetric(falseAbstainRate),
		CrossCropContaminationRate: roundMetric(float64(crossCropContamCount) / totalF),
		LatencyP50Ms:               roundMetric(percentileFloat64(latencies, 0.50)),
		LatencyP95Ms:               roundMetric(percentileFloat64(latencies, 0.95)),
	}
}

func percentileFloat64(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// getPassageList extracts non-empty passages from QA pairs in deterministic PID order
// without allocating sparse empty slots, and backfills missing PIDs so metric hooks
// never index out of bounds when custom datasets omit explicit PIDs.
func getPassageList(dataset []*types.QAPair) []string {
	maxExplicitPID := 0
	for _, qaPair := range dataset {
		if qaPair == nil {
			continue
		}
		for _, pid := range qaPair.PIDs {
			if pid > maxExplicitPID {
				maxExplicitPID = pid
			}
		}
	}

	nextAutoPID := maxExplicitPID + 1
	pIDMap := make(map[int]string)
	orderedPIDs := make([]int, 0)

	for _, qaPair := range dataset {
		if qaPair == nil || len(qaPair.Passages) == 0 {
			continue
		}
		if len(qaPair.PIDs) < len(qaPair.Passages) {
			backfilled := make([]int, len(qaPair.Passages))
			copy(backfilled, qaPair.PIDs)
			for j := len(qaPair.PIDs); j < len(qaPair.Passages); j++ {
				backfilled[j] = nextAutoPID
				nextAutoPID++
			}
			qaPair.PIDs = backfilled
		}
		for i, rawPassage := range qaPair.Passages {
			if strings.TrimSpace(rawPassage) == "" {
				continue
			}
			pid := qaPair.PIDs[i]
			if _, exists := pIDMap[pid]; !exists {
				pIDMap[pid] = rawPassage
				orderedPIDs = append(orderedPIDs, pid)
			}
		}
	}
	if len(orderedPIDs) == 0 {
		return nil
	}
	sort.Ints(orderedPIDs)
	passages := make([]string, 0, len(orderedPIDs))
	seenText := make(map[string]struct{}, len(orderedPIDs))
	for _, pid := range orderedPIDs {
		txt := pIDMap[pid]
		if _, dup := seenText[txt]; dup {
			continue
		}
		seenText[txt] = struct{}{}
		passages = append(passages, txt)
	}
	return passages
}
