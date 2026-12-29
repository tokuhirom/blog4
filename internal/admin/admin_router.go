package admin

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/ogimage"
	"github.com/tokuhirom/blog4/internal/sobs"
	"github.com/tokuhirom/blog4/internal/websub"
)

// NoCacheMiddleware sets Cache-Control headers to prevent caching of dynamic content
func NoCacheMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		// Static files may be cached, but must be revalidated: admin.css keeps the
		// same URL across deploys, so browsers would otherwise keep using an old copy.
		if strings.HasPrefix(path, "/admin/static/") {
			c.Header("Cache-Control", "no-cache")
			c.Next()
			return
		}

		// Don't add no-cache headers for PWA files (they should be cached)
		if path == "/admin/manifest.webmanifest" ||
			path == "/admin/sw.js" ||
			strings.HasPrefix(path, "/admin/icons/") {
			c.Next()
			return
		}

		// For all other admin routes, prevent caching
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Next()
	}
}

// abortUnauthenticated sends pages to the login form. API calls get a 401 instead: fetch would
// follow the redirect, and the caller could not tell an expired session from any other failure.
func abortUnauthenticated(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/admin/api/") {
		c.AbortWithStatusJSON(http.StatusUnauthorized, APIResponse{Error: "ログインの有効期限が切れています。"})
		return
	}
	c.Redirect(http.StatusFound, "/admin/login")
	c.Abort()
}

// GinSessionMiddleware validates session and redirects to login if needed
func GinSessionMiddleware(store entrystore.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Skip authentication for login routes, static files, PWA files
		path := c.Request.URL.Path
		if path == "/login" ||
			strings.HasPrefix(path, "/admin/static/") ||
			path == "/admin/manifest.webmanifest" ||
			path == "/admin/sw.js" ||
			strings.HasPrefix(path, "/admin/icons/") {
			c.Next()
			return
		}

		// Get session ID from cookie
		sessionID := getSessionID(c.Request)
		if sessionID == "" {
			slog.Info("No session found",
				slog.String("path", c.Request.URL.Path))
			abortUnauthenticated(c)
			return
		}

		// Validate session
		session, err := store.GetSession(c.Request.Context(), sessionID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				slog.Info("Invalid session", slog.String("sessionID", sessionID))
				abortUnauthenticated(c)
				return
			}
			slog.Error("Failed to get session", slog.String("error", err.Error()))
			c.String(http.StatusInternalServerError, "Internal Server Error")
			c.Abort()
			return
		}

		// Update last accessed time in background
		go func() {
			ctx := context.Background()
			if err := store.UpdateSessionLastAccessed(ctx, sessionID); err != nil {
				slog.Error("Failed to update session last accessed", slog.String("error", err.Error()))
			}
		}()

		// Add username to gin context
		c.Set("username", session.Username)
		c.Next()
	}
}

// NewOGImageService は OG 画像を作るサービスを返す。無効に設定されていれば nil を返す。
func NewOGImageService(cfg internal.Config, sobsClient *sobs.SobsClient, store ogimage.EntryImageStore) *ogimage.Service {
	if !cfg.OGImageEnabled {
		return nil
	}
	generator := ogimage.NewGenerator(ogimage.Config{
		S3Client:  ogimage.NewSobsAdapter(sobsClient),
		S3BaseURL: cfg.S3AttachmentsBaseUrl,
		FontPath:  cfg.OGImageFontPath,
		SiteName:  cfg.SiteName,
		SiteURL:   cfg.SiteBaseUrl,
	})
	return ogimage.NewService(generator, store)
}

// SetupAdminRoutes configures admin routes on the given router group
func SetupAdminRoutes(adminGroup *gin.RouterGroup, store entrystore.Store, sobsClient *sobs.SobsClient, cfg internal.Config) {
	ogImageService := NewOGImageService(cfg, sobsClient, store)

	// Create handler
	handler := NewAdminHandler(store, sobsClient, cfg.AdminUser, cfg.AdminPassword, !cfg.LocalDev, cfg.S3AttachmentsBaseUrl, ogImageService)

	handler.feedNotifier = websub.NewNotifier(cfg.GetHubUrls(), cfg.GetFeedUrl())

	// Login page (no session middleware needed)
	adminGroup.GET("/login", handler.RenderLoginPage)
	adminGroup.POST("/api/login", handler.APILogin)

	// PWA files (served before session middleware for accessibility)
	adminGroup.StaticFile("/manifest.webmanifest", "admin/manifest.webmanifest")
	adminGroup.StaticFile("/sw.js", "admin/static/sw.js")
	adminGroup.Static("/icons", "admin/static/icons/")

	// Add middlewares for authenticated routes
	adminGroup.Use(NoCacheMiddleware())
	adminGroup.Use(GinSessionMiddleware(store))

	// Web Share Target endpoint (requires authentication)
	adminGroup.POST("/share-target", handler.HandleShareTarget)

	// Root redirect to entries
	adminGroup.GET("/", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/admin/entries/search")
	})

	// Entry list routes
	adminGroup.GET("/entries", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/admin/entries/search")
	})
	adminGroup.GET("/entries/search", handler.RenderEntriesPage)

	// Entry routes with query parameter (supports both slug and date-based paths)
	// Examples: /entries/edit?path=getting-started, /entries/edit?path=2024/01/01/120000
	adminGroup.GET("/entries/edit", handler.RenderEntryEditPage)

	// JSON API routes (used by Preact apps)
	adminGroup.GET("/api/entries", handler.APIListEntries)
	adminGroup.POST("/api/entries/create", handler.APICreateEntry)
	adminGroup.PUT("/api/entries/title", handler.APIUpdateTitle)
	adminGroup.PUT("/api/entries/body", handler.APIUpdateBody)
	adminGroup.PUT("/api/entries/visibility", handler.APIUpdateVisibility)
	adminGroup.DELETE("/api/entries/delete", handler.APIDeleteEntry)
	adminGroup.POST("/api/entries/image/regenerate", handler.APIRegenerateEntryImage)
	adminGroup.POST("/api/entries/preview", handler.APIPreviewMarkdown)
	adminGroup.POST("/api/entries/upload", handler.UploadEntryImage)

	switch store := store.(type) {
	case *entrystore.Database:
		setupPushRoutes(adminGroup, cfg, store.Queries)
	case entrystore.Syncer:
		setupSyncRoutes(adminGroup, store)
		// The repository is the source now: pushing the database would overwrite it
		adminGroup.GET("/push-entries", func(c *gin.Context) {
			c.Redirect(http.StatusFound, "https://github.com/"+cfg.EntriesGitHubRepo)
		})
	}

	// Static files
	adminGroup.Static("/static", "admin/static/")
}
