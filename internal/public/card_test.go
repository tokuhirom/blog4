package public

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCardImage(t *testing.T) {
	assert.Empty(t, cardImage("https://blog-attachments.64p.org/og-images/2027/01/01/022241.114.png"))
	assert.Equal(t, "https://example.com/photo.png", cardImage("https://example.com/photo.png"))
}

func TestCardPreview(t *testing.T) {
	body := "## 見出し\n\n**太字** と `code` と [リンク](https://example.com/)。\n\n" +
		"![図](https://example.com/a.png)\n\n```go\nfmt.Println(1)\n```\n\n" +
		"- 項目 1 < 2\n\n| a | b |\n|---|---|\n\n<svg viewBox=\"0 0 1 1\"><text>x</text></svg>\n[asin:B000000000:detail]\n"
	assert.Equal(t, "見出し 太字 と code と リンク。 項目 1 < 2", cardPreview(body))
}
