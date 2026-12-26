package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	var times []time.Duration
	for i := range 200 {
		times = append(times, time.Duration(i+1))
	}
	for percent, want := range map[int]time.Duration{50: 100, 95: 190, 99: 198, 100: 200} {
		if got := percentile(times, percent); got != want {
			t.Errorf("percentile %d is %d, not %d", percent, got, want)
		}
	}
	if percentile(nil, 95) != 0 || percentile(times[:1], 1) != 1 {
		t.Error("few times are counted wrongly")
	}
}

// A test that takes an error for a page would say that everything is fast.
func TestWhatCountsAsAPage(t *testing.T) {
	answers := map[string]struct {
		status int
		body   string
		fine   bool
	}{
		"/page":     {200, "<html>text</html>", true},
		"/half":     {200, "<html>text", false},
		"/problem":  {200, `<html><template data-dgst="1"></template></html>`, false},
		"/error":    {500, "<html></html>", false},
		"/sign-in":  {307, "<html></html>", false},
		"/too-many": {429, "<html></html>", false},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("dms_session"); err != nil || c.Value != "secret" || r.Host != "one.example" {
			t.Error("the page is not asked for as this person")
		}
		w.WriteHeader(answers[r.URL.Path].status)
		_, _ = w.Write([]byte(answers[r.URL.Path].body))
	}))
	defer server.Close()
	s := site{server.Client(), server.URL}
	var results []result
	for path, want := range answers {
		got := s.open(t.Context(), person{Host: "one.example", Session: "secret"}, click{path, 1, func(person) string { return path }})
		if (got.problem == "") != want.fine {
			t.Errorf("%s: %q", path, got.problem)
		}
		results = append(results, got)
	}
	rows := summary(results)
	if all := rows[len(rows)-1]; all.Name != "all" || all.Clicks != 6 || all.Failed != 5 {
		t.Errorf("the summary is %+v", all)
	}
}
