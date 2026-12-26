package provisioning

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

// SetLimits changes how much a tenant can store. A quota below what is stored already
// deletes nothing; it only stops further uploads.
func (s *Service) SetLimits(ctx context.Context, slug string, quotaGB, maxFileMB int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM tenants WHERE slug = $1`, slug).Scan(&tenant); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		err := tenants.SetLimits(ctx, tx, tenant, platformlog.Command, quotaGB, maxFileMB)
		if errors.Is(err, tenants.ErrNoFiles) {
			return fmt.Errorf("there is no tenant %s with files", slug)
		}
		if errors.Is(err, tenants.ErrLimits) {
			return errors.New("the quota must be 0 to 1048576 GB, the largest file 1 to 1024 MB")
		}
		return err
	})
}

// CheckNow lets the worker compare the files of a tenant within a minute, instead of the
// next time in its daily plan.
func (s *Service) CheckNow(ctx context.Context, slug string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE file_platforms SET check_due_at = now() WHERE tenant_id = (SELECT id FROM tenants WHERE slug = $1) RETURNING tenant_id`, slug).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s with files", slug)
		}
		if err != nil {
			return err
		}
		return record(ctx, tx, tenant, "files.check_requested", nil)
	})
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
		return record(ctx, tx, tenant, "search.reindex_requested", nil)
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
		return record(ctx, tx, tenant, "files.reread_requested", map[string]any{"files": files})
	})
}

// ConfirmDestroyed notes that an operator has made sure that the content of a file is gone,
// after OpenCloud did not say so. Then the certificate of the document can be completed.
func (s *Service) ConfirmDestroyed(ctx context.Context, slug, file string) error {
	id, err := uuid.Parse(file)
	if err != nil {
		return errors.New("this is not the ID of a file")
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `SELECT x.tenant_id FROM file_destructions x JOIN tenants t ON t.id = x.tenant_id WHERE t.slug = $1 AND x.file_id = $2 AND x.next_try_at = 'infinity'`, slug, id).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("tenant %s has no such file that waits for this", slug)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT forget_file($1)`, id); err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Tenant: tenant, Actor: platformlog.Command, Action: "file.destruction_confirmed", ResourceType: "file", ResourceID: id.String()})
	})
}
