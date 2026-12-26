// Package measure counts what a program does: for a monitoring system that asks for it, and as
// a short look back for the website and the emails of the operators (ADR-039). A program has
// one set of numbers, so they are not passed around. None says which tenant, person or
// document it is about.
package measure

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// SlowAfter is when somebody who waits for a page begins to wonder.
const SlowAfter = 2 * time.Second

// transfer is so much content that the connection of the person decides how long it takes.
const transfer = 1 << 20

var (
	registry = prometheus.NewRegistry()
	requests = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dms_http_request_duration_seconds", Help: "Requests by route and kind of answer. gone: nobody waited for the answer any more.",
		Buckets: []float64{.01, .03, .1, .3, 1, 3, 10, 30}}, []string{"route", "answer"})
	content = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dms_http_body_bytes_total", Help: "Bytes that were received (in) and sent (out)."}, []string{"direction"})
	jobs    = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dms_job_duration_seconds", Help: "Work of the worker by kind and result. failed: most of it is tried again.",
		Buckets: []float64{.03, .1, .3, 1, 3, 10, 30, 100, 300, 1000}}, []string{"kind", "result"})
	outgoing = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dms_service_request_duration_seconds", Help: "Requests to services behind the DMS until their answer begins. failed: no answer, or one that the service itself has a problem.",
		Buckets: []float64{.003, .01, .03, .1, .3, 1, 3, 10}}, []string{"service", "result"})
	refusedLinks = prometheus.NewCounter(prometheus.CounterOpts{Name: "dms_links_refused_total", Help: "Requests of people outside with an unknown or ended link, a wrong password or a wrong code."})
	tooMany      = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dms_requests_refused_total", Help: "Requests that were refused because there were too many: from one address without a login, with unknown sessions, of one person, or of one organization."}, []string{"who"})
	failedLogins = prometheus.NewCounter(prometheus.CounterOpts{Name: "dms_logins_failed_total", Help: "Logins that Keycloak has refused, of all organizations. Only the program platform knows it."})
)

func init() {
	registry.MustRegister(requests, content, jobs, outgoing, refusedLinks, tooMany, failedLogins,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	for _, d := range []string{"in", "out"} {
		content.WithLabelValues(d) // so that it is there before the first request
	}
	for _, who := range []string{"address", "guess", "person", "tenant"} {
		tooMany.WithLabelValues(who)
	}
}

// Add offers numbers that are found out when somebody asks. A program does this once.
func Add(c prometheus.Collector) { registry.MustRegister(c) }

// Handler gives the numbers to somebody who knows the token.
func Handler(token string) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + token))
	numbers := promhttp.HandlerFor(registry, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError, MaxRequestsInFlight: 5})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		if got := sha256.Sum256([]byte(r.Header.Get("Authorization"))); token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "The token is missing or wrong.", http.StatusUnauthorized)
			return
		}
		numbers.ServeHTTP(w, r)
	})
	return mux
}

// Servers returns a server with the numbers, or none without a token: then nobody can ask.
func Servers(addr, token string, settings *tls.Config) []*http.Server {
	if token == "" {
		return nil
	}
	return []*http.Server{{Addr: addr, TLSConfig: settings, Handler: Handler(token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 5 * time.Minute}}
}

// Program offers what a program can reach, and its connections to the database.
func Program(services func() map[string]bool, connections func() map[string]float64) {
	Gauge("dms_service_up", "Whether the program can reach a service (1) or not (0).", "service", func() map[string]float64 {
		out := map[string]float64{}
		for name, up := range services() {
			out[name] = 0
			if up {
				out[name] = 1
			}
		}
		return out
	})
	Gauge("dms_disk_used_ratio", "How much of the disk is used on which the program runs, from 0 to 1.", "", func() map[string]float64 { return map[string]float64{"": diskUsed("/")} })
	Gauge("dms_database_connections", "Connections to the database: used, idle, and the most that are possible.", "state", connections)
}

// Request counts an answered request. route is the pattern, never the path. in and out are
// the bytes of the content.
func Request(ctx context.Context, route string, status int, took time.Duration, in, out int64) {
	answer := "2xx"
	switch {
	case ctx.Err() != nil && status >= 500:
		answer = "gone"
	case status >= 500:
		answer = "5xx"
		recent.add(failed, 1)
	case status >= 400:
		answer = "4xx"
	case status >= 300:
		answer = "3xx"
	}
	if route == "" {
		route = "unknown"
	}
	requests.WithLabelValues(route, answer).Observe(took.Seconds())
	content.WithLabelValues("in").Add(float64(in))
	content.WithLabelValues("out").Add(float64(out))
	recent.add(all, 1)
	if took > SlowAfter && in+out < transfer {
		recent.add(slow, 1)
	}
}

// Job counts finished work of the worker. Work that was cut off by the end of the program is not counted.
func Job(ctx context.Context, name string, began time.Time, err error) {
	if ctx.Err() != nil {
		return
	}
	jobs.WithLabelValues(name, result(err != nil)).Observe(time.Since(began).Seconds())
}

// RefusedLink counts somebody outside who was not let in.
func RefusedLink() {
	refusedLinks.Inc()
	recent.add(links, 1)
}

// TooMany counts a request of somebody who has sent too many.
func TooMany(who string) { tooMany.WithLabelValues(who).Inc() }

// FailedLogins counts so many more logins that Keycloak has refused.
func FailedLogins(n int64) {
	failedLogins.Add(float64(n))
	recent.add(logins, n)
}

func result(failed bool) string {
	if failed {
		return "failed"
	}
	return "done"
}

// Transport counts the requests to a service.
func Transport(service string, next http.RoundTripper) http.RoundTripper {
	return transport{service, next}
}

type transport struct {
	service string
	next    http.RoundTripper
}

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	began := time.Now()
	resp, err := t.next.RoundTrip(r)
	if r.Context().Err() == nil { // otherwise we have ended it ourselves
		outgoing.WithLabelValues(t.service, result(err != nil || resp.StatusCode >= 500)).Observe(time.Since(began).Seconds())
	}
	return resp, err
}

// CloseIdleConnections lets http.Client close them.
func (t transport) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// Reader counts what is read of a body.
type Reader struct {
	io.ReadCloser
	Bytes int64
}

func (r *Reader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.Bytes += int64(n)
	return n, err
}

// Gauge offers one number per value of a label, such as the state of each service. An empty
// label means that there is only one number.
func Gauge(name, help, label string, read func() map[string]float64) {
	var names []string
	if label != "" {
		names = []string{label}
	}
	Add(gauge{prometheus.NewDesc(name, strings.TrimSpace(help), names, nil), label != "", read})
}

type gauge struct {
	desc    *prometheus.Desc
	labeled bool
	read    func() map[string]float64
}

func (g gauge) Describe(ch chan<- *prometheus.Desc) { ch <- g.desc }
func (g gauge) Collect(ch chan<- prometheus.Metric) {
	for name, value := range g.read() {
		var labels []string
		if g.labeled {
			labels = []string{name}
		}
		ch <- prometheus.MustNewConstMetric(g.desc, prometheus.GaugeValue, value, labels...)
	}
}
