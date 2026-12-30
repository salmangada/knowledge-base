package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/handler"
	"github.com/salman/knowledge-base/internal/middleware"
)

func NewRouter(
	jwtSecret string,
	authHandler *handler.AuthHandler,
	docHandler *handler.DocumentHandler,
	chatHandler *handler.ChatHandler,
	searchHandler *handler.SearchHandler,
	kbHandler *handler.KnowledgeBaseHandler,
	researchHandler *handler.ResearchHandler,
	settingsHandler *handler.SettingsHandler,
	evalHandler *handler.EvalHandler,
	deepResearchHandler *handler.DeepResearchHandler,
) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.RequestID())
	r.Use(middleware.CORSMiddleware())

	// Health check
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Public auth routes
	r.POST("/api/v1/auth/register", authHandler.Register)
	r.POST("/api/v1/auth/login", authHandler.Login)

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
			kb.GET("/:id/profiles", kbHandler.ListProfiles)
		}

		// Documents
		api.GET("/documents/:id", docHandler.Get)
		api.GET("/documents/:id/chunks", docHandler.GetChunks)
		api.GET("/documents/:id/overview", docHandler.Overview)
		api.GET("/documents/:id/profile", kbHandler.GetDocumentProfile)
		api.DELETE("/documents/:id", docHandler.Delete)
		api.POST("/documents/process-pending", docHandler.ProcessPending)
		api.POST("/documents/:id/process", docHandler.Process)
		api.POST("/documents/:id/pause", docHandler.Pause)
		api.POST("/documents/:id/start-over", docHandler.StartOver)
		api.POST("/documents/:id/resummarize", docHandler.Resummarize)

		// Sessions
		api.POST("/sessions", chatHandler.CreateSession)
		api.GET("/sessions", chatHandler.ListSessions)
		api.PUT("/sessions/:id", chatHandler.UpdateSession)
		api.DELETE("/sessions/:id", chatHandler.DeleteSession)
		api.GET("/sessions/:id/messages", chatHandler.GetMessages)

		// Chat (SSE streaming)
		api.POST("/chat/:session_id", chatHandler.Chat)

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
	}

	return r
}
