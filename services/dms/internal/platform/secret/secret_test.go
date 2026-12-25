package secret

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func keys(t *testing.T, secret string) *Keys {
	t.Helper()
	k, err := New(secret)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealAndOpen(t *testing.T) {
	a := keys(t, strings.Repeat("a", 32))
	sealed := a.Seal([]byte("value"), "one")
	if bytes.Contains(sealed, []byte("value")) || bytes.Equal(sealed, a.Seal([]byte("value"), "one")) {
		t.Error("value is readable or encryption repeats itself")
	}
	if got, err := keys(t, strings.Repeat("a", 32)).Open(sealed, "one"); err != nil || string(got) != "value" {
		t.Fatalf("got %q, %v", got, err)
	}
	changed := bytes.Clone(sealed)
	changed[len(changed)-1] ^= 1
	for name, f := range map[string]func() ([]byte, error){
		"other purpose": func() ([]byte, error) { return a.Open(sealed, "two") },
		"other secret":  func() ([]byte, error) { return keys(t, strings.Repeat("b", 32)).Open(sealed, "one") },
		"changed":       func() ([]byte, error) { return a.Open(changed, "one") },
		"too short":     func() ([]byte, error) { return a.Open([]byte("x"), "one") },
	} {
		if _, err := f(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestShortSecretIsRefused(t *testing.T) {
	if _, err := New("short"); err == nil {
		t.Fatal("expected an error")
	}
}
