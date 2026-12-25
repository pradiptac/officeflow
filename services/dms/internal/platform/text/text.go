// Package text cleans what people type.
package text

import (
	"strings"
	"unicode"
)

// Line accepts one line with up to longest characters and refuses invisible ones.
// An empty line is fine; the caller decides whether it may be.
func Line(s string, longest int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, len([]rune(s)) <= longest && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// joiner tells whether r only shapes the letters beside it. Several languages of India, Persian
// and some emojis need that.
func joiner(r rune) bool { return r == '\u200c' || r == '\u200d' }

// Lines does the same for several lines. Special spaces, which word processors like, become
// normal ones.
func Lines(s string, longest int) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Zs, r) {
			return ' '
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	s = strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || joiner(r) })
	return s, len([]rune(s)) <= longest && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) && r != '\n' && r != '\t' && !joiner(r) })
}
