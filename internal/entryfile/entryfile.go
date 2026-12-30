// Package entryfile は記事 1 件を 1 ファイル (YAML フロントマター + 本文) として読み書きする。
package entryfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	// Dir は記事リポジトリの中で記事ファイルを置くディレクトリ
	Dir = "entries"
	ext = ".md"

	// englishSuffix は英語版の記事のパスの末尾。公開ページ用のクエリ (db/public/queries) と検索にも同じ文字列がある。
	englishSuffix = ".en"

	delimiter = "---\n"

	VisibilityPublic  = "public"
	VisibilityPrivate = "private"

	FormatMarkdown = "mkdn"
	FormatHTML     = "html"
)

// Entry は記事ファイルの内容。記事のパスはファイル名が表すので含まない。
type Entry struct {
	Title        string     `yaml:"title"`
	Visibility   string     `yaml:"visibility"`
	Format       string     `yaml:"format"`
	CreatedAt    *time.Time `yaml:"created_at,omitempty"`
	PublishedAt  *time.Time `yaml:"published_at,omitempty"`
	LastEditedAt *time.Time `yaml:"last_edited_at,omitempty"`
	// Image は一覧や OGP に使う画像の URL。自動生成した画像の URL は生成時刻で決まり、
	// 記事からは作り直せないので、記事と一緒に持つ。
	Image string `yaml:"image,omitempty"`
	// AIWritten は、本文を AI が書いた記事を表す。AI が訳した英語版も含む。
	AIWritten bool   `yaml:"ai_written,omitempty"`
	Body      string `yaml:"-"`
}

// PathEntry は記事と、そのパス
type PathEntry struct {
	Path string
	Entry
}

// Files は記事ファイルの内容。キーは記事リポジトリのルートから見たパス。
type Files map[string][]byte

// Equal は 2 つの記事が同じ内容かを返す。日時は時刻として比べる。
func (e Entry) Equal(other Entry) bool {
	return e.Title == other.Title &&
		e.Visibility == other.Visibility &&
		e.Format == other.Format &&
		e.Body == other.Body &&
		e.Image == other.Image &&
		e.AIWritten == other.AIWritten &&
		sameTime(e.CreatedAt, other.CreatedAt) &&
		sameTime(e.PublishedAt, other.PublishedAt) &&
		sameTime(e.LastEditedAt, other.LastEditedAt)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (e Entry) validate() error {
	if strings.TrimSpace(e.Title) == "" {
		return errors.New("title is required")
	}
	if e.Visibility != VisibilityPublic && e.Visibility != VisibilityPrivate {
		return fmt.Errorf("unknown visibility %q", e.Visibility)
	}
	if e.Format != FormatMarkdown && e.Format != FormatHTML {
		return fmt.Errorf("unknown format %q", e.Format)
	}
	return nil
}

// Marshal は記事をファイルの内容にする。本文は 1 バイトも変えない。
func Marshal(e Entry) ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(delimiter)
	header, err := yaml.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("failed to encode front matter: %w", err)
	}
	buf.Write(header)
	buf.WriteString(delimiter)
	buf.WriteString(e.Body)
	return buf.Bytes(), nil
}

// Unmarshal はファイルの内容を記事にする。
// visibility がなければ、書き忘れで公開されないように private とみなす。
func Unmarshal(data []byte) (Entry, error) {
	rest, ok := strings.CutPrefix(string(data), delimiter)
	if !ok {
		return Entry{}, errors.New("front matter is missing")
	}
	// 先頭に改行を足すと、フロントマターが空でも同じ条件で終わりを探せる
	header, body, ok := strings.Cut("\n"+rest, "\n"+delimiter)
	if !ok {
		return Entry{}, errors.New("front matter is not closed")
	}

	entry := Entry{Visibility: VisibilityPrivate, Format: FormatMarkdown}
	decoder := yaml.NewDecoder(strings.NewReader(header))
	decoder.KnownFields(true) // 項目名の書き間違いを黙って無視しない
	if err := decoder.Decode(&entry); err != nil && !errors.Is(err, io.EOF) {
		return Entry{}, fmt.Errorf("failed to decode front matter: %w", err)
	}
	entry.Body = body
	if err := entry.validate(); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

// FilePath は記事のパスを、記事リポジトリのルートから見たファイルのパス (区切りは /) にする
func FilePath(entryPath string) (string, error) {
	if entryPath == "" || entryPath == "." || path.IsAbs(entryPath) || path.Clean(entryPath) != entryPath ||
		entryPath == ".." || strings.HasPrefix(entryPath, "../") || strings.ContainsAny(entryPath, "\\\x00") {
		return "", fmt.Errorf("entry path %q cannot be used as a file name", entryPath)
	}
	return Dir + "/" + entryPath + ext, nil
}

// EntryPath は FilePath の逆。記事ファイルでなければ false を返す。
func EntryPath(filePath string) (string, bool) {
	name, ok := strings.CutPrefix(filePath, Dir+"/")
	if !ok {
		return "", false
	}
	name, ok = strings.CutSuffix(name, ext)
	return name, ok && name != ""
}

// EnglishPath は、記事の英語版を置くパスを返す。英語版も 1 件の記事として保存する。
func EnglishPath(entryPath string) string {
	return entryPath + englishSuffix
}

// OriginalPath は EnglishPath の逆。英語版のパスでなければ false を返す。
func OriginalPath(entryPath string) (string, bool) {
	original, ok := strings.CutSuffix(entryPath, englishSuffix)
	return original, ok && original != ""
}
