package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/migrations"
)

// testDB is a fresh, migrated database on the server started by "make test".
type testDB struct {
	owner  *sql.DB
	urlFor func(role string) string
}

func newDB(t *testing.T) testDB {
	t.Helper()
	admin := os.Getenv("DMS_TEST_ADMIN_URL")
	if admin == "" {
		t.Fatal("DMS_TEST_ADMIN_URL is not set; run the tests with: make test")
	}
	base, err := url.Parse(admin)
	if err != nil {
		t.Fatal("DMS_TEST_ADMIN_URL is not valid")
	}
	password, _ := base.User.Password() // the test server uses one password for all roles
	name := "test_" + uuid.NewV4().String()
	urlFor := func(role string) string {
		u := *base
		u.User = url.UserPassword(role, password)
		u.Path = "/" + name
		return u.String()
	}
	server := openSQL(t, admin)
	if _, err := server.Exec(fmt.Sprintf(`CREATE DATABASE %q OWNER dms_owner`, name)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := server.Exec(fmt.Sprintf(`DROP DATABASE %q WITH (FORCE)`, name)); err != nil {
			t.Error(err)
		}
	})
	return testDB{openSQL(t, urlFor("dms_owner")), urlFor}
}

func openSQL(t *testing.T, u string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func migrated(t *testing.T) testDB {
	t.Helper()
	d := newDB(t)
	if _, err := migrations.Up(t.Context(), d.owner); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d testDB) app(t *testing.T, maxConns int) *postgres.DB {
	t.Helper()
	u, err := url.Parse(d.urlFor("dms_app"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", strconv.Itoa(maxConns))
	u.RawQuery = q.Encode()
	db, err := postgres.Open(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func (d testDB) addTenant(t *testing.T, slug string) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	if _, err := d.owner.Exec(`INSERT INTO tenants (id, slug, name) VALUES ($1, $2, $2)`, id.String(), slug); err != nil {
		t.Fatal(err)
	}
	return id
}

func slugs(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT slug FROM tenants`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func TestMigrationsUpDownUp(t *testing.T) {
	d := newDB(t)
	p, err := migrations.NewProvider(d.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestParallelMigrationsApplyOnce(t *testing.T) {
	d := newDB(t)
	var total int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			n, err := migrations.Up(t.Context(), d.owner)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			total += n
			mu.Unlock()
		})
	}
	wg.Wait()
	var want int
	if err := d.owner.QueryRow(`SELECT count(*) FROM goose_db_version WHERE version_id > 0`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if total != want || want == 0 {
		t.Fatalf("applied %d times, want %d", total, want)
	}
}

func TestTenantSeesOnlyItself(t *testing.T) {
	d := migrated(t)
	a, b := d.addTenant(t, "tenant-a"), d.addTenant(t, "tenant-b")
	// One connection, so every transaction reuses the one before it.
	db := d.app(t, 1)

	for id, want := range map[uuid.UUID][]string{a: {"tenant-a"}, b: {"tenant-b"}, uuid.NewV7(): nil} {
		err := db.InTenant(t.Context(), id, func(tx pgx.Tx) error {
			got, err := slugs(t.Context(), tx)
			if err != nil {
				return err
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("tenant %s sees %v, want %v", id, got, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(t.Context(), `SELECT count(*) FROM tenants WHERE id = $1`, b.String()).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Error("tenant A found tenant B by its ID")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoTenantMeansNoData(t *testing.T) {
	d := migrated(t)
	a := d.addTenant(t, "tenant-a")
	db := d.app(t, 4)
	// The pool must not hand the tenant of one request to the next one.
	single := d.app(t, 1)
	for _, fail := range []error{nil, errors.New("rolled back")} {
		if err := single.InTenant(t.Context(), a, func(pgx.Tx) error { return fail }); !errors.Is(err, fail) {
			t.Fatal(err)
		}
		if got, err := single.CurrentTenant(t.Context()); err != nil || got != nil {
			t.Errorf("tenant after the transaction: %v, %v", got, err)
		}
	}

	called := false
	err := db.InTenant(t.Context(), uuid.UUID{}, func(pgx.Tx) error { called = true; return nil })
	if !errors.Is(err, postgres.ErrNoTenant) || called {
		t.Fatalf("got %v, called %v", err, called)
	}

	// The same connection before, during and after a tenant transaction.
	raw := openSQL(t, d.urlFor("dms_app"))
	raw.SetMaxOpenConns(1)
	count := func(want int, when string, q interface {
		QueryRow(string, ...any) *sql.Row
	}) {
		var n int
		if err := q.QueryRow(`SELECT count(*) FROM tenants`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s: %d rows, want %d", when, n, want)
		}
	}
	count(0, "before", raw)
	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`SELECT set_config('app.tenant_id', $1, true)`, a.String()); err != nil {
		t.Fatal(err)
	}
	count(1, "during", tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	count(0, "after", raw)
}

func TestTenantDoesNotLeakBetweenParallelRequests(t *testing.T) {
	d := migrated(t)
	ids := map[string]uuid.UUID{}
	for i := range 4 {
		slug := fmt.Sprintf("tenant-%d", i)
		ids[slug] = d.addTenant(t, slug)
	}
	db := d.app(t, 3)
	var wg sync.WaitGroup
	for range 25 {
		for slug, id := range ids {
			wg.Go(func() {
				err := db.InTenant(t.Context(), id, func(tx pgx.Tx) error {
					got, err := slugs(t.Context(), tx)
					if err == nil && (len(got) != 1 || got[0] != slug) {
						t.Errorf("%s sees %v", slug, got)
					}
					return err
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
}

func TestPrivilegedRolesAreRefused(t *testing.T) {
	d := migrated(t)
	for _, role := range []string{"dms_owner", "postgres"} {
		db, err := postgres.Open(t.Context(), d.urlFor(role))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Ping(t.Context()); !errors.Is(err, postgres.ErrPrivilegedRole) {
			t.Errorf("%s: got %v", role, err)
		}
		db.Close()
	}
	if err := d.app(t, 4).Ping(t.Context()); err != nil {
		t.Errorf("dms_app: %v", err)
	}
}

// Guards every future migration: a new table without protection fails here.
func TestEveryTableHasRowLevelSecurity(t *testing.T) {
	d := migrated(t)
	rows, err := d.owner.Query(`
		SELECT c.relname FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p') AND c.relname <> 'goose_db_version'
		  AND (NOT c.relrowsecurity OR NOT EXISTS (SELECT FROM pg_policy p WHERE p.polrelid = c.oid))`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		t.Errorf("table %s has no row level security policy", table)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestAppRoleCannotChangeTenantsOrSchema(t *testing.T) {
	d := migrated(t)
	a := d.addTenant(t, "tenant-a")
	db := d.app(t, 4)
	for _, stmt := range []string{
		`UPDATE tenants SET status = 'active'`,
		`DELETE FROM tenants`,
		`INSERT INTO tenants (id, slug, name) VALUES (gen_random_uuid(), 'x', 'x')`,
		`ALTER TABLE tenants DISABLE ROW LEVEL SECURITY`,
		`CREATE TABLE evil (id int)`,
		`SET ROLE dms_owner`,
	} {
		err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), stmt)
			return err
		})
		if err == nil {
			t.Errorf("allowed: %s", stmt)
		}
	}
}

func TestOpenWorksWhileDatabaseIsDown(t *testing.T) {
	db, err := postgres.Open(t.Context(), "postgres://dms_app:pw@127.0.0.1:1/dms")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if db.Ping(ctx) == nil {
		t.Fatal("expected an error")
	}
}
