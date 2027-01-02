package handler

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/middleware"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
)

// GraphHandler serves Graph: sections, their files, and the people, companies
// and connections found in them. Every answer is built from the sections the
// caller may see; anything else is 404.
type GraphHandler struct {
	store    *graph.Store
	files    *service.DocumentService
	sync     *graph.Syncer // nil without a graph database
	searcher *graph.Searcher
	keys     userKeys
}

func NewGraphHandler(store *graph.Store, files *service.DocumentService, sync *graph.Syncer, searcher *graph.Searcher, keys userKeys) *GraphHandler {
	return &GraphHandler{store: store, files: files, sync: sync, searcher: searcher, keys: keys}
}

const (
	maxSectionName = 100
	maxSectionText = 1000
	graphPageSize  = 50
	maxQuestion    = 500
	maxConditions  = 10
)

func writeGraphError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, graph.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, graph.ErrSectionInUse), errors.Is(err, graph.ErrDecided), errors.Is(err, graph.ErrCannotMerge):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, graph.ErrEmptyQuestion):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, graph.ErrSearchOffline):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		writeDocError(c, err)
	}
}

// allowed returns the sections the caller may see, limited to ?section= when
// given. It writes the error itself; ok is false then.
func (h *GraphHandler) allowed(c *gin.Context) (sections []string, ok bool) {
	sections, err := h.store.AllowedSections(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		writeGraphError(c, err)
		return nil, false
	}
	if only := c.Query("section"); only != "" {
		if sections = graph.Narrow(sections, []string{only}); len(sections) == 0 {
			writeGraphError(c, graph.ErrNotFound)
			return nil, false
		}
	}
	return sections, true
}

// section loads the :id section of the caller, or answers 404.
func (h *GraphHandler) section(c *gin.Context) (graph.Section, bool) {
	sec, err := h.store.Section(c.Request.Context(), c.GetString("userID"), c.Param("id"))
	if err != nil {
		writeGraphError(c, err)
		return sec, false
	}
	return sec, true
}

// Templates lists the kinds of section to start from.
func (h *GraphHandler) Templates(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"templates": graph.Templates(), "kinds": graph.Kinds})
}

// ListSections also says whether the graph database is there.
func (h *GraphHandler) ListSections(c *gin.Context) {
	ids, ok := h.allowed(c)
	if !ok {
		return
	}
	sections, err := h.store.ListSections(c.Request.Context(), ids, ids)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	waiting, err := h.store.Waiting(c.Request.Context(), ids)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"sections": sections,
		"database": gin.H{"enabled": h.sync != nil, "connected": h.sync.Connected(), "waiting": waiting}})
}

func (h *GraphHandler) GetSection(c *gin.Context) {
	if sec, ok := h.section(c); ok {
		c.JSON(http.StatusOK, sec)
	}
}

type sectionRequest struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Template    string        `json:"template"`
	Schema      *graph.Schema `json:"schema"` // for a custom section
	LinkAcross  *bool         `json:"link_across"`
}

// bind reads the request and checks the texts.
func (r *sectionRequest) bind(c *gin.Context) bool {
	if err := c.ShouldBindJSON(r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request could not be read"})
		return false
	}
	r.Name, r.Description = strings.Join(strings.Fields(r.Name), " "), strings.TrimSpace(r.Description)
	switch {
	case r.Name == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "Give the section a name"})
	case len([]rune(r.Name)) > maxSectionName || len([]rune(r.Description)) > maxSectionText:
		c.JSON(http.StatusBadRequest, gin.H{"error": "The name or description is too long"})
	default:
		return true
	}
	return false
}

func (h *GraphHandler) CreateSection(c *gin.Context) {
	var req sectionRequest
	if !req.bind(c) {
		return
	}
	sec := graph.Section{ID: uuid.NewString(), UserID: c.GetString("userID"), Name: req.Name, Description: req.Description,
		Template: req.Template, LinkAcross: req.LinkAcross == nil || *req.LinkAcross}
	if tpl, ok := graph.TemplateByID(req.Template); ok {
		sec.Schema = tpl.Schema
	} else if req.Template == graph.TemplateCustom && req.Schema != nil {
		sec.Schema = *req.Schema
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose what the section is about"})
		return
	}
	if err := sec.Schema.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.store.CreateSection(c.Request.Context(), sec); err != nil {
		writeGraphError(c, err)
		return
	}
	h.answerSection(c, http.StatusCreated, sec.ID)
}

// answerSection sends the section as it is now.
func (h *GraphHandler) answerSection(c *gin.Context, status int, id string) {
	sec, err := h.store.Section(c.Request.Context(), c.GetString("userID"), id)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(status, sec)
}

func (h *GraphHandler) UpdateSection(c *gin.Context) {
	sec, ok := h.section(c)
	if !ok {
		return
	}
	var req sectionRequest
	if !req.bind(c) {
		return
	}
	link := sec.LinkAcross
	if req.LinkAcross != nil {
		link = *req.LinkAcross
	}
	if err := h.store.UpdateSection(c.Request.Context(), sec.ID, req.Name, req.Description, link); err != nil {
		writeGraphError(c, err)
		return
	}
	h.answerSection(c, http.StatusOK, sec.ID)
}

// UpdateSchema saves the types. Files read before keep what was found until
// the owner asks to read them again.
func (h *GraphHandler) UpdateSchema(c *gin.Context) {
	sec, ok := h.section(c)
	if !ok {
		return
	}
	var req struct {
		Schema *graph.Schema `json:"schema" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request could not be read"})
		return
	}
	if err := req.Schema.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.store.UpdateSchema(c.Request.Context(), sec.ID, *req.Schema); err != nil {
		writeGraphError(c, err)
		return
	}
	h.answerSection(c, http.StatusOK, sec.ID)
}

func (h *GraphHandler) DeleteSection(c *gin.Context) {
	if err := h.files.DeleteSection(c.Request.Context(), c.GetString("userID"), c.Param("id")); err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// sectionFile is a file with what was found in it.
type sectionFile struct {
	*models.Document
	Graph *graph.FileState `json:"graph,omitempty"`
}

func (h *GraphHandler) ListDocuments(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	if size < 1 || size > 200 {
		size = graphPageSize
	}
	docs, total, err := h.files.ListSectionFiles(c.Request.Context(), c.GetString("userID"), c.Param("id"), page, size)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	states, err := h.store.FileStates(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeGraphError(c, err)
		return
	}
	out := make([]sectionFile, len(docs))
	for i, d := range docs {
		out[i].Document = d
		if st, ok := states[d.ID]; ok {
			out[i].Graph = &st
		}
	}
	c.JSON(http.StatusOK, gin.H{"documents": out, "total": total, "page": max(page, 1), "page_size": size})
}

func (h *GraphHandler) Upload(c *gin.Context) {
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
	doc, err := h.files.UploadToSection(c.Request.Context(), c.GetString("userID"), c.Param("id"), file, header)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusCreated, doc)
}

func (h *GraphHandler) AddText(c *gin.Context) {
	var req struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request could not be read"})
		return
	}
	doc, err := h.files.AddTextToSection(c.Request.Context(), c.GetString("userID"), c.Param("id"), req.Title, req.Text)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusCreated, doc)
}

// ExtractAgain reads the files again that were read with older types.
func (h *GraphHandler) ExtractAgain(c *gin.Context) {
	sec, ok := h.section(c)
	if !ok {
		return
	}
	ids, err := h.store.OutdatedDocuments(c.Request.Context(), sec.ID)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	started, err := h.files.ReadAgain(c.Request.Context(), c.GetString("userID"), sec.ID, ids)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"started": started})
}

// ListEntities filters by ?section=, ?type=, ?q= (part of a name),
// ?across=true (in more than one section) and ?merge_with= (an entity's id).
func (h *GraphHandler) ListEntities(c *gin.Context) {
	sections, ok := h.allowed(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	page = max(page, 1)
	list, total, err := h.store.ListEntities(c.Request.Context(), sections, graph.EntityFilter{
		Type: c.Query("type"), Name: c.Query("q"), Across: c.Query("across") == "true", MergeWith: c.Query("merge_with"),
		Limit: graphPageSize, Offset: (page - 1) * graphPageSize,
	})
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entities": list, "total": total, "page": page, "page_size": graphPageSize})
}

func (h *GraphHandler) GetEntity(c *gin.Context) {
	sections, ok := h.allowed(c)
	if !ok {
		return
	}
	page, err := h.store.Entity(c.Request.Context(), c.Param("id"), sections)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

// Search answers a question, or a form the user edited, from the sections
// asked for (all of the caller's when none are).
func (h *GraphHandler) Search(c *gin.Context) {
	var req struct {
		Query    string      `json:"query"`
		Form     *graph.Form `json:"form"`
		Sections []string    `json:"sections"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request could not be read"})
		return
	}
	if len([]rune(req.Query)) > maxQuestion || (req.Form != nil && len(req.Form.Conditions)+len(req.Form.About) > maxConditions) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The question is too long"})
		return
	}
	userID := c.GetString("userID")
	allowed, err := h.store.AllowedSections(c.Request.Context(), userID)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	q := graph.Question{Text: req.Query, Form: req.Form, Sections: graph.Narrow(allowed, req.Sections), Allowed: allowed}
	if len(q.Sections) == 0 {
		writeGraphError(c, graph.ErrNotFound)
		return
	}
	ctx, err := h.keys.WithUserKeys(c.Request.Context(), userID)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	if req.Form == nil {
		q.Client, q.Model = h.files.GraphModel(ctx)
	}
	answer, err := h.searcher.Search(ctx, q)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, answer)
}

const maxMerged = 20

// Merge joins things that are one under the name the user chose.
func (h *GraphHandler) Merge(c *gin.Context) {
	var req struct {
		IDs  []string `json:"ids"`
		Name string   `json:"name"`
	}
	err := c.ShouldBindJSON(&req)
	seen := map[string]bool{}
	ids := slices.DeleteFunc(req.IDs, func(id string) bool {
		again := seen[id]
		seen[id] = true
		return again || id == ""
	})
	if err != nil || len(ids) < 2 || len(ids) > maxMerged {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose between 2 and " + strconv.Itoa(maxMerged) + " to merge"})
		return
	}
	h.change(c, func(sections []string) error { return h.store.Merge(c.Request.Context(), ids, req.Name, sections) })
}

// Separate gives a file's mention its own page: it was matched wrongly.
func (h *GraphHandler) Separate(c *gin.Context) {
	sections, ok := h.allowed(c)
	if !ok {
		return
	}
	var req struct {
		DocumentID string `json:"document_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "document_id is required"})
		return
	}
	id, err := h.store.SeparateDocument(c.Request.Context(), c.Param("id"), req.DocumentID, sections)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	h.sync.Wake()
	c.JSON(http.StatusOK, gin.H{"entity_id": id})
}

// ListReviews lists the "same or different?" questions and the merges that
// can be undone.
func (h *GraphHandler) ListReviews(c *gin.Context) {
	sections, err := h.store.AllowedSections(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		writeGraphError(c, err)
		return
	}
	section := c.Query("section")
	if section != "" && !slices.Contains(sections, section) {
		writeGraphError(c, graph.ErrNotFound)
		return
	}
	reviews, err := h.store.Reviews(c.Request.Context(), sections, section)
	if err != nil {
		writeGraphError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reviews": reviews})
}

func (h *GraphHandler) AnswerReview(c *gin.Context) {
	var req struct {
		Answer string `json:"answer"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Answer != graph.AnswerSame && req.Answer != graph.AnswerDifferent) {
		c.JSON(http.StatusBadRequest, gin.H{"error": `answer must be "same" or "different"`})
		return
	}
	h.change(c, func(sections []string) error {
		return h.store.Answer(c.Request.Context(), c.Param("id"), sections, req.Answer)
	})
}

func (h *GraphHandler) UndoReview(c *gin.Context) {
	h.change(c, func(sections []string) error { return h.store.Undo(c.Request.Context(), c.Param("id"), sections) })
}

// CorrectFact marks a connection as wrong or right, or takes that back.
func (h *GraphHandler) CorrectFact(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !slices.Contains([]string{graph.ActionHide, graph.ActionConfirm, graph.ActionClear}, req.Action) {
		c.JSON(http.StatusBadRequest, gin.H{"error": `action must be "hide", "confirm" or "clear"`})
		return
	}
	h.change(c, func(sections []string) error {
		return h.store.Correct(c.Request.Context(), c.Param("id"), sections, req.Action)
	})
}

// change runs a change limited to what the caller may see and has it copied
// to the graph database.
func (h *GraphHandler) change(c *gin.Context, run func(sections []string) error) {
	sections, ok := h.allowed(c)
	if !ok {
		return
	}
	if err := run(sections); err != nil {
		writeGraphError(c, err)
		return
	}
	h.sync.Wake()
	c.JSON(http.StatusOK, gin.H{"message": "saved"})
}
