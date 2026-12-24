package handler

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service"
)

type DocumentHandler struct {
	docSvc *service.DocumentService
}

func NewDocumentHandler(docSvc *service.DocumentService) *DocumentHandler {
	return &DocumentHandler{docSvc: docSvc}
}

// writeNotFound answers 404 when err means the resource is missing or owned
// by someone else (never 403, so IDs cannot be probed). It reports whether it
// wrote the response.
func writeNotFound(c *gin.Context, err error) bool {
	for _, nf := range []error{service.ErrDocNotFound, service.ErrKBNotFound, service.ErrSessionNotFound} {
		if errors.Is(err, nf) {
			c.JSON(http.StatusNotFound, gin.H{"error": nf.Error()})
			return true
		}
	}
	return false
}

// writeDocError maps service errors: ownership mismatches become 404 (never
// 403, so IDs cannot be probed), readiness problems 400, the rest 500.
func writeDocError(c *gin.Context, err error) {
	switch {
	case writeNotFound(c, err):
	case errors.As(err, new(*service.DuplicateDocumentError)):
		var dup *service.DuplicateDocumentError
		errors.As(err, &dup)
		c.JSON(http.StatusConflict, gin.H{
			"error":    dup.Error(),
			"code":     "duplicate_document",
			"document": dup.Existing,
		})
	case errors.Is(err, service.ErrDocNotProcessable):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrInvalidUpload), errors.Is(err, service.ErrNeedEmbeddingKey):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		log.Printf("document request failed: path=%s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
	}
}

func (h *DocumentHandler) Upload(c *gin.Context) {
	kbID := c.Param("id")
	userID := c.GetString("userID")

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}
	defer file.Close()

	doc, err := h.docSvc.Upload(c.Request.Context(), userID, kbID, file, header)
	if err != nil {
		writeDocError(c, err)
		return
	}

	c.JSON(http.StatusCreated, doc)
}

func (h *DocumentHandler) List(c *gin.Context) {
	kbID := c.Param("id")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	docs, total, err := h.docSvc.List(c.Request.Context(), c.GetString("userID"), kbID, page, pageSize)
	if err != nil {
		writeDocError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"documents": docs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *DocumentHandler) Get(c *gin.Context) {
	doc, err := h.docSvc.Get(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

func (h *DocumentHandler) GetChunks(c *gin.Context) {
	chunks, err := h.docSvc.GetChunks(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"chunks": chunks})
}

func (h *DocumentHandler) Delete(c *gin.Context) {
	if err := h.docSvc.Delete(c.Request.Context(), c.GetString("userID"), c.Param("id")); err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// Process starts or retries a document that is waiting for a key or failed.
func (h *DocumentHandler) Process(c *gin.Context) {
	doc, err := h.docSvc.Process(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// ProcessPending starts every document waiting for a key, optionally within one knowledge base.
func (h *DocumentHandler) ProcessPending(c *gin.Context) {
	var req struct {
		KnowledgeBaseID string `json:"knowledge_base_id"`
	}
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}
	n, err := h.docSvc.ProcessPending(c.Request.Context(), c.GetString("userID"), req.KnowledgeBaseID)
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"started": n})
}
