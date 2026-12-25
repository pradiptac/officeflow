package documents_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"
)

func fields(list string) []any {
	var out []any
	if err := json.Unmarshal([]byte("["+list+"]"), &out); err != nil {
		panic(err)
	}
	return out
}

func (p person) revisionOf(template string) int {
	return p.db.Count(p.t, `SELECT revision FROM document_templates WHERE id = $1`, template)
}

func (p person) publish(template, list string) {
	p.t.Helper()
	p.want("204", "PATCH", "/document-templates/"+template, obj{"revision": p.revisionOf(template), "draft": obj{"fields": fields(list)}})
	p.want("200", "POST", "/document-templates/"+template+"/publish", obj{"revision": p.revisionOf(template)})
}

// template publishes one.
func (p person) template(name, code, list string) string {
	p.t.Helper()
	body := obj{"name": name}
	if code != "" {
		body["code"] = code
	}
	id := p.want("201", "POST", "/document-templates", body)["id"].(string)
	p.publish(id, list)
	return id
}

func (p person) get(id string) obj { p.t.Helper(); return p.want("200", "GET", "/documents/"+id, nil) }

func (p person) patch(want, id string, body obj) {
	p.t.Helper()
	body["revision"] = p.db.Count(p.t, `SELECT revision FROM documents WHERE id = $1`, id)
	p.want(want, "PATCH", "/documents/"+id, body)
}

func same(got any, want string) bool {
	raw, _ := json.Marshal(got)
	return string(raw) == want
}

func TestTemplates(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	member, editor := a.person("member"), a.person("editor")
	a.grant(a.role("templates.manage"), editor, nil, "allow")

	id := editor.want("201", "POST", "/document-templates", obj{"name": "Invoice", "code": "INV"})["id"].(string)
	path := "/document-templates/" + id
	for _, wrong := range []obj{{"name": " "}, {"name": "x", "code": "inv"}, {"name": "x", "code": "ABCDEFGHIJK"}} {
		editor.want("400", "POST", "/document-templates", wrong)
	}
	editor.want("409 NAME_TAKEN", "POST", "/document-templates", obj{"name": "INVOICE"})

	// Nobody else sees it before it is published, and only people with the permission change it.
	member.want("404", "GET", path, nil)
	member.want("403", "GET", "/document-templates?all=true", nil)
	member.want("403", "POST", "/document-templates", obj{"name": "x"})
	member.want("403", "PATCH", path, obj{"revision": 1, "name": "x"})
	member.want("403", "POST", path+"/publish", obj{"revision": 1})
	member.want("403", "DELETE", path, nil)
	names := func(p person, query string) string {
		var out []string
		for _, one := range p.want("200", "GET", "/document-templates"+query, nil)["templates"].([]any) {
			if one.(obj)["draft"] != nil {
				t.Error("a list shows a draft")
			}
			out = append(out, one.(obj)["name"].(string))
		}
		return strings.Join(out, ", ")
	}
	if names(member, "") != "" || names(editor, "?all=true") != "Invoice" {
		t.Error("lists before the publication")
	}

	draft := obj{"description": "Bills", "classification": "confidential", "fields": fields(`{"key": "amount", "label": "Amount", "type": "decimal", "decimals": 2}`)}
	editor.want("204", "PATCH", path, obj{"revision": 1, "draft": draft})
	editor.want("409 CHANGED_MEANWHILE", "PATCH", path, obj{"revision": 1, "draft": draft})
	editor.want("409 CHANGED_MEANWHILE", "POST", path+"/publish", obj{"revision": 1})
	editor.want("400", "PATCH", path, obj{"revision": 2, "draft": obj{"fields": fields(`{"key": "amount", "label": "Amount", "type": "money"}`)}})
	editor.want("400", "PATCH", path, obj{"revision": 2, "draft": obj{"tags": []any{uuid.NewV7()}}})
	if got := editor.want("200", "POST", path+"/publish", obj{"revision": 2}); got["version"] != 1.0 {
		t.Errorf("published: %v", got)
	}
	editor.want("409 NOTHING_TO_PUBLISH", "POST", path+"/publish", obj{"revision": 3})
	editor.want("409 TEMPLATE_PUBLISHED", "DELETE", path, nil)

	got := member.want("200", "GET", path, nil)
	if got["version"] != 1.0 || got["draft"] != nil || got["versions"] != nil || got["definition"].(obj)["classification"] != "confidential" {
		t.Errorf("for members: %v", got)
	}
	// A new draft changes nothing until it is published, and then only the current version.
	editor.want("204", "PATCH", path, obj{"revision": 3, "draft": obj{"fields": fields(`{"key": "amount", "label": "Total", "type": "text"}`)}})
	editor.want("400", "POST", path+"/publish", obj{"revision": 4}) // the key had another type
	editor.want("204", "PATCH", path, obj{"revision": 4, "draft": obj{"fields": fields(`{"key": "amount", "label": "Total", "type": "decimal"}`)}})
	first := func(d any) any { return d.(obj)["fields"].([]any)[0].(obj)["label"] }
	if got := member.want("200", "GET", path, nil); first(got["definition"]) != "Amount" || got["has_draft"] != true || got["draft"] != nil {
		t.Errorf("with a draft: %v", got)
	}
	editor.want("200", "POST", path+"/publish", obj{"revision": 5})
	got = editor.want("200", "GET", path, nil)
	if first(got["definition"]) != "Total" || got["draft"] != nil || len(got["versions"].([]any)) != 2 || got["versions"].([]any)[1].(obj)["published_by"] != "editor" {
		t.Errorf("second version: %v", got)
	}
	if !same(got["keys"], `{"amount":"decimal"}`) || member.want("200", "GET", path, nil)["keys"] != nil {
		t.Errorf("keys: %v", got["keys"])
	}
	if first(member.want("200", "GET", path+"/versions/1", nil)) != "Amount" {
		t.Error("the first version has changed")
	}
	for _, unknown := range []string{"0", "3", "x"} {
		member.want("404", "GET", path+"/versions/"+unknown, nil)
	}

	// Switched off, it is no longer offered, but documents still need it.
	editor.want("204", "PATCH", path, obj{"revision": 6, "active": false, "code": nil, "name": "Old invoice"})
	a.admin.want("400", "POST", "/documents", obj{"upload_id": a.admin.upload("a.pdf", "stored"), "template_id": id})
	if names(member, "") != "" || member.want("200", "GET", path, nil)["code"] != nil {
		t.Error("it is still offered")
	}
	unused := editor.want("201", "POST", "/document-templates", obj{"name": "Mistake"})["id"].(string)
	editor.want("204", "DELETE", "/document-templates/"+unused, nil)
	editor.want("404", "GET", "/document-templates/"+unused, nil)

	other := s.tenant("other")
	other.admin.want("404", "GET", path, nil)
	other.admin.want("404", "GET", path+"/versions/1", nil)
	other.admin.want("404", "PATCH", path, obj{"revision": 7, "name": "x"})
	other.admin.want("404", "POST", path+"/publish", obj{"revision": 7})
	other.admin.want("404", "DELETE", path, nil)
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE resource_type = 'template'`); n != 9 {
		t.Errorf("%d audit entries", n)
	}
}

func TestDocumentsKeepTheirTemplateVersion(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	a.admin.want("200", "PUT", "/document-settings", obj{"company_code": "ACME", "number_format": "{template}/{sequence}", "time_zone": "UTC", "financial_year_start": 1, "text_languages": []string{"eng"}})
	kind := a.admin.template("Invoice", "INV", `{"key": "amount", "label": "Amount", "type": "decimal", "decimals": 2, "required": true}, {"key": "state", "label": "State", "type": "select", "options": ["Open", "Paid"], "default": "Open"}`)

	create := func(p person, state string, body obj) obj {
		t.Helper()
		body["upload_id"] = p.upload("bill.pdf", state)
		want := "201"
		if state == "waiting" {
			want = "202"
		}
		out := p.want(want, "POST", "/documents", body)
		if state == "waiting" {
			p.store(body["upload_id"].(string), "x")
			if err := p.stored(body["upload_id"].(string), "bill.pdf"); err != nil {
				t.Fatal(err)
			}
			return nil
		}
		return out
	}
	a.admin.want("400", "POST", "/documents", obj{"upload_id": a.admin.upload("a.pdf", "stored"), "template_id": kind})
	a.admin.want("400", "POST", "/documents", obj{"upload_id": a.admin.upload("a.pdf", "stored"), "template_id": uuid.NewV7(), "fields": obj{}})
	a.admin.want("400", "POST", "/documents", obj{"upload_id": a.admin.upload("a.pdf", "stored"), "fields": obj{"amount": "5"}})
	id, number := registered(create(a.admin, "stored", obj{"template_id": kind, "fields": obj{"amount": "5"}}))
	d := a.admin.get(id)
	if number != "INV/000001" || !same(d["fields"], `{"amount":"5.00","state":"Open"}`) || d["template"].(obj)["version"] != 1.0 {
		t.Errorf("document: %s %v", number, d)
	}
	if _, plain := a.admin.document("Plain", nil, "internal"); plain != "DOC/000001" {
		t.Errorf("without a template: %s", plain)
	}

	// The second version makes another field necessary. Existing documents do not care.
	a.admin.publish(kind, `{"key": "amount", "label": "Amount", "type": "decimal", "decimals": 2}, {"key": "supplier", "label": "Supplier", "type": "text", "required": true}`)
	d = a.admin.get(id)
	if d["template"].(obj)["version"] != 1.0 || d["template"].(obj)["latest"] != 2.0 || d["template"].(obj)["fields"].([]any)[1].(obj)["key"] != "state" {
		t.Errorf("after a new version: %v", d["template"])
	}
	a.admin.patch("400", id, obj{"fields": obj{"supplier": "X"}})
	a.admin.patch("400", id, obj{"fields": obj{"state": "Paid"}}) // amount is required, and nothing is filled in silently
	a.admin.patch("204", id, obj{"fields": obj{"amount": "6"}})
	if d := a.admin.get(id); !same(d["fields"], `{"amount":"6.00"}`) || d["template"].(obj)["version"] != 1.0 {
		t.Errorf("after a change: %v", d)
	}
	a.admin.patch("400", id, obj{"template_id": kind, "fields": obj{"amount": "6"}})
	a.admin.patch("204", id, obj{"template_id": kind, "fields": obj{"amount": "6", "supplier": "X"}})
	d = a.admin.get(id)
	if !same(d["fields"], `{"amount":"6.00","supplier":"X"}`) || d["template"].(obj)["version"] != 2.0 || d["number"] != "INV/000001" {
		t.Errorf("after choosing the template again: %v", d)
	}
	entry := a.admin.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.changed' AND details @> $1`,
		fmt.Sprintf(`{"template": {"from": {"id": %q, "version": 1}, "to": {"version": 2}}, "fields": {"supplier": {"from": null, "to": "X"}}}`, kind))
	if entry != 1 {
		t.Error("the audit log does not tell what has changed")
	}
	a.admin.patch("400", id, obj{"template_id": nil, "fields": obj{"amount": "6"}})
	a.admin.patch("204", id, obj{"template_id": nil})
	if d := a.admin.get(id); d["template"] != nil || d["fields"] != nil {
		t.Errorf("without a template: %v", d)
	}
	a.admin.patch("400", id, obj{"fields": obj{"amount": "6"}})

	// The worker registers with the version that was checked, also if there is a newer one by then.
	upload := a.admin.upload("later.pdf", "waiting")
	a.admin.want("202", "POST", "/documents", obj{"upload_id": upload, "title": "Later", "template_id": kind, "fields": obj{"supplier": "Y"}, "tags": []any{a.admin.tag("Urgent", nil)}})
	a.admin.publish(kind, `{"key": "other", "label": "Other", "type": "text", "required": true}`)
	if err := a.admin.stored(upload, "later.pdf"); err != nil {
		t.Fatal(err)
	}
	found := a.admin.want("200", "GET", "/documents?template="+kind, nil)["documents"].([]any)
	if len(found) != 1 || found[0].(obj)["fields"] != nil {
		t.Fatalf("list by template: %v", found)
	}
	d = a.admin.get(found[0].(obj)["id"].(string))
	if !same(d["fields"], `{"supplier":"Y"}`) || d["template"].(obj)["version"] != 2.0 || d["number"] != "INV/000002" || d["tags"].([]any)[0].(obj)["name"] != "Urgent" {
		t.Errorf("registered by the worker: %v", d)
	}
}

func TestFieldsThatPointToSomething(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	ben, reader := a.person("Ben"), a.person("reader")
	sales, group := a.department("Sales", "", nil), a.group(ben)
	a.join(reader, sales, false)
	kind := a.admin.template("Contract", "", `{"key": "u", "label": "Partner", "type": "user"}, {"key": "d", "label": "Place", "type": "department"},
		{"key": "g", "label": "Team", "type": "group"}, {"key": "o", "label": "Main contract", "type": "document"}, {"key": "t", "label": "Note", "type": "text"}`)
	secret, _ := a.admin.document("Secret", nil, "internal")
	foreign, _ := other.admin.document("Foreign", nil, "internal")
	id, _ := a.admin.document("Contract", sales, "internal")

	all := obj{"u": ben.id, "d": sales, "g": group, "o": secret}
	for key, wrong := range (obj{"u": other.admin.id, "d": other.department("x", "", nil), "g": other.group(), "o": foreign}) {
		a.admin.patch("400", id, obj{"template_id": kind, "fields": obj{key: wrong}})
		a.admin.patch("400", id, obj{"template_id": kind, "fields": obj{key: uuid.NewV7()}})
	}
	a.admin.patch("204", id, obj{"template_id": kind, "fields": all})
	names := func(p person) string {
		found, _ := p.get(id)["references"].(obj)
		var out []string
		for _, key := range []string{"u", "d", "g", "o"} {
			out = append(out, fmt.Sprint(found[fmt.Sprint(all[key])]))
		}
		return strings.Join(out, ", ")
	}
	all["d"] = sales.String()
	if got := names(a.admin); got != "Ben, Sales, "+group+", Secret" {
		t.Errorf("names: %s", got)
	}
	if got := names(reader); got != "Ben, Sales, "+group+", <nil>" { // the title stays secret
		t.Errorf("names for somebody who may not see the other document: %s", got)
	}

	// Somebody who may not see the other document cannot find out that it exists, but can
	// change the rest.
	a.grant(a.role("documents.edit"), reader, sales, "allow")
	mine, _ := a.admin.document("Mine", sales, "internal")
	reader.patch("400", mine, obj{"template_id": kind, "fields": obj{"o": secret}})
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, ben.id.String())
	all["t"] = "new"
	reader.patch("204", id, obj{"fields": all})
	reader.patch("400", mine, obj{"template_id": kind, "fields": obj{"u": ben.id}})
	a.admin.want("204", "DELETE", "/documents/"+secret, nil)
	a.admin.patch("400", mine, obj{"template_id": kind, "fields": obj{"o": secret}})
}

func TestPublishingAtTheSameTime(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id := a.admin.template("Invoice", "", ``)
	path := "/document-templates/" + id
	a.admin.want("204", "PATCH", path, obj{"revision": a.admin.revisionOf(id), "draft": obj{}})
	revision, codes := a.admin.revisionOf(id), make(chan int)
	for range 6 {
		go func() { codes <- a.admin.send("POST", path+"/publish", obj{"revision": revision}).Code }()
	}
	count := map[int]int{}
	for range 6 {
		select {
		case c := <-codes:
			count[c]++
		case <-time.After(20 * time.Second):
			t.Fatal("no answer")
		}
	}
	if count[200] != 1 || count[409] != 5 {
		t.Errorf("answers: %v", count)
	}
}
