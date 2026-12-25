package links

import (
	"bytes"
	"strings"
	"testing"
)

func TestPasswords(t *testing.T) {
	for p, want := range map[string]bool{"1234567": false, "12345678": true, "ääääääää": true, strings.Repeat("ä", 200): true, strings.Repeat("a", 201): false, "12345678\xff": false} {
		if goodPassword(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
	one, err := storePassword("blue horse")
	if err != nil {
		t.Fatal(err)
	}
	two, _ := storePassword("blue horse")
	if bytes.Equal(one, two) {
		t.Error("two links with the same password look the same")
	}
	other := bytes.Clone(one)
	other[0]++ // stored in a way that we do not know
	for name, c := range map[string]struct {
		stored   []byte
		password string
		want     bool
	}{
		"right": {one, "blue horse", true}, "wrong": {one, "blue horsf", false}, "empty": {one, "", false},
		"another way": {other, "blue horse", false}, "cut off": {one[:20], "blue horse", false}, "nothing": {nil, "", false},
	} {
		if ok, err := rightPassword(c.stored, c.password); err != nil || ok != c.want {
			t.Errorf("%s: %v, %v", name, ok, err)
		}
	}
}
