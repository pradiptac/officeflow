package retention

import (
	"context"
	"errors"
	"net/http"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
)

// Period says from when and how long.
type Period struct {
	Starts     string     `json:"starts"`      // registered, archived or field
	TemplateID *uuid.UUID `json:"template_id"` // only for field: documents with this template
	Field      *string    `json:"field"`       // a date in them
	CountsFrom string     `json:"counts_from"` // day, or the end of its year or financial_year
	Amount     *int       `json:"amount"`      // null: forever
	Unit       *string    `json:"unit"`        // day, month or year
}

// Policy is a rule.
type Policy struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Period      Period    `json:"period"`
	Template    *named    `json:"template"`    // for a period that starts with a field
	FieldLabel  *string   `json:"field_label"` // null: the template does not have the field any more
	Active      bool      `json:"active"`
	Revision    int       `json:"revision"`
	// Only for a single rule, and for people who manage them.
	Usage *usage `json:"usage,omitempty"`
}

type named struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type usage struct {
	Documents   int     `json:"documents"` // also those in the trash
	Departments []named `json:"departments"`
	Templates   []named `json:"templates"`
}

var most = map[string]int{"day": 36500, "month": 1200, "year": 100}

// policies reads rules in the order of their names. $1 is the tenant.
func (c call) policies(filter string, args ...any) ([]Policy, error) {
	rows, err := c.Query(c, `
		SELECT y.id, y.name, y.description, y.starts, y.template_id, y.field, y.counts_from, y.amount, y.unit, t.name,
			(SELECT f->>'label' FROM jsonb_array_elements(v.definition->'fields') f WHERE f->>'key' = y.field AND f->>'type' = 'date'), y.active, y.revision
		FROM retention_policies y LEFT JOIN document_templates t ON t.tenant_id = y.tenant_id AND t.id = y.template_id
		LEFT JOIN document_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version
		WHERE y.tenant_id = $1 AND `+filter+` ORDER BY lower(y.name)`, append([]any{c.tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (y Policy, err error) {
		var template *string
		p := &y.Period
		err = row.Scan(&y.ID, &y.Name, &y.Description, &p.Starts, &p.TemplateID, &p.Field, &p.CountsFrom, &p.Amount, &p.Unit, &template, &y.FieldLabel, &y.Active, &y.Revision)
		if template != nil {
			y.Template = &named{*p.TemplateID, *template}
		}
		return y, err
	})
}

func (c call) policy(id uuid.UUID) (y Policy, err error) {
	found, err := c.policies(`y.id = $2`, id)
	if err == nil && len(found) == 0 {
		err = httpapi.ErrNotFound
	}
	if err != nil {
		return y, err
	}
	return found[0], nil
}

// list returns the rules for new documents, or with all=true every one.
func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	filter := `y.active`
	switch r.URL.Query().Get("all") {
	case "", "false":
	case "true":
		filter = `true`
	default:
		return httpapi.Invalid("all must be true or false.")
	}
	var found []Policy
	if err := s.in(r, func(c call) (err error) {
		found, err = c.policies(filter)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"policies": found})
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var y Policy
	if err := s.in(r, func(c call) error {
		if y, err = c.policy(id); err != nil {
			return err
		}
		if ok, err := access.Can(c, c.Tx, c.tenant, c.user, access.ManageRetention, nil); err != nil || !ok {
			return err
		}
		y.Usage = &usage{}
		return c.QueryRow(c, `SELECT (SELECT count(*) FROM document_retention WHERE tenant_id = $1 AND policy_id = $2),
			(SELECT coalesce(json_agg(json_build_object('id', id, 'name', name) ORDER BY lower(name)), '[]') FROM departments WHERE tenant_id = $1 AND retention_policy_id = $2),
			(SELECT coalesce(json_agg(json_build_object('id', t.id, 'name', t.name) ORDER BY lower(t.name)), '[]') FROM document_templates t
				JOIN document_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version
				WHERE t.tenant_id = $1 AND v.definition->>'retention' = $2::uuid::text)`, c.tenant, id).Scan(&y.Usage.Documents, &y.Usage.Departments, &y.Usage.Templates)
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, y)
	return nil
}

func cleanName(name string) (string, error) {
	name, ok := text.Line(name, 200)
	if !ok || name == "" {
		return "", httpapi.Invalid("The name must have 1 to 200 visible characters.")
	}
	return name, nil
}

func cleanDescription(s string) (string, error) {
	s, ok := text.Lines(s, 1000)
	if !ok {
		return "", httpapi.Invalid("The description can have up to 1000 visible characters.")
	}
	return s, nil
}

// clean checks a period and brings it into its final form.
func (c call) clean(p *Period) error {
	if p.Amount == nil { // it does not matter when forever begins
		if p.Unit != nil {
			return httpapi.Invalid("A period needs both amount and unit, or none of them if it never ends.")
		}
		*p = Period{Starts: "registered", CountsFrom: "day"}
		return nil
	}
	if p.Unit == nil || most[*p.Unit] == 0 {
		return httpapi.Invalid("unit must be day, month or year.")
	}
	if *p.Amount < 1 || *p.Amount > most[*p.Unit] {
		return httpapi.Invalid("A period can have up to 100 years, 1200 months or 36500 days.")
	}
	switch p.CountsFrom {
	case "day", "year", "financial_year":
	default:
		return httpapi.Invalid("counts_from must be day, year or financial_year.")
	}
	switch p.Starts {
	case "registered", "archived":
		if p.TemplateID != nil || p.Field != nil {
			return httpapi.Invalid("Only a period that starts with a field has a template.")
		}
		return nil
	case "field":
	default:
		return httpapi.Invalid("starts must be registered, archived or field.")
	}
	var fits bool
	if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM document_templates t JOIN document_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version,
		jsonb_array_elements(v.definition->'fields') f WHERE t.tenant_id = $1 AND t.id = $2 AND f->>'key' = $3 AND f->>'type' = 'date')`, c.tenant, p.TemplateID, p.Field).Scan(&fits); err != nil {
		return err
	}
	if !fits {
		return httpapi.Invalid("Choose a published template and one of its fields with a date.")
	}
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string
		Description string
		Period      *Period
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	var y Policy
	err := s.with(access.ManageRetention, r, func(c call) (err error) {
		if in.Name, err = cleanName(in.Name); err != nil {
			return err
		}
		if in.Description, err = cleanDescription(in.Description); err != nil {
			return err
		}
		if in.Period == nil { // forever must be a choice
			return httpapi.Invalid("The period is missing.")
		}
		if err := c.clean(in.Period); err != nil {
			return err
		}
		id, p := uuid.NewV7(), in.Period
		if _, err := c.Exec(c, `INSERT INTO retention_policies (id, tenant_id, name, description, starts, template_id, field, counts_from, amount, unit) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			id, c.tenant, in.Name, in.Description, p.Starts, p.TemplateID, p.Field, p.CountsFrom, p.Amount, p.Unit); err != nil {
			return err
		}
		if err := c.audit("retention.rule_created", "retention_policy", id, map[string]any{"name": in.Name, "period": p}); err != nil {
			return err
		}
		y, err = c.policy(id)
		return err
	})
	if postgres.Violates(err, "retention_policies_name") {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, y)
	return nil
}

// change counts at once for all documents with the rule.
func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Revision    int
		Name        *string
		Description *string
		Period      *Period
		Active      *bool
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err = s.with(access.ManageRetention, r, func(c call) error {
		if _, err := c.Exec(c, `SELECT FROM retention_policies WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, c.tenant, id); err != nil {
			return err
		}
		y, err := c.policy(id)
		if err != nil {
			return err
		}
		if y.Revision != in.Revision {
			return errChanged
		}
		changes := map[string]any{}
		if in.Name != nil {
			name, err := cleanName(*in.Name)
			if err != nil {
				return err
			}
			if name != y.Name {
				changes["name"] = map[string]any{"from": y.Name, "to": name}
				y.Name = name
			}
		}
		if in.Description != nil {
			description, err := cleanDescription(*in.Description)
			if err != nil {
				return err
			}
			if description != y.Description {
				changes["description"] = "changed"
				y.Description = description
			}
		}
		if in.Active != nil && *in.Active != y.Active {
			y.Active = *in.Active
			changes["active"] = y.Active
		}
		if in.Period != nil && !in.Period.same(y.Period) { // an old one may not be valid any more
			if err := c.clean(in.Period); err != nil {
				return err
			}
		}
		if in.Period != nil && !in.Period.same(y.Period) {
			if in.Period.Starts == "field" {
				var used bool
				if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM departments WHERE tenant_id = $1 AND retention_policy_id = $2)`, c.tenant, id).Scan(&used); err != nil {
					return err
				}
				if used {
					return httpapi.Invalid("Departments use this rule, so it cannot begin with a field of one template.")
				}
			}
			var documents int
			if err := c.QueryRow(c, `SELECT count(*) FROM document_retention WHERE tenant_id = $1 AND policy_id = $2`, c.tenant, id).Scan(&documents); err != nil {
				return err
			}
			changes["period"], changes["documents"] = map[string]any{"from": y.Period, "to": in.Period}, documents
			y.Period = *in.Period
		}
		if len(changes) == 0 {
			return nil
		}
		p := y.Period
		if _, err := c.Exec(c, `UPDATE retention_policies SET name = $3, description = $4, active = $5, starts = $6, template_id = $7, field = $8, counts_from = $9, amount = $10, unit = $11,
			revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, id, y.Name, y.Description, y.Active, p.Starts, p.TemplateID, p.Field, p.CountsFrom, p.Amount, p.Unit); err != nil {
			return err
		}
		return c.audit("retention.rule_changed", "retention_policy", id, changes)
	})
	if postgres.Violates(err, "retention_policies_name") {
		return errNameTaken
	}
	return noContent(w, err)
}

func (p Period) same(o Period) bool {
	return p.Starts == o.Starts && p.CountsFrom == o.CountsFrom && equal(p.TemplateID, o.TemplateID) && equal(p.Field, o.Field) && equal(p.Amount, o.Amount) && equal(p.Unit, o.Unit)
}

func equal[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// spread gives the rule to all documents of a place that have none, also those that the user
// cannot see. Nobody learns more about them than their number.
func (s *Service) spread(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		DepartmentID *uuid.UUID `json:"department_id"` // with those below it
		TemplateID   *uuid.UUID `json:"template_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	var documents int64
	if err := s.with(access.ManageRetention, r, func(c call) error {
		y, err := c.policy(id)
		if err != nil {
			return err
		}
		if !y.Active {
			return errNoRule
		}
		tag, err := c.Exec(c, `
			WITH RECURSIVE place AS (
				SELECT id FROM departments WHERE tenant_id = $1 AND id = $4
				UNION
				SELECT p.id FROM departments p JOIN place c ON p.parent_id = c.id WHERE p.tenant_id = $1
			)
			INSERT INTO document_retention (tenant_id, document_id, policy_id, assigned_by)
			SELECT d.tenant_id, d.id, $2, $3 FROM documents d
			WHERE d.tenant_id = $1 AND ($4::uuid IS NULL OR d.department_id IN (SELECT id FROM place)) AND ($5::uuid IS NULL OR d.template_id = $5) AND ($6::uuid IS NULL OR d.template_id = $6)
			ON CONFLICT (tenant_id, document_id) DO NOTHING`, c.tenant, id, c.user, in.DepartmentID, in.TemplateID, y.Period.TemplateID)
		if err != nil {
			return err
		}
		if documents = tag.RowsAffected(); documents == 0 {
			return nil
		}
		return c.audit("retention.rule_given", "retention_policy", id, map[string]any{"department_id": in.DepartmentID, "template_id": in.TemplateID, "documents": documents})
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]int64{"documents": documents})
	return nil
}

// setDepartment chooses the rule for new documents of a department.
func (s *Service) setDepartment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		PolicyID *uuid.UUID `json:"policy_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		var before *uuid.UUID
		if err := c.QueryRow(c, `SELECT retention_policy_id FROM departments WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, c.tenant, id).Scan(&before); errors.Is(err, pgx.ErrNoRows) {
			return httpapi.ErrNotFound
		} else if err != nil {
			return err
		}
		if ok, err := access.Can(c, c.Tx, c.tenant, c.user, access.ManageRetention, &id); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		if equal(before, in.PolicyID) {
			return nil
		}
		if in.PolicyID != nil {
			y, err := c.usable(*in.PolicyID)
			if err != nil {
				return err
			}
			if y.Period.Starts == "field" {
				return httpapi.Invalid("This rule is only for documents with one template. Choose it in the template.")
			}
		}
		if _, err := c.Exec(c, `UPDATE departments SET retention_policy_id = $3, updated_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, id, in.PolicyID); err != nil {
			return err
		}
		return c.audit("department.retention_set", "department", id, map[string]any{"from": before, "to": in.PolicyID})
	}))
}

func (c call) usable(id uuid.UUID) (Policy, error) {
	if _, err := c.Exec(c, `SELECT FROM retention_policies WHERE tenant_id = $1 AND id = $2 FOR SHARE`, c.tenant, id); err != nil {
		return Policy{}, err
	}
	y, err := c.policy(id)
	if errors.Is(err, httpapi.ErrNotFound) || err == nil && !y.Active {
		err = errNoRule
	}
	return y, err
}

// Usable returns a rule that documents can get. It stays like that until the transaction ends.
func Usable(ctx context.Context, tx pgx.Tx, tenant, id uuid.UUID) (Policy, error) {
	return call{ctx, tx, tenant, uuid.UUID{}}.usable(id) //nolint:contextcheck // a call is a context
}
