package entryindex_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/public/publicdb"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo"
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
	source.set("a", file("A", "[B](/entry/dir/b)"))
	source.set("dir/b", file("B", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, map[string]string{"a": "A", "dir/b": "B"}, titles(t, db))

	related, err := publicdb.New(db).GetRelatedEntries(t.Context(), "a")
	require.NoError(t, err)
	require.Len(t, related, 1)
	assert.Equal(t, "dir/b", related[0].Path)

	source.set("a", file("A2", "リンクなし"))
	delete(source.files, "entries/dir/b.md")
	source.set("c", file("C", ""))
	require.NoError(t, syncer.Sync(t.Context()))
	assert.Equal(t, []string{"entries/a.md", "entries/c.md"}, source.read)
	assert.Equal(t, map[string]string{"a": "A2", "c": "C"}, titles(t, db))
	var links int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entry_reference").Scan(&links))
	assert.Zero(t, links)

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
	source.set("b", file("B", "[A](/entry/a)"))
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

func TestLoad(t *testing.T) {
	_, source, syncer := newSyncer(t)
	source.err = errors.New("GitHub is down")
	require.Error(t, syncer.Load(t.Context()), "there is nothing to show yet")

	source.err = nil
	source.set("a", file("A", ""))
	require.NoError(t, syncer.Load(t.Context()))
	source.err = errors.New("GitHub is down")
	require.NoError(t, syncer.Load(t.Context()), "the previous copy can be shown")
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
	queries := publicdb.New(db)
	product, err := queries.GetAsin(t.Context(), "B1")
	require.NoError(t, err)
	assert.Equal(t, newTitle, product.Title.String)
	product, err = queries.GetAsin(t.Context(), "B2")
	require.NoError(t, err)
	assert.False(t, product.Title.Valid)
}

func TestOpenAddsColumnsToFileOfPreviousVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entries.db")
	db, err := entryindex.Open(t.Context(), path)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO entry (path, title, body, visibility, format) VALUES ('a', 'A', 'x', 'public', 'mkdn');
		ALTER TABLE entry DROP COLUMN ai_written;
		ALTER TABLE draft DROP COLUMN ai_written`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	// 2 回目は、すでに列がある
	for range 2 {
		db, err = entryindex.Open(t.Context(), path)
		require.NoError(t, err)
		var aiWritten bool
		require.NoError(t, db.QueryRow("SELECT ai_written FROM entry WHERE path = 'a'").Scan(&aiWritten))
		assert.False(t, aiWritten)
		_, err = db.Exec("SELECT ai_written FROM draft")
		require.NoError(t, err)
		require.NoError(t, db.Close())
	}
}

func TestOpenRebuildsReferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entries.db")
	db, err := entryindex.Open(t.Context(), path)
	require.NoError(t, err)
	// リンク先をタイトルで持っていた前の版のファイル
	_, err = db.Exec(`INSERT INTO entry (path, title, body, visibility, format) VALUES
			('a', 'A', '[B](https://blog.64p.org/entry/b)', 'public', 'mkdn'), ('b', 'B', 'x', 'public', 'mkdn');
		INSERT INTO entry_reference (src_path, dst_path) VALUES ('b', 'stale');
		CREATE TABLE entry_link (src_path TEXT NOT NULL REFERENCES entry (path) ON DELETE CASCADE, dst_title TEXT NOT NULL);
		INSERT INTO entry_link (src_path, dst_title) VALUES ('a', 'B')`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	for range 2 {
		db, err = entryindex.Open(t.Context(), path)
		require.NoError(t, err)
		var references string
		require.NoError(t, db.QueryRow("SELECT group_concat(src_path || ' ' || dst_path) FROM entry_reference").Scan(&references))
		assert.Equal(t, "a b", references)
		_, err = db.Exec("SELECT 1 FROM entry_link")
		require.Error(t, err)
		require.NoError(t, db.Close())
	}
}
