package public

import (
	"context"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/feeds"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/utils"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal/markdown"
)

type TopPageData struct {
	Page    int
	Entries []EntryViewData
	HasPrev bool
	HasNext bool
	Prev    int
	Next    int
	Query   string
}

type EntryViewData struct {
	Path        string
	Title       string
	PublishedAt string
	TextPreview string
	ImageUrl    string
}

// summarizeEntry takes a string and returns a processed summary.
func summarizeEntry(body string, length int) string {
	// Remove URLs
	reURL := regexp.MustCompile(`https?://\S+`)
	body = reURL.ReplaceAllString(body, "")

	// Replace [[foobar]] with foobar
	reBrackets := regexp.MustCompile(`\[\[(.*?)]]`)
	body = reBrackets.ReplaceAllString(body, "$1")

	// Trim to the specified length without cutting multibyte characters
	if utf8.RuneCountInString(body) > length {
		runes := []rune(body)
		body = string(runes[:length])
	}

	return body
}

func RenderTopPage(c *gin.Context, queries *publicdb.Queries) {
	// Parse and execute the template
	tmpl, err := template.ParseFiles("public/templates/index.html")
	if err != nil {
		slog.Error("failed to parse template", slog.String("template", "index.html"), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	// get query parameter 'page'
	page := 1
	if pageStr := c.Query("page"); pageStr != "" {
		page, err = strconv.Atoi(pageStr)
		if err != nil {
			slog.Error("failed to parse page number", slog.String("page", pageStr), slog.Any("error", err))
			c.String(http.StatusInternalServerError, "Internal Server Error")
			return
		}
	}

	entriesPerPage := 60
	offset := (page - 1) * entriesPerPage

	entries, err := queries.SearchEntries(c.Request.Context(), publicdb.SearchEntriesParams{
		Limit:  int64(entriesPerPage + 1),
		Offset: int64(offset),
	})
	if err != nil {
		slog.Error("failed to search entries", slog.Int("page", page), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	// remove last entry if there are more entries
	var hasNext = false
	if len(entries) > entriesPerPage {
		entries = entries[:entriesPerPage]
		hasNext = true
	}

	// Prepare data for the template
	var viewData []EntryViewData
	for _, entry := range entries {
		// Format the PublishedAt date
		var formattedDate string
		if entry.PublishedAt.Valid {
			formattedDate = entry.PublishedAt.Time.Format("2006-01-02(Mon)")
		} else {
			slog.Error("published_at is invalid", slog.String("path", entry.Path), slog.Any("published_at", entry.PublishedAt))
			c.String(http.StatusInternalServerError, "Internal Server Error")
			return
		}

		viewData = append(viewData, EntryViewData{
			Path:        entry.Path,
			Title:       entry.Title,
			PublishedAt: formattedDate,
			TextPreview: summarizeEntry(entry.Body, 100),
			ImageUrl:    entry.ImageUrl.String,
		})
	}

	c.Status(http.StatusOK)
	err = tmpl.Execute(c.Writer, TopPageData{
		Page:    page,
		Prev:    page - 1,
		Next:    page + 1,
		HasPrev: page > 1,
		HasNext: hasNext,
		Entries: viewData,
		Query:   "",
	})
	if err != nil {
		slog.Error("failed to execute template", slog.String("template", "index.html"), slog.Int("page", page), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
	}
}

func RenderEntryPage(c *gin.Context, queries *publicdb.Queries, cfg *internal.Config) {
	extractedPath := c.Param("filepath")
	// Strip leading slash from wildcard parameter
	extractedPath = strings.TrimPrefix(extractedPath, "/")

	md := markdown.NewMarkdown(c.Request.Context(), queries)

	slog.Info("rendering entry page", slog.String("path", extractedPath))
	entryRow, err := queries.GetEntryByPath(c.Request.Context(), extractedPath)
	if err != nil {
		slog.Error("failed to get entry by path", slog.String("path", extractedPath), slog.Any("error", err))
		c.Status(http.StatusNotFound)
		return
	}

	// Data to pass to the template
	var formattedDate string
	var publishedAtISO string
	if entryRow.PublishedAt.Valid {
		formattedDate = utils.FormatDateTime(entryRow.PublishedAt.Time)
		publishedAtISO = entryRow.PublishedAt.Time.Format(time.RFC3339)
	} else {
		slog.Error("published_at is invalid", slog.String("path", entryRow.Path), slog.Any("published_at", entryRow.PublishedAt))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	body, err := md.Render(entryRow.Body)
	if err != nil {
		slog.Error("failed to render markdown", slog.String("path", entryRow.Path), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	relatedEntries, err := getRelatedEntries(c.Request.Context(), queries, entryRow.Path, entryRow.Title)
	if err != nil {
		slog.Error("failed to get related entries", slog.String("path", entryRow.Path), slog.Any("error", err))
	}

	// Prepare OGP image URL
	var imageUrl string
	if entryRow.ImageUrl.Valid {
		imageUrl = entryRow.ImageUrl.String
	}

	data := struct {
		Title             string
		Body              template.HTML
		PublishedAt       string
		HasRelatedEntries bool
		RelatedEntries    []publicdb.Entry
		Path              string
		Description       string
		ImageUrl          string
		SiteBaseUrl       string
		PublishedAtISO    string
	}{
		Title:             entryRow.Title,
		Body:              body,
		PublishedAt:       formattedDate,
		HasRelatedEntries: len(relatedEntries) > 0,
		RelatedEntries:    relatedEntries,
		Path:              entryRow.Path,
		Description:       summarizeEntry(entryRow.Body, 200),
		ImageUrl:          imageUrl,
		SiteBaseUrl:       cfg.SiteBaseUrl,
		PublishedAtISO:    publishedAtISO,
	}

	// Parse and execute the template
	tmpl, err := template.ParseFiles("public/templates/entry.html")
	if err != nil {
		slog.Error("failed to parse template", slog.String("template", "entry.html"), slog.String("path", extractedPath), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	err = tmpl.Execute(c.Writer, data)
	if err != nil {
		slog.Error("failed to execute template", slog.String("template", "entry.html"), slog.String("path", extractedPath), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
	}
}

func getRelatedEntries(context context.Context, queries *publicdb.Queries, path string, title string) ([]publicdb.Entry, error) {
	// 現在表示しているエントリがリンクしているページ
	entries1, err := queries.GetRelatedEntries1(context, path)
	if err != nil {
		return []publicdb.Entry{}, fmt.Errorf("failed to get related entries1 for path %s: %w", path, err)
	}
	// 現在表示しているページにリンクしているページ
	entries2, err := queries.GetRelatedEntries2(context, title)
	if err != nil {
		return []publicdb.Entry{}, fmt.Errorf("failed to get related entries2 for title %s: %w", title, err)
	}
	entries3, err := queries.GetRelatedEntries3(context, title)
	if err != nil {
		return []publicdb.Entry{}, fmt.Errorf("failed to get related entries3 for title %s: %w", title, err)
	}

	// Use a map to track unique paths
	uniqueEntriesMap := make(map[string]publicdb.Entry)

	// Helper function to add entries to the map
	addUniqueEntries := func(entries []publicdb.Entry) {
		for _, e := range entries {
			if _, exists := uniqueEntriesMap[e.Path]; !exists {
				uniqueEntriesMap[e.Path] = e
			}
		}
	}

	// Add entries from each slice
	addUniqueEntries(entries1)
	addUniqueEntries(entries2)
	addUniqueEntries(entries3)

	// Convert map values to a slice
	uniqueEntries := make([]publicdb.Entry, 0, len(uniqueEntriesMap))
	for _, entry := range uniqueEntriesMap {
		if entry.Visibility != "public" {
			// 保険的にvisibilityがpublicでないエントリは除外
			slog.Error("unexpected non-public entry in related entries", slog.String("path", entry.Path), slog.String("visibility", string(entry.Visibility)))
			continue // Skip this entry instead of exiting
		}
		uniqueEntries = append(uniqueEntries, entry)
	}

	return uniqueEntries, nil
}

func RenderFeed(c *gin.Context, queries *publicdb.Queries, cfg *internal.Config) {
	entries, err := queries.SearchEntries(c.Request.Context(), publicdb.SearchEntriesParams{
		Limit:  10,
		Offset: 0,
	})
	if err != nil {
		slog.Error("failed to search entries for feed", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	now := time.Now()
	feed := &feeds.Feed{
		Title:       "tokuhirom's blog",
		Link:        &feeds.Link{Href: "https://blog.64p.org/"},
		Description: "tokuhirom's thoughts",
		Author:      &feeds.Author{Name: "Tokuhiro Matsuno", Email: "tokuhirom+blog-gmail.com"},
		Created:     now,
	}
	md := markdown.NewMarkdown(c.Request.Context(), queries)
	for _, entry := range entries {
		render, err := md.Render(entry.Body)
		if err != nil {
			slog.Error("failed to render markdown for feed", slog.String("path", entry.Path), slog.Any("error", err))
			// skip this entry
			continue
		}

		feed.Items = append(feed.Items, &feeds.Item{
			Title:       entry.Title,
			Link:        &feeds.Link{Href: "https://blog.64p.org/entry/" + entry.Path},
			Description: entry.Body,
			Content:     string(render),
			Created:     entry.PublishedAt.Time,
		})
	}

	rss, err := feed.ToRss()
	if err != nil {
		slog.Error("failed to generate RSS", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	setWebSubLinks(c.Writer.Header(), cfg)
	c.Header("Content-Type", "application/rss+xml; charset=utf-8")
	c.String(http.StatusOK, rss)
}

// setWebSubLinks は購読者が hub を見つけられるように、WebSub の Link ヘッダを付ける。
func setWebSubLinks(header http.Header, cfg *internal.Config) {
	hubURLs := cfg.GetHubUrls()
	if len(hubURLs) == 0 {
		return
	}
	for _, hubURL := range hubURLs {
		header.Add("Link", fmt.Sprintf(`<%s>; rel="hub"`, hubURL))
	}
	header.Add("Link", fmt.Sprintf(`<%s>; rel="self"`, cfg.GetFeedUrl()))
}

func RenderSearchPage(c *gin.Context) {
	tmpl, err := template.ParseFiles("public/templates/search.html")
	if err != nil {
		slog.Error("failed to parse template", slog.String("template", "search.html"), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	// 検索はクライアント側 (search.js) が /search-index.json を使って行う。
	// サーバはクエリ初期値を渡す静的シェルを返すだけ。
	c.Status(http.StatusOK)
	if err := tmpl.Execute(c.Writer, struct{ Query string }{Query: c.Query("q")}); err != nil {
		slog.Error("failed to execute template", slog.String("template", "search.html"), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
	}
}

// SearchIndexEntry は /search-index.json で配信する 1 エントリ分のデータ。
type SearchIndexEntry struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	ImageURL    string `json:"image_url"`
}

// RenderSearchIndex は公開エントリ全件を JSON で返す。クライアント側の全文検索が使う。
func RenderSearchIndex(c *gin.Context, queries *publicdb.Queries) {
	entries, err := queries.ListAllPublicEntries(c.Request.Context())
	if err != nil {
		slog.Error("failed to list public entries", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	index := make([]SearchIndexEntry, 0, len(entries))
	for _, entry := range entries {
		var publishedAt string
		if entry.PublishedAt.Valid {
			publishedAt = entry.PublishedAt.Time.Format("2006-01-02(Mon)")
		}
		index = append(index, SearchIndexEntry{
			Path:        entry.Path,
			Title:       entry.Title,
			Body:        entry.Body,
			PublishedAt: publishedAt,
			ImageURL:    entry.ImageUrl.String,
		})
	}

	c.JSON(http.StatusOK, index)
}
