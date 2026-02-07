package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

type KnowledgeBaseHandler struct {
	kbRepo repository.KnowledgeBaseRepository
}

func NewKnowledgeBaseHandler(kbRepo repository.KnowledgeBaseRepository) *KnowledgeBaseHandler {
	return &KnowledgeBaseHandler{kbRepo: kbRepo}
}

type createKBRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

type updateKBRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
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

func (h *KnowledgeBaseHandler) Get(c *gin.Context) {
	id := c.Param("id")
	kb, err := h.kbRepo.GetByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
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

	kb, err := h.kbRepo.GetByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
		return
	}

	if req.Name != "" {
		kb.Name = req.Name
	}
	if req.Description != "" {
		kb.Description = req.Description
	}

	if err := h.kbRepo.Update(c.Request.Context(), kb); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update knowledge base"})
		return
	}

	c.JSON(http.StatusOK, kb)
}

func (h *KnowledgeBaseHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	if err := h.kbRepo.Delete(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete knowledge base"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}
