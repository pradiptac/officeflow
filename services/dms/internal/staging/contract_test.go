//go:build contract

package staging_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/staging"
)

func open(t *testing.T, change func(*staging.Settings)) *staging.Store {
	t.Helper()
	s := staging.Settings{URL: os.Getenv("DMS_STAGING_URL"), AccessKey: os.Getenv("DMS_STAGING_ACCESS_KEY"), SecretKey: os.Getenv("DMS_STAGING_SECRET_KEY")}
	if change != nil {
		change(&s)
	}
	store, err := staging.New(s)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestRealBucket(t *testing.T) {
	s, key := open(t, nil), "contract/"+t.Name()
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Remove(context.Background(), key) })
	there := func() (found bool) {
		err := s.Each(t.Context(), "contract/", func(k string, stored time.Time) error {
			found = found || k == key && time.Since(stored) < time.Minute
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	for _, content := range []string{"", strings.Repeat("content ", 3<<20)} { // larger than the parts of a multipart upload
		if err := s.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
			t.Fatal(err)
		}
		r, err := s.Open(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || string(got) != content || r.Close() != nil || !there() {
			t.Errorf("%d bytes instead of %d, %v", len(got), len(content), err)
		}
	}
	for range 2 {
		if err := s.Remove(t.Context(), key); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.Open(t.Context(), key); !errors.Is(err, staging.ErrNotFound) || there() {
		t.Errorf("still there: %v", err)
	}
	if err := s.Each(t.Context(), "contract/other", func(k string, _ time.Time) error { return errors.New(k) }); err != nil {
		t.Errorf("more than what was asked for: %v", err)
	}
	broken := io.MultiReader(strings.NewReader("half"), iotest.ErrReader(errors.New("interrupted")))
	if err := s.Put(t.Context(), key, broken, 100); err == nil || there() {
		t.Errorf("an interrupted transfer: %v", err)
	}
	if err := s.Put(t.Context(), key, strings.NewReader("short"), 100); err == nil || there() {
		t.Errorf("a short transfer: %v", err)
	}
}

// The key of the staging area must not open the files of a tenant.
func TestStagingKeyOpensNothingElse(t *testing.T) {
	other := open(t, func(s *staging.Settings) { s.URL = strings.Replace(s.URL, "/staging", "/tenant-dev", 1) })
	if err := other.Put(t.Context(), "contract", strings.NewReader("x"), 1); err == nil {
		t.Error("it can write into the bucket of a tenant")
	}
	if err := other.Each(t.Context(), "", func(string, time.Time) error { return nil }); err == nil {
		t.Error("it can list the bucket of a tenant")
	}
	if err := open(t, func(s *staging.Settings) { s.SecretKey = "wrong" }).Check(t.Context()); err == nil {
		t.Error("a wrong key is accepted")
	}
}
