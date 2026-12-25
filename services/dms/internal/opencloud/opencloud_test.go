package opencloud_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud/opencloudtest"
)

type token string

func (t token) Token(context.Context) (string, error) {
	if t == "" {
		return "", errors.New("no login")
	}
	return string(t), nil
}

func answer(status int) func(*http.Request) int { return func(*http.Request) int { return status } }

func TestOnlyNotFoundMeansThatAFileIsGone(t *testing.T) {
	s := opencloudtest.New(t, "operator")
	c := opencloud.New(s.URL, token("daily"))
	for _, status := range []int{302, 401, 403, 404, 409, 425, 429, 500, 503} {
		s.Fail = answer(status)
		_, open := c.Open(t.Context(), "s$a!b", 0)
		_, put := c.Put(t.Context(), "s$a", "folder", "name", strings.NewReader("x"), 1)
		for step, err := range map[string]error{"open": open, "put": put, "trash": c.Trash(t.Context(), "s$a!b"), "purge": c.Purge(t.Context(), "s$a!b")} {
			if err == nil {
				t.Errorf("%s succeeded with status %d", step, status)
			}
			if errors.Is(err, opencloud.ErrNotFound) != (status == 404) || errors.Is(err, opencloud.ErrNotReady) != (status == 425) {
				t.Errorf("%s with status %d: %v", step, status, err)
			}
			if status != 404 && status != 425 && !opencloud.HasStatus(err, status) {
				t.Errorf("%s with status %d: the status is lost: %v", step, status, err)
			}
		}
	}
	if _, err := opencloud.New(s.URL, token("")).Open(t.Context(), "s$a!b", 0); err == nil || errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("without a login: %v", err)
	}
	if _, err := opencloud.New("http://127.0.0.1:1", token("daily")).Open(t.Context(), "s$a!b", 0); err == nil || errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("without a connection: %v", err)
	}
	if c.Purge(t.Context(), "no-file-id") == nil {
		t.Error("purge accepted something that is not a file ID")
	}
}

func TestPutNeedsACompleteTransferAndAnID(t *testing.T) {
	s := opencloudtest.New(t, "operator")
	c := opencloud.New(s.URL, token("daily"))
	for _, size := range []int64{2, 10} { // less and more than announced
		if _, err := c.Put(t.Context(), "s$a", "folder", "name", strings.NewReader("12345"), size); err == nil {
			t.Errorf("5 bytes were accepted as %d", size)
		}
	}
	if len(s.Files) != 0 {
		t.Errorf("incomplete files were stored: %v", s.Files)
	}
	for _, id := range []string{"", "other$space!file"} {
		wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("OC-FileId", id)
			w.WriteHeader(http.StatusCreated)
		}))
		defer wrong.Close()
		if _, err := opencloud.New(wrong.URL, token("daily")).Put(t.Context(), "s$a", "folder", "name", strings.NewReader("x"), 1); err == nil {
			t.Errorf("a file with the ID %q was accepted", id)
		}
	}
}

func TestTokenStaysAtTheInstance(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a redirect was followed") }))
	defer elsewhere.Close()
	s := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer s.Close()
	if _, err := opencloud.New(s.URL, token("daily")).Open(t.Context(), "s$a!b", 0); !opencloud.HasStatus(err, http.StatusTemporaryRedirect) {
		t.Errorf("redirect: %v", err)
	}
}

func TestTransferStopsWithTheContext(t *testing.T) {
	stop := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "beginning")
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer s.Close()
	defer close(stop)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	content, err := opencloud.New(s.URL, token("daily")).Open(ctx, "s$a!b", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = content.Close() }()
	if got, err := io.ReadAll(content); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestEnsureSpace(t *testing.T) {
	s := opencloudtest.New(t, "operator")
	c := opencloud.New(s.URL, token("operator"))
	s.Spaces = []opencloudtest.Object{{"id": "personal", "name": "Documents", "driveType": "personal"}}
	first, err := c.EnsureSpace(t.Context(), "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := c.EnsureSpace(t.Context(), "Documents"); err != nil || again != first || len(s.Spaces) != 2 {
		t.Errorf("again: %s, %v, spaces %v", again, err, s.Spaces)
	}
	if quota, _ := s.Spaces[1]["quota"].(opencloudtest.Object); quota["total"] != 0.0 {
		t.Errorf("without its own quota the space stops at 1 GB: %v", s.Spaces[1])
	}
	s.Spaces = append(s.Spaces, opencloudtest.Object{"id": "x", "name": "Documents", "driveType": "project"})
	if id, err := c.EnsureSpace(t.Context(), "Documents"); err == nil {
		t.Errorf("chose %s from two spaces with the same name", id)
	}
}
