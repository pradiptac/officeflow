package documents_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
)

func (p person) folder(name string, department *uuid.UUID, parent any) string {
	p.t.Helper()
	id, _ := p.want("201", "POST", "/folders", obj{"name": name, "department_id": department, "parent_id": parent})["id"].(string)
	return id
}

// folders gives all names of a place, those in others with their path.
func (p person) folders(department *uuid.UUID) string {
	p.t.Helper()
	path := "/folders"
	if department != nil {
		path += "?department=" + department.String()
	}
	list := p.want("200", "GET", path, nil)["folders"].([]any)
	names, parents := map[any]string{}, map[any]any{}
	for _, f := range list {
		f := f.(obj)
		names[f["id"]], parents[f["id"]] = f["name"].(string), f["parent_id"]
	}
	var out []string
	for _, f := range list {
		id := f.(obj)["id"]
		name := names[id]
		for parent := parents[id]; parent != nil; parent = parents[parent] {
			name = names[parent] + "/" + name
		}
		out = append(out, name)
	}
	return strings.Join(out, ", ")
}

// move returns the codes of what was refused.
func (p person) move(folder any, documents ...string) string {
	p.t.Helper()
	out := p.want("200", "POST", "/documents/move", obj{"document_ids": documents, "folder_id": folder})
	var codes []string
	for _, r := range out["refused"].([]any) {
		codes = append(codes, r.(obj)["code"].(string))
	}
	if n := len(out["moved"].([]any)); n+len(codes) != len(documents) {
		p.t.Errorf("%d documents, but %v", len(documents), out)
	}
	return strings.Join(codes, " ")
}

// placeOf says in which department and folder a document is.
func (p person) placeOf(document string) string {
	p.t.Helper()
	d := p.want("200", "GET", "/documents/"+document, nil)
	name := func(key string) string {
		if v, ok := d[key].(obj); ok {
			return v["name"].(string)
		}
		return "-"
	}
	return name("department") + "/" + name("folder")
}

func TestFolders(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	finance, sales := a.department("Finance", "FIN", nil), a.department("Sales", "", nil)
	below := a.department("Payroll", "", finance)
	p := a.people("boss", "member", "stranger", "denied")
	boss, member, stranger, denied := p[0], p[1], p[2], p[3]
	a.join(boss, finance, true)
	a.join(member, finance, false)
	a.join(denied, finance, false)
	a.grant(a.role("documents.view"), denied, nil, "deny")

	invoices := boss.folder(" Invoices ", finance, nil)
	year := boss.folder("2026", finance, invoices)
	boss.folder("Payslips", below, nil) // the manager looks after what is below
	boss.want("409 NAME_TAKEN", "POST", "/folders", obj{"name": "INVOICES", "department_id": finance})
	boss.folder("Invoices", finance, year) // elsewhere the name is free
	for body, want := range map[*obj]string{
		{"name": "x", "department_id": sales}: "403", {"name": "x", "department_id": uuid.NewV7()}: "403",
		{"name": "", "department_id": finance}: "400", {"name": strings.Repeat("x", 101), "department_id": finance}: "400", {"name": "a\nb", "department_id": finance}: "400",
		{"name": "x", "department_id": finance, "parent_id": uuid.NewV7()}: "400", {"name": "x", "department_id": below, "parent_id": invoices}: "400", {"name": "x", "parent_id": invoices}: "400",
	} {
		boss.want(want, "POST", "/folders", *body)
	}
	a.admin.want("400", "POST", "/folders", obj{"name": "x", "department_id": uuid.NewV7()})
	for who, want := range map[*person]string{&boss: "2026", &member: "2026", &stranger: "", &denied: "", &a.admin: "2026", &other.admin: ""} {
		if got := who.folders(finance); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", who.id, got)
		}
	}
	if got := boss.folders(finance); got != "Invoices/2026, Invoices, Invoices/2026/Invoices" && got != "Invoices/2026, Invoices/2026/Invoices, Invoices" {
		t.Error(got)
	}

	// Members use them, but only those who look after the documents change them.
	if member.want("200", "GET", "/folders?department="+finance.String(), nil)["can_manage"] != false || boss.want("200", "GET", "/folders?department="+finance.String(), nil)["can_manage"] != true {
		t.Error("can_manage")
	}
	for who, want := range map[*person]string{&member: "403", &stranger: "404", &denied: "404", &other.admin: "404"} {
		who.want(want, "PATCH", "/folders/"+year, obj{"name": "x"})
		who.want(want, "DELETE", "/folders/"+year, nil)
	}

	for _, who := range []person{member, stranger, denied} {
		who.want("403", "POST", "/folders", obj{"name": "x", "department_id": finance, "parent_id": year})
	}
	other.admin.want("400", "POST", "/folders", obj{"name": "x", "department_id": finance}) // for them it does not exist

	// Moving, and no circles.
	path := "/folders/" + invoices
	boss.want("409 FOLDER_CIRCLE", "PATCH", path, obj{"parent_id": year})
	boss.want("409 FOLDER_CIRCLE", "PATCH", path, obj{"parent_id": invoices})
	boss.want("400", "PATCH", path, obj{})
	boss.want("204", "PATCH", path, obj{"name": "Bills"})
	boss.want("204", "PATCH", "/folders/"+year, obj{"parent_id": nil})
	if got := member.folders(finance); got != "2026, Bills, 2026/Invoices" {
		t.Error(got)
	}
	deep, first := any(nil), ""
	for i := range 10 {
		deep = boss.folder(fmt.Sprint("level ", i), finance, deep)
		if i == 0 {
			first = deep.(string)
		}
	}
	boss.want("409 FOLDERS_TOO_DEEP", "POST", "/folders", obj{"name": "x", "department_id": finance, "parent_id": deep})
	boss.want("409 FOLDERS_TOO_DEEP", "PATCH", "/folders/"+first, obj{"parent_id": invoices})
	boss.want("204", "DELETE", "/folders/"+deep.(string), nil)
	boss.want("409 FOLDER_NOT_EMPTY", "DELETE", "/folders/"+first, nil)

	// One's own ones are nobody else's business.
	mine := member.folder("Private", nil, nil)
	if member.folders(nil) != "Private" || boss.folders(nil) != "" || a.admin.folders(nil) != "" {
		t.Error("own folders")
	}
	a.admin.want("404", "PATCH", "/folders/"+mine, obj{"name": "x"})
	a.admin.want("404", "GET", "/documents?folder="+mine, nil)
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE resource_type = 'folder' AND details::text LIKE '%Private%'`); n != 0 {
		t.Error("the log tells about private folders")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('folder.created', 'folder.changed', 'folder.deleted')`); n != 17 {
		t.Error("log:", n)
	}
	a.admin.want("409 DEPARTMENT_IN_USE", "DELETE", "/departments/"+below.String(), nil)
	s.db.Exec(t, `INSERT INTO folders (id, tenant_id, department_id, name) SELECT gen_random_uuid(), $1, $2, i::text FROM generate_series(1, 1000) i`, a.id.String(), sales.String())
	a.admin.want("409 TOO_MANY_FOLDERS", "POST", "/folders", obj{"name": "x", "department_id": sales})
}

func TestDocumentsInFolders(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	finance, sales := a.department("Finance", "FIN", nil), a.department("Sales", "", nil)
	p := a.people("boss", "member", "guest", "seller")
	boss, member, guest, seller := p[0], p[1], p[2], p[3]
	a.join(boss, finance, true)
	a.join(boss, sales, true)
	a.join(member, finance, false)
	a.join(seller, sales, true)
	a.grant(a.role("documents.create"), member, nil, "allow")
	bills, deals := boss.folder("Bills", finance, nil), boss.folder("Deals", sales, nil)
	old := boss.folder("Old", finance, bills)
	mine := member.folder("Mine", nil, nil)

	// A new document goes right into the folder, and to its department.
	upload := func(who person, title string, more obj) (string, string) {
		t.Helper()
		body := obj{"upload_id": who.upload(title+".pdf", "stored"), "title": title}
		for k, v := range more {
			body[k] = v
		}
		return registered(who.want("201", "POST", "/documents", body))
	}
	one, number := upload(member, "One", obj{"folder_id": bills})
	if got := member.placeOf(one); got != "Finance/Bills" || !strings.HasPrefix(number, "ACME/FIN/") {
		t.Error(got, number)
	}
	two, _ := upload(member, "Two", obj{"folder_id": mine})
	secret, _ := boss.document("Secret", finance, "confidential")
	for _, wrong := range []obj{{"folder_id": deals}, {"folder_id": bills, "department_id": sales}, {"folder_id": uuid.NewV7()}} {
		wrong["upload_id"] = member.upload("x.pdf", "stored")
		member.want("400", "POST", "/documents", wrong)
	}
	member.want("409 NOT_YOURS", "POST", "/documents", obj{"upload_id": member.upload("x.pdf", "stored"), "folder_id": mine, "owner_id": boss.id})

	// Lists, with the folder and without.
	if got := boss.move(old, secret); got != "" {
		t.Error(got)
	}
	three, _ := boss.document("Three", finance, "internal")
	for query, want := range map[string]string{"?folder=" + bills: "One", "?folder=" + old: "", "?department=" + finance.String() + "&folder=none": "Three", "?folder=" + mine: "Two", "?department=" + finance.String(): "Three, One"} {
		if got := member.titles(query); got != want {
			t.Errorf("%s: %q", query, got)
		}
	}
	if got := boss.titles("?folder=" + old); got != "Secret" {
		t.Error("a folder shows only what one may see:", got)
	}
	for _, who := range []person{guest, seller, other.admin} {
		who.want("404", "GET", "/documents?folder="+bills, nil)
	}
	member.want("400", "GET", "/documents?folder=x", nil)

	// Whoever only has a share does not learn the folder, and cannot take it out either.
	member.want("204", "POST", "/documents/"+one+"/shares", obj{"user_id": guest.id, "can_edit": true})
	if got := guest.placeOf(one); got != "Finance/-" {
		t.Error(got)
	}
	if got := guest.move(nil, one); got != "" || member.placeOf(one) != "Finance/Bills" {
		t.Error("taken out by somebody who cannot see it:", got, member.placeOf(one))
	}
	guest.want("404", "POST", "/documents/move", obj{"document_ids": []string{one}, "folder_id": bills})

	// In one department: no change of the document.
	revision := member.want("200", "GET", "/documents/"+one, nil)["revision"]
	if got := member.move(old, one, three, uuid.NewV7().String(), secret); got != "FORBIDDEN NOT_FOUND NOT_FOUND" && len(strings.Fields(got)) != 3 {
		t.Error(got)
	}
	if d := member.want("200", "GET", "/documents/"+one, nil); member.placeOf(one) != "Finance/Old" || d["revision"] != revision || boss.placeOf(three) != "Finance/-" {
		t.Error("moved", d["revision"], boss.placeOf(three))
	}
	// To another department: other people can reach it, so more is needed.
	member.want("404", "POST", "/documents/move", obj{"document_ids": []string{one}, "folder_id": deals})
	if got := boss.move(deals, one, secret); got != "" || boss.placeOf(one) != "Sales/Deals" || boss.placeOf(secret) != "Sales/Deals" {
		t.Error(got, boss.placeOf(one))
	}
	if d := boss.want("200", "GET", "/documents/"+one, nil); d["number"] != number || d["revision"] != revision.(float64)+1 {
		t.Error("the number stays:", d["number"], d["revision"])
	}
	if seller.titles("?folder="+deals) != "Secret, One" {
		t.Error("the manager of the new department sees them")
	}
	// Into one's own folders only what one owns.
	if got := boss.move(boss.folder("Mine", nil, nil), one); got != "NOT_YOURS" {
		t.Error(got)
	}
	if got := member.move(mine, one); got != "" || member.placeOf(one) != "-/Mine" {
		t.Error("the owner takes it back:", got, member.placeOf(one))
	}
	if got := member.move(nil, one); got != "" || member.placeOf(one) != "-/-" {
		t.Error("out of the folder:", got, member.placeOf(one))
	}
	for _, wrong := range []obj{{}, {"document_ids": []string{one}}, {"document_ids": []string{}, "folder_id": nil}, {"document_ids": strings.Split(strings.Repeat(one+" ", 101)[:101*37-1], " "), "folder_id": nil}} {
		member.want("400", "POST", "/documents/move", wrong)
	}

	// Whoever changes department or owner in another way takes it out of the folder.
	d := boss.want("200", "GET", "/documents/"+secret, nil)
	boss.want("204", "PATCH", "/documents/"+secret, obj{"revision": d["revision"], "department_id": finance})
	if got := boss.placeOf(secret); got != "Finance/-" {
		t.Error(got)
	}
	d = member.want("200", "GET", "/documents/"+two, nil)
	member.want("204", "PATCH", "/documents/"+two, obj{"revision": d["revision"], "owner_id": boss.id})
	if n := s.db.Count(t, `SELECT count(*) FROM documents WHERE folder_id IS NOT NULL`); n != 0 {
		t.Error("still in a folder:", n)
	}

	// Only empty folders can go. What is in the trash comes back without one.
	if got := boss.move(bills, secret, three); got != "" {
		t.Error(got)
	}
	boss.want("204", "DELETE", "/folders/"+old, nil)
	boss.want("409 FOLDER_NOT_EMPTY", "DELETE", "/folders/"+bills, nil)
	boss.want("204", "DELETE", "/documents/"+three, nil)
	if got := boss.move(bills, three); got != "DOCUMENT_IN_TRASH" {
		t.Error(got)
	}
	boss.want("409 FOLDER_NOT_EMPTY", "DELETE", "/folders/"+bills, nil)
	if got := boss.move(nil, secret); got != "" {
		t.Error(got)
	}
	boss.want("204", "DELETE", "/folders/"+bills, nil)
	boss.want("204", "POST", "/documents/"+three+"/restore", nil)
	if got := boss.placeOf(three); got != "Finance/-" {
		t.Error(got)
	}
}

// The file arrives later than the request, and meanwhile the folder can be gone.
func TestUploadIntoAFolder(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "", nil)
	for _, gone := range []bool{false, true} {
		folder := a.admin.folder(fmt.Sprint(gone), finance, nil)
		upload := a.admin.upload("a.pdf", "waiting")
		a.admin.want("202", "POST", "/documents", obj{"upload_id": upload, "folder_id": folder})
		want := "Finance/false"
		if gone {
			a.admin.want("204", "DELETE", "/folders/"+folder, nil)
			want = "Finance/-"
		}
		if err := a.admin.stored(upload, "a.pdf"+fmt.Sprint(gone)); err != nil {
			t.Fatal(err)
		}
		id, _ := registered(a.admin.want("200", "POST", "/documents", obj{"upload_id": upload}))
		if got := a.admin.placeOf(id); got != want {
			t.Error(got)
		}
	}
}

func TestSearchInFolders(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "", nil)
	member, stranger := a.person("member"), a.person("stranger")
	a.join(member, finance, false)
	bills := a.admin.folder("Bills", finance, nil)
	inside := a.admin.folder("2026", finance, bills)
	aside := a.admin.folder("Else", finance, nil)
	for title, folder := range map[string]any{"contract one": bills, "contract two": inside, "contract three": aside, "contract four": nil} {
		id, _ := a.admin.document(title, finance, "internal")
		a.admin.move(folder, id)
	}
	s.index()
	found := func(p person, folder string) string {
		t.Helper()
		var out []string
		for _, r := range p.want("200", "GET", "/search?sort=newest&q=contract&folder="+folder, nil)["results"].([]any) {
			out = append(out, r.(obj)["document"].(obj)["title"].(string))
		}
		return strings.Join(slices.Sorted(slices.Values(out)), ", ")
	}
	if got := found(member, bills); got != "contract one, contract two" {
		t.Error("also what is further inside:", got)
	}
	// Moving a folder counts at once, although the index is not written again.
	a.admin.want("204", "PATCH", "/folders/"+inside, obj{"parent_id": aside})
	if got := found(member, bills) + "/" + found(member, aside); got != "contract one/contract three, contract two" {
		t.Error(got)
	}
	stranger.want("404", "GET", "/search?q=contract&folder="+bills, nil)
	if got := len(member.want("200", "POST", "/search/advanced", obj{"folder": aside})["results"].([]any)); got != 2 {
		t.Error("advanced:", got)
	}
}

func TestFoldersAtTheSameTime(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "", nil)
	// Two put folders into each other: one of them is told that this is a circle.
	for i := range 5 {
		x, y := a.admin.folder(fmt.Sprint("x", i), finance, nil), a.admin.folder(fmt.Sprint("y", i), finance, nil)
		if got := many(2, func(i int) int {
			from, to := x, y
			if i == 1 {
				from, to = y, x
			}
			return a.admin.send("PATCH", "/folders/"+from, obj{"parent_id": to}).Code
		}); got[204] != 1 || got[409] != 1 {
			t.Error(got)
		}
	}
	// One deletes a folder while others put something into it: never a document in a folder that is gone, and no error.
	for i := range 5 {
		folder := a.admin.folder(fmt.Sprint("f", i), finance, nil)
		var ids []string
		for j := range 4 {
			id, _ := a.admin.document(fmt.Sprint(i, j), finance, "internal")
			ids = append(ids, id)
		}
		got := many(5, func(i int) int {
			if i == 4 {
				return a.admin.send("DELETE", "/folders/"+folder, nil).Code
			}
			return a.admin.send("POST", "/documents/move", obj{"document_ids": ids, "folder_id": folder}).Code
		})
		if got[200]+got[204]+got[404]+got[409] != 5 {
			t.Error(got)
		}
	}
	if n := s.db.Count(t, `SELECT count(*) FROM documents d WHERE folder_id IS NOT NULL AND NOT EXISTS (SELECT FROM folders f WHERE f.id = d.folder_id)`); n != 0 {
		t.Error(n)
	}
}

// Going back to a version without folders and forward again: it has written entries that know no folder.
func TestSearchInFoldersAfterGoingBack(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	folder := a.admin.folder("Bills", nil, nil)
	id, _ := a.admin.document("contract", nil, "internal")
	a.admin.move(folder, id)
	s.index()
	compare := func() {
		t.Helper()
		if err := s.indexer().Compare(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	compare() // the first time for this tenant: everything is written
	s.index()
	format := func() int {
		return s.db.Count(t, `SELECT format FROM search_checks WHERE tenant_id = $1`, a.id.String())
	}
	now := format()
	if err := s.db.As(t, "dms_worker", 1).InTenant(t.Context(), a.id, func(tx pgx.Tx) error { // as the old worker does
		_, err := tx.Exec(t.Context(), `SELECT claim_search_check($1, interval '1 minute')`, now-1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := format(); got != now-1 {
		t.Error("format", got)
	}
	waiting := func() int { return s.db.Count(t, `SELECT count(*) FROM search_entries WHERE wanted > indexed`) }
	before := waiting()
	compare()
	if format() != now || before != 0 || waiting() != 1 {
		t.Error("not written again:", format(), before, waiting())
	}
}
