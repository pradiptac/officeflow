package measure

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, authorization string) (int, string) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/metrics", nil)
	r.Header.Set("Authorization", authorization)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestHandler(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	Request(t.Context(), "GET /things/{id}", 200, time.Millisecond, 5, 7)
	Request(t.Context(), "GET /things/{id}", 500, time.Millisecond, 0, 1)
	Request(ended, "GET /things/{id}", 500, time.Millisecond, 0, 0)
	Request(t.Context(), "", 404, time.Millisecond, 0, 0)
	Job(t.Context(), "text", time.Now(), errors.New("no"))
	Job(ended, "text", time.Now(), nil)
	RefusedLink()
	FailedLogins(3)
	Gauge("dms_test", "A test.", "", func() map[string]float64 { return map[string]float64{"": 4} })
	Gauge("dms_tests", "Tests.", "kind", func() map[string]float64 { return map[string]float64{"a": 1, "b": 0} })
	h := Handler("secret")
	for _, wrong := range []string{"", "secret", "Bearer ", "Bearer secre", "Bearer secret2"} {
		if status, body := get(t, h, wrong); status != 401 || strings.Contains(body, "dms_") {
			t.Errorf("%q: %d", wrong, status)
		}
	}
	if status, _ := get(t, Handler(""), "Bearer "); status != 401 {
		t.Error("open without a token")
	}
	status, body := get(t, h, "Bearer secret")
	if status != 200 {
		t.Fatal(status)
	}
	for _, want := range []string{`dms_http_request_duration_seconds_count{answer="2xx",route="GET /things/{id}"} 1`, `_count{answer="5xx",route="GET /things/{id}"} 1`, `_count{answer="gone",route="GET /things/{id}"} 1`,
		`_count{answer="4xx",route="unknown"} 1`, `dms_http_body_bytes_total{direction="in"} 5`, `dms_http_body_bytes_total{direction="out"} 8`, `dms_job_duration_seconds_count{kind="text",result="failed"} 1`,
		"dms_links_refused_total 1", "dms_logins_failed_total 3", "dms_test 4", `dms_tests{kind="b"} 0`, "go_goroutines "} {
		if !strings.Contains(body, want+"\n") && !strings.HasSuffix(want, " ") || !strings.Contains(body, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Contains(body, `result="done"`) {
		t.Error("work that was cut off was counted")
	}
	if got := Look(); got.Requests != 4 || got.Failed != 1 || got.RefusedLinks != 1 || got.FailedLogins != 3 || got.DiskUsed <= 0 || got.DiskUsed > 1 {
		t.Errorf("%+v", got)
	}
}

func TestWindow(t *testing.T) {
	now := time.Unix(6000, 0)
	w := window{now: func() time.Time { return now }}
	for range 7 { // one in each minute
		w.add(slow, 2)
		now = now.Add(time.Minute)
	}
	if got := w.sum(); got[slow] != 8 || got[all] != 0 {
		t.Errorf("the last full four minutes: %v", got)
	}
	now = now.Add(time.Hour)
	if got := w.sum(); got[slow] != 0 {
		t.Errorf("after an hour: %v", got)
	}
	if diskUsed("/nothing/here") != 0 {
		t.Error("a disk that does not exist")
	}
}

func TestTransport(t *testing.T) {
	answer := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(answer) }))
	client := http.Client{Transport: Transport("thing", http.DefaultTransport)}
	ask := func() {
		if resp, err := client.Get(server.URL); err == nil {
			_ = resp.Body.Close()
		}
	}
	ask()
	answer = 404
	ask()
	answer = 503
	ask()
	server.Close()
	ask()
	client.CloseIdleConnections()
	if _, body := get(t, Handler("x"), "Bearer x"); !strings.Contains(body, `_count{result="done",service="thing"} 2`) || !strings.Contains(body, `_count{result="failed",service="thing"} 2`) {
		t.Error(body)
	}
	r := Reader{ReadCloser: io.NopCloser(strings.NewReader("four"))}
	if _, err := io.ReadAll(&r); err != nil || r.Bytes != 4 {
		t.Error(r.Bytes, err)
	}
}
