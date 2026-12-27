package entrylink

import (
	"reflect"
	"strings"
	"testing"
)

func TestExtract(t *testing.T) {
	tests := []struct {
		name  string
		title string
		body  string
		want  []string
	}{
		{"no links", "A", "plain [text](http://example.com) [asin:B00:detail]", nil},
		{"multiple links in order", "A", "[[Foo]] and [[日本語 タイトル]]\n[[Bar]]", []string{"Foo", "日本語 タイトル", "Bar"}},
		{"case-insensitive duplicates", "A", "[[Go]] [[GO]] [[go]]", []string{"Go"}},
		{"self link is excluded", "My Page", "[[my page]] [[Other]]", []string{"Other"}},
		{"surrounding spaces are trimmed", "A", "[[ Foo ]] [[  ]]", []string{"Foo"}},
		{"unclosed or multi-line brackets", "A", "[[Foo\nBar]] [[Baz", nil},
		{"longer than the title column", "A", "[[" + strings.Repeat("あ", 301) + "]] [[" + strings.Repeat("い", 300) + "]]", []string{strings.Repeat("い", 300)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Extract(tt.title, tt.body); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Extract() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSameLinks(t *testing.T) {
	tests := []struct {
		name string
		a, b []string
		want bool
	}{
		{"both empty", nil, []string{}, true},
		{"order and case are ignored", []string{"Foo", "Bar"}, []string{"bar", "foo"}, true},
		{"missing", []string{"Foo", "Bar"}, []string{"Foo"}, false},
		{"stale", nil, []string{"Foo"}, false},
		{"replaced", []string{"Foo"}, []string{"Bar"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sameLinks(tt.a, tt.b); got != tt.want {
				t.Errorf("sameLinks() = %v, want %v", got, tt.want)
			}
		})
	}
}
