package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
)

type ResearchHandler struct {
	researchSvc *service.ResearchService
	settingsSvc *service.SettingsService
}

func NewResearchHandler(researchSvc *service.ResearchService, settingsSvc *service.SettingsService) *ResearchHandler {
	return &ResearchHandler{researchSvc: researchSvc, settingsSvc: settingsSvc}
}

type researchChatRequest struct {
	Query          string        `json:"query" binding:"required"`
	Model          string        `json:"model,omitempty"`
	Provider       string        `json:"provider,omitempty"`
	SearchProvider string        `json:"search_provider,omitempty"`
	History        []llm.Message `json:"history,omitempty"`
}

func (h *ResearchHandler) Chat(c *gin.Context) {
	var req researchChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("userID")
	ctx := c.Request.Context()
	if h.settingsSvc != nil {
		var err error
		ctx, err = h.settingsSvc.WithClients(ctx, userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	researchReq := &service.ResearchRequest{
		Query:          req.Query,
		Model:          req.Model,
		Provider:       req.Provider,
		SearchProvider: req.SearchProvider,
		History:        req.History,
	}

	eventBus := event.NewEventBus()

	go func() {
		if err := h.researchSvc.StreamResearch(ctx, researchReq, eventBus); err != nil {
			eventBus.Emit(ctx, event.Event{
				Type: event.EventChatError,
				Data: event.ErrorData{Message: err.Error()},
			})
		}
	}()

	event.StreamToSSE(c, eventBus)
}
