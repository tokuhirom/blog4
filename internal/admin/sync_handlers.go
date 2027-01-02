package admin

import (
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entrystore"
)

// APIResolveConflictRequest is the JSON request body for resolving a conflict with GitHub.
// Keep is "draft" (what was written in the editor) or "remote" (what is on GitHub).
type APIResolveConflictRequest struct {
	Keep string `json:"keep"`
}

// APISyncStatusResponse is the sync status of an entry.
// FileURL is the page of its file on GitHub, empty while the file is not there.
type APISyncStatusResponse struct {
	entrystore.SyncStatus
	FileURL string `json:"file_url,omitempty"`
}

// githubFileURL returns the page of a file in the entry repository, or "" if entries are not on GitHub.
func githubFileURL(cfg internal.Config, filePath string) string {
	if cfg.EntriesGitHubRepo == "" || filePath == "" {
		return ""
	}
	u := url.URL{Scheme: "https", Host: "github.com", Path: "/" + cfg.EntriesGitHubRepo + "/blob/" + cfg.EntriesGitHubBranch + "/" + filePath}
	return u.String()
}

// setupSyncRoutes は、GitHub への反映状況を扱う API を登録する
func setupSyncRoutes(group *gin.RouterGroup, store *entrystore.Git, cfg internal.Config) {
	group.GET("/api/entries/sync", func(c *gin.Context) {
		path := getEntryPath(c)
		status, err := store.SyncStatus(c.Request.Context(), path)
		if err != nil {
			respondStoreError(c, "get sync status", path, err)
			return
		}
		c.JSON(http.StatusOK, APISyncStatusResponse{SyncStatus: status, FileURL: githubFileURL(cfg, status.FilePath)})
	})
	group.POST("/api/entries/sync", func(c *gin.Context) {
		path := getEntryPath(c)
		if err := store.CommitNow(c.Request.Context(), path); err != nil {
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
		if err := store.Resolve(c.Request.Context(), path, req.Keep == "draft"); err != nil {
			respondStoreError(c, "resolve conflict", path, err)
			return
		}
		c.JSON(http.StatusOK, APIResponse{OK: true})
	})
	group.GET("/api/sync-problems", func(c *gin.Context) {
		problems, err := store.Problems(c.Request.Context())
		if err != nil {
			respondStoreError(c, "list sync problems", "", err)
			return
		}
		c.JSON(http.StatusOK, problems)
	})
}
