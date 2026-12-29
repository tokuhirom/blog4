package entryrepo

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal/entryfile"
)

// fakeGitHub は使っている Git Data API だけを、メモリ上で再現する
type fakeGitHub struct {
	t          *testing.T
	public     bool
	rejectPush bool
	corrupt    bool
	like       string // blob の ID の方式を決めるコミットの ID

	trees     map[string]map[string]string // tree の ID → パス → 内容
	commits   map[string]string            // コミットの ID → tree の ID
	head      string
	treePosts int
	blobGets  int
}

func newFakeGitHub(t *testing.T, files map[string]string) (*fakeGitHub, *Client) {
	t.Helper()
	fake := &fakeGitHub{
		t:       t,
		trees:   map[string]map[string]string{"tree0": files},
		commits: map[string]string{"commit0": "tree0"},
		head:    "commit0",
	}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := NewClient("owner/entries", "main", "secret-token")
	client.baseURL = server.URL
	return fake, client
}

func (f *fakeGitHub) files() map[string]string { return f.trees[f.commits[f.head]] }

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	assert.Equal(f.t, "Bearer secret-token", r.Header.Get("Authorization"))
	path, ok := strings.CutPrefix(r.URL.Path, "/repos/owner/entries")
	assert.True(f.t, ok, r.URL.Path)
	reply := func(v any) { assert.NoError(f.t, json.NewEncoder(w).Encode(v)) }

	switch {
	case r.Method == http.MethodGet && path == "":
		reply(map[string]any{"private": !f.public})
	case r.Method == http.MethodGet && path == "/git/ref/heads/main":
		reply(map[string]any{"object": object{SHA: f.head}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/commits/"):
		reply(map[string]any{"tree": object{SHA: f.commits[strings.TrimPrefix(path, "/git/commits/")]}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/trees/"):
		entries := []treeEntry{{Path: "entries", Type: "tree"}}
		for name, content := range f.trees[strings.TrimPrefix(path, "/git/trees/")] {
			entries = append(entries, treeEntry{Path: name, Type: "blob", SHA: blobSHA([]byte(content), f.like)})
		}
		reply(map[string]any{"tree": entries})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/blobs/"):
		f.blobGets++
		for _, content := range f.files() {
			if blobSHA([]byte(content), f.like) == strings.TrimPrefix(path, "/git/blobs/") {
				_, _ = w.Write([]byte(content))
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodGet && path == "/tarball/"+f.head:
		gz := gzip.NewWriter(w)
		archive := tar.NewWriter(gz)
		for name, content := range f.files() {
			assert.NoError(f.t, archive.WriteHeader(&tar.Header{
				Name: "owner-entries-abc/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(content)),
			}))
			_, err := archive.Write([]byte(content))
			assert.NoError(f.t, err)
		}
		assert.NoError(f.t, archive.Close())
		assert.NoError(f.t, gz.Close())
	case r.Method == http.MethodPost && path == "/git/trees":
		f.treePosts++
		var req struct {
			BaseTree string `json:"base_tree"`
			Tree     []struct {
				Path    string  `json:"path"`
				Content *string `json:"content"`
			} `json:"tree"`
		}
		assert.NoError(f.t, json.NewDecoder(r.Body).Decode(&req))
		assert.LessOrEqual(f.t, len(req.Tree), treeBatchSize)
		tree := maps.Clone(f.trees[req.BaseTree])
		for _, change := range req.Tree {
			switch {
			case change.Content == nil:
				delete(tree, change.Path)
			case f.corrupt:
				tree[change.Path] = "corrupt"
			default:
				tree[change.Path] = *change.Content
			}
		}
		sha := fmt.Sprintf("tree%d", len(f.trees))
		f.trees[sha] = tree
		reply(object{SHA: sha})
	case r.Method == http.MethodPost && path == "/git/commits":
		var req struct {
			Tree    string   `json:"tree"`
			Parents []string `json:"parents"`
		}
		assert.NoError(f.t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(f.t, []string{f.head}, req.Parents)
		sha := fmt.Sprintf("commit%d", len(f.commits))
		f.commits[sha] = req.Tree
		reply(object{SHA: sha})
	case r.Method == http.MethodPatch && path == "/git/refs/heads/main":
		var req struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}
		assert.NoError(f.t, json.NewDecoder(r.Body).Decode(&req))
		assert.False(f.t, req.Force)
		if f.rejectPush {
			w.WriteHeader(http.StatusUnprocessableEntity)
			reply(map[string]string{"message": "Update is not a fast forward"})
			return
		}
		f.head = req.SHA
		reply(map[string]any{})
	default:
		f.t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestReplaceEntries(t *testing.T) {
	fake, client := newFakeGitHub(t, map[string]string{
		"README.md":       "readme",
		"entries/same.md": "same",
		"entries/old.md":  "old",
		"entries/gone.md": "gone",
	})
	files := entryfile.Files{
		"entries/same.md":  []byte("same"),
		"entries/old.md":   []byte("new"),
		"entries/a/new.md": []byte("追加\r\n"),
		"entries/empty.md": {},
	}

	result, err := client.ReplaceEntries(t.Context(), files, true)
	require.NoError(t, err)
	assert.Equal(t, Result{Commit: "commit0", Written: 3, Deleted: 1}, result)
	assert.Equal(t, "commit0", fake.head, "dry run must not commit")

	result, err = client.ReplaceEntries(t.Context(), files, false)
	require.NoError(t, err)
	assert.Equal(t, Result{Commit: "commit1", Written: 3, Deleted: 1}, result)
	assert.Equal(t, map[string]string{
		"README.md":        "readme",
		"entries/same.md":  "same",
		"entries/old.md":   "new",
		"entries/a/new.md": "追加\r\n",
		"entries/empty.md": "",
	}, fake.files())

	result, err = client.ReplaceEntries(t.Context(), files, false)
	require.NoError(t, err)
	assert.Equal(t, Result{Commit: "commit1"}, result, "nothing changed, so there is no new commit")
}

func TestReplaceEntriesSplitsLargeChanges(t *testing.T) {
	fake, client := newFakeGitHub(t, map[string]string{})
	files := entryfile.Files{}
	for i := range treeBatchSize*2 + 1 {
		files[fmt.Sprintf("entries/%d.md", i)] = []byte("x")
	}
	_, err := client.ReplaceEntries(t.Context(), files, false)
	require.NoError(t, err)
	assert.Equal(t, 3, fake.treePosts)
	assert.Len(t, fake.files(), len(files))
}

func TestReplaceEntriesRefuses(t *testing.T) {
	files := entryfile.Files{"entries/a.md": []byte("a")}
	for name, tt := range map[string]struct {
		setup func(*fakeGitHub)
		files entryfile.Files
		want  string
	}{
		"public repository":   {setup: func(f *fakeGitHub) { f.public = true }, files: files, want: "not private"},
		"no entries":          {files: entryfile.Files{}, want: "no entries"},
		"invalid UTF-8":       {files: entryfile.Files{"entries/a.md": {0xff}}, want: "UTF-8"},
		"concurrent push":     {setup: func(f *fakeGitHub) { f.rejectPush = true }, files: files, want: "fast forward"},
		"content was changed": {setup: func(f *fakeGitHub) { f.corrupt = true }, files: files, want: "do not match"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, client := newFakeGitHub(t, map[string]string{"entries/keep.md": "keep"})
			if tt.setup != nil {
				tt.setup(fake)
			}
			_, err := client.ReplaceEntries(t.Context(), tt.files, false)
			require.ErrorContains(t, err, tt.want)
			assert.Equal(t, "commit0", fake.head)
		})
	}
}

func TestBlobSHAMatchesGit(t *testing.T) {
	// printf 'hello\n' | git hash-object --stdin (git init --object-format=sha1 / sha256 の中で)
	assert.Equal(t, "ce013625030ba8dba906f756967f9e9ca394464a", blobSHA([]byte("hello\n"), strings.Repeat("0", 40)))
	assert.Equal(t, "2cf8d83d9ee29543b34a87727421fdecb7e3f3a183d337639025de576db9ebb4", blobSHA([]byte("hello\n"), strings.Repeat("0", 64)))
}

func TestSHA256Repository(t *testing.T) {
	fake, client := newFakeGitHub(t, map[string]string{"entries/same.md": "same", "entries/old.md": "old"})
	head := strings.Repeat("0", 64)
	fake.like, fake.head = head, head
	fake.commits[head] = "tree0"
	files := entryfile.Files{"entries/same.md": []byte("same"), "entries/old.md": []byte("new")}

	result, err := client.ReplaceEntries(t.Context(), files, false)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Written)
	blobs, err := client.ListEntries(t.Context(), result.Commit)
	require.NoError(t, err)
	got, err := client.ReadEntries(t.Context(), result.Commit, blobs)
	require.NoError(t, err)
	assert.Equal(t, files, got)
}

func TestReadEntries(t *testing.T) {
	for name, tt := range map[string]struct{ count, blobGets int }{
		"few files one by one":  {count: 3, blobGets: 3},
		"many files at once":    {count: maxBlobRequests + 1, blobGets: 0},
		"no files, no requests": {},
	} {
		t.Run(name, func(t *testing.T) {
			stored := map[string]string{"README.md": "readme"}
			want := entryfile.Files{}
			for i := range tt.count {
				content := fmt.Sprintf("本文 %d\r\n", i)
				stored[fmt.Sprintf("entries/a/%d.md", i)] = content
				want[fmt.Sprintf("entries/a/%d.md", i)] = []byte(content)
			}
			fake, client := newFakeGitHub(t, stored)
			commit, err := client.HeadCommit(t.Context())
			require.NoError(t, err)
			blobs, err := client.ListEntries(t.Context(), commit)
			require.NoError(t, err)
			files, err := client.ReadEntries(t.Context(), commit, blobs)
			require.NoError(t, err)
			assert.Equal(t, want, files)
			assert.Equal(t, tt.blobGets, fake.blobGets)
		})
	}
}
