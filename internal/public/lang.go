package public

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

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
	Lang        string
	JapaneseURL string
	EnglishURL  string
}

// 言語は URL だけで決まる。日本語は / と /entry/X、英語は /en/ と /en/entry/X。

func topURL(lang string) string {
	if lang == langEnglish {
		return "/en/"
	}
	return "/"
}

func entryURL(lang, path string) string {
	return (&url.URL{Path: topURL(lang) + "entry/" + path}).String()
}

// readerLang は読者が読みたい言語を返す。切り替えリンクで選んだ言語、Accept-Language の順に見る。
func readerLang(c *gin.Context) string {
	c.Writer.Header().Add("Vary", "Accept-Language, Cookie")
	if lang, err := c.Cookie(langCookie); err == nil && isLang(lang) {
		return lang
	}
	return acceptedLang(c.Request.Header)
}

// redirectToLang は、読者を別の言語の URL へ転送したら true を返す。target は言語ごとの URL を返す関数。
//
// 言語を ?lang= で表していた頃の URL は、今の URL へ恒久的に転送する。
// 日本語の URL を開いた読者に英語が合うなら、英語の URL へ一時的に転送する。英語の URL からは転送しない。
// 検索エンジンのクローラーは Accept-Language を送らないので、どちらの URL もそのまま読める。
func redirectToLang(c *gin.Context, lang string, target func(lang string) string) bool {
	query := c.Request.URL.Query()
	status := http.StatusFound
	to := query.Get("lang")
	switch {
	case isLang(to):
		status = http.StatusMovedPermanently
		if to == langJapanese {
			// 転送先で Accept-Language を見て英語に戻さないように、切り替えリンクと同じ Cookie を付ける
			http.SetCookie(c.Writer, &http.Cookie{Name: langCookie, Value: to, Path: "/", MaxAge: 31536000, SameSite: http.SameSiteLaxMode})
		}
	case lang == langJapanese && readerLang(c) == langEnglish:
		to = langEnglish
	default:
		return false
	}
	query.Del("lang")
	location := target(to)
	if len(query) > 0 {
		location += "?" + query.Encode()
	}
	c.Redirect(status, location)
	return true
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

// localizeEntries は、lang が英語なら、英語版のある記事の見出しと URL を英語版のものに替える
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
		entries[i].URL = entryURL(langEnglish, entries[i].Path)
		entries[i].Title = version.Title
		entries[i].TextPreview = summarizeEntry(version.Body, 100)
		if version.ImageUrl.String != "" {
			entries[i].ImageUrl = version.ImageUrl.String
		}
	}
	return nil
}
