// Package entrylink は本文から、ほかの記事へのリンクを取り出す。関連記事の表示に使う。
package entrylink

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/tokuhirom/blog4/internal/entryfile"
)

// entryURLPattern は記事の URL に一致する。ホスト名のない URL は、Markdown か HTML のリンク先だけを見る。
var entryURLPattern = regexp.MustCompile(`(?:https?://blog\.64p\.org|\]\(|href=["'])/(?:en/)?entry/([^\s?#"'<>()\[\]]+)`)

// Extract は、path の記事の本文 body にあるリンク先の記事のパスを、出現順に返す。
// 英語版へのリンクは元の記事へのリンクとみなす。重複と、自分自身へのリンクは除く。
func Extract(path, body string) []string {
	seen := map[string]struct{}{normalize(path): {}}
	var links []string
	for _, match := range entryURLPattern.FindAllStringSubmatch(body, -1) {
		link, err := url.PathUnescape(match[1])
		if err != nil {
			continue
		}
		if original, ok := entryfile.OriginalPath(link); ok {
			link = original
		}
		key := normalize(link)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		links = append(links, link)
	}
	return links
}

// normalize は、大文字小文字の違いと英語版かどうかを無視して比べるためのキーを返す
func normalize(path string) string {
	if original, ok := entryfile.OriginalPath(path); ok {
		path = original
	}
	return strings.ToLower(path)
}
