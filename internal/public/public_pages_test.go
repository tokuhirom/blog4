package public_test

import (
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal/public"
	"github.com/tokuhirom/blog4/internal/testutil"
)

func get(handler http.Handler, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func link(t *testing.T, db *sql.DB, srcPath, dstTitle string) {
	t.Helper()
	_, err := db.Exec("INSERT INTO entry_link (src_path, dst_title) VALUES (?, ?)", srcPath, dstTitle)
	require.NoError(t, err)
}

func TestPrivateEntryIsNeverShown(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "open", Title: "Open title", Body: "open body", Public: true})
	// Unpublished after having been public, so published_at is set.
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "hidden", Title: "Hidden title", Body: "hidden body",
		PublishedAt: time.Now().Add(-2 * time.Hour),
	})
	link(t, db, "open", "Hidden title")
	link(t, db, "hidden", "Open title")

	for _, target := range []string{"/", "/entry/open", "/feed", "/search-index.json"} {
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
		Path: "2024/01/02/030405", Title: "<Title> & more", Body: "**bold** [[Linked]]", Public: true,
	})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "linked", Title: "Linked", Body: "x", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "linking", Title: "Linking", Body: "x", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "unrelated", Title: "Unrelated", Body: "x", Public: true})
	link(t, db, "2024/01/02/030405", "Linked")
	link(t, db, "linking", "<Title> & more")
	_, err := db.Exec("INSERT INTO entry_image (path, url) VALUES ('2024/01/02/030405', 'https://example.com/a.png')")
	require.NoError(t, err)

	res := get(handler, "/entry/2024/01/02/030405")
	require.Equal(t, http.StatusOK, res.Code)
	html := res.Body.String()
	assert.Contains(t, html, `<h1 class="entry-title">&lt;Title&gt; &amp; more</h1>`)
	assert.Contains(t, html, "<strong>bold</strong>")
	assert.Contains(t, html, `<meta property="og:url" content="https://blog.example.com/entry/2024/01/02/030405">`)
	assert.Contains(t, html, `<meta property="og:image" content="https://example.com/a.png">`)
	assert.Contains(t, html, `<a href="/entry/linked">Linked</a>`)
	assert.Contains(t, html, `<a href="/entry/linking">Linking</a>`)
	assert.NotContains(t, html, "Unrelated")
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

func TestSearchIndex(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	jst := time.FixedZone("Asia/Tokyo", 9*60*60)
	testutil.InsertEntry(t, db, testutil.Entry{
		Path: "entry", Title: "日本語", Body: "本文", Public: true,
		PublishedAt: time.Date(2024, 1, 2, 0, 30, 0, 0, jst),
	})

	res := get(handler, "/search-index.json")
	require.Equal(t, http.StatusOK, res.Code)
	var index []public.SearchIndexEntry
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &index))
	assert.Equal(t, []public.SearchIndexEntry{
		{Path: "entry", Title: "日本語", Body: "本文", PublishedAt: "2024-01-02(Tue)"},
	}, index)
}

func TestSearchPageEscapesQuery(t *testing.T) {
	handler, _ := testutil.NewApp(t, nil)
	res := get(handler, "/search?q=%22%3E%3Cscript%3Ealert(1)%3C/script%3E")
	require.Equal(t, http.StatusOK, res.Code)
	assert.NotContains(t, res.Body.String(), "<script>alert(1)")
}
