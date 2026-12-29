// Package entrylink は本文の [[リンク]] を取り出す。関連記事の表示に使う。
package entrylink

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxTitleLength より長いものは、閉じ忘れなどでリンクになった文章とみなす
const maxTitleLength = 300

var wikiLinkPattern = regexp.MustCompile(`\[\[(.+?)]]`)

// Extract は本文中の [[リンク]] のリンク先タイトルを出現順に返す。
// 大文字小文字だけが違うものは重複とみなし、自分自身へのリンクは除く。
func Extract(title, body string) []string {
	seen := map[string]struct{}{strings.ToLower(title): {}}
	var links []string
	for _, match := range wikiLinkPattern.FindAllStringSubmatch(body, -1) {
		link := strings.TrimSpace(match[1])
		if link == "" || utf8.RuneCountInString(link) > maxTitleLength {
			continue
		}
		key := strings.ToLower(link)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		links = append(links, link)
	}
	return links
}
