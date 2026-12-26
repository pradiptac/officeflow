package keycloak

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFailures(t *testing.T) {
	status, wrong, locked := 200, 5, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `# TYPE keycloak_user_events counter
# HELP keycloak_user_events Keycloak user events
keycloak_user_events_total{error="invalid_user_credentials",event="login",realm="a"} %d.0
keycloak_user_events_total{error="user_temporarily_disabled",event="login",realm="b"} %d.0
keycloak_user_events_total{error="",event="login",realm="a"} 100.0
keycloak_user_events_total{error="expired_code",event="login",realm="a"} 100.0
keycloak_user_events_total{error="invalid_user_credentials",event="refresh_token",realm="a"} 100.0
`, wrong, locked)
	}))
	defer server.Close()
	f := NewFailures(server.URL)
	step := func(what string, want int64) {
		t.Helper()
		if got, err := f.New(t.Context()); err != nil || got != want {
			t.Errorf("%s: %d, %v", what, got, err)
		}
	}
	step("the ones before do not count", 0)
	wrong, locked = 7, 1
	step("three more", 3)
	step("none", 0)
	status = 404
	if _, err := f.New(t.Context()); err == nil {
		t.Error("no numbers, but no error")
	}
	status, wrong, locked = 200, 2, 0
	step("Keycloak has started again", 2)
}
