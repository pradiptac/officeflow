// Package auditlog lets people look something up in the audit log, and take a part of it
// with them (ADR-034). Nothing here or anywhere else changes entries.
//
// Everybody with the permission sees who did what and when. What an entry says beyond that,
// and the names of things, follow the same rules as everywhere else: nobody learns the title
// of a document that they cannot open.
package auditlog

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	// Most is the number of entries in one export.
	Most = 100_000
	// PerRound is the number of them that are read at once.
	PerRound = 1000
	patience = 30 * time.Second // for a browser that takes a part of an export
)

// Service answers requests about the audit log.
type Service struct {
	db             *postgres.DB
	most, perRound int
}

// New returns the service. An export has at most so many entries.
func New(db *postgres.DB, most, perRound int) *Service { return &Service{db, most, perRound} }

// Routes returns the endpoints of this package. All need the permission audit.view.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/audit-events", Handler: s.list},
		{Pattern: "GET /api/v1/audit-events/export", Handler: s.export},
	}
}

var errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}

// call is one request inside its database transaction.
type call struct {
	context.Context
	pgx.Tx
	tenant, user uuid.UUID
}

// in runs f if the user may see the log. It is about the whole tenant, so a role for one
// department is not enough.
func (s *Service) in(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		if ok, err := access.Can(ctx, tx, tenant, user, access.ViewAudit, nil); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		return f(call{ctx, tx, tenant, user})
	})
}

type actor struct {
	Kind string     `json:"kind"` // user, visitor, operator, system
	ID   *uuid.UUID `json:"id"`   // of a user
	Name string     `json:"name"`
}

type resource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Event is one entry.
type Event struct {
	ID         uuid.UUID       `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	Actor      actor           `json:"actor"`
	Action     string          `json:"action"`
	Resource   resource        `json:"resource"`
	DocumentID *string         `json:"document_id"` // that it is about
	CanOpen    bool            `json:"can_open"`    // whether the user can open this document
	Outcome    string          `json:"outcome"`
	RequestID  string          `json:"request_id"`
	Details    json.RawMessage `json:"details"` // null: the user may not know them
}

// query is what somebody looks for.
type query struct {
	conditions []string
	args       []any
	names      map[string]any // for the entry about an export
}

func (q *query) add(name string, value any, condition string, args ...any) {
	for _, a := range args {
		q.args = append(q.args, a)
		condition = strings.Replace(condition, "?", fmt.Sprintf("$%d", len(q.args)), 1)
	}
	q.conditions = append(q.conditions, condition)
	if name != "" {
		q.names[name] = value
	}
}

// parse reads the filters. Those for documents need the database.
func (c call) parse(r *http.Request) (*query, error) {
	values := r.URL.Query()
	q := &query{names: map[string]any{}}
	q.add("", nil, `a.tenant_id = ?`, c.tenant)
	for name, condition := range map[string]string{"from": `a.occurred_at >= ?`, "before": `a.occurred_at < ?`} {
		if v := values.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return nil, httpapi.Invalid(name + " must be a time like 2026-12-31T00:00:00Z.")
			}
			q.add(name, t, condition, t)
		}
	}
	switch v := values.Get("actor"); v {
	case "":
	case "visitor", "operator", "system":
		q.add("actor", v, `a.actor_kind = ?`, v)
	default:
		id, err := uuid.Parse(v)
		if err != nil {
			return nil, httpapi.Invalid("actor must be the ID of a person, or visitor, operator or system.")
		}
		q.add("actor", id, `a.actor_user_id = ?`, id)
	}
	if v := values.Get("action"); v != "" {
		actions := audit.Actions(v)
		if actions == nil {
			return nil, httpapi.Invalid("action is not known.")
		}
		q.add("action", v, `a.action = ANY (?)`, actions)
	}
	switch v := values.Get("outcome"); v {
	case "":
	case "success", "denied":
		q.add("outcome", v, `a.outcome = ?`, v)
	default:
		return nil, httpapi.Invalid("outcome must be success or denied.")
	}
	if v := strings.TrimSpace(values.Get("document")); v != "" {
		if err := c.about(q, v); err != nil {
			return nil, err
		}
	}
	return q, nil
}

// about limits a query to one document, by its ID or its number. Destroyed ones are found too.
func (c call) about(q *query, document string) error {
	if len(document) > 200 || strings.ContainsRune(document, 0) {
		return httpapi.Invalid("document is too long.")
	}
	id, err := uuid.Parse(document)
	if err != nil {
		err := c.QueryRow(c, `SELECT id FROM documents WHERE tenant_id = $1 AND number IN ($2, upper($2))
			UNION ALL SELECT document_id FROM destruction_items WHERE tenant_id = $1 AND number IN ($2, upper($2)) LIMIT 1`, c.tenant, document).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			q.add("document", document, `false`)
			return nil
		}
		if err != nil {
			return err
		}
	}
	// A request to destroy documents is about all of them.
	rows, err := c.Query(c, `SELECT request_id::text FROM destruction_items WHERE tenant_id = $1 AND document_id = $2`, c.tenant, id)
	if err != nil {
		return err
	}
	requests, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	q.add("document", id, `(a.document_id = ? OR a.resource_id = ANY (?))`, id.String(), requests)
	return nil
}

// find returns entries, the newest first. after is the last one of the page before.
func (c call) find(q *query, after string, limit int) ([]Event, error) {
	conditions, args := q.conditions, q.args
	if after != "" {
		at, id, _ := strings.Cut(after, " ")
		t, err := time.Parse(time.RFC3339Nano, at)
		last, err2 := uuid.Parse(id)
		if err != nil || err2 != nil {
			return nil, httpapi.Invalid("cursor is not valid.")
		}
		n := len(args)
		conditions = append(conditions[:len(conditions):len(conditions)], fmt.Sprintf(`a.occurred_at <= $%d AND (a.occurred_at < $%[1]d OR a.id > $%d)`, n+1, n+2))
		args = append(args[:n:n], t, last)
	}
	rows, err := c.Query(c, `
		SELECT a.id, a.occurred_at, a.actor_kind, a.actor_user_id, coalesce(nullif(u.display_name, ''), u.email, ''), a.action, a.resource_type, a.resource_id, a.document_id, a.outcome, a.request_id, a.details
		FROM audit_logs a LEFT JOIN users u ON u.tenant_id = a.tenant_id AND u.id = a.actor_user_id
		WHERE `+strings.Join(conditions, " AND ")+fmt.Sprintf(` ORDER BY a.occurred_at DESC, a.id LIMIT %d`, limit), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Event, err error) {
		return e, row.Scan(&e.ID, &e.OccurredAt, &e.Actor.Kind, &e.Actor.ID, &e.Actor.Name, &e.Action, &e.Resource.Type, &e.Resource.ID, &e.DocumentID, &e.Outcome, &e.RequestID, &e.Details)
	})
}

func key(e Event) string { return e.OccurredAt.Format(time.RFC3339Nano) + " " + e.ID.String() }

var ids = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// explain takes the details away that the user may not know, and returns the names of what
// the entries mention, by ID.
func (c call) explain(events []Event) (map[string]string, error) {
	mentioned := map[uuid.UUID]bool{}
	note := func(text string) {
		for _, m := range ids.FindAllString(text, -1) {
			if id, err := uuid.Parse(m); err == nil {
				mentioned[id] = true
			}
		}
	}
	for _, e := range events {
		note(e.Resource.ID)
		note(string(e.Details))
	}
	all := make([]uuid.UUID, 0, len(mentioned))
	for id := range mentioned {
		all = append(all, id)
	}
	holds, err := access.Can(c, c.Tx, c.tenant, c.user, access.ManageHolds, nil)
	if err != nil {
		return nil, err
	}
	destroys, err := access.Can(c, c.Tx, c.tenant, c.user, access.DestroyDocuments, nil)
	if err != nil {
		return nil, err
	}
	storage, err := access.Can(c, c.Tx, c.tenant, c.user, access.ViewStorage, nil)
	if err != nil {
		return nil, err
	}
	seen, err := documents.All(c, c.Tx, c.tenant, c.user, all)
	if err != nil {
		return nil, err
	}
	open, known := map[string]bool{}, map[string]bool{} // documents that the user can open, and those of which they may know the details
	names := map[string]string{}
	for _, d := range seen {
		open[d.ID.String()], known[d.ID.String()] = true, true
	}
	rows, err := c.Query(c, `
		SELECT id, coalesce(nullif(display_name, ''), email), false FROM users WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM groups WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM departments WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM roles WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM document_templates WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM workflow_templates WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name, false FROM retention_policies WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT tag_id, name, false FROM tag_names WHERE tenant_id = $1 AND tag_id = ANY ($2) AND main
		UNION ALL SELECT id, name, false FROM legal_holds WHERE tenant_id = $1 AND id = ANY ($2) AND $3
		UNION ALL SELECT id, number, false FROM documents WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT document_id, number, true FROM destruction_items WHERE tenant_id = $1 AND document_id = ANY ($2) AND state IN ('destroying', 'destroyed')`,
		c.tenant, all, holds)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var name string
	var destroyed bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &name, &destroyed}, func() error {
		names[id.String()] = name
		if destroyed && destroys { // certificates show them the titles too
			known[id.String()] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, d := range seen {
		names[d.ID.String()] = d.Number + ", " + d.Title
	}
	for i := range events {
		e := &events[i]
		var may bool
		switch {
		case e.Action == "document.hold_placed", e.Action == "document.hold_ended", e.Resource.Type == "legal_hold":
			may = holds
		case e.Resource.Type == "destruction_request":
			may = destroys
		case e.DocumentID != nil:
			may = known[*e.DocumentID]
		case e.Resource.Type == "storage_finding":
			may = storage
		default:
			may = true
		}
		e.CanOpen = e.DocumentID != nil && open[*e.DocumentID]
		if !may {
			e.Details = nil
		}
	}
	return names, nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var events []Event
	var next *string
	var names map[string]string
	if err := s.in(r, func(c call) error {
		q, err := c.parse(r)
		if err != nil {
			return err
		}
		if events, err = c.find(q, after, limit+1); err != nil {
			return err
		}
		events, next = httpapi.Cut(events, limit, key)
		names, err = c.explain(events)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"events": events, "names": names, "next_cursor": next})
	return nil
}

// export sends the entries as a table. That it happened is written down before the first
// one leaves, so nobody can take the log with them and hide it by closing the connection.
func (s *Service) export(w http.ResponseWriter, r *http.Request) error {
	var q *query
	if err := s.in(r, func(c call) (err error) {
		if q, err = c.parse(r); err != nil {
			return err
		}
		var now time.Time
		if err := c.QueryRow(c, `SELECT now()`).Scan(&now); err != nil {
			return err
		}
		q.add("", nil, `a.occurred_at < ?`, now) // what comes later is not part of it, nor the entry about this
		var count int
		if err := c.QueryRow(c, `SELECT count(*) FROM (SELECT FROM audit_logs a WHERE `+strings.Join(q.conditions, " AND ")+fmt.Sprintf(` LIMIT %d) x`, s.most+1), q.args...).Scan(&count); err != nil {
			return err
		}
		if count > s.most {
			return &httpapi.Problem{Status: http.StatusConflict, Code: "TOO_MANY_ENTRIES", Message: fmt.Sprintf("These are more than %d entries. Choose a shorter time.", s.most)}
		}
		return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: "audit.exported", ResourceType: "tenant", ResourceID: c.tenant.String(),
			Details: map[string]any{"filters": q.names, "entries": count}})
	}); err != nil {
		return err
	}
	out := csv.NewWriter(w)
	out.UseCRLF = true
	deadline, started, after := http.NewResponseController(w), false, ""
	for {
		var events []Event
		var names map[string]string
		if err := s.in(r, func(c call) (err error) {
			if events, err = c.find(q, after, s.perRound); err != nil {
				return err
			}
			names, err = c.explain(events)
			return err
		}); err != nil {
			if started { // a table that ends too early must not look complete
				panic(http.ErrAbortHandler)
			}
			return err
		}
		_ = deadline.SetWriteDeadline(time.Now().Add(patience))
		if !started {
			started = true
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="audit-log-`+time.Now().UTC().Format("2006-01-02")+`.csv"`)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte("\ufeff")) // without it Excel takes the letters for something else
			_ = out.Write([]string{"time_utc", "actor_kind", "actor", "actor_id", "action", "outcome", "resource_type", "resource", "resource_id", "details", "request_id", "entry_id"})
		}
		for _, e := range events {
			who, details := "", "not visible to the person who exported this"
			if e.Actor.ID != nil {
				who = e.Actor.ID.String()
			}
			if e.Details != nil {
				details = string(e.Details)
			}
			_ = out.Write([]string{e.OccurredAt.UTC().Format("2006-01-02 15:04:05.000000"), e.Actor.Kind, harmless(e.Actor.Name), who, e.Action, e.Outcome,
				e.Resource.Type, harmless(names[e.Resource.ID]), harmless(e.Resource.ID), details, e.RequestID, e.ID.String()})
		}
		out.Flush()
		if err := out.Error(); err != nil { // the browser has gone away
			panic(http.ErrAbortHandler)
		}
		if len(events) < s.perRound {
			return nil
		}
		after = key(events[len(events)-1])
	}
}

// harmless keeps a spreadsheet from running names that somebody has written like a formula.
func harmless(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
