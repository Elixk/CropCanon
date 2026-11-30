package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type quarantinePropKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	knowledge *types.Knowledge
}

func (r *quarantinePropKnowledgeRepo) GetKnowledgeByID(_ context.Context, _ uint64, _ string) (*types.Knowledge, error) {
	return r.knowledge, nil
}

func (r *quarantinePropKnowledgeRepo) UpdateKnowledge(_ context.Context, k *types.Knowledge) error {
	r.knowledge = k
	return nil
}

func (r *quarantinePropKnowledgeRepo) FinalizeSubtask(_ context.Context, _ string) (int, bool, error) {
	return 0, false, nil
}

type quarantinePropKBService struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *quarantinePropKBService) GetKnowledgeBaseByID(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

func (s *quarantinePropKBService) GetKnowledgeBaseByIDOnly(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

type quarantinePropKBRepo struct {
	interfaces.KnowledgeBaseRepository
	kb *types.KnowledgeBase
}

func (r *quarantinePropKBRepo) GetKnowledgeBaseByID(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return r.kb, nil
}

type quarantinePropTenantRepo struct {
	interfaces.TenantRepository
	tenant *types.Tenant
}

func (r *quarantinePropTenantRepo) GetTenantByID(_ context.Context, _ uint64) (*types.Tenant, error) {
	return r.tenant, nil
}

type quarantineChatBase = chat.Chat

type quarantinePropChatModel struct {
	quarantineChatBase
	reply string
}

func (m *quarantinePropChatModel) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: m.reply}, nil
}

type quarantinePropModelService struct {
	interfaces.ModelService
	embedder  embedding.Embedder
	chatModel chat.Chat
}

func (s *quarantinePropModelService) GetEmbeddingModel(_ context.Context, _ string) (embedding.Embedder, error) {
	return s.embedder, nil
}

func (s *quarantinePropModelService) GetChatModel(_ context.Context, _ string) (chat.Chat, error) {
	return s.chatModel, nil
}

type quarantinePropChunkRepo struct {
	interfaces.ChunkRepository
	chunks  map[string]*types.Chunk
	created []*types.Chunk
	updated []*types.Chunk
}

func (r *quarantinePropChunkRepo) CreateChunks(_ context.Context, chunks []*types.Chunk) error {
	for _, c := range chunks {
		cp := *c
		r.chunks[c.ID] = &cp
		r.created = append(r.created, &cp)
	}
	return nil
}

func (r *quarantinePropChunkRepo) UpdateChunk(_ context.Context, c *types.Chunk) error {
	cp := *c
	r.chunks[c.ID] = &cp
	r.updated = append(r.updated, &cp)
	return nil
}

func (r *quarantinePropChunkRepo) GetChunkByID(_ context.Context, _ uint64, id string) (*types.Chunk, error) {
	c := *r.chunks[id]
	return &c, nil
}

func (r *quarantinePropChunkRepo) ListChunksByParentIDs(_ context.Context, _ uint64, _ []string) ([]*types.Chunk, error) {
	return nil, nil
}

type quarantinePropChunkService struct {
	interfaces.ChunkService
	repo     *quarantinePropChunkRepo
	children []*types.Chunk
}

func (s *quarantinePropChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

func (s *quarantinePropChunkService) GetChunkByID(_ context.Context, id string) (*types.Chunk, error) {
	c := *s.repo.chunks[id]
	return &c, nil
}

func (s *quarantinePropChunkService) GetChunkByIDOnly(_ context.Context, id string) (*types.Chunk, error) {
	c := *s.repo.chunks[id]
	return &c, nil
}

func (s *quarantinePropChunkService) ListChunkByParentID(_ context.Context, _ uint64, _ string) ([]*types.Chunk, error) {
	return s.children, nil
}

type quarantinePropRetrieveEngine struct {
	interfaces.RetrieveEngineService
	indexed []*types.IndexInfo
}

func (e *quarantinePropRetrieveEngine) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

func (e *quarantinePropRetrieveEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType, types.KeywordsRetrieverType}
}

func (e *quarantinePropRetrieveEngine) DeleteByChunkIDList(_ context.Context, _ []string, _ int, _ string) error {
	return nil
}

func (e *quarantinePropRetrieveEngine) BatchIndex(
	_ context.Context, _ embedding.Embedder, infos []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.indexed = append(e.indexed, infos...)
	return nil
}

type quarantinePropTaskEnqueuer struct {
	tasks []*asynq.Task
}

func (e *quarantinePropTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{}, nil
}

func newQuarantinedKnowledgeFixture() (*types.Knowledge, *types.KnowledgeBase, *types.Tenant) {
	k := &types.Knowledge{
		ID:              "doc-risk-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-sugarcane",
		Title:           "Scanned Sugarcane Monograph",
		ParseStatus:     types.ParseStatusProcessing,
	}
	_, _ = quarantine.ApplyToKnowledge(k, quarantine.EvaluateFromReadMetadata(map[string]string{
		"parse_risk":          "true",
		"parse_quality_score": "0.32",
		"risk_reasons":        `["page_2:GARBLED:pua_span_garbled"]`,
	}))
	kb := &types.KnowledgeBase{
		ID:               "kb-sugarcane",
		TenantID:         1,
		Type:             types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "embed-1",
		SummaryModelID:   "chat-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		ImageProcessingConfig: types.ImageProcessingConfig{
			ImageVectorEnabled: true,
		},
	}
	tenant := &types.Tenant{
		ID: 1,
		RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{
			RetrieverType:       types.VectorRetrieverType,
			RetrieverEngineType: types.PostgresRetrieverEngineType,
		}}},
	}
	return k, kb, tenant
}

func TestParseRiskTagPropagationImageMultimodal(t *testing.T) {
	knowledge, kb, tenant := newQuarantinedKnowledgeFixture()
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenant.ID)

	// 1. enqueueImageMultimodalTasks propagates TagID="parse_risk" on ImageMultimodalPayload
	enqueuer := &quarantinePropTaskEnqueuer{}
	kSvc := &knowledgeService{task: enqueuer}
	err := kSvc.enqueueImageMultimodalTasks(
		ctx,
		knowledge,
		kb,
		[]docparser.StoredImage{{ServingURL: "local://1/img/page2.jpg"}},
		[]types.ParsedChunk{{ChunkID: "chunk-parent-1", Content: "![](local://1/img/page2.jpg)"}},
		map[string]string{"image_source_type": "embedded"},
	)
	require.NoError(t, err)
	require.Len(t, enqueuer.tasks, 1)
	var enqueuedPayload types.ImageMultimodalPayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &enqueuedPayload))
	require.Equal(t, quarantine.ParseRiskTagID, enqueuedPayload.TagID)

	// 2. indexChunks + indexImageVector propagate TagID="parse_risk" to OCR/Caption IndexInfo,
	//    ImageVector Chunk, AND ImageVector IndexInfo (even if payload.TagID was empty!)
	chunkRepo := &quarantinePropChunkRepo{chunks: map[string]*types.Chunk{}}
	chunkSvc := &quarantinePropChunkService{repo: chunkRepo}
	recEngine := &quarantinePropRetrieveEngine{}
	vecModel := &imageModel{dims: 3}

	imSvc := &ImageMultimodalService{
		chunkService:   chunkSvc,
		modelService:   &quarantinePropModelService{embedder: vecModel},
		kbService:      &quarantinePropKBService{kb: kb},
		knowledgeRepo:  &quarantinePropKnowledgeRepo{knowledge: knowledge},
		tenantRepo:     &quarantinePropTenantRepo{tenant: tenant},
		retrieveEngine: parentChildRetrieveRegistry{engine: recEngine},
	}

	// Simulate an in-flight payload with empty TagID; knowledgeRepo must still enforce parse_risk
	payload := types.ImageMultimodalPayload{
		TenantID:        tenant.ID,
		KnowledgeID:     knowledge.ID,
		KnowledgeBaseID: kb.ID,
		ChunkID:         "chunk-parent-1",
		ImageURL:        "local://1/img/page2.jpg",
	}
	require.Equal(t, quarantine.ParseRiskTagID, imSvc.resolveChunkTagID(ctx, payload))

	ocrChunk := &types.Chunk{
		ID: "chunk-ocr-1", TenantID: tenant.ID, KnowledgeID: knowledge.ID, KnowledgeBaseID: kb.ID,
		TagID: "", ChunkType: types.ChunkTypeImageOCR, Content: "ROC22 yield table",
		ImageInfo: `[{"url":"local://1/img/page2.jpg"}]`, IsEnabled: true,
	}
	capChunk := &types.Chunk{
		ID: "chunk-cap-1", TenantID: tenant.ID, KnowledgeID: knowledge.ID, KnowledgeBaseID: kb.ID,
		TagID: "", ChunkType: types.ChunkTypeImageCaption, Content: "Table of sugarcane sucrose",
		ImageInfo: `[{"url":"local://1/img/page2.jpg"}]`, IsEnabled: true,
	}
	chunkRepo.chunks[ocrChunk.ID] = ocrChunk
	chunkRepo.chunks[capChunk.ID] = capChunk

	out := types.JSONMap{}
	imSvc.indexChunks(ctx, payload, []*types.Chunk{ocrChunk, capChunk}, testPNG(t), out)

	// OCR + Caption + ImageVector = 3 indexed entries, ALL tagged parse_risk
	require.Len(t, recEngine.indexed, 3)
	for _, info := range recEngine.indexed {
		require.Equal(t, quarantine.ParseRiskTagID, info.TagID,
			"multimodal IndexInfo %s (sourceType=%s) leaked empty TagID", info.SourceID, info.SourceType)
	}
	require.Len(t, chunkRepo.created, 1)
	require.Equal(t, types.ChunkTypeImageVector, chunkRepo.created[0].ChunkType)
	require.Equal(t, quarantine.ParseRiskTagID, chunkRepo.created[0].TagID)
}

func TestParseRiskTagPropagationGenerateQuestions(t *testing.T) {
	knowledge, kb, tenant := newQuarantinedKnowledgeFixture()
	parentChunk := &types.Chunk{
		ID: "chunk-text-1", TenantID: tenant.ID, KnowledgeID: knowledge.ID, KnowledgeBaseID: kb.ID,
		TagID: quarantine.ParseRiskTagID, ChunkType: types.ChunkTypeText,
		Content: "ROC22 sugarcane sucrose content reached 14.6%.", IsEnabled: true,
	}
	chunkRepo := &quarantinePropChunkRepo{chunks: map[string]*types.Chunk{parentChunk.ID: parentChunk}}
	recEngine := &quarantinePropRetrieveEngine{}

	svc := &knowledgeService{
		config:         &config.Config{Conversation: &config.ConversationConfig{GenerateQuestionsPrompt: "Generate {{question_count}} questions for {{content}}"}},
		repo:           &quarantinePropKnowledgeRepo{knowledge: knowledge},
		kbService:      &quarantinePropKBService{kb: kb},
		chunkRepo:      chunkRepo,
		tenantRepo:     &quarantinePropTenantRepo{tenant: tenant},
		modelService:   &quarantinePropModelService{embedder: parentChildEmbedder{}, chatModel: &quarantinePropChatModel{reply: "1. What is the sucrose content of ROC22?"}},
		retrieveEngine: parentChildRetrieveRegistry{engine: recEngine},
	}

	payload := types.QuestionGenerationPayload{
		TenantID:        tenant.ID,
		KnowledgeID:     knowledge.ID,
		KnowledgeBaseID: kb.ID,
		ChunkIDs:        []string{parentChunk.ID},
		QuestionCount:   1,
	}
	err := svc.processQuestionGenerationForChunks(context.Background(), nil, payload)
	require.NoError(t, err)
	require.NotEmpty(t, recEngine.indexed)
	for _, info := range recEngine.indexed {
		require.Equal(t, quarantine.ParseRiskTagID, info.TagID,
			"generated question IndexInfo %s leaked without parse_risk TagID", info.SourceID)
	}
}

func TestParseRiskTagPropagationUpdateImageInfoAndUpdateChunkVector(t *testing.T) {
	knowledge, kb, tenant := newQuarantinedKnowledgeFixture()
	parentChunk := &types.Chunk{
		ID: "chunk-text-1", TenantID: tenant.ID, KnowledgeID: knowledge.ID, KnowledgeBaseID: kb.ID,
		TagID: quarantine.ParseRiskTagID, ChunkType: types.ChunkTypeText,
		Content: "Scanned page figure 1", IsEnabled: true,
	}
	require.NoError(t, parentChunk.SetDocumentMetadata(&types.DocumentChunkMetadata{
		GeneratedQuestions: []types.GeneratedQuestion{{ID: "q1", Question: "What does figure 1 show?"}},
	}))

	chunkRepo := &quarantinePropChunkRepo{chunks: map[string]*types.Chunk{parentChunk.ID: parentChunk}}
	chunkSvc := &quarantinePropChunkService{repo: chunkRepo}
	recEngine := &quarantinePropRetrieveEngine{}

	svc := &knowledgeService{
		config:         &config.Config{Conversation: &config.ConversationConfig{GenerateQuestionsPrompt: "Generate {{question_count}} questions for {{content}}"}},
		repo:           &quarantinePropKnowledgeRepo{knowledge: knowledge},
		kbService:      &quarantinePropKBService{kb: kb},
		chunkRepo:      chunkRepo,
		chunkService:   chunkSvc,
		tenantRepo:     &quarantinePropTenantRepo{tenant: tenant},
		modelService:   &quarantinePropModelService{embedder: parentChildEmbedder{}},
		retrieveEngine: parentChildRetrieveRegistry{engine: recEngine},
	}

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenant.ID)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
	ctx = (&access.KBAccess{
		KnowledgeBase:     kb,
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: tenant.ID,
		Permission:        types.OrgRoleEditor,
	}).Context(ctx)

	imageJSON := `[{"original_url":"local://1/img/fig1.png","caption":"Sugarcane stalk height chart","ocr_text":"Height 285 cm"}]`
	err := svc.UpdateImageInfo(ctx, knowledge.ID, parentChunk.ID, imageJSON)
	require.NoError(t, err)

	// Newly created caption and OCR chunks MUST carry TagID="parse_risk"
	require.Len(t, chunkRepo.created, 2)
	for _, created := range chunkRepo.created {
		require.Equal(t, quarantine.ParseRiskTagID, created.TagID,
			"UpdateImageInfo created %s chunk without parse_risk TagID", created.ChunkType)
	}

	// updateChunkVector re-indexes parent + generated question + caption + OCR (4 entries), ALL tagged parse_risk
	require.Len(t, recEngine.indexed, 4)
	for _, info := range recEngine.indexed {
		require.Equal(t, quarantine.ParseRiskTagID, info.TagID,
			"updateChunkVector IndexInfo %s wiped TagID from parse_risk", info.SourceID)
	}
}

func TestParseRiskTagPropagationReindexChunk(t *testing.T) {
	knowledge, kb, tenant := newQuarantinedKnowledgeFixture()
	chunk := &types.Chunk{
		ID: "chunk-text-1", TenantID: tenant.ID, KnowledgeID: knowledge.ID, KnowledgeBaseID: kb.ID,
		TagID: quarantine.ParseRiskTagID, ChunkType: types.ChunkTypeText,
		Content: "Updated garbled sugarcane text", IsEnabled: true,
	}
	require.NoError(t, chunk.SetDocumentMetadata(&types.DocumentChunkMetadata{
		GeneratedQuestions: []types.GeneratedQuestion{{ID: "q1", Question: "Which cultivar was tested?"}},
	}))

	recEngine := &quarantinePropRetrieveEngine{}
	cs := &chunkService{
		kbRepository:   &quarantinePropKBRepo{kb: kb},
		knowledgeRepo:  &quarantinePropKnowledgeRepo{knowledge: knowledge},
		modelService:   &quarantinePropModelService{embedder: parentChildEmbedder{}},
		retrieveEngine: parentChildRetrieveRegistry{engine: recEngine},
	}

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenant.ID)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)

	err := cs.syncChunkIndex(ctx, chunk)
	require.NoError(t, err)
	require.Len(t, recEngine.indexed, 2)
	for _, info := range recEngine.indexed {
		require.Equal(t, quarantine.ParseRiskTagID, info.TagID,
			"chunk.syncChunkIndex IndexInfo %s lost parse_risk TagID", info.SourceID)
	}
	// Ensure retriever import is exercised via direct composite check as well.
	_ = retriever.CreateRetrieveEngineForKB
}
