package public

import (
	"context"
	"database/sql"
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
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/utils"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal/markdown"
)

const langSwitchTemplate = "public/templates/lang_switch.html"

type TopPageData struct {
	Page    int
	Entries []EntryViewData
	HasPrev bool
	HasNext bool
	Prev    int
	Next    int
	Query   string
	Lang    LangSwitch
	Links   PageLinks
	TopURL  string
}

// PageLinks は検索エンジンに伝える URL。日英両方のページがなければ JapaneseURL と EnglishURL は空。
type PageLinks struct {
	CanonicalURL string
	JapaneseURL  string
	EnglishURL   string
}

type EntryViewData struct {
	URL         string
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

func RenderTopPage(c *gin.Context, queries *publicdb.Queries, cfg *internal.Config, lang string) {
	// Parse and execute the template
	tmpl, err := template.ParseFiles("public/templates/index.html", langSwitchTemplate)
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

	// 2 ページ目以降は、もう一方の言語に対応するページがない
	if c.Query("lang") != "" || page == 1 {
		if redirectToLang(c, lang, topURL) {
			return
		}
	}

	entriesPerPage := 60
	offset := (page - 1) * entriesPerPage

	entries, err := listEntries(c.Request.Context(), queries, lang, int64(entriesPerPage+1), int64(offset))
	if err != nil {
		slog.Error("failed to list entries", slog.Int("page", page), slog.Any("error", err))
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
			URL:         entryURL(lang, entry.Path),
			Path:        entry.Path,
			Title:       entry.Title,
			PublishedAt: formattedDate,
			TextPreview: summarizeEntry(entry.Body, 100),
			ImageUrl:    entry.ImageUrl,
		})
	}

	siteURL := strings.TrimSuffix(cfg.SiteBaseUrl, "/")
	links := PageLinks{CanonicalURL: siteURL + topURL(lang)}
	if page == 1 {
		links.JapaneseURL = siteURL + topURL(langJapanese)
		links.EnglishURL = siteURL + topURL(langEnglish)
	} else {
		links.CanonicalURL += "?page=" + strconv.Itoa(page)
	}
	c.Header("Content-Language", lang)

	c.Status(http.StatusOK)
	err = tmpl.Execute(c.Writer, TopPageData{
		Page:    page,
		Prev:    page - 1,
		Next:    page + 1,
		HasPrev: page > 1,
		HasNext: hasNext,
		Entries: viewData,
		Query:   "",
		Lang:    LangSwitch{Lang: lang, JapaneseURL: topURL(langJapanese), EnglishURL: topURL(langEnglish)},
		Links:   links,
		TopURL:  topURL(lang),
	})
	if err != nil {
		slog.Error("failed to execute template", slog.String("template", "index.html"), slog.Int("page", page), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
	}
}

type listedEntry struct {
	Path, Title, Body, ImageUrl string
	PublishedAt                 sql.NullTime
}

// listEntries は lang の公開記事を新しい順に返す。英語では、英語版のある記事だけを返す。
func listEntries(ctx context.Context, queries *publicdb.Queries, lang string, limit, offset int64) ([]listedEntry, error) {
	var entries []listedEntry
	if lang == langEnglish {
		rows, err := queries.ListEnglishEntries(ctx, publicdb.ListEnglishEntriesParams{Limit: limit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entries = append(entries, listedEntry{Path: row.Path, Title: row.Title, Body: row.Body, ImageUrl: row.ImageUrl, PublishedAt: row.PublishedAt})
		}
		return entries, nil
	}
	rows, err := queries.SearchEntries(ctx, publicdb.SearchEntriesParams{Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		entries = append(entries, listedEntry{Path: row.Path, Title: row.Title, Body: row.Body, ImageUrl: row.ImageUrl.String, PublishedAt: row.PublishedAt})
	}
	return entries, nil
}

// RenderEntryPage は記事を lang で表示する。英語版のない記事の英語の URL は 404 にする。
func RenderEntryPage(c *gin.Context, queries *publicdb.Queries, cfg *internal.Config, lang string) {
	extractedPath := c.Param("filepath")
	// Strip leading slash from wildcard parameter
	extractedPath = strings.TrimPrefix(extractedPath, "/")

	// 英語版のファイル名どおりの URL は、英語版の URL へ転送する
	if original, ok := entryfile.OriginalPath(extractedPath); ok {
		c.Redirect(http.StatusMovedPermanently, entryURL(langEnglish, original))
		return
	}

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

	// 英語版でも、日付と関連記事は元の記事のものを使う
	versions, err := englishVersions(c.Request.Context(), queries, []string{entryRow.Path})
	if err != nil {
		slog.Error("failed to get English version", slog.String("path", entryRow.Path), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}
	english, hasEnglish := versions[entryRow.Path]
	if hasEnglish && redirectToLang(c, lang, func(lang string) string { return entryURL(lang, entryRow.Path) }) {
		return
	}
	title, rawBody, imageUrl := entryRow.Title, entryRow.Body, entryRow.ImageUrl.String
	if lang == langEnglish {
		if !hasEnglish {
			c.Status(http.StatusNotFound)
			return
		}
		title, rawBody = english.Title, english.Body
		if english.ImageUrl.String != "" {
			imageUrl = english.ImageUrl.String
		}
	}
	c.Header("Content-Language", lang)

	body, err := md.Render(rawBody)
	if err != nil {
		slog.Error("failed to render markdown", slog.String("path", entryRow.Path), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}

	related, err := getRelatedEntries(c.Request.Context(), queries, entryRow.Path, entryRow.Title)
	if err != nil {
		slog.Error("failed to get related entries", slog.String("path", entryRow.Path), slog.Any("error", err))
	}
	relatedEntries := make([]EntryViewData, len(related))
	for i, entry := range related {
		relatedEntries[i] = EntryViewData{URL: entryURL(langJapanese, entry.Path), Path: entry.Path, Title: entry.Title}
	}
	if err := localizeEntries(c.Request.Context(), queries, lang, relatedEntries); err != nil {
		slog.Error("failed to localize related entries", slog.String("path", entryRow.Path), slog.Any("error", err))
	}

	langSwitch := LangSwitch{Lang: lang, JapaneseURL: entryURL(langJapanese, entryRow.Path), EnglishURL: entryURL(langEnglish, entryRow.Path)}
	siteURL := strings.TrimSuffix(cfg.SiteBaseUrl, "/")
	links := PageLinks{CanonicalURL: siteURL + entryURL(lang, entryRow.Path)}
	if hasEnglish {
		links.JapaneseURL = siteURL + langSwitch.JapaneseURL
		links.EnglishURL = siteURL + langSwitch.EnglishURL
	}

	data := struct {
		Title             string
		Body              template.HTML
		PublishedAt       string
		HasRelatedEntries bool
		RelatedEntries    []EntryViewData
		Description       string
		ImageUrl          string
		PublishedAtISO    string
		Lang              LangSwitch
		Links             PageLinks
		TopURL            string
	}{
		Title:             title,
		Body:              body,
		PublishedAt:       formattedDate,
		HasRelatedEntries: len(relatedEntries) > 0,
		RelatedEntries:    relatedEntries,
		Description:       strings.Join(strings.Fields(summarizeEntry(rawBody, 200)), " "),
		ImageUrl:          imageUrl,
		PublishedAtISO:    publishedAtISO,
		Lang:              langSwitch,
		Links:             links,
		TopURL:            topURL(lang),
	}

	// Parse and execute the template
	tmpl, err := template.ParseFiles("public/templates/entry.html", langSwitchTemplate)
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
