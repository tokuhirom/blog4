package admin

import (
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// entryListPageSize は一覧で一度に返す件数
const entryListPageSize = 60

// APIEntryCard represents a single entry in the list API response
type APIEntryCard struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	BodyPreview string `json:"body_preview"`
	Visibility  string `json:"visibility"`
	ImageURL    string `json:"image_url"`
}

// APIEntryList is one page of the entry list
type APIEntryList struct {
	Entries []APIEntryCard `json:"entries"`
	HasMore bool           `json:"has_more"`
}

// listEntries は query に一致する記事 (private 含む) を offset 件目から 1 ページ分返す
func (h *AdminHandler) listEntries(ctx context.Context, query string, offset int) (APIEntryList, error) {
	// 続きがあるかを知るために 1 件多く読む
	entries, err := h.store.ListEntries(ctx, query, entryListPageSize+1, offset)
	if err != nil {
		return APIEntryList{}, err
	}
	hasMore := len(entries) > entryListPageSize
	if hasMore {
		entries = entries[:entryListPageSize]
	}
	cards := make([]APIEntryCard, 0, len(entries))
	for _, e := range entries {
		cards = append(cards, APIEntryCard{
			Path:        e.Path,
			Title:       e.Title,
			BodyPreview: simplifyMarkdown(e.Body),
			Visibility:  e.Visibility,
			ImageURL:    e.Image,
		})
	}
	return APIEntryList{Entries: cards, HasMore: hasMore}, nil
}

// APIListEntries は記事の一覧を 1 ページ分返す。q で検索し、offset で続きを取る。
func (h *AdminHandler) APIListEntries(c *gin.Context) {
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 {
		c.JSON(http.StatusBadRequest, APIResponse{Error: "Invalid offset"})
		return
	}
	list, err := h.listEntries(c.Request.Context(), c.Query("q"), offset)
	if err != nil {
		slog.Error("failed to list entries", slog.Any("error", err))
		c.JSON(http.StatusInternalServerError, APIResponse{Error: "Failed to get entries"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// RenderEntriesPage は記事の一覧ページを返す。
// 最初の 1 ページ分を埋め込み、一覧の API の応答を待たずに表示できるようにする。
func (h *AdminHandler) RenderEntriesPage(c *gin.Context) {
	list, err := h.listEntries(c.Request.Context(), "", 0)
	if err != nil {
		slog.Error("failed to list entries", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}
	// json.Marshal は < と > をエスケープするので、script 要素に埋め込める
	initJSON, err := json.Marshal(list)
	if err != nil {
		slog.Error("failed to marshal entry list", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}
	tmpl, err := template.ParseFiles(
		"admin/templates/layout.html",
		"admin/templates/entries.html",
	)
	if err != nil {
		slog.Error("failed to parse template", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	_ = tmpl.ExecuteTemplate(c.Writer, "layout", struct{ InitJSON template.JS }{template.JS(initJSON)})
}
