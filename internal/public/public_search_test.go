package public

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSearchTemplate(t *testing.T) {
	b, err := os.ReadFile("../../public/templates/search.html")
	assert.NoError(t, err)
	tmpl := string(b)

	// 検索フォームの要素は残す。JS が動かなくても検索できる。
	assert.Contains(t, tmpl, `<form class="search-form" action="/search" method="GET">`)
	assert.Contains(t, tmpl, `name="q"`)
	// 入力中の検索 (search.js) が差し替え先とスクリプトを必要とする。
	assert.Contains(t, tmpl, `id="search-results"`)
	assert.Contains(t, tmpl, `/static/search.js`)
}
