package public

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/language"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal/entryfile"
)

const (
	langJapanese = "ja"
	langEnglish  = "en"

	// langCookie は、読者が言語の切り替えリンクを押したときに lang_switch.html が書く
	langCookie = "lang"
)

// LangSwitch は言語の切り替えリンク (lang_switch.html) のデータ
type LangSwitch struct {
	Lang string
	Path string
}

// readerLang は読者に見せる言語を返す。URL の lang、切り替えリンクで選んだ言語、Accept-Language の順に見る。
func readerLang(c *gin.Context) string {
	c.Writer.Header().Add("Vary", "Accept-Language, Cookie")
	if lang := c.Query("lang"); isLang(lang) {
		return lang
	}
	if lang, err := c.Cookie(langCookie); err == nil && isLang(lang) {
		return lang
	}
	return acceptedLang(c.Request.Header)
}

func isLang(lang string) bool {
	return lang == langJapanese || lang == langEnglish
}

// acceptedLang は Accept-Language から言語を選ぶ。日本語も英語も読まない読者には英語を選ぶ。
// ヘッダーがなければ、検索エンジンのクローラーなどとみなして日本語を選ぶ。
func acceptedLang(header http.Header) string {
	tags, weights, err := language.ParseAcceptLanguage(header.Get("Accept-Language"))
	if err != nil {
		return langJapanese
	}
	lang := langJapanese
	for i, tag := range tags { // 優先度の高い順に並んでいる
		if weights[i] == 0 {
			continue
		}
		base, _ := tag.Base()
		if isLang(base.String()) {
			return base.String()
		}
		if base.String() != "mul" { // "*" は mul になる
			lang = langEnglish
		}
	}
	return lang
}

// englishVersions は、paths の記事の公開されている英語版を、元の記事のパスをキーにして返す。
// 元の記事が公開されていることは、呼び出し側が確かめておく。
func englishVersions(ctx context.Context, queries *publicdb.Queries, paths []string) (map[string]publicdb.GetEntriesByPathsRow, error) {
	englishPaths := make([]string, len(paths))
	for i, path := range paths {
		englishPaths[i] = entryfile.EnglishPath(path)
	}
	rows, err := queries.GetEntriesByPaths(ctx, englishPaths)
	if err != nil {
		return nil, fmt.Errorf("failed to get English versions: %w", err)
	}
	versions := make(map[string]publicdb.GetEntriesByPathsRow, len(rows))
	for _, row := range rows {
		if original, ok := entryfile.OriginalPath(row.Path); ok {
			versions[original] = row
		}
	}
	return versions, nil
}

// localizeEntries は、lang が英語なら、英語版のある記事の見出しを英語版のものに替える
func localizeEntries(ctx context.Context, queries *publicdb.Queries, lang string, entries []EntryViewData) error {
	if lang != langEnglish {
		return nil
	}
	paths := make([]string, len(entries))
	for i, entry := range entries {
		paths[i] = entry.Path
	}
	versions, err := englishVersions(ctx, queries, paths)
	if err != nil {
		return err
	}
	for i := range entries {
		version, ok := versions[entries[i].Path]
		if !ok {
			continue
		}
		entries[i].Title = version.Title
		entries[i].TextPreview = summarizeEntry(version.Body, 100)
		if version.ImageUrl.String != "" {
			entries[i].ImageUrl = version.ImageUrl.String
		}
	}
	return nil
}
