package opencloud_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
)

type fixedToken struct{}

func (fixedToken) Token(context.Context) (string, error) { return "token", nil }

// A list that ends too early would make files look missing.
func TestIncompleteListIsAnError(t *testing.T) {
	entry := func(href, id string) string {
		return `<d:response><d:href>` + href + `</d:href><d:propstat><d:prop><oc:fileid>` + id + `</oc:fileid><d:getcontentlength>3</d:getcontentlength><d:resourcetype/></d:prop></d:propstat>` +
			`<d:propstat><d:prop><d:other/></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>`
	}
	begin, end := `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">`, `</d:multistatus>`
	self := entry("/dav/spaces/s%241/day/", "self")
	good := begin + self + entry("/dav/spaces/s$1/day/a%20b", "x") + end
	var answer string
	status := http.StatusMultiStatus
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	c := opencloud.New(server.URL, fixedToken{})
	answer = good
	got, err := c.List(t.Context(), "s$1", "day")
	if err != nil || len(got) != 1 || got[0] != (opencloud.Entry{ID: "x", Name: "a b", Size: 3}) {
		t.Fatalf("%+v, %v", got, err)
	}
	for name, a := range map[string]string{
		"empty": "", "cut off": strings.TrimSuffix(good, end), "cut in an entry": good[:len(good)-60],
		"another folder": begin + entry("/dav/spaces/s$1/other", "x") + end, "no ID": begin + self + entry("/dav/spaces/s$1/day/a", "") + end, "no XML": "error",
	} {
		answer = a
		if got, err := c.List(t.Context(), "s$1", "day"); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	answer, status = good, http.StatusOK
	if _, err := c.List(t.Context(), "s$1", "day"); err == nil {
		t.Error("a page with status 200 was taken for a list")
	}
}

// If something was missing in the list of the trash, a certificate could say too much.
func TestIncompleteTrashIsAnError(t *testing.T) {
	entry := func(key, path string) string {
		return `<d:response><d:href>/dav/spaces/trash-bin/s%241/` + key + `</d:href><d:propstat><d:prop><oc:trashbin-original-location>` + path + `</oc:trashbin-original-location></d:prop></d:propstat></d:response>`
	}
	begin, end := `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">`, `</d:multistatus>`
	good := begin + entry("", "") + entry("x", "day/a b") + end
	answer := good
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	c := opencloud.New(server.URL, fixedToken{})
	if got, err := c.ListTrash(t.Context(), "s$1"); err != nil || len(got) != 1 || got[0] != (opencloud.Trashed{ID: "s$1!x", Path: "day/a b"}) {
		t.Fatalf("%+v, %v", got, err)
	}
	for name, a := range map[string]string{
		"empty": "", "cut off": strings.TrimSuffix(good, end), "without itself": begin + entry("x", "day/a") + end, "no path": begin + entry("", "") + entry("x", "") + end, "no XML": "error",
	} {
		answer = a
		if got, err := c.ListTrash(t.Context(), "s$1"); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
