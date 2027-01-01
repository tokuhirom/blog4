package public_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/tokuhirom/blog4/internal/testutil"
)

func getAs(handler http.Handler, target, acceptLanguage, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if acceptLanguage != "" {
		req.Header.Set("Accept-Language", acceptLanguage)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "lang", Value: cookie})
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func insertTranslated(t *testing.T, db *testutil.DB) {
	t.Helper()
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "2026/01/02/030405", Title: "日本語の題", Body: "日本語の本文 [Other](/entry/other)", Image: "https://example.com/ja.png", Public: true,
		PublishedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	})
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "2026/01/02/030405.en", Title: "English title", Body: "english body [Other](/entry/other)", Image: "https://example.com/en.png", Public: true,
	})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "other", Title: "Other", Body: "x", Public: true})
}

const jaEntry, enEntry = "/entry/2026/01/02/030405", "/en/entry/2026/01/02/030405"

func TestReaderIsSentToPreferredLanguage(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)

	for _, tt := range []struct {
		name, accept, cookie string
		english              bool
	}{
		{name: "no header"},
		{name: "Japanese browser", accept: "ja,en-US;q=0.9,en;q=0.8"},
		{name: "English browser", accept: "en-US,en;q=0.9,ja;q=0.8", english: true},
		{name: "header is not in order of preference", accept: "en;q=0.5,ja;q=0.9"},
		{name: "neither", accept: "fr-FR,fr;q=0.9", english: true},
		{name: "neither first, then Japanese", accept: "fr,ja;q=0.5"},
		{name: "anything", accept: "*"},
		{name: "English is refused", accept: "en;q=0,ja"},
		{name: "broken header", accept: ";;;"},
		{name: "cookie wins over header", accept: "en", cookie: "ja"},
		{name: "English cookie", accept: "ja", cookie: "en", english: true},
		{name: "unknown cookie", accept: "en", cookie: "xx", english: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, urls := range [][2]string{{jaEntry, enEntry}, {"/", "/en/"}} {
				res := getAs(handler, urls[0], tt.accept, tt.cookie)
				assert.Equal(t, "Accept-Language, Cookie", res.Header().Get("Vary"))
				if tt.english {
					assert.Equal(t, http.StatusFound, res.Code)
					assert.Equal(t, urls[1], res.Header().Get("Location"))
				} else {
					assert.Equal(t, http.StatusOK, res.Code)
					assert.Equal(t, "ja", res.Header().Get("Content-Language"))
				}
				// 英語の URL は、だれが開いても英語
				res = getAs(handler, urls[1], tt.accept, tt.cookie)
				assert.Equal(t, http.StatusOK, res.Code)
				assert.Equal(t, "en", res.Header().Get("Content-Language"))
			}
		})
	}

	// 英語版のない記事は、日本語のまま見せる
	assert.Equal(t, http.StatusOK, getAs(handler, "/entry/other", "en", "").Code)
	assert.Equal(t, http.StatusNotFound, getAs(handler, "/en/entry/other", "en", "").Code)
	// 計測用などのほかのパラメータは残す
	assert.Equal(t, enEntry+"?utm_source=x", getAs(handler, jaEntry+"?utm_source=x", "en", "").Header().Get("Location"))
}

func TestOldLanguageURLs(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)

	for from, to := range map[string]string{
		jaEntry + "?lang=en": enEntry,
		jaEntry + "?lang=ja": jaEntry,
		jaEntry + ".en":      enEntry,
		"/?lang=en":          "/en/",
		"/?lang=ja":          "/",
		"/?lang=ja&page=2":   "/?page=2",
	} {
		// 読者の言語によらず、同じ URL へ転送する
		for _, accept := range []string{"", "ja", "en"} {
			res := getAs(handler, from, accept, "")
			assert.Equal(t, http.StatusMovedPermanently, res.Code, from)
			assert.Equal(t, to, res.Header().Get("Location"), from)
		}
	}
	// 日本語を選んだ読者を、転送先で英語へ戻さない
	assert.Contains(t, getAs(handler, jaEntry+"?lang=ja", "en", "").Header().Get("Set-Cookie"), "lang=ja; Path=/;")
	assert.Equal(t, http.StatusOK, getAs(handler, "/entry/other?lang=en", "en", "").Code)
}

func TestTranslatedEntryPages(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)
	const site = "https://blog.example.com"
	alternates := []string{
		`<link rel="alternate" hreflang="ja" href="` + site + jaEntry + `">`,
		`<link rel="alternate" hreflang="en" href="` + site + enEntry + `">`,
		`<link rel="alternate" hreflang="x-default" href="` + site + enEntry + `">`,
	}

	ja := get(handler, jaEntry).Body.String()
	en := get(handler, enEntry).Body.String()
	for _, want := range append(alternates, `content="2026-01-02T`, `<a href="/entry/other">Other</a>`) {
		assert.Contains(t, ja, want)
		assert.Contains(t, en, want)
	}
	for _, want := range []string{
		`<html lang="ja">`, `<h1 class="entry-title">日本語の題</h1>`, "https://example.com/ja.png", `<a href="` + enEntry + `"`,
		`<link rel="canonical" href="` + site + jaEntry + `">`, `<meta property="og:url" content="` + site + jaEntry + `">`,
		`<meta property="og:locale" content="ja_JP">`, `<a href="/" class="site-name">tokuhirom`,
	} {
		assert.Contains(t, ja, want)
	}
	assert.NotContains(t, ja, "english body")
	for _, want := range []string{
		`<html lang="en">`, `<h1 class="entry-title">English title</h1>`, "https://example.com/en.png", `<a href="` + jaEntry + `"`,
		`<link rel="canonical" href="` + site + enEntry + `">`, `<meta property="og:url" content="` + site + enEntry + `">`,
		`<meta property="og:locale" content="en_US">`, `<a href="/en/" class="site-name">tokuhirom`,
	} {
		assert.Contains(t, en, want)
	}
	assert.NotContains(t, en, "日本語の")

	other := get(handler, "/entry/other").Body.String()
	assert.Contains(t, other, `<link rel="canonical" href="`+site+`/entry/other">`)
	assert.NotContains(t, other, "hreflang")
	assert.Contains(t, other, `<a href="`+jaEntry+`">日本語の題</a>`)
}

func TestListsShowTranslatedEntryOnce(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)

	ja := get(handler, "/").Body.String()
	assert.Contains(t, ja, "日本語の題")
	assert.Contains(t, ja, "Other")
	assert.NotContains(t, ja, "English title")
	assert.Contains(t, ja, `<link rel="canonical" href="https://blog.example.com/">`)
	assert.Contains(t, ja, `hreflang="en" href="https://blog.example.com/en/"`)

	// 英語のトップページには、英語版のある記事だけを出す
	en := get(handler, "/en/").Body.String()
	assert.Contains(t, en, "English title")
	assert.Contains(t, en, `<a href="`+enEntry+`" class="card-link">`)
	assert.Contains(t, en, "2026-01-02(Fri)")
	assert.Contains(t, en, "https://example.com/en.png")
	assert.NotContains(t, en, "Other")
	assert.NotContains(t, en, "日本語の題")
	assert.Contains(t, en, `<link rel="canonical" href="https://blog.example.com/en/">`)

	second := get(handler, "/en/?page=2").Body.String()
	assert.Contains(t, second, `<link rel="canonical" href="https://blog.example.com/en/?page=2">`)
	assert.Contains(t, second, `<a href="/en/?page=1">`)

	// 検索は、どちらの言語版に一致しても 1 件にまとめ、読者の言語で出す
	for _, query := range []string{"english", "%E6%97%A5%E6%9C%AC", "[Other]"} {
		html := getAs(handler, "/search?q="+query, "ja", "").Body.String()
		assert.Equal(t, 1, strings.Count(html, `class="card-link"`), query)
		assert.Contains(t, html, `<a href="`+jaEntry+`" class="card-link">`, query)
		html = getAs(handler, "/search?q="+query, "en", "").Body.String()
		assert.Equal(t, 1, strings.Count(html, `class="card-link"`), query)
		assert.Contains(t, html, `<a href="`+enEntry+`" class="card-link">`, query)
		assert.Contains(t, html, "English title", query)
	}

	feed := getAs(handler, "/feed", "en", "").Body.String()
	assert.Contains(t, feed, "日本語の題")
	assert.NotContains(t, feed, "English title")
}

func TestPrivateTranslationIsNeverShown(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "open", Title: "Open", Body: "x", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "open.en", Title: "Secret one", Body: "secretbody", PublishedAt: time.Now()})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "closed", Title: "Secret two", Body: "secretbody"})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "closed.en", Title: "Secret three", Body: "secretbody", Public: true})

	for _, target := range []string{"/", "/en/", "/entry/open", "/search?q=secretbody", "/search?q=e", "/feed"} {
		for _, cookie := range []string{"ja", "en"} {
			html := getAs(handler, target, "", cookie).Body.String()
			assert.NotContains(t, html, "Secret", target)
			assert.NotContains(t, html, "closed", target)
		}
	}
	for _, target := range []string{"/entry/closed", "/en/entry/closed", "/en/entry/open"} {
		assert.Equal(t, http.StatusNotFound, getAs(handler, target, "en", "").Code, target)
	}
}
