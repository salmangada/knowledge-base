package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service"
)

type ResearchHandler struct {
	researchSvc *service.ResearchService
}

func NewResearchHandler(researchSvc *service.ResearchService) *ResearchHandler {
	return &ResearchHandler{researchSvc: researchSvc}
}

type researchChatRequest struct {
	Query    string `json:"query" binding:"required"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
}

func (h *ResearchHandler) Chat(c *gin.Context) {
	var req researchChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	researchReq := &service.ResearchRequest{
		Query:    req.Query,
		Model:    req.Model,
		Provider: req.Provider,
	}

	eventBus := event.NewEventBus()

	go func() {
		if err := h.researchSvc.StreamResearch(c.Request.Context(), researchReq, eventBus); err != nil {
			eventBus.Emit(c.Request.Context(), event.Event{
				Type: event.EventChatError,
				Data: event.ErrorData{Message: err.Error()},
			})
		}
	}()

	event.StreamToSSE(c, eventBus)
}
