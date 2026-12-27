package admin

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/markdown"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

// APIUpdateTitleRequest is the JSON request body for updating entry title
type APIUpdateTitleRequest struct {
	Title     string `json:"title"`
	UpdatedAt string `json:"updated_at"`
}

// APIUpdateBodyRequest is the JSON request body for updating entry body
type APIUpdateBodyRequest struct {
	Body      string `json:"body"`
	UpdatedAt string `json:"updated_at"`
}

// APIUpdateVisibilityRequest is the JSON request body for updating entry visibility
type APIUpdateVisibilityRequest struct {
	Visibility string `json:"visibility"`
	UpdatedAt  string `json:"updated_at"`
}

// APIResponse is the standard JSON response
type APIResponse struct {
	OK        bool   `json:"ok"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
	Redirect  string `json:"redirect,omitempty"`
}

// MySQL error numbers for values that can never be stored, however often the save is retried.
const (
	mysqlErrDuplicateEntry = 1062
	mysqlErrDataTooLong    = 1406
)

// rejectedValueMessage explains why the database refused the value itself. It returns "" for
// any other error, which may go away when the client retries.
func rejectedValueMessage(err error) string {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) {
		return ""
	}
	switch mysqlErr.Number {
	case mysqlErrDuplicateEntry:
		return "同じタイトルの記事がすでにあります。"
	case mysqlErrDataTooLong:
		return "長すぎるため保存できません。"
	default:
		return ""
	}
}

// respondSaved reports the result of an update guarded by updated_at. The client must send the
// returned updated_at with its next save.
//
// When no row matched, the entry may still hold the requested value: the client retries a save
// whose response was lost. That is a success, not a conflict.
func (h *AdminHandler) respondSaved(c *gin.Context, path string, rows int64, message string, isSaved func(admindb.AdminGetEntryByPathRow) bool) {
	entry, err := h.queries.AdminGetEntryByPath(c.Request.Context(), path)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, APIResponse{Error: "Entry not found"})
		return
	}
	if err != nil {
		slog.Error("failed to get entry after update", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to get entry after update"})
		return
	}
	if rows == 0 && !isSaved(entry) {
		c.JSON(http.StatusConflict, APIResponse{Error: "他のタブで更新されています。"})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		OK:        true,
		UpdatedAt: entry.UpdatedAt.Time.Format(time.RFC3339Nano),
		Message:   message,
	})
}

// APIUpdateTitle updates the entry title and returns JSON
func (h *AdminHandler) APIUpdateTitle(c *gin.Context) {
	path := getEntryPath(c)

	var req APIUpdateTitleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	if req.Title == "" {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Title cannot be empty"})
		return
	}

	updatedAt, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
	if err != nil {
		slog.Error("failed to parse updated_at", slog.String("updated_at", req.UpdatedAt), slog.Any("error", err))
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid updated_at"})
		return
	}

	rows, err := h.queries.UpdateEntryTitle(c.Request.Context(), admindb.UpdateEntryTitleParams{
		Title:     req.Title,
		Path:      path,
		UpdatedAt: sql.NullTime{Time: updatedAt, Valid: true},
	})
	if err != nil {
		if message := rejectedValueMessage(err); message != "" {
			c.JSON(http.StatusUnprocessableEntity, APIResponse{Error: message})
			return
		}
		slog.Error("failed to update title", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to update title"})
		return
	}
	h.updateEntryLinks(c.Request.Context(), path)
	h.respondSaved(c, path, rows, "Title updated!", func(entry admindb.AdminGetEntryByPathRow) bool {
		return entry.Title == req.Title
	})
}

// APIUpdateBody updates the entry body and returns JSON
func (h *AdminHandler) APIUpdateBody(c *gin.Context) {
	path := getEntryPath(c)

	var req APIUpdateBodyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	if req.Body == "" {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Body cannot be empty"})
		return
	}

	updatedAt, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
	if err != nil {
		slog.Error("failed to parse updated_at", slog.String("updated_at", req.UpdatedAt), slog.Any("error", err))
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid updated_at"})
		return
	}

	rows, err := h.queries.UpdateEntryBody(c.Request.Context(), admindb.UpdateEntryBodyParams{
		Body:      req.Body,
		Path:      path,
		UpdatedAt: sql.NullTime{Time: updatedAt, Valid: true},
	})
	if err != nil {
		if message := rejectedValueMessage(err); message != "" {
			c.JSON(http.StatusUnprocessableEntity, APIResponse{Error: message})
			return
		}
		slog.Error("failed to update body", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to update body"})
		return
	}
	h.updateEntryLinks(c.Request.Context(), path)
	h.respondSaved(c, path, rows, "Body updated!", func(entry admindb.AdminGetEntryByPathRow) bool {
		return entry.Body == req.Body
	})
}

// updateEntryLinks は関連記事の元になる entry_link を保存済みの内容に合わせる。
// 記事自体は保存できているので、失敗しても保存エラーにはしない (次回の保存か起動時に直る)。
func (h *AdminHandler) updateEntryLinks(ctx context.Context, path string) {
	if err := h.linkUpdater.Update(ctx, path); err != nil {
		slog.Error("failed to update entry links", slog.String("path", path), slog.Any("error", err))
	}
}

// APIUpdateVisibility updates the entry visibility and returns JSON
func (h *AdminHandler) APIUpdateVisibility(c *gin.Context) {
	path := getEntryPath(c)

	var req APIUpdateVisibilityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	if req.Visibility == "" {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Visibility is required"})
		return
	}

	updatedAt, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
	if err != nil {
		slog.Error("failed to parse updated_at", slog.String("updated_at", req.UpdatedAt), slog.Any("error", err))
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid updated_at"})
		return
	}

	entry, err := h.queries.GetEntryVisibility(c.Request.Context(), path)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, APIResponse{Error: "Entry not found"})
			return
		}
		slog.Error("failed to get entry visibility", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to get entry visibility"})
		return
	}

	rows, err := h.queries.UpdateVisibility(c.Request.Context(), admindb.UpdateVisibilityParams{
		Visibility: admindb.EntryVisibility(req.Visibility),
		Path:       path,
		UpdatedAt:  sql.NullTime{Time: updatedAt, Valid: true},
	})
	if err != nil {
		slog.Error("failed to update visibility", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to update visibility"})
		return
	}

	if rows > 0 && entry.Visibility == "private" && req.Visibility == "public" {
		if !entry.PublishedAt.Valid {
			if err := h.queries.UpdatePublishedAt(c.Request.Context(), path); err != nil {
				slog.Error("failed to update published_at", slog.String("path", path), slog.Any("error", err))
				c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to update published_at"})
				return
			}
			slog.Info("updated published_at for newly public entry", slog.String("path", path))
		}

		if h.ogImageService != nil {
			go func() {
				ctx := context.Background()
				if err := h.ogImageService.EnsureOGImage(ctx, path); err != nil {
					slog.Error("failed to ensure OG image",
						slog.String("path", path), slog.Any("error", err))
				}
			}()
		}

		go func() {
			if err := h.feedNotifier.Notify(context.Background()); err != nil {
				slog.Error("failed to notify WebSub hubs", slog.String("path", path), slog.Any("error", err))
			}
		}()
	}

	h.respondSaved(c, path, rows, "Visibility updated to "+req.Visibility, func(entry admindb.AdminGetEntryByPathRow) bool {
		return string(entry.Visibility) == req.Visibility
	})
}

// APIDeleteEntry deletes an entry and returns JSON
func (h *AdminHandler) APIDeleteEntry(c *gin.Context) {
	path := getEntryPath(c)

	rows, err := h.queries.DeleteEntry(c.Request.Context(), path)
	if err != nil {
		slog.Error("failed to delete entry", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to delete entry"})
		return
	}
	if rows == 0 {
		c.JSON(http.StatusNotFound, APIResponse{Error: "Entry not found"})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		OK:       true,
		Redirect: "/admin/entries/search",
	})
}

// APIRegenerateEntryImage triggers image regeneration and returns JSON
func (h *AdminHandler) APIRegenerateEntryImage(c *gin.Context) {
	path := getEntryPath(c)

	_, err := h.queries.DeleteEntryImageByPath(c.Request.Context(), path)
	if err != nil {
		slog.Error("failed to delete entry image", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to delete entry image"})
		return
	}

	go func() {
		ctx := context.Background()
		service := internal.NewEntryImageService(h.queries)

		entryRow, err := h.queries.AdminGetEntryByPath(ctx, path)
		if err != nil {
			slog.Error("failed to get entry for image regeneration", slog.String("path", path), slog.Any("error", err))
			return
		}

		entry := admindb.Entry{
			Path:         entryRow.Path,
			Title:        entryRow.Title,
			Body:         entryRow.Body,
			Visibility:   entryRow.Visibility,
			Format:       entryRow.Format,
			PublishedAt:  entryRow.PublishedAt,
			LastEditedAt: entryRow.LastEditedAt,
			CreatedAt:    entryRow.CreatedAt,
			UpdatedAt:    entryRow.UpdatedAt,
		}

		err = service.ProcessEntry(ctx, entry)
		if err != nil {
			slog.Error("failed to process entry image", slog.String("path", path), slog.Any("error", err))
			return
		}

		slog.Info("successfully regenerated entry image", slog.String("path", path))
	}()

	c.JSON(http.StatusOK, APIResponse{
		OK:      true,
		Message: "Image regeneration started!",
	})
}

// APIPreviewMarkdownRequest is the JSON request body for markdown preview
type APIPreviewMarkdownRequest struct {
	Body string `json:"body"`
}

// APIPreviewMarkdownResponse is the JSON response for markdown preview
type APIPreviewMarkdownResponse struct {
	HTML string `json:"html"`
}

// APIPreviewMarkdown renders markdown and returns the HTML
func (h *AdminHandler) APIPreviewMarkdown(c *gin.Context) {
	var req APIPreviewMarkdownRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	md := markdown.NewPreviewMarkdown(c.Request.Context())
	html, err := md.Render(req.Body)
	if err != nil {
		slog.Error("failed to render markdown preview", slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to render markdown"})
		return
	}

	c.JSON(http.StatusOK, APIPreviewMarkdownResponse{HTML: string(html)})
}

// APIEntryCard represents a single entry in the list API response
type APIEntryCard struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	BodyPreview string `json:"body_preview"`
	Visibility  string `json:"visibility"`
	ImageURL    string `json:"image_url"`
}

// APIListEntries は全エントリ (private 含む、検索用に body 全文も) を JSON で返す。
// 絞り込み・検索は Preact 側 (クライアント) が担う。
func (h *AdminHandler) APIListEntries(c *gin.Context) {
	entries, err := h.queries.AdminListAllEntries(c.Request.Context())
	if err != nil {
		slog.Error("failed to list entries", slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get entries"})
		return
	}

	cards := make([]APIEntryCard, 0, len(entries))
	for _, e := range entries {
		cards = append(cards, APIEntryCard{
			Path:        e.Path,
			Title:       e.Title,
			Body:        e.Body,
			BodyPreview: simplifyMarkdown(e.Body),
			Visibility:  string(e.Visibility),
			ImageURL:    e.ImageUrl.String,
		})
	}

	c.JSON(http.StatusOK, cards)
}

// APICreateEntryRequest is the JSON request body for creating an entry
type APICreateEntryRequest struct {
	Title string `json:"title"`
}

// APICreateEntry creates a new entry and returns JSON with redirect URL
func (h *AdminHandler) APICreateEntry(c *gin.Context) {
	var req APICreateEntryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	if req.Title == "" {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Title is required"})
		return
	}

	now := time.Now()
	path := now.Format("2006/01/02/150405")

	_, err := h.queries.CreateEmptyEntry(c.Request.Context(), admindb.CreateEmptyEntryParams{
		Path:  path,
		Title: req.Title,
	})
	if err != nil {
		slog.Error("failed to create entry", slog.String("title", req.Title), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to create entry"})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		OK:       true,
		Redirect: "/admin/entries/edit?path=" + url.QueryEscape(path),
	})
}

// APILoginRequest is the JSON request body for login
type APILoginRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	RememberMe bool   `json:"remember_me"`
}

// APILogin handles JSON-based login and returns JSON response
func (h *AdminHandler) APILogin(c *gin.Context) {
	var req APILoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid request body"})
		return
	}

	usernameMatch := subtle.ConstantTimeCompare([]byte(req.Username), []byte(h.adminUser)) == 1
	passwordMatch := subtle.ConstantTimeCompare([]byte(req.Password), []byte(h.adminPassword)) == 1

	if !usernameMatch || !passwordMatch {
		c.JSON(http.StatusUnauthorized, APIResponse{Error: "Invalid username or password"})
		return
	}

	sessionID, err := generateSessionID()
	if err != nil {
		slog.Error("failed to generate session ID", slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to create session"})
		return
	}

	sessionTimeout := defaultSessionTimeout
	if req.RememberMe {
		sessionTimeout = extendedSessionTimeout
	}
	expires := time.Now().Add(sessionTimeout)

	err = h.queries.CreateSession(c.Request.Context(), admindb.CreateSessionParams{
		SessionID: sessionID,
		Username:  req.Username,
		ExpiresAt: expires,
	})
	if err != nil {
		slog.Error("failed to create session", slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to create session"})
		return
	}

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sessionID,
		Path:     "/admin",
		HttpOnly: true,
		Secure:   h.isSecure,
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})

	c.JSON(http.StatusOK, APIResponse{
		OK:       true,
		Redirect: "/admin/entries/search",
	})
}
