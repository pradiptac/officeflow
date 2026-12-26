package keycloak

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// way leads from the public address of Keycloak to the one that our programs use.
type way struct{ public, inside *url.URL }

var direct atomic.Pointer[way]

// Direct sends all requests of this program that go to the public address of Keycloak to its
// inner address instead. The public one has no administration, and may not be reachable from here at all. A program
// has one Keycloak, so this is set once when it starts. realmsURL ends in /realms.
func Direct(realmsURL, inside string) error {
	p, err := url.Parse(strings.TrimSuffix(realmsURL, "/realms"))
	if err != nil {
		return err
	}
	i, err := url.Parse(inside)
	if err != nil {
		return err
	}
	direct.Store(&way{p, i})
	return nil
}

// Transport sends requests to Keycloak.
func Transport() http.RoundTripper {
	return measure.Transport("keycloak", transport{http.DefaultTransport})
}

type transport struct{ next http.RoundTripper }

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := direct.Load()
	if w == nil || r.URL.Scheme != w.public.Scheme || r.URL.Host != w.public.Host {
		return t.next.RoundTrip(r)
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = w.inside.Scheme, w.inside.Host, ""
	return t.next.RoundTrip(r)
}
