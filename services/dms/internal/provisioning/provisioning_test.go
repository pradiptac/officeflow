package provisioning_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
)

func setup(t *testing.T) (testdb.DB, *keycloaktest.Server, *provisioning.Service) {
	d := testdb.Migrated(t)
	k := keycloaktest.New(t)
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
	realms := k.RealmsURL()
	files, err := secret.New(strings.Repeat("f", 32))
	if err != nil {
		t.Fatal(err)
	}
	destroys, err := secret.New(strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	platform, err := secret.New(strings.Repeat("p", 32))
	if err != nil {
		t.Fatal(err)
	}
	return d, k, &provisioning.Service{Actor: platformlog.Command, PlatformKeys: platform, DB: db, Keycloak: keycloak.NewAdmin(realms, "tenantctl", "x"), Base: base, RealmsURL: realms, SMTP: map[string]string{"host": "mail"}, Keys: keys, FileKeys: files, DestroyKeys: destroys}
}

func TestCreateContinuesAfterAFailure(t *testing.T) {
	d, k, s := setup(t)
	app := d.App(t, 1)
	create := func() error { return s.Create(t.Context(), "acme", "Acme", "admin@acme.example") }
	for _, step := range []string{"/scope-mappings", "/clients", "/users", "execute-actions-email"} {
		k.Fail = step
		if create() == nil {
			t.Fatalf("a failure in %s was not reported", step)
		}
		if _, _, err := app.FindActiveTenant(t.Context(), "acme"); (err == nil) != (step == "execute-actions-email") {
			t.Errorf("after a failure in %s: %v", step, err)
		}
	}
	k.Fail = ""
	for range 2 {
		if err := create(); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM tenants WHERE status = 'active'`:                                                                                       1,
		`SELECT count(*) FROM users WHERE status = 'invited'`:                                                                                        1,
		`SELECT count(*) FROM identity_links`:                                                                                                        1,
		`SELECT count(*) FROM audit_logs WHERE action = 'tenant.created'`:                                                                            1,
		`SELECT count(*) FROM audit_logs WHERE action = 'tenant.activated'`:                                                                          1,
		`SELECT count(*) FROM audit_logs WHERE action = 'user.invited'`:                                                                              1,
		`SELECT count(*) FROM audit_logs WHERE actor_kind <> 'operator'`:                                                                             0,
		`SELECT count(*) FROM audit_logs WHERE action = 'role.granted'`:                                                                              1,
		`SELECT count(*) FROM role_grants g JOIN roles r ON r.id = g.role_id WHERE r.administrator AND department_id IS NULL AND expires_at IS NULL`: 1,
	} {
		if n := d.Count(t, query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}
	if len(k.Accounts["acme"]) != 1 || len(k.Mails) != 2 {
		t.Errorf("%d accounts, %d mails", len(k.Accounts["acme"]), len(k.Mails))
	}
	if !slices.Contains(k.Rights, "users/service-dms-accounts/role-mappings") || !slices.Contains(k.Rights, "clients/dms-accounts/scope-mappings") || !slices.Contains(k.Rights, "scope s2") {
		t.Errorf("the DMS cannot manage accounts: %v", k.Rights)
	}
	client := k.Clients["acme/dms-web"]
	if client["publicClient"] != false || client["directAccessGrantsEnabled"] != false || client["clientAuthenticatorType"] != "client-jwt" {
		t.Errorf("weak client: %v", client)
	}
	if b, _ := json.Marshal(k.Profile); !strings.Contains(string(b), `{"name":"email","permissions":{"edit":["admin"],`) {
		t.Errorf("users can change their email address: %s", b)
	}
	if k.Realms["acme"]["bruteForceProtected"] != true || k.Realms["acme"]["registrationAllowed"] != false {
		t.Errorf("weak realm: %v", k.Realms["acme"])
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
	if len(k.Realms) != 0 {
		t.Errorf("realms were touched: %v", k.Realms)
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
	d.Exec(t, `INSERT INTO tenants (id, slug, name) VALUES (gen_random_uuid(), 'new', 'New')`)
	if s.Activate(t.Context(), "new") == nil {
		t.Error("an unfinished tenant was activated")
	}
}
