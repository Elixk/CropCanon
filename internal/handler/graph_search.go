package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/graphinsights"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// GraphSearchHandler exposes a read-only JSON view of one authorized KB graph.
type GraphSearchHandler struct {
	kbHandler           *KnowledgeBaseHandler
	service             interfaces.GraphSearchService
	graphRepo           interfaces.GraphSearchRepository
	evidenceRepo        interfaces.GraphSearchEvidenceRepository
	louvainOnce         sync.Once
	louvainCache        *graphinsights.LouvainCache
	louvainComputeCount atomic.Int64
	analyzeLouvain      func(graphinsights.GraphSnapshot, float64) graphinsights.LouvainInsightsReport
}

// NewGraphSearchHandler reuses the standard KB access resolver.
func NewGraphSearchHandler(kbHandler *KnowledgeBaseHandler, service interfaces.GraphSearchService) *GraphSearchHandler {
	return &GraphSearchHandler{kbHandler: kbHandler, service: service}
}

// NewGraphSearchHandlerWithRepo constructs GraphSearchHandler with direct graph
// and evidence repositories so AnalyzeAgronomicInsights can load tenant-verified
// KB graph snapshots when inline nodes/edges are omitted.
func NewGraphSearchHandlerWithRepo(
	kbHandler *KnowledgeBaseHandler,
	service interfaces.GraphSearchService,
	graphRepo interfaces.GraphSearchRepository,
	evidenceRepo interfaces.GraphSearchEvidenceRepository,
) *GraphSearchHandler {
	return &GraphSearchHandler{
		kbHandler:    kbHandler,
		service:      service,
		graphRepo:    graphRepo,
		evidenceRepo: evidenceRepo,
	}
}

// WithGraphRepository attaches a GraphSearchRepository to an existing handler.
func (h *GraphSearchHandler) WithGraphRepository(repo interfaces.GraphSearchRepository) *GraphSearchHandler {
	h.graphRepo = repo
	return h
}

// WithEvidenceRepository attaches a GraphSearchEvidenceRepository to an existing handler.
func (h *GraphSearchHandler) WithEvidenceRepository(repo interfaces.GraphSearchEvidenceRepository) *GraphSearchHandler {
	h.evidenceRepo = repo
	return h
}

// WithLouvainAnalyzer overrides the Louvain community analyzer callback (defaulting
// to graphinsights.AnalyzeLouvainInsights). Intended for tests observing compute counts.
func (h *GraphSearchHandler) WithLouvainAnalyzer(
	fn func(graphinsights.GraphSnapshot, float64) graphinsights.LouvainInsightsReport,
) *GraphSearchHandler {
	h.analyzeLouvain = fn
	return h
}

// WithLouvainCacheCapacity configures a custom bounded Louvain cache capacity.
func (h *GraphSearchHandler) WithLouvainCacheCapacity(capacity int) *GraphSearchHandler {
	h.louvainOnce.Do(func() {
		h.louvainCache = graphinsights.NewLouvainCache(capacity)
	})
	return h
}

// LouvainComputeCount returns how many times Louvain community analysis ran on
// cache misses (skipping incremental PPR requests and cache hits).
func (h *GraphSearchHandler) LouvainComputeCount() int64 {
	return h.louvainComputeCount.Load()
}

// LouvainCacheHits returns how many Louvain requests were served from cache.
func (h *GraphSearchHandler) LouvainCacheHits() int64 {
	return h.getLouvainCache().HitCount()
}

func (h *GraphSearchHandler) getLouvainCache() *graphinsights.LouvainCache {
	h.louvainOnce.Do(func() {
		if h.louvainCache == nil {
			h.louvainCache = graphinsights.NewLouvainCache(graphinsights.DefaultLouvainCacheCapacity)
		}
	})
	return h.louvainCache
}

func (h *GraphSearchHandler) getOrComputeLouvain(
	kbID string,
	snap graphinsights.GraphSnapshot,
	resolution float64,
) (graphinsights.LouvainInsightsReport, bool) {
	fn := h.analyzeLouvain
	if fn == nil {
		fn = graphinsights.AnalyzeLouvainInsights
	}
	return h.getLouvainCache().GetOrComputeWith(
		kbID,
		snap,
		resolution,
		func(s graphinsights.GraphSnapshot, res float64) graphinsights.LouvainInsightsReport {
			h.louvainComputeCount.Add(1)
			return fn(s, res)
		},
	)
}

// Search godoc
// @Summary      查询知识图谱
// @Description  对单个授权知识库按实体名进行区分大小写的子串查询，返回实体、定向关系及仍然有效的来源分块。不调用模型，不影响默认检索。0 表示使用默认上限。
// @Tags         知识库
// @Accept       json
// @Produce      json
// @Param        id       path string                   true "知识库ID"
// @Param        agent_id query string                  false "共享智能体 ID"
// @Param        agent_source_tenant_id query integer   false "共享智能体来源空间"
// @Param        request  body types.GraphSearchRequest true "查询及结果上限"
// @Success      200 {object} handler.DataResponse{data=types.GraphSearchResult}
// @Failure      400 {object} apperrors.AppError "参数错误"
// @Failure      401 {object} apperrors.AppError "未登录"
// @Failure      403 {object} apperrors.AppError "无权访问知识库"
// @Failure      404 {object} apperrors.AppError "知识库不存在"
// @Failure      409 {object} apperrors.AppError "知识图谱未启用"
// @Failure      500 {object} apperrors.AppError "来源校验失败"
// @Failure      503 {object} apperrors.AppError "图谱服务不可用"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/graph-search [post]
func (h *GraphSearchHandler) Search(c *gin.Context) {
	kb, _, _, _, err := h.kbHandler.validateAndGetKnowledgeBase(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var req types.GraphSearchRequest
	if err := decoder.Decode(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("Invalid graph query request"))
		return
	}
	// Reject trailing JSON rather than silently executing only the first query.
	if err := decoder.Decode(new(any)); err != io.EOF {
		_ = c.Error(apperrors.NewBadRequestError("Expected one graph query object"))
		return
	}
	if err := req.Normalize(); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	result, err := h.service.Search(c.Request.Context(), kb, req)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

// AgronomicGraphInsightsRequest is the payload for read-only agronomic ontology
// Louvain research-gap insights and HippoRAG-2 passage-node PPR evaluation.
type AgronomicGraphInsightsRequest struct {
	KnowledgeBaseID    string                          `json:"knowledge_base_id,omitempty"`
	Nodes              []graphinsights.OntologyNode    `json:"nodes"`
	Edges              []graphinsights.OntologyEdge    `json:"edges"`
	Passages           []graphinsights.PassageDocument `json:"passages,omitempty"`
	Query              string                          `json:"query,omitempty"`
	TopK               int                             `json:"top_k,omitempty"`
	Resolution         float64                         `json:"resolution,omitempty"`
	IncludeCommunities *bool                           `json:"include_communities,omitempty"`
	SkipCommunities    bool                            `json:"skip_communities,omitempty"`
}

func (r AgronomicGraphInsightsRequest) shouldComputeCommunities() (bool, error) {
	if r.SkipCommunities && r.IncludeCommunities != nil && *r.IncludeCommunities {
		return false, fmt.Errorf("skip_communities and include_communities cannot both be true")
	}
	if r.SkipCommunities {
		return false, nil
	}
	if r.IncludeCommunities != nil {
		return *r.IncludeCommunities, nil
	}
	return true, nil
}

const (
	maxGraphInsightsNodes      = 512
	maxGraphInsightsTotalNodes = 2048
	maxGraphInsightsTotalEdges = 4096
	maxGraphInsightsPassages   = 512
)

func (r AgronomicGraphInsightsRequest) validateBudget() error {
	// Body bytes alone do not bound community/PPR work: many tiny entities
	// or relations fit under 2 MiB. Count nested passages as well.
	nodes, edges := len(r.Nodes), len(r.Edges)
	for _, p := range r.Passages {
		nodes += len(p.Entities)
		edges += len(p.Relations)
		if len(p.Content) > 32768 {
			return fmt.Errorf("passage content exceeds 32 KiB")
		}
	}
	if len(r.Nodes) > maxGraphInsightsNodes || nodes > maxGraphInsightsTotalNodes || edges > maxGraphInsightsTotalEdges || len(r.Passages) > maxGraphInsightsPassages || len(r.Query) > 2048 || r.TopK < 0 || r.TopK > 100 {
		return fmt.Errorf("graph insights exceeds structural/query budget")
	}
	return nil
}

// AgronomicGraphInsightsResponse bundles the validated ontology snapshot,
// Louvain community density & research gaps, and HippoRAG-2 PPR results.
type AgronomicGraphInsightsResponse struct {
	KnowledgeBaseID   string                              `json:"knowledge_base_id,omitempty"`
	Truncated         bool                                `json:"truncated"`
	TruncationReasons []string                            `json:"truncation_reasons,omitempty"`
	Snapshot          graphinsights.GraphSnapshot         `json:"snapshot"`
	Louvain           graphinsights.LouvainInsightsReport `json:"louvain"`
	PPR               *graphinsights.PPRQueryResult       `json:"ppr,omitempty"`
}

// AnalyzeAgronomicInsights executes read-only agronomic ontology validation,
// Louvain community density and research-gap synthesis, and HippoRAG-2
// incremental passage-node Personalized PageRank scoring.
// When Nodes/Edges are omitted, it loads the authorized KB graph snapshot via
// tenant-verified KB lookup and h.graphRepo / h.service.
func (h *GraphSearchHandler) AnalyzeAgronomicInsights(c *gin.Context) {
	if scope, ok := types.TenantAPIKeyScopeFromContext(c.Request.Context()); ok && !scope.FullAccess &&
		!scope.HasCapability(types.APIKeyCapabilityRetrieve) {
		_ = c.Error(apperrors.NewForbiddenError("The API key requires retrieve capability"))
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var req AgronomicGraphInsightsRequest
	if c.Request.Body != nil {
		dec := json.NewDecoder(c.Request.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil && err != io.EOF {
			_ = c.Error(apperrors.NewBadRequestError("Invalid agronomic graph insights request"))
			return
		}
		if err := dec.Decode(new(interface{})); err != io.EOF {
			_ = c.Error(apperrors.NewBadRequestError("Expected a single JSON graph request"))
			return
		}
	}
	if err := req.validateBudget(); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	includeCommunities, err := req.shouldComputeCommunities()
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}

	pathKBID := strings.TrimSpace(secutils.SanitizeForLog(c.Param("id")))
	bodyKBID := strings.TrimSpace(req.KnowledgeBaseID)
	if pathKBID != "" && bodyKBID != "" && pathKBID != bodyKBID {
		_ = c.Error(apperrors.NewBadRequestError("knowledge_base_id does not match path id"))
		return
	}
	kbID := pathKBID
	if kbID == "" {
		kbID = bodyKBID
	}

	var truncationReasons []string
	if kbID != "" {
		if h.kbHandler == nil {
			_ = c.Error(apperrors.NewUnauthorizedError("Unauthorized"))
			return
		}
		grant, err := resolveHandlerKBAccess(
			c, kbID, h.kbHandler.service, h.kbHandler.kbShareService, h.kbHandler.agentShareService,
		)
		if err != nil {
			_ = c.Error(err)
			return
		}
		kb := grant.KnowledgeBase
		ctx := grant.WithGrant(c.Request.Context())
		if len(req.Nodes) == 0 && len(req.Edges) == 0 {
			reasons, err := h.populateRequestFromKBGraph(ctx, kb, &req)
			if err != nil {
				_ = c.Error(err)
				return
			}
			truncationReasons = reasons
		}
	} else if h.kbHandler != nil {
		if middleware.KBAccessRequest(c).Caller.TenantID == 0 {
			_ = c.Error(apperrors.NewUnauthorizedError("Unauthorized"))
			return
		}
		if len(req.Nodes) == 0 && len(req.Edges) == 0 && len(req.Passages) == 0 {
			_ = c.Error(apperrors.NewBadRequestError("knowledge_base_id or inline graph payload is required"))
			return
		}
	}

	if err := req.validateBudget(); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	if err := c.Request.Context().Err(); err != nil {
		return
	}
	snap := graphinsights.BuildValidatedSnapshot(req.Nodes, req.Edges)
	louvain := h.runLouvainInsights(includeCommunities, kbID, snap, req.Resolution)

	resp := AgronomicGraphInsightsResponse{
		KnowledgeBaseID:   kbID,
		Truncated:         len(truncationReasons) > 0,
		TruncationReasons: truncationReasons,
		Snapshot:          snap,
		Louvain:           louvain,
	}

	if len(req.Passages) > 0 || strings.TrimSpace(req.Query) != "" {
		pprRes, err := runIncrementalPPR(c.Request.Context(), snap, req.Passages, req.Query, req.TopK)
		if err != nil {
			if c.Request.Context().Err() != nil {
				return
			}
			_ = c.Error(apperrors.NewBadRequestError("Invalid passage in graph insights request"))
			return
		}
		resp.PPR = pprRes
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}

func (h *GraphSearchHandler) runLouvainInsights(
	includeCommunities bool,
	kbID string,
	snap graphinsights.GraphSnapshot,
	resolution float64,
) graphinsights.LouvainInsightsReport {
	if !includeCommunities {
		return graphinsights.EmptyLouvainReport()
	}
	report, _ := h.getOrComputeLouvain(kbID, snap, resolution)
	return report
}

func runIncrementalPPR(
	ctx context.Context,
	snap graphinsights.GraphSnapshot,
	passages []graphinsights.PassageDocument,
	query string,
	topK int,
) (*graphinsights.PPRQueryResult, error) {
	idx := graphinsights.NewPassageGraphIndex(taxonomy.DefaultCatalog())
	idx.SeedGraphSnapshot(snap)
	for _, pdoc := range passages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := idx.AddDocumentIncremental(pdoc); err != nil {
			return nil, err
		}
	}
	if topK <= 0 {
		topK = 5
	}
	pprRes := idx.QueryPPR(query, topK)
	return &pprRes, nil
}

func (h *GraphSearchHandler) populateRequestFromKBGraph(
	ctx context.Context,
	kb *types.KnowledgeBase,
	req *AgronomicGraphInsightsRequest,
) ([]string, error) {
	if !kb.IsGraphEnabled() {
		return nil, apperrors.NewConflictError("Knowledge graph is not enabled for this knowledge base")
	}
	ctx, cancel := context.WithTimeout(ctx, types.GraphSearchTimeout)
	defer cancel()

	var reasons []string
	mark := func(reason string) {
		if reason != "" && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}

	cat := taxonomy.DefaultCatalog()
	existingPassageEntities, existingPassageRelations := countPassageGraphBudget(req.Passages)
	nodeBudget := maxGraphInsightsNodes
	if rem := maxGraphInsightsTotalNodes - existingPassageEntities; rem < nodeBudget {
		nodeBudget = max(0, rem)
	}
	edgeBudget := max(0, maxGraphInsightsTotalEdges-existingPassageRelations)

	if h.graphRepo != nil {
		if h.evidenceRepo == nil {
			return nil, apperrors.NewServiceUnavailableError("Graph source validation is not configured")
		}
		candidates, err := searchGraphCandidatesForInsights(ctx, h.graphRepo, kb.ID, req.Query, cat)
		if err != nil {
			return nil, err
		}
		for _, r := range candidates.TruncationReasons {
			mark(r)
		}

		graphToConvert := candidates.Graph
		var verifiedChunks []types.GraphSearchSourceChunk

		if h.evidenceRepo != nil {
			var wantedIDs []string
			wantedSet := make(map[string]bool)
			eligibleNodeChunks := make(map[int][]string)
			for idx, n := range candidates.Graph.Node {
				if n == nil || strings.TrimSpace(n.Name) == "" || n.KnowledgeID == "" || len(n.Chunks) == 0 {
					continue
				}
				var dedup []string
				var add []string
				valid := true
				for _, cid := range n.Chunks {
					if cid == "" || len(cid) > 128 {
						valid = false
						mark("entity_fields")
						break
					}
					if !slices.Contains(dedup, cid) {
						dedup = append(dedup, cid)
						if !wantedSet[cid] {
							add = append(add, cid)
						}
					}
				}
				if !valid {
					continue
				}
				if len(wantedIDs)+len(add) > types.GraphSearchMaxEvidence {
					mark("candidate_source_chunks")
					continue
				}
				for _, cid := range add {
					wantedSet[cid] = true
					wantedIDs = append(wantedIDs, cid)
				}
				eligibleNodeChunks[idx] = dedup
			}

			liveByID := make(map[string]types.GraphSearchSourceChunk)
			if len(wantedIDs) > 0 {
				rows, err := h.evidenceRepo.GetGraphSourceChunks(ctx, kb.TenantID, kb.ID, wantedIDs)
				if err != nil {
					logger.ErrorWithFields(ctx, err, nil)
					return nil, apperrors.NewInternalServerError("Failed to validate graph source chunks")
				}
				for _, row := range rows {
					if wantedSet[row.ID] && row.TenantID == kb.TenantID && row.KnowledgeBaseID == kb.ID {
						liveByID[row.ID] = row
					}
				}
			}

			liveNodeIDs := make(map[string]bool)
			liveNodeNames := make(map[string]bool)
			usedChunkIDs := make(map[string]bool)
			var liveNodes []*types.GraphNode
			for idx, n := range candidates.Graph.Node {
				chunkIDs, ok := eligibleNodeChunks[idx]
				if !ok {
					continue
				}
				allLive := true
				for _, cid := range chunkIDs {
					if row, ok := liveByID[cid]; !ok || row.KnowledgeID != n.KnowledgeID {
						allLive = false
						break
					}
				}
				if !allLive {
					continue
				}
				if len(liveNodes) >= nodeBudget {
					mark("max_nodes")
					break
				}
				liveNodes = append(liveNodes, n)
				if n.ID != "" {
					liveNodeIDs[n.ID] = true
				}
				liveNodeNames[strings.TrimSpace(n.Name)] = true
				for _, cid := range chunkIDs {
					if !usedChunkIDs[cid] {
						usedChunkIDs[cid] = true
						row := liveByID[cid]
						verifiedChunks = append(verifiedChunks, row)
						if row.ContentTruncated || row.TitleTruncated {
							mark("source_fields")
						}
					}
				}
			}

			var liveRels []*types.GraphRelation
			for _, r := range candidates.Graph.Relation {
				if r == nil {
					continue
				}
				srcOK := (r.SourceID != "" && liveNodeIDs[r.SourceID]) || (strings.TrimSpace(r.Node1) != "" && liveNodeNames[strings.TrimSpace(r.Node1)])
				tgtOK := (r.TargetID != "" && liveNodeIDs[r.TargetID]) || (strings.TrimSpace(r.Node2) != "" && liveNodeNames[strings.TrimSpace(r.Node2)])
				if srcOK && tgtOK {
					if len(liveRels) >= edgeBudget {
						mark("candidate_relations")
						break
					}
					liveRels = append(liveRels, r)
				}
			}
			graphToConvert = &types.GraphData{
				Node:     liveNodes,
				Relation: liveRels,
			}
		}

		nodes, edges, _ := convertGraphDataToOntology(graphToConvert, cat)
		req.Nodes = nodes
		req.Edges = edges
		if len(req.Passages) == 0 && len(verifiedChunks) > 0 {
			req.Passages = buildPassagesFromSourceChunksBounded(
				verifiedChunks,
				nodes,
				edges,
				maxGraphInsightsPassages,
				maxGraphInsightsTotalNodes-len(nodes),
				maxGraphInsightsTotalEdges-len(edges),
				mark,
			)
		}
		return reasons, nil
	}

	if h.service != nil && strings.TrimSpace(req.Query) != "" {
		res, err := h.service.Search(ctx, kb, types.GraphSearchRequest{Query: req.Query})
		if err != nil {
			return nil, err
		}
		for _, r := range res.Meta.TruncationReasons {
			mark(r)
		}
		if res.Meta.Truncated && len(reasons) == 0 {
			mark("graph_search_truncated")
		}
		idToTitle := make(map[string]string, len(res.Entities))
		nodes := make([]graphinsights.OntologyNode, 0, min(len(res.Entities), nodeBudget))
		for _, ent := range res.Entities {
			if len(nodes) >= nodeBudget {
				mark("max_nodes")
				break
			}
			nt, desc := extractNodeTypeAndDescription(ent.Name, ent.Attributes, cat)
			idToTitle[ent.ID] = ent.Name
			nodes = append(nodes, graphinsights.OntologyNode{
				ID:          ent.ID,
				Title:       ent.Name,
				Type:        nt,
				Description: desc,
				ChunkIDs:    ent.SourceChunkIDs,
			})
		}
		edges := make([]graphinsights.OntologyEdge, 0, min(len(res.Relationships), edgeBudget))
		for _, rel := range res.Relationships {
			if len(edges) >= edgeBudget {
				mark("candidate_relations")
				break
			}
			src := idToTitle[rel.SourceID]
			if src == "" {
				src = rel.SourceID
			}
			tgt := idToTitle[rel.TargetID]
			if tgt == "" {
				tgt = rel.TargetID
			}
			edges = append(edges, graphinsights.OntologyEdge{
				ID:       rel.ID,
				Source:   src,
				Target:   tgt,
				Type:     graphinsights.EdgeType(rel.Type),
				Weight:   1.0,
				ChunkIDs: rel.SourceChunkIDs,
			})
		}
		req.Nodes = nodes
		req.Edges = edges
		if len(req.Passages) == 0 && len(res.SourceChunks) > 0 {
			req.Passages = buildPassagesFromSourceChunksBounded(
				res.SourceChunks,
				nodes,
				edges,
				maxGraphInsightsPassages,
				maxGraphInsightsTotalNodes-len(nodes),
				maxGraphInsightsTotalEdges-len(edges),
				mark,
			)
		}
		return reasons, nil
	}

	return nil, apperrors.NewServiceUnavailableError("Knowledge graph backend is not configured")
}

func convertGraphDataToOntology(
	graph *types.GraphData,
	cat *taxonomy.Catalog,
) ([]graphinsights.OntologyNode, []graphinsights.OntologyEdge, []string) {
	if graph == nil {
		return nil, nil, nil
	}
	idToTitle := make(map[string]string, len(graph.Node))
	seenChunk := make(map[string]struct{})
	var chunkIDs []string
	nodes := make([]graphinsights.OntologyNode, 0, len(graph.Node))
	for _, n := range graph.Node {
		if n == nil || strings.TrimSpace(n.Name) == "" {
			continue
		}
		nt, desc := extractNodeTypeAndDescription(n.Name, n.Attributes, cat)
		if n.ID != "" {
			idToTitle[n.ID] = n.Name
		}
		for _, cid := range n.Chunks {
			if cid == "" {
				continue
			}
			if _, ok := seenChunk[cid]; !ok {
				seenChunk[cid] = struct{}{}
				chunkIDs = append(chunkIDs, cid)
			}
		}
		nodes = append(nodes, graphinsights.OntologyNode{
			ID:          n.ID,
			Title:       n.Name,
			Type:        nt,
			Description: desc,
			ChunkIDs:    n.Chunks,
		})
	}

	edges := make([]graphinsights.OntologyEdge, 0, len(graph.Relation))
	for _, r := range graph.Relation {
		if r == nil {
			continue
		}
		src := strings.TrimSpace(r.Node1)
		if src == "" {
			src = strings.TrimSpace(r.SourceID)
		}
		if mapped, ok := idToTitle[src]; ok {
			src = mapped
		}
		tgt := strings.TrimSpace(r.Node2)
		if tgt == "" {
			tgt = strings.TrimSpace(r.TargetID)
		}
		if mapped, ok := idToTitle[tgt]; ok {
			tgt = mapped
		}
		edges = append(edges, graphinsights.OntologyEdge{
			ID:     r.ID,
			Source: src,
			Target: tgt,
			Type:   graphinsights.EdgeType(r.Type),
			Weight: 1.0,
		})
	}
	return nodes, edges, chunkIDs
}

func extractNodeTypeAndDescription(
	name string,
	attrs []string,
	cat *taxonomy.Catalog,
) (graphinsights.NodeType, string) {
	var explicitType string
	var descParts []string
	for _, attr := range attrs {
		trimmed := strings.TrimSpace(attr)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "type:") {
			explicitType = strings.TrimSpace(trimmed[len("type:"):])
		} else if explicitType == "" {
			if nt, ok := graphinsights.NormalizeNodeType(trimmed); ok {
				explicitType = string(nt)
			} else if graphinsights.IsKnownNonAgronomicTag(trimmed) {
				explicitType = trimmed
			} else {
				descParts = append(descParts, trimmed)
			}
		} else {
			descParts = append(descParts, trimmed)
		}
	}
	desc := strings.Join(descParts, " ")
	if nt, _, ok := graphinsights.InferNodeTypeFromText(name, explicitType, desc, cat); ok {
		return nt, desc
	}
	return graphinsights.NodeType(explicitType), desc
}

func countPassageGraphBudget(passages []graphinsights.PassageDocument) (entities int, relations int) {
	for _, p := range passages {
		entities += len(p.Entities)
		relations += len(p.Relations)
	}
	return entities, relations
}

func buildPassagesFromSourceChunks(
	chunks []types.GraphSearchSourceChunk,
	nodes []graphinsights.OntologyNode,
	edges []graphinsights.OntologyEdge,
) []graphinsights.PassageDocument {
	return buildPassagesFromSourceChunksBounded(
		chunks,
		nodes,
		edges,
		maxGraphInsightsPassages,
		max(0, maxGraphInsightsTotalNodes-len(nodes)),
		max(0, maxGraphInsightsTotalEdges-len(edges)),
		nil,
	)
}

func buildPassagesFromSourceChunksBounded(
	chunks []types.GraphSearchSourceChunk,
	nodes []graphinsights.OntologyNode,
	edges []graphinsights.OntologyEdge,
	maxPassages int,
	maxEntities int,
	maxRelations int,
	mark func(string),
) []graphinsights.PassageDocument {
	if len(chunks) == 0 || maxPassages <= 0 {
		return nil
	}
	if maxEntities < 0 {
		maxEntities = 0
	}
	if maxRelations < 0 {
		maxRelations = 0
	}
	nodesByChunk := make(map[string][]graphinsights.OntologyNode)
	for _, n := range nodes {
		for _, cid := range n.ChunkIDs {
			nodesByChunk[cid] = append(nodesByChunk[cid], n)
		}
	}
	remEntities := maxEntities
	remRelations := maxRelations
	out := make([]graphinsights.PassageDocument, 0, min(len(chunks), maxPassages))
	for _, ch := range chunks {
		if len(out) >= maxPassages {
			if mark != nil {
				mark("max_source_chunks")
			}
			break
		}
		ents := nodesByChunk[ch.ID]
		if len(ents) > remEntities {
			ents = ents[:remEntities]
			if mark != nil {
				mark("max_nodes")
			}
		}
		remEntities -= len(ents)

		entSet := make(map[string]struct{}, len(ents))
		for _, e := range ents {
			entSet[e.Title] = struct{}{}
		}
		var rels []graphinsights.OntologyEdge
		for _, edge := range edges {
			_, okS := entSet[edge.Source]
			_, okT := entSet[edge.Target]
			if okS && okT {
				if len(rels) >= remRelations {
					if mark != nil {
						mark("candidate_relations")
					}
					break
				}
				rels = append(rels, edge)
			}
		}
		remRelations -= len(rels)
		out = append(out, graphinsights.PassageDocument{
			PassageID:  ch.ID,
			DocumentID: ch.KnowledgeID,
			Content:    ch.Content,
			Entities:   ents,
			Relations:  rels,
		})
	}
	return out
}

const maxGraphInsightsFallbackTerms = 5

func searchGraphCandidatesForInsights(
	ctx context.Context,
	repo interfaces.GraphSearchRepository,
	kbID string,
	rawQuery string,
	cat *taxonomy.Catalog,
) (*types.GraphSearchCandidates, error) {
	ns := types.NameSpace{KnowledgeBase: kbID}
	trimmed := strings.TrimSpace(rawQuery)
	primary, err := repo.SearchGraph(ctx, ns, trimmed)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		return nil, apperrors.NewServiceUnavailableError("Knowledge graph query is temporarily unavailable")
	}
	if primary == nil || primary.Graph == nil {
		return nil, apperrors.NewServiceUnavailableError("Knowledge graph backend is not configured")
	}
	if trimmed == "" || (len(primary.Graph.Node) > 0 && !hasMultipleQueryTokens(trimmed)) {
		if len(primary.Graph.Node) <= maxGraphInsightsNodes && len(primary.Graph.Relation) <= maxGraphInsightsTotalEdges {
			return primary, nil
		}
		return cloneGraphSearchCandidates(primary), nil
	}

	extraTerms := extractGraphCandidateQueryTerms(trimmed, cat, maxGraphInsightsFallbackTerms)
	if len(extraTerms) == 0 {
		if len(primary.Graph.Node) <= maxGraphInsightsNodes && len(primary.Graph.Relation) <= maxGraphInsightsTotalEdges {
			return primary, nil
		}
		return cloneGraphSearchCandidates(primary), nil
	}
	merged := cloneGraphSearchCandidates(primary)
	for _, term := range extraTerms {
		next, err := repo.SearchGraph(ctx, ns, term)
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			return nil, apperrors.NewServiceUnavailableError("Knowledge graph query is temporarily unavailable")
		}
		if next == nil || next.Graph == nil {
			return nil, apperrors.NewServiceUnavailableError("Knowledge graph backend is not configured")
		}
		mergeGraphSearchCandidates(merged, next)
	}
	return merged, nil
}

func hasMultipleQueryTokens(query string) bool {
	return len(splitGraphInsightQueryTokens(query)) > 1
}

func splitGraphInsightQueryTokens(query string) []string {
	parts := strings.FieldsFunc(query, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func extractGraphCandidateQueryTerms(query string, cat *taxonomy.Catalog, limit int) []string {
	if limit <= 0 {
		return nil
	}
	stopwords := map[string]struct{}{
		"and": {}, "the": {}, "for": {}, "with": {}, "from": {}, "into": {},
		"的": {}, "与": {}, "及": {}, "和": {}, "在": {}, "中": {}, "对": {},
	}
	seen := map[string]struct{}{
		strings.ToLower(strings.TrimSpace(query)): {},
	}
	var out []string
	add := func(term string) {
		if len(out) >= limit {
			return
		}
		t := strings.TrimSpace(term)
		if t == "" || utf8.RuneCountInString(t) < 2 {
			return
		}
		key := strings.ToLower(t)
		if _, stop := stopwords[key]; stop {
			return
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, t)
	}

	for _, tok := range splitGraphInsightQueryTokens(query) {
		if len(out) >= limit {
			break
		}
		add(tok)
	}
	if cat != nil && len(out) < limit {
		entries, hitForms := cat.MatchText(query)
		for i, entry := range entries {
			if len(out) >= limit {
				break
			}
			add(hitForms[i])
			add(entry.Canonical)
			if len(entry.ChineseTerms) > 0 {
				add(entry.ChineseTerms[0])
			}
			if len(entry.EnglishTerms) > 0 {
				add(entry.EnglishTerms[0])
			}
			if len(entry.Abbreviations) > 0 {
				add(entry.Abbreviations[0])
			}
		}
	}
	return out
}

func cloneGraphSearchCandidates(src *types.GraphSearchCandidates) *types.GraphSearchCandidates {
	out := &types.GraphSearchCandidates{
		Graph:             &types.GraphData{},
		TruncationReasons: append([]string{}, src.TruncationReasons...),
	}
	mergeGraphSearchCandidates(out, src)
	return out
}

func mergeGraphSearchCandidates(dst, src *types.GraphSearchCandidates) {
	if dst == nil || src == nil || src.Graph == nil {
		return
	}
	if dst.Graph == nil {
		dst.Graph = &types.GraphData{}
	}
	markReason := func(reason string) {
		if reason != "" && !slices.Contains(dst.TruncationReasons, reason) {
			dst.TruncationReasons = append(dst.TruncationReasons, reason)
		}
	}
	for _, r := range src.TruncationReasons {
		markReason(r)
	}
	seenNodes := make(map[string]struct{}, len(dst.Graph.Node))
	for _, n := range dst.Graph.Node {
		if n != nil {
			seenNodes[graphCandidateNodeKey(n)] = struct{}{}
		}
	}
	for _, n := range src.Graph.Node {
		if n == nil {
			continue
		}
		key := graphCandidateNodeKey(n)
		if _, ok := seenNodes[key]; ok {
			continue
		}
		if len(dst.Graph.Node) >= maxGraphInsightsNodes {
			markReason("max_nodes")
			break
		}
		seenNodes[key] = struct{}{}
		dst.Graph.Node = append(dst.Graph.Node, n)
	}
	seenRels := make(map[string]struct{}, len(dst.Graph.Relation))
	for _, r := range dst.Graph.Relation {
		if r != nil {
			seenRels[graphCandidateRelKey(r)] = struct{}{}
		}
	}
	for _, r := range src.Graph.Relation {
		if r == nil {
			continue
		}
		key := graphCandidateRelKey(r)
		if _, ok := seenRels[key]; ok {
			continue
		}
		if len(dst.Graph.Relation) >= maxGraphInsightsTotalEdges {
			markReason("candidate_relations")
			break
		}
		seenRels[key] = struct{}{}
		dst.Graph.Relation = append(dst.Graph.Relation, r)
	}
}

func graphCandidateNodeKey(n *types.GraphNode) string {
	if n.ID != "" {
		return "id:" + n.ID
	}
	return "nk:" + n.KnowledgeID + "\x00" + strings.TrimSpace(n.Name)
}

func graphCandidateRelKey(r *types.GraphRelation) string {
	if r.ID != "" {
		return "id:" + r.ID
	}
	return "rel:" + r.SourceID + "\x00" + r.TargetID + "\x00" + r.Type
}
