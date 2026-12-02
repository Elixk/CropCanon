package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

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
	kbHandler    *KnowledgeBaseHandler
	service      interfaces.GraphSearchService
	graphRepo    interfaces.GraphSearchRepository
	evidenceRepo interfaces.GraphSearchEvidenceRepository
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
	KnowledgeBaseID string                          `json:"knowledge_base_id,omitempty"`
	Nodes           []graphinsights.OntologyNode    `json:"nodes"`
	Edges           []graphinsights.OntologyEdge    `json:"edges"`
	Passages        []graphinsights.PassageDocument `json:"passages,omitempty"`
	Query           string                          `json:"query,omitempty"`
	TopK            int                             `json:"top_k,omitempty"`
	Resolution      float64                         `json:"resolution,omitempty"`
}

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
	if len(r.Nodes) > 512 || nodes > 2048 || edges > 4096 || len(r.Passages) > 512 || len(r.Query) > 2048 || r.TopK < 0 || r.TopK > 100 {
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
	louvain := graphinsights.AnalyzeLouvainInsights(snap, req.Resolution)

	resp := AgronomicGraphInsightsResponse{
		KnowledgeBaseID:   kbID,
		Truncated:         len(truncationReasons) > 0,
		TruncationReasons: truncationReasons,
		Snapshot:          snap,
		Louvain:           louvain,
	}

	if len(req.Passages) > 0 || req.Query != "" {
		idx := graphinsights.NewPassageGraphIndex(taxonomy.DefaultCatalog())
		for _, pdoc := range req.Passages {
			if err := c.Request.Context().Err(); err != nil {
				return
			}
			if err := idx.AddDocumentIncremental(pdoc); err != nil {
				_ = c.Error(apperrors.NewBadRequestError("Invalid passage in graph insights request"))
				return
			}
		}
		topK := req.TopK
		if topK <= 0 {
			topK = 5
		}
		pprRes := idx.QueryPPR(req.Query, topK)
		resp.PPR = &pprRes
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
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
	if h.graphRepo != nil {
		if h.evidenceRepo == nil {
			return nil, apperrors.NewServiceUnavailableError("Graph source validation is not configured")
		}
		candidates, err := h.graphRepo.SearchGraph(ctx, types.NameSpace{KnowledgeBase: kb.ID}, strings.TrimSpace(req.Query))
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			return nil, apperrors.NewServiceUnavailableError("Knowledge graph query is temporarily unavailable")
		}
		if candidates == nil || candidates.Graph == nil {
			return nil, apperrors.NewServiceUnavailableError("Knowledge graph backend is not configured")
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
			req.Passages = buildPassagesFromSourceChunks(verifiedChunks, nodes, edges)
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
		nodes := make([]graphinsights.OntologyNode, 0, len(res.Entities))
		for _, ent := range res.Entities {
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
		edges := make([]graphinsights.OntologyEdge, 0, len(res.Relationships))
		for _, rel := range res.Relationships {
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
			req.Passages = buildPassagesFromSourceChunks(res.SourceChunks, nodes, edges)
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

func buildPassagesFromSourceChunks(
	chunks []types.GraphSearchSourceChunk,
	nodes []graphinsights.OntologyNode,
	edges []graphinsights.OntologyEdge,
) []graphinsights.PassageDocument {
	if len(chunks) == 0 {
		return nil
	}
	nodesByChunk := make(map[string][]graphinsights.OntologyNode)
	for _, n := range nodes {
		for _, cid := range n.ChunkIDs {
			nodesByChunk[cid] = append(nodesByChunk[cid], n)
		}
	}
	out := make([]graphinsights.PassageDocument, 0, len(chunks))
	for _, ch := range chunks {
		ents := nodesByChunk[ch.ID]
		entSet := make(map[string]struct{}, len(ents))
		for _, e := range ents {
			entSet[e.Title] = struct{}{}
		}
		var rels []graphinsights.OntologyEdge
		for _, edge := range edges {
			_, okS := entSet[edge.Source]
			_, okT := entSet[edge.Target]
			if okS && okT {
				rels = append(rels, edge)
			}
		}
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
