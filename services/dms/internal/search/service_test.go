package search

import (
	"strings"
	"testing"
)

func TestShorten(t *testing.T) {
	long := strings.Repeat("ab cde ", 30)
	for in, want := range map[string]string{
		"a [b] c":                         "a [b] c",
		"[b]":                             "[b]",
		long + "[b]" + long:               "… " + long[len(long)-67:] + "[b]" + long[:69] + " …",
		"[b]" + long + "[c]":              "[b]" + long[:69] + " … " + long[len(long)-67:] + "[c]",
		"[b]" + long[:140] + "[c]":        "[b]" + long[:140] + "[c]", // short enough between two
		strings.Repeat("x", 500) + "[b]":  "… " + strings.Repeat("x", 70) + "[b]",
		"[b] [b] [b] " + long + "[b] end": "[b] [b] [b] " + long[:65] + " …",
	} {
		var got strings.Builder
		for _, p := range shorten(pieces(strings.NewReplacer("[", hitStart, "]", hitEnd).Replace(in))) {
			if p.Hit {
				p.Text = "[" + p.Text + "]"
			}
			got.WriteString(p.Text)
		}
		if got.String() != want {
			t.Errorf("%s:\ngot  %q\nwant %q", in, got.String(), want)
		}
	}
}

func TestPlaces(t *testing.T) {
	hit := func(s string) string { return hitStart + s + hitEnd }
	if got := places("file", []string{"", hit("a"), hit("b"), hit("c")}); len(got) != mostSnippets || got[0].Pieces[0] != (Piece{"a", true}) {
		t.Errorf("empty or too many: %v", got)
	}
	if got := places("content", []string{hit(strings.Repeat("x", longestSnippet+1))}); len(got) != 0 {
		t.Error("an endless word is shown")
	}
}
