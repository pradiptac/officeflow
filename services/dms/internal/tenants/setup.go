package tenants

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
)

// Setup is what the provisioner still has to do for a tenant (ADR-036). The requests here only
// write it down.
type Setup struct {
	Todo       []string  `json:"todo"` // login, storage, administrator, invitation, in this order; empty: finished
	Stopped    bool      `json:"stopped"`
	Problem    string    `json:"problem"` // of the last try; empty: none
	Attempts   int       `json:"attempts"`
	NextTryAt  time.Time `json:"next_try_at"`
	AdminEmail string    `json:"admin_email"` // as entered for the first administrator; empty: unknown
}

func setupOf(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (*Setup, error) {
	var s Setup
	err := tx.QueryRow(ctx, `SELECT todo, stopped, problem, attempts, next_try_at, coalesce(admin_email, '') FROM tenant_setups WHERE tenant_id = $1`, tenant).
		Scan(&s.Todo, &s.Stopped, &s.Problem, &s.Attempts, &s.NextTryAt, &s.AdminEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // it was set up without the website
	}
	order := []string{"login", "storage", "administrator", "invitation"}
	slices.SortFunc(s.Todo, func(a, b string) int { return slices.Index(order, a) - slices.Index(order, b) })
	return &s, err
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 200 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", httpapi.Invalid("The name must have 1 to 200 characters.")
	}
	return name, nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Slug       string     `json:"slug"`
		Name       string     `json:"name"`
		AdminEmail string     `json:"admin_email"`
		PlanID     *uuid.UUID `json:"plan_id"` // its limits count, not the ones here
		Limits
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	email, err := organization.CleanEmail(strings.TrimSpace(in.AdminEmail))
	if err != nil {
		return err
	}
	if in.PlanID != nil && in.Limits != (Limits{}) {
		return httpapi.Invalid("Give a plan or limits, not both.")
	}
	return s.answer(w, r, http.StatusCreated, uuid.NewV7(), func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		limits := in.Limits
		if in.PlanID != nil {
			plan, err := planFor(ctx, tx, *in.PlanID, nil)
			if err != nil {
				return err
			}
			limits = plan.Limits
		}
		if !limits.possible() {
			return ErrLimits
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenants (id, slug, name, most_people) VALUES ($1, $2, $3, $4)`, id, in.Slug, name, limits.MostPeople)
		switch {
		case postgres.Violates(err, "tenants_slug_key"):
			return &httpapi.Problem{Status: http.StatusConflict, Code: "SLUG_TAKEN", Message: "Another organization has this short name already."}
		case postgres.Violates(err, "tenants_slug_check"):
			return httpapi.Invalid("The short name can have small letters, digits and hyphens, up to 63 characters, and no hyphen at the beginning or end.")
		case postgres.Violates(err, "tenants_slug_not_reserved"):
			return httpapi.Invalid("The system itself uses this short name. Choose another one.")
		case err != nil:
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_setups (tenant_id, todo, admin_email, quota_gb, max_file_mb) VALUES ($1, '{login,storage,administrator}', $2, $3, $4)`,
			id, email, limits.QuotaGB, limits.MaxFileMB); err != nil {
			return err
		}
		if err := platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Tenant: id, Action: "tenant.created"}); err != nil || in.PlanID == nil {
			return err
		}
		return Subscribe(ctx, tx, id, by(ctx), Subscription{PlanID: in.PlanID})
	})
}

// rename changes the name. The provisioner takes it to the login page.
func rename(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	var old string
	if err := tx.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1 FOR UPDATE`, tenant).Scan(&old); err != nil || old == name {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenants SET name = $2, updated_at = now() WHERE id = $1`, tenant, name); err != nil {
		return err
	}
	if err := demand(ctx, tx, tenant, "login"); err != nil {
		return err
	}
	return platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Tenant: tenant, Action: "tenant.renamed", Details: map[string]any{"name": map[string]string{"from": old, "to": name}}})
}

// demand adds a step to what the provisioner has to do. If it is working on this tenant at the
// moment, it does its step again with the new values.
func demand(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, step string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO tenant_setups AS s (tenant_id, todo) VALUES ($1, ARRAY[$2])
		ON CONFLICT (tenant_id) DO UPDATE SET todo = array_remove(s.todo, $2) || $2, changes = s.changes + 1, begun_at = now(), attempts = 0, problem = '', next_try_at = now()`, tenant, step)
	return err
}

func (s *Service) continueSetup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AdminEmail *string `json:"admin_email"` // to correct it
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if in.AdminEmail != nil {
		email, err := organization.CleanEmail(strings.TrimSpace(*in.AdminEmail))
		if err != nil {
			return err
		}
		in.AdminEmail = &email
	}
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		// The address counts only until this person was added.
		var corrected bool
		err := tx.QueryRow(ctx, `
			UPDATE tenant_setups s SET stopped = false, admin_email = coalesce($2, s.admin_email), changes = s.changes + 1, begun_at = now(), attempts = 0, problem = '', next_try_at = now()
			FROM (SELECT tenant_id, admin_email FROM tenant_setups WHERE tenant_id = $1 FOR UPDATE) old
			WHERE s.tenant_id = old.tenant_id AND s.todo <> '{}' AND ($2::text IS NULL OR 'administrator' = ANY (s.todo))
			RETURNING s.admin_email IS DISTINCT FROM old.admin_email`, tenant, in.AdminEmail).Scan(&corrected)
		if errors.Is(err, pgx.ErrNoRows) {
			return errWrongStatus
		}
		if err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Tenant: tenant, Action: "tenant.setup_continued", Internal: map[string]any{"administrator_corrected": corrected}})
	})
}

func (s *Service) stopSetup(w http.ResponseWriter, r *http.Request) error {
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		tag, err := tx.Exec(ctx, `UPDATE tenant_setups SET stopped = true, changes = changes + 1, attempts = 0, problem = '', next_try_at = now()
			WHERE tenant_id = $1 AND NOT stopped AND 'administrator' = ANY (todo)`, tenant)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errWrongStatus
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Tenant: tenant, Action: "tenant.setup_stopped"})
	})
}

// inviteAgain is for the first administrator only, at the address that was entered in the
// beginning. The provisioner sends nothing to somebody who has a password.
func (s *Service) inviteAgain(w http.ResponseWriter, r *http.Request) error {
	return s.in(w, r, func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
		var possible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM tenant_setups s JOIN tenants t ON t.id = s.tenant_id WHERE t.id = $1 AND t.status = 'active' AND s.admin_email IS NOT NULL)`, tenant).Scan(&possible); err != nil {
			return err
		}
		if !possible {
			return errWrongStatus
		}
		if err := demand(ctx, tx, tenant, "invitation"); err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Tenant: tenant, Action: "tenant.invitation_repeated"})
	})
}

// Program is one running copy of a program, or one that should be running (instance is empty).
type Program struct {
	Name     string          `json:"name"`
	Instance string          `json:"instance"`
	Status   string          `json:"status"` // ok, degraded, unavailable, silent
	Services map[string]bool `json:"services"`
	SeenAt   *time.Time      `json:"seen_at"`
}

// Problem is something that operators should look at.
type Problem struct {
	Tenant     uuid.UUID `json:"tenant_id"`
	TenantName string    `json:"tenant_name"`
	Kind       string    `json:"kind"`
	Count      int64     `json:"count"`
	Since      time.Time `json:"since"`
}

const mostProblems = 200

func running(ctx context.Context, tx pgx.Tx) ([]Program, error) {
	rows, err := tx.Query(ctx, `
		SELECT wanted.name, coalesce(p.instance, ''), CASE WHEN p.seen_at > now() - interval '1 minute' THEN p.status ELSE 'silent' END, coalesce(p.services, '{}'), p.seen_at
		FROM unnest(ARRAY['api', 'worker', 'provisioner', 'platform']) WITH ORDINALITY wanted (name, place) LEFT JOIN platform_programs p ON p.program = wanted.name
		ORDER BY wanted.place, p.instance`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Program])
}

func (s *Service) health(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var programs []Program
	problems, total := []Problem{}, 0
	var backups Backups
	err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		var err error
		if programs, err = running(ctx, tx); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM platform_problems`).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT t.id, t.name, p.kind, p.count, p.since FROM platform_problems p JOIN tenants t ON t.id = p.tenant_id ORDER BY p.since DESC, t.slug, p.kind LIMIT $1`, mostProblems)
		if err != nil {
			return err
		}
		if problems, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Problem]); err != nil {
			return err
		}
		backups, err = lastBackup(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"programs": programs, "problems": problems, "problems_total": total, "backups": backups})
	return nil
}

// Backups says how old the copies outside of this server are (ADR-038).
type Backups struct {
	BegunAt  *time.Time `json:"begun_at"` // the last complete one has everything until then; nil: there is none
	EndedAt  *time.Time `json:"ended_at"`
	Files    int64      `json:"files"`
	Bytes    int64      `json:"bytes"`
	Late     bool       `json:"late"`      // it is older than a day
	NotedAt  *time.Time `json:"noted_at"`  // when the list of destroyed documents was stored
	NoteLate bool       `json:"note_late"` // that is more than an hour ago
}

// lastBackup allows some time beyond the day and the hour, because a backup takes a while.
func lastBackup(ctx context.Context, tx pgx.Tx) (b Backups, err error) {
	err = tx.QueryRow(ctx, `
		SELECT b.begun_at, b.ended_at, coalesce(b.files, 0), coalesce(b.bytes, 0), coalesce(b.begun_at < now() - interval '27 hours', true), n.noted_at, coalesce(n.noted_at < now() - interval '70 minutes', true)
		FROM (SELECT) one LEFT JOIN (SELECT * FROM backups ORDER BY begun_at DESC LIMIT 1) b ON true LEFT JOIN destruction_notes n ON true`).
		Scan(&b.BegunAt, &b.EndedAt, &b.Files, &b.Bytes, &b.Late, &b.NotedAt, &b.NoteLate)
	return b, err
}
