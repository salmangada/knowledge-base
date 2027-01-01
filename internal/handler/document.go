package handler

import (
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/middleware"
	"github.com/salman/knowledge-base/internal/models"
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
	for _, nf := range []error{service.ErrDocNotFound, service.ErrFileGone, service.ErrKBNotFound, service.ErrSessionNotFound} {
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
	case errors.Is(err, service.ErrDocNotProcessable), errors.Is(err, service.ErrDocNotPausable),
		errors.Is(err, service.ErrDocNotReady), errors.Is(err, service.ErrSummariesOff), errors.Is(err, service.ErrNoSummaryInGraph):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrInvalidUpload), errors.Is(err, service.ErrNeedEmbeddingKey),
		errors.Is(err, service.ErrNeedModelKey):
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
	if middleware.IsBodyTooLarge(err) {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file is larger than the upload limit"})
		return
	}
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

// defaultChunkPage is the page size of GetChunks when none is asked for.
const defaultChunkPage = 50

// GetChunks returns one page of a document's chunks (?offset, ?limit, ?q) and the total.
func (h *DocumentHandler) GetChunks(c *gin.Context) {
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, err := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(defaultChunkPage)))
	if err != nil || limit <= 0 {
		limit = defaultChunkPage
	}
	limit = min(limit, service.MaxChunkPage)
	offset = max(offset, 0)
	chunks, total, err := h.docSvc.ChunkPage(c.Request.Context(), c.GetString("userID"), c.Param("id"), c.Query("q"), offset, limit)
	if err != nil {
		writeDocError(c, err)
		return
	}
	if chunks == nil {
		chunks = []*models.Chunk{}
	}
	c.JSON(http.StatusOK, gin.H{"chunks": chunks, "total": total, "offset": offset, "limit": limit})
}

// Overview returns a document's summary, processing trace and chunk progress.
func (h *DocumentHandler) Overview(c *gin.Context) {
	out, err := h.docSvc.Overview(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// File streams the uploaded file. Only PDFs may be shown in the browser; any
// other type (HTML, SVG) is a download, so it cannot run as part of the site.
func (h *DocumentHandler) File(c *gin.Context) {
	doc, file, err := h.docSvc.OpenFile(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	defer file.Close()

	contentType, disposition := "application/octet-stream", "attachment"
	if strings.EqualFold(filepath.Ext(doc.FileName), ".pdf") {
		contentType, disposition = "application/pdf", "inline"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": doc.FileName}))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	if seeker, ok := file.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, "", time.Time{}, seeker) // answers byte ranges
		return
	}
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, file); err != nil {
		log.Printf("sending the file of document %s failed: %v", doc.ID, err)
	}
}

func (h *DocumentHandler) Delete(c *gin.Context) {
	if err := h.docSvc.Delete(c.Request.Context(), c.GetString("userID"), c.Param("id")); err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// Process starts, retries or resumes a document from its last finished stage.
func (h *DocumentHandler) Process(c *gin.Context) {
	doc, err := h.docSvc.Process(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// Pause stops a queued or processing document until it is resumed (Process).
func (h *DocumentHandler) Pause(c *gin.Context) {
	doc, err := h.docSvc.Pause(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// StartOver processes a document again from scratch.
func (h *DocumentHandler) StartOver(c *gin.Context) {
	doc, err := h.docSvc.StartOver(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeDocError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// Resummarize writes the summary of a ready document again.
func (h *DocumentHandler) Resummarize(c *gin.Context) {
	doc, err := h.docSvc.Resummarize(c.Request.Context(), c.GetString("userID"), c.Param("id"))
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
