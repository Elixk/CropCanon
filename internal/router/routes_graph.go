package router

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterGraphSearchRoutes mounts read-only KB graph search and agronomic
// ontology insight routes. Role, API-key capability and exact KB grant are
// enforced independently.
func RegisterGraphSearchRoutes(r *gin.RouterGroup, h *handler.GraphSearchHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	g.apiKeyRoute(r, http.MethodPost, "/knowledge-bases/:id/graph-search",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), g.KBAccessRead("id"), h.Search)
	g.apiKeyRoute(r, http.MethodPost, "/knowledge-bases/:id/graph-insights",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), g.KBAccessRead("id"), h.AnalyzeAgronomicInsights)
	g.apiKeyRoute(r, http.MethodPost, "/graph-insights",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), h.AnalyzeAgronomicInsights)
}

// RegisterGraphRoutes is an alias for RegisterGraphSearchRoutes.
func RegisterGraphRoutes(r *gin.RouterGroup, h *handler.GraphSearchHandler, g *rbacGuards) {
	RegisterGraphSearchRoutes(r, h, g)
}
