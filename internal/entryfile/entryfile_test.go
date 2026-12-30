package entryfile

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarshalWritesReadableFrontMatter(t *testing.T) {
	createdAt := time.Date(2026, 12, 29, 12, 23, 0, 0, time.FixedZone("Asia/Tokyo", 9*60*60))
	data, err := Marshal(Entry{
		Title: "記事のタイトル", Visibility: VisibilityPrivate, Format: FormatMarkdown,
		CreatedAt: &createdAt, Body: "本文\n",
	})
	require.NoError(t, err)
	assert.Equal(t, "---\ntitle: 記事のタイトル\nvisibility: private\nformat: mkdn\n"+
		"created_at: 2026-12-29T12:23:00+09:00\n---\n本文\n", string(data))
}

func TestAIWritten(t *testing.T) {
	entry, err := Unmarshal([]byte("---\ntitle: x\nai_written: true\n---\nbody"))
	require.NoError(t, err)
	assert.True(t, entry.AIWritten)
	data, err := Marshal(entry)
	require.NoError(t, err)
	assert.Equal(t, "---\ntitle: x\nvisibility: private\nformat: mkdn\nai_written: true\n---\nbody", string(data))

	other := entry
	other.AIWritten = false
	assert.False(t, entry.Equal(other))
}

func TestRoundTrip(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("Asia/Tokyo", 9*60*60))
	titles := []string{"普通", "a: b # c", "--- x", "'quoted\" ", " 前後の空白 ", "yes", "2026-01-01", "[[link]]", "改行\n---\nあり", "絵文字😀", "タブ\t"}
	bodies := []string{"", "\n", "本文", "---\ntitle: x\n---\n", "\r\nCRLF\r\n", "\n\n先頭の空行", "末尾の空白  \n\n"}
	for _, title := range titles {
		for _, body := range bodies {
			want := Entry{Title: title, Visibility: VisibilityPublic, Format: FormatHTML, PublishedAt: &at, AIWritten: true, Body: body}
			data, err := Marshal(want)
			require.NoError(t, err)
			got, err := Unmarshal(data)
			require.NoError(t, err, "%q", data)
			assert.True(t, want.Equal(got), "want %#v, got %#v", want, got)
		}
	}
}

func TestUnmarshalDefaultsToPrivate(t *testing.T) {
	entry, err := Unmarshal([]byte("---\ntitle: x\n---\nbody"))
	require.NoError(t, err)
	assert.Equal(t, Entry{Title: "x", Visibility: VisibilityPrivate, Format: FormatMarkdown, Body: "body"}, entry)
}

func TestUnmarshalRejectsBrokenFiles(t *testing.T) {
	for name, data := range map[string]string{
		"no front matter":    "本文だけ",
		"not closed":         "---\ntitle: x\n",
		"empty front matter": "---\n---\nbody",
		"no title":           "---\nvisibility: public\n---\n",
		"unknown visibility": "---\ntitle: x\nvisibility: open\n---\n",
		"unknown format":     "---\ntitle: x\nformat: rst\n---\n",
		"misspelled key":     "---\ntitle: x\nvisiblity: public\n---\n",
		"invalid yaml":       "---\ntitle: [\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Unmarshal([]byte(data))
			assert.Error(t, err)
		})
	}
}

func TestFilePath(t *testing.T) {
	for _, entryPath := range []string{"getting-started", "2026/12/29/122300", "a.md", "..a"} {
		filePath, err := FilePath(entryPath)
		require.NoError(t, err)
		assert.Equal(t, "entries/"+entryPath+".md", filePath)
		got, ok := EntryPath(filePath)
		assert.True(t, ok)
		assert.Equal(t, entryPath, got)
	}
	for _, entryPath := range []string{"", ".", "..", "/etc/passwd", "../x", "a/../../x", "a//b", "a/", `a\b`} {
		_, err := FilePath(entryPath)
		assert.Error(t, err, entryPath)
	}
	for _, filePath := range []string{"README.md", "entries/image.png", "entries/.md"} {
		_, ok := EntryPath(filePath)
		assert.False(t, ok, filePath)
	}
}
