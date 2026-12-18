package handler

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

type researchStreamer interface {
	StreamResearch(ctx context.Context, req *service.ResearchRequest, eventBus *event.EventBus) error
}

type researchKeys interface {
	userKeys
	SearchCatalog(ctx context.Context, userID string) ([]websearch.Availability, error)
}

type ResearchHandler struct {
	researchSvc researchStreamer
	settingsSvc researchKeys
}

func NewResearchHandler(researchSvc researchStreamer, settingsSvc researchKeys) *ResearchHandler {
	return &ResearchHandler{researchSvc: researchSvc, settingsSvc: settingsSvc}
}

type researchChatRequest struct {
	Query          string        `json:"query" binding:"required"`
	Model          string        `json:"model,omitempty"`
	Provider       string        `json:"provider,omitempty"`
	SearchProvider string        `json:"search_provider,omitempty"`
	History        []llm.Message `json:"history,omitempty"`
}

// Providers lists every web search engine with whether the user can use it.
func (h *ResearchHandler) Providers(c *gin.Context) {
	list, err := h.settingsSvc.SearchCatalog(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		log.Printf("load search catalog: path=%s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		return
	}
	if list == nil {
		list = []websearch.Availability{}
	}
	c.JSON(http.StatusOK, list)
}

func (h *ResearchHandler) Chat(c *gin.Context) {
	var req researchChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, ok := requireKeys(c, h.settingsSvc, service.CapModel, service.CapSearch)
	if !ok {
		return
	}
	if websearch.RegistryFrom(ctx).Empty() {
		c.JSON(http.StatusBadRequest, gin.H{"error": service.ErrNeedSearchKey.Error()})
		return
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
