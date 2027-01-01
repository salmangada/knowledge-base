package handler

import (
	"context"
	"errors"

	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
)

type KnowledgeBaseHandler struct {
	kbRepo  repository.KnowledgeBaseRepository
	deleter kbDeleter
}

// kbDeleter deletes a knowledge base together with its documents and their
// data (DocumentService.DeleteKnowledgeBase).
type kbDeleter interface {
	DeleteKnowledgeBase(ctx context.Context, userID, kbID string) error
}

func NewKnowledgeBaseHandler(kbRepo repository.KnowledgeBaseRepository, deleter kbDeleter) *KnowledgeBaseHandler {
	return &KnowledgeBaseHandler{kbRepo: kbRepo, deleter: deleter}
}

type createKBRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

type updateKBRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"` // pointer so it can be cleared
}

func (h *KnowledgeBaseHandler) Create(c *gin.Context) {
	var req createKBRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("userID")
	kb := &models.KnowledgeBase{
		ID:          uuid.New().String(),
		UserID:      userID,
		Name:        req.Name,
		Description: req.Description,
		Type:        models.KBTypeGeneral,
	}

	if err := h.kbRepo.Create(c.Request.Context(), kb); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create knowledge base"})
		return
	}

	c.JSON(http.StatusCreated, kb)
}

func (h *KnowledgeBaseHandler) List(c *gin.Context) {
	userID := c.GetString("userID")
	kbs, err := h.kbRepo.ListByUserID(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list knowledge bases"})
		return
	}
	c.JSON(http.StatusOK, kbs)
}

// ownedKB loads a knowledge base the caller owns; otherwise it answers 404
// (never 403) and returns nil. A section of Graph is not a knowledge base.
func (h *KnowledgeBaseHandler) ownedKB(c *gin.Context, id string) *models.KnowledgeBase {
	kb, err := h.kbRepo.GetByID(c.Request.Context(), id)
	if err != nil || kb.UserID != c.GetString("userID") || kb.Type == models.KBTypeGraph {
		c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
		return nil
	}
	return kb
}

func (h *KnowledgeBaseHandler) Get(c *gin.Context) {
	kb := h.ownedKB(c, c.Param("id"))
	if kb == nil {
		return
	}
	c.JSON(http.StatusOK, kb)
}

func (h *KnowledgeBaseHandler) Update(c *gin.Context) {
	id := c.Param("id")
	var req updateKBRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	kb := h.ownedKB(c, id)
	if kb == nil {
		return
	}

	if req.Name != "" {
		kb.Name = req.Name
	}
	if req.Description != nil {
		kb.Description = *req.Description
	}

	if err := h.kbRepo.Update(c.Request.Context(), kb); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update knowledge base"})
		return
	}

	c.JSON(http.StatusOK, kb)
}

func (h *KnowledgeBaseHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	if h.ownedKB(c, id) == nil {
		return
	}
	if err := h.deleter.DeleteKnowledgeBase(c.Request.Context(), c.GetString("userID"), id); err != nil {
		if errors.Is(err, service.ErrKBNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete knowledge base"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}
