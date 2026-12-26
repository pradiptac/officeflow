package backup_test

import (
	"strings"
	"testing"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
)

// The role can read what it copies, also the data of all tenants, but it cannot change it.
func TestRoleForBackups(t *testing.T) {
	db := testdb.Migrated(t)
	a, b := db.AddTenant(t, "a"), db.AddTenant(t, "b")
	for _, tenant := range []uuid.UUID{a, b} {
		db.Exec(t, `INSERT INTO users (tenant_id, id, email) VALUES ($1, $2, 'a@a.example')`, tenant.String(), uuid.NewV7().String())
	}
	c := testdb.Connect(t, db.URL("dms_backup"))
	var n int
	if err := c.QueryRow(`SELECT count(*) FROM users`).Scan(&n); err != nil || n != 2 {
		t.Error(n, err)
	}
	rows, err := c.Query(`SELECT c.oid::regclass::text FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
		AND (has_table_privilege(c.oid, 'INSERT, UPDATE, DELETE, TRUNCATE') OR has_any_column_privilege(c.oid, 'INSERT, UPDATE')) ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var can []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		can = append(can, name)
	}
	if rows.Err() != nil || strings.Join(can, " ") != "audit_copies backups destruction_notes" {
		t.Errorf("the role can write into %v, %v", can, rows.Err())
	}
	for _, f := range []string{"destroy_document(uuid, uuid)", "forget_file(uuid)"} {
		var may bool
		if err := c.QueryRow(`SELECT has_function_privilege($1, 'EXECUTE')`, f).Scan(&may); err != nil || may {
			t.Error(f, may, err)
		}
	}
}
