package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
)

func TestWriteDocError_DuplicateIs409WithExistingDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	existing := &models.Document{ID: "doc-1", Title: "notes", Status: models.DocStatusReady}
	writeDocError(c, fmt.Errorf("upload: %w", &service.DuplicateDocumentError{Existing: existing}))

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	var body struct {
		Error    string          `json:"error"`
		Code     string          `json:"code"`
		Document models.Document `json:"document"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "duplicate_document" || body.Document.ID != "doc-1" || body.Error == "" {
		t.Errorf("body = %+v, want code duplicate_document, the existing document and a message", body)
	}
}
