package router

import (
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/handler"
	"github.com/salman/knowledge-base/internal/middleware"
)

// Options holds the HTTP limits and origins the router enforces.
type Options struct {
	CORSOrigins    []string // cross-origin callers allowed; none = same-origin only
	MaxBodyBytes   int64    // cap for every request body except uploads
	MaxUploadBytes int64    // cap for a document upload request
}

// privateProxies are the addresses whose X-Forwarded-For is trusted.
var privateProxies = []string{"127.0.0.1", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

// uploadRoutes take a file, so their bodies may be larger.
var uploadRoutes = []string{"/api/v1/knowledge-bases/:id/documents", "/api/v1/graph/sections/:id/documents"}

func NewRouter(
	jwtSecret string,
	opts Options,
	authHandler *handler.AuthHandler,
	docHandler *handler.DocumentHandler,
	chatHandler *handler.ChatHandler,
	searchHandler *handler.SearchHandler,
	kbHandler *handler.KnowledgeBaseHandler,
	researchHandler *handler.ResearchHandler,
	settingsHandler *handler.SettingsHandler,
	evalHandler *handler.EvalHandler,
	deepResearchHandler *handler.DeepResearchHandler,
	feedbackHandler *handler.FeedbackHandler,
	graphHandler *handler.GraphHandler,
) *gin.Engine {
	r := gin.New()
	if err := r.SetTrustedProxies(privateProxies); err != nil {
		log.Fatalf("trusted proxies: %v", err)
	}
	r.Use(gin.Recovery())
	r.Use(middleware.RequestID())
	if cors := middleware.CORSMiddleware(opts.CORSOrigins); cors != nil {
		r.Use(cors)
	}
	uploads := map[string]int64{}
	for _, route := range uploadRoutes {
		uploads[route] = opts.MaxUploadBytes
	}
	r.Use(middleware.BodyLimit(opts.MaxBodyBytes, uploads))

	// Health check
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Public auth routes
	authLimit := middleware.RateLimit(10, time.Minute)
	r.POST("/api/v1/auth/register", authLimit, authHandler.Register)
	r.POST("/api/v1/auth/login", authLimit, authHandler.Login)

	// Protected routes
	api := r.Group("/api/v1")
	api.Use(middleware.AuthMiddleware(jwtSecret))
	{
		// User
		api.GET("/auth/me", authHandler.Me)

		// Knowledge Bases
		kb := api.Group("/knowledge-bases")
		{
			kb.POST("", kbHandler.Create)
			kb.GET("", kbHandler.List)
			kb.GET("/:id", kbHandler.Get)
			kb.PUT("/:id", kbHandler.Update)
			kb.DELETE("/:id", kbHandler.Delete)
			kb.POST("/:id/documents", docHandler.Upload)
			kb.GET("/:id/documents", docHandler.List)
		}

		// Documents
		api.GET("/documents/:id", docHandler.Get)
		api.GET("/documents/:id/chunks", docHandler.GetChunks)
		api.GET("/documents/:id/overview", docHandler.Overview)
		api.GET("/documents/:id/file", docHandler.File)
		api.DELETE("/documents/:id", docHandler.Delete)
		api.POST("/documents/process-pending", docHandler.ProcessPending)
		api.POST("/documents/:id/process", docHandler.Process)
		api.POST("/documents/:id/pause", docHandler.Pause)
		api.POST("/documents/:id/start-over", docHandler.StartOver)
		api.POST("/documents/:id/resummarize", docHandler.Resummarize)

		// Graph. Files there also use the /documents/:id routes above.
		g := api.Group("/graph")
		{
			g.GET("/templates", graphHandler.Templates)
			g.GET("/sections", graphHandler.ListSections)
			g.POST("/sections", graphHandler.CreateSection)
			g.GET("/sections/:id", graphHandler.GetSection)
			g.PUT("/sections/:id", graphHandler.UpdateSection)
			g.DELETE("/sections/:id", graphHandler.DeleteSection)
			g.PUT("/sections/:id/schema", graphHandler.UpdateSchema)
			g.GET("/sections/:id/documents", graphHandler.ListDocuments)
			g.POST("/sections/:id/documents", graphHandler.Upload)
			g.POST("/sections/:id/text", graphHandler.AddText)
			g.POST("/sections/:id/extract-again", graphHandler.ExtractAgain)
			g.POST("/search", graphHandler.Search)
			g.GET("/entities", graphHandler.ListEntities)
			g.POST("/entities/merge", graphHandler.Merge)
			g.GET("/entities/:id", graphHandler.GetEntity)
			g.POST("/entities/:id/separate", graphHandler.Separate)
			g.GET("/reviews", graphHandler.ListReviews)
			g.POST("/reviews/:id", graphHandler.AnswerReview)
			g.POST("/reviews/:id/undo", graphHandler.UndoReview)
			g.PUT("/facts/:id", graphHandler.CorrectFact)
		}

		// Sessions
		api.POST("/sessions", chatHandler.CreateSession)
		api.GET("/sessions", chatHandler.ListSessions)
		api.PUT("/sessions/:id", chatHandler.UpdateSession)
		api.DELETE("/sessions/:id", chatHandler.DeleteSession)
		api.GET("/sessions/:id/messages", chatHandler.GetMessages)

		// Chat (SSE streaming)
		api.POST("/chat/:session_id", chatHandler.Chat)
		api.PUT("/messages/:id/feedback", feedbackHandler.Save)
		api.DELETE("/messages/:id/feedback", feedbackHandler.Delete)

		// Search
		api.POST("/search", searchHandler.Search)

		// Research (login required: keys are per user)
		api.GET("/research/providers", researchHandler.Providers)
		api.POST("/research/chat", researchHandler.Chat)

		// Settings
		api.POST("/settings/test", settingsHandler.Test)
		api.GET("/settings", settingsHandler.Get)
		api.PUT("/settings", settingsHandler.Update)

		// Deep research reports
		dr := api.Group("/research/reports")
		{
			dr.POST("", deepResearchHandler.Create)
			dr.GET("", deepResearchHandler.List)
			dr.GET("/:id", deepResearchHandler.Get)
			dr.GET("/:id/events", deepResearchHandler.Events)
			dr.POST("/:id/cancel", deepResearchHandler.Cancel)
			dr.DELETE("/:id", deepResearchHandler.Delete)
			dr.GET("/:id/download", deepResearchHandler.Download)
		}

		// Eval
		api.GET("/eval", evalHandler.Run)
		api.POST("/eval", evalHandler.Upload)
		api.POST("/eval/jobs", evalHandler.CreateJob)
		api.GET("/eval/jobs", evalHandler.ListJobs)
		api.GET("/eval/jobs/:id", evalHandler.GetJob)
		api.DELETE("/eval/jobs/:id", evalHandler.DeleteJob)
		api.GET("/eval/feedback", feedbackHandler.ListToReview)
		api.GET("/eval/golden", feedbackHandler.ListGolden)
		api.POST("/eval/golden", feedbackHandler.AddGolden)
		api.DELETE("/eval/golden/:id", feedbackHandler.DeleteGolden)
	}

	return r
}
