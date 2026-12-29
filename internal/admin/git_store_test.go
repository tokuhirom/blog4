package admin_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/admin"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/testutil"
	"github.com/tokuhirom/blog4/internal/testutil/fakerepo"
)

// The whole admin API works on the entry repository, without MySQL.
func TestAdminOnEntryRepository(t *testing.T) {
	const name = "entries/entry.md"
	fake := fakerepo.New(map[string]string{name: "---\ntitle: Title\n---\nold"})
	db, err := entryindex.Open(t.Context(), filepath.Join(t.TempDir(), "entries.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	syncer := entryindex.NewSyncer(db, fake, time.UTC)
	store := entrystore.NewGit(db, syncer, fake, time.UTC)
	require.NoError(t, syncer.Load(t.Context()))
	testutil.ChdirToRepoRoot(t)
	handler, err := router.BuildRouter(internal.Config{LocalDev: true, AdminUser: testutil.AdminUser, AdminPassword: testutil.AdminPassword}, store, db, nil)
	require.NoError(t, err)

	c := &client{t: t, handler: handler}
	assert.Equal(t, http.StatusUnauthorized, c.get(entryURL("sync", "entry")).Code)
	login := c.login(testutil.AdminPassword)
	require.Equal(t, http.StatusOK, login.Code)
	c.cookie = sessionCookie(login)

	page := c.openEditPage("entry")
	assert.Equal(t, "true", page["syncs"])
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
	assert.Contains(t, fake.File(name), "new")
	assert.Contains(t, c.get("/entry/entry").Body.String(), "new")

	assert.Equal(t, http.StatusOK, c.sendJSON(http.MethodPost, entryURL("sync", "entry"), nil).Code)
	assert.Equal(t, http.StatusConflict, c.sendJSON(http.MethodPost, entryURL("resolve", "entry"), admin.APIResolveConflictRequest{Keep: "draft"}).Code)
	assert.Equal(t, http.StatusBadRequest, c.sendJSON(http.MethodPost, entryURL("resolve", "entry"), admin.APIResolveConflictRequest{}).Code)
	assert.JSONEq(t, "[]", c.get("/admin/api/sync-problems").Body.String())
	assert.Contains(t, c.get("/admin/api/entries").Body.String(), `"body":"new"`)

	assert.Equal(t, http.StatusNotFound, c.sendJSON(http.MethodPost, "/admin/api/push-entries", map[string]bool{"dry_run": false}).Code)

	assert.Equal(t, http.StatusOK, c.sendJSON(http.MethodDelete, entryURL("delete", "entry"), nil).Code)
	assert.Empty(t, fake.File(name))
}
