package organization_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

type system struct {
	t      *testing.T
	db     testdb.DB
	kc     *keycloaktest.Server
	api    http.Handler
	routes []httpapi.Route
}

func start(t *testing.T) *system {
	keys, err := secret.New(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &system{t: t, db: testdb.Migrated(t), kc: keycloaktest.New(t)}
	base, _ := url.Parse("https://dms.example")
	db, quiet := s.db.App(t, 5), slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelError}))
	users := identity.New(db, tenancy.NewDirectory(db, base), base, s.kc.RealmsURL(), keys, quiet)
	s.routes = organization.New(db, base, s.kc.RealmsURL(), keys, quiet).Routes()
	s.api = httpapi.NewHandler(quiet, users.Guard, append(users.Routes(), s.routes...))
	return s
}

// tenant is a customer with a logged-in administrator.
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
	t.admin = t.person("admin")
	s.db.Exec(s.t, `INSERT INTO roles (id, tenant_id, name, administrator) VALUES ($1, $1, 'Administrator', true)`, t.id.String())
	s.db.Exec(s.t, `INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($1, $1, $1, $2)`, t.id.String(), t.admin.id.String())
	return t
}

// person adds an active user with a session; the token is the user ID.
func (t *tenant) person(name string) person {
	p := person{t, uuid.NewV7()}
	id := p.id.String()
	t.db.Exec(t.t, `INSERT INTO users (id, tenant_id, email, display_name, status) VALUES ($1, $2, $3, $4, 'active')`, id, t.id.String(), name+"@"+t.slug+".example", name)
	t.db.Exec(t.t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($1, $2, $1, sha256($3::bytea), 'x', now() + interval '1 hour', now() + interval '1 hour')`, id, t.id.String(), []byte(id))
	return p
}

// call sends a request and returns the status and the body.
func (p person) call(method, path string, body any) (int, map[string]any) {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequestWithContext(p.t.Context(), method, "https://"+p.slug+".dms.example/api/v1"+path, bytes.NewReader(b))
	r.Header.Set("Cookie", "__Host-dms_session="+p.id.String())
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.api.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// want checks the status, or the error code if one is given as "409 CODE".
func (p person) want(expected, method, path string, body any) map[string]any {
	p.t.Helper()
	code, out := p.call(method, path, body)
	got := fmt.Sprint(code)
	if e, ok := out["error"].(map[string]any); ok && strings.Contains(expected, " ") {
		got += " " + e["code"].(string)
	}
	if got != expected {
		p.t.Errorf("%s %s %v: got %d %v, want %s", method, path, body, code, out, expected)
	}
	return out
}

type obj = map[string]any

func (p person) create(path string, body any) string {
	p.t.Helper()
	id, _ := p.want("201", "POST", path, body)["id"].(string)
	return id
}

func (s *system) audits(action string) int {
	return s.db.Count(s.t, `SELECT count(*) FROM audit_logs WHERE action = $1 AND actor_kind = 'user'`, action)
}

// Every endpoint, called with the IDs of another tenant and by users without rights.
func TestNobodyReachesOverTheFence(t *testing.T) {
	s := start(t)
	a, b := s.tenant("tenant-a"), s.tenant("tenant-b")
	outsider, plain, victim := a.admin, b.person("plain"), b.person("victim")
	department := b.admin.create("/departments", obj{"name": "Legal"})
	group := b.admin.create("/groups", obj{"name": "Everyone"})
	role := b.admin.create("/roles", obj{"name": "Helper", "permissions": []string{"groups.manage"}})
	grant := b.admin.create("/role-grants", obj{"role_id": role, "group_id": group})
	b.admin.want("204", "POST", "/departments/"+department+"/members", obj{"user_id": victim.id})
	b.admin.want("204", "POST", "/groups/"+group+"/members", obj{"user_id": victim.id})
	ownDepartment := a.admin.create("/departments", obj{"name": "Own"})
	ownGroup := a.admin.create("/groups", obj{"name": "Own"})
	ownRole := a.admin.create("/roles", obj{"name": "Own", "permissions": []string{"users.manage"}})

	// What b looks like must be the same at the end.
	snapshot := func() string {
		var out strings.Builder
		for _, table := range []string{"users", "departments", "department_members", "groups", "group_members", "roles", "role_permissions", "role_grants", "audit_logs"} {
			var rows string
			if err := s.db.Owner.QueryRow(`SELECT coalesce(string_agg(x::text, ' ' ORDER BY x::text), '') FROM `+table+` x WHERE tenant_id = $1`, b.id.String()).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			out.WriteString(rows + "\n")
		}
		return out.String()
	}
	before := snapshot()

	ids := map[string]string{"users": victim.id.String(), "departments": department, "groups": group, "roles": role, "role-grants": grant}
	bodies := map[string]obj{
		"POST /users/invitations":        {"email": "new@example.org"},
		"PATCH /users/{id}":              {"status": "disabled"},
		"POST /departments":              {"name": "New", "parent_id": department},
		"PATCH /departments/{id}":        {"name": "Taken over"},
		"POST /departments/{id}/members": {"user_id": outsider.id, "manager": true},
		"POST /groups":                   {"name": "New"},
		"PATCH /groups/{id}":             {"name": "Taken over"},
		"POST /groups/{id}/members":      {"user_id": outsider.id},
		"POST /roles":                    {"name": "New", "permissions": []string{"roles.manage"}},
		"PUT /roles/{id}":                {"name": "Taken over", "permissions": []string{"roles.manage"}},
		"POST /role-grants":              {"role_id": role, "user_id": outsider.id},
	}
	openToAll := map[string]bool{"GET /users": true, "GET /users/{id}": true, "GET /departments": true, "GET /groups": true, "GET /groups/{id}": true}
	for _, route := range s.routes {
		method, pattern, _ := strings.Cut(strings.Replace(route.Pattern, "/api/v1", "", 1), " ")
		name := method + " " + pattern
		if method != "GET" && method != "DELETE" && bodies[name] == nil {
			t.Errorf("%s: add it to this test", name)
		}
		path := strings.NewReplacer("{id}", ids[strings.Split(pattern, "/")[1]], "{user}", victim.id.String()).Replace(pattern)
		var body any
		if b := bodies[name]; b != nil {
			body = b
		}

		// No session, and a session of the other tenant.
		if code, _ := (person{b, uuid.NewV4()}).call(method, path, body); code != 401 {
			t.Errorf("%s without a session: %d", name, code)
		}
		if code, _ := (person{b, outsider.id}).call(method, path, body); code != 401 {
			t.Errorf("%s with a session of another tenant: %d", name, code)
		}
		// The administrator of a, at the own address, with IDs of b.
		code, out := outsider.call(method, path, body)
		if text, _ := json.Marshal(out); strings.Contains(string(text), "tenant-b") || strings.Contains(string(text), "Legal") || strings.Contains(string(text), group) {
			t.Errorf("%s shows data of the other tenant: %s", name, text)
		}
		if usesForeignID := strings.Contains(path, "-") && strings.Contains(pattern, "{") || name == "POST /departments" || name == "POST /role-grants"; usesForeignID && code != 404 {
			t.Errorf("%s with a foreign ID: %d %v", name, code, out)
		}
		// Somebody of b without any role.
		if code, _ := plain.call(method, path, body); (code == 403) == openToAll[name] {
			t.Errorf("%s without permission: %d", name, code)
		}
	}
	if got := plain.want("200", "GET", "/users/"+victim.id.String(), nil); got["email"] != "victim@tenant-b.example" {
		t.Errorf("one person: %v", got)
	}
	// Foreign IDs inside otherwise valid requests.
	outsider.want("404", "POST", "/departments/"+ownDepartment+"/members", obj{"user_id": victim.id})
	outsider.want("404", "PATCH", "/departments/"+ownDepartment, obj{"parent_id": department})
	outsider.want("404", "POST", "/groups/"+ownGroup+"/members", obj{"user_id": victim.id})
	outsider.want("404", "POST", "/role-grants", obj{"role_id": ownRole, "user_id": victim.id})
	outsider.want("404", "POST", "/role-grants", obj{"role_id": ownRole, "group_id": group})
	outsider.want("404", "POST", "/role-grants", obj{"role_id": ownRole, "group_id": ownGroup, "department_id": department})
	for _, filter := range []string{"department=" + department, "group=" + group} {
		if users := outsider.want("200", "GET", "/users?"+filter, nil)["users"].([]any); len(users) != 0 {
			t.Errorf("%s: %v", filter, users)
		}
	}
	if after := snapshot(); after != before {
		t.Errorf("tenant b changed:\n%s\n%s", before, after)
	}
	if len(s.kc.Accounts["tenant-b"]) != 0 {
		t.Error("an account was created in the realm of the other tenant")
	}
}

func TestInvitations(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	invite := func(email string) (int, map[string]any) {
		return a.admin.call("POST", "/users/invitations", obj{"email": email})
	}

	s.kc.Fail = "execute-actions-email"
	a.admin.want("503 INVITATION_NOT_SENT", "POST", "/users/invitations", obj{"email": "New@Acme.example"})
	s.kc.Fail = ""
	a.admin.want("429 TOO_MANY_INVITATIONS", "POST", "/users/invitations", obj{"email": "new@acme.example"})
	s.db.Exec(t, `UPDATE audit_logs SET occurred_at = now() - interval '2 minutes'`)
	code, out := invite("new@acme.example")
	if u, _ := out["user"].(map[string]any); code != 201 || out["mail_sent"] != true || u["status"] != "invited" || u["email"] != "new@acme.example" {
		t.Errorf("repeated invitation: %d %v", code, out)
	}
	if len(s.kc.Accounts["acme"]) != 1 || len(s.kc.Mails) != 1 || s.db.Count(t, `SELECT count(*) FROM identity_links`) != 1 {
		t.Errorf("accounts %v, mails %v", s.kc.Accounts, s.kc.Mails)
	}
	a.admin.want("409 USER_EXISTS", "POST", "/users/invitations", obj{"email": "admin@acme.example"})
	for _, bad := range []string{"", "nobody", "Ada <ada@acme.example>", "a@b.example\r\nBcc: x@y.example", strings.Repeat("a", 250) + "@b.example"} {
		a.admin.want("400 INVALID_REQUEST", "POST", "/users/invitations", obj{"email": bad})
	}
	s.db.Exec(t, `INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id)
		SELECT gen_random_uuid(), $1, 'system', 'user.invited', 'user', n::text, 'success', '' FROM generate_series(1, 200) n`, a.id.String())
	a.admin.want("429 TOO_MANY_INVITATIONS", "POST", "/users/invitations", obj{"email": "one-more@acme.example"})
	s.tenant("globex").admin.want("201", "POST", "/users/invitations", obj{"email": "one-more@acme.example"}) // counted per tenant
}

func TestDisablingLocksOutAtOnce(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	ada := a.person("ada")
	ada.want("200", "GET", "/me", nil)
	a.admin.want("204", "PATCH", "/users/"+ada.id.String(), obj{"status": "disabled"})
	a.admin.want("204", "PATCH", "/users/"+ada.id.String(), obj{"status": "disabled"}) // no second entry
	ada.want("401", "GET", "/me", nil)
	a.admin.want("204", "PATCH", "/users/"+ada.id.String(), obj{"status": "active"})
	ada.want("401", "GET", "/me", nil) // has to log in again
	if s.audits("user.disabled") != 1 || s.audits("user.enabled") != 1 {
		t.Error("audit log is wrong")
	}
	s.db.Exec(t, `UPDATE users SET status = 'invited', display_name = '' WHERE id = $1`, ada.id.String())
	a.admin.want("204", "PATCH", "/users/"+ada.id.String(), obj{"status": "disabled"})
	a.admin.want("204", "PATCH", "/users/"+ada.id.String(), obj{"status": "active"})
	if s.db.Count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'invited'`, ada.id.String()) != 1 {
		t.Error("somebody who never logged in counts as active")
	}
	a.admin.want("400", "PATCH", "/users/"+ada.id.String(), obj{"status": "invited"})
	a.admin.want("404", "PATCH", "/users/"+uuid.NewV7().String(), obj{"status": "active"})
}

func TestLimitOfPeople(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("globex")
	ada := a.person("ada")
	count := func(people, most any) {
		t.Helper()
		if _, got := a.admin.call("GET", "/users/count", nil); got["people"] != people || got["most_people"] != most {
			t.Errorf("counted %v, want %v of %v", got, people, most)
		}
	}
	count(2.0, nil)
	ada.want("403", "GET", "/users/count", nil)
	s.db.Exec(t, `UPDATE tenants SET most_people = 3 WHERE id = $1`, a.id.String())

	// One place is left, and eight invitations come at the same time.
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() {
			codes[i], _ = a.admin.call("POST", "/users/invitations", obj{"email": fmt.Sprintf("p%d@acme.example", i)})
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if fmt.Sprint(codes) != "[201 409 409 409 409 409 409 409]" || len(s.kc.Accounts["acme"]) != 1 {
		t.Errorf("answers %v, accounts %v", codes, s.kc.Accounts)
	}
	count(3.0, 3.0)
	if s.db.Count(t, `SELECT count(*) FROM users WHERE tenant_id = $1`, a.id.String()) != 3 {
		t.Error("a refused invitation left somebody")
	}
	b.admin.want("201", "POST", "/users/invitations", obj{"email": "free@globex.example"}) // has no limit

	// Who is disabled makes room, and needs a place to come back.
	path := "/users/" + ada.id.String()
	a.admin.want("204", "PATCH", path, obj{"status": "disabled"})
	a.admin.want("201", "POST", "/users/invitations", obj{"email": "next@acme.example"})
	a.admin.want("409 PEOPLE_LIMIT", "PATCH", path, obj{"status": "active"})
	a.admin.want("409 PEOPLE_LIMIT", "POST", "/users/invitations", obj{"email": "another@acme.example"})
	// Fewer than there are: nobody is locked out, and people can still be disabled.
	s.db.Exec(t, `UPDATE tenants SET most_people = 1 WHERE id = $1`, a.id.String())
	a.admin.want("200", "GET", "/me", nil)
	s.db.Exec(t, `UPDATE audit_logs SET occurred_at = now() - interval '2 minutes'`)
	a.admin.want("201", "POST", "/users/invitations", obj{"email": "next@acme.example"}) // is in already
	a.admin.want("204", "PATCH", path, obj{"status": "disabled"})
}

func TestDepartmentTree(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	top := a.admin.create("/departments", obj{"name": "Company"})
	sales := a.admin.create("/departments", obj{"name": "Sales", "parent_id": top})
	north := a.admin.create("/departments", obj{"name": "North", "parent_id": sales})
	a.admin.create("/departments", obj{"name": "North", "parent_id": top}) // other place, same name
	a.admin.want("409 NAME_TAKEN", "POST", "/departments", obj{"name": " north ", "parent_id": sales})
	a.admin.want("409 NAME_TAKEN", "POST", "/departments", obj{"name": "company"})
	a.admin.want("409 NAME_TAKEN", "PATCH", "/departments/"+north, obj{"parent_id": top})
	for _, below := range []string{sales, north} {
		a.admin.want("409 DEPARTMENT_CIRCLE", "PATCH", "/departments/"+sales, obj{"parent_id": below})
	}
	a.admin.want("409 DEPARTMENT_IN_USE", "DELETE", "/departments/"+sales, nil)
	a.admin.want("204", "PATCH", "/departments/"+north, obj{"name": "North West", "parent_id": nil})
	a.admin.want("204", "DELETE", "/departments/"+sales, nil)
	a.admin.want("400", "PATCH", "/departments/"+north, obj{})
	a.admin.want("400", "PATCH", "/departments/"+north, obj{"parent": top}) // typing mistake
	for _, bad := range []string{"", "  ", strings.Repeat("x", 201), "a\nb", "a\u202eb"} {
		a.admin.want("400", "POST", "/departments", obj{"name": bad})
	}
	list := a.admin.want("200", "GET", "/departments", nil)["departments"].([]any)
	if len(list) != 3 || list[2].(obj)["name"] != "North West" || list[2].(obj)["parent_id"] != nil {
		t.Errorf("departments: %v", list)
	}
}

// Two moves at the same time, each fine on its own, must not create a circle.
func TestDepartmentCodes(t *testing.T) {
	a := start(t).tenant("acme")
	id := a.admin.create("/departments", obj{"name": "Finance", "code": "FIN"})
	code := func() any {
		return a.admin.want("200", "GET", "/departments", nil)["departments"].([]any)[0].(obj)["code"]
	}
	for _, wrong := range []string{"fin", "F-1", "ABCDEFGHIJK", " "} {
		a.admin.want("400", "POST", "/departments", obj{"name": "x", "code": wrong})
		a.admin.want("400", "PATCH", "/departments/"+id, obj{"code": wrong})
	}
	a.admin.want("204", "PATCH", "/departments/"+id, obj{"name": "Money"})
	if got := code(); got != "FIN" {
		t.Errorf("renaming changed the code: %v", got)
	}
	a.admin.want("204", "PATCH", "/departments/"+id, obj{"code": ""})
	if got := code(); got != nil {
		t.Errorf("the code is still there: %v", got)
	}
}

func TestParallelMovesDoNotCreateACircle(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	for i := range 5 {
		x, y := a.admin.create("/departments", obj{"name": fmt.Sprint("x", i)}), a.admin.create("/departments", obj{"name": fmt.Sprint("y", i)})
		var wg sync.WaitGroup
		codes := [2]int{}
		wg.Go(func() { codes[0], _ = a.admin.call("PATCH", "/departments/"+x, obj{"parent_id": y}) })
		wg.Go(func() { codes[1], _ = a.admin.call("PATCH", "/departments/"+y, obj{"parent_id": x}) })
		wg.Wait()
		if codes[0]+codes[1] != 204+409 {
			t.Errorf("got %v", codes)
		}
	}
}

func TestManagersStayInTheirDepartment(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	manager, colleague := a.person("manager"), a.person("colleague")
	top := a.admin.create("/departments", obj{"name": "Company"})
	sales := a.admin.create("/departments", obj{"name": "Sales", "parent_id": top})
	north := a.admin.create("/departments", obj{"name": "North", "parent_id": sales})
	legal := a.admin.create("/departments", obj{"name": "Legal", "parent_id": top})
	a.admin.want("204", "POST", "/departments/"+sales+"/members", obj{"user_id": manager.id})
	manager.want("403", "PATCH", "/departments/"+sales, obj{"name": "X"}) // only a member
	a.admin.want("204", "POST", "/departments/"+sales+"/members", obj{"user_id": manager.id, "manager": true})

	manager.want("204", "PATCH", "/departments/"+sales, obj{"name": "Sales team"})
	manager.want("204", "POST", "/departments/"+north+"/members", obj{"user_id": colleague.id})
	manager.create("/departments", obj{"name": "South", "parent_id": north})
	manager.want("403", "POST", "/departments", obj{"name": "New"})
	manager.want("403", "POST", "/departments", obj{"name": "New", "parent_id": top})
	manager.want("403", "PATCH", "/departments/"+top, obj{"name": "X"})
	manager.want("403", "PATCH", "/departments/"+legal, obj{"name": "X"})
	manager.want("403", "POST", "/departments/"+legal+"/members", obj{"user_id": manager.id, "manager": true})
	manager.want("403", "PATCH", "/departments/"+legal, obj{"parent_id": sales}) // pull it in
	manager.want("403", "PATCH", "/departments/"+north, obj{"parent_id": legal}) // push it out
	manager.want("403", "PATCH", "/departments/"+sales, obj{"parent_id": nil})
	own := a.admin.create("/departments", obj{"name": "Own"})
	a.admin.want("204", "POST", "/departments/"+own+"/members", obj{"user_id": manager.id, "manager": true})
	manager.want("403", "PATCH", "/departments/"+sales, obj{"parent_id": own}) // take it from the company
	manager.want("204", "PATCH", "/departments/"+north, obj{"parent_id": own}) // both places are theirs
	manager.want("204", "PATCH", "/departments/"+north, obj{"parent_id": sales})
	manager.want("403", "POST", "/users/invitations", obj{"email": "x@acme.example"})
	for _, d := range manager.want("200", "GET", "/departments", nil)["departments"].([]any) {
		theirs := !slices.Contains([]any{top, legal}, d.(obj)["id"])
		if d.(obj)["can_create"] != theirs || d.(obj)["can_manage"] != theirs {
			t.Errorf("the list for the manager: %v", d)
		}
	}
	if me := manager.want("200", "GET", "/me", nil); len(me["permissions"].([]any)) != 0 {
		t.Errorf("permissions for the whole tenant: %v", me)
	}

	list := a.admin.want("200", "GET", "/users?department="+sales, nil)["users"].([]any)
	if len(list) != 1 || list[0].(obj)["name"] != "manager" {
		t.Errorf("members: %v", list)
	}
	a.admin.want("204", "DELETE", "/departments/"+sales+"/members/"+manager.id.String(), nil)
	a.admin.want("404", "DELETE", "/departments/"+sales+"/members/"+manager.id.String(), nil)
	manager.want("403", "PATCH", "/departments/"+sales, obj{"name": "X"})
}

func TestGrants(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	ada, bob := a.person("ada"), a.person("bob")
	role := a.admin.create("/roles", obj{"name": "Organizer", "permissions": []string{"departments.manage", "groups.manage", "groups.manage"}})
	team := a.admin.create("/groups", obj{"name": "Team"})
	sales := a.admin.create("/departments", obj{"name": "Sales"})
	north := a.admin.create("/departments", obj{"name": "North", "parent_id": sales})
	legal := a.admin.create("/departments", obj{"name": "Legal"})
	n := 0
	may := func(p person, expected bool, what, department string) {
		t.Helper()
		n++
		code := 0
		if what == "group" {
			code, _ = p.call("POST", "/groups", obj{"name": fmt.Sprint("g", n)})
		} else {
			for _, d := range p.want("200", "GET", "/departments", nil)["departments"].([]any) {
				if d := d.(obj); d["id"] == department && d["can_manage"] != expected {
					t.Errorf("the list says can_manage=%v for %s, want %v", d["can_manage"], department, expected)
				}
			}
			code, _ = p.call("PATCH", "/departments/"+department, obj{"name": fmt.Sprint("d", n)})
		}
		if (code/100 == 2) != expected || (!expected && code != 403) {
			t.Errorf("%s %s: got %d, allowed should be %v", what, department, code, expected)
		}
	}

	// For one department: also below it, but not elsewhere and not for the whole tenant.
	g := a.admin.create("/role-grants", obj{"role_id": role, "user_id": ada.id, "department_id": sales})
	list := a.admin.want("200", "GET", "/role-grants?role="+role, nil)["grants"].([]any)
	if len(list) != 1 || list[0].(obj)["user_name"] != "ada" || list[0].(obj)["department_name"] != "Sales" || list[0].(obj)["group_name"] != nil || list[0].(obj)["id"] != g {
		t.Errorf("grants of the role: %v", list)
	}
	may(ada, true, "department", sales)
	may(ada, true, "department", north)
	may(ada, false, "department", legal)
	may(ada, false, "group", "")
	may(bob, false, "department", sales)
	a.admin.want("409 GRANT_EXISTS", "POST", "/role-grants", obj{"role_id": role, "user_id": ada.id, "department_id": sales})
	a.admin.want("204", "DELETE", "/role-grants/"+g, nil)
	may(ada, false, "department", sales)

	// Through a group, and a denial for one department overrides it.
	a.admin.create("/role-grants", obj{"role_id": role, "group_id": team})
	a.admin.want("204", "POST", "/groups/"+team+"/members", obj{"user_id": ada.id})
	may(ada, true, "group", "")
	may(ada, true, "department", legal)
	deny := a.admin.create("/role-grants", obj{"role_id": role, "user_id": ada.id, "department_id": sales, "effect": "deny"})
	may(ada, false, "department", north)
	may(ada, true, "department", legal)
	a.admin.want("204", "POST", "/departments/"+north+"/members", obj{"user_id": ada.id, "manager": true})
	may(ada, false, "department", north) // being its manager does not help
	a.admin.want("204", "DELETE", "/role-grants/"+deny, nil)
	may(ada, true, "department", north)
	a.admin.want("204", "DELETE", "/groups/"+team+"/members/"+ada.id.String(), nil)
	may(ada, false, "group", "")

	// Until a time.
	a.admin.want("400", "POST", "/role-grants", obj{"role_id": role, "user_id": bob.id, "expires_at": time.Now().Add(-time.Minute)})
	soon := obj{"role_id": role, "user_id": bob.id, "expires_at": time.Now().Add(time.Hour)}
	a.admin.create("/role-grants", soon)
	may(bob, true, "group", "")
	s.db.Exec(t, `UPDATE role_grants SET expires_at = now() WHERE user_id = $1`, bob.id.String())
	may(bob, false, "group", "")
	a.admin.create("/role-grants", soon) // the expired one is not in the way

	for _, bad := range []obj{
		{"role_id": role}, {"role_id": role, "user_id": ada.id, "group_id": team}, {"role_id": role, "user_id": ada.id, "effect": "maybe"},
	} {
		a.admin.want("400", "POST", "/role-grants", bad)
	}
	a.admin.want("409 GROUP_IN_USE", "DELETE", "/groups/"+team, nil)
	a.admin.want("409 ROLE_IN_USE", "DELETE", "/roles/"+role, nil)
	a.admin.want("204", "PUT", "/roles/"+role, obj{"name": "Organizer", "permissions": []string{"users.manage"}})
	may(bob, false, "group", "")
	a.admin.want("400", "PUT", "/roles/"+role, obj{"name": "Organizer", "permissions": []string{"everything"}})
	a.admin.want("409 BUILT_IN_ROLE", "PUT", "/roles/"+a.id.String(), obj{"name": "X", "permissions": []string{"users.manage"}})
	a.admin.want("409 BUILT_IN_ROLE", "DELETE", "/roles/"+a.id.String(), nil)
}

// Helpers with some rights must not be able to get more.
func TestNobodyRaisesTheirOwnRights(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	helper := a.person("helper")
	role := a.admin.create("/roles", obj{"name": "Helper", "permissions": []string{"users.manage", "groups.manage", "departments.manage"}})
	a.admin.create("/role-grants", obj{"role_id": role, "user_id": helper.id})
	admins := a.admin.create("/groups", obj{"name": "Admins"})
	a.admin.create("/role-grants", obj{"role_id": a.id, "group_id": admins})
	harmless := a.admin.create("/groups", obj{"name": "Harmless"})

	helper.want("204", "POST", "/groups/"+harmless+"/members", obj{"user_id": helper.id})
	helper.want("403", "POST", "/groups/"+admins+"/members", obj{"user_id": helper.id})
	helper.want("403", "DELETE", "/groups/"+admins+"/members/"+a.admin.id.String(), nil)
	helper.want("403", "PATCH", "/groups/"+admins, obj{"name": "X"})
	helper.want("403", "PUT", "/roles/"+role, obj{"name": "Helper", "permissions": []string{"roles.manage"}})
	helper.want("403", "POST", "/role-grants", obj{"role_id": a.id, "user_id": helper.id})
	helper.want("403", "PATCH", "/users/"+a.admin.id.String(), obj{"status": "disabled"})
}

func TestTheLastAdministratorStays(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	second := a.person("second")
	own := a.id.String() // the grant of the administrator
	last := "409 LAST_ADMINISTRATOR"
	a.admin.want(last, "DELETE", "/role-grants/"+own, nil)
	a.admin.want(last, "PATCH", "/users/"+a.admin.id.String(), obj{"status": "disabled"})
	a.admin.want(last, "POST", "/role-grants", obj{"role_id": a.id, "user_id": a.admin.id, "effect": "deny"})
	a.admin.create("/role-grants", obj{"role_id": a.id, "user_id": second.id, "expires_at": time.Now().Add(time.Hour)})
	a.admin.want(last, "DELETE", "/role-grants/"+own, nil) // the other one is only temporary
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('role.revoked', 'user.disabled')`) != 0 {
		t.Error("a refused change is in the audit log")
	}
	s.db.Exec(t, `UPDATE role_grants SET expires_at = NULL`)

	// Both administrators remove each other at the same time.
	var other string
	if err := s.db.Owner.QueryRow(`SELECT id FROM role_grants WHERE user_id = $1`, second.id.String()).Scan(&other); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() { a.admin.call("DELETE", "/role-grants/"+other, nil) })
	wg.Go(func() { second.call("DELETE", "/role-grants/"+own, nil) })
	wg.Wait()
	if n := s.db.Count(t, `SELECT count(*) FROM role_grants`); n != 1 {
		t.Errorf("%d administrators left", n)
	}
}

func TestPagesAndFilters(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	for i := range 7 {
		a.person(fmt.Sprintf("p%d_100%%", i))
		a.admin.create("/groups", obj{"name": fmt.Sprintf("G%d", i)})
	}
	for kind, total := range map[string]int{"users": 8, "groups": 7} {
		seen, cursor := map[string]bool{}, ""
		for range 10 {
			out := a.admin.want("200", "GET", "/"+kind+"?limit=3&cursor="+cursor, nil)
			for _, x := range out[kind].([]any) {
				seen[x.(obj)["id"].(string)] = true
			}
			next, more := out["next_cursor"].(string)
			if cursor = next; !more {
				break
			}
		}
		if len(seen) != total {
			t.Errorf("%s: saw %d of %d", kind, len(seen), total)
		}
	}
	for q, want := range map[string]int{"P3": 1, "0%25": 7, "_": 7, "nobody": 0, "'": 0} {
		if n := len(a.admin.want("200", "GET", "/users?q="+q, nil)["users"].([]any)); n != want {
			t.Errorf("q=%s: %d users, want %d", q, n, want)
		}
	}
	for _, bad := range []string{"limit=0", "limit=201", "limit=x", "cursor=%25", "department=x"} {
		a.admin.want("400", "GET", "/users?"+bad, nil)
	}
	a.admin.want("400", "GET", "/role-grants?cursor=eA", nil)
}
