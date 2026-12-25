package documents_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
)

// solr stands in front of the real one. It remembers what the index proposes, and can fail.
type solr struct {
	*httptest.Server
	t       *testing.T
	mu      sync.Mutex
	ids     []string
	broken  bool
	refuses string // entries with this text
}

func newSolr(t *testing.T) *solr {
	x := &solr{t: t}
	target := testdb.Solr(t, "")
	target.User, target.Path = nil, ""
	proxy := httputil.NewSingleHostReverseProxy(target) //nolint:staticcheck // the header it adds does not matter
	proxy.ModifyResponse = func(r *http.Response) error {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		var a struct {
			Response struct{ Docs []struct{ ID string } }
		}
		if json.Unmarshal(b, &a) == nil {
			x.mu.Lock()
			defer x.mu.Unlock()
			for _, d := range a.Response.Docs {
				x.ids = append(x.ids, d.ID)
			}
		}
		return nil
	}
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		r.Header.Del("Accept-Encoding")
		x.mu.Lock()
		broken, refused := x.broken, x.refuses != "" && strings.Contains(string(b), x.refuses)
		x.mu.Unlock()
		switch {
		case broken:
			http.Error(w, "secret words", http.StatusBadGateway)
		case refused:
			http.Error(w, "secret words", http.StatusBadRequest)
		default:
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *solr) address(account string) string {
	u, _ := url.Parse(x.URL)
	u.User, u.Path = testdb.Solr(x.t, account).User, "/solr"
	return u.String()
}

func (x *solr) fail(broken bool, refuses string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.broken, x.refuses = broken, refuses
}

// proposed returns the documents in all answers since the last time.
func (x *solr) proposed() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	ids := x.ids
	x.ids = nil
	slices.Sort(ids)
	return ids
}

// send changes the index directly and makes all changes visible.
func (x *solr) send(body string) {
	x.t.Helper()
	r, _ := http.NewRequestWithContext(x.t.Context(), http.MethodPost, x.address("dms_index")+"/documents/update?commit=true", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	resp, err := x.Client().Do(r)
	if err != nil {
		x.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		x.t.Fatalf("%s: %d %s", body, resp.StatusCode, b)
	}
}

// indexer returns a worker that has just started.
func (s *system) indexer() *search.Worker {
	s.t.Helper()
	index, err := search.Open(s.solr.address("dms_index"))
	if err != nil {
		s.t.Fatal(err)
	}
	db := s.db.As(s.t, "dms_worker", 2)
	s.t.Cleanup(db.Close)
	return search.NewWorker(db, index, slog.New(slog.DiscardHandler))
}

func (s *system) index() {
	s.t.Helper()
	if err := s.indexer().Look(s.t.Context()); err != nil {
		s.t.Error(err)
	}
	s.solr.send("[]")
	if n := s.db.Count(s.t, `SELECT count(*) FROM search_entries WHERE indexed < wanted`); n != 0 {
		s.t.Errorf("%d entries are still waiting", n)
	}
}

func (p person) results(query string) (out []obj, next any) {
	p.t.Helper()
	body := p.want("200", "GET", "/search"+query, nil)
	for _, r := range body["results"].([]any) {
		out = append(out, r.(obj))
	}
	return out, body["next_cursor"]
}

// found returns the IDs in order.
func (p person) found(query string) []string {
	p.t.Helper()
	ids := []string{}
	results, _ := p.results(query)
	for _, r := range results {
		ids = append(ids, r["document"].(obj)["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

// q returns the titles for the words, best first.
func (p person) q(words string, filters ...string) string {
	p.t.Helper()
	var titles []string
	results, _ := p.results("?q=" + url.QueryEscape(words) + strings.Join(filters, ""))
	for _, r := range results {
		titles = append(titles, r["document"].(obj)["title"].(string))
	}
	return strings.Join(titles, ", ")
}

func TestSearch(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance, legal := a.department("Finance Crew", "FIN", nil), a.department("Legal", "LEG", nil)
	maria := a.person("Maria García")
	contract := a.admin.template("Rental agreement", "", `{"key": "city", "label": "City", "type": "text"}, {"key": "rent", "label": "Rent", "type": "currency", "currency": "EUR", "decimals": 2},
		{"key": "months", "label": "Months", "type": "number"}, {"key": "until", "label": "Until", "type": "date"}, {"key": "extras", "label": "Extras", "type": "multi_select", "options": ["Balcony", "Garage"]},
		{"key": "contact", "label": "Contact", "type": "user"}, {"key": "paid", "label": "Paid", "type": "checkbox"}`)
	urgent := a.admin.tag("Urgent", nil, "Priority one")

	lease, number := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("scan_0815.pdf", "stored"), "title": "Büro_Hamburg lease", "department_id": finance,
		"description": "The first floor of the old post office.\nSigned by both sides <b>today</b>.", "template_id": contract, "tags": []string{urgent},
		"fields": obj{"city": "Hamburg-Altona", "rent": "1250.50", "months": 36, "until": "2029-06-30", "extras": []string{"Garage"}, "contact": maria.id, "paid": true}}))
	a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("letter.pdf", "stored"), "title": "Letter about the office", "department_id": legal, "owner_id": maria.id, "classification": "confidential"})
	a.admin.document("Lease of a car", nil, "internal")
	s.index()

	for words, want := range map[string]string{
		"lease": "Büro_Hamburg lease, Lease of a car", "LEASE hamburg": "Büro_Hamburg lease", "leas": "Lease of a car, Büro_Hamburg lease", "ease": "",
		"buro": "Büro_Hamburg lease", "BÜRO": "Büro_Hamburg lease", "büro_hamburg": "Büro_Hamburg lease",
		number: "Büro_Hamburg lease", "FIN 1": "Büro_Hamburg lease", "000001 lease": "Büro_Hamburg lease, Lease of a car", "FIN/" + year(): "Büro_Hamburg lease",
		"post office": "Büro_Hamburg lease", `"post office"`: "Büro_Hamburg lease", `"office post"`: "", "„post office“": "Büro_Hamburg lease", "office post": "Büro_Hamburg lease",
		"altona": "Büro_Hamburg lease", "1250.50": "Büro_Hamburg lease", "36": "Büro_Hamburg lease", "2029-06-30": "Büro_Hamburg lease", "garage": "Büro_Hamburg lease", "balcony": "",
		"urgent": "Büro_Hamburg lease", "priority": "Büro_Hamburg lease", "rental": "Büro_Hamburg lease", "scan_0815": "Büro_Hamburg lease", "0815": "Büro_Hamburg lease", "finance crew": "Büro_Hamburg lease",
		"garcia": "Letter about the office", // not the lease, although its contact is this person
		"office": "Letter about the office, Büro_Hamburg lease", "office -letter": "Büro_Hamburg lease", `office -"post office"`: "Letter about the office",
		"-lease": "Letter about the office", "true": "", "acme.example": "", maria.id.String(): "", "confidential": "",
		// Nothing of this has a special meaning.
		"title:lease": "", "*:*": "", "*": "", "l*e": "", "lease OR letter": "", "lease AND letter": "", "(lease": "Büro_Hamburg lease, Lease of a car", "{!func}1": "",
		`_query_:"{!lucene}*:*"`: "", `lease\`: "Büro_Hamburg lease, Lease of a car", `"lease`: "Büro_Hamburg lease, Lease of a car", "lease~": "Büro_Hamburg lease, Lease of a car", "[a TO z]": "", "lease^99 && !x": "", "-": "", `"" --`: "",
		strings.Repeat("lease ", 60): "Büro_Hamburg lease, Lease of a car",
	} {
		if got := a.admin.q(words); got != want {
			t.Errorf("%s: got %q, want %q", words, got, want)
		}
	}
	for filter, want := range map[string]string{
		"": "Lease of a car, Letter about the office, Büro_Hamburg lease", "&department=" + finance.String(): "Büro_Hamburg lease", "&template=" + contract: "Büro_Hamburg lease", "&tag=" + urgent: "Büro_Hamburg lease",
		"&owner=me": "Lease of a car, Büro_Hamburg lease", "&owner=" + maria.id.String(): "Letter about the office", "&classification=confidential": "Letter about the office", "&kind=image": "", "&kind=pdf&owner=" + maria.id.String(): "Letter about the office",
		"&workflow=running": "", "&created_from=2020-01-01T00:00:00%2B02:00&sort=oldest": "Büro_Hamburg lease, Letter about the office, Lease of a car", "&created_before=2020-01-01T00:00:00Z": "", "&created_from=2999-01-01T00:00:00Z": "",
	} {
		if got := a.admin.q("", filter); got != want {
			t.Errorf("%s: got %q, want %q", filter, got, want)
		}
	}
	if got := a.admin.q("lease", "&sort=oldest"); got != "Büro_Hamburg lease, Lease of a car" {
		t.Errorf("oldest first: %s", got)
	}
	for _, wrong := range []string{"department=x", "owner=you", "kind=x", "kind=pdf%20OR%20*", "classification=secret", "workflow=x", "sort=title", "created_from=today", "created_before=*]", "cursor=x", "cursor=" + strings.Repeat("A", 40), "q=" + strings.Repeat("a", 501)} {
		a.admin.want("400", "GET", "/search?"+wrong, nil)
	}

	results, _ := a.admin.results("?q=" + url.QueryEscape(`"post office" altona b`))
	snippets, _ := json.Marshal(results[0]["snippets"])
	if want := `[{"in":"details","pieces":[{"hit":false,"text":"The first floor of the old "},{"hit":true,"text":"post office"},{"hit":false`; !strings.HasPrefix(string(snippets), want) || !strings.Contains(string(snippets), `{"hit":true,"text":"Altona"}`) {
		t.Errorf("snippets: %s", snippets)
	}
	if d := results[0]["document"].(obj); d["number"] != number || d["fields"] != nil || d["can_edit"] != true {
		t.Errorf("document: %v", d)
	}

	// Everything that changes is found under its new name, and not under the old one.
	a.admin.patch("204", lease, obj{"title": "Storage", "description": "", "fields": obj{"city": "Bremen"}})
	a.admin.want("201", "POST", "/documents/"+lease+"/versions", obj{"upload_id": a.admin.upload("newer.pdf", "stored")})
	s.index()
	for stmt, id := range map[string]string{
		`UPDATE departments SET name = 'Money' WHERE id = $1`: finance.String(), `UPDATE document_templates SET name = 'Let' WHERE id = $1`: contract,
		`UPDATE tag_names SET name = 'Soon' WHERE main AND tag_id = $1`: urgent, `UPDATE users SET display_name = 'Boss' WHERE id = $1`: a.admin.id.String(),
	} {
		s.db.Exec(t, stmt, id)
		if n := s.db.Count(t, `SELECT count(*) FROM search_entries WHERE indexed < wanted AND document_id = $1`, lease); n != 1 {
			t.Errorf("nobody noticed: %s", stmt)
		}
		s.index()
	}
	if got := a.admin.q("storage bremen newer money let soon boss priority"); got != "Storage" {
		t.Errorf("after changes: %q", got)
	}
	for _, old := range []string{"hamburg", "post office", "scan_0815", "finance", "rental", "urgent"} {
		if got := a.admin.q(old, "&department="+finance.String()); got != "" {
			t.Errorf("%s still finds %s", old, got)
		}
	}
	a.admin.patch("204", lease, obj{"tags": []string{}})
	s.index()
	if got := a.admin.q("soon"); got != "" {
		t.Errorf("without the tag: %s", got)
	}
	workflow := a.admin.workflow(`[{"key": "a", "name": "A", "type": "wait", "days": 1}]`, nil)
	instance := a.admin.start(lease, workflow)
	s.index()
	running := a.admin.q("", "&workflow=running")
	a.admin.want("204", "POST", "/workflow-instances/"+instance+"/cancel", obj{"reason": "x"})
	s.index()
	if cancelled := a.admin.q("", "&workflow=cancelled"); running != "Storage" || cancelled != "Storage" || a.admin.q("", "&workflow=running") != "" {
		t.Errorf("workflow: %s, %s", running, cancelled)
	}
	a.admin.want("204", "DELETE", "/documents/"+lease, nil)
	if got := a.admin.q("storage"); got != "" {
		t.Errorf("in the trash, before the index knows: %s", got)
	}
	s.index()
	s.solr.proposed()
	if got := a.admin.q("storage"); got != "" || len(s.solr.proposed()) != 0 {
		t.Errorf("in the trash: %s", got)
	}
	a.admin.want("204", "POST", "/documents/"+lease+"/restore", nil)
	s.index()
	if got := a.admin.q("storage"); got != "Storage" {
		t.Errorf("restored: %q", got)
	}
}

func TestSearchInPages(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	reader, other := a.person("reader"), a.person("other")
	team := a.department("Team", "", nil)
	a.join(reader, team, false)
	var want []string
	for i := range 23 {
		class := "internal"
		if i%3 == 0 {
			class = "confidential"
		}
		id, _ := a.admin.document(fmt.Sprint("Plan ", i), team, class)
		if class == "internal" {
			want = append(want, id)
		}
	}
	s.index()
	// The index does not know yet that these are gone.
	for _, id := range want[3:9] {
		s.db.Exec(t, `UPDATE documents SET classification = 'confidential' WHERE id = $1`, id)
	}
	want = slices.Concat(want[:3], want[9:])
	for _, order := range []string{"", "&sort=newest"} {
		var got []string
		pages, cursor := 0, ""
		for {
			results, next := reader.results("?q=plan&limit=3" + order + cursor)
			for _, r := range results {
				got = append(got, r["document"].(obj)["id"].(string))
			}
			pages++
			if next == nil {
				break
			}
			if len(results) != 3 {
				t.Errorf("page %d has %d results", pages, len(results))
			}
			cursor = "&cursor=" + next.(string)
			other.want("400", "GET", "/search?q=plan"+cursor, nil)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) || pages != 3 {
			t.Errorf("%d pages with %d documents: %v, want %v", pages, len(got), got, want)
		}
	}
	if _, next := other.results("?q=plan&limit=3"); next != nil {
		t.Error("somebody learns that there is more")
	}
}

// Whatever the index says, only the database decides who sees something.
func TestTheIndexNeverDecides(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	insider, outsider := a.person("insider"), a.person("outsider")
	team := a.department("Team", "", nil)
	a.join(insider, team, false)
	id, _ := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("a.pdf", "stored"), "title": "Merger", "description": "We buy the Zebra company", "department_id": team}))
	theirs, _ := b.admin.document("Merger of others", nil, "internal")
	s.index()
	if insider.q("zebra") != "Merger" || outsider.q("zebra") != "" || b.admin.q("zebra") != "" || a.admin.q("merger") != "Merger" || b.admin.q("merger") != "Merger of others" {
		t.Error("the right people do not find it, or others do")
	}

	empty := func(what string, p person, query string) {
		t.Helper()
		w := p.send("GET", "/search"+query, nil)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"next_cursor":null,"results":[]}` {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	// The index still says that everybody in the team may see it.
	s.db.Exec(t, `UPDATE documents SET classification = 'confidential' WHERE id = $1`, id)
	empty("confidential now", insider, "?q=zebra")
	s.db.Exec(t, `UPDATE documents SET classification = 'internal' WHERE id = $1`, id)
	a.grant(a.role("documents.view"), insider, nil, "deny")
	s.solr.proposed()
	empty("denied", insider, "?q=zebra")
	if len(s.solr.proposed()) != 0 {
		t.Error("the index was asked for somebody who may see nothing")
	}
	auditor := a.person("auditor")
	a.grant(a.role("documents.view"), auditor, nil, "allow")
	if s.index(); auditor.q("zebra") != "Merger" {
		t.Error("the auditor does not find it")
	}
	a.grant(a.role("documents.view"), auditor, team, "deny")
	s.solr.proposed()
	empty("denied in the department", auditor, "?q=zebra")
	if len(s.solr.proposed()) != 0 {
		t.Error("the index does not know that the department is denied")
	}
	// An index that somebody has manipulated, or that mixes up tenants.
	s.solr.send(fmt.Sprintf(`[{"id": %q, "tenant": %q, "stamp": 999, "trash": false, "owner": %q, "title": "Zebra", "details": ["Zebra secret"]},
		{"id": %q, "tenant": %q, "stamp": 1, "trash": false, "owner": %q, "title": "Zebra", "details": ["Zebra secret"]}]`,
		theirs, a.id, outsider.id, uuid.NewV7(), a.id, outsider.id))
	s.solr.proposed()
	empty("of another tenant", outsider, "?q=zebra")
	if n := len(s.solr.proposed()); n != 2 {
		t.Errorf("the index proposed %d, this test shows nothing", n)
	}
	empty("filter of another tenant", b.admin, "?owner="+a.admin.id.String())
}

// Several workers write while people change things. In the end the index knows the last state.
func TestIndexDuringManyChanges(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	const docs, changes = 6, 30
	ids := make([]string, docs)
	for i := range ids {
		ids[i], _ = a.admin.document(fmt.Sprint("start ", i), nil, "internal")
	}
	stop := make(chan struct{})
	var writers, workers sync.WaitGroup
	for range 4 {
		w := s.indexer()
		workers.Go(func() {
			for {
				if err := w.Look(t.Context()); err != nil {
					t.Error(err)
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	for i, id := range ids {
		writers.Go(func() {
			for n := range changes {
				s.db.Exec(t, `UPDATE documents SET title = $2 WHERE id = $1`, id, fmt.Sprintf("state%d of%d", n, i))
				if n%7 == i {
					time.Sleep(5 * time.Millisecond)
				}
			}
		})
	}
	writers.Wait()
	close(stop)
	workers.Wait()
	s.index()
	if got := a.admin.found(fmt.Sprintf("?q=state%d", changes-1)); len(got) != docs {
		t.Errorf("only %d of %d have their last title", len(got), docs)
	}
	if got := a.admin.found("?q=state1"); len(got) != 6 { // also the beginning of state10 to state19: none of them is the last
		if len(got) != 0 {
			t.Errorf("%d have an old title", len(got))
		}
	}
}

func TestIndexDuringFailures(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	a.admin.document("Apple", nil, "internal")
	bad, _ := a.admin.document("Banana", nil, "internal")
	a.admin.document("Cherry", nil, "internal")
	b.admin.document("Date", nil, "internal")
	w := s.indexer()

	s.solr.fail(true, "")
	if err := w.Look(t.Context()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("without the index: %v", err)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM search_entries WHERE attempts = 0 AND next_try_at <= now() AND problem = ''`); n != 4 {
		t.Errorf("%d of 4 can be tried again at once", n)
	}
	a.admin.want("503 SEARCH_UNAVAILABLE", "GET", "/search?q=apple", nil)
	a.admin.want("200", "GET", "/documents?q=apple", nil)
	if w.Check(t.Context()) == nil {
		t.Error("the worker does not notice")
	}

	// One document that the index refuses does not hold up the others.
	s.solr.fail(false, bad)
	if err := w.Look(t.Context()); err != nil {
		t.Error(err)
	}
	s.solr.send("[]")
	if a.admin.q("apple") != "Apple" || a.admin.q("cherry") != "Cherry" || b.admin.q("date") != "Date" || a.admin.q("banana") != "" {
		t.Error("the others are not found")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM search_entries WHERE document_id = $1 AND attempts = 1 AND next_try_at > now() + interval '50 seconds' AND problem = 'the search index answered 400'`, bad); n != 1 {
		t.Error("the refused one is not planned for later")
	}
	s.solr.fail(false, "")
	if err := w.Look(t.Context()); err != nil || s.db.Count(t, `SELECT count(*) FROM search_entries WHERE indexed < wanted`) != 1 {
		t.Error("it did not wait:", err)
	}
	s.db.Exec(t, `UPDATE search_entries SET next_try_at = now()`)
	s.index()
	if n := s.db.Count(t, `SELECT count(*) FROM search_entries WHERE attempts > 0 OR problem <> ''`); n != 0 || a.admin.q("banana") != "Banana" {
		t.Error("it did not recover")
	}

	// Suspended tenants wait.
	b.admin.document("Elder", nil, "internal")
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE slug = 'other'`)
	if err := w.Look(t.Context()); err != nil || s.db.Count(t, `SELECT count(*) FROM search_entries WHERE indexed < wanted`) != 1 {
		t.Error(err)
	}
}

func TestIndexRepairsItself(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	lost, _ := a.admin.document("Lost", nil, "internal")
	old, _ := a.admin.document("Old", nil, "internal")
	future, _ := a.admin.document("Future", nil, "internal")
	a.admin.document("Fine", nil, "internal")
	b.admin.document("Neighbour", nil, "internal")
	s.index()
	w := s.indexer()
	repair := func() int {
		t.Helper()
		if err := w.Compare(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s.db.Count(t, `SELECT count(*) FROM search_entries WHERE indexed < wanted`)
	}
	later := func() {
		s.db.Exec(t, `UPDATE search_entries SET indexed_at = indexed_at - interval '1 hour'`)
		s.db.Exec(t, `UPDATE search_checks SET due_at = now()`)
	}
	repair() // the first time for these tenants: everything is written
	s.index()
	if later(); repair() != 0 {
		t.Error("something is wrong with a good index")
	}

	stranger := uuid.NewV7()
	entry := `{"id": %q, "tenant": %q, "stamp": %d, "trash": false, "owner": %q, "title": %q}`
	s.solr.send(fmt.Sprintf(`{"delete": [%q, %q, %q]}`, lost, old, future))
	s.solr.send("[" + strings.Join([]string{
		fmt.Sprintf(entry, old, a.id, 1, a.admin.id, "Ancient"), fmt.Sprintf(entry, future, a.id, 77, a.admin.id, "Science fiction"), fmt.Sprintf(entry, stranger, a.id, 1, a.admin.id, "Strange"),
	}, ", ") + "]")
	s.db.Exec(t, `UPDATE search_entries SET indexed_at = now()`)
	s.db.Exec(t, `UPDATE search_checks SET due_at = now()`)
	if n := repair(); n != 1 {
		t.Errorf("%d differences right after writing, only the one from the future is certain", n)
	}
	if later(); repair() != 3 { // the one from before is still waiting
		t.Error("not every difference was noticed")
	}
	s.index()
	s.solr.proposed()
	if a.admin.q("lost") != "Lost" || a.admin.q("old") != "Old" || a.admin.q("future") != "Future" || a.admin.q("strange") != "" || a.admin.q("ancient") != "" || a.admin.q("fiction") != "" {
		t.Error("the index is not repaired")
	}
	if len(s.solr.proposed()) != 3 {
		t.Error("the stranger is still there")
	}

	// A new meaning of the fields: everything is written again, but found all the time.
	if repair() != 0 {
		t.Error("compared again too early")
	}
	s.db.Exec(t, `UPDATE search_checks SET format = 0 WHERE tenant_id = $1`, a.id.String())
	if n := repair(); n != 4 || a.admin.q("fine") != "Fine" {
		t.Errorf("%d are written again, want 4", n)
	}
	s.index()
}
