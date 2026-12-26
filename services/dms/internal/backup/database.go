package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Database is the server with the databases dms and keycloak.
type Database struct{ address *url.URL }

// NewDatabase takes the address of the database dms.
func NewDatabase(address string) (Database, error) {
	u, err := url.Parse(address)
	if err != nil || u.User == nil {
		return Database{}, errors.New("the address of the database is not valid") // the original error can show parts of it
	}
	return Database{u}, nil
}

func (d Database) url(name string) string {
	u := *d.address
	u.Path = "/" + name
	return u.String()
}

// Connect opens one of the databases.
func (d Database) Connect(ctx context.Context, name string) (*pgx.Conn, error) {
	db, err := pgx.Connect(ctx, d.url(name))
	if err != nil {
		return nil, fmt.Errorf("the database %s cannot be reached", name) // the original error can show parts of the address
	}
	return db, nil
}

// run starts a program of PostgreSQL. The password is not visible in the list of processes.
func (d Database) run(ctx context.Context, database string, in io.Reader, out io.Writer, program string, args ...string) error {
	password, _ := d.address.User.Password()
	port := d.address.Port()
	if port == "" {
		port = "5432"
	}
	var problem strings.Builder
	c := exec.CommandContext(ctx, program, args...) //nolint:gosec // only called below
	c.Env = append(os.Environ(), "PGHOST="+d.address.Hostname(), "PGPORT="+port, "PGUSER="+d.address.User.Username(), "PGPASSWORD="+password,
		"PGDATABASE="+database, "PGSSLMODE="+d.address.Query().Get("sslmode"), "PGCONNECT_TIMEOUT=10")
	if trusted := d.address.Query().Get("sslrootcert"); trusted != "" { // otherwise PGSSLROOTCERT of this program counts
		c.Env = append(c.Env, "PGSSLROOTCERT="+trusted)
	}
	c.Stdin, c.Stdout, c.Stderr = in, out, &problem
	if err := c.Run(); err != nil {
		text := problem.String()
		return fmt.Errorf("%s: %w: %s", program, err, strings.TrimSpace(text[:min(len(text), 2000)]))
	}
	return nil
}

// Dump writes a database as it is at this moment.
func (d Database) Dump(ctx context.Context, name string, w io.Writer) error {
	return d.run(ctx, name, nil, w, "pg_dump", "--format=custom", "--no-password")
}

// Load fills an empty database with a dump, or leaves it empty.
func (d Database) Load(ctx context.Context, name string, dump io.Reader) error {
	db, err := d.Connect(ctx, name)
	if err != nil {
		return err
	}
	var tables int
	err = db.QueryRow(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'`).Scan(&tables)
	if err := errors.Join(err, db.Close(ctx)); err != nil {
		return err
	}
	if tables > 0 {
		return fmt.Errorf("the database %s is not empty; a restore never overwrites", name)
	}
	return d.run(ctx, name, dump, nil, "pg_restore", "--dbname="+name, "--single-transaction", "--exit-on-error", "--no-password")
}

// ForgetLogins ends all sessions in Keycloak. Those that were ended after the backup must not
// come back. Keycloak must not run.
func (d Database) ForgetLogins(ctx context.Context) error {
	db, err := d.Connect(ctx, "keycloak")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close(context.WithoutCancel(ctx)) }()
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		for _, table := range []string{"offline_client_session", "offline_user_session"} {
			if _, err := tx.Exec(ctx, "DELETE FROM "+table); err != nil {
				return err
			}
		}
		return nil
	})
}
