package entrylink

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExtract(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{"no entry links", "[text](http://example.com) [asin:B00:detail] [[Title]] [top](/) [x](/search?q=a)", nil},
		{"absolute and relative", "[a](https://blog.64p.org/entry/2026/01/02/030405) と [b](/entry/b)", []string{"2026/01/02/030405", "b"}},
		{"old http URL", "[a](http://blog.64p.org/entry/20120703/1341348832)", []string{"20120703/1341348832"}},
		{"bare URL", "see https://blog.64p.org/entry/a\n<https://blog.64p.org/entry/b>", []string{"a", "b"}},
		{"HTML", `<a href="/entry/a">a</a> <a href='https://blog.64p.org/entry/b'>b</a>`, []string{"a", "b"}},
		{"English version", "[a](https://blog.64p.org/en/entry/a) [b](/entry/b.en)", []string{"a", "b"}},
		{"query, fragment and title", `[a](/entry/a?x=1) [b](/entry/b#top) [c](/entry/c "title")`, []string{"a", "b", "c"}},
		{"escaped", "[a](/entry/%E8%A8%98%E4%BA%8B) [b](/entry/%zz)", []string{"記事"}},
		{"duplicates", "[a](/entry/a) [A](https://blog.64p.org/entry/A) [a](/en/entry/a)", []string{"a"}},
		{"self", "[me](/entry/Self) [en](/en/entry/self)", nil},
		{"other sites", "[a](https://example.com/entry/a) https://example.com/entry/b POST /entry/create", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Extract("self", tt.body))
			assert.Equal(t, tt.want, Extract("self.en", tt.body))
		})
	}
}
