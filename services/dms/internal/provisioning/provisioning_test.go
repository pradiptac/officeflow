package provisioning_test

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
)

type object = map[string]any

// fakeKeycloak keeps just enough state to notice missing and repeated steps. The real
// one is used by scripts/smoke.py.
type fakeKeycloak struct {
	mu       sync.Mutex
	realms   map[string]object
	clients  map[string]object
	accounts map[string][]object
	mails    int
	profile  object
	fail     string // path that answers with an error
}

func (k *fakeKeycloak) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if strings.HasSuffix(r.URL.Path, "/token") {
		reply(200, object{"access_token": "t", "expires_in": 60})
		return
	}
	if r.Header.Get("Authorization") != "Bearer t" || (k.fail != "" && strings.Contains(r.URL.Path, k.fail)) {
		reply(500, object{})
		return
	}
	var in object
	if r.Method == "POST" {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/admin/realms"), "/") // "", realm, kind, id
	switch {
	case len(parts) == 1:
		name := in["realm"].(string)
		if k.realms[name] != nil {
			reply(409, object{})
			return
		}
		k.realms[name] = in
		reply(201, object{})
	case len(parts) == 2:
		_ = json.NewDecoder(r.Body).Decode(&in)
		k.realms[parts[1]] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/users/profile"):
		if r.Method == "PUT" {
			_ = json.NewDecoder(r.Body).Decode(&k.profile)
		}
		reply(200, object{"attributes": []object{{"name": "username"}, {"name": "email", "permissions": object{"edit": []string{"admin", "user"}}}}})
	case parts[2] == "clients" && r.Method == "GET":
		found := []object{}
		if k.clients[parts[1]] != nil {
			found = append(found, object{"id": "c"})
		}
		reply(200, found)
	case parts[2] == "clients" && r.Method == "POST":
		k.clients[parts[1]] = in
		reply(201, object{})
	case parts[2] == "clients":
		_ = json.NewDecoder(r.Body).Decode(&in)
		k.clients[parts[1]] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/execute-actions-email"):
		k.mails++
		reply(204, nil)
	case r.Method == "POST":
		in["id"] = rand.Text()
		k.accounts[parts[1]] = append(k.accounts[parts[1]], in)
		reply(201, object{})
	default:
		found := []object{}
		for _, a := range k.accounts[parts[1]] {
			if a["email"] == r.URL.Query().Get("email") {
				found = append(found, a)
			}
		}
		reply(200, found)
	}
}

func setup(t *testing.T) (testdb.DB, *fakeKeycloak, *provisioning.Service) {
	d := testdb.Migrated(t)
	k := &fakeKeycloak{realms: map[string]object{}, clients: map[string]object{}, accounts: map[string][]object{}}
	server := httptest.NewServer(k)
	t.Cleanup(server.Close)
	db, err := pgx.Connect(t.Context(), d.URL("dms_owner"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(t.Context()) })
	keys, err := secret.New(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://dms.example")
	realms := server.URL + "/realms"
	return d, k, &provisioning.Service{DB: db, Keycloak: keycloak.NewAdmin(realms, "tenantctl", "x"), Base: base, RealmsURL: realms, Keys: keys}
}

func TestCreateContinuesAfterAFailure(t *testing.T) {
	d, k, s := setup(t)
	app := d.App(t, 1)
	create := func() error { return s.Create(t.Context(), "acme", "Acme", "admin@acme.example") }
	for _, step := range []string{"/clients", "/users", "execute-actions-email"} {
		k.fail = step
		if create() == nil {
			t.Fatalf("a failure in %s was not reported", step)
		}
		if _, _, err := app.FindActiveTenant(t.Context(), "acme"); (err == nil) != (step == "execute-actions-email") {
			t.Errorf("after a failure in %s: %v", step, err)
		}
	}
	k.fail = ""
	for range 2 {
		if err := create(); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM tenants WHERE status = 'active'`:              1,
		`SELECT count(*) FROM users WHERE status = 'invited'`:               1,
		`SELECT count(*) FROM identity_links`:                               1,
		`SELECT count(*) FROM audit_logs WHERE action = 'tenant.created'`:   1,
		`SELECT count(*) FROM audit_logs WHERE action = 'tenant.activated'`: 1,
		`SELECT count(*) FROM audit_logs WHERE action = 'user.invited'`:     1,
		`SELECT count(*) FROM audit_logs WHERE actor_kind <> 'operator'`:    0,
	} {
		if n := d.Count(t, query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}
	if len(k.accounts["acme"]) != 1 || k.mails != 2 {
		t.Errorf("%d accounts, %d mails", len(k.accounts["acme"]), k.mails)
	}
	client := k.clients["acme"]
	if client["publicClient"] != false || client["directAccessGrantsEnabled"] != false || client["clientAuthenticatorType"] != "client-jwt" {
		t.Errorf("weak client: %v", client)
	}
	if b, _ := json.Marshal(k.profile); !strings.Contains(string(b), `{"name":"email","permissions":{"edit":["admin"],`) {
		t.Errorf("users can change their email address: %s", b)
	}
	if k.realms["acme"]["bruteForceProtected"] != true || k.realms["acme"]["registrationAllowed"] != false {
		t.Errorf("weak realm: %v", k.realms["acme"])
	}
}

func TestCreateRefusesMistakes(t *testing.T) {
	d, k, s := setup(t)
	d.AddTenant(t, "taken")
	for _, tc := range [][3]string{
		{"auth", "Reserved", "a@b.example"}, {"master", "Reserved", "a@b.example"}, {"Bad Slug", "X", "a@b.example"},
		{"taken", "Other Name", "a@b.example"}, {"acme", "Acme", "not an address"}, {"acme", "Acme", "Ada <a@b.example>"},
	} {
		if s.Create(t.Context(), tc[0], tc[1], tc[2]) == nil {
			t.Errorf("%v was accepted", tc)
		}
	}
	if len(k.realms) != 0 {
		t.Errorf("realms were touched: %v", k.realms)
	}
}

func TestSuspendAndActivate(t *testing.T) {
	d, _, s := setup(t)
	app := d.App(t, 1)
	if err := s.Create(t.Context(), "acme", "Acme", "admin@acme.example"); err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		SELECT id, tenant_id, id, sha256('x'), 'x', now() + interval '1 hour', now() FROM users`)
	for range 2 { // the second time changes nothing
		if err := s.Suspend(t.Context(), "acme"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := app.FindActiveTenant(t.Context(), "acme"); !errors.Is(err, postgres.ErrNoTenant) {
		t.Errorf("suspended tenant: %v", err)
	}
	if d.Count(t, `SELECT count(*) FROM sessions`) != 0 || d.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'tenant.suspended'`) != 1 {
		t.Error("sessions remain, or the audit log is wrong")
	}
	if s.Create(t.Context(), "acme", "Acme", "admin@acme.example") == nil {
		t.Error("create ended a suspension")
	}
	if err := s.Activate(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.FindActiveTenant(t.Context(), "acme"); err != nil {
		t.Errorf("activated tenant: %v", err)
	}
	if s.Suspend(t.Context(), "nobody") == nil {
		t.Error("an unknown tenant was suspended")
	}
	d.Exec(t, `UPDATE tenants SET status = 'provisioning'`)
	if s.Activate(t.Context(), "acme") == nil {
		t.Error("an unfinished tenant was activated")
	}
}
