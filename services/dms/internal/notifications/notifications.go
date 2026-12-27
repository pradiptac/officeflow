// Package notifications tells people what they have to do and what became of their
// documents: in the DMS, and by email if they want that.
//
// A message is written in the transaction of the event it is about, together with its
// entry in the outbox for emails. The worker sends those.
package notifications

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Kinds of messages.
const (
	Task     = "task"     // somebody has something to do
	Overdue  = "overdue"  // an answer is late
	Stuck    = "stuck"    // nobody was found for a step
	Finished = "finished" // a workflow has ended
	Comment  = "comment"  // somebody has written about a document
	Shared   = "shared"   // somebody has shared a document with the person

	Ending            = "ending"             // periods of documents end soon, for those who look after retention
	EndingOwn         = "ending_own"         // the same, for the owner
	Destruction       = "destruction"        // somebody asks to destroy documents
	DestructionAnswer = "destruction_answer" // what became of that
	DestructionOwn    = "destruction_own"    // documents of the person will be destroyed
)

// About says what a message is about: a workflow, a comment, or a request to destroy documents.
// Without all of them it is about several documents. From is who gave somebody a task, or who
// has asked or answered, if a person did.
type About struct {
	Document                                     uuid.UUID // zero: not a single one
	Instance, Step, Task, Comment, From, Request *uuid.UUID
}

// Tell writes a message to each of the users, once, but not to the actor: whoever does
// something sees it at once. About comments there is only one unread message for each person
// and document. It stands for all that are written until it is read. For that the caller
// has to lock the document. About ending periods there is also only one unread message.
func Tell(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, actor *uuid.UUID, kind string, about About, users ...uuid.UUID) error {
	var told []uuid.UUID
	var document *uuid.UUID
	if about.Document != (uuid.UUID{}) {
		document = &about.Document
	}
	for _, user := range users {
		if actor != nil && *actor == user || slices.Contains(told, user) {
			continue
		}
		told = append(told, user)
		if _, err := tx.Exec(ctx, `
			WITH message AS (
				INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, instance_id, step_id, task_id, from_user_id, comment_id, request_id)
				SELECT $1::uuid, $2::uuid, $3::uuid, $4::text, $5::uuid, $6::uuid, $7::uuid, $8::uuid, $9::uuid, $10::uuid, $11::uuid
				WHERE $4 NOT IN ('comment', 'ending', 'ending_own')
					OR NOT EXISTS (SELECT FROM notifications WHERE tenant_id = $2 AND user_id = $3 AND document_id IS NOT DISTINCT FROM $5 AND kind = $4 AND read_at IS NULL)
				RETURNING tenant_id, id
			)
			INSERT INTO notification_emails (tenant_id, notification_id) SELECT tenant_id, id FROM message`,
			uuid.NewV7(), tenant, user, kind, document, about.Instance, about.Step, about.Task, about.From, about.Comment, about.Request); err != nil {
			return err
		}
	}
	return nil
}

const (
	sharesWait = 5 * time.Minute // for others that can go into the same email
	mostMailed = 200             // people who get an email about one share; the DMS tells everybody
)

// TellShared writes a message to each of the users that somebody has shared a document with them,
// unless they have an unread one about it. The caller has to lock the document.
func TellShared(ctx context.Context, tx pgx.Tx, tenant, actor, document uuid.UUID, users []uuid.UUID) error {
	ids := make([]uuid.UUID, len(users))
	for i := range ids {
		ids[i] = uuid.NewV7()
	}
	_, err := tx.Exec(ctx, `
		WITH message AS (
			INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, from_user_id)
			SELECT x.id, $1, x.person, 'shared', $2, $3 FROM unnest($4::uuid[], $5::uuid[]) x (id, person)
			WHERE NOT EXISTS (SELECT FROM notifications o WHERE o.tenant_id = $1 AND o.user_id = x.person AND o.document_id = $2 AND o.kind = 'shared' AND o.read_at IS NULL)
			RETURNING tenant_id, id
		)
		INSERT INTO notification_emails (tenant_id, notification_id, next_try_at) SELECT tenant_id, id, now() + $6::interval FROM message WHERE $7`,
		tenant, document, actor, ids, users, sharesWait, len(users) <= mostMailed)
	return err
}

// joins finds what a message n is about now.
const joins = ` LEFT JOIN workflow_instances i ON i.tenant_id = n.tenant_id AND i.id = n.instance_id
	LEFT JOIN documents d ON d.tenant_id = n.tenant_id AND d.id = n.document_id
	LEFT JOIN destruction_requests q ON q.tenant_id = n.tenant_id AND q.id = n.request_id
	LEFT JOIN workflow_steps s ON s.tenant_id = n.tenant_id AND s.id = n.step_id
	LEFT JOIN workflow_tasks k ON k.tenant_id = n.tenant_id AND k.id = n.task_id
	CROSS JOIN LATERAL (
		SELECT count(*) AS written, (array_agg(m.author_id ORDER BY m.id))[1] AS first FROM document_comments m
		WHERE n.kind = 'comment' AND m.tenant_id = n.tenant_id AND m.document_id = n.document_id AND m.id >= n.comment_id AND m.author_id <> n.user_id
			AND m.removed_at IS NULL AND (n.read_at IS NULL OR m.created_at <= n.read_at)
	) c `

// current tells whether a message still matters. Somebody else may have done it meanwhile.
const current = `CASE WHEN n.kind IN ('finished', 'ending', 'ending_own', 'destruction_answer') THEN true
	ELSE CASE n.kind WHEN 'destruction' THEN q.state = 'open'
	WHEN 'destruction_own' THEN q.state = 'approved' AND EXISTS (SELECT FROM destruction_items x WHERE x.tenant_id = n.tenant_id AND x.request_id = n.request_id AND x.state = 'waiting')
	WHEN 'comment' THEN c.written > 0
	WHEN 'shared' THEN d.deleted_at IS NULL AND EXISTS (SELECT FROM document_shares h WHERE h.tenant_id = n.tenant_id AND h.document_id = n.document_id AND (h.expires_at IS NULL OR h.expires_at > now())
		AND (h.user_id = n.user_id OR h.group_id IN (SELECT y.group_id FROM group_members y WHERE y.tenant_id = n.tenant_id AND y.user_id = n.user_id)
			OR h.department_id IN (SELECT y.department_id FROM department_members y WHERE y.tenant_id = n.tenant_id AND y.user_id = n.user_id)))
	WHEN 'stuck' THEN s.state = 'active' AND s.missing > 0
	WHEN 'overdue' THEN s.state = 'active' AND coalesce(k.state = 'open', true)
	ELSE k.state = 'open' END END`

// visible returns the condition for messages that the user may still know everything about:
// they can open the document, or they look after its workflows and have to help. A message
// about no single document tells nothing about any; one about a request for destruction only
// interests people who still have to do with that.
func visible(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, args *[]any) (string, error) {
	scopes, err := access.Scopes(ctx, tx, tenant, user, access.ViewDocuments, access.ManageWorkflows)
	if err != nil {
		return "", err
	}
	documents, workflows := scopes[access.ViewDocuments], scopes[access.ManageWorkflows]
	destroy, err := access.Can(ctx, tx, tenant, user, access.DestroyDocuments, nil)
	if err != nil {
		return "", err
	}
	requests := `false`
	if destroy {
		requests = `true`
	}
	return `CASE WHEN n.document_id IS NOT NULL THEN ` + documents.Where(args) + ` OR n.kind = 'stuck' AND ` + workflows.Granted(args) + `
		WHEN n.kind IN ('destruction', 'destruction_answer') THEN ` + requests + ` ELSE true END`, nil
}

// Service answers requests about messages. Everybody only reaches their own.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/notifications", Handler: s.list},
		{Pattern: "GET /api/v1/notifications/count", Handler: s.count},
		{Pattern: "POST /api/v1/notifications/read", Handler: s.read},
		{Pattern: "GET /api/v1/notification-settings", Handler: s.settings},
		{Pattern: "PUT /api/v1/notification-settings", Handler: s.setSettings},
	}
}

type call struct {
	context.Context
	pgx.Tx
	tenant, user uuid.UUID
}

func (s *Service) in(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return f(call{ctx, tx, tenant, user}) })
}

type person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type document struct {
	ID     uuid.UUID `json:"id"`
	Number string    `json:"number"`
	Title  string    `json:"title"`
}

type task struct {
	Kind      string  `json:"kind"`
	Escalated bool    `json:"escalated"`
	For       *person `json:"for"` // whom they stand in for
}

// Message is what a person gets to read.
type Message struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	CreatedAt time.Time  `json:"created_at"`
	Unread    bool       `json:"unread"`
	Current   bool       `json:"current"`     // false: it has been settled meanwhile
	Document  *document  `json:"document"`    // null: the person can no longer see it
	Instance  *uuid.UUID `json:"instance_id"` // null: it is not about a workflow
	Request   *uuid.UUID `json:"request_id"`  // to destroy documents; null: the person has nothing to do with it any more
	Workflow  string     `json:"workflow"`
	State     string     `json:"state"` // of the workflow or the request
	Step      string     `json:"step"`  // its name, or empty
	DueAt     *time.Time `json:"due_at"`
	Task      *task      `json:"task"`
	From      *person    `json:"from"`     // who gave them the task, wrote the first comment or shared the document; null: the workflow
	Comments  int        `json:"comments"` // how many came until it was read, without removed ones
}

const unread = `(n.read_at IS NULL AND ` + current + `)`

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
	about, err := httpapi.QueryID(r, "document")
	if err != nil {
		return err
	}
	condition := `true`
	switch r.URL.Query().Get("show") {
	case "", "all":
	case "unread":
		condition = unread
	default:
		return httpapi.Invalid("show must be all or unread.")
	}
	var found []Message
	if err := s.in(r, func(c call) error {
		args := []any{c.tenant, c.user, last, limit + 1, about}
		may, err := visible(c, c.Tx, c.tenant, c.user, &args)
		if err != nil {
			return err
		}
		rows, err := c.Query(c, `SELECT n.id, n.kind, n.created_at, `+unread+`, `+current+`, `+may+`, d.id, coalesce(d.number, ''), coalesce(d.title, ''), i.id, n.request_id, coalesce(t.name, ''), coalesce(i.state, q.state, ''), coalesce(s.name, ''), s.due_at,
				k.kind, coalesce(k.escalated, false), nullif(k.for_user_id, k.user_id), coalesce(nullif(f.display_name, ''), f.email, ''), g.id, coalesce(nullif(g.display_name, ''), g.email, ''), c.written
			FROM notifications n`+joins+`
			LEFT JOIN workflow_templates t ON t.tenant_id = i.tenant_id AND t.id = i.template_id
			LEFT JOIN users f ON f.tenant_id = k.tenant_id AND f.id = k.for_user_id
			LEFT JOIN users g ON g.tenant_id = n.tenant_id AND g.id = coalesce(n.from_user_id, c.first)
			WHERE n.tenant_id = $1 AND n.user_id = $2 AND ($3::uuid IS NULL OR n.id < $3) AND ($5::uuid IS NULL OR n.document_id = $5) AND `+condition+`
			ORDER BY n.id DESC LIMIT $4`, args...)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (m Message, err error) {
			var may bool
			var d document
			var about *uuid.UUID
			var kind *string
			var t task
			var meantFor, from *uuid.UUID
			var meantForName, fromName string
			if err := row.Scan(&m.ID, &m.Kind, &m.CreatedAt, &m.Unread, &m.Current, &may, &about, &d.Number, &d.Title, &m.Instance, &m.Request, &m.Workflow, &m.State, &m.Step, &m.DueAt,
				&kind, &t.Escalated, &meantFor, &meantForName, &from, &fromName, &m.Comments); err != nil {
				return m, err
			}
			if may && about != nil {
				d.ID = *about
				m.Document = &d
			}
			if !may || m.Kind == DestructionOwn { // the owner sees the documents, not the request
				m.Request = nil
			}
			if kind != nil {
				t.Kind = *kind
				m.Task = &t
			}
			if meantFor != nil {
				t.For = &person{*meantFor, meantForName}
			}
			if from != nil {
				m.From = &person{*from, fromName}
			}
			if m.Kind == Comment && !may { // what happens there now is not for them
				m.From, m.Comments = nil, 0
			}
			return m, nil
		})
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(m Message) string { return m.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"notifications": found, "next_cursor": next})
	return nil
}

func (s *Service) count(w http.ResponseWriter, r *http.Request) error {
	var n int
	if err := s.in(r, func(c call) error {
		return c.QueryRow(c, `SELECT count(*) FROM notifications n`+joins+`WHERE n.tenant_id = $1 AND n.user_id = $2 AND `+unread, c.tenant, c.user).Scan(&n)
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]int{"unread": n})
	return nil
}

// read marks messages as read: those about a document, or all up to one of them, so that
// nobody misses what has come meanwhile.
func (s *Service) read(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DocumentID *uuid.UUID `json:"document_id"`
		UpTo       *uuid.UUID `json:"up_to"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if (in.DocumentID == nil) == (in.UpTo == nil) {
		return httpapi.Invalid("Name either document_id or up_to.")
	}
	if err := s.in(r, func(c call) error {
		_, err := c.Exec(c, `UPDATE notifications SET read_at = now() WHERE tenant_id = $1 AND user_id = $2 AND read_at IS NULL AND ($3::uuid IS NULL OR document_id = $3) AND ($4::uuid IS NULL OR id <= $4)`,
			c.tenant, c.user, in.DocumentID, in.UpTo)
		return err
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Settings say which messages a person also wants by email.
type Settings struct {
	Tasks    *bool `json:"email_tasks"`
	Results  *bool `json:"email_results"`
	Comments *bool `json:"email_comments"`
	Shares   *bool `json:"email_shares"`
}

func (s *Service) settings(w http.ResponseWriter, r *http.Request) error {
	out := Settings{Tasks: new(true), Results: new(true), Comments: new(true), Shares: new(true)}
	if err := s.in(r, func(c call) error {
		err := c.QueryRow(c, `SELECT email_tasks, email_results, email_comments, email_shares FROM notification_preferences WHERE tenant_id = $1 AND user_id = $2`, c.tenant, c.user).Scan(&out.Tasks, &out.Results, &out.Comments, &out.Shares)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) setSettings(w http.ResponseWriter, r *http.Request) error {
	var in Settings
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if in.Tasks == nil || in.Results == nil || in.Comments == nil || in.Shares == nil {
		return httpapi.Invalid("Send email_tasks, email_results, email_comments and email_shares.")
	}
	if err := s.in(r, func(c call) error {
		_, err := c.Exec(c, `INSERT INTO notification_preferences (tenant_id, user_id, email_tasks, email_results, email_comments, email_shares) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id, user_id) DO UPDATE SET email_tasks = $3, email_results = $4, email_comments = $5, email_shares = $6`, c.tenant, c.user, in.Tasks, in.Results, in.Comments, in.Shares)
		return err
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
