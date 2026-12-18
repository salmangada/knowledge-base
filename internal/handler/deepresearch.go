package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/deepresearch"
)

const ssePing = 15 * time.Second

type deepResearchService interface {
	Create(ctx context.Context, userID string, in deepresearch.CreateInput) (*models.ResearchReport, error)
	List(ctx context.Context, userID string) ([]*models.ResearchReport, error)
	Get(ctx context.Context, userID, id string) (*models.ResearchReport, error)
	Cancel(ctx context.Context, userID, id string) error
	Delete(ctx context.Context, userID, id string) error
	Events(ctx context.Context, userID, id string, after int) ([]deepresearch.Event, <-chan deepresearch.Event, func(), error)
	Replay(ctx context.Context, userID, id string, after int) ([]deepresearch.Event, error)
}

type DeepResearchHandler struct {
	svc         deepResearchService
	settingsSvc userKeys
}

func NewDeepResearchHandler(svc *deepresearch.Service, settingsSvc *service.SettingsService) *DeepResearchHandler {
	return &DeepResearchHandler{svc: svc, settingsSvc: settingsSvc}
}

type reportResponse struct {
	ID             string          `json:"id"`
	Query          string          `json:"query"`
	Title          string          `json:"title"`
	Preset         string          `json:"preset"`
	SourcesMode    string          `json:"sources_mode"`
	KBIDs          json.RawMessage `json:"kb_ids"`
	SearchProvider string          `json:"search_provider"`
	LLMProvider    string          `json:"llm_provider"`
	LLMModel       string          `json:"llm_model"`
	Status         string          `json:"status"`
	Outline        json.RawMessage `json:"outline"`
	ReportMD       *string         `json:"report_md,omitempty"`
	Sources        json.RawMessage `json:"sources"`
	Stats          json.RawMessage `json:"stats"`
	Error          string          `json:"error"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	CompletedAt    *time.Time      `json:"completed_at"`
}

// rawJSON returns s when it is valid JSON of the wanted kind, else fallback.
func rawJSON(s string, open byte, fallback string) json.RawMessage {
	s = strings.TrimSpace(s)
	if s == "" || s[0] != open || !json.Valid([]byte(s)) {
		return json.RawMessage(fallback)
	}
	return json.RawMessage(s)
}

func toReportResponse(r *models.ResearchReport, withBody bool) reportResponse {
	out := reportResponse{
		ID: r.ID, Query: r.Query, Title: r.Title, Preset: r.Preset, SourcesMode: r.SourcesMode,
		KBIDs:          rawJSON(r.KBIDs, '[', "[]"),
		SearchProvider: r.SearchProvider, LLMProvider: r.LLMProvider, LLMModel: r.LLMModel,
		Status:  r.Status,
		Outline: rawJSON(r.Outline, '{', "null"),
		Sources: rawJSON(r.Sources, '[', "[]"),
		Stats:   rawJSON(r.Stats, '{', "{}"),
		Error:   r.Error, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, CompletedAt: r.CompletedAt,
	}
	if withBody {
		md := r.ReportMD
		out.ReportMD = &md
	}
	return out
}

func (h *DeepResearchHandler) fail(c *gin.Context, err error) {
	var ve *deepresearch.ValidationError
	var busy *deepresearch.ErrUserBusy
	switch {
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Msg})
	case errors.Is(err, deepresearch.ErrNoPersonalKey), errors.Is(err, deepresearch.ErrWebUnavailable):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, deepresearch.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Report not found"})
	case errors.As(err, &busy):
		c.JSON(http.StatusConflict, gin.H{"error": "A deep research run is already in progress", "report_id": busy.ReportID})
	case errors.Is(err, deepresearch.ErrShuttingDown):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "The server is restarting; try again shortly"})
	default:
		slog.Error("deepresearch handler", "path", c.FullPath(), "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
	}
}

// deepResearchCaps are the capabilities a run needs for its sources_mode.
func deepResearchCaps(mode string) []service.Capability {
	switch strings.TrimSpace(mode) {
	case "kb":
		return []service.Capability{service.CapPersonalModel, service.CapEmbedding}
	case "both":
		return []service.Capability{service.CapPersonalModel, service.CapSearch, service.CapEmbedding}
	default: // "web", empty, or invalid (the service rejects invalid modes)
		return []service.Capability{service.CapPersonalModel, service.CapSearch}
	}
}

func (h *DeepResearchHandler) Create(c *gin.Context) {
	var in deepresearch.CreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	userID := c.GetString("userID")
	ctx, ok := requireKeys(c, h.settingsSvc, deepResearchCaps(in.SourcesMode)...)
	if !ok {
		return
	}
	rep, err := h.svc.Create(ctx, userID, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, toReportResponse(rep, true))
}

func (h *DeepResearchHandler) List(c *gin.Context) {
	reps, err := h.svc.List(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		h.fail(c, err)
		return
	}
	out := make([]reportResponse, 0, len(reps))
	for _, r := range reps {
		out = append(out, toReportResponse(r, false))
	}
	c.JSON(http.StatusOK, out)
}

func (h *DeepResearchHandler) Get(c *gin.Context) {
	rep, err := h.svc.Get(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, toReportResponse(rep, true))
}

func (h *DeepResearchHandler) Cancel(c *gin.Context) {
	if err := h.svc.Cancel(c.Request.Context(), c.GetString("userID"), c.Param("id")); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "cancelling"})
}

func (h *DeepResearchHandler) Delete(c *gin.Context) {
	if err := h.svc.Delete(c.Request.Context(), c.GetString("userID"), c.Param("id")); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Events streams progress as SSE: persisted events after ?after=, then live.
func (h *DeepResearchHandler) Events(c *gin.Context) {
	userID, id := c.GetString("userID"), c.Param("id")
	after, _ := strconv.Atoi(c.Query("after"))
	if after < 0 {
		after = 0
	}
	ctx := c.Request.Context()
	replay, live, stop, err := h.svc.Events(ctx, userID, id, after)
	if err != nil {
		h.fail(c, err)
		return
	}
	defer stop()
	streamReport(c, replay, live, live == nil, ssePing, func(a int) ([]deepresearch.Event, error) {
		// The request may be ending; the refetch only matters while it is live.
		return h.svc.Replay(ctx, userID, id, a)
	})
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

func reportSlug(title string) string {
	s := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		return "research-report"
	}
	return s
}

func (h *DeepResearchHandler) Download(c *gin.Context) {
	rep, err := h.svc.Get(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	if rep.Status != "completed" {
		c.JSON(http.StatusConflict, gin.H{"error": "Report is not completed"})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+reportSlug(rep.Title)+`.md"`)
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(rep.ReportMD))
}
