package identity_test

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
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/login/logintest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

type system struct {
	users *identity.Service
	t     *testing.T
	db    testdb.DB
	kc    *logintest.Keycloak
	api   http.Handler
	ids   map[string]uuid.UUID // tenants
}

func start(t *testing.T) *system {
	keys, err := secret.New(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &system{t: t, db: testdb.Migrated(t), kc: logintest.New(t, keys), ids: map[string]uuid.UUID{}}
	base, _ := url.Parse("https://dms.example")
	db := s.db.App(t, 5)
	users := identity.New(db, tenancy.NewDirectory(db, base), base, s.kc.URL+"/realms", keys, slog.New(slog.DiscardHandler))
	s.users = users
	s.api = httpapi.NewHandler(slog.New(slog.DiscardHandler), users.Guard, users.Routes())
	for _, slug := range []string{"acme", "globex"} {
		s.ids[slug] = s.db.AddTenant(t, slug)
	}
	return s
}

// user adds an invited user. Subjects may repeat between realms.
func (s *system) user(tenant, subject string) uuid.UUID {
	id := uuid.NewV7()
	s.db.Exec(s.t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $2, $3)`, id.String(), s.ids[tenant].String(), subject+"@example.org")
	s.db.Exec(s.t, `INSERT INTO identity_links (tenant_id, issuer, subject, user_id) VALUES ($1, $2, $3, $4)`,
		s.ids[tenant].String(), s.kc.Issuer(tenant), subject, id.String())
	return id
}

// browser keeps cookies per host like a real one.
type browser struct {
	*system
	cookies map[string]map[string]*http.Cookie
}

func (s *system) browser() *browser { return &browser{s, map[string]map[string]*http.Cookie{}} }

func (b *browser) do(method, tenant, path string) *httptest.ResponseRecorder {
	host := tenant + ".dms.example"
	r := httptest.NewRequestWithContext(b.t.Context(), method, "https://"+host+path, nil)
	for _, c := range b.cookies[host] {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.api.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || !strings.HasPrefix(c.Name, "__Host-") {
			b.t.Errorf("weak cookie: %s", c)
		}
		if b.cookies[host] == nil {
			b.cookies[host] = map[string]*http.Cookie{}
		}
		if b.cookies[host][c.Name] = c; c.MaxAge < 0 {
			delete(b.cookies[host], c.Name)
		}
	}
	return w
}

// begin starts a login at acme and returns what the login page of Keycloak would receive.
func (b *browser) begin(returnTo string) url.Values {
	b.t.Helper()
	w := b.do("GET", "acme", "/api/v1/auth/login?return_to="+url.QueryEscape(returnTo))
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), b.kc.Issuer("acme")+"/auth?") {
		b.t.Fatalf("login leads to %q", to)
	}
	return to.Query()
}

// finish is the person entering the password; it returns where the browser ends up.
func (b *browser) finish(tenant, subject string, q url.Values) string {
	c := b.kc.Code(tenant, subject, q)
	return b.do("GET", tenant, "/api/v1/auth/callback?state="+q.Get("state")+"&code="+c).Header().Get("Location")
}

// login logs in to the tenant acme.
func (b *browser) login(subject string) string {
	b.t.Helper()
	return b.finish("acme", subject, b.begin("/"))
}

func (b *browser) me(tenant string) (int, string) {
	w := b.do("GET", tenant, "/api/v1/me")
	var body struct {
		User  struct{ Email, Name string }
		Error struct{ Code string }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body.User.Email + body.Error.Code
}

func (b *browser) expect(tenant string, status int, who string) {
	b.t.Helper()
	if code, got := b.me(tenant); code != status || got != who {
		b.t.Errorf("at %s: got %d %q, want %d %q", tenant, code, got, status, who)
	}
}

func (s *system) audited(action, outcome string) int {
	return s.db.Count(s.t, `SELECT count(*) FROM audit_logs WHERE action = $1 AND outcome = $2`, action, outcome)
}

func TestLoginAndLogout(t *testing.T) {
	s := start(t)
	id, b := s.user("acme", "ada"), s.browser()
	b.expect("acme", 401, "NOT_LOGGED_IN")
	if to := b.finish("acme", "ada", b.begin("/documents?page=2")); to != "/documents?page=2" {
		t.Errorf("after the login: %q", to)
	}
	b.expect("acme", 200, "ada@example.org")
	if n := s.db.Count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'active' AND display_name = 'Name of ada'`, id.String()); n != 1 {
		t.Error("user was not activated")
	}
	token := b.cookies["acme.dms.example"]["__Host-dms_session"].Value
	if n := s.db.Count(t, `SELECT count(*) FROM sessions s WHERE s::text LIKE '%' || $1 || '%'`, token); n != 0 || len(token) < 40 {
		t.Error("the session token is short or stored in the database")
	}
	for refresh := range s.kc.Valid {
		if n := s.db.Count(t, `SELECT count(*) FROM sessions WHERE position($1::bytea IN refresh_token) > 0`, []byte(refresh)); n != 0 {
			t.Error("the refresh token is stored readable")
		}
	}

	stolen := s.browser()
	stolen.cookies["acme.dms.example"] = map[string]*http.Cookie{"s": b.cookies["acme.dms.example"]["__Host-dms_session"]}
	stolen.expect("acme", 200, "ada@example.org")
	if w := b.do("POST", "acme", "/api/v1/auth/logout"); w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Errorf("logout: %d", w.Code)
	}
	b.expect("acme", 401, "NOT_LOGGED_IN")
	stolen.expect("acme", 401, "NOT_LOGGED_IN")
	if s.kc.Count("logout") != 1 {
		t.Error("the Keycloak session goes on")
	}
	if s.audited("user.login", "success") != 1 || s.audited("user.logout", "success") != 1 {
		t.Error("login or logout is missing in the audit log")
	}
	if w := b.do("POST", "acme", "/api/v1/auth/logout"); w.Code != 303 {
		t.Errorf("logout without a session: %d", w.Code)
	}
}

func TestSessionsAndLoginsStayInTheirTenant(t *testing.T) {
	s := start(t)
	s.user("acme", "same-subject")
	s.user("globex", "same-subject")
	b := s.browser()
	b.login("same-subject")
	b.expect("acme", 200, "same-subject@example.org")
	b.expect("globex", 401, "NOT_LOGGED_IN")

	// A session of one tenant, carried to the address of the other.
	b.cookies["globex.dms.example"] = b.cookies["acme.dms.example"]
	b.expect("globex", 401, "NOT_LOGGED_IN")

	// A login that started at one tenant cannot finish at the other.
	c := s.browser()
	q := c.begin("/")
	c.cookies["globex.dms.example"] = c.cookies["acme.dms.example"]
	if to := c.finish("globex", "same-subject", q); to != "/?sign_in=expired" {
		t.Errorf("login crossed over: %q", to)
	}
	// A token of the other realm, although everything else fits.
	s.kc.Forge = func(claims map[string]any) { claims["iss"] = s.kc.Issuer("globex") }
	if to := s.browser().login("same-subject"); to != "/?sign_in=expired" {
		t.Errorf("foreign issuer: %q", to)
	}
	for _, host := range []string{"nobody", "a.acme", "acme-", "%61cme", ""} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/auth/login", nil)
		r.Host = host + ".dms.example"
		w := httptest.NewRecorder()
		s.api.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("host %q: %d", r.Host, w.Code)
		}
	}
}

func TestForgedLoginsAreRefused(t *testing.T) {
	s := start(t)
	s.user("acme", "ada")
	for name, forge := range map[string]func(map[string]any){
		"other audience": func(c map[string]any) { c["aud"] = "other-app" },
		"other nonce":    func(c map[string]any) { c["nonce"] = "x" },
		"expired":        func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"no subject":     func(c map[string]any) { delete(c, "sub") },
	} {
		s.kc.Forge = forge
		if to := s.browser().login("ada"); to != "/?sign_in=expired" {
			t.Errorf("%s: %q", name, to)
		}
	}
	s.kc.Forge = nil

	// The attacker sends the victim a finished login of their own: no login cookie there.
	attacker, victim := s.browser(), s.browser()
	q := attacker.begin("/")
	if to := victim.finish("acme", "ada", q); to != "/?sign_in=expired" {
		t.Errorf("login without cookie: %q", to)
	}
	// The victim has a login of their own open: wrong state.
	victim.begin("/")
	if to := victim.finish("acme", "ada", q); to != "/?sign_in=expired" {
		t.Errorf("foreign state: %q", to)
	}
	victim.expect("acme", 401, "NOT_LOGGED_IN")
	if n := s.db.Count(t, `SELECT count(*) FROM sessions`); n != 0 {
		t.Errorf("%d sessions", n)
	}
}

func TestReturnAddressStaysOnTheWebsite(t *testing.T) {
	s := start(t)
	s.user("acme", "ada")
	for _, to := range []string{"https://evil.example", "//evil.example", `/\evil.example`, "javascript:alert(1)", "evil", "", "/\t/evil.example"} {
		b := s.browser()
		if got := b.finish("acme", "ada", b.begin(to)); got != "/" {
			t.Errorf("%q leads to %q", to, got)
		}
	}
}

func TestOnlyInvitedAndEnabledUsersGetIn(t *testing.T) {
	s := start(t)
	id := s.user("acme", "ada")
	if to := s.browser().login("stranger"); to != "/?sign_in=no_account" {
		t.Errorf("stranger: %q", to)
	}
	if s.kc.Count("logout") != 1 {
		t.Error("the stranger could not choose another account, the Keycloak session goes on")
	}
	b := s.browser()
	b.login("ada")
	b.expect("acme", 200, "ada@example.org")
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, id.String())
	b.expect("acme", 401, "NOT_LOGGED_IN") // at once, without asking Keycloak
	if to := s.browser().login("ada"); to != "/?sign_in=no_account" {
		t.Errorf("disabled: %q", to)
	}
	if n := s.audited("user.login", "denied"); n != 2 {
		t.Errorf("%d refused logins in the audit log", n)
	}
	s.db.Exec(t, `UPDATE users SET status = 'active'`)
	b.expect("acme", 200, "ada@example.org")
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE slug = 'acme'`)
	b.expect("acme", 404, "TENANT_NOT_FOUND")
}

func TestKeycloakIsAskedRegularly(t *testing.T) {
	s := start(t)
	s.user("acme", "ada")
	b := s.browser()
	b.login("ada")
	due := func() { s.db.Exec(t, `UPDATE sessions SET next_check_at = now() - interval '1 second'`) }

	b.expect("acme", 200, "ada@example.org")
	if n := s.kc.Count("refresh_token"); n != 0 {
		t.Errorf("asked %d times right after the login", n)
	}
	due()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c := s.browser()
			c.cookies["acme.dms.example"] = map[string]*http.Cookie{"s": b.cookies["acme.dms.example"]["__Host-dms_session"]}
			c.expect("acme", 200, "ada@example.org")
		})
	}
	wg.Wait()
	if n := s.kc.Count("refresh_token"); n != 1 {
		t.Errorf("8 parallel requests asked %d times", n)
	}
	due()
	b.expect("acme", 200, "ada@example.org") // with the refresh token received above

	// Keycloak is down: sessions go on for a while, logins do not work.
	s.kc.Set(func() { s.kc.Down = true })
	due()
	b.expect("acme", 200, "ada@example.org")
	s.db.Exec(t, `UPDATE sessions SET verified_at = now() - interval '61 minutes'`)
	b.expect("acme", 503, "IDENTITY_UNAVAILABLE")
	s.kc.Set(func() { s.kc.Down = false })
	due()
	b.expect("acme", 200, "ada@example.org")

	// The user was disabled or logged out in Keycloak.
	s.kc.Set(func() { s.kc.Valid = map[string]bool{} })
	due()
	b.expect("acme", 401, "NOT_LOGGED_IN")
	if s.db.Count(t, `SELECT count(*) FROM sessions`) != 0 || s.audited("user.session_ended", "success") != 1 {
		t.Error("the session was not ended")
	}
}

func TestLoginWhileKeycloakIsDown(t *testing.T) {
	s := start(t)
	s.kc.Set(func() { s.kc.Down = true })
	if to := s.browser().do("GET", "acme", "/api/v1/auth/login").Header().Get("Location"); to != "/?sign_in=unavailable" {
		t.Errorf("got %q", to)
	}
	s.kc.Set(func() { s.kc.Down = false })
	s.browser().begin("/") // and it recovers
}

func TestExpiredSessionsEndAndAreRemoved(t *testing.T) {
	s := start(t)
	s.user("acme", "ada")
	b := s.browser()
	b.login("ada")
	s.db.Exec(t, `UPDATE sessions SET expires_at = now()`)
	b.expect("acme", 401, "NOT_LOGGED_IN")
	b.login("ada")
	b.login("ada") // replaces the session of this browser
	if n := s.db.Count(t, `SELECT count(*) FROM sessions`); n != 1 {
		t.Error(fmt.Sprint(n, " sessions, want 1"))
	}
}

func TestTooManyRequests(t *testing.T) {
	s := start(t)
	s.user("acme", "ada")
	s.user("acme", "bob")
	ada, bob := s.browser(), s.browser()
	ada.login("ada")
	bob.login("bob")
	s.users.Limits = limit.New(limit.Rates{Address: limit.Rate{PerMinute: 1, Burst: 3}, Person: limit.Rate{PerMinute: 1, Burst: 5}, Tenant: limit.Rate{PerMinute: 1, Burst: 8}}, "", slog.New(slog.DiscardHandler))
	count := func(b *browser) (ok int, last string) {
		for range 12 {
			code, who := b.me("acme")
			if code == 200 {
				ok++
			}
			last = who
		}
		return ok, last
	}
	if ok, last := count(ada); ok != 5 || last != "TOO_MANY_REQUESTS" {
		t.Errorf("a person: %d, %s", ok, last)
	}
	if ok, last := count(bob); ok != 3 || last != "TOO_MANY_REQUESTS" {
		t.Errorf("all people of a tenant together: 5 and %d, %s", ok, last)
	}
	// Strangers count by address, and nobody who is signed in has to wait because of them.
	stranger := s.browser()
	for _, want := range []int{401, 401, 401, 429} {
		if code, _ := stranger.me("acme"); code != want {
			t.Errorf("a stranger: %d, want %d", code, want)
		}
	}
	if w := stranger.do("GET", "acme", "/api/v1/auth/login"); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("signing in: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	// Somebody who tries out sessions.
	for i, want := range []int{401, 401, 401, 429} {
		stranger.cookies["acme.dms.example"] = map[string]*http.Cookie{"s": {Name: "__Host-dms_session", Value: strings.Repeat("x", i+40)}} //nolint:gosec // sent by the browser
		if code, _ := stranger.me("acme"); code != want {
			t.Errorf("unknown session %d: %d, want %d", i, code, want)
		}
	}
}
