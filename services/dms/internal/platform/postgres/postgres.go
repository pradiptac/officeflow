// Package postgres gives access to the DMS database with enforced tenant context.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoTenant is returned when tenant data is requested without a tenant.
var ErrNoTenant = errors.New("no tenant given")

// ErrPrivilegedRole is returned when the database role could bypass Row Level Security.
var ErrPrivilegedRole = errors.New("database role can bypass row level security")

// DB does not expose the connection pool. Tenant data is reachable only through InTenant.
type DB struct{ pool *pgxpool.Pool }

// Open prepares a pool. It does not need the database to be up. Every new
// connection is refused if its role could bypass Row Level Security.
func Open(ctx context.Context, url string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("database URL is not valid") // the original error can show parts of it
	}
	// Compiling a query takes PostgreSQL up to three seconds, and running ours a few milliseconds (ADR-046).
	cfg.ConnConfig.RuntimeParams["jit"] = "off"
	cfg.ConnConfig.RuntimeParams["dms.knows"] = "shared" // the newest kind of messages, see migration 28
	cfg.AfterConnect = refusePrivilegedRole
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	return &DB{pool}, nil
}

// Close waits for running queries and closes all connections.
func (db *DB) Close() { db.pool.Close() }

// Ping checks that the database answers.
func (db *DB) Ping(ctx context.Context) error { return db.pool.Ping(ctx) }

// Connections says how many are in use, idle, and possible at most.
func (db *DB) Connections() map[string]float64 {
	s := db.pool.Stat()
	return map[string]float64{"used": float64(s.AcquiredConns()), "idle": float64(s.IdleConns()), "most": float64(s.MaxConns())}
}

// InTenant runs fn in a transaction that sees only the rows of one tenant.
// The caller must have checked that the user belongs to that tenant.
func (db *DB) InTenant(ctx context.Context, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	if tenant == (uuid.UUID{}) {
		return ErrNoTenant
	}
	return pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := Enter(ctx, tx, tenant); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Enter lets a transaction see one tenant from now on, and no longer another one. It is only
// for the administration of the platform, where one change can concern many tenants.
func Enter(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	// The setting ends with the transaction, so it cannot leak through the pool.
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
		return fmt.Errorf("set tenant: %w", err)
	}
	return nil
}

// InPlatform runs fn in a transaction that belongs to no tenant. Only the administration of the
// platform sees something there: its own tables, and tenants without their data.
func (db *DB) InPlatform(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db.pool, fn)
}

// FindActiveTenant looks up a tenant by its exact short name, before anybody has
// logged in. Unknown and suspended tenants give ErrNoTenant.
func (db *DB) FindActiveTenant(ctx context.Context, slug string) (id uuid.UUID, name string, err error) {
	err = db.pool.QueryRow(ctx, `SELECT id, name FROM find_active_tenant($1)`, slug).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, "", ErrNoTenant
	}
	if err != nil {
		return uuid.UUID{}, "", fmt.Errorf("find tenant: %w", err)
	}
	return id, name, nil
}

// TenantsWithFiles returns the IDs of all tenants that can store files. Only the worker may ask.
func (db *DB) TenantsWithFiles(ctx context.Context) ([]uuid.UUID, error) {
	return db.tenants(ctx, `SELECT tenants_with_files()`)
}

// TenantsDueForCheck returns those whose files must be compared with OpenCloud now, the
// longest due first. Only the worker may ask.
func (db *DB) TenantsDueForCheck(ctx context.Context) ([]uuid.UUID, error) {
	return db.tenants(ctx, `SELECT tenants_due_for_check()`)
}

func (db *DB) tenants(ctx context.Context, query string) ([]uuid.UUID, error) {
	rows, err := db.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ClaimUpload reserves the next upload that needs work, of any tenant. Only the worker may
// ask. It returns pgx.ErrNoRows if there is nothing to do.
func (db *DB) ClaimUpload(ctx context.Context, lease uuid.UUID, duration time.Duration, perTenant int) (tenant, upload uuid.UUID, err error) {
	err = db.pool.QueryRow(ctx, `SELECT tenant, upload FROM claim_upload($1, $2, $3)`, lease, duration, perTenant).Scan(&tenant, &upload)
	return tenant, upload, err
}

// Timer belongs to a step of a workflow.
type Timer struct{ Tenant, Instance, Step uuid.UUID }

// DueTimers returns up to most timers that have ended, of all tenants, the oldest first.
// Only the worker may ask.
func (db *DB) DueTimers(ctx context.Context, most int) ([]Timer, error) {
	rows, err := db.pool.Query(ctx, `SELECT tenant, instance, step FROM workflow_timers_due($1)`, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Timer])
}

// Email belongs to a message that a person should get, or has a code for a visitor. Address
// and code must not be logged.
type Email struct {
	Tenant           uuid.UUID
	Slug, TenantName string
	ID               uuid.UUID // of the message or of the code
	Attempt          int
	Address          string
	Code             []byte // encrypted; nil for messages
}

// EmailsDue tells whether an email of any tenant can be sent now. Only the worker may ask.
func (db *DB) EmailsDue(ctx context.Context) (due bool, err error) {
	return due, db.pool.QueryRow(ctx, `SELECT external_link_codes_due() OR notification_emails_due()`).Scan(&due)
}

// ClaimEmail reserves the next email, if possible of another tenant than the last one. Codes
// come first, because somebody waits for them. Only the worker may ask. It returns pgx.ErrNoRows if there is nothing to do.
func (db *DB) ClaimEmail(ctx context.Context, last uuid.UUID, lease time.Duration) (e Email, err error) {
	err = db.pool.QueryRow(ctx, `SELECT tenant, slug, tenant_name, id, attempt, address, code FROM claim_external_link_code($1, $2)`, last, lease).
		Scan(&e.Tenant, &e.Slug, &e.TenantName, &e.ID, &e.Attempt, &e.Address, &e.Code)
	if !errors.Is(err, pgx.ErrNoRows) {
		return e, err
	}
	return e, db.pool.QueryRow(ctx, `SELECT tenant, slug, tenant_name, notification, attempt, address FROM claim_notification_email($1, $2)`, last, lease).
		Scan(&e.Tenant, &e.Slug, &e.TenantName, &e.ID, &e.Attempt, &e.Address)
}

// ClaimSearchEntries reserves up to most documents of one tenant whose entries in the search
// index must be written, if possible of another tenant than the last one. Only the worker may ask.
func (db *DB) ClaimSearchEntries(ctx context.Context, last uuid.UUID, most int, lease time.Duration) (tenant uuid.UUID, documents []uuid.UUID, err error) {
	rows, err := db.pool.Query(ctx, `SELECT tenant, document FROM claim_search_entries($1, $2, $3)`, last, most, lease)
	if err != nil {
		return tenant, nil, err
	}
	var id uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&tenant, &id}, func() error { documents = append(documents, id); return nil })
	return tenant, documents, err
}

// ClaimSearchCheck reserves the next tenant whose search index must be compared with the
// database. Only the worker may ask. It returns pgx.ErrNoRows if there is nothing to do.
func (db *DB) ClaimSearchCheck(ctx context.Context, format int, lease time.Duration) (tenant uuid.UUID, err error) {
	return tenant, db.pool.QueryRow(ctx, `SELECT t FROM claim_search_check($1, $2) t WHERE t IS NOT NULL`, format, lease).Scan(&tenant)
}

// ClaimFileText reserves the next file whose text must be read, if possible of another tenant
// than the last one. Only the worker may ask. It returns pgx.ErrNoRows if there is nothing to do.
func (db *DB) ClaimFileText(ctx context.Context, last, lease uuid.UUID, duration time.Duration) (tenant, file uuid.UUID, err error) {
	err = db.pool.QueryRow(ctx, `SELECT tenant, file FROM claim_file_text($1, $2, $3)`, last, lease, duration).Scan(&tenant, &file)
	return tenant, file, err
}

// ClaimFilePages reserves the next file whose pages must be drawn, if possible of another tenant
// than the last one. Only the worker may ask. It returns pgx.ErrNoRows if there is nothing to do.
func (db *DB) ClaimFilePages(ctx context.Context, last, lease uuid.UUID, duration time.Duration) (tenant, file uuid.UUID, err error) {
	err = db.pool.QueryRow(ctx, `SELECT tenant, file FROM claim_file_pages($1, $2, $3)`, last, lease, duration).Scan(&tenant, &file)
	return tenant, file, err
}

// Violates tells whether a statement failed because of the named constraint or index.
func Violates(err error, constraint string) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.ConstraintName == constraint
}

// StillReferenced tells whether a row could not be deleted because others need it.
func StillReferenced(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.Code == "23503" // foreign_key_violation
}

func refusePrivilegedRole(ctx context.Context, conn *pgx.Conn) error {
	var privileged bool
	err := conn.QueryRow(ctx, `
		SELECT r.rolsuper OR r.rolbypassrls OR EXISTS (
			SELECT FROM pg_class c
			WHERE c.relnamespace = 'public'::regnamespace AND pg_has_role(current_user, c.relowner, 'MEMBER'))
		FROM pg_roles r WHERE r.rolname = current_user`).Scan(&privileged)
	if err != nil {
		return fmt.Errorf("check database role: %w", err)
	}
	if privileged {
		return ErrPrivilegedRole
	}
	return nil
}

// Destruction is a document that has to be destroyed (Begun: whose files are gone already).
type Destruction struct {
	Tenant, Request, Document uuid.UUID
	Begun                     bool
}

// DestructionsDue returns documents of all active tenants whose destruction is due.
func (db *DB) DestructionsDue(ctx context.Context, most int) ([]Destruction, error) {
	rows, err := db.pool.Query(ctx, `SELECT tenant, request, document, begun FROM destructions_due($1)`, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Destruction])
}

// ClaimFileDestruction reserves the next file to destroy; pgx.ErrNoRows: there is none.
func (db *DB) ClaimFileDestruction(ctx context.Context, last uuid.UUID, lease time.Duration) (tenant, file uuid.UUID, attempt int, err error) {
	err = db.pool.QueryRow(ctx, `SELECT tenant, file, attempt FROM claim_file_destruction($1, $2)`, last, lease).Scan(&tenant, &file, &attempt)
	return tenant, file, attempt, err
}
