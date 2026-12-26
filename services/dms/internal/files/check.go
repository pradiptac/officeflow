package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"runtime/debug"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

const (
	checkEvery    = "24 hours"
	checkAgain    = "1 hour"  // after one that could not be completed
	readEvery     = "30 days" // every file is read completely about this often
	maxFindings   = 1000      // then something is wrong in general, and more lines do not help
	maxReadErrors = 5
)

func (w *Worker) checkRegularly(ctx context.Context) {
	for ctx.Err() == nil {
		tenants, err := w.db.TenantsDueForCheck(ctx)
		for _, tenant := range tenants {
			_, e := w.Check(ctx, tenant)
			err = errors.Join(err, e)
		}
		if err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "storage was not checked", "error", err)
		}
		pause(ctx, 5*time.Second)
	}
}

// storageCheck is one run for one tenant.
type storageCheck struct {
	*Worker
	client             *opencloud.Client
	id, tenant         uuid.UUID
	space              string
	compared, readBack int64
	findings           int
}

// Check compares the files of a tenant with its OpenCloud, if it is time to do so. It
// reports differences and changes nothing in OpenCloud (ADR-011). An error is returned only
// if the DMS itself has a problem; one with OpenCloud is part of the report.
func (w *Worker) Check(ctx context.Context, tenant uuid.UUID) (ran bool, err error) {
	started, c := time.Now(), storageCheck{Worker: w, id: uuid.NewV7(), tenant: tenant}
	var slug, endpoint string
	err = w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE file_platforms p SET check_lease = $2, check_lease_until = now() + $3
			FROM tenants t WHERE t.id = p.tenant_id AND p.tenant_id = $1
				AND p.check_due_at <= now() AND (p.check_lease_until IS NULL OR p.check_lease_until <= now())
			RETURNING t.slug, p.endpoint, p.space_id`, tenant, c.id, w.times.Lease).Scan(&slug, &endpoint, &c.space)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.client = w.platforms.client(slug, endpoint)
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	done := w.keepLease(work, cancel, func(ctx context.Context) error { return c.plan(ctx, `check_lease_until = now() + $3`, w.times.Lease) })
	compareErr, readErr := c.run(work)
	lost := work.Err() != nil && ctx.Err() == nil
	cancel()
	<-done
	if ctx.Err() != nil { // the program ends; the next one starts again
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return true, c.plan(end, `check_lease = NULL, check_lease_until = NULL`)
	}
	if lost {
		return true, errLeaseLost
	}
	measure.Job(ctx, "storage_check", started, errors.Join(compareErr, readErr))
	problem, next := "", checkEvery
	if err := errors.Join(compareErr, readErr); err != nil {
		problem, next = err.Error(), checkAgain
		w.log.WarnContext(ctx, "storage check is not complete", "tenant_id", tenant, "error", err)
	}
	return true, w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		if err := c.planIn(ctx, tx, `check_lease = NULL, check_lease_until = NULL, check_due_at = now() + $3::interval`, next); err != nil {
			return err
		}
		if compareErr == nil {
			// Everything was looked at, so what was not seen again is solved.
			if _, err := tx.Exec(ctx, `UPDATE storage_findings SET resolved_at = now()
				WHERE tenant_id = $1 AND kind IN ('missing', 'unknown') AND resolved_at IS NULL AND check_id <> $2`, tenant, c.id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO storage_checks (id, tenant_id, started_at, compared, read_back, error) VALUES ($1, $2, $3, $4, $5, $6)`,
			c.id, tenant, started, c.compared, c.readBack, problem)
		return err
	})
}

// plan changes the plan of the tenant if this run still holds it.
func (c *storageCheck) plan(ctx context.Context, set string, args ...any) error {
	return c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error { return c.planIn(ctx, tx, set, args...) })
}

func (c *storageCheck) planIn(ctx context.Context, tx pgx.Tx, set string, args ...any) error {
	tag, err := tx.Exec(ctx, `UPDATE file_platforms SET `+set+` WHERE tenant_id = $1 AND check_lease = $2`, append([]any{c.tenant, c.id}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return errLeaseLost
	}
	return err
}

func (c *storageCheck) run(ctx context.Context) (compareErr, readErr error) {
	defer func() {
		if p := recover(); p != nil {
			compareErr = fmt.Errorf("crashed: %v\n%s", p, debug.Stack())
		}
	}()
	if err := c.compare(ctx); err != nil {
		return fmt.Errorf("compare: %w", err), nil
	}
	if err := c.readOldest(ctx); err != nil {
		return nil, fmt.Errorf("read back: %w", err)
	}
	return nil, nil
}

// known is a file name that the worker has used, with the registered file if there is one.
type known struct {
	Name     uuid.UUID
	Outcome  string
	File     *uuid.UUID
	External *string
	Size     *int64
}

// compare looks at every name on both sides.
func (c *storageCheck) compare(ctx context.Context) error {
	// If the whole space cannot be found, the reason is a wrong setting or a lost right.
	// Then nothing can be said about single files.
	root, err := c.client.List(ctx, c.space)
	if err != nil {
		return fmt.Errorf("the space with all files: %w", err)
	}
	folders := map[string]bool{} // true: exists in OpenCloud
	err = c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT folder FROM storage_attempts WHERE tenant_id = $1 AND outcome = 'used'`, c.tenant)
		if err != nil {
			return err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, name := range names {
			folders[name] = false
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, e := range root {
		if e.Folder {
			folders[e.Name] = true
		} else if err := c.report(ctx, "unknown", e.ID, e.Name, nil); err != nil {
			return err
		}
	}
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		if err := c.compareFolder(ctx, folder, folders[folder]); err != nil {
			return fmt.Errorf("folder %s: %w", folder, err)
		}
	}
	return nil
}

func (c *storageCheck) compareFolder(ctx context.Context, folder string, exists bool) error {
	var listed []opencloud.Entry
	var err error
	if exists {
		if listed, err = c.client.List(ctx, c.space, folder); err != nil {
			return err
		}
	}
	// The database is read after OpenCloud. The worker notes every name before it uses it,
	// so a file that is being stored right now cannot look unknown.
	var names []known
	err = c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT a.id, CASE WHEN x.file_id IS NULL THEN a.outcome ELSE 'removing' END, CASE WHEN x.file_id IS NULL THEN f.id END, f.external_id, f.size
			FROM storage_attempts a
			LEFT JOIN uploads u ON u.tenant_id = a.tenant_id AND u.id = a.upload_id AND a.outcome = 'used'
			LEFT JOIN files f ON f.tenant_id = u.tenant_id AND f.id = u.file_id
			LEFT JOIN file_destructions x ON x.tenant_id = f.tenant_id AND x.file_id = f.id
			WHERE a.tenant_id = $1 AND a.folder = $2`, c.tenant, folder)
		if err != nil {
			return err
		}
		names, err = pgx.CollectRows(rows, pgx.RowToStructByPos[known])
		return err
	})
	if err != nil {
		return err
	}
	expected, cleaning := map[string]known{}, map[string]bool{}
	for _, n := range names {
		if n.File != nil {
			expected[*n.External] = n
		} else if n.Outcome == "open" || n.Outcome == "removing" {
			cleaning[n.Name.String()] = true // Clean or Destroy takes care of it
		}
	}
	for _, e := range listed {
		path := folder + "/" + e.Name
		n, ok := expected[e.ID]
		switch {
		case ok && e.Size == *n.Size && !e.Folder:
			c.compared++
		case ok:
			err = c.report(ctx, "changed", e.ID, path, n.File)
		case !cleaning[e.Name]:
			err = c.unknown(ctx, e.ID, path)
		}
		if err != nil {
			return err
		}
		delete(expected, e.ID)
	}
	// Not in the list is not enough: the file may have been registered a moment ago, or
	// somebody has moved it. Only a clear answer about the file itself counts.
	for id, n := range expected {
		content, err := c.client.Open(ctx, id, 0)
		switch {
		case err == nil:
			_ = content.Close()
			c.compared++
		case errors.Is(err, opencloud.ErrNotFound):
			if err := c.report(ctx, "missing", id, folder+"/"+n.Name.String(), n.File); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}

// unknown reports a file that the DMS does not know, unless it was destroyed since the list
// was made.
func (c *storageCheck) unknown(ctx context.Context, id, path string) error {
	content, err := c.client.Open(ctx, id, 0)
	if errors.Is(err, opencloud.ErrNotFound) {
		return nil
	}
	if err == nil {
		_ = content.Close()
	}
	return c.report(ctx, "unknown", id, path, nil)
}

// readOldest reads the files whose last proof is oldest, for a limited time.
func (c *storageCheck) readOldest(ctx context.Context) error {
	type file struct {
		ID       uuid.UUID
		External string
		Size     int64
		Sum      []byte
		Path     string
	}
	end, done, problems := time.Now().Add(c.times.ReadBack), []uuid.UUID{}, []error{}
	for {
		var files []file
		err := c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `
				SELECT f.id, f.external_id, f.size, f.sha256, coalesce((
					SELECT a.folder || '/' || a.id FROM storage_attempts a JOIN uploads u ON u.tenant_id = a.tenant_id AND u.id = a.upload_id
					WHERE a.tenant_id = $1 AND u.file_id = f.id AND a.outcome = 'used'), '')
				FROM file_verifications v JOIN files f ON f.id = v.file_id
				WHERE v.tenant_id = $1 AND f.tenant_id = $1 AND v.verified_at < now() - interval '`+readEvery+`' AND f.id <> ALL ($2)
					AND NOT EXISTS (SELECT FROM file_destructions x WHERE x.tenant_id = $1 AND x.file_id = f.id)
				ORDER BY v.verified_at LIMIT 50`, c.tenant, done)
			if err != nil {
				return err
			}
			files, err = pgx.CollectRows(rows, pgx.RowToStructByPos[file])
			return err
		})
		if err != nil || len(files) == 0 {
			return errors.Join(append(problems, err)...)
		}
		for _, f := range files {
			if time.Now().After(end) {
				return errors.Join(problems...) // the rest comes tomorrow
			}
			same, err := c.readFile(ctx, f.External, f.Size, f.Sum)
			switch {
			case err == nil && same:
				c.readBack++
				err = c.proved(ctx, f.ID)
			case err == nil:
				err = c.report(ctx, "changed", f.External, f.Path, &f.ID)
			case errors.Is(err, opencloud.ErrNotFound):
				err = c.report(ctx, "missing", f.External, f.Path, &f.ID)
			case ctx.Err() == nil && len(problems) < maxReadErrors:
				problems, err = append(problems, fmt.Errorf("file %s: %w", f.ID, err)), nil
			}
			if err != nil {
				return errors.Join(append(problems, err)...)
			}
			done = append(done, f.ID)
		}
	}
}

func (c *storageCheck) readFile(ctx context.Context, id string, size int64, sum []byte) (same bool, err error) {
	content, err := c.client.Open(ctx, id, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = content.Close() }()
	hash := sha256.New()
	n, err := io.Copy(hash, content)
	return n == size && slices.Equal(hash.Sum(nil), sum), err
}

// proved notes that the content of a file is right.
func (c *storageCheck) proved(ctx context.Context, file uuid.UUID) error {
	return c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE file_verifications SET verified_at = now() WHERE tenant_id = $1 AND file_id = $2`, c.tenant, file); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE storage_findings SET resolved_at = now() WHERE tenant_id = $1 AND file_id = $2 AND resolved_at IS NULL`, c.tenant, file)
		return err
	})
}

// report notes a difference, only once as long as it exists.
func (c *storageCheck) report(ctx context.Context, kind, external, path string, file *uuid.UUID) error {
	if c.findings++; c.findings > maxFindings {
		return fmt.Errorf("stopped after %d differences", maxFindings)
	}
	return c.db.InTenant(ctx, c.tenant, func(tx pgx.Tx) error {
		if file != nil { // it may have been destroyed a moment ago
			var wanted bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM files WHERE tenant_id = $1 AND id = $2) AND NOT EXISTS (SELECT FROM file_destructions WHERE tenant_id = $1 AND file_id = $2)`, c.tenant, file).Scan(&wanted); err != nil || !wanted {
				return err
			}
		}
		if kind == "changed" { // read it in every check until it is right again
			if _, err := tx.Exec(ctx, `UPDATE file_verifications SET verified_at = '-infinity' WHERE tenant_id = $1 AND file_id = $2`, c.tenant, file); err != nil {
				return err
			}
		}
		id, isNew := uuid.NewV7(), false
		err := tx.QueryRow(ctx, `
			INSERT INTO storage_findings (id, tenant_id, kind, external_id, path, file_id, check_id) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (tenant_id, kind, external_id) WHERE resolved_at IS NULL DO UPDATE SET check_id = excluded.check_id
			RETURNING id = $1`, id, c.tenant, kind, external, path, file, c.id).Scan(&isNew)
		if err != nil || !isNew {
			return err
		}
		c.log.ErrorContext(ctx, "storage differs from the DMS", "tenant_id", c.tenant, "kind", kind, "path", path, "file_id", file)
		return audit.Write(ctx, tx, audit.Event{Tenant: c.tenant, Actor: audit.System, Action: "storage." + kind, ResourceType: "storage_finding", ResourceID: id.String(),
			Details: map[string]any{"file_id": file, "path": path}})
	})
}
