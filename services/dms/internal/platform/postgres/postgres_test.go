package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/migrations"
)

func slugs(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT slug FROM tenants`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func TestMigrationsUpDownUp(t *testing.T) {
	d := testdb.Empty(t)
	p, err := migrations.NewProvider(d.Owner)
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
	d := testdb.Empty(t)
	var total int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			n, err := migrations.Up(t.Context(), d.Owner)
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
	if err := d.Owner.QueryRow(`SELECT count(*) FROM goose_db_version WHERE version_id > 0`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if total != want || want == 0 {
		t.Fatalf("applied %d times, want %d", total, want)
	}
}

func TestTenantSeesOnlyItself(t *testing.T) {
	d := testdb.Migrated(t)
	a, b := d.AddTenant(t, "tenant-a"), d.AddTenant(t, "tenant-b")
	// One connection, so every transaction reuses the one before it.
	db := d.App(t, 1)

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
	d := testdb.Migrated(t)
	a := d.AddTenant(t, "tenant-a")
	db := d.App(t, 4)
	// The pool must not hand the tenant of one request to the next one.
	single := d.App(t, 1)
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
	raw := testdb.Connect(t, d.URL("dms_app"))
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
	d := testdb.Migrated(t)
	ids := map[string]uuid.UUID{}
	for i := range 4 {
		slug := fmt.Sprintf("tenant-%d", i)
		ids[slug] = d.AddTenant(t, slug)
	}
	db := d.App(t, 3)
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
	d := testdb.Migrated(t)
	for _, role := range []string{"dms_owner", "postgres"} {
		db, err := postgres.Open(t.Context(), d.URL(role))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Ping(t.Context()); !errors.Is(err, postgres.ErrPrivilegedRole) {
			t.Errorf("%s: got %v", role, err)
		}
		db.Close()
	}
	if err := d.App(t, 4).Ping(t.Context()); err != nil {
		t.Errorf("dms_app: %v", err)
	}
}

// Guards every future migration: a new table without protection fails here.
func TestEveryTableHasRowLevelSecurity(t *testing.T) {
	d := testdb.Migrated(t)
	rows, err := d.Owner.Query(`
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
	d := testdb.Migrated(t)
	a := d.AddTenant(t, "tenant-a")
	db := d.App(t, 4)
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

func TestFindActiveTenant(t *testing.T) {
	d := testdb.Migrated(t)
	a := d.AddTenant(t, "tenant-a")
	d.AddTenant(t, "tenant-b")
	d.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE slug = 'tenant-b'`)
	db := d.App(t, 1)
	if id, name, err := db.FindActiveTenant(t.Context(), "tenant-a"); err != nil || id != a || name != "tenant-a" {
		t.Errorf("got %s %q, %v", id, name, err)
	}
	for _, slug := range []string{"tenant-b", "nothing", "tenant-_", "%", ""} {
		if _, _, err := db.FindActiveTenant(t.Context(), slug); !errors.Is(err, postgres.ErrNoTenant) {
			t.Errorf("%q: got %v", slug, err)
		}
	}
}

// For every table with a tenant: rows of another tenant cannot be read, changed, removed or added.
func TestOtherTenantIsOutOfReachInEveryTable(t *testing.T) {
	d := testdb.Migrated(t)
	a, b := d.AddTenant(t, "tenant-a"), d.AddTenant(t, "tenant-b")
	user := uuid.NewV7()
	d.Exec(t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $2, 'b@example.org')`, user.String(), b.String())
	d.Exec(t, `INSERT INTO identity_links (tenant_id, issuer, subject, user_id) VALUES ($1, 'i', 's', $2)`, b.String(), user.String())
	d.Exec(t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($2, $1, $2, sha256('x'), 'x', now(), now())`, b.String(), user.String())
	d.Exec(t, `INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id)
		VALUES ($2, $1, 'system', 'user.login', 'r', '1', 'success', '')`, b.String(), user.String())

	for _, insert := range []string{
		`INSERT INTO departments (id, tenant_id, name) VALUES ($2, $1, 'd')`,
		`INSERT INTO department_members (tenant_id, department_id, user_id) VALUES ($1, $2, $2)`,
		`INSERT INTO groups (id, tenant_id, name) VALUES ($2, $1, 'g')`,
		`INSERT INTO group_members (tenant_id, group_id, user_id) VALUES ($1, $2, $2)`,
		`INSERT INTO roles (id, tenant_id, name) VALUES ($2, $1, 'r')`,
		`INSERT INTO role_permissions (tenant_id, role_id, permission) VALUES ($1, $2, 'p')`,
		`INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($2, $1, $2, $2)`,
		`INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($2, $1, 'http://files', 's')`,
		`INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($2, $1, $2, 'f', 1, sha256('x'), 't')`,
		`INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size) VALUES ($2, $1, $2, 'k', 'n', 1)`,
		`INSERT INTO storage_attempts (id, tenant_id, upload_id, folder) VALUES ($2, $1, $2, 'f')`,
		`INSERT INTO storage_checks (id, tenant_id, started_at, compared, read_back, error) VALUES ($2, $1, now(), 0, 0, '')`,
		`INSERT INTO storage_findings (id, tenant_id, kind, external_id, path, file_id, check_id) VALUES ($2, $1, 'missing', 'f', 'p', $2, $2)`,
		`INSERT INTO document_settings SELECT tenant_id, 'B', '{sequence}', 'UTC', 1 FROM users WHERE tenant_id = $1 AND id = $2`,
		`INSERT INTO document_counters SELECT tenant_id, '#', 1 FROM users WHERE tenant_id = $1 AND id = $2`,
		`WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by) VALUES ($2, $1, '1', 't', 'internal', $2, $2))
			INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) VALUES ($1, $2, 1, $2, 'n', $2)`,
		`INSERT INTO document_requests VALUES ($1, $2, $2, 'n', NULL, '', 't', '', 'internal', NULL, $2)`,
		`INSERT INTO folders (id, tenant_id, owner_id, name) VALUES ($2, $1, $2, 'f')`,
		`INSERT INTO document_templates (id, tenant_id, name, draft) VALUES ($2, $1, 't', '{}')`,
		`INSERT INTO document_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $2, 1, '{}', $2)`,
		`INSERT INTO tags (id, tenant_id) VALUES ($2, $1)`,
		`INSERT INTO tag_names (tenant_id, tag_id, name, main) VALUES ($1, $2, 't', true)`,
		`INSERT INTO document_tags (tenant_id, document_id, tag_id) VALUES ($1, $2, $2)`,
		`INSERT INTO document_shares (id, tenant_id, document_id, user_id, can_edit, created_by) VALUES ($2, $1, $2, $2, false, $2)`,
		`INSERT INTO workflow_templates (id, tenant_id, name, draft) VALUES ($2, $1, 'w', '{}')`,
		`INSERT INTO workflow_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $2, 1, '{}', $2)`,
		`INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, started_by) VALUES ($2, $1, $2, $2, 1, 1, $2)`,
		`INSERT INTO workflow_steps (id, tenant_id, instance_id, round, key, name, type) VALUES ($2, $1, $2, 1, 's', 'S', 'approval')`,
		`INSERT INTO workflow_tasks (id, tenant_id, instance_id, step_id, kind, user_id, for_user_id, position, state) VALUES ($2, $1, $2, $2, 'approve', $2, $2, 0, 'open')`,
		`INSERT INTO workflow_events (id, tenant_id, instance_id, kind) VALUES ($2, $1, $2, 'started')`,
		`INSERT INTO workflow_timers (tenant_id, step_id, instance_id, fires_at) VALUES ($1, $2, $2, now())`,
		`INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, instance_id) VALUES ($2, $1, $2, 'finished', $2, $2)`,
		`INSERT INTO notification_emails (tenant_id, notification_id) VALUES ($1, $2)`,
		`INSERT INTO notification_preferences (tenant_id, user_id, email_tasks, email_results) VALUES ($1, $2, true, true)`,
		`INSERT INTO document_comments (id, tenant_id, document_id, version, text, author_id) VALUES ($2, $1, $2, 1, 'secret', $2)`,
		`INSERT INTO retention_policies (id, tenant_id, name, starts, counts_from) VALUES ($2, $1, 'r', 'registered', 'day')`,
		`INSERT INTO document_retention (tenant_id, document_id, policy_id) VALUES ($1, $2, $2)`,
		`INSERT INTO legal_holds (id, tenant_id, name, reason, created_by) VALUES ($2, $1, 'h', 'r', $2)`,
		`INSERT INTO legal_hold_documents (id, tenant_id, hold_id, document_id, added_by) VALUES ($2, $1, $2, $2, $2)`,
		`INSERT INTO destruction_requests (id, tenant_id, reason, requested_by) VALUES ($2, $1, 'r', $2)`,
		`INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at) VALUES ($1, $2, $2, '1', 't', now())`,
		`INSERT INTO file_destructions (tenant_id, file_id, request_id, document_id) VALUES ($1, $2, $2, $2)`,
		`WITH deputy AS (INSERT INTO users (id, tenant_id, email) VALUES (gen_random_uuid(), $1, 'deputy@example.org') RETURNING id)
			INSERT INTO absences (tenant_id, user_id, deputy_id, first_day, last_day) SELECT $1, $2, id, now(), now() FROM deputy`,
		`INSERT INTO external_link_settings (tenant_id) SELECT tenant_id FROM users WHERE tenant_id = $1 AND id = $2`,
		`INSERT INTO external_links (id, tenant_id, document_id, token_hash, expires_at, created_by) VALUES ($2, $1, $2, sha256('x'), now(), $2)`,
		`INSERT INTO external_link_visits (id, tenant_id, link_id, token_hash, expires_at) VALUES ($2, $1, $2, sha256('x'), now())`,
		`INSERT INTO external_link_codes (id, tenant_id, link_id, address, code, expires_at, state) VALUES ($2, $1, $2, 'x@example.org', 'x', now(), 'waiting')`,
		`INSERT INTO file_pages (tenant_id, file_id) SELECT tenant_id, id FROM files WHERE tenant_id = $1 AND $2::uuid IS NOT NULL`,
		`INSERT INTO file_page_views (tenant_id, viewer, file_id) SELECT tenant_id, $2, id FROM files WHERE tenant_id = $1`,
		`INSERT INTO search_checks (tenant_id, format, due_at) SELECT tenant_id, 0, now() FROM users WHERE tenant_id = $1 AND id = $2`,
		`INSERT INTO platform_logs (id, tenant_id, actor_kind, action, outcome, request_id) VALUES ($2, $1, 'command', 'tenant.created', 'success', '')`,
		`INSERT INTO tenant_setups (tenant_id, todo) SELECT tenant_id, '{login}' FROM users WHERE tenant_id = $1 AND id = $2`,
		`WITH p AS (INSERT INTO plans (id, name, quota_gb, max_file_mb) VALUES ($2, 'p', 1, 1) RETURNING id) INSERT INTO tenant_subscriptions (tenant_id, plan_id) SELECT $1, id FROM p`,
		`INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people) SELECT tenant_id, now(), 1, 1, 1 FROM users WHERE tenant_id = $1 AND id = $2`,
		`INSERT INTO platform_alerts (id, kind, tenant_id) SELECT gen_random_uuid(), 'text_failed', tenant_id FROM users WHERE tenant_id = $1 AND id = $2`,
		`INSERT INTO platform_problems (tenant_id, kind, count, since) SELECT tenant_id, 'text_failed', 1, now() FROM users WHERE tenant_id = $1 AND id = $2`,
	} {
		d.Exec(t, insert, b.String(), user.String())
	}

	rows, err := d.Owner.Query(`SELECT table_name FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name = 'tenant_id'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	roles, tables := []*postgres.DB{d.App(t, 2), d.As(t, "dms_worker", 2)}, 0
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		tables++
		if d.Count(t, `SELECT count(*) FROM `+table) == 0 {
			t.Errorf("%s: this test has no row for it, add one", table)
		}
		for _, db := range roles {
			for _, stmt := range []string{
				`SELECT 1 FROM ` + table,
				`UPDATE ` + table + ` SET tenant_id = current_tenant_id()`,
				`DELETE FROM ` + table,
			} {
				err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
					tag, err := tx.Exec(t.Context(), stmt)
					if err == nil && tag.RowsAffected() != 0 {
						t.Errorf("tenant A reached %d rows of tenant B: %s", tag.RowsAffected(), stmt)
					}
					return nil // a refused statement is fine too
				})
				if err != nil && !errors.Is(err, pgx.ErrTxCommitRollback) {
					t.Fatal(err)
				}
			}
		}
	}
	if err := rows.Err(); err != nil || tables < 55 {
		t.Fatalf("%d tables, %v", tables, err)
	}
	err = roles[0].InTenant(t.Context(), a, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO users (id, tenant_id, email) VALUES ($1, $2, 'x@example.org')`, uuid.NewV7().String(), b.String())
		return err
	})
	if err == nil {
		t.Error("tenant A added a user to tenant B")
	}
}

// Each program can do only what its work needs.
func TestRolesOfAPIAndWorker(t *testing.T) {
	d := testdb.Migrated(t)
	a := d.AddTenant(t, "tenant-a")
	id := a.String()
	d.Exec(t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`, id)
	d.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, 'http://files', 's')`, id)
	d.Exec(t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1, $1, $1, 'f', 1, sha256('x'), 't')`, id)
	d.Exec(t, `INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size) VALUES ($1, $1, $1, 'k', 'n', 1)`, id)
	d.Exec(t, `WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by) VALUES ($1, $1, '1', 't', 'internal', $1, $1))
		INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) VALUES ($1, $1, 1, $1, 'n', $1)`, id)
	d.Exec(t, `INSERT INTO document_counters VALUES ($1, '#', 1)`, id)
	d.Exec(t, `INSERT INTO workflow_templates (id, tenant_id, name, draft) VALUES ($1, $1, 'w', '{}')`, id)
	d.Exec(t, `INSERT INTO workflow_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $1, 1, '{}', $1)`, id)
	d.Exec(t, `INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, started_by) VALUES ($1, $1, $1, $1, 1, 1, $1)`, id)
	d.Exec(t, `INSERT INTO workflow_steps (id, tenant_id, instance_id, round, key, name, type) VALUES ($1, $1, $1, 1, 's', 'S', 'approval')`, id)
	d.Exec(t, `INSERT INTO workflow_tasks (id, tenant_id, instance_id, step_id, kind, user_id, for_user_id, position, state) VALUES ($1, $1, $1, $1, 'approve', $1, $1, 0, 'open')`, id)
	d.Exec(t, `INSERT INTO workflow_events (id, tenant_id, instance_id, kind) VALUES ($1, $1, $1, 'started')`, id)
	d.Exec(t, `INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, instance_id) VALUES ($1, $1, $1, 'finished', $1, $1)`, id)
	d.Exec(t, `INSERT INTO notification_emails (tenant_id, notification_id) VALUES ($1, $1)`, id)
	d.Exec(t, `INSERT INTO document_comments (id, tenant_id, document_id, version, text, author_id) VALUES ($1, $1, $1, 1, 'secret', $1)`, id)
	d.Exec(t, `INSERT INTO retention_policies (id, tenant_id, name, starts, counts_from) VALUES ($1, $1, 'r', 'registered', 'day')`, id)
	d.Exec(t, `INSERT INTO document_retention (tenant_id, document_id, policy_id) VALUES ($1, $1, $1)`, id)
	d.Exec(t, `INSERT INTO legal_holds (id, tenant_id, name, reason, created_by) VALUES ($1, $1, 'h', 'r', $1)`, id)
	d.Exec(t, `INSERT INTO legal_hold_documents (id, tenant_id, hold_id, document_id, added_by) VALUES ($1, $1, $1, $1, $1)`, id)
	d.Exec(t, `INSERT INTO search_checks VALUES ($1, 0, now())`, id)
	d.Exec(t, `INSERT INTO external_links (id, tenant_id, document_id, token_hash, expires_at, created_by) VALUES ($1, $1, $1, sha256('x'), now(), $1)`, id)
	d.Exec(t, `INSERT INTO external_link_visits (id, tenant_id, link_id, token_hash, expires_at) VALUES ($1, $1, $1, sha256('x'), now())`, id)
	d.Exec(t, `INSERT INTO external_link_codes (id, tenant_id, link_id, address, code, expires_at, state) VALUES ($1, $1, $1, 'x@example.org', 'x', now(), 'waiting')`, id)
	d.Exec(t, `INSERT INTO file_pages (tenant_id, file_id) VALUES ($1, $1)`, id)
	d.Exec(t, `INSERT INTO file_page_views (tenant_id, viewer, file_id) VALUES ($1, $1, $1)`, id)
	d.Exec(t, `INSERT INTO destruction_requests (id, tenant_id, reason, requested_by) VALUES ($1, $1, 'r', $1)`, id)
	d.Exec(t, `INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at) VALUES ($1, $1, $1, '1', 't', now())`, id)
	d.Exec(t, `INSERT INTO file_destructions (tenant_id, file_id, request_id, document_id) VALUES ($1, $1, $1, $1)`, id)
	for role, statements := range map[string][]string{
		"dms_app": {
			`UPDATE uploads SET state = 'stored'`,
			`UPDATE uploads SET state = 'stored', file_id = id`,
			`INSERT INTO files SELECT gen_random_uuid(), tenant_id, platform_id, 'g', size, sha256, media_type FROM files`,
			`UPDATE files SET sha256 = sha256('y')`,
			`DELETE FROM uploads`,
			`SELECT * FROM storage_attempts`,
			`UPDATE file_platforms SET endpoint = 'http://evil'`,
			`UPDATE file_platforms SET quota = 1`, `UPDATE file_platforms SET check_due_at = now()`,
			`UPDATE storage_usage SET bytes = 0`, `UPDATE storage_findings SET resolved_at = now()`,
			`SELECT * FROM file_verifications`,
			`UPDATE folders SET department_id = id`, `UPDATE folders SET owner_id = id`, `UPDATE documents SET number = '2'`, `UPDATE documents SET created_by = owner_id`, `DELETE FROM documents`,
			`UPDATE document_versions SET name = 'x'`, `DELETE FROM document_versions`, `DELETE FROM document_counters`, `UPDATE document_counters SET series = 'x'`,
			`SELECT * FROM claim_upload(gen_random_uuid(), interval '1 hour', 1)`,
			`SELECT tenants_with_files()`, `SELECT tenants_due_for_check()`, `SELECT * FROM workflow_timers_due(1)`,
			`UPDATE workflow_template_versions SET definition = '[]'`, `DELETE FROM workflow_template_versions`,
			`UPDATE workflow_instances SET template_version = 2`, `UPDATE workflow_instances SET document_id = id`, `DELETE FROM workflow_instances`,
			`UPDATE workflow_steps SET key = 'x'`, `DELETE FROM workflow_steps`,
			`UPDATE workflow_tasks SET user_id = for_user_id`, `UPDATE workflow_tasks SET for_user_id = user_id`, `DELETE FROM workflow_tasks`,
			`UPDATE workflow_events SET kind = 'x'`, `DELETE FROM workflow_events`,
			`UPDATE notifications SET user_id = id`, `DELETE FROM notifications`, `SELECT * FROM notification_emails`, `UPDATE notification_emails SET state = 'waiting'`,
			`SELECT notification_emails_due()`, `SELECT * FROM claim_notification_email(gen_random_uuid(), interval '1 hour')`,
			`UPDATE document_comments SET author_id = id`, `UPDATE document_comments SET version = 2`, `UPDATE document_comments SET created_at = now()`, `DELETE FROM document_comments`,
			`DELETE FROM retention_policies`, `UPDATE document_retention SET document_id = policy_id`, `DELETE FROM legal_holds`, `UPDATE legal_holds SET reason = 'x'`, `UPDATE legal_holds SET name = 'x'`,
			`DELETE FROM legal_hold_documents`, `UPDATE legal_hold_documents SET document_id = hold_id`, `UPDATE legal_hold_documents SET added_by = document_id`,
			`SELECT destroy_document(gen_random_uuid(), gen_random_uuid())`, `SELECT forget_file(gen_random_uuid())`, `SELECT finish_destruction(gen_random_uuid(), gen_random_uuid(), 1)`,
			`SELECT * FROM destructions_due(1)`, `SELECT * FROM claim_file_destruction(gen_random_uuid(), interval '1 hour')`, `SELECT * FROM file_destructions`,
			`DELETE FROM destruction_requests`, `DELETE FROM destruction_items`, `UPDATE destruction_requests SET requested_by = id`, `UPDATE destruction_requests SET reason = 'x'`,
			`UPDATE destruction_requests SET state = 'approved', approved_by = requested_by, approved_at = now(), due_at = now()`, `UPDATE destruction_requests SET state = 'approved'`,
			`UPDATE destruction_items SET state = 'destroying'`, `UPDATE destruction_items SET state = 'destroyed', ended_at = now()`, `UPDATE destruction_items SET document_id = gen_random_uuid()`, `UPDATE destruction_items SET number = '2'`,
			`UPDATE document_retention SET reminded_for = now()`,
			`SELECT * FROM search_entries`, `UPDATE search_entries SET wanted = 9`, `DELETE FROM search_entries`, `SELECT * FROM search_checks`,
			`SELECT * FROM file_texts`, `SELECT text FROM file_texts`, `UPDATE file_texts SET state = 'read'`, `UPDATE file_texts SET text = 'x'`, `DELETE FROM file_texts`, `SELECT * FROM claim_file_text(gen_random_uuid(), gen_random_uuid(), interval '1 hour')`,
			`UPDATE external_links SET expires_at = now()`, `UPDATE external_links SET emails = '{}'`, `UPDATE external_links SET password = NULL`, `UPDATE external_links SET version = 1`,
			`UPDATE external_links SET max_loads = NULL`, `DELETE FROM external_links`, `DELETE FROM external_link_visits`, `UPDATE external_link_visits SET email = 'x'`, `UPDATE external_link_visits SET expires_at = now()`,
			`UPDATE external_link_codes SET address = 'y'`, `UPDATE external_link_codes SET state = 'sent'`, `SELECT external_link_codes_due()`, `SELECT * FROM claim_external_link_code(gen_random_uuid(), interval '1 hour')`,
			`UPDATE external_links SET can_download = true`, `UPDATE file_pages SET pages = 1`, `UPDATE file_pages SET file_id = gen_random_uuid()`, `UPDATE file_pages SET lease = NULL`, `INSERT INTO file_pages SELECT * FROM file_pages`,
			`DELETE FROM file_pages`, `DELETE FROM file_page_views`, `UPDATE file_page_views SET viewer = gen_random_uuid()`, `SELECT * FROM claim_file_pages(gen_random_uuid(), gen_random_uuid(), interval '1 hour')`,
			`SELECT * FROM claim_search_entries(gen_random_uuid(), 1, interval '1 hour')`, `SELECT claim_search_check(1, interval '1 hour')`,
		},
		"dms_worker": {
			`SELECT * FROM users`, `SELECT * FROM sessions`, `SELECT * FROM audit_logs`,
			`UPDATE files SET sha256 = sha256('y')`,
			`DELETE FROM files`,
			`UPDATE file_platforms SET endpoint = 'http://evil'`, `UPDATE file_platforms SET quota = 1`,
			`SELECT * FROM folders`, `UPDATE documents SET folder_id = NULL`, `UPDATE documents SET title = 'x'`, `UPDATE documents SET owner_id = id`, `UPDATE documents SET deleted_at = now()`, `DELETE FROM documents`,
			`UPDATE document_versions SET name = 'x'`, `UPDATE document_settings SET company_code = 'X'`, `UPDATE departments SET name = 'x'`,
			`SELECT email FROM users`, `UPDATE users SET status = 'active'`, `DELETE FROM role_grants`, `DELETE FROM group_members`,
			`UPDATE workflow_template_versions SET definition = '[]'`, `SELECT * FROM workflow_templates`, `DELETE FROM workflow_events`, `UPDATE workflow_events SET kind = 'x'`,
			`INSERT INTO workflow_instances SELECT * FROM workflow_instances`, `UPDATE workflow_tasks SET user_id = for_user_id`, `DELETE FROM absences`,
			`UPDATE retention_policies SET amount = NULL`, `UPDATE document_retention SET policy_id = document_id`, `DELETE FROM document_retention`, `SELECT * FROM legal_holds`, `SELECT * FROM legal_hold_documents`,
			`INSERT INTO destruction_requests SELECT * FROM destruction_requests`, `UPDATE destruction_requests SET due_at = now()`, `UPDATE destruction_requests SET state = 'approved'`, `UPDATE destruction_items SET state = 'waiting'`,
			`DELETE FROM file_destructions`, `UPDATE file_destructions SET file_id = gen_random_uuid()`, `INSERT INTO file_destructions SELECT * FROM file_destructions`,
			`SELECT * FROM storage_usage`, `DELETE FROM storage_findings`, `DELETE FROM storage_checks`,
			`SELECT * FROM find_active_tenant('tenant-a')`,
			`UPDATE notifications SET read_at = now()`, `DELETE FROM notifications`, `DELETE FROM notification_emails`, `UPDATE notification_emails SET attempts = 0`,
			`UPDATE notification_preferences SET email_tasks = true`, `UPDATE notification_preferences SET email_shares = false`, `UPDATE document_shares SET can_edit = true`, `INSERT INTO document_shares SELECT * FROM document_shares`,
			`DELETE FROM search_entries`, `INSERT INTO search_entries SELECT * FROM search_entries`, `DELETE FROM search_checks`, `UPDATE tag_names SET name = 'x'`,
			`SELECT * FROM external_links`, `SELECT * FROM external_link_visits`, `SELECT address FROM external_link_codes`, `SELECT code FROM external_link_codes`, `DELETE FROM external_link_codes`,
			`UPDATE external_link_codes SET guesses = 0`,
			`INSERT INTO file_pages (tenant_id, file_id) VALUES (current_tenant_id(), gen_random_uuid())`, `UPDATE file_pages SET used_at = now()`, `INSERT INTO file_page_views SELECT * FROM file_page_views`, `UPDATE file_page_views SET noted_at = now()`,
			`UPDATE document_shares SET can_download = true`, `UPDATE document_shares SET can_comment = true`,
			`SELECT text FROM document_comments`, `UPDATE document_comments SET text = 'x'`, `INSERT INTO document_comments SELECT * FROM document_comments`, `DELETE FROM document_comments`,
			`DELETE FROM file_texts`, `INSERT INTO file_texts SELECT * FROM file_texts`, `UPDATE file_texts SET file_id = gen_random_uuid()`, `UPDATE document_settings SET text_languages = '{deu}'`,
		},
	} {
		db := d.As(t, role, 1)
		for _, stmt := range statements {
			err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), stmt)
				return err
			})
			if err == nil {
				t.Errorf("%s may: %s", role, stmt)
			}
		}
	}
}

// The administration of the platform sees tenants from the outside and works on one at a time.
func TestRoleOfThePlatform(t *testing.T) {
	d := testdb.Migrated(t)
	a, b := d.AddTenant(t, "tenant-a"), d.AddTenant(t, "tenant-b")
	for _, id := range []string{a.String(), b.String()} {
		d.Exec(t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`, id)
		d.Exec(t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at) VALUES ($1::uuid, $1::uuid, $1::uuid, sha256($1::text::bytea), 'x', now(), now())`, id)
		d.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1::uuid, $1::uuid, 'http://files', $1::text)`, id)
		d.Exec(t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1::uuid, $1::uuid, $1::uuid, $1::text, 1, sha256('x'), 't')`, id)
		d.Exec(t, `INSERT INTO tenant_setups (tenant_id, todo) VALUES ($1, '{}')`, id)
		d.Exec(t, `INSERT INTO plans (id, name, quota_gb, max_file_mb) VALUES ($1::uuid, $1::text, 1, 1)`, id)
		d.Exec(t, `INSERT INTO tenant_subscriptions (tenant_id, plan_id) VALUES ($1, $1)`, id)
		d.Exec(t, `INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people) VALUES ($1, now(), 1, 1, 1)`, id)
	}
	d.Exec(t, `INSERT INTO platform_programs (program, instance, status, services) VALUES ('api', 'a', 'ok', '{}'), ('platform', 'a', 'ok', '{}')`)
	d.Exec(t, `INSERT INTO operators (id, email, subject) VALUES ($1, 'o@example.org', 's')`, a.String())
	d.Exec(t, `INSERT INTO platform_logs (id, actor_kind, action, outcome, request_id) VALUES ($1, 'command', 'tenant.created', 'success', '')`, a.String())
	db := d.As(t, "dms_platform", 1)

	// Every table: it can read only what is listed here.
	may := map[string]bool{"tenants": true, "storage_usage": true, "operators": true, "operator_sessions": true, "platform_logs": true,
		"tenant_setups": true, "platform_problems": true, "platform_programs": true, "plans": true, "tenant_subscriptions": true, "tenant_usage_daily": true,
		"backups": true, "destruction_notes": true, "platform_queues": true, "platform_alerts": true, "platform_watch": true,
		"audit_seals": true, "audit_state": true, "audit_findings": true, "audit_copies": true}
	rows, err := d.Owner.Query(`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `SELECT * FROM `+table)
			return err
		})
		if (err == nil) != may[table] {
			t.Errorf("reading %s: %v", table, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	for stmt, want := range map[string]int64{ // rows, -1: not allowed
		`UPDATE tenants SET status = 'suspended'`: 1, // only tenant A
		`UPDATE file_platforms SET quota = 1`:     1,
		`DELETE FROM sessions`:                    1,
		`SELECT quota FROM file_platforms`:        2,
		`UPDATE tenants SET name = 'x'`:           1,
		`UPDATE tenants SET slug = 'x'`:           -1,
		`DELETE FROM tenants`:                     -1,
		`INSERT INTO tenants (id, slug, name) VALUES (gen_random_uuid(), 'x', 'x')`:                               -1,
		`UPDATE file_platforms SET endpoint = 'http://evil'`:                                                      -1,
		`INSERT INTO tenants (id, slug, name, status) VALUES (current_tenant_id(), 'x', 'x', 'active')`:           -1,
		`INSERT INTO tenants (id, slug, name) VALUES (current_tenant_id(), 'x', 'x')`:                             -1, // exists
		`UPDATE tenants SET status = 'provisioning'`:                                                              -1, // would let the platform put an administrator into it
		`UPDATE tenant_setups SET todo = '{invitation}'`:                                                          1,
		`UPDATE tenant_setups SET lease = gen_random_uuid()`:                                                      -1,
		`UPDATE tenant_setups SET tenant_id = tenant_id`:                                                          -1,
		`DELETE FROM tenant_setups`:                                                                               -1,
		`UPDATE tenants SET most_people = 1`:                                                                      1,
		`UPDATE tenant_setups SET quota_gb = 1`:                                                                   1,
		`UPDATE tenant_subscriptions SET own_limits = true`:                                                       1,
		`DELETE FROM tenant_subscriptions`:                                                                        1,
		`INSERT INTO tenant_subscriptions (tenant_id, plan_id) SELECT id, id FROM tenants ON CONFLICT DO NOTHING`: -1, // also for tenant B
		`DELETE FROM plans`:                                                                 -1,
		`UPDATE tenant_usage_daily SET stored = 0`:                                          -1, // nobody changes what was measured
		`DELETE FROM tenant_usage_daily`:                                                    -1,
		`UPDATE platform_queues SET waiting = 0`:                                            -1,
		`UPDATE platform_alerts SET kind = 'slow'`:                                          -1,
		`DELETE FROM platform_watch`:                                                        -1,
		`UPDATE platform_watch SET looked_at = now()`:                                       1,
		`DELETE FROM platform_problems`:                                                     -1,
		`UPDATE platform_programs SET status = 'degraded'`:                                  1, // only of itself
		`SELECT endpoint FROM file_platforms`:                                               -1,
		`SELECT token_hash FROM sessions`:                                                   -1,
		`INSERT INTO sessions SELECT * FROM sessions`:                                       -1,
		`SELECT count(*) FROM users`:                                                        -1,
		`INSERT INTO operators (id, email, subject) VALUES (gen_random_uuid(), 'x@y', 'x')`: -1,
		`UPDATE operators SET active = true`:                                                -1,
		`UPDATE operators SET subject = 'x'`:                                                -1,
		`DELETE FROM operators`:                                                             -1,
		`UPDATE platform_logs SET action = 'x'`:                                             -1,
		`DELETE FROM platform_logs`:                                                         -1,
		`SELECT * FROM find_active_tenant('tenant-a')`:                                      -1,
		`SELECT tenants_with_files()`:                                                       -1,
		`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id) SELECT gen_random_uuid(), id, 'operator', 'tenant.activated', 'tenant', '', 'success', '' FROM tenants`:       -1, // also for tenant B
		`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id) VALUES (gen_random_uuid(), current_tenant_id(), 'operator', 'tenant.activated', 'tenant', '', 'success', '')`: 1,
	} {
		got := int64(-1)
		_ = db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
			if tag, err := tx.Exec(t.Context(), stmt); err == nil {
				got = tag.RowsAffected()
			}
			return errors.New("undo")
		})
		if got != want {
			t.Errorf("%s: %d, want %d", stmt, got, want)
		}
	}
	// And the programs for tenants cannot reach the platform.
	for _, role := range []string{"dms_app", "dms_worker"} {
		for _, table := range []string{"operators", "operator_sessions", "platform_logs", "tenant_setups", "platform_problems", "platform_queues", "platform_alerts", "platform_watch", "plans", "tenant_subscriptions", "tenant_usage_daily"} {
			err := d.As(t, role, 1).InTenant(t.Context(), a, func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), `SELECT FROM `+table)
				return err
			})
			if err == nil {
				t.Errorf("%s reads %s", role, table)
			}
		}
	}
}

func TestAuditLogCannotBeChanged(t *testing.T) {
	d := testdb.Migrated(t)
	a := d.AddTenant(t, "tenant-a")
	db := d.App(t, 1)
	for stmt, allowed := range map[string]bool{
		`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id)
			VALUES (gen_random_uuid(), current_tenant_id(), 'system', 'user.login', 'r', '1', 'success', '')`: true,
		`UPDATE audit_logs SET action = 'x'`: false,
		`DELETE FROM audit_logs`:             false,
		`TRUNCATE audit_logs`:                false,
	} {
		err := db.InTenant(t.Context(), a, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), stmt)
			return err
		})
		if (err == nil) != allowed {
			t.Errorf("%s: %v", stmt, err)
		}
	}
}

// Files from before the counter existed are counted when it is added.
func TestFilesFromBeforeAreCounted(t *testing.T) {
	d := testdb.Empty(t)
	p, err := migrations.NewProvider(d.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(t.Context(), 5); err != nil {
		t.Fatal(err)
	}
	id := d.AddTenant(t, "acme").String()
	d.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, 'http://files', 's')`, id)
	for _, size := range []int{5, 7} {
		d.Exec(t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type, stored_at) VALUES (gen_random_uuid(), $1, $1, $2, $3, sha256('x'), 't', now())`, id, fmt.Sprint(size), size)
	}
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `DELETE FROM files WHERE size = 5`)
	if n := d.Count(t, `SELECT count(*) FROM storage_usage s JOIN file_verifications v USING (tenant_id) WHERE s.files = 1 AND s.bytes = 7`); n != 1 {
		t.Error("the counter or the plan for reading does not know them")
	}
}
