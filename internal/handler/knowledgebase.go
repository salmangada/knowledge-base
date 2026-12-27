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
	kbRepo      repository.KnowledgeBaseRepository
	profileRepo repository.ResumeProfileRepository
	deleter     kbDeleter
}

// kbDeleter deletes a knowledge base together with its documents and their
// data (DocumentService.DeleteKnowledgeBase).
type kbDeleter interface {
	DeleteKnowledgeBase(ctx context.Context, userID, kbID string) error
}

func NewKnowledgeBaseHandler(kbRepo repository.KnowledgeBaseRepository, profileRepo repository.ResumeProfileRepository, deleter kbDeleter) *KnowledgeBaseHandler {
	return &KnowledgeBaseHandler{kbRepo: kbRepo, profileRepo: profileRepo, deleter: deleter}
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

// ownedKB loads a knowledge base the caller owns; otherwise it answers 404
// (never 403) and returns nil.
func (h *KnowledgeBaseHandler) ownedKB(c *gin.Context, id string) *models.KnowledgeBase {
	kb, err := h.kbRepo.GetByID(c.Request.Context(), id)
	if err != nil || kb.UserID != c.GetString("userID") {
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

// ListProfiles returns all candidate resume profiles for a knowledge base
func (h *KnowledgeBaseHandler) ListProfiles(c *gin.Context) {
	kbID := c.Param("id")

	// Verify the KB exists and is resume type
	kb := h.ownedKB(c, kbID)
	if kb == nil {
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
	// The profile belongs to a document in a knowledge base; the caller must own
	// that knowledge base. A mismatch answers the same 404 as a missing profile.
	kb, err := h.kbRepo.GetByID(c.Request.Context(), profile.KnowledgeBaseID)
	if err != nil || kb.UserID != c.GetString("userID") {
		c.JSON(http.StatusNotFound, gin.H{"error": "resume profile not found"})
		return
	}

	c.JSON(http.StatusOK, profile)
}
