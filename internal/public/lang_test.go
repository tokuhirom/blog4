package public_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		Path: "2026/01/02/030405", Title: "日本語の題", Body: "日本語の本文 [[Other]]", Image: "https://example.com/ja.png", Public: true,
		PublishedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	})
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "2026/01/02/030405.en", Title: "English title", Body: "english body [[Other]]", Image: "https://example.com/en.png", Public: true,
	})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "other", Title: "Other", Body: "x", Public: true})
}

func TestEntryLanguage(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)

	for _, tt := range []struct {
		name, query, accept, cookie, want string
	}{
		{name: "no header", want: "ja"},
		{name: "Japanese browser", accept: "ja,en-US;q=0.9,en;q=0.8", want: "ja"},
		{name: "English browser", accept: "en-US,en;q=0.9,ja;q=0.8", want: "en"},
		{name: "header is not in order of preference", accept: "en;q=0.5,ja;q=0.9", want: "ja"},
		{name: "neither", accept: "fr-FR,fr;q=0.9", want: "en"},
		{name: "neither first, then Japanese", accept: "fr,ja;q=0.5", want: "ja"},
		{name: "anything", accept: "*", want: "ja"},
		{name: "English is refused", accept: "en;q=0,ja", want: "ja"},
		{name: "broken header", accept: ";;;", want: "ja"},
		{name: "cookie wins over header", accept: "en", cookie: "ja", want: "ja"},
		{name: "unknown cookie", accept: "en", cookie: "xx", want: "en"},
		{name: "query wins over cookie", query: "?lang=en", accept: "ja", cookie: "ja", want: "en"},
		{name: "query in Japanese", query: "?lang=ja", accept: "en", want: "ja"},
		{name: "unknown query", query: "?lang=xx", accept: "en", want: "en"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := getAs(handler, "/entry/2026/01/02/030405"+tt.query, tt.accept, tt.cookie)
			require.Equal(t, http.StatusOK, res.Code)
			assert.Equal(t, tt.want, res.Header().Get("Content-Language"))
			assert.Equal(t, "Accept-Language, Cookie", res.Header().Get("Vary"))
			html := res.Body.String()
			assert.Contains(t, html, `<html lang="`+tt.want+`">`)
			assert.Contains(t, html, `<a href="/entry/other">Other</a>`)
			assert.Contains(t, html, `content="2026-01-02T`)
			assert.Contains(t, html, `hreflang="en" href="https://blog.example.com/entry/2026/01/02/030405?lang=en"`)
			if tt.want == "en" {
				assert.Contains(t, html, `<h1 class="entry-title">English title</h1>`)
				assert.NotContains(t, html, "日本語の")
				assert.Contains(t, html, `<a href="/entry/2026/01/02/030405?lang=ja"`)
				assert.Contains(t, html, `<link rel="canonical" href="https://blog.example.com/entry/2026/01/02/030405?lang=en">`)
				assert.Contains(t, html, "https://example.com/en.png")
			} else {
				assert.Contains(t, html, `<h1 class="entry-title">日本語の題</h1>`)
				assert.NotContains(t, html, "english body")
				assert.Contains(t, html, `<a href="/entry/2026/01/02/030405?lang=en"`)
				assert.Contains(t, html, `<link rel="canonical" href="https://blog.example.com/entry/2026/01/02/030405">`)
				assert.Contains(t, html, "https://example.com/ja.png")
			}
		})
	}

	res := getAs(handler, "/entry/2026/01/02/030405.en", "ja", "")
	assert.Equal(t, http.StatusMovedPermanently, res.Code)
	assert.Equal(t, "/entry/2026/01/02/030405?lang=en", res.Header().Get("Location"))

	res = getAs(handler, "/entry/other?lang=en", "en", "")
	require.Equal(t, http.StatusOK, res.Code)
	assert.Equal(t, "ja", res.Header().Get("Content-Language"))
	assert.NotContains(t, res.Body.String(), `class="lang-switch"`)
	assert.Contains(t, res.Body.String(), `<a href="/entry/2026/01/02/030405">English title</a>`)
}

func TestListsShowTranslatedEntryOnce(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	insertTranslated(t, db)

	for _, target := range []string{"/", "/search?q=english", "/search?q=%E6%97%A5%E6%9C%AC"} {
		ja := getAs(handler, target, "ja", "").Body.String()
		assert.Contains(t, ja, "日本語の題", target)
		assert.NotContains(t, ja, "English title", target)
		assert.NotContains(t, ja, ".en\"", target)

		en := getAs(handler, target, "en", "").Body.String()
		assert.Contains(t, en, "English title", target)
		assert.NotContains(t, en, "日本語の題", target)
		assert.Contains(t, resultPaths(en), "2026/01/02/030405", target)
		assert.Contains(t, en, "2026-01-02(Fri)", target)
	}
	// どちらの言語版にも一致する語でも、1 件にまとまる
	assert.Equal(t, []string{"2026/01/02/030405"}, resultPaths(getAs(handler, "/search?q=[[Other]]", "en", "").Body.String()))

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

	for _, target := range []string{"/", "/entry/open?lang=en", "/search?q=secretbody", "/search?q=e", "/feed"} {
		html := getAs(handler, target, "en", "").Body.String()
		assert.NotContains(t, html, "Secret", target)
		assert.NotContains(t, html, "closed", target)
	}
	assert.Equal(t, http.StatusNotFound, getAs(handler, "/entry/closed?lang=en", "en", "").Code)
}
