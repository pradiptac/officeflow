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
// deletes nothing; it only stops further uploads. The limit for people stays.
func (s *Service) SetLimits(ctx context.Context, slug string, quotaGB, maxFileMB int64) error {
	return s.in(ctx, slug, func(tx pgx.Tx, tenant uuid.UUID) error {
		limits := tenants.Limits{QuotaGB: quotaGB, MaxFileMB: maxFileMB}
		if err := tenants.Lock(ctx, tx, tenant); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT most_people FROM tenants WHERE id = $1`, tenant).Scan(&limits.MostPeople); err != nil {
			return err
		}
		return tenants.SetLimits(ctx, tx, tenant, s.Actor, limits)
	})
}

// in runs f in one transaction for the tenant with this short name.
func (s *Service) in(ctx context.Context, slug string, f func(pgx.Tx, uuid.UUID) error) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var tenant uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM tenants WHERE slug = $1`, slug).Scan(&tenant)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s", slug)
		}
		if err != nil {
			return err
		}
		return f(tx, tenant)
	})
}

// Subscribe gives a tenant a plan by its name, or none if the name is empty. An empty last day means
// that the end is open. The number for invoices stays, and with the same plan also limits of its own.
func (s *Service) Subscribe(ctx context.Context, slug, plan, lastDay string) error {
	return s.in(ctx, slug, func(tx pgx.Tx, tenant uuid.UUID) error {
		var want tenants.Subscription
		if lastDay != "" {
			want.EndsOn = &lastDay
		}
		if plan != "" {
			var id uuid.UUID
			err := tx.QueryRow(ctx, `SELECT id FROM plans WHERE lower(name) = lower($1)`, plan).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("there is no plan %q", plan)
			}
			if err != nil {
				return err
			}
			want.PlanID = &id
		}
		err := tx.QueryRow(ctx, `SELECT reference, own_limits AND plan_id IS NOT DISTINCT FROM $2 FROM tenant_subscriptions WHERE tenant_id = $1`, tenant, want.PlanID).Scan(&want.Reference, &want.OwnLimits)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return tenants.Subscribe(ctx, tx, tenant, s.Actor, want)
	})
}

// Plans lists all plans.
func (s *Service) Plans(ctx context.Context) (plans []tenants.Plan, err error) {
	return plans, pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		plans, err = tenants.Plans(ctx, tx)
		return err
	})
}

// Usage is the use of each day of a month, such as 2026-12, as CSV.
func (s *Service) Usage(ctx context.Context, month string) (table []byte, err error) {
	first, err := tenants.ParseMonth(month)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		table, err = tenants.UsageTable(ctx, tx, first)
		return err
	})
	return table, err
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
		return s.record(ctx, tx, tenant, "files.check_requested", nil)
	})
}

// CheckAll does the same for all tenants with files, and returns how many there are.
func (s *Service) CheckAll(ctx context.Context) (int, error) {
	var slugs []string
	rows, err := s.DB.Query(ctx, `SELECT t.slug FROM file_platforms p JOIN tenants t ON t.id = p.tenant_id ORDER BY t.slug`)
	if err == nil {
		slugs, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		return 0, err
	}
	for _, slug := range slugs {
		if err := s.CheckNow(ctx, slug); err != nil {
			return 0, err
		}
	}
	return len(slugs), nil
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
		return s.record(ctx, tx, tenant, "search.reindex_requested", nil)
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
		return s.record(ctx, tx, tenant, "files.reread_requested", map[string]any{"files": files})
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
		return platformlog.Write(ctx, tx, platformlog.Event{Tenant: tenant, Actor: s.Actor, Action: "file.destruction_confirmed", ResourceType: "file", ResourceID: id.String()})
	})
}
