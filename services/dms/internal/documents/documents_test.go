package documents_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/auditlog"
	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/links"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud/opencloudtest"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
	"github.com/pradiptac/officeflow/services/dms/internal/tags"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
)

type obj = map[string]any

type system struct {
	t      *testing.T
	db     testdb.DB
	oc     *opencloudtest.Server
	solr   *solr
	shelf  *shelf
	keys   *secret.Keys
	realms string
	api    http.Handler
	routes []httpapi.Route
}

func start(t *testing.T) *system {
	t.Parallel() // every test has its own database
	keys, err := secret.New(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	kc := keycloaktest.New(t)
	s := &system{t: t, db: testdb.Migrated(t), oc: opencloudtest.New(t, "operator"), keys: keys, realms: kc.RealmsURL()}
	base, _ := url.Parse("https://dms.example")
	db, log := s.db.App(t, 8), slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelError}))
	users := identity.New(db, tenancy.NewDirectory(db, base), base, kc.RealmsURL(), keys, log)
	content := files.New(db, nil, files.NewPlatforms(kc.RealmsURL(), keys), 1<<20, log)
	s.solr = newSolr(t)
	index, err := search.Open(s.solr.address("dms_search"))
	if err != nil {
		t.Fatal(err)
	}
	s.shelf = &shelf{pictures: map[string]string{}}
	pictures := pages.New(db, s.shelf, slog.New(slog.DiscardHandler))
	s.routes = documents.New(db, content, pictures).Routes()
	more := slices.Concat(templates.New(db).Routes(), workflows.New(db).Routes(), tags.New(db).Routes(), folders.New(db).Routes(), notifications.New(db).Routes(), retention.New(db).Routes(), destruction.New(db).Routes(), auditlog.New(db, 5, 2).Routes(), search.New(db, index, keys, slog.New(slog.DiscardHandler)).Routes(), organization.New(db, base, kc.RealmsURL(), keys, log).Routes(), links.New(db, content, pictures, base, keys).Routes())
	s.api = httpapi.NewHandler(log, users.Guard, slices.Concat(users.Routes(), s.routes, more))
	return s
}

type tenant struct {
	*system
	id    uuid.UUID
	slug  string
	admin person
}

type person struct {
	*tenant
	id uuid.UUID
}

func (s *system) tenant(slug string) *tenant {
	t := &tenant{system: s, id: s.db.AddTenant(s.t, slug), slug: slug}
	s.db.Exec(s.t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, $2, $3)`, t.id.String(), s.oc.URL, "space$"+slug)
	s.db.Exec(s.t, `INSERT INTO roles (id, tenant_id, name, administrator) VALUES ($1, $1, 'Administrator', true)`, t.id.String())
	t.admin = t.person("admin")
	t.grant(t.id, t.admin, nil, "allow")
	return t
}

func (t *tenant) person(name string) person {
	p := person{t, uuid.NewV7()}
	id := p.id.String()
	t.db.Exec(t.t, `INSERT INTO users (id, tenant_id, email, display_name, status) VALUES ($1, $2, $3, $4, 'active')`, id, t.id.String(), name+"@"+t.slug+".example", name)
	t.db.Exec(t.t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($1, $2, $1, sha256($3::bytea), 'x', now() + interval '1 hour', now() + interval '1 hour')`, id, t.id.String(), []byte(id))
	return p
}

func (t *tenant) role(permissions ...string) uuid.UUID {
	id := uuid.NewV7()
	t.db.Exec(t.t, `INSERT INTO roles (id, tenant_id, name) VALUES ($1, $2, $1::uuid::text)`, id.String(), t.id.String())
	for _, p := range permissions {
		t.db.Exec(t.t, `INSERT INTO role_permissions (tenant_id, role_id, permission) VALUES ($1, $2, $3)`, t.id.String(), id.String(), p)
	}
	return id
}

func text(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func (t *tenant) grant(role uuid.UUID, p person, department *uuid.UUID, effect string) {
	t.db.Exec(t.t, `INSERT INTO role_grants (id, tenant_id, role_id, user_id, department_id, effect) VALUES (gen_random_uuid(), $1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
		t.id.String(), role.String(), p.id.String(), text(department), effect)
}

func (t *tenant) department(name, code string, parent *uuid.UUID) *uuid.UUID {
	id := uuid.NewV7()
	t.db.Exec(t.t, `INSERT INTO departments (id, tenant_id, parent_id, name, code) VALUES ($1, $2, $3, $4, nullif($5, ''))`, id.String(), t.id.String(), text(parent), name, code)
	return &id
}

func (t *tenant) group(members ...person) string {
	id := uuid.NewV7().String()
	t.db.Exec(t.t, `INSERT INTO groups (id, tenant_id, name) VALUES ($1, $2, $1::uuid::text)`, id, t.id.String())
	for _, p := range members {
		t.db.Exec(t.t, `INSERT INTO group_members (tenant_id, group_id, user_id) VALUES ($1, $2, $3)`, t.id.String(), id, p.id.String())
	}
	return id
}

func (t *tenant) join(p person, department *uuid.UUID, manager bool) {
	t.db.Exec(t.t, `INSERT INTO department_members (tenant_id, department_id, user_id, manager) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, t.id.String(), department.String(), p.id.String(), manager)
}

func (p person) send(method, path string, body any) *httptest.ResponseRecorder {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequestWithContext(p.t.Context(), method, "https://"+p.slug+".dms.example/api/v1"+path, bytes.NewReader(b))
	r.Header.Set("Cookie", "__Host-dms_session="+p.id.String())
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.api.ServeHTTP(w, r)
	return w
}

// want checks the status, or status and code like "409 CODE", and returns the body.
func (p person) want(expected, method, path string, body any) obj {
	p.t.Helper()
	w := p.send(method, path, body)
	var out obj
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	got := fmt.Sprint(w.Code)
	if e, ok := out["error"].(obj); ok && strings.Contains(expected, " ") {
		got += " " + e["code"].(string)
	}
	if got != expected {
		p.t.Errorf("%s %s %v: got %s %s, want %s", method, path, body, got, w.Body, expected)
	}
	return out
}

// upload adds an upload in a given state; a stored one has a file.
func (p person) upload(name, state string) string {
	id := uuid.NewV7().String()
	var file any
	if state == "stored" {
		file = id
		p.store(id, name)
	}
	p.db.Exec(p.t, `INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, file_id) VALUES ($1, $2, $3, $1::uuid::text, $4, $5, $6, $7)`,
		id, p.tenant.id.String(), p.id.String(), name, len(name), state, file)
	return id
}

// The content of every file is its name.
func (p person) store(id, content string) {
	sum := sha256.Sum256([]byte(content))
	p.oc.Files["space$"+p.slug+"!"+id] = content
	p.db.Exec(p.t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1, $2, $2, $3, $4, $5, 'application/pdf')`,
		id, p.tenant.id.String(), "space$"+p.slug+"!"+id, len(content), sum[:])
}

func registered(out obj) (id, number string) {
	d, _ := out["document"].(obj)
	id, _ = d["id"].(string)
	number, _ = d["number"].(string)
	return id, number
}

// document registers one through the API.
func (p person) document(title string, department *uuid.UUID, classification string) (id, number string) {
	p.t.Helper()
	return registered(p.want("201", "POST", "/documents", obj{"upload_id": p.upload(title+".pdf", "stored"), "title": title, "department_id": department, "classification": classification}))
}

func (p person) titles(query string) string {
	p.t.Helper()
	var titles []string
	for _, d := range p.want("200", "GET", "/documents"+query, nil)["documents"].([]any) {
		titles = append(titles, d.(obj)["title"].(string))
	}
	return strings.Join(titles, ", ")
}

func year() string { return fmt.Sprint(time.Now().UTC().Year()) }

func TestRegister(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	author, other := a.person("author"), a.person("other")
	a.grant(a.role("documents.create"), author, nil, "allow")

	upload := author.upload("Vertrag „ä“ 7.pdf", "stored")
	out := author.want("201", "POST", "/documents", obj{"upload_id": upload})
	id, number := registered(out)
	if number != "ACME/GEN/"+year()+"/000001" {
		t.Errorf("number: %s", number)
	}
	if again, _ := registered(author.want("200", "POST", "/documents", obj{"upload_id": upload, "title": "other"})); again != id {
		t.Error("the same upload became two documents")
	}
	d := author.want("200", "GET", "/documents/"+id, nil)
	if d["title"] != "Vertrag „ä“ 7" || d["classification"] != "internal" || d["department"] != nil || d["owner"].(obj)["name"] != "author" ||
		d["can_edit"] != true || d["can_manage"] != true || d["deleted_at"] != nil || d["version"].(obj)["number"] != 1.0 || d["version"].(obj)["name"] != "Vertrag „ä“ 7.pdf" {
		t.Errorf("%v", d)
	}

	second := author.upload("v2.pdf", "stored")
	if v := author.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": second, "comment": "Two\nlines"})["document"].(obj); v["version"] != 2.0 || v["number"] != number {
		t.Errorf("second version: %v", v)
	}
	author.want("200", "POST", "/documents", obj{"upload_id": second}) // is a version already
	versions := author.want("200", "GET", "/documents/"+id+"/versions", nil)["versions"].([]any)
	if len(versions) != 2 || versions[0].(obj)["comment"] != "Two\nlines" || versions[1].(obj)["name"] != "Vertrag „ä“ 7.pdf" {
		t.Errorf("versions: %v", versions)
	}
	for path, want := range map[string]string{"/content": "v2.pdf", "/versions/2/content": "v2.pdf", "/versions/1/content": "Vertrag „ä“ 7.pdf"} {
		if w := author.send("GET", "/documents/"+id+path, nil); w.Code != 200 || w.Body.String() != want || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
	}
	for _, number := range []string{"0", "3", "-1", "x", "99999999999999999999"} {
		author.want("404", "GET", "/documents/"+id+"/versions/"+number+"/content", nil)
	}

	for _, wrong := range []obj{
		{"upload_id": uuid.NewV4()}, {"upload_id": upload, "tenant_id": a.id},
		{"title": strings.Repeat("x", 501)}, {"title": "a\nb"}, {"title": " "}, {"description": strings.Repeat("x", 5001)}, {"description": "\u0000"},
		{"classification": "secret"}, {"department_id": uuid.NewV4()}, {"owner_id": uuid.NewV4()},
	} {
		want := "400"
		if wrong["upload_id"] == nil {
			wrong["upload_id"] = author.upload("a.pdf", "stored")
		} else if wrong["tenant_id"] == nil {
			want = "404"
		}
		author.want(want, "POST", "/documents", wrong)
	}
	author.want("404", "POST", "/documents", obj{"upload_id": other.upload("theirs.pdf", "stored")})
	other.want("403", "POST", "/documents", obj{"upload_id": other.upload("theirs.pdf", "stored")})
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, other.id.String())
	author.want("400", "POST", "/documents", obj{"upload_id": author.upload("a.pdf", "stored"), "owner_id": other.id})
	for _, state := range []string{"infected", "failed", "expired"} {
		author.want("409 UPLOAD_NOT_USABLE", "POST", "/documents", obj{"upload_id": author.upload("a.pdf", state)})
	}
	for action, want := range map[string]int{"document.registered": 1, "document.version_added": 1, "document.downloaded": 3} {
		if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = $1 AND actor_user_id = $2 AND resource_id = $3`, action, author.id.String(), id); n != want {
			t.Errorf("%s: %d audit entries", action, n)
		}
	}
	if n := s.db.Count(t, `SELECT count(*) FROM documents`); n != 1 {
		t.Errorf("%d documents", n)
	}
}

// stored does what the worker does when a file is ready, with its database role.
func (p person) stored(upload, name string) error {
	p.store(upload, name)
	id := uuid.MustParse(upload)
	return p.db.As(p.t, "dms_worker", 1).InTenant(p.t.Context(), p.tenant.id, func(tx pgx.Tx) error {
		if _, err := tx.Exec(p.t.Context(), `UPDATE uploads SET state = 'stored', file_id = id WHERE tenant_id = $1 AND id = $2`, p.tenant.id, id); err != nil {
			return err
		}
		return documents.Stored(p.t.Context(), tx, p.tenant.id, id, id)
	})
}

func TestTheWorkerFinishesTheRequest(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "FIN", nil)
	closed := a.department("Closed soon", "", nil)
	upload := a.admin.upload("a.pdf", "waiting")
	if out := a.admin.want("202", "POST", "/documents", obj{"upload_id": upload, "title": "First idea"}); out["document"] != nil {
		t.Errorf("%v", out)
	}
	a.admin.want("202", "POST", "/documents", obj{"upload_id": upload, "title": "Better", "department_id": finance, "classification": "confidential", "description": "d"})
	if err := a.admin.stored(upload, "a.pdf"); err != nil {
		t.Fatal(err)
	}
	id, number := registered(a.admin.want("200", "POST", "/documents", obj{"upload_id": upload}))
	if number != "ACME/FIN/"+year()+"/000001" {
		t.Errorf("number: %s", number)
	}
	if d := a.admin.want("200", "GET", "/documents/"+id, nil); d["title"] != "Better" || d["classification"] != "confidential" || d["description"] != "d" || d["owner"].(obj)["id"] != a.admin.id.String() {
		t.Errorf("%v", d)
	}

	version := a.admin.upload("b.pdf", "waiting")
	a.admin.want("202", "POST", "/documents/"+id+"/versions", obj{"upload_id": version, "comment": "c"})
	if err := a.admin.stored(version, "b.pdf"); err != nil {
		t.Fatal(err)
	}
	if d := a.admin.want("200", "GET", "/documents/"+id, nil); d["version"].(obj)["number"] != 2.0 || d["version"].(obj)["comment"] != "c" {
		t.Errorf("%v", d)
	}

	// The department is deleted before the file is ready: then only the owner gets the document.
	late := a.admin.upload("c.pdf", "waiting")
	a.admin.want("202", "POST", "/documents", obj{"upload_id": late, "department_id": closed})
	a.admin.want("204", "DELETE", "/departments/"+closed.String(), nil)
	if err := a.admin.stored(late, "c.pdf"); err != nil {
		t.Fatal(err)
	}
	id, _ = registered(a.admin.want("200", "POST", "/documents", obj{"upload_id": late}))
	if d := a.admin.want("200", "GET", "/documents/"+id, nil); d["department"] != nil {
		t.Errorf("%v", d)
	}
	// Without a request the file waits for one.
	if err := a.admin.stored(a.admin.upload("d.pdf", "waiting"), "d.pdf"); err != nil {
		t.Fatal(err)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM document_requests`); n != 0 {
		t.Errorf("%d requests are left", n)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action LIKE 'document.%ed' AND actor_user_id = $1`, a.admin.id.String()); n != 3 {
		t.Errorf("%d audit entries", n)
	}
}

func TestNumbersWithManyDocumentsAtOnce(t *testing.T) {
	s := start(t)
	const each = 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	numbers := map[string][]string{}
	for _, slug := range []string{"one", "two"} {
		a := s.tenant(slug)
		a.db.Exec(t, `INSERT INTO document_settings (tenant_id, company_code, number_format, time_zone, financial_year_start) VALUES ($1, 'SAME', '{company}-{sequence}', 'UTC', 1)`, a.id.String())
		for i := range each {
			upload := a.admin.upload(fmt.Sprintf("%d.pdf", i), "stored")
			for range 2 { // the browser asks twice
				wg.Go(func() {
					w := a.admin.send("POST", "/documents", obj{"upload_id": upload})
					var out obj
					_ = json.Unmarshal(w.Body.Bytes(), &out)
					_, number := registered(out)
					if w.Code == 201 {
						mu.Lock()
						numbers[slug] = append(numbers[slug], number)
						mu.Unlock()
					} else if w.Code != 200 {
						t.Errorf("%d %s", w.Code, w.Body)
					}
				})
			}
		}
	}
	wg.Wait()
	for slug, got := range numbers {
		slices.Sort(got)
		for i := range each {
			if len(got) != each || got[i] != fmt.Sprintf("SAME-%06d", i+1) {
				t.Fatalf("%s: %v", slug, got)
			}
		}
	}
}

func TestNumberFormat(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	clerk := a.person("clerk")
	a.grant(a.role("documents.manage", "documents.create"), clerk, nil, "allow")
	clerk.want("403", "GET", "/document-settings", nil)
	good := obj{"company_code": "AB-1", "number_format": "{company}/{department}/{financial_year}/{sequence}", "time_zone": "Asia/Kolkata", "financial_year_start": 4, "text_languages": []string{"eng"}}
	clerk.want("403", "PUT", "/document-settings", good)
	if got := a.admin.want("200", "GET", "/document-settings", nil); got["company_code"] != "ACME" || got["example"] != "ACME/GEN/"+year()+"/000001" {
		t.Errorf("defaults: %v", got)
	}
	for key, values := range map[string][]any{
		"company_code": {"", "ab", "A/B", strings.Repeat("A", 21)},
		"number_format": {"", "{year}", "{sequence}{year}", "A{sequence}", "{sequence}1", "{sequence}/{sequence}", "{number}/{sequence}", "ä/{sequence}", "#/{sequence}", "{/{sequence}", "A B/{sequence}",
			strings.Repeat("A", 90) + "/{sequence}"},
		"time_zone": {"", "Mars/Olympus"}, "financial_year_start": {0, 13},
	} {
		for _, v := range values {
			wrong := obj{key: v}
			for k, v := range good {
				if k != key {
					wrong[k] = v
				}
			}
			a.admin.want("400", "PUT", "/document-settings", wrong)
		}
	}

	india, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(india)
	first := now.Year()
	if now.Month() < time.April {
		first--
	}
	financial := fmt.Sprintf("%d-%02d", first, (first+1)%100)
	if got := a.admin.want("200", "PUT", "/document-settings", good); got["example"] != "AB-1/GEN/"+financial+"/000001" {
		t.Errorf("example: %v", got)
	}
	finance := a.department("Finance", "FIN", nil)
	invoices := a.department("Invoices", "INV", finance)
	paid := a.department("Paid", "", invoices)
	other := a.department("Other", "", nil)
	for _, test := range []struct {
		department *uuid.UUID
		want       string
	}{{finance, "FIN/%s/000001"}, {invoices, "INV/%s/000001"}, {paid, "INV/%s/000002"}, {finance, "FIN/%s/000002"}, {other, "GEN/%s/000001"}, {nil, "GEN/%s/000002"}} {
		if _, number := a.admin.document("x", test.department, "internal"); number != "AB-1/"+fmt.Sprintf(test.want, financial) {
			t.Errorf("got %s, want %s", number, test.want)
		}
	}

	// Existing numbers stay, and a new format never makes one of them again.
	for _, format := range []string{"{sequence}-000001", "000001-{sequence}"} {
		good["number_format"] = format
		a.admin.want("200", "PUT", "/document-settings", good)
		a.admin.document("x", nil, "internal")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM documents WHERE number IN ('000001-000001', '000001-000002') OR number LIKE 'AB-1/%'`); n != 8 {
		t.Errorf("%d documents have the expected number", n)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document_settings.changed'`); n != 3 {
		t.Errorf("%d audit entries", n)
	}
}

// Who may do what with an internal and a confidential document of a department.
func TestWhoMayDoWhat(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	company := a.department("Company", "", nil)
	sales := a.department("Sales", "", company)
	below := a.department("Sales North", "", sales)
	beside := a.department("Beside", "", company)
	above := a.department("Empty", "", nil)

	tag, kind := a.admin.tag("a tag", nil), a.admin.template("A kind", "", `{"key": "a", "label": "A", "type": "text"}`)

	people := map[string]person{"owner": a.person("owner"), "admin": a.admin, "stranger": s.tenant("other").admin}
	add := func(name string, f func(person)) { p := a.person(name); f(p); people[name] = p }
	add("nobody", func(person) {})
	add("member", func(p person) { a.join(p, sales, false) })
	add("member above", func(p person) { a.join(p, company, false) })
	add("member below", func(p person) { a.join(p, below, false) })
	add("manager", func(p person) { a.join(p, sales, true) })
	add("manager above", func(p person) { a.join(p, company, true) })
	add("manager beside", func(p person) { a.join(p, beside, true) })
	add("viewer", func(p person) { a.grant(a.role("documents.view"), p, company, "allow") })
	add("viewer beside", func(p person) { a.grant(a.role("documents.view"), p, beside, "allow") })
	add("editor", func(p person) { a.grant(a.role("documents.view", "documents.edit"), p, sales, "allow") })
	add("editor who is a member", func(p person) { a.join(p, sales, false); a.grant(a.role("documents.edit"), p, sales, "allow") })
	add("editor without view", func(p person) { a.grant(a.role("documents.edit", "documents.manage"), p, nil, "allow") })
	add("keeper", func(p person) { a.grant(a.role("documents.view", "documents.manage"), p, nil, "allow") })
	add("denied member", func(p person) { a.join(p, sales, false); a.grant(a.role("documents.view"), p, company, "deny") })
	add("denied manager", func(p person) { a.join(p, sales, true); a.grant(a.role("documents.manage"), p, nil, "deny") })
	add("expired viewer", func(p person) {
		a.grant(a.role("documents.view"), p, nil, "allow")
		s.db.Exec(t, `UPDATE role_grants SET expires_at = now() WHERE user_id = $1`, p.id.String())
	})

	// People with a share, and with what.
	shares := map[string]obj{}
	share := func(name string, canEdit bool, f func(person) (string, any)) {
		add(name, func(p person) {
			kind, id := f(p)
			shares[name] = obj{kind: id, "can_edit": canEdit}
		})
	}
	alone := func(p person) (string, any) { return "user_id", p.id }
	share("shared", false, alone)
	share("shared to edit", true, alone)
	share("shared, expired", true, alone)
	share("shared, but denied", true, func(p person) (string, any) { a.grant(a.role("documents.view"), p, company, "deny"); return alone(p) })
	share("shared, but may not edit", true, func(p person) (string, any) { a.grant(a.role("documents.edit"), p, nil, "deny"); return alone(p) })
	share("shared editor", false, func(p person) (string, any) { a.grant(a.role("documents.edit"), p, sales, "allow"); return alone(p) })
	share("group", false, func(p person) (string, any) { return "group_id", a.group(p, a.admin) })
	share("group to edit", true, func(p person) (string, any) { return "group_id", a.group(a.admin, p) })
	share("other group", true, func(person) (string, any) { return "group_id", a.group(a.admin) })
	share("department", false, func(p person) (string, any) { a.join(p, beside, false); return "department_id", beside })
	share("department to edit", true, func(p person) (string, any) { a.join(p, beside, false); return "department_id", beside })
	share("department above", true, func(p person) (string, any) { a.join(p, below, false); return "department_id", company })

	none, view, edit, manage := []string{"404", "404", "404"}, []string{"200", "403", "403"}, []string{"200", "204", "403"}, []string{"200", "403", "204"}
	all := []string{"200", "204", "204"}
	for _, test := range []struct {
		who                    string
		internal, confidential []string // to see, to edit, to manage
	}{
		{"owner", all, all}, {"admin", all, all}, {"stranger", none, none}, {"nobody", none, none},
		{"member", view, none}, {"member above", none, none}, {"member below", none, none},
		{"manager", all, all}, {"manager above", all, all}, {"manager beside", none, none},
		{"viewer", view, view}, {"viewer beside", none, none}, {"editor", edit, edit},
		{"editor who is a member", edit, none}, {"editor without view", none, none}, {"keeper", manage, manage},
		{"denied member", none, none}, {"denied manager", edit, edit}, {"expired viewer", none, none},
		{"shared", view, view}, {"shared to edit", edit, edit}, {"shared, expired", none, none},
		{"shared, but denied", none, none}, {"shared, but may not edit", view, view}, {"shared editor", edit, edit},
		{"group", view, view}, {"group to edit", edit, edit}, {"other group", none, none},
		{"department", view, view}, {"department to edit", edit, edit}, {"department above", none, none},
	} {
		p, ok := people[test.who]
		if !ok {
			t.Fatal(test.who)
		}
		delete(people, test.who)
		for classification, want := range map[string][]string{"internal": test.internal, "confidential": test.confidential} {
			t.Run(test.who+"/"+classification, func(t *testing.T) {
				title := test.who + " " + classification
				id, _ := a.admin.document(title, sales, classification)
				if test.who == "owner" {
					s.db.Exec(t, `UPDATE documents SET owner_id = $2 WHERE id = $1`, id, p.id.String())
				}
				if body, ok := shares[test.who]; ok {
					a.admin.want("204", "POST", "/documents/"+id+"/shares", body)
					if strings.HasSuffix(test.who, "expired") {
						s.db.Exec(t, `UPDATE document_shares SET expires_at = now() WHERE document_id = $1`, id)
					}
				}
				see, change, control := want[0], want[1], want[2]
				if found := p.titles("?q=" + url.QueryEscape(title)); (found == title) != (see == "200") {
					t.Errorf("list: %q", found)
				}
				for _, path := range []string{"", "/content", "/versions", "/versions/1/content", "/versions/1/preview"} {
					p.want(see, "GET", "/documents/"+id+path, nil)
				}
				if see == "200" {
					if d := p.want("200", "GET", "/documents/"+id, nil); d["can_edit"] != (change == "204") || d["can_manage"] != (control == "204") {
						t.Errorf("flags: %v %v", d["can_edit"], d["can_manage"])
					}
				}
				revision := s.db.Count(t, `SELECT revision FROM documents WHERE id = $1`, id)
				patch := func(want, key string, value any) {
					t.Helper()
					p.want(want, "PATCH", "/documents/"+id, obj{"revision": revision, key: value})
					if want == "204" {
						revision++
					}
				}
				patch(change, "title", "new "+title)
				patch(change, "description", "new")
				patch(change, "tags", []any{tag})
				patch(change, "template_id", kind)
				if change == "204" {
					patch(change, "fields", obj{"a": "x"})
				}
				addition := change
				if change == "204" {
					addition = "201"
				}
				p.want(addition, "POST", "/documents/"+id+"/versions", obj{"upload_id": p.upload("v2.pdf", "stored")})
				list := control
				if control == "204" {
					list = "200"
				}
				p.want(list, "GET", "/documents/"+id+"/shares", nil)
				p.want(control, "POST", "/documents/"+id+"/shares", obj{"department_id": above})
				given := uuid.NewV7().String()
				for _, sh := range a.admin.want("200", "GET", "/documents/"+id+"/shares", nil)["shares"].([]any) {
					if sh.(obj)["with"].(obj)["id"] == above.String() {
						given = sh.(obj)["id"].(string)
					}
				}
				p.want(control, "DELETE", "/documents/"+id+"/shares/"+given, nil)
				patch(control, "department_id", nil)
				if test.who == "admin" || test.who == "keeper" || test.who == "owner" {
					s.db.Exec(t, `UPDATE documents SET department_id = $2 WHERE id = $1`, id, sales.String())
				} else if control == "204" { // managers of a department lose it by taking it out
					p.want("404", "GET", "/documents/"+id, nil)
					s.db.Exec(t, `UPDATE documents SET department_id = $2 WHERE id = $1`, id, sales.String())
				}
				other := "confidential"
				if classification == other {
					other = "internal"
				}
				patch(control, "classification", other)
				s.db.Exec(t, `UPDATE documents SET classification = $2 WHERE id = $1`, id, classification)
				p.want(control, "DELETE", "/documents/"+id, nil)
				restore := control
				if control != "204" { // nobody else may even see that it is in the trash
					s.db.Exec(t, `UPDATE documents SET deleted_at = now(), deleted_by = owner_id WHERE id = $1`, id)
					restore = "404"
					p.want("404", "GET", "/documents/"+id, nil)
					if found := p.titles("?trash=true"); found != "" {
						t.Errorf("trash: %s", found)
					}
				} else if found := p.titles("?trash=true"); !strings.Contains(found, title) {
					t.Errorf("trash: %s", found)
				}
				p.want(restore, "POST", "/documents/"+id+"/restore", nil)
			})
		}
	}
}

// Random organizations: the answers must agree with a simple and slow reading of the rules.
func TestAccessAgreesWithTheRules(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // repeatable on purpose
	departments := []*uuid.UUID{nil}
	parent := map[uuid.UUID]*uuid.UUID{}
	for i := range 7 {
		p := departments[rnd.IntN(len(departments))]
		d := a.department(fmt.Sprint("d", i), "", p)
		departments, parent[*d] = append(departments, d), p
	}
	permissions := []string{"documents.view", "documents.edit", "documents.manage"}
	roles := map[string]uuid.UUID{}
	for _, p := range permissions {
		roles[p] = a.role(p)
	}
	type grant struct {
		permission string
		department *uuid.UUID
		deny       bool
	}
	type membership struct{ member, manager bool }
	var people []person
	grants, members := map[uuid.UUID][]grant{}, map[uuid.UUID]map[uuid.UUID]membership{}
	for i := range 14 {
		p := a.person(fmt.Sprint("p", i))
		people, members[p.id] = append(people, p), map[uuid.UUID]membership{}
		for range rnd.IntN(4) {
			g := grant{permissions[rnd.IntN(3)], departments[rnd.IntN(len(departments))], rnd.IntN(4) == 0}
			effect := "allow"
			if g.deny {
				effect = "deny"
			}
			a.grant(roles[g.permission], p, g.department, effect)
			grants[p.id] = append(grants[p.id], g)
		}
		for range rnd.IntN(3) {
			d := departments[1+rnd.IntN(len(departments)-1)]
			if !members[p.id][*d].member {
				members[p.id][*d] = membership{true, rnd.IntN(2) == 0}
				a.join(p, d, members[p.id][*d].manager)
			}
		}
	}
	type share struct {
		reaches                          map[uuid.UUID]bool
		canEdit, canComment, canDownload bool
	}
	type document struct {
		tasks        map[uuid.UUID]bool // those that give access
		shares       []share
		id           string
		department   *uuid.UUID
		owner        uuid.UUID
		confidential bool
	}
	workflow := a.admin.workflow(`[{"key": "a", "name": "A", "type": "wait", "days": 1}]`, nil)
	var docs []document
	for i := range 40 {
		d := document{department: departments[rnd.IntN(len(departments))], owner: people[rnd.IntN(len(people))].id, confidential: rnd.IntN(2) == 0}
		class := "internal"
		if d.confidential {
			class = "confidential"
		}
		d.id, _ = a.admin.document(fmt.Sprint("doc ", i), d.department, class)
		s.db.Exec(t, `UPDATE documents SET owner_id = $2 WHERE id = $1`, d.id, d.owner.String())
		for range max(0, rnd.IntN(4)-2) {
			sh := share{map[uuid.UUID]bool{}, rnd.IntN(3) == 0, rnd.IntN(2) == 0, rnd.IntN(2) == 0}
			sh.canComment, sh.canDownload = sh.canComment || sh.canEdit, sh.canDownload || sh.canEdit
			body := obj{"can_edit": sh.canEdit, "can_comment": sh.canComment, "can_download": sh.canDownload}
			switch some := people[rnd.IntN(len(people))]; rnd.IntN(3) {
			case 0:
				if some.id == d.owner {
					continue
				}
				sh.reaches[some.id], body["user_id"] = true, some.id
			case 1:
				more := people[rnd.IntN(len(people)-1)]
				if more.id == some.id {
					continue
				}
				sh.reaches[some.id], sh.reaches[more.id], body["group_id"] = true, true, a.group(some, more)
			default:
				if len(d.shares) > 0 {
					continue
				}
				with := departments[1+rnd.IntN(len(departments)-1)]
				for _, p := range people {
					sh.reaches[p.id] = members[p.id][*with].member
				}
				body["department_id"] = with
			}
			a.admin.want("204", "POST", "/documents/"+d.id+"/shares", body)
			d.shares = append(d.shares, sh)
		}
		if d.tasks = map[uuid.UUID]bool{}; rnd.IntN(2) == 0 {
			state, ended := []string{"running", "returned", "approved"}[rnd.IntN(3)], any(nil)
			if state == "approved" {
				ended = time.Now()
			}
			instance := uuid.NewV7().String()
			s.db.Exec(t, `INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, state, started_by, ended_at)
				VALUES ($1, $2, $3, $4, 1, 1, $5, $6, $7)`, instance, a.id.String(), d.id, workflow, state, a.admin.id.String(), ended)
			for _, i := range rnd.Perm(len(people))[:3] {
				task := []string{"waiting", "open", "approved", "closed"}[rnd.IntN(4)]
				s.db.Exec(t, `INSERT INTO workflow_tasks (id, tenant_id, instance_id, kind, user_id, for_user_id, position, state, ended_at)
					VALUES (gen_random_uuid(), $1, $2, 'correct', $3, $3, 0, $4::text, CASE WHEN $4 IN ('waiting', 'open') THEN NULL ELSE now() END)`, a.id.String(), instance, people[i].id.String(), task)
				d.tasks[people[i].id] = ended == nil && (task == "open" || task == "approved")
			}
		}
		docs = append(docs, d)
	}
	const comment, download = "comment", "download" // these come with seeing it, but not with every share
	var rule func(p person, d document, permission string) bool
	rule = func(p person, d document, permission string) bool {
		if permission == comment || permission == download {
			var kept []share
			for _, sh := range d.shares {
				if permission == comment && sh.canComment || permission == download && sh.canDownload {
					kept = append(kept, sh)
				}
			}
			other := d
			other.shares = kept
			return rule(p, other, "documents.view") || rule(p, d, "documents.view") && (rule(p, d, "documents.edit") || rule(p, d, "documents.manage"))
		}
		allowed := d.owner == p.id || permission == "documents.view" && d.tasks[p.id]
		if d.department != nil && permission == "documents.view" && !d.confidential && members[p.id][*d.department].member {
			allowed = true
		}
		for _, sh := range d.shares {
			if sh.reaches[p.id] && (permission == "documents.view" || permission == "documents.edit" && sh.canEdit) {
				allowed = true
			}
		}
		place := d.department
		for {
			for _, g := range grants[p.id] {
				if g.permission == permission && (place == nil && g.department == nil || place != nil && g.department != nil && *place == *g.department) {
					if g.deny {
						return false
					}
					allowed = true
				}
			}
			if place == nil {
				return allowed
			}
			allowed = allowed || members[p.id][*place].manager
			place = parent[*place]
		}
	}
	s.index()
	seen := 0
	for _, p := range people {
		// The search finds the same, and the index alone proposes nothing else.
		s.solr.proposed()
		found := p.found("?limit=200")
		if proposed := s.solr.proposed(); !slices.Equal(found, proposed) {
			t.Errorf("found %d, but the index proposed %d", len(found), len(proposed))
		}
		listed := map[string]obj{}
		for _, d := range p.want("200", "GET", "/documents?limit=200", nil)["documents"].([]any) {
			listed[d.(obj)["id"].(string)] = d.(obj)
		}
		for _, d := range docs {
			got, ok := listed[d.id]
			if slices.Contains(found, d.id) != ok {
				t.Errorf("listed: %v, but not found or the other way round", ok)
			}
			if want := rule(p, d, "documents.view"); ok != want {
				t.Errorf("sees: %v, want %v", ok, want)
			}
			if ok {
				seen++
				if got["can_edit"] != rule(p, d, "documents.edit") || got["can_manage"] != rule(p, d, "documents.manage") ||
					got["can_comment"] != rule(p, d, comment) || got["can_download"] != rule(p, d, download) {
					t.Errorf("flags: %v", got)
				}
			}
		}
	}
	// The other way round: everybody who may do something in a place.
	db := s.db.App(t, 1)
	for _, permission := range permissions {
		for _, place := range departments {
			if err := db.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
				who, err := access.Who(t.Context(), tx, a.id, permission, place)
				for _, p := range people {
					can, err := access.Can(t.Context(), tx, a.id, p.id, permission, place)
					if err != nil || can != slices.Contains(who, p.id) {
						t.Errorf("%s in %v: %v, %v", permission, place, can, err)
					}
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// All permissions for the whole tenant at once, as the website asks.
	for _, p := range people {
		if err := db.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
			var want []string
			for _, permission := range access.Permissions {
				can, err := access.Can(t.Context(), tx, a.id, p.id, permission, nil)
				if err != nil {
					return err
				}
				if can {
					want = append(want, permission)
				}
			}
			got, err := access.Everything(t.Context(), tx, a.id, p.id)
			if !slices.Equal(got, want) {
				t.Errorf("may do %v, not %v", got, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if seen < 50 || seen > 500 {
		t.Errorf("the example says little: %d of 560 are visible", seen)
	}
}

func TestChanges(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	from, to, closed := a.department("From", "", nil), a.department("To", "", nil), a.department("Closed", "", nil)
	owner, next := a.person("owner"), a.person("next")
	a.grant(a.role("documents.create"), owner, from, "allow")
	a.grant(a.role("documents.create"), owner, to, "allow")
	owner.want("403", "POST", "/documents", obj{"upload_id": owner.upload("a.pdf", "stored"), "department_id": closed})
	id, number := owner.document("Title", from, "internal")

	owner.want("204", "PATCH", "/documents/"+id, obj{"revision": 1, "title": " New ", "description": "a\r\nb"})
	owner.want("409 CHANGED_MEANWHILE", "PATCH", "/documents/"+id, obj{"revision": 1, "title": "Lost"})
	owner.want("204", "PATCH", "/documents/"+id, obj{"revision": 1, "title": "New"}) // nothing changes
	owner.want("403", "PATCH", "/documents/"+id, obj{"revision": 2, "department_id": closed})
	for _, wrong := range []obj{{"title": ""}, {"classification": "x"}, {"department_id": uuid.NewV4()}, {"owner_id": uuid.NewV4()}, {"number": "1"}} {
		wrong["revision"] = 2
		owner.want("400", "PATCH", "/documents/"+id, wrong)
	}
	owner.want("204", "PATCH", "/documents/"+id, obj{"revision": 2, "department_id": to})
	d := owner.want("200", "GET", "/documents/"+id, nil)
	if d["title"] != "New" || d["description"] != "a\nb" || d["number"] != number || d["revision"] != 3.0 || d["department"].(obj)["name"] != "To" {
		t.Errorf("%v", d)
	}
	owner.want("204", "PATCH", "/documents/"+id, obj{"revision": 3, "owner_id": next.id})
	owner.want("404", "GET", "/documents/"+id, nil) // handed over
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.changed' AND (details->'owner_id'->>'to' = $1 OR details->'title'->>'from' = 'Title')`, next.id.String()); n != 2 {
		t.Errorf("%d audit entries", n)
	}

	next.want("204", "DELETE", "/documents/"+id, nil)
	next.want("204", "DELETE", "/documents/"+id, nil)
	next.want("409 DOCUMENT_IN_TRASH", "GET", "/documents/"+id+"/content", nil)
	next.want("409 DOCUMENT_IN_TRASH", "PATCH", "/documents/"+id, obj{"revision": 5, "title": "x"})
	next.want("409 DOCUMENT_IN_TRASH", "POST", "/documents/"+id+"/versions", obj{"upload_id": next.upload("a", "stored")})
	if next.titles("") != "" || next.titles("?trash=true") != "New" {
		t.Error("the trash and the list are mixed up")
	}
	a.admin.want("409 DEPARTMENT_IN_USE", "DELETE", "/departments/"+to.String(), nil)
	next.want("204", "POST", "/documents/"+id+"/restore", nil)
	next.want("204", "POST", "/documents/"+id+"/restore", nil)
	next.want("200", "GET", "/documents/"+id+"/content", nil)
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('document.trashed', 'document.restored')`); n != 2 {
		t.Errorf("%d audit entries", n)
	}
}

func TestVersionsAtTheSameTime(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("x", nil, "internal")
	var wg sync.WaitGroup
	for i := range 12 {
		upload := a.admin.upload(fmt.Sprint(i), "stored")
		wg.Go(func() { a.admin.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": upload}) })
	}
	wg.Wait()
	if n := s.db.Count(t, `SELECT count(*) FROM documents WHERE current_version = 13`); n != 1 || len(a.admin.want("200", "GET", "/documents/"+id+"/versions", nil)["versions"].([]any)) != 13 {
		t.Error("versions got lost")
	}
}

func TestPreview(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Plan", nil, "internal")
	path := "/documents/" + id + "/versions/1/preview"
	for stored, want := range map[string][2]string{ // what the page learns and what the browser is told
		"application/pdf": {"pdf", "application/pdf"}, "image/png": {"image", "image/png"}, "image/jpeg": {"image", "image/jpeg"},
		"text/plain; charset=utf-8": {"text", "text/plain; charset=utf-8"}, "text/csv": {"text", "text/plain"}, "text/plain; charset=x\ny": {"text", "text/plain"},
		"text/html; charset=utf-8": {}, "image/svg+xml": {}, "text/xml": {}, "application/zip": {}, "": {}, "application/pdfx": {}, "text/javascript": {},
	} {
		s.db.Exec(t, `UPDATE files SET media_type = $1`, stored)
		for _, v := range []any{a.admin.want("200", "GET", "/documents/"+id, nil)["version"], a.admin.want("200", "GET", "/documents/"+id+"/versions", nil)["versions"].([]any)[0]} {
			if got := v.(obj)["preview"]; got != want[0] {
				t.Errorf("%s: %v", stored, got)
			}
		}
		if want[0] == "" {
			a.admin.want("415 NO_PREVIEW", "GET", path, nil)
			continue
		}
		r := httptest.NewRequestWithContext(t.Context(), "GET", "https://acme.dms.example/api/v1"+path, nil)
		r.Header.Set("Cookie", "__Host-dms_session="+a.admin.id.String())
		r.Header.Set("Range", "bytes=1-2")
		w := httptest.NewRecorder()
		s.api.ServeHTTP(w, r)
		h := w.Header()
		policy := "default-src 'none'; frame-ancestors 'self'"
		if want[0] != "pdf" {
			policy += "; sandbox"
		}
		if w.Code != 200 || w.Body.String() != "Plan.pdf" || h.Get("Content-Type") != want[1] || h.Get("Content-Disposition") != "inline; filename=Plan.pdf" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != policy || h.Get("Accept-Ranges") != "none" {
			t.Errorf("%s: %d %q %v", stored, w.Code, w.Body, h)
		}
	}
	a.admin.want("404", "GET", "/documents/"+id+"/versions/2/preview", nil)
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.previewed' AND resource_id = $1`, id); n != 6 {
		t.Errorf("%d audit entries", n)
	}
	a.admin.want("204", "DELETE", "/documents/"+id, nil)
	a.admin.want("409 DOCUMENT_IN_TRASH", "GET", path, nil)
}

func TestLists(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	sales := a.department("Sales", "", nil)
	member := a.person("member")
	a.join(member, sales, false)
	a.grant(a.role("documents.create"), member, nil, "allow")
	for i := range 5 {
		a.admin.document(fmt.Sprint("Sales ", i), sales, "internal")
	}
	member.document("Mine 100%", nil, "internal")
	member.document("Mine too", sales, "internal")
	for query, want := range map[string]string{
		"": "Mine too, Mine 100%, Sales 4, Sales 3, Sales 2, Sales 1, Sales 0", "?owner=me": "Mine too, Mine 100%",
		"?department=" + sales.String(): "Mine too, Sales 4, Sales 3, Sales 2, Sales 1, Sales 0", "?q=100%25": "Mine 100%", "?q=mine&department=" + sales.String(): "Mine too",
		"?q=000003": "Sales 2", "?q=_": "", "?department=" + uuid.NewV4().String(): "", "?trash=true": "",
	} {
		if got := member.titles(query); got != want {
			t.Errorf("%s: %s", query, got)
		}
	}
	var pages []string
	for query := "?limit=3"; query != ""; {
		pages = append(pages, member.titles(query))
		next, _ := member.want("200", "GET", "/documents"+query, nil)["next_cursor"].(string)
		if query = ""; next != "" {
			query = "?limit=3&cursor=" + next
		}
	}
	if got := strings.Join(pages, " | "); got != "Mine too, Mine 100%, Sales 4 | Sales 3, Sales 2, Sales 1 | Sales 0" {
		t.Errorf("pages: %s", got)
	}
	for _, wrong := range []string{"?limit=0", "?cursor=eA", "?cursor=*", "?department=x", "?owner=x", "?shared=x", "?trash=x"} {
		member.want("400", "GET", "/documents"+wrong, nil)
	}
}

// Every endpoint refuses people without a login and documents of other tenants.
func TestNobodyReachesDocumentsOfOtherTenants(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	id, _ := a.admin.document("Secret", nil, "internal")
	nobody := person{a, uuid.NewV4()}
	for _, route := range s.routes {
		method, path, _ := strings.Cut(strings.NewReplacer("/api/v1", "", "{id}", id, "{number}", "1", "{share}", id, "{comment}", id).Replace(route.Pattern), " ")
		nobody.want("401", method, path, nil)
		person{a, b.admin.id}.want("401", method, path, nil) // session of another tenant
		if strings.Contains(route.Pattern, "{id}") {
			body := obj{"revision": 1, "title": "x"}
			if strings.HasSuffix(path, "/versions") {
				body = obj{"upload_id": b.admin.upload("x", "stored")}
			}
			if strings.HasSuffix(path, "/comments") {
				body = obj{"text": "x"}
			}
			if strings.HasSuffix(path, "/shares") {
				body = obj{"user_id": b.person("someone " + method).id}
			}
			if strings.HasSuffix(path, "/retention-policy") {
				body = obj{"policy_id": nil}
			}
			if strings.HasSuffix(path, "/legal-holds") {
				body = obj{"hold_id": b.admin.hold("Case")}
			}
			b.admin.want("404", method, path, body)
		}
	}
	if got := b.admin.titles(""); got != "" {
		t.Errorf("another tenant sees %s", got)
	}
	b.admin.want("404", "POST", "/documents", obj{"upload_id": a.admin.upload("x", "stored")})
	b.admin.want("400", "POST", "/documents", obj{"upload_id": b.admin.upload("x", "stored"), "owner_id": a.admin.id})
	b.admin.want("400", "POST", "/documents", obj{"upload_id": b.admin.upload("x", "stored"), "department_id": a.department("d", "", nil)})
}
