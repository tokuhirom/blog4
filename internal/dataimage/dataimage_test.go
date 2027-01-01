package dataimage

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStrip(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"no data image", "a ![x](https://example.com/a.png)\n\n[x]: https://example.com/\n", "a ![x](https://example.com/a.png)\n\n[x]: https://example.com/\n"},
		{"reference definition", "a\n\n![x][img]\n\n[img]: data:image/webp;base64,UklGRg+/==\n\nb", "a\n\n![x][img]\n\n\nb"},
		{"reference definition at the end", "a\n[img]: data:image/png;base64,AAAA", "a\n"},
		{"inline image", "a ![x](data:image/png;base64,AAAA) b", "a ![x]() b"},
		{"img tag", `<img src="data:image/jpeg;base64,/9j/4A==" alt="x">`, `<img src="" alt="x">`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Strip(tt.body))
		})
	}
}
