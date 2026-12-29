package entryindex

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 索引を更新しない版が書き込んだ後でも、開き直せば正しくなる
func TestOpenRebuildsSearchIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entries.db")
	db, err := Open(t.Context(), path)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO entry (path, title, body, visibility, format) VALUES ('a', 'A', '本文', 'private', 'mkdn')")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	db, err = Open(t.Context(), path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var found string
	hits, args := SearchHits("本文")
	err = db.QueryRow("SELECT path FROM ("+hits+")", args...).Scan(&found)
	require.NoError(t, err)
	assert.Equal(t, "a", found)
}
