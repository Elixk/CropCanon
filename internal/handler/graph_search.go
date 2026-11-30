package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/cropcanon/graphinsights"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// GraphSearchHandler exposes a read-only JSON view of one authorized KB graph.
type GraphSearchHandler struct {
	kbHandler *KnowledgeBaseHandler
	service   interfaces.GraphSearchService
}

// NewGraphSearchHandler reuses the standard KB access resolver.
func NewGraphSearchHandler(kbHandler *KnowledgeBaseHandler, service interfaces.GraphSearchService) *GraphSearchHandler {
	return &GraphSearchHandler{kbHandler: kbHandler, service: service}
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
	Nodes      []graphinsights.OntologyNode    `json:"nodes"`
	Edges      []graphinsights.OntologyEdge    `json:"edges"`
	Passages   []graphinsights.PassageDocument `json:"passages,omitempty"`
	Query      string                          `json:"query,omitempty"`
	TopK       int                             `json:"top_k,omitempty"`
	Resolution float64                         `json:"resolution,omitempty"`
}

// AgronomicGraphInsightsResponse bundles the validated ontology snapshot,
// Louvain community density & research gaps, and HippoRAG-2 PPR results.
type AgronomicGraphInsightsResponse struct {
	Snapshot graphinsights.GraphSnapshot         `json:"snapshot"`
	Louvain  graphinsights.LouvainInsightsReport `json:"louvain"`
	PPR      *graphinsights.PPRQueryResult       `json:"ppr,omitempty"`
}

// AnalyzeAgronomicInsights executes read-only agronomic ontology validation,
// Louvain community density and research-gap synthesis, and HippoRAG-2
// incremental passage-node Personalized PageRank scoring.
func (h *GraphSearchHandler) AnalyzeAgronomicInsights(c *gin.Context) {
	var req AgronomicGraphInsightsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("Invalid agronomic graph insights request"))
		return
	}

	snap := graphinsights.BuildValidatedSnapshot(req.Nodes, req.Edges)
	louvain := graphinsights.AnalyzeLouvainInsights(snap, req.Resolution)

	resp := AgronomicGraphInsightsResponse{
		Snapshot: snap,
		Louvain:  louvain,
	}

	if len(req.Passages) > 0 || req.Query != "" {
		idx := graphinsights.NewPassageGraphIndex(taxonomy.DefaultCatalog())
		for _, pdoc := range req.Passages {
			_ = idx.AddDocumentIncremental(pdoc)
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
