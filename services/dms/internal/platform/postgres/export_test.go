package postgres

import "context"

// CurrentTenant shows what a query outside InTenant would find on a pooled connection.
func (db *DB) CurrentTenant(ctx context.Context) (tenant *string, err error) {
	err = db.pool.QueryRow(ctx, `SELECT current_tenant_id()::text`).Scan(&tenant)
	return tenant, err
}
