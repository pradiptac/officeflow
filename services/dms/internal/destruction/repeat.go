package destruction

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

// Destroyed is what must be known to destroy a document again after a backup was restored
// that is older than its destruction (ADR-038).
type Destroyed struct {
	Tenant      uuid.UUID `json:"tenant"`
	Request     uuid.UUID `json:"request"`
	Document    uuid.UUID `json:"document"`
	Number      string    `json:"number"`
	Title       string    `json:"title"`
	AddedAt     time.Time `json:"added_at"`
	Reason      string    `json:"reason"`
	RequestedBy uuid.UUID `json:"requested_by"`
	Requester   string    `json:"requester"` // the name
	RequestedAt time.Time `json:"requested_at"`
	ApprovedBy  uuid.UUID `json:"approved_by"`
	Approver    string    `json:"approver"`
	ApprovedAt  time.Time `json:"approved_at"`
	DueAt       time.Time `json:"due_at"`
}

// Recent lists what was destroyed in the last days. The connection must see all tenants.
func Recent(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, days int) ([]Destroyed, error) {
	rows, err := db.Query(ctx, `
		SELECT i.tenant_id, i.request_id, i.document_id, i.number, i.title, i.added_at, q.reason, q.requested_by, r.display_name, q.requested_at, q.approved_by, a.display_name, q.approved_at, q.due_at
		FROM destruction_items i JOIN destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
		JOIN users r ON r.tenant_id = q.tenant_id AND r.id = q.requested_by JOIN users a ON a.tenant_id = q.tenant_id AND a.id = q.approved_by
		WHERE i.state IN ('destroying', 'destroyed') AND i.begun_at > now() - make_interval(days => $1) ORDER BY i.begun_at, i.document_id`, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Destroyed])
}

// Repeat destroys a document again and says whether it was there. The worker does the rest as
// always: files, search index and certificate. The connection must belong to the owner of the schema.
func Repeat(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}, d Destroyed) (there bool, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := postgres.Enter(ctx, tx, d.Tenant); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM documents WHERE tenant_id = $1 AND id = $2)`, d.Tenant, d.Document).Scan(&there); err != nil || !there {
			return err
		}
		// Whoever joined after the backup is unknown now, but belongs on the certificate.
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (tenant_id, id, email, display_name, status)
			SELECT DISTINCT ON (p.id) $1::uuid, p.id, p.id || '@unknown.invalid', p.name, 'disabled' FROM (VALUES ($2::uuid, $3::text), ($4, $5)) p (id, name)
			WHERE NOT EXISTS (SELECT FROM users u WHERE u.tenant_id = $1 AND u.id = p.id)`, d.Tenant, d.RequestedBy, d.Requester, d.ApprovedBy, d.Approver); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO destruction_requests (id, tenant_id, reason, requested_by, requested_at, state, approved_by, approved_at, due_at) VALUES ($1, $2, $3, $4, $5, 'approved', $6, $7, $8)
			ON CONFLICT (id) DO UPDATE SET state = 'approved', approved_by = $6, approved_at = $7, due_at = $8, ended_by = NULL, ended_at = NULL, end_reason = ''`,
			d.Request, d.Tenant, d.Reason, d.RequestedBy, d.RequestedAt, d.ApprovedBy, d.ApprovedAt, d.DueAt); err != nil {
			return err
		}
		// A request that was still open then did not destroy it.
		if _, err := tx.Exec(ctx, `UPDATE destruction_items SET state = 'kept', problem = 'CANCELLED', ended_at = now() WHERE tenant_id = $1 AND document_id = $2 AND request_id <> $3 AND state = 'waiting'`,
			d.Tenant, d.Document, d.Request); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at, repeated) VALUES ($1, $2, $3, $4, $5, $6, true)
			ON CONFLICT (tenant_id, request_id, document_id) DO UPDATE SET state = 'waiting', problem = '', ended_at = NULL, repeated = true`,
			d.Tenant, d.Request, d.Document, d.Number, d.Title, d.AddedAt); err != nil {
			return err
		}
		var answer *string
		if err := tx.QueryRow(ctx, `SELECT destroy_document($1, $2)`, d.Request, d.Document).Scan(&answer); err != nil {
			return err
		}
		if answer == nil || *answer != "" {
			return errors.New("the database refuses to destroy a document again: " + d.Document.String())
		}
		return note(ctx, tx, postgres.Destruction{Tenant: d.Tenant, Request: d.Request, Document: d.Document}, "document.destruction_begun")
	})
	return there, err
}
