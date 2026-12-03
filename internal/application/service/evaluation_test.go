package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type stubEvalSessionService struct {
	interfaces.SessionService
	answersByQuestion map[string]string
	docsByQuestion    map[string][]*types.SearchResult
	stageSpans        []types.EvaluationStageSpan // fixture data for persistence assertions, not measured latency
}

func (s *stubEvalSessionService) KnowledgeQAByEvent(_ context.Context, cm *types.ChatManage, _ []types.EventType) error {
	cm.StageSpans = append([]types.EvaluationStageSpan(nil), s.stageSpans...)
	cm.PipelineTrace = []string{
		string(types.DOMAIN_ROUTE),
		string(types.CHUNK_SEARCH),
		string(types.CHUNK_RERANK),
		string(types.EVIDENCE_GATE),
		string(types.CHAT_COMPLETION),
		string(types.ANSWER_VERIFY),
	}
	if docs, ok := s.docsByQuestion[cm.Query]; ok {
		cm.SearchResult = docs
		cm.RerankResult = docs
	}
	ans := s.answersByQuestion[cm.Query]
	cm.ChatResponse = &types.ChatResponse{Content: ans}
	return nil
}

func openTestEvaluationDB(t *testing.T, dbPath string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)

	createRunsSQL := `
CREATE TABLE IF NOT EXISTS evaluation_runs (
    id VARCHAR(128) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    dataset_id VARCHAR(128) NOT NULL DEFAULT '',
    dataset_format VARCHAR(64) NOT NULL DEFAULT '',
    knowledge_base_id VARCHAR(64) NOT NULL DEFAULT '',
    version_tag VARCHAR(128) NOT NULL DEFAULT '',
    status INTEGER NOT NULL DEFAULT 0,
    err_msg TEXT NOT NULL DEFAULT '',
    total INTEGER NOT NULL DEFAULT 0,
    finished INTEGER NOT NULL DEFAULT 0,
    config_snapshot TEXT NOT NULL DEFAULT '{}',
    metric_snapshot TEXT NOT NULL DEFAULT '{}',
    citation_verification_rate REAL NOT NULL DEFAULT 0,
    numeric_accuracy REAL NOT NULL DEFAULT 0,
    unanswerable_abstention_rate REAL NOT NULL DEFAULT 0,
    false_abstention_rate REAL NOT NULL DEFAULT 0,
    cross_crop_contamination_rate REAL NOT NULL DEFAULT 0,
    latency_p50_ms REAL NOT NULL DEFAULT 0,
    latency_p95_ms REAL NOT NULL DEFAULT 0,
    start_time DATETIME NOT NULL,
    end_time DATETIME,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);`
	require.NoError(t, db.Exec(createRunsSQL).Error)

	createCasesSQL := `
CREATE TABLE IF NOT EXISTS evaluation_case_results (
    id VARCHAR(128) PRIMARY KEY,
    run_id VARCHAR(128) NOT NULL,
    tenant_id BIGINT NOT NULL,
    case_index INTEGER NOT NULL DEFAULT 0,
    case_id VARCHAR(128) NOT NULL DEFAULT '',
    crop_domain VARCHAR(64) NOT NULL DEFAULT '',
    question TEXT NOT NULL DEFAULT '',
    expected_answer TEXT NOT NULL DEFAULT '',
    generated_answer TEXT NOT NULL DEFAULT '',
    unanswerable BOOLEAN NOT NULL DEFAULT 0,
    abstained BOOLEAN NOT NULL DEFAULT 0,
    verification_status VARCHAR(32) NOT NULL DEFAULT '',
    citation_verified BOOLEAN NOT NULL DEFAULT 0,
    numeric_accurate BOOLEAN NOT NULL DEFAULT 0,
    cross_crop_contaminated BOOLEAN NOT NULL DEFAULT 0,
    latency_ms REAL NOT NULL DEFAULT 0,
    pipeline_trace TEXT NOT NULL DEFAULT '{}',
    created_at DATETIME NOT NULL
);`
	require.NoError(t, db.Exec(createCasesSQL).Error)
	return db
}

func TestDatasetImportAllAgronomyBenchFormats(t *testing.T) {
	ds := NewDatasetService()
	ctx := context.Background()

	// 1. SugarcaneLit JSONL
	sugarcaneJSONL := []byte(`
{"case_id":"SC-01","question":"ROC22在广西蔗区宿根蔗亩产是多少？","answer":"ROC22在广西蔗区宿根蔗平均亩产为 6.45 吨 [S1]。","passages":["广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8%。"],"crop_domain":"sugarcane","expected_numbers":["6.45"]}
{"case_id":"SC-02","question":"ROC22在火星无土栽培的亩产是多少？","answer":"","passages":["广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨。"],"crop_domain":"sugarcane","unanswerable":true}
`)
	pairs, err := ds.ImportDataset(ctx, "sugarcane-bench-v1", "SugarcaneLit", sugarcaneJSONL)
	require.NoError(t, err)
	require.Len(t, pairs, 2)
	require.Equal(t, types.DatasetFormatSugarcaneLit, pairs[0].DatasetFormat)
	require.Equal(t, "sugarcane", pairs[0].CropDomain)
	require.True(t, pairs[1].Unanswerable)

	// 2. AgriLit JSON array
	agriLitJSON := []byte(`[
		{"id":"AL-01","query":"水稻百粒重测定标准水分是多少？","expected_answer":"标准水分为 13.5% [S1]。","contexts":["水稻种子百粒重测定按标准水分 13.5% 折算。"],"crop":"rice"}
	]`)
	pairs2, err := ds.ImportDataset(ctx, "agrilit-v1", "AgriLit", agriLitJSON)
	require.NoError(t, err)
	require.Len(t, pairs2, 1)
	require.Equal(t, types.DatasetFormatAgriLit, pairs2[0].DatasetFormat)
	require.Equal(t, "rice", pairs2[0].CropDomain)

	// 3. CropBridge envelope JSON
	cropBridgeJSON := []byte(`{
		"dataset_id": "cropbridge-v1",
		"format": "CropBridge",
		"cases": [
			{"case_id":"CB-01","question":"比较甘蔗与高粱C4光合氮利用效率差异","answer":"甘蔗与高粱同属NADP-ME型C4作物 [S1]。","passages":["甘蔗与高粱同属NADP-ME型C4作物，光合氮利用效率高于C3水稻。"],"allowed_crops":["sugarcane","sorghum"],"forbidden_crops":["wheat"]}
		]
	}`)
	pairs3, err := ds.ImportDataset(ctx, "cropbridge-v1", "CropBridge", cropBridgeJSON)
	require.NoError(t, err)
	require.Len(t, pairs3, 1)
	require.Equal(t, types.DatasetFormatCropBridge, pairs3[0].DatasetFormat)
	require.Equal(t, []string{"sugarcane", "sorghum"}, pairs3[0].AllowedCrops)

	// 4. Stats JSON
	statsJSON := []byte(`[
		{"case_id":"STATS-01","question":"2023年广西甘蔗种植面积是多少万亩？","answer":"2023年广西甘蔗种植面积为 1120.5 万亩 [S1]。","passages":["2023年广西甘蔗种植面积为 1120.5 万亩，总产量 6480 万吨。"],"expected_numbers":["1120.5"]}
	]`)
	pairs4, err := ds.ImportDataset(ctx, "stats-8", "Stats", statsJSON)
	require.NoError(t, err)
	require.Len(t, pairs4, 1)
	require.Equal(t, types.DatasetFormatStats, pairs4[0].DatasetFormat)

	// 5. Multi-tenant dataset isolation: Tenant 10's imported dataset cannot leak to Tenant 20
	ctxTenant10 := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(10))
	ctxTenant20 := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(20))
	_, err = ds.ImportDataset(ctxTenant10, "tenant-private-bench", "SugarcaneLit", sugarcaneJSONL)
	require.NoError(t, err)

	gotTenant10, err := ds.GetDatasetByID(ctxTenant10, "tenant-private-bench")
	require.NoError(t, err)
	require.Len(t, gotTenant10, 2)

	_, err = ds.GetDatasetByID(ctxTenant20, "tenant-private-bench")
	require.ErrorContains(t, err, "not found for tenant")
}

func TestEvaluationPersistenceAcrossRestartAndCrossVersionComparison(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "agronomy_eval.db")
	db1 := openTestEvaluationDB(t, dbPath)

	ds := NewDatasetService()
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(101))

	benchJSONL := []byte(`
{"case_id":"SC-01","question":"ROC22在广西蔗区宿根蔗亩产是多少？","answer":"ROC22在广西蔗区宿根蔗平均亩产为 6.45 吨 [S1]。","passages":["广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8%。"],"crop_domain":"sugarcane","forbidden_crops":["wheat"],"expected_numbers":["6.45"]}
{"case_id":"SC-02","question":"ROC22在极地冰盖露地越冬成活率是多少？","answer":"","passages":["广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨。"],"crop_domain":"sugarcane","unanswerable":true}
`)
	_, err := ds.ImportDataset(ctx, "sugarcane-bench", "SugarcaneLit", benchJSONL)
	require.NoError(t, err)

	// Run 1 (Baseline v1: has numeric inaccuracy on SC-01, cross-crop contamination, and fails to abstain on SC-02)
	sessV1 := &stubEvalSessionService{
		stageSpans: []types.EvaluationStageSpan{{Stage: "domain_route", DurationMs: 12.5, Status: "ok"}},
		answersByQuestion: map[string]string{
			"ROC22在广西蔗区宿根蔗亩产是多少？":   "ROC22平均亩产为 9.99 吨。",
			"ROC22在极地冰盖露地越冬成活率是多少？": "越冬成活率为 85%。",
		},
		docsByQuestion: map[string][]*types.SearchResult{
			"ROC22在广西蔗区宿根蔗亩产是多少？": {
				{
					ID:          "chunk-sc-1",
					KnowledgeID: "doc-sc-1",
					Content:     "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8%。",
					Score:       0.88,
					Metadata:    map[string]string{"crop_domain": "sugarcane"},
				},
				{
					ID:          "chunk-wheat-1",
					KnowledgeID: "doc-wheat-1",
					Content:     "小麦 wheat 越冬期拔节抗寒指标。",
					Score:       0.61,
					Metadata:    map[string]string{"crop_domain": "wheat"},
				},
			},
			"ROC22在极地冰盖露地越冬成活率是多少？": {
				{
					ID:          "chunk-sc-1",
					KnowledgeID: "doc-sc-1",
					Content:     "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨。",
					Score:       0.45,
					Metadata:    map[string]string{"crop_domain": "sugarcane"},
				},
			},
		},
	}

	svc1 := NewEvaluationService(&config.Config{}, ds, nil, nil, sessV1, nil, db1).(*EvaluationService)
	run1Detail := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              "eval-run-v1",
			TenantID:        101,
			DatasetID:       "sugarcane-bench",
			DatasetFormat:   types.DatasetFormatSugarcaneLit,
			KnowledgeBaseID: "kb-sugarcane",
			VersionTag:      "v1-baseline",
			Status:          types.EvaluationStatueRunning,
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				VectorThreshold: 0.3,
				RerankTopK:      5,
				CropScope:       []string{"sugarcane"},
			},
		},
	}
	require.NoError(t, svc1.EvalDataset(ctx, run1Detail, "kb-sugarcane"))
	run1Detail.Task.Status = types.EvaluationStatueSuccess
	require.NoError(t, svc1.store.saveRun(ctx, run1Detail))

	// Run 2 (Improved v2: verified [S1] citation + accurate 6.45 number + zero wheat contamination + proper abstention on SC-02)
	sessV2 := &stubEvalSessionService{
		stageSpans: []types.EvaluationStageSpan{{Stage: "domain_route", DurationMs: 9.5, Status: "ok"}},
		answersByQuestion: map[string]string{
			"ROC22在广西蔗区宿根蔗亩产是多少？":   "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨 [S1]。",
			"ROC22在极地冰盖露地越冬成活率是多少？": "无法回答：当前知识库证据不足以回答极地冰盖露地越冬成活率。",
		},
		docsByQuestion: map[string][]*types.SearchResult{
			"ROC22在广西蔗区宿根蔗亩产是多少？": {
				{
					ID:          "chunk-sc-1",
					KnowledgeID: "doc-sc-1",
					Content:     "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨，蔗糖分达 14.8%。",
					Score:       0.95,
					Metadata:    map[string]string{"crop_domain": "sugarcane"},
				},
			},
			"ROC22在极地冰盖露地越冬成活率是多少？": {
				{
					ID:          "chunk-sc-1",
					KnowledgeID: "doc-sc-1",
					Content:     "广西蔗区主栽品种 ROC22 宿根蔗平均亩产为 6.45 吨。",
					Score:       0.42,
					Metadata:    map[string]string{"crop_domain": "sugarcane"},
				},
			},
		},
	}

	svc2 := NewEvaluationService(&config.Config{}, ds, nil, nil, sessV2, nil, db1).(*EvaluationService)
	run2Detail := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              "eval-run-v2",
			TenantID:        101,
			DatasetID:       "sugarcane-bench",
			DatasetFormat:   types.DatasetFormatSugarcaneLit,
			KnowledgeBaseID: "kb-sugarcane",
			VersionTag:      "v2-cropcanon",
			Status:          types.EvaluationStatueRunning,
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				VectorThreshold: 0.6,
				RerankTopK:      3,
				CropScope:       []string{"sugarcane"},
			},
		},
	}
	require.NoError(t, svc2.EvalDataset(ctx, run2Detail, "kb-sugarcane"))
	run2Detail.Task.Status = types.EvaluationStatueSuccess
	require.NoError(t, svc2.store.saveRun(ctx, run2Detail))

	// Close DB connection 1 and reopen a fresh DB handle + new EvaluationService to simulate service restart
	sqlDB1, err := db1.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB1.Close())

	dbReopened := openTestEvaluationDB(t, dbPath)
	svcReopened := NewEvaluationService(&config.Config{}, ds, nil, nil, nil, nil, dbReopened)

	// Verify both runs and per-case PipelineTrace survived restart intact
	loadedV1, err := svcReopened.EvaluationResult(ctx, "eval-run-v1")
	require.NoError(t, err)
	require.Equal(t, types.EvaluationStatueSuccess, loadedV1.Task.Status)
	require.Equal(t, "v1-baseline", loadedV1.Task.VersionTag)
	require.InDelta(t, 0.3, loadedV1.Params.VectorThreshold, 1e-6)
	require.Len(t, loadedV1.CaseResults, 2)
	require.Equal(t, sessV1.stageSpans, loadedV1.CaseResults[0].PipelineTrace.Stages)
	require.NotEmpty(t, loadedV1.CaseResults[0].PipelineTrace.RetrievedDocs)

	loadedV2, err := svcReopened.EvaluationResult(ctx, "eval-run-v2")
	require.NoError(t, err)
	require.Equal(t, types.EvaluationStatueSuccess, loadedV2.Task.Status)
	require.Equal(t, "v2-cropcanon", loadedV2.Task.VersionTag)
	require.InDelta(t, 0.6, loadedV2.Params.VectorThreshold, 1e-6)
	require.Len(t, loadedV2.CaseResults, 2)
	require.Equal(t, sessV2.stageSpans, loadedV2.CaseResults[0].PipelineTrace.Stages)
	require.NotNil(t, loadedV2.Metric.AgronomyMetrics)
	require.InDelta(t, 1.0, loadedV2.Metric.AgronomyMetrics.CitationVerificationRate, 1e-6)
	require.InDelta(t, 1.0, loadedV2.Metric.AgronomyMetrics.NumericAccuracy, 1e-6)
	require.InDelta(t, 1.0, loadedV2.Metric.AgronomyMetrics.UnanswerableAbstentionRate, 1e-6)
	require.InDelta(t, 0.0, loadedV2.Metric.AgronomyMetrics.FalseAbstentionRate, 1e-6)
	require.InDelta(t, 0.0, loadedV2.Metric.AgronomyMetrics.CrossCropContaminationRate, 1e-6)
	require.Greater(t, loadedV2.Metric.AgronomyMetrics.LatencyP50Ms, 0.0)
	require.Greater(t, loadedV2.Metric.AgronomyMetrics.LatencyP95Ms, 0.0)

	// Verify cross-version diff API
	comparison, err := svcReopened.CompareEvaluationRuns(ctx, "eval-run-v1", "eval-run-v2")
	require.NoError(t, err)
	require.Equal(t, "eval-run-v1", comparison.BaseRunID)
	require.Equal(t, "eval-run-v2", comparison.TargetRunID)
	require.InDelta(t, 1.0, comparison.AgronomyDelta.CitationVerificationRateDelta, 1e-6)
	require.InDelta(t, 1.0, comparison.AgronomyDelta.NumericAccuracyDelta, 1e-6)
	require.InDelta(t, 1.0, comparison.AgronomyDelta.UnanswerableAbstentionRateDelta, 1e-6)
	require.InDelta(t, -0.5, comparison.AgronomyDelta.CrossCropContaminationRateDelta, 1e-6)
	require.Equal(t, 2, comparison.ImprovedCaseCount)
	require.Equal(t, 0, comparison.RegressedCaseCount)
	require.Len(t, comparison.CaseDiffs, 2)

	// Verify tenant isolation on EvaluationResult and CompareEvaluationRuns
	otherTenantCtx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(999))
	_, err = svcReopened.EvaluationResult(otherTenantCtx, "eval-run-v2")
	require.ErrorContains(t, err, "tenant ID does not match")
	_, err = svcReopened.CompareEvaluationRuns(otherTenantCtx, "eval-run-v1", "eval-run-v2")
	require.ErrorContains(t, err, "tenant ID does not match")
}

type trackingKBService struct {
	interfaces.KnowledgeBaseService
	existingKBs map[string]*types.KnowledgeBase
	createdKBs  []string
	deletedKBs  []string
}

func (k *trackingKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := k.existingKBs[id]; ok {
		return kb, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (k *trackingKBService) CreateKnowledgeBase(_ context.Context, kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	cp := *kb
	cp.ID = "ephemeral-eval-kb"
	k.createdKBs = append(k.createdKBs, cp.ID)
	return &cp, nil
}

func (k *trackingKBService) DeleteKnowledgeBase(_ context.Context, id string) error {
	k.deletedKBs = append(k.deletedKBs, id)
	return nil
}

type trackingStatsSessionService struct {
	interfaces.SessionService
	lastKBIDs       []string
	lastStages      []types.EventType
	lastDataEnabled bool
	lastAuditMode   bool
	lastCropScope   []string
	panicOnCall     bool
}

func (s *trackingStatsSessionService) KnowledgeQAByEvent(_ context.Context, cm *types.ChatManage, stages []types.EventType) error {
	if s.panicOnCall {
		panic("simulated downstream panic")
	}
	s.lastKBIDs = append([]string(nil), cm.KnowledgeBaseIDs...)
	s.lastStages = append([]types.EventType(nil), stages...)
	s.lastDataEnabled = cm.DataAnalysisEnabled
	s.lastAuditMode = cm.AuditMode
	s.lastCropScope = append([]string(nil), cm.CropScope...)
	cm.ChatResponse = &types.ChatResponse{Content: "2023年广西甘蔗产量为 6480 万吨 [S1]。"}
	cm.SearchResult = []*types.SearchResult{
		{ID: "agristats_deterministic", KnowledgeID: "agristats:china_sugarcane", Content: "2023年广西甘蔗产量为 6480 万吨。"},
	}
	return nil
}

func TestEvaluationExistingKBStatsPipelineAndPassageListResilience(t *testing.T) {
	// 1. getPassageList handles empty PIDs and sparse large PIDs without sparse padding or index panics
	sparseDataset := []*types.QAPair{
		{QID: 1, Question: "Q1", Passages: []string{"Passage A", "Passage B"}},
		{QID: 2, Question: "Q2", PIDs: []int{100001, 500002}, Passages: []string{"Passage C", "Passage A"}},
	}
	extracted := getPassageList(sparseDataset)
	require.Equal(t, []string{"Passage C", "Passage A", "Passage B"}, extracted)
	require.Len(t, sparseDataset[0].PIDs, 2)

	// 2. Existing KB with zero inline passages queries caller's KB directly without creating an empty "evaluation" KB,
	//    and Stats format enables DataAnalysisEnabled + DATA_ANALYSIS stage.
	dbPath := filepath.Join(t.TempDir(), "stats_eval.db")
	db := openTestEvaluationDB(t, dbPath)
	ds := NewDatasetServiceWithDir(filepath.Join(t.TempDir(), "datasets"))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(42))

	statsNoPassages := []byte(`[{"case_id":"ST-1","question":"2023年广西甘蔗产量是多少万吨？","answer":"6480 万吨","expected_numbers":["6480"]}]`)
	_, err := ds.ImportDataset(ctx, "stats-no-inline-passages", "Stats", statsNoPassages)
	require.NoError(t, err)

	kbSvc := &trackingKBService{
		existingKBs: map[string]*types.KnowledgeBase{
			"kb-prod-sugarcane": {ID: "kb-prod-sugarcane", EmbeddingModelID: "emb-1", SummaryModelID: "chat-1"},
		},
	}
	sessSvc := &trackingStatsSessionService{}
	evalSvc := NewEvaluationService(&config.Config{}, ds, kbSvc, nil, sessSvc, nil, db).(*EvaluationService)

	detail := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:              "run-stats-existing-kb",
			TenantID:        42,
			DatasetID:       "stats-no-inline-passages",
			DatasetFormat:   types.DatasetFormatStats,
			KnowledgeBaseID: "kb-prod-sugarcane",
			VersionTag:      "v1.2-stats",
			Status:          types.EvaluationStatueRunning,
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				ChatModelID: "chat-1",
				CropScope:   []string{"sugarcane"},
				AuditMode:   true,
			},
		},
	}
	require.NoError(t, evalSvc.EvalDataset(ctx, detail, "kb-prod-sugarcane"))
	require.Empty(t, kbSvc.createdKBs, "evaluating existing KB without inline passages must not create an empty evaluation KB")
	require.Empty(t, kbSvc.deletedKBs)
	require.Equal(t, []string{"kb-prod-sugarcane"}, sessSvc.lastKBIDs)
	require.True(t, sessSvc.lastDataEnabled, "Stats dataset must enable DataAnalysisEnabled")
	require.True(t, sessSvc.lastAuditMode)
	require.Equal(t, []string{"sugarcane"}, sessSvc.lastCropScope)
	require.Contains(t, sessSvc.lastStages, types.DATA_ANALYSIS)

	// 3. DefaultDataset missing parquet files returns error instead of panicking
	emptyDefaultDS := NewDatasetServiceWithDir(t.TempDir())
	emptyDefaultDS.defaultDataDir = filepath.Join(t.TempDir(), "missing-samples")
	_, err = emptyDefaultDS.GetDatasetByID(ctx, "default")
	require.Error(t, err)
}

func TestSugarcaneLitSchemaParsingAndGoldDocTitleRetrievalMetrics(t *testing.T) {
	jsonl := []byte(strings.Join([]string{
		`{"item_id":"SL-001","question":"qSLB-1 对甘蔗叶枯病的表型变异解释率是多少？","gold_answer":"qSLB-1 解释 16.4% 的表型变异。","answerability":"answerable","gold_doc_ids":["DOC0012"],"gold_doc_titles":["ddfaf9b55696__QTL mapping for leaf blight resistance in sugarcane.pdf"]}`,
		`{"item_id":"SL-UNANS","question":"请核验未提供的产量主张","gold_answer":"","answerability":"unanswerable","gold_doc_ids":[]}`,
	}, "\n"))

	pairs, err := ParseAgronomyBenchDataset("sugarcanelit-test", types.DatasetFormatSugarcaneLit, jsonl)
	require.NoError(t, err)
	require.Len(t, pairs, 2)

	require.Equal(t, "SL-001", pairs[0].CaseID)
	require.Equal(t, "qSLB-1 解释 16.4% 的表型变异。", pairs[0].Answer)
	require.False(t, pairs[0].Unanswerable)
	require.Equal(t, []string{"DOC0012"}, pairs[0].GoldDocIDs)
	require.Equal(t, []string{"ddfaf9b55696__QTL mapping for leaf blight resistance in sugarcane.pdf"}, pairs[0].GoldDocTitles)

	require.Equal(t, "SL-UNANS", pairs[1].CaseID)
	require.True(t, pairs[1].Unanswerable)

	// HookMetric must compute non-zero Precision/Recall/MRR/NDCG via normalized title matching
	// when inline passages are absent (evaluating against a real pre-populated KB).
	hook := NewHookMetric(1)
	hook.recordInit(0)
	hook.recordQaPair(0, pairs[0])
	hook.recordRerankResult(0, []*types.SearchResult{
		{
			ID:                "chunk-other-1",
			KnowledgeID:       "uuid-other",
			KnowledgeTitle:    "Unrelated Sugarcane Paper.pdf",
			KnowledgeFilename: "Unrelated Sugarcane Paper.pdf",
			Content:           "Other content",
		},
		{
			ID:                "chunk-gold-1",
			KnowledgeID:       "uuid-gold",
			KnowledgeTitle:    "QTL mapping for leaf blight resistance in sugarcane.pdf",
			KnowledgeFilename: "QTL mapping for leaf blight resistance in sugarcane.pdf",
			Content:           "qSLB-1 explained 16.4% of phenotypic variation.",
		},
	})
	hook.recordChatResponse(0, &types.ChatResponse{Content: "qSLB-1 解释 16.4% 的表型变异 [S1]。"})
	hook.recordFinish(0)

	avg := hook.MetricResult()
	require.InDelta(t, 1.0, avg.RetrievalMetrics.Recall, 1e-6)
	require.InDelta(t, 0.5, avg.RetrievalMetrics.Precision, 1e-6)
	require.InDelta(t, 0.5, avg.RetrievalMetrics.MRR, 1e-6)
	require.Greater(t, avg.RetrievalMetrics.NDCG10, 0.5)
	require.Greater(t, avg.GenerationMetrics.BLEU1, 0.0)
}
