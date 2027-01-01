package admin_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/admin"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/testutil"
)

// client sends requests to the app, as a logged-in admin when cookie is set.
type client struct {
	t       *testing.T
	handler http.Handler
	db      *testutil.DB
	cookie  *http.Cookie
}

func newClient(t *testing.T, configure func(*internal.Config)) *client {
	t.Helper()
	handler, db := testutil.NewApp(t, configure)
	return &client{t: t, handler: handler, db: db}
}

func newLoggedInClient(t *testing.T, configure func(*internal.Config)) *client {
	t.Helper()
	c := newClient(t, configure)
	res := c.login(testutil.AdminPassword)
	require.Equal(t, http.StatusOK, res.Code)
	c.cookie = sessionCookie(res)
	require.NotNil(t, c.cookie)
	return c
}

func (c *client) send(req *http.Request) *httptest.ResponseRecorder {
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, req)
	return w
}

func (c *client) get(target string) *httptest.ResponseRecorder {
	return c.send(httptest.NewRequest(http.MethodGet, target, nil))
}

func (c *client) sendJSON(method, target string, body any) *httptest.ResponseRecorder {
	c.t.Helper()
	b, err := json.Marshal(body)
	require.NoError(c.t, err)
	req := httptest.NewRequest(method, target, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	return c.send(req)
}

func (c *client) login(password string) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.sendJSON(http.MethodPost, "/admin/api/login",
		admin.APILoginRequest{Username: testutil.AdminUser, Password: password})
}

func sessionCookie(res *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range res.Result().Cookies() {
		if cookie.Name == "admin_session" {
			return cookie
		}
	}
	return nil
}

func entryURL(action, path string) string {
	return "/admin/api/entries/" + action + "?path=" + url.QueryEscape(path)
}

func decode(t *testing.T, res *httptest.ResponseRecorder) admin.APIResponse {
	t.Helper()
	var body admin.APIResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body), res.Body.String())
	return body
}

// stored returns the entry with its edits, committed or not.
func (c *client) stored(path string) entryfile.PathEntry {
	c.t.Helper()
	e, err := c.db.Store.FindEntry(c.t.Context(), path)
	require.NoError(c.t, err)
	return e
}

// token returns the version that a save of the entry must be based on.
func (c *client) token(path string) string {
	c.t.Helper()
	e, err := c.db.Store.GetEntry(c.t.Context(), path)
	require.NoError(c.t, err)
	return e.Token
}

func (c *client) count(query string, args ...any) int {
	c.t.Helper()
	var n int
	require.NoError(c.t, c.db.QueryRow(query, args...).Scan(&n))
	return n
}

var editDataRe = regexp.MustCompile(`(?s)<script[^>]*id="entry-edit-data"[^>]*>(.*?)</script>`)

type editPageData struct {
	Path       string `json:"path"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Visibility string `json:"visibility"`
	AIWritten  bool   `json:"ai_written"`
	UpdatedAt  string `json:"updated_at"`
}

// openEditPage returns the data that the edit page hands to its Preact app.
func (c *client) openEditPage(path string) editPageData {
	c.t.Helper()
	res := c.get("/admin/entries/edit?path=" + url.QueryEscape(path))
	require.Equal(c.t, http.StatusOK, res.Code)
	m := editDataRe.FindStringSubmatch(res.Body.String())
	require.NotNil(c.t, m, "edit page has no entry-edit-data")
	var data editPageData
	require.NoError(c.t, json.Unmarshal([]byte(m[1]), &data))
	return data
}

func TestAdminRequiresLogin(t *testing.T) {
	c := newClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "secret", Title: "Secret", Body: "secret body"})
	before := c.stored("secret")

	assertRejected := func(t *testing.T, method, target string) {
		t.Helper()
		res := c.sendJSON(method, target, map[string]string{
			"title": "x", "body": "x", "visibility": "public",
			"updated_at": c.token("secret"),
		})
		if strings.HasPrefix(target, "/admin/api/") {
			assert.Equal(t, http.StatusUnauthorized, res.Code)
		} else {
			assert.Equal(t, http.StatusFound, res.Code)
			assert.Equal(t, "/admin/login", res.Header().Get("Location"))
		}
		assert.NotContains(t, res.Body.String(), "secret body")
	}
	requests := []struct{ method, target string }{
		{http.MethodGet, "/admin/entries/search"},
		{http.MethodGet, "/admin/entries/edit?path=secret"},
		{http.MethodGet, "/admin/api/entries"},
		{http.MethodPost, "/admin/api/entries/create"},
		{http.MethodPut, entryURL("title", "secret")},
		{http.MethodPut, entryURL("body", "secret")},
		{http.MethodPut, entryURL("visibility", "secret")},
		{http.MethodDelete, entryURL("delete", "secret")},
		{http.MethodPost, entryURL("image/regenerate", "secret")},
		{http.MethodPost, "/admin/api/entries/preview"},
		{http.MethodPost, "/admin/api/entries/upload"},
		{http.MethodPost, "/admin/share-target"},
	}

	for _, r := range requests {
		t.Run("no session "+r.method+" "+r.target, func(t *testing.T) {
			assertRejected(t, r.method, r.target)
		})
	}

	_, err := c.db.Exec("INSERT INTO admin_session (session_id, username, expires_at_ms) VALUES ('expired', 'admin', ?)",
		time.Now().Add(-time.Minute).UnixMilli())
	require.NoError(t, err)
	for _, id := range []string{"unknown", "expired"} {
		t.Run(id+" session", func(t *testing.T) {
			c.cookie = &http.Cookie{Name: "admin_session", Value: id}
			assertRejected(t, http.MethodPut, entryURL("body", "secret"))
		})
	}

	assert.Equal(t, before, c.stored("secret"))
	assert.Equal(t, 1, c.count("SELECT COUNT(*) FROM entry"))
}

func TestLogin(t *testing.T) {
	c := newClient(t, nil)

	t.Run("wrong password", func(t *testing.T) {
		res := c.login("wrong")
		assert.Equal(t, http.StatusUnauthorized, res.Code)
		assert.Nil(t, sessionCookie(res))
		assert.Equal(t, 0, c.count("SELECT COUNT(*) FROM admin_session"))
	})

	t.Run("correct password", func(t *testing.T) {
		res := c.login(testutil.AdminPassword)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Equal(t, "/admin/entries/search", decode(t, res).Redirect)

		cookie := sessionCookie(res)
		require.NotNil(t, cookie)
		assert.True(t, cookie.HttpOnly)
		assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)

		c.cookie = cookie
		page := c.get("/admin/entries/search")
		assert.Equal(t, http.StatusOK, page.Code)
		assert.Contains(t, page.Header().Get("Cache-Control"), "no-store")
	})
}

func TestLoginPage(t *testing.T) {
	c := newClient(t, nil)
	assert.Equal(t, http.StatusOK, c.get("/admin/login").Code)

	c.cookie = &http.Cookie{Name: "admin_session", Value: "unknown"}
	assert.Equal(t, http.StatusOK, c.get("/admin/login").Code)

	c = newLoggedInClient(t, nil)
	res := c.get("/admin/login")
	assert.Equal(t, http.StatusFound, res.Code)
	assert.Equal(t, "/admin/entries/search", res.Header().Get("Location"))
}

func TestSessionCookieIsSecureOutsideLocalDev(t *testing.T) {
	c := newClient(t, func(cfg *internal.Config) { cfg.LocalDev = false })
	cookie := sessionCookie(c.login(testutil.AdminPassword))
	require.NotNil(t, cookie)
	assert.True(t, cookie.Secure)
}

// The edit page saves the title and the body one after the other, passing on the updated_at
// it got last. This walks through that from opening the page.
func TestSaveTitleAndBody(t *testing.T) {
	c := newLoggedInClient(t, nil)
	const path = "2024/01/02/030405"
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: path, Title: "Old title", Body: "old </script> body"})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "other", Title: "Other", Body: "other body"})
	other := c.stored("other")

	page := c.openEditPage(path)
	assert.Equal(t, path, page.Path)
	assert.Equal(t, "Old title", page.Title)
	assert.Equal(t, "old </script> body", page.Body)
	assert.Equal(t, "private", page.Visibility)

	res := c.sendJSON(http.MethodPut, entryURL("title", path),
		admin.APIUpdateTitleRequest{Title: "新しいタイトル", UpdatedAt: page.UpdatedAt})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	saved := decode(t, res)
	assert.True(t, saved.OK)
	assert.NotEqual(t, page.UpdatedAt, saved.UpdatedAt)

	const body = "本文 🍣\n\n[[Other]]"
	res = c.sendJSON(http.MethodPut, entryURL("body", path),
		admin.APIUpdateBodyRequest{Body: body, UpdatedAt: saved.UpdatedAt})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	got := c.stored(path)
	assert.Equal(t, "新しいタイトル", got.Title)
	assert.Equal(t, body, got.Body)
	assert.Equal(t, "private", got.Visibility)
	assert.Equal(t, other, c.stored("other"), "another entry must not change")
}

func TestSaveIsRejectedWithoutChangingTheEntry(t *testing.T) {
	c := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "entry", Title: "Title", Body: "body"})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "taken", Title: "Taken title", Body: "body"})
	stale := c.token("entry")
	res := c.sendJSON(http.MethodPut, entryURL("body", "entry"), admin.APIUpdateBodyRequest{Body: "edited elsewhere", UpdatedAt: stale})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	current := decode(t, res).UpdatedAt
	before := c.stored("entry")

	tests := []struct {
		name   string
		action string
		body   any
		status int
	}{
		{"title edited elsewhere", "title", admin.APIUpdateTitleRequest{Title: "new", UpdatedAt: stale}, http.StatusConflict},
		{"body edited elsewhere", "body", admin.APIUpdateBodyRequest{Body: "new", UpdatedAt: stale}, http.StatusConflict},
		{"published after an edit elsewhere", "visibility", admin.APIUpdateVisibilityRequest{Visibility: "public", UpdatedAt: stale}, http.StatusConflict},
		{"empty title", "title", admin.APIUpdateTitleRequest{UpdatedAt: current}, http.StatusBadRequest},
		{"empty body", "body", admin.APIUpdateBodyRequest{UpdatedAt: current}, http.StatusBadRequest},
		{"title without updated_at", "title", admin.APIUpdateTitleRequest{Title: "new"}, http.StatusBadRequest},
		{"body without updated_at", "body", admin.APIUpdateBodyRequest{Body: "new"}, http.StatusBadRequest},
		{"title of another entry", "title", admin.APIUpdateTitleRequest{Title: "Taken title", UpdatedAt: current}, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := c.sendJSON(http.MethodPut, entryURL(tt.action, "entry"), tt.body)
			assert.Equal(t, tt.status, res.Code)
			got := decode(t, res)
			assert.False(t, got.OK)
			assert.NotEmpty(t, got.Error)
			assert.Equal(t, before, c.stored("entry"))
		})
	}
}

func TestUpdateVisibility(t *testing.T) {
	c := newLoggedInClient(t, nil)
	setAt := func(path, visibility, token string) *httptest.ResponseRecorder {
		return c.sendJSON(http.MethodPut, entryURL("visibility", path),
			admin.APIUpdateVisibilityRequest{Visibility: visibility, UpdatedAt: token})
	}
	set := func(path, visibility string) *httptest.ResponseRecorder {
		return setAt(path, visibility, c.token(path))
	}

	t.Run("first publication sets published_at", func(t *testing.T) {
		testutil.InsertEntry(t, c.db, testutil.Entry{Path: "draft", Title: "Draft", Body: "draft body"})
		require.Equal(t, http.StatusNotFound, c.get("/entry/draft").Code)

		res := set("draft", "public")
		require.Equal(t, http.StatusOK, res.Code)

		got := c.stored("draft")
		assert.Equal(t, "public", got.Visibility)
		assert.NotNil(t, got.PublishedAt)
		page := c.get("/entry/draft")
		assert.Equal(t, http.StatusOK, page.Code)
		assert.Contains(t, page.Body.String(), "draft body")

		// The entry can be edited further without reloading the edit page.
		res = c.sendJSON(http.MethodPut, entryURL("body", "draft"),
			admin.APIUpdateBodyRequest{Body: "fixed typo", UpdatedAt: decode(t, res).UpdatedAt})
		assert.Equal(t, http.StatusOK, res.Code)
		assert.Equal(t, "fixed typo", c.stored("draft").Body)
	})

	t.Run("publishing again keeps published_at", func(t *testing.T) {
		publishedAt := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		testutil.InsertEntry(t, c.db, testutil.Entry{Path: "old", Title: "Old", Body: "x", Public: true, PublishedAt: publishedAt})

		require.Equal(t, http.StatusOK, set("old", "private").Code)
		assert.Equal(t, "private", c.stored("old").Visibility)
		assert.Equal(t, http.StatusNotFound, c.get("/entry/old").Code)

		require.Equal(t, http.StatusOK, set("old", "public").Code)
		got := c.stored("old")
		assert.Equal(t, "public", got.Visibility)
		assert.True(t, publishedAt.Equal(*got.PublishedAt), "published_at changed to %v", got.PublishedAt)
	})

	t.Run("invalid requests", func(t *testing.T) {
		testutil.InsertEntry(t, c.db, testutil.Entry{Path: "kept", Title: "Kept", Body: "x"})
		assert.Equal(t, http.StatusNotFound, setAt("missing", "public", c.token("kept")).Code)
		assert.Equal(t, http.StatusBadRequest, set("kept", "").Code)
		assert.GreaterOrEqual(t, set("kept", "unlisted").Code, 400)
		assert.Equal(t, "private", c.stored("kept").Visibility)
	})
}

func TestDeleteEntry(t *testing.T) {
	c := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "gone", Title: "Gone", Body: "[Kept](/entry/kept)", Image: "https://example.com/a.png"})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "kept", Title: "Kept", Body: "[Gone](/entry/gone)"})

	res := c.sendJSON(http.MethodDelete, entryURL("delete", "gone"), nil)
	require.Equal(t, http.StatusOK, res.Code)
	assert.Equal(t, "/admin/entries/search", decode(t, res).Redirect)

	assert.Equal(t, 0, c.count("SELECT COUNT(*) FROM entry WHERE path = 'gone'"))
	assert.Equal(t, 0, c.count("SELECT COUNT(*) FROM entry_reference WHERE src_path = 'gone'"))
	assert.Equal(t, 0, c.count("SELECT COUNT(*) FROM entry_image"))
	assert.Empty(t, c.db.Repo.File("entries/gone.md"))
	assert.Equal(t, 1, c.count("SELECT COUNT(*) FROM entry WHERE path = 'kept'"))

	assert.Equal(t, http.StatusNotFound, c.sendJSON(http.MethodDelete, entryURL("delete", "gone"), nil).Code)
}

func TestCreateEntry(t *testing.T) {
	c := newLoggedInClient(t, nil)

	assert.Equal(t, http.StatusBadRequest,
		c.sendJSON(http.MethodPost, "/admin/api/entries/create", admin.APICreateEntryRequest{}).Code)
	assert.Equal(t, 0, c.count("SELECT COUNT(*) FROM draft"))

	res := c.sendJSON(http.MethodPost, "/admin/api/entries/create", admin.APICreateEntryRequest{Title: "新しい記事"})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	redirect, err := url.Parse(decode(t, res).Redirect)
	require.NoError(t, err)
	assert.Equal(t, "/admin/entries/edit", redirect.Path)
	path := redirect.Query().Get("path")
	page := c.openEditPage(path)
	assert.Equal(t, "新しい記事", page.Title)
	assert.Empty(t, page.Body)
	assert.Equal(t, "private", c.stored(path).Visibility)
}

func TestShareTarget(t *testing.T) {
	c := newLoggedInClient(t, nil)
	form := url.Values{"title": {"Shared page"}, "text": {"some text"}, "url": {"https://example.com/a"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/share-target", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res := c.send(req)
	require.Equal(t, http.StatusSeeOther, res.Code)
	redirect, err := url.Parse(res.Header().Get("Location"))
	require.NoError(t, err)
	got := c.stored(redirect.Query().Get("path"))
	assert.True(t, strings.HasPrefix(got.Title, "Shared page - "), got.Title)
	assert.Contains(t, got.Body, "some text")
	assert.Contains(t, got.Body, "[Source](https://example.com/a)")
	assert.Equal(t, "private", got.Visibility)
}

func (c *client) listEntries(params string) admin.APIEntryList {
	c.t.Helper()
	res := c.get("/admin/api/entries" + params)
	require.Equal(c.t, http.StatusOK, res.Code)
	var list admin.APIEntryList
	require.NoError(c.t, json.Unmarshal(res.Body.Bytes(), &list))
	return list
}

func titles(list admin.APIEntryList) []string {
	var titles []string
	for _, e := range list.Entries {
		titles = append(titles, e.Title)
	}
	return titles
}

func TestListEntries(t *testing.T) {
	c := newLoggedInClient(t, nil)
	now := time.Now().Truncate(time.Second)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "older", Title: "Older", Body: "b", Image: "https://example.com/a.png", Public: true, UpdatedAt: now.Add(-2 * time.Hour)})
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "newer", Title: "Newer", Body: "# Head\n[Link](/entry/older) text </script>", UpdatedAt: now.Add(-time.Hour)})

	want := admin.APIEntryList{Entries: []admin.APIEntryCard{
		{Path: "newer", Title: "Newer", BodyPreview: "Head Link text </script>", Visibility: "private"},
		{Path: "older", Title: "Older", BodyPreview: "b", Visibility: "public", ImageURL: "https://example.com/a.png"},
	}}
	assert.Equal(t, want, c.listEntries(""))

	// The page embeds the same list, so that it can be shown without waiting for the API.
	m := regexp.MustCompile(`(?s)<script id="entry-list-data"[^>]*>(.*?)</script>`).
		FindStringSubmatch(c.get("/admin/entries/search").Body.String())
	require.NotNil(t, m)
	var embedded admin.APIEntryList
	require.NoError(t, json.Unmarshal([]byte(m[1]), &embedded))
	assert.Equal(t, want, embedded)
}

func TestListEntriesPages(t *testing.T) {
	c := newLoggedInClient(t, nil)
	now := time.Now().Truncate(time.Second)
	for i := range 61 {
		title := fmt.Sprintf("entry %02d", i)
		testutil.InsertEntry(t, c.db, testutil.Entry{Path: strconv.Itoa(i), Title: title, Body: "b", UpdatedAt: now.Add(-time.Duration(i) * time.Minute)})
	}

	first := c.listEntries("")
	assert.Len(t, first.Entries, 60)
	assert.Equal(t, "entry 00", first.Entries[0].Title)
	assert.True(t, first.HasMore)

	second := c.listEntries("?offset=60")
	assert.Equal(t, []string{"entry 60"}, titles(second))
	assert.False(t, second.HasMore)

	assert.JSONEq(t, `{"entries": [], "has_more": false}`, c.get("/admin/api/entries?offset=100").Body.String())
	assert.Equal(t, http.StatusBadRequest, c.get("/admin/api/entries?offset=-1").Code)
}

func TestSearchEntries(t *testing.T) {
	c := newLoggedInClient(t, nil)
	now := time.Now().Truncate(time.Second)
	for i, e := range []testutil.Entry{
		{Path: "a", Title: "Diary", Body: "about docker and 日本語"},
		{Path: "b", Title: "Docker", Body: "setup"},
		{Path: "c", Title: "Other", Body: "nothing"},
		{Path: "d", Title: "Memo", Body: "DOCKER"},
	} {
		e.UpdatedAt = now.Add(-time.Duration(i) * time.Minute)
		testutil.InsertEntry(t, c.db, e)
	}

	for query, want := range map[string][]string{
		"docker":       {"Docker", "Diary", "Memo"}, // the title counts more, then newest first
		"Docker 日本語":   {"Diary"},
		"docker　setup": {"Docker"},
		"100%":         nil,
		" ":            {"Diary", "Docker", "Other", "Memo"},
	} {
		assert.Equal(t, want, titles(c.listEntries("?q="+url.QueryEscape(query))), query)
	}
}

func TestEntryListIsCompressed(t *testing.T) {
	c := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "a", Title: "Compressed title", Body: "text"})

	for _, target := range []string{"/admin/api/entries", "/admin/entries/search"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		res := c.send(req)
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, "gzip", res.Header().Get("Content-Encoding"))
		zr, err := gzip.NewReader(res.Body)
		require.NoError(t, err)
		body, err := io.ReadAll(zr)
		require.NoError(t, err)
		assert.Contains(t, string(body), "Compressed title")
	}
}

func TestPreviewMarkdown(t *testing.T) {
	c := newLoggedInClient(t, nil)
	res := c.sendJSON(http.MethodPost, "/admin/api/entries/preview",
		admin.APIPreviewMarkdownRequest{Body: "**bold**"})
	require.Equal(t, http.StatusOK, res.Code)
	var got admin.APIPreviewMarkdownResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &got))
	assert.Contains(t, got.HTML, "<strong>bold</strong>")
}

func TestUploadImage(t *testing.T) {
	type object struct{ path, contentType, body string }
	uploaded := make(chan object, 10)
	s3 := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		uploaded <- object{r.URL.Path, r.Header.Get("Content-Type"), string(body)}
	}))
	defer s3.Close()
	c := newLoggedInClient(t, func(cfg *internal.Config) {
		cfg.S3Endpoint = strings.TrimPrefix(s3.URL, "http://")
	})

	upload := func(filename, contentType, content string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`},
			"Content-Type":        {contentType},
		})
		require.NoError(t, err)
		_, err = part.Write([]byte(content))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		req := httptest.NewRequest(http.MethodPost, "/admin/api/entries/upload", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		return c.send(req)
	}

	assert.Equal(t, http.StatusBadRequest, upload("a.html", "text/html", "<script>").Code)
	assert.Empty(t, uploaded)

	res := upload("a.png", "image/png", "png data")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var got map[string]string
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &got))
	assert.Regexp(t, `^https://attachments\.example\.com/attachments/\d{4}/\d\d/\d\d/\d+-[a-z0-9]{6}\.png$`, got["url"])

	require.Len(t, uploaded, 1)
	obj := <-uploaded
	assert.Equal(t, strings.TrimPrefix(got["url"], "https://attachments.example.com"), strings.TrimPrefix(obj.path, "/attachments"))
	assert.Equal(t, "image/png", obj.contentType)
	assert.Contains(t, obj.body, "png data")
}

func TestUpdateAIWritten(t *testing.T) {
	c := newLoggedInClient(t, nil)
	testutil.InsertEntry(t, c.db, testutil.Entry{Path: "entry", Title: "Entry", Body: "x"})
	set := func(body any) int {
		return c.sendJSON(http.MethodPut, entryURL("ai_written", "entry"), body).Code
	}
	mark := true
	require.Equal(t, http.StatusOK, set(admin.APIUpdateAIWrittenRequest{AIWritten: &mark, UpdatedAt: c.token("entry")}))
	assert.True(t, c.stored("entry").AIWritten)
	assert.True(t, c.openEditPage("entry").AIWritten)

	// A request without the value must not clear the mark
	assert.Equal(t, http.StatusBadRequest, set(admin.APIUpdateAIWrittenRequest{UpdatedAt: c.token("entry")}))
	assert.True(t, c.stored("entry").AIWritten)
}
