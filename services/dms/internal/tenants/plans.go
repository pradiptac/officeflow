package tenants

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
)

// Limits of what a tenant can have (ADR-037). Less than it has already deletes nothing and
// locks nobody out; there is only no more.
type Limits struct {
	QuotaGB    int64  `json:"quota_gb"`
	MaxFileMB  int64  `json:"max_file_mb"` // DMS_MAX_UPLOAD_MB of the API can be lower
	MostPeople *int64 `json:"most_people"` // who are not disabled; null: no limit
}

// ErrLimits says that nobody can have such limits.
var ErrLimits = httpapi.Invalid("The storage must be 0 to 1048576 GB, the largest file 1 to 1024 MB, and the number of people 1 to 1000000 or empty.")

func (l Limits) possible() bool {
	return l.QuotaGB >= 0 && l.QuotaGB <= 1<<20 && l.MaxFileMB >= 1 && l.MaxFileMB <= 1024 && (l.MostPeople == nil || *l.MostPeople >= 1 && *l.MostPeople <= 1_000_000)
}

func same[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// Lock lets changes of the limits and of the plan of one tenant run one after the other.
func Lock(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT FROM tenants WHERE id = $1 FOR NO KEY UPDATE`, tenant)
	return err
}

// SetLimits gives a tenant limits of its own. They stay when its plan changes.
func SetLimits(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, by platformlog.Actor, want Limits) error {
	if err := Lock(ctx, tx, tenant); err != nil {
		return err
	}
	changed, err := setLimits(ctx, tx, tenant, by, want)
	if err != nil || !changed {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE tenant_subscriptions SET own_limits = true WHERE tenant_id = $1`, tenant)
	return err
}

// setLimits needs the lock.
func setLimits(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, by platformlog.Actor, want Limits) (changed bool, err error) {
	if !want.possible() {
		return false, ErrLimits
	}
	var connected bool
	var quota, largest, people *int64
	err = tx.QueryRow(ctx, `SELECT f.tenant_id IS NOT NULL, coalesce(f.quota >> 30, o.quota_gb), coalesce(f.max_file_size >> 20, o.max_file_mb), t.most_people
		FROM tenants t LEFT JOIN file_platforms f ON f.tenant_id = t.id LEFT JOIN tenant_setups o ON o.tenant_id = t.id WHERE t.id = $1`, tenant).Scan(&connected, &quota, &largest, &people)
	if err != nil || same(quota, &want.QuotaGB) && same(largest, &want.MaxFileMB) && same(people, want.MostPeople) {
		return false, err
	}
	if connected {
		_, err = tx.Exec(ctx, `UPDATE file_platforms SET quota = $2, max_file_size = $3, updated_at = now() WHERE tenant_id = $1`, tenant, want.QuotaGB<<30, want.MaxFileMB<<20)
	} else { // for the time when it gets its storage
		_, err = tx.Exec(ctx, `INSERT INTO tenant_setups (tenant_id, todo, quota_gb, max_file_mb) VALUES ($1, '{}', $2, $3)
			ON CONFLICT (tenant_id) DO UPDATE SET quota_gb = excluded.quota_gb, max_file_mb = excluded.max_file_mb`, tenant, want.QuotaGB, want.MaxFileMB)
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenants SET most_people = $2, updated_at = now() WHERE id = $1 AND most_people IS DISTINCT FROM $2`, tenant, want.MostPeople); err != nil {
		return false, err
	}
	return true, platformlog.Write(ctx, tx, platformlog.Event{Actor: by, Tenant: tenant, Action: "files.limits_changed",
		Details:  map[string]any{"quota_gb": want.QuotaGB, "max_file_mb": want.MaxFileMB, "most_people": want.MostPeople},
		Internal: map[string]any{"old_quota_gb": quota, "old_max_file_mb": largest, "old_most_people": people}})
}

func (s *Service) limit(w http.ResponseWriter, r *http.Request) error {
	var in Limits
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		return SetLimits(ctx, tx, tenant, by(ctx), in)
	})
}

// Plan is a set of limits with a name.
type Plan struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Limits
	Offered bool  `json:"offered"` // otherwise no other tenant can get it
	Tenants int64 `json:"tenants"` // who have it
	Follow  int64 `json:"follow"`  // who have it and no limits of their own
}

const selectPlans = `SELECT p.id, p.name, p.quota_gb, p.max_file_mb, p.most_people, p.offered, count(s.tenant_id), count(s.tenant_id) FILTER (WHERE NOT s.own_limits)
	FROM plans p LEFT JOIN tenant_subscriptions s ON s.plan_id = p.id GROUP BY p.id ORDER BY lower(p.name)`

// Plans lists all plans, also those that are not offered any more.
func Plans(ctx context.Context, tx pgx.Tx) ([]Plan, error) {
	rows, err := tx.Query(ctx, selectPlans)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Plan, err error) {
		return p, row.Scan(&p.ID, &p.Name, &p.QuotaGB, &p.MaxFileMB, &p.MostPeople, &p.Offered, &p.Tenants, &p.Follow)
	})
}

func (s *Service) listPlans(w http.ResponseWriter, r *http.Request) error {
	return s.answerPlans(w, r, http.StatusOK, func(context.Context, pgx.Tx) error { return nil })
}

// answerPlans runs f and answers with all plans.
func (s *Service) answerPlans(w http.ResponseWriter, r *http.Request, status int, f func(context.Context, pgx.Tx) error) error {
	ctx := r.Context()
	var plans []Plan
	err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		err := f(ctx, tx)
		if postgres.Violates(err, "plans_name") {
			return &httpapi.Problem{Status: http.StatusConflict, Code: "NAME_TAKEN", Message: "Another plan has this name already."}
		}
		if err != nil {
			return err
		}
		plans, err = Plans(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, status, map[string]any{"plans": plans})
	return nil
}

func cleanPlan(name string, limits Limits) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", httpapi.Invalid("The name must have 1 to 100 characters.")
	}
	if !limits.possible() {
		return "", ErrLimits
	}
	return name, nil
}

func (s *Service) addPlan(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
		Limits
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanPlan(in.Name, in.Limits)
	if err != nil {
		return err
	}
	return s.answerPlans(w, r, http.StatusCreated, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO plans (id, name, quota_gb, max_file_mb, most_people) VALUES ($1, $2, $3, $4, $5)`, uuid.NewV7(), name, in.QuotaGB, in.MaxFileMB, in.MostPeople); err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Action: "plan.created",
			Details: map[string]any{"plan": name, "quota_gb": in.QuotaGB, "max_file_mb": in.MaxFileMB, "most_people": in.MostPeople}})
	})
}

// changePlan gives the new limits at once to every tenant that follows the plan.
func (s *Service) changePlan(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
		Limits
		Offered bool `json:"offered"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanPlan(in.Name, in.Limits)
	if err != nil {
		return err
	}
	return s.answerPlans(w, r, http.StatusOK, func(ctx context.Context, tx pgx.Tx) error {
		// Whoever gives this plan to a tenant at the moment has finished before, or waits.
		var old Plan
		err := tx.QueryRow(ctx, `SELECT name, quota_gb, max_file_mb, most_people, offered FROM plans WHERE id = $1 FOR UPDATE`, id).Scan(&old.Name, &old.QuotaGB, &old.MaxFileMB, &old.MostPeople, &old.Offered)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.ErrNotFound
		}
		alike := old.QuotaGB == in.QuotaGB && old.MaxFileMB == in.MaxFileMB && same(old.MostPeople, in.MostPeople)
		if err != nil || alike && old.Name == name && old.Offered == in.Offered {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE plans SET name = $2, quota_gb = $3, max_file_mb = $4, most_people = $5, offered = $6, updated_at = now() WHERE id = $1`,
			id, name, in.QuotaGB, in.MaxFileMB, in.MostPeople, in.Offered); err != nil {
			return err
		}
		details := map[string]any{"plan": name, "quota_gb": in.QuotaGB, "old_quota_gb": old.QuotaGB, "max_file_mb": in.MaxFileMB, "old_max_file_mb": old.MaxFileMB,
			"most_people": in.MostPeople, "old_most_people": old.MostPeople}
		if old.Name != name {
			details["name"] = map[string]string{"from": old.Name, "to": name}
		}
		if old.Offered != in.Offered {
			details["offered"] = in.Offered
		}
		if err := platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Action: "plan.changed", Details: details}); err != nil || alike {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT tenant_id FROM tenant_subscriptions WHERE plan_id = $1 AND NOT own_limits ORDER BY tenant_id`, id)
		if err != nil {
			return err
		}
		tenants, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, tenant := range tenants {
			if err := postgres.Enter(ctx, tx, tenant); err != nil {
				return err
			}
			if err := Lock(ctx, tx, tenant); err != nil {
				return err
			}
			var follows bool // somebody may have given it limits of its own meanwhile
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM tenant_subscriptions WHERE tenant_id = $1 AND plan_id = $2 AND NOT own_limits)`, tenant, id).Scan(&follows); err != nil {
				return err
			}
			if !follows {
				continue
			}
			if _, err := setLimits(ctx, tx, tenant, by(ctx), in.Limits); err != nil {
				return err
			}
		}
		return nil
	})
}

// Subscription says which plan a tenant has.
type Subscription struct {
	PlanID    *uuid.UUID `json:"plan_id"` // nil in a change: no plan any more
	PlanName  string     `json:"plan_name"`
	OwnLimits bool       `json:"own_limits"` // they do not follow the plan
	Since     time.Time  `json:"since"`
	EndsOn    *string    `json:"ends_on"`   // last day, such as 2027-03-31; null: open. Nothing happens by itself after it
	Reference string     `json:"reference"` // number of the customer in the system for invoices
}

// planFor finds a plan for a tenant that has the plan had now. The plan keeps its limits until the
// transaction ends.
func planFor(ctx context.Context, tx pgx.Tx, id uuid.UUID, had *uuid.UUID) (p Plan, err error) {
	err = tx.QueryRow(ctx, `SELECT id, name, quota_gb, max_file_mb, most_people, offered FROM plans WHERE id = $1 FOR SHARE`, id).Scan(&p.ID, &p.Name, &p.QuotaGB, &p.MaxFileMB, &p.MostPeople, &p.Offered)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, httpapi.Invalid("There is no such plan.")
	}
	if err == nil && !p.Offered && !same(had, &id) {
		return p, &httpapi.Problem{Status: http.StatusConflict, Code: "PLAN_NOT_OFFERED", Message: "This plan is not offered any more."}
	}
	return p, err
}

// Subscribe gives a tenant a plan with its limits, or takes it away; then the limits stay as they are.
func Subscribe(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, by platformlog.Actor, want Subscription) error {
	want.Reference = strings.TrimSpace(want.Reference)
	if utf8.RuneCountInString(want.Reference) > 100 || strings.ContainsFunc(want.Reference, unicode.IsControl) {
		return httpapi.Invalid("The customer number can have up to 100 characters.")
	}
	if want.EndsOn != nil {
		if day, err := time.Parse(time.DateOnly, *want.EndsOn); err != nil || day.Year() < 2000 {
			return httpapi.Invalid("The last day is not a date.")
		}
	}
	var had *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT s.plan_id FROM tenants t LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id WHERE t.id = $1`, tenant).Scan(&had); err != nil {
		return err
	}
	var plan Plan
	if want.PlanID != nil {
		var err error
		if plan, err = planFor(ctx, tx, *want.PlanID, had); err != nil {
			return err
		}
	}
	if err := Lock(ctx, tx, tenant); err != nil {
		return err
	}
	var old Subscription
	err := tx.QueryRow(ctx, `SELECT s.plan_id, p.name, s.own_limits, s.ends_on::text, s.reference FROM tenant_subscriptions s JOIN plans p ON p.id = s.plan_id WHERE s.tenant_id = $1`, tenant).
		Scan(&old.PlanID, &old.PlanName, &old.OwnLimits, &old.EndsOn, &old.Reference)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	event := platformlog.Event{Actor: by, Tenant: tenant, Action: "tenant.subscription_changed", Details: map[string]any{"plan": plan.Name}, Internal: map[string]any{"old_plan": old.PlanName}}
	if want.PlanID == nil {
		if old.PlanID == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tenant_subscriptions WHERE tenant_id = $1`, tenant); err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, event)
	}
	if !same(old.PlanID, want.PlanID) || old.OwnLimits != want.OwnLimits || !same(old.EndsOn, want.EndsOn) || old.Reference != want.Reference {
		if _, err := tx.Exec(ctx, `
			INSERT INTO tenant_subscriptions AS s (tenant_id, plan_id, own_limits, ends_on, reference) VALUES ($1, $2, $3, $4::text::date, $5)
			ON CONFLICT (tenant_id) DO UPDATE SET since = CASE WHEN s.plan_id = excluded.plan_id THEN s.since ELSE now() END,
				plan_id = excluded.plan_id, own_limits = excluded.own_limits, ends_on = excluded.ends_on, reference = excluded.reference`,
			tenant, want.PlanID, want.OwnLimits, want.EndsOn, want.Reference); err != nil {
			return err
		}
		event.Internal["own_limits"], event.Internal["ends_on"], event.Internal["reference"] = want.OwnLimits, want.EndsOn, want.Reference
		if err := platformlog.Write(ctx, tx, event); err != nil {
			return err
		}
	}
	if want.OwnLimits {
		return nil
	}
	_, err = setLimits(ctx, tx, tenant, by, plan.Limits)
	return err
}

func (s *Service) subscribe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		PlanID    *uuid.UUID `json:"plan_id"`
		OwnLimits bool       `json:"own_limits"`
		EndsOn    *string    `json:"ends_on"`
		Reference string     `json:"reference"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		return Subscribe(ctx, tx, tenant, by(ctx), Subscription{PlanID: in.PlanID, OwnLimits: in.OwnLimits, EndsOn: in.EndsOn, Reference: in.Reference})
	})
}
