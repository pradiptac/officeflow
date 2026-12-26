// Package retention says how long documents are kept (ADR-032): rules with a period, the
// archive, and legal holds, which nothing overrides. The end of a period never destroys
// anything by itself.
package retention

import (
	"context"
	"errors"
	"net/http"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service handles the rules and legal holds of all tenants. What happens to a single
// document is in package documents.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session. Everybody can read the rules.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/retention-policies", Handler: s.list},
		{Pattern: "POST /api/v1/retention-policies", Handler: s.create},
		{Pattern: "GET /api/v1/retention-policies/{id}", Handler: s.get},
		{Pattern: "PATCH /api/v1/retention-policies/{id}", Handler: s.change},
		{Pattern: "POST /api/v1/retention-policies/{id}/documents", Handler: s.spread},
		{Pattern: "PUT /api/v1/departments/{id}/retention-policy", Handler: s.setDepartment},
		{Pattern: "GET /api/v1/legal-holds", Handler: s.listHolds},
		{Pattern: "POST /api/v1/legal-holds", Handler: s.createHold},
		{Pattern: "GET /api/v1/legal-holds/{id}", Handler: s.getHold},
		{Pattern: "POST /api/v1/legal-holds/{id}/release", Handler: s.releaseHold},
	}
}

var (
	errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}
	errNameTaken = &httpapi.Problem{Status: http.StatusConflict, Code: "NAME_TAKEN", Message: "There is already a retention rule with this name."}
	errChanged   = &httpapi.Problem{Status: http.StatusConflict, Code: "CHANGED_MEANWHILE", Message: "Somebody else has changed this rule. Load it again."}
	errReleased  = &httpapi.Problem{Status: http.StatusConflict, Code: "HOLD_RELEASED", Message: "This legal hold was released already."}
	errNoRule    = httpapi.Invalid("This retention rule does not exist or is switched off.")
)

// call is one request inside its database transaction.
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

// with runs f if the user has the permission for the whole tenant.
func (s *Service) with(permission string, r *http.Request, f func(call) error) error {
	return s.in(r, func(c call) error {
		if ok, err := access.Can(c, c.Tx, c.tenant, c.user, permission, nil); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		return f(c)
	})
}

func (c call) audit(action, kind string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: kind, ResourceID: id.String(), Details: details})
}

// Joins adds to a row d of documents its rule y, the day b.day on which the period begins,
// and the last day e.day of it. Both days can be unknown.
const Joins = `LEFT JOIN document_retention r ON r.tenant_id = d.tenant_id AND r.document_id = d.id
	LEFT JOIN retention_policies y ON y.tenant_id = r.tenant_id AND y.id = r.policy_id
	LEFT JOIN document_settings z ON z.tenant_id = d.tenant_id
	LEFT JOIN LATERAL (SELECT retention_start(y.starts, d.created_at, d.archived_at, coalesce(z.time_zone, 'UTC'), CASE WHEN d.template_id = y.template_id THEN d.fields->>y.field END) AS day) b ON true
	LEFT JOIN LATERAL (SELECT retention_end(b.day, y.counts_from, coalesce(z.financial_year_start, 4), y.amount, y.unit) AS day) e ON true`

// Over is the condition that the period of a document has ended. It needs Joins.
const Over = `coalesce(e.day < (now() AT TIME ZONE coalesce(z.time_zone, 'UTC'))::date, false)`

// Ending is the condition that the period of a document ends within the next 30 days. It needs Joins.
const Ending = `coalesce(e.day BETWEEN (now() AT TIME ZONE coalesce(z.time_zone, 'UTC'))::date AND (now() AT TIME ZONE coalesce(z.time_zone, 'UTC'))::date + 30, false)`

// Held is the condition that a row d of documents is under a legal hold.
const Held = `EXISTS (SELECT FROM legal_hold_documents h JOIN legal_holds j ON j.tenant_id = h.tenant_id AND j.id = h.hold_id
	WHERE h.tenant_id = d.tenant_id AND h.document_id = d.id AND h.removed_at IS NULL AND j.released_at IS NULL)`

// Column gives a Keeping. It needs Joins.
const Column = `CASE WHEN y.id IS NOT NULL THEN json_build_object('id', y.id, 'name', y.name, 'starts', y.starts, 'forever', y.amount IS NULL, 'begins_on', b.day, 'ends_on', e.day, 'over', ` + Over + `) END`

// Keeping tells how long a document is kept, and why.
type Keeping struct {
	ID       uuid.UUID `json:"id"` // of the rule
	Name     string    `json:"name"`
	Starts   string    `json:"starts"`
	Forever  bool      `json:"forever"`
	BeginsOn *string   `json:"begins_on"` // null: not yet
	EndsOn   *string   `json:"ends_on"`   // the last day; null: never, or not known yet
	Over     bool      `json:"over"`
}

// State tells whether a document is archived or under a legal hold. The caller has locked
// the document, so both stay as they are until the transaction ends.
func State(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID) (archived, held bool, err error) {
	err = tx.QueryRow(ctx, `SELECT d.archived_at IS NOT NULL, `+Held+` FROM documents d WHERE d.tenant_id = $1 AND d.id = $2`, tenant, document).Scan(&archived, &held)
	return archived, held, err
}

// Give gives a document the rule of its template, or else of its department or the next one
// above, if it has none yet. It returns nil if nothing has changed.
func Give(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID) (given *uuid.UUID, err error) {
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		WITH RECURSIVE place AS (
			SELECT p.parent_id, p.retention_policy_id, 1 AS distance FROM departments p JOIN documents d ON d.tenant_id = p.tenant_id AND d.department_id = p.id WHERE d.tenant_id = $1 AND d.id = $2
			UNION ALL
			SELECT p.parent_id, p.retention_policy_id, c.distance + 1 FROM departments p JOIN place c ON p.id = c.parent_id WHERE p.tenant_id = $1
		), found AS (
			SELECT (v.definition->>'retention')::uuid AS id, 0 AS distance FROM document_template_versions v
				JOIN documents d ON d.tenant_id = v.tenant_id AND d.template_id = v.template_id AND d.template_version = v.number WHERE d.tenant_id = $1 AND d.id = $2
			UNION ALL
			SELECT retention_policy_id, distance FROM place
		)
		INSERT INTO document_retention (tenant_id, document_id, policy_id)
		SELECT d.tenant_id, d.id, y.id FROM documents d JOIN found f ON true JOIN retention_policies y ON y.tenant_id = d.tenant_id AND y.id = f.id AND y.active
		WHERE d.tenant_id = $1 AND d.id = $2 AND (y.starts <> 'field' OR y.template_id = d.template_id)
		ORDER BY f.distance LIMIT 1
		ON CONFLICT (tenant_id, document_id) DO NOTHING RETURNING policy_id`, tenant, document).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

// Archive puts a document into the archive. The caller has locked it and checked that this is
// allowed. A document without a rule gets one now, if there is one by this time.
func Archive(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID, by *uuid.UUID, details map[string]any) error {
	if _, err := tx.Exec(ctx, `UPDATE documents SET archived_at = now(), archived_by = $3, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`, tenant, document, by); err != nil {
		return err
	}
	given, err := Give(ctx, tx, tenant, document)
	if err != nil {
		return err
	}
	if given != nil {
		details["retention_policy_id"] = given
	}
	who := audit.System
	if by != nil {
		who = audit.User(*by)
	}
	return audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: who, Action: "document.archived", ResourceType: "document", ResourceID: document.String(), Details: details})
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
