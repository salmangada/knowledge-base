package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/salman/knowledge-base/internal/trace"
	"log"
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
	keys      userKeys
	// runEval scores the search; a seam so tests can see which KBs a run reaches.
	runEval func(ctx context.Context, dataset evaldata.Dataset, fallbackKBIDs []string) (*service.EvalReport, error)
	// chat scores what the chat makes of the search; nil leaves that out.
	chat chatScorer
}

type chatScorer interface {
	ScoreContext(ctx context.Context, dataset evaldata.Dataset, fallbackKBIDs []string, report *service.EvalReport) error
	ScoreAnswers(ctx context.Context, userID string, dataset evaldata.Dataset, fallbackKBIDs []string, report *service.EvalReport)
}

func NewEvalHandler(
	searchSvc *service.SearchService,
	kbRepo repository.KnowledgeBaseRepository,
	rerankSvc *service.RerankService,
	jobRepo repository.EvalJobRepository,
	keys userKeys,
	chat chatScorer,
) *EvalHandler {
	h := &EvalHandler{searchSvc: searchSvc, kbRepo: kbRepo, rerankSvc: rerankSvc, jobRepo: jobRepo, keys: keys, chat: chat}
	h.runEval = func(ctx context.Context, dataset evaldata.Dataset, fallbackKBIDs []string) (*service.EvalReport, error) {
		return service.RunEval(ctx, h.searchSvc, h.rerankSvc, dataset, 5, fallbackKBIDs)
	}
	return h
}

// Run executes the embedded dataset synchronously (kept for CLI parity).
func (h *EvalHandler) Run(c *gin.Context) {
	ctx, ok := requireKeys(c, h.keys, service.CapEmbedding, service.CapModel)
	if !ok {
		return
	}
	dataset, err := evaldata.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	h.runAndRespond(c, ctx, dataset)
}

// Upload executes an uploaded dataset synchronously (kept for compatibility).
func (h *EvalHandler) Upload(c *gin.Context) {
	ctx, ok := requireKeys(c, h.keys, service.CapEmbedding, service.CapModel)
	if !ok {
		return
	}
	var dataset evaldata.Dataset
	if err := c.ShouldBindJSON(&dataset); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid dataset: " + err.Error()})
		return
	}
	if len(dataset.Queries) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset has no queries"})
		return
	}
	h.runAndRespond(c, ctx, dataset)
}

func (h *EvalHandler) runAndRespond(c *gin.Context, ctx context.Context, dataset evaldata.Dataset) {
	dataset, fallbackKBIDs, ok := h.scope(c, dataset, h.kbIDsFromRequest(c))
	if !ok {
		return
	}
	report, err := h.runEval(ctx, dataset, fallbackKBIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, report)
}

// scope keeps only the caller's own knowledge bases in the dataset and the
// requested ids. On failure it writes the response and returns ok=false.
func (h *EvalHandler) scope(c *gin.Context, dataset evaldata.Dataset, requested []string) (evaldata.Dataset, []string, bool) {
	scoped, fallback, err := service.ScopeEval(c.Request.Context(), h.kbRepo, c.GetString("userID"), dataset, requested)
	switch {
	case errors.Is(err, service.ErrNoEvalKBs):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return dataset, nil, false
	case err != nil:
		log.Printf("eval: scope knowledge bases: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		return dataset, nil, false
	}
	return scoped, fallback, true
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
	// DatasetName is the uploaded golden file's name, shown with the run.
	DatasetName string `json:"dataset_name"`
	// GradeAnswers also asks the chat every question and grades its answers,
	// at three model calls per question.
	GradeAnswers bool `json:"grade_answers"`
}

// BuiltInDatasetName labels runs that used the server's embedded dataset.
const BuiltInDatasetName = "Built-in golden set"

// evalKB is a knowledge base as named when an evaluation was created.
type evalKB struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// datasetLabel cleans an uploaded file name for display: no path, no control
// characters, at most 200 characters.
func datasetLabel(name string, uploaded bool) string {
	if !uploaded {
		return BuiltInDatasetName
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	if name == "" {
		return "Uploaded dataset"
	}
	return name
}

// kbNamesJSON snapshots the names of the knowledge bases a run searches.
func (h *EvalHandler) kbNamesJSON(ctx context.Context, userID string, ids []string) string {
	names := map[string]string{}
	if list, err := h.kbRepo.ListByUserID(ctx, userID); err == nil {
		for _, kb := range list {
			names[kb.ID] = kb.Name
		}
	} else {
		log.Printf("eval: list knowledge bases for names: %v", err)
	}
	out := make([]evalKB, 0, len(ids))
	for _, id := range ids {
		out = append(out, evalKB{ID: id, Name: names[id]})
	}
	data, _ := json.Marshal(out)
	return string(data)
}

// CreateJob starts an asynchronous evaluation and returns the pending job.
func (h *EvalHandler) CreateJob(c *gin.Context) {
	userID := c.GetString("userID")
	if _, ok := requireKeys(c, h.keys, service.CapEmbedding, service.CapModel); !ok {
		return
	}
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

	dataset, fallbackKBIDs, ok := h.scope(c, dataset, req.KBIDs)
	if !ok {
		return
	}

	datasetJSON, err := json.Marshal(dataset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	jobKBIDs := "" // empty means "all your knowledge bases"
	if len(req.KBIDs) > 0 {
		jobKBIDs = strings.Join(fallbackKBIDs, ",")
	}
	job := &models.EvalJob{
		ID:          uuid.New().String(),
		UserID:      userID,
		KBIDs:       jobKBIDs,
		Dataset:     string(datasetJSON),
		Status:      "pending",
		DatasetName: datasetLabel(req.DatasetName, req.Dataset != nil),
		QueryCount:  len(dataset.Queries),
		KBNames:     h.kbNamesJSON(c.Request.Context(), userID, service.EvalSearchedKBIDs(dataset, fallbackKBIDs)),
	}
	if err := h.jobRepo.Create(c.Request.Context(), job); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	go h.runJob(userID, job.ID, fallbackKBIDs, dataset, req.GradeAnswers)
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
	if err != nil || job.UserID != c.GetString("userID") {
		c.JSON(http.StatusNotFound, gin.H{"error": "evaluation job not found"})
		return
	}
	c.JSON(http.StatusOK, evalJobResponseFromModel(job))
}

// DeleteJob removes one of the caller's finished evaluations. A job still
// queued or running answers 409: its runner would write the report back.
func (h *EvalHandler) DeleteJob(c *gin.Context) {
	userID := c.GetString("userID")
	job, err := h.jobRepo.GetByID(c.Request.Context(), c.Param("id"))
	if err != nil || job.UserID != userID {
		c.JSON(http.StatusNotFound, gin.H{"error": "evaluation job not found"})
		return
	}
	if job.Status != "completed" && job.Status != "failed" {
		c.JSON(http.StatusConflict, gin.H{"error": "this evaluation is still running"})
		return
	}
	deleted, err := h.jobRepo.Delete(c.Request.Context(), job.ID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete evaluation"})
		return
	}
	if !deleted {
		c.JSON(http.StatusNotFound, gin.H{"error": "evaluation job not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// jobContext builds the background context for an eval job: the job owner's
// own keys, never the requester's request context.
func jobContext(keys userKeys, userID, jobID string) (context.Context, error) {
	return keys.WithUserKeys(trace.Ensure(context.Background(), "eval", jobID), userID)
}

// runJob runs a dataset already scoped to the job owner's knowledge bases.
func (h *EvalHandler) runJob(userID, jobID string, fallbackKBIDs []string, dataset evaldata.Dataset, gradeAnswers bool) {
	ctx, err := jobContext(h.keys, userID, jobID)
	if err != nil {
		log.Printf("eval job %s: load user keys: %v", jobID, err)
		h.updateJob(context.Background(), jobID, "failed", "", "Could not load your keys")
		return
	}
	h.updateJob(ctx, jobID, "processing", "", "")

	report, err := h.runEval(ctx, dataset, fallbackKBIDs)
	if err != nil {
		h.updateJob(ctx, jobID, "failed", "", err.Error())
		return
	}
	if h.chat != nil {
		if err := h.chat.ScoreContext(ctx, dataset, fallbackKBIDs, report); err != nil {
			log.Printf("eval job %s: some questions have no context score: %v", jobID, err)
		}
		if gradeAnswers {
			h.chat.ScoreAnswers(ctx, userID, dataset, fallbackKBIDs, report)
		}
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
	ID          string          `json:"id"`
	KBIDs       string          `json:"kb_ids"`
	DatasetName string          `json:"dataset_name"`
	QueryCount  int             `json:"query_count"`
	KBs         []evalKB        `json:"knowledge_bases"`
	Status      string          `json:"status"`
	Report      json.RawMessage `json:"report,omitempty"`
	Error       string          `json:"error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func evalJobResponseFromModel(job *models.EvalJob) evalJobResponse {
	resp := evalJobResponse{
		ID:          job.ID,
		KBIDs:       job.KBIDs,
		DatasetName: job.DatasetName,
		QueryCount:  job.QueryCount,
		KBs:         []evalKB{},
		Status:      job.Status,
		Error:       job.Error,
		CreatedAt:   job.CreatedAt,
		UpdatedAt:   job.UpdatedAt,
	}
	if job.KBNames != "" {
		_ = json.Unmarshal([]byte(job.KBNames), &resp.KBs)
	}
	if job.Report != "" && job.Report != "null" {
		resp.Report = json.RawMessage(job.Report)
	}
	return resp
}
