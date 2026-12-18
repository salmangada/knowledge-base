package handler

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service"
)

// userKeys is what handlers need from the settings service: the user's
// readiness, and a context carrying their keys.
type userKeys interface {
	WithUserKeys(ctx context.Context, userID string) (context.Context, error)
	Readiness(ctx context.Context, userID string) (service.Readiness, error)
}

// requireKeys checks the user's readiness for caps and, when ready, returns the
// request context carrying their keys. On failure it writes the response (400
// with the short message, or 500) and returns ok=false.
func requireKeys(c *gin.Context, keys userKeys, caps ...service.Capability) (context.Context, bool) {
	userID := c.GetString("userID")
	ctx := c.Request.Context()
	r, err := keys.Readiness(ctx, userID)
	if err != nil {
		log.Printf("load readiness: path=%s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		return nil, false
	}
	if err := r.Require(caps...); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	ctx, err = keys.WithUserKeys(ctx, userID)
	if err != nil {
		log.Printf("load user keys: path=%s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal error"})
		return nil, false
	}
	return ctx, true
}
