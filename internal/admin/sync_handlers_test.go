package admin_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	res := c.sendJSON(http.MethodPut, entryURL("body", "entry"), admin.APIUpdateBodyRequest{Body: "new", UpdatedAt: page["updated_at"]})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	saved := decode(t, res)
	assert.Equal(t, http.StatusConflict,
		c.sendJSON(http.MethodPut, entryURL("body", "entry"), admin.APIUpdateBodyRequest{Body: "x", UpdatedAt: page["updated_at"]}).Code)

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
