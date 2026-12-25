package provisioning

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
)

// SetLimits changes how much a tenant can store. A quota below what is stored already
// deletes nothing; it only stops further uploads.
func (s *Service) SetLimits(ctx context.Context, slug string, quotaGB, maxFileMB int64) error {
	if quotaGB < 0 || quotaGB > 1<<20 || maxFileMB < 1 || maxFileMB > 1024 {
		return errors.New("the quota must be 0 to 1048576 GB, the largest file 1 to 1024 MB")
	}
	return s.changePlatform(ctx, slug, "files.limits_changed", map[string]any{"quota_gb": quotaGB, "max_file_mb": maxFileMB},
		`quota = $2, max_file_size = $3, updated_at = now()`, quotaGB<<30, maxFileMB<<20)
}

// CheckNow lets the worker compare the files of a tenant within a minute, instead of the
// next time in its daily plan.
func (s *Service) CheckNow(ctx context.Context, slug string) error {
	return s.changePlatform(ctx, slug, "files.check_requested", nil, `check_due_at = now()`)
}

// Reindex lets the worker write the search index of a tenant again within a minute.
// People can go on searching meanwhile.
func (s *Service) Reindex(ctx context.Context, slug string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO search_checks (tenant_id, format, due_at) SELECT id, 0, now() FROM tenants WHERE slug = $1
			ON CONFLICT (tenant_id) DO UPDATE SET format = 0, due_at = now() RETURNING tenant_id`, slug).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s", slug)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: audit.Operator, Action: "search.reindex_requested", ResourceType: "tenant", ResourceID: tenant.String()})
	})
}

// Reread lets the worker try all files of a tenant again whose text could not be read.
func (s *Service) Reread(ctx context.Context, slug string) (files int64, err error) {
	return files, pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM tenants WHERE slug = $1`, slug).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s", slug)
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE file_texts SET state = 'waiting', attempts = 0, next_try_at = now() WHERE tenant_id = $1 AND state = 'failed'`, tenant)
		if err != nil {
			return err
		}
		files = tag.RowsAffected()
		return audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: audit.Operator, Action: "files.reread_requested", ResourceType: "tenant", ResourceID: tenant.String(),
			Details: map[string]any{"files": files}})
	})
}

func (s *Service) changePlatform(ctx context.Context, slug, action string, details map[string]any, set string, args ...any) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE file_platforms SET `+set+` WHERE tenant_id = (SELECT id FROM tenants WHERE slug = $1) RETURNING tenant_id`,
			append([]any{slug}, args...)...).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s with files", slug)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: audit.Operator, Action: action, ResourceType: "tenant", ResourceID: tenant.String(), Details: details})
	})
}
