package handler

import (
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service"
)

type ChatHandler struct {
	chatSvc     *service.ChatService
	settingsSvc userKeys
}

func NewChatHandler(chatSvc *service.ChatService, settingsSvc userKeys) *ChatHandler {
	return &ChatHandler{chatSvc: chatSvc, settingsSvc: settingsSvc}
}

type chatRequest struct {
	Query            string   `json:"query" binding:"required"`
	KnowledgeBaseIDs []string `json:"knowledge_base_ids"`
	// DocumentIDs optionally limits the chat to these documents.
	DocumentIDs []string `json:"document_ids"`
	Model       string   `json:"model,omitempty"`
	Provider    string   `json:"provider,omitempty"`
}

func (h *ChatHandler) Chat(c *gin.Context) {
	var req chatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("userID")
	sessionID := c.Param("session_id")
	ctx, ok := requireKeys(c, h.settingsSvc, service.CapEmbedding, service.CapModel)
	if !ok {
		return
	}

	kbIDs, err := h.chatSvc.AuthorizeChat(ctx, userID, sessionID, req.KnowledgeBaseIDs)
	if err != nil {
		writeChatError(c, err)
		return
	}
	docIDs, kbIDs, err := h.chatSvc.AuthorizeDocuments(ctx, userID, req.DocumentIDs, kbIDs)
	if err != nil {
		writeChatError(c, err)
		return
	}

	chatReq := &service.ChatRequest{
		SessionID:        sessionID,
		Query:            req.Query,
		KnowledgeBaseIDs: kbIDs,
		DocumentIDs:      docIDs,
		Model:            req.Model,
		Provider:         req.Provider,
	}

	eventBus := event.NewEventBus()

	// Start chat pipeline in background
	go func() {
		if err := h.chatSvc.StreamChat(ctx, chatReq, userID, eventBus); err != nil {
			eventBus.Emit(ctx, event.Event{
				Type: event.EventChatError,
				Data: event.ErrorData{Message: err.Error()},
			})
		}
	}()

	// Stream SSE to client (blocking)
	event.StreamToSSE(c, eventBus)
}

// Session management endpoints

type createSessionRequest struct {
	Title           string `json:"title"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
}

func (h *ChatHandler) CreateSession(c *gin.Context) {
	var req createSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("userID")
	session, err := h.chatSvc.CreateSession(c.Request.Context(), userID, req.Title, req.KnowledgeBaseID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, session)
}

func (h *ChatHandler) ListSessions(c *gin.Context) {
	userID := c.GetString("userID")
	sessions, err := h.chatSvc.ListSessions(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, sessions)
}

func (h *ChatHandler) GetMessages(c *gin.Context) {
	sessionID := c.Param("id")
	limit := 100
	if l, err := strconv.Atoi(c.DefaultQuery("limit", "100")); err == nil && l > 0 {
		limit = l
	}

	messages, err := h.chatSvc.GetMessages(c.Request.Context(), c.GetString("userID"), sessionID, limit)
	if err != nil {
		writeChatError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"messages": messages})
}

type updateSessionRequest struct {
	Title string `json:"title" binding:"required"`
}

func (h *ChatHandler) UpdateSession(c *gin.Context) {
	sessionID := c.Param("id")
	var req updateSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	session, err := h.chatSvc.UpdateSession(c.Request.Context(), c.GetString("userID"), sessionID, req.Title)
	if err != nil {
		writeChatError(c, err)
		return
	}
	c.JSON(http.StatusOK, session)
}

func (h *ChatHandler) DeleteSession(c *gin.Context) {
	sessionID := c.Param("id")
	if err := h.chatSvc.DeleteSession(c.Request.Context(), c.GetString("userID"), sessionID); err != nil {
		writeChatError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// writeChatError answers 404 for a session or knowledge base the caller does
// not own, else 500 without internal detail.
func writeChatError(c *gin.Context, err error) {
	if writeNotFound(c, err) {
		return
	}
	log.Printf("chat request failed: path=%s: %v", c.FullPath(), err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
}
