package documents_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"
)

func (p person) tag(name string, department *uuid.UUID, synonyms ...string) string {
	p.t.Helper()
	return p.want("201", "POST", "/tags", obj{"name": name, "department_id": department, "synonyms": synonyms})["id"].(string)
}

func (p person) tagsOf(document string) string {
	p.t.Helper()
	var out []string
	for _, tag := range p.get(document)["tags"].([]any) {
		out = append(out, tag.(obj)["name"].(string))
	}
	return strings.Join(out, ", ")
}

func (p person) tagNames(path string) string {
	p.t.Helper()
	var out []string
	for _, tag := range p.want("200", "GET", path, nil)["tags"].([]any) {
		out = append(out, tag.(obj)["name"].(string))
	}
	return strings.Join(out, ", ")
}

func TestTagLibrary(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	company := a.department("Company", "", nil)
	sales, legal := a.department("Sales", "", company), a.department("Legal", "", company)
	member, manager := a.person("member"), a.person("manager")
	a.join(manager, sales, true)

	urgent := a.admin.tag("Urgent", nil, "Important", "ASAP")
	offer := manager.tag("Offer", sales)
	member.want("403", "POST", "/tags", obj{"name": "x"})
	manager.want("403", "POST", "/tags", obj{"name": "x"})
	manager.want("403", "POST", "/tags", obj{"name": "x", "department_id": legal})
	manager.want("403", "PATCH", "/tags/"+urgent, obj{"name": "x"})
	manager.want("403", "DELETE", "/tags/"+urgent, nil)
	manager.want("403", "POST", "/tags/"+offer+"/merge", obj{"into": urgent})
	manager.want("403", "POST", "/tags/"+urgent+"/merge", obj{"into": offer})
	for _, wrong := range []obj{{"name": ""}, {"name": strings.Repeat("x", 101)}, {"name": "x", "synonyms": []any{" "}}, {"name": "x", "synonyms": make([]string, 21)}} {
		a.admin.want("400", "POST", "/tags", wrong)
	}
	a.admin.want("400", "POST", "/tags", obj{"name": "x", "department_id": other.department("x", "", nil)})
	for _, taken := range []obj{{"name": "URGENT"}, {"name": "important"}, {"name": "x", "synonyms": []any{"urgent"}}, {"name": "x", "synonyms": []any{"X"}}} {
		a.admin.want("409 NAME_TAKEN", "POST", "/tags", taken)
	}
	other.admin.tag("Urgent", nil) // every tenant has its own words
	other.admin.want("404", "PATCH", "/tags/"+urgent, obj{"name": "x"})
	other.admin.want("404", "DELETE", "/tags/"+urgent, nil)
	other.admin.want("404", "POST", "/tags/"+urgent+"/merge", obj{"into": other.admin.tag("y", nil)})
	other.admin.want("400", "POST", "/tags/"+other.admin.tag("z", nil)+"/merge", obj{"into": urgent})

	for query, want := range map[string]string{"": "Offer, Urgent", "?q=IMPORT": "Urgent", "?q=x": "", "?limit=1": "Offer"} {
		if got := member.tagNames("/tags" + query); got != want {
			t.Errorf("%s: %s", query, got)
		}
	}
	id, _ := a.admin.document("Plan", sales, "internal")
	a.admin.patch("204", id, obj{"tags": []any{urgent, offer, urgent}})
	list := manager.want("200", "GET", "/tags", nil)["tags"].([]any)
	if o, u := list[0].(obj), list[1].(obj); o["documents"] != 1.0 || o["can_manage"] != true || o["department"].(obj)["name"] != "Sales" || u["documents"] != nil || u["can_manage"] != false || !same(u["synonyms"], `["ASAP","Important"]`) {
		t.Errorf("for the manager: %v", list)
	}

	if one := manager.want("200", "GET", "/tags/"+offer, nil); one["name"] != "Offer" || one["can_manage"] != true || one["documents"] != 1.0 {
		t.Errorf("one tag: %v", one)
	}
	other.admin.want("404", "GET", "/tags/"+offer, nil)
	for _, test := range []struct {
		p    person
		want string
	}{{member, `{"departments":[],"everywhere":false}`}, {manager, `{"departments":["` + sales.String() + `"],"everywhere":false}`}} {
		if got := test.p.want("200", "GET", "/tags", nil)["can_create"]; !same(got, test.want) {
			t.Errorf("where to make tags: %v, want %s", got, test.want)
		}
	}
	if a.admin.want("200", "GET", "/tags", nil)["can_create"].(obj)["everywhere"] != true {
		t.Error("administrators cannot make tags")
	}

	a.admin.want("204", "PATCH", "/tags/"+urgent, obj{"name": "Very urgent"})
	if list := member.want("200", "GET", "/tags?q=very", nil)["tags"].([]any); !same(list[0].(obj)["synonyms"], `["ASAP","Important"]`) {
		t.Errorf("a new name took the synonyms: %v", list)
	}
	a.admin.want("204", "PATCH", "/tags/"+urgent, obj{"synonyms": []any{"Hurry"}})
	if member.tagNames("/tags?q=hurry") != "Very urgent" || member.tagNames("/tags?q=asap") != "" || a.admin.tagsOf(id) != "Offer, Very urgent" {
		t.Error("new synonyms")
	}
	a.admin.want("409 TAG_IN_USE", "DELETE", "/tags/"+urgent, nil)
	a.admin.patch("204", id, obj{"tags": []any{}})
	a.admin.want("204", "DELETE", "/tags/"+urgent, nil)
	a.admin.tag("Hurry", nil) // its words are free again
}

func TestTagsOnDocuments(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	company := a.department("Company", "", nil)
	sales, legal := a.department("Sales", "", company), a.department("Legal", "", company)
	owner, manager := a.person("owner"), a.person("manager")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	a.join(manager, sales, true)
	plain, everywhere, forSales, forLegal := a.admin.tag("Plain", nil), a.admin.tag("Company-wide", company), a.admin.tag("For sales", sales), a.admin.tag("For legal", legal)
	audit := a.admin.tag("Audit", nil)
	checked := manager.want("201", "POST", "/tags", obj{"name": "Checked", "department_id": sales, "restricted": true})["id"].(string)
	a.admin.want("204", "PATCH", "/tags/"+audit, obj{"restricted": true})
	old := a.admin.tag("Old", nil)
	id, _ := owner.document("Plan", sales, "confidential")

	set := func(p person, want string, list ...string) {
		t.Helper()
		p.patch(want, id, obj{"tags": append([]string{}, list...)})
	}
	set(owner, "204", plain, everywhere, forSales, old)
	for _, wrong := range []string{forLegal, audit, checked, uuid.NewV7().String(), other.admin.tag("x", nil)} {
		set(owner, "400", plain, wrong)
	}
	set(manager, "400", audit) // only for people who manage tags of the whole organization
	set(manager, "204", plain, everywhere, forSales, old, checked)
	set(owner, "403", plain, everywhere, forSales, old) // removing a restricted one
	a.admin.want("204", "PATCH", "/tags/"+old, obj{"active": false})
	set(owner, "204", plain, forSales, old, checked) // it stays where it is
	set(owner, "204", plain, forSales, checked)
	set(owner, "400", plain, forSales, checked, old)
	if got := owner.tagsOf(id); got != "Checked, For sales, Plain" {
		t.Errorf("tags: %s", got)
	}
	many := []string{}
	for i := range 51 {
		many = append(many, a.admin.tag(fmt.Sprint("t", i), nil))
	}
	set(manager, "400", many...)
	set(a.admin, "204", many[:50]...)
	set(a.admin, "204", plain, forSales, checked)

	// Moving the document does not take its tags away.
	a.admin.patch("204", id, obj{"department_id": legal})
	if got := owner.tagsOf(id); got != "Checked, For sales, Plain" {
		t.Errorf("after moving: %s", got)
	}
	// The new department counts for tags in the same request.
	a.admin.patch("204", id, obj{"department_id": sales, "tags": []any{forSales}})
	a.admin.patch("400", id, obj{"department_id": legal, "tags": []any{forSales, checked}})
	if owner.titles("?tag="+forSales) != "Plan" || owner.titles("?tag="+plain) != "" || manager.titles("?tag="+forSales) != "Plan" || a.person("nobody").titles("?tag="+forSales) != "" {
		t.Error("lists by tag")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.changed' AND details #> '{tags,added}' ? $1`, checked); n != 2 {
		t.Errorf("%d audit entries", n)
	}
}

func TestMergingTags(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	sales, legal := a.department("Sales", "", nil), a.department("Legal", "", nil)
	bill, invoice, forSales, forLegal := a.admin.tag("Bill", nil, "Receipt"), a.admin.tag("Invoice", nil), a.admin.tag("S", sales), a.admin.tag("L", legal)
	kind := a.admin.want("201", "POST", "/document-templates", obj{"name": "Bills"})["id"].(string)
	a.admin.want("204", "PATCH", "/document-templates/"+kind, obj{"revision": 1, "draft": obj{"tags": []any{bill}}})
	a.admin.want("200", "POST", "/document-templates/"+kind+"/publish", obj{"revision": 2})
	one, _ := a.admin.document("One", nil, "internal")
	both, _ := a.admin.document("Both", nil, "internal")
	a.admin.patch("204", one, obj{"tags": []any{bill}})
	a.admin.patch("204", both, obj{"tags": []any{bill, invoice}})
	waiting := a.admin.upload("w.pdf", "waiting")
	a.admin.want("202", "POST", "/documents", obj{"upload_id": waiting, "title": "Waiting", "department_id": sales, "tags": []any{forSales}})

	for from, into := range map[string]string{bill: bill, invoice: forSales, forLegal: forSales, forSales: uuid.NewV7().String()} {
		a.admin.want("400", "POST", "/tags/"+from+"/merge", obj{"into": into})
	}
	a.admin.want("204", "POST", "/tags/"+forSales+"/merge", obj{"into": bill})
	a.admin.want("204", "POST", "/tags/"+bill+"/merge", obj{"into": invoice})
	a.admin.want("404", "POST", "/tags/"+bill+"/merge", obj{"into": invoice})
	a.admin.want("404", "GET", "/tags/"+bill, nil)
	if got := a.admin.want("200", "GET", "/document-templates/"+kind, nil)["suggested_tags"]; !same(got, `[{"id":"`+invoice+`","name":"Invoice"}]`) {
		t.Errorf("tags of the template: %v", got)
	}
	if err := a.admin.stored(waiting, "w.pdf"); err != nil {
		t.Fatal(err)
	}
	if got := a.admin.titles("?tag=" + invoice); got != "Waiting, Both, One" {
		t.Errorf("documents: %s", got)
	}
	if got := a.admin.tagsOf(both); got != "Invoice" {
		t.Errorf("tags: %s", got)
	}
	list := a.admin.want("200", "GET", "/tags?q=receipt", nil)["tags"].([]any)
	if len(list) != 1 || !same(list[0].(obj)["synonyms"], `["Bill","Receipt","S"]`) {
		t.Errorf("synonyms: %v", list)
	}
	if got := a.admin.tagNames("/tags"); got != "Invoice, L" {
		t.Errorf("library: %s", got)
	}
	if got := a.admin.tagNames("/tags/suggestions?template=" + kind); got != "Invoice" { // the template still names the old tag
		t.Errorf("suggestion of the template: %s", got)
	}
}

func TestMergedTagsDoNotGetInTheWay(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	var many []string
	for i := range 20 {
		many = append(many, fmt.Sprint("s", i))
	}
	into, from := a.admin.tag("Into", nil, many...), a.admin.tag("From", nil)
	a.admin.want("204", "POST", "/tags/"+from+"/merge", obj{"into": into})
	a.admin.want("204", "PATCH", "/tags/"+into, obj{"name": "New name"}) // with 21 synonyms
	a.admin.want("400", "PATCH", "/tags/"+into, obj{"synonyms": append(many, "x", "y")})
	a.admin.want("204", "DELETE", "/tags/"+into, nil)
	if n := s.db.Count(t, `SELECT count(*) FROM tags`) + s.db.Count(t, `SELECT count(*) FROM tag_names`); n != 0 {
		t.Errorf("%d rows are left", n)
	}
}

// waiting returns when so many requests wait for a lock.
func (s *system) waiting(count int) {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); s.db.Count(s.t, `SELECT count(*) FROM pg_locks JOIN pg_stat_activity USING (pid) WHERE datname = current_database() AND NOT granted`) < count; {
		if time.Now().After(end) {
			s.t.Fatal("nobody waits")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A document that gets a tag while it is merged or deleted ends with the other one or
// without it. A lock on the names stops the request that takes the tag away in the middle.
func TestTaggingWhileTheTagGoesAway(t *testing.T) {
	for want, away := range map[string]func(p person, from, into string) int{
		"Into": func(p person, from, into string) int {
			return p.send("POST", "/tags/"+from+"/merge", obj{"into": into}).Code
		},
		"": func(p person, from, _ string) int { return p.send("DELETE", "/tags/"+from, nil).Code },
	} {
		t.Run(want, func(t *testing.T) {
			s := start(t)
			a := s.tenant("acme")
			from, into := a.admin.tag("From", nil), a.admin.tag("Into", nil)
			id, _ := a.admin.document("Plan", nil, "internal")
			hold, err := s.db.Owner.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer hold.Rollback() //nolint:errcheck // only after a failure
			if _, err := hold.Exec(`SELECT FROM tag_names WHERE tag_id = $1 FOR UPDATE`, from); err != nil {
				t.Fatal(err)
			}
			gone, tagged := make(chan int, 1), make(chan int, 1)
			go func() { gone <- away(a.admin, from, into) }()
			s.waiting(1)
			go func() {
				tagged <- a.admin.send("PATCH", "/documents/"+id, obj{"revision": 1, "tags": []any{from}}).Code
			}()
			s.waiting(2)
			if err := hold.Rollback(); err != nil {
				t.Fatal(err)
			}
			if g, p := <-gone, <-tagged; g != 204 || p != 204 || a.admin.tagsOf(id) != want {
				t.Errorf("%d %d %q", g, p, a.admin.tagsOf(id))
			}
			if n := s.db.Count(t, `SELECT count(*) FROM document_tags WHERE tag_id = $1`, from); n != 0 {
				t.Error("the document has a tag that no longer exists")
			}
		})
	}
}

func TestTagSuggestions(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	company := a.department("Company", "", nil)
	sales := a.department("Sales", "", company)
	team := a.department("Team", "", sales)
	member := a.person("member")
	invoice := a.admin.tag("Invoice", nil, "Bill")
	a.admin.tag("Pro forma invoice", nil)
	a.admin.tag("Offer", company)
	a.admin.tag("Billing address", sales)
	a.admin.want("201", "POST", "/tags", obj{"name": "Invoice checked", "restricted": true})
	a.admin.want("204", "PATCH", "/tags/"+a.admin.tag("Invoice old", nil), obj{"active": false})
	a.admin.tag("C++ (code)", nil)
	kind := a.admin.want("201", "POST", "/document-templates", obj{"name": "Bills"})["id"].(string)
	a.admin.want("204", "PATCH", "/document-templates/"+kind, obj{"revision": 1, "draft": obj{"tags": []any{invoice}}})
	a.admin.want("200", "POST", "/document-templates/"+kind+"/publish", obj{"revision": 2})
	for _, test := range []struct {
		p     person
		query url.Values
		want  string
	}{
		{member, url.Values{"q": {"inv"}}, "Invoice, Pro forma invoice"}, // those that begin with it come first
		{a.admin, url.Values{"q": {"inv"}}, "Invoice, Invoice checked, Pro forma invoice"},
		{member, url.Values{"q": {"bill"}}, "Invoice"}, // a synonym
		{member, url.Values{"q": {"bill"}, "department": {sales.String()}}, "Billing address, Invoice"},
		{member, url.Values{"q": {"off"}}, ""},
		{member, url.Values{"q": {"off"}, "department": {team.String()}}, "Offer"}, // from two departments above
		{member, url.Values{"q": {"%"}}, ""},
		{member, url.Values{}, ""},
		{member, url.Values{"text": {"Our BILL, January"}}, "Invoice"},
		{member, url.Values{"text": {"Our billing"}}, ""}, // only whole words
		{member, url.Values{"text": {"C (code) review"}}, "C++ (code)"},
		{member, url.Values{"template": {kind}, "text": {"offer.pdf"}, "department": {company.String()}}, "Invoice, Offer"},
	} {
		if got := test.p.tagNames("/tags/suggestions?" + test.query.Encode()); got != test.want {
			t.Errorf("%v: %s, want %s", test.query, got, test.want)
		}
	}
	member.want("400", "GET", "/tags/suggestions?department=x", nil)
}
