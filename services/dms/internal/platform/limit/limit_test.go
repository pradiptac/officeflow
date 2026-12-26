package limit

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

var few = Rates{Address: Rate{60, 5}, Person: Rate{60, 10}, Tenant: Rate{60, 20}}

func start(t *testing.T, url string) *Limiter {
	l := New(few, url, slog.New(slog.DiscardHandler))
	t.Cleanup(l.Close)
	if url != "" {
		if err := l.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func valkeyURL(t *testing.T) string {
	url := os.Getenv("DMS_TEST_VALKEY_URL")
	if url == "" {
		t.Fatal("DMS_TEST_VALKEY_URL is not set; run the tests with: make test-api")
	}
	return url
}

func from(address string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-For", address)
	return r
}

// allowed counts how many of n requests get through, and checks what the others are told.
func allowed(t *testing.T, n int, ask func(http.ResponseWriter) error) (ok int) {
	t.Helper()
	for range n {
		w := httptest.NewRecorder()
		err := ask(w)
		if err == nil {
			ok++
			continue
		}
		problem, is := errors.AsType[*httpapi.Problem](err)
		if after, bad := strconv.Atoi(w.Header().Get("Retry-After")); !is || problem.Status != 429 || problem.Code != "TOO_MANY_REQUESTS" || bad != nil || after < 1 || after > 60 {
			t.Fatalf("got %v, Retry-After %q", err, w.Header().Get("Retry-After"))
		}
	}
	return ok
}

func want(t *testing.T, what string, got, most int) {
	t.Helper()
	if got < most || got > most+1 { // one more may have come back while the test ran
		t.Errorf("%s: %d were allowed, not %d", what, got, most)
	}
}

func TestEveryoneHasTheirOwnShare(t *testing.T) {
	for _, place := range []string{"", valkeyURL(t)} {
		l, id := start(t, place), uuid.NewV4
		one, other := id().String(), id().String()
		stranger := func(address string) func(http.ResponseWriter) error {
			return func(w http.ResponseWriter) error { return l.Stranger(w, from(address)) }
		}
		home, office := unique(), unique()
		want(t, "an address", allowed(t, 20, stranger(home+":1")), 5)
		want(t, "a neighbour in the same network", allowed(t, 5, stranger(home+":2")), 0)
		want(t, "another address", allowed(t, 5, stranger(office+":1")), 5)

		session := func(tenant, session string, address string) func(http.ResponseWriter) error {
			return func(w http.ResponseWriter) error { return l.Session(w, from(address), tenant, []byte(session)) }
		}
		want(t, "a person behind a busy address", allowed(t, 20, session(one, "a", home+":1")), 10)
		want(t, "the same person elsewhere", allowed(t, 5, session(one, "a", office+":1")), 0)
		want(t, "a colleague", allowed(t, 20, session(one, "b", home+":1")), 10)
		want(t, "the same session at another tenant", allowed(t, 20, session(other, "a", home+":1")), 10)

		tenant := id()
		want(t, "a tenant", allowed(t, 40, func(w http.ResponseWriter) error { return l.Tenant(w, from(home), tenant) }), 20)
		want(t, "another tenant", allowed(t, 5, func(w http.ResponseWriter) error { return l.Tenant(w, from(home), id()) }), 5)

		for i := range 10 { // sessions that do not exist
			r := from(office + ":3")
			if l.Session(httptest.NewRecorder(), r, one, fmt.Append(nil, "guess", i)) == nil {
				l.Unknown(r)
			}
		}
		want(t, "somebody who guesses", allowed(t, 3, session(one, "c", office+":3")), 0)
		want(t, "everybody else", allowed(t, 3, session(one, "c", home+":3")), 3)
	}
}

// unique returns the beginning of an IPv6 network that no other test uses.
func unique() string {
	id := uuid.NewV4()
	return fmt.Sprintf("2001:db8:%x:%x:0:0:0", id[0:2], id[2:4])
}

func TestRefilling(t *testing.T) {
	l, now := local{full: map[string]int64{}}, time.Now()
	b := bucket{"b", Rate{60, 3}, 1}
	for i := range 3 {
		if w := l.wait(b, now); w != 0 {
			t.Fatalf("request %d has to wait %s", i, w)
		}
	}
	if w := l.wait(b, now); w != time.Second {
		t.Errorf("has to wait %s", w)
	}
	if w := l.wait(b, now.Add(time.Second)); w != 0 {
		t.Errorf("a second later: %s", w)
	}
	if w := l.wait(b, now.Add(time.Hour)); w != 0 || len(l.full) != 1 {
		t.Errorf("an hour later: %s", w)
	}
}

func TestSeveralCopiesCountTogether(t *testing.T) {
	url := valkeyURL(t)
	copies, tenant := []*Limiter{start(t, url), start(t, url)}, uuid.NewV4()
	var mu sync.Mutex
	var all sync.WaitGroup
	ok := 0
	for i := range 60 {
		all.Go(func() {
			if copies[i%2].Tenant(httptest.NewRecorder(), from("192.0.2.1"), tenant) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		})
	}
	all.Wait()
	want(t, "both together", ok, 20)
}

func TestWithoutValkeyEachCopyCountsAlone(t *testing.T) {
	l := New(few, "redis://:pw@127.0.0.1:1", slog.New(slog.DiscardHandler))
	defer l.Close()
	if l.Check(t.Context()) == nil {
		t.Fatal("expected an error")
	}
	want(t, "alone", allowed(t, 20, func(w http.ResponseWriter) error { return l.Stranger(w, from("192.0.2.2")) }), 5)

	// It goes away while requests are coming.
	l = start(t, valkeyURL(t))
	l.client.Close()
	want(t, "lost", allowed(t, 20, func(w http.ResponseWriter) error { return l.Stranger(w, from("192.0.2.3")) }), 5)
	if l.shared.Load() != nil {
		t.Error("it is still asked")
	}
}

func TestMemoryStaysSmall(t *testing.T) {
	l, now := local{full: map[string]int64{}}, time.Now()
	for i := range mostBuckets + 5000 {
		l.wait(bucket{strconv.Itoa(i), Rate{60, 3}, 1}, now)
	}
	if len(l.full) > mostBuckets {
		t.Errorf("%d buckets", len(l.full))
	}
}

func TestAddress(t *testing.T) {
	for header, want := range map[string]string{
		"203.0.113.7":              "203.0.113.7",
		"198.51.100.1, 192.0.2.77": "192.0.2.77", // the first one is what the browser says
		"::ffff:203.0.113.7":       "203.0.113.7",
		"2001:db8:1:2:3:4:5:6":     "2001:db8:1:2::",
		"":                         "192.0.2.1", // httptest
		"what?":                    "unknown",
	} {
		if got := address(from(header)); got != want {
			t.Errorf("%q: got %q, want %q", header, got, want)
		}
	}
}

func TestNoLimiter(t *testing.T) {
	var l *Limiter
	r, w := from("192.0.2.1"), httptest.NewRecorder()
	l.Unknown(r)
	if err := errors.Join(l.Stranger(w, r), l.Session(w, r, "t", nil), l.Tenant(w, r, uuid.NewV4())); err != nil {
		t.Error(err)
	}
}
