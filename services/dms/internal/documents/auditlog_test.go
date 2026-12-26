package documents_test

import (
	"encoding/csv"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// log returns entries as "who action what", the newest first, with a + if there are details.
func (p person) log(query string) string {
	p.t.Helper()
	out := p.want("200", "GET", "/audit-events?"+query, nil)
	names := out["names"].(obj)
	var lines []string
	for _, e := range out["events"].([]any) {
		e := e.(obj)
		who, about := e["actor"].(obj), e["resource"].(obj)
		name := who["name"]
		if name == "" {
			name = who["kind"]
		}
		line := fmt.Sprintf("%v %v %v", name, e["action"], names[about["id"].(string)])
		if e["details"] != nil {
			line += " +"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "; ")
}

// csv returns an export without the names of the columns.
func (p person) csv(query string) [][]string {
	p.t.Helper()
	w := p.send("GET", "/audit-events/export?"+query, nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; ") {
		p.t.Fatalf("export: %d %v %s", w.Code, w.Header(), w.Body)
	}
	text, ok := strings.CutPrefix(w.Body.String(), "\ufeff")
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil || !ok || len(rows) == 0 || rows[0][0] != "time_utc" {
		p.t.Fatalf("export: %v %v", err, rows)
	}
	return rows[1:]
}

func (t *tenant) auditor(name string, more ...string) person {
	p := t.person(name)
	t.grant(t.role(append(more, "audit.view")...), p, nil, "allow")
	return p
}

// author is somebody who may file documents.
func (t *tenant) author(name string) person {
	p := t.person(name)
	t.grant(t.role("documents.create"), p, nil, "allow")
	return p
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestWhoSeesTheAuditLog(t *testing.T) {
	s := start(t)
	acme := s.tenant("acme")
	sales := acme.department("Sales", "S", nil)
	boss, plain := acme.person("Boss"), acme.person("Plain")
	acme.join(boss, sales, true)
	acme.grant(acme.role("audit.view"), boss, sales, "allow") // not for the whole tenant
	denied := acme.auditor("Denied")
	acme.grant(acme.role("audit.view"), denied, nil, "deny")
	for _, p := range []person{boss, plain, denied} {
		p.want("403", "GET", "/audit-events", nil)
		p.want("403", "GET", "/audit-events/export", nil)
	}

	ada := acme.author("Ada")
	id, number := ada.document("Secret plan", nil, "confidential")
	ada.patch("204", id, obj{"title": "Very secret plan"})
	about := "action=document.changed&document=" + id
	blind, keeper := acme.auditor("Blind"), acme.auditor("Keeper", "documents.view")
	expect(t, "without access to the document", blind.log(about), "Ada document.changed "+number)
	expect(t, "with access", keeper.log(about), "Ada document.changed "+number+", Very secret plan +")
	if all := fmt.Sprint(blind.want("200", "GET", "/audit-events", nil), blind.csv("document="+id)); strings.Contains(all, "ecret plan") {
		t.Error("the log shows a title that the reader may not know:", all)
	}
	for _, c := range []struct {
		p    person
		want bool
	}{{blind, false}, {keeper, true}} {
		if e := c.p.want("200", "GET", "/audit-events?"+about, nil)["events"].([]any)[0].(obj); e["can_open"] != c.want {
			t.Error(e)
		}
	}
	s.db.Exec(t, `INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, details)
		VALUES (gen_random_uuid(), $1, 'system', 'storage.missing', 'storage_finding', 'x', 'success', '', '{"path": "/somewhere"}')`, acme.id.String())
	expect(t, "storage", blind.log("action=storage.missing")+"; "+acme.auditor("Keeper of files", "storage.view").log("action=storage.missing"), "system storage.missing <nil>; system storage.missing <nil> +")

	// Who does not look after holds and destruction sees that something happened, not why.
	hold := acme.admin.hold("Miller case", id)
	for _, c := range []struct {
		p    person
		want string
	}{
		{keeper, "admin document.hold_placed " + number + ", Very secret plan; admin legal_hold.created <nil>"},
		{acme.auditor("Lawyer", "legal_holds.manage"), "admin document.hold_placed " + number + " +; admin legal_hold.created Miller case +"},
	} {
		var got []string
		for _, line := range strings.Split(c.p.log("action=retention"), "; ") {
			if strings.Contains(line, "hold") {
				got = append(got, line)
			}
		}
		expect(t, "holds", strings.Join(got, "; "), c.want)
	}
	acme.admin.want("204", "POST", "/legal-holds/"+hold+"/release", obj{"reason": "Over"})

	asks, approves := acme.keepers()
	ada.want("204", "DELETE", "/documents/"+id, nil)
	s.db.Exec(t, `UPDATE documents SET deleted_at = now() - interval '31 days'`)
	request := asks.ask("201", id)
	approves.want("200", "POST", "/destruction-requests/"+request+"/approve", nil)
	s.due()
	s.destroyAll(nil)
	about = "action=destruction&document=" + url.QueryEscape(strings.ToLower(number))
	expect(t, "a destroyed document, by its number", blind.log(about),
		"system document.destroyed "+number+"; system document.destruction_begun "+number+"; Approves destruction.approved <nil>; Asks destruction.requested <nil>")
	expect(t, "with the permission to destroy", acme.auditor("Archivist", "documents.destroy").log(about),
		"system document.destroyed "+number+" +; system document.destruction_begun "+number+" +; Approves destruction.approved <nil> +; Asks destruction.requested <nil> +")
	expect(t, "the old titles of a destroyed document", keeper.log("action=document.changed"), "Ada document.changed "+number)
}

func TestLookingThroughTheAuditLog(t *testing.T) {
	s := start(t)
	acme := s.tenant("acme")
	ada, bob := acme.author("Ada"), acme.author("Bob")
	for i := range 7 {
		ada.document(fmt.Sprint("Paper ", i), nil, "confidential")
	}
	id, number := bob.document("Contract", nil, "confidential")
	flow := acme.admin.workflow(`[{"key": "a", "name": "Check", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, ada)
	bob.want("201", "POST", "/documents/"+id+"/workflows", obj{"workflow_id": flow})
	admin := acme.admin

	for query, want := range map[string]int{
		"action=document.registered": 8, "action=documents": 8, "action=workflow.started": 1,
		"action=documents&actor=" + ada.id.String(): 7,
		"actor=visitor":                                     0,
		"actor=system&action=documents":                     0,
		"outcome=denied":                                    0,
		"outcome=success&action=documents":                  8,
		"document=" + id:                                    3, // registered, and two entries of the workflow
		"document=" + url.QueryEscape(" "+number+" "):       3,
		"document=NOBODY/1":                                 0,
		"action=documents&from=2020-01-01T00:00:00Z":        8,
		"action=documents&before=2020-01-01T00:00:00Z":      0,
		"action=documents&from=2999-01-01T00:00:00%2B02:00": 0,
	} {
		if got := len(admin.want("200", "GET", "/audit-events?limit=200&"+query, nil)["events"].([]any)); got != want {
			t.Errorf("%s: %d entries, want %d", query, got, want)
		}
	}
	for _, query := range []string{"action=x", "action=document.x", "actor=Ada", "outcome=maybe", "from=yesterday", "before=1", "cursor=x", "cursor=eA", "limit=0", "document=" + strings.Repeat("x", 201), "document=%00"} {
		admin.want("400", "GET", "/audit-events?"+query, nil)
	}

	// Pages show every entry once, also if many were written at the same moment.
	s.db.Exec(t, `UPDATE audit_logs SET occurred_at = '2026-01-01T00:00:00.123456Z' WHERE action = 'document.registered'`)
	whole := strings.Split(admin.log("action=documents"), "; ")
	var parts []string
	cursor := ""
	for range 10 {
		out := admin.want("200", "GET", "/audit-events?action=documents&limit=3&cursor="+cursor, nil)
		if n := len(out["events"].([]any)); n > 0 {
			parts = append(parts, strings.Split(admin.log("action=documents&limit=3&cursor="+cursor), "; ")...)
		}
		next, _ := out["next_cursor"].(string)
		if cursor = next; next == "" {
			break
		}
	}
	if len(whole) != 8 || !slices.Equal(whole, parts) {
		t.Errorf("pages: %v, want %v", parts, whole)
	}
}

func TestExportOfTheAuditLog(t *testing.T) {
	s := start(t) // here an export has at most 5 entries
	acme, rival := s.tenant("acme"), s.tenant("rival")
	ada := acme.author(`=HYPERLINK("https://evil.example")`)
	id, number := ada.document(`+1, "quoted"`, nil, "internal")
	blind := acme.auditor("Blind")
	ada.want("204", "POST", "/documents/"+id+"/archive", nil)
	rival.admin.document("Theirs", nil, "internal")

	rows := blind.csv("document=" + id)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	at, err := time.Parse("2006-01-02 15:04:05.000000", rows[0][0])
	if err != nil || time.Since(at) > time.Hour || at.Location() != time.UTC {
		t.Error(rows[0][0], err)
	}
	expect(t, "without access", strings.Join(rows[0][1:10], "|"), `user|'=HYPERLINK("https://evil.example")|`+ada.id.String()+"|document.archived|success|document|"+number+"|"+id+"|not visible to the person who exported this")
	if rows = acme.admin.csv("document=" + id); !strings.Contains(rows[1][9], `"number"`) || rows[1][7] != number+`, +1, "quoted"` {
		t.Error("with access:", rows)
	}

	// Each export is in the log, but not in itself.
	out := acme.admin.want("200", "GET", "/audit-events?action=audit.exported", nil)["events"].([]any)
	if len(out) != 2 {
		t.Fatal(out)
	}
	if d := out[1].(obj)["details"].(obj); d["entries"] != 2.0 || d["filters"].(obj)["document"] != id {
		t.Error(d)
	}
	if rows := acme.admin.csv("action=audit.exported"); len(rows) != 2 {
		t.Error(rows)
	}
	for i := range 4 { // more than are read at once
		ada.document(fmt.Sprint("More ", i), nil, "internal")
	}
	var titles []string
	for _, r := range acme.admin.csv("action=document.registered") {
		titles = append(titles, r[7][len(number)+2:])
	}
	expect(t, "all rounds", strings.Join(titles, "; "), `More 3; More 2; More 1; More 0; +1, "quoted"`)
	if n := s.logged("audit.exported"); n != 4 {
		t.Error(n)
	}
	acme.admin.want("409 TOO_MANY_ENTRIES", "GET", "/audit-events/export", nil)
	acme.admin.want("400", "GET", "/audit-events/export?action=x", nil)
	if n := s.logged("audit.exported"); n != 4 {
		t.Error("an export that was refused is in the log", n)
	}

	for _, r := range rival.admin.csv("action=documents") {
		if r[7] != "RIVAL/GEN/"+year()+"/000001, Theirs" {
			t.Error(r)
		}
	}
}

// Other tenants find nothing with IDs or numbers from here.
func TestAuditLogOfOthersIsOutOfReach(t *testing.T) {
	s := start(t)
	acme, rival := s.tenant("acme"), s.tenant("rival")
	id, number := acme.admin.document("Ours", nil, "internal")
	for _, query := range []string{"document=" + id, "document=" + url.QueryEscape(number), "actor=" + acme.admin.id.String()} {
		if got := rival.admin.log(query); got != "" {
			t.Errorf("%s: %s", query, got)
		}
		if got := rival.admin.csv(query); len(got) != 0 {
			t.Errorf("%s: %s", query, got)
		}
	}
	// Even if an entry mentions something of another tenant, its name stays there.
	s.db.Exec(t, `INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, details)
		VALUES (gen_random_uuid(), $1, 'system', 'document.read', 'document', $2, 'success', '', jsonb_build_object('user_id', $3::text))`, rival.id.String(), id, acme.admin.id.String())
	out := rival.admin.want("200", "GET", "/audit-events?action=document.read", nil)
	if names := out["names"].(obj); len(names) != 0 || out["events"].([]any)[0].(obj)["details"] != nil {
		t.Error(out)
	}
}
