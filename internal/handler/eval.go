package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
)

type EvalHandler struct {
	searchSvc *service.SearchService
	kbRepo    repository.KnowledgeBaseRepository
	rerankSvc *service.RerankService
	jobRepo   repository.EvalJobRepository
}

func NewEvalHandler(
	searchSvc *service.SearchService,
	kbRepo repository.KnowledgeBaseRepository,
	rerankSvc *service.RerankService,
	jobRepo repository.EvalJobRepository,
) *EvalHandler {
	return &EvalHandler{searchSvc: searchSvc, kbRepo: kbRepo, rerankSvc: rerankSvc, jobRepo: jobRepo}
}

// Run executes the embedded dataset synchronously (kept for CLI parity).
func (h *EvalHandler) Run(c *gin.Context) {
	dataset, err := evaldata.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	h.runAndRespond(c, dataset)
}

// Upload executes an uploaded dataset synchronously (kept for compatibility).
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

type createEvalJobRequest struct {
	KBIDs   []string          `json:"kb_ids"`
	Dataset *evaldata.Dataset `json:"dataset"`
}

// CreateJob starts an asynchronous evaluation and returns the pending job.
func (h *EvalHandler) CreateJob(c *gin.Context) {
	userID := c.GetString("userID")
	var req createEvalJobRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	dataset := evaldata.Dataset{}
	if req.Dataset != nil {
		dataset = *req.Dataset
	} else {
		var err error
		dataset, err = evaldata.Load()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	if len(dataset.Queries) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset has no queries"})
		return
	}

	datasetJSON, err := json.Marshal(dataset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	job := &models.EvalJob{
		ID:      uuid.New().String(),
		UserID:  userID,
		KBIDs:   strings.Join(req.KBIDs, ","),
		Dataset: string(datasetJSON),
		Status:  "pending",
	}
	if err := h.jobRepo.Create(c.Request.Context(), job); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	go h.runJob(job.ID, req.KBIDs, dataset)
	c.JSON(http.StatusCreated, evalJobResponseFromModel(job))
}

func (h *EvalHandler) ListJobs(c *gin.Context) {
	userID := c.GetString("userID")
	jobs, err := h.jobRepo.ListByUserID(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	response := make([]evalJobResponse, 0, len(jobs))
	for _, job := range jobs {
		response = append(response, evalJobResponseFromModel(job))
	}
	c.JSON(http.StatusOK, gin.H{"jobs": response})
}

func (h *EvalHandler) GetJob(c *gin.Context) {
	job, err := h.jobRepo.GetByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "evaluation job not found"})
		return
	}
	c.JSON(http.StatusOK, evalJobResponseFromModel(job))
}

func (h *EvalHandler) runJob(jobID string, kbIDs []string, dataset evaldata.Dataset) {
	ctx := context.Background()
	h.updateJob(ctx, jobID, "processing", "", "")

	fallbackKBIDs := kbIDs
	if len(fallbackKBIDs) == 0 {
		fallbackKBIDs, _ = h.kbRepo.ListAllIDs(ctx)
	}

	report, err := service.RunEval(ctx, h.searchSvc, h.rerankSvc, dataset, 5, fallbackKBIDs)
	if err != nil {
		h.updateJob(ctx, jobID, "failed", "", err.Error())
		return
	}

	reportJSON, err := json.Marshal(report)
	if err != nil {
		h.updateJob(ctx, jobID, "failed", "", err.Error())
		return
	}
	h.updateJob(ctx, jobID, "completed", string(reportJSON), "")
}

func (h *EvalHandler) updateJob(ctx context.Context, jobID, status, report, errMsg string) {
	_ = h.jobRepo.Update(ctx, &models.EvalJob{ID: jobID, Status: status, Report: report, Error: errMsg})
}

type evalJobResponse struct {
	ID        string          `json:"id"`
	KBIDs     string          `json:"kb_ids"`
	Status    string          `json:"status"`
	Report    json.RawMessage `json:"report,omitempty"`
	Error     string          `json:"error,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func evalJobResponseFromModel(job *models.EvalJob) evalJobResponse {
	resp := evalJobResponse{
		ID:        job.ID,
		KBIDs:     job.KBIDs,
		Status:    job.Status,
		Error:     job.Error,
		CreatedAt: job.CreatedAt,
		UpdatedAt: job.UpdatedAt,
	}
	if job.Report != "" && job.Report != "null" {
		resp.Report = json.RawMessage(job.Report)
	}
	return resp
}
