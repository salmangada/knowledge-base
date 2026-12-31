package handler

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

// Limits on what a user can save, in characters.
const (
	maxReason        = 2000
	maxGoldenText    = 2000
	maxGoldenPhrases = 20
)

// FeedbackHandler serves ratings of answers and the golden set users make
// from them.
type FeedbackHandler struct {
	repo repository.FeedbackRepository
}

func NewFeedbackHandler(repo repository.FeedbackRepository) *FeedbackHandler {
	return &FeedbackHandler{repo: repo}
}

type feedbackRequest struct {
	Rating models.Rating `json:"rating" binding:"required,oneof=up down"`
	Reason string        `json:"reason"`
}

// Save rates one of the caller's answers, replacing an earlier rating.
func (h *FeedbackHandler) Save(c *gin.Context) {
	var req feedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": `rating must be "up" or "down"`})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > maxReason {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The reason is too long."})
		return
	}
	h.done(c, h.repo.Save(c.Request.Context(), c.GetString("userID"), c.Param("id"), req.Rating, reason))
}

// Delete takes a rating back.
func (h *FeedbackHandler) Delete(c *gin.Context) {
	h.done(c, h.repo.Delete(c.Request.Context(), c.GetString("userID"), c.Param("id")))
}

// ListToReview returns the answers the caller rated down.
func (h *FeedbackHandler) ListToReview(c *gin.Context) {
	list, err := h.repo.ListToReview(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"feedback": list})
}

// ListGolden returns the caller's golden set in the dataset format.
func (h *FeedbackHandler) ListGolden(c *gin.Context) {
	list, err := h.repo.ListGolden(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"queries": list})
}

type goldenRequest struct {
	MessageID string   `json:"message_id"`
	Query     string   `json:"query"`
	Evidence  []string `json:"evidence"`
}

// AddGolden turns a question that was answered badly into an evaluation
// question.
func (h *FeedbackHandler) AddGolden(c *gin.Context) {
	var req goldenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	q := &models.GoldenQuestion{ID: uuid.New().String(), UserID: c.GetString("userID"), Query: strings.TrimSpace(req.Query)}
	tooLong := utf8.RuneCountInString(q.Query) > maxGoldenText
	for _, e := range req.Evidence {
		// Matching ignores punctuation, so evidence needs a letter or digit.
		if e = strings.TrimSpace(e); strings.IndexFunc(e, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		tooLong = tooLong || utf8.RuneCountInString(e) > maxGoldenText
		q.Evidence = append(q.Evidence, e)
	}
	switch {
	case q.Query == "" || len(q.Evidence) == 0:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Give the question and the text the right passage contains."})
	case tooLong || len(q.Evidence) > maxGoldenPhrases:
		c.JSON(http.StatusBadRequest, gin.H{"error": "That is too long. Use a short phrase from the passage."})
	default:
		if err := h.repo.AddGolden(c.Request.Context(), q, req.MessageID); err != nil {
			h.fail(c, err)
			return
		}
		c.JSON(http.StatusCreated, q)
	}
}

// DeleteGolden removes a question from the caller's golden set.
func (h *FeedbackHandler) DeleteGolden(c *gin.Context) {
	h.done(c, h.repo.DeleteGolden(c.Request.Context(), c.GetString("userID"), c.Param("id")))
}

func (h *FeedbackHandler) done(c *gin.Context, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *FeedbackHandler) fail(c *gin.Context, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	log.Printf("feedback request failed: path=%s: %v", c.FullPath(), err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
}
