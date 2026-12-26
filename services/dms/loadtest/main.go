// Command loadtest lets many people use the website at the same time and measures how long each
// has to wait (ADR-046). It is not a part of the DMS: scripts/load.py prepares the database and
// the list of people, who are signed in already, and starts it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// person is one who is signed in, with what this person can open.
type person struct {
	Host        string   `json:"host"`
	Session     string   `json:"session"`
	Documents   []string `json:"documents"`
	Departments []string `json:"departments"`
	Words       []string `json:"words"`
	Admin       bool     `json:"admin"`
}

// click is something that people do on the website, and how often compared with the others.
type click struct {
	name  string
	often int
	path  func(p person) string
}

func any1(from []string) string { return from[rand.IntN(len(from))] } //nolint:gosec // nobody has to guess it

var clicks = []click{
	{"all documents", 12, func(person) string { return "/documents" }},
	{"a department", 12, func(p person) string { return "/documents?place=" + any1(p.Departments) }},
	{"my documents", 8, func(person) string { return "/documents?place=mine" }},
	{"shared with me", 4, func(person) string { return "/documents?place=shared" }},
	{"title contains", 4, func(p person) string { return "/documents?q=" + url.QueryEscape(any1(p.Words)) }},
	{"a document", 25, func(p person) string { return "/documents/" + any1(p.Documents) }},
	{"search, one word", 10, func(p person) string { return "/search?q=" + url.QueryEscape(any1(p.Words)) }},
	{"search, two words", 8, func(p person) string { return "/search?q=" + url.QueryEscape(any1(p.Words)+" "+any1(p.Words)) }},
	{"tasks", 8, func(person) string { return "/tasks" }},
	{"messages", 4, func(person) string { return "/messages" }},
	{"start page", 5, func(person) string { return "/" }},
}

// What only an administrator can open. Measured alone, one after the other.
var admin = []click{
	{"admin: people", 1, func(person) string { return "/people" }},
	{"admin: log", 1, func(person) string { return "/audit" }},
	{"admin: retention over", 1, func(person) string { return "/documents?place=over" }},
	{"admin: retention ends soon", 1, func(person) string { return "/documents?place=ending" }},
	{"admin: trash", 1, func(person) string { return "/documents?place=trash" }},
	{"admin: archive", 1, func(person) string { return "/documents?place=archive" }},
	{"admin: storage", 1, func(person) string { return "/storage" }},
	{"admin: destruction", 1, func(person) string { return "/retention/destruction/new" }},
	{"admin: retention", 1, func(person) string { return "/retention" }},
	{"admin: tags", 1, func(person) string { return "/tags" }},
	{"admin: workflows", 1, func(person) string { return "/workflows" }},
	{"admin: departments", 1, func(person) string { return "/departments" }},
}

type result struct {
	name    string
	took    time.Duration
	problem string
}

type site struct {
	client  *http.Client
	address string
}

// open does one click. An answer that is not the page is a problem, also if its status is 200.
func (s site) open(ctx context.Context, p person, c click) result {
	path := c.path(p)
	begun := time.Now()
	fail := func(problem string) result { return result{c.name, time.Since(begun), path + ": " + problem} }
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.address+path, nil)
	if err != nil {
		return fail(err.Error())
	}
	r.Host = p.Host
	r.AddCookie(&http.Cookie{Name: "dms_session", Value: p.Session}) //nolint:gosec // it goes to the website, not to a browser
	a, err := s.client.Do(r)                                         //nolint:gosec // the address is our own
	if err != nil {
		return fail(err.Error())
	}
	defer a.Body.Close() //nolint:errcheck // was read
	body, err := io.ReadAll(a.Body)
	switch {
	case err != nil:
		return fail(err.Error())
	case a.StatusCode != http.StatusOK:
		return fail(a.Status)
	case !bytes.Contains(body, []byte("</html>")) || bytes.Contains(body, []byte("data-dgst=")):
		return fail("not a complete page")
	}
	return result{c.name, time.Since(begun), ""}
}

// choose picks a click, the usual ones more often.
func choose(from []click) click {
	all := 0
	for _, c := range from {
		all += c.often
	}
	n := rand.IntN(all) //nolint:gosec // as above
	for _, c := range from {
		if n -= c.often; n < 0 {
			return c
		}
	}
	return from[0]
}

// percentile of times in order: so many of a hundred people waited this long or less.
func percentile(times []time.Duration, percent int) time.Duration {
	if len(times) == 0 {
		return 0
	}
	return times[max(0, (len(times)*percent+99)/100-1)]
}

// row is one line of the result, in milliseconds.
type row struct {
	Name                      string `json:"name"`
	Clicks, Failed            int
	Median, P95, P99, Slowest int64
	Problems                  []string `json:",omitempty"`
}

func summary(results []result) (rows []row) {
	byName, names := map[string][]result{}, []string{}
	for _, r := range results {
		if byName[r.name] == nil {
			names = append(names, r.name)
		}
		byName[r.name] = append(byName[r.name], r)
	}
	slices.Sort(names)
	byName["all"] = results
	for _, name := range append(names, "all") {
		line, times := row{Name: name}, []time.Duration{}
		for _, r := range byName[name] {
			line.Clicks++
			times = append(times, r.took)
			if r.problem != "" {
				line.Failed++
				if len(line.Problems) < 3 && name != "all" {
					line.Problems = append(line.Problems, r.problem)
				}
			}
		}
		slices.Sort(times)
		line.Median, line.P95, line.P99, line.Slowest = percentile(times, 50).Milliseconds(), percentile(times, 95).Milliseconds(), percentile(times, 99).Milliseconds(), percentile(times, 100).Milliseconds()
		rows = append(rows, line)
	}
	return rows
}

func run() error {
	address := flag.String("url", "http://127.0.0.1:8080", "where the proxy is")
	file := flag.String("people", "", "JSON file with the people")
	number := flag.Int("at-once", 100, "how many people work at the same time")
	pause := flag.Duration("pause", 10*time.Second, "how long somebody looks at a page, on average")
	duration := flag.Duration("for", time.Minute, "how long to measure")
	warm := flag.Duration("warm", 20*time.Second, "how long people work before that, because every program is slow just after its start")
	alone := flag.Bool("admin", false, "open the pages of administrators one after the other instead")
	flag.Parse()
	content, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var people []person
	if err := json.Unmarshal(content, &people); err != nil {
		return err
	}
	// Each person has a connection of their own, as with browsers.
	transport := &http.Transport{MaxIdleConnsPerHost: *number, IdleConnTimeout: time.Minute, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}
	s := site{&http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, *address}
	ctx := context.Background()
	var results []result
	if *alone {
		for _, p := range people {
			for _, c := range admin {
				if p.Admin {
					results = append(results, s.open(ctx, p, c))
				}
			}
		}
	} else {
		var lock sync.Mutex
		var all sync.WaitGroup
		begin := time.Now().Add(*warm)
		end := begin.Add(*duration)
		for i := range *number {
			all.Go(func() {
				p := people[i%len(people)]
				wait := time.Duration(rand.Float64() * float64(*pause)) //nolint:gosec // as above
				for time.Now().Add(wait).Before(end) {
					time.Sleep(wait)
					counts := time.Now().After(begin)
					r := s.open(ctx, p, choose(clicks))
					if counts {
						lock.Lock()
						results = append(results, r)
						lock.Unlock()
					}
					wait = time.Duration((0.5 + rand.Float64()) * float64(*pause)) //nolint:gosec // as above
				}
			})
		}
		all.Wait()
	}
	out := json.NewEncoder(os.Stdout)
	return out.Encode(summary(results))
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, strings.TrimSpace(err.Error()))
		os.Exit(1)
	}
}
