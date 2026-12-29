package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/internal/entryfile"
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

// listEntries は query に一致する記事 (private 含む) を offset 件目から 1 ページ分返す。
// 全件を読んでも十数ミリ秒なので、絞り込みは SQL ではなくここで行う。
func (h *AdminHandler) listEntries(ctx context.Context, query string, offset int) (APIEntryList, error) {
	entries, err := h.store.ListEntries(ctx)
	if err != nil {
		return APIEntryList{}, err
	}
	entries = searchEntries(entries, query)

	start := min(offset, len(entries))
	end := min(start+entryListPageSize, len(entries))
	cards := make([]APIEntryCard, 0, end-start)
	for _, e := range entries[start:end] {
		cards = append(cards, APIEntryCard{
			Path:        e.Path,
			Title:       e.Title,
			BodyPreview: simplifyMarkdown(e.Body),
			Visibility:  e.Visibility,
			ImageURL:    e.Image,
		})
	}
	return APIEntryList{Entries: cards, HasMore: end < len(entries)}, nil
}

// searchEntries は、空白で区切ったすべての語をタイトルか本文に含む記事を返す。大文字と小文字は区別しない。
// タイトルに含むものを先に並べ、同点なら元の順を保つ。
func searchEntries(entries []entryfile.PathEntry, query string) []entryfile.PathEntry {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return entries
	}

	type match struct {
		entry entryfile.PathEntry
		score int
	}
	var matches []match
	for _, e := range entries {
		if score := searchScore(strings.ToLower(e.Title), strings.ToLower(e.Body), terms); score > 0 {
			matches = append(matches, match{e, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })

	found := make([]entryfile.PathEntry, 0, len(matches))
	for _, m := range matches {
		found = append(found, m.entry)
	}
	return found
}

// searchScore は、含まれない語があれば 0 を返す
func searchScore(title, body string, terms []string) int {
	score := 0
	for _, term := range terms {
		inTitle, inBody := strings.Contains(title, term), strings.Contains(body, term)
		if !inTitle && !inBody {
			return 0
		}
		if inTitle {
			score += 10
		}
		if inBody {
			score++
		}
	}
	return score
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
