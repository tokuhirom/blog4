package admin

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entrystore"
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

// respondStoreError はログに残しながら、保存先のエラーを応答にする
func respondStoreError(c *gin.Context, action, path string, err error) {
	var rejected *entrystore.RejectedError
	switch {
	case errors.As(err, &rejected):
		c.JSON(http.StatusUnprocessableEntity, APIResponse{Error: rejected.Message})
	case errors.Is(err, entrystore.ErrNotFound):
		c.JSON(http.StatusNotFound, APIResponse{Error: "Entry not found"})
	case errors.Is(err, entrystore.ErrConflict):
		c.JSON(http.StatusConflict, APIResponse{Error: "他のタブで更新されています。"})
	case errors.Is(err, entrystore.ErrInvalidToken):
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid updated_at"})
	default:
		slog.Error("failed to "+action, slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to " + action})
	}
}

// APIUpdateTitle updates the entry title and returns JSON.
// The client must send the returned updated_at with its next save.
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

	updatedAt, err := h.store.UpdateTitle(c.Request.Context(), path, req.Title, req.UpdatedAt)
	if err != nil {
		respondStoreError(c, "update title", path, err)
		return
	}
	c.JSON(http.StatusOK, APIResponse{OK: true, UpdatedAt: updatedAt, Message: "Title updated!"})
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

	updatedAt, err := h.store.UpdateBody(c.Request.Context(), path, req.Body, req.UpdatedAt)
	if err != nil {
		respondStoreError(c, "update body", path, err)
		return
	}
	c.JSON(http.StatusOK, APIResponse{OK: true, UpdatedAt: updatedAt, Message: "Body updated!"})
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

	updatedAt, published, err := h.store.UpdateVisibility(c.Request.Context(), path, req.Visibility, req.UpdatedAt)
	if err != nil {
		respondStoreError(c, "update visibility", path, err)
		return
	}
	if published {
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
	c.JSON(http.StatusOK, APIResponse{OK: true, UpdatedAt: updatedAt, Message: "Visibility updated to " + req.Visibility})
}

// APIDeleteEntry deletes an entry and returns JSON
func (h *AdminHandler) APIDeleteEntry(c *gin.Context) {
	path := getEntryPath(c)

	if err := h.store.DeleteEntry(c.Request.Context(), path); err != nil {
		respondStoreError(c, "delete entry", path, err)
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

	_, err := h.store.DeleteEntryImageByPath(c.Request.Context(), path)
	if err != nil {
		slog.Error("failed to delete entry image", slog.String("path", path), slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to delete entry image"})
		return
	}

	go func() {
		ctx := context.Background()
		service := internal.NewEntryImageService(h.store)

		entryRow, err := h.store.AdminGetEntryByPath(ctx, path)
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
	entries, err := h.store.ListEntries(c.Request.Context())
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

	if err := h.store.CreateEntry(c.Request.Context(), path, req.Title, ""); err != nil {
		respondStoreError(c, "create entry", path, err)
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

	err = h.store.CreateSession(c.Request.Context(), admindb.CreateSessionParams{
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
