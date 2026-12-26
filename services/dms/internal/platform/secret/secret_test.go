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

func TestPreviousSecret(t *testing.T) {
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	old, sealed := keys(t, a), keys(t, a).Seal([]byte("x"), "one")
	both, err := NewWithPrevious(b, a)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := both.Open(sealed, "one"); err != nil || string(v) != "x" {
		t.Error("what was sealed before the change cannot be opened:", err)
	}
	if _, err := both.Open(sealed, "two"); err == nil {
		t.Error("opened for another purpose")
	}
	if _, err := old.Open(both.Seal([]byte("x"), "one"), "one"); err == nil {
		t.Error("new values are sealed with the old secret")
	}
	if public := both.Clients(); len(public) != 2 || !public[0].Equal(keys(t, b).Client().Public()) || !public[1].Equal(old.Client().Public()) {
		t.Error("Keycloak must accept both keys, the new one first")
	}
	if !both.Seals().Equal(keys(t, b).Seals()) {
		t.Error("the logs are sealed with the old key")
	}
	if alone, err := NewWithPrevious(b, ""); err != nil || len(alone.Clients()) != 1 {
		t.Error(err)
	} else if _, err := alone.Open(sealed, "one"); err == nil {
		t.Error("the old secret still counts")
	}
	if _, err := NewWithPrevious(b, "short"); err == nil {
		t.Error("a short previous secret was accepted")
	}
}
