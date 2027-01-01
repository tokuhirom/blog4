// Package dataimage は本文に data: URL で埋め込んだ画像を扱う。
package dataimage

import "regexp"

var (
	// definitionPattern は [name]: data:image/... の行に一致する
	definitionPattern = regexp.MustCompile(`(?mi)^ {0,3}\[[^\[\]\n]+\]:[ \t]*<?data:image/[^\n]*(?:\n|\z)`)
	urlPattern        = regexp.MustCompile(`(?i)data:image/[a-z0-9.+-]+;base64,[a-z0-9+/=]+`)
)

// Strip は body から、埋め込んだ画像のデータを取り除く。本文を検索の索引や要約など、文字として使うときのためのもの。
func Strip(body string) string {
	body = definitionPattern.ReplaceAllString(body, "")
	return urlPattern.ReplaceAllString(body, "")
}
