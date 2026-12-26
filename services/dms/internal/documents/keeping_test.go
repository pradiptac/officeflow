package documents_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
)

func years(n int) obj {
	return obj{"starts": "registered", "counts_from": "day", "amount": n, "unit": "year"}
}

func (p person) rule(name string, period obj) string {
	p.t.Helper()
	id, _ := p.want("201", "POST", "/retention-policies", obj{"name": name, "period": period})["id"].(string)
	return id
}

// kept shows the rule of a document and its last day.
func (p person) kept(id string) string {
	p.t.Helper()
	r, _ := p.get(id)["retention"].(obj)
	if r == nil {
		return "-"
	}
	return fmt.Sprint(r["name"], " ", r["begins_on"], " ", r["ends_on"])
}

func (p person) hold(name string, documents ...string) string {
	p.t.Helper()
	id, _ := p.want("201", "POST", "/legal-holds", obj{"name": name, "reason": "A lawsuit"})["id"].(string)
	for _, d := range documents {
		p.want("204", "POST", "/documents/"+d+"/legal-holds", obj{"hold_id": id})
	}
	return id
}

func (s *system) logged(action string) int {
	s.t.Helper()
	return s.db.Count(s.t, `SELECT count(*) FROM audit_logs WHERE action = $1`, action)
}

func TestHowPeriodsAreCounted(t *testing.T) {
	s := start(t)
	for _, c := range []struct {
		starts, at, zone, field string
		from                    string
		yearStart               int
		amount, unit            any
		want                    string
	}{
		{"registered", "2026-12-26T10:00:00Z", "UTC", "", "day", 4, 10, "year", "2026-12-26 2036-12-26"},
		{"registered", "2026-12-31T20:00:00Z", "Asia/Kolkata", "", "day", 4, 1, "month", "2027-01-01 2027-02-01"}, // there the next day has begun
		{"registered", "2026-12-31T20:00:00Z", "Asia/Kolkata", "", "year", 4, 1, "year", "2027-01-01 2028-12-31"},
		{"registered", "2026-01-31T10:00:00Z", "UTC", "", "day", 4, 1, "month", "2026-01-31 2026-02-28"},
		{"registered", "2024-02-29T10:00:00Z", "UTC", "", "day", 4, 1, "year", "2024-02-29 2025-02-28"},
		{"registered", "2026-03-01T10:00:00Z", "UTC", "", "day", 4, 90, "day", "2026-03-01 2026-05-30"},
		{"registered", "2026-03-31T10:00:00Z", "UTC", "", "financial_year", 4, 8, "year", "2026-03-31 2034-03-31"},
		{"registered", "2026-04-01T10:00:00Z", "UTC", "", "financial_year", 4, 8, "year", "2026-04-01 2035-03-31"},
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "financial_year", 3, 1, "year", "2026-06-01 2028-02-29"}, // February with 29 days
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "financial_year", 1, 1, "year", "2026-06-01 2027-12-31"},
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "year", 4, 6, "month", "2026-06-01 2027-06-30"},
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "year", 4, 30, "day", "2026-06-01 2027-01-30"},
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "day", 4, nil, nil, "2026-06-01 -"},
		{"registered", "2026-06-01T10:00:00Z", "UTC", "", "year", 4, nil, nil, "2026-06-01 -"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "2030-05-05", "day", 4, 2, "year", "2030-05-05 2032-05-05"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "", "day", 4, 2, "year", "- -"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "tomorrow", "day", 4, 2, "year", "- -"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "2030-02-31", "day", 4, 2, "year", "- -"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "0000-01-01", "day", 4, 2, "year", "- -"},
		{"field", "2026-06-01T10:00:00Z", "UTC", "9999-12-31", "financial_year", 4, 100, "year", "9999-12-31 10100-03-31"},
		{"archived", "", "UTC", "", "day", 4, 2, "year", "- -"},
	} {
		var got string
		if err := s.db.Owner.QueryRow(`SELECT coalesce(b::text, '-') || ' ' || coalesce(retention_end(b, $6, $7, $8, $9)::text, '-')
			FROM (SELECT retention_start($1, nullif($2, '')::timestamptz, nullif($3, '')::timestamptz, $4, nullif($5, '')) AS b) x`,
			c.starts, c.at, c.at, c.zone, c.field, c.from, c.yearStart, c.amount, c.unit).Scan(&got); err != nil {
			t.Fatal(c, err)
		}
		if got != c.want {
			t.Errorf("%v: got %s", c, got)
		}
	}
}

func TestRetentionRules(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	contract := a.admin.template("Contract", "", `{"key": "end", "label": "End of contract", "type": "date"}, {"key": "note", "label": "Note", "type": "text"}`)
	ends := obj{"starts": "field", "template_id": contract, "field": "end", "counts_from": "year", "amount": 6, "unit": "year"}
	clerk := a.person("clerk")
	clerk.want("403", "POST", "/retention-policies", obj{"name": "x", "period": years(1)})
	limited := a.person("limited")
	finance := a.department("Finance", "", nil)
	a.grant(a.role("retention.manage"), limited, finance, "allow")
	limited.want("403", "POST", "/retention-policies", obj{"name": "x", "period": years(1)}) // rules are for everybody

	for _, wrong := range []obj{
		{"name": "", "period": years(1)}, {"name": "x"}, {"name": "x", "period": years(0)}, {"name": "x", "period": years(101)}, {"name": "x", "period": years(1), "description": strings.Repeat("x", 1001)},
		{"name": "x", "period": obj{"starts": "registered", "counts_from": "day", "amount": 1}},
		{"name": "x", "period": obj{"starts": "registered", "counts_from": "day", "unit": "year"}},
		{"name": "x", "period": obj{"starts": "registered", "counts_from": "day", "amount": 1, "unit": "week"}},
		{"name": "x", "period": obj{"starts": "registered", "counts_from": "month", "amount": 1, "unit": "year"}},
		{"name": "x", "period": obj{"starts": "opened", "counts_from": "day", "amount": 1, "unit": "year"}},
		{"name": "x", "period": obj{"starts": "archived", "field": "end", "counts_from": "day", "amount": 1, "unit": "year"}},
		{"name": "x", "period": obj{"starts": "field", "template_id": contract, "field": "note", "counts_from": "day", "amount": 1, "unit": "year"}},
		{"name": "x", "period": obj{"starts": "field", "template_id": contract, "counts_from": "day", "amount": 1, "unit": "year"}},
		{"name": "x", "period": obj{"starts": "field", "template_id": uuid.NewV4(), "field": "end", "counts_from": "day", "amount": 1, "unit": "year"}},
	} {
		a.admin.want("400", "POST", "/retention-policies", wrong)
	}
	invoices := a.admin.rule("Invoices", years(8))
	a.admin.want("409 NAME_TAKEN", "POST", "/retention-policies", obj{"name": "invoices", "period": years(1)})
	forever := a.admin.rule("Forever", obj{"starts": "archived", "counts_from": "year"})
	contracts := a.admin.rule("Contracts", ends)
	if y := clerk.want("200", "GET", "/retention-policies/"+contracts, nil); y["field_label"] != "End of contract" || y["template"].(obj)["name"] != "Contract" || y["usage"] != nil {
		t.Error(y)
	}
	if p := a.admin.want("200", "GET", "/retention-policies/"+forever, nil)["period"].(obj); p["starts"] != "registered" || p["counts_from"] != "day" {
		t.Error("forever has a beginning:", p)
	}

	id, _ := a.admin.document("Bill", nil, "internal")
	clerk.want("404", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": invoices})
	a.admin.want("400", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": contracts}) // of another template
	a.admin.want("400", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": uuid.NewV4()})
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": invoices})
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": invoices}) // again: nothing happens
	today := time.Now().UTC()
	if got, want := a.admin.kept(id), "Invoices "+today.Format(time.DateOnly)+" "+today.AddDate(8, 0, 0).Format(time.DateOnly); got != want && today.Format("01-02") != "02-29" {
		t.Errorf("%s, want %s", got, want)
	}
	if usage := a.admin.want("200", "GET", "/retention-policies/"+invoices, nil)["usage"].(obj); usage["documents"] != 1.0 {
		t.Error(usage)
	}

	// A change counts for the documents that have the rule.
	s.db.Exec(t, `UPDATE documents SET created_at = '2020-06-01'`)
	clerk.want("403", "PATCH", "/retention-policies/"+invoices, obj{"revision": 1, "name": "x"})
	a.admin.want("400", "PATCH", "/retention-policies/"+invoices, obj{"revision": 1, "period": years(0)})
	a.admin.want("204", "PATCH", "/retention-policies/"+invoices, obj{"revision": 1, "name": "Bills", "description": "Tax law", "period": obj{"starts": "registered", "counts_from": "financial_year", "amount": 1, "unit": "year"}})
	a.admin.want("409 CHANGED_MEANWHILE", "PATCH", "/retention-policies/"+invoices, obj{"revision": 1, "name": "x"})
	a.admin.want("409 NAME_TAKEN", "PATCH", "/retention-policies/"+invoices, obj{"revision": 2, "name": "FOREVER"})
	if got := a.admin.kept(id); got != "Bills 2020-06-01 2022-03-31" {
		t.Error(got)
	}
	if got := a.admin.titles("?retention=over"); got != "Bill" {
		t.Error("over:", got)
	}
	a.admin.want("204", "PATCH", "/retention-policies/"+invoices, obj{"revision": 2, "period": obj{"starts": "registered", "counts_from": "day"}})
	if got := a.admin.kept(id) + " " + a.admin.titles("?retention=over") + a.admin.titles("?retention_policy="+invoices) + a.admin.titles("?retention_policy="+forever); got != "Bills 2020-06-01 <nil> Bill" {
		t.Error(got)
	}

	// Switched off: it stays where it is, and nobody gets it any more.
	a.admin.want("204", "PATCH", "/retention-policies/"+invoices, obj{"revision": 3, "active": false})
	other, _ := a.admin.document("Other", nil, "internal")
	a.admin.want("400", "PUT", "/documents/"+other+"/retention-policy", obj{"policy_id": invoices})
	a.admin.want("400", "POST", "/retention-policies/"+invoices+"/documents", obj{})
	a.admin.want("400", "PUT", "/departments/"+finance.String()+"/retention-policy", obj{"policy_id": invoices})
	if n := len(clerk.want("200", "GET", "/retention-policies", nil)["policies"].([]any)); n != 2 {
		t.Error(n, "rules")
	}
	if n := len(clerk.want("200", "GET", "/retention-policies?all=true", nil)["policies"].([]any)); n != 3 {
		t.Error(n, "rules in all")
	}
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": nil})
	if got := a.admin.kept(id); got != "-" {
		t.Error(got)
	}
	for action, want := range map[string]int{"retention.rule_created": 3, "retention.rule_changed": 3, "document.retention_set": 2} {
		if n := s.logged(action); n != want {
			t.Errorf("%s: %d", action, n)
		}
	}
	for _, q := range []string{"?retention=x", "?archive=x", "?retention_policy=x", "?hold=x"} {
		a.admin.want("400", "GET", "/documents"+q, nil)
	}
	a.admin.want("400", "GET", "/retention-policies?all=x", nil)
	a.admin.want("400", "GET", "/legal-holds?released=x", nil)
}

func TestWhichRuleADocumentGets(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	company := a.department("Company", "", nil)
	finance := a.department("Finance", "", company)
	taxes := a.department("Taxes", "", finance)
	law := a.department("Law", "", nil)
	keeper := a.person("keeper")
	a.grant(a.role("retention.manage", "documents.view"), keeper, finance, "allow")
	name := func(id string) string { return strings.Fields(a.admin.kept(id))[0] }
	set := func(p person, want string, d *uuid.UUID, rule any) {
		t.Helper()
		p.want(want, "PUT", "/departments/"+d.String()+"/retention-policy", obj{"policy_id": rule})
	}

	early, _ := a.admin.document("Early", taxes, "internal")
	trashed, _ := a.admin.document("Trashed", taxes, "internal")
	a.admin.want("204", "DELETE", "/documents/"+trashed, nil)
	outside, _ := a.admin.document("Outside", law, "internal")
	byCompany, byFinance := a.admin.rule("Company", years(5)), a.admin.rule("Finance", years(8))
	set(a.admin, "204", company, byCompany)
	set(keeper, "204", finance, byFinance)
	set(keeper, "403", company, byFinance)
	set(keeper, "404", new(uuid.NewV4()), byFinance)
	set(a.admin, "400", finance, uuid.NewV4())
	for _, d := range a.admin.want("200", "GET", "/departments", nil)["departments"].([]any) {
		if d := d.(obj); (d["retention_policy_id"] == byFinance) != (d["name"] == "Finance") || d["can_set_retention"] != true {
			t.Error(d)
		}
	}
	if u := a.admin.want("200", "GET", "/retention-policies/"+byFinance, nil)["usage"].(obj); fmt.Sprint(u["departments"].([]any)[0].(obj)["name"]) != "Finance" {
		t.Error(u)
	}

	// The next department above that has one counts, and before it the template.
	bill, _ := a.admin.document("Bill", taxes, "internal")
	if got := name(early) + name(bill); got != "-Finance" {
		t.Error(got)
	}
	memo := a.admin.template("Memo", "", `{"key": "day", "label": "Day", "type": "date"}`)
	byMemo := a.admin.rule("Memo", obj{"starts": "field", "template_id": memo, "field": "day", "counts_from": "day", "amount": 1, "unit": "month"})
	set(a.admin, "400", law, byMemo) // the department has other documents too
	other := a.admin.template("Other", "", "")
	revision := func(template string) any {
		return a.admin.want("200", "GET", "/document-templates/"+template, nil)["revision"]
	}
	change := func(want, template, rule string) {
		t.Helper()
		a.admin.want(want, "PATCH", "/document-templates/"+template, obj{"revision": revision(template), "draft": obj{"fields": []obj{{"key": "day", "label": "Day", "type": "date"}}, "retention": rule}})
	}
	change("400", other, byMemo)
	change("400", memo, uuid.NewV4().String())
	change("204", memo, byMemo)
	a.admin.want("200", "POST", "/document-templates/"+memo+"/publish", obj{"revision": revision(memo)})
	if u := a.admin.want("200", "GET", "/retention-policies/"+byMemo, nil)["usage"].(obj); fmt.Sprint(u["templates"].([]any)[0].(obj)["name"]) != "Memo" {
		t.Error(u)
	}
	with := func(fields obj) string {
		id, _ := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("m.pdf", "stored"), "title": "M", "department_id": taxes, "template_id": memo, "fields": fields}))
		return id
	}
	first, second := with(obj{"day": "2026-01-31"}), with(obj{})
	if got := a.admin.kept(first) + ", " + a.admin.kept(second); got != "Memo 2026-01-31 2026-02-28, Memo <nil> <nil>" {
		t.Error(got)
	}

	// A rule stays when the document moves. Without one it gets the one of the new place.
	a.admin.patch("204", bill, obj{"revision": 1, "department_id": company})
	a.admin.patch("204", outside, obj{"revision": 1, "department_id": company})
	a.admin.patch("204", early, obj{"revision": 1, "title": "Still early"})
	if got := name(bill) + " " + name(outside) + " " + name(early); got != "Finance Company -" {
		t.Error(got)
	}
	a.admin.patch("204", first, obj{"revision": 1, "template_id": nil})
	if got := a.admin.kept(first); got != "Memo <nil> <nil>" { // then nothing is known, so it is kept
		t.Error(got)
	}
	// Another template can have a field with the same key, but that is not the one the rule means.
	change("204", other, byCompany)
	a.admin.want("200", "POST", "/document-templates/"+other+"/publish", obj{"revision": revision(other)})
	a.admin.patch("204", first, obj{"revision": 2, "template_id": other, "fields": obj{"day": "2026-01-31"}})
	if got := a.admin.kept(first); got != "Memo <nil> <nil>" {
		t.Error(got)
	}
	// A rule that no longer fits, or is switched off, is as good as none. Then the next one counts.
	rule := func(want, id string, change obj) {
		t.Helper()
		change["revision"] = a.admin.want("200", "GET", "/retention-policies/"+id, nil)["revision"]
		a.admin.want(want, "PATCH", "/retention-policies/"+id, change)
	}
	ofMemo := obj{"starts": "field", "template_id": memo, "field": "day", "counts_from": "day", "amount": 1, "unit": "year"}
	rule("400", byFinance, obj{"period": ofMemo}) // a department uses it
	set(a.admin, "204", company, nil)
	rule("204", byCompany, obj{"period": ofMemo})
	fresh := func() string {
		id, _ := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("f.pdf", "stored"), "title": "F", "department_id": taxes, "template_id": other}))
		return name(id)
	}
	if got := fresh(); got != "Finance" {
		t.Error(got)
	}
	rule("204", byCompany, obj{"period": years(5)})
	if got := fresh(); got != "Company" {
		t.Error(got)
	}
	rule("204", byCompany, obj{"active": false})
	if got := fresh(); got != "Finance" {
		t.Error(got)
	}
	rule("204", byCompany, obj{"active": true})
	set(a.admin, "204", company, byCompany)

	// The worker gives it too, and a new version changes nothing.
	upload := a.admin.upload("w.pdf", "waiting")
	a.admin.want("202", "POST", "/documents", obj{"upload_id": upload, "department_id": company})
	if err := a.admin.stored(upload, "w.pdf"); err != nil {
		t.Fatal(err)
	}
	id, _ := registered(a.admin.want("200", "POST", "/documents", obj{"upload_id": upload}))
	if got := name(id); got != "Company" {
		t.Error(got)
	}
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": nil})
	a.admin.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": a.admin.upload("w2.pdf", "stored")})
	if got := name(id); got != "-" {
		t.Error(got)
	}

	// Documents from before get one on request, those that have one keep it.
	free, _ := a.admin.document("Free", law, "internal")
	spread := func(rule string, body obj) any {
		t.Helper()
		return a.admin.want("200", "POST", "/retention-policies/"+rule+"/documents", body)["documents"]
	}
	keeper.want("403", "POST", "/retention-policies/"+byCompany+"/documents", obj{})
	if n := spread(byCompany, obj{"department_id": finance}); n != 2.0 { // one of them in the trash
		t.Error(n)
	}
	if n := spread(byMemo, obj{"department_id": law}); n != 0.0 { // it has another template
		t.Error(n)
	}
	if n := spread(byFinance, obj{"template_id": memo}); n != 0.0 {
		t.Error(n)
	}
	if n := spread(byFinance, obj{}); n != 2.0 {
		t.Error(n)
	}
	if got := name(free) + " " + name(id) + " " + name(bill); got != "Finance Finance Finance" {
		t.Error(got)
	}
	if n := s.logged("retention.rule_given"); n != 2 {
		t.Error("audit:", n)
	}
	// Whoever looks after the rules of one department sets those of its documents.
	keeper.want("404", "PUT", "/documents/"+free+"/retention-policy", obj{"policy_id": byCompany})
	keeper.want("204", "PUT", "/documents/"+early+"/retention-policy", obj{"policy_id": byFinance})
	a.admin.want("204", "POST", "/documents/"+free+"/shares", obj{"user_id": keeper.id, "can_edit": true})
	keeper.want("403", "PUT", "/documents/"+free+"/retention-policy", obj{"policy_id": byCompany})
}

// The settings of the tenant say when a day and a financial year begin. The last day still counts.
func TestWhenAPeriodIsOver(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Bill", nil, "internal")
	give := func(period obj) {
		t.Helper()
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": a.admin.rule(uuid.NewV4().String(), period)})
	}
	give(obj{"starts": "registered", "counts_from": "day", "amount": 10, "unit": "day"})
	for days, want := range map[int]string{9: "", 10: "", 11: "Bill"} {
		s.db.Exec(t, `UPDATE documents SET created_at = now() - make_interval(days => $1)`, days)
		if got := a.admin.titles("?retention=over"); got != want {
			t.Errorf("after %d days: %q", days, got)
		}
		if got := a.admin.get(id)["retention"].(obj)["over"]; got != (want != "") {
			t.Errorf("after %d days: over is %v", days, got)
		}
	}
	a.admin.want("200", "PUT", "/document-settings", obj{"company_code": "A", "number_format": "{company}/{sequence}", "time_zone": "Pacific/Kiritimati", "financial_year_start": 7, "text_languages": []string{"eng"}})
	give(obj{"starts": "registered", "counts_from": "financial_year", "amount": 1, "unit": "year"})
	s.db.Exec(t, `UPDATE documents SET created_at = '2024-06-30T20:00:00Z'`) // there it is July already
	if got := a.admin.kept(id); !strings.HasSuffix(got, " 2024-07-01 2026-06-30") {
		t.Error(got)
	}
}

func TestArchive(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	place := a.department("Finance", "", nil)
	manager, keeper, editor := a.person("manager"), a.person("keeper"), a.person("editor")
	a.join(manager, place, true)
	a.grant(a.role("retention.manage", "documents.view"), keeper, nil, "allow")
	rule := a.admin.rule("After archiving", obj{"starts": "archived", "counts_from": "year", "amount": 2, "unit": "year"})
	id, _ := manager.document("Report", place, "internal")
	a.admin.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": editor.id, "can_edit": true})
	comment := editor.comment(id, "good")
	flow := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "can_reject": true, "people": ["$1"]}]`, nil, a.admin)

	editor.want("403", "POST", "/documents/"+id+"/archive", nil)
	// Not while something is still going on.
	instance := manager.start(id, flow)
	manager.want("409 IN_WORKFLOW", "POST", "/documents/"+id+"/archive", nil)
	manager.want("204", "POST", "/workflow-instances/"+instance+"/cancel", obj{"reason": "x"})
	upload := manager.upload("late.pdf", "waiting")
	manager.want("202", "POST", "/documents/"+id+"/versions", obj{"upload_id": upload})
	manager.want("409 VERSION_PENDING", "POST", "/documents/"+id+"/archive", nil)
	if err := manager.stored(upload, "late.pdf"); err != nil {
		t.Fatal(err)
	}
	a.admin.want("204", "PUT", "/departments/"+place.String()+"/retention-policy", obj{"policy_id": rule})
	manager.want("204", "POST", "/documents/"+id+"/archive", nil)
	manager.want("204", "POST", "/documents/"+id+"/archive", nil) // a second click
	now := time.Now().UTC()
	if got, want := manager.kept(id), fmt.Sprintf("After archiving %s %d-12-31", now.Format(time.DateOnly), now.Year()+2); got != want {
		t.Errorf("%s, want %s", got, want)
	}

	d := manager.get(id)
	if d["archived_at"] == nil || d["version"].(obj)["number"] != 2.0 {
		t.Error(d)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "", obj{"revision": d["revision"], "title": "x"}},
		{"PATCH", "", obj{"revision": d["revision"], "description": "x"}},
		{"PATCH", "", obj{"revision": d["revision"], "tags": []string{a.admin.want("201", "POST", "/tags", obj{"name": "new"})["id"].(string)}}},
		{"POST", "/versions", obj{"upload_id": manager.upload("x.pdf", "stored")}},
		{"POST", "/versions", obj{"upload_id": manager.upload("x.pdf", "waiting")}},
		{"POST", "/comments", obj{"text": "x"}},
		{"DELETE", "/comments/" + comment, nil},
		{"POST", "/workflows", obj{"workflow_id": flow}},
		{"DELETE", "", nil},
	} {
		manager.want("409 ARCHIVED", c.method, "/documents/"+id+c.path, c.body)
	}
	if c := editor.want("200", "GET", "/documents/"+id+"/comments", nil)["comments"].([]any)[0].(obj); c["can_remove"] != false {
		t.Error(c)
	}
	// Who can reach it still changes, and everybody still reads it.
	manager.patch("204", id, obj{"revision": d["revision"], "classification": "confidential", "owner_id": a.admin.id})
	manager.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": keeper.id})
	if w := editor.send("GET", "/documents/"+id+"/content", nil); w.Code != 200 {
		t.Error(w.Code)
	}
	_, _ = manager.document("Open", place, "internal")
	if got := manager.titles("?archive=true") + " / " + manager.titles(""); got != "Report / Open, Report" {
		t.Error(got)
	}

	// Whoever has archived it cannot take it out alone.
	manager.want("403", "DELETE", "/documents/"+id+"/archive", nil)
	keeper.want("204", "DELETE", "/documents/"+id+"/archive", nil)
	keeper.want("204", "DELETE", "/documents/"+id+"/archive", nil)
	if got := manager.kept(id); got != "After archiving <nil> <nil>" {
		t.Error(got)
	}
	manager.want("201", "POST", "/documents/"+id+"/comments", obj{"text": "x"})
	manager.want("204", "DELETE", "/documents/"+id, nil)
	manager.want("409 DOCUMENT_IN_TRASH", "POST", "/documents/"+id+"/archive", nil)
	for action, want := range map[string]int{"document.archived": 1, "document.unarchived": 1} {
		if n := s.logged(action); n != want {
			t.Errorf("%s: %d", action, n)
		}
	}
}

func TestWorkflowsArchive(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	rule := a.admin.rule("Rule", years(1))
	place := a.department("Finance", "", nil)
	flow := func(archive bool, steps string) string {
		id := a.admin.want("201", "POST", "/workflow-templates", obj{"name": uuid.NewV4().String()})["id"].(string)
		a.admin.want("204", "PATCH", "/workflow-templates/"+id, obj{"revision": 1, "draft": obj{"archive": archive, "steps": a.admin.steps(steps, a.admin)}})
		a.admin.want("200", "POST", "/workflow-templates/"+id+"/publish", obj{"revision": 2})
		return id
	}
	approval := `[{"key": "a", "name": "A", "type": "approval", "mode": "any", "allow_author": true, "can_reject": true, "people": ["$1"]}]`
	yes, no := flow(true, approval), flow(false, approval)
	review := flow(true, `[{"key": "a", "name": "A", "type": "review", "mode": "any", "allow_author": true, "people": ["$1"]}]`)
	wait := flow(true, `[{"key": "a", "name": "A", "type": "wait", "days": 1}]`)
	for _, c := range []struct {
		flow, answer string
		archived     bool
	}{{yes, "approve", true}, {yes, "reject", false}, {no, "approve", false}, {review, "complete", true}, {yes, "", false}} {
		id, _ := a.admin.document("D", place, "internal")
		a.admin.want("204", "PUT", "/departments/"+place.String()+"/retention-policy", obj{"policy_id": rule})
		instance := a.admin.start(id, c.flow)
		if c.answer == "" {
			a.admin.want("204", "POST", "/workflow-instances/"+instance+"/cancel", obj{"reason": "x"})
		} else {
			a.admin.answer("204", c.answer)
		}
		if got := a.admin.get(id)["archived_at"] != nil; got != c.archived {
			t.Errorf("%v: archived %v", c, got)
		}
	}
	// The worker does it when time has passed.
	a.admin.want("204", "PUT", "/departments/"+place.String()+"/retention-policy", obj{"policy_id": nil})
	id, _ := a.admin.document("W", place, "internal")
	a.admin.start(id, wait)
	a.admin.want("204", "PUT", "/departments/"+place.String()+"/retention-policy", obj{"policy_id": rule})
	s.db.Exec(t, `UPDATE workflow_timers SET fires_at = now()`)
	if _, err := workflows.NewWorker(s.db.As(t, "dms_worker", 2), slog.New(slog.DiscardHandler)).Look(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := a.admin.get(id); d["archived_at"] == nil || !strings.HasPrefix(a.admin.kept(id), "Rule ") {
		t.Error(d)
	}
	var actor, details string
	if err := s.db.Owner.QueryRow(`SELECT actor_kind, details FROM audit_logs WHERE action = 'document.archived' AND resource_id = $1`, id).Scan(&actor, &details); err != nil {
		t.Fatal(err)
	}
	var d obj
	if _ = json.Unmarshal([]byte(details), &d); actor != "system" || d["workflow_id"] == nil || d["retention_policy_id"] != rule {
		t.Error(actor, details)
	}
}

func TestLegalHolds(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	lawyer, owner, limited := a.person("lawyer"), a.person("owner"), a.person("limited")
	a.grant(a.role("legal_holds.manage", "documents.view"), lawyer, nil, "allow")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	place := a.department("Finance", "", nil)
	a.grant(a.role("legal_holds.manage", "documents.view"), limited, place, "allow")
	id, _ := owner.document("Letter", place, "internal")
	other, _ := owner.document("Other", nil, "internal")
	comment := owner.comment(id, "careful")
	for _, p := range []person{owner, limited} {
		p.want("403", "GET", "/legal-holds", nil)
		p.want("403", "POST", "/legal-holds", obj{"name": "x", "reason": "x"})
		p.want("403", "GET", "/documents/"+id+"/legal-holds", nil)
		p.want("403", "GET", "/documents?hold="+uuid.NewV4().String(), nil)
	}
	for _, wrong := range []obj{{"name": "x"}, {"reason": "x"}, {"name": "x", "reason": strings.Repeat("x", 2001)}} {
		lawyer.want("400", "POST", "/legal-holds", wrong)
	}
	first, second := lawyer.hold("Acme against Other", id), lawyer.hold("Tax audit", id, other)
	for _, p := range []person{owner, limited} {
		p.want("403", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": first})
		p.want("403", "DELETE", "/documents/"+id+"/legal-holds/"+first, nil)
		p.want("403", "GET", "/legal-holds/"+first, nil)
		p.want("403", "POST", "/legal-holds/"+first+"/release", obj{"reason": "x"})
	}
	lawyer.want("409 ALREADY_HELD", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": first})
	lawyer.want("400", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": uuid.NewV4()})
	if w := owner.send("GET", "/documents/"+id, nil).Body.String(); !strings.Contains(w, `"legal_hold":true`) || strings.Contains(w, "Acme against") {
		t.Error("the owner must learn that there is one, but not which:", w)
	}

	// Nothing gets lost, but work goes on.
	free := func(want string) {
		t.Helper()
		owner.patch(want, id, obj{"revision": owner.get(id)["revision"], "description": uuid.NewV4().String()})
	}
	free("409 LEGAL_HOLD")
	owner.want("409 LEGAL_HOLD", "DELETE", "/documents/"+id, nil)
	owner.want("409 LEGAL_HOLD", "DELETE", "/documents/"+id+"/comments/"+comment, nil)
	owner.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": owner.upload("v2.pdf", "stored")})
	owner.want("201", "POST", "/documents/"+id+"/comments", obj{"text": "more"})
	owner.patch("204", id, obj{"revision": owner.get(id)["revision"], "classification": "confidential"})
	if c := owner.want("200", "GET", "/documents/"+id+"/comments", nil)["comments"].([]any)[1].(obj); c["can_remove"] != false {
		t.Error(c)
	}
	owner.want("204", "POST", "/documents/"+id+"/archive", nil)
	owner.want("409 LEGAL_HOLD", "DELETE", "/documents/"+id, nil) // the stronger reason
	a.admin.want("204", "DELETE", "/documents/"+id+"/archive", nil)

	// The last one of several counts.
	lawyer.want("400", "POST", "/legal-holds/"+first+"/release", obj{"reason": " "})
	lawyer.want("204", "POST", "/legal-holds/"+first+"/release", obj{"reason": "Settled"})
	lawyer.want("409 HOLD_RELEASED", "POST", "/legal-holds/"+first+"/release", obj{"reason": "again"})
	lawyer.want("409 HOLD_RELEASED", "POST", "/documents/"+other+"/legal-holds", obj{"hold_id": first})
	lawyer.want("404", "DELETE", "/documents/"+id+"/legal-holds/"+first, nil)
	free("409 LEGAL_HOLD")
	if n := len(lawyer.want("200", "GET", "/documents/"+id+"/legal-holds", nil)["holds"].([]any)); n != 1 {
		t.Error(n, "holds")
	}
	lawyer.want("204", "DELETE", "/documents/"+id+"/legal-holds/"+second, nil)
	lawyer.want("404", "DELETE", "/documents/"+id+"/legal-holds/"+second, nil)
	free("204")
	owner.want("409 LEGAL_HOLD", "DELETE", "/documents/"+other, nil)
	lawyer.want("204", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": second}) // back again
	free("409 LEGAL_HOLD")
	if got := lawyer.titles("?hold=" + second); got != "Other, Letter" {
		t.Error(got)
	}
	lawyer.want("204", "DELETE", "/documents/"+id+"/legal-holds/"+second, nil)

	// Also in the trash, where it comes out of again.
	owner.want("204", "DELETE", "/documents/"+id, nil)
	lawyer.want("404", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": second}) // only people who manage it see it there
	a.admin.want("204", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": second})
	if got := a.admin.titles("?hold="+second) + " / " + lawyer.titles("?hold="+second); got != "Other, Letter / Other" {
		t.Error(got)
	}
	owner.want("204", "POST", "/documents/"+id+"/restore", nil)
	owner.want("409 LEGAL_HOLD", "DELETE", "/documents/"+id, nil)

	h := lawyer.want("200", "GET", "/legal-holds/"+second, nil)
	if h["documents"] != 2.0 || h["name"] != "Tax audit" || h["created_by"] != "lawyer" || h["released_at"] != nil {
		t.Error(h)
	}
	if h := lawyer.want("200", "GET", "/legal-holds/"+first, nil); h["documents"] != 1.0 || h["released_by"] != "lawyer" || h["release_reason"] != "Settled" {
		t.Error(h)
	}
	for query, want := range map[string]string{"": "Tax audit", "?released=true": "Acme against Other"} {
		if l := lawyer.want("200", "GET", "/legal-holds"+query, nil)["holds"].([]any); len(l) != 1 || l[0].(obj)["name"] != want {
			t.Error(query, l)
		}
	}
	for action, want := range map[string]int{"legal_hold.created": 2, "legal_hold.released": 1, "document.hold_placed": 5, "document.hold_ended": 2} {
		if n := s.logged(action); n != want {
			t.Errorf("%s: %d", action, n)
		}
	}
}

// A hold and the end of a document at the same moment: whoever comes first counts, and the
// other one finds that out. The lock on the document stops the second request in the middle.
func TestHoldsAtTheSameTime(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	hold, flow := a.admin.hold("Case"), a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "can_reject": true, "people": ["$1"]}]`, nil, a.admin)
	tag := a.admin.want("201", "POST", "/tags", obj{"name": "new"})["id"].(string)
	const held = `INSERT INTO legal_hold_documents (id, tenant_id, hold_id, document_id, added_by) SELECT gen_random_uuid(), tenant_id, '%s', id, owner_id FROM documents WHERE id = $1`
	const archived = `UPDATE documents SET archived_at = now() WHERE id = $1`
	for name, c := range map[string]struct {
		first string
		then  func(id, comment string) (method, path string, body any)
		want  string
	}{
		"trash":   {fmt.Sprintf(held, hold), func(string, string) (string, string, any) { return "DELETE", "", nil }, "LEGAL_HOLD"},
		"comment": {fmt.Sprintf(held, hold), func(_, comment string) (string, string, any) { return "DELETE", "/comments/" + comment, nil }, "LEGAL_HOLD"},
		"title":   {fmt.Sprintf(held, hold), func(string, string) (string, string, any) { return "PATCH", "", obj{"revision": 1, "title": "x"} }, "LEGAL_HOLD"},
		"tags": {fmt.Sprintf(held, hold), func(string, string) (string, string, any) {
			return "PATCH", "", obj{"revision": 1, "tags": []string{tag}}
		}, "LEGAL_HOLD"},
		"version": {archived, func(string, string) (string, string, any) {
			return "POST", "/versions", obj{"upload_id": a.admin.upload("x.pdf", "stored")}
		}, "ARCHIVED"},
		"write":    {archived, func(string, string) (string, string, any) { return "POST", "/comments", obj{"text": "x"} }, "ARCHIVED"},
		"workflow": {archived, func(string, string) (string, string, any) { return "POST", "/workflows", obj{"workflow_id": flow} }, "ARCHIVED"},
		"archive":  {`UPDATE documents SET deleted_at = now(), deleted_by = owner_id WHERE id = $1`, func(string, string) (string, string, any) { return "POST", "/archive", nil }, "DOCUMENT_IN_TRASH"},
	} {
		a.admin.race(name, c.first, c.then, c.want)
	}
	// Whoever places a hold waits for others who are taking something away.
	a.admin.race("hold", `SELECT FROM documents WHERE id = $1`, func(string, string) (string, string, any) {
		return "POST", "/legal-holds", obj{"hold_id": hold}
	}, "")
	// The last one, because it changes the case for all.
	a.admin.race("release", `UPDATE legal_holds SET released_at = now(), released_by = created_by, release_reason = 'x' WHERE id <> $1`, func(string, string) (string, string, any) {
		return "POST", "/legal-holds", obj{"hold_id": hold}
	}, "HOLD_RELEASED")
}

// race runs a statement about a new document, sends a request that must wait for it, and
// commits. The request must notice what happened.
func (p person) race(name, first string, then func(id, comment string) (method, path string, body any), want string) {
	p.t.Helper()
	id, _ := p.document(name, nil, "internal")
	method, path, body := then(id, p.comment(id, "x"))
	tx, err := p.db.Owner.Begin()
	if err != nil {
		p.t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // only after a failure
	if _, err := tx.Exec(`SELECT FROM documents WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		p.t.Fatal(err)
	}
	if _, err := tx.Exec(first, id); err != nil {
		p.t.Fatal(name, err)
	}
	done := make(chan string, 1)
	go func() { done <- p.send(method, "/documents/"+id+path, body).Body.String() }()
	p.waiting(1)
	if err := tx.Commit(); err != nil {
		p.t.Fatal(err)
	}
	if got := <-done; !strings.Contains(got, want) {
		p.t.Errorf("%s: %s", name, got)
	}
}

func TestKeepingOfOthersIsOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	place := a.department("Finance", "", nil)
	id, _ := a.admin.document("Secret", place, "internal")
	rule, hold := a.admin.rule("Rule", years(1)), a.admin.hold("Case", id)
	mine, _ := b.admin.document("Mine", nil, "internal")
	myRule, myHold := b.admin.rule("Rule", years(1)), b.admin.hold("Case", mine)
	for _, path := range []string{"/retention-policies/" + rule, "/legal-holds/" + hold, "/documents/" + id + "/legal-holds"} {
		b.admin.want("404", "GET", path, nil)
	}
	b.admin.want("404", "PATCH", "/retention-policies/"+rule, obj{"revision": 1, "name": "x"})
	b.admin.want("404", "POST", "/retention-policies/"+rule+"/documents", obj{})
	b.admin.want("404", "POST", "/legal-holds/"+hold+"/release", obj{"reason": "x"})
	b.admin.want("404", "PUT", "/departments/"+place.String()+"/retention-policy", obj{"policy_id": myRule})
	b.admin.want("404", "POST", "/documents/"+id+"/archive", nil)
	b.admin.want("404", "DELETE", "/documents/"+id+"/archive", nil)
	b.admin.want("404", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": myRule})
	b.admin.want("404", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": myHold})
	b.admin.want("404", "DELETE", "/documents/"+id+"/legal-holds/"+hold, nil)
	b.admin.want("400", "PUT", "/documents/"+mine+"/retention-policy", obj{"policy_id": rule})
	b.admin.want("400", "POST", "/documents/"+mine+"/legal-holds", obj{"hold_id": hold})
	b.admin.want("404", "DELETE", "/documents/"+mine+"/legal-holds/"+hold, nil)
	if n := b.admin.want("200", "POST", "/retention-policies/"+myRule+"/documents", obj{"department_id": place})["documents"]; n != 0.0 {
		t.Error(n)
	}
	if got := b.admin.titles("?hold="+hold) + b.admin.titles("?retention_policy="+rule); got != "" {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM document_retention`); n != 0 {
		t.Error(n)
	}
}
