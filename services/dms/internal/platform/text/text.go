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

// Lines does the same for several lines.
func Lines(s string, longest int) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	return s, len([]rune(s)) <= longest && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) && r != '\n' && r != '\t' })
}
