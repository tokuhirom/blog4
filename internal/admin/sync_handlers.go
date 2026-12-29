package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/internal/entrystore"
)

// APIResolveConflictRequest is the JSON request body for resolving a conflict with GitHub.
// Keep is "draft" (what was written in the editor) or "remote" (what is on GitHub).
type APIResolveConflictRequest struct {
	Keep string `json:"keep"`
}

// setupSyncRoutes は、記事を GitHub に反映するときだけ使う API を登録する
func setupSyncRoutes(group *gin.RouterGroup, syncer entrystore.Syncer) {
	group.GET("/api/entries/sync", func(c *gin.Context) {
		path := getEntryPath(c)
		status, err := syncer.SyncStatus(c.Request.Context(), path)
		if err != nil {
			respondStoreError(c, "get sync status", path, err)
			return
		}
		c.JSON(http.StatusOK, status)
	})
	group.POST("/api/entries/sync", func(c *gin.Context) {
		path := getEntryPath(c)
		if err := syncer.CommitNow(c.Request.Context(), path); err != nil {
			respondStoreError(c, "start sync", path, err)
			return
		}
		c.JSON(http.StatusOK, APIResponse{OK: true})
	})
	group.POST("/api/entries/resolve", func(c *gin.Context) {
		path := getEntryPath(c)
		var req APIResolveConflictRequest
		if err := c.ShouldBindJSON(&req); err != nil || (req.Keep != "draft" && req.Keep != "remote") {
			c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
			return
		}
		if err := syncer.Resolve(c.Request.Context(), path, req.Keep == "draft"); err != nil {
			respondStoreError(c, "resolve conflict", path, err)
			return
		}
		c.JSON(http.StatusOK, APIResponse{OK: true})
	})
	group.GET("/api/sync-problems", func(c *gin.Context) {
		problems, err := syncer.Problems(c.Request.Context())
		if err != nil {
			respondStoreError(c, "list sync problems", "", err)
			return
		}
		c.JSON(http.StatusOK, problems)
	})
}
