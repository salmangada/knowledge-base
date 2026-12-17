package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
)

type EvalHandler struct {
	searchSvc *service.SearchService
	kbRepo    repository.KnowledgeBaseRepository
	rerankSvc *service.RerankService
}

func NewEvalHandler(searchSvc *service.SearchService, kbRepo repository.KnowledgeBaseRepository, rerankSvc *service.RerankService) *EvalHandler {
	return &EvalHandler{searchSvc: searchSvc, kbRepo: kbRepo, rerankSvc: rerankSvc}
}

func (h *EvalHandler) Run(c *gin.Context) {
	dataset, err := evaldata.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.runAndRespond(c, dataset)
}

func (h *EvalHandler) Upload(c *gin.Context) {
	var dataset evaldata.Dataset
	if err := c.ShouldBindJSON(&dataset); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid dataset: " + err.Error()})
		return
	}
	if len(dataset.Queries) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset has no queries"})
		return
	}

	h.runAndRespond(c, dataset)
}

func (h *EvalHandler) runAndRespond(c *gin.Context, dataset evaldata.Dataset) {
	fallbackKBIDs := h.kbIDsFromRequest(c)
	if len(fallbackKBIDs) == 0 {
		fallbackKBIDs, _ = h.kbRepo.ListAllIDs(c.Request.Context())
	}

	report, err := service.RunEval(c.Request.Context(), h.searchSvc, h.rerankSvc, dataset, 5, fallbackKBIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, report)
}

func (h *EvalHandler) kbIDsFromRequest(c *gin.Context) []string {
	raw := c.Query("kb_ids")
	if raw == "" {
		return nil
	}
	var ids []string
	for _, part := range strings.Split(raw, ",") {
		if id := strings.TrimSpace(part); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
