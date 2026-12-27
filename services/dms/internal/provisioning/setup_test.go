package provisioning_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud/opencloudtest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
)

type site struct {
	t     *testing.T
	db    testdb.DB
	kc    *keycloaktest.Server
	oc    *opencloudtest.Server
	setup *provisioning.Setup
}

func startSetup(t *testing.T) *site {
	d, k, s := setup(t)
	pool, err := pgxpool.New(t.Context(), d.URL("dms_owner"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s.DB, s.Actor, s.Base.Scheme = pool, platformlog.System, "http"
	oc := opencloudtest.New(t, keycloak.SpacesClient)
	return &site{t, d, k, oc, &provisioning.Setup{Service: s, Address: oc.URL, Log: slog.New(slog.DiscardHandler)}}
}

// order is what the website writes down.
func (s *site) order(slug string) string {
	id := uuid.NewV7().String()
	s.db.Exec(s.t, `INSERT INTO tenants (id, slug, name) VALUES ($1, $2, $3)`, id, slug, strings.ToUpper(slug))
	s.db.Exec(s.t, `INSERT INTO tenant_setups (tenant_id, todo, admin_email, quota_gb, max_file_mb) VALUES ($1, '{login,storage,administrator}', $2, 3, 5)`, id, "admin@"+slug+".example")
	return id
}

func (s *site) next(want bool) {
	s.t.Helper()
	if found, err := s.setup.Next(s.t.Context()); err != nil || found != want {
		s.t.Fatalf("next step: %v, %v", found, err)
	}
}

func (s *site) state(id string) (state string) {
	s.t.Helper()
	if err := s.db.Owner.QueryRow(`SELECT t.status || ' ' || todo::text || ' ' || attempts || ' ' || problem FROM tenant_setups JOIN tenants t ON t.id = tenant_id WHERE t.id = $1`, id).Scan(&state); err != nil {
		s.t.Fatal(err)
	}
	return state
}

func (s *site) want(id, begin string) {
	s.t.Helper()
	if got := s.state(id); !strings.HasPrefix(got, begin) {
		s.t.Errorf("state %q, want %q", got, begin)
	}
}

func (s *site) again() { s.db.Exec(s.t, `UPDATE tenant_setups SET next_try_at = now()`) }

func TestSetupStepByStep(t *testing.T) {
	s := startSetup(t)
	id := s.order("acme")
	app := s.db.App(t, 1)
	s.kc.Fail = "/clients"
	s.next(true)
	s.want(id, "provisioning {login,storage,administrator} 1 The login could not be prepared: keycloak answered 500")
	s.next(false) // it waits before the next try
	s.kc.Fail = ""
	s.again()
	s.next(true)
	s.want(id, "provisioning {storage,administrator} 0 ")

	address := s.setup.Address
	s.setup.Address = "http://127.0.0.1:1"
	s.next(true)
	s.want(id, "provisioning {storage,administrator} 1 No answer from the file storage at http://127.0.0.1:1 yet.")
	if waiting, err := s.setup.Service.Waiting(t.Context()); err != nil || !slices.Equal(waiting, []string{"acme"}) {
		t.Errorf("waiting for storage: %v %v", waiting, err)
	}
	s.setup.Address = address
	s.again()
	s.next(true)
	if waiting, _ := s.setup.Service.Waiting(t.Context()); len(waiting) != 0 {
		t.Errorf("still waiting for storage: %v", waiting)
	}
	if _, _, err := app.FindActiveTenant(t.Context(), "acme"); err == nil {
		t.Error("open before it has an administrator")
	}
	s.next(true)
	s.want(id, "active {invitation} 0 ")
	s.kc.Fail = "execute-actions-email"
	s.next(true)
	s.want(id, "active {invitation} 1 The invitation could not be sent")
	s.kc.Fail = ""
	s.again()
	s.next(true)
	s.next(false)
	s.want(id, "active {} 0 ")
	if _, _, err := app.FindActiveTenant(t.Context(), "acme"); err != nil || len(s.kc.Mails) != 1 || len(s.kc.Accounts["acme"]) != 1 {
		t.Errorf("not open: %v, mails %v", err, s.kc.Mails)
	}
	realm := s.kc.Realms["acme"]
	mail, _ := realm["smtpServer"].(map[string]any)
	if realm["displayName"] != "ACME" || realm["loginTheme"] != "dms" || realm["emailTheme"] != "dms" || mail["fromDisplayName"] != "ACME" {
		t.Errorf("the login page and the emails do not show who they come from: %v", realm)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM file_platforms WHERE quota = 3::bigint << 30 AND max_file_size = 5 << 20`: 1,
		`SELECT count(*) FROM users`:                                      1,
		`SELECT count(*) FROM platform_logs WHERE actor_kind <> 'system'`: 0,
		`SELECT count(*) FROM audit_logs WHERE action IN ('tenant.activated', 'user.invited', 'role.granted', 'files.connected')`: 4,
		`SELECT count(*) FROM role_grants g JOIN roles r ON r.id = g.role_id WHERE r.administrator AND department_id IS NULL`:     1,
	} {
		if n := s.db.Count(t, query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}
}

func (s *site) finished(slug string) string {
	id := s.order(slug)
	for range 4 {
		s.next(true)
	}
	s.want(id, "active {} 0 ")
	return id
}

// Whoever gets hold of the website for operators must not get into a tenant that is open.
func TestSetupDoesNotOpenActiveTenants(t *testing.T) {
	s := startSetup(t)
	id := s.finished("acme")
	users := func() int { return s.db.Count(t, `SELECT count(*) FROM users`) }
	accounts, mails := len(s.kc.Accounts["acme"]), len(s.kc.Mails)

	s.db.Exec(t, `UPDATE tenant_setups SET todo = '{login,storage,administrator,invitation}', admin_email = 'thief@evil.example', quota_gb = 99`)
	s.setup.Address = "http://127.0.0.1:1"
	for range 4 {
		s.next(true)
	}
	s.want(id, "active {} 1 The first administrator is not in the organization any more")
	if users() != 1 || len(s.kc.Accounts["acme"]) != accounts || len(s.kc.Mails) != mails {
		t.Errorf("%d users, accounts %v, mails %v", users(), s.kc.Accounts["acme"], s.kc.Mails)
	}
	if s.db.Count(t, `SELECT count(*) FROM file_platforms WHERE endpoint = $1 AND quota = 3::bigint << 30`, s.oc.URL) != 1 {
		t.Error("the file storage of an active tenant was changed")
	}
	if _, err := s.db.Owner.Exec(`UPDATE tenants SET status = 'provisioning'`); err == nil {
		t.Error("an active tenant was turned into a new one")
	}

	// The invitation goes again only to somebody who has not used the first one.
	invite := func() {
		s.db.Exec(t, `UPDATE tenant_setups SET todo = '{invitation}', admin_email = 'admin@acme.example', problem = '', next_try_at = now()`)
		s.next(true)
	}
	invite()
	if len(s.kc.Mails) != mails+1 {
		t.Error("no second invitation")
	}
	s.kc.Accounts["acme"][0]["credentials"] = []keycloaktest.Object{{"id": "p", "type": "password"}}
	s.kc.Accounts["acme"][0]["requiredActions"] = []any{}
	invite()
	if len(s.kc.Mails) != mails+1 {
		t.Error("an invitation for somebody who has a password")
	}
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended'`)
	invite()
	s.want(id, "suspended {} 1 The organization is not active")
}

func TestSetupStopsAndIsRenamed(t *testing.T) {
	s := startSetup(t)
	id := s.order("acme")
	s.db.Exec(t, `UPDATE tenant_setups SET stopped = true`)
	s.next(false)
	if waiting, _ := s.setup.Service.Waiting(t.Context()); len(waiting) != 0 {
		t.Errorf("a stopped one waits: %v", waiting)
	}
	// tenantctl can take over, and the rest is finished without doing it twice.
	s.setup.Service.Actor = platformlog.Command
	if err := s.setup.Service.Create(t.Context(), "acme", "ACME", "boss@acme.example"); err != nil {
		t.Fatal(err)
	}
	s.db.Exec(t, `UPDATE tenants SET name = 'New name'`)
	for range 3 {
		s.next(true)
	}
	s.next(false)
	s.want(id, "active {} 0 ")
	if s.db.Count(t, `SELECT count(*) FROM users WHERE email <> 'boss@acme.example'`) != 0 || s.kc.Realms["acme"]["displayName"] != "New name" {
		t.Errorf("wrong people or name: %v", s.kc.Realms["acme"])
	}
}

// What operators change while a step is running counts.
func TestSetupNoticesChanges(t *testing.T) {
	s := startSetup(t)
	id := s.order("acme")
	s.next(true)
	s.next(true)
	change := `UPDATE tenant_setups SET changes = changes + 1, admin_email = 'right@acme.example'`
	conn := &interrupting{Database: s.setup.Service.DB, before: func() { s.db.Exec(t, change) }}
	s.setup.Service.DB = conn
	s.next(true)
	s.want(id, "provisioning {administrator} 1 ")
	if s.db.Count(t, `SELECT count(*) FROM users`) != 0 {
		t.Error("the old address was used")
	}
	s.next(true)
	s.next(true)
	if s.db.Count(t, `SELECT count(*) FROM users WHERE email = 'right@acme.example'`) != 1 || len(s.kc.Mails) != 1 {
		t.Error("the corrected address was not used")
	}
	// Another provisioner took over, because this one had stopped answering.
	s.db.Exec(t, `UPDATE tenant_setups SET todo = '{login}'`)
	conn.before = func() { s.db.Exec(t, `UPDATE tenant_setups SET lease = gen_random_uuid(), attempts = 7`) }
	s.next(true)
	s.want(id, "active {login} 7 ")
	s.next(false)
	s.db.Exec(t, `UPDATE tenant_setups SET lease_until = now()`)
	s.next(true)
	s.want(id, "active {} 0 ")
}

// interrupting lets something happen before the next transaction.
type interrupting struct {
	provisioning.Database
	before func()
}

func (i *interrupting) Begin(ctx context.Context) (pgx.Tx, error) {
	if f := i.before; f != nil {
		i.before = nil
		f()
	}
	return i.Database.Begin(ctx)
}

func TestSeveralProvisioners(t *testing.T) {
	s := startSetup(t)
	const tenants = 6
	for i := range tenants {
		s.order(fmt.Sprintf("t%d", i))
	}
	s.db.Exec(t, `UPDATE tenant_setups SET todo = array_remove(todo, 'storage')`) // the imitated one has only one space
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 1000 {
				found, err := s.setup.Next(t.Context())
				if err != nil {
					t.Error(err)
				}
				if !found && s.db.Count(t, `SELECT count(*) FROM tenant_setups WHERE todo <> '{}'`) == 0 || err != nil {
					return
				}
			}
		})
	}
	all.Wait()
	if n := s.db.Count(t, `SELECT count(*) FROM tenants WHERE status = 'active'`); n != tenants || len(s.kc.Mails) != tenants {
		t.Errorf("%d active, %d invitations", n, len(s.kc.Mails))
	}
}

func TestSetupStopsInTheMiddle(t *testing.T) {
	s := startSetup(t)
	id := s.order("acme")
	ctx, cancel := context.WithCancel(t.Context())
	s.setup.Service.DB = &interrupting{Database: s.setup.Service.DB, before: cancel}
	if found, err := s.setup.Next(ctx); !found || err != nil {
		t.Errorf("%v %v", found, err)
	}
	s.want(id, "provisioning {login,storage,administrator} 1 ")
	s.next(true) // at once
	s.want(id, "provisioning {storage,administrator} 0 ")

	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	s.setup.Run(ctx)
	if _, err := s.setup.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end: %v", err)
	}
}

func TestNoteProblems(t *testing.T) {
	s := startSetup(t)
	id := s.order("acme")
	s.db.Exec(t, `UPDATE tenant_setups SET problem = 'secret detail', begun_at = now() - interval '1 hour'`)
	s.db.Exec(t, `INSERT INTO platform_programs (program, instance, status, services, seen_at) VALUES
		('api', 'old', 'ok', '{}', now() - interval '2 hours'), ('api', 'new', 'ok', '{}', now()), ('worker', 'last', 'ok', '{}', now() - interval '9 days')`)
	for range 2 {
		if err := s.setup.Service.NoteProblems(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if s.db.Count(t, `SELECT count(*) FROM platform_problems WHERE tenant_id = $1 AND kind = 'setup_waiting' AND count = 1`, id) != 1 || s.db.Count(t, `SELECT count(*) FROM platform_programs`) != 2 {
		t.Error("wrong problems or programs")
	}
	s.db.Exec(t, `UPDATE tenant_setups SET problem = ''`)
	if err := s.setup.Service.NoteProblems(t.Context()); err != nil || s.db.Count(t, `SELECT count(*) FROM platform_problems`) != 0 {
		t.Errorf("a solved problem remains: %v", err)
	}
}
