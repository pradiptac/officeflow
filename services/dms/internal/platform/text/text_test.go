package text

import "testing"

func TestLines(t *testing.T) {
	for in, want := range map[string]string{
		" a\r\n\tb\u00a0c\u202f\n": "a\n\tb c",
		"क्\u200dष\u200c":          "क्\u200dष",
		"\u200d \u200c":            "",
	} {
		if got, ok := Lines(in, 10); !ok || got != want {
			t.Errorf("%q: %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"a\x00", "a\u202eb", "a\u200bb", "a\u2028b", "a\rb", "12345678901"} {
		if got, ok := Lines(in, 10); ok {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
	if _, ok := Line("a\u200db", 10); ok { // names must not look the same and be different
		t.Error("a joiner in a single line")
	}
}
