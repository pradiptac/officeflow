package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, method, target string, headers ...string) (*httptest.ResponseRecorder, Error, string) {
	t.Helper()
	var logs bytes.Buffer
	guard := func(access Access, h Handler) Handler {
		if access == Public {
			return h
		}
		return func(http.ResponseWriter, *http.Request) error { return &Problem{401, "NOT_LOGGED_IN", "Log in."} }
	}
	h := NewHandler(slog.New(slog.NewJSONHandler(&logs, nil)), guard, []Route{
		{"GET /things/{id}", Public, func(w http.ResponseWriter, r *http.Request) error {
			WriteJSON(w, http.StatusOK, r.PathValue("id"))
			return nil
		}},
		{"POST /change", Public, func(w http.ResponseWriter, _ *http.Request) error {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}},
		{"GET /panic", Public, func(http.ResponseWriter, *http.Request) error { panic("boom") }},
		{"GET /fails", Public, func(http.ResponseWriter, *http.Request) error { return errors.New("boom") }},
		{"GET /gone", Public, func(http.ResponseWriter, *http.Request) error { return fmt.Errorf("save: %w", gone{}) }},
		{Pattern: "GET /forgotten", Handler: func(http.ResponseWriter, *http.Request) error { panic("reached") }},
	})
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Header.Set("X-Request-ID", "forged")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var body struct{ Error Error }
	if w.Code >= 400 {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("body is not the standard error: %s", w.Body)
		}
	}
	return w, body.Error, logs.String()
}

// gone is what the database says if a row that is needed was deleted at the same moment.
type gone struct{}

func (gone) Error() string    { return "boom" }
func (gone) SQLState() string { return "23503" }

func TestRouting(t *testing.T) {
	for _, tc := range []struct {
		method, target string
		status         int
		code           string
	}{
		{"GET", "/things/1", 200, ""},
		{"POST", "/things/1", 405, "METHOD_NOT_ALLOWED"},
		{"GET", "/nothing", 404, "NOT_FOUND"},
		{"GET", "/panic", 500, "INTERNAL_ERROR"},
		{"GET", "/fails", 500, "INTERNAL_ERROR"},
		{"GET", "/gone", 409, "CHANGED_MEANWHILE"},
		{"GET", "/forgotten", 401, "NOT_LOGGED_IN"},
	} {
		w, e, _ := serve(t, tc.method, tc.target)
		if w.Code != tc.status || e.Code != tc.code {
			t.Errorf("%s %s: got %d %q", tc.method, tc.target, w.Code, e.Code)
		}
		id := w.Header().Get("X-Request-ID")
		if id == "" || id == "forged" {
			t.Errorf("%s %s: request ID %q", tc.method, tc.target, id)
		}
		if tc.code != "" && e.RequestID != id {
			t.Errorf("%s %s: body and header carry different request IDs", tc.method, tc.target)
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Error("panic text reached the client")
		}
	}
	if w, _, _ := serve(t, "POST", "/things/1"); w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("Allow: %q", w.Header().Get("Allow"))
	}
}

func TestLogsContainNoPathOrQuery(t *testing.T) {
	_, _, logs := serve(t, "GET", "/things/secret-path?token=secret-query")
	if !strings.Contains(logs, "GET /things/{id}") {
		t.Errorf("route missing: %s", logs)
	}
	if strings.Contains(logs, "secret") {
		t.Errorf("log contains request values: %s", logs)
	}
}

func TestChangesFromOtherWebsitesAreRefused(t *testing.T) {
	for _, tc := range []struct {
		headers []string
		status  int
	}{
		{nil, 204}, // not a browser
		{[]string{"Sec-Fetch-Site", "same-origin"}, 204},
		{[]string{"Sec-Fetch-Site", "cross-site"}, 403},
		{[]string{"Sec-Fetch-Site", "same-site"}, 403}, // for example another tenant
		{[]string{"Origin", "https://evil.example"}, 403},
		{[]string{"Origin", "http://example.com"}, 204}, // the host of the test request
	} {
		if w, _, _ := serve(t, "POST", "/change", tc.headers...); w.Code != tc.status {
			t.Errorf("%v: got %d, want %d", tc.headers, w.Code, tc.status)
		}
	}
}
