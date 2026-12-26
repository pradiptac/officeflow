package tenants_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/login/logintest"
	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

type system struct {
	t   *testing.T
	db  testdb.DB
	kc  *logintest.Keycloak
	api http.Handler
}

func start(t *testing.T) *system {
	keys, err := secret.New(strings.Repeat("p", 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &system{t: t, db: testdb.Migrated(t), kc: logintest.New(t, keys)}
	base, _ := url.Parse("https://dms.example")
	db, log := s.db.As(t, "dms_platform", 5), slog.New(slog.DiscardHandler)
	people := operators.New(db, base, login.New(s.kc.URL+"/realms", keys, true, log), log)
	s.api = httpapi.NewHandler(log, people.Guard, append(people.Routes(), tenants.New(db, base).Routes()...))
	return s
}

// operator adds Olga.
func (s *system) operator() string {
	id := uuid.NewV7().String()
	s.db.Exec(s.t, `INSERT INTO operators (id, email, subject) VALUES ($1, 'olga@host.example', 'olga')`, id)
	return id
}

// customer is an active tenant with a session and file storage.
func (s *system) customer(slug string) string {
	id := s.db.AddTenant(s.t, slug).String()
	s.db.Exec(s.t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'user@example.org')`, id)
	s.db.Exec(s.t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($1::uuid, $1::uuid, $1::uuid, sha256($1::text::bytea), 'x', now() + interval '1 hour', now())`, id)
	s.db.Exec(s.t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1::uuid, $1::uuid, 'http://files', $1::text)`, id)
	return id
}

type browser struct {
	*system
	cookies map[string]*http.Cookie
}

func (s *system) browser() *browser { return &browser{s, map[string]*http.Cookie{}} }

func (b *browser) do(method, host, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(b.t.Context(), method, "https://"+host+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.api.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if !c.Secure || !c.HttpOnly || c.Domain != "" || !strings.HasPrefix(c.Name, "__Host-") {
			b.t.Errorf("weak cookie: %s", c)
		}
		if b.cookies[c.Name] = c; c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		}
	}
	return w
}

const home = "platform.dms.example"

func (b *browser) login(subject string) string {
	b.t.Helper()
	to, err := url.Parse(b.do("GET", home, "/api/v1/auth/login", "").Header().Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), b.kc.Issuer("platform")+"/auth?") {
		b.t.Fatalf("login leads to %q", to)
	}
	q := to.Query()
	return b.do("GET", home, "/api/v1/auth/callback?state="+q.Get("state")+"&code="+b.kc.Code("platform", subject, q), "").Header().Get("Location")
}

// want checks the status and returns the answer.
func (b *browser) want(status int, method, path, body string) map[string]any {
	b.t.Helper()
	w := b.do(method, home, "/api/v1/platform"+path, body)
	var answer map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &answer)
	if w.Code != status {
		b.t.Errorf("%s %s: %d %v, want %d", method, path, w.Code, answer, status)
	}
	return answer
}

func (s *system) logged(action string) int {
	return s.db.Count(s.t, `SELECT count(*) FROM platform_logs WHERE action = $1`, action)
}

func TestOnlyOperatorsGetIn(t *testing.T) {
	s := start(t)
	id := s.operator()
	acme := s.customer("acme")
	b := s.browser()
	paths := [][3]string{{"GET", "/me"}, {"GET", "/events"}, {"GET", "/tenants"}, {"GET", "/tenants/" + acme}, {"PATCH", "/tenants/" + acme, `{"quota_gb":0,"max_file_mb":1}`},
		{"POST", "/tenants/" + acme + "/suspend", `{"reason":"x"}`}, {"POST", "/tenants/" + acme + "/activate", `{"reason":"x"}`},
		{"POST", "/tenants", `{"slug":"x","name":"X","admin_email":"a@example.org","quota_gb":1,"max_file_mb":1}`}, {"POST", "/tenants/" + acme + "/setup/continue", `{}`},
		{"POST", "/tenants/" + acme + "/setup/stop"}, {"POST", "/tenants/" + acme + "/invitation"}, {"GET", "/health"}}
	nobody := func() {
		t.Helper()
		for _, p := range paths {
			b.want(401, p[0], p[1], p[2])
		}
	}
	nobody()
	if to := b.login("stranger"); to != "/?sign_in=no_account" || s.kc.Count("logout") != 1 {
		t.Errorf("a stranger with an account: %q", to)
	}
	nobody()
	if to := b.login("olga"); to != "/" {
		t.Errorf("after the login: %q", to)
	}
	if me := b.want(200, "GET", "/me", ""); me["email"] != "olga@host.example" || me["name"] != "Name of olga" {
		t.Errorf("me: %v", me)
	}
	// The session is worth nothing under the address of a tenant.
	for _, host := range []string{"acme.dms.example", "dms.example", "evil.example"} {
		for _, path := range []string{"/api/v1/platform/tenants", "/api/v1/auth/login"} {
			if w := b.do("GET", host, path, ""); w.Code != 404 {
				t.Errorf("%s at %s: %d", path, host, w.Code)
			}
		}
	}
	// A session of a tenant is worth nothing here.
	thief := s.browser()
	thief.cookies["x"] = &http.Cookie{Name: "__Host-dms_session", Value: acme, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	thief.want(401, "GET", "/tenants", "")

	// Whoever is removed is out at once.
	s.db.Exec(t, `UPDATE operators SET active = false`)
	nobody()
	if to := s.browser().login("olga"); to != "/?sign_in=no_account" {
		t.Errorf("a removed operator: %q", to)
	}
	s.db.Exec(t, `UPDATE operators SET active = true`)
	b.want(200, "GET", "/me", "")
	if w := b.do("POST", home, "/api/v1/auth/logout", ""); w.Code != 303 {
		t.Errorf("logout: %d", w.Code)
	}
	nobody()
	if n := s.db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'operator.login' AND outcome = 'denied'`); n != 2 {
		t.Errorf("%d refused logins in the log", n)
	}
	if s.db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'operator.logout' AND operator_id = $1`, id) != 1 {
		t.Error("the logout is not in the log")
	}
}

func TestOperatorSessionsAreConfirmed(t *testing.T) {
	s := start(t)
	s.operator()
	b := s.browser()
	b.login("olga")
	due := func(age string) {
		s.db.Exec(t, `UPDATE operator_sessions SET next_check_at = now(), verified_at = now() - $1::interval`, age)
	}
	due("0")
	b.want(200, "GET", "/me", "")
	b.want(200, "GET", "/me", "")
	if n := s.kc.Count("refresh_token"); n != 1 {
		t.Errorf("Keycloak was asked %d times", n)
	}
	s.kc.Set(func() { s.kc.Down = true })
	due("30 minutes")
	b.want(200, "GET", "/me", "") // Keycloak is down for a short time
	due("2 hours")
	b.want(503, "GET", "/me", "")
	s.kc.Set(func() { s.kc.Down, s.kc.Valid = false, map[string]bool{} }) // disabled there
	due("0")
	b.want(401, "GET", "/me", "")
	if s.logged("operator.session_ended") != 1 || s.db.Count(t, `SELECT count(*) FROM operator_sessions`) != 0 {
		t.Error("the session was not ended")
	}
	b.login("olga")
	s.db.Exec(t, `UPDATE operator_sessions SET expires_at = now()`)
	b.want(401, "GET", "/me", "")
}

func TestSuspension(t *testing.T) {
	s := start(t)
	olga := s.operator()
	acme, globex := s.customer("acme"), s.customer("globex")
	b := s.browser()
	b.login("olga")
	path := "/tenants/" + acme
	b.want(400, "POST", path+"/suspend", `{"reason":"  "}`)
	b.want(400, "POST", path+"/suspend", `{"reason":"`+strings.Repeat("x", 1001)+`"}`)
	b.want(409, "POST", path+"/activate", `{"reason":"nothing to end"}`)
	b.want(404, "POST", "/tenants/"+uuid.NewV7().String()+"/suspend", `{"reason":"x"}`)
	b.want(404, "POST", "/tenants/acme/suspend", `{"reason":"x"}`)
	b.want(404, "GET", "/tenants/00000000-0000-0000-0000-000000000000", "")

	got := b.want(200, "POST", path+"/suspend", `{"reason":"The invoice of May is not paid"}`)
	why, _ := got["suspension"].(map[string]any)
	if got["status"] != "suspended" || why["reason"] != "The invoice of May is not paid" || why["by"] != "Name of olga" {
		t.Errorf("suspended: %v", got)
	}
	b.want(409, "POST", path+"/suspend", `{"reason":"again"}`)
	sessions := func(tenant string) int {
		return s.db.Count(t, `SELECT count(*) FROM sessions WHERE tenant_id = $1`, tenant)
	}
	if sessions(acme) != 0 || sessions(globex) != 1 {
		t.Error("the wrong people were logged out")
	}
	// The tenant can read that it happened, but not the reason and who did it.
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'tenant.suspended' AND actor_kind = 'operator' AND details = '{}' AND tenant_id = $1`, acme) != 1 {
		t.Error("the log of the tenant is wrong")
	}
	if s.db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'tenant.suspended' AND operator_id = $1 AND tenant_id = $2`, olga, acme) != 1 {
		t.Error("the log of the platform is wrong")
	}
	// A login that had begun before the suspension leaves a session. It must not live on.
	s.db.Exec(t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($1, $1, $1, sha256('late'), 'x', now() + interval '1 hour', now())`, acme)
	if got := b.want(200, "POST", path+"/activate", `{"reason":"Paid"}`); got["status"] != "active" || got["suspension"] != nil {
		t.Errorf("activated: %v", got)
	}
	if sessions(acme) != 0 {
		t.Error("a session outlived the suspension")
	}
	// A tenant that is not set up yet can be neither.
	path = "/tenants/" + uuid.NewV7().String()
	s.db.Exec(t, `INSERT INTO tenants (id, slug, name) VALUES ($1, 'new', 'New')`, path[len("/tenants/"):])
	b.want(409, "POST", path+"/activate", `{"reason":"x"}`)
	b.want(409, "POST", path+"/suspend", `{"reason":"x"}`)
}

func TestSuspendingAtTheSameTime(t *testing.T) {
	s := start(t)
	s.operator()
	acme := s.customer("acme")
	b := s.browser()
	b.login("olga")
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() {
			c := s.browser()
			for name, cookie := range b.cookies {
				c.cookies[name] = cookie
			}
			codes[i] = c.do("POST", home, "/api/v1/platform/tenants/"+acme+"/suspend", `{"reason":"x"}`).Code
		})
	}
	wg.Wait()
	done := 0
	for _, code := range codes {
		if code == 200 {
			done++
		} else if code != 409 {
			t.Errorf("answered %d", code)
		}
	}
	if done != 1 || s.logged("tenant.suspended") != 1 {
		t.Errorf("suspended %d times", done)
	}
}

func TestLimits(t *testing.T) {
	s := start(t)
	s.operator()
	acme, globex := s.customer("acme"), s.customer("globex")
	b := s.browser()
	b.login("olga")
	limits := func(quota, largest int64) string {
		return fmt.Sprintf(`{"quota_gb":%d,"max_file_mb":%d}`, quota, largest)
	}
	for _, body := range []string{limits(-1, 1), limits(1, 0), limits(1, 1025), limits(1<<20+1, 1), `{"quota_gb":1.5,"max_file_mb":1}`, `{}`, `{"quota_gb":0}`, `{"status":"active"}`} {
		b.want(400, "PATCH", "/tenants/"+acme, body)
	}
	for range 2 { // the second time changes nothing
		if got := b.want(200, "PATCH", "/tenants/"+acme, limits(25, 100)); got["quota_gb"] != 25.0 || got["max_file_mb"] != 100.0 {
			t.Errorf("limits: %v", got)
		}
	}
	if s.logged("files.limits_changed") != 1 || s.db.Count(t, `SELECT count(*) FROM file_platforms WHERE quota = 25::bigint << 30`) != 1 {
		t.Error("not exactly one tenant and one entry changed")
	}
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'files.limits_changed' AND details = '{"quota_gb": 25, "max_file_mb": 100}'`) != 1 {
		t.Error("the log of the tenant is wrong")
	}
	s.db.Exec(t, `DELETE FROM file_platforms WHERE tenant_id = $1`, globex)
	b.want(409, "PATCH", "/tenants/"+globex, limits(25, 100))
	if got := b.want(200, "GET", "/tenants/"+globex, ""); got["quota_gb"] != nil {
		t.Errorf("without files: %v", got)
	}
}

func TestLists(t *testing.T) {
	s := start(t)
	s.operator()
	ids := map[string]string{}
	for _, slug := range []string{"acme", "globex", "initech"} {
		ids[slug] = s.customer(slug)
	}
	s.db.Exec(t, `UPDATE tenants SET name = 'Größe 100%' WHERE slug = 'globex'`)
	s.db.Exec(t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1, $1, $1, 'f', 7, sha256('x'), 't')`, ids["acme"])
	b := s.browser()
	b.login("olga")
	names := func(query string) (found []string, next string) {
		t.Helper()
		got := b.want(200, "GET", "/tenants?"+query, "")
		for _, x := range got["tenants"].([]any) {
			found = append(found, x.(map[string]any)["slug"].(string))
		}
		next, _ = got["next_cursor"].(string)
		return found, next
	}
	for query, want := range map[string]string{"": "[acme globex initech]", "q=ACM": "[acme]", "q=gr%C3%B6sse": "[]", "q=GR%C3%96": "[globex]", "q=%25": "[globex]", "status=suspended": "[]", "status=active&q=i": "[initech]"} {
		if got, _ := names(query); fmt.Sprint(got) != want {
			t.Errorf("%q: %v, want %s", query, got, want)
		}
	}
	first, next := names("limit=2")
	second, end := names("limit=2&cursor=" + next)
	if fmt.Sprint(first, second) != "[acme globex] [initech]" || end != "" {
		t.Errorf("pages: %v %v %q", first, second, end)
	}
	for _, query := range []string{"status=x", "limit=0", "cursor=!", "q=%00", "q=%ff", "q=" + strings.Repeat("x", 201)} {
		b.want(400, "GET", "/tenants?"+query, "")
	}
	acme := b.want(200, "GET", "/tenants/"+ids["acme"], "")
	if acme["stored"] != 7.0 || acme["files"] != 1.0 || acme["address"] != "https://acme.dms.example" {
		t.Errorf("one tenant: %v", acme)
	}

	b.want(200, "POST", "/tenants/"+ids["acme"]+"/suspend", `{"reason":"one"}`)
	b.want(200, "POST", "/tenants/"+ids["globex"]+"/suspend", `{"reason":"two"}`)
	all := b.want(200, "GET", "/events", "")["events"].([]any)
	if len(all) != 3 || all[0].(map[string]any)["tenant_name"] != "Größe 100%" || all[0].(map[string]any)["actor_name"] != "Name of olga" || all[2].(map[string]any)["action"] != "operator.login" {
		t.Errorf("log: %v", all)
	}
	page := b.want(200, "GET", "/events?limit=1", "")
	rest := b.want(200, "GET", "/events?cursor="+page["next_cursor"].(string), "")["events"].([]any)
	if len(rest) != 2 {
		t.Errorf("second page: %v", rest)
	}
	if one := b.want(200, "GET", "/events?tenant="+ids["acme"], "")["events"].([]any); len(one) != 1 {
		t.Errorf("log of one tenant: %v", one)
	}
	b.want(400, "GET", "/events?tenant=acme", "")
	b.want(400, "GET", "/events?cursor=eA", "")
}
