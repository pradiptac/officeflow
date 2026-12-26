package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

const (
	destroyLease = 5 * time.Minute // more than destroying one file can take
	destroyTime  = 4 * time.Minute
)

// Destroyer destroys the content of files whose document is gone (ADR-033). It never decides
// that by itself: the database gives it only files of documents that were destroyed after an
// approval.
type Destroyer struct {
	db        *postgres.DB
	platforms *Platforms
	log       *slog.Logger
}

// NewDestroyer needs a database connection with the role dms_worker, and NewDestroyers.
func NewDestroyer(db *postgres.DB, platforms *Platforms, log *slog.Logger) *Destroyer {
	return &Destroyer{db, platforms, log}
}

// Look destroys everything that is due.
func (d *Destroyer) Look(ctx context.Context) error {
	var last uuid.UUID
	for ctx.Err() == nil {
		tenant, file, attempt, err := d.db.ClaimFileDestruction(ctx, last, destroyLease)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		last = tenant
		if err := d.destroy(ctx, tenant, file, attempt); err != nil {
			return err
		}
	}
	return ctx.Err()
}

var (
	errLeftovers = errors.New("something else has to be removed first")
	// OpenCloud can lose track of content without removing it. Then only an operator can find
	// out, and a certificate must not say that it is gone.
	errUnsure = errors.New("OpenCloud did not confirm that the content is gone")
)

// destroy returns an error only if the database has a problem.
func (d *Destroyer) destroy(ctx context.Context, tenant, file uuid.UUID, attempt int) error {
	work, cancel := context.WithTimeout(ctx, destroyTime)
	defer cancel()
	err := d.content(work, tenant, file)
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	return d.db.InTenant(end, tenant, func(tx pgx.Tx) error {
		if err == nil {
			_, err := tx.Exec(end, `SELECT forget_file($1)`, file)
			return err
		}
		wait, problem := fmt.Sprintf("%d seconds", min(30<<min(attempt-1, 20), 24*60*60)), err.Error()
		switch {
		case errors.Is(err, errUnsure):
			wait = "infinity"
			d.log.ErrorContext(ctx, "an operator has to find out whether a file is gone", "tenant_id", tenant, "file_id", file)
		case errors.Is(err, errLeftovers):
			wait, problem = "30 seconds", ""
		default:
			d.log.WarnContext(ctx, "a file could not be destroyed yet", "tenant_id", tenant, "file_id", file, "error", err)
		}
		_, err := tx.Exec(end, `UPDATE file_destructions SET next_try_at = now() + $4::interval, problem = left($3, 500) WHERE tenant_id = $1 AND file_id = $2`, tenant, file, problem, wait)
		return err
	})
}

// content destroys the content of a file, and copies that failed tries left behind.
func (d *Destroyer) content(ctx context.Context, tenant, file uuid.UUID) error {
	var external, slug, endpoint, space string
	var asked, waits bool
	var copies []string
	if err := d.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT f.external_id, t.slug, p.endpoint, p.space_id, x.asked_at IS NOT NULL,
				u.staging_key IS NOT NULL OR EXISTS (SELECT FROM file_pages g WHERE g.tenant_id = $1 AND g.file_id = $2)
					OR EXISTS (SELECT FROM storage_attempts a WHERE a.tenant_id = $1 AND a.upload_id = u.id AND a.outcome IN ('open', 'removing')),
				ARRAY (SELECT a.folder || '/' || a.id FROM storage_attempts a WHERE a.tenant_id = $1 AND a.upload_id = u.id AND a.outcome = 'removed')
			FROM file_destructions x JOIN files f ON f.tenant_id = x.tenant_id AND f.id = x.file_id
			JOIN tenants t ON t.id = f.tenant_id JOIN file_platforms p ON p.tenant_id = f.tenant_id AND p.id = f.platform_id
			JOIN uploads u ON u.tenant_id = f.tenant_id AND u.file_id = f.id
			WHERE x.tenant_id = $1 AND x.file_id = $2`, tenant, file).Scan(&external, &slug, &endpoint, &space, &asked, &waits, &copies)
	}); err != nil {
		return err
	}
	if waits { // the programs that clean up do it within minutes
		return errLeftovers
	}
	client := d.platforms.client(slug, endpoint)
	if len(copies) > 0 {
		trash, err := client.ListTrash(ctx, space)
		if err != nil {
			return err
		}
		for _, t := range trash {
			if slices.Contains(copies, t.Path) {
				if err := purge(ctx, client, space, t.ID); err != nil {
					return fmt.Errorf("a copy of a failed try: %w", err)
				}
			}
		}
	}
	if !asked {
		// OpenCloud forgets a file before it removes the content, so the storage must answer now.
		content, err := client.Open(ctx, external, 0)
		if err == nil {
			_, err = content.Read(make([]byte, 1))
			_ = content.Close()
			if errors.Is(err, io.EOF) { // an empty file
				err = nil
			}
		}
		if err != nil && !errors.Is(err, opencloud.ErrNotFound) { // it may be in the trash already
			return err
		}
		if err := d.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE file_destructions SET asked_at = now() WHERE tenant_id = $1 AND file_id = $2`, tenant, file)
			return err
		}); err != nil {
			return err
		}
	}
	if err := client.Trash(ctx, external); err != nil && !errors.Is(err, opencloud.ErrNotFound) {
		return err
	}
	return purge(ctx, client, space, external)
}

func purge(ctx context.Context, client *opencloud.Client, space, id string) error {
	err := client.Purge(ctx, id)
	if err == nil {
		return nil
	}
	// As long as the file is in the trash, nothing has happened and it can be tried again.
	trash, listErr := client.ListTrash(ctx, space)
	if listErr != nil { // the next try finds out
		return errors.Join(err, listErr)
	}
	if slices.ContainsFunc(trash, func(t opencloud.Trashed) bool { return t.ID == id }) {
		return err
	}
	return errors.Join(errUnsure, err)
}
