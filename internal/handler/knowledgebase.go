package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

type KnowledgeBaseHandler struct {
	kbRepo      repository.KnowledgeBaseRepository
	profileRepo repository.ResumeProfileRepository
}

func NewKnowledgeBaseHandler(kbRepo repository.KnowledgeBaseRepository, profileRepo repository.ResumeProfileRepository) *KnowledgeBaseHandler {
	return &KnowledgeBaseHandler{kbRepo: kbRepo, profileRepo: profileRepo}
}

type createKBRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
	Type        string `json:"type"`
}

type updateKBRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"` // pointer so it can be cleared
	Type        string  `json:"type"`
}

func (h *KnowledgeBaseHandler) Create(c *gin.Context) {
	var req createKBRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	kbType := req.Type
	if kbType == "" {
		kbType = "general"
	}

	userID := c.GetString("userID")
	kb := &models.KnowledgeBase{
		ID:          uuid.New().String(),
		UserID:      userID,
		Name:        req.Name,
		Description: req.Description,
		Type:        kbType,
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
	if req.Description != nil {
		kb.Description = *req.Description
	}
	if req.Type != "" {
		kb.Type = req.Type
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

// ListProfiles returns all candidate resume profiles for a knowledge base
func (h *KnowledgeBaseHandler) ListProfiles(c *gin.Context) {
	kbID := c.Param("id")

	// Verify the KB exists and is resume type
	kb, err := h.kbRepo.GetByID(c.Request.Context(), kbID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
		return
	}
	if kb.Type != "resume" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "knowledge base is not of type 'resume'"})
		return
	}

	profiles, err := h.profileRepo.ListByKnowledgeBaseID(c.Request.Context(), kbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list profiles"})
		return
	}

	c.JSON(http.StatusOK, profiles)
}

// GetDocumentProfile returns the resume profile for a specific document
func (h *KnowledgeBaseHandler) GetDocumentProfile(c *gin.Context) {
	docID := c.Param("id")

	profile, err := h.profileRepo.GetByDocumentID(c.Request.Context(), docID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "resume profile not found"})
		return
	}

	c.JSON(http.StatusOK, profile)
}
