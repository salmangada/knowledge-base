package handler

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
)

type SearchHandler struct {
	searchSvc   *service.SearchService
	kbRepo      repository.KnowledgeBaseRepository
	settingsSvc userKeys
}

func NewSearchHandler(searchSvc *service.SearchService, kbRepo repository.KnowledgeBaseRepository, settingsSvc userKeys) *SearchHandler {
	return &SearchHandler{searchSvc: searchSvc, kbRepo: kbRepo, settingsSvc: settingsSvc}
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

	ctx, ok := requireKeys(c, h.settingsSvc, service.CapEmbedding)
	if !ok {
		return
	}
	kbIDs, err := service.RequireOwnedKBs(ctx, h.kbRepo, c.GetString("userID"), req.KnowledgeBaseIDs)
	if err != nil {
		if !writeNotFound(c, err) {
			log.Printf("search: check knowledge bases: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		}
		return
	}
	results, err := h.searchSvc.HybridSearch(ctx, req.Query, kbIDs, req.TopK)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"results": results,
		"total":   len(results),
	})
}
