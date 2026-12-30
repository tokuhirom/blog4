package entrystore

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo/memrepo"
)

const (
	entryPath = "2026/12/29/120000"
	fileName  = "entries/" + entryPath + ".md"
)

type gitTest struct {
	*Git
	t         *testing.T
	fake      *memrepo.Repo
	clock     time.Time
	published []string
}

func file(title, visibility, body string) string {
	return "---\ntitle: " + title + "\nvisibility: " + visibility + "\nformat: mkdn\ncreated_at: 2026-12-29T12:00:00+09:00\n---\n" + body
}

func newGitTest(t *testing.T, files map[string]string) *gitTest {
	t.Helper()
	db, err := entryindex.Open(t.Context(), filepath.Join(t.TempDir(), "entries.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	location := time.FixedZone("Asia/Tokyo", 9*60*60)
	fake := memrepo.New(files)
	g := &gitTest{
		Git:   NewGit(db, entryindex.NewSyncer(db, fake, location), fake, location),
		t:     t,
		fake:  fake,
		clock: time.Date(2026, 12, 29, 12, 30, 0, 0, location),
	}
	g.now = func() time.Time { return g.clock }
	g.OnPublish = func(_ context.Context, path string) { g.published = append(g.published, path) }
	require.NoError(t, g.syncer.Load(t.Context()))
	return g
}

// tick は時間を進め、その時点で Run がする処理をする
func (g *gitTest) tick(d time.Duration) {
	g.t.Helper()
	g.clock = g.clock.Add(d)
	require.NoError(g.t, g.syncer.Sync(g.t.Context()))
	g.commitDue(g.t.Context())
	g.finishPublications(g.t.Context())
}

func (g *gitTest) entry() Entry {
	g.t.Helper()
	e, err := g.GetEntry(g.t.Context(), entryPath)
	require.NoError(g.t, err)
	return e
}

func (g *gitTest) body(body, token string) string {
	g.t.Helper()
	token, err := g.UpdateBody(g.t.Context(), entryPath, body, token)
	require.NoError(g.t, err)
	return token
}

func (g *gitTest) state() SyncState {
	g.t.Helper()
	status, err := g.SyncStatus(g.t.Context(), entryPath)
	require.NoError(g.t, err)
	return status.State
}

// remote はリポジトリにあるファイルを読む
func (g *gitTest) remote() entryfile.Entry {
	g.t.Helper()
	e, err := entryfile.Unmarshal([]byte(g.fake.File(fileName)))
	require.NoError(g.t, err)
	return e
}

// publicBody は読者に見える本文を返す
func (g *gitTest) publicBody() string {
	g.t.Helper()
	var body string
	err := g.db.QueryRow("SELECT body FROM entry WHERE path = ? AND visibility = 'public'", entryPath).Scan(&body)
	if !errors.Is(err, sql.ErrNoRows) {
		require.NoError(g.t, err)
	}
	return body
}

func TestGitCommitsWhenEditingStops(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "public", "old")})
	token := g.body("new", g.entry().Token)
	assert.Equal(t, "new", g.entry().Body)
	assert.Equal(t, SyncStatePending, g.state())

	g.tick(50 * time.Second)
	token = g.body("newer", token)
	g.tick(50 * time.Second)
	assert.Empty(t, g.fake.Messages(), "still editing")
	assert.Equal(t, "old", g.publicBody())

	g.tick(10 * time.Second)
	assert.Equal(t, []string{"更新: 題名"}, g.fake.Messages())
	assert.Equal(t, "newer", g.remote().Body)
	assert.Equal(t, "newer", g.publicBody(), "readers see it without waiting for the next sync")
	assert.Equal(t, SyncStateSynced, g.state())

	// 開いたままの画面から続けて編集できる
	g.body("newest", token)
	g.tick(time.Minute)
	assert.Equal(t, "newest", g.remote().Body)
	assert.Len(t, g.fake.Messages(), 2)
}

func TestGitCommitsWhileEditingContinues(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	token := g.entry().Token
	for i := range 11 {
		token = g.body(string(rune('a'+i)), token)
		g.tick(30 * time.Second)
	}
	assert.Len(t, g.fake.Messages(), 1)
}

func TestGitCommitNow(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	g.body("new", g.entry().Token)
	require.NoError(t, g.CommitNow(t.Context(), entryPath))
	g.tick(0)
	assert.Equal(t, "new", g.remote().Body)
}

func TestGitDoesNotCommitUndoneEdits(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	token := g.body("new", g.entry().Token)
	g.body("old", token)
	g.tick(time.Minute)
	assert.Empty(t, g.fake.Messages())
	assert.Equal(t, SyncStateSynced, g.state())
}

func TestGitTokens(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old"), "entries/b.md": file("Other", "private", "x")})
	first := g.entry().Token
	second := g.body("new", first)

	_, err := g.UpdateBody(t.Context(), entryPath, "from another tab", first)
	require.ErrorIs(t, err, ErrConflict)
	assert.Equal(t, second, g.body("new", first), "a repeated save succeeds")
	_, err = g.UpdateBody(t.Context(), entryPath, "x", "")
	require.ErrorIs(t, err, ErrInvalidToken)
	_, err = g.UpdateBody(t.Context(), "missing", "x", first)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = g.UpdateVisibility(t.Context(), entryPath, "public", first)
	require.ErrorIs(t, err, ErrConflict)

	var rejected *RejectedError
	_, err = g.UpdateTitle(t.Context(), entryPath, "other", second)
	require.ErrorAs(t, err, &rejected)
	_, err = g.UpdateVisibility(t.Context(), entryPath, "unlisted", second)
	require.ErrorAs(t, err, &rejected)
	assert.Equal(t, "new", g.entry().Body)
}

func TestGitCreatePublishDelete(t *testing.T) {
	g := newGitTest(t, nil)
	require.NoError(t, g.CreateEntry(t.Context(), entryPath, "新しい記事", ""))
	require.Error(t, g.CreateEntry(t.Context(), entryPath, "same path", ""))
	var rejected *RejectedError
	require.ErrorAs(t, g.CreateEntry(t.Context(), "other", "新しい記事", ""), &rejected)
	token := g.body("body", g.entry().Token)
	list, err := g.ListEntries(t.Context(), "", 10, 0)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "body", list[0].Body)

	token, err = g.UpdateVisibility(t.Context(), entryPath, "public", token)
	require.NoError(t, err)
	assert.Equal(t, "body", g.publicBody(), "publishing does not wait")
	assert.True(t, g.clock.Equal(*g.remote().PublishedAt))
	g.tick(0)
	g.tick(time.Minute)
	assert.Equal(t, []string{entryPath}, g.published)

	// 画像が決まっても、開いたままの画面の Token は使える
	err = g.SetEntryImage(t.Context(), entryPath, "https://example.com/a.png")
	require.NoError(t, err)
	g.tick(0)
	assert.Equal(t, "https://example.com/a.png", g.remote().Image)
	token = g.body("edited", token)

	token, err = g.UpdateVisibility(t.Context(), entryPath, "private", token)
	require.NoError(t, err)
	assert.Empty(t, g.publicBody())
	_, err = g.UpdateVisibility(t.Context(), entryPath, "public", token)
	require.NoError(t, err)
	assert.Equal(t, 12, g.remote().PublishedAt.Hour(), "published_at is kept")
	assert.Equal(t, 30, g.remote().PublishedAt.Minute())

	require.NoError(t, g.DeleteEntry(t.Context(), entryPath))
	assert.Empty(t, g.fake.File(fileName))
	assert.Empty(t, g.publicBody())
	require.ErrorIs(t, g.DeleteEntry(t.Context(), entryPath), ErrNotFound)
}

func TestGitPublishFromRepository(t *testing.T) {
	g := newGitTest(t, map[string]string{"entries/old.md": file("Old", "public", "x")})
	g.tick(time.Minute)
	assert.Empty(t, g.published, "entries of the first load were published before")

	g.fake.Push(fileName, file("AI", "public", "written by AI"))
	g.tick(time.Minute)
	assert.Equal(t, []string{entryPath}, g.published)
	assert.NotNil(t, g.remote().PublishedAt)
	assert.Equal(t, "written by AI", g.remote().Body)

	g.fake.Push(fileName, file("AI", "public", "fixed"))
	g.tick(time.Minute)
	assert.Len(t, g.published, 1, "an edit is not a publication")
}

func TestGitConflict(t *testing.T) {
	setup := func(t *testing.T, remote string) *gitTest {
		g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
		token := g.body("mine", g.entry().Token)
		g.fake.Push(fileName, remote)
		g.clock = g.clock.Add(time.Minute)
		g.commitDue(t.Context()) // 取り込む前に書き込もうとして、GitHub に断られる
		assert.Equal(t, SyncStateConflict, g.state())
		assert.Equal(t, remote, g.fake.File(fileName))

		g.body("mine 2", token) // 競合していても書き続けられる
		g.tick(10 * time.Minute)
		assert.Equal(t, SyncStateConflict, g.state())
		assert.Equal(t, "mine 2", g.entry().Body)
		problems, err := g.Problems(t.Context())
		require.NoError(t, err)
		assert.NotEmpty(t, problems)
		return g
	}

	t.Run("keep the draft", func(t *testing.T) {
		g := setup(t, file("題名", "private", "theirs"))
		status, err := g.SyncStatus(t.Context(), entryPath)
		require.NoError(t, err)
		assert.Equal(t, &RemoteFile{Title: "題名", Body: "theirs"}, status.Remote)
		require.NoError(t, g.Resolve(t.Context(), entryPath, true))
		g.tick(0)
		assert.Equal(t, "mine 2", g.remote().Body)
		assert.Equal(t, SyncStateSynced, g.state())
		require.ErrorIs(t, g.Resolve(t.Context(), entryPath, true), ErrConflict)
	})
	t.Run("keep the remote", func(t *testing.T) {
		g := setup(t, file("題名", "private", "theirs"))
		require.NoError(t, g.Resolve(t.Context(), entryPath, false))
		assert.Equal(t, "theirs", g.entry().Body)
		g.body("continued", g.entry().Token)
		g.tick(time.Minute)
		assert.Equal(t, "continued", g.remote().Body)
	})
	t.Run("deleted on GitHub", func(t *testing.T) {
		g := setup(t, "")
		require.NoError(t, g.Resolve(t.Context(), entryPath, true))
		g.tick(0)
		assert.Equal(t, "mine 2", g.remote().Body)
	})
	t.Run("broken on GitHub", func(t *testing.T) {
		g := setup(t, "broken")
		require.NoError(t, g.Resolve(t.Context(), entryPath, true))
		g.tick(0)
		assert.Equal(t, "mine 2", g.remote().Body)
	})
}

func TestGitDoesNotOverwriteFileThatWasAlreadyBroken(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	g.fake.Push(fileName, "broken")
	g.tick(time.Minute)
	g.body("mine", g.entry().Token)
	g.tick(time.Minute)
	assert.Equal(t, "broken", g.fake.File(fileName))
	assert.Equal(t, SyncStateConflict, g.state())
}

func TestGitKeepsEditOfOldVersion(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	opened := g.entry().Token
	g.fake.Push(fileName, file("題名", "private", "theirs"))
	g.tick(time.Minute)

	g.body("mine", opened)
	g.tick(time.Minute)
	assert.Equal(t, SyncStateConflict, g.state())
	assert.Equal(t, "theirs", g.remote().Body)
}

func TestGitRetries(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "public", "old")})
	g.fake.Fail = func() error { return errors.New("GitHub is down") }
	g.body("new", g.entry().Token)
	g.tick(time.Minute)
	assert.Equal(t, SyncStateRetrying, g.state())
	assert.Equal(t, "old", g.publicBody())
	assert.Equal(t, "new", g.entry().Body)

	g.fake.Fail = nil
	g.tick(time.Minute)
	assert.Equal(t, SyncStateSynced, g.state())
	assert.Equal(t, "new", g.publicBody())
}

func TestGitRecognizesItsOwnCommitAfterLostResponse(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	g.fake.Lose = true
	token := g.body("new", g.entry().Token)
	g.tick(time.Minute)
	assert.Equal(t, SyncStateRetrying, g.state())
	g.fake.Lose = false
	g.body("newer", token)
	g.tick(time.Minute)
	assert.Equal(t, SyncStateSynced, g.state())
	assert.Equal(t, "newer", g.remote().Body)
}

func TestGitKeepsEditsMadeDuringCommit(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	token := g.body("new", g.entry().Token)
	g.fake.Fail = func() error {
		g.fake.Fail = nil
		g.body("during", token)
		return nil
	}
	g.tick(time.Minute)
	assert.Equal(t, "new", g.remote().Body)
	assert.Equal(t, "during", g.entry().Body)
	assert.Equal(t, SyncStatePending, g.state())
	g.tick(time.Minute)
	assert.Equal(t, "during", g.remote().Body)
}

func TestGitTitleTakenOnGitHub(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	token, err := g.UpdateTitle(t.Context(), entryPath, "Taken", g.entry().Token)
	require.NoError(t, err)
	g.fake.Push("entries/b.md", file("taken", "private", "x"))
	g.tick(time.Minute)
	assert.Equal(t, SyncStateRejected, g.state())

	_, err = g.UpdateTitle(t.Context(), entryPath, "Free", token)
	require.NoError(t, err)
	g.tick(time.Minute)
	assert.Equal(t, "Free", g.remote().Title)
}

func TestGitDeleteWhileGitHubIsDown(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "old")})
	g.fake.Fail = func() error { return errors.New("GitHub is down") }
	require.NoError(t, g.DeleteEntry(t.Context(), entryPath))
	_, err := g.GetEntry(t.Context(), entryPath)
	require.ErrorIs(t, err, ErrNotFound)
	list, err := g.ListEntries(t.Context(), "", 10, 0)
	require.NoError(t, err)
	assert.Empty(t, list)

	g.fake.Fail = nil
	g.tick(time.Minute)
	assert.Empty(t, g.fake.File(fileName))
}

func TestGitSessions(t *testing.T) {
	g := newGitTest(t, nil)
	require.NoError(t, g.CreateSession(t.Context(), "s", "admin", g.clock.Add(time.Hour)))
	username, err := g.SessionUser(t.Context(), "s")
	require.NoError(t, err)
	assert.Equal(t, "admin", username)
	g.clock = g.clock.Add(time.Hour)
	_, err = g.SessionUser(t.Context(), "s")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestGitWarnsAboutTokenExpiry(t *testing.T) {
	g := newGitTest(t, nil)
	expiry := g.clock.Add(30 * 24 * time.Hour)
	g.fake.Expiry = &expiry
	problems, err := g.Problems(t.Context())
	require.NoError(t, err)
	assert.Empty(t, problems)
	g.clock = g.clock.Add(20 * 24 * time.Hour)
	problems, err = g.Problems(t.Context())
	require.NoError(t, err)
	assert.Len(t, problems, 1)
}

func TestAIWrittenSurvivesEditing(t *testing.T) {
	marked := "---\ntitle: A\nvisibility: private\nformat: mkdn\nai_written: true\n---\nbody"
	g := newGitTest(t, map[string]string{fileName: marked})
	entry, err := g.GetEntry(t.Context(), entryPath)
	require.NoError(t, err)
	assert.True(t, entry.AIWritten)

	token, err := g.UpdateBody(t.Context(), entryPath, "edited", entry.Token)
	require.NoError(t, err)
	g.tick(idleDelay)
	got, err := g.FindEntry(t.Context(), entryPath)
	require.NoError(t, err)
	assert.Equal(t, "edited", got.Body)
	assert.True(t, got.AIWritten)
	editedAt := got.LastEditedAt

	g.tick(time.Hour)
	_, err = g.UpdateAIWritten(t.Context(), entryPath, false, token)
	require.NoError(t, err)
	g.tick(idleDelay)
	got, err = g.FindEntry(t.Context(), entryPath)
	require.NoError(t, err)
	assert.False(t, got.AIWritten)
	assert.True(t, editedAt.Equal(*got.LastEditedAt))
}
