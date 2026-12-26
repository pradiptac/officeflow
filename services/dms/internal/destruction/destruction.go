// Package destruction destroys documents for good (ADR-033). One person asks for it, another
// one approves, and some days later the worker does it, if nothing speaks against it then.
// What stays is a certificate and the audit log. Nothing else in the DMS destroys documents,
// and emptying the trash works in the same way.
package destruction

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	// Wait is the time between the approval and the destruction. In it everybody who may ask
	// for a destruction can stop it, and the owners of the documents know about it.
	Wait = "7 days"
	// Most is the number of documents in one request, so that a person can check them.
	Most = 200
)

// Service answers requests about destruction.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need the permission documents.destroy.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/destruction-requests", Handler: s.list},
		{Pattern: "POST /api/v1/destruction-requests", Handler: s.create},
		{Pattern: "GET /api/v1/destruction-requests/{id}", Handler: s.get},
		{Pattern: "POST /api/v1/destruction-requests/{id}/approve", Handler: s.approve},
		{Pattern: "POST /api/v1/destruction-requests/{id}/reject", Handler: s.reject},
		{Pattern: "POST /api/v1/destruction-requests/{id}/cancel", Handler: s.cancel},
	}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

var (
	errForbidden = problem(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this.")
	errSame      = problem(http.StatusForbidden, "SAME_PERSON", "Another person has to approve what you have asked for.")
	errUnseen    = problem(http.StatusForbidden, "NOT_VISIBLE", "You do not have access to all documents of this request, so you cannot approve it.")
	errChanged   = problem(http.StatusConflict, "CHANGED_MEANWHILE", "Somebody else has changed this request. Load it again.")
	errNothing   = problem(http.StatusConflict, "NOTHING_TO_DESTROY", "Something speaks against destroying each of these documents. Reject the request.")
	errAsked     = problem(http.StatusConflict, "ALREADY_REQUESTED", "One of these documents is already part of another request.")
	errProtected = problem(http.StatusConflict, "NOT_DESTROYABLE", "One of these documents cannot be destroyed now: its period is not over, it is under a legal hold, or something else needs it. Load the list again.")
)

// call is one request inside its database transaction.
type call struct {
	context.Context
	pgx.Tx
	tenant, user uuid.UUID
}

// in runs f if the user may take part in destruction. That concerns the whole tenant, so a
// role for one department is not enough.
func (s *Service) in(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		if ok, err := access.Can(ctx, tx, tenant, user, access.DestroyDocuments, nil); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		return f(call{ctx, tx, tenant, user})
	})
}

func (c call) audit(action string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: "destruction_request", ResourceID: id.String(), Details: details})
}

type person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Request asks for the destruction of documents.
type Request struct {
	ID          uuid.UUID  `json:"id"`
	Reason      string     `json:"reason"`
	State       string     `json:"state"` // open, approved, rejected, cancelled
	RequestedBy person     `json:"requested_by"`
	RequestedAt time.Time  `json:"requested_at"`
	ApprovedBy  *person    `json:"approved_by"`
	ApprovedAt  *time.Time `json:"approved_at"`
	DueAt       *time.Time `json:"due_at"` // not before
	EndedBy     *person    `json:"ended_by"`
	EndedAt     *time.Time `json:"ended_at"`
	EndReason   string     `json:"end_reason"`
	Documents   int        `json:"documents"`
	Destroyed   int        `json:"destroyed"`
	Kept        int        `json:"kept"`
	CanApprove  bool       `json:"can_approve"`
	CanCancel   bool       `json:"can_cancel"`
	Items       []Item     `json:"items,omitempty"`
}

// Item is one document of a request, and its certificate once it is destroyed.
type Item struct {
	DocumentID   *uuid.UUID      `json:"document_id"` // null: it is gone, or the user cannot see it
	Number       string          `json:"number"`
	Title        string          `json:"title"`
	AddedAt      time.Time       `json:"added_at"`
	State        string          `json:"state"`   // waiting, destroying, destroyed, kept
	Problem      string          `json:"problem"` // why it was kept, or would be if it were its turn now
	Rule         *string         `json:"rule"`
	KeptUntil    *string         `json:"kept_until"`
	Versions     json.RawMessage `json:"versions"`
	BegunAt      *time.Time      `json:"begun_at"`
	EndedAt      *time.Time      `json:"ended_at"`
	BackupsUntil *string         `json:"backups_until"` // null: not known
}

func (c call) find(filter string, args ...any) ([]Request, error) {
	rows, err := c.Query(c, `
		SELECT q.id, q.reason, q.state, q.requested_by, coalesce(nullif(a.display_name, ''), a.email), q.requested_at,
			q.approved_by, coalesce(nullif(b.display_name, ''), b.email, ''), q.approved_at, q.due_at, q.ended_by, coalesce(nullif(e.display_name, ''), e.email, ''), q.ended_at, q.end_reason,
			n.total, n.destroyed, n.kept, q.state = 'open' AND q.requested_by <> $2, q.state IN ('open', 'approved') AND n.waiting > 0
		FROM destruction_requests q JOIN users a ON a.tenant_id = q.tenant_id AND a.id = q.requested_by
		LEFT JOIN users b ON b.tenant_id = q.tenant_id AND b.id = q.approved_by LEFT JOIN users e ON e.tenant_id = q.tenant_id AND e.id = q.ended_by
		CROSS JOIN LATERAL (SELECT count(*) AS total, count(*) FILTER (WHERE state = 'destroyed') AS destroyed, count(*) FILTER (WHERE state = 'kept') AS kept,
			count(*) FILTER (WHERE state = 'waiting') AS waiting, count(*) FILTER (WHERE state = 'destroying') AS destroying
			FROM destruction_items i WHERE i.tenant_id = q.tenant_id AND i.request_id = q.id) n
		WHERE q.tenant_id = $1 AND `+filter, append([]any{c.tenant, c.user}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (q Request, err error) {
		var approver, ender *uuid.UUID
		var approverName, enderName string
		err = row.Scan(&q.ID, &q.Reason, &q.State, &q.RequestedBy.ID, &q.RequestedBy.Name, &q.RequestedAt, &approver, &approverName, &q.ApprovedAt, &q.DueAt,
			&ender, &enderName, &q.EndedAt, &q.EndReason, &q.Documents, &q.Destroyed, &q.Kept, &q.CanApprove, &q.CanCancel)
		if approver != nil {
			q.ApprovedBy = &person{*approver, approverName}
		}
		if ender != nil {
			q.EndedBy = &person{*ender, enderName}
		}
		return q, err
	})
}

func (c call) request(id uuid.UUID) (q Request, err error) {
	found, err := c.find(`q.id = $3`, id)
	if err == nil && len(found) == 0 {
		err = httpapi.ErrNotFound
	}
	if err != nil {
		return q, err
	}
	q = found[0]
	rows, err := c.Query(c, `SELECT document_id, number, title, added_at, state, CASE state WHEN 'waiting' THEN coalesce(destruction_problem(document_id), '') ELSE problem END,
			rule, to_char(kept_until, 'YYYY-MM-DD'), versions, begun_at, ended_at, to_char(backups_until, 'YYYY-MM-DD')
		FROM destruction_items WHERE tenant_id = $1 AND request_id = $2 ORDER BY number, document_id`, c.tenant, id)
	if err != nil {
		return q, err
	}
	if q.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Item]); err != nil {
		return q, err
	}
	seen, err := c.visible(q.Items)
	if err != nil {
		return q, err
	}
	for i := range q.Items {
		if d := &q.Items[i]; d.DocumentID != nil && !seen[*d.DocumentID] {
			if d.State == "waiting" && d.Problem == "" { // see errUnseen
				q.CanApprove = false
			}
			// Whoever decides about it has to know that it is there, but not what it is about.
			// Once it is gone, this is the certificate, which has to say it.
			if d.DocumentID = nil; d.State == "waiting" || d.State == "kept" {
				d.Title = ""
			}
		}
	}
	return q, nil
}

// visible tells which of the documents the user can see, also in the trash.
func (c call) visible(items []Item) (map[uuid.UUID]bool, error) {
	var ids []uuid.UUID
	for _, i := range items {
		ids = append(ids, *i.DocumentID)
	}
	seen := map[uuid.UUID]bool{}
	found, err := documents.All(c, c.Tx, c.tenant, c.user, ids)
	for _, d := range found {
		seen[d.ID] = true
	}
	return seen, err
}

// Which requests a list shows.
var lists = map[string]string{
	"open":    `q.state = 'open'`,
	"planned": `q.state = 'approved' AND n.waiting + n.destroying > 0`,
	"done":    `(q.state IN ('rejected', 'cancelled') OR q.state = 'approved' AND n.waiting + n.destroying = 0)`,
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var last *uuid.UUID
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
		last = &id
	}
	show := r.URL.Query().Get("show")
	if show == "" {
		show = "open"
	}
	condition, ok := lists[show]
	if !ok {
		return httpapi.Invalid("show must be open, planned or done.")
	}
	var found []Request
	if err := s.in(r, func(c call) (err error) {
		found, err = c.find(condition+` AND ($3::uuid IS NULL OR q.id < $3) ORDER BY q.id DESC LIMIT $4`, last, limit+1)
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(q Request) string { return q.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"requests": found, "next_cursor": next})
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.answer(w, r, http.StatusOK, func(call) (uuid.UUID, error) { return id, nil })
}

// answer does something and returns the request as it is then.
func (s *Service) answer(w http.ResponseWriter, r *http.Request, status int, do func(call) (uuid.UUID, error)) error {
	var out Request
	if err := s.in(r, func(c call) error {
		id, err := do(c)
		if err != nil {
			return err
		}
		out, err = c.request(id)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, status, out)
	return nil
}

func cleanReason(s string) (string, error) {
	s, ok := text.Lines(s, 2000)
	if !ok || s == "" {
		return "", httpapi.Invalid("The reason must have 1 to 2000 visible characters.")
	}
	return s, nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DocumentIDs []uuid.UUID `json:"document_ids"`
		Reason      string      `json:"reason"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.answer(w, r, http.StatusCreated, func(c call) (uuid.UUID, error) {
		id := uuid.NewV7()
		reason, err := cleanReason(in.Reason)
		if err != nil {
			return id, err
		}
		wanted := map[uuid.UUID]bool{}
		for _, d := range in.DocumentIDs {
			wanted[d] = true
		}
		if len(wanted) == 0 || len(wanted) > Most || len(wanted) < len(in.DocumentIDs) {
			return id, httpapi.Invalid("document_ids must name 1 to 200 different documents.")
		}
		found, err := documents.All(c, c.Tx, c.tenant, c.user, in.DocumentIDs)
		if err != nil {
			return id, err
		}
		if len(found) < len(wanted) {
			return id, httpapi.Invalid("One of these documents does not exist.")
		}
		if _, err := c.Exec(c, `INSERT INTO destruction_requests (id, tenant_id, reason, requested_by) VALUES ($1, $2, $3, $4)`, id, c.tenant, reason, c.user); err != nil {
			return id, err
		}
		tag, err := c.Exec(c, `INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at)
			SELECT d.tenant_id, $2, d.id, d.number, d.title, d.created_at FROM documents d WHERE d.tenant_id = $1 AND d.id = ANY ($3) AND destruction_problem(d.id) = '' ORDER BY d.id`, c.tenant, id, in.DocumentIDs)
		if postgres.Violates(err, "destruction_items_once") {
			return id, errAsked
		}
		if err != nil {
			return id, err
		}
		if int(tag.RowsAffected()) < len(wanted) {
			return id, errProtected
		}
		if err := c.audit("destruction.requested", id, map[string]any{"reason": reason, "document_ids": in.DocumentIDs}); err != nil {
			return id, err
		}
		others, err := access.Who(c, c.Tx, c.tenant, access.DestroyDocuments, nil)
		if err != nil {
			return id, err
		}
		return id, notifications.Tell(c, c.Tx, c.tenant, &c.user, notifications.Destruction, notifications.About{Request: &id, From: &c.user}, others...)
	})
}

// change locks a request, so that two people do not decide about it at once, and so that the
// worker does not begin meanwhile.
func (c call) change(r *http.Request, allowed func(Request) bool) (q Request, err error) {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return q, err
	}
	if _, err := c.Exec(c, `SELECT FROM destruction_requests WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, c.tenant, id); err != nil {
		return q, err
	}
	if q, err = c.request(id); err == nil && !allowed(q) {
		err = errChanged
	}
	return q, err
}

// approve checks each document again. What must stay is taken out of the request.
func (s *Service) approve(w http.ResponseWriter, r *http.Request) error {
	return s.answer(w, r, http.StatusOK, func(c call) (id uuid.UUID, err error) {
		q, err := c.change(r, func(q Request) bool { return q.State == "open" })
		if err != nil {
			return id, err
		}
		if q.RequestedBy.ID == c.user {
			return id, errSame
		}
		var fine, stay []uuid.UUID
		rows, err := c.Query(c, `SELECT document_id, coalesce(destruction_problem(document_id), '') = '' FROM destruction_items WHERE tenant_id = $1 AND request_id = $2`, c.tenant, q.ID)
		if err != nil {
			return id, err
		}
		var document uuid.UUID
		var ok bool
		if _, err := pgx.ForEachRow(rows, []any{&document, &ok}, func() error {
			if ok {
				fine = append(fine, document)
			} else {
				stay = append(stay, document)
			}
			return nil
		}); err != nil {
			return id, err
		}
		if len(fine) == 0 {
			return id, errNothing
		}
		// Nobody can judge what they cannot look at.
		seen, err := documents.All(c, c.Tx, c.tenant, c.user, fine)
		if err != nil {
			return id, err
		}
		if len(seen) < len(fine) {
			return id, errUnseen
		}
		if _, err := c.Exec(c, `UPDATE destruction_items SET state = 'kept', problem = destruction_problem(document_id), ended_at = now() WHERE tenant_id = $1 AND request_id = $2 AND document_id = ANY ($3)`, c.tenant, q.ID, stay); err != nil {
			return id, err
		}
		if _, err := c.Exec(c, `UPDATE destruction_requests SET state = 'approved', approved_by = $3, approved_at = now(), due_at = now() + interval '`+Wait+`' WHERE tenant_id = $1 AND id = $2`, c.tenant, q.ID, c.user); err != nil {
			return id, err
		}
		if err := c.audit("destruction.approved", q.ID, map[string]any{"requested_by": q.RequestedBy.ID, "document_ids": fine, "kept": stay}); err != nil {
			return id, err
		}
		if err := notifications.Tell(c, c.Tx, c.tenant, &c.user, notifications.DestructionAnswer, notifications.About{Request: &q.ID, From: &c.user}, q.RequestedBy.ID); err != nil {
			return id, err
		}
		var owners []uuid.UUID
		for _, d := range seen {
			if d.Owner.ID != q.RequestedBy.ID { // who knows it already
				owners = append(owners, d.Owner.ID)
			}
		}
		return q.ID, notifications.Tell(c, c.Tx, c.tenant, &c.user, notifications.DestructionOwn, notifications.About{Request: &q.ID}, owners...)
	})
}

func (s *Service) reject(w http.ResponseWriter, r *http.Request) error {
	return s.end(w, r, "rejected", "REJECTED", func(q Request) bool { return q.State == "open" })
}

// cancel also works after the approval, for documents that are not destroyed yet.
func (s *Service) cancel(w http.ResponseWriter, r *http.Request) error {
	return s.end(w, r, "cancelled", "CANCELLED", func(q Request) bool { return q.CanCancel })
}

func (s *Service) end(w http.ResponseWriter, r *http.Request, state, why string, allowed func(Request) bool) error {
	var in struct{ Reason string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.answer(w, r, http.StatusOK, func(c call) (id uuid.UUID, err error) {
		reason, err := cleanReason(in.Reason)
		if err != nil {
			return id, err
		}
		q, err := c.change(r, allowed)
		if err != nil {
			return id, err
		}
		if _, err := c.Exec(c, `UPDATE destruction_requests SET state = $3, ended_by = $4, ended_at = now(), end_reason = $5 WHERE tenant_id = $1 AND id = $2`, c.tenant, q.ID, state, c.user, reason); err != nil {
			return id, err
		}
		tag, err := c.Exec(c, `UPDATE destruction_items SET state = 'kept', problem = $3, ended_at = now() WHERE tenant_id = $1 AND request_id = $2 AND state = 'waiting'`, c.tenant, q.ID, why)
		if err != nil {
			return id, err
		}
		if err := c.audit("destruction."+state, q.ID, map[string]any{"reason": reason, "documents": tag.RowsAffected()}); err != nil {
			return id, err
		}
		people := []uuid.UUID{q.RequestedBy.ID}
		if q.ApprovedBy != nil {
			people = append(people, q.ApprovedBy.ID)
		}
		return q.ID, notifications.Tell(c, c.Tx, c.tenant, &c.user, notifications.DestructionAnswer, notifications.About{Request: &q.ID, From: &c.user}, people...)
	})
}
