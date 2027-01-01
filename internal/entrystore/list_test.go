package entrystore

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (g *gitTest) search(query string) []string {
	g.t.Helper()
	list, err := g.ListEntries(g.t.Context(), query, 100, 0)
	require.NoError(g.t, err)
	titles := []string{}
	for _, e := range list {
		titles = append(titles, e.Title)
	}
	return titles
}

func TestSearchFindsSubstrings(t *testing.T) {
	g := newGitTest(t, map[string]string{
		"entries/a.md": file("題名", "private", "SQLite の全文検索を C++ で 100% 試す。É \"引用\" 末"),
		"entries/b.md": file("other", "private", "abc"),
	})
	for _, query := range []string{
		"検索", "全文検索", "題", "末", "sqlite", "é", "c++", "0%", `"引用"`, "題名 検索", "検索\u3000題名", "検索 検索",
	} {
		assert.Equal(t, []string{"題名"}, g.search(query), query)
	}
	for _, query := range []string{"索検", "題名 abc", "ac", "*", "ＳＱＬ"} {
		assert.Empty(t, g.search(query), query)
	}
}

// 索引は、記事と下書きのあらゆる変更に付いていく
func TestSearchFollowsChanges(t *testing.T) {
	g := newGitTest(t, map[string]string{fileName: file("題名", "private", "古い本文")})
	assert.Equal(t, []string{"題名"}, g.search("古い"))

	g.body("編集した本文", g.entry().Token)
	assert.Empty(t, g.search("古い"), "the draft hides the committed entry")
	assert.Equal(t, []string{"題名"}, g.search("編集"))
	g.tick(time.Minute)
	assert.Equal(t, []string{"題名"}, g.search("編集"), "committed")

	g.fake.Push(fileName, file("題名", "private", "外で変えた本文"))
	g.tick(0)
	assert.Empty(t, g.search("編集"))
	assert.Equal(t, []string{"題名"}, g.search("外で"))

	// 競合した下書きを捨てると、GitHub の版が見つかる
	token := g.entry().Token
	g.fake.Push(fileName, file("題名", "private", "もう一度"))
	g.body("ぶつかる", token)
	g.tick(time.Minute)
	require.Equal(t, SyncStateConflict, g.state())
	assert.Equal(t, []string{"題名"}, g.search("ぶつかる"))
	require.NoError(t, g.Resolve(t.Context(), entryPath, false))
	assert.Empty(t, g.search("ぶつかる"))
	assert.Equal(t, []string{"題名"}, g.search("もう一度"))

	require.NoError(t, g.DeleteEntry(t.Context(), entryPath))
	assert.Empty(t, g.search("もう一度"))
	g.tick(time.Minute)
	var docs int
	require.NoError(t, g.db.QueryRow("SELECT COUNT(*) FROM search_doc").Scan(&docs))
	assert.Zero(t, docs)
}

// リポジトリに直接書いた記事には last_edited_at がないことがある。ほかの日時を使って、新しい順に並べる。
func TestListEntriesWithoutLastEditedAt(t *testing.T) {
	entry := func(title, dates string) string {
		return "---\ntitle: " + title + "\nvisibility: private\n" + dates + "---\n\n本文\n"
	}
	g := newGitTest(t, map[string]string{
		"entries/a.md": entry("作成日時だけ", "created_at: 2027-01-01T12:12:00+09:00\n"),
		"entries/b.md": entry("公開日時だけ", "published_at: 2026-12-30T10:00:00+09:00\n"),
		"entries/c.md": entry("作成日時と公開日時", "created_at: 2026-12-01T10:00:00+09:00\npublished_at: 2026-12-31T10:00:00+09:00\n"),
		"entries/d.md": entry("編集日時が新しい", "created_at: 2026-01-01T10:00:00+09:00\npublished_at: 2026-01-01T10:00:00+09:00\nlast_edited_at: 2026-12-30T22:00:00+09:00\n"),
		"entries/e.md": entry("編集日時が古い", "last_edited_at: 2026-12-29T18:00:00+09:00\n"),
		"entries/z.md": entry("日時なし", ""),
	})
	want := []string{"作成日時だけ", "作成日時と公開日時", "編集日時が新しい", "公開日時だけ", "編集日時が古い", "日時なし"}
	assert.Equal(t, want, g.search(""))
	assert.Equal(t, want, g.search("本文"))
}
