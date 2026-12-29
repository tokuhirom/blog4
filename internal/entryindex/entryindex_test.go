package entryindex_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo"
	"github.com/tokuhirom/blog4/internal/public"
	"github.com/tokuhirom/blog4/internal/testutil"
)

var jst = time.FixedZone("Asia/Tokyo", 9*60*60)

// fakeSource はファイルの内容をそのまま blob の ID として使う
type fakeSource struct {
	commit int
	files  map[string]string
	read   []string
	err    error
}

func (f *fakeSource) set(name, content string) {
	f.commit++
	f.files["entries/"+name+".md"] = content
}

func (f *fakeSource) HeadCommit(context.Context) (string, error) {
	return strconv.Itoa(f.commit), f.err
}

func (f *fakeSource) ListEntries(context.Context, string) (map[string]string, error) {
	return f.files, nil
}

func (f *fakeSource) ReadEntries(_ context.Context, _ string, blobs map[string]string) (entryfile.Files, error) {
	files := entryfile.Files{}
	f.read = nil
	for name, content := range blobs {
		files[name] = []byte(content)
		f.read = append(f.read, name)
	}
	slices.Sort(f.read)
	return files, nil
}

func newSyncer(t *testing.T) (*sql.DB, *fakeSource, *entryindex.Syncer) {
	t.Helper()
	db, err := entryindex.Open(t.Context(), filepath.Join(t.TempDir(), "a b?.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	source := &fakeSource{files: map[string]string{}}
	return db, source, entryindex.NewSyncer(db, source, jst)
}

func titles(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query("SELECT path, title FROM entry")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	result := map[string]string{}
	for rows.Next() {
		var path, title string
		require.NoError(t, rows.Scan(&path, &title))
		result[path] = title
	}
	require.NoError(t, rows.Err())
	return result
}

func file(title, body string) string {
	return "---\ntitle: " + title + "\nvisibility: public\n---\n" + body
}

func TestSyncLoadsOnlyChanges(t *testing.T) {
	db, source, syncer := newSyncer(t)
	source.set("a", file("A", "[[B]]"))
	source.set("dir/b", file("B", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "A", "dir/b": "B"}, titles(t, db))

	related, err := publicdb.New(db).GetRelatedEntries1(t.Context(), "a")
	require.NoError(t, err)
	require.Len(t, related, 1)
	assert.Equal(t, "dir/b", related[0].Path)

	source.set("a", file("A2", "リンクなし"))
	delete(source.files, "entries/dir/b.md")
	source.set("c", file("C", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, []string{"entries/a.md", "entries/c.md"}, source.read)
	assert.Equal(t, map[string]string{"a": "A2", "c": "C"}, titles(t, db))
	links, err := admindb.New(db).ListAllEntryLinks(t.Context())
	require.NoError(t, err)
	assert.Empty(t, links)

	source.read = nil
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Nil(t, source.read, "the same commit is not read again")
}

func TestSyncSwapsTitles(t *testing.T) {
	db, source, syncer := newSyncer(t)
	source.set("a", file("A", ""))
	source.set("b", file("B", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	source.set("a", file("B", ""))
	source.set("b", file("A", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "B", "b": "A"}, titles(t, db))
}

func TestSyncKeepsPreviousVersionOfBrokenFiles(t *testing.T) {
	db, source, syncer := newSyncer(t)
	source.set("a", file("A", ""))
	source.set("b", file("B", "[[A]]"))
	require.NoError(t, syncer.Sync(t.Context()))

	source.set("a", "壊れたファイル")
	source.set("b", file("C", ""))
	source.set("c", file("c", "タイトルが b と重複"))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "A", "b": "C"}, titles(t, db))

	// 重複の相手が変われば、c 自体は変わっていなくても取り込まれる
	source.set("b", file("A", "タイトルが a と重複"))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "A", "b": "C"}, titles(t, db))
	source.set("b", file("D", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "A", "b": "D", "c": "c"}, titles(t, db))
}

func TestStart(t *testing.T) {
	_, source, syncer := newSyncer(t)
	source.err = errors.New("GitHub is down")
	require.Error(t, syncer.Start(t.Context()), "there is nothing to show yet")

	source.err = nil
	source.set("a", file("A", ""))
	require.NoError(t, syncer.Start(t.Context()))
	source.err = errors.New("GitHub is down")
	require.NoError(t, syncer.Start(t.Context()), "the previous copy can be shown")
}

// 同じ記事なら、DB から表示しても SQLite から表示しても同じページになる
func TestPublicPagesMatchDatabase(t *testing.T) {
	handler, db := testutil.NewApp(t, nil)
	base := time.Date(2026, 1, 1, 0, 30, 0, 0, jst)
	for i, entry := range []testutil.Entry{
		{Path: "2026/01/01/003000", Title: "最初の記事", Body: "**本文** [[LINKED page]] [asin:B000000000:detail]", Public: true},
		{Path: "linked", Title: "Linked Page", Body: "[[最初の記事]]\r\n\r\n<b>html</b>", Public: true},
		{Path: "alone", Title: "単独", Body: "x", Public: true},
		{Path: "draft", Title: "下書き", Body: "[[最初の記事]]"},
	} {
		entry.UpdatedAt = base.Add(time.Duration(i) * time.Hour)
		if entry.Public {
			entry.PublishedAt = entry.UpdatedAt
		}
		testutil.InsertEntry(t, db, entry)
	}
	for _, query := range []string{
		"INSERT INTO entry_image (path, url) VALUES ('linked', 'https://example.com/a.png')",
		"INSERT INTO entry_link (src_path, dst_title) VALUES ('2026/01/01/003000', 'LINKED page'), ('linked', '最初の記事'), ('draft', '最初の記事')",
	} {
		_, err := db.Exec(query)
		require.NoError(t, err)
	}

	files, _, err := entryfile.Load(t.Context(), admindb.New(db))
	require.NoError(t, err)
	index, source, syncer := newSyncer(t)
	for name, content := range files {
		source.files[name] = string(content)
	}
	source.commit = 1
	require.NoError(t, syncer.Sync(t.Context()))
	for _, d := range []*sql.DB{db, index} {
		_, err := d.Exec("INSERT INTO amazon_cache (asin, title, link) VALUES ('B000000000', '商品', 'https://example.com/')")
		require.NoError(t, err)
	}
	indexed := gin.New()
	public.SetupPublicRoutes(indexed, publicdb.New(index), &internal.Config{
		LocalDev: true, SiteBaseUrl: "https://blog.example.com", SiteName: "test blog",
	})

	for _, target := range []string{
		"/", "/feed", "/search-index.json", "/entry/2026/01/01/003000", "/entry/linked", "/entry/LINKED", "/entry/alone", "/entry/draft",
	} {
		t.Run(target, func(t *testing.T) {
			want, got := httptest.NewRecorder(), httptest.NewRecorder()
			handler.ServeHTTP(want, httptest.NewRequest(http.MethodGet, target, nil))
			indexed.ServeHTTP(got, httptest.NewRequest(http.MethodGet, target, nil))
			assert.Equal(t, want.Code, got.Code)
			assert.Equal(t, want.Body.String(), got.Body.String())
			if target != "/entry/draft" {
				assert.Equal(t, http.StatusOK, got.Code)
				assert.False(t, strings.Contains(got.Body.String(), "下書き"))
			}
		})
	}
}

func TestAddAmazonProducts(t *testing.T) {
	db, _, _ := newSyncer(t)
	title, newTitle := "Title", "From the API"
	require.NoError(t, entryindex.AddAmazonProducts(t.Context(), db, []entryrepo.AmazonProduct{{ASIN: "B1", Title: &title, Link: "https://example.com/1"}}))
	_, err := db.Exec("UPDATE amazon_cache SET title = ?", newTitle)
	require.NoError(t, err)
	require.NoError(t, entryindex.AddAmazonProducts(t.Context(), db, []entryrepo.AmazonProduct{
		{ASIN: "B1", Title: &title, Link: "https://example.com/1"},
		{ASIN: "B2", Link: "https://example.com/2"},
	}))
	products, err := admindb.New(db).ListAmazonCache(t.Context())
	require.NoError(t, err)
	require.Len(t, products, 2)
	assert.Equal(t, newTitle, products[0].Title.String)
	assert.False(t, products[1].Title.Valid)
}
