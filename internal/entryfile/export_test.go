package entryfile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/testutil"
)

func TestExport(t *testing.T) {
	db := testutil.NewDB(t)
	queries := admindb.New(db)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "2026/01/02/030405", Title: "公開: 記事", Body: "本文\r\n---\n", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "draft", Title: "下書き", Body: ""})
	_, err := db.Exec("INSERT INTO entry_image (path, url) VALUES ('2026/01/02/030405', 'https://example.com/a.png')")
	require.NoError(t, err)
	dir := filepath.Join(t.TempDir(), "new")

	result, err := entryfile.Export(t.Context(), queries, dir, false)
	require.NoError(t, err)
	assert.Equal(t, entryfile.ExportResult{Public: 1, Private: 1}, result)

	data, err := os.ReadFile(filepath.Join(dir, "entries/2026/01/02/030405.md"))
	require.NoError(t, err)
	entry, err := entryfile.Unmarshal(data)
	require.NoError(t, err)
	assert.Equal(t, "公開: 記事", entry.Title)
	assert.Equal(t, "本文\r\n---\n", entry.Body)
	assert.Equal(t, entryfile.VisibilityPublic, entry.Visibility)
	assert.NotNil(t, entry.PublishedAt)
	assert.Equal(t, "https://example.com/a.png", entry.Image)
	assert.FileExists(t, filepath.Join(dir, ".gitattributes"))

	// 既存の記事があるときは、明示しない限り触らない
	_, err = db.Exec("DELETE FROM entry WHERE path = 'draft'")
	require.NoError(t, err)
	_, err = entryfile.Export(t.Context(), queries, dir, false)
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(dir, "entries/draft.md"))

	result, err = entryfile.Export(t.Context(), queries, dir, true)
	require.NoError(t, err)
	assert.Equal(t, entryfile.ExportResult{Public: 1}, result)
	assert.NoFileExists(t, filepath.Join(dir, "entries/draft.md"))
}

func TestExportKeepsExistingFilesWhenAnEntryCannotBeWritten(t *testing.T) {
	db := testutil.NewDB(t)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "../outside", Title: "x"})
	dir := t.TempDir()
	existing := filepath.Join(dir, "entries", "old.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(existing), 0o700))
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o600))

	_, err := entryfile.Export(t.Context(), admindb.New(db), dir, true)
	require.Error(t, err)
	assert.FileExists(t, existing)
}
