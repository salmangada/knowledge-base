package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service"
)

type SettingsHandler struct {
	settingsSvc *service.SettingsService
}

func NewSettingsHandler(settingsSvc *service.SettingsService) *SettingsHandler {
	return &SettingsHandler{settingsSvc: settingsSvc}
}

func (h *SettingsHandler) Get(c *gin.Context) {
	userID := c.GetString("userID")
	settings, err := h.settingsSvc.Get(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, settings)
}

type testKeyRequest struct {
	Target string  `json:"target"`
	APIKey *string `json:"api_key"`
}

// Test checks a key (the unsaved one in the body, else the saved one).
func (h *SettingsHandler) Test(c *gin.Context) {
	var req testKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	ok, msg, err := h.settingsSvc.TestKey(c.Request.Context(), c.GetString("userID"), req.Target, req.APIKey)
	if errors.Is(err, service.ErrUnknownTestTarget) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unknown target"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		return
	}
	resp := gin.H{"ok": ok}
	if msg != "" {
		resp["message"] = msg
	}
	c.JSON(http.StatusOK, resp)
}

func (h *SettingsHandler) Update(c *gin.Context) {
	userID := c.GetString("userID")

	var req service.UpdateSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.settingsSvc.Save(c.Request.Context(), userID, &req); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	settings, err := h.settingsSvc.Get(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, settings)
}
