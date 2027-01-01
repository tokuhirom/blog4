package public

import (
	"context"
	"database/sql"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal/entryindex"
)

const searchPageSize = 60

// SearchPageData is the data of the search page template
type SearchPageData struct {
	Query      string
	HasQuery   bool
	Entries    []EntryViewData
	Prev, Next int
	HasPrev    bool
	HasNext    bool
	Lang       string
}

// searchPublicEntries は query に一致する公開記事を、タイトルに含むもの、新しいものの順に返す。
// query に語がなければ ok は false。
func searchPublicEntries(ctx context.Context, db *sql.DB, query string, limit, offset int) (entries []EntryViewData, ok bool, err error) {
	hits, args := entryindex.SearchHits(query)
	if hits == "" {
		return nil, false, nil
	}
	// 索引には非公開の記事と下書きも入っている。CROSS JOIN は、SQLite に索引の側から順に調べさせる。
	// 英語版に一致したものは、元の記事に一致したものとしてまとめる。
	rows, err := db.QueryContext(ctx, `WITH hit AS MATERIALIZED (`+hits+`),
		found AS MATERIALIZED (
			SELECT original.path AS path, MAX(score) AS score
			FROM hit CROSS JOIN entry ON (entry.path = hit.path)
				CROSS JOIN entry original ON (original.path =
					CASE WHEN entry.path LIKE '%.en' THEN substr(entry.path, 1, length(entry.path) - 3) ELSE entry.path END)
			WHERE hit.is_draft = 0 AND entry.visibility = 'public' AND original.visibility = 'public'
			GROUP BY original.path)
		SELECT entry.path, title, body, published_at, COALESCE(entry_image.url, '')
		FROM found CROSS JOIN entry ON (entry.path = found.path)
			LEFT JOIN entry_image ON (entry_image.path = entry.path)
		ORDER BY score DESC, published_at DESC, entry.path DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, false, fmt.Errorf("failed to search entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e EntryViewData
		var body string
		var publishedAt sql.NullTime
		if err := rows.Scan(&e.Path, &e.Title, &body, &publishedAt, &e.ImageUrl); err != nil {
			return nil, false, fmt.Errorf("failed to search entries: %w", err)
		}
		e.URL = entryURL(langJapanese, e.Path)
		e.TextPreview = cardPreview(body)
		e.ImageUrl = cardImage(e.ImageUrl)
		if publishedAt.Valid {
			e.PublishedAt = publishedAt.Time.Format("2006-01-02(Mon)")
		}
		entries = append(entries, e)
	}
	return entries, true, rows.Err()
}

// RenderSearchPage は検索ページを結果ごと返す。入力中の検索 (search.js) も、このページから結果を取り出す。
func RenderSearchPage(c *gin.Context, db *sql.DB, queries *publicdb.Queries) {
	page, err := strconv.Atoi(c.Query("page"))
	if err != nil || page < 1 {
		page = 1
	}
	query := c.Query("q")
	// 続きがあるかを知るために 1 件多く読む
	entries, ok, err := searchPublicEntries(c.Request.Context(), db, query, searchPageSize+1, (page-1)*searchPageSize)
	if err != nil {
		slog.Error("failed to search entries", slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}
	hasNext := len(entries) > searchPageSize
	if hasNext {
		entries = entries[:searchPageSize]
	}
	lang := readerLang(c)
	if err := localizeEntries(c.Request.Context(), queries, lang, entries); err != nil {
		slog.Error("failed to localize entries", slog.Any("error", err))
	}

	tmpl, err := template.ParseFiles("public/templates/search.html")
	if err != nil {
		slog.Error("failed to parse template", slog.String("template", "search.html"), slog.Any("error", err))
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	}
	c.Status(http.StatusOK)
	if err := tmpl.Execute(c.Writer, SearchPageData{
		Query:    query,
		HasQuery: ok,
		Entries:  entries,
		Prev:     page - 1,
		Next:     page + 1,
		HasPrev:  page > 1,
		HasNext:  hasNext,
		Lang:     lang,
	}); err != nil {
		slog.Error("failed to execute template", slog.String("template", "search.html"), slog.Any("error", err))
	}
}
