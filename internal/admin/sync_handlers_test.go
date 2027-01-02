package admin_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/admin"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/testutil"
)

// Edits stay in a draft until they are committed to the entry repository.
func TestEditsReachRepository(t *testing.T) {
	const name = "entries/entry.md"
	c := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "entry", Title: "Title", Body: "old"})

	page := c.openEditPage("entry")
	res := c.sendJSON(http.MethodPut, entryURL("body", "entry"), admin.APIUpdateBodyRequest{Body: "new", UpdatedAt: page.UpdatedAt})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	saved := decode(t, res)
	assert.Equal(t, http.StatusConflict,
		c.sendJSON(http.MethodPut, entryURL("body", "entry"), admin.APIUpdateBodyRequest{Body: "x", UpdatedAt: page.UpdatedAt}).Code)

	var status entrystore.SyncStatus
	require.NoError(t, json.Unmarshal(c.get(entryURL("sync", "entry")).Body.Bytes(), &status))
	assert.Equal(t, entrystore.SyncStatePending, status.State)
	assert.Equal(t, http.StatusNotFound, c.get("/entry/entry").Code)

	res = c.sendJSON(http.MethodPut, entryURL("visibility", "entry"), admin.APIUpdateVisibilityRequest{Visibility: "public", UpdatedAt: saved.UpdatedAt})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	assert.Contains(t, c.db.Repo.File(name), "new")
	assert.Contains(t, c.get("/entry/entry").Body.String(), "new")

	assert.Equal(t, http.StatusOK, c.sendJSON(http.MethodPost, entryURL("sync", "entry"), nil).Code)
	assert.Equal(t, http.StatusConflict, c.sendJSON(http.MethodPost, entryURL("resolve", "entry"), admin.APIResolveConflictRequest{Keep: "draft"}).Code)
	assert.Equal(t, http.StatusBadRequest, c.sendJSON(http.MethodPost, entryURL("resolve", "entry"), admin.APIResolveConflictRequest{}).Code)
	assert.JSONEq(t, "[]", c.get("/admin/api/sync-problems").Body.String())
	assert.Contains(t, c.get("/admin/api/entries").Body.String(), `"body_preview":"new"`)

	assert.Equal(t, http.StatusOK, c.sendJSON(http.MethodDelete, entryURL("delete", "entry"), nil).Code)
	assert.Empty(t, c.db.Repo.File(name))
}

func TestSyncStatusLinksToFileOnGitHub(t *testing.T) {
	fileURL := func(c *client, path string) string {
		t.Helper()
		res := c.get(entryURL("sync", path))
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var status admin.APISyncStatusResponse
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &status))
		return status.FileURL
	}

	c := newLoggedInClient(t, func(cfg *internal.Config) {
		cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch = "owner/entries", "main"
	})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "2027/01/02/140000", Title: "Title", Body: "old"})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "C# メモ", Title: "C#", Body: "x"})
	assert.Equal(t, "https://github.com/owner/entries/blob/main/entries/2027/01/02/140000.md", fileURL(c, "2027/01/02/140000"))
	assert.Equal(t, "https://github.com/owner/entries/blob/main/entries/C%23%20%E3%83%A1%E3%83%A2.md", fileURL(c, "C# メモ"))

	// A new entry has no file until its first commit.
	require.NoError(t, c.db.Store.CreateEntry(t.Context(), "new", "New", ""))
	assert.Empty(t, fileURL(c, "new"))
	_, err := c.db.Store.UpdateVisibility(t.Context(), "new", "public", c.token("new"))
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/owner/entries/blob/main/entries/new.md", fileURL(c, "new"))

	local := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, local.db, testutil.Entry{Path: "entry", Title: "Title", Body: "old"})
	assert.Empty(t, fileURL(local, "entry"))
}
