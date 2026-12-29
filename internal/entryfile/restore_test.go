package entryfile_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/testutil"
)

func TestRestore(t *testing.T) {
	db := testutil.NewDB(t)
	testutil.InsertEntry(t, db, testutil.Entry{Path: "same", Title: "Same", Body: "same"})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "a", Title: "A", Body: "a", Public: true})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "b", Title: "B", Body: "b"})
	testutil.InsertEntry(t, db, testutil.Entry{Path: "gone", Title: "Gone", Body: "gone"})
	_, err := db.Exec("INSERT INTO entry_image (path, url) VALUES ('gone', 'https://example.com/gone.png')")
	require.NoError(t, err)
	load := func() entryfile.Files {
		files, _, err := entryfile.Load(t.Context(), admindb.New(db))
		require.NoError(t, err)
		return files
	}
	before := load()

	want := entryfile.Files{
		"entries/same.md": before["entries/same.md"],
		// タイトルの入れ替え
		"entries/a.md":                 []byte("---\ntitle: B\nvisibility: private\nformat: mkdn\ncreated_at: 2026-12-29T12:00:00.5+09:00\nimage: https://example.com/a.png\n---\n新しい本文\r\n"),
		"entries/b.md":                 []byte("---\ntitle: A\nvisibility: public\nformat: html\npublished_at: 2026-12-29T12:00:00+09:00\n---\n"),
		"entries/2026/12/29/120000.md": []byte("---\ntitle: New\n---\nnew"),
	}
	result, err := entryfile.Restore(t.Context(), db, want, true)
	require.NoError(t, err)
	assert.Equal(t, entryfile.RestoreResult{Written: 3, Deleted: 1}, result)
	assert.Equal(t, before, load(), "a dry run must not change anything")

	_, err = entryfile.Restore(t.Context(), db, entryfile.Files{"entries/a.md": []byte("broken")}, false)
	require.Error(t, err)
	_, err = entryfile.Restore(t.Context(), db, entryfile.Files{}, false)
	require.Error(t, err)
	assert.Equal(t, before, load())

	result, err = entryfile.Restore(t.Context(), db, want, false)
	require.NoError(t, err)
	assert.Equal(t, entryfile.RestoreResult{Written: 3, Deleted: 1}, result)
	got := load()
	assert.Len(t, got, 4)
	entry, err := entryfile.Unmarshal(got["entries/a.md"])
	require.NoError(t, err)
	assert.Equal(t, "B", entry.Title)
	assert.Equal(t, "新しい本文\r\n", entry.Body)
	assert.Equal(t, "https://example.com/a.png", entry.Image)

	result, err = entryfile.Restore(t.Context(), db, want, false)
	require.NoError(t, err)
	assert.Zero(t, result)
}
