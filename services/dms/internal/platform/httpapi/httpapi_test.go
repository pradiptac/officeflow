package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, method, target string) (*httptest.ResponseRecorder, Error, string) {
	t.Helper()
	var logs bytes.Buffer
	h := NewHandler(slog.New(slog.NewJSONHandler(&logs, nil)), []Route{
		{"GET /things/{id}", func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusOK, r.PathValue("id"))
		}},
		{"GET /panic", func(http.ResponseWriter, *http.Request) { panic("boom") }},
	})
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Header.Set("X-Request-ID", "forged")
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
