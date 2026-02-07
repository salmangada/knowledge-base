package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service"
)

type SearchHandler struct {
	searchSvc *service.SearchService
}

func NewSearchHandler(searchSvc *service.SearchService) *SearchHandler {
	return &SearchHandler{searchSvc: searchSvc}
}

type searchRequest struct {
	Query            string   `json:"query" binding:"required"`
	KnowledgeBaseIDs []string `json:"knowledge_base_ids" binding:"required"`
	TopK             int      `json:"top_k,omitempty"`
}

func (h *SearchHandler) Search(c *gin.Context) {
	var req searchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	results, err := h.searchSvc.HybridSearch(c.Request.Context(), req.Query, req.KnowledgeBaseIDs, req.TopK)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"results": results,
		"total":   len(results),
	})
}
