package public_test

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal/testutil"
)

func get(handler http.Handler, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestPrivateEntryIsNeverShown(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "open", Title: "Open title", Body: "open body [x](/entry/hidden)", Public: true})
	// Unpublished after having been public, so published_at is set.
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "hidden", Title: "Hidden title", Body: "hidden body [Open title](/entry/open)",
		PublishedAt: time.Now().Add(-2 * time.Hour),
	})

	for _, target := range []string{"/", "/entry/open", "/feed", "/search?q=title"} {
		t.Run(target, func(t *testing.T) {
			res := get(handler, target)
			require.Equal(t, http.StatusOK, res.Code)
			assert.Contains(t, res.Body.String(), "Open title")
			assert.NotContains(t, res.Body.String(), "Hidden title")
			assert.NotContains(t, res.Body.String(), "hidden body")
		})
	}

	for _, target := range []string{"/entry/hidden", "/entry/missing"} {
		t.Run(target, func(t *testing.T) {
			res := get(handler, target)
			assert.Equal(t, http.StatusNotFound, res.Code)
			assert.Empty(t, res.Body.String())
		})
	}
}

func TestEntryPage(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "2024/01/02/030405", Title: "<Title> & more", Body: "**bold** [to](https://blog.64p.org/entry/linked) [[Unrelated title]]", Image: "https://example.com/a.png", Public: true,
	})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "linked", Title: "Linked", Body: "x", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "linking", Title: "Linking", Body: "[from](/entry/2024/01/02/030405)", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "unrelated", Title: "Unrelated title", Body: "x", Public: true})

	res := get(handler, "/entry/2024/01/02/030405")
	require.Equal(t, http.StatusOK, res.Code)
	html := res.Body.String()
	assert.Contains(t, html, `<h1 class="entry-title">&lt;Title&gt; &amp; more</h1>`)
	assert.Contains(t, html, "<strong>bold</strong>")
	assert.Contains(t, html, `<meta property="og:url" content="https://blog.example.com/entry/2024/01/02/030405">`)
	assert.Contains(t, html, `<meta property="og:image" content="https://example.com/a.png">`)
	assert.Contains(t, html, `<a href="/entry/linked">Linked</a>`)
	assert.Contains(t, html, `<a href="/entry/linking">Linking</a>`)
	// [[タイトル]] の記法は廃止したので、ただの文字として出す
	assert.Contains(t, html, "[[Unrelated title]]")
	assert.NotContains(t, html, "/entry/unrelated")
}

func TestTopPagePagination(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	newest := time.Now().Add(-time.Hour)
	for i := range 61 {
		testutil.InsertEntry(t, db, testutil.Entry{
			Path: fmt.Sprintf("entry-%02d", i), Title: fmt.Sprintf("Entry %02d", i), Body: "x",
			Public: true, PublishedAt: newest.Add(-time.Duration(i) * time.Minute),
		})
	}

	first := get(handler, "/")
	require.Equal(t, http.StatusOK, first.Code)
	assert.Contains(t, first.Body.String(), "Entry 00")
	assert.Contains(t, first.Body.String(), "Entry 59")
	assert.NotContains(t, first.Body.String(), "Entry 60")
	assert.Contains(t, first.Body.String(), "page=2")

	second := get(handler, "/?page=2")
	require.Equal(t, http.StatusOK, second.Code)
	assert.Contains(t, second.Body.String(), "Entry 60")
	assert.NotContains(t, second.Body.String(), "Entry 59")
	assert.NotContains(t, second.Body.String(), "page=3")
}

func TestFeed(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	newest := time.Now().Add(-time.Hour)
	for i := range 11 {
		testutil.InsertEntry(t, db, testutil.Entry{
			Path: fmt.Sprintf("entry-%02d", i), Title: fmt.Sprintf("Entry %02d", i), Body: "**bold**",
			Public: true, PublishedAt: newest.Add(-time.Duration(i) * time.Minute),
		})
	}

	res := get(handler, "/feed")
	require.Equal(t, http.StatusOK, res.Code)
	assert.Contains(t, res.Header().Get("Content-Type"), "application/rss+xml")
	var feed struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			Content string `xml:"encoded"`
		} `xml:"channel>item"`
	}
	require.NoError(t, xml.Unmarshal(res.Body.Bytes(), &feed))
	require.Len(t, feed.Items, 10)
	assert.Equal(t, "Entry 00", feed.Items[0].Title)
	assert.Equal(t, "https://blog.64p.org/entry/entry-00", feed.Items[0].Link)
	assert.Contains(t, feed.Items[0].Content, "<strong>bold</strong>")
	assert.Equal(t, "Entry 09", feed.Items[9].Title)

	old := get(handler, "/index.rss")
	assert.Equal(t, http.StatusMovedPermanently, old.Code)
	assert.Equal(t, "/feed", old.Header().Get("Location"))
}

func TestEmbeddedImage(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "embedded", Title: "Photo", Body: "写真です\n\n![猫][cat]\n\n[cat]: data:image/webp;base64,UklGRzzz\n",
		Public: true, PublishedAt: time.Now().Add(-time.Hour),
	})

	// 記事とフィードの HTML には画像が出る
	page := get(handler, "/entry/embedded").Body.String()
	assert.Equal(t, 1, strings.Count(page, "UklGRzzz"))
	assert.Contains(t, page, `<img src="data:image/webp;base64,UklGRzzz" alt="猫"`)

	var feed struct {
		Items []struct {
			Description string `xml:"description"`
			Content     string `xml:"encoded"`
		} `xml:"channel>item"`
	}
	require.NoError(t, xml.Unmarshal(get(handler, "/feed").Body.Bytes(), &feed))
	require.Len(t, feed.Items, 1)
	assert.Contains(t, feed.Items[0].Description, "写真です")
	assert.NotContains(t, feed.Items[0].Description, "base64")
	assert.Contains(t, feed.Items[0].Content, `src="data:image/webp;base64,UklGRzzz"`)

	// 一覧と検索には画像のデータが混ざらない
	assert.NotContains(t, get(handler, "/").Body.String(), "base64")
	assert.Empty(t, resultPaths(get(handler, "/search?q=zzz").Body.String()))
	assert.Equal(t, []string{"embedded"}, resultPaths(get(handler, "/search?q="+url.QueryEscape("写真")).Body.String()))
}

func TestSearch(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	jst := time.FixedZone("Asia/Tokyo", 9*60*60)
	published := time.Date(2024, 1, 2, 0, 30, 0, 0, jst)
	for i, e := range []testutil.Entry{
		{Path: "body", Title: "Diary", Body: "記事を[SQLite](https://blog.64p.org/entry/x)で検索 https://example.com/"},
		{Path: "title", Title: "記事の書き方", Body: "x", Image: "https://example.com/a.png"},
		{Path: "older", Title: "Memo", Body: "古い記事"},
		{Path: "other", Title: "Other", Body: "nothing"},
	} {
		e.Public = true
		e.PublishedAt = published.AddDate(0, 0, -i)
		testutil.InsertEntry(t, db, e)
	}

	html := get(handler, "/search?q="+url.QueryEscape("記事")).Body.String()
	// タイトルに含むものが先で、同点なら新しい順
	assert.Equal(t, []string{"title", "body", "older"}, resultPaths(html))
	assert.Contains(t, html, "記事をSQLiteで検索")
	assert.Contains(t, html, "2024-01-02(Tue)")
	assert.Contains(t, html, `src="https://example.com/a.png"`)

	assert.Equal(t, []string{"body"}, resultPaths(get(handler, "/search?q="+url.QueryEscape("sqlite 記事")).Body.String()))
	assert.Contains(t, get(handler, "/search?q=zzz").Body.String(), "No results found")
	assert.Contains(t, get(handler, "/search?q=+").Body.String(), "Enter keywords")
}

func resultPaths(html string) []string {
	var paths []string
	for _, m := range regexp.MustCompile(`<a href="/entry/([^"]+)" class="card-link">`).FindAllStringSubmatch(html, -1) {
		paths = append(paths, m[1])
	}
	return paths
}

func TestSearchPagination(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	newest := time.Now().Add(-time.Hour)
	for i := range 61 {
		testutil.InsertEntry(t, db, testutil.Entry{
			Path: fmt.Sprintf("entry-%02d", i), Title: fmt.Sprintf("Entry %02d", i), Body: "a&b",
			Public: true, PublishedAt: newest.Add(-time.Duration(i) * time.Minute),
		})
	}
	first := get(handler, "/search?q=a%26b").Body.String()
	assert.Len(t, resultPaths(first), 60)
	assert.Contains(t, first, `href="/search?q=a%26b&amp;page=2"`)
	second := get(handler, "/search?q=a%26b&page=2").Body.String()
	assert.Equal(t, []string{"entry-60"}, resultPaths(second))
	assert.NotContains(t, second, "page=3")
	assert.Equal(t, resultPaths(first), resultPaths(get(handler, "/search?q=a%26b&page=x").Body.String()))
}

// 検索の索引には非公開の記事と下書きも入っている。公開ページには、その有無もわからないようにする。
func TestSearchNeverShowsPrivateContent(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "open", Title: "Open title", Body: "committed text", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "hidden", Title: "Hidden title", Body: "hiddenbody", PublishedAt: time.Now().Add(-time.Hour)})
	require.NoError(t, db.Store.CreateEntry(t.Context(), "draft", "Draft title", "draftbody"))
	open, err := db.Store.GetEntry(t.Context(), "open")
	require.NoError(t, err)
	token, err := db.Store.UpdateBody(t.Context(), "open", "uncommitted text", open.Token)
	require.NoError(t, err)
	_, err = db.Store.UpdateTitle(t.Context(), "open", "Renamed title", token)
	require.NoError(t, err)

	// 前提: 管理画面の検索では、どれも見つかる
	for _, query := range []string{"hiddenbody", "draftbody", "uncommitted", "Renamed"} {
		list, err := db.Store.ListEntries(t.Context(), query, 10, 0)
		require.NoError(t, err)
		require.Len(t, list, 1, query)
	}

	nothing := get(handler, "/search?q=zzzz").Body.String()
	for _, query := range []string{"hiddenbody", "Hidden", "draftbody", "Draft", "uncommitted", "Renamed"} {
		res := get(handler, "/search?q="+query)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Equal(t, nothing, strings.ReplaceAll(res.Body.String(), query, "zzzz"), query)
	}

	// 広い語でも、公開済みの版だけが出る
	html := get(handler, "/search?q=t").Body.String()
	assert.Equal(t, []string{"open"}, resultPaths(html))
	assert.Contains(t, html, "Open title")
	assert.Contains(t, html, "committed text")
	for _, secret := range []string{"Hidden", "hiddenbody", "Draft", "draftbody", "uncommitted", "Renamed"} {
		assert.NotContains(t, html, secret)
	}
}

func TestSearchPageEscapesQuery(t *testing.T) {
	handler, _ := testutil.NewApp(t, nil)
	res := get(handler, "/search?q=%22%3E%3Cscript%3Ealert(1)%3C/script%3E")
	require.Equal(t, http.StatusOK, res.Code)
	assert.NotContains(t, res.Body.String(), "<script>alert(1)")
}
