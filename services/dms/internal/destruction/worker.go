package destruction

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
)

// perRound limits how much one round does, so that nothing waits long for its turn.
const perRound = 100

// Files destroys the content of files. Package files implements it.
type Files interface {
	Look(ctx context.Context) error
}

// Index forgets documents. Package search implements it.
type Index interface {
	Remove(ctx context.Context, documents ...uuid.UUID) error
}

// Worker destroys what was approved, and reminds people before periods end.
type Worker struct {
	db      *postgres.DB
	files   Files
	index   Index
	backups *int // days for which backups are kept; nil: not known
	log     *slog.Logger
}

// NewWorker needs a database connection with the role dms_worker.
func NewWorker(db *postgres.DB, files Files, index Index, backups *int, log *slog.Logger) *Worker {
	return &Worker{db, files, index, backups, log}
}

// Run works until ctx ends. Several workers can do this at once.
func (w *Worker) Run(ctx context.Context, every time.Duration) {
	var reminded time.Time
	for ctx.Err() == nil {
		// A problem in one part must not stop the others.
		if err := errors.Join(w.Look(ctx), w.files.Look(ctx)); err != nil && ctx.Err() == nil {
			w.log.WarnContext(ctx, "destruction waits", "error", err)
		}
		if time.Since(reminded) > time.Hour {
			if err := w.Remind(ctx); err == nil {
				reminded = time.Now()
			} else if ctx.Err() == nil {
				w.log.WarnContext(ctx, "nobody was reminded of retention periods", "error", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

// Look begins with documents whose day has come, and completes the certificates of those
// whose files are gone.
func (w *Worker) Look(ctx context.Context) error {
	due, err := w.db.DestructionsDue(ctx, perRound)
	if err != nil {
		return err
	}
	var problems []error
	for _, d := range due {
		step := w.begin
		if d.Begun {
			step = w.finish
		}
		began := time.Now()
		err := step(ctx, d)
		measure.Job(ctx, "destruction", began, err)
		if err != nil {
			problems = append(problems, err)
			if ctx.Err() != nil || len(problems) > 5 {
				break
			}
		}
	}
	return errors.Join(problems...)
}

// begin removes a document from the DMS, all at once. The database checks a last time
// whether that is allowed. There is no way back from here.
func (w *Worker) begin(ctx context.Context, d postgres.Destruction) error {
	var answer *string
	if err := w.db.InTenant(ctx, d.Tenant, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT destroy_document($1, $2)`, d.Request, d.Document).Scan(&answer); err != nil || answer == nil {
			return err
		}
		if *answer != "" {
			return audit.Write(ctx, tx, audit.Event{Tenant: d.Tenant, Actor: audit.System, Action: "document.destruction_refused", ResourceType: "document", ResourceID: d.Document.String(),
				Denied: true, Details: map[string]any{"request_id": d.Request, "reason": *answer}})
		}
		return note(ctx, tx, d, "document.destruction_begun")
	}); err != nil {
		return err
	}
	if answer == nil || *answer != "" {
		return nil
	}
	w.log.InfoContext(ctx, "document is being destroyed", "tenant_id", d.Tenant, "document_id", d.Document, "request_id", d.Request)
	if err := w.index.Remove(ctx, d.Document); err != nil { // finish does it again
		w.log.WarnContext(ctx, "a destroyed document stays in the search index for now", "tenant_id", d.Tenant, "document_id", d.Document, "error", err)
	}
	return nil
}

// finish completes the certificate.
func (w *Worker) finish(ctx context.Context, d postgres.Destruction) error {
	// Another worker could have written it once more while it was destroyed.
	if err := w.index.Remove(ctx, d.Document); err != nil {
		return err
	}
	return w.db.InTenant(ctx, d.Tenant, func(tx pgx.Tx) error {
		var done bool
		if err := tx.QueryRow(ctx, `SELECT finish_destruction($1, $2, $3)`, d.Request, d.Document, w.backups).Scan(&done); err != nil || !done {
			return err
		}
		w.log.InfoContext(ctx, "document destroyed", "tenant_id", d.Tenant, "document_id", d.Document, "request_id", d.Request)
		return note(ctx, tx, d, "document.destroyed")
	})
}

// note repeats the certificate in the audit log.
func note(ctx context.Context, tx pgx.Tx, d postgres.Destruction, action string) error {
	var number string
	var versions json.RawMessage
	var by, approved uuid.UUID
	var repeated bool
	if err := tx.QueryRow(ctx, `SELECT i.number, i.versions, i.repeated, q.requested_by, q.approved_by FROM destruction_items i JOIN destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
		WHERE i.tenant_id = $1 AND i.request_id = $2 AND i.document_id = $3`, d.Tenant, d.Request, d.Document).Scan(&number, &versions, &repeated, &by, &approved); err != nil {
		return err
	}
	details := map[string]any{"request_id": d.Request, "number": number, "versions": versions, "requested_by": by, "approved_by": approved}
	if repeated {
		details["repeated"] = true
	}
	return audit.Write(ctx, tx, audit.Event{Tenant: d.Tenant, Actor: audit.System, Action: action, ResourceType: "document", ResourceID: d.Document.String(), Details: details})
}

// Remind tells people that periods end within 30 days: the owners, and those who look after
// retention. It does so once for each end of a period.
func (w *Worker) Remind(ctx context.Context) error {
	tenants, err := w.db.TenantsWithFiles(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, tenant := range tenants {
		if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return remind(ctx, tx, tenant) }); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func remind(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	// Two workers must not both send messages for the same documents.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('retention reminders ' || $1::text, 0))`, tenant); err != nil {
		return err
	}
	type place struct {
		Owner      uuid.UUID
		Department *uuid.UUID
	}
	rows, err := tx.Query(ctx, `
		WITH ends AS (
			SELECT d.id, d.owner_id, d.department_id, e.day FROM documents d `+retention.Joins+`
			WHERE d.tenant_id = $1 AND d.deleted_at IS NULL AND r.reminded_for IS DISTINCT FROM e.day AND `+retention.Ending+`
		), noted AS (
			UPDATE document_retention r SET reminded_for = ends.day FROM ends WHERE r.tenant_id = $1 AND r.document_id = ends.id RETURNING r.document_id
		)
		SELECT DISTINCT owner_id, department_id FROM ends JOIN noted ON noted.document_id = ends.id`, tenant)
	if err != nil {
		return err
	}
	places, err := pgx.CollectRows(rows, pgx.RowToStructByPos[place])
	if err != nil {
		return err
	}
	var owners []uuid.UUID
	departments := map[uuid.UUID]bool{}
	for _, p := range places {
		owners = append(owners, p.Owner)
		of := uuid.UUID{} // the zero ID stands for documents without a department
		if p.Department != nil {
			of = *p.Department
		}
		if departments[of] {
			continue
		}
		departments[of] = true
		keepers, err := access.Who(ctx, tx, tenant, access.ManageRetention, p.Department)
		if err != nil {
			return err
		}
		if err := notifications.Tell(ctx, tx, tenant, nil, notifications.Ending, notifications.About{}, keepers...); err != nil {
			return err
		}
	}
	return notifications.Tell(ctx, tx, tenant, nil, notifications.EndingOwn, notifications.About{}, owners...)
}
