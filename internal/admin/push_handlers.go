package admin

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

const pushTimeout = 10 * time.Minute

// PushState は、DB の全記事を GitHub に取り込む処理の状況。Written と Deleted は、
// DryRun なら変更される件数、そうでなければ変更した件数。
type PushState struct {
	Running  bool   `json:"running"`
	Finished bool   `json:"finished"`
	DryRun   bool   `json:"dry_run"`
	Error    string `json:"error,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Written  int    `json:"written"`
	Deleted  int    `json:"deleted"`
	Public   int    `json:"public"`
	Private  int    `json:"private"`
	Products int    `json:"products"` // Amazon の商品情報の件数
}

type pushFunc func(ctx context.Context, dryRun bool) (entryrepo.Result, entryfile.Counts, error)

// pushJob は取り込みを 1 つずつ、リクエストとは別に動かす。
// 時間がかかるので、途中で画面を閉じたりプロキシが接続を切ったりしても続くようにする。
type pushJob struct {
	push  pushFunc
	mu    sync.Mutex
	state PushState
}

func (j *pushJob) current() PushState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}

// start は取り込みを始める。すでに動いていれば false を返す。
func (j *pushJob) start(dryRun bool) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.Running {
		return false
	}
	j.state = PushState{Running: true, DryRun: dryRun}
	go j.run(dryRun)
	return true
}

func (j *pushJob) run(dryRun bool) {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	result, counts, err := j.push(ctx, dryRun)

	state := PushState{Finished: true, DryRun: dryRun}
	if err != nil {
		slog.Error("failed to push entries", slog.Bool("dry_run", dryRun), slog.Any("error", err))
		state.Error = err.Error()
	} else {
		slog.Info("compared entries with the repository",
			slog.Bool("dry_run", dryRun), slog.String("commit", result.Commit),
			slog.Int("written", result.Written), slog.Int("deleted", result.Deleted),
			slog.Int("public", counts.Public), slog.Int("private", counts.Private))
		state.Commit = result.Commit
		state.Products = result.AmazonProducts
		state.Written, state.Deleted = result.Written, result.Deleted
		state.Public, state.Private = counts.Public, counts.Private
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state = state
}

// APIPushEntriesRequest is the JSON request body for pushing all entries to GitHub.
// DryRun is a pointer so that a request without it is rejected instead of changing the repository.
type APIPushEntriesRequest struct {
	DryRun *bool `json:"dry_run"`
}

// setupPushRoutes adds the page that runs `blog4 push-entries` from the browser.
func setupPushRoutes(group *gin.RouterGroup, cfg internal.Config, queries *admindb.Queries) {
	configured := cfg.EntriesGitHubRepo != "" && cfg.EntriesGitHubToken != ""
	group.GET("/push-entries", func(c *gin.Context) {
		tmpl, err := template.ParseFiles("admin/templates/layout.html", "admin/templates/push_entries.html")
		if err != nil {
			slog.Error("failed to parse template", slog.Any("error", err))
			c.String(http.StatusInternalServerError, "Internal Server Error")
			return
		}
		c.Header("Content-Type", "text/html; charset=utf-8")
		_ = tmpl.ExecuteTemplate(c.Writer, "layout", gin.H{"Configured": configured, "Repo": cfg.EntriesGitHubRepo})
	})
	if !configured {
		return
	}
	client := entryrepo.NewClient(cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch, cfg.EntriesGitHubToken)
	setupPushAPI(group, &pushJob{push: func(ctx context.Context, dryRun bool) (entryrepo.Result, entryfile.Counts, error) {
		return client.PushAll(ctx, queries, dryRun)
	}})
}

func setupPushAPI(group *gin.RouterGroup, job *pushJob) {
	group.GET("/api/push-entries", func(c *gin.Context) {
		c.JSON(http.StatusOK, job.current())
	})
	group.POST("/api/push-entries", func(c *gin.Context) {
		var req APIPushEntriesRequest
		if err := c.ShouldBindJSON(&req); err != nil || req.DryRun == nil {
			c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
			return
		}
		if !job.start(*req.DryRun) {
			c.JSON(http.StatusConflict, APIResponse{Error: "すでに実行中です。"})
			return
		}
		c.JSON(http.StatusAccepted, job.current())
	})
}
