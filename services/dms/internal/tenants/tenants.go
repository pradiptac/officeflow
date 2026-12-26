// Package tenants is what operators see of tenants and do with them: from the outside, never
// what is in them. tenantctl uses the same functions as the website.
package tenants

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// SetStatus suspends a tenant or activates it. It reports whether the tenant had one of the
// statuses in from. Everybody is logged out in both cases: while a tenant is suspended,
// a login that had begun before could still have left a session.
func SetStatus(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, by platformlog.Actor, reason, to string, from ...string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE tenants SET status = $2, updated_at = now() WHERE id = $1 AND status = ANY($3)`, tenant, to, from)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE tenant_id = $1`, tenant); err != nil {
		return false, err
	}
	event := platformlog.Event{Actor: by, Tenant: tenant, Action: "tenant.activated"}
	if to == "suspended" {
		event.Action = "tenant.suspended"
	}
	if reason != "" {
		event.Internal = map[string]any{"reason": reason}
	}
	return true, platformlog.Write(ctx, tx, event)
}

var errWrongStatus = &httpapi.Problem{Status: http.StatusConflict, Code: "WRONG_STATUS", Message: "This is not possible in the present state of the organization. Load the page again."}

// Service answers the requests of the website for operators.
type Service struct {
	db   *postgres.DB
	base *url.URL
}

// New returns the service. The database role must be dms_platform.
func New(db *postgres.DB, base *url.URL) *Service { return &Service{db, base} }

// Routes returns the endpoints of this package.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/platform/tenants", Handler: s.list},
		{Pattern: "POST /api/v1/platform/tenants", Handler: s.create},
		{Pattern: "GET /api/v1/platform/tenants/{id}", Handler: s.show},
		{Pattern: "PATCH /api/v1/platform/tenants/{id}", Handler: s.change},
		{Pattern: "PUT /api/v1/platform/tenants/{id}/limits", Handler: s.limit},
		{Pattern: "PUT /api/v1/platform/tenants/{id}/subscription", Handler: s.subscribe},
		{Pattern: "POST /api/v1/platform/tenants/{id}/suspend", Handler: s.suspend},
		{Pattern: "POST /api/v1/platform/tenants/{id}/activate", Handler: s.activate},
		{Pattern: "POST /api/v1/platform/tenants/{id}/setup/continue", Handler: s.continueSetup},
		{Pattern: "POST /api/v1/platform/tenants/{id}/setup/stop", Handler: s.stopSetup},
		{Pattern: "POST /api/v1/platform/tenants/{id}/invitation", Handler: s.inviteAgain},
		{Pattern: "GET /api/v1/platform/plans", Handler: s.listPlans},
		{Pattern: "POST /api/v1/platform/plans", Handler: s.addPlan},
		{Pattern: "PUT /api/v1/platform/plans/{id}", Handler: s.changePlan},
		{Pattern: "GET /api/v1/platform/overview", Handler: s.overview},
		{Pattern: "GET /api/v1/platform/usage/days", Handler: s.usageByDay},
		{Pattern: "GET /api/v1/platform/usage/month", Handler: s.usageOfMonth},
		{Pattern: "GET /api/v1/platform/usage/export", Handler: s.exportUsage},
		{Pattern: "GET /api/v1/platform/health", Handler: s.health},
	}
}

// Tenant is what an operator sees of a tenant.
type Tenant struct {
	ID           uuid.UUID     `json:"id"`
	Slug         string        `json:"slug"`
	Name         string        `json:"name"`
	Status       string        `json:"status"` // provisioning, active, suspended
	CreatedAt    time.Time     `json:"created_at"`
	Connected    bool          `json:"connected"` // it has a file storage
	QuotaGB      *int64        `json:"quota_gb"`  // null: nobody has decided yet
	MaxFileMB    *int64        `json:"max_file_mb"`
	MostPeople   *int64        `json:"most_people"` // null: no limit
	Files        int64         `json:"files"`
	Stored       int64         `json:"stored"`       // bytes
	People       *int64        `json:"people"`       // the most of the last day that was measured; null: none was
	Subscription *Subscription `json:"subscription"` // null: without a plan
	Address      string        `json:"address"`      // of its website
	Suspension   *Suspension   `json:"suspension"`   // only for one tenant
	Setup        *Setup        `json:"setup"`        // only for one tenant; null: it was set up with tenantctl
}

// Suspension says why a tenant is suspended.
type Suspension struct {
	Since  time.Time `json:"since"`
	By     string    `json:"by"` // empty: at the command line
	Reason string    `json:"reason"`
}

const selectTenants = `SELECT t.id, t.slug, t.name, t.status, t.created_at, f.tenant_id IS NOT NULL, coalesce(f.quota >> 30, o.quota_gb), coalesce(f.max_file_size >> 20, o.max_file_mb),
		t.most_people, coalesce(u.files, 0), coalesce(u.bytes, 0), d.people, s.plan_id, p.name, s.own_limits, s.since, s.ends_on::text, s.reference
	FROM tenants t LEFT JOIN file_platforms f ON f.tenant_id = t.id LEFT JOIN storage_usage u ON u.tenant_id = t.id
	LEFT JOIN tenant_setups o ON o.tenant_id = t.id
	LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id LEFT JOIN plans p ON p.id = s.plan_id
	LEFT JOIN LATERAL (SELECT people FROM tenant_usage_daily WHERE tenant_id = t.id ORDER BY day DESC LIMIT 1) d ON true `

func (s *Service) scan(row pgx.CollectableRow) (t Tenant, err error) {
	var plan *uuid.UUID
	var planName, reference *string
	var own *bool
	var since *time.Time
	var ends *string
	err = row.Scan(&t.ID, &t.Slug, &t.Name, &t.Status, &t.CreatedAt, &t.Connected, &t.QuotaGB, &t.MaxFileMB, &t.MostPeople, &t.Files, &t.Stored, &t.People,
		&plan, &planName, &own, &since, &ends, &reference)
	if err == nil && plan != nil {
		t.Subscription = &Subscription{PlanID: plan, PlanName: *planName, OwnLimits: *own, Since: *since, EndsOn: ends, Reference: *reference}
	}
	t.Address = tenancy.URL(s.base, t.Slug, "")
	return t, err
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	status, words := r.URL.Query().Get("status"), strings.TrimSpace(r.URL.Query().Get("q"))
	switch status {
	case "", "provisioning", "active", "suspended":
	default:
		return httpapi.Invalid("status must be provisioning, active or suspended.")
	}
	if utf8.RuneCountInString(words) > 200 || !utf8.ValidString(words) || strings.ContainsRune(words, 0) {
		return httpapi.Invalid("The search is not valid.")
	}
	plan, err := httpapi.QueryID(r, "plan")
	if err != nil {
		return err
	}
	ctx := r.Context()
	var tenants []Tenant
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectTenants+`
			WHERE t.slug > $1 AND ($2 = '' OR t.status = $2) AND ($3 = '' OR strpos(lower(t.name), lower($3)) > 0 OR strpos(t.slug, lower($3)) > 0) AND ($5::uuid IS NULL OR s.plan_id = $5)
			ORDER BY t.slug LIMIT $4`, after, status, words, limit+1, plan)
		if err != nil {
			return err
		}
		tenants, err = pgx.CollectRows(rows, s.scan)
		return err
	})
	if err != nil {
		return err
	}
	tenants, next := httpapi.Cut(tenants, limit, func(t Tenant) string { return t.Slug })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"tenants": tenants, "next_cursor": next})
	return nil
}

func (s *Service) show(w http.ResponseWriter, r *http.Request) error {
	return s.in(w, r, func(context.Context, pgx.Tx, uuid.UUID) error { return nil })
}

// in runs f for the tenant in the address and answers with its new state.
func (s *Service) in(w http.ResponseWriter, r *http.Request, f func(context.Context, pgx.Tx, uuid.UUID) error) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.answer(w, r, http.StatusOK, id, func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		var known bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM tenants WHERE id = $1)`, id).Scan(&known); err != nil {
			return err
		}
		if !known {
			return httpapi.ErrNotFound
		}
		return f(ctx, tx, id)
	})
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID, f func(context.Context, pgx.Tx, uuid.UUID) error) error {
	ctx := r.Context()
	var t Tenant
	err := s.db.InTenant(ctx, id, func(tx pgx.Tx) error {
		if err := f(ctx, tx, id); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectTenants+`WHERE t.id = $1`, id)
		if err != nil {
			return err
		}
		if t, err = pgx.CollectExactlyOneRow(rows, s.scan); err != nil {
			return err
		}
		if t.Setup, err = setupOf(ctx, tx, id); err != nil || t.Status != "suspended" {
			return err
		}
		var why Suspension
		err = tx.QueryRow(ctx, `SELECT l.occurred_at, coalesce(nullif(o.display_name, ''), o.email, ''), coalesce(l.details->>'reason', '')
			FROM platform_logs l LEFT JOIN operators o ON o.id = l.operator_id
			WHERE l.tenant_id = $1 AND l.action = 'tenant.suspended' ORDER BY l.id DESC LIMIT 1`, id).Scan(&why.Since, &why.By, &why.Reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // suspended before there was this log
		}
		t.Suspension = &why
		return err
	})
	if errors.Is(err, postgres.ErrNoTenant) {
		return httpapi.ErrNotFound
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, status, t)
	return nil
}

func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		return rename(ctx, tx, tenant, in.Name)
	})
}

func by(ctx context.Context) platformlog.Actor { return platformlog.Operator(operators.From(ctx).ID) }

func (s *Service) suspend(w http.ResponseWriter, r *http.Request) error {
	return s.setStatus(w, r, "suspended", "active")
}

func (s *Service) activate(w http.ResponseWriter, r *http.Request) error {
	return s.setStatus(w, r, "active", "suspended")
}

func (s *Service) setStatus(w http.ResponseWriter, r *http.Request, to, from string) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(in.Reason); n < 1 || n > 1000 || strings.ContainsRune(in.Reason, 0) {
		return httpapi.Invalid("Give a reason of up to 1000 characters.")
	}
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		done, err := SetStatus(ctx, tx, tenant, by(ctx), in.Reason, to, from)
		if err != nil || done {
			return err
		}
		return errWrongStatus
	})
}
