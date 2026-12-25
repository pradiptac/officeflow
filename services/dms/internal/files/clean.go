package files

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
)

const (
	contentTime    = "24 hours" // to deliver the content of a started upload
	quarantineTime = "30 days"  // for infected files
	perRound       = 50         // of each kind and tenant, so that one tenant cannot stop the others
)

func (w *Worker) cleanRegularly(ctx context.Context) {
	var swept time.Time
	for ctx.Err() == nil {
		w.Clean(ctx)
		if time.Since(swept) > time.Hour {
			if err := w.Sweep(ctx); err == nil {
				swept = time.Now()
			} else if ctx.Err() == nil {
				w.log.WarnContext(ctx, "staging was not swept", "error", err)
			}
		}
		pause(ctx, time.Minute)
	}
}

// Clean ends uploads that nobody finished and removes what is no longer needed. It can be
// repeated, and run by several workers at once.
func (w *Worker) Clean(ctx context.Context) {
	tenants, err := w.db.TenantsWithFiles(ctx)
	if err != nil {
		w.log.WarnContext(ctx, "nothing was cleaned", "error", err)
		return
	}
	for _, tenant := range tenants {
		if err := errors.Join(w.expire(ctx, tenant), w.cleanStaging(ctx, tenant), w.cleanStorage(ctx, tenant)); err != nil && ctx.Err() == nil {
			w.log.WarnContext(ctx, "a tenant was not cleaned completely", "tenant_id", tenant, "error", err)
		}
	}
}

func (w *Worker) expire(ctx context.Context, tenant uuid.UUID) error {
	return w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE uploads SET state = 'expired', updated_at = now()
			WHERE tenant_id = $1 AND state = 'waiting' AND created_at < now() - interval '`+contentTime+`'`, tenant)
		return err
	})
}

func (w *Worker) cleanStaging(ctx context.Context, tenant uuid.UUID) error {
	type entry struct {
		ID         uuid.UUID
		State, Key string
	}
	var entries []entry
	err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, state, staging_key FROM uploads
			WHERE tenant_id = $1 AND staging_key IS NOT NULL AND state <> 'checking'
				AND (state <> 'infected' OR updated_at < now() - interval '`+quarantineTime+`')
			ORDER BY updated_at LIMIT $2`, tenant, perRound)
		if err != nil {
			return err
		}
		entries, err = pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
		return err
	})
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.State == infected {
			err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
				return audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: audit.System, Action: "upload.quarantine_ended", ResourceType: "upload", ResourceID: e.ID.String()})
			})
			if err != nil {
				return err
			}
		}
		w.clearStaging(ctx, tenant, e.ID, e.Key)
	}
	return nil
}

// cleanStorage moves files of failed tries to the trash of OpenCloud. What cannot be
// removed is tried again and shown to the operator by "tenantctl problems".
func (w *Worker) cleanStorage(ctx context.Context, tenant uuid.UUID) error {
	type leftover struct {
		ID                            uuid.UUID
		Folder, Slug, Endpoint, Space string
	}
	var leftovers []leftover
	err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		// From here on no worker can register these files any more.
		rows, err := tx.Query(ctx, `
			UPDATE storage_attempts a SET outcome = 'removing'
			FROM tenants t, file_platforms p
			WHERE t.id = a.tenant_id AND p.tenant_id = a.tenant_id AND a.tenant_id = $1 AND a.id IN (
				SELECT id FROM storage_attempts
				WHERE tenant_id = $1 AND outcome IN ('open', 'removing') AND created_at < now() - $2::interval AND next_try_at <= now()
				ORDER BY next_try_at LIMIT $3 FOR UPDATE SKIP LOCKED)
			RETURNING a.id, a.folder, t.slug, p.endpoint, p.space_id`, tenant, w.times.Leftover, perRound)
		if err != nil {
			return err
		}
		leftovers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[leftover])
		return err
	})
	if err != nil {
		return err
	}
	for _, l := range leftovers {
		err := w.platforms.client(l.Slug, l.Endpoint).TrashByName(ctx, l.Space, l.Folder, l.ID.String())
		set := `outcome = 'removed'`
		if err != nil && !errors.Is(err, opencloud.ErrNotFound) { // not found: the try had failed before it stored anything
			set = `tries = tries + 1, next_try_at = now() + least(interval '1 minute' * 2 ^ least(tries, 20), interval '1 day')`
			w.log.WarnContext(ctx, "a file of a failed try cannot be removed", "tenant_id", tenant, "attempt_id", l.ID, "error", err)
		}
		err = w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE storage_attempts SET `+set+` WHERE tenant_id = $1 AND id = $2 AND outcome = 'removing'`, tenant, l.ID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Sweep removes content from the staging area that belongs to no upload. This happens
// when the API stops between receiving a file and noting it.
func (w *Worker) Sweep(ctx context.Context) error {
	return w.staging.Each(ctx, "", func(key string, stored time.Time) error {
		if time.Since(stored) < w.times.Leftover || strings.HasPrefix(key, staging.Pages) { // package render cares for those
			return nil
		}
		name, _, _ := strings.Cut(key, "/")
		tenant, err := uuid.Parse(name)
		if err != nil {
			w.log.WarnContext(ctx, "something unknown is in the staging area", "key", key)
			return nil
		}
		known := true
		err = w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM uploads WHERE tenant_id = $1 AND staging_key = $2)`, tenant, key).Scan(&known)
		})
		if err != nil || known {
			return err
		}
		return w.staging.Remove(ctx, key)
	})
}
