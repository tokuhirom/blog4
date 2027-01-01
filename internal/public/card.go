package public

import (
	"regexp"
	"strings"

	"github.com/tokuhirom/blog4/internal/dataimage"
)

var (
	cardCodeBlock = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```[ \t]*$")
	cardHTML      = regexp.MustCompile(`(?s)<svg\b.*?</svg>|<!--.*?-->|</?[a-zA-Z][^<>]*>`)
	cardImageTag  = regexp.MustCompile(`!\[[^\[\]]*]\([^()]*\)`)
	cardAsin      = regexp.MustCompile(`\[asin:[^\[\]]*]`)
	cardLineMark  = regexp.MustCompile(`(?m)^[ \t]*(?:#{1,6}[ \t]+|>[ \t]?|[-*+][ \t]+|\d+\.[ \t]+)`)
	cardTable     = regexp.MustCompile(`(?m)^[ \t]*\|.*$`)
	cardInline    = strings.NewReplacer("**", "", "`", "")
)

// cardImage は一覧のカードに出す画像を返す。自動生成した OG 画像は、
// カードのタイトルと同じ文字が並ぶだけなので出さない。
func cardImage(imageURL string) string {
	if strings.Contains(imageURL, "/og-images/") {
		return ""
	}
	return imageURL
}

// cardPreview は一覧のカードに出す本文の書き出しを、Markdown の記号を除いて返す。
func cardPreview(body string) string {
	body = dataimage.Strip(body)
	for _, re := range []*regexp.Regexp{cardCodeBlock, cardHTML, cardImageTag, cardAsin, cardTable, cardLineMark} {
		body = re.ReplaceAllString(body, "")
	}
	// 先に空白をまとめてから切り詰める
	body = strings.Join(strings.Fields(cardInline.Replace(body)), " ")
	return strings.TrimSpace(summarizeEntry(body, 140))
}
