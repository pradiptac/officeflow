// Package testdb gives tests a fresh database on the server started by scripts/test-services.sh.
package testdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/migrations"
)

// DB is one database. Owner is not subject to Row Level Security.
type DB struct {
	Owner *sql.DB
	base  *url.URL
	name  string
}

// Empty returns a database without tables.
func Empty(t *testing.T) DB {
	t.Helper()
	admin := os.Getenv("DMS_TEST_ADMIN_URL")
	if admin == "" {
		t.Fatal("DMS_TEST_ADMIN_URL is not set; run the tests with: make test-api")
	}
	base, err := url.Parse(admin)
	if err != nil {
		t.Fatal("DMS_TEST_ADMIN_URL is not valid")
	}
	d := DB{base: base, name: "test_" + uuid.NewV4().String()}
	server := Connect(t, admin)
	if _, err := server.Exec(fmt.Sprintf(`CREATE DATABASE %q OWNER dms_owner`, d.name)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := server.Exec(fmt.Sprintf(`DROP DATABASE %q WITH (FORCE)`, d.name)); err != nil {
			t.Error(err)
		}
	})
	d.Owner = Connect(t, d.URL("dms_owner"))
	return d
}

// Migrated returns a database with the current schema.
func Migrated(t *testing.T) DB {
	t.Helper()
	d := Empty(t)
	if _, err := migrations.Up(t.Context(), d.Owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.checkActions(t) })
	return d
}

// checkActions makes sure that people can read everything that was written into the logs.
func (d DB) checkActions(t *testing.T) {
	rows, err := d.Owner.Query(`SELECT DISTINCT action, true FROM audit_logs UNION SELECT action, false FROM platform_logs`)
	if err != nil { // the test has changed the schema
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var action string
		var tenants bool
		if err := rows.Scan(&action, &tenants); err != nil {
			t.Error(err)
		}
		if tenants && audit.Actions(action) == nil {
			t.Errorf("audit.Groups does not know %q", action)
		}
		if !tenants && !slices.Contains(platformlog.Actions, action) {
			t.Errorf("platformlog.Actions does not know %q", action)
		}
	}
	if err := rows.Err(); err != nil {
		t.Error(err)
	}
}

// URL returns the address for a role. The test server uses one password for all roles.
func (d DB) URL(role string) string {
	u := *d.base
	password, _ := d.base.User.Password()
	u.User = url.UserPassword(role, password)
	u.Path = "/" + d.name
	return u.String()
}

// Solr returns the address of the search index for one of its accounts. All tests share the
// index; that they do not disturb each other is a part of what they test.
func Solr(t *testing.T, account string) *url.URL {
	t.Helper()
	u, err := url.Parse(os.Getenv("DMS_TEST_SOLR_URL"))
	if err != nil || u.User == nil {
		t.Fatal("DMS_TEST_SOLR_URL is not set; run the tests with: make test-api")
	}
	password, _ := u.User.Password()
	u.User = url.UserPassword(account, password)
	return u
}

// Connect opens a plain connection that is closed after the test.
func Connect(t *testing.T, u string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// App opens the database the way the API does.
func (d DB) App(t *testing.T, maxConns int) *postgres.DB { return d.As(t, "dms_app", maxConns) }

// As opens the database with a role that is subject to Row Level Security.
func (d DB) As(t *testing.T, role string, maxConns int) *postgres.DB {
	t.Helper()
	u, err := url.Parse(d.URL(role))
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

// Exec runs a statement as the owner.
func (d DB) Exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := d.Owner.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// Count returns the result of a counting query, run as the owner.
func (d DB) Count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := d.Owner.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// AddTenant adds an active tenant.
func (d DB) AddTenant(t *testing.T, slug string) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	d.Exec(t, `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $2, 'active')`, id.String(), slug)
	return id
}
