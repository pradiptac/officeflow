package documents_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
)

// destroyer returns the worker, and what it uses for files.
func (s *system) destroyer(backups *int) (*destruction.Worker, *files.Destroyer) {
	s.t.Helper()
	index, err := search.Open(s.solr.address("dms_index"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.oc.Managers[keycloak.DestroyClient] = true
	db, log := s.db.As(s.t, "dms_worker", 4), slog.New(slog.DiscardHandler)
	content := files.NewDestroyer(db, files.NewDestroyers(s.realms, s.keys), log)
	return destruction.NewWorker(db, content, search.NewWorker(db, index, log), backups, log), content
}

// destroyAll lets the worker do everything that is due, as if minutes had passed.
func (s *system) destroyAll(backups *int) {
	s.t.Helper()
	w, content := s.destroyer(backups)
	for range 3 {
		if err := w.Look(s.t.Context()); err != nil {
			s.t.Error(err)
		}
		s.drawer().Clean(s.t.Context())
		if err := content.Look(s.t.Context()); err != nil {
			s.t.Error(err)
		}
		s.db.Exec(s.t, `UPDATE destruction_items SET begun_at = begun_at - interval '4 minutes' WHERE state = 'destroying'`)
	}
}

// due makes the day come for approved requests.
func (s *system) due() {
	s.db.Exec(s.t, `UPDATE destruction_requests SET due_at = now() WHERE state = 'approved'`)
}

// over ends the period of a document that has the rule of one year.
func (s *system) over(ids ...string) {
	for _, id := range ids {
		s.db.Exec(s.t, `UPDATE documents SET created_at = created_at - interval '2 years' WHERE id = $1`, id)
	}
}

func (p person) ask(want string, ids ...string) string {
	p.t.Helper()
	id, _ := p.want(want, "POST", "/destruction-requests", obj{"document_ids": ids, "reason": "No longer needed"})["id"].(string)
	return id
}

// items shows the documents of a request as "title state problem".
func (p person) items(request string) string {
	p.t.Helper()
	var out []string
	for _, i := range p.want("200", "GET", "/destruction-requests/"+request, nil)["items"].([]any) {
		i := i.(obj)
		out = append(out, strings.TrimSpace(fmt.Sprintf("%v %v %v", i["title"], i["state"], i["problem"])))
	}
	return strings.Join(out, ", ")
}

// keepers returns two people who may ask for destruction and approve it.
func (t *tenant) keepers() (asks, approves person) {
	asks, approves = t.person("Asks"), t.person("Approves")
	role := t.role("documents.destroy", "documents.view", "documents.manage", "retention.manage")
	t.grant(role, asks, nil, "allow")
	t.grant(role, approves, nil, "allow")
	return asks, approves
}

// left returns where in the whole database one of the words still is.
func (s *system) left(words ...string) (out []string) {
	s.t.Helper()
	rows, err := s.db.Owner.Query(`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // read to the end below
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			s.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	for _, table := range tables {
		for _, word := range words {
			if s.db.Count(s.t, `SELECT count(*) FROM `+table+` x WHERE strpos(x::text, $1) > 0`, word) > 0 {
				out = append(out, table+": "+word)
			}
		}
	}
	return out
}

func TestDestroyedDocumentsLeaveOnlyTheCertificate(t *testing.T) {
	s := start(t)
	a, mail := s.tenant("acme"), mailtest.New(t)
	asks, approves := a.keepers()
	kind := a.admin.template("Contract", "", `{"key": "party", "label": "Party", "type": "text"}`)
	tag := a.admin.tag("urgent", nil)
	rule := a.admin.rule("One year", years(1))

	// A document with everything that one can have, and another one that must stay as it is.
	flow := a.admin.workflow(`[{"key": "a", "name": "Check", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, approves)
	var ids, contents []string
	for _, title := range []string{"Zebra", "Giraffe"} {
		pdf, second := title+" first content", title+" second content"
		id, _ := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.file(pdf), "title": title, "template_id": kind, "fields": obj{"party": title + " Ltd"}, "tags": []string{tag}}))
		a.admin.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": a.admin.file(second), "comment": title + " note"})
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
		a.admin.comment(id, title+" comment")
		a.admin.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": a.person(fmt.Sprint("reader ", len(ids))).id})
		a.admin.start(id, flow)
		approves.answer("204", "approve")
		_, v := a.admin.link(id, obj{"emails": []string{strings.ToLower(title) + "@example.org"}})
		v.send("POST", "/codes", obj{"token": v.token, "email": strings.ToLower(title) + "@example.org"})
		held := a.admin.hold(fmt.Sprint("Case ", len(ids)), id)
		s.db.Exec(t, `UPDATE legal_holds SET released_at = now(), released_by = created_by, release_reason = 'over' WHERE id = $1`, held)
		for version := 1; version <= 2; version++ {
			file := s.fileOf(id, version)
			s.db.Exec(t, `INSERT INTO file_pages (tenant_id, file_id) VALUES ($1, $2)`, a.id.String(), file)
			s.db.Exec(t, `INSERT INTO file_page_views (tenant_id, viewer, file_id) VALUES ($1, $1, $2)`, a.id.String(), file)
			s.shelf.pictures["pages/"+a.id.String()+"/"+file+"/1"] = title + " picture"
			attempt := uuid.NewV4().String()
			s.db.Exec(t, `INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome) VALUES ($1, $2, $3, 'day', 'used')`, attempt, a.id.String(), file)
			// A try before that failed after it had stored the content.
			s.db.Exec(t, `INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome) VALUES (gen_random_uuid(), $1, $2, 'day', 'removed') RETURNING id`, a.id.String(), file)
			failed := s.one(`SELECT id FROM storage_attempts WHERE upload_id = $1 AND outcome = 'removed'`, file)
			lost := "space$acme!" + uuid.NewV4().String()
			s.oc.Trash[lost] = title + " lost copy"
			s.oc.Names["/dav/spaces/space$acme/day/"+failed] = lost
			s.db.Exec(t, `INSERT INTO file_texts (tenant_id, file_id, state, text, finished_at) VALUES ($1, $2, 'read', $3, now()) ON CONFLICT (tenant_id, file_id) DO UPDATE SET state = 'read', text = excluded.text, finished_at = now()`, a.id.String(), file, title+" text")
		}
		ids, contents = append(ids, id), append(contents, pdf, second)
	}
	zebra, giraffe := ids[0], ids[1]
	number, fileOne, fileTwo := a.admin.get(zebra)["number"].(string), s.fileOf(zebra, 1), s.fileOf(zebra, 2)
	s.index()
	before := s.db.Count(t, `SELECT bytes FROM storage_usage`)

	s.over(ids...)
	request := asks.ask("201", zebra)
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	s.destroyAll(nil)
	if a.admin.get(zebra)["title"] != "Zebra" {
		t.Error("destroyed before its day")
	}
	s.due()
	days := 35
	s.destroyAll(&days)

	a.admin.want("404", "GET", "/documents/"+zebra, nil)
	got := s.left(zebra, fileOne, fileTwo, "Zebra", "zebra", number)
	for _, place := range got {
		if table, _, _ := strings.Cut(place, ":"); table != "audit_logs" && table != "destruction_items" {
			t.Errorf("something is left in %s", place)
		}
	}
	for _, place := range []map[string]string{s.oc.Files, s.oc.Trash, s.shelf.pictures} {
		for key, content := range place {
			if strings.Contains(content, "Zebra") {
				t.Errorf("%s is left at %s", content, key)
			}
		}
	}
	if n := s.db.Count(t, `SELECT bytes FROM storage_usage`); n != before-len(contents[0])-len(contents[1]) {
		t.Errorf("%d bytes are counted, before %d", n, before)
	}
	s.solr.send(`{}`)
	if hits := a.admin.want("200", "GET", "/search?q=Zebra", nil)["results"].([]any); len(hits) != 0 || slices.Contains(s.solr.proposed(), zebra) {
		t.Errorf("the search still knows it: %v", hits)
	}

	// The certificate says what is gone, by whose decision, and until when a backup can have it.
	c := asks.want("200", "GET", "/destruction-requests/"+request, nil)
	i := c["items"].([]any)[0].(obj)
	versions, _ := i["versions"].([]any)
	if i["number"] != number || i["title"] != "Zebra" || i["state"] != "destroyed" || i["document_id"] != nil || i["rule"] != "One year" || i["kept_until"] == nil || i["ended_at"] == nil ||
		i["backups_until"] != time.Now().UTC().AddDate(0, 0, 35).Format(time.DateOnly) || c["requested_by"].(obj)["name"] != "Asks" || c["approved_by"].(obj)["name"] != "Approves" || c["destroyed"] != 1.0 || len(versions) != 2 {
		t.Errorf("certificate: %v", c)
	} else if v := versions[0].(obj); v["number"] != 1.0 || v["size"] != float64(len(contents[0])) || len(v["sha256"].(string)) != 64 {
		t.Errorf("version: %v", v)
	}
	for _, action := range []string{"destruction.requested", "destruction.approved", "document.destruction_begun", "document.destroyed"} {
		if n := s.logged(action); n != 1 {
			t.Errorf("%s: %d audit entries", action, n)
		}
	}

	// Nothing happened to the other one.
	if d := a.admin.get(giraffe); d["title"] != "Giraffe" || d["version"].(obj)["number"] != 2.0 || d["fields"].(obj)["party"] != "Giraffe Ltd" || len(d["tags"].([]any)) != 1 || a.admin.comments(giraffe) == "" {
		t.Errorf("the other document: %v", d)
	}
	if w := a.admin.send("GET", "/documents/"+giraffe+"/versions/1/content", nil); w.Body.String() != "Giraffe first content" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM file_texts`) + s.db.Count(t, `SELECT count(*) FROM storage_attempts`) + s.db.Count(t, `SELECT count(*) FROM external_link_codes`); n != 2+4+1 {
		t.Errorf("%d other rows", n)
	}

	// Its number is never given again, even if the counter is lost.
	s.db.Exec(t, `DELETE FROM document_counters`)
	if _, next := a.admin.document("New", nil, "internal"); next == number {
		t.Error("the number was used again")
	}
	if err := s.mail(mail); err != nil {
		t.Error(err)
	}
	for _, m := range mail.Taken() {
		if strings.Contains(m.Subject+m.Text, "destroy") && strings.Contains(m.Subject+m.Text, "Zebra") {
			t.Errorf("an email names the document: %s", m.Text)
		}
	}
}

// A backup was restored that is older than the destruction. The document is back, perhaps under
// a hold and without a trace of the request, and must go again.
func TestDestroyAgainAfterRestore(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	asks, approves := a.keepers()
	rule := a.admin.rule("One year", years(1))
	gone, _ := a.admin.document("Gone", nil, "internal")
	a.admin.want("204", "PUT", "/documents/"+gone+"/retention-policy", obj{"policy_id": rule})
	s.over(gone)
	request := asks.ask("201", gone)
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	s.due()
	s.destroyAll(nil)

	reads, err := pgx.Connect(t.Context(), s.db.URL("dms_backup"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reads.Close(context.WithoutCancel(t.Context())) }()
	list, err := destruction.Recent(t.Context(), reads, 1)
	if err != nil || len(list) != 1 || list[0].Document.String() != gone || list[0].Requester != "Asks" || list[0].Approver != "Approves" {
		t.Fatal(list, err)
	}

	owner, err := pgx.Connect(t.Context(), s.db.URL("dms_owner"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(t.Context())) }()
	if there, err := destruction.Repeat(t.Context(), owner, list[0]); err != nil || there {
		t.Error("destroyed although it was not there:", there, err)
	}
	back, number := a.admin.document("Back", nil, "internal")
	stays, _ := a.admin.document("Stays", nil, "internal")
	a.admin.hold("Case", back)
	a.admin.want("204", "PUT", "/documents/"+stays+"/retention-policy", obj{"policy_id": rule})
	s.over(stays)
	file := s.fileOf(back, 1)
	d := list[0]
	d.Document, d.Request, d.Number, d.Title, d.RequestedBy = uuid.MustParse(back), uuid.NewV7(), number, "Back", uuid.NewV7() // who asked joined after the backup
	wrong := d
	wrong.Tenant = b.id
	if there, err := destruction.Repeat(t.Context(), owner, wrong); err != nil || there {
		t.Error("another tenant has it:", there, err)
	}
	for _, want := range []bool{true, false} {
		if there, err := destruction.Repeat(t.Context(), owner, d); err != nil || there != want {
			t.Error(there, err)
		}
	}
	a.admin.want("404", "GET", "/documents/"+back, nil)
	s.destroyAll(nil)
	c := asks.want("200", "GET", "/destruction-requests/"+d.Request.String(), nil)
	if i := c["items"].([]any)[0].(obj); i["state"] != "destroyed" || i["number"] != number || c["requested_by"].(obj)["name"] != "Asks" || c["approved_by"].(obj)["name"] != "Approves" {
		t.Errorf("certificate: %v", c)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM files WHERE id = $1`, file); n != 0 {
		t.Error("the file is still there")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('document.destruction_begun', 'document.destroyed') AND (details->>'repeated')::boolean`); n != 2 {
		t.Errorf("%d audit entries", n)
	}
	// Nothing else can go this way: nobody but the owner of the schema can mark it.
	err = s.db.App(t, 1).InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `UPDATE destruction_items SET repeated = true`)
		return err
	})
	if err == nil {
		t.Error("the API can mark a destruction as repeated")
	}
	again := asks.ask("201", stays)
	approves.want("200", "POST", "/destruction-requests/"+again+"/approve", nil)
	a.admin.hold("Case 2", stays)
	s.due()
	s.destroyAll(nil)
	if got := asks.items(again); got != "Stays kept LEGAL_HOLD" {
		t.Error(got)
	}
}

func TestWhoMayDestroy(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	sales := a.department("Sales", "", nil)
	local, blind := a.person("Local"), a.person("Blind")
	a.grant(a.role("documents.destroy", "documents.view", "documents.manage"), local, sales, "allow")
	a.grant(a.role("documents.destroy"), blind, nil, "allow")
	owner := a.person("Owner")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	rule := a.admin.rule("One year", years(1))
	id, _ := owner.document("Old", nil, "confidential")
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
	s.over(id)

	for _, p := range []person{owner, local} { // a role for a department is not enough
		p.ask("403", id)
		p.want("403", "GET", "/destruction-requests", nil)
		p.want("403", "GET", "/documents?destruction=possible", nil)
	}
	blind.ask("400", id) // does not exist for them
	if got := asks.titles("?destruction=possible"); got != "Old" {
		t.Errorf("possible: %q", got)
	}
	for _, wrong := range []obj{{"reason": "x", "document_ids": []string{}}, {"reason": "", "document_ids": []string{id}}, {"reason": "x", "document_ids": []string{id, id}}, {"reason": "x", "document_ids": []string{uuid.NewV4().String()}}} {
		asks.want("400", "POST", "/destruction-requests", wrong)
	}
	request := asks.ask("201", id)
	path := "/destruction-requests/" + request
	approves.ask("409 ALREADY_REQUESTED", id)
	if got := asks.titles("?destruction=possible"); got != "" {
		t.Errorf("possible after the request: %q", got)
	}
	if got := approves.messages("") + "/" + a.admin.messages("") + "/" + blind.messages("") + "/" + asks.messages("") + "/" + owner.messages(""); got != "destruction*/destruction*/destruction*//" {
		t.Error("who knows of the request:", got)
	}
	for _, p := range []person{owner, local} {
		p.want("403", "GET", path, nil)
		p.want("403", "POST", path+"/approve", nil)
		p.want("403", "POST", path+"/cancel", obj{"reason": "x"})
		p.want("403", "POST", path+"/reject", obj{"reason": "x"})
	}
	asks.want("403 SAME_PERSON", "POST", path+"/approve", nil)
	blind.want("403 NOT_VISIBLE", "POST", path+"/approve", nil)
	for p, want := range map[person]bool{asks: false, blind: false, approves: true} {
		if got := p.want("200", "GET", path, nil)["can_approve"]; got != want {
			t.Errorf("may approve: %v, want %v", got, want)
		}
	}
	if got := blind.items(request); got != "waiting" {
		t.Errorf("they cannot see the document, but its title: %q", got)
	}
	a.admin.want("400", "POST", path+"/reject", obj{"reason": " "})
	approves.want("200", "POST", path+"/approve", nil)
	a.admin.want("409 CHANGED_MEANWHILE", "POST", path+"/approve", nil)
	a.admin.want("409 CHANGED_MEANWHILE", "POST", path+"/reject", obj{"reason": "x"})
	if got := owner.messages("") + "/" + asks.messages("") + "/" + a.admin.messages(""); got != "destruction_own*/destruction_answer*/destruction" {
		t.Error("messages after the approval:", got)
	}
	if m := owner.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj); m["request_id"] != nil || m["document"] != nil {
		t.Errorf("the owner has nothing to do with the request: %v", m)
	}
	if d, _ := owner.get(id)["destruction"].(obj); d == nil || d["due_at"] == nil || owner.titles("?destruction=planned&owner=me") != "Old" {
		t.Errorf("the owner does not see what will happen: %v", d)
	}
	// Everybody who may ask can also stop it.
	asks.want("200", "POST", path+"/cancel", obj{"reason": "The owner still needs it"})
	asks.want("409", "POST", path+"/cancel", obj{"reason": "again"})
	s.due()
	s.destroyAll(nil)
	if got := asks.items(request); got != "Old kept CANCELLED" || owner.get(id)["destruction"] != nil {
		t.Errorf("after stopping: %q", got)
	}
	if got := owner.messages("") + "/" + approves.messages(""); got != "destruction_own/destruction_answer* destruction" {
		t.Error("messages after stopping:", got)
	}
	second := asks.ask("201", id)
	approves.want("200", "POST", "/destruction-requests/"+second+"/reject", obj{"reason": "No"})
	if got := asks.items(second); got != "Old kept REJECTED" {
		t.Error(got)
	}
	for show, want := range map[string]int{"open": 0, "planned": 0, "done": 2} {
		if got := len(asks.want("200", "GET", "/destruction-requests?show="+show, nil)["requests"].([]any)); got != want {
			t.Errorf("%s: %d requests", show, got)
		}
	}
	asks.want("400", "GET", "/destruction-requests?show=all", nil)
	asks.want("400", "GET", "/documents?destruction=x", nil)
}

// What must stay is refused at the request, taken out at the approval, and kept by the worker.
func TestWhatMustNotBeDestroyed(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	rule, long, forever := a.admin.rule("One year", years(1)), a.admin.rule("Ten years", years(10)), a.admin.rule("Forever", obj{"starts": "registered", "counts_from": "day", "amount": nil, "unit": nil})
	archived := a.admin.rule("After archiving", obj{"starts": "archived", "counts_from": "day", "amount": 1, "unit": "day"})
	flow := a.admin.workflow(`[{"key": "a", "name": "Check", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, approves)
	set := func(id, rule string) {
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
	}
	month := func(id string) {
		s.db.Exec(t, `UPDATE documents SET deleted_at = now() - interval '31 days' WHERE id = $1`, id)
	}
	old := func(title string) string {
		id, _ := a.admin.document(title, nil, "internal")
		set(id, rule)
		s.over(id)
		return id
	}
	trashed := func(title string) string {
		id, _ := a.admin.document(title, nil, "internal")
		a.admin.want("204", "DELETE", "/documents/"+id, nil)
		month(id)
		return id
	}
	hold := a.admin.hold("Case")
	protections := []struct {
		problem string
		protect func(id string)
	}{
		{"LEGAL_HOLD", func(id string) { a.admin.want("204", "POST", "/documents/"+id+"/legal-holds", obj{"hold_id": hold}) }},
		{"PERIOD_RUNNING", func(id string) { set(id, long) }},
		{"PERIOD_RUNNING", func(id string) { set(id, forever) }},
		{"PERIOD_RUNNING", func(id string) { set(id, archived) }},
	}
	inUse := []struct {
		problem string
		protect func(id string)
	}{
		{"IN_WORKFLOW", func(id string) { a.admin.start(id, flow) }},
		{"VERSION_PENDING", func(id string) {
			a.admin.want("202", "POST", "/documents/"+id+"/versions", obj{"upload_id": a.admin.upload("new.pdf", "waiting")})
		}},
		{"NOT_IN_TRASH", func(id string) {
			a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": nil})
		}},
	}
	fromTrash := []struct {
		problem string
		protect func(id string)
	}{
		{"NOT_IN_TRASH", func(id string) { a.admin.want("204", "POST", "/documents/"+id+"/restore", nil) }},
		{"NOT_LONG_IN_TRASH", func(id string) {
			a.admin.want("204", "POST", "/documents/"+id+"/restore", nil)
			a.admin.want("204", "DELETE", "/documents/"+id, nil)
		}},
	}
	check := func(name, problem string, create func(string) string, protect func(string)) {
		t.Helper()
		early := create(name + " early")
		protect(early)
		asks.ask("409 NOT_DESTROYABLE", early)

		// Between the request and the approval; the other document goes on.
		between, fine := create(name+" between"), create(name+" fine")
		request := asks.ask("201", between, fine)
		protect(between)
		if got := asks.items(request); got != name+" between waiting "+problem+", "+name+" fine waiting" {
			t.Errorf("before the approval: %s", got)
		}
		approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
		// Between the approval and the day.
		late := create(name + " late")
		last := asks.ask("201", late)
		approves.want("200", "POST", "/destruction-requests/"+last+"/approve", nil)
		protect(late)
		s.due()
		s.destroyAll(nil)
		if got := asks.items(request) + "; " + asks.items(last); got != name+" between kept "+problem+", "+name+" fine destroyed; "+name+" late kept "+problem {
			t.Errorf("%s: %s", name, got)
		}
		a.admin.want("404", "GET", "/documents/"+fine, nil)
		for _, id := range []string{early, between, late} {
			file := s.fileOf(id, 1)
			if a.admin.get(id); s.oc.Files["space$acme!"+file] == "" {
				t.Errorf("%s: the file is gone", name)
			}
		}
	}
	for i, p := range protections {
		check(fmt.Sprint("old ", i), p.problem, old, p.protect)
		check(fmt.Sprint("trashed ", i), p.problem, trashed, p.protect)
	}
	for i, p := range inUse {
		check(fmt.Sprint("used ", i), p.problem, old, p.protect)
	}
	for i, p := range fromTrash {
		check(fmt.Sprint("back ", i), p.problem, trashed, p.protect)
	}
	// If nothing is left of a request, it can only be rejected.
	id := old("alone")
	request := asks.ask("201", id)
	set(id, forever)
	approves.want("409 NOTHING_TO_DESTROY", "POST", "/destruction-requests/"+request+"/approve", nil)

	// A document without a rule that is not in the trash, and one on the last day of its period.
	plain, _ := a.admin.document("plain", nil, "internal")
	asks.ask("409 NOT_DESTROYABLE", plain)
	last := old("last day")
	s.db.Exec(t, `UPDATE documents SET created_at = now() - interval '1 year' WHERE id = $1`, last)
	asks.ask("409 NOT_DESTROYABLE", last)
	s.db.Exec(t, `UPDATE documents SET created_at = now() - interval '1 year 1 day' WHERE id = $1`, last)
	asks.ask("201", last)
	if n := s.logged("document.destruction_refused"); n != len(protections)*2+len(inUse)+len(fromTrash) {
		t.Errorf("%d refusals are in the audit log", n)
	}
}

// A hold and the destruction at the same moment: whoever comes first, wins completely.
func TestHoldAgainstDestruction(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	rule, hold := a.admin.rule("One year", years(1)), a.admin.hold("Case")
	var ids []string
	for i := range 30 {
		id, _ := a.admin.document(fmt.Sprint(i), nil, "internal")
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
		ids = append(ids, id)
	}
	s.over(ids...)
	request := asks.ask("201", ids...)
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	s.due()
	w, _ := s.destroyer(nil)
	var wg sync.WaitGroup
	for range 3 { // several workers
		wg.Go(func() {
			if err := w.Look(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	held := make([]int, len(ids))
	for i, id := range slices.Backward(ids) {
		wg.Go(func() { held[i] = a.admin.send("POST", "/documents/"+id+"/legal-holds", obj{"hold_id": hold}).Code })
	}
	wg.Wait()
	for i, id := range ids {
		there := s.db.Count(t, `SELECT count(*) FROM documents WHERE id = $1`, id) == 1
		state := s.one(`SELECT state FROM destruction_items WHERE document_id = $1`, id)
		if there != (held[i] == 204) || there != (state == "kept") || held[i] != 204 && held[i] != 404 && held[i] != 409 {
			t.Errorf("hold answered %d, document there: %v, %s", held[i], there, state)
		}
	}
	if n := s.logged("document.destruction_begun") + s.logged("document.destruction_refused"); n != len(ids) {
		t.Errorf("%d entries for %d documents", n, len(ids))
	}
}

// Whoever stops a request waits for the worker, or the worker finds that it was stopped.
func TestStoppingAgainstDestruction(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	w, _ := s.destroyer(nil)
	rule := a.admin.rule("One year", years(1))
	stopped := 0
	for range 8 {
		id, _ := a.admin.document("x", nil, "internal")
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
		s.over(id)
		request := asks.ask("201", id)
		approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
		s.due()
		var wg sync.WaitGroup
		var code int
		wg.Go(func() { code = asks.send("POST", "/destruction-requests/"+request+"/cancel", obj{"reason": "x"}).Code })
		wg.Go(func() {
			if err := w.Look(t.Context()); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		there := s.db.Count(t, `SELECT count(*) FROM documents WHERE id = $1`, id) == 1
		if there != (code == 200) || code != 200 && code != 409 {
			t.Errorf("stopping answered %d, document there: %v", code, there)
		}
		if there {
			stopped++
		}
	}
	t.Logf("stopped in time: %d of 8", stopped)
}

func TestDestructionDuringFailures(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	rule := a.admin.rule("One year", years(1))
	begin := func(title string) (request, external string) {
		id, _ := a.admin.document(title, nil, "internal")
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
		s.over(id)
		external = "space$acme!" + s.fileOf(id, 1)
		request = asks.ask("201", id)
		approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
		s.due()
		s.solr.fail(true, "") // the search index may be away
		w, _ := s.destroyer(nil)
		_ = w.Look(t.Context()) // it fails if an earlier one waits for the index
		s.solr.fail(false, "")
		return request, external
	}
	round := func() string {
		t.Helper()
		s.db.Exec(t, `UPDATE file_destructions SET next_try_at = now() WHERE next_try_at < 'infinity'`)
		s.destroyAll(nil)
		return s.one(`SELECT coalesce((SELECT CASE WHEN next_try_at = 'infinity' THEN 'operator' ELSE 'again' END FROM file_destructions), 'done')`)
	}
	gone := func(external string) bool { return s.oc.Files[external] == "" && s.oc.Trash[external] == "" }
	is := func(method string) func(*http.Request) int {
		return func(r *http.Request) int {
			if trash := strings.Contains(r.URL.Path, "/trash-bin/"); method == "purge" && r.Method == "DELETE" && trash || method == "trash" && r.Method == "DELETE" && !trash || method == r.Method {
				return 500
			}
			return 0
		}
	}

	// While OpenCloud or its storage is away, nothing is touched, and it goes on afterwards.
	for _, method := range []string{"GET", "trash", "purge"} {
		request, external := begin("away " + method)
		s.oc.Fail = is(method)
		if got := round(); got != "again" || gone(external) {
			t.Errorf("%s fails: %s", method, got)
		}
		if got := asks.items(request); got != "away "+method+" destroying" {
			t.Errorf("%s fails: %s", method, got)
		}
		s.oc.Fail = nil
		if got := round(); got != "done" || !gone(external) || asks.items(request) != "away "+method+" destroyed" {
			t.Errorf("after %s has failed: %s", method, got)
		}
	}
	// It answers with an error although the file has left the trash. Nobody knows whether the
	// content is gone, so there is no certificate until an operator has found out.
	request, external := begin("unsure")
	s.oc.Lose = is("purge")
	if got := round(); got != "operator" {
		t.Error(got)
	}
	s.oc.Lose = nil
	if got := round(); got != "operator" || asks.items(request) != "unsure destroying" || !gone(external) {
		t.Errorf("%s, %s", got, asks.items(request))
	}
	s.db.Exec(t, `DELETE FROM file_destructions`)

	// The worker stopped after it had asked.
	for i, before := range []func(string){
		func(string) {},
		func(id string) { s.oc.Trash[id] = s.oc.Files[id]; delete(s.oc.Files, id) },
	} {
		_, external := begin(fmt.Sprint("stopped ", i))
		s.db.Exec(t, `UPDATE file_destructions SET asked_at = now()`)
		s.oc.Names["/dav/spaces/space$acme/day/"+rand.Text()] = external
		before(external)
		if got := round(); got != "done" || !gone(external) {
			t.Errorf("%d: %s", i, got)
		}
	}
	// Somebody removed the file in OpenCloud itself, or it was lost.
	_, external = begin("lost")
	delete(s.oc.Files, external)
	if got := round(); got != "operator" {
		t.Errorf("lost: %s", got)
	}
	s.db.Exec(t, `DELETE FROM file_destructions`)

	// What other workers still have to remove comes first.
	_, external = begin("copies")
	file := strings.TrimPrefix(external, "space$acme!")
	s.db.Exec(t, `UPDATE uploads SET staging_key = 'x' WHERE id = $1`, file)
	if got := round(); got != "again" || gone(external) || s.one(`SELECT problem FROM file_destructions`) != "" {
		t.Errorf("copies: %s", got)
	}
	s.db.Exec(t, `UPDATE uploads SET staging_key = NULL WHERE id = $1`, file)
	s.db.Exec(t, `INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome) VALUES ($1, $2, $1, 'day', 'removing')`, file, a.id.String())
	if got := round(); got != "again" || gone(external) {
		t.Errorf("another copy: %s", got)
	}
	s.db.Exec(t, `UPDATE storage_attempts SET outcome = 'removed'`)
	if got := round(); got != "done" || !gone(external) {
		t.Error(got)
	}

	// While the index is away there is no certificate.
	request, _ = begin("index")
	_, content := s.destroyer(nil)
	if err := content.Look(t.Context()); err != nil {
		t.Error(err)
	}
	s.db.Exec(t, `UPDATE destruction_items SET begun_at = now() - interval '1 hour' WHERE state = 'destroying'`)
	s.solr.fail(true, "")
	w, _ := s.destroyer(nil)
	if err := w.Look(t.Context()); err == nil || asks.items(request) != "index destroying" {
		t.Errorf("%v, %s", err, asks.items(request))
	}
	s.solr.fail(false, "")
	if err := w.Look(t.Context()); err != nil || asks.items(request) != "index destroyed" {
		t.Errorf("%v, %s", err, asks.items(request))
	}
	// Nobody has said how long backups are kept, and the certificate does not pretend to know.
	if i := asks.want("200", "GET", "/destruction-requests/"+request, nil)["items"].([]any)[0].(obj); i["backups_until"] != nil {
		t.Errorf("%v", i)
	}

	// A suspended tenant cannot object, so nothing is destroyed.
	id, _ := a.admin.document("suspended", nil, "internal")
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
	s.over(id)
	request = asks.ask("201", id)
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	s.due()
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended'`)
	s.destroyAll(nil)
	s.db.Exec(t, `UPDATE tenants SET status = 'active'`)
	a.admin.get(id)
}

func TestDestructionOfOthersIsOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	var ids, requests []string
	for _, x := range []*tenant{a, b} {
		id, _ := x.admin.document("Secret of "+x.slug, nil, "internal")
		x.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": x.admin.rule("One year", years(1))})
		s.over(id)
		ids = append(ids, id)
	}
	b.admin.ask("400", ids[0])
	b.admin.ask("400", ids[1], ids[0])
	if got := b.admin.titles("?destruction=possible"); got != "Secret of other" {
		t.Error(got)
	}
	second := a.person("second")
	a.grant(a.id, second, nil, "allow")
	requests = append(requests, a.admin.ask("201", ids[0]))
	b.admin.want("404", "GET", "/destruction-requests/"+requests[0], nil)
	b.admin.want("404", "POST", "/destruction-requests/"+requests[0]+"/approve", nil)
	b.admin.want("404", "POST", "/destruction-requests/"+requests[0]+"/reject", obj{"reason": "x"})
	b.admin.want("404", "POST", "/destruction-requests/"+requests[0]+"/cancel", obj{"reason": "x"})
	if got := b.admin.want("200", "GET", "/destruction-requests", nil)["requests"].([]any); len(got) != 0 {
		t.Errorf("%v", got)
	}
	if b.admin.messages("") != "" {
		t.Error("the other tenant was told")
	}
	second.want("200", "POST", "/destruction-requests/"+requests[0]+"/approve", nil)
	s.due()
	// The worker of one tenant cannot destroy documents of another, whatever it asks for.
	db := s.db.As(t, "dms_worker", 1)
	for _, tenant := range []uuid.UUID{b.id, uuid.NewV4()} {
		var answer *string
		if err := db.InTenant(t.Context(), tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Context(), `SELECT destroy_document($1, $2)`, requests[0], ids[0]).Scan(&answer)
		}); err != nil || answer != nil {
			t.Errorf("%v, %v", answer, err)
		}
		for _, call := range []string{`SELECT forget_file($1)`, `SELECT finish_destruction($2, $1, 1)`} {
			var done bool
			if err := db.InTenant(t.Context(), tenant, func(tx pgx.Tx) error {
				return tx.QueryRow(t.Context(), strings.ReplaceAll(call, "$2", "'"+requests[0]+"'"), s.fileOf(ids[0], 1)).Scan(&done)
			}); err != nil || done {
				t.Errorf("%s: %v, %v", call, done, err)
			}
		}
	}
	s.destroyAll(nil)
	a.admin.want("404", "GET", "/documents/"+ids[0], nil)
	b.admin.get(ids[1])
}

// The database refuses what no request allows, even if the worker asks for it.
func TestTheDatabaseGuardsDestruction(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	asks, approves := a.keepers()
	id, _ := a.admin.document("Old", nil, "internal")
	a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": a.admin.rule("One year", years(1))})
	s.over(id)
	request := asks.ask("201", id)
	db := s.db.As(t, "dms_worker", 1)
	try := func(want string) {
		t.Helper()
		var answer *string
		if err := db.InTenant(context.Background(), a.id, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT destroy_document($1, $2)`, request, id).Scan(&answer)
		}); err != nil {
			t.Fatal(err)
		}
		got := "nothing"
		if answer != nil {
			got = "done " + *answer
		}
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	try("nothing") // nobody has approved it
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	try("nothing") // too early
	s.due()
	file := s.fileOf(id, 1)
	if err := db.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
		var done bool
		if err := tx.QueryRow(t.Context(), `SELECT forget_file($1)`, file).Scan(&done); err != nil || done {
			t.Errorf("forgot a file of a document: %v, %v", done, err)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	try("done ")
	try("nothing") // only once
	if _, err := s.db.Owner.Exec(`UPDATE destruction_requests SET approved_by = requested_by`); !strings.Contains(fmt.Sprint(err), "two_people") {
		t.Errorf("one person alone: %v", err)
	}
}

func TestReminders(t *testing.T) {
	s := start(t)
	a, mail := s.tenant("acme"), mailtest.New(t)
	s.tenant("other")
	sales := a.department("Sales", "", nil)
	keeper, local, elsewhere, owner := a.person("keeper"), a.person("local"), a.person("elsewhere"), a.person("owner")
	role := a.role("retention.manage")
	a.grant(role, keeper, nil, "allow")
	a.grant(role, local, sales, "allow")
	a.grant(role, elsewhere, a.department("Beside", "", nil), "allow")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	rule := a.admin.rule("One year", years(1))
	add := func(title string, days int) string {
		id, _ := owner.document(title, sales, "internal")
		a.admin.want("204", "PUT", "/documents/"+id+"/retention-policy", obj{"policy_id": rule})
		s.db.Exec(t, `UPDATE documents SET created_at = now() - interval '1 year' + make_interval(days => $2) WHERE id = $1`, id, days)
		return id
	}
	w, _ := s.destroyer(nil)
	remind := func() {
		t.Helper()
		if err := w.Remind(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	all := func() string {
		return strings.Join([]string{keeper.messages(""), local.messages(""), elsewhere.messages(""), owner.messages("")}, "/")
	}
	add("later", 31)
	add("over", -1)
	trash := add("trash", 5)
	a.admin.want("204", "DELETE", "/documents/"+trash, nil)
	remind()
	if got := all(); got != "///" {
		t.Error("nothing ends soon:", got)
	}
	soon := add("soon", 30)
	add("today", 0)
	if got := owner.titles("?retention=ending"); got != "today, soon" {
		t.Errorf("list: %s", got)
	}
	remind()
	remind()
	if got := all(); got != "ending*/ending*//ending_own*" {
		t.Error("once for all documents:", got)
	}
	if err := s.mail(mail); err != nil || len(mail.Taken()) != 4 { // the administrator, too
		t.Errorf("emails: %v", err)
	}
	keeper.want("204", "POST", "/notifications/read", obj{"up_to": keeper.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)["id"]})
	remind()
	if got := keeper.messages(""); got != "ending" {
		t.Error("the same documents again:", got)
	}
	// Another end is news.
	s.db.Exec(t, `UPDATE documents SET created_at = created_at - interval '3 days' WHERE id = $1`, soon)
	remind()
	if got := keeper.messages(""); got != "ending* ending" {
		t.Error("after a change:", got)
	}
}
